package ddl

import (
	"errors"
	"slices"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/base62"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	encodingaspects2 "github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	useaspects2 "github.com/stergiotis/boxer/public/semistructured/leeway/useaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/valueaspects"
)

const IdPrefix string = "id"
const TimestampPrefix string = "ts"
const RoutingPrefix string = "ro"
const LifecyclePrefix string = "lc"
const TransactionPrefix string = "tx"
const OpaquePrefix string = "oq"
const TaggedValuePrefix string = "tv"

var AllPrefixes = []string{
	IdPrefix,
	TimestampPrefix,
	RoutingPrefix,
	LifecyclePrefix,
	TransactionPrefix,
	OpaquePrefix,
	TaggedValuePrefix,
}

const SeparatorExplanation = "separator"

type HumanReadableNamingConvention struct {
	tableManipulator    *common.TableManipulator
	canonicalTypeParser *canonicaltypes.Parser
	separator           string
}

var parseStructure13 positionData
var parseStructure21 positionData

type positionData struct {
	prefixIndex         int
	sectionNameIndex    int
	columnNameIndex     int
	roleIndex           int
	canonicalTypeIndex  int
	encodingHintsIndex  int
	useAspectsIndex     int
	tableRowConfigIndex int
	valueSemanticsIndex int
	coSectionGroupIndex int
	streamingGroupIndex int
}

func addParseData(dest *positionData, s []string) {
	dest.prefixIndex = slices.Index(s, ComponentPrefix)
	dest.sectionNameIndex = slices.Index(s, ComponentSectionName)
	dest.columnNameIndex = slices.Index(s, ComponentColumnName)
	dest.roleIndex = slices.Index(s, ComponentRole)
	dest.canonicalTypeIndex = slices.Index(s, ComponentCanonicalType)
	dest.encodingHintsIndex = slices.Index(s, ComponentEncodingHints)
	dest.useAspectsIndex = slices.Index(s, ComponentUseAspects)
	dest.tableRowConfigIndex = slices.Index(s, ComponentTableRowConfig)
	dest.valueSemanticsIndex = slices.Index(s, ComponentValueSemantics)
	dest.coSectionGroupIndex = slices.Index(s, ComponentCoSectionGroup)
	dest.streamingGroupIndex = slices.Index(s, ComponentStreamingGroup)
	if dest.canonicalTypeIndex < 0 || dest.encodingHintsIndex < 0 ||
		dest.canonicalTypeIndex == dest.encodingHintsIndex {
		log.Panic().Msg("something is wrong with the naming components")
	}
}

const (
	ComponentPrefix         = "prefix"
	ComponentColumnName     = "name"
	ComponentSectionName    = "sectionName"
	ComponentRole           = "role"
	ComponentCanonicalType  = "canonicalType"
	ComponentEncodingHints  = "encodingHints"
	ComponentUseAspects     = "useAspects"
	ComponentValueSemantics = "valueSemantics"
	ComponentTableRowConfig = "tableRowConfig"
	ComponentCoSectionGroup = "coSectionGroup"
	ComponentStreamingGroup = "streamingGroup"
)

var ColumnsComponentsExplanation13 = []string{
	ComponentPrefix,
	SeparatorExplanation,
	ComponentColumnName,
	SeparatorExplanation,
	ComponentCanonicalType,
	SeparatorExplanation,
	ComponentEncodingHints,
	SeparatorExplanation,
	ComponentValueSemantics,
	SeparatorExplanation,
	ComponentTableRowConfig,
	SeparatorExplanation,
	ComponentStreamingGroup,
}
var ColumnsComponentsExplanation21 = []string{
	ComponentPrefix,
	SeparatorExplanation,
	ComponentSectionName,
	SeparatorExplanation,
	ComponentColumnName,
	SeparatorExplanation,
	ComponentRole,
	SeparatorExplanation,
	ComponentCanonicalType,
	SeparatorExplanation,
	ComponentEncodingHints,
	SeparatorExplanation,
	ComponentUseAspects,
	SeparatorExplanation,
	ComponentValueSemantics,
	SeparatorExplanation,
	ComponentTableRowConfig,
	SeparatorExplanation,
	ComponentCoSectionGroup,
	SeparatorExplanation,
	ComponentStreamingGroup,
}

var ErrUnhandledIntermediateColumnContextType = errors.New("unhandled intermediate column context type")

