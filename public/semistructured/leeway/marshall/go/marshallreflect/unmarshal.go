package marshallreflect

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/RoaringBitmap/roaring"
	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/go/goplan"
	raruntime "github.com/stergiotis/boxer/public/semistructured/leeway/readaccess/runtime"

	"github.com/stergiotis/boxer/public/semistructured/leeway/mappingplan"
	"github.com/stergiotis/boxer/public/semistructured/leeway/membership"
)

// SectionReaders carries the read-side inputs Unmarshal needs: the Arrow array
// behind each plain column and, per section, the attribute + membership
// readers. Build it with NewSectionReaders and the chained PlainColumn /
// Section setters; Unmarshal validates up front that every plain column and
// section the DTO's Plan declares has a registered reader, so a forgotten one
// is a single clear error rather than a nil dereference mid-row.
//
// The registered values are typed any because the concrete readers are
// schema-specific (the generated ra.ReadAccess… types). A plain column's array
// must be the type goplan.PlainArrowArrayType maps the field's Go type to (e.g.
// *array.Uint64 for a uint64 id, *array.Timestamp for a time.Time ts,
// *array.FixedSizeBinary for a [16]byte); a section's attrs / membs are that
// section's generated attribute / membership readers (its GetAttributes() /
// GetMemberships()).
type SectionReaders struct {
	numRows   int
	plainCols map[string]any
	sections  map[string]sectionReaderPair
}

type sectionReaderPair struct {
	attrs any
	membs any
}

// NewSectionReaders starts a reader set for numRows entities (typically the id
// column's Len()).
func NewSectionReaders(numRows int) *SectionReaders {
	return &SectionReaders{
		numRows:   numRows,
		plainCols: map[string]any{},
		sections:  map[string]sectionReaderPair{},
	}
}

// PlainColumn registers the Arrow array backing the plain column with the given
// role ("id" / "naturalKey" / "ts" / "expiresAt"), returning the receiver for
// chaining.
func (r *SectionReaders) PlainColumn(role string, arr any) *SectionReaders {
	r.plainCols[role] = arr
	return r
}

// Section registers a section's attribute + membership readers under its lw:
// section name, paired so a caller cannot supply one without the other.
// Returns the receiver for chaining.
func (r *SectionReaders) Section(name string, attrs, membs any) *SectionReaders {
	r.sections[name] = sectionReaderPair{attrs: attrs, membs: membs}
	return r
}

// Unmarshal appends the reader set's numRows entities to *out by reading the plain
// columns and walking the per-section attribute / membership readers via
// reflect. T's struct tags drive the field-by-field decode. lookup resolves
// non-verbatim membership names to uint64 ids so the per-row dispatch can match
// the wire's ref channels.
//
// Unmarshal first checks that the set covers every plain column and section T's
// Plan declares, reporting all gaps in one error before reading any row.
func (inst *SectionReaders) Unmarshal[T any](out *[]T, lookup LookupI, opts ...ReadOption) (err error) {
	defer recoverContract(&err)
	ro := buildReadOptions(opts)
	if lookup == nil {
		lookup = NoLookup{}
	}
	if inst == nil {
		err = eb.Build().Errorf("SectionReaders is nil")
		return
	}
	rowType := reflect.TypeFor[T]()
	r, err := resolveForType(rowType)
	if err != nil {
		return
	}
	plan := r.plan
	groups := r.groups

	if err = inst.checkCoverage(plan, groups); err != nil {
		return
	}

	// Pre-resolve ref-channel membership ids — cached so the inner dispatch
	// loop doesn't pay one lookup per attribute per row. Tuple value fields
	// carry a ref channel only to keep g.Channel() well-defined; their
	// memberships are per-element ids read off the wire (ADR-0109), so they are
	// skipped. Const fields ARE resolved: the write path looks their membership
	// up like any other, and the slot-arity gate counts their attributes.
	membIDs, err := resolveMembershipIDs(plan, lookup)
	if err != nil {
		return
	}

	for i := 0; i < inst.numRows; i++ {
		var rowVal reflect.Value
		rowVal, err = unmarshalRow(rowType, plan, groups, inst, i, membIDs, r.contract, ro)
		if err != nil {
			return
		}
		*out = append(*out, rowVal.Interface().(T))
	}
	return
}

// Unmarshal is the free-function form of [SectionReaders.Unmarshal], kept for
// callers written before the method existed (Go 1.27 generic methods,
// ADR-0199). New code should prefer the method: it chains off the builder
// that produced the readers.
func Unmarshal[T any](readers *SectionReaders, out *[]T, lookup LookupI, opts ...ReadOption) (err error) {
	return readers.Unmarshal[T](out, lookup, opts...)
}

// unmarshalRow decodes one row into a fresh value of rowType — the body Unmarshal
// loops and ReadComponent calls once.
func unmarshalRow(rowType reflect.Type, plan *mappingplan.Plan, groups []goplan.SectionGroup, readers *SectionReaders, i int, membIDs map[string]uint64, contract mappingplan.ReadContract, ro readOptions) (rowVal reflect.Value, err error) {
	rowPtr := reflect.New(rowType)
	rowVal = rowPtr.Elem()
	if err = unmarshalPlain(rowVal, plan, readers, i); err != nil {
		err = eb.Build().Int("row", i).Errorf("plain decode: %w", err)
		return
	}
	for _, g := range groups {
		if err = unmarshalSection(rowVal, g, readers, i, membIDs, contract, ro); err != nil {
			err = eb.Build().Int("row", i).Str("section", g.Section).Errorf("%w", err)
			return
		}
	}
	return
}

// resolveMembershipIDs pre-resolves the ref-channel membership ids a plan's
// dispatch needs, so the per-attribute loop pays no lookup.
func resolveMembershipIDs(plan *mappingplan.Plan, lookup LookupI) (membIDs map[string]uint64, err error) {
	membIDs = map[string]uint64{}
	for _, f := range plan.Fields {
		if !f.Flags.Channel.NeedsKindVar() || f.TupleField != "" {
			continue
		}
		var id uint64
		if id, err = lookup.LookupMembership(f.LWMembership); err != nil {
			err = eb.Build().Str("membership", f.LWMembership).Errorf("%w", err)
			return
		}
		membIDs[f.LWMembership] = id
	}
	return
}

