package lwsql

import (
	"slices"
	"strings"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
)

// The runtime audit-query generator (ADR-0181 §SD5) — the data half of the
// transform contract's validation. LwShapeCheck proves an output column set
// is table-shaped from names alone; these queries check the invariants only
// the data can violate: co-length equality across a section's lanes,
// cardinality positivity (card ≥ 1, len ≥ 1 — an empty list is absent, not a
// value), and descriptor sums consistent with flattened lane lengths.
//
// Emitted SQL is ClickHouse-shaped (arrayAll lambdas) and uses built-ins
// only; each query returns one row with a `violations` count, zero on a
// conforming table. Plain (backbone) lanes carry no descriptors and are not
// audited. Output is deterministic: lanes and queries are emitted in sorted
// order, never map order.

// AuditQuery is one invariant check over a leeway table.
type AuditQuery struct {
	Name string // "<section>: <check>"
	SQL  string
}

// auditLanes is one section's lane classification for audit purposes.
type auditLanes struct {
	display string
	coGroup naming.Key
	// iLanes are lanes on the instance axis: their per-row lengths must agree.
	iLanes []string
	// raggedSums are "arraySum(descriptor) = length(flattened)" pairs.
	raggedSums [][2]string // [descriptor, flattened]
	// positive are descriptor lanes whose every element must be >= 1.
	positive []string
}

// AuditQueries derives the audit set from a table's physical column names.
// tableName is emitted verbatim into FROM (qualify and quote at the call
// site when needed); column names are quoted with identifier escaping.
func AuditQueries(tableName string, columnNames []string) (queries []AuditQuery, err error) {
	if len(columnNames) == 0 {
		err = eb.Build().Errorf("empty column set")
		return
	}
	sections, err := BucketTaggedSections(columnNames)
	if err != nil {
		return
	}

	coGroups := make(map[naming.Key][]*auditLanes, 4)
	coGroupOrder := make([]naming.Key, 0, 4)
	queries = make([]AuditQuery, 0, len(sections)*3)
	for _, sec := range sections {
		lanes := auditLanes{display: sec.Display, coGroup: sec.CoGroup}

		lanes.iLanes = append(lanes.iLanes, sec.ScalarVals...)
		if sec.LenLane != "" {
			lanes.iLanes = append(lanes.iLanes, sec.LenLane)
			lanes.positive = append(lanes.positive, sec.LenLane)
			for _, v := range sec.ArrayVals {
				lanes.raggedSums = append(lanes.raggedSums, [2]string{sec.LenLane, v})
			}
		}
		if sec.CardLane != "" {
			lanes.iLanes = append(lanes.iLanes, sec.CardLane)
			lanes.positive = append(lanes.positive, sec.CardLane)
			for _, v := range sec.SetVals {
				lanes.raggedSums = append(lanes.raggedSums, [2]string{sec.CardLane, v})
			}
		}
		for _, role := range sortedRoles(sec.MembLanes) {
			lane := sec.MembLanes[role]
			base := role
			if partner, isParam := MembershipParamPartner(role); isParam {
				base = partner
			}
			if cardLane, repeating := sec.MembCards[base]; repeating {
				lanes.raggedSums = append(lanes.raggedSums, [2]string{cardLane, lane})
			} else {
				// no cardinality lane: membership cardinality ≡ 1, the lane
				// sits on the instance axis
				lanes.iLanes = append(lanes.iLanes, lane)
			}
		}
		for _, base := range sortedRoles(sec.MembCards) {
			cardLane := sec.MembCards[base]
			lanes.iLanes = append(lanes.iLanes, cardLane)
			lanes.positive = append(lanes.positive, cardLane)
		}

		if len(lanes.iLanes) >= 2 {
			terms := make([]string, 0, len(lanes.iLanes)-1)
			first := quoteAudit(lanes.iLanes[0])
			for _, l := range lanes.iLanes[1:] {
				terms = append(terms, "length("+first+") = length("+quoteAudit(l)+")")
			}
			queries = append(queries, violationQuery(sec.Display+": co-length", tableName, terms))
		}
		if len(lanes.raggedSums) > 0 {
			terms := make([]string, 0, len(lanes.raggedSums))
			for _, p := range lanes.raggedSums {
				terms = append(terms, "arraySum("+quoteAudit(p[0])+") = length("+quoteAudit(p[1])+")")
			}
			queries = append(queries, violationQuery(sec.Display+": ragged-sum", tableName, terms))
		}
		if len(lanes.positive) > 0 {
			terms := make([]string, 0, len(lanes.positive))
			for _, l := range lanes.positive {
				terms = append(terms, "arrayAll(c -> c >= 1, "+quoteAudit(l)+")")
			}
			queries = append(queries, violationQuery(sec.Display+": positivity", tableName, terms))
		}
		if lanes.coGroup != "" && len(lanes.iLanes) > 0 {
			if _, seen := coGroups[lanes.coGroup]; !seen {
				coGroupOrder = append(coGroupOrder, lanes.coGroup)
			}
			coGroups[lanes.coGroup] = append(coGroups[lanes.coGroup], &lanes)
		}
	}

	for _, key := range coGroupOrder {
		members := coGroups[key]
		if len(members) < 2 {
			continue // the static shape check flags dangling halves
		}
		terms := make([]string, 0, len(members)-1)
		first := quoteAudit(members[0].iLanes[0])
		for _, m := range members[1:] {
			terms = append(terms, "length("+first+") = length("+quoteAudit(m.iLanes[0])+")")
		}
		queries = append(queries, violationQuery("co-group "+key.String()+": co-length", tableName, terms))
	}
	return
}

// sortedRoles returns the map's keys in lexical order, so emitted SQL is
// reproducible run to run.
func sortedRoles(m map[common.ColumnRoleE]string) []common.ColumnRoleE {
	roles := make([]common.ColumnRoleE, 0, len(m))
	for r := range m {
		roles = append(roles, r)
	}
	slices.Sort(roles)
	return roles
}

// quoteAudit renders a physical column name as a quoted, escape-safe SQL
// identifier. Parsing validates component count, prefix, and canonical type
// — not the name components' bytes — so foreign names must not be trusted
// to splice verbatim.
func quoteAudit(name string) string {
	return nanopass.QuoteIdentifier(name)
}

func violationQuery(name string, tableName string, terms []string) AuditQuery {
	return AuditQuery{
		Name: name,
		SQL:  "SELECT count() AS violations FROM " + tableName + " WHERE NOT (" + strings.Join(terms, " AND ") + ")",
	}
}
