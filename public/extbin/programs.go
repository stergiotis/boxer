package extbin

// This file is the manifest of external programs boxer is wired to invoke. It
// is deliberately the one place to look — or to grep — when auditing the
// toolkit's host-binary surface. Adding a program means adding a declaration
// here (or, for a caller-supplied path, a [Local] declaration in the consuming
// package); the CS012 codelint rule prevents reaching for os/exec directly.
//
// OverrideEnv is populated only where a path override is already a real need;
// the field is the airgap/hermetic hook and can be added per program later
// without touching call sites. Each override variable is declared here
// through the env registry (ADR-0009), beside the program that honours it.

import (
	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/db/clickhouse/chversion"
)

// The path overrides of the programs below: empty keeps the PATH lookup.
var (
	ClickHouseLocalBin = env.NewPath(env.Spec{
		Name:        "BOXER_CLICKHOUSE_LOCAL",
		Description: "explicit path to the clickhouse binary `clickhouse local` runs; empty uses the PATH lookup",
		Category:    env.CategorySystem,
	})
	// FfmpegBin is also read by the Rust client's headless encoder and lane
	// probe, so one airgap setting points every ffmpeg spawn at one build.
	FfmpegBin = env.NewPath(env.Spec{
		Name:        "IMZERO2_FFMPEG_BIN",
		Description: "explicit path to the ffmpeg binary the headless encoder, the lane probe, the audio decoder and the remote viewer spawn; empty uses the PATH lookup",
		Category:    env.CategorySystem,
	})
	FfprobeBin = env.NewPath(env.Spec{
		Name:        "BOXER_FFPROBE_BIN",
		Description: "explicit path to the ffprobe binary the audio decoder spawns; empty uses the PATH lookup",
		Category:    env.CategorySystem,
	})
	RcloneBin = env.NewPath(env.Spec{
		Name:        "BOXER_RCLONE",
		Description: "explicit path to the rclone binary the lading store's SFTP seam spawns; empty uses the PATH lookup",
		Category:    env.CategorySystem,
	})
	SshBin = env.NewPath(env.Spec{
		Name:        "BOXER_SSH_BIN",
		Description: "explicit path to the ssh client the host opens connections to other machines with; empty uses the PATH lookup",
		Category:    env.CategorySystem,
	})
	TinyGoBin = env.NewPath(env.Spec{
		Name:        "BOXER_TINYGO",
		Description: "explicit path to the tinygo binary the WASM survey probes are compiled with; the airgap bundle points it at its pinned distribution; empty uses the PATH lookup",
		Category:    env.CategorySystem,
	})
)

// Go toolchain.
var (
	// Go is the `go` binary itself (`go env`, `go build`). Reproducibility
	// comes from the go.mod toolchain directive + GOTOOLCHAIN.
	// It keeps every Sensitive variable: `go run` and `go test` run boxer
	// code that reads the same secrets this process does.
	Go = Declare(Program{
		Name:                "go",
		Kind:                GoToolchain,
		InstallHint:         "the Go toolchain (https://go.dev/dl)",
		InheritAllSensitive: true,
	})

	// SCC is the scc code-counter, pinned in go.mod's tool block and invoked as
	// `go tool scc`, falling back to an `scc` on PATH.
	SCC = Declare(Program{
		Name:        "scc",
		Kind:        GoTool,
		Module:      "github.com/boyter/scc/v3",
		InstallHint: "run via `go tool scc`, or install scc on PATH (https://github.com/boyter/scc)",
	})
)

// Version control.
var (
	// Git backs the governance tooling (repo, doclint) and repo
	// introspection (scctree).
	Git = Declare(Program{
		Name:        "git",
		Kind:        Host,
		InstallHint: "install git (https://git-scm.com)",
	})

	// Pijul backs the pushout pijul adapter.
	Pijul = Declare(Program{
		Name:        "pijul",
		Kind:        Host,
		InstallHint: "https://pijul.org/manual/installation.html",
	})
)

// Data / query engines.
var (
	// ClickHouseLocal runs one-shot SQL over local files (adr query, recordstore
	// exec, the chlocalpool worker, mine-trends). Callers with a configured
	// binary path pass it via [Opts].Path — which names the `clickhouse` binary,
	// not a subcommand-specific one.
	//
	// It is declared as the multi-call `clickhouse local` rather than the
	// `clickhouse-local` alias: the packaged installs provide both, but the
	// self-extracting single-binary install (`curl https://clickhouse.com/ | sh`)
	// drops only `clickhouse`, so the subcommand form is the one that resolves
	// everywhere.
	ClickHouseLocal = Declare(Program{
		Name:        "clickhouse local",
		Argv:        []string{"clickhouse", "local"},
		Kind:        Host,
		OverrideEnv: ClickHouseLocalBin.Spec().Name,
		InstallHint: "https://clickhouse.com/docs/en/install",
		// `clickhouse local --version` prints a banner around the release.
		VersionProbe:    []string{"--version"},
		MinVersion:      chversion.Floor,
		MinVersionNeeds: chversion.FloorFeature,
	})
)

