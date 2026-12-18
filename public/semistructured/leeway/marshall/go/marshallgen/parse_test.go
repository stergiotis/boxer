package marshallgen_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/semistructured/leeway/mappingplan"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/go/marshallgen"
)

// tryParse writes src to a temp file and calls marshallgen.ParsePlan.
// The synthetic source only needs to be syntactically valid Go for
// go/parser; it does not need to import-resolve.
func tryParse(t *testing.T, src string) (*mappingplan.Plan, error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "dto.go")
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	return marshallgen.ParsePlan(path)
}

func assertErrContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("expected error containing %q, got: %v", want, err)
	}
}

// --- Happy-path: flag combinations on each shape. ---

func TestParse_ScalarT_NoFlags(t *testing.T) {
	plan, err := tryParse(t, `package foo
type MyDTO struct {
	_   struct{}  `+"`kind:\"my\"`"+`
	Id  uint64    `+"`lw:\",id\"`"+`
	Ts  time.Time `+"`lw:\",ts\"`"+`
	Src string    `+"`lw:\"src,symbol\"`"+`
}
`)
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if len(plan.Fields) != 1 {
		t.Fatalf("expected 1 tagged field, got %d", len(plan.Fields))
	}
	if plan.Fields[0].Flags.Unit {
		t.Fatalf("expected no flags, got %+v", plan.Fields[0].Flags)
	}
}

func TestParse_ScalarT_Unit(t *testing.T) {
	plan, err := tryParse(t, `package foo
type MyDTO struct {
	_   struct{}  `+"`kind:\"my\"`"+`
	Id  uint64    `+"`lw:\",id\"`"+`
	Ts  time.Time `+"`lw:\",ts\"`"+`
	Src string    `+"`lw:\"src,symbolArray,unit\"`"+`
}
`)
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !plan.Fields[0].Flags.Unit {
		t.Fatalf("expected Unit-only, got %+v", plan.Fields[0].Flags)
	}
}

func TestParse_OptionT_Unit(t *testing.T) {
	plan, err := tryParse(t, `package foo
type MyDTO struct {
	_   struct{}              `+"`kind:\"my\"`"+`
	Id  uint64                `+"`lw:\",id\"`"+`
	Ts  time.Time             `+"`lw:\",ts\"`"+`
	Src option.Option[string]  `+"`lw:\"src,symbolArray,unit\"`"+`
}
`)
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !plan.Fields[0].IsOption || !plan.Fields[0].Flags.Unit {
		t.Fatalf("expected Option + Unit, got %+v", plan.Fields[0])
	}
}

func TestParse_SliceT_Default(t *testing.T) {
	plan, err := tryParse(t, `package foo
type MyDTO struct {
	_     struct{}  `+"`kind:\"my\"`"+`
	Id    uint64    `+"`lw:\",id\"`"+`
	Ts    time.Time `+"`lw:\",ts\"`"+`
	Scope []string  `+"`lw:\"scope,stringArray\"`"+`
}
`)
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !plan.Fields[0].IsSlice() {
		t.Fatalf("expected slice default (no flags), got %+v", plan.Fields[0])
	}
}

func TestParse_Roaring_Default(t *testing.T) {
	plan, err := tryParse(t, `package foo
type MyDTO struct {
	_    struct{}        `+"`kind:\"my\"`"+`
	Id   uint64          `+"`lw:\",id\"`"+`
	Ts   time.Time       `+"`lw:\",ts\"`"+`
	Bits *roaring.Bitmap `+"`lw:\"bits,u32Array\"`"+`
}
`)
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if !plan.Fields[0].IsRoaring() {
		t.Fatalf("expected roaring default, got %+v", plan.Fields[0])
	}
}

func TestParse_BlobScalar_OptionByteSlice(t *testing.T) {
	plan, err := tryParse(t, `package foo
type MyDTO struct {
	_     struct{}              `+"`kind:\"my\"`"+`
	Id    uint64                `+"`lw:\",id\"`"+`
	Ts    time.Time             `+"`lw:\",ts\"`"+`
	Data  option.Option[[]byte]  `+"`lw:\"data,blobArray,unit\"`"+`
}
`)
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if plan.Fields[0].GoType() != "[]byte" || !plan.Fields[0].IsOption {
		t.Fatalf("expected Option[[]byte] scalar blob, got %+v", plan.Fields[0])
	}
}

