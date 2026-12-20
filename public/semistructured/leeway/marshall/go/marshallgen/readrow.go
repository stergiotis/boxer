package marshallgen

import (
	"fmt"
	"strings"

	"github.com/stergiotis/boxer/public/semistructured/leeway/mappingplan"
	"github.com/stergiotis/boxer/public/semistructured/leeway/marshall/go/goplan"
)

// ReadRow: the presence-gated single-row twin of FillFromArrow (ADR-0100 S2),
// for a kind carried as an optional component of a FAT table rather than as a
// kind-homogeneous batch. It reuses the fill side's match loops and attaches
// presence-tolerant tails.

// ReadRowSupported reports whether <Kind>ReadRow is emitted for the plan,
// and the reason when it is not. Shared with downstream generators
// (recordstore/gen) so the store generator and this emission cannot
// disagree about coverage. Carrier (mixed / parametrized) channels are not
// covered yet; a plain-only kind has no sections to read, and a const-only
// kind is rejected because the match loops skip consts — presence could
// never be set, so the component would read back permanently absent.
func ReadRowSupported(plan *mappingplan.Plan) (ok bool, reason string) {
	if len(plan.Fields) == 0 {
		return false, "plain-only kind (no tagged sections)"
	}
	if !plan.HasNonConstField() {
		return false, "const-only kind (no non-const field can set presence)"
	}
	for _, f := range plan.Fields {
		// A tuple field reads by claiming its attributes (ADR-0326 §SD4); a
		// flat field on a carrier channel pairs with a carrier ReadRow does
		// not decode.
		if f.TupleField == "" && f.Flags.Channel.UsesCarrier() {
			return false, fmt.Sprintf("field %s uses a carrier channel", f.GoFieldName)
		}
	}
	return true, ""
}

// writeReadRowHelper emits <Kind>ReadRow: the presence-gated single-row
// twin of FillFromArrow. Where FillFromArrow decodes kind-homogeneous
// batches (a row lacking a scalar/unit field is an error), ReadRow reads
// one row of a FAT table on which the kind is an optional component
// (ADR-0075): a row carrying none of the kind's slots yields present=false;
// a row carrying some of them but lacking a required one is an error naming
// the absent slots; a slot carrying more attributes than the DTO's shape
// admits is an error — for every shape, containers included (ADR-0146 D4;
// duplicated container memberships used to concatenate silently). Fields
// bound to plain columns are left at their zero value — the caller owns the
// envelope.
func writeReadRowHelper(sb *strings.Builder, plan *mappingplan.Plan, mode EmitModeE) (err error) {
	kind := kindIdent(plan.KindType, mode)
	if ok, reason := ReadRowSupported(plan); !ok {
		linef(sb, 0, "// %sReadRow is not emitted: %s.\n", kind, reason)
		return
	}
	groups := goplan.ComputeGroups(plan)
	contract, err := mappingplan.DeriveReadContract(plan)
	if err != nil {
		return
	}
	req := readRowRequired{contract: contract, track: tracksAbsentSlots(contract)}

	linef(sb, 0, "// %sReadRow reads row i as one optional %s component: presence-", kind, plan.KindType)
	line(sb, 0, "// gated (a row carrying none of the kind's slots yields")
	line(sb, 0, "// present=false), membership-matched. A row carrying some of the")
	line(sb, 0, "// kind's slots but lacking a required one is an error naming the")
	line(sb, 0, "// absent slots. A slot carrying more")
	line(sb, 0, "// attributes than this kind's shape admits is an error, for every")
	line(sb, 0, "// shape including containers. Plain-")
	line(sb, 0, "// bound fields stay zero — the caller owns the envelope. The")
	line(sb, 0, "// Attrs/Membs readers bind by type inference at the call site, as")
	line(sb, 0, "// with FillFromArrow.")
	linef(sb, 0, "func %sReadRow[", kind)
	for _, g := range groups {
		method := methodFor(g.Section)
		linef(sb, 1, "%sAttrs %s%sAttrsReadI,", method, kind, method)
		linef(sb, 1, "%sMembs %s%sMembsReadI,", method, kind, method)
	}
	line(sb, 0, "](")
	line(sb, 1, "i int,")
	for _, g := range groups {
		method := methodFor(g.Section)
		linef(sb, 1, "%sAttrs %sAttrs,", lowerFirst(method), method)
		linef(sb, 1, "%sMembs %sMembs,", lowerFirst(method), method)
	}
	linef(sb, 0, ") (row %s, present bool, err error) {", plan.KindType)
	// A required slot (mappingplan.Slot.Required) the row lacks is recorded
	// by its label; whether that makes the row absent or broken is decided
	// at the end, once presence is known.
	if req.track {
		line(sb, 1, "var absentSlots []string")
	}

	for _, g := range groups {
		method := methodFor(g.Section)
		attrsVar := lowerFirst(method) + "Attrs"
		membsVar := lowerFirst(method) + "Membs"
		prefix := lowerFirst(method)
		linef(sb, 1, "// --- %s. ---", g.Section)
		if ts, ok := g.TupleSpec(); ok {
			writeReadRowTuple(sb, g, ts, attrsVar, membsVar, prefix, req)
			continue
		}
		if len(g.SubColumns) > 1 {
			var subs []multiSub
			var memb mappingplan.TaggedField
			subs, memb, err = writeMultiSubMatchLoops(sb, g, attrsVar, membsVar, prefix)
			if err != nil {
				return
			}
			linef(sb, 1, "if %s%sCount > 1 {", prefix, memb.GoFieldName)
			linef(sb, 2, "err = eb.Build().Int(\"row\", i).Str(\"membership\", %q).Errorf(\"occurs more than once on the row\")", memb.LWMembership)
			line(sb, 2, "return\n\t}")
			linef(sb, 1, "if %s%sCount == 1 {", prefix, memb.GoFieldName)
			for _, s := range subs {
				linef(sb, 2, "row.%s = %s", s.Field.GoFieldName, wrapFromPlain(prefix+s.Field.GoFieldName+"Val", s.Field.GoMarkerType))
			}
			line(sb, 2, "present = true")
			req.writeElse(sb, memb.LWSection, memb.LWMembership)
			line(sb, 1, "}")
			continue
		}
		fields := writeSectionMatchLoops(sb, g, attrsVar, membsVar, prefix, true)
		for _, f := range fields {
			writeReadRowFieldFinish(sb, f, prefix, req)
		}
	}
	if req.track {
		line(sb, 1, "if len(absentSlots) > 0 {")
		line(sb, 2, "if !present {")
		linef(sb, 3, "return %s{}, false, nil", plan.KindType)
		line(sb, 2, "}")
		linef(sb, 2, "err = eb.Build().Int(\"row\", i).Str(\"kind\", %q).Strs(\"absentSlots\", absentSlots).Errorf(\"the row carries some of %s's slots but lacks the required %%q\", absentSlots)", plan.KindName, plan.KindName)
		linef(sb, 2, "return %s{}, false, err", plan.KindType)
		line(sb, 1, "}")
	}
	line(sb, 1, "return")
	line(sb, 0, "}\n")
	return
}

