package goclient

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir/idl"
	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
)

func n(s string) naming.StylableName {
	return naming.MustBeValidStylableName(s)
}

func TestCanonicalTypeToReadExpr(t *testing.T) {
	tests := []struct {
		typ      canonicaltypes.PrimitiveAstNodeI
		expected string
	}{
		{ctabb.U8, "u.ReadUint8()"},
		{ctabb.U16, "u.ReadUint16()"},
		{ctabb.U32, "u.ReadUint32()"},
		{ctabb.U64, "u.ReadUint64()"},
		{ctabb.I8, "u.ReadInt8()"},
		{ctabb.I16, "u.ReadInt16()"},
		{ctabb.I32, "u.ReadInt32()"},
		{ctabb.I64, "u.ReadInt64()"},
		{ctabb.F32, "u.ReadFloat32()"},
		{ctabb.F64, "u.ReadFloat64()"},
		{ctabb.B, "u.ReadBool()"},
		{ctabb.S, "u.ReadString()"},
		{ctabb.U32h, "runtime.GetUint32SliceRetr[runtime.UnmarshallReaderI, uint32](u)"},
		{ctabb.F64h, "runtime.GetFloat64SliceRetr[runtime.UnmarshallReaderI, float64](u)"},
		{ctabb.Sh, "runtime.GetStringSliceRetr[runtime.UnmarshallReaderI, string](u)"},
		{ctabb.Bh, "runtime.GetBoolSliceRetr[runtime.UnmarshallReaderI, bool](u)"},
	}
	for _, tt := range tests {
		got, err := canonicalTypeToReadExpr(tt.typ)
		if err != nil {
			t.Errorf("canonicalTypeToReadExpr(%s): unexpected error: %v", tt.typ, err)
			continue
		}
		if got != tt.expected {
			t.Errorf("canonicalTypeToReadExpr(%s) = %q, want %q", tt.typ, got, tt.expected)
		}
	}
}

func TestGenerateCodeProcedure(t *testing.T) {
	proc := idl.NewProceduralNode(n("myProc")).
		WithIdentityId(true).
		WithEffect(ir.EffectHost).
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg(n("count"), ctabb.U32).
			PlainArg(n("name"), ctabb.S).
			PlainArg(n("vals"), ctabb.U32h).
			Build()).
		WithApplyCodeServerGo(&ir.StringVerbatimCode{VerbatimCode: "inst.onMyProc(id, count, name, vals)\n"}).
		Build()

	var enumBuf, dispatchBuf bytes.Buffer
	wh := WriterHolder{
		DispatchWriter: &dispatchBuf,
		EnumWriter:     &enumBuf,
	}
	if err := GenerateCode(wh, []ir.NodeI{proc}, Config{}); err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	enumCode := enumBuf.String()
	dispatchCode := dispatchBuf.String()

	if !strings.Contains(enumCode, "FuncProcIdMyProc") {
		t.Errorf("enum missing FuncProcIdMyProc:\n%s", enumCode)
	}
	wantFP := fmt.Sprintf("const IdlFingerprint uint64 = 0x%016x", ir.Fingerprint([]ir.NodeI{proc}))
	if !strings.Contains(enumCode, wantFP) {
		t.Errorf("enum missing IdlFingerprint %q:\n%s", wantFP, enumCode)
	}
	if !strings.Contains(dispatchCode, "u.ReadUint64()") {
		t.Errorf("dispatch missing identity read:\n%s", dispatchCode)
	}
	if !strings.Contains(dispatchCode, "u.ReadUint32()") {
		t.Errorf("dispatch missing uint32 read:\n%s", dispatchCode)
	}
	if !strings.Contains(dispatchCode, "u.ReadString()") {
		t.Errorf("dispatch missing string read:\n%s", dispatchCode)
	}
	if !strings.Contains(dispatchCode, "runtime.GetUint32SliceRetr[runtime.UnmarshallReaderI, uint32](u)") {
		t.Errorf("dispatch missing slice read:\n%s", dispatchCode)
	}
	if !strings.Contains(dispatchCode, "if !inst.captureReplay {") {
		t.Errorf("dispatch missing EffectHost guard:\n%s", dispatchCode)
	}
	if !strings.Contains(dispatchCode, "case FuncProcIdMyProc:") {
		t.Errorf("dispatch missing case clause:\n%s", dispatchCode)
	}
}

