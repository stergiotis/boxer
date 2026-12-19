package tabhost

import (
	"bufio"
	"context"
	"crypto/sha256" //boxer:lint disable=CS009 reason="the published browser host is addressed by SHA-256 so that CI and anyone fetching it can check it with stock sha256sum"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/urfave/cli/v3"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/browserhost/web"
	"github.com/stergiotis/boxer/public/thestack/imzero2/fontresolve"
)

// The bundle subcommand (ADR-0278 SD4): a servable directory built
// from whichever module the binary runs in, so a consumer bundles its own tab
// without boxer's scripts. It writes the Go module, the Rust browser host and
// the fonts; the page, worker and shim are served out of the binary by
// `serve`, and written too only with --withAssets, for a host that is not
// this binary.

// boxerModule is the module that carries the Rust browser host's sources and
// the font resolver.
const boxerModule = "github.com/stergiotis/boxer"

// goBuildFlags and goBuildEnv are what scripts/dev/go-build-env.sh sets for a
// shipped binary (ADR-0215); TestBuildFlagsMatchTheShellEnv keeps the two in
// step. The tags and the toolchain pin are read from the module being built.
var goBuildFlags = []string{"-trimpath", "-buildvcs=auto"}

var goBuildEnv = []string{"CGO_ENABLED=0"}

// fontSlots are the faces the worker fetches from ./fonts/<slot>.ttf;
// fontSlotVars are the variables that pin each.
var (
	fontSlots    = []string{"main", "mono", "phosphor", "fallback", "bold"}
	fontSlotVars = []*env.PathVar{MainFont, MonoFont, PhosphorFont, FallbackFont, BoldFont}
)

func bundleCommand() (cmd *cli.Command) {
	return &cli.Command{
		Name:  "bundle",
		Usage: "build a servable tab bundle from the module this runs in: the Go module as a wasip1 reactor, the Rust browser host, the fonts",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "out", Required: true, Usage: "the bundle directory to write"},
			&cli.StringFlag{Name: "pkg", Usage: "the main package to build for the tab; empty is this binary's own"},
			&cli.StringFlag{Name: "host", Usage: "a prebuilt imzero2_browser.wasm, used as given; empty obtains it per --hostFrom"},
			&cli.StringFlag{Name: "hostFrom", Value: hostFromAuto, Usage: "auto: build from source inside boxer, fetch by the recorded digest from any other module (building when the fetch fails); fetch; source (needs cargo and the wasm32-unknown-unknown target)"},
			&cli.StringFlag{Name: "fonts", Usage: "a directory holding main.ttf, mono.ttf, phosphor.ttf, fallback.ttf and bold.ttf (each optional); empty takes MAIN_FONT, MONO_FONT, PHOSPHOR_FONT, FALLBACK_FONT, BOLD_FONT where set, else what fontconfig finds and boxer's icon font"},
			&cli.BoolFlag{Name: "withAssets", Usage: "also write the page, worker and shim, for serving the bundle with something other than this binary"},
			&cli.BoolFlag{Name: "wasmOpt", Usage: "shrink the Go module with wasm-opt -Oz (binaryen); off by default — on a module of tens of megabytes it can need more memory than a CI runner has"},
		},
		Action: bundle,
	}
}

func bundle(ctx context.Context, cmd *cli.Command) (err error) {
	return writeBundle(ctx, bundleSpec{
		out:        cmd.String("out"),
		pkg:        cmd.String("pkg"),
		host:       cmd.String("host"),
		hostFrom:   cmd.String("hostFrom"),
		fonts:      cmd.String("fonts"),
		withAssets: cmd.Bool("withAssets"),
		wasmOpt:    cmd.Bool("wasmOpt"),
	})
}

// bundleSpec is what the bundle subcommand's flags say.
type bundleSpec struct {
	out, pkg, host, hostFrom, fonts string
	withAssets, wasmOpt             bool
}

