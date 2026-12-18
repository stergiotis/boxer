package clickhouse

import (
	"fmt"
	"strings"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	ddl2 "github.com/stergiotis/boxer/public/semistructured/leeway/ddl"
	encodingaspects2 "github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
)

type TechnologySpecificCodeGenerator struct {
	membershipRepresentation common.TechnologySpecificMembershipSetGenI
	codeBuilder              *strings.Builder
	typeProlog               string
	typeEpilog               string
}

func (inst *TechnologySpecificCodeGenerator) GetEncodingHintImplementationStatus(hint encodingaspects2.AspectE) (status common.ImplementationStatusE, msg string) {
	switch hint {
	case encodingaspects2.AspectDeltaEncoding,
		encodingaspects2.AspectDoubleDeltaEncoding,
		encodingaspects2.AspectLightGeneralCompression,
		encodingaspects2.AspectUltraLightGeneralCompression,
		encodingaspects2.AspectHeavyGeneralCompression,
		encodingaspects2.AspectUltraHeavyGeneralCompression,
		encodingaspects2.AspectInterRecordLowCardinality,
		encodingaspects2.AspectIntraRecordLowCardinality,
		encodingaspects2.AspectLightBiasSmallInteger,
		encodingaspects2.AspectHeavyBiasSmallInteger,
		encodingaspects2.AspectUltraLightSlowlyChangingFloat,
		encodingaspects2.AspectLightSlowlyChangingFloat,
		encodingaspects2.AspectHeavySlowlyChangingFloat,
		encodingaspects2.AspectUltraHeavySlowlyChangingFloat:
		return common.ImplementationStatusFull, ""
	}
	return common.ImplementationStatusNotImplemented, ""
}
func (inst *TechnologySpecificCodeGenerator) CheckTypeCompatibility(canonicalType canonicaltypes.PrimitiveAstNodeI) (compatible bool, msg string) {
	b := inst.codeBuilder
	inst.codeBuilder = &strings.Builder{}
	u := inst.GenerateType(canonicalType)
	compatible = u == nil
	if u != nil {
		msg = u.Error()
	}
	inst.codeBuilder = b
	return
}

func (inst *TechnologySpecificCodeGenerator) ResolveMembership(s common.MembershipSpecE) (ct1 canonicaltypes.PrimitiveAstNodeI, hint1 encodingaspects2.AspectSet, colRole1 common.ColumnRoleE, ct2 canonicaltypes.PrimitiveAstNodeI, hint2 encodingaspects2.AspectSet, colRole2 common.ColumnRoleE, cardRole common.ColumnRoleE, err error) {
	return inst.membershipRepresentation.ResolveMembership(s)
}

func (inst *TechnologySpecificCodeGenerator) GenerateType(canonicalType canonicaltypes.PrimitiveAstNodeI) (err error) {
	switch ct := canonicalType.(type) {
	case canonicaltypes.MachineNumericTypeAstNode:
		err = inst.generateMachineNumericType(ct.BaseType, ct.Width, ct.ByteOrderModifier, ct.ScalarModifier)
	case canonicaltypes.StringAstNode:
		err = inst.generateStringType(ct.BaseType, ct.WidthModifier, ct.Width, ct.ScalarModifier)
	case canonicaltypes.TemporalTypeAstNode:
		err = inst.generateTemporalType(ct.BaseType, ct.Width, ct.ScalarModifier)
	case canonicaltypes.NetworkTypeAstNode:
		err = inst.generateNetworkType(ct)
	default:
		err = eb.Build().Stringer("canonicalType", canonicalType).Str("technology", inst.GetTechnology().Name).Type("canonicalType", canonicalType).Errorf("unable to generate ddl code: %w", common.ErrNotImplemented)
	}
	return
}

