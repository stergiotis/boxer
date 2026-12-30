package rustclient

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir/idl"
)

func nm(s string) naming.StylableName {
	return naming.MustBeValidStylableName(s)
}

type failingWriter struct {
	failAfter int
	writes    int
}

func (f *failingWriter) Write(p []byte) (int, error) {
	f.writes++
	if f.writes > f.failAfter {
		return 0, errors.New("boom")
	}
	return len(p), nil
}

func TestGenerateCode_AllNodeKinds(t *testing.T) {
	widgetType := ir.NewAbstractType(nm("widgetText"))

	mb := idl.NewMethodBuilder()
	mb.BeginMethod(nm("withTitle")).
		Arg(nm("size"), ctabb.F32).
		EvaluatedArg(nm("title"), widgetType).
		EndMethod()

	factoryWithMethods := idl.NewBuilderFactoryNode(nm("panel")).
		WithIdentityId(true).
		WithSettingImmediate(true).
		WithEffect(ir.EffectHost).
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg(nm("width"), ctabb.F32).
			EvaluatedArg(nm("header"), widgetType).
			Build()).
		AddMethods(mb.Build()...).
		WithApplyCodeClientRust(&ir.StringVerbatimCode{VerbatimCode: "do_host_panel(w);"}).
		Build()

	zeroMethodFactory := idl.NewBuilderFactoryNode(nm("spacer")).
		WithSettingImmediate(true).
		WithApplyCodeClientRust(&ir.StringVerbatimCode{VerbatimCode: "do_spacer(w);"}).
		Build()

	deferredFactory := idl.NewBuilderFactoryNode(nm("grid")).
		WithSettingImmediate(true).
		WithDeferredBlockMap("cells", ctabb.U64, ctabb.U32).
		WithApplyCodeClientRust(&ir.StringVerbatimCode{VerbatimCode: "read_cells();"}).
		Build()

	proc := idl.NewProceduralNode(nm("openUrl")).
		WithEffect(ir.EffectHost).
		AddArguments(idl.NewArgumentsBuilder().PlainArg(nm("url"), ctabb.S).Build()).
		WithApplyCodeClientRust(&ir.StringVerbatimCode{VerbatimCode: "open_url(url);"}).
		Build()

	fetcher := idl.NewFetcherNode(nm("fetchState")).
		AddReturnValue(nm("ok"), ctabb.B).
		WithApplyCodeClientRust(&ir.StringVerbatimCode{VerbatimCode: "self.io.write_plain_b(true)?;"}).
		Build()

	nodes := []ir.NodeI{factoryWithMethods, zeroMethodFactory, deferredFactory, proc, fetcher}

	var dispatch, enums bytes.Buffer
	cfg := Config{
		EnumPrelude:          "use crate::my_enums;\n",
		FuncProcIdOffsetExpr: "my_enums::OFFSET",
		TransferRegisters: map[string]string{
			"widget_text": "std::mem::take(&mut self.reg_text)",
		},
		InnerContextDecl:   "let u2: &mut Option<&mut MyUi> = &mut None;",
		EnablePuffinScopes: true,
	}

	if err := GenerateCode(WriterHolder{DispatchWriter: &dispatch, EnumWriter: &enums}, nodes, cfg); err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	enumStr := enums.String()
	dispStr := dispatch.String()

	// Enum prelude & offset (no `+ 0` on idx 0).
	if !strings.Contains(enumStr, "use crate::my_enums;\n") {
		t.Errorf("EnumWriter missing EnumPrelude:\n%s", enumStr)
	}
	if !strings.Contains(enumStr, "Panel = my_enums::OFFSET,") {
		t.Errorf("idx 0 should omit + 0:\n%s", enumStr)
	}
	if !strings.Contains(enumStr, "Spacer = my_enums::OFFSET + 1,") {
		t.Errorf("idx 1 should have + 1:\n%s", enumStr)
	}
	// Fingerprint matches ir.Fingerprint(nodes).
	wantFP := fmt.Sprintf("pub const IDL_FINGERPRINT: u64 = 0x%016x;", ir.Fingerprint(nodes))
	if !strings.Contains(enumStr, wantFP) {
		t.Errorf("missing expected fingerprint %q in:\n%s", wantFP, enumStr)
	}
	// Method enum emitted for factory with methods, omitted for zero-method factory.
	if !strings.Contains(enumStr, "pub enum PanelBuilderMethodId") {
		t.Errorf("expected PanelBuilderMethodId in:\n%s", enumStr)
	}
	if strings.Contains(enumStr, "SpacerBuilderMethodId") {
		t.Errorf("zero-method factory should not emit SpacerBuilderMethodId:\n%s", enumStr)
	}

	// Default constructor uses UiArg (u), not undefined v, and includes evaluated args.
	if !strings.Contains(dispStr, "self.construct_panel(c,u,f,i,width,header);") {
		t.Errorf("default construct_panel missing expected args in:\n%s", dispStr)
	}
	// Default method call includes both plain and evaluated args.
	if !strings.Contains(dispStr, "w = w.with_title(size, title);") {
		t.Errorf("default method call missing plain+evaluated args in:\n%s", dispStr)
	}
	// Transfer register + inner context declaration emitted.
	if !strings.Contains(dispStr, "std::mem::take(&mut self.reg_text)") {
		t.Errorf("missing transfer register expression in:\n%s", dispStr)
	}
	if !strings.Contains(dispStr, "let u2: &mut Option<&mut MyUi> = &mut None;") {
		t.Errorf("missing InnerContextDecl in:\n%s", dispStr)
	}
	// EffectHost guards emitted for host-effect factory, proc, and fetcher.
	if strings.Count(dispStr, "if !self.capture_replay {") != 3 {
		t.Errorf("expected 3 host-effect guards (panel, openUrl, fetchState), got %d:\n%s",
			strings.Count(dispStr, "if !self.capture_replay {"), dispStr)
	}
	// DeferredBlockMap places end_consume_message AFTER apply code.
	gridIdx := strings.Index(dispStr, "FuncProcId::Grid =>")
	applyIdx := strings.Index(dispStr[gridIdx:], "read_cells();")
	endIdx := strings.Index(dispStr[gridIdx:], "self.end_consume_message()?;")
	if gridIdx < 0 || applyIdx < 0 || endIdx < 0 || endIdx < applyIdx {
		t.Errorf("deferred block map must call end_consume_message AFTER apply code:\n%s", dispStr[gridIdx:])
	}
	// Puffin scopes enabled.
	if !strings.Contains(dispStr, `puffin::profile_scope!("match FuncProcId::Panel");`) {
		t.Errorf("expected puffin scope when EnablePuffinScopes=true:\n%s", dispStr)
	}
}