// --- Flag-rejection rules. ---

func TestParse_RejectsExplodeRemoved(t *testing.T) {
	// ADR-0113 D1 cull: the flag token errors at the grammar with the nested
	// replacement named, whatever the field shape.
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_    struct{}  `+"`kind:\"my\"`"+`
	Id   uint64    `+"`lw:\",id\"`"+`
	Ts   time.Time `+"`lw:\",ts\"`"+`
	Tags []string  `+"`lw:\"tag,symbol,explode\"`"+`
}
`)
	assertErrContains(t, err, "removed (ADR-0113 D1)")
}

func TestParse_RejectsHighCardVerbatimValueField(t *testing.T) {
	// ADR-0113 D1 cull: the value-field spelling is gone; the channel
	// survives on tuple `@membership` fields and at the DML level.
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_   struct{}  `+"`kind:\"my\"`"+`
	Id  uint64    `+"`lw:\",id\"`"+`
	Ts  time.Time `+"`lw:\",ts\"`"+`
	App string    `+"`lw:\"my-app,symbol,highCardVerbatim\"`"+`
}
`)
	assertErrContains(t, err, "removed (ADR-0113 D1)")
}

func TestParse_RejectsUnitOnSlice(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_    struct{}  `+"`kind:\"my\"`"+`
	Id   uint64    `+"`lw:\",id\"`"+`
	Ts   time.Time `+"`lw:\",ts\"`"+`
	Tags []string  `+"`lw:\"tag,stringArray,unit\"`"+`
}
`)
	assertErrContains(t, err, "`unit` requires a scalar shape")
}

func TestParse_RejectsUnknownFlag(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_   struct{}  `+"`kind:\"my\"`"+`
	Id  uint64    `+"`lw:\",id\"`"+`
	Ts  time.Time `+"`lw:\",ts\"`"+`
	Src string    `+"`lw:\"src,symbol,bogus\"`"+`
}
`)
	assertErrContains(t, err, "unknown flag token")
}

func TestParse_RejectsDuplicateFlag(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_   struct{}  `+"`kind:\"my\"`"+`
	Id  uint64    `+"`lw:\",id\"`"+`
	Ts  time.Time `+"`lw:\",ts\"`"+`
	Src string    `+"`lw:\"src,symbolArray,unit,unit\"`"+`
}
`)
	assertErrContains(t, err, "flag declared twice")
}

func TestParse_RejectsFlagsOnPlain(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_   struct{}  `+"`kind:\"my\"`"+`
	Id  uint64    `+"`lw:\",id,unit\"`"+`
	Ts  time.Time `+"`lw:\",ts\"`"+`
}
`)
	assertErrContains(t, err, "plain field cannot carry channel / `unit` / `const`")
}

// --- Shape rejection (carried over from current codegen/parse_test.go). ---

func TestParse_RejectsDuplicateMembershipPerDTO(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_  struct{}  `+"`kind:\"my\"`"+`
	Id uint64    `+"`lw:\",id\"`"+`
	Ts time.Time `+"`lw:\",ts\"`"+`
	A  string    `+"`lw:\"src,symbol\"`"+`
	B  string    `+"`lw:\"src,symbol\"`"+`
}
`)
	assertErrContains(t, err, "appears on two DTO fields")
}

func TestParse_AllowsSharedMembershipDistinctSubColumns(t *testing.T) {
	plan, err := tryParse(t, `package foo
type MyDTO struct {
	_       struct{}  `+"`kind:\"my\"`"+`
	Id      uint64    `+"`lw:\",id\"`"+`
	Ts      time.Time `+"`lw:\",ts\"`"+`
	RangeLo uint32    `+"`lw:\"validity,u32Range:beginIncl\"`"+`
	RangeHi uint32    `+"`lw:\"validity,u32Range:endExcl\"`"+`
}
`)
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if len(plan.Fields) != 2 {
		t.Fatalf("expected 2 fields sharing validity membership, got %d", len(plan.Fields))
	}
}