// writeBundle builds the bundle directory spec describes.
func writeBundle(ctx context.Context, spec bundleSpec) (err error) {
	out := spec.out
	if err = os.MkdirAll(filepath.Join(out, "fonts"), 0o755); err != nil {
		return eh.Errorf("bundle: output directory: %w", err)
	}
	pkg := spec.pkg
	if pkg == "" {
		bi, ok := debug.ReadBuildInfo()
		if !ok || bi.Path == "" || bi.Path == "command-line-arguments" {
			return eh.Errorf("bundle: cannot tell this binary's package; pass --pkg")
		}
		pkg = bi.Path
	}
	mainDir, err := packageModuleDir(ctx, pkg)
	if err != nil {
		return
	}
	boxerDir, err := moduleDir(ctx, boxerModule)
	if err != nil {
		return
	}
	if err = buildGoModule(ctx, mainDir, pkg, filepath.Join(out, "imzero2tab.wasm"), spec.wasmOpt, os.Stderr); err != nil {
		return
	}
	if err = placeHost(ctx, spec.host, spec.hostFrom, boxerDir, mainDir, filepath.Join(out, "imzero2_browser.wasm")); err != nil {
		return
	}
	if err = placeFonts(ctx, spec.fonts, boxerDir, filepath.Join(out, "fonts")); err != nil {
		return
	}
	if spec.withAssets {
		for name, b := range web.Assets() {
			if err = os.WriteFile(filepath.Join(out, name), b, 0o644); err != nil {
				return eb.Build().Str("asset", name).Errorf("bundle: write asset: %w", err)
			}
		}
	}
	log.Info().Str("out", out).Str("pkg", pkg).Msg("bundle: written")
	return
}

// moduleDir is the directory of module path as the go command resolves it
// from the working directory.
func moduleDir(ctx context.Context, path string) (dir string, err error) {
	return goListDir(ctx, path, "list", "-m", "-f", "{{.Dir}}", path)
}

// packageModuleDir is the directory of the module that contains pkg: the
// module whose tags and go.mod the build reads. Asking for the package rather
// than for "the main module" keeps the answer single under a go.work, where
// every workspace module is a main module.
func packageModuleDir(ctx context.Context, pkg string) (dir string, err error) {
	return goListDir(ctx, pkg, "list", "-f", "{{.Module.Dir}}", pkg)
}

func goListDir(ctx context.Context, subject string, args ...string) (dir string, err error) {
	o, err := extbin.Go.Output(ctx, extbin.Opts{}, args...)
	if err != nil {
		return "", eb.Build().Str("subject", subject).Errorf("bundle: go list: %w", err)
	}
	dir = strings.TrimSpace(string(o))
	if dir == "" || strings.Contains(dir, "\n") {
		return "", eb.Build().Str("subject", subject).Errorf("bundle: no single module directory (run inside a module that requires boxer)")
	}
	return
}

// buildGoModule builds pkg as a wasip1 reactor with the shipped-binary flags,
// the module's own tags and its go.mod toolchain, and, with optimize, shrinks
// it with wasm-opt. Optimising is asked for, never implied by binaryen being
// installed: on a 50 MB demo module wasm-opt -Oz (binaryen 108) got a CI job
// killed, and locally ran out of memory past 3 GB within two minutes, while
// the build took seconds.
// The go command's output goes to diag.
func buildGoModule(ctx context.Context, mainDir string, pkg string, dst string, optimize bool, diag io.Writer) (err error) {
	args := append([]string{"build"}, goBuildFlags...)
	args = append(args, "-buildmode=c-shared", "-ldflags=-s -w", "-tags", wasmTags(mainDir), "-o", dst, pkg)
	env := append(append(os.Environ(), goBuildEnv...), "GOOS=wasip1", "GOARCH=wasm") //boxer:lint disable=CS011 reason="forwards the ambient process environment into the go build of the tab module"
	if !hasVar(env, "GOTOOLCHAIN") {
		if v := goModVersion(mainDir); v != "" {
			env = append(env, "GOTOOLCHAIN=go"+v)
		}
	}
	cmd, err := extbin.Go.Command(ctx, extbin.Opts{Dir: mainDir, Env: env}, args...)
	if err != nil {
		return eh.Errorf("bundle: go: %w", err)
	}
	cmd.Stdout, cmd.Stderr = diag, diag
	log.Info().Str("pkg", pkg).Msg("bundle: the Go tab host (wasip1 reactor)")
	if err = cmd.Run(); err != nil {
		return eb.Build().Str("pkg", pkg).Errorf("bundle: go build: %w", err)
	}
	if !optimize {
		return
	}
	if _, available := extbin.WasmOpt.Resolve(); !available {
		log.Warn().Msg("bundle: --wasmOpt asked for, but wasm-opt is not installed; the unoptimised module stands")
		return
	}
	opt := dst + ".opt"
	if woErr := extbin.WasmOpt.Run(ctx, extbin.Opts{}, "-Oz", "--enable-bulk-memory", "--enable-sign-ext", "--enable-mutable-globals", "--enable-nontrapping-float-to-int", dst, "-o", opt); woErr != nil {
		log.Warn().Err(woErr).Msg("bundle: wasm-opt failed; the unoptimised module stands")
		_ = os.Remove(opt)
	} else if err = os.Rename(opt, dst); err != nil {
		return eh.Errorf("bundle: wasm-opt output: %w", err)
	}
	return
}

