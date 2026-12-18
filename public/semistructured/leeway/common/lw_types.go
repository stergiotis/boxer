package common

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"strings"

	"github.com/fxamacker/cbor/v2"
	"github.com/stergiotis/boxer/public/containers"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/semistructured/leeway/useaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/valueaspects"
)

type IntermediateColumnScopeE string
type IntermediateColumnSubTypeE string

type IntermediateColumnContext struct {
	Scope   IntermediateColumnScopeE
	SubType IntermediateColumnSubTypeE

	// StreamingGroup empty for all plain sections but opaque
	StreamingGroup naming.Key

	// SectionName empty for plain sections
	SectionName      naming.StylableName
	UseAspects       useaspects.AspectSet
	SingleMembership MembershipSpecE
	ParamsCodec      ParamsCodecE
	// CoSectionGroup empty for plain sections
	CoSectionGroup naming.Key
	IndexOffset    uint32

	PlainItemType PlainItemTypeE
}

type IntermediateColumnProps struct {
	Names []naming.StylableName `cbor:"names"`
	Roles []ColumnRoleE         `cbor:"roles"`
	// original canonical type, for membership columns: scalar type
	CanonicalType  []canonicaltypes.PrimitiveAstNodeI `cbor:"canonicalType"`
	EncodingHints  []encodingaspects.AspectSet        `cbor:"encodingHints"`
	ValueSemantics []valueaspects.AspectSet           `cbor:"valueSemantics"`
}
type IntermediateTaggedValuesDesc struct {
	SectionName                     naming.StylableName      `cbor:"sectionName"`
	UseAspects                      useaspects.AspectSet     `cbor:"useAspects"`
	SingleMembership                MembershipSpecE          `cbor:"singleMembership,omitempty"`
	ParamsCodec                     ParamsCodecE             `cbor:"paramsCodec,omitempty"`
	Scalar                          *IntermediateColumnProps `cbor:"scalar"`
	NonScalarHomogenousArray        *IntermediateColumnProps `cbor:"nonScalarHomogenousArray"`
	NonScalarHomogenousArraySupport *IntermediateColumnProps `cbor:"nonScalarHomogenousArraySupport"`
	NonScalarSet                    *IntermediateColumnProps `cbor:"nonScalarSet"`
	NonScalarSetSupport             *IntermediateColumnProps `cbor:"nonScalarSetSupport"`
	Membership                      *IntermediateColumnProps `cbor:"membership"`
	MembershipSupport               *IntermediateColumnProps `cbor:"membershipSupport"`
	CoSectionGroup                  naming.Key               `cbor:"coSectionGroup"`
	StreamingGroup                  naming.Key               `cbor:"streamingGroup"`
}

// IntermediatePlainValuesDesc holds the plain columns of one PlainItemTypeE.
// Plain non-scalar columns (h / m) are independent 1-level per-entity lists or
// sets (Array(T) in ClickHouse, List<T> in Arrow) with no co-array coupling
// and no len/card support columns.
type IntermediatePlainValuesDesc struct {
	Scalar                   *IntermediateColumnProps `cbor:"scalar"`
	NonScalarHomogenousArray *IntermediateColumnProps `cbor:"nonScalarHomogenousArray"`
	NonScalarSet             *IntermediateColumnProps `cbor:"nonScalarSet"`
	StreamingGroup           naming.Key               `cbor:"streamingGroup"`
	ItemType                 PlainItemTypeE           `cbor:"itemType"`
}
type IntermediateColumnIterator iter.Seq2[IntermediateColumnContext, *IntermediateColumnProps]
type IntermediateTableRepresentation struct {
	PlainValueDesc  []*IntermediatePlainValuesDesc  `cbor:"plainValueDesc"`
	TaggedValueDesc []*IntermediateTaggedValuesDesc `cbor:"taggedValueDesc"`
}

var ErrNotImplemented = errors.New("not implemented")
var ErrNoBuilder = errors.New("no builder to write code to")

type CodeBuilderHolderI interface {
	SetCodeBuilder(s *strings.Builder)
	GetCode() (code string, err error)
	ResetCodeBuilder()
}
type GeneratorHolderI interface {
	SetGenerator(generator TechnologySpecificGeneratorI)
}
type NamingConventionHolderI interface {
	SetNamingConvention(convention NamingConventionI)
}
type ColumnRoleE string

var _ fmt.Stringer = ColumnRoleE("")