// readRowRequired answers, for the slots ReadRow emits, whether the read
// contract requires them; track is false when no row can carry some of the
// kind's slots while lacking a required one.
type readRowRequired struct {
	contract mappingplan.ReadContract
	track    bool
}

// tracksAbsentSlots reports whether a row can carry some but not all of the
// contract's required slots: there is at least one required slot and at
// least two slots in all.
func tracksAbsentSlots(c mappingplan.ReadContract) bool {
	if len(c.Slots) < 2 {
		return false
	}
	for _, s := range c.Slots {
		if enforcedRequired(s) {
			return true
		}
	}
	return false
}

// enforcedRequired reports whether ReadRow treats the slot as required: every
// required slot except a dynamic-membership tuple's, whose elements carry
// their own memberships, so the read-back SQL has no literal to require
// either.
func enforcedRequired(s mappingplan.Slot) bool {
	return s.Required() && !(s.OwnsSection && s.Membership == "")
}

// writeElse emits the else branch recording the slot as absent, when the
// contract requires it and absence is tracked.
func (inst readRowRequired) writeElse(sb *strings.Builder, section, membership string) {
	if !inst.track {
		return
	}
	s, ok := inst.contract.Slot(section, membership)
	if !ok || !enforcedRequired(s) {
		return
	}
	line(sb, 1, "} else {")
	linef(sb, 2, "absentSlots = append(absentSlots, %q)", slotLabel(s.Section, s.Membership))
}

// slotLabel names a slot as mappingplan.ReadContract.String does.
func slotLabel(section, membership string) string {
	if membership == "" {
		return section
	}
	return section + "@" + membership
}

// writeReadRowFieldFinish emits the presence-tolerant tail for one field
// after writeSectionMatchLoops: assign into the row and mark the
// component present on a match; leave the zero value (never error) on
// absence; error on a slot carrying more attributes than the shape admits.
func writeReadRowFieldFinish(sb *strings.Builder, f mappingplan.TaggedField, prefix string, req readRowRequired) {
	// ReadRow reads an optional component, so absence is reported through
	// `present`, not as an error; only surplus is refused. Emitted for every
	// shape now — a container's duplicate memberships used to concatenate
	// silently (ADR-0146 D4).
	writeSlotArityCheck(sb, f, prefix, false, -1)
	switch {
	case f.IsOption:
		linef(sb, 1, "if %s%sCount == 1 {", prefix, f.GoFieldName)
		// Field assignment, not option.Some — the generated file does not
		// import the option package (same idiom as Row / Append).
		linef(sb, 2, "row.%s.Val = %s", f.GoFieldName, wrapFromPlain(prefix+f.GoFieldName+"Val", f.GoMarkerType))
		linef(sb, 2, "row.%s.Has = true", f.GoFieldName)
		line(sb, 2, "present = true")
		line(sb, 1, "}")
	case f.IsSlice():
		linef(sb, 1, "if %s%sSlice != nil {", prefix, f.GoFieldName)
		linef(sb, 2, "row.%s = %s%sSlice", f.GoFieldName, prefix, f.GoFieldName)
		line(sb, 2, "present = true")
		line(sb, 1, "}")
	case f.IsRoaring():
		linef(sb, 1, "if %s%sBitmap != nil {", prefix, f.GoFieldName)
		linef(sb, 2, "row.%s = %s%sBitmap", f.GoFieldName, prefix, f.GoFieldName)
		line(sb, 2, "present = true")
		line(sb, 1, "}")
	default:
		// The surplus gate above covers the duplicate case.
		linef(sb, 1, "if %s%sCount == 1 {", prefix, f.GoFieldName)
		linef(sb, 2, "row.%s = %s", f.GoFieldName, wrapFromPlain(prefix+f.GoFieldName+"Val", f.GoMarkerType))
		line(sb, 2, "present = true")
		req.writeElse(sb, f.LWSection, f.LWMembership)
		line(sb, 1, "}")
	}
}