// The ways bundle obtains the browser host (--hostFrom).
const (
	hostFromAuto   = "auto"
	hostFromFetch  = "fetch"
	hostFromSource = "source"
)

// placeHost puts the browser host at dst (ADR-0278 SD5): the file
// --host names, as given; else fetched by the digest browserhost.sum records,
// or built from the boxer module's sources. auto builds when the module being
// bundled is boxer itself — a developer changing the host wants that build,
// not the published one — and fetches otherwise, building when the fetch
// fails. A fetched host is always checked against the digest; a built one
// that differs from it is reported, since the tree may be ahead of its
// recorded digest.
func placeHost(ctx context.Context, prebuilt string, from string, boxerDir string, mainDir string, dst string) (err error) {
	if prebuilt != "" {
		return copyFile(prebuilt, dst)
	}
	sum, err := recordedHostSum()
	if err != nil {
		return
	}
	insideBoxer := filepath.Clean(boxerDir) == filepath.Clean(mainDir)
	switch from {
	case hostFromSource:
	case hostFromAuto, hostFromFetch:
		if from == hostFromFetch || !insideBoxer {
			cache, cErr := os.UserCacheDir()
			if cErr != nil {
				return eh.Errorf("bundle: no cache directory for the browser host: %w", cErr)
			}
			fErr := fetchHost(ctx, HostURL.Get(), sum.sha256, filepath.Join(cache, "boxer", "tabhost", "hosts"), dst)
			if fErr == nil || from == hostFromFetch {
				return fErr
			}
			log.Warn().Err(fErr).Msg("bundle: the published browser host could not be fetched; building it from source")
		}
	default:
		return eb.Build().Str("hostFrom", from).Errorf("bundle: --hostFrom is auto, fetch or source")
	}
	built, err := buildHost(ctx, boxerDir, mainDir)
	if err != nil {
		return
	}
	if got, dErr := fileSha256(built); dErr == nil && got != sum.sha256 {
		log.Warn().Str("built", got).Str("recorded", sum.sha256).
			Msg("bundle: the browser host built from this tree differs from browserhost.sum; after changing its sources, refresh the file with `hostdigest --write`")
	}
	return copyFile(built, dst)
}