type TableRowConfigE uint8

var _ fmt.Stringer = TableRowConfigE(0)

type MembershipSpecE uint8

var _ fmt.Stringer = MembershipSpecE(0)

type PlainItemTypeE uint8

var _ fmt.Stringer = PlainItemTypeE(0)

var ErrNoCodebuilder = ErrNoBuilder

type TableDictionaryEntryDescDto struct {
	Name    naming.StylableName
	Comment string
}

// PlainColumnDesc describes one entity-level plain column of a TableDesc.
type PlainColumnDesc struct {
	ItemType       PlainItemTypeE
	Name           naming.StylableName
	CanonicalType  canonicaltypes.PrimitiveAstNodeI
	EncodingHints  encodingaspects.AspectSet
	ValueSemantics valueaspects.AspectSet
}

// TaggedColumnDesc describes one value column of a TaggedValuesSection.
type TaggedColumnDesc struct {
	Name           naming.StylableName
	CanonicalType  canonicaltypes.PrimitiveAstNodeI
	EncodingHints  encodingaspects.AspectSet
	ValueSemantics valueaspects.AspectSet
}

type TableDesc struct {
	DictionaryEntry      TableDictionaryEntryDescDto
	PlainColumns         []PlainColumnDesc
	OpaqueStreamingGroup naming.Key
	TaggedValuesSections []TaggedValuesSection
}

type TableDescDto struct {
	DictionaryEntry TableDictionaryEntryDescDto `cbor:"dictionaryEntry" json:"dictionaryEntry"`

	OpaqueColumnStreamingGroup naming.Key `cbor:"opaqueColumnStreamingGroup" json:"opaqueColumnStreamingGroup"`

	EntityIdNames                 [] /*i*/ naming.StylableName       `cbor:"entityIdNames" json:"entityIdNames"`
	EntityIdTypes                 [] /*i*/ string                    `cbor:"entityIdTypes" json:"entityIdTypes"`
	EntityIdEncodingHints         [] /*i*/ encodingaspects.AspectSet `cbor:"entityIdEncodingHints" json:"entityIdEncodingHints"`
	EntityIdValueSemantics        [] /*i*/ valueaspects.AspectSet    `cbor:"entityIdValueSemantics" json:"entityIdValueSemantics"`
	EntityTimestampNames          [] /*j*/ naming.StylableName       `cbor:"entityTimestampNames" json:"entityTimestampNames"`
	EntityTimestampTypes          [] /*j*/ string                    `cbor:"entityTimestampTypes" json:"entityTimestampTypes"`
	EntityTimestampEncodingHints  [] /*j*/ encodingaspects.AspectSet `cbor:"entityTimestampEncodingHints" json:"entityTimestampEncodingHints"`
	EntityTimestampValueSemantics [] /*i*/ valueaspects.AspectSet    `cbor:"entityTimestampValueSemantics" json:"entityTimestampValueSemantics"`
	EntityRoutingNames            [] /*k*/ naming.StylableName       `cbor:"entityRoutingNames" json:"entityRoutingNames"`
	EntityRoutingTypes            [] /*k*/ string                    `cbor:"entityRoutingTypes" json:"entityRoutingTypes"`
	EntityRoutingEncodingHints    [] /*k*/ encodingaspects.AspectSet `cbor:"entityRoutingEncodingHints" json:"entityRoutingEncodingHints"`
	EntityRoutingValueSemantics   [] /*i*/ valueaspects.AspectSet    `cbor:"entityRoutingValueSemantics" json:"entityRoutingValueSemantics"`
	EntityLifecycleNames          [] /*l*/ naming.StylableName       `cbor:"entityLifecycleNames" json:"entityLifecycleNames"`
	EntityLifecycleTypes          [] /*l*/ string                    `cbor:"entityLifecycleTypes" json:"entityLifecycleTypes"`
	EntityLifecycleEncodingHints  [] /*l*/ encodingaspects.AspectSet `cbor:"entityLifecycleEncodingHints" json:"entityLifecycleEncodingHints"`
	EntityLifecycleValueSemantics [] /*i*/ valueaspects.AspectSet    `cbor:"entityLifecycleValueSemantics" json:"entityLifecycleValueSemantics"`

	TaggedValuesSections []TaggedValuesSectionDto `cbor:"taggedValuesSections" json:"TaggedValuesSections"`

	TransactionNames          [] /*m*/ naming.StylableName       `cbor:"transactionNames" json:"transactionNames"`
	TransactionTypes          [] /*m*/ string                    `cbor:"transactionTypes" json:"transactionTypes"`
	TransactionEncodingHints  [] /*m*/ encodingaspects.AspectSet `cbor:"transactionEncodingHints" json:"transactionEncodingHints"`
	TransactionValueSemantics [] /*i*/ valueaspects.AspectSet    `cbor:"transactionValueSemantics" json:"transactionValueSemantics"`

	OpaqueColumnNames          [] /*n*/ naming.StylableName       `cbor:"opaqueColumnNames" json:"opaqueColumnNames"`
	OpaqueColumnTypes          [] /*n*/ string                    `cbor:"opaqueColumnTypes" json:"opaqueColumnTypes"`
	OpaqueColumnEncodingHints  [] /*n*/ encodingaspects.AspectSet `cbor:"opaqueColumnEncodingHints" json:"opaqueColumnEncodingHints"`
	OpaqueColumnValueSemantics [] /*i*/ valueaspects.AspectSet    `cbor:"opaqueColumnValueSemantics" json:"opaqueColumnValueSemantics"`
}