// generateColumnType writes the column's ClickHouse type alone — Array(…)
// around a tagged lane's element type, LowCardinality(…) per the encoding
// hints — with no CODEC clause. It is the half of a column declaration a
// view shares with the table (ComposeCreateView casts to it).
func (inst *TechnologySpecificCodeGenerator) generateColumnType(canonicalType canonicaltypes.PrimitiveAstNodeI, hints encodingaspects2.AspectSet, list bool) (err error) {
	lowCard := false
	for _, hint := range encodingaspects2.IterateAspects(hints) {
		switch hint {
		case encodingaspects2.AspectInterRecordLowCardinality, encodingaspects2.AspectIntraRecordLowCardinality:
			lowCard = true
		}
	}
	if list {
		inst.typeProlog = "Array("
		inst.typeEpilog = ")"
	}
	if lowCard {
		inst.typeProlog += "LowCardinality("
		inst.typeEpilog += ")"
	}
	if list {
		canonicalTypeScalar := canonicaltypes.DemoteToScalarPrim(canonicalType)
		err = inst.GenerateType(canonicalTypeScalar)
	} else {
		err = inst.GenerateType(canonicalType)
	}
	inst.typeProlog = ""
	inst.typeEpilog = ""
	if err != nil {
		err = eh.Errorf("unable to generate type: %w", err)
	}
	return
}

func (inst *TechnologySpecificCodeGenerator) generateTypeAndCodec(canonicalType canonicaltypes.PrimitiveAstNodeI, hints encodingaspects2.AspectSet, list bool) (err error) {
	compr := 0
	delta := 0
	floatc := 0
	biased := 0
	for _, hint := range encodingaspects2.IterateAspects(hints) {
		switch hint {
		case encodingaspects2.AspectUltraLightGeneralCompression:
			compr = max(compr, 1)
		case encodingaspects2.AspectLightGeneralCompression:
			compr = max(compr, 2)
		case encodingaspects2.AspectHeavyGeneralCompression:
			compr = max(compr, 3)
		case encodingaspects2.AspectUltraHeavyGeneralCompression:
			compr = 4
		case encodingaspects2.AspectDeltaEncoding:
			delta = max(delta, 1)
		case encodingaspects2.AspectDoubleDeltaEncoding:
			delta = max(delta, 2)
		case encodingaspects2.AspectUltraLightSlowlyChangingFloat:
			floatc = max(floatc, 1)
		case encodingaspects2.AspectLightSlowlyChangingFloat:
			floatc = max(floatc, 2)
		case encodingaspects2.AspectHeavySlowlyChangingFloat:
			floatc = max(floatc, 3)
		case encodingaspects2.AspectUltraHeavySlowlyChangingFloat:
			floatc = 4
		case encodingaspects2.AspectLightBiasSmallInteger:
			biased = 1
		case encodingaspects2.AspectHeavyBiasSmallInteger:
			biased = 2
		}
	}
	b := inst.codeBuilder
	err = inst.generateColumnType(canonicalType, hints, list)
	if err != nil {
		return
	}

	// Classify the (scalar element) type for codec<->type compatibility gating:
	// Gorilla/FPC are float-only and T64 is integer-only; ClickHouse rejects the
	// mismatched combinations. The aspect-support filter is type-blind, so guard
	// here and skip an inapplicable transform rather than emit invalid DDL
	// (review D-4).
	scalarType := canonicalType
	if list {
		scalarType = canonicaltypes.DemoteToScalarPrim(canonicalType)
	}
	isFloat, isInteger, isT64Eligible, isDeltaEligible := false, false, false, false
	switch t := scalarType.(type) {
	case canonicaltypes.MachineNumericTypeAstNode:
		switch t.BaseType {
		case canonicaltypes.BaseTypeMachineNumericFloat:
			isFloat = true
			isDeltaEligible = t.Width <= 64
		case canonicaltypes.BaseTypeMachineNumericUnsigned, canonicaltypes.BaseTypeMachineNumericSigned:
			isInteger = true
			isT64Eligible = t.Width <= 64
			isDeltaEligible = t.Width <= 64
		}
	case canonicaltypes.TemporalTypeAstNode:
		isDeltaEligible = true
	}

	codecChain := make([]string, 1, 6)
	codecChain[0] = " CODEC("
	if isDeltaEligible {
		switch delta {
		case 1:
			codecChain = append(codecChain, "Delta")
		case 2:
			codecChain = append(codecChain, "DoubleDelta")
		}
	}
	if isFloat {
		switch floatc {
		case 1:
			codecChain = append(codecChain, "FPC(4)")
		case 2:
			codecChain = append(codecChain, "FPC(12)")
		case 3, 4:
			codecChain = append(codecChain, "Gorilla")
		}
	}
	if isInteger && isT64Eligible {
		switch biased {
		case 1, 2:
			codecChain = append(codecChain, "T64")
		}
	}
	// The transform codecs appended so far need a real following compressor —
	// ClickHouse rejects "CODEC(Delta,NONE)". A hint-less column (no transforms,
	// no compression aspect) emits no CODEC clause at all so it inherits the
	// server-default compression, rather than the old unconditional CODEC(NONE)
	// which disabled it (review D-3).
	hasTransform := len(codecChain) > 1
	switch compr {
	case 0:
		if hasTransform {
			codecChain = append(codecChain, "LZ4")
		}
	case 1:
		codecChain = append(codecChain, "LZ4")
	case 2:
		codecChain = append(codecChain, "ZSTD(3)")
	case 3:
		codecChain = append(codecChain, "ZSTD(12)")
	case 4:
		codecChain = append(codecChain, "ZSTD(19)")
	}

	if len(codecChain) > 1 {
		codecChain = append(codecChain, ")")
		l := len(codecChain)
		for i, c := range codecChain {
			_, err = b.WriteString(c)
			if err != nil {
				err = eh.Errorf("unable to write to code builder: %w", err)
				return
			}
			if i > 0 && i < l-2 {
				_, err = b.WriteRune(',')
				if err != nil {
					err = eh.Errorf("unable to write to code builder: %w", err)
					return
				}
			}
		}
	}

	return
}