// checkCoverage reports, in one error, every plain column and section the Plan
// declares that has no registered reader (or a nil one), and every plain
// column whose Arrow array is not the concrete type its field's Go type maps
// to (goplan.PlainArrowArrayType) — turning a forgotten reader or a caller's
// mistyped column into an up-front failure instead of a nil dereference or
// a failed type assertion at row i.
func (r *SectionReaders) checkCoverage(plan *mappingplan.Plan, groups []goplan.SectionGroup) (err error) {
	var missing, mistyped []string
	for _, role := range [...]string{"id", "naturalKey", "ts", "expiresAt"} {
		p := goplan.FindPlainCol(plan, role)
		if p == nil {
			continue
		}
		v, ok := r.plainCols[role]
		if !ok || v == nil {
			missing = append(missing, "plain column "+role)
			continue
		}
		if want, known := goplan.PlainArrowArrayType(p.GoType()); known {
			if got := reflect.TypeOf(v).String(); got != "*"+want {
				mistyped = append(mistyped, "plain column "+role+": want *"+want+", got "+got)
			}
		}
	}
	if len(mistyped) > 0 {
		return eb.Build().Str("kind", plan.KindName).Strs("mistyped", mistyped).Strs("missing", missing).Errorf("SectionReaders has plain columns of the wrong Arrow type")
	}
	for _, g := range groups {
		sr, ok := r.sections[g.Section]
		if !ok || sr.attrs == nil || sr.membs == nil {
			missing = append(missing, "section "+g.Section)
		}
	}
	if len(missing) > 0 {
		return eb.Build().Str("kind", plan.KindName).Strs("missing", missing).Errorf("SectionReaders is missing readers")
	}
	return nil
}

// unmarshalPlain reads the declared plain (entity-header) columns into
// the row. Strict 1:1: each column's Arrow array is read straight into
// its DTO field, whose Go type the writer already matched to the
// column. The four roles are read in fixed order; only those the DTO
// declares are present.
func unmarshalPlain(row reflect.Value, plan *mappingplan.Plan, readers *SectionReaders, i int) (err error) {
	for _, role := range [...]string{"id", "naturalKey", "ts", "expiresAt"} {
		p := goplan.FindPlainCol(plan, role)
		if p == nil {
			continue
		}
		col := readers.plainCols[role]
		if col == nil {
			err = eb.Build().Str("column", role).Errorf("plain column reader is nil")
			return
		}
		err = readPlainArrow(row.FieldByName(p.GoField), p.GoType(), col, i)
		if err != nil {
			err = eb.Build().Str("column", role).Errorf("%w", err)
			return
		}
	}
	return
}

// readPlainArrow sets fld (a DTO plain field of source-form type goType)
// from row i of its Arrow array col. col's concrete type must be the one
// goplan.PlainArrowArrayType maps goType to. []byte / FixedSizeBinary
// are defensively copied out of the Arrow buffer; time.Time is rebuilt
// from the column's int64 timestamp honoring its declared TimeUnit.
func readPlainArrow(fld reflect.Value, goType string, col any, i int) (err error) {
	switch goType {
	case "uint8":
		fld.SetUint(uint64(col.(*array.Uint8).Value(i)))
	case "uint16":
		fld.SetUint(uint64(col.(*array.Uint16).Value(i)))
	case "uint32":
		fld.SetUint(uint64(col.(*array.Uint32).Value(i)))
	case "uint64":
		fld.SetUint(col.(*array.Uint64).Value(i))
	case "int8":
		fld.SetInt(int64(col.(*array.Int8).Value(i)))
	case "int16":
		fld.SetInt(int64(col.(*array.Int16).Value(i)))
	case "int32":
		fld.SetInt(int64(col.(*array.Int32).Value(i)))
	case "int64":
		fld.SetInt(col.(*array.Int64).Value(i))
	case "float32":
		fld.SetFloat(float64(col.(*array.Float32).Value(i)))
	case "float64":
		fld.SetFloat(col.(*array.Float64).Value(i))
	case "bool":
		fld.SetBool(col.(*array.Boolean).Value(i))
	case "string":
		fld.SetString(col.(*array.String).Value(i))
	case "[]byte":
		src := col.(*array.Binary).Value(i)
		cp := make([]byte, len(src))
		copy(cp, src)
		fld.SetBytes(cp)
	case "time.Time":
		// Honor the column's self-describing TimeUnit rather than assuming
		// nanoseconds. Plain ts/expiresAt columns are millisecond-width
		// (z32) in the in-tree schemas while section temporal columns are
		// nanosecond-width (z64); reading the raw int64 as nanos would be a
		// 10^6x error on a millisecond column. ToTime is exactly what the
		// generated ra readers + gocodegen.ArrowTypeToGoType use, and it
		// already normalises to UTC.
		ts := col.(*array.Timestamp)
		unit := ts.DataType().(*arrow.TimestampType).Unit
		fld.Set(reflect.ValueOf(ts.Value(i).ToTime(unit)))
	default:
		if _, ok := goplan.FixedByteArrayLen(goType); ok {
			src := col.(*array.FixedSizeBinary).Value(i)
			for k := 0; k < fld.Len() && k < len(src); k++ {
				fld.Index(k).SetUint(uint64(src[k]))
			}
			return
		}
		err = eb.Build().Str("type", goType).Errorf("unsupported plain column type")
	}
	return
}