// buildHost builds the browser host from the boxer module's sources and
// returns the built file. Inside boxer it keeps the script's own target
// directory; from another module boxer's directory is the read-only module
// cache, so the build goes to the user's cache. A target directory the caller
// set in IMZERO2_BROWSER_TARGET_DIR wins over both.
func buildHost(ctx context.Context, boxerDir string, mainDir string) (path string, err error) {
	script := filepath.Join(boxerDir, "rust", "imzero2", "build_rust_browser.sh")
	targetDir := filepath.Join(boxerDir, "rust", "imzero2", "target", "browser")
	env := os.Environ() //boxer:lint disable=CS011 reason="forwards the ambient process environment into the cargo build of the browser host"
	if d := BrowserTargetDir.Get(); d != "" {
		targetDir = d
	} else if filepath.Clean(boxerDir) != filepath.Clean(mainDir) {
		cache, cErr := os.UserCacheDir()
		if cErr != nil {
			return "", eh.Errorf("bundle: no cache directory for the Rust build: %w", cErr)
		}
		targetDir = filepath.Join(cache, "boxer", "tabhost", "rust-target")
		env = append(env, "IMZERO2_BROWSER_TARGET_DIR="+targetDir)
	}
	cmd, err := extbin.Bash.Command(ctx, extbin.Opts{Env: env}, script)
	if err != nil {
		return "", eh.Errorf("bundle: bash: %w", err)
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	log.Info().Str("targetDir", targetDir).Msg("bundle: the Rust browser host (wasm32 cdylib), from source")
	if err = cmd.Run(); err != nil {
		return "", eh.Errorf("bundle: build the browser host (or pass --host): %w", err)
	}
	return filepath.Join(targetDir, "wasm32-unknown-unknown", "release", "imzero2_browser.wasm"), nil
}

// maxHostBytes bounds a fetched host; the real one is about 8 MB.
const maxHostBytes = 64 << 20

// fetchHost places the host with digest sha at dst: from cacheDir when a file
// there still matches, else from base+sha+".wasm", checked and then cached.
func fetchHost(ctx context.Context, base string, sha string, cacheDir string, dst string) (err error) {
	cached := filepath.Join(cacheDir, sha+".wasm")
	if got, cErr := fileSha256(cached); cErr == nil && got == sha {
		log.Info().Str("sha256", sha).Msg("bundle: the Rust browser host, from the cache")
		return copyFile(cached, dst)
	}
	url := strings.TrimSuffix(base, "/") + "/" + sha + ".wasm"
	log.Info().Str("url", url).Msg("bundle: the Rust browser host, fetched by digest")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return eb.Build().Str("url", url).Errorf("bundle: fetch the browser host: %w", err)
	}
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req) //nolint:gosec // the URL is the configured base plus a hex digest
	if err != nil {
		return eb.Build().Str("url", url).Errorf("bundle: fetch the browser host: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return eb.Build().Str("url", url).Int("status", resp.StatusCode).Errorf("bundle: fetch the browser host: not published")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHostBytes+1))
	if err != nil {
		return eb.Build().Str("url", url).Errorf("bundle: fetch the browser host: %w", err)
	}
	if len(body) > maxHostBytes {
		return eb.Build().Str("url", url).Errorf("bundle: fetch the browser host: larger than any host")
	}
	h := sha256.Sum256(body)
	if got := hex.EncodeToString(h[:]); got != sha {
		return eb.Build().Str("url", url).Str("got", got).Str("want", sha).Errorf("bundle: the fetched browser host does not match its digest")
	}
	if mErr := os.MkdirAll(cacheDir, 0o755); mErr == nil {
		if f, tmpErr := os.CreateTemp(cacheDir, "."+sha+".wasm.*"); tmpErr == nil {
			tmpName := f.Name()
			if _, wErr := f.Write(body); wErr == nil && f.Chmod(0o644) == nil && f.Close() == nil {
				_ = os.Rename(tmpName, cached)
			} else {
				_ = f.Close()
				_ = os.Remove(tmpName)
			}
		}
	}
	return os.WriteFile(dst, body, 0o644)
}

// fileSha256 is the hex SHA-256 of a file's contents.
func fileSha256(path string) (sum string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// placeFonts copies the five faces from dir, or else the ones the variables
// pin and fontconfig finds, with the icon font from boxerDir. An explicit
// --fonts path that does not exist or is not a directory is an error; a
// missing individual slot is left to egui's default and logged.
func placeFonts(ctx context.Context, dir string, boxerDir string, dst string) (err error) {
	paths := make([]string, len(fontSlots))
	if dir != "" {
		st, statErr := os.Stat(dir)
		if statErr != nil {
			return eb.Build().Str("fonts", dir).Errorf("bundle: fonts directory: %w", statErr)
		}
		if !st.IsDir() {
			return eb.Build().Str("fonts", dir).Errorf("bundle: --fonts is not a directory")
		}
		for i, slot := range fontSlots {
			paths[i] = filepath.Join(dir, slot+".ttf")
		}
	} else {
		found, _ := fontresolve.Resolver{Fontconfig: fontresolve.Fontconfig{Ctx: ctx}}.Resolve()
		resolved := []string{found.Main, found.Mono, filepath.Join(boxerDir, "rust", "imzero2", "assets", "fonts", "phosphor", "Phosphor.ttf"), found.Fallback, found.Bold}
		for i, v := range fontSlotVars {
			if paths[i] = v.Get(); paths[i] == "" {
				paths[i] = resolved[i]
			}
		}
	}
	for i, slot := range fontSlots {
		if paths[i] == "" {
			log.Warn().Str("slot", slot).Msg("bundle: no font; egui's default face")
			continue
		}
		if err := copyFile(paths[i], filepath.Join(dst, slot+".ttf")); err != nil {
			log.Warn().Err(err).Str("slot", slot).Msg("bundle: font not copied; egui's default face")
		}
	}
	return nil
}

// hasVar reports whether env sets name to a non-empty value. GOTOOLCHAIN is
// the go command's own variable, not a boxer setting: a toolchain the caller
// chose is honoured, as go-build-env.sh does, by looking at what is forwarded.
func hasVar(env []string, name string) (yes bool) {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok && v != "" {
			yes = true
		}
	}
	return
}

// readTags is the module's ./tags, newline-stripped, as go-build-env.sh reads
// it; empty when the module has none.
func readTags(dir string) (tags string) {
	b, err := os.ReadFile(filepath.Join(dir, "tags"))
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(strings.TrimSpace(string(b)), "\n", "")
}

// wasmTags is the module's tags for a wasm build: its own, and `noasm`. Some
// dependencies select their pure-Go kernels by that tag and by nothing else,
// so on an architecture they carry no assembly for, leaving it out links
// neither implementation. arrow-go's `arrow/math` is the recorded case: its
// function table stays nil and the first call panics (ADR-0078, Update
// 2026-08-29).
func wasmTags(dir string) (tags string) {
	tags = readTags(dir)
	if tags == "" {
		return "noasm"
	}
	return tags + ",noasm"
}

// goModVersion is the `go` directive of the module's go.mod.
func goModVersion(dir string) (v string) {
	f, err := os.Open(filepath.Join(dir, "go.mod"))
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if fields := strings.Fields(sc.Text()); len(fields) == 2 && fields[0] == "go" {
			return fields[1]
		}
	}
	return ""
}