// columnShape reads what a physical column's type rendering depends on: its
// canonical type, its encoding hints, and whether it is a tagged lane (an
// Array per row) rather than a plain column.
func columnShape(phy common.PhysicalColumnDesc) (ct canonicaltypes.PrimitiveAstNodeI, hints encodingaspects2.AspectSet, list bool, err error) {
	ct, err = phy.GetCanonicalType()
	if err != nil {
		err = eb.Build().Stringer("column", phy).Errorf("unable to get canonical type from physical column: %w", err)
		return
	}
	hints, err = phy.GetEncodingHints()
	if err != nil {
		err = eb.Build().Stringer("column", phy).Errorf("unable to get encoding hints from physical column: %w", err)
		return
	}
	var tableRowConfig common.TableRowConfigE
	tableRowConfig, err = phy.GetTableRowConfig()
	if err != nil {
		err = eh.Errorf("unable to get table row config")
		return
	}
	switch tableRowConfig {
	case common.TableRowConfigMultiAttributesPerRow:
		var plainItemType common.PlainItemTypeE
		plainItemType, err = phy.GetPlainItemType()
		if err != nil {
			err = eh.Errorf("unable to get plain item type: %w", err)
			return
		}
		list = plainItemType == common.PlainItemTypeNone
	default:
		err = eb.Build().Stringer("tableRowConfig", tableRowConfig).Errorf("unhandled table row config")
	}
	return
}

func (inst *TechnologySpecificCodeGenerator) GenerateColumnCode(idx int, phy common.PhysicalColumnDesc) (err error) {
	b := inst.codeBuilder
	if b == nil {
		err = common.ErrNoCodebuilder
		return
	}
	if idx > 0 {
		_, err = b.WriteString(",\n\t")
	} else {
		_, err = b.WriteRune('\t')
	}
	if err != nil {
		return
	}

	_, err = b.WriteString(marshalling.EscapeIdentifier(phy.String()))
	if err != nil {
		return
	}
	_, err = b.WriteRune(' ')
	if err != nil {
		return
	}
	ct, hints, list, err := columnShape(phy)
	if err != nil {
		return
	}
	err = inst.generateTypeAndCodec(ct, hints, list)
	if err != nil {
		err = eh.Errorf("unable to generate type: %w", err)
		return
	}
	if phy.Comment != "" {
		_, err = b.WriteString(" COMMENT ")
		if err != nil {
			return
		}
		_, err = b.WriteString(marshalling.EscapeString(phy.Comment))
		if err != nil {
			return
		}
	}

	return
}

func (inst *TechnologySpecificCodeGenerator) ResetCodeBuilder() {
	b := inst.codeBuilder
	if b != nil {
		b.Reset()
	}
}

func (inst *TechnologySpecificCodeGenerator) GetCode() (code string, err error) {
	b := inst.codeBuilder
	if b == nil {
		err = common.ErrNoBuilder
		return
	}
	code = b.String()
	return
}

func (inst *TechnologySpecificCodeGenerator) GetTechnology() (tech common.TechnologyDto) {
	return common.TechnologyDto{
		Id:   "ClickHouse",
		Name: "ClickHouse",
	}
}

