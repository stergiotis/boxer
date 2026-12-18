package dml

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/ettle/strcase"
	"github.com/stergiotis/boxer/public/containers"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	canonicaltypes2 "github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/codegen"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/ddl/golang"
	"github.com/stergiotis/boxer/public/semistructured/leeway/dml/runtime"
	"github.com/stergiotis/boxer/public/semistructured/leeway/gocodegen"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
)

// generatedABI is the runtime ABI generation this generator emits against.
// The guard line and the header both carry it.
const generatedABI = "1"

// CodeGeneratorName is stamped into the header of every file this generator
// writes. It names the generator and the runtime ABI generation and no module
// version: the version a binary reports depends on how it was built (a tagged
// dependency, the main module, a workspace), so a stamped version would make
// one generator at one commit write different bytes. A stale file is caught
// by its ABI guard line, not by its header.
var CodeGeneratorName = "Leeway DML (runtime ABI " + generatedABI + ")"

type structFieldOperationE uint8

const (
	structFieldOperationDeclaration              structFieldOperationE = 0
	structFieldOperationInitialization           structFieldOperationE = 1
	structFieldOperationAppendScalar             structFieldOperationE = 2
	structFieldOperationAppendContainer          structFieldOperationE = 3
	structFieldOperationArgUse                   structFieldOperationE = 4
	structFieldOperationArgDeclaration           structFieldOperationE = 5
	structFieldOperationArgDeclarationDemoted    structFieldOperationE = 6
	structFieldOperationStoreContainerLength     structFieldOperationE = 7
	structFieldOperationAppendContainerLength    structFieldOperationE = 8
	structFieldOperationPlainDeclaration         structFieldOperationE = 9
	structFieldOperationPlainAssignArg           structFieldOperationE = 10
	structFieldOperationPlainAppend              structFieldOperationE = 11
	structFieldOperationPlainReset               structFieldOperationE = 12
	structFieldOperationIncrementContainerLength structFieldOperationE = 13
	structFieldOperationDeclareContainerLength   structFieldOperationE = 14
	structFieldOperationResetContainerLength     structFieldOperationE = 15
	structFieldOperationPlainValidate            structFieldOperationE = 16
)

func NewGoClassBuilder() *GoClassBuilder {
	return NewGoClassBuilderWithPackage(DefaultBuilderPackage())
}

// NewGoClassBuilderWithPackage constructs a GoClassBuilder that emits
// type references against the given BuilderPackage. The DefaultBuilderPackage
// targets arrow-go's array package — the historical behaviour.
func NewGoClassBuilderWithPackage(pkg BuilderPackage) *GoClassBuilder {
	return &GoClassBuilder{
		builder:    nil,
		tech:       golang.NewTechnologySpecificCodeGenerator(),
		builderPkg: pkg,
	}
}

func (inst *GoClassBuilder) SetCodeBuilder(s *strings.Builder) {
	inst.builder = s
	inst.tech.SetCodeBuilder(s)
}

func (inst *GoClassBuilder) GetCode() (code string, err error) {
	b := inst.builder
	if b == nil {
		err = common.ErrNoCodebuilder
		return
	}
	code = b.String()
	return
}

func (inst *GoClassBuilder) ResetCodeBuilder() {
	b := inst.builder
	if b != nil {
		b.Reset()
	}
}
func (inst *GoClassBuilder) ComposeNamingConventionDependentCode(tableName naming.StylableName, ir *common.IntermediateTableRepresentation, namingConvention common.NamingConventionI, tableRowConfig common.TableRowConfigE, clsNamer gocodegen.GoClassNamerI) (err error) {
	b := inst.builder
	err = gocodegen.GenerateArrowSchemaFactory(b, tableName, ir, namingConvention, tableRowConfig, clsNamer)
	if err != nil {
		err = eh.Errorf("unable to generate schema factory: %w", err)
	}
	return
}

var ErrUnhandledSubType = errors.New("unhandled sub type")
var ErrUnhandledRole = errors.New("unhandled column role")

func (inst *GoClassBuilder) composeSharedMethods(clsName string) (err error) {
	return
}
func (inst *GoClassBuilder) composeFieldRelatedCodeAll(op structFieldOperationE, iter common.IntermediateColumnIterator, separator string) (err error) {
	first := true
	for cc, cp := range iter {
		for i := 0; i < cp.Length(); i++ {
			if !first && separator != "" {
				_, err = inst.builder.WriteString(separator)
				if err != nil {
					return
				}
			}
			err = inst.composeFieldRelatedCode(op, cc, cp, i)
			if err != nil {
				return
			}
			first = false
		}
	}
	return
}

// fixedTextWidth reports N for a fixed-width text column (`sxN`, container
// modifiers included) and 0 for every other type. Such a column's Go argument
// is a plain string of any length while its FixedSizeBinary builder insists
// on exactly N bytes, so its appends go through runtime.AppendFixedText.
func fixedTextWidth(ct canonicaltypes2.PrimitiveAstNodeI) int {
	switch n := ct.(type) {
	case canonicaltypes2.StringAstNode:
		if n.BaseType == canonicaltypes2.BaseTypeStringUtf8 && n.WidthModifier == canonicaltypes2.WidthModifierFixed {
			return int(n.Width)
		}
	case *canonicaltypes2.StringAstNode:
		if n.BaseType == canonicaltypes2.BaseTypeStringUtf8 && n.WidthModifier == canonicaltypes2.WidthModifierFixed {
			return int(n.Width)
		}
	}
	return 0
}