func init() {
	addParseData(&parseStructure13, ColumnsComponentsExplanation13)
	addParseData(&parseStructure21, ColumnsComponentsExplanation21)
}

var ErrUnhandledNumberOfComponents = errors.New("unhandled number of components")
var ErrNameComponentContainsSeparator = errors.New("name component contains separator")
var ErrParseError = errors.New("parse error")
var ErrInvalidColumns = errors.New("invalid column name")
var ErrInvalidCanonicalType = errors.New("invalid canonical type")
var ErrInvalidAspects = errors.New("invalid useaspects")

var _ common.NamingConventionI = (*HumanReadableNamingConvention)(nil)

func plainItemTypeToPrefix(plainItemType common.PlainItemTypeE) (pfx string) {
	switch plainItemType {
	case common.PlainItemTypeEntityId:
		return IdPrefix
	case common.PlainItemTypeEntityTimestamp:
		return TimestampPrefix
	case common.PlainItemTypeEntityLifecycle:
		return LifecyclePrefix
	case common.PlainItemTypeEntityRouting:
		return RoutingPrefix
	case common.PlainItemTypeTransaction:
		return TransactionPrefix
	case common.PlainItemTypeOpaque:
		return OpaquePrefix
	}
	log.Panic().Stringer("plainItemType", plainItemType).Msg("unhandled plain item type")
	return
}
func prefixToPlainItemType(pfx string) (plainItemType common.PlainItemTypeE, err error) {
	switch pfx {
	case IdPrefix:
		return common.PlainItemTypeEntityId, nil
	case TimestampPrefix:
		return common.PlainItemTypeEntityTimestamp, nil
	case LifecyclePrefix:
		return common.PlainItemTypeEntityLifecycle, nil
	case RoutingPrefix:
		return common.PlainItemTypeEntityRouting, nil
	case TransactionPrefix:
		return common.PlainItemTypeTransaction, nil
	case OpaquePrefix:
		return common.PlainItemTypeOpaque, nil
	case TaggedValuePrefix:
		return common.PlainItemTypeNone, nil
	}
	err = eb.Build().Str("prefix", pfx).Errorf("unhandled prefix")
	return
}

func NewHumanReadableNamingConvention(separator string) (inst *HumanReadableNamingConvention, err error) {
	var tableManipulator *common.TableManipulator
	tableManipulator, err = common.NewTableManipulator()
	if err != nil {
		err = eh.Errorf("unable to create table manipulator: %w", err)
		return
	}
	inst = &HumanReadableNamingConvention{
		tableManipulator:    tableManipulator,
		separator:           separator,
		canonicalTypeParser: canonicaltypes.NewParser(),
	}
	return
}

func getParseStructure(l int) (p positionData, err error) {
	switch l {
	case 13:
		p = parseStructure13
	case 21:
		p = parseStructure21
	default:
		err = ErrUnhandledNumberOfComponents
	}
	return
}
func (inst *HumanReadableNamingConvention) ExtractValueSemantics(column common.PhysicalColumnDesc) (semantics valueaspects.AspectSet, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract value semantics: %w", err)
		return
	}
	semantics = valueaspects.AspectSet(column.NameComponents[p.valueSemanticsIndex])
	if !semantics.IsValid() {
		semantics = valueaspects.EmptyAspectSet
		err = eb.Build().Strs("components", column.NameComponents).Str("canonicalTypes", column.NameComponents[p.valueSemanticsIndex]).Errorf("unable to parse value semantics: %w", ErrParseError)
		return
	}
	return
}

