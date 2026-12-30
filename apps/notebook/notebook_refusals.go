package notebook

import (
	"strings"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// Which queries may run (ADR-0380 §SD3). Each statement is judged by itself:
// one that is refused, and what reads it, stays out of a run and of every
// other query's statement, and its cell says why.

// queryReads is what the queries' statements say, which takes parsing them.
type queryReads struct {
	reads *mdnotebook.Reads
	// refused are the queries that cannot run, by name, each with why, and
	// class is the furthest any statement reaches.
	refused map[string]*mdnotebook.RecordError
	class   analysis.QuerySecurityClassE
}

func readQueries(nb *mdnotebook.Notebook, tables *mdnotebook.TableCache) (out *queryReads) {
	out = &queryReads{reads: mdnotebook.ReadsOf(nb, tables), class: analysis.QuerySecurityRead}
	out.refused = mdnotebook.Refusals(nb, func(statement *nanopass.ParseResult) error {
		class, witnesses, err := analysis.ClassifyQuerySecurity(statement)
		if err != nil {
			class = analysis.QuerySecurityMutating
			err = eh.Errorf("what it does on the server could not be told: %w", err)
		} else {
			err = refusalOfClass(class, witnesses)
		}
		// The classes are declared from the one that reaches furthest on.
		out.class = min(out.class, class)
		return err
	})
	return
}

// refusalOfClass is why a statement of the class is not run, nil for one that
// reads.
func refusalOfClass(class analysis.QuerySecurityClassE, witnesses []analysis.SecurityWitness) error {
	if class == analysis.QuerySecurityRead {
		return nil
	}
	var forced []string
	for _, w := range witnesses {
		forced = append(forced, strings.TrimSpace(w.Describe()+" "+w.Name))
	}
	what := "it may change something on the server"
	if class == analysis.QuerySecurityReadEgress {
		what = "it reads from outside the server"
	}
	return eh.Errorf("%s (%s), and a query run here only reads what the server holds", what, strings.Join(forced, ", ")) //boxer:lint disable=CS013 reason="the refusal reaches the person as text, beside the query; what it names is what to change"
}

// refusals is why each refused query is, as a run is told of it.
func (inst *queryReads) refusals() (why map[string]error) {
	why = make(map[string]error, len(inst.refused))
	for name, r := range inst.refused {
		why[name] = r.Err
	}
	return
}

// refusalOf is why the query cannot run, "" when it can.
func (inst *queryReads) refusalOf(name string) string {
	if inst != nil {
		if r := inst.refused[name]; r != nil {
			return r.Reason()
		}
	}
	return ""
}

// nameTakenRefusal is what is wrong with the second of two queries of a name.
const nameTakenRefusal = "another query before it has this name, so nothing can read this one; give it a name of its own"