func TestGenerateCode_PuffinDisabledByDefault(t *testing.T) {
	proc := idl.NewProceduralNode(nm("ping")).Build()
	var dispatch, enums bytes.Buffer
	if err := GenerateCode(WriterHolder{DispatchWriter: &dispatch, EnumWriter: &enums}, []ir.NodeI{proc}, Config{}); err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	if strings.Contains(dispatch.String(), "puffin") {
		t.Errorf("puffin scope should not be emitted when EnablePuffinScopes=false:\n%s", dispatch.String())
	}
	// Default offset "0" emits plain integers without `+ 0`.
	if !strings.Contains(enums.String(), "Ping = 0,") {
		t.Errorf("default offset should emit Ping = 0,:\n%s", enums.String())
	}
}

func TestGenerateCode_UnknownTransferRegisterReturnsError(t *testing.T) {
	unknown := ir.NewAbstractType(nm("mystery"))
	proc := idl.NewProceduralNode(nm("useMystery")).
		AddArguments(idl.NewArgumentsBuilder().EvaluatedArg(nm("arg"), unknown).Build()).
		Build()

	var dispatch, enums bytes.Buffer
	err := GenerateCode(WriterHolder{DispatchWriter: &dispatch, EnumWriter: &enums}, []ir.NodeI{proc}, Config{})
	if err == nil {
		t.Fatal("expected error for unconfigured transfer register")
	}
	if !strings.Contains(err.Error(), "unable to resolve transfer register") {
		t.Errorf("unexpected error text: %v", err)
	}
}

func TestGenerateCode_RejectsInvalidIR(t *testing.T) {
	bad := idl.NewBuilderFactoryNode(nm("noMode")).Build()
	var dispatch, enums bytes.Buffer
	if err := GenerateCode(WriterHolder{DispatchWriter: &dispatch, EnumWriter: &enums}, []ir.NodeI{bad}, Config{}); err == nil {
		t.Fatal("expected GenerateCode to fail ir.Validate")
	}
}

func TestGenerateCode_PropagatesFinalWriteError(t *testing.T) {
	proc := idl.NewProceduralNode(nm("ping")).Build()
	// Count how many writes DispatchWriter gets on success, then fail on the last write (the closing _ => arm).
	var okDisp, okEnum bytes.Buffer
	if err := GenerateCode(WriterHolder{DispatchWriter: &okDisp, EnumWriter: &okEnum}, []ir.NodeI{proc}, Config{}); err != nil {
		t.Fatalf("baseline GenerateCode failed: %v", err)
	}
	fw := &failingWriter{failAfter: 4} // fails during or at closing arm
	var enum2 bytes.Buffer
	if err := GenerateCode(WriterHolder{DispatchWriter: fw, EnumWriter: &enum2}, []ir.NodeI{proc}, Config{}); err == nil {
		t.Fatal("expected error from failing DispatchWriter")
	}
}