func TestGenerateCodeFactory(t *testing.T) {
	textType := ir.NewAbstractType(n("richText"))

	mb := idl.NewMethodBuilder()
	mb.BeginMethod(n("setWidth")).Arg(n("width"), ctabb.F32).EndMethod()
	mb.BeginMethod(n("setTitle")).EvaluatedArg(n("title"), textType).EndMethod()

	factory := idl.NewBuilderFactoryNode(n("myWidget")).
		WithIdentityId(true).
		WithSettingImmediate(true).
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg(n("label"), ctabb.S).
			EvaluatedArg(n("subtitle"), textType).
			Build()).
		AddMethods(mb.Build()...).
		Build()

	var enumBuf, dispatchBuf bytes.Buffer
	wh := WriterHolder{
		DispatchWriter: &dispatchBuf,
		EnumWriter:     &enumBuf,
	}
	cfg := Config{
		TransferRegisters: map[string]string{
			"rich_text": "inst.takeRichText()",
		},
	}
	if err := GenerateCode(wh, []ir.NodeI{factory}, cfg); err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	enumCode := enumBuf.String()
	dispatchCode := dispatchBuf.String()

	for _, want := range []string{
		"FuncProcIdMyWidget",
		"MyWidgetMethodIdBuild",
		"MyWidgetMethodIdSetWidth",
		"MyWidgetMethodIdSetTitle",
	} {
		if !strings.Contains(enumCode, want) {
			t.Errorf("enum missing %s:\n%s", want, enumCode)
		}
	}

	for _, want := range []string{
		"for {",
		"MyWidgetMethodIdBuild",
		"u.ReadFloat32()",
		"subtitle := inst.takeRichText()",
		"title := inst.takeRichText()",
		"inst.constructMyWidget(f, id, label, subtitle)",
		"w = w.SetTitle(title)",
	} {
		if !strings.Contains(dispatchCode, want) {
			t.Errorf("dispatch missing %q:\n%s", want, dispatchCode)
		}
	}
}

func TestGenerateCodeFetcher(t *testing.T) {
	fetcher := idl.NewFetcherNode(n("fetchState")).
		AddReturnValue(n("count"), ctabb.U32).
		AddReturnValue(n("total"), ctabb.U64).
		WithApplyCodeServerGo(&ir.StringVerbatimCode{VerbatimCode: "inst.replyState()\n"}).
		Build()

	var enumBuf, dispatchBuf bytes.Buffer
	wh := WriterHolder{
		DispatchWriter: &dispatchBuf,
		EnumWriter:     &enumBuf,
	}
	if err := GenerateCode(wh, []ir.NodeI{fetcher}, Config{}); err != nil {
		t.Fatalf("GenerateCode: %v", err)
	}

	enumCode := enumBuf.String()
	dispatchCode := dispatchBuf.String()

	if !strings.Contains(enumCode, "FuncProcIdFetchState") {
		t.Errorf("enum missing FuncProcIdFetchState:\n%s", enumCode)
	}
	if !strings.Contains(dispatchCode, "case FuncProcIdFetchState:") {
		t.Errorf("dispatch missing case clause:\n%s", dispatchCode)
	}
	if !strings.Contains(dispatchCode, "if !inst.captureReplay {") {
		t.Errorf("fetcher apply should be guarded by HostEffectsSuppressed:\n%s", dispatchCode)
	}
}