func (inst *HumanReadableNamingConvention) ExtractSectionName(column common.PhysicalColumnDesc) (sectionName naming.StylableName, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract plain item type: %w", err)
		return
	}
	var plainItemType common.PlainItemTypeE
	plainItemType, err = prefixToPlainItemType(column.NameComponents[p.prefixIndex])
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract plain item type: %w", err)
		return
	}
	// Only tagged-value columns carry a section name in their physical
	// name layout. The 13-element plain layout has sectionNameIndex == -1
	// (the SectionName component is absent), so we must NOT index into
	// NameComponents for plain columns; the inverted condition was
	// causing tagged columns to silently return empty here.
	if plainItemType == common.PlainItemTypeNone {
		if p.sectionNameIndex < 0 {
			err = eb.Build().Strs("physicalColumn", column.NameComponents).Errorf("tagged prefix column is missing section name component")
			return
		}
		sectionName = naming.StylableName(column.NameComponents[p.sectionNameIndex])
		if !sectionName.IsValid() {
			err = eb.Build().Str("sectionName", string(sectionName)).Strs("physicalColumn", column.NameComponents).Strs("explanation", column.NameComponentsExplanation).Errorf("extracted section name is not a valid stylable name")
		}
	}
	return
}
func (inst *HumanReadableNamingConvention) ExtractLeewayColumnName(column common.PhysicalColumnDesc) (columnName naming.StylableName, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract plain item type: %w", err)
		return
	}
	columnName = naming.StylableName(column.NameComponents[p.columnNameIndex])
	if !columnName.IsValid() {
		err = eb.Build().Str("columnName", string(columnName)).Strs("physicalColumn", column.NameComponents).Strs("explanation", column.NameComponentsExplanation).Errorf("extracted section name is not a valid stylable name")
	}
	return
}
func (inst *HumanReadableNamingConvention) ExtractPlainItemType(column common.PhysicalColumnDesc) (plainItemType common.PlainItemTypeE, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract plain item type: %w", err)
		return
	}
	plainItemType, err = prefixToPlainItemType(column.NameComponents[p.prefixIndex])
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract plain item type: %w", err)
		return
	}
	return
}
func (inst *HumanReadableNamingConvention) ExtractTableRowConfig(column common.PhysicalColumnDesc) (tableRowConfig common.TableRowConfigE, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract table row config: %w", err)
		return
	}
	n, valid := base62.Decode(base62.Base62Num(column.NameComponents[p.tableRowConfigIndex]))
	tableRowConfig = common.TableRowConfigE(n)
	if !valid {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to parse table row config")
		return
	}
	if !tableRowConfig.IsValid() {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("extracted table row config is invalid")
		return
	}
	return
}
func (inst *HumanReadableNamingConvention) ExtractEncodingHints(column common.PhysicalColumnDesc) (hints encodingaspects2.AspectSet, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract encoding hints: %w", err)
		return
	}
	hints = encodingaspects2.AspectSet(column.NameComponents[p.encodingHintsIndex])
	if !hints.IsValid() {
		hints = encodingaspects2.EmptyAspectSet
		err = eb.Build().Strs("components", column.NameComponents).Str("canonicalTypes", column.NameComponents[p.encodingHintsIndex]).Errorf("unable to parse encoding hints: %w", ErrParseError)
		return
	}
	return
}
func (inst *HumanReadableNamingConvention) ExtractCanonicalType(column common.PhysicalColumnDesc) (ct canonicaltypes.PrimitiveAstNodeI, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract canonical type: %w", err)
		return
	}
	var cto canonicaltypes.AstNodeI
	cts := column.NameComponents[p.canonicalTypeIndex]
	cto, err = inst.canonicalTypeParser.ParsePrimitiveTypeOrGroupAst(cts)
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Str("canonicalTypes", cts).Errorf("unable to parse canonical type: %w %w", err, ErrParseError)
		return
	}
	var ok bool
	ct, ok = cto.(canonicaltypes.PrimitiveAstNodeI)
	if !ok {
		err = eb.Build().Strs("components", column.NameComponents).Stringer("canonicalType", cto).Errorf("unable to extract primitive canonical type: type is not primitive")
		return
	}
	return
}

// ExtractColumnRole returns the column's role. A plain column has no role
// component and reports ColumnRoleUnspecific with no error.
func (inst *HumanReadableNamingConvention) ExtractColumnRole(column common.PhysicalColumnDesc) (role common.ColumnRoleE, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract column role: %w", err)
		return
	}
	if p.roleIndex < 0 {
		role = common.ColumnRoleUnspecific
		return
	}
	role, err = common.ParseColumnRole(column.NameComponents[p.roleIndex])
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to parse column role: %w %w", err, ErrParseError)
		return
	}
	return
}

// ExtractCoSectionGroup returns the column's co-section grouping key. A plain
// column has no co-section-group component and reports the empty key.
func (inst *HumanReadableNamingConvention) ExtractCoSectionGroup(column common.PhysicalColumnDesc) (key naming.Key, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract co-section group: %w", err)
		return
	}
	if p.coSectionGroupIndex < 0 {
		return
	}
	key = naming.Key(column.NameComponents[p.coSectionGroupIndex])
	return
}