func NewTechnologySpecificCodeGenerator() (inst *TechnologySpecificCodeGenerator) {
	inst = &TechnologySpecificCodeGenerator{
		codeBuilder:              nil,
		typeProlog:               "",
		typeEpilog:               "",
		membershipRepresentation: nil,
	}
	inst.membershipRepresentation = ddl2.NewCanonicalColumnarRepresentation(ddl2.EncodingAspectFilterFuncFromTechnology(inst, common.ImplementationStatusPartial))
	return inst
}

func (inst *TechnologySpecificCodeGenerator) SetCodeBuilder(s *strings.Builder) {
	inst.codeBuilder = s
}

func (inst *TechnologySpecificCodeGenerator) generateStringType(baseType canonicaltypes.BaseTypeStringE, widthModifier canonicaltypes.WidthModifierE, width canonicaltypes.Width, scalarModifier canonicaltypes.ScalarModifierE) (err error) {
	b := inst.codeBuilder
	if b == nil {
		err = common.ErrNoBuilder
		return
	}

	switch baseType {
	case canonicaltypes.BaseTypeStringBool:
		code := "Bool"
		switch widthModifier {
		case canonicaltypes.WidthModifierNone:
			break
		default:
			err = common.ErrNotImplemented
		}
		if err == nil {
			code = inst.typeProlog + code + inst.typeEpilog
			switch scalarModifier {
			case canonicaltypes.ScalarModifierNone:
				break
			case canonicaltypes.ScalarModifierHomogenousArray, canonicaltypes.ScalarModifierSet:
				code = fmt.Sprintf("Array(%s)", code)
			default:
				err = common.ErrNotImplemented
			}
		}
		if err == nil {
			_, err = b.WriteString(code)
			if err != nil {
				err = eh.Errorf("unable to write to builder: %w", err)
				return
			}
		}
	case canonicaltypes.BaseTypeStringBytes, canonicaltypes.BaseTypeStringUtf8:
		code := "String"
		switch widthModifier {
		case canonicaltypes.WidthModifierNone:
			break
		case canonicaltypes.WidthModifierFixed:
			code = fmt.Sprintf("FixedString(%d)", width)
		default:
			err = common.ErrNotImplemented
		}
		if err == nil {
			code = inst.typeProlog + code + inst.typeEpilog
			switch scalarModifier {
			case canonicaltypes.ScalarModifierNone:
				break
			case canonicaltypes.ScalarModifierHomogenousArray, canonicaltypes.ScalarModifierSet:
				code = fmt.Sprintf("Array(%s)", code)
			default:
				err = common.ErrNotImplemented
			}
		}
		if err == nil {
			_, err = b.WriteString(code)
			if err != nil {
				err = eh.Errorf("unable to write to builder: %w", err)
				return
			}
		}
	default:
		err = common.ErrNotImplemented
	}
	if err != nil {
		err = eb.Build().Stringer("baseType", baseType).Stringer("widthModifier", widthModifier).Stringer("width", width).Stringer("scalarModifier", scalarModifier).Errorf("%w", err)
	}
	return
}

func (inst *TechnologySpecificCodeGenerator) generateTemporalType(baseTemporal canonicaltypes.BaseTypeTemporalE, width canonicaltypes.Width, scalarModifier canonicaltypes.ScalarModifierE) (err error) {
	b := inst.codeBuilder
	if b == nil {
		err = common.ErrNoBuilder
		return
	}
	var code string
	switch baseTemporal {
	case canonicaltypes.BaseTypeTemporalUtcDatetime:
		switch width {
		case 32:
			code = "DateTime('UTC')"
		case 64:
			code = "DateTime64(9,'UTC')" // 9 = nanosecond precision
		default:
			err = common.ErrNotImplemented
		}
	case canonicaltypes.BaseTypeTemporalZonedDatetime:
		err = common.ErrNotImplemented
	case canonicaltypes.BaseTypeTemporalZonedTime:
		err = common.ErrNotImplemented
	default:
		err = common.ErrNotImplemented
	}
	if err == nil {
		code = inst.typeProlog + code + inst.typeEpilog
		switch scalarModifier {
		case canonicaltypes.ScalarModifierNone:
			break
		case canonicaltypes.ScalarModifierHomogenousArray, canonicaltypes.ScalarModifierSet:
			code = fmt.Sprintf("Array(%s)", code)
		default:
			err = common.ErrNotImplemented
		}
	}
	if err == nil {
		_, err = b.WriteString(code)
		if err != nil {
			err = eh.Errorf("unable to write to code builder: %w", err)
			return
		}
	} else {
		err = eb.Build().Stringer("baseType", baseTemporal).Stringer("width", width).Stringer("scalarModifier", scalarModifier).Errorf("%w", err)
	}
	return
}