func unmarshalSection(row reflect.Value, g goplan.SectionGroup, readers *SectionReaders, i int, membIDs map[string]uint64, c mappingplan.ReadContract, ro readOptions) (err error) {
	sr := readers.sections[g.Section]
	attrs := reflect.ValueOf(sr.attrs)
	membs := reflect.ValueOf(sr.membs)
	if !attrs.IsValid() || !membs.IsValid() {
		err = eb.Build().Str("section", g.Section).Errorf("section reader returned nil")
		return
	}

	if ts, ok := g.TupleSpec(); ok {
		claim, claimed := ro.tupleClaims[g.Section]
		if !claimed {
			claim.all = true
		}
		return unmarshalTupleSection(row, g, ts, attrs, membs, i, claim)
	}

	if len(g.SubColumns) > 1 {
		return unmarshalMultiSubColumn(row, g, attrs, membs, i, membIDs, c, ro)
	}

	if g.Channel().UsesCarrier() {
		return unmarshalCarrierSection(row, g, attrs, membs, i, c)
	}

	fields := g.SubColumns[0].Fields

	// Per-field accumulators (cardinality / count tracking).
	accs := make(map[string]*accumulator, len(fields))
	for j := range fields {
		f := &fields[j]
		if f.IsConst {
			continue // consts aren't projected to a Go field
		}
		a := &accumulator{Field: f}
		switch {
		case f.IsRoaring():
			// Bitmap lazily allocated on first value.
		case f.IsSlice():
			a.Slice = reflect.MakeSlice(reflect.SliceOf(goTypeReflect(f.GoType())), 0, 0)
		default:
			a.Val = reflect.New(goTypeReflect(f.GoType())).Elem()
		}
		accs[f.GoFieldName] = a
	}

	// Section channel is uniform across its fields (enforced by the
	// plan's channel-uniformity check); resolve it once for all attributes.
	ch := g.Channel()
	rf := ro.newRoleFilter(g.Section, ch)
	// tally counts the attributes each membership claims on this row, so the
	// slot arity can be checked before anything is projected (ADR-0146 D4).
	// It is keyed by membership rather than by field so a const — which has no
	// accumulator — is still counted.
	tally := make(map[string]int, len(fields))
	n := mustCall(attrs, "GetNumberOfAttributes", reflect.ValueOf(entityIdx(i)))[0].Int()
	for attrJ := range n {
		// Every membership on the attribute dispatches to its field, mirroring
		// the codegen switch — a multi-membership attribute feeds each matching
		// field. dispatchMemberships filters consts, which have no accumulator.
		for _, matchedField := range dispatchMemberships(membs, i, attrJ, fields, membIDs, ch, tally, rf) {
			a := accs[matchedField.GoFieldName]
			err = consumeValue(attrs, i, attrJ, matchedField, a)
			if err != nil {
				return
			}
		}
	}

	// Arity gate. A surplus attribute on a claimed slot means two producers
	// wrote into it; decoding anyway would silently concatenate a container or
	// drop an Option, which is the failure mode this check exists to stop.
	if err = checkSectionArity(c, g.Section, tally, func() []string {
		return observedMemberships(attrs, membs, i, ch)
	}); err != nil {
		return
	}

	// Project accumulators into the row.
	for _, a := range accs {
		err = projectAccumulator(row, a)
		if err != nil {
			return
		}
	}
	return
}

// checkSectionArity verifies every slot the contract declares for a section
// against the attributes the row actually carried for it.
//
// observed is called only on an UNDER-populated slot, to say what the section
// actually held. A slot that should be there and is not is the usual symptom of
// a membership lookup disagreeing with the writer's registry, and the ids alone
// make that diagnosable without a second run.
func checkSectionArity(c mappingplan.ReadContract, section string, tally map[string]int, observed func() []string) (err error) {
	for _, s := range c.Slots {
		if s.Section != section || s.OwnsSection {
			continue
		}
		got := tally[s.Membership]
		if s.Admits(got) {
			continue
		}
		if got < s.MinAttrs && observed != nil {
			return arityError(s, got, observed()...)
		}
		return arityError(s, got)
	}
	return
}

// forEachMembershipValue calls fn with every membership value carried by row
// i's attributes, in attribute order — the one walk shared by the detect
// tally, the arity gate's error path and InspectLookup, so no two readers of
// the membership columns can iterate them differently. Carrier channels carry
// per-row identity with no schema-side membership value and yield nothing.
func forEachMembershipValue(attrs, membs reflect.Value, i int, ch mappingplan.MembershipChannel, fn func(v reflect.Value)) {
	if ch.UsesCarrier() {
		return
	}
	method := "GetMembValue" + ch.AddMethodSuffix()
	n := mustCall(attrs, "GetNumberOfAttributes", reflect.ValueOf(entityIdx(i)))[0].Int()
	for attrJ := range n {
		seq := mustCall(membs, method, reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0]
		for _, v := range collectIterSeq(seq) {
			fn(v)
		}
	}
}

// observedMemberships lists the distinct memberships a section carries on one
// row — ref ids or verbatim names per its channel. Error path only.
func observedMemberships(attrs, membs reflect.Value, i int, ch mappingplan.MembershipChannel) (out []string) {
	embedsName := ch.EmbedsLiteralName()
	forEachMembershipValue(attrs, membs, i, ch, func(v reflect.Value) {
		var s string
		if embedsName {
			s = string(v.Bytes())
		} else {
			s = strconv.FormatUint(v.Uint(), 10)
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	})
	return
}

// arityError reports a slot whose attribute count falls outside what the write
// path can produce. The message names the slot and both bounds: the common
// cause is two components claiming one (section, membership), and the reader
// cannot tell whose attribute is whose.
func arityError(s mappingplan.Slot, got int, observed ...string) error {
	upper := "unbounded"
	if s.MaxAttrs != mappingplan.ArityUnbounded {
		upper = strconv.Itoa(s.MaxAttrs)
	}
	fields := strings.Join(s.GoFields, ", ")
	b := eb.Build().
		Str("section", s.Section).
		Str("membership", s.Membership).
		Int("got", got).
		Int("min", s.MinAttrs).
		Str("max", upper)
	if fields != "" {
		b = b.Str("fields", fields)
	}
	if got > s.MaxAttrs && s.MaxAttrs != mappingplan.ArityUnbounded {
		return b.Errorf("slot carries more attributes than the DTO admits — several producers claim this slot, so the reader cannot tell which attribute is this kind's")
	}
	if len(observed) > 0 {
		b = b.Str("sectionCarries", strings.Join(observed, ","))
		return b.Errorf("slot carries fewer attributes than the DTO requires — check the membership lookup resolves it to one of the memberships the section carries")
	}
	return b.Errorf("slot carries fewer attributes than the DTO requires")
}

// dispatchMemberships iterates the per-attribute membership channel (uint64 or
// []byte) and returns every DTO field whose membership matches — one entry per
// (membership value, matching field) pair, in seq order. Const fields are
// skipped (their value is fixed on the write side; nothing to project here).
//
// It mirrors the codegen-emitted <Kind>FillFromArrow, which loops the
// membership seq and switches per value:
//
//	for membID := range membsVar.GetMembValueLowCardRef(...) {
//	    switch membID {
//	    case kindFoo: <consume into Foo accumulator>
//	    case kindBar: <consume into Bar accumulator>
//	    }
//	}
//
// An attribute carrying memberships for both `foo` and `bar` feeds the value to
// both fields under either front-end. Codec-written wire never does this (both
// BuildEntities and Marshal emit exactly one membership per attribute), so for
// codec round-trips the result is identical to a first-match dispatch; the two
// paths now also agree for a third-party producer that attaches multiple
// memberships to one attribute.
// tally, when non-nil, receives one increment per (attribute, claimed
// membership) pair — including memberships claimed only by a const field,
// which has no accumulator to dispatch to. It is the input to the slot-arity
// gate (ADR-0146 D4); a membership no field claims is not counted, since no
// slot bounds it.
func dispatchMemberships(membs reflect.Value, i int, attrJ int64, fields []mappingplan.TaggedField, membIDs map[string]uint64, ch mappingplan.MembershipChannel, tally map[string]int, rf roleFilter) (matched []mappingplan.TaggedField) {
	// ch is the section's (uniform) membership channel, resolved once by
	// the caller — all fields in a section agree on it per the plan's
	// channel-uniformity check.
	method := "GetMembValue" + ch.AddMethodSuffix()
	seq := mustCall(membs, method, reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0]

	// The tally counts ATTRIBUTES per slot, so each membership this attribute
	// claims is counted once however many fields match it and however many
	// times it appears in the attribute's membership sequence.
	var claimed []string
	claim := func(memb string) {
		if tally == nil || slices.Contains(claimed, memb) {
			return
		}
		claimed = append(claimed, memb)
	}

	if ch.EmbedsLiteralName() {
		for _, v := range collectIterSeq(seq) {
			name := string(v.Bytes())
			if !rf.admitsVerbatim(name) {
				continue // a secondary membership annotates; it does not select
			}
			for _, f := range fields {
				if !f.Flags.Channel.EmbedsLiteralName() || f.LWMembership != name {
					continue
				}
				claim(name)
				if f.IsConst {
					continue // counted, but there is nothing to project
				}
				matched = append(matched, f)
			}
		}
		for _, memb := range claimed {
			tally[memb]++
		}
		return
	}

	for _, v := range collectIterSeq(seq) {
		id := v.Uint()
		if !rf.admitsRef(id) {
			continue // a secondary membership annotates; it does not select
		}
		for _, f := range fields {
			// A membership with no resolved id would compare equal to a wire id
			// of 0; require the resolution to have happened.
			resolved, ok := membIDs[f.LWMembership]
			if f.Flags.Channel.EmbedsLiteralName() || !ok || resolved != id {
				continue
			}
			claim(f.LWMembership)
			if f.IsConst {
				continue
			}
			matched = append(matched, f)
		}
	}
	for _, memb := range claimed {
		tally[memb]++
	}
	return
}

type accumulator struct {
	Field  *mappingplan.TaggedField
	Val    reflect.Value
	Slice  reflect.Value
	Bitmap reflect.Value
	Count  int
}

// readSingleValue performs one single-value read through the accessor
// goplan.SingleValueReadAccessor picks for the field's shape, and turns the
// value-count refusal that accessor may report into an error naming the
// field (ADR-0183 D5). The accessor's own error already carries the
// section, the entity and attribute index, and the offending element count;
// what it cannot know is which DTO field declared the value to be single,
// which is the half a consumer needs to act.
func readSingleValue(attrs reflect.Value, f mappingplan.TaggedField, i int, attrJ int64) (v reflect.Value, err error) {
	method, reportsMismatch := goplan.SingleValueReadAccessor(f)
	rets := mustCall(attrs, method, reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))
	if reportsMismatch {
		if e, _ := rets[len(rets)-1].Interface().(error); e != nil {
			err = eb.Build().Str("field", f.GoFieldName).Str("section", f.LWSection).Str("membership", f.LWMembership).Errorf("slot has an attribute carrying other than one value, but the field's `,unit` shape admits exactly one: %w", e)
			return
		}
	}
	v = rets[0]
	return
}