// ExtractUseAspects returns a tagged column's use-aspects segment. A plain
// column has no use-aspects component and reports the empty set.
func (inst *HumanReadableNamingConvention) ExtractUseAspects(column common.PhysicalColumnDesc) (aspects useaspects2.AspectSet, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract use aspects: %w", err)
		return
	}
	if p.useAspectsIndex < 0 {
		aspects = useaspects2.EmptyAspectSet
		return
	}
	aspects = useaspects2.AspectSet(column.NameComponents[p.useAspectsIndex])
	if !aspects.IsValid() {
		aspects = useaspects2.EmptyAspectSet
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to parse use aspects: %w", ErrParseError)
		return
	}
	return
}

// ExtractStreamingGroup returns the column's streaming-group key (present in
// both the plain and the tagged layout).
func (inst *HumanReadableNamingConvention) ExtractStreamingGroup(column common.PhysicalColumnDesc) (key naming.Key, err error) {
	var p positionData
	p, err = getParseStructure(len(column.NameComponents))
	if err != nil {
		err = eb.Build().Strs("components", column.NameComponents).Errorf("unable to extract streaming group: %w", err)
		return
	}
	key = naming.Key(column.NameComponents[p.streamingGroupIndex])
	return
}

// CanonicalizeSchemaName re-styles the section-name and column-name
// components of a physical column name to LowerSpinalCase — the same
// transformation MakeStylableName applies when the IR is loaded from
// a TableDesc. A schema that names a section "geoPoint" round-trips
// through the IR as "geo-point", so prepareFromSchema looking up the
// IR's reconstructed physical name in a raw schema map would miss
// every value column for that section; canonicalising both sides
// before comparison closes that gap.
//
// The other components (prefix, role, canonical-type, hint/aspect
// strings, base62-encoded tableRowConfig, naming.Key-typed coSection
// and streaming groups) are preserved verbatim — none of them are
// stylised by the IR side, so re-styling them would *introduce* a
// mismatch instead of removing one.
//
// Returns the input unchanged if the name has an unknown number of
// components (not a leeway-shaped column).
func (inst *HumanReadableNamingConvention) CanonicalizeSchemaName(name string) (canonical string) {
	phy, err := inst.ParseColumn(name)
	if err != nil {
		return name
	}
	components := phy.NameComponents
	switch len(components) {
	case 13:
		idx := parseStructure13.columnNameIndex
		if idx >= 0 && idx < len(components) {
			components[idx] = string(naming.StylableName(components[idx]).Convert(naming.DefaultNamingStyle))
		}
	case 21:
		if idx := parseStructure21.sectionNameIndex; idx >= 0 && idx < len(components) {
			components[idx] = string(naming.StylableName(components[idx]).Convert(naming.DefaultNamingStyle))
		}
		if idx := parseStructure21.columnNameIndex; idx >= 0 && idx < len(components) {
			components[idx] = string(naming.StylableName(components[idx]).Convert(naming.DefaultNamingStyle))
		}
	default:
		return name
	}
	canonical = strings.Join(components, "")
	return
}