// The codegen front-end must accept the same cross-section membership reuse
// the reflect front-end does (ADR-0146 D5) — the two share the builder, so a
// divergence here would mean the key was applied twice.
func TestParse_AllowsSharedMembershipAcrossSections(t *testing.T) {
	plan, err := tryParse(t, `package foo
type MyDTO struct {
	_    struct{}  `+"`kind:\"my\"`"+`
	Id   uint64    `+"`lw:\",id\"`"+`
	Sym  string    `+"`lw:\"tag,symbol\"`"+`
	Nums []uint64  `+"`lw:\"tag,u64Array\"`"+`
}
`)
	if err != nil {
		t.Fatalf("expected success, got: %v", err)
	}
	if len(plan.Fields) != 2 {
		t.Fatalf("expected 2 fields sharing the tag membership across sections, got %d", len(plan.Fields))
	}
	if plan.Fields[0].LWSection == plan.Fields[1].LWSection {
		t.Fatalf("expected distinct sections, both were %q", plan.Fields[0].LWSection)
	}
}

func TestParse_RejectsOptionOfSlice(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_   struct{}                `+"`kind:\"my\"`"+`
	Id  uint64                  `+"`lw:\",id\"`"+`
	Ts  time.Time               `+"`lw:\",ts\"`"+`
	X   option.Option[[]string]  `+"`lw:\"src,stringArray\"`"+`
}
`)
	assertErrContains(t, err, "Option[[]T] is forbidden")
}

func TestParse_RejectsSliceOfOption(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_  struct{}                `+"`kind:\"my\"`"+`
	Id uint64                  `+"`lw:\",id\"`"+`
	Ts time.Time               `+"`lw:\",ts\"`"+`
	X  []option.Option[string]  `+"`lw:\"tag,stringArray\"`"+`
}
`)
	assertErrContains(t, err, "[]Option[T] is forbidden")
}

func TestParse_RejectsPointer_NonRoaring(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_  struct{}  `+"`kind:\"my\"`"+`
	Id uint64    `+"`lw:\",id\"`"+`
	Ts time.Time `+"`lw:\",ts\"`"+`
	X  *int64    `+"`lw:\"src,symbol\"`"+`
}
`)
	assertErrContains(t, err, "pointer types forbidden except *roaring.Bitmap")
}

func TestParse_RejectsMultiNameField(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_    struct{}  `+"`kind:\"my\"`"+`
	Id   uint64    `+"`lw:\",id\"`"+`
	Ts   time.Time `+"`lw:\",ts\"`"+`
	A, B uint64    `+"`lw:\"src,symbol\"`"+`
}
`)
	assertErrContains(t, err, "multi-name or anonymous struct field")
}

func TestParse_RejectsMissingKind(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	Id uint64    `+"`lw:\",id\"`"+`
	Ts time.Time `+"`lw:\",ts\"`"+`
}
`)
	// Without `_` the kind name is never collected; parser surfaces a
	// missing-`_` diagnostic.
	if err == nil {
		t.Fatalf("expected error for DTO without `_` field")
	}
}

func TestParse_RejectsPlainUnknownColumn(t *testing.T) {
	// Empty membership + non-fixed section name → not a valid plain
	// column. Plain sections are restricted to id / ts / naturalKey /
	// expiresAt.
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_  struct{}  `+"`kind:\"my\"`"+`
	Id uint64    `+"`lw:\",id\"`"+`
	Ts time.Time `+"`lw:\",ts\"`"+`
	X  string    `+"`lw:\",symbol\"`"+`
}
`)
	assertErrContains(t, err, "unknown plain column")
}

func TestParse_RejectsPlainUnsupportedType(t *testing.T) {
	// Canonical-native: a field's value type is classified into a leeway
	// canonical first. complex128 has no canonical, so the front-end rejects
	// it during type classification — before the plain-column shape check.
	// (A string id, by contrast, is accepted — it has a canonical and is a
	// supported plain type.) The plain-column-validation path itself (a valid
	// canonical whose derived Go type is not a supported plain column) is
	// covered by mappingplan's PlanBuilder unit test.
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_  struct{}   `+"`kind:\"my\"`"+`
	Id complex128 `+"`lw:\",id\"`"+`
	Ts time.Time  `+"`lw:\",ts\"`"+`
}
`)
	assertErrContains(t, err, "no leeway canonical type for Go type")
}