func consumeValue(attrs reflect.Value, i int, attrJ int64, f mappingplan.TaggedField, a *accumulator) (err error) {
	switch {
	case f.IsRoaring():
		seq := mustCall(attrs, "GetAttrValueValue", reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0]
		for _, v := range collectIterSeq(seq) {
			if !a.Bitmap.IsValid() {
				bm := newRoaringBitmap()
				a.Bitmap = bm
			}
			mustCall(a.Bitmap, "Add", v)
		}
	case f.IsSlice():
		seq := mustCall(attrs, "GetAttrValueValue", reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0]
		for _, v := range collectIterSeq(seq) {
			// Defensive copy for []byte elements (Arrow buffer aliasing).
			if goplan.CopyStrategy(f.GoType()) == goplan.CopyBytes {
				src := v.Bytes()
				cp := make([]byte, len(src))
				copy(cp, src)
				a.Slice = reflect.Append(a.Slice, reflect.ValueOf(cp))
			} else {
				a.Slice = reflect.Append(a.Slice, v)
			}
		}
	default:
		// Single-value read — accessor chosen by field shape, shared with
		// the codegen emitter via goplan.SingleValueReadAccessor.
		v, verr := readSingleValue(attrs, f, i, attrJ)
		if verr != nil {
			err = verr
			return
		}
		switch goplan.CopyStrategy(f.GoType()) {
		case goplan.CopyFixedByte:
			// Copy bytes into a fresh [N]byte array from the wire blob.
			arrType := goTypeReflect(f.GoType())
			arr := reflect.New(arrType).Elem()
			src := v.Bytes()
			for k := 0; k < arr.Len() && k < len(src); k++ {
				arr.Index(k).SetUint(uint64(src[k]))
			}
			a.Val = arr
		case goplan.CopyBytes:
			src := v.Bytes()
			cp := make([]byte, len(src))
			copy(cp, src)
			a.Val = reflect.ValueOf(cp)
		default:
			a.Val = v
		}
		a.Count++
	}
	return
}

func projectAccumulator(row reflect.Value, a *accumulator) (err error) {
	fld := row.FieldByName(a.Field.GoFieldName)
	switch {
	case a.Field.IsOption:
		if a.Count == 1 {
			fld.FieldByName("Val").Set(a.Val)
			fld.FieldByName("Has").SetBool(true)
		}
		// Else: leave as zero-value (Has=false).
	case a.Field.IsSlice():
		fld.Set(a.Slice)
	case a.Field.IsRoaring():
		if a.Bitmap.IsValid() {
			fld.Set(a.Bitmap)
		}
	default:
		if a.Count != 1 {
			err = eb.Build().Str("field", a.Field.GoFieldName).Errorf("expected exactly one occurrence per row")
			return
		}
		setScalarField(fld, a.Val)
	}
	return
}