func (inst *TechnologySpecificCodeGenerator) generateMachineNumericType(baseMachineNumber canonicaltypes.BaseTypeMachineNumericE, width canonicaltypes.Width, byteOrderModifier canonicaltypes.ByteOrderModifierE, scalarModifier canonicaltypes.ScalarModifierE) (err error) {
	b := inst.codeBuilder
	if b == nil {
		err = common.ErrNoBuilder
		return
	}
	var code string
	switch baseMachineNumber {
	case canonicaltypes.BaseTypeMachineNumericUnsigned, canonicaltypes.BaseTypeMachineNumericSigned:
		if baseMachineNumber == canonicaltypes.BaseTypeMachineNumericUnsigned {
			code = "UInt"
		} else {
			code = "Int"
		}
		switch width {
		case 8, 16, 32, 64, 128, 256:
			code = fmt.Sprintf("%s%d", code, width)
		default:
			err = common.ErrNotImplemented
		}
		code = inst.typeProlog + code + inst.typeEpilog
		switch scalarModifier {
		case canonicaltypes.ScalarModifierNone:
			break
		case canonicaltypes.ScalarModifierHomogenousArray, canonicaltypes.ScalarModifierSet:
			code = fmt.Sprintf("Array(%s)", code)
		default:
			err = common.ErrNotImplemented
		}
	case canonicaltypes.BaseTypeMachineNumericFloat:
		code = "Float"
		switch width {
		case 32, 64:
			code = fmt.Sprintf("%s%d", code, width)
		default:
			err = common.ErrNotImplemented
		}
		code = inst.typeProlog + code + inst.typeEpilog
		switch scalarModifier {
		case canonicaltypes.ScalarModifierNone:
			break
		case canonicaltypes.ScalarModifierHomogenousArray, canonicaltypes.ScalarModifierSet:
			code = fmt.Sprintf("Array(%s)", code)
		default:
			err = common.ErrNotImplemented
		}
	default:
		err = common.ErrNotImplemented
	}
	if err == nil {
		_, err = b.WriteString(code)
		if err != nil {
			err = eh.Errorf("unable to write to code builder: %w", err)
			return
		}
	} else {
		err = eb.Build().Stringer("baseType", baseMachineNumber).Stringer("width", width).Stringer("byteOrderModifier", byteOrderModifier).Stringer("scalarModifier", scalarModifier).Errorf("%w", err)
	}
	return
}

func (inst *TechnologySpecificCodeGenerator) generateNetworkType(ct canonicaltypes.NetworkTypeAstNode) (err error) {
	b := inst.codeBuilder
	if b == nil {
		err = common.ErrNoBuilder
		return
	}
	var code string
	switch ct.CIDRModifier {
	case canonicaltypes.CIDRModifierNone:
		switch ct.BaseType {
		case canonicaltypes.BaseTypeNetworkIPv4:
			code = "IPv4"
		case canonicaltypes.BaseTypeNetworkIPv6:
			code = "IPv6"
		default:
			err = common.ErrNotImplemented
		}
	case canonicaltypes.CIDRModifierVariable:
		code = fmt.Sprintf("FixedString(%d)", ct.ByteWidth())
	default:
		err = common.ErrNotImplemented
	}
	if err == nil {
		code = inst.typeProlog + code + inst.typeEpilog
		switch ct.ScalarModifier {
		case canonicaltypes.ScalarModifierNone:
			break
		case canonicaltypes.ScalarModifierHomogenousArray, canonicaltypes.ScalarModifierSet:
			code = fmt.Sprintf("Array(%s)", code)
		default:
			err = common.ErrNotImplemented
		}
	}
	if err == nil {
		_, err = b.WriteString(code)
		if err != nil {
			err = eh.Errorf("unable to write to code builder: %w", err)
			return
		}
	} else {
		err = eb.Build().Stringer("baseType", ct.BaseType).Stringer("cidrModifier", ct.CIDRModifier).Stringer("scalarModifier", ct.ScalarModifier).Errorf("%w", err)
	}
	return
}

var _ common.TechnologySpecificGeneratorI = (*TechnologySpecificCodeGenerator)(nil)