func (inst *GoClassBuilder) composeFieldRelatedCode(op structFieldOperationE, cc common.IntermediateColumnContext, cp *common.IntermediateColumnProps, i int) (err error) {
	b := inst.builder
	pkg := inst.builderPkg.Alias
	ct := cp.CanonicalType[i]
	encodingHints := cp.EncodingHints[i]
	var arrowBuilderClassName string
	var mayError bool
	arrowBuilderClassName, mayError, err = gocodegen.CanonicalTypeToArrowBaseClassName(ct, encodingHints, common.UseArrowDictionaryEncoding)
	if err != nil {
		return
	}
	var arrowConversionPrefix, arrowConversionSuffix string
	arrowConversionPrefix, arrowConversionSuffix, err = gocodegen.GoTypeToArrowType(ct, encodingHints, common.UseArrowDictionaryEncoding)
	if err != nil {
		return
	}
	idx := cc.IndexOffset + uint32(i)
	argName := cp.Names[i].Convert(naming.LowerCamelCase).String()
	argName += strconv.FormatUint(uint64(idx), 10)
	plainFieldName := "plain" + cp.Names[i].Convert(naming.UpperCamelCase).String()
	plainFieldName += strconv.FormatUint(uint64(idx), 10)

	switch cc.SubType {
	case common.IntermediateColumnsSubTypeHomogenousArraySupport,
		common.IntermediateColumnsSubTypeSetSupport,
		common.IntermediateColumnsSubTypeMembershipSupport:
		break
	case common.IntermediateColumnsSubTypeHomogenousArray,
		common.IntermediateColumnsSubTypeSet,
		common.IntermediateColumnsSubTypeMembership:
		break
	case common.IntermediateColumnsSubTypeScalar:
		break
	default:
		err = ErrUnhandledSubType
		return
	}
	prefix := strcase.ToCamel(cc.SubType.String())

	switch op {
	case structFieldOperationArgUse:
		_, err = b.WriteString(argName)
	case structFieldOperationArgDeclaration:
		_, err = fmt.Fprintf(b, "%s ", argName)
		if err != nil {
			return
		}
		err = inst.tech.GenerateType(cp.CanonicalType[i])
		if err != nil {
			return
		}
	case structFieldOperationArgDeclarationDemoted:
		_, err = fmt.Fprintf(b, "%s ", argName)
		if err != nil {
			return
		}
		cts, _, _ := canonicaltypes2.DemoteToScalars(cp.CanonicalType[i])
		err = inst.tech.GenerateType(cts.(canonicaltypes2.PrimitiveAstNodeI))
		if err != nil {
			return
		}
	case structFieldOperationDeclaration:
		switch cc.SubType {
		case common.IntermediateColumnsSubTypeHomogenousArraySupport,
			common.IntermediateColumnsSubTypeSetSupport,
			common.IntermediateColumnsSubTypeMembershipSupport,
			common.IntermediateColumnsSubTypeHomogenousArray,
			common.IntermediateColumnsSubTypeSet,
			common.IntermediateColumnsSubTypeMembership,
			common.IntermediateColumnsSubTypeScalar:
			if cc.PlainItemType == common.PlainItemTypeNone {
				_, err = fmt.Fprintf(b, `	%sFieldBuilder%03d *%s.%sBuilder
	%sListBuilder%03d *%s.ListBuilder
`, prefix, idx, pkg, arrowBuilderClassName, prefix, idx, pkg)
				if err != nil {
					return
				}
			} else {
				if ct.IsScalar() {
					_, err = fmt.Fprintf(b, `	%sFieldBuilder%03d *%s.%sBuilder
`, prefix, idx, pkg, arrowBuilderClassName)
				} else {
					_, err = fmt.Fprintf(b, `	%sFieldBuilder%03d *%s.%sBuilder
	%sListBuilder%03d *%s.ListBuilder
`, prefix, idx, pkg, arrowBuilderClassName, prefix, idx, pkg)
				}
			}
		default:
			err = ErrUnhandledSubType
		}
	case structFieldOperationInitialization:
		switch cc.SubType {
		case common.IntermediateColumnsSubTypeHomogenousArraySupport,
			common.IntermediateColumnsSubTypeSetSupport,
			common.IntermediateColumnsSubTypeMembershipSupport,
			common.IntermediateColumnsSubTypeHomogenousArray,
			common.IntermediateColumnsSubTypeSet,
			common.IntermediateColumnsSubTypeMembership,
			common.IntermediateColumnsSubTypeScalar:
			if cc.PlainItemType == common.PlainItemTypeNone {
				_, err = fmt.Fprintf(b, `	inst.%sFieldBuilder%03d = builder.Field(%d).(*%s.ListBuilder).ValueBuilder().(*%s.%sBuilder)
	inst.%sListBuilder%03d = builder.Field(%d).(*%s.ListBuilder)
`, prefix, idx, idx, pkg, pkg, arrowBuilderClassName, prefix, idx, idx, pkg)
			} else {
				if ct.IsScalar() {
					_, err = fmt.Fprintf(b, `	inst.%sFieldBuilder%03d = builder.Field(%d).(*%s.%sBuilder)
`, prefix, idx, idx, pkg, arrowBuilderClassName)
				} else {
					_, err = fmt.Fprintf(b, `	inst.%sFieldBuilder%03d = builder.Field(%d).(*%s.ListBuilder).ValueBuilder().(*%s.%sBuilder)
	inst.%sListBuilder%03d = builder.Field(%d).(*%s.ListBuilder)
`, prefix, idx, idx, pkg, pkg, arrowBuilderClassName, prefix, idx, idx, pkg)
				}
			}
		default:
			err = ErrUnhandledSubType
		}
	case structFieldOperationAppendScalar:
		if w := fixedTextWidth(ct); w > 0 {
			// sxN: the width is enforced with ClickHouse INSERT semantics —
			// a bare Append would panic on any other length.
			_, err = fmt.Fprintf(b, `	if err := runtime.AppendFixedText(inst.%sFieldBuilder%03d, %s, %d); err != nil {
		inst.AppendError(err)
	}
`, prefix, idx, argName, w)
			if !ct.IsScalar() {
				_, err = fmt.Fprintf(b, `	inst.%sContainerLength%03d++
`, prefix, idx)
			}
		} else if mayError {
			_, err = fmt.Fprintf(b, `	{
		err := inst.%sFieldBuilder%03d.Append(%s%s%s)
		inst.AppendError(err)
	}
`, prefix, idx, arrowConversionPrefix, argName, arrowConversionSuffix)
			if !ct.IsScalar() {
				_, err = fmt.Fprintf(b, `	inst.%sContainerLength%03d++
`, prefix, idx)
			}
		} else {
			_, err = fmt.Fprintf(b, `	inst.%sFieldBuilder%03d.Append(%s%s%s)
`, prefix, idx, arrowConversionPrefix, argName, arrowConversionSuffix)
			if !ct.IsScalar() {
				_, err = fmt.Fprintf(b, `	inst.%sContainerLength%03d++
`, prefix, idx)
			}
		}
	case structFieldOperationDeclareContainerLength:
		_, err = fmt.Fprintf(b, `	
%sContainerLength%03d int
`, prefix, idx)
	case structFieldOperationIncrementContainerLength:
		_, err = fmt.Fprintf(b, `	inst.%sContainerLength%03d++
`, prefix, idx)
	case structFieldOperationResetContainerLength:
		_, err = fmt.Fprintf(b, `	inst.%sContainerLength%03d = 0
`, prefix, idx)
	case structFieldOperationStoreContainerLength:
		_, err = fmt.Fprintf(b, `	l = inst.%sContainerLength%03d
	inst.%sContainerLength%03d = 0
`, prefix, idx, prefix, idx)
	case structFieldOperationAppendContainer:
		if cc.PlainItemType == common.PlainItemTypeNone {
			_, err = fmt.Fprintf(b, `	inst.%sListBuilder%03d.Append(true)
`, prefix, idx)
			if err != nil {
				return
			}
		} else {
			_, err = fmt.Fprintf(b, `	inst.%sListBuilder%03d.Append(true)
`, prefix, idx)
		}
	case structFieldOperationAppendContainerLength:
		// FIXME implement cast to uint64
		_, err = fmt.Fprintf(b, `	inst.%sFieldBuilder%03d.Append(uint64(l))
`, prefix, idx)
	case structFieldOperationPlainDeclaration:
		_, err = fmt.Fprintf(b, `	%s `, plainFieldName)
		if err != nil {
			return
		}
		err = inst.tech.GenerateType(cp.CanonicalType[i])
		if err != nil {
			return
		}
		_, err = b.WriteRune('\n')
		if err != nil {
			return
		}
	case structFieldOperationPlainAssignArg:
		_, err = fmt.Fprintf(b, `	inst.%s = %s
`, plainFieldName, argName)
	case structFieldOperationPlainAppend:
		if w := fixedTextWidth(ct); w > 0 {
			if ct.IsScalar() {
				_, err = fmt.Fprintf(b, `	if err := runtime.AppendFixedText(inst.%sFieldBuilder%03d, inst.%s, %d); err != nil {
		inst.AppendError(err)
	}
`, prefix, idx, plainFieldName, w)
			} else {
				_, err = fmt.Fprintf(b, `	inst.%sListBuilder%03d.Append(true)
`, prefix, idx)
				if err != nil {
					return
				}
				_, err = fmt.Fprintf(b, `	for _, v := range inst.%s {
		if err := runtime.AppendFixedText(inst.%sFieldBuilder%03d, v, %d); err != nil {
			inst.AppendError(err)
		}
	}
`, plainFieldName, prefix, idx, w)
			}
		} else if ct.IsScalar() {
			if mayError {
				_, err = fmt.Fprintf(b, `	if err := inst.%sFieldBuilder%03d.Append(%sinst.%s%s); err != nil {
		inst.AppendError(err)
	}
`, prefix, idx, arrowConversionPrefix, plainFieldName, arrowConversionSuffix)
			} else {
				_, err = fmt.Fprintf(b, `	inst.%sFieldBuilder%03d.Append(%sinst.%s%s)
`, prefix, idx, arrowConversionPrefix, plainFieldName, arrowConversionSuffix)
			}
		} else {
			_, err = fmt.Fprintf(b, `	inst.%sListBuilder%03d.Append(true)
`, prefix, idx)
			if err != nil {
				return
			}
			if mayError {
				_, err = fmt.Fprintf(b, `	for _, v := range inst.%s {
		if err := inst.%sFieldBuilder%03d.Append(%sv%s); err != nil {
			inst.AppendError(err)
		}
	}
`, plainFieldName, prefix, idx, arrowConversionPrefix, arrowConversionSuffix)
			} else {
				_, err = fmt.Fprintf(b, `	for _, v := range inst.%s {
			inst.%sFieldBuilder%03d.Append(%sv%s)
	}
`, plainFieldName, prefix, idx, arrowConversionPrefix, arrowConversionSuffix)
			}
		}
	case structFieldOperationPlainValidate:
		if w := fixedTextWidth(ct); w > 0 {
			if ct.IsScalar() {
				_, err = fmt.Fprintf(b, `	if err := runtime.CheckFixedText(inst.%s, %d); err != nil {
		inst.AppendError(err)
	}
`, plainFieldName, w)
			} else {
				_, err = fmt.Fprintf(b, `	for _, v := range inst.%s {
		if err := runtime.CheckFixedText(v, %d); err != nil {
			inst.AppendError(err)
		}
	}
`, plainFieldName, w)
			}
		}
	case structFieldOperationPlainReset:
		var zeroValueLiteral string
		_, zeroValueLiteral, _, err = codegen.GenerateGoCode(ct, cp.EncodingHints[i])
		if err != nil {
			err = eb.Build().Stringer("canonicalType", ct).Errorf("unable to generate zero value literal: %w", err)
			return
		}
		_, err = fmt.Fprintf(b, `	inst.%s = %s
`, plainFieldName, zeroValueLiteral)
	}

	return
}
func (inst *GoClassBuilder) ComposeAttributeClassAndFactoryCode(clsNamer gocodegen.GoClassNamerI, tableName naming.StylableName, sectionName naming.StylableName, sectionIdx int, totalSections int, sectionIRH *common.IntermediatePairHolder, tableRowConfig common.TableRowConfigE) (err error) {
	b := inst.builder
	var clsNames gocodegen.ClassNames
	clsNames, err = gocodegen.NewClassNames(clsNamer, tableName, sectionName, sectionIdx, totalSections)
	if err != nil {
		err = eh.Errorf("unable to generate class names: %w", err)
		return
	}

	_, err = fmt.Fprintf(b, `type %s struct {
	errs []error
	state runtime.EntityStateE
    parent *%s
`, clsNames.InAttributeClassName, clsNames.InSectionClassName)
	if err != nil {
		return
	}
	err = inst.composeFieldRelatedCodeAll(structFieldOperationDeclaration, sectionIRH.IterateColumnProps(), "")
	if err != nil {
		return
	}
	membershipIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectMembership)
	err = inst.composeFieldRelatedCodeAll(structFieldOperationDeclareContainerLength, membershipIRH.IterateColumnProps(), "")
	if err != nil {
		return
	}
	nonScalarIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectNonScalar)
	err = inst.composeFieldRelatedCodeAll(structFieldOperationDeclareContainerLength, nonScalarIRH.IterateColumnProps(), "")
	if err != nil {
		return
	}
	_, err = fmt.Fprintf(b, `}

func New%s(builder *%s.RecordBuilder, parent *%s) (inst *%s) {
	inst = &%s{}
	inst.errs = make([]error,0,8)
	inst.state = runtime.EntityStateInitial
	inst.parent = parent
`, clsNames.InAttributeClassName,
		inst.builderPkg.Alias,
		clsNames.InSectionClassName,
		clsNames.InAttributeClassName,
		clsNames.InAttributeClassName)
	if err != nil {
		return
	}
	err = inst.composeFieldRelatedCodeAll(structFieldOperationInitialization, sectionIRH.IterateColumnProps(), "")
	if err != nil {
		return
	}
	_, err = b.WriteString(`
	return inst
}
`)
	if err != nil {
		return
	}

	return
}

func (inst *GoClassBuilder) ComposeSectionClassAndFactoryCode(clsNamer gocodegen.GoClassNamerI, tableName naming.StylableName, sectionName naming.StylableName, sectionIdx int, totalSections int, sectionIRH *common.IntermediatePairHolder, tableRowConfig common.TableRowConfigE) (err error) {
	b := inst.builder
	var clsNames gocodegen.ClassNames
	clsNames, err = gocodegen.NewClassNames(clsNamer, tableName, sectionName, sectionIdx, totalSections)
	if err != nil {
		err = eh.Errorf("unable to generate class names: %w", err)
		return
	}
	nonScalarIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectNonScalar)
	scalarIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectScalar)

	_, err = fmt.Fprintf(b, `type %s struct {
	errs []error
    inAttr *%s
	state runtime.EntityStateE
	attributeCount int
    parent *%s
`, clsNames.InSectionClassName, clsNames.InAttributeClassName, clsNames.InEntityClassName)
	if err != nil {
		return
	}

	err = inst.composeFieldRelatedCodeAll(structFieldOperationDeclaration, scalarIRH.IterateColumnProps(), "")
	if err != nil {
		return
	}
	err = inst.composeFieldRelatedCodeAll(structFieldOperationDeclaration, nonScalarIRH.IterateColumnProps(), "")
	if err != nil {
		return
	}

	_, err = fmt.Fprintf(b, `}
func New%s(builder *%s.RecordBuilder, parent *%s) (inst *%s) {
	inst = &%s{}
	inAttr := New%s(builder,inst)
	inst.errs = make([]error,0,8)
	inst.state = runtime.EntityStateInitial
	inst.inAttr = inAttr
	inst.parent = parent
`,
		clsNames.InSectionClassName,
		inst.builderPkg.Alias,
		clsNames.InEntityClassName,
		clsNames.InSectionClassName,
		clsNames.InSectionClassName,
		clsNames.InAttributeClassName)
	if err != nil {
		return
	}
	err = inst.composeFieldRelatedCodeAll(structFieldOperationInitialization, scalarIRH.IterateColumnProps(), "")
	if err != nil {
		return
	}
	err = inst.composeFieldRelatedCodeAll(structFieldOperationInitialization, nonScalarIRH.IterateColumnProps(), "")
	if err != nil {
		return
	}
	_, err = b.WriteString(`
	return inst
}
`)
	if err != nil {
		return
	}

	return
}