type TaggedValuesSectionDto struct {
	Name                     naming.StylableName                `cbor:"name" json:"name"`
	UseAspects               useaspects.AspectSet               `cbor:"useAspects" json:"useAspects"`
	CoSectionGroup           naming.Key                         `cbor:"coSectionGroup" json:"coSectionGroup"`
	StreamingGroup           naming.Key                         `cbor:"streamingGroup" json:"streamingGroup"`
	ValueColumnNames         [] /*i*/ naming.StylableName       `cbor:"valueColumnNames" json:"valueColumnNames"`
	ValueColumnTypes         [] /*i*/ string                    `cbor:"valueColumnTypes" json:"valueColumnTypes"`
	ValueColumnEncodingHints [] /*i*/ encodingaspects.AspectSet `cbor:"valueColumnEncodingHints" json:"valueColumnEncodingHints"`
	ValueSemantics           [] /*i*/ valueaspects.AspectSet    `cbor:"valueSemantics" json:"ValueSemantics"`
	MembershipSpec           MembershipSpecE                    `cbor:"membershipSpec" json:"membershipSpec"`
}

// TaggedValuesSection groups tagged value columns that share co-array topology.
//
// Note: if multiple homogenous-array (h) columns are given they share a len
// lane and have co-array semantics; set (m) columns share a card lane
// independently of h columns.
type TaggedValuesSection struct {
	Name             naming.StylableName
	UseAspects       useaspects.AspectSet
	SingleMembership MembershipSpecE
	ParamsCodec      ParamsCodecE
	CoSectionGroup   naming.Key
	StreamingGroup   naming.Key
	Columns          []TaggedColumnDesc
	MembershipSpec   MembershipSpecE
}
type PhysicalColumnDesc struct {
	GeneratingNamingConvention NamingConventionI
	Comment                    string   `cbor:"comment"`
	NameComponents             []string `cbor:"nameComponents"`
	NameComponentsExplanation  []string `cbor:"nameComponentsExplanation"`
}

var _ fmt.Stringer = PhysicalColumnDesc{}

type TechnologySpecificMembershipSetGenI interface {
	ResolveMembership(s MembershipSpecE) (ct1 canonicaltypes.PrimitiveAstNodeI, hint1 encodingaspects.AspectSet, colRole1 ColumnRoleE, ct2 canonicaltypes.PrimitiveAstNodeI, hint2 encodingaspects.AspectSet, colRole2 ColumnRoleE, cardRole ColumnRoleE, err error)
}
type TechnologySpecificCodeGeneratorFwdI interface {
	GenerateColumnCode(idx int, phy PhysicalColumnDesc) (err error)
	GenerateType(canonicalType canonicaltypes.PrimitiveAstNodeI) (err error)
}
type TechnologySpecificCompatibilityI interface {
	CheckTypeCompatibility(canonicalType canonicaltypes.PrimitiveAstNodeI) (compatible bool, msg string)
	GetEncodingHintImplementationStatus(hint encodingaspects.AspectE) (status ImplementationStatusE, msg string)
}

type TechnologySpecificGeneratorI interface {
	CodeBuilderHolderI
	TechnologySpecificMembershipSetGenI
	TechnologySpecificCodeGeneratorFwdI
	TechnologySpecificCompatibilityI

	// GetTechnology stateless
	GetTechnology() (tech TechnologyDto)
}