func unmarshalMultiSubColumn(row reflect.Value, g goplan.SectionGroup, attrs, membs reflect.Value, i int, membIDs map[string]uint64, c mappingplan.ReadContract, ro readOptions) (err error) {
	if len(g.Memberships) != 1 {
		err = eb.Build().Str("section", g.Section).Errorf("multi-sub-column section with multiple memberships not supported")
		return
	}
	memb := g.Memberships[0]
	expectedID, hasID := membIDs[memb.LWMembership]

	type subAcc struct {
		Field   *mappingplan.TaggedField
		ColName string
		Val     reflect.Value
	}
	subs := make([]subAcc, 0, len(g.SubColumns))
	for j := range g.SubColumns {
		sc := &g.SubColumns[j]
		f := &sc.Fields[0]
		a := subAcc{Field: f, ColName: sc.Name}
		if !f.IsSlice() {
			a.Val = reflect.New(goTypeReflect(f.GoType())).Elem()
		}
		// Container sub-columns leave Val invalid until an attribute
		// matches — an N = 0 attribute reads back as a nil slice
		// (ADR-0101 D5).
		subs = append(subs, a)
	}

	// Dispatch on the section's (uniform) channel like the single-membership
	// path, instead of hard-coding GetMembValueLowCardRef + uint64-id matching.
	// The previous code never matched a verbatim membership (hasID==false),
	// skipping every attribute and failing every such DTO (review E-1).
	ch := g.Channel()
	rf := ro.newRoleFilter(g.Section, ch)
	method := "GetMembValue" + ch.AddMethodSuffix()
	embedsName := ch.EmbedsLiteralName()
	n := mustCall(attrs, "GetNumberOfAttributes", reflect.ValueOf(entityIdx(i)))[0].Int()
	count := 0
	for attrJ := range n {
		locals := make([]reflect.Value, len(subs))
		for k, s := range subs {
			locals[k] = mustCall(attrs, "GetAttrValue"+mappingplan.UpperFirst(s.ColName), reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0]
		}
		seq := mustCall(membs, method, reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0]
		for _, v := range collectIterSeq(seq) {
			if embedsName {
				name := string(v.Bytes())
				if name != memb.LWMembership || !rf.admitsVerbatim(name) {
					continue
				}
			} else {
				if !hasID || v.Uint() != expectedID || !rf.admitsRef(v.Uint()) {
					continue
				}
			}
			for k := range subs {
				if subs[k].Field.IsSlice() {
					// Container sub-column: the local holds the accessor's
					// iter.Seq; drain it into a fresh slice (ADR-0101 D5).
					subs[k].Val = sliceFromSeq(locals[k], subs[k].Field)
				} else {
					subs[k].Val = locals[k]
				}
			}
			count++
		}
	}
	// The slot's arity says it: exactly one attribute for a tuple with scalar
	// sub-columns, zero-or-one for an all-container tuple, whose attribute the
	// write side splices when every container is empty (ADR-0101 D2/D5).
	if slot, ok := c.Slot(g.Section, memb.LWMembership); ok {
		if !slot.Admits(count) {
			err = arityError(slot, count)
			return
		}
	} else if count != 1 {
		// No slot: a hand-built Plan the contract could not describe. Fall back
		// to the original rule rather than skipping the check entirely.
		err = eb.Build().Str("membership", memb.LWMembership).Int("count", count).Errorf("expected exactly one occurrence per row")
		return
	}
	for _, s := range subs {
		if !s.Val.IsValid() {
			continue // empty container / spliced row — the field stays a nil slice
		}
		setScalarField(row.FieldByName(s.Field.GoFieldName), s.Val)
	}
	return
}

// unmarshalTupleSection decodes a tuple-family section — a dynamic-membership
// tuple (ADR-0103/0109) or a nested static-membership section (Slice A). Every
// attribute claim admits belongs to the section's field — under Unmarshal
// every attribute, since PlanBuilder.Finish guarantees no other field of the
// kind targets the section; under ReadComponent those the tuple claims on a
// section other kinds share (ADR-0326 §SD4). Each decodes to ONE element, its
// sub-column values read positionally. A DYNAMIC
// tuple additionally distributes each attribute's memberships into the element's
// `@membership` fields (distributeTupleMemberships); a STATIC nested section has
// no such fields (its one membership is implied), so that step is skipped.
//
// The decoded elements are projected into the row by cardinality: Many → a slice
// (nil when zero); One → the struct value, requiring exactly one attribute
// unless the section is all-container (S=0) and spliced to zero.
func unmarshalTupleSection(row reflect.Value, g goplan.SectionGroup, ts goplan.TupleSpec, attrs, membs reflect.Value, i int, claim tupleClaim) (err error) {
	outFld := row.FieldByName(ts.GoField)

	var elemType reflect.Type
	switch ts.Cardinality {
	case mappingplan.AttrCardinalityOne:
		elemType = outFld.Type()
	case mappingplan.AttrCardinalityOptional:
		if outFld.Kind() == reflect.Pointer {
			elemType = outFld.Type().Elem()
		} else { // option.Option[S]
			vf, _ := outFld.Type().FieldByName("Val")
			elemType = vf.Type
		}
	default: // Many
		elemType = outFld.Type().Elem()
	}
	n := mustCall(attrs, "GetNumberOfAttributes", reflect.ValueOf(entityIdx(i)))[0].Int()
	elems := make([]reflect.Value, 0, n)
	for attrJ := range n {
		if !claim.claims(membs, i, attrJ) {
			continue
		}
		var elem reflect.Value
		if elem, err = unmarshalTupleElem(elemType, g, ts, attrs, membs, i, attrJ); err != nil {
			return
		}
		elems = append(elems, elem)
	}

	switch ts.Cardinality {
	case mappingplan.AttrCardinalityOne:
		// Exactly one attribute per row — unless the section is all-container
		// (no scalar sub-column) and spliced to zero, in which case the zero
		// value stays (the S=0 rule, mirroring unmarshalMultiSubColumn).
		want := len(g.ScalarSubColumns()) > 0
		if len(elems) > 1 || (want && len(elems) != 1) {
			err = eb.Build().Str("section", g.Section).Int("attrs", len(elems)).Errorf("cardinality-One nested section must carry exactly one attribute per row")
			return
		}
		if len(elems) == 1 {
			outFld.Set(elems[0])
		}
	case mappingplan.AttrCardinalityOptional:
		// Zero-or-one attribute. Absent (nil pointer / Has=false) stays the zero
		// value; present sets it. For an all-container Optional section a
		// present-but-empty value splices to zero and reads back as absent — the
		// S=0 splice is indistinguishable from absence on the wire.
		if len(elems) > 1 {
			err = eb.Build().Str("section", g.Section).Int("attrs", len(elems)).Errorf("Optional nested section must carry at most one attribute per row")
			return
		}
		if len(elems) == 1 {
			if outFld.Kind() == reflect.Pointer {
				p := reflect.New(outFld.Type().Elem())
				p.Elem().Set(elems[0])
				outFld.Set(p)
			} else { // option.Option[S]
				outFld.FieldByName("Has").SetBool(true)
				outFld.FieldByName("Val").Set(elems[0])
			}
		}
	default: // Many — a slice; nil when zero attributes.
		if len(elems) > 0 {
			out := reflect.MakeSlice(outFld.Type(), 0, len(elems))
			for _, e := range elems {
				out = reflect.Append(out, e)
			}
			outFld.Set(out)
		}
	}
	return
}