func (inst *GoClassBuilder) composeStateVerificationCode(allowedSrcStates []runtime.EntityStateE, errReturnValue bool, instRetrExpr string) (err error) {
	b := inst.builder
	var onErrCode string
	if errReturnValue {
		onErrCode = `		err = runtime.ErrInvalidStateTransition
		return`
	} else {
		onErrCode = `		inst.AppendError(runtime.ErrInvalidStateTransition)
		return ` + instRetrExpr
	}

	switch len(allowedSrcStates) {
	case 0:
		break
	case 1:
		_, err = fmt.Fprintf(b, `	if inst.state != runtime.%s {
%s
	}
`, runtime.EntityStateVariableNames[allowedSrcStates[0]], onErrCode)
		if err != nil {
			return
		}
	default:
		_, err = b.WriteString(`	switch inst.state {
	case `)
		if err != nil {
			return
		}
		for i, s := range allowedSrcStates {
			if i > 0 {
				_, err = fmt.Fprintf(b, `, runtime.%s`, runtime.EntityStateVariableNames[s])
			} else {
				_, err = fmt.Fprintf(b, `runtime.%s`, runtime.EntityStateVariableNames[s])
			}
			if err != nil {
				return
			}
		}
		_, err = fmt.Fprintf(b, `:
		break
	default:
%s
	}
`, onErrCode)
		if err != nil {
			return
		}
	}
	return
}
func (inst *GoClassBuilder) composeStateTransitionCode(allowedSrcStates []runtime.EntityStateE, destState runtime.EntityStateE, errReturnValue bool, instRetrExpr string) (err error) {
	b := inst.builder
	switch len(allowedSrcStates) {
	case 0:
		err = eh.Errorf("unable to generate code for empty state list")
		return
	default:
		_, err = b.WriteString(`	switch inst.state {
	case `)
		if err != nil {
			return
		}
		for i, s := range allowedSrcStates {
			if i > 0 {
				_, err = fmt.Fprintf(b, `, runtime.%s`, runtime.EntityStateVariableNames[s])
			} else {
				_, err = fmt.Fprintf(b, `runtime.%s`, runtime.EntityStateVariableNames[s])
			}
			if err != nil {
				return
			}
		}
		_, err = fmt.Fprintf(b, `:
		inst.state = runtime.%s
		break
`, runtime.EntityStateVariableNames[destState])
		if err != nil {
			return
		}
	}
	if errReturnValue {
		_, err = fmt.Fprintf(b, `	default:
		err = runtime.ErrInvalidStateTransition
		return
	}
	`)
	} else {
		_, err = fmt.Fprintf(b, `	default:
		inst.AppendError(runtime.ErrInvalidStateTransition)
		return %s
	}
	`, instRetrExpr)
	}
	return
}
func (inst *GoClassBuilder) composeErrorHandlingCode(className string) (err error) {
	b := inst.builder
	_, err = fmt.Fprintf(b, `
func (inst *%s) AppendError(err error) {
	inst.errs = eh.AppendError(inst.errs,err)
}
func (inst *%s) clearErrors() {
	inst.errs = eh.ClearErrors(inst.errs)
}
`, className, className)
	return
}

func (inst *GoClassBuilder) findFirstMatchingColumnAndGenerateCode(irh *common.IntermediatePairHolder, subType common.IntermediateColumnSubTypeE, role common.ColumnRoleE, op structFieldOperationE) (err error) {
	for cc, cp := range irh.IterateColumnProps() {
		if cc.SubType == subType {
			for i := 0; i < cp.Length(); i++ {
				if cp.Roles[i] == role {
					err = inst.composeFieldRelatedCode(op, cc, cp, i)
					if err != nil {
						return
					}
					return
				}
			}
		}
	}
	err = eb.Build().Stringer("role", role).Errorf("unable to find column with given role")
	return
}