func TestGenerateCode_RejectsInvalidIRAndMissingTransferRegister(t *testing.T) {
	bad := idl.NewBuilderFactoryNode(n("dead")).Build()
	var e, d bytes.Buffer
	if err := GenerateCode(WriterHolder{DispatchWriter: &d, EnumWriter: &e}, []ir.NodeI{bad}, Config{}); err == nil {
		t.Fatal("expected ir.Validate error")
	}

	unknown := ir.NewAbstractType(n("missingReg"))
	proc := idl.NewProceduralNode(n("useUnknown")).
		AddArguments(idl.NewArgumentsBuilder().EvaluatedArg(n("val"), unknown).Build()).
		Build()
	e.Reset()
	d.Reset()
	if err := GenerateCode(WriterHolder{DispatchWriter: &d, EnumWriter: &e}, []ir.NodeI{proc}, Config{}); err == nil {
		t.Fatal("expected error when transfer register is missing")
	}
}

func TestWireRoundtripProcedure(t *testing.T) {
	var buf bytes.Buffer
	endianness := binary.LittleEndian
	m := runtime.NewMarshaller(&buf, endianness, func(err error) { t.Fatal(err) })

	const funcProcId uint32 = 42
	const id uint64 = 0xDEADBEEF
	const count uint32 = 123
	const name = "hello"

	m.WriteUint32(funcProcId)
	m.WriteUint64(id)
	m.WriteUint32(count)
	m.WriteString(name)

	u := runtime.NewUnmarshaller(&buf, endianness, func(err error) { t.Fatal(err) }, nil)

	if got := u.ReadUint32(); got != funcProcId {
		t.Errorf("FuncProcId = %d, want %d", got, funcProcId)
	}
	if got := u.ReadUint64(); got != id {
		t.Errorf("Id = %d, want %d", got, id)
	}
	if got := u.ReadUint32(); got != count {
		t.Errorf("count = %d, want %d", got, count)
	}
	if got := u.ReadString(); got != name {
		t.Errorf("name = %q, want %q", got, name)
	}
}

func TestWireRoundtripFactoryWithMethods(t *testing.T) {
	var buf bytes.Buffer
	endianness := binary.LittleEndian
	m := runtime.NewMarshaller(&buf, endianness, func(err error) { t.Fatal(err) })

	const funcProcId uint32 = 10
	const id uint64 = 0x1234
	const label = "test widget"
	const methodIdSetWidth uint32 = 1
	const methodIdSetHeight uint32 = 2
	const methodIdBuild uint32 = 0
	var width float32 = 3.14
	var height float32 = 2.71

	m.WriteUint32(funcProcId)
	m.WriteUint64(id)
	m.WriteString(label)
	m.WriteUint32(methodIdSetWidth)
	m.WriteFloat32(width)
	m.WriteUint32(methodIdSetHeight)
	m.WriteFloat32(height)
	m.WriteUint32(methodIdBuild)

	u := runtime.NewUnmarshaller(&buf, endianness, func(err error) { t.Fatal(err) }, nil)

	if got := u.ReadUint32(); got != funcProcId {
		t.Errorf("FuncProcId = %d, want %d", got, funcProcId)
	}
	if got := u.ReadUint64(); got != id {
		t.Errorf("Id = %d, want %d", got, id)
	}
	if got := u.ReadString(); got != label {
		t.Errorf("label = %q, want %q", got, label)
	}

	type methodCall struct {
		id  uint32
		arg float32
	}
	var calls []methodCall
	for {
		mid := u.ReadUint32()
		if mid == methodIdBuild {
			break
		}
		arg := u.ReadFloat32()
		calls = append(calls, methodCall{id: mid, arg: arg})
	}

	if len(calls) != 2 {
		t.Fatalf("expected 2 method calls, got %d", len(calls))
	}
	if calls[0].id != methodIdSetWidth || calls[0].arg != width {
		t.Errorf("call[0] = {%d, %f}, want {%d, %f}", calls[0].id, calls[0].arg, methodIdSetWidth, width)
	}
	if calls[1].id != methodIdSetHeight || calls[1].arg != height {
		t.Errorf("call[1] = {%d, %f}, want {%d, %f}", calls[1].id, calls[1].arg, methodIdSetHeight, height)
	}
}