// writeReadRowTuple emits ReadRow's read of a tuple section on a table
// whose sections other kinds share (ADR-0326 §SD4).
func writeReadRowTuple(sb *strings.Builder, g goplan.SectionGroup, ts goplan.TupleSpec, attrsVar, membsVar, prefix string, req readRowRequired) {
	elemsVar := prefix + ts.GoField + "Elems"
	linef(sb, 1, "var %s []%s", elemsVar, ts.StructType)
	linef(sb, 1, "n%s := %s.GetNumberOfAttributes(raruntime.EntityIdx(i))", prefix, attrsVar)
	linef(sb, 1, "for attrJ := int64(0); attrJ < n%s; attrJ++ {", prefix)
	claimVar := prefix + "Claimed"
	linef(sb, 2, "%s := false", claimVar)
	seq := func(ch mappingplan.MembershipChannel) (accessor string, pair bool) {
		suffix := ch.AddMethodSuffix()
		if ch.UsesCarrier() {
			suffix, pair = ch.CarrierReadMethodSuffix(), true
		}
		return fmt.Sprintf("%s.GetMembValue%s(raruntime.EntityIdx(i), raruntime.AttributeIdx(attrJ))", membsVar, suffix), pair
	}
	if len(ts.Memberships) > 0 {
		for _, ch := range ts.Channels() {
			accessor, _ := seq(ch)
			linef(sb, 2, "for range %s {", accessor)
			linef(sb, 3, "%s = true", claimVar)
			line(sb, 3, "break")
			line(sb, 2, "}")
		}
	} else {
		f := sectionMembership(g)
		ch := f.Flags.Channel
		// A mixed channel's accessor yields (id or name, parameters); the
		// range binds the first.
		accessor, _ := seq(ch)
		match := "mv == " + f.KindVar()
		if ch.EmbedsLiteralName() || ch.CarrierValueIsBytes() {
			match = fmt.Sprintf("string(mv) == %q", f.LWMembership)
		}
		linef(sb, 2, "for mv := range %s {", accessor)
		linef(sb, 3, "if %s {", match)
		linef(sb, 4, "%s = true", claimVar)
		line(sb, 4, "break")
		line(sb, 3, "}")
		line(sb, 2, "}")
	}
	linef(sb, 2, "if !%s {", claimVar)
	line(sb, 3, "continue")
	line(sb, 2, "}")
	elemFields := writeTupleElemDecode(sb, 2, g, ts, attrsVar, membsVar, prefix)
	linef(sb, 2, "%s = append(%s, %s{", elemsVar, elemsVar, ts.StructType)
	for _, f := range elemFields {
		linef(sb, 3, "%s,", f)
	}
	line(sb, 2, "})")
	line(sb, 1, "}")

	switch ts.Cardinality {
	case mappingplan.AttrCardinalityOne, mappingplan.AttrCardinalityOptional:
		linef(sb, 1, "if len(%s) > 1 {", elemsVar)
		linef(sb, 2, `err = eb.Build().Int("row", i).Str("section", %q).Int("attrs", len(%s)).Errorf("a single nested section carries more than one attribute on the row")`, g.Section, elemsVar)
		line(sb, 2, "return")
		line(sb, 1, "}")
		linef(sb, 1, "if len(%s) == 1 {", elemsVar)
		if ts.Cardinality == mappingplan.AttrCardinalityOne {
			linef(sb, 2, "row.%s = %s[0]", ts.GoField, elemsVar)
		} else if ts.OptionalPtr {
			linef(sb, 2, "v := %s[0]", elemsVar)
			linef(sb, 2, "row.%s = &v", ts.GoField)
		} else {
			linef(sb, 2, "row.%s.Val = %s[0]", ts.GoField, elemsVar)
			linef(sb, 2, "row.%s.Has = true", ts.GoField)
		}
		line(sb, 2, "present = true")
		req.writeElse(sb, g.Section, "")
		line(sb, 1, "}")
	default: // Many
		linef(sb, 1, "if len(%s) > 0 {", elemsVar)
		linef(sb, 2, "row.%s = %s", ts.GoField, elemsVar)
		line(sb, 2, "present = true")
		line(sb, 1, "}")
	}
}