// targetsArrowBuilder reports whether the generated DML writes through
// arrow-go's own RecordBuilder rather than an API-compatible shim.
func (inst *GoClassBuilder) targetsArrowBuilder() bool {
	return inst.builderPkg.ImportPath == DefaultBuilderPackage().ImportPath
}
func deriveSubHolderSelectHomogenousArray(cc common.IntermediateColumnContext) (keep bool) {
	return cc.SubType == common.IntermediateColumnsSubTypeHomogenousArray
}
func deriveSubHolderSelectSet(cc common.IntermediateColumnContext) (keep bool) {
	return cc.SubType == common.IntermediateColumnsSubTypeSet
}
func deriveSubHolderSelectNonScalar(cc common.IntermediateColumnContext) (keep bool) {
	switch cc.SubType {
	case common.IntermediateColumnsSubTypeHomogenousArray,
		common.IntermediateColumnsSubTypeSet:
		return true
	}
	return false
}
func deriveSubHolderSelectNonScalarSupport(cc common.IntermediateColumnContext) (keep bool) {
	switch cc.SubType {
	case common.IntermediateColumnsSubTypeHomogenousArraySupport,
		common.IntermediateColumnsSubTypeSetSupport:
		return true
	}
	return false
}
func deriveSubHolderSelectMembership(cc common.IntermediateColumnContext) (keep bool) {
	return cc.SubType == common.IntermediateColumnsSubTypeMembership
}
func deriveSubHolderSelectMembershipSupport(cc common.IntermediateColumnContext) (keep bool) {
	return cc.SubType == common.IntermediateColumnsSubTypeMembershipSupport
}
func deriveSubHolderSelectScalar(cc common.IntermediateColumnContext) (keep bool) {
	return cc.SubType == common.IntermediateColumnsSubTypeScalar
}
func deriveSubHolderSelectPlainValues(cc common.IntermediateColumnContext) (keep bool) {
	return cc.PlainItemType != common.PlainItemTypeNone
}
func GetMembershipAddFunctionName(role common.ColumnRoleE) (funcName string, err error) {
	switch role {
	case common.ColumnRoleHighCardRef:
		funcName = "AddMembershipHighCardRef"
	case common.ColumnRoleHighCardRefParametrized:
		funcName = "AddMembershipHighCardRefParametrized"
	case common.ColumnRoleHighCardVerbatim:
		funcName = "AddMembershipHighCardVerbatim"
	case common.ColumnRoleLowCardRef:
		funcName = "AddMembershipLowCardRef"
	case common.ColumnRoleLowCardRefParametrized:
		funcName = "AddMembershipLowCardRefParametrized"
	case common.ColumnRoleLowCardVerbatim:
		funcName = "AddMembershipLowCardVerbatim"
	case common.ColumnRoleMixedLowCardRef:
		funcName = "AddMembershipMixedLowCardRef"
	case common.ColumnRoleMixedLowCardVerbatim:
		funcName = "AddMembershipMixedLowCardVerbatim"
	case common.ColumnRoleMixedRefHighCardParameters, common.ColumnRoleMixedVerbatimHighCardParameters:
		// mixed, trigger on other
		break
	default:
		err = ErrUnhandledRole
		return
	}
	return
}
func (inst *GoClassBuilder) ComposeAttributeCode(clsNamer gocodegen.GoClassNamerI, tableName naming.StylableName, sectionName naming.StylableName, sectionIdx int, totalSections int, sectionIRH *common.IntermediatePairHolder, tableRowConfig common.TableRowConfigE) (err error) {
	b := inst.builder
	var clsNames gocodegen.ClassNames
	clsNames, err = gocodegen.NewClassNames(clsNamer, tableName, sectionName, sectionIdx, totalSections)
	if err != nil {
		err = eh.Errorf("unable to generate class names: %w", err)
		return
	}

	haIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectHomogenousArray)
	setIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectSet)
	nonScalarIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectNonScalar)
	nonScalarSupportIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectNonScalarSupport)
	scalarIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectScalar)
	membershipIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectMembership)
	membershipSupportIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectMembershipSupport)

	{ // beginAttribute
		_, err = fmt.Fprintf(b, "func (inst *%s) beginAttribute() {\n", clsNames.InAttributeClassName)
		if err != nil {
			return
		}
		err = inst.composeFieldRelatedCodeAll(structFieldOperationAppendContainer, common.IterateColumnPropsMultiIntermediatePairHolders(nonScalarIRH, membershipIRH), "")
		if err != nil {
			return
		}
		err = inst.composeFieldRelatedCodeAll(structFieldOperationResetContainerLength, common.IterateColumnPropsMultiIntermediatePairHolders(nonScalarIRH, membershipIRH), "")
		if err != nil {
			return
		}
		// FIXME tableRowConfig
		err = inst.composeFieldRelatedCodeAll(structFieldOperationAppendContainer, scalarIRH.IterateColumnProps(), "")
		if err != nil {
			return
		}

		err = inst.composeFieldRelatedCodeAll(structFieldOperationAppendContainer, common.IterateColumnPropsMultiIntermediatePairHolders(nonScalarSupportIRH, membershipSupportIRH), "")
		if err != nil {
			return
		}

		_, err = b.WriteString(`	inst.state = runtime.EntityStateInSection
	inst.clearErrors()
}
`)
		if err != nil {
			return
		}
	}
	{ // AddToContainer/AddToCoContainers and (when mixed with h) AddToSet/AddToCoSets (chain + P void siblings)
		emitAddGroup := func(irh *common.IntermediatePairHolder, funcName string) (err error) {
			if funcName == "" {
				return
			}
			emitArgs := func() (err error) {
				first := true
				for cc, cp := range irh.IterateColumnProps() {
					for i := 0; i < cp.Length(); i++ {
						if !first {
							_, err = b.WriteString(", ")
							if err != nil {
								return
							}
						}
						first = false
						err = inst.composeFieldRelatedCode(structFieldOperationArgDeclarationDemoted, cc, cp, i)
						if err != nil {
							return
						}
					}
				}
				return
			}
			emitArgUseList := func() (err error) {
				err = inst.composeFieldRelatedCodeAll(structFieldOperationArgUse, irh.IterateColumnProps(), ", ")
				return
			}
			// Chain variant — returns *InAttr for caller-side chaining.
			_, err = fmt.Fprintf(b, "func (inst *%s) %s(", clsNames.InAttributeClassName, funcName)
			if err != nil {
				return
			}
			err = emitArgs()
			if err != nil {
				return
			}
			_, err = fmt.Fprintf(b, ") *%s {\n", clsNames.InAttributeClassName)
			if err != nil {
				return
			}
			err = inst.composeStateVerificationCode([]runtime.EntityStateE{runtime.EntityStateInAttribute}, false, "inst")
			if err != nil {
				return
			}
			err = inst.composeFieldRelatedCodeAll(structFieldOperationAppendScalar, irh.IterateColumnProps(), "")
			if err != nil {
				return
			}
			_, err = b.WriteString("\treturn inst\n}\n")
			if err != nil {
				return
			}
			// P sibling — void delegate that drops the chain return.
			// Lets marshallgen-style generated interfaces declare an
			// AttrI without an F-bounded `[Self]` type parameter,
			// since the methods no longer return Self for chaining.
			_, err = fmt.Fprintf(b, "func (inst *%s) %sP(", clsNames.InAttributeClassName, funcName)
			if err != nil {
				return
			}
			err = emitArgs()
			if err != nil {
				return
			}
			_, err = fmt.Fprintf(b, ") {\n\tinst.%s(", funcName)
			if err != nil {
				return
			}
			err = emitArgUseList()
			if err != nil {
				return
			}
			_, err = b.WriteString(")\n}\n")
			return
		}
		haCount := haIRH.CountColumns()
		setCount := setIRH.CountColumns()
		switch {
		case haCount > 0 && setCount > 0:
			// Decoupled h and m planes: h columns share len via AddTo(Co)Container(s),
			// m columns share card independently via AddTo(Co)Set(s).
			haName := "AddToContainer"
			if haCount > 1 {
				haName = "AddToCoContainers"
			}
			if err = emitAddGroup(haIRH, haName); err != nil {
				return
			}
			setName := "AddToSet"
			if setCount > 1 {
				setName = "AddToCoSets"
			}
			if err = emitAddGroup(setIRH, setName); err != nil {
				return
			}
		case haCount > 0:
			haName := "AddToContainer"
			if haCount > 1 {
				haName = "AddToCoContainers"
			}
			if err = emitAddGroup(haIRH, haName); err != nil {
				return
			}
		case setCount > 0:
			setName := "AddToContainer"
			if setCount > 1 {
				setName = "AddToCoContainers"
			}
			if err = emitAddGroup(setIRH, setName); err != nil {
				return
			}
		}
	}

	{ // membership
		var mixedParamsIdx [2]int
		var mixedParamsCc [2]common.IntermediateColumnContext
		var mixedParamsCp [2]*common.IntermediateColumnProps
		mixedParamsIdx[0] = -1
		mixedParamsIdx[1] = -1
		for cc, cp := range membershipIRH.IterateColumnProps() {
			for i := 0; i < cp.Length(); i++ {
				switch cp.Roles[i] {
				case common.ColumnRoleMixedRefHighCardParameters:
					mixedParamsIdx[0] = i
					mixedParamsCp[0] = cp
					mixedParamsCc[0] = cc
				case common.ColumnRoleMixedVerbatimHighCardParameters:
					mixedParamsIdx[1] = i
					mixedParamsCp[1] = cp
					mixedParamsCc[1] = cc
				}
			}
		}
		for cc, cp := range membershipIRH.IterateColumnProps() {
			for i := 0; i < cp.Length(); i++ {
				var funcName string
				mixed := -1
				role := cp.Roles[i]
				switch role {
				case common.ColumnRoleMixedLowCardRef:
					mixed = 0
				case common.ColumnRoleMixedLowCardVerbatim:
					mixed = 1
				}
				funcName, err = GetMembershipAddFunctionName(role)
				if err != nil {
					err = eh.Errorf("unable to get membership add function name: %w", err)
					return
				}
				if mixed >= 0 && mixedParamsIdx[mixed] < 0 {
					err = eh.Errorf("unable to find all columns for mixed membership spec")
					return
				}

				if funcName != "" {
					f := func(funcName string, retrType string, instRetrExpr string) (err error) {
						if mixed >= 0 {
							_, err = fmt.Fprintf(b, "func (inst *%s) %s(", clsNames.InAttributeClassName, funcName)
							if err != nil {
								return
							}
							err = inst.composeFieldRelatedCode(structFieldOperationArgDeclaration, cc, cp, i)
							if err != nil {
								return
							}
							_, err = b.WriteString(", ")
							if err != nil {
								return
							}
							err = inst.composeFieldRelatedCode(structFieldOperationArgDeclaration, mixedParamsCc[mixed], mixedParamsCp[mixed], mixedParamsIdx[mixed])
							if err != nil {
								return
							}
							_, err = fmt.Fprintf(b, ") %s {\n", retrType)
							if err != nil {
								return
							}
							err = inst.composeStateVerificationCode([]runtime.EntityStateE{runtime.EntityStateInAttribute}, false, instRetrExpr)
							if err != nil {
								return
							}
							err = inst.composeFieldRelatedCode(structFieldOperationAppendScalar, cc, cp, i)
							if err != nil {
								return
							}
							err = inst.composeFieldRelatedCode(structFieldOperationAppendScalar, mixedParamsCc[mixed], mixedParamsCp[mixed], mixedParamsIdx[mixed])
							if err != nil {
								return
							}
							err = inst.composeFieldRelatedCode(structFieldOperationIncrementContainerLength, cc, cp, i)
							if err != nil {
								return
							}
							err = inst.composeFieldRelatedCode(structFieldOperationIncrementContainerLength, mixedParamsCc[mixed], mixedParamsCp[mixed], mixedParamsIdx[mixed])
						} else {
							_, err = fmt.Fprintf(b, "func (inst *%s) %s(", clsNames.InAttributeClassName, funcName)
							if err != nil {
								return
							}
							err = inst.composeFieldRelatedCode(structFieldOperationArgDeclaration, cc, cp, i)
							if err != nil {
								return
							}
							_, err = fmt.Fprintf(b, ") %s {\n", retrType)
							if err != nil {
								return
							}
							err = inst.composeStateVerificationCode([]runtime.EntityStateE{runtime.EntityStateInAttribute}, false, instRetrExpr)
							if err != nil {
								return
							}
							err = inst.composeFieldRelatedCode(structFieldOperationAppendScalar, cc, cp, i)
							if err != nil {
								return
							}
							err = inst.composeFieldRelatedCode(structFieldOperationIncrementContainerLength, cc, cp, i)
						}
						if err != nil {
							return
						}
						_, err = b.WriteString("\treturn")
						if err != nil {
							return
						}
						if instRetrExpr != "" {
							_, err = b.WriteString(" " + instRetrExpr)
							if err != nil {
								return
							}
						}
						_, err = b.WriteString("\n}\n")
						if err != nil {
							return
						}
						return
					}
					err = f(funcName, "*"+clsNames.InAttributeClassName, "inst")
					if err != nil {
						return
					}
					err = f(funcName+"P", "", "")
					if err != nil {
						return
					}
				}
			}
		}
	}

	{ // handleMembershipSupportColumns
		_, err = fmt.Fprintf(b, `func (inst *%s) handleMembershipSupportColumns() {
	var l int
	var _ = l
`, clsNames.InAttributeClassName)
		if err != nil {
			return
		}

		for cc, cp := range membershipSupportIRH.IterateColumnProps() {
			for i := 0; i < cp.Length(); i++ {
				var cardinalitySrcRole common.ColumnRoleE
				role := cp.Roles[i]
				if !role.IsCardinalityRole() {
					continue
				}
				cardinalitySrcRole, err = common.GetMembershipRoleByCardinalityRole(role)
				if err != nil {
					err = eb.Build().Stringer("role", role).Errorf("unable to resolve cardinality role: %w", err)
					return
				}
				err = inst.findFirstMatchingColumnAndGenerateCode(membershipIRH, common.IntermediateColumnsSubTypeMembership, cardinalitySrcRole, structFieldOperationStoreContainerLength)
				if err != nil {
					return
				}
				err = inst.composeFieldRelatedCode(structFieldOperationAppendContainerLength, cc, cp, i)
				if err != nil {
					return
				}
			}
		}
		// A channel declared single-instance (ADR-0213) has no cardinality
		// column to drain — its arity is a write-time contract instead:
		// exactly one membership per attribute, checked when the attribute
		// completes (after the ambient-membership replay, which runs first).
		for cc, cp := range membershipIRH.IterateColumnProps() {
			for i := 0; i < cp.Length(); i++ {
				role := cp.Roles[i]
				spec, isIdentity := common.GetMembershipSpecByMembershipRole(role)
				if !isIdentity {
					continue
				}
				if (cc.SingleMembership|common.SingleMembershipSpecs(cc.UseAspects))&spec == 0 {
					continue
				}
				err = inst.composeFieldRelatedCode(structFieldOperationStoreContainerLength, cc, cp, i)
				if err != nil {
					return
				}
				_, err = fmt.Fprintf(b, `	if l != 1 {
		inst.AppendError(eb.Build().Str("section", %q).Str("channel", %q).Int("count", l).Errorf("%%w", runtime.ErrSingleMembershipViolated))
	}
`, cc.SectionName.String(), role.String())
				if err != nil {
					return
				}
			}
		}
		_, err = b.WriteString(`}
`)
		if err != nil {
			return
		}
	}

	{ // handleNonScalarSupportColumns
		_, err = fmt.Fprintf(b, `func (inst *%s) handleNonScalarSupportColumns() {
	var l int
	var _ = l
`,
			clsNames.InAttributeClassName)
		if err != nil {
			return
		}
		for cc, cp := range nonScalarSupportIRH.IterateColumnProps() {
			switch cc.SubType {
			case common.IntermediateColumnsSubTypeHomogenousArraySupport:
				for i := 0; i < cp.Length(); i++ {
					if cp.Roles[i] == common.ColumnRoleLength {
						err = inst.findFirstMatchingColumnAndGenerateCode(nonScalarIRH, common.IntermediateColumnsSubTypeHomogenousArray, common.ColumnRoleValue, structFieldOperationStoreContainerLength)
						if err != nil {
							return
						}
						err = inst.composeFieldRelatedCode(structFieldOperationAppendContainerLength, cc, cp, i)
						if err != nil {
							return
						}
					}
				}
			}
		}
		for cc, cp := range nonScalarSupportIRH.IterateColumnProps() {
			switch cc.SubType {
			case common.IntermediateColumnsSubTypeSetSupport:
				for i := 0; i < cp.Length(); i++ {
					if cp.Roles[i] == common.ColumnRoleCardinality {
						err = inst.findFirstMatchingColumnAndGenerateCode(nonScalarIRH, common.IntermediateColumnsSubTypeSet, common.ColumnRoleValue, structFieldOperationStoreContainerLength)
						if err != nil {
							return
						}
						err = inst.composeFieldRelatedCode(structFieldOperationAppendContainerLength, cc, cp, i)
						if err != nil {
							return
						}
					}
				}
			}
		}
		_, err = b.WriteString(`}
`)
		if err != nil {
			return
		}
	}

	{ // applyAmbientMemberships (ADR-0112 M1): replay the entity's ambient
		// HighCardRef memberships onto this attribute, before completeAttribute
		// counts them. Emitted with a body only when the section declares a
		// HighCardRef membership column; a no-op otherwise, and inert (nil
		// ambient stack) when nothing was pushed. The state guard keeps a
		// wrong-state End* call from appending one spurious error per pushed
		// id on top of its own transition error.
		hasHighCardRef := false
		for _, cp := range membershipIRH.IterateColumnProps() {
			for i := 0; i < cp.Length(); i++ {
				if cp.Roles[i] == common.ColumnRoleHighCardRef {
					hasHighCardRef = true
				}
			}
		}
		_, err = fmt.Fprintf(b, "func (inst *%s) applyAmbientMemberships() {\n", clsNames.InAttributeClassName)
		if err != nil {
			return
		}
		if hasHighCardRef {
			_, err = b.WriteString("\tif inst.state != runtime.EntityStateInAttribute {\n\t\treturn\n\t}\n\tfor _, v := range inst.parent.parent.ambientHighCardRef {\n\t\tinst.AddMembershipHighCardRefP(v)\n\t}\n")
			if err != nil {
				return
			}
		}
		_, err = b.WriteString("}\n")
		if err != nil {
			return
		}
	}
	{ // completeAttribute
		_, err = fmt.Fprintf(b, `func (inst *%s) completeAttribute() {
	inst.handleMembershipSupportColumns()
	inst.handleNonScalarSupportColumns()
}
`,
			clsNames.InAttributeClassName)
		if err != nil {
			return
		}
	}
	{ // EndSection
		_, err = fmt.Fprintf(b, `func (inst *%s) EndSection() *%s {
`,
			clsNames.InAttributeClassName, clsNames.InEntityClassName)
		if err != nil {
			return
		}
		// ADR-0112 M1: this InAttr.EndSection closes an open attribute too, so
		// replay ambient memberships before the transition (state InAttribute).
		_, err = b.WriteString("\tinst.applyAmbientMemberships()\n")
		if err != nil {
			return
		}
		err = inst.composeStateTransitionCode([]runtime.EntityStateE{runtime.EntityStateInAttribute}, runtime.EntityStateInitial, false, "inst.parent.parent")
		if err != nil {
			return
		}
		_, err = b.WriteString(`
	inst.completeAttribute()
	inst.parent.endAttribute()
	inst.parent.EndSection()
	return inst.parent.parent
}
`)
		if err != nil {
			return
		}
	}

	{ // EndAttribute (chain + P void sibling)
		_, err = fmt.Fprintf(b, `func (inst *%s) EndAttribute() *%s {
`,
			clsNames.InAttributeClassName, clsNames.InSectionClassName)
		if err != nil {
			return
		}
		// ADR-0112 M1: replay ambient memberships while state is still
		// InAttribute (AddMembership* guards on it), before the transition.
		_, err = b.WriteString("\tinst.applyAmbientMemberships()\n")
		if err != nil {
			return
		}
		err = inst.composeStateTransitionCode([]runtime.EntityStateE{runtime.EntityStateInAttribute}, runtime.EntityStateInSection, false, "inst.parent")
		if err != nil {
			return
		}
		_, err = b.WriteString(`
	inst.completeAttribute()
	inst.parent.endAttribute()
	return inst.parent
}
`)
		if err != nil {
			return
		}
		// P sibling — void delegate, lets marshallgen-style AttrI
		// interfaces avoid an F-bounded `[Sec]` return-type parameter.
		_, err = fmt.Fprintf(b, `func (inst *%s) EndAttributeP() {
	inst.EndAttribute()
}
`, clsNames.InAttributeClassName)
		if err != nil {
			return
		}
	}

	err = inst.composeErrorHandlingCode(clsNames.InAttributeClassName)
	if err != nil {
		return
	}

	return
}

