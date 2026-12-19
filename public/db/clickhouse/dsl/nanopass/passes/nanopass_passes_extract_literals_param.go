package passes

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/fxamacker/cbor/v2"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
)

// cborEncMode is a pinned canonical CBOR encoding mode for deterministic output.
var cborEncMode cbor.EncMode

func init() {
	var initErr error
	cborEncMode, initErr = cbor.CanonicalEncOptions().EncMode()
	if initErr != nil {
		panic(fmt.Sprintf("passes: failed to create CBOR encoder: %v", initErr))
	}
}

// ParamMetadata holds the structured metadata encoded into parameter names.
// It is serialized as CBOR and hex-encoded into the parameter name suffix.
type ParamMetadata struct {
	// ArgIndex is the argument position within the function/operator context.
	ArgIndex uint32 `cbor:"a"`

	// ContentHash is the xxhash3 of the literal text (0 if sequential naming).
	ContentHash uint64 `cbor:"h,omitempty"`

	// HashCollisionCounter is the collision suffix (0 if no collision, 2+ if collision).
	HashCollisionCounter uint32 `cbor:"c,omitempty"`

	// CastTypeCanonical is the canonical type string from an explicit cast (e.g. "u64", "u64h", "u8-s").
	// Empty if no cast was present.
	CastTypeCanonical string `cbor:"t,omitempty"`

	// SequentialIndex is the sequential counter (only used when IsSequential is true).
	SequentialIndex uint32 `cbor:"s,omitempty"`

	// IsSequential indicates that sequential naming was used instead of content hashing.
	IsSequential bool `cbor:"q,omitempty"`
}

// EncodeParamMetadata serializes ParamMetadata to a hex string suitable for use in parameter names.
func EncodeParamMetadata(meta *ParamMetadata) (encoded string, err error) {
	data, marshalErr := cborEncMode.Marshal(meta)
	if marshalErr != nil {
		err = eh.Errorf("EncodeParamMetadata: %w", marshalErr)
		return
	}
	encoded = hex.EncodeToString(data)
	return
}

// DecodeParamMetadata deserializes a hex string back into ParamMetadata.
func DecodeParamMetadata(encoded string) (meta ParamMetadata, err error) {
	data, decodeErr := hex.DecodeString(encoded)
	if decodeErr != nil {
		err = eh.Errorf("DecodeParamMetadata: invalid hex: %w", decodeErr)
		return
	}
	unmarshalErr := cbor.Unmarshal(data, &meta)
	if unmarshalErr != nil {
		err = eh.Errorf("DecodeParamMetadata: invalid cbor: %w", unmarshalErr)
		return
	}
	return
}

// BuildParamName constructs a parameter slot name from the context and metadata.
//
// Format: <prefix>_<context>_<hex(cbor(metadata))>
func BuildParamName(prefix string, contextName string, meta *ParamMetadata) (name string, err error) {
	encoded, encodeErr := EncodeParamMetadata(meta)
	if encodeErr != nil {
		err = eh.Errorf("BuildParamName: %w", encodeErr)
		return
	}
	name = fmt.Sprintf("%s_%s_%s", prefix, sanitizeName(contextName), encoded)
	return
}

// ParseParamName extracts the context name and metadata from an extracted
// parameter name. Accepts both the slot name (`<prefix>_<ctx>_<hex>`) and
// ClickHouse's SET variable name (`param_<prefix>_<ctx>_<hex>`).
func ParseParamName(name string, prefix string) (contextName string, meta ParamMetadata, err error) {
	if prefix == "" {
		prefix = ParamPrefixExtracted
	}
	candidate := name
	if !strings.HasPrefix(candidate, prefix+"_") &&
		!strings.HasPrefix(prefix, grammarenv.ParamPrefix) &&
		strings.HasPrefix(candidate, grammarenv.ParamPrefix) {
		candidate = strings.TrimPrefix(candidate, grammarenv.ParamPrefix)
	}
	if !strings.HasPrefix(candidate, prefix+"_") {
		err = eb.Build().Str("name", name).Str("prefix", prefix).Errorf("param name does not start with expected prefix")
		return
	}

	remainder := candidate[len(prefix)+1:]

	// The last underscore-separated part is the hex-encoded metadata.
	// Everything before it (joined by _) is the context name.
	lastUnderscore := strings.LastIndex(remainder, "_")
	if lastUnderscore < 0 {
		err = eb.Build().Str("name", name).Errorf("param name has no metadata suffix")
		return
	}

	contextName = remainder[:lastUnderscore]
	hexPart := remainder[lastUnderscore+1:]

	meta, err = DecodeParamMetadata(hexPart)
	if err != nil {
		err = eh.Errorf("ParseParamName: %w", err)
	}
	return
}

