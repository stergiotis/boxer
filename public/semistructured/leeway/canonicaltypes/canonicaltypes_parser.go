package canonicaltypes

import (
	"strconv"

	"github.com/antlr4-go/antlr/v4"
	"github.com/rs/zerolog/log"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/parsing/antlr4utils"
	grammar2 "github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/grammar"
)

type resetableLexerI interface {
	antlr.Lexer
	SetInputStream(input antlr.CharStream)
}

// NewParser returns a stateless, goroutine-safe canonical-type parser.
func NewParser() *Parser {
	return &Parser{}
}

func (inst *Parser) loadStringAndSetupAntlr(input string) (parser *grammar2.CanonicalTypeSignatureParser, errL *antlr4utils.StoringErrListener) {
	errL = antlr4utils.NewStoringErrListener(4, 32, 32, 64)
	lex := grammar2.NewCanonicalTypeSignatureLexer(antlr.NewInputStream(input))
	lex.RemoveErrorListeners()
	lex.AddErrorListener(errL)
	tokenStream := antlr.NewCommonTokenStream(lex, antlr.TokenDefaultChannel)
	parser = grammar2.NewCanonicalTypeSignatureParser(tokenStream)
	parser.RemoveErrorListeners()
	parser.AddErrorListener(errL)
	return
}

// parsePositiveUint32 parses NUMBER = [1-9][0-9]* starting at pos, returning
// the parsed width and the next byte position.
func parsePositiveUint32(s string, pos int) (w Width, next int, err error) {
	if pos >= len(s) || s[pos] < '1' || s[pos] > '9' {
		err = eb.Build().Str("input", s).Int("pos", pos).Errorf("syntax error: expected positive decimal width ([1-9][0-9]*)")
		return
	}
	end := pos + 1
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	v, perr := strconv.ParseUint(s[pos:end], 10, 32)
	if perr != nil {
		err = eb.Build().Str("text", s[pos:end]).Errorf("syntax error: unable to parse NUMBER literal: %w", perr)
		return
	}
	return Width(v), end, nil
}

// parseScalarModifier parses optional 'h' (HomogenousArray) or 'm' (Set).
func parseScalarModifier(s string, pos int) (sm ScalarModifierE, next int) {
	if pos < len(s) {
		switch s[pos] {
		case 'h':
			return ScalarModifierHomogenousArray, pos + 1
		case 'm':
			return ScalarModifierSet, pos + 1
		}
	}
	return ScalarModifierNone, pos
}

// parsePrimitiveAt parses one canonicalType production starting at pos and
// returns the parsed node and the byte position immediately after it.
func parsePrimitiveAt(s string, pos int) (node PrimitiveAstNodeI, next int, err error) {
	if pos >= len(s) {
		err = eb.Build().Str("input", s).Int("pos", pos).Errorf("syntax error: unexpected end of canonical type")
		return
	}
	c := s[pos]
	pos++
	switch c {
	case 's', 'y', 'b':
		p := StringAstNode{}
		switch c {
		case 's':
			p.BaseType = BaseTypeStringUtf8
		case 'y':
			p.BaseType = BaseTypeStringBytes
		case 'b':
			p.BaseType = BaseTypeStringBool
		}
		if pos < len(s) && s[pos] == 'x' {
			p.WidthModifier = WidthModifierFixed
			pos++
			p.Width, pos, err = parsePositiveUint32(s, pos)
			if err != nil {
				return
			}
		}
		p.ScalarModifier, pos = parseScalarModifier(s, pos)
		return p, pos, nil

	case 'u', 'i', 'f':
		p := MachineNumericTypeAstNode{}
		switch c {
		case 'u':
			p.BaseType = BaseTypeMachineNumericUnsigned
		case 'i':
			p.BaseType = BaseTypeMachineNumericSigned
		case 'f':
			p.BaseType = BaseTypeMachineNumericFloat
		}
		p.Width, pos, err = parsePositiveUint32(s, pos)
		if err != nil {
			return
		}
		if pos < len(s) {
			switch s[pos] {
			case 'n':
				p.ByteOrderModifier = ByteOrderModifierBigEndian
				pos++
			case 'l':
				p.ByteOrderModifier = ByteOrderModifierLittleEndian
				pos++
			}
		}
		p.ScalarModifier, pos = parseScalarModifier(s, pos)
		return p, pos, nil

	case 'z', 'd', 't':
		p := TemporalTypeAstNode{}
		switch c {
		case 'z':
			p.BaseType = BaseTypeTemporalUtcDatetime
		case 'd':
			p.BaseType = BaseTypeTemporalZonedDatetime
		case 't':
			p.BaseType = BaseTypeTemporalZonedTime
		}
		p.Width, pos, err = parsePositiveUint32(s, pos)
		if err != nil {
			return
		}
		p.ScalarModifier, pos = parseScalarModifier(s, pos)
		return p, pos, nil

	case 'v', 'w':
		p := NetworkTypeAstNode{}
		switch c {
		case 'v':
			p.BaseType = BaseTypeNetworkIPv4
		case 'w':
			p.BaseType = BaseTypeNetworkIPv6
		}
		if pos < len(s) && s[pos] == 'c' {
			p.CIDRModifier = CIDRModifierVariable
			pos++
		}
		p.ScalarModifier, pos = parseScalarModifier(s, pos)
		return p, pos, nil

	default:
		err = eb.Build().Str("input", s).Int("pos", pos-1).Errorf("syntax error: unexpected character %q in canonical type", c)
		return
	}
}