func (inst *HumanReadableNamingConvention) MapIntermediateToPhysicalColumns(cc common.IntermediateColumnContext, cp common.IntermediateColumnProps, in []common.PhysicalColumnDesc, tableRowConfig common.TableRowConfigE) (out []common.PhysicalColumnDesc, err error) {
	out = slices.Grow(in, len(cp.Names))
	if cc.IsPlainColumn() {
		pfx := plainItemTypeToPrefix(cc.PlainItemType)
		for i, name := range cp.Names {
			var p common.PhysicalColumnDesc
			p, err = inst.composePlainValueColumn(pfx, name.String(), cp.CanonicalType[i], cp.EncodingHints[i], cp.ValueSemantics[i], tableRowConfig, cc.StreamingGroup)
			if err != nil {
				err = eb.Build().Stringer("plainItemType", cc.PlainItemType).Stringer("columnName", name).Errorf("unable to compose physical column for plain value column: %w", err)
				return
			}
			out = append(out, p)
		}
	} else if cc.IsTaggedColumn() {
		secName := cc.SectionName
		secAsp := common.MergeStructuralUseAspects(cc.UseAspects, cc.SingleMembership, cc.ParamsCodec)
		for i, name := range cp.Names {
			var p common.PhysicalColumnDesc
			p, err = inst.composeTaggedValuesColumn(secName.String(), secAsp, name.String(), cp.CanonicalType[i], cp.EncodingHints[i], cp.ValueSemantics[i], cp.Roles[i], tableRowConfig, cc.CoSectionGroup, cc.StreamingGroup)
			if err != nil {
				err = eb.Build().Stringer("sectionName", secName).Stringer("columnName", name).Errorf("unable to compose physical column for tagged value column: %w", err)
				return
			}
			out = append(out, p)
		}
	} else {
		err = ErrUnhandledIntermediateColumnContextType
	}
	return
}
func (inst *HumanReadableNamingConvention) composePlainValueColumn(prefix string, name string, ct canonicaltypes.PrimitiveAstNodeI, hints encodingaspects2.AspectSet, valueSemantics valueaspects.AspectSet, tableRowConfig common.TableRowConfigE, streamingGroup naming.Key) (column common.PhysicalColumnDesc, err error) {
	err = inst.checkNameComponent(name)
	if err != nil {
		err = eh.Errorf("column name is for the given naming convention: %w", err)
		return
	}
	err = inst.checkKeyComponent(streamingGroup)
	if err != nil {
		return
	}
	if !ct.IsValid() {
		err = eb.Build().Stringer("canonicalType", ct).Str("prefix", prefix).Str("name", name).Errorf("%w", ErrInvalidCanonicalType)
		return
	}
	components := make([]string, 13)
	components[0] = prefix
	components[1] = inst.separator
	components[2] = name
	components[3] = inst.separator
	components[4] = ct.String()
	components[5] = inst.separator
	components[6] = hints.String()
	components[7] = inst.separator
	components[8] = valueSemantics.String()
	components[9] = inst.separator
	components[10] = base62.Encode(uint64(tableRowConfig)).String()
	components[11] = inst.separator
	components[12] = streamingGroup.String()
	column.NameComponents = components
	column.Comment = ""
	column.GeneratingNamingConvention = inst
	column.NameComponentsExplanation = ColumnsComponentsExplanation13
	return
}
func (inst *HumanReadableNamingConvention) composeTaggedValuesColumn(sectionName string, useAspects useaspects2.AspectSet, name string, ct canonicaltypes.AstNodeI, hints encodingaspects2.AspectSet, valueSemantics valueaspects.AspectSet, role common.ColumnRoleE, tableRowConfig common.TableRowConfigE, coSectionGroup naming.Key, streamingGroup naming.Key) (column common.PhysicalColumnDesc, err error) {
	err = inst.checkNameComponent(sectionName)
	if err != nil {
		return
	}
	err = inst.checkNameComponent(name)
	if err != nil {
		return
	}
	err = inst.checkKeyComponent(coSectionGroup)
	if err != nil {
		return
	}
	err = inst.checkKeyComponent(streamingGroup)
	if err != nil {
		return
	}
	if !useAspects.IsValid() {
		err = eb.Build().Stringer("useAspects", useAspects).Str("sectionName", sectionName).Str("name", name).Errorf("%w", ErrInvalidAspects)
		return
	}
	if !ct.IsValid() {
		err = eb.Build().Stringer("canonicalType", ct).Str("sectionName", sectionName).Str("name", name).Errorf("%w", ErrInvalidAspects)
		return
	}
	components := make([]string, 21)
	components[0] = TaggedValuePrefix
	components[1] = inst.separator
	components[2] = sectionName
	components[3] = inst.separator
	components[4] = name
	components[5] = inst.separator
	components[6] = role.String()
	components[7] = inst.separator
	components[8] = ct.String()
	components[9] = inst.separator
	components[10] = hints.String()
	components[11] = inst.separator
	components[12] = useAspects.String()
	components[13] = inst.separator
	components[14] = valueSemantics.String()
	components[15] = inst.separator
	components[16] = base62.Encode(uint64(tableRowConfig)).String()
	components[17] = inst.separator
	components[18] = coSectionGroup.String()
	components[19] = inst.separator
	components[20] = streamingGroup.String()
	column.NameComponentsExplanation = ColumnsComponentsExplanation21
	column.NameComponents = components
	column.GeneratingNamingConvention = inst
	column.Comment = ""
	return
}
func (inst *HumanReadableNamingConvention) checkNameComponent(component string) (err error) {
	if strings.Contains(component, inst.separator) {
		return eb.Build().Str("component", component).Str("separator", inst.separator).Errorf("invalid name component: %w", ErrNameComponentContainsSeparator)
	}
	if component == "" {
		return ErrInvalidColumns
	}
	return
}