func TestParse_RejectsPlainOption(t *testing.T) {
	// Plain (entity-header) columns are mandatory under strict 1:1;
	// Option[T] (and slices / roaring) are forbidden on plain fields.
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_  struct{}              `+"`kind:\"my\"`"+`
	Id option.Option[uint64] `+"`lw:\",id\"`"+`
	Ts time.Time             `+"`lw:\",ts\"`"+`
}
`)
	assertErrContains(t, err, "plain field must be a scalar T")
}

func TestParse_RejectsMissingId(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_  struct{}  `+"`kind:\"my\"`"+`
	Ts time.Time `+"`lw:\",ts\"`"+`
}
`)
	assertErrContains(t, err, "missing required plain column `id`")
}

func TestParse_RejectsUnderscoreLegacyPlainMap(t *testing.T) {
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_  struct{}  `+"`kind:\"my\" plain:\"id=Id\"`"+`
	Id uint64    `+"`lw:\",id\"`"+`
	Ts time.Time `+"`lw:\",ts\"`"+`
}
`)
	assertErrContains(t, err, "`plain:` map is retired")
}

func TestParse_RejectsCarrierValueCarrierChannelMismatch(t *testing.T) {
	// A value field and its carrier sibling must agree on the channel. A
	// mispair (caught only because the carrier is not a plan.Field, so the
	// per-section channel-uniformity check never sees it) is rejected at
	// plan time rather than panicking at marshal.
	_, err := tryParse(t, `package demo
type MyDTO struct {
	_   struct{}                      `+"`kind:\"my\"`"+`
	Id  uint64                        `+"`lw:\",id\"`"+`
	Ts  time.Time                     `+"`lw:\",ts\"`"+`
	V   string                        `+"`lw:\"m,symbol,mixedLowCardVerbatim\"`"+`
	C   marshalltypes.MixedLowCardRef `+"`lw:\"m,symbol,mixedLowCardRef\"`"+`
}
`)
	assertErrContains(t, err, "different channels")
}

func TestParse_RejectsCarrierValueSubColumn(t *testing.T) {
	// A carrier value carries one scalar into the section's value column;
	// a `:<col>` sub-column would mis-shape the emit.
	_, err := tryParse(t, `package demo
type MyDTO struct {
	_   struct{}                      `+"`kind:\"my\"`"+`
	Id  uint64                        `+"`lw:\",id\"`"+`
	Ts  time.Time                     `+"`lw:\",ts\"`"+`
	V   string                        `+"`lw:\"m,symbol:sub,mixedLowCardRef\"`"+`
	C   marshalltypes.MixedLowCardRef `+"`lw:\"m,symbol,mixedLowCardRef\"`"+`
}
`)
	assertErrContains(t, err, "cannot target a sub-column")
}

func TestParse_RejectsUnexportedTaggedField(t *testing.T) {
	// An unexported tagged field would generate a codec that compiles
	// in-package while marshallreflect rejects the same DTO — an accept-set
	// divergence between the front-ends (ADR-0113 review fallout). Parity
	// with marshallreflect's plan-build rejection.
	_, err := tryParse(t, `package foo
type MyDTO struct {
	_      struct{}  `+"`kind:\"my\"`"+`
	Id     uint64    `+"`lw:\",id\"`"+`
	Ts     time.Time `+"`lw:\",ts\"`"+`
	status string    `+"`lw:\"deviceStatus,symbol\"`"+`
}
`)
	assertErrContains(t, err, "unexported field carries an `lw:` tag")
}