// unmarshalTupleElem decodes attribute attrJ of entity i into one tuple
// element: the sub-column values positionally — a `,unit` value through the
// single-value accessor (ADR-0326 §SD2), none for a value-less element
// (§SD3) — then the memberships one channel at a time, a mixed channel's one
// membership with its parameters decoded into `@params` (§SD1). Mirrors the
// generated writeTupleElemDecode.
func unmarshalTupleElem(elemType reflect.Type, g goplan.SectionGroup, ts goplan.TupleSpec, attrs, membs reflect.Value, i int, attrJ int64) (elem reflect.Value, err error) {
	elem = reflect.New(elemType).Elem()
	for k := range g.SubColumns {
		sc := &g.SubColumns[k]
		f := &sc.Fields[0]
		var local reflect.Value
		switch {
		case f.Flags.Unit:
			var v reflect.Value
			if v, err = readSingleValue(attrs, *f, i, attrJ); err != nil {
				return
			}
			local = copiedTupleScalar(v, f)
		case f.IsSlice():
			// Container sub-column: drain the Seq; an N = 0 container leaves
			// the local invalid so the element field stays nil.
			local = sliceFromSeq(mustCall(attrs, "GetAttrValue"+mappingplan.UpperFirst(sc.Name), reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0], f)
		default:
			local = copiedTupleScalar(mustCall(attrs, "GetAttrValue"+mappingplan.UpperFirst(sc.Name), reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0], f)
		}
		if !local.IsValid() {
			continue
		}
		// setScalarField bridges lane newtypes (a nested sub-column may be an
		// lw.IPv4 / lw.IPv6); a plain sub-column takes the fast path.
		setScalarField(elem.FieldByName(f.GoFieldName), local)
	}
	if len(ts.Memberships) > 0 {
		if err = distributeTupleMemberships(elem, ts, g.Section, membs, i, attrJ); err != nil {
			return
		}
	} else if ts.ParamsField != "" {
		// A static nested section on a mixed channel: only the parameters
		// are the element's.
		if _, err = readMixedTupleMembership(elem, ts, g.Section, g.Memberships[0].Flags.Channel, membs, i, attrJ); err != nil {
			return
		}
	}
	return
}

// readMixedTupleMembership reads a mixed channel's one membership of
// attribute attrJ and its parameters, decoding the parameters into the
// element's `@params` field; v is the membership's id or name.
func readMixedTupleMembership(elem reflect.Value, ts goplan.TupleSpec, section string, ch mappingplan.MembershipChannel, membs reflect.Value, i int, attrJ int64) (v reflect.Value, err error) {
	keys, raws := collectIterSeq2(mustCall(membs, "GetMembValue"+ch.CarrierReadMethodSuffix(), reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0])
	if len(keys) != 1 {
		err = eb.Build().Str("section", section).Str("channel", ch.AddMethodSuffix()).Int("got", len(keys)).Int("want", 1).Errorf("tuple attribute carries a different membership count than the element declares — membership count mismatch on read")
		return
	}
	fld := elem.FieldByName(ts.ParamsField)
	switch ts.ParamsGoType {
	case "string":
		fld.SetString(string(raws[0].Bytes()))
	case "[]byte":
		// A copy: the blob aliases the reused Arrow buffer.
		if b := raws[0].Bytes(); len(b) > 0 {
			fld.SetBytes(append([]byte(nil), b...))
		}
	default:
		params, perr := membership.DecodeParams(raws[0].Bytes())
		if perr != nil {
			err = eb.Build().Str("section", section).Errorf("decode the membership parameters: %w", perr)
			return
		}
		if params != nil {
			fld.Set(reflect.ValueOf(params))
		}
	}
	return keys[0], nil
}

// distributeTupleMemberships reads each membership channel's per-attribute Seq
// once and assigns the values to the element's `@membership` fields on that
// channel (ADR-0109 D3): a channel carrying a single repeated (slice) field
// takes the whole Seq (nil when empty); otherwise its fixed fields each take
// one value in declaration order and the Seq length must match exactly, else a
// count mismatch is an error. Channels are independent — an element may mix
// verbatim and ref channels (ADR-0109 D4).
func distributeTupleMemberships(elem reflect.Value, ts goplan.TupleSpec, section string, membs reflect.Value, i int, attrJ int64) (err error) {
	for _, ch := range ts.Channels() {
		if ch.UsesCarrier() {
			// A mixed channel carries the element's one membership, paired
			// with the parameters (ADR-0326 §SD1).
			var v reflect.Value
			if v, err = readMixedTupleMembership(elem, ts, section, ch, membs, i, attrJ); err != nil {
				return
			}
			setTupleMembScalar(elem, ts.Memberships[0], v)
			continue
		}
		vals := collectIterSeq(mustCall(membs, "GetMembValue"+ch.AddMethodSuffix(), reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0])
		fields := make([]mappingplan.TupleMembership, 0, len(ts.Memberships))
		for _, m := range ts.Memberships {
			if m.Channel == ch {
				fields = append(fields, m)
			}
		}
		if len(fields) == 1 && fields[0].IsSlice {
			setTupleMembSlice(elem, fields[0], vals)
			continue
		}
		if len(vals) != len(fields) {
			err = eb.Build().Str("section", section).Str("channel", ch.AddMethodSuffix()).Int("got", len(vals)).Int("want", len(fields)).Errorf("tuple attribute carries a different membership count than the element declares — membership count mismatch on read")
			return
		}
		for idx, m := range fields {
			setTupleMembScalar(elem, m, vals[idx])
		}
	}
	return
}

// copiedTupleScalar lifts one scalar sub-column value out of its Arrow
// buffer with the field's copy strategy — the same per-type rule
// consumeValue applies (a []byte scalar must not alias the reused Arrow
// buffer once it is retained inside a tuple element).
func copiedTupleScalar(v reflect.Value, f *mappingplan.TaggedField) reflect.Value {
	switch goplan.CopyStrategy(f.GoType()) {
	case goplan.CopyFixedByte:
		arr := reflect.New(goTypeReflect(f.GoType())).Elem()
		src := v.Bytes()
		for k := 0; k < arr.Len() && k < len(src); k++ {
			arr.Index(k).SetUint(uint64(src[k]))
		}
		return arr
	case goplan.CopyBytes:
		return reflect.ValueOf(append([]byte(nil), v.Bytes()...))
	default:
		return v
	}
}