// Media.
var (
	// Ffmpeg decodes the compressed formats the audio subtree's native WAV
	// reader does not cover (ADR-0208 §SD5): decode.FfmpegSource streams
	// f32le frames out of it. It reuses IMZERO2_FFMPEG_BIN — the variable the
	// Rust client's headless encoder already honours — so one airgap setting
	// points every ffmpeg spawn in the toolkit at the same bundled build.
	// The viewer of a remote host decodes its video with it too, which needs
	// the ivf demuxer, the rawvideo encoder and a decoder for the lane's codec.
	Ffmpeg = Declare(Program{
		Name:        "ffmpeg",
		Kind:        Host,
		OverrideEnv: FfmpegBin.Spec().Name,
		InstallHint: "install ffmpeg (https://ffmpeg.org) or point IMZERO2_FFMPEG_BIN at a static build",
	})

	// Ffprobe reports a recording's sample rate, channel count and duration,
	// which is where decode gets the frame count the pcm.SourceI contract
	// requires up front (ADR-0208 §SD5). Its own variable rather than
	// IMZERO2_FFMPEG_BIN: the Rust client never spawns ffprobe, and the two
	// binaries are separate files even in one install.
	Ffprobe = Declare(Program{
		Name:        "ffprobe",
		Kind:        Host,
		OverrideEnv: FfprobeBin.Spec().Name,
		InstallHint: "install ffmpeg's ffprobe (https://ffmpeg.org) or point BOXER_FFPROBE_BIN at it",
	})
)

// Storage transports.
var (
	// Rclone is both halves of the lading store's SFTP-over-stdio seam
	// (ADR-0198 §SD9): it runs the head in place of ssh to reach the store,
	// and ladingremote.Serve spawns `rclone serve sftp --stdio` on the other
	// side to snapshot a remote. That second half is shipped code, not a test
	// fixture — this declaration is the resolution chokepoint for it, which is
	// what makes the spawn auditable from here rather than from a call site.
	Rclone = Declare(Program{
		Name:        "rclone",
		Kind:        Host,
		OverrideEnv: RcloneBin.Spec().Name,
		InstallHint: "https://rclone.org/install/",
	})
)

// Network.
var (
	// Ssh carries one connection per process to an address another machine can
	// reach (ADR-0447 §SD3). It is the installed client and not a library, so
	// that the person's SSH configuration, agent and jump hosts apply.
	Ssh = Declare(Program{
		Name:        "ssh",
		Kind:        Host,
		OverrideEnv: SshBin.Spec().Name,
		InstallHint: "install the OpenSSH client",
	})
)

// Language toolchains for code synthesis / analysis.
var (
	// TinyGo compiles the WASM survey probes. The airgap bundle ships a pinned
	// TinyGo distribution and points BOXER_TINYGO at it (ADR-0095), so an
	// offline target resolves the copy that was verified against the bundled Go
	// SDK rather than whatever PATH happens to offer.
	TinyGo = Declare(Program{
		Name:        "tinygo",
		Kind:        Host,
		OverrideEnv: TinyGoBin.Spec().Name,
		InstallHint: "https://tinygo.org/getting-started/install/",
	})

	// Rustfmt formats generated Rust (egui2 driver output).
	Rustfmt = Declare(Program{
		Name:        "rustfmt",
		Kind:        Host,
		InstallHint: "rustup component add rustfmt",
	})

	// Cargo drives Rust builds in the deploy showcase.
	Cargo = Declare(Program{
		Name:        "cargo",
		Kind:        Host,
		InstallHint: "install the Rust toolchain (https://rustup.rs)",
	})

	// Bash runs shell build steps in the deploy showcase and the tab bundler.
	Bash = Declare(Program{
		Name:        "bash",
		Kind:        Host,
		InstallHint: "install bash",
	})

	// WasmOpt shrinks the tab's Go module when installed; a bundle without it
	// keeps the unoptimised module (ADR-0278 SD4).
	WasmOpt = Declare(Program{
		Name:        "wasm-opt",
		Kind:        Host,
		InstallHint: "install binaryen",
	})
)

// Profiling wrappers for the imzero2 client (selected by BOXER_IMZERO_DEBUG_MODE).
var (
	Flamegraph = Declare(Program{
		Name:        "flamegraph",
		Kind:        Host,
		InstallHint: "cargo install flamegraph",
	})

	Valgrind = Declare(Program{
		Name:        "valgrind",
		Kind:        Host,
		InstallHint: "install valgrind (https://valgrind.org)",
	})

	Heaptrack = Declare(Program{
		Name:        "heaptrack",
		Kind:        Host,
		InstallHint: "install heaptrack",
	})
)

// System / desktop utilities.
var (
	// Restorecon relabels SELinux contexts during deploy.
	Restorecon = Declare(Program{
		Name:        "restorecon",
		Kind:        Host,
		InstallHint: "part of policycoreutils (SELinux)",
	})

	// FcMatch resolves a font file path via fontconfig for the imzero2 font
	// resolver and the deploy showcase.
	FcMatch = Declare(Program{
		Name:        "fc-match",
		Kind:        Host,
		InstallHint: "install fontconfig",
	})

	// FcQuery reads a font file's charset for the imzero2 font resolver.
	FcQuery = Declare(Program{
		Name:        "fc-query",
		Kind:        Host,
		InstallHint: "install fontconfig",
	})

	// Python3 runs the map scenes' tile stub server (scripts/dev/tile-stub-server.py),
	// which the imzero2 scene runner starts for a scene that names the
	// `tilestub` service (ADR-0248 §SD6).
	Python3 = Declare(Program{
		Name:        "python3",
		Kind:        Host,
		InstallHint: "install python 3; only map scenes need it",
	})

	// Systemctl restarts the service after an atomic deploy swap.
	Systemctl = Declare(Program{
		Name:        "systemctl",
		Kind:        Host,
		InstallHint: "systemd (systemctl) is required on the deploy host",
	})
)