// checkKeyComponent validates a naming.Key (coSectionGroup / streamingGroup)
// that is embedded verbatim into the physical column name. Unlike a section or
// column name an empty key is the common, legal case (no group), but a key
// containing the structural separator would corrupt the column-name grammar:
// distinct keys could render an identical physical name and re-parse would
// mis-split the name (review C-2).
func (inst *HumanReadableNamingConvention) checkKeyComponent(key naming.Key) (err error) {
	if strings.Contains(key.String(), inst.separator) {
		return eb.Build().Str("key", key.String()).Str("separator", inst.separator).Errorf("invalid grouping key: %w", ErrNameComponentContainsSeparator)
	}
	return
}
func (inst *HumanReadableNamingConvention) ParseColumns(columnNames []string) (phys []common.PhysicalColumnDesc, err error) {
	phys = make([]common.PhysicalColumnDesc, 0, len(columnNames))
	for _, c := range columnNames {
		var phy common.PhysicalColumnDesc
		phy, err = inst.ParseColumn(c)
		if err != nil {
			err = eb.Build().Str("columnName", c).Errorf("unable to parse column name: %w", err)
			return
		}
		phys = append(phys, phy)
	}
	return
}
func (inst *HumanReadableNamingConvention) DiscoverTableFromColumnNames(columnNames []string) (table common.TableDesc, tableRowConfig common.TableRowConfigE, err error) {
	var phys []common.PhysicalColumnDesc
	phys, err = inst.ParseColumns(columnNames)
	if err != nil {
		err = eh.Errorf("unable to parse column names: %w", err)
		return
	}
	return inst.discoverTableFromSortedPhysicalColumns(phys)
}
func (inst *HumanReadableNamingConvention) DiscoverTableFromPhysicalColumns(phys []common.PhysicalColumnDesc) (table common.TableDesc, tableRowConfig common.TableRowConfigE, err error) {
	return inst.discoverTableFromSortedPhysicalColumns(phys)
}
func (inst *HumanReadableNamingConvention) discoverTableFromSortedPhysicalColumns(phys []common.PhysicalColumnDesc) (table common.TableDesc, tableRowConfig common.TableRowConfigE, err error) {
	tbl := inst.tableManipulator
	first := true
	tbl.Reset()
	for _, phy := range phys {
		components := phy.NameComponents
		var trc string
		l := len(components)
		switch l {
		case 13:
			hints := encodingaspects2.AspectSet(components[parseStructure13.encodingHintsIndex])
			if !hints.IsValid() {
				err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure13.encodingHintsIndex]).Errorf("encoding aspects (hints) are not valid")
				return
			}
			var ct canonicaltypes.PrimitiveAstNodeI
			ct, err = inst.canonicalTypeParser.ParsePrimitiveTypeAst(components[parseStructure13.canonicalTypeIndex])
			if err != nil {
				err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure13.canonicalTypeIndex]).Errorf("unable to parse canonical type: %w", err)
				return
			}
			var itemType common.PlainItemTypeE
			itemType, err = prefixToPlainItemType(components[parseStructure13.prefixIndex])
			if err != nil {
				err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure13.prefixIndex]).Errorf("unable to translate prefix to plain item type: %w", err)
				return
			}
			valueSemantics := valueaspects.AspectSet(components[parseStructure13.valueSemanticsIndex])
			if !valueSemantics.IsValid() {
				err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure13.valueSemanticsIndex]).Errorf("value semantics aspects are not valid")
				return
			}
			name := components[parseStructure13.columnNameIndex]
			var nameS naming.StylableName
			nameS, err = naming.MakeStylableName(name)
			if err != nil {
				err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure13.columnNameIndex]).Errorf("column name is not a valid stylable name: %w", err)
				return
			}
			var streamingGroupK naming.Key
			streamingGroup := components[parseStructure13.streamingGroupIndex]
			streamingGroupK, err = naming.MakeKey(streamingGroup)
			if err != nil {
				err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure13.streamingGroupIndex]).Errorf("co section group is not a valid key: %w", err)
				return
			}
			if streamingGroupK != "" {
				switch itemType {
				case common.PlainItemTypeOpaque:
					tbl.SetOpaqueColumnStreamingGroup(streamingGroupK)
				default:
					err = eb.Build().Stringer("physicalColumn", phy).Stringer("plainItemType", itemType).Str("component", components[parseStructure13.streamingGroupIndex]).Errorf("found non-empty streaming group index in unsupported plain item type: %w", err)
					return
				}
			}

			tbl.AddPlainValueItem(itemType, nameS, ct, hints, valueSemantics)
			trc = components[parseStructure13.tableRowConfigIndex]
		case 21:
			switch components[parseStructure21.prefixIndex] {
			case TaggedValuePrefix:
				var ct canonicaltypes.PrimitiveAstNodeI
				ct, err = inst.canonicalTypeParser.ParsePrimitiveTypeAst(components[parseStructure21.canonicalTypeIndex])
				if err != nil {
					err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure21.canonicalTypeIndex]).Errorf("unable to parse canonical type: %w", err)
					return
				}
				hints := encodingaspects2.AspectSet(components[parseStructure21.encodingHintsIndex])
				if !hints.IsValid() {
					err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure21.encodingHintsIndex]).Errorf("encoding aspects (hints) are not valid")
					return
				}
				useAspects := useaspects2.AspectSet(components[parseStructure21.useAspectsIndex])
				if useAspects != "" && !useAspects.IsValid() {
					err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure21.useAspectsIndex]).Errorf("unable to parse use aspects")
					return
				}
				valueSemantics := valueaspects.AspectSet(components[parseStructure21.valueSemanticsIndex])
				if valueSemantics != "" && !valueSemantics.IsValid() {
					err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure21.valueSemanticsIndex]).Errorf("unable to parse value semantic aspects")
					return
				}
				sectionName := components[parseStructure21.sectionNameIndex]
				role := common.ColumnRoleE(components[parseStructure21.roleIndex])
				var sectionNameS naming.StylableName
				sectionNameS, err = naming.MakeStylableName(sectionName)
				if err != nil {
					err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure21.sectionNameIndex]).Errorf("section name is not a valid stylable name: %w", err)
					return
				}
				var coSectionGroupK, streamingGroupK naming.Key
				coSectionGroup := components[parseStructure21.coSectionGroupIndex]
				streamingGroup := components[parseStructure21.streamingGroupIndex]
				coSectionGroupK, err = naming.MakeKey(coSectionGroup)
				if err != nil {
					err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure21.coSectionGroupIndex]).Errorf("co section group is not a valid key: %w", err)
					return
				}
				streamingGroupK, err = naming.MakeKey(streamingGroup)
				if err != nil {
					err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure21.streamingGroupIndex]).Errorf("streaming group index is not a valid key: %w", err)
					return
				}

				if role == common.ColumnRoleValue {
					name := components[parseStructure21.columnNameIndex]
					var nameS naming.StylableName
					nameS, err = naming.MakeStylableName(name)
					if err != nil {
						err = eb.Build().Stringer("physicalColumn", phy).Str("component", components[parseStructure13.columnNameIndex]).Errorf("column name is not a valid stylable name: %w", err)
						return
					}

					tbl.MergeTaggedValueColumn(sectionNameS,
						nameS,
						ct,
						hints,
						valueSemantics,
						useAspects,
						common.MembershipSpecNone,
						coSectionGroupK,
						streamingGroupK)
				} else {
					membership := common.MembershipSpecNone
					switch role {
					case common.ColumnRoleHighCardRef:
						membership = membership.AddHighCardRefOnly()
					case common.ColumnRoleHighCardRefParametrized:
						membership = membership.AddHighCardRefParametrized()
					case common.ColumnRoleHighCardVerbatim:
						membership = membership.AddHighCardVerbatim()
					case common.ColumnRoleLowCardRef:
						membership = membership.AddLowCardRefOnly()
					case common.ColumnRoleLowCardRefParametrized:
						membership = membership.AddLowCardRefParametrized()
					case common.ColumnRoleLowCardVerbatim:
						membership = membership.AddLowCardVerbatim()
					case common.ColumnRoleMixedLowCardVerbatim:
						membership = membership.AddMixedLowCardVerbatimHighCardParameters()
					case common.ColumnRoleMixedLowCardRef:
						membership = membership.AddMixedLowCardRefHighCardParameters()
					case common.ColumnRoleMixedRefHighCardParameters, common.ColumnRoleMixedVerbatimHighCardParameters:
						// mixed, trigger on other
						break
					case common.ColumnRoleCardinality, common.ColumnRoleLength, common.ColumnRoleCusumCardinality, common.ColumnRoleCusumLength:
						// support column
					}
					tbl.MergeTaggedValueSection(sectionNameS,
						useAspects,
						membership,
						coSectionGroupK,
						streamingGroupK)
				}
			default:
				err = eb.Build().Stringer("physicalColumn", phy).Str("prefix", components[0]).Errorf("unknown column prefix")
				return
			}
			trc = components[parseStructure21.tableRowConfigIndex]
		default:
			err = eb.Build().Stringer("physicalColumn", phy).Int("components", l).Errorf("unhandled number of components")
			return
		}
		{ // tableRowConfig
			var valid bool
			var tmp uint64
			tmp, valid = base62.Decode(base62.Base62Num(trc))
			if !valid {
				err = eb.Build().Stringer("physicalColumn", phy).Errorf("unable to parse embedded table row config: %w", err)
				return
			}
			if first {
				tableRowConfig = common.TableRowConfigE(tmp)
				if !tableRowConfig.IsValid() {
					err = eb.Build().Stringer("physicalColumn", phy).Uint64("tableRowConfig", tmp).Errorf("column contains invalid table row config")
					return
				}
				first = false
			} else {
				if common.TableRowConfigE(tmp) != tableRowConfig {
					err = eb.Build().Stringer("tableRowConfig1", common.TableRowConfigE(tmp)).Stringer("tableRowConfig2", tableRowConfig).Errorf("table row configuration is inconsistent between columns")
					return
				}
			}
		}
	}
	table, err = tbl.BuildTableDesc()
	return
}
func (inst *HumanReadableNamingConvention) ParseColumn(fullColumnName string) (column common.PhysicalColumnDesc, err error) {
	var components []string
	var l int
	{
		tmp := strings.Split(fullColumnName, inst.separator) // TODO use SplitN?
		u := len(tmp)
		l = u + u - 1
		components = make([]string, 0, l)
		for i, t := range tmp {
			components = append(components, t)
			if i != u-1 {
				components = append(components, inst.separator)
			}
		}
	}

	switch l {
	case 13:
		_, err = inst.canonicalTypeParser.ParsePrimitiveTypeOrGroupAst(components[parseStructure13.canonicalTypeIndex])
		if err != nil {
			err = eb.Build().Str("column", fullColumnName).Str("component", components[l-1]).Errorf("unable to parse canonical type: %w", err)
			return
		}
		switch components[parseStructure13.prefixIndex] {
		case IdPrefix,
			TimestampPrefix,
			RoutingPrefix,
			LifecyclePrefix,
			TransactionPrefix,
			OpaquePrefix:
			break
		default:
			err = eb.Build().Str("column", fullColumnName).Str("prefix", components[0]).Errorf("unknown column prefix")
			return
		}
		column.NameComponents = components
		column.NameComponentsExplanation = ColumnsComponentsExplanation13
		column.Comment = ""
		column.GeneratingNamingConvention = inst
	case 21:
		_, err = inst.canonicalTypeParser.ParsePrimitiveTypeOrGroupAst(components[parseStructure21.canonicalTypeIndex])
		if err != nil {
			err = eb.Build().Str("column", fullColumnName).Str("component", components[parseStructure21.canonicalTypeIndex]).Errorf("unable to parse canonical type: %w", err)
			return
		}
		switch components[parseStructure21.prefixIndex] {
		case TaggedValuePrefix:
			break
		default:
			err = eb.Build().Str("column", fullColumnName).Str("prefix", components[parseStructure21.prefixIndex]).Errorf("unknown column prefix")
			return
		}
		column.NameComponents = components
		column.NameComponentsExplanation = ColumnsComponentsExplanation21
		column.Comment = ""
		column.GeneratingNamingConvention = inst
	default:
		err = eb.Build().Str("column", fullColumnName).Int("components", l).Str("separator", inst.separator).Errorf("unknown number of name components")
		return
	}
	return
}
