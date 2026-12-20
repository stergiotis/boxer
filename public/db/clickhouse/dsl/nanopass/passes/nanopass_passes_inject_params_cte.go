package passes

import (
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/marshalling"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
)

// InjectParamsAsCTE returns a Pass that turns selected [ExtractLiterals]
// parameters into WITH clause (CTE) definitions using the shared CST-based
// injection core of [InjectNamedParamsAsCTE].
//
// Parameters whose name parses against prefix and whose [ExtractedParamInfo]
// is admitted by predicate (nil admits all) become WITH definitions and have
// their expression-position `{name: Type}` slots replaced with the CTE alias.
// Unreferenced parameters, non-expression slots (table/identifier/LIMIT), and
// rejected parameters are left untouched with their SET lines preserved.
//
// When a parameter carries an explicit cast in its metadata and
// mapCanonicalToClickHouse is non-nil, the CTE definition emits canonical
// `CAST(<value>, '<Type>') AS <alias>`.
//
// For parameters named by the caller without ExtractLiterals metadata, use
// [InjectNamedParamsAsCTE].
func InjectParamsAsCTE(
	prefix string,
	predicate func(info ExtractedParamInfo) bool,
	mapCanonicalToClickHouse func(ct canonicaltypes.PrimitiveAstNodeI) (string, error),
) nanopass.Pass {
	if prefix == "" {
		prefix = ParamPrefixExtracted
	}

	ctParser := canonicaltypes.NewParser()
	return nanopass.Pass{
		Name: "InjectParamsAsCTE",
		Apply: func(e *grammarenv.Environment, body string) (string, error) {
			out, err := applyInjectParamsCTE(e, body, false, mintAliasOnAnyUse, func(slotName string, _ string, raw string, _ string) (cteValue string, ok bool, err error) {
				info, parseErr := NewExtractedParamInfo(slotName, raw, prefix)
				if parseErr != nil {
					return "", false, nil
				}
				if predicate != nil && !predicate(info) {
					return "", false, nil
				}
				cteValue = info.LiteralSQL
				if info.Metadata.CastTypeCanonical != "" && mapCanonicalToClickHouse != nil {
					ct, ctErr := ctParser.ParsePrimitiveTypeAst(info.Metadata.CastTypeCanonical)
					if ctErr != nil {
						return "", false, eb.Build().Str("info", info.String()).Errorf("error parsing canonical type (cast): %w", ctErr)
					}
					chType, mapErr := mapCanonicalToClickHouse(ct)
					if mapErr == nil && chType != "" {
						cteValue = "CAST(" + info.LiteralSQL + ", " + marshalling.EscapeString(chType) + ")"
					}
				}
				return cteValue, true, nil
			})
			if err != nil {
				return "", eh.Errorf("InjectParamsAsCTE: %w", err)
			}
			return out, nil
		},
		Properties: nanopass.PassProperties{
			Idempotent: true,
			Reads:      nanopass.RegionBody | nanopass.RegionParams,
			Writes:     nanopass.RegionBody | nanopass.RegionParams,
		},
	}
}
