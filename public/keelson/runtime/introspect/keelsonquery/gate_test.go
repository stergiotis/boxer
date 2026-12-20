package keelsonquery

import (
	"context"
	"io"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect/providers"
)

func testRegistry(t *testing.T) *introspect.Registry {
	t.Helper()
	r := introspect.NewRegistry()
	require.NoError(t, providers.RegisterStatic(r))
	return r
}

// The gate admits a statement over the granted table in either spelling,
// through a CTE and a subquery, and refuses everything that reaches past
// the grant — by table, by qualifier, by table function and by kind.
func TestGate(t *testing.T) {
	reg := testRegistry(t)
	admitted := []string{
		"SELECT name FROM keelson('env')",
		"SELECT name FROM env",
		"WITH e AS (SELECT name FROM keelson('env')) SELECT count() FROM e",
		"SELECT * FROM (SELECT name FROM env) WHERE name != ''",
		"SELECT a.name FROM env a JOIN env b ON a.name = b.name",
		"SELECT name FROM env WHERE 'x' IN name",
		"WITH e AS (SELECT name FROM env) SELECT name FROM env WHERE name IN e AND name IN (SELECT name FROM e)",
		"SELECT name FROM keelson('env') WHERE name = {n:String} LIMIT {lim:UInt64}",
	}
	for _, sql := range admitted {
		bare, reason := Gate(reg, sql, "env")
		assert.Empty(t, reason, sql)
		assert.NotContains(t, bare, "keelson(", sql)
	}
	refused := map[string]string{
		"SELECT name FROM keelson('build')":                         "grants only env",
		"SELECT name FROM build":                                    "grants only env",
		"SELECT e.name FROM env e JOIN keelson('build') b ON 1 = 1": "grants only env",
		"SELECT name FROM system.tables":                            "grants only env",
		"SELECT * FROM url('http://127.0.0.1:1/x', 'JSONEachRow')":  "not a plain read",
		"SELECT * FROM file('/etc/passwd', 'LineAsString')":         "not a plain read",
		"SELECT file('/etc/passwd') FROM keelson('env') LIMIT 1":    "not a plain read",
		"SET max_threads = 1; SELECT name FROM keelson('env')":      "not provably read-only",
		"SELECT generateSerialID('x') FROM keelson('env') LIMIT 1":  "not provably read-only",
		"INSERT INTO env SELECT * FROM env":                         "not provably read-only",
		"SELECT name FROM keelson('no_such_table')":                 "unknown keelson table",
		"SELECT name FROM env WHERE 'x' NOT IN `/etc/hostname`":     "right of IN",
		"SELECT name FROM env WHERE 'x' IN (build)":                 "right of IN",
		"SELECT name FROM env WHERE 'x' IN system.settings":         "right of IN",
		"SELECT FROM WHERE":                                         "",
	}
	for sql, want := range refused {
		bare, reason := Gate(reg, sql, "env")
		require.NotEmpty(t, reason, sql)
		assert.Empty(t, bare, sql)
		if want != "" {
			assert.Contains(t, reason, want, sql)
		}
	}
}

func TestSubjectsAndCaps(t *testing.T) {
	assert.Equal(t, "runtime.keelson.query.app_state", Subject("app_state"))
	caps := ClientCaps("watchbill_event", "watchbill_worker")
	require.Len(t, caps, 2)
	assert.Equal(t, "runtime.keelson.query.watchbill_event", caps[0].Pattern)
	assert.True(t, caps[0].Sticky)
	assert.Contains(t, caps[1].Reason, "watchbill_worker")
	svc := ServiceCaps("introspect")
	require.Len(t, svc, 3)
	assert.Equal(t, "runtime.ch.local.exec.introspect", svc[2].Pattern)
}

// sealedTable is a sealed provider as the registry sees one: what an
// ad-hoc dataset registers under its handle.
type sealedTable struct{ name string }

func (inst sealedTable) Name() string                             { return inst.name }
func (inst sealedTable) Freshness() introspect.FreshnessClass     { return introspect.FreshnessLive }
func (inst sealedTable) Schema() *arrow.Schema                    { return arrow.NewSchema(nil, nil) }
func (inst sealedTable) Structure() string                        { return "v Int64" }
func (inst sealedTable) Revision() uint64                         { return 1 }
func (inst sealedTable) Open() (io.ReadSeekCloser, uint64, error) { return nil, 0, io.EOF }
func (inst sealedTable) Snapshot(context.Context, introspect.Projection) (arrow.RecordBatch, error) {
	return nil, io.EOF
}

// A sealed table is refused whatever the grant names: play is the one
// place a dataset is queried (ADR-0288 §SD6).
func TestGateRefusesASealedTable(t *testing.T) {
	r := testRegistry(t)
	require.NoError(t, r.Register(sealedTable{name: "adhoc_0123456789abcdef"}))
	_, reason := Gate(r, "SELECT * FROM adhoc_0123456789abcdef", "adhoc_0123456789abcdef")
	assert.Contains(t, reason, "query it in play")
	_, reason = Gate(r, "SELECT * FROM keelson('adhoc_0123456789abcdef')", "adhoc_0123456789abcdef")
	assert.NotEmpty(t, reason)
}
