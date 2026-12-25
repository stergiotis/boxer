package goclient_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"testing"

	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/thestack/fffi2/compiletime/goclient"
	"github.com/stergiotis/boxer/public/thestack/fffi2/compiletime/goserver"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir"
	"github.com/stergiotis/boxer/public/thestack/fffi2/ir/idl"
)

func nm(s string) naming.StylableName {
	return naming.MustBeValidStylableName(s)
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := goruntime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	// file is <repo>/public/thestack/fffi2/compiletime/goclient/fffi2_compiletime_go_client_compile_test.go
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", "..", ".."))
}

// TestCompileAndRun_GoServerToGoClient generates real Go code from BOTH
// goserver and goclient for an IDL exercising scalars, slices, evaluated args
// (on both constructor and method), procedures (with EffectHost), factories
// with methods, and fetchers, then compiles and executes them together in a
// temporary Go module.
func TestCompileAndRun_GoServerToGoClient(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping subprocess go test in -short mode")
	}

	badgeType := ir.NewConcreteType(nm("badge"))

	// Node 0: Retained factory "badge" (evaluates into a transfer register on client)
	badgeFactory := idl.NewBuilderFactoryNode(nm("badge")).
		WithSettingRetained(true).
		WithReturnType(badgeType).
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg(nm("label"), ctabb.S).
			PlainArg(nm("code"), ctabb.U32).
			Build()).
		WithConstructionCodeServerGo(&ir.StringVerbatimCode{VerbatimCode: "badgeVal{label: label, code: code}"}).
		WithApplyCodeServerGo(&ir.StringVerbatimCode{VerbatimCode: "inst.regBadge = w\n"}).
		Build()

	// Node 1: Immediate factory "card" taking a plain string, a slice, and an
	// evaluated badge in constructor + a method with a slice and evaluated badge.
	mb := idl.NewMethodBuilder()
	mb.BeginMethod(nm("withScores")).
		Arg(nm("scores"), ctabb.F64h).
		EndMethod()
	mb.BeginMethod(nm("withFooter")).
		EvaluatedArg(nm("footer"), badgeType).
		EndMethod()

	cardFactory := idl.NewBuilderFactoryNode(nm("card")).
		WithSettingImmediate(true).
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg(nm("title"), ctabb.S).
			PlainArg(nm("tags"), ctabb.U32h).
			EvaluatedArg(nm("header"), badgeType).
			Build()).
		AddMethods(mb.Build()...).
		WithApplyCodeServerGo(&ir.StringVerbatimCode{VerbatimCode: "inst.cards = append(inst.cards, w)\n"}).
		Build()

	// Node 2: Host-effect procedure "notify"
	notifyProc := idl.NewProceduralNode(nm("notify")).
		WithEffect(ir.EffectHost).
		AddArguments(idl.NewArgumentsBuilder().
			PlainArg(nm("msg"), ctabb.S).
			PlainArg(nm("flags"), ctabb.Bh).
			Build()).
		WithApplyCodeServerGo(&ir.StringVerbatimCode{VerbatimCode: "inst.notices = append(inst.notices, notice{msg: msg, flags: flags})\n"}).
		Build()

	// Node 3: Fetcher "getStats"
	statsFetcher := idl.NewFetcherNode(nm("getStats")).
		AddReturnValue(nm("total"), ctabb.U64).
		AddReturnValue(nm("ids"), ctabb.U32h).
		WithApplyCodeServerGo(&ir.StringVerbatimCode{VerbatimCode: "inst.writeStatsReply()\n"}).
		Build()

	nodes := []ir.NodeI{badgeFactory, cardFactory, notifyProc, statsFetcher}

	// Generate goserver bindings
	var srvFactory, srvMethod, srvEnum, srvType, srvFetcher bytes.Buffer
	for _, b := range []*bytes.Buffer{&srvFactory, &srvMethod, &srvEnum, &srvType, &srvFetcher} {
		b.WriteString("package roundtrip\n")
	}
	srvWh := goserver.WriterHolder{
		FactoryWriter: &srvFactory,
		MethodWriter:  &srvMethod,
		EnumWriter:    &srvEnum,
		TypeWriter:    &srvType,
		FetcherWriter: &srvFetcher,
	}
	if err := goserver.GenerateCode(srvWh, nodes, goserver.Config{}); err != nil {
		t.Fatalf("goserver.GenerateCode: %v", err)
	}

	// Generate goclient bindings
	var cliEnum, cliDispatch bytes.Buffer
	cliWh := goclient.WriterHolder{
		EnumWriter:     &cliEnum,
		DispatchWriter: &cliDispatch,
	}
	cliCfg := goclient.Config{
		TransferRegisters: map[string]string{
			"badge": "inst.takeBadge()",
		},
	}
	if err := goclient.GenerateCode(cliWh, nodes, cliCfg); err != nil {
		t.Fatalf("goclient.GenerateCode: %v", err)
	}

	tmpDir := t.TempDir()
	root := repoRoot(t)

	writeFile := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(tmpDir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	writeFile("go.mod", "module fffi2roundtrip\n\ngo 1.27.5\n")
	writeFile("go.work", "go 1.27.5\n\nuse (\n\t.\n\t"+root+"\n)\n")

	// Server package files (in subpackage "srv")
	if err := os.Mkdir(filepath.Join(tmpDir, "srv"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeSrv := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(tmpDir, "srv", name), []byte(content), 0o600); err != nil {
			t.Fatalf("write srv/%s: %v", name, err)
		}
	}
	writeSrv("factories.go", srvFactory.String())
	writeSrv("methods.go", srvMethod.String())
	writeSrv("enums.go", srvEnum.String())
	writeSrv("types.go", srvType.String())
	writeSrv("fetchers.go", srvFetcher.String())
	writeSrv("support.go", `package roundtrip

import (
	"iter"

	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
)

const FuncProcIdOffset FuncProcIdE = 0

type Fetcher struct {
	U runtime.UnmarshallReaderI
}

func (inst *Fetcher) invoke(id FuncProcIdE) {
	r := typed.NewRetainedFffiBuilder()
	r.WriteUint32(uint32(id))
	r.SendIntermediate()
}

func (inst *Fetcher) readU64() uint64 {
	return inst.U.ReadUint64()
}

func (inst *Fetcher) iterateU32h() iter.Seq[uint32] {
	return runtime.IterateUint32SliceRetr[runtime.UnmarshallReaderI, uint32](inst.U)
}
`)

	// Client package files (in subpackage "cli")
	if err := os.Mkdir(filepath.Join(tmpDir, "cli"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeCli := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(tmpDir, "cli", name), []byte(content), 0o600); err != nil {
			t.Fatalf("write cli/%s: %v", name, err)
		}
	}
	writeCli("enums.go", "package cli\n\n"+cliEnum.String())
	writeCli("interpreter.go", `package cli

import (
	"log"

	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
)

type badgeVal struct {
	label string
	code  uint32
}

type CardVal struct {
	Title  string
	Tags   []uint32
	Header badgeVal
	Scores []float64
	Footer badgeVal
}

func (c CardVal) WithScores(scores []float64) CardVal {
	c.Scores = scores
	return c
}

func (c CardVal) WithFooter(footer badgeVal) CardVal {
	c.Footer = footer
	return c
}

type notice struct {
	msg   string
	flags []bool
}

type Interpreter struct {
	regBadge      badgeVal
	cards         []CardVal
	notices       []notice
	captureReplay bool
	replyM        runtime.MarshallWriterI
	framesEnded   int
}

func NewInterpreter(replyM runtime.MarshallWriterI) *Interpreter {
	return &Interpreter{replyM: replyM}
}

func (inst *Interpreter) SetCaptureReplay(v bool) { inst.captureReplay = v }
func (inst *Interpreter) Cards() []CardVal        { return inst.cards }
func (inst *Interpreter) NoticesCount() int       { return len(inst.notices) }
func (inst *Interpreter) FramesEnded() int        { return inst.framesEnded }

func (inst *Interpreter) takeBadge() badgeVal {
	v := inst.regBadge
	inst.regBadge = badgeVal{}
	return v
}

func (inst *Interpreter) constructCard(_ FuncProcIdE, title string, tags []uint32, header badgeVal) CardVal {
	return CardVal{Title: title, Tags: tags, Header: header}
}

func (inst *Interpreter) endConsumeMessage() {
	inst.framesEnded++
}

func (inst *Interpreter) writeStatsReply() {
	inst.replyM.WriteUint64(77)
	runtime.PutUint32SliceArg(inst.replyM, []uint32{10, 20, 30})
}

func (inst *Interpreter) Step(u runtime.UnmarshallReaderI) {
	f := FuncProcIdE(u.ReadUint32())
	inst.dispatch(u, f, 0)
}

func (inst *Interpreter) dispatch(u runtime.UnmarshallReaderI, f FuncProcIdE, d int) {
`+cliDispatch.String()+"\n}\n")

	// End-to-end test inside the temporary module tying srv and cli together!
	writeFile("roundtrip_test.go", `package roundtrip_e2e_test

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"slices"
	"testing"

	"fffi2roundtrip/cli"
	srv "fffi2roundtrip/srv"

	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
)

func TestRoundtrip(t *testing.T) {
	if srv.IdlFingerprint != cli.IdlFingerprint {
		t.Fatalf("fingerprint mismatch: srv=0x%x cli=0x%x", srv.IdlFingerprint, cli.IdlFingerprint)
	}

	var reqBuf bytes.Buffer
	var repBuf bytes.Buffer
	ch := runtime.NewInlineIoChannel[*runtime.Unmarshaller](
		&runtime.Unmarshaller{},
		bufio.NewReader(&repBuf),
		bufio.NewWriter(&reqBuf),
		binary.LittleEndian,
		func(err error) { t.Fatal(err) },
		nil,
	)
	typed.SetCurrentFffiVar(runtime.NewFffi2(ch))
	defer typed.ResetCurrentFffiVar()

	// Build two retained badges and send a Card with slices + evaluated args.
	hdr := srv.Badge("HDR", 1).Keep()
	ftr := srv.Badge("FTR", 2).Keep()
	srv.Card(hdr, "MyCard", []uint32{7, 8, 9}).
		WithScores([]float64{1.5, 2.5}).
		WithFooter(ftr).
		Send()

	// Send host-effect procedure twice (first executed, second suppressed).
	srv.Notify("hello", []bool{true, false, true})
	srv.Notify("suppressed", []bool{false})

	// Issue a fetcher request.
	var fetcher srv.Fetcher
	fetcher.IssueGetStats()
	ch.FlushMessages()

	// Run generated Go client interpreter over the framed messages.
	replyM := runtime.NewMarshaller(&repBuf, binary.LittleEndian, func(err error) { t.Fatal(err) })
	interp := cli.NewInterpreter(replyM)
	u := runtime.NewUnmarshaller(&reqBuf, binary.LittleEndian, func(err error) { t.Fatal(err) }, nil)

	stepFramed := func() {
		frameLen := u.ReadUint32()
		if frameLen == 0 {
			t.Fatal("unexpected zero-length frame")
		}
		interp.Step(u)
	}

	stepFramed() // Card
	stepFramed() // Notify 1
	interp.SetCaptureReplay(true)
	stepFramed() // Notify 2 (host effect suppressed)
	interp.SetCaptureReplay(false)
	stepFramed() // GetStats fetcher

	if interp.FramesEnded() != 4 {
		t.Fatalf("FramesEnded = %d, want 4", interp.FramesEnded())
	}
	cards := interp.Cards()
	if len(cards) != 1 {
		t.Fatalf("len(cards) = %d, want 1", len(cards))
	}
	c := cards[0]
	if c.Title != "MyCard" || !slices.Equal(c.Tags, []uint32{7, 8, 9}) || !slices.Equal(c.Scores, []float64{1.5, 2.5}) {
		t.Fatalf("unexpected card fields: %+v", c)
	}
	if interp.NoticesCount() != 1 {
		t.Fatalf("NoticesCount = %d, want 1 (second should be suppressed)", interp.NoticesCount())
	}

	// Collect fetcher reply through generated goserver Fetcher.CollectGetStats.
	fetcher.U = runtime.NewUnmarshaller(&repBuf, binary.LittleEndian, func(err error) { t.Fatal(err) }, nil)
	total, idsSeq := fetcher.CollectGetStats()
	var ids []uint32
	for id := range idsSeq {
		ids = append(ids, id)
	}
	if total != 77 || !slices.Equal(ids, []uint32{10, 20, 30}) {
		t.Fatalf("fetcher reply = (%d, %v), want (77, [10 20 30])", total, ids)
	}
}
`)

	cmd := exec.Command("go", "test", "-v", ".")
	cmd.Dir = tmpDir
	cmd.Env = append(os.Environ(), "GOWORK="+filepath.Join(tmpDir, "go.work"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("compiled generated roundtrip test failed: %v\noutput:\n%s", err, string(out))
	}
}