// copyFile copies src to dst through a temporary file beside dst, renamed into
// place. dst is never truncated before src is read, so naming the same file
// twice — `bundle --host` pointed at the host already in the output directory
// — leaves it as it was, and an interrupted copy leaves no partial file.
func copyFile(src string, dst string) (err error) {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return eb.Build().Str("src", src).Errorf("bundle: copy: %w", err)
	}
	if dstInfo, statErr := os.Stat(dst); statErr == nil && os.SameFile(srcInfo, dstInfo) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return eb.Build().Str("src", src).Errorf("bundle: copy: %w", err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.CreateTemp(filepath.Dir(dst), "."+filepath.Base(dst)+".*")
	if err != nil {
		return eb.Build().Str("dst", dst).Errorf("bundle: copy: %w", err)
	}
	tmp := out.Name()
	defer func() {
		if err != nil {
			_ = os.Remove(tmp)
		}
	}()
	if _, err = io.Copy(out, in); err != nil {
		_ = out.Close()
		return eb.Build().Str("dst", dst).Errorf("bundle: copy: %w", err)
	}
	if err = out.Chmod(0o644); err != nil {
		_ = out.Close()
		return eb.Build().Str("dst", dst).Errorf("bundle: copy: %w", err)
	}
	if err = out.Close(); err != nil {
		return eb.Build().Str("dst", dst).Errorf("bundle: copy: %w", err)
	}
	if err = os.Rename(tmp, dst); err != nil {
		return eb.Build().Str("dst", dst).Errorf("bundle: copy: %w", err)
	}
	return nil
}