// setTupleMembScalar decodes one wire membership value into a fixed
// `@membership` field: a uint64 id for a ref channel, or a verbatim name
// (copied out of the Arrow buffer) for a string / []byte field.
func setTupleMembScalar(elem reflect.Value, m mappingplan.TupleMembership, v reflect.Value) {
	fld := elem.FieldByName(m.GoField)
	switch m.GoType {
	case "uint64":
		fld.SetUint(v.Uint())
	case "[]byte":
		fld.SetBytes(append([]byte(nil), v.Bytes()...))
	default: // "string"
		fld.SetString(string(v.Bytes()))
	}
}

// setTupleMembSlice decodes a channel's whole membership Seq into a repeated
// (slice) `@membership` field — []uint64 ids for a ref channel, or []string /
// [][]byte verbatim names (copied out of the Arrow buffer). An empty Seq leaves
// the field nil.
func setTupleMembSlice(elem reflect.Value, m mappingplan.TupleMembership, vals []reflect.Value) {
	if len(vals) == 0 {
		return
	}
	fld := elem.FieldByName(m.GoField)
	elemType := fld.Type().Elem()
	out := reflect.MakeSlice(fld.Type(), 0, len(vals))
	for _, v := range vals {
		var ev reflect.Value
		switch m.GoType {
		case "uint64":
			ev = v
		case "[]byte":
			ev = reflect.ValueOf(append([]byte(nil), v.Bytes()...))
		default: // "string"
			ev = reflect.ValueOf(string(v.Bytes()))
		}
		// Bridge a marker newtype element ([]lw.Ref → convert uint64→lw.Ref).
		if ev.Type() != elemType && ev.Type().ConvertibleTo(elemType) {
			ev = ev.Convert(elemType)
		}
		out = reflect.Append(out, ev)
	}
	fld.Set(out)
}

// sliceFromSeq drains a reflected iter.Seq[T] into a []T value,
// defensively copying []byte elements out of the Arrow buffer (same
// rule as consumeValue's slice arm). Returns an invalid Value for an
// empty sequence so an N = 0 container attribute projects as nil.
func sliceFromSeq(seq reflect.Value, f *mappingplan.TaggedField) reflect.Value {
	vals := collectIterSeq(seq)
	if len(vals) == 0 {
		return reflect.Value{}
	}
	elemType := goTypeReflect(f.GoType())
	out := reflect.MakeSlice(reflect.SliceOf(elemType), 0, len(vals))
	copyBytes := goplan.CopyStrategy(f.GoType()) == goplan.CopyBytes
	fixedBytes := elemType.Kind() == reflect.Array && elemType.Elem().Kind() == reflect.Uint8
	for _, v := range vals {
		if copyBytes {
			src := v.Bytes()
			cp := make([]byte, len(src))
			copy(cp, src)
			out = reflect.Append(out, reflect.ValueOf(cp))
			continue
		}
		if fixedBytes && v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Uint8 {
			arr := reflect.New(elemType).Elem()
			reflect.Copy(arr, v)
			out = reflect.Append(out, arr)
			continue
		}
		out = reflect.Append(out, v)
	}
	return out
}

// unmarshalCarrierSection decodes a mixed / parametrized section (ADR-0008
// Cut-2, value shapes lifted per OQ#4). PlanBuilder guarantees one membership
// — one value+carrier field — per such section, so every attribute belongs to
// that field and no id matching is needed. The value field's shape selects the
// decode (mirroring the codegen emitter): scalar / Option pair one value with
// a scalar carrier; a container []T pairs N values (one attribute) with a
// scalar carrier. Carriers are scalar-only — one marshalltypes.X per attribute
// (ADR-0113 D1). The carrier's per-row membership data (id/name + params)
// comes from the combined Seq2 (mixed) or Seq (parametrized) accessor.
func unmarshalCarrierSection(row reflect.Value, g goplan.SectionGroup, attrs, membs reflect.Value, i int, c mappingplan.ReadContract) (err error) {
	var f *mappingplan.TaggedField
	for j := range g.SubColumns[0].Fields {
		if g.SubColumns[0].Fields[j].Flags.Channel.UsesCarrier() {
			f = &g.SubColumns[0].Fields[j]
			break
		}
	}
	if f == nil {
		err = eb.Build().Str("section", g.Section).Errorf("carrier section has no value field")
		return
	}

	readMethod := "GetMembValue" + f.Flags.Channel.CarrierReadMethodSuffix()
	carrierType := carrierStructType(row, f)
	n := mustCall(attrs, "GetNumberOfAttributes", reflect.ValueOf(entityIdx(i)))[0].Int()

	// A carrier section carries exactly one membership (resolveCarriers), so
	// every attribute in it belongs to this slot and the count is the section's
	// attribute count. Without this gate a second attribute silently
	// concatenated into the container arm and silently overwrote the scalar
	// arm's carrier (ADR-0146 D4).
	if slot, ok := c.Slot(g.Section, f.LWMembership); ok && !slot.Admits(int(n)) {
		err = arityError(slot, int(n))
		return
	}

	switch {
	case f.IsSlice():
		// Container: one attribute carrying N values (a Seq) + one carrier.
		valSlice := reflect.MakeSlice(reflect.SliceOf(goTypeReflect(f.GoType())), 0, 0)
		carrierVal := reflect.New(carrierType).Elem()
		for attrJ := range n {
			if cv, ok := readCarrierStruct(membs, f, carrierType, readMethod, i, attrJ); ok {
				carrierVal = cv
			}
			seq := mustCall(attrs, "GetAttrValueValue", reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0]
			for _, v := range collectIterSeq(seq) {
				if goplan.CopyStrategy(f.GoType()) == goplan.CopyBytes {
					valSlice = reflect.Append(valSlice, reflect.ValueOf(append([]byte(nil), v.Bytes()...)))
				} else {
					valSlice = reflect.Append(valSlice, v)
				}
			}
		}
		row.FieldByName(f.GoFieldName).Set(valSlice)
		row.FieldByName(f.CarrierField).Set(carrierVal)

	default:
		// Scalar value (exactly one attribute) or Option (zero or one). The
		// carrier column gets one entry per row regardless (zero when absent).
		valAcc := reflect.New(goTypeReflect(f.GoType())).Elem()
		carrierVal := reflect.New(carrierType).Elem()
		count := 0
		for attrJ := range n {
			cv, ok := readCarrierStruct(membs, f, carrierType, readMethod, i, attrJ)
			if !ok {
				continue
			}
			carrierVal = cv
			valAcc, err = readCarrierValue(attrs, f, i, attrJ)
			if err != nil {
				return
			}
			count++
		}
		if f.IsOption {
			optFld := row.FieldByName(f.GoFieldName)
			if count == 1 {
				optFld.FieldByName("Val").Set(valAcc)
				optFld.FieldByName("Has").SetBool(true)
			}
			// else: leave the zero value (Has=false).
		} else {
			if count != 1 {
				err = eb.Build().Str("field", f.GoFieldName).Errorf("expected exactly one occurrence per row for a mixed/parametrized value")
				return
			}
			row.FieldByName(f.GoFieldName).Set(valAcc)
		}
		row.FieldByName(f.CarrierField).Set(carrierVal)
	}
	return
}

