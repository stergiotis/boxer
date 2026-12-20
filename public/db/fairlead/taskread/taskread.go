// Package taskread is the fairlead pass that lets a statement a task
// supplied leave the process only as a read (ADR-0403).
//
// It judges statements whose [fairlead.Statement.Task] is set and lets every
// other statement through untouched. The mark is the sender's declaration
// ([fairlead.WithTask]), so a sender that runs a task's text without
// declaring it is not stopped here; the per-app checks and the server's own
// user are the barriers that do not depend on it.
//
// A read that reaches past the server — a table function such as url(), s3(),
// remote() or file() — is refused too, also where an EXPLAIN or a DESCRIBE
// wraps it: the server opens the source to answer either.
package taskread

import (
	"context"

	"github.com/antlr4-go/antlr/v4"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
	"github.com/stergiotis/boxer/public/db/fairlead"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// Pass refuses a statement a task supplied unless the statement-kind
// classifier proves it a read, and where the statement parses, the query
// security classifier proves it a plain read (no state-changing or egress
// functions). A statement the classifier cannot place — unparsed, an
// unrecognised keyword, a script — is refused with it, which is the
// default-deny of [analysis.ClassifyStatementKind].
//
// It never rewrites a statement and holds no state.
type Pass struct{}

var _ fairlead.PassI = Pass{}

func (inst Pass) Lead(_ context.Context, st fairlead.Statement) (sql string, err error) {
	if st.Task == "" {
		sql = st.SQL
		return
	}
	if pr, perr := nanopass.Parse(st.SQL); perr == nil {
		class, witnesses, cerr := analysis.ClassifyQuerySecurity(pr)
		if cerr != nil || class != analysis.QuerySecurityRead {
			b := eb.Build().Str("task", st.Task).Stringer("class", class)
			if len(witnesses) > 0 && witnesses[0].Name != "" {
				b = b.Str("witness", witnesses[0].Name)
			}
			if class == analysis.QuerySecurityMutating {
				err = b.Errorf("a task supplied this statement and it changes server state; a statement a task wrote leaves the process only as a read")
			} else {
				err = b.Errorf("a task supplied this statement and it reaches outside a plain read; a statement a task wrote leaves the process only as a read")
			}
			return
		}
		sql = st.SQL
		return
	}
	kind := analysis.ClassifyStatementKind(st.SQL)
	switch kind {
	case analysis.KindReadOnly:
		if !plainIntrospection(st.SQL) {
			err = eb.Build().Str("task", st.Task).Stringer("kind", kind).
				Errorf("a task supplied this statement and it cannot be shown to stay inside a plain read; a statement a task wrote leaves the process only as a read")
			return
		}
		sql = st.SQL
	case analysis.KindMutating:
		err = eb.Build().Str("task", st.Task).Stringer("kind", kind).
			Errorf("a task supplied this statement and it changes server state; a statement a task wrote leaves the process only as a read")
	default:
		err = eb.Build().Str("task", st.Task).Stringer("kind", kind).
			Errorf("a task supplied this statement and it cannot be shown to be a read; a statement a task wrote leaves the process only as a read")
	}
	return
}

// plainIntrospection reports whether a read outside the SELECT grammar is
// shown to reach nothing past the server: an EXPLAIN or a DESCRIBE of a
// plain read, a question about a named object, or a SHOW that calls nothing
// — its WHERE takes any expression, so a parenthesis is refused unread.
func plainIntrospection(sql string) (plain bool) {
	if c := analysis.Classify(sql, ""); c.Introspects {
		return c.Security == analysis.QuerySecurityRead
	}
	lexer := grammar1.NewClickHouseLexer(antlr.NewInputStream(sql))
	lexer.RemoveErrorListeners()
	for tok := lexer.NextToken(); tok != nil && tok.GetTokenType() != antlr.TokenEOF; tok = lexer.NextToken() {
		if tok.GetChannel() != antlr.TokenDefaultChannel {
			continue
		}
		switch {
		case !plain && tok.GetTokenType() != grammar1.ClickHouseLexerSHOW:
			return false
		case tok.GetTokenType() == grammar1.ClickHouseLexerLPAREN:
			return false
		}
		plain = true
	}
	return
}

// Install installs [Pass] at the fairlead and returns the function that
// removes it again.
func Install() (remove func()) {
	remove = fairlead.Install(Pass{})
	return
}