func TestParse_AcceptsNestedPointerSection(t *testing.T) {
	plan, err := tryParse(t, `package foo
import "time"
type Window struct {
	Begin time.Time `+"`lw:\"beginIncl\"`"+`
	End   time.Time `+"`lw:\"endExcl\"`"+`
}
type MyDTO struct {
	_   struct{}  `+"`kind:\"my\"`"+`
	Id  uint64    `+"`lw:\",id\"`"+`
	Ts  time.Time `+"`lw:\",ts\"`"+`
	Win *Window   `+"`lw:\"win,timeRange\"`"+`
}
`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(plan.Fields) != 2 || plan.Fields[0].TupleCardinality != mappingplan.AttrCardinalityOptional || !plan.Fields[0].TupleOptionalPtr {
		t.Fatalf("expected optional pointer nested section, got %+v", plan.Fields)
	}
}

func TestParse_AcceptsLwValueMarkersAndNamedScalars(t *testing.T) {
	plan, err := tryParse(t, `package foo
import (
	"time"
	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/lw"
)
type Status string
type MyDTO struct {
	_       struct{}              `+"`kind:\"my\"`"+`
	Id      uint64                `+"`lw:\",id\"`"+`
	Addr    lw.IPv4               `+"`lw:\"addr,ipv4\"`"+`
	Battery lw.Single[uint64]     `+"`lw:\"bat,u64Array\"`"+`
	State   Status                `+"`lw:\"state,symbol\"`"+`
	OptSt   option.Option[Status] `+"`lw:\"optSt,symbol\"`"+`
	Elapsed time.Duration         `+"`lw:\"elapsed,i64\"`"+`
}
`)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(plan.Fields) != 5 {
		t.Fatalf("expected 5 fields, got %d", len(plan.Fields))
	}
	if plan.Fields[0].GoMarkerType != "lw.IPv4" || plan.Fields[0].Canonical.String() != "v" {
		t.Fatalf("unexpected Addr field: %+v", plan.Fields[0])
	}
	if plan.Fields[1].GoMarkerType != "lw.Single[uint64]" || !plan.Fields[1].Flags.Unit {
		t.Fatalf("unexpected Battery field: %+v", plan.Fields[1])
	}
	if plan.Fields[2].GoMarkerType != "Status" || plan.Fields[2].GoType() != "string" {
		t.Fatalf("unexpected State field: %+v", plan.Fields[2])
	}
	if plan.Fields[3].GoMarkerType != "Status" || !plan.Fields[3].IsOption {
		t.Fatalf("unexpected OptSt field: %+v", plan.Fields[3])
	}
	if plan.Fields[4].GoMarkerType != "time.Duration" || plan.Fields[4].GoType() != "int64" {
		t.Fatalf("unexpected Elapsed field: %+v", plan.Fields[4])
	}
}

func TestParse_ImportAliasesAndCrossFileElementStruct(t *testing.T) {
	dir := t.TempDir()
	elemSrc := `package foo
import tm "time"
type Sample struct {
	When tm.Time ` + "`lw:\"when\"`" + `
	Val  float64 ` + "`lw:\"val\"`" + `
}
`
	dtoSrc := `package foo
import (
	tm "time"
	opt "github.com/stergiotis/boxer/public/option"
	rb "github.com/RoaringBitmap/roaring"
)
type MyDTO struct {
	_       struct{}           ` + "`kind:\"my\"`" + `
	Id      uint64             ` + "`lw:\",id\"`" + `
	Ts      tm.Time            ` + "`lw:\",ts\"`" + `
	Opt     opt.Option[string] ` + "`lw:\"note,symbol\"`" + `
	Bits    *rb.Bitmap         ` + "`lw:\"bits,u32Set\"`" + `
	Samples []Sample           ` + "`lw:\"samples,sampleSec\"`" + `
}
`
	elemPath := filepath.Join(dir, "elem.go")
	dtoPath := filepath.Join(dir, "dto.go")
	if err := os.WriteFile(elemPath, []byte(elemSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dtoPath, []byte(dtoSrc), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := marshallgen.ParsePlan(dtoPath)
	if err != nil {
		t.Fatalf("expected aliased imports and cross-file struct to parse, got: %v", err)
	}
	if len(plan.PlainCols) != 2 || len(plan.Fields) < 4 {
		t.Fatalf("unexpected plan shape: plain=%d fields=%d", len(plan.PlainCols), len(plan.Fields))
	}
}

