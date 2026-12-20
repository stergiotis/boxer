package passes

import (
	"github.com/antlr4-go/antlr/v4"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
)

// StripComments removes all single-line and multi-line comments from the body.
var StripComments = nanopass.LiftBodyPass(
	"StripComments",
	func(sql string) (string, error) {
		return rewriteTokens(sql, "StripComments", func(tok antlr.Token) (string, bool) {
			switch tok.GetTokenType() {
			case grammar1.ClickHouseLexerMULTI_LINE_COMMENT,
				grammar1.ClickHouseLexerSINGLE_LINE_COMMENT:
				return " ", true
			}
			return "", false
		})
	},
	nanopass.PassProperties{
		Idempotent: true,
		Reads:      nanopass.RegionBody,
		Writes:     nanopass.RegionBody,
	},
)
