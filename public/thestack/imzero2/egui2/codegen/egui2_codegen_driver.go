package codegen

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/golangci/gofmt"
	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/code/synthesis/golang"
	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/functional"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/vcs"
	"github.com/stergiotis/boxer/public/thestack/fffi2/compiletime/docgen"
	"github.com/stergiotis/boxer/public/thestack/fffi2/compiletime/goserver"
	"github.com/stergiotis/boxer/public/thestack/fffi2/compiletime/rustclient"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/definition"
	"github.com/stergiotis/boxer/public/unsafeperf"
)

var CodeGeneratorName = "TheStack (" + vcs.ModuleInfo() + ")"

var egui2ValidateOptions = []ir.ValidateOption{
	ir.RequireProceduralEffects(),
	ir.WithReservedNodeNames("EndFrame"),
}

func egui2GoServerConfig() goserver.Config {
	return goserver.Config{
		ArgAdapters: map[ir.ArgAnnotation]goserver.ArgAdapter{
			"color": {
				GoType:  "color.Color",
				Imports: []string{"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"},
				PutPlain: func(builderVar, argVar string) string {
					return "color.PutAsU32(" + builderVar + ", " + argVar + ")"
				},
				PutEval: func(builderVar, argVar string) string {
					return "PutColorAsRetainedColor32(" + builderVar + ", " + argVar + ")"
				},
			},
			"colors": {
				GoType:  "color.Colors",
				Imports: []string{"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"},
				PutPlain: func(builderVar, argVar string) string {
					return "color.PutColorsSlice(" + builderVar + ", " + argVar + ")"
				},
			},
		},
		ValidateOptions: egui2ValidateOptions,
	}
}

func egui2RustClientConfig() rustclient.Config {
	return rustclient.Config{
		EnumPrelude:          "use crate::imzero2::fenums;\n",
		FuncProcIdOffsetExpr: "fenums::FUNC_PROC_ID_OFFSET",
		TransferRegisters: map[string]string{
			"atoms":           "std::mem::take(&mut self.r0_atoms)\n",
			"widget_text":     "std::mem::take(&mut self.r1_widget_text)\n",
			"color32":         "self.r11_color32\n",
			"code_view_job":   "std::mem::take(&mut self.r12_code_view_job)\n",
			"styled_sections": "std::mem::take(&mut self.r24_styled_sections)\n",
		},
		InnerContextDecl:    "let u2 : &mut Option<&mut egui::Ui> = &mut None;",
		EnablePuffinScopes:  true,
		ReservedFuncProcIds: []string{"EndFrame"},
		ValidateOptions:     egui2ValidateOptions,
	}
}

func writeFileFormated(path string, code string) (err error) {
	var formatted []byte
	formatted, err = gofmt.Source(path, unsafeperf.UnsafeStringToBytes(code), gofmt.Options{
		NeedSimplify: false,
		RewriteRules: nil,
	})
	if err != nil {
		err = eb.Build().Str("path", path).Errorf("unable to format generated go source: %w", err)
		return
	}
	err = os.WriteFile(path, formatted, 0o644)
	if err != nil {
		err = eh.Errorf("unable to write go source code: %w", err)
		return
	}
	return
}

func GenerateGoFiles(packageName string, basePath string) (err error) {
	defs := definition.Definitions()
	if err = definition.CheckEffects(defs); err != nil {
		return
	}
	buf1 := bytes.NewBuffer(nil)
	buf2 := bytes.NewBuffer(nil)
	buf3 := bytes.NewBuffer(nil)
	buf4 := bytes.NewBuffer(nil)
	buf5 := bytes.NewBuffer(nil)
	p := "package " + packageName + "\n\n"
	for _, w := range []*bytes.Buffer{buf1, buf2, buf3, buf4, buf5} {
		_, err = golang.AddCodeGenComment(w, CodeGeneratorName)
		if err != nil {
			return
		}
		_, err = w.WriteString(p)
		if err != nil {
			return
		}
	}
	wh := goserver.WriterHolder{
		FactoryWriter: buf1,
		MethodWriter:  buf2,
		EnumWriter:    buf3,
		TypeWriter:    buf4,
		FetcherWriter: buf5,
	}
	err = goserver.GenerateCode(wh, defs, egui2GoServerConfig())
	if err != nil {
		return
	}

	for path, c := range functional.MakeIter2FromAlternatedValue(
		"factories.out.go", buf1.String(),
		"methods.out.go", buf2.String(),
		"enums.out.go", buf3.String(),
		"types.out.go", buf4.String(),
		"fetchers.out.go", buf5.String(),
	) {
		err = writeFileFormated(filepath.Join(basePath, path), c)
		if err != nil {
			return
		}
	}
	return
}
func overwriteCodeAtMarker(candidateFiles []string, marker string, content string) (foundFile string, err error) {
	const whitespace = "\n \t\r"
	prolog := "/*--------------------- " + marker + " -----------------------*/"
	epilog := "/*===================== " + marker + " =======================*/"
	var a, b string
	for _, c := range candidateFiles {
		var rs []byte
		rs, err = os.ReadFile(c)
		if err != nil {
			err = eb.Build().Str("path", c).Errorf("unable to read rust file: %w", err)
			return
		}
		var found bool
		a, b, found = strings.Cut(unsafeperf.UnsafeBytesToString(rs), marker)
		if found {
			foundFile = c
			break
		}
	}

	if foundFile == "" {
		err = eb.Build().Str("marker", marker).Int("candidates", len(candidateFiles)).Errorf("code-generation marker not found in any candidate file")
		return
	}

	var after string
	lastidx := strings.LastIndex(b, epilog)
	if lastidx >= 0 {
		after = b[lastidx+len(epilog):]
	} else {
		after = b
	}

	var out strings.Builder
	out.Grow(len(a) + len(content) + len(after) + len(marker) + len(prolog) + len(epilog) + 16)
	for _, s := range []string{
		strings.TrimRight(a, whitespace),
		"\n",
		marker,
		"\n",
		prolog,
		"\n",
		content,
		"\n",
		epilog,
		"\n",
		strings.TrimLeft(after, whitespace),
	} {
		out.WriteString(s)
	}

	dir := filepath.Dir(foundFile)
	tmp, err := os.CreateTemp(dir, ".egui2gen-*.tmp")
	if err != nil {
		err = eb.Build().Str("path", foundFile).Errorf("unable to create temp file for rust output: %w", err)
		return
	}
	tmpPath := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err = tmp.WriteString(out.String()); err != nil {
		_ = tmp.Close()
		err = eb.Build().Str("path", foundFile).Errorf("unable to write rust temp file: %w", err)
		return
	}
	if err = tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		err = eb.Build().Str("path", foundFile).Errorf("unable to chmod rust temp file: %w", err)
		return
	}
	if err = tmp.Close(); err != nil {
		err = eb.Build().Str("path", foundFile).Errorf("unable to close rust temp file: %w", err)
		return
	}
	if err = os.Rename(tmpPath, foundFile); err != nil {
		err = eb.Build().Str("path", foundFile).Errorf("unable to atomically replace rust file: %w", err)
		return
	}
	cleanupTmp = false
	return
}