// exportedFieldNames returns the UpperCamelCase field names of every value
// sub-column in irh, in iteration order — the exported fields of a generated
// <Section>Attr value struct and the `attr.<Field>` references in its Add method.
func exportedFieldNames(irh *common.IntermediatePairHolder) (out []string) {
	for _, cp := range irh.IterateColumnProps() {
		for i := 0; i < cp.Length(); i++ {
			out = append(out, cp.Names[i].Convert(naming.UpperCamelCase).String())
		}
	}
	return
}

// joinAttrRefs renders `attr.<Field>` (or `attr.<Field>[i]` when index) for each
// name, comma-separated — the argument lists inside a generated Add method.
func joinAttrRefs(names []string, index bool) string {
	var sb strings.Builder
	for k, n := range names {
		if k > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString("attr.")
		sb.WriteString(n)
		if index {
			sb.WriteString("[i]")
		}
	}
	return sb.String()
}

// composeAttrStructFields emits one exported struct field per value sub-column
// across the given sub-holders (name = UpperCamelCase, type = GenerateType, which
// is []T for an array/set sub-column) — the body of a <Section>Attr value struct.
func (inst *GoClassBuilder) composeAttrStructFields(irhs ...*common.IntermediatePairHolder) (err error) {
	for _, irh := range irhs {
		for _, cp := range irh.IterateColumnProps() {
			for i := 0; i < cp.Length(); i++ {
				_, err = fmt.Fprintf(inst.builder, "\t%s ", cp.Names[i].Convert(naming.UpperCamelCase).String())
				if err != nil {
					return
				}
				if err = inst.tech.GenerateType(cp.CanonicalType[i]); err != nil {
					return
				}
				if _, err = inst.builder.WriteString("\n"); err != nil {
					return
				}
			}
		}
	}
	return
}