func TestWireRoundtripSignedIntegers(t *testing.T) {
	var buf bytes.Buffer
	endianness := binary.LittleEndian
	m := runtime.NewMarshaller(&buf, endianness, func(err error) { t.Fatal(err) })

	m.WriteInt8(-42)
	m.WriteInt16(-1000)
	m.WriteInt32(-100000)
	m.WriteInt64(-9999999999)
	m.WriteInt8(42)
	m.WriteInt16(1000)
	m.WriteInt32(100000)
	m.WriteInt64(9999999999)

	u := runtime.NewUnmarshaller(&buf, endianness, func(err error) { t.Fatal(err) }, nil)

	if v := u.ReadInt8(); v != -42 {
		t.Errorf("ReadInt8 = %d, want -42", v)
	}
	if v := u.ReadInt16(); v != -1000 {
		t.Errorf("ReadInt16 = %d, want -1000", v)
	}
	if v := u.ReadInt32(); v != -100000 {
		t.Errorf("ReadInt32 = %d, want -100000", v)
	}
	if v := u.ReadInt64(); v != -9999999999 {
		t.Errorf("ReadInt64 = %d, want -9999999999", v)
	}
	if v := u.ReadInt8(); v != 42 {
		t.Errorf("ReadInt8 = %d, want 42", v)
	}
	if v := u.ReadInt16(); v != 1000 {
		t.Errorf("ReadInt16 = %d, want 1000", v)
	}
	if v := u.ReadInt32(); v != 100000 {
		t.Errorf("ReadInt32 = %d, want 100000", v)
	}
	if v := u.ReadInt64(); v != 9999999999 {
		t.Errorf("ReadInt64 = %d, want 9999999999", v)
	}
}

func TestWireRoundtripAllTypes(t *testing.T) {
	var buf bytes.Buffer
	endianness := binary.LittleEndian
	m := runtime.NewMarshaller(&buf, endianness, func(err error) { t.Fatal(err) })

	m.WriteBool(true)
	m.WriteBool(false)
	m.WriteUint8(255)
	m.WriteUint16(65535)
	m.WriteUint32(4294967295)
	m.WriteUint64(18446744073709551615)
	m.WriteFloat32(3.14)
	m.WriteFloat64(2.718281828459045)
	m.WriteString("hello world")
	m.WriteString("")

	u := runtime.NewUnmarshaller(&buf, endianness, func(err error) { t.Fatal(err) }, nil)

	if v := u.ReadBool(); v != true {
		t.Errorf("ReadBool = %v, want true", v)
	}
	if v := u.ReadBool(); v != false {
		t.Errorf("ReadBool = %v, want false", v)
	}
	if v := u.ReadUint8(); v != 255 {
		t.Errorf("ReadUint8 = %d, want 255", v)
	}
	if v := u.ReadUint16(); v != 65535 {
		t.Errorf("ReadUint16 = %d, want 65535", v)
	}
	if v := u.ReadUint32(); v != 4294967295 {
		t.Errorf("ReadUint32 = %d, want 4294967295", v)
	}
	if v := u.ReadUint64(); v != 18446744073709551615 {
		t.Errorf("ReadUint64 = %d, want 18446744073709551615", v)
	}
	if v := u.ReadFloat32(); v != 3.14 {
		t.Errorf("ReadFloat32 = %f, want 3.14", v)
	}
	if v := u.ReadFloat64(); v != 2.718281828459045 {
		t.Errorf("ReadFloat64 = %f, want 2.718281828459045", v)
	}
	if v := u.ReadString(); v != "hello world" {
		t.Errorf("ReadString = %q, want %q", v, "hello world")
	}
	if v := u.ReadString(); v != "" {
		t.Errorf("ReadString = %q, want %q", v, "")
	}
}