// rustfmtFile formats a single generated Rust file in place using the crate's
// PINNED toolchain, not whatever rustfmt happens to be the rustup default.
func rustfmtFile(available bool, path string) {
	if !available {
		return
	}
	absP, err := filepath.Abs(path)
	if err != nil {
		log.Warn().Err(err).Str("file", path).Msg("unable to absolutize rust file path for rustfmt, skipping format")
		return
	}
	buf := bytes.NewBuffer(nil)
	c, err := extbin.Rustfmt.Command(context.Background(), extbin.Opts{Dir: filepath.Dir(absP)}, absP)
	if err != nil {
		log.Warn().Err(err).Str("file", absP).Msg("unable to resolve rustfmt, skipping format")
		return
	}
	c.Stderr = buf
	if err = c.Run(); err != nil {
		log.Warn().Err(err).Str("file", absP).Str("stderr", buf.String()).Msg("unable to format rust file using rustfmt, ignoring")
	}
}

func GenerateRustFiles(ctx context.Context, basePath string) (err error) {
	dispatchBuf := bytes.NewBuffer(nil)
	enumBuf := bytes.NewBuffer(nil)
	for _, w := range []*bytes.Buffer{dispatchBuf, enumBuf} {
		_, err = golang.AddCodeGenComment(w, CodeGeneratorName)
		if err != nil {
			return
		}
	}
	wh := rustclient.WriterHolder{
		DispatchWriter: dispatchBuf,
		EnumWriter:     enumBuf,
	}

	defs := definition.Definitions()
	err = definition.CheckEffects(defs)
	if err != nil {
		return
	}
	err = rustclient.GenerateCode(wh, defs, egui2RustClientConfig())
	if err != nil {
		return
	}
	err = os.WriteFile(filepath.Join(basePath, "enums_out.rs"), enumBuf.Bytes(), 0o644)
	if err != nil {
		return
	}

	var candidates []string
	candidates, err = filepath.Glob(filepath.Join(basePath, "*.rs"))
	if err != nil {
		err = eb.Build().Str("basePath", basePath).Errorf("unable to glob rust files: %w", err)
		return
	}
	rustfmtAvailable := true
	if _, lookErr := extbin.Rustfmt.Command(ctx, extbin.Opts{}); lookErr != nil {
		log.Warn().Msg("rustfmt not found in path, generated files will not be reformatted")
		rustfmtAvailable = false
	}
	rustfmtFile(rustfmtAvailable, filepath.Join(basePath, "enums_out.rs"))
	for marker, content := range functional.MakeIter2FromAlternatedValue("//IMZERO2_INCLUDE_FFFI_DISPATCH_OUT", dispatchBuf.String()) {
		var p string
		p, err = overwriteCodeAtMarker(candidates, marker, content)
		if err != nil {
			err = eh.Errorf("unable to insert code at marker: %w", err)
			return
		}
		log.Info().Int("lines", strings.Count(content, "\n")).Str("marker", marker).Str("path", p).Msg("inserted code at marker")
		rustfmtFile(rustfmtAvailable, p)
	}

	return
}

func GenerateDocFile(outputPath string) (err error) {
	defs := definition.Definitions()
	if err = definition.CheckEffects(defs); err != nil {
		return
	}
	buf := bytes.NewBuffer(nil)
	err = docgen.GenerateDoc(buf, defs)
	if err != nil {
		return
	}
	err = os.WriteFile(outputPath, buf.Bytes(), 0o644)
	if err != nil {
		err = eh.Errorf("unable to write doc file: %w", err)
		return
	}
	return
}