// carrierStructType returns the carrier struct reflect.Type — carriers are
// scalar fields (one marshalltypes.X per attribute), so this is the field
// type directly.
func carrierStructType(row reflect.Value, f *mappingplan.TaggedField) reflect.Type {
	return row.FieldByName(f.CarrierField).Type()
}

// readCarrierStruct reconstructs one carrier struct (value of carrierType)
// from the per-attribute membership accessor. Returns ok=false when the
// attribute carries no membership (e.g. an absent Option). Parametrized
// channels read a single Seq[[]byte] (params only); mixed channels read the
// Seq2 (membership value, params).
func readCarrierStruct(membs reflect.Value, f *mappingplan.TaggedField, carrierType reflect.Type, readMethod string, i int, attrJ int64) (reflect.Value, bool) {
	carrierVal := reflect.New(carrierType).Elem()
	seq := mustCall(membs, readMethod, reflect.ValueOf(entityIdx(i)), reflect.ValueOf(attributeIdx(attrJ)))[0]
	if f.Flags.Channel.CarrierValueField() == "" {
		blobs := collectIterSeq(seq)
		if len(blobs) == 0 {
			return reflect.Value{}, false
		}
		carrierVal.FieldByName("Params").SetBytes(append([]byte(nil), blobs[0].Bytes()...))
		return carrierVal, true
	}
	keys, params := collectIterSeq2(seq)
	if len(keys) == 0 {
		return reflect.Value{}, false
	}
	valField := carrierVal.FieldByName(f.Flags.Channel.CarrierValueField())
	if f.Flags.Channel.CarrierValueIsBytes() {
		valField.SetBytes(append([]byte(nil), keys[0].Bytes()...)) // verbatim name — copy out of the Arrow buffer
	} else {
		valField.SetUint(keys[0].Uint())
	}
	carrierVal.FieldByName("Params").SetBytes(append([]byte(nil), params[0].Bytes()...))
	return carrierVal, true
}

// readCarrierValue reads a single section value for attribute attrJ into a
// value of f's Go type, applying the per-type copy strategy.
func readCarrierValue(attrs reflect.Value, f *mappingplan.TaggedField, i int, attrJ int64) (out reflect.Value, err error) {
	// The accessor choice mirrors the codegen emitter's, shared via
	// goplan.SingleValueReadAccessor, so the two front-ends read the same
	// accessor and refuse the same values.
	v, err := readSingleValue(attrs, *f, i, attrJ)
	if err != nil {
		return
	}
	switch goplan.CopyStrategy(f.GoType()) {
	case goplan.CopyFixedByte:
		arr := reflect.New(goTypeReflect(f.GoType())).Elem()
		src := v.Bytes()
		for k := 0; k < arr.Len() && k < len(src); k++ {
			arr.Index(k).SetUint(uint64(src[k]))
		}
		out = arr
	case goplan.CopyBytes:
		out = reflect.ValueOf(append([]byte(nil), v.Bytes()...))
	default:
		out = v
	}
	return
}

// goTypeReflect maps the source-form Go type name back to the
// corresponding reflect.Type. Inverse of reflectGoTypeName for the
// types Unmarshal needs to instantiate accumulators for.
func goTypeReflect(name string) reflect.Type {
	if n, ok := goplan.FixedByteArrayLen(name); ok {
		return reflect.ArrayOf(n, reflect.TypeFor[byte]())
	}
	switch name {
	case "uint8":
		return reflect.TypeFor[uint8]()
	case "uint16":
		return reflect.TypeFor[uint16]()
	case "uint32":
		return reflect.TypeFor[uint32]()
	case "uint64":
		return reflect.TypeFor[uint64]()
	case "int8":
		return reflect.TypeFor[int8]()
	case "int16":
		return reflect.TypeFor[int16]()
	case "int32":
		return reflect.TypeFor[int32]()
	case "int64":
		return reflect.TypeFor[int64]()
	case "float32":
		return reflect.TypeFor[float32]()
	case "float64":
		return reflect.TypeFor[float64]()
	case "bool":
		return reflect.TypeFor[bool]()
	case "string":
		return reflect.TypeFor[string]()
	case "time.Time":
		return reflect.TypeFor[time.Time]()
	case "[]byte":
		return reflect.TypeFor[[]byte]()
	}
	return nil
}

// collectIterSeq drains an iter.Seq[T] returned via reflect into a
// []reflect.Value. The iter.Seq's element type T determines the
// reflect.Type of each entry (uint64 for ref membership, []byte for
// verbatim membership, T for GetAttrValueValue).
//
// Implementation builds a yield closure via reflect.MakeFunc that
// appends into the collector, then calls the seq with it.
func collectIterSeq(seq reflect.Value) (out []reflect.Value) {
	seqType := seq.Type()
	yieldType := seqType.In(0)
	yield := reflect.MakeFunc(yieldType, func(args []reflect.Value) []reflect.Value {
		out = append(out, args[0])
		return []reflect.Value{reflect.ValueOf(true)}
	})
	seq.Call([]reflect.Value{yield})
	return
}

// collectIterSeq2 drains an iter.Seq2[K, V] returned via reflect into
// parallel key/value slices — the carrier channels' combined accessor
// yields (membership-value, params) pairs this way.
func collectIterSeq2(seq reflect.Value) (keys, vals []reflect.Value) {
	yieldType := seq.Type().In(0) // func(K, V) bool
	yield := reflect.MakeFunc(yieldType, func(args []reflect.Value) []reflect.Value {
		keys = append(keys, args[0])
		vals = append(vals, args[1])
		return []reflect.Value{reflect.ValueOf(true)}
	})
	seq.Call([]reflect.Value{yield})
	return
}

// entityIdx / attributeIdx wrap int / int64 to the raruntime's
// typed-int constructors so reflect.Value.Call sees the exact
// parameter type the ra method signature declares.
func entityIdx(i int) raruntime.EntityIdx         { return raruntime.EntityIdx(i) }
func attributeIdx(i int64) raruntime.AttributeIdx { return raruntime.AttributeIdx(i) }

// newRoaringBitmap returns a reflect.Value wrapping a freshly
// allocated *roaring.Bitmap. Direct import — every in-tree DTO that
// declares a roaring field already pulls the dependency in.
func newRoaringBitmap() reflect.Value {
	return reflect.ValueOf(roaring.New())
}
