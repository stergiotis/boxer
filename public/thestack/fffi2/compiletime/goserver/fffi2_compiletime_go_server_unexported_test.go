package goserver

import (
	"bytes"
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

type testBuffers struct {
	method, factory, fetcher, enum, typ bytes.Buffer
}

func (b *testBuffers) holder() WriterHolder {
	return WriterHolder{
		MethodWriter:  &b.method,
		FactoryWriter: &b.factory,
		FetcherWriter: &b.fetcher,
		EnumWriter:    &b.enum,
		TypeWriter:    &b.typ,
	}
}

// TestUnexportedMethodEmitsLowerCamel guards MethodBuilder.Unexported(): a
// flagged method emits an unexported Go receiver method while its opcode enum
// reference stays UpperCamel so the wire format and client dispatch agree.
func TestUnexportedMethodEmitsLowerCamel(t *testing.T) {
	mb := idl.NewMethodBuilder()
	mb.BeginMethod(nm("plainMethod")).Arg(nm("val"), ctabb.S).EndMethod()
	mb.BeginMethod(nm("hiddenMethod")).Unexported().Arg(nm("val"), ctabb.S).EndMethod()

	factory := idl.NewBuilderFactoryNode(nm("richDemo")).
		WithSettingImmediate(true).
		WithReturnType(ir.NewConcreteType("richDemo")).
		AddMethods(mb.Build()...).
		Build()

	var bufs testBuffers
	if err := GenerateCode(bufs.holder(), []ir.NodeI{factory}, Config{}); err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	code := bufs.method.String()

	if !strings.Contains(code, "func (inst RichDemoFluid) PlainMethod(") {
		t.Errorf("expected exported PlainMethod receiver, not found in:\n%s", code)
	}
	if !strings.Contains(code, "func (inst RichDemoFluid) hiddenMethod(") {
		t.Errorf("expected UNEXPORTED hiddenMethod receiver, not found in:\n%s", code)
	}
	if strings.Contains(code, "func (inst RichDemoFluid) HiddenMethod(") {
		t.Errorf("flagged method leaked an exported HiddenMethod receiver:\n%s", code)
	}
	if !strings.Contains(code, "RichDemoMethodIdHiddenMethod") {
		t.Errorf("expected UpperCamel opcode enum RichDemoMethodIdHiddenMethod, not found in:\n%s", code)
	}
}

func TestPerWriterImports_OnlyNeededPackagesEmitted(t *testing.T) {
	// Factory with non-scalar plain arg -> FactoryWriter needs fffi2/runtime,
	// MethodWriter does NOT need fffi2/runtime or typed (only Immediate, no methods).
	// Scalar-only fetcher -> FetcherWriter must NOT import "iter".
	factory := idl.NewBuilderFactoryNode(nm("plotLine")).
		WithSettingImmediate(true).
		AddArguments(idl.NewArgumentsBuilder().PlainArg(nm("xs"), ctabb.F64h).Build()).
		Build()
	fetcher := idl.NewFetcherNode(nm("getCount")).
		AddReturnValue(nm("count"), ctabb.U32).
		Build()

	var bufs testBuffers
	if err := GenerateCode(bufs.holder(), []ir.NodeI{factory, fetcher}, Config{}); err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	if !strings.Contains(bufs.factory.String(), `"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"`) {
		t.Errorf("FactoryWriter missing runtime import for slice plain arg:\n%s", bufs.factory.String())
	}
	if strings.Contains(bufs.method.String(), `"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"`) {
		t.Errorf("MethodWriter unexpectedly imported runtime:\n%s", bufs.method.String())
	}
	if strings.Contains(bufs.method.String(), `"github.com/stergiotis/boxer/public/thestack/fffi2/typed"`) {
		t.Errorf("MethodWriter unexpectedly imported typed for Immediate-only zero-method factory:\n%s", bufs.method.String())
	}
	if strings.Contains(bufs.fetcher.String(), `"iter"`) {
		t.Errorf("FetcherWriter unexpectedly imported iter for scalar-only fetcher:\n%s", bufs.fetcher.String())
	}
	// Zero-method factory must NOT emit unused PlotLineMethodIdE type.
	if strings.Contains(bufs.typ.String(), "PlotLineMethodIdE") {
		t.Errorf("TypeWriter emitted unused MethodIdE for zero-method factory:\n%s", bufs.typ.String())
	}
}

func TestFetcherSliceReturnImportsIter(t *testing.T) {
	fetcher := idl.NewFetcherNode(nm("getItems")).
		AddReturnValue(nm("items"), ctabb.U32h).
		Build()

	var bufs testBuffers
	if err := GenerateCode(bufs.holder(), []ir.NodeI{fetcher}, Config{}); err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	if !strings.Contains(bufs.fetcher.String(), `"iter"`) {
		t.Errorf("FetcherWriter missing iter import for slice return:\n%s", bufs.fetcher.String())
	}
}

func TestMethodOnlyEvaluatedArgTypeIsEmittedInTypeWriter(t *testing.T) {
	onlyInMethod := ir.NewAbstractType(nm("methodOnlyWidget"))
	mb := idl.NewMethodBuilder()
	mb.BeginMethod(nm("withChild")).EvaluatedArg(nm("child"), onlyInMethod).EndMethod()

	factory := idl.NewBuilderFactoryNode(nm("container")).
		WithSettingImmediate(true).
		AddMethods(mb.Build()...).
		Build()

	var bufs testBuffers
	if err := GenerateCode(bufs.holder(), []ir.NodeI{factory}, Config{}); err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	if !strings.Contains(bufs.typ.String(), "type MethodOnlyWidgetI interface") {
		t.Errorf("TypeWriter missing method-only evaluated type:\n%s", bufs.typ.String())
	}
	if !strings.Contains(bufs.method.String(), `"github.com/stergiotis/boxer/public/thestack/fffi2/typed"`) {
		t.Errorf("MethodWriter missing typed import for evaluated method arg:\n%s", bufs.method.String())
	}
}

func TestArgAdapter_CustomAnnotationAndMissingAdapterError(t *testing.T) {
	factory := idl.NewBuilderFactoryNode(nm("tinted")).
		WithSettingImmediate(true).
		AddArguments(idl.NewArgumentsBuilder().PlainArg(nm("tint"), ctabb.U32).Annotate("my_color").Build()).
		Build()

	// Without adapter -> error.
	var bufs testBuffers
	if err := GenerateCode(bufs.holder(), []ir.NodeI{factory}, Config{}); err == nil {
		t.Fatal("expected error when annotation has no configured ArgAdapter")
	}

	// With adapter -> emits custom type, import, and marshalling call ONLY in FactoryWriter.
	bufs = testBuffers{}
	cfg := Config{
		ArgAdapters: map[ir.ArgAnnotation]ArgAdapter{
			"my_color": {
				GoType:  "mycolor.RGBA",
				Imports: []string{"example.com/mycolor"},
				PutPlain: func(b, a string) string {
					return "mycolor.Put(" + b + ", " + a + ")"
				},
			},
		},
	}
	if err := GenerateCode(bufs.holder(), []ir.NodeI{factory}, cfg); err != nil {
		t.Fatalf("GenerateCode with adapter: %v", err)
	}
	if !strings.Contains(bufs.factory.String(), `"example.com/mycolor"`) {
		t.Errorf("FactoryWriter missing adapter import:\n%s", bufs.factory.String())
	}
	if !strings.Contains(bufs.factory.String(), "tint mycolor.RGBA") {
		t.Errorf("FactoryWriter missing adapted parameter type:\n%s", bufs.factory.String())
	}
	if !strings.Contains(bufs.factory.String(), "mycolor.Put(r, tint)") {
		t.Errorf("FactoryWriter missing adapted marshalling call:\n%s", bufs.factory.String())
	}
	if strings.Contains(bufs.method.String(), `"example.com/mycolor"`) {
		t.Errorf("MethodWriter should not import adapter used only by factory:\n%s", bufs.method.String())
	}
}

func TestBlockIterator_OneShotKeepIterAndCustomBlockEndFunc(t *testing.T) {
	factory := idl.NewBuilderFactoryNode(nm("panel")).
		WithSettingBlockIterator(true).
		Build()

	var bufs testBuffers
	cfg := Config{BlockEndFunc: "EndScope"}
	if err := GenerateCode(bufs.holder(), []ir.NodeI{factory}, cfg); err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}
	code := bufs.method.String()
	if !strings.Contains(code, "r.SendIntermediate()") {
		t.Errorf("KeepIter should call r.SendIntermediate() directly:\n%s", code)
	}
	if strings.Contains(code, "BuildRetained") {
		t.Errorf("KeepIter must not call BuildRetained:\n%s", code)
	}
	if !strings.Contains(code, "EndScope()") {
		t.Errorf("KeepIter should call custom BlockEndFunc EndScope():\n%s", code)
	}
}

func TestGenerateCode_RejectsInvalidIR(t *testing.T) {
	// Factory with no terminal mode enabled fails ir.Validate.
	bad := idl.NewBuilderFactoryNode(nm("deadNode")).Build()
	var bufs testBuffers
	if err := GenerateCode(bufs.holder(), []ir.NodeI{bad}, Config{}); err == nil {
		t.Fatal("expected GenerateCode to fail ir.Validate for factory with no terminal modes")
	}
}