var ErrInvalidMembershipSpec = errors.New("invalid membership spec")

type ImplementationStatusE uint8

var _ fmt.Stringer = ImplementationStatusE(0)

type NamingConventionFwdI interface {
	// MapIntermediateToPhysicalColumns mapping has to be 1:1 (i.e. len(cp.Names) == len(out))
	MapIntermediateToPhysicalColumns(cc IntermediateColumnContext, cp IntermediateColumnProps, in []PhysicalColumnDesc, tableRowConfig TableRowConfigE) (out []PhysicalColumnDesc, err error)

	// CanonicalizeSchemaName returns the physical column name as it would
	// be reconstructed by MapIntermediateToPhysicalColumns from the IR.
	// For naming conventions that re-style section and column-name
	// components (e.g. HumanReadableNamingConvention forces
	// StylableName components into LowerSpinalCase via MakeStylableName),
	// schema columns that were authored in a different style (camelCase,
	// PascalCase, snake_case, …) round-trip through the IR with their
	// components re-styled. Callers that resolve schema columns by name
	// — most notably the streamreadaccess Driver in NewDriverFromSchema
	// — must canonicalise both sides before comparing, otherwise tagged
	// sections whose name is not already in the canonical style silently
	// drop every value column (arrowIdx=-1) and render as empty bars in
	// the UI. Returns the input unchanged if the name cannot be parsed.
	CanonicalizeSchemaName(name string) (canonical string)
}
type NamingConventionBwdI interface {
	ExtractCanonicalType(column PhysicalColumnDesc) (ct canonicaltypes.PrimitiveAstNodeI, err error)
	ExtractEncodingHints(column PhysicalColumnDesc) (hints encodingaspects.AspectSet, err error)
	ExtractValueSemantics(column PhysicalColumnDesc) (semantics valueaspects.AspectSet, err error)
	ExtractTableRowConfig(column PhysicalColumnDesc) (tableRowConfig TableRowConfigE, err error)
	ExtractPlainItemType(column PhysicalColumnDesc) (plainItemType PlainItemTypeE, err error)
	ExtractSectionName(column PhysicalColumnDesc) (sectionName naming.StylableName, err error)
	ExtractLeewayColumnName(column PhysicalColumnDesc) (columName naming.StylableName, err error)
	ParseColumn(fullColumnName string) (column PhysicalColumnDesc, err error)

	DiscoverTableFromPhysicalColumns(phys []PhysicalColumnDesc) (table TableDesc, tableRowConfig TableRowConfigE, err error)
	DiscoverTableFromColumnNames(columnNames []string) (table TableDesc, tableRowConfig TableRowConfigE, err error)
}

type NamingConventionI interface {
	NamingConventionFwdI
	NamingConventionBwdI
}
type TableValidator struct {
	duplicatedNames  *containers.HashSet[string]
	usedNamingStyles []uint32
	possibleNames    []string
	errors           []error
}
type TableMarshaller struct {
	enc cbor.EncMode
	dec cbor.DecMode
	dto *TableDescDto
}
type TableManipulator struct {
	marshaller                *TableMarshaller
	buffer                    *bytes.Buffer
	validator                 *TableValidator
	sectionNameToIndex        map[string]int
	table                     *TableDesc
	plainValueItemNameToIndex []map[string]int
	upsertedCount             int
}

var _ TableManipulatorFluidI = (*TableManipulator)(nil)

type TableManipulatorFluidI interface {
	//SetTableName(name naming.StylableName) TableManipulatorFluidI
	//SetTableComment(comment string) TableManipulatorFluidI
	TaggedValueSection(sectionName naming.StylableName) TaggedValueSectionMerger
	PlainValueColumn(itemType PlainItemTypeE, name naming.StylableName, canonicalType canonicaltypes.PrimitiveAstNodeI) PlainValueColumnMerger
	Reset()
}

type IntermediatePairHolder struct {
	ccs []IntermediateColumnContext
	cps []*IntermediateColumnProps
}

type TaggedValueSectionMerger struct {
	table        *TableDesc
	manip        *TableManipulator
	sectionIndex int
}
type TaggedValueColumnMerger struct {
	table        *TableDesc
	manip        *TableManipulator
	sectionIndex int
	columnIndex  int
}
type PlainValueColumnMerger struct {
	table       *TableDesc
	manip       *TableManipulator
	columnIndex int
}