func (inst *Parser) MustParseTypeOrGroupAst(typeOrGroup string) (ast AstNodeI) {
	var err error
	ast, err = inst.ParsePrimitiveTypeOrGroupAst(typeOrGroup)
	if err != nil {
		err = eb.Build().Str("input", typeOrGroup).Errorf("unable to parse canonical type or group: %w", err)
		log.Panic().Err(err).Str("typeOrGroup", typeOrGroup).Msg("")
	}
	return
}
func (inst *Parser) MustParsePrimitiveTypeAst(typeS string) (ast PrimitiveAstNodeI) {
	var err error
	ast, err = inst.ParsePrimitiveTypeAst(typeS)
	if err != nil {
		err = eb.Build().Str("input", typeS).Errorf("unable to parse canonical type: %w", err)
		log.Panic().Err(err).Str("typeS", typeS).Msg("")
	}
	return
}
func (inst *Parser) ParsePrimitiveTypeAst(typeS string) (ast PrimitiveAstNodeI, err error) {
	node, next, perr := parsePrimitiveAt(typeS, 0)
	if perr != nil {
		err = eb.Build().Str("input", typeS).Errorf("error while parsing type or group to AST: %w", perr)
		return
	}
	if next != len(typeS) {
		err = eb.Build().Str("input", typeS).Int("pos", next).Errorf("syntax error: unexpected trailing input in canonical type")
		return
	}
	ast = node
	return
}
func (inst *Parser) ParsePrimitiveTypeOrGroupAst(typeOrGroup string) (ast AstNodeI, err error) {
	first, next, perr := parsePrimitiveAt(typeOrGroup, 0)
	if perr != nil {
		err = eb.Build().Str("input", typeOrGroup).Errorf("error while parsing type or group to AST: %w", perr)
		return
	}
	if next == len(typeOrGroup) {
		ast = first
		return
	}
	if typeOrGroup[next] != '-' {
		err = eb.Build().Str("input", typeOrGroup).Int("pos", next).Errorf("syntax error: unexpected trailing input in canonical type or group")
		return
	}
	members := []PrimitiveAstNodeI{first}
	for next < len(typeOrGroup) {
		if typeOrGroup[next] != '-' {
			err = eb.Build().Str("input", typeOrGroup).Int("pos", next).Errorf("syntax error: expected '-' group separator")
			return
		}
		next++
		var m PrimitiveAstNodeI
		m, next, perr = parsePrimitiveAt(typeOrGroup, next)
		if perr != nil {
			err = eb.Build().Str("input", typeOrGroup).Errorf("unable to parse group member: %w", perr)
			return
		}
		members = append(members, m)
	}
	ast = GroupAstNode{members: members}
	return
}
func (inst *Parser) ParseSignature(signature string) (parser antlr.Recognizer, tree grammar2.ICanonicalTypeSignatureContext, err error) {
	p, errL := inst.loadStringAndSetupAntlr(signature)
	tree = p.CanonicalTypeSignature()
	parser = p
	err = errL.GetSyntheticSyntaxError(64, false)
	if err != nil {
		err = eb.Build().Str("input", signature).Errorf("error while parsing signature: %w", err)
		return
	}
	return
}
func (inst *Parser) ParseTypeOrGroup(typeOrGroup string) (parser antlr.Recognizer, tree grammar2.ISingleCanonicalTypeOrGroupContext, err error) {
	p, errL := inst.loadStringAndSetupAntlr(typeOrGroup)
	parser = p
	tree = p.SingleCanonicalTypeOrGroup()
	err = errL.GetSyntheticSyntaxError(64, false)
	if err != nil {
		err = eb.Build().Str("input", typeOrGroup).Errorf("error while parsing type or group: %w", err)
		return
	}
	return
}