// ExtractedParamInfo holds parsed metadata and value for an extracted parameter.
type ExtractedParamInfo struct {
	// FullName is the parameter slot name (without ClickHouse's `param_` SET prefix).
	FullName string

	// FunctionName is the context function/operator name (e.g. "eq", "like", "substring").
	FunctionName string

	// Metadata is the decoded ParamMetadata from the name suffix.
	Metadata ParamMetadata

	// LiteralSQL is the raw SQL value text (e.g. "'hello'", "42", "['a', 'b', 'c']").
	LiteralSQL string

	// Type is the canonical primitive type inferred from the literal value, or nil for composites.
	Type canonicaltypes.PrimitiveAstNodeI

	// CastType is the canonical type from an explicit cast encoded in the metadata.
	// Non-nil only when the original literal had a cast (e.g. 1::UInt64).
	CastType canonicaltypes.PrimitiveAstNodeI
}

// NewExtractedParamInfo constructs an ExtractedParamInfo from an environment
// parameter's name and raw SQL value. Returns an error when name does not
// match prefix's extracted-parameter naming convention.
func NewExtractedParamInfo(name string, raw string, prefix string) (info ExtractedParamInfo, err error) {
	if prefix == "" {
		prefix = ParamPrefixExtracted
	}
	contextName, meta, parseErr := ParseParamName(name, prefix)
	if parseErr != nil {
		err = eh.Errorf("NewExtractedParamInfo: %w", parseErr)
		return
	}
	slotName := name
	if !strings.HasPrefix(prefix, grammarenv.ParamPrefix) && strings.HasPrefix(slotName, grammarenv.ParamPrefix) {
		slotName = strings.TrimPrefix(slotName, grammarenv.ParamPrefix)
	}
	info = ExtractedParamInfo{
		FullName:     slotName,
		FunctionName: contextName,
		Metadata:     meta,
		LiteralSQL:   raw,
		Type:         inferScalarType(raw),
	}
	if meta.CastTypeCanonical != "" {
		p := canonicaltypes.NewParser()
		if ct, ctErr := p.ParsePrimitiveTypeAst(meta.CastTypeCanonical); ctErr == nil {
			info.CastType = ct
		}
	}
	return
}

// Value deserializes LiteralSQL into a marshalling.TypedLiteral.
func (inst *ExtractedParamInfo) Value() (val marshalling.TypedLiteral, err error) {
	hydrated, hydrateErr := hydrateParamRaw(inst.LiteralSQL)
	if hydrateErr != nil {
		err = eh.Errorf("ExtractedParamInfo.Value: %w", hydrateErr)
		return
	}
	tl, ok := hydrated.(marshalling.TypedLiteral)
	if !ok {
		err = eb.Build().Type("hydrated", hydrated).Errorf("ExtractedParamInfo.Value: unexpected hydrated type")
		return
	}
	val = tl
	return
}

// ScalarValue deserializes LiteralSQL as a scalar TypedLiteral.
// Returns an error if the value is an array or tuple.
func (inst *ExtractedParamInfo) ScalarValue() (val marshalling.TypedLiteral, err error) {
	sql := strings.TrimSpace(inst.LiteralSQL)
	if len(sql) > 0 && (sql[0] == '[' || sql[0] == '(') {
		err = eb.Build().Str("value", sql).Errorf("value is a composite, not a scalar")
		return
	}
	val, err = marshalling.UnmarshalScalarLiteral(sql)
	if err != nil {
		err = eh.Errorf("ScalarValue: %w", err)
	}
	return
}

// HasCast reports whether the original literal carried an explicit cast.
func (inst *ExtractedParamInfo) HasCast() bool {
	return inst.CastType != nil
}

// String returns a human-readable summary.
func (inst *ExtractedParamInfo) String() string {
	typeStr := "<composite>"
	if inst.Type != nil {
		typeStr = inst.Type.String()
	}
	castStr := ""
	if inst.CastType != nil {
		castStr = fmt.Sprintf(" cast=%s", inst.CastType.String())
	}
	return fmt.Sprintf("%s = %s (func=%s arg=%d type=%s%s)",
		inst.FullName, inst.LiteralSQL, inst.FunctionName, inst.Metadata.ArgIndex, typeStr, castStr)
}

func inferScalarType(sql string) canonicaltypes.PrimitiveAstNodeI {
	sql = strings.TrimSpace(sql)
	if len(sql) == 0 || sql[0] == '[' || sql[0] == '(' {
		return nil
	}
	lit, err := marshalling.UnmarshalScalarLiteral(sql)
	if err != nil || lit.IsNull() {
		return nil
	}
	return lit.ScalarType
}