func (inst *GoClassBuilder) ComposeSectionCode(clsNamer gocodegen.GoClassNamerI, tableName naming.StylableName, sectionName naming.StylableName, sectionIdx int, totalSections int, sectionIRH *common.IntermediatePairHolder, tableRowConfig common.TableRowConfigE) (err error) {
	b := inst.builder
	var clsNames gocodegen.ClassNames
	clsNames, err = gocodegen.NewClassNames(clsNamer, tableName, sectionName, sectionIdx, totalSections)
	if err != nil {
		err = eh.Errorf("unable to generate class names: %w", err)
		return
	}
	scalarIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectScalar)

	{ // endAttribute
		_, err = fmt.Fprintf(b, `func (inst *%s) endAttribute() {
`, clsNames.InSectionClassName)
		if err != nil {
			return
		}
		err = inst.composeStateTransitionCode([]runtime.EntityStateE{runtime.EntityStateInAttribute}, runtime.EntityStateInSection, false, "")
		if err != nil {
			return
		}
		_, err = b.WriteString(`}
`)
		if err != nil {
			return
		}
	}
	{ // BeginAttribute
		_, err = fmt.Fprintf(b, `func (inst *%s) BeginAttribute(`, clsNames.InSectionClassName)
		if err != nil {
			return
		}

		err = inst.composeFieldRelatedCodeAll(structFieldOperationArgDeclaration, scalarIRH.IterateColumnProps(), ", ")
		if err != nil {
			return
		}
		_, err = fmt.Fprintf(b, `) *%s {
`, clsNames.InAttributeClassName)
		if err != nil {
			return
		}
		err = inst.composeStateTransitionCode([]runtime.EntityStateE{runtime.EntityStateInSection}, runtime.EntityStateInAttribute, false, "inst.inAttr")
		if err != nil {
			return
		}
		err = inst.composeFieldRelatedCodeAll(structFieldOperationAppendScalar, scalarIRH.IterateColumnProps(), "")
		if err != nil {
			return
		}
		_, err = fmt.Fprintf(b, `	inst.attributeCount++

	inst.inAttr.state = inst.state
	return inst.inAttr
}
`)
		if err != nil {
			return
		}
	}
	{ // BeginAttributeSingle — QoL wrapper that populates each non-scalar
		// value column with exactly one element (array of size 1 / set of
		// cardinality 1), mirroring the scalar BeginAttribute(v) signature
		// shape. Emitted only when the section has at least one non-scalar
		// value column; otherwise BeginAttribute alone already covers it.
		nonScalarIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectNonScalar)
		nonScalarCount := nonScalarIRH.CountColumns()
		if nonScalarCount > 0 {
			_, err = fmt.Fprintf(b, `func (inst *%s) BeginAttributeSingle(`, clsNames.InSectionClassName)
			if err != nil {
				return
			}
			err = inst.composeFieldRelatedCodeAll(structFieldOperationArgDeclaration, scalarIRH.IterateColumnProps(), ", ")
			if err != nil {
				return
			}
			if scalarIRH.CountColumns() > 0 {
				_, err = b.WriteString(", ")
				if err != nil {
					return
				}
			}
			err = inst.composeFieldRelatedCodeAll(structFieldOperationArgDeclarationDemoted, nonScalarIRH.IterateColumnProps(), ", ")
			if err != nil {
				return
			}
			_, err = fmt.Fprintf(b, `) *%s {
	return inst.BeginAttribute(`, clsNames.InAttributeClassName)
			if err != nil {
				return
			}
			err = inst.composeFieldRelatedCodeAll(structFieldOperationArgUse, scalarIRH.IterateColumnProps(), ", ")
			if err != nil {
				return
			}
			haIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectHomogenousArray)
			setIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectSet)
			haCount := haIRH.CountColumns()
			setCount := setIRH.CountColumns()
			switch {
			case haCount > 0 && setCount > 0:
				haName := "AddToContainer"
				if haCount > 1 {
					haName = "AddToCoContainers"
				}
				setName := "AddToSet"
				if setCount > 1 {
					setName = "AddToCoSets"
				}
				_, err = fmt.Fprintf(b, ").%s(", haName)
				if err != nil {
					return
				}
				err = inst.composeFieldRelatedCodeAll(structFieldOperationArgUse, haIRH.IterateColumnProps(), ", ")
				if err != nil {
					return
				}
				_, err = fmt.Fprintf(b, ").%s(", setName)
				if err != nil {
					return
				}
				err = inst.composeFieldRelatedCodeAll(structFieldOperationArgUse, setIRH.IterateColumnProps(), ", ")
				if err != nil {
					return
				}
			default:
				helperName := "AddToContainer"
				if nonScalarCount > 1 {
					helperName = "AddToCoContainers"
				}
				_, err = fmt.Fprintf(b, ").%s(", helperName)
				if err != nil {
					return
				}
				err = inst.composeFieldRelatedCodeAll(structFieldOperationArgUse, nonScalarIRH.IterateColumnProps(), ", ")
				if err != nil {
					return
				}
			}
			_, err = b.WriteString(")\n}\n")
			if err != nil {
				return
			}
		}
	}
	{ // Add(<Section>Attr) — named value-struct API. Binds value sub-columns by
		// NAME and lowers to BeginAttribute + AddTo(Co)Container(s)P (+ AddTo(Co)Set(s)P
		// when a section carries both h and m columns), returning the attribute cursor
		// so membership + EndAttributeP chain as usual.
		attrTypeName := clsNames.InSectionClassName + "Attr"
		haIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectHomogenousArray)
		setIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectSet)
		nonScalarIRH := sectionIRH.DeriveSubHolder(deriveSubHolderSelectNonScalar)
		scalarNames := exportedFieldNames(scalarIRH)
		haNames := exportedFieldNames(haIRH)
		setNames := exportedFieldNames(setIRH)

		_, err = fmt.Fprintf(b, "type %s struct {\n", attrTypeName)
		if err != nil {
			return
		}
		if err = inst.composeAttrStructFields(scalarIRH, nonScalarIRH); err != nil {
			return
		}
		_, err = fmt.Fprintf(b, "}\n\nfunc (inst *%s) Add(attr %s) *%s {\n", clsNames.InSectionClassName, attrTypeName, clsNames.InAttributeClassName)
		if err != nil {
			return
		}

		emitLenCheck := func(names []string) (err error) {
			if len(names) < 2 {
				return
			}
			conds := make([]string, 0, len(names)-1)
			for k := 1; k < len(names); k++ {
				conds = append(conds, fmt.Sprintf("len(attr.%s) != len(attr.%s)", names[k], names[0]))
			}
			_, err = fmt.Fprintf(b, "\tif %s {\n\t\tinst.AppendError(eh.Errorf(%q))\n\t\treturn inst.inAttr\n\t}\n", strings.Join(conds, " || "), attrTypeName+".Add: co-container fields have unequal length")
			return
		}
		if err = emitLenCheck(haNames); err != nil {
			return
		}
		if err = emitLenCheck(setNames); err != nil {
			return
		}

		_, err = fmt.Fprintf(b, "\ta := inst.BeginAttribute(%s)\n", joinAttrRefs(scalarNames, false))
		if err != nil {
			return
		}
		if len(haNames) > 0 {
			addMethod := "AddToContainer"
			if len(haNames) > 1 {
				addMethod = "AddToCoContainers"
			}
			_, err = fmt.Fprintf(b, "\tfor i := range attr.%s {\n\t\ta.%sP(%s)\n\t}\n", haNames[0], addMethod, joinAttrRefs(haNames, true))
			if err != nil {
				return
			}
		}
		if len(setNames) > 0 {
			addMethod := "AddToContainer"
			if len(haNames) > 0 {
				addMethod = "AddToSet"
				if len(setNames) > 1 {
					addMethod = "AddToCoSets"
				}
			} else if len(setNames) > 1 {
				addMethod = "AddToCoContainers"
			}
			_, err = fmt.Fprintf(b, "\tfor i := range attr.%s {\n\t\ta.%sP(%s)\n\t}\n", setNames[0], addMethod, joinAttrRefs(setNames, true))
			if err != nil {
				return
			}
		}
		_, err = b.WriteString("\treturn a\n}\n")
		if err != nil {
			return
		}
	}
	{ // CheckErrors
		_, err = fmt.Fprintf(b, `func (inst *%s) CheckErrors() (err error) {
	err = eh.CheckErrors(slices.Concat(inst.errs,inst.inAttr.errs))
	return
}
`, clsNames.InSectionClassName)
		if err != nil {
			return
		}
	}
	err = inst.composeSharedMethods(clsNames.InSectionClassName)
	if err != nil {
		return
	}
	{ // EndSection
		_, err = fmt.Fprintf(b, `func (inst *%s) EndSection() *%s {
`, clsNames.InSectionClassName, clsNames.InEntityClassName)
		if err != nil {
			return
		}
		err = inst.composeStateTransitionCode([]runtime.EntityStateE{runtime.EntityStateInSection}, runtime.EntityStateInitial, false, "inst.parent")
		if err != nil {
			return
		}
		_, err = b.WriteString(`
	return inst.parent
}
`)
		if err != nil {
			return
		}
	}

	{ // beginSection
		_, err = fmt.Fprintf(b, `
func (inst *%s) beginSection() {
	inst.state = runtime.EntityStateInSection
	inst.attributeCount = 0
	inst.inAttr.beginAttribute()
}
`, clsNames.InSectionClassName)
		if err != nil {
			return
		}
	}
	{ // resetSection
		_, err = fmt.Fprintf(b, `
func (inst *%s) resetSection() {
	inst.clearErrors()
	inst.inAttr.clearErrors()
	inst.attributeCount = 0
	inst.state = runtime.EntityStateInitial
}
`, clsNames.InSectionClassName)
		if err != nil {
			return
		}
	}

	err = inst.composeErrorHandlingCode(clsNames.InSectionClassName)
	if err != nil {
		return
	}

	return
}
func itemTypeToSetterName(itemType common.PlainItemTypeE) (setterName string) {
	switch itemType {
	case common.PlainItemTypeEntityId:
		return "SetId"
	case common.PlainItemTypeEntityTimestamp:
		return "SetTimestamp"
	case common.PlainItemTypeEntityRouting:
		return "SetRouting"
	case common.PlainItemTypeEntityLifecycle:
		return "SetLifecycle"
	case common.PlainItemTypeTransaction:
		return "SetTransaction"
	case common.PlainItemTypeOpaque:
		return "SetOpaque"
	}
	return
}
func (inst *GoClassBuilder) ComposeEntityClassAndFactoryCode(clsNamer gocodegen.GoClassNamerI, tableName naming.StylableName, sectionNames []naming.StylableName, ir *common.IntermediateTableRepresentation, tableRowConfig common.TableRowConfigE, entityIRH *common.IntermediatePairHolder) (err error) {
	b := inst.builder
	var clsNames gocodegen.ClassNames
	clsNames, err = gocodegen.NewClassNamesEntityOnly(clsNamer, tableName)
	if err != nil {
		err = eh.Errorf("unable to generate class names: %w", err)
		return
	}

	gocodegen.EmitGeneratingCodeLocation(b)
	_, err = fmt.Fprintf(b, `type %s struct {
	errs []error
	state runtime.EntityStateE
	allocator memory.Allocator
	builder *%s.RecordBuilder
	records []%s
`, clsNames.InEntityClassName, inst.builderPkg.Alias, inst.builderPkg.RecordType)
	if err != nil {
		return
	}
	for i, sectionName := range sectionNames {
		clsNames, err = gocodegen.NewClassNames(clsNamer, tableName, sectionName, i, len(sectionNames))
		if err != nil {
			err = eh.Errorf("unable to create class names: %w", err)
			return
		}
		_, err = fmt.Fprintf(b, `	section%02dInst *%s
	section%02dState runtime.EntityStateE
`,
			i, clsNames.InSectionClassName, i)
		if err != nil {
			return
		}
	}
	// activeSections hint (ADR-0042 M9): if non-nil, beginSections only
	// calls beginSection for indices where mask[i] is true. Skips
	// list-slot-start Append chains for sections the caller knows it
	// won't populate. Production callers (e.g. buscodec dispatch)
	// precompute this once per kind at registration.
	_, err = fmt.Fprintf(b, `	activeSections *[%d]bool
`, len(sectionNames))
	if err != nil {
		return
	}
	// ambientHighCardRef holds the entity's pushed ambient HighCardRef
	// memberships (ADR-0112 M1): every attribute replays them as it closes, so
	// a stamp lands on each attribute in scope. Caller-managed via
	// PushMembershipHighCardRef / PopMembershipsHighCardRef; not reset by the
	// frame lifecycle. nil (nothing pushed) makes the replay a no-op.
	_, err = b.WriteString("\tambientHighCardRef []uint64\n")
	if err != nil {
		return
	}
	plainIRH := entityIRH.DeriveSubHolder(deriveSubHolderSelectPlainValues)
	plainScalarIRH := plainIRH.DeriveSubHolder(deriveSubHolderSelectScalar)
	plainNonScalarIRH := plainIRH.DeriveSubHolder(deriveSubHolderSelectNonScalar)
	err = inst.composeFieldRelatedCodeAll(structFieldOperationPlainDeclaration, plainScalarIRH.IterateColumnProps(), "\n")
	if err != nil {
		return
	}
	err = inst.composeFieldRelatedCodeAll(structFieldOperationPlainDeclaration, plainNonScalarIRH.IterateColumnProps(), "\n")
	if err != nil {
		return
	}
	err = inst.composeFieldRelatedCodeAll(structFieldOperationDeclaration, plainScalarIRH.IterateColumnProps(), "\n")
	if err != nil {
		return
	}
	err = inst.composeFieldRelatedCodeAll(structFieldOperationDeclaration, plainNonScalarIRH.IterateColumnProps(), "\n")
	if err != nil {
		return
	}
	var schemaFactoryName string
	schemaFactoryName, err = clsNamer.ComposeSchemaFactoryName(tableName)
	if err != nil {
		return
	}
	_, err = fmt.Fprintf(b, `
}

func New%s(allocator memory.Allocator, estimatedNumberOfRecords int) (inst *%s) {
	inst = &%s{}
	inst.errs = make([]error,0,8)
	inst.state = runtime.EntityStateInitial
	inst.allocator = allocator
	inst.records = make([]%s,0,estimatedNumberOfRecords)
	schema := %s()
	builder := %s.NewRecordBuilder(allocator, schema)
	inst.builder = builder
	inst.initSections(builder)
`,
		clsNames.InEntityClassName,
		clsNames.InEntityClassName,
		clsNames.InEntityClassName,
		inst.builderPkg.RecordType,
		schemaFactoryName,
		inst.builderPkg.Alias)
	if err != nil {
		return
	}

	for cc, cp := range ir.IterateColumnProps() {
		if cc.PlainItemType != common.PlainItemTypeNone {
			for i := 0; i < cp.Length(); i++ {
				err = inst.composeFieldRelatedCode(structFieldOperationInitialization, cc, cp, i)
				if err != nil {
					return
				}
			}
		}
	}
	_, err = b.WriteString(`
	return inst
}
`)
	if err != nil {
		return
	}
	// ADR-0042 M9 — hint methods. Under private control (ADR-0100 SD6) the
	// raw Builder() accessor is dropped — its only in-tree use, Close's
	// Release, is served by the ReleaseBuilder driver — and SetActiveSections
	// is unexported like the rest of the control surface.
	_, err = fmt.Fprintf(b, `
// SetActiveSections marks which section indices BeginEntity should
// initialise (skipping beginSection for the rest). Pass nil to clear.
// The hint is a performance optimisation for shim builders, paired
// with the builder's SetActiveFields over the marked sections'
// columns; BeginAttribute on an unmarked section is an invalid state
// transition. On the arrow RecordBuilder the hint has no effect:
// every section starts, so its list columns stay row-aligned.
func (inst *%s) %s(idxs []int) {
	if idxs == nil { inst.activeSections = nil; return }
	var mask [%d]bool
	for _, i := range idxs {
		if i >= 0 && i < len(mask) { mask[i] = true }
	}
	inst.activeSections = &mask
}
`, clsNames.InEntityClassName, inst.ctrlName("SetActiveSections"), len(sectionNames))
	if err != nil {
		return
	}
	if !inst.privateControl {
		_, err = fmt.Fprintf(b, `
// Builder exposes the underlying RecordBuilder so callers can apply
// shim-level hints (e.g. SetActiveFields on the arrowrowbinary /
// arrowsparserb / arrowrowcbor backends).
func (inst *%s) Builder() *%s.RecordBuilder { return inst.builder }
`, clsNames.InEntityClassName, inst.builderPkg.Alias)
		if err != nil {
			return
		}
	}

	// %sSectionIndices maps each section's canonical name to its
	// section00Inst…sectionNNInst slot. Lets downstream codec
	// generators (e.g. marshallgen-driven wrappers) compute
	// SetActiveSections inputs from section names without hand-
	// maintaining a parallel table — the map is derived from the
	// same TableDesc that drives the section instance ordering, so
	// drift is impossible by construction.
	_, err = fmt.Fprintf(b, `
// %sSectionIndices maps each section name to its section%%02dInst slot in
// the generated entity. Useful for callers that need to compute
// SetActiveSections inputs from section names — for example, the
// marshallgen-driven keelson codec wrappers.
var %sSectionIndices = map[string]int{
`, clsNames.InEntityClassName, clsNames.InEntityClassName)
	if err != nil {
		return
	}
	for i, sectionName := range sectionNames {
		_, err = fmt.Fprintf(b, "\t%q: %d,\n", sectionName.String(), i)
		if err != nil {
			return
		}
	}
	_, err = b.WriteString("}\n")
	if err != nil {
		return
	}
	return
}
func (inst *GoClassBuilder) ComposeEntityCode(clsNamer gocodegen.GoClassNamerI, tableName naming.StylableName, sectionNames []naming.StylableName, ir *common.IntermediateTableRepresentation, tableRowConfig common.TableRowConfigE, entityIRH *common.IntermediatePairHolder) (err error) {
	plainIRH := entityIRH.DeriveSubHolder(deriveSubHolderSelectPlainValues)
	//taggedIRH := entityIRH.DeriveSubHolder(deriveSubHolderSelectTaggedValues)
	plainSetterIRH := plainIRH.DeriveSubHolder(func(cc common.IntermediateColumnContext) (keep bool) {
		keep = itemTypeToSetterName(cc.PlainItemType) != ""
		return
	})
	var clsNames gocodegen.ClassNames
	clsNames, err = gocodegen.NewClassNamesEntityOnly(clsNamer, tableName)
	if err != nil {
		err = eh.Errorf("unable to generate class names: %w", err)
		return
	}

	b := inst.builder
	var columnSetters map[common.PlainItemTypeE][]plainColumnSetter
	columnSetters, err = plainColumnSettersByItemType(plainSetterIRH)
	if err != nil {
		return
	}
	{ // setter
		for _, pt := range common.AllPlainItemTypes {
			setterName := inst.ctrlName(itemTypeToSetterName(pt))
			irh := plainSetterIRH.DeriveSubHolder(func(cc common.IntermediateColumnContext) (keep bool) {
				return cc.PlainItemType == pt
			})
			if irh.Length() == 0 {
				continue
			}
			gocodegen.EmitGeneratingCodeLocation(b)
			err = inst.composeGroupedSetterDoc(setterName, irh, columnSetters[pt])
			if err != nil {
				return
			}
			_, err = fmt.Fprintf(b, `func (inst *%s) %s(`, clsNames.InEntityClassName, setterName)
			if err != nil {
				return
			}
			first := true
			for cc, cp := range irh.IterateColumnProps() {
				for j := 0; j < cp.Length(); j++ {
					if !first {
						_, err = b.WriteString(", ")
						if err != nil {
							return
						}
					}
					first = false
					err = inst.composeFieldRelatedCode(structFieldOperationArgDeclaration, cc, cp, j)
					if err != nil {
						return
					}
				}
			}
			_, err = fmt.Fprintf(b, `) *%s {
`, clsNames.InEntityClassName)
			if err != nil {
				return
			}

			err = inst.composeStateVerificationCode([]runtime.EntityStateE{runtime.EntityStateInEntity}, false, "inst")
			if err != nil {
				return
			}

			for cc, cp := range irh.IterateColumnProps() {
				for j := 0; j < cp.Length(); j++ {
					err = inst.composeFieldRelatedCode(structFieldOperationPlainAssignArg, cc, cp, j)
					if err != nil {
						return
					}
				}
			}
			_, err = fmt.Fprintf(b, `
	return inst
}
`)
			if err != nil {
				return
			}
			err = inst.composePlainColumnSetters(clsNames.InEntityClassName, columnSetters[pt])
			if err != nil {
				return
			}
		}
	}
	{ // ambient memberships (ADR-0112 M1)
		_, err = fmt.Fprintf(b, `// PushMembershipHighCardRef adds id to the ambient HighCardRef memberships
// replayed onto every attribute as it closes, until it is popped.
// The stamp scope — one section vs the whole entity — is the caller's to set.
func (inst *%s) PushMembershipHighCardRef(id uint64) {
	inst.ambientHighCardRef = append(inst.ambientHighCardRef, id)
}

// PopMembershipsHighCardRef removes the last n ambient HighCardRef memberships
// (bounds-clamped); balance it against PushMembershipHighCardRef.
func (inst *%s) PopMembershipsHighCardRef(n int) {
	if n < 0 {
		n = 0
	}
	if n > len(inst.ambientHighCardRef) {
		n = len(inst.ambientHighCardRef)
	}
	inst.ambientHighCardRef = inst.ambientHighCardRef[:len(inst.ambientHighCardRef)-n]
}

// ClearMembershipsHighCardRef drops every ambient HighCardRef membership,
// pushed by anyone. It is the discard-everything counterpart to the balanced
// Push/Pop discipline — for a caller that owns the whole entity (a generated
// store's DiscardPending) and cannot know how many pushes abandoned frames
// left behind.
func (inst *%s) ClearMembershipsHighCardRef() {
	inst.ambientHighCardRef = inst.ambientHighCardRef[:0]
}
`, clsNames.InEntityClassName, clsNames.InEntityClassName, clsNames.InEntityClassName)
		if err != nil {
			return
		}
	}
	{ // appendPlainValues
		_, err = fmt.Fprintf(b, `func (inst *%s) appendPlainValues() {
`, clsNames.InEntityClassName)
		if err != nil {
			return
		}
		err = inst.composeFieldRelatedCodeAll(structFieldOperationPlainAppend, plainIRH.IterateColumnProps(), "\n")
		if err != nil {
			return
		}
		_, err = b.WriteString(`}
`)
		if err != nil {
			return
		}
	}
	{ // resetPlainValues
		_, err = fmt.Fprintf(b, `func (inst *%s) resetPlainValues() {
`, clsNames.InEntityClassName)
		if err != nil {
			return
		}
		err = inst.composeFieldRelatedCodeAll(structFieldOperationPlainReset, plainIRH.IterateColumnProps(), "\n")
		if err != nil {
			return
		}
		_, err = b.WriteString(`}
`)
		if err != nil {
			return
		}
	}
	{ // reset sections
		_, err = fmt.Fprintf(b, `func (inst *%s) initSections(builder *%s.RecordBuilder) {`, clsNames.InEntityClassName, inst.builderPkg.Alias)
		if err != nil {
			return
		}
		for i, sectionName := range sectionNames {
			clsNames, err = gocodegen.NewClassNames(clsNamer, tableName, sectionName, i, len(sectionNames))
			if err != nil {
				err = eh.Errorf("unable to generate class names: %w", err)
				return
			}
			_, err = fmt.Fprintf(b, `
	inst.section%02dInst = New%s(builder, inst)`,
				i, clsNames.InSectionClassName)
			if err != nil {
				return
			}
		}
		_, err = b.WriteString(`
}
`)
		if err != nil {
			return
		}
	}
	{ // beginSections (with optional activeSections hint)
		_, err = fmt.Fprintf(b, `func (inst *%s) beginSections() {
`, clsNames.InEntityClassName)
		if err != nil {
			return
		}
		// The hint is honoured only on shim builders, whose SetActiveFields
		// drops the unstarted sections' columns from the wire. The arrow
		// RecordBuilder needs a list row in every column per entity, so there
		// every section starts regardless.
		if !inst.targetsArrowBuilder() {
			_, err = b.WriteString(`	if mask := inst.activeSections; mask != nil {
`)
			if err != nil {
				return
			}
			for i := range sectionNames {
				_, err = fmt.Fprintf(b, `		if mask[%d] { inst.section%02dInst.beginSection() }
`, i, i)
				if err != nil {
					return
				}
			}
			_, err = b.WriteString(`		return
	}
`)
			if err != nil {
				return
			}
		}
		for i := range sectionNames {
			_, err = fmt.Fprintf(b, `	inst.section%02dInst.beginSection()
`, i)
			if err != nil {
				return
			}
		}
		_, err = b.WriteString(`}
`)
		if err != nil {
			return
		}
	}
	{ // resetSections
		_, err = fmt.Fprintf(b, `func (inst *%s) resetSections() {
`, clsNames.InEntityClassName)
		for i := range sectionNames {
			_, err = fmt.Fprintf(b, `	inst.section%02dInst.resetSection()
`, i)
			if err != nil {
				return
			}
		}
		_, err = b.WriteString(`}
`)
		if err != nil {
			return
		}
	}
	{ // CheckErrors
		_, err = fmt.Fprintf(b, `func (inst *%s) CheckErrors() (err error) {
	err = eh.CheckErrors(inst.errs)
`, clsNames.InEntityClassName)
		if err != nil {
			return
		}
		for i := range sectionNames {
			_, err = fmt.Fprintf(b, `	err = errors.Join(err, inst.section%02dInst.CheckErrors())
`, i)
			if err != nil {
				return
			}
		}
		_, err = b.WriteString(`
	return
}
`)
		if err != nil {
			return
		}
	}
	err = inst.composeSharedMethods(clsNames.InEntityClassName)
	if err != nil {
		return
	}

	{ // section getter
		for i, secName := range sectionNames {
			clsNames, err = gocodegen.NewClassNames(clsNamer, tableName, secName, i, len(sectionNames))
			if err != nil {
				err = eh.Errorf("unable to generate class names: %w", err)
				return
			}
			_, err = fmt.Fprintf(b, `func (inst *%s) GetSection%s() *%s {
	return inst.section%02dInst
}
`, clsNames.InEntityClassName, secName.Convert(naming.UpperCamelCase).String(), clsNames.InSectionClassName, i)
		}
	}
	{ // BeginEntity
		_, err = fmt.Fprintf(b, `func (inst *%s) %s() *%s {
`, clsNames.InEntityClassName, inst.ctrlName("BeginEntity"), clsNames.InEntityClassName)
		err = inst.composeStateTransitionCode([]runtime.EntityStateE{runtime.EntityStateInitial}, runtime.EntityStateInEntity, false, "inst")
		if err != nil {
			return
		}
		_, err = fmt.Fprintf(b, `
	inst.beginSections()
	return inst
}
`)
		if err != nil {
			return
		}
	}
	{ // validateEntity
		_, err = fmt.Fprintf(b, `func (inst *%s) validateEntity() {
`, clsNames.InEntityClassName)
		if err != nil {
			return
		}
		for i, sectionName := range sectionNames {
			_, err = fmt.Fprintf(b, `	{
		state := inst.section%02dInst.state
		switch state {
			case runtime.EntityStateInAttribute:
				inst.AppendError(eb.Build().Str("section",%q).Stringer("state", state).Errorf("wrong state: Check that .BeginAttribute() is followed by .EndAttribute()"))
				break
		}
	}
`, i, sectionName)
			if err != nil {
				return
			}
		}
		{ // co-section groups require equal attribute counts per entity across
			// all member sections (the read side slices by shared offsets).
			coGroups := make(map[naming.Key][]int)
			coGroupOrder := make([]naming.Key, 0, len(ir.TaggedValueDesc))
			for i, sectionName := range sectionNames {
				for _, t := range ir.TaggedValueDesc {
					if t.SectionName == sectionName {
						if t.CoSectionGroup != "" {
							if _, ok := coGroups[t.CoSectionGroup]; !ok {
								coGroupOrder = append(coGroupOrder, t.CoSectionGroup)
							}
							coGroups[t.CoSectionGroup] = append(coGroups[t.CoSectionGroup], i)
						}
						break
					}
				}
			}
			for _, g := range coGroupOrder {
				idxs := coGroups[g]
				if len(idxs) < 2 {
					continue
				}
				_, err = fmt.Fprintf(b, `	{ // co-section group %q: attribute counts must be equal per entity
		n := inst.section%02dInst.attributeCount
`, string(g), idxs[0])
				if err != nil {
					return
				}
				for _, j := range idxs[1:] {
					_, err = fmt.Fprintf(b, `		if inst.section%02dInst.attributeCount != n {
			inst.AppendError(eb.Build().Str("coSectionGroup",%q).Str("section",%q).Int("expectedAttributeCount",n).Int("actualAttributeCount",inst.section%02dInst.attributeCount).Errorf("co-section group attribute count mismatch"))
		}
`, j, string(g), string(sectionNames[j]), j)
					if err != nil {
						return
					}
				}
				_, err = fmt.Fprint(b, "	}\n")
				if err != nil {
					return
				}
			}
		}
		err = inst.composeFieldRelatedCodeAll(structFieldOperationPlainValidate, plainIRH.IterateColumnProps(), "\n")
		if err != nil {
			return
		}
		_, err = fmt.Fprint(b, `
	return
}
`)
		if err != nil {
			return
		}
	}
	{ // CommitEntity
		_, err = fmt.Fprintf(b, `func (inst *%s) %s() (err error) {
	inst.validateEntity()
	err = inst.CheckErrors()
	if err != nil {
		err = eh.Errorf("unable to commit entity, found errors: %%w", err)
		return
	}
`, clsNames.InEntityClassName, inst.ctrlName("CommitEntity"))
		err = inst.composeStateTransitionCode([]runtime.EntityStateE{runtime.EntityStateInEntity}, runtime.EntityStateInitial, true, "inst")
		if err != nil {
			return
		}
		_, err = fmt.Fprintf(b, `
	inst.appendPlainValues()
	err = inst.CheckErrors()
	inst.resetPlainValues()
	inst.resetSections()
	if err != nil {
		inst.clearErrors()
		err = eh.Errorf("unable to commit entity, found errors appending plain values: %%w", err)
		return
	}
	return
}
`)
		if err != nil {
			return
		}
	}
	{ // RollbackEntity
		_, err = fmt.Fprintf(b, `func (inst *%s) %s() (err error) {
`, clsNames.InEntityClassName, inst.ctrlName("RollbackEntity"))
		err = inst.composeStateTransitionCode([]runtime.EntityStateE{runtime.EntityStateInEntity}, runtime.EntityStateInitial, true, "inst")
		if err != nil {
			return
		}
		_, err = fmt.Fprintf(b, `
	inst.appendPlainValues() // arrow fields must all have one row
	inst.clearErrors()       // rollback is the recovery mechanism: discard the entity's errors
	inst.resetPlainValues()
	inst.resetSections()
	rec := inst.builder.NewRecord()
	if rec.NumRows() > 1 {
		inst.records = append(inst.records, rec.NewSlice(0,rec.NumRows()-1))
	} else {
		// FIXME find better way to truncate builder
		inst.builder.NewRecord().Release()
	}
	rec.Release()
	return
}
`)
		if err != nil {
			return
		}
	}
	{ // TransferRecords
		_, err = fmt.Fprintf(b, `
// TransferRecords The returned Records must be Release()'d after use.
func (inst *%s) %s(recordsIn []%s) (recordsOut []%s, err error) {
`, clsNames.InEntityClassName, inst.ctrlName("TransferRecords"), inst.builderPkg.RecordType, inst.builderPkg.RecordType)
		err = inst.composeStateVerificationCode([]runtime.EntityStateE{runtime.EntityStateInitial}, true, "inst")
		if err != nil {
			return
		}
		_, err = fmt.Fprintf(b, `
	recordsOut = append(recordsIn, inst.records...)
	clear(inst.records)
	inst.records = inst.records[:0]
	rec := inst.builder.NewRecord()
	if rec.NumRows() > 0 {
		recordsOut = append(recordsOut, rec)
	} else {
		rec.Release() // an empty snapshot is nobody's to keep
	}
	return
}
`)
		if err != nil {
			return
		}
	}
	{ // GetSchema
		_, err = fmt.Fprintf(b, `
func (inst *%s) GetSchema() (schema *arrow.Schema) {
	return inst.builder.Schema()
}
`, clsNames.InEntityClassName)
		if err != nil {
			return
		}
	}

	err = inst.composeControlDrivers(clsNames, plainSetterIRH)
	if err != nil {
		return
	}
	err = inst.composeErrorHandlingCode(clsNames.InEntityClassName)
	if err != nil {
		return
	}
	return
}
func (inst *GoClassBuilder) ComposeGoImports(ir *common.IntermediateTableRepresentation, tableRowConfig common.TableRowConfigE) (err error) {
	b := inst.builder
	if b == nil {
		err = common.ErrNoBuilder
		return
	}
	imports := containers.NewHashSet[string](32)

	for _, cp := range ir.IterateColumnProps() {
		for i, ct := range cp.CanonicalType {
			var imp []string
			_, _, imp, err = codegen.GenerateGoCode(ct, cp.EncodingHints[i])
			if err != nil {
				err = eb.Build().Stringer("canonicalType", ct).Errorf("unable to generate go code for canonical type: %w", err)
				return
			}
			for _, im := range imp {
				if imports.Has(im) {
					continue
				}
				imports.Add(im)
				_, err = fmt.Fprintf(b, "\t%q\n", im)
				if err != nil {
					return
				}
			}
		}
	}
	// The generated per-section CheckErrors (slices.Concat, errors.Join) and
	// every generated eb.Build() site — the wrong-state guard, the co-group
	// count check, the single-membership violation — are emitted once per
	// tagged section. A plains-only table emits none of those calls, so the
	// three imports they need must follow the same condition or they come
	// out unused (the eb import is emitted by the driver, in the same
	// position it always held, under the same condition).
	hasTagged := len(ir.TaggedValueDesc) > 0
	for _, im := range []string{"slices", "github.com/stergiotis/boxer/public/observability/eh"} {
		if im == "slices" && !hasTagged {
			continue
		}
		_, err = fmt.Fprintf(b, "\t%q\n", im)
		if err != nil {
			return
		}
	}
	if hasTagged {
		_, err = fmt.Fprintf(b, "\t%q\n", "errors")
		if err != nil {
			return
		}
	}
	return
}
func (inst *GoClassBuilder) PrepareCodeComposition() {
}

var _ gocodegen.CodeComposerI = (*GoClassBuilder)(nil)
var _ TechnologySpecificBuilderI = (*GoClassBuilder)(nil)
