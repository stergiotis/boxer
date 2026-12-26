package mdnotebook_test

import (
	"context"
	"testing"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

func rec(name string, statement string) string {
	return "```sql\n" + statement + "\n```\n\n^" + name + "\n\n"
}

func readNotebook(t *testing.T, text string) *mdnotebook.Notebook {
	t.Helper()
	nb, err := mdnotebook.Read([]byte(text))
	require.NoError(t, err)
	return nb
}

// base is read by left and right, right also reads other, and apart reads
// nothing here: other is of base's group through right.
var grouped = rec("base", "SELECT 1 AS a FROM src") + rec("other", "SELECT 2 AS b FROM src") + rec("left", "SELECT a FROM base") +
	rec("right", "SELECT a, b FROM base CROSS JOIN other") + rec("apart", "SELECT 3 AS c FROM db.base")

func TestAGroupIsClosedUnderReading(t *testing.T) {
	r := mdnotebook.ReadsOf(readNotebook(t, grouped), nil)
	assert.Equal(t, []string{"base", "other", "left", "right", "apart"}, r.Names())
	assert.Equal(t, []string{"base", "other"}, r.Direct("right"))
	assert.Empty(t, r.Direct("apart"), "a table of a database is not the record of its name")
	whole := []string{"base", "other", "left", "right"}
	for _, n := range whole {
		assert.Equal(t, whole, r.Group(n), n)
	}
	assert.Equal(t, []string{"apart"}, r.Group("apart"))
	assert.Equal(t, [][]string{whole, {"apart"}}, r.Groups())
	assert.Empty(t, r.Group("gone"))
	// No group reads a record of another: a result is never beside one it
	// was not computed with.
	for _, g := range r.Groups() {
		for _, n := range g {
			for _, d := range r.Direct(n) {
				assert.Contains(t, g, d)
			}
		}
	}
}

func TestABasisSaysWhatMadeAResultOld(t *testing.T) {
	r := mdnotebook.ReadsOf(readNotebook(t, grouped), nil)
	outdated := func(name string, text string) string {
		edited, _ := r.Basis(name).Outdated(name, mdnotebook.StatementHashes(readNotebook(t, text)))
		return edited
	}
	assert.Empty(t, outdated("right", grouped))
	assert.Empty(t, outdated("right", "Prose before.\n\n"+grouped))
	base := rec("base", "SELECT 9 AS a FROM src") + grouped[len(rec("base", "SELECT 1 AS a FROM src")):]
	assert.Equal(t, "base", outdated("base", base))
	assert.Equal(t, "base", outdated("left", base))
	assert.Empty(t, outdated("other", base))
	assert.Empty(t, outdated("apart", base))
	assert.Equal(t, "base", outdated("left", rec("left", "SELECT a FROM base")), "the record it reads is gone")
	assert.Equal(t, "src", outdated("left", rec("src", "SELECT 5")+grouped), "a record now stands where a table did")
}

func TestATableCacheHoldsTheLastText(t *testing.T) {
	var cache mdnotebook.TableCache
	first := mdnotebook.ReadsOf(readNotebook(t, grouped), &cache)
	again := mdnotebook.ReadsOf(readNotebook(t, grouped), &cache)
	assert.Equal(t, first.Groups(), again.Groups())
	bad := mdnotebook.ReadsOf(readNotebook(t, rec("base", "SELECT 1")+rec("bad", "SELECT ( FROM base")), &cache)
	assert.Equal(t, [][]string{{"base"}, {"bad"}}, bad.Groups(), "a statement that does not parse reads nothing")
}

func TestComputeOnlyAsksForWhatWasNamed(t *testing.T) {
	nb := readNotebook(t, everyDraft)
	var asked []string
	records, err := mdnotebook.Compute(context.Background(), nb, everyServer(t, &asked), mdnotebook.ComputeOptions{Every: true, Only: []string{"fine"}})
	require.NoError(t, err, "the records beside it are broken, and not asked for")
	require.Len(t, records, 1)
	records["fine"].Release()
	require.Len(t, asked, 2, "sent as in a run of all, then without the records it does not read")
	assert.NotContains(t, asked[1], "WITH")

	asked = nil
	_, err = mdnotebook.Compute(context.Background(), nb, everyServer(t, &asked), mdnotebook.ComputeOptions{Every: true, Only: []string{"stats", "daily"}})
	failed := mdnotebook.Failures(err)
	require.Len(t, failed, 2)
	assert.Equal(t, "stats", failed[0].Record)
	assert.Equal(t, "stats", failed[1].Via)

	_, err = mdnotebook.Compute(context.Background(), nb, everyServer(t, &asked), mdnotebook.ComputeOptions{Only: []string{"fine"}})
	assert.Error(t, err)
}

// A record that fails on its own is told so after it was sent without the
// ones nobody asked for.
func TestComputeOnlyBlamesTheRecordItself(t *testing.T) {
	nb := readNotebook(t, everyDraft)
	var asked []string
	_, err := mdnotebook.Compute(context.Background(), nb, everyServer(t, &asked), mdnotebook.ComputeOptions{Every: true, Only: []string{"alone"}})
	failed := mdnotebook.Failures(err)
	require.Len(t, failed, 1)
	assert.Contains(t, failed[0].Err.Error(), "`alsonope`")
	assert.NotContains(t, failed[0].Err.Error(), "`nope`")
}

func TestSealComputedKeepsATimePerRecord(t *testing.T) {
	nb := readNotebook(t, draft)
	var asked []string
	records, err := mdnotebook.Compute(context.Background(), nb, draftServer(t, &asked), mdnotebook.ComputeOptions{})
	require.NoError(t, err)
	defer func(rs map[string]arrow.RecordBatch) {
		for _, r := range rs {
			r.Release()
		}
	}(records)
	early := time.Date(2026, 12, 21, 9, 14, 3, 999, time.FixedZone("CET", 3600))
	out, err := mdnotebook.SealComputed(nb, map[string]mdnotebook.ComputedRecord{
		"by_key": {Record: records["by_key"], At: early, Sent: "abc"},
		"total":  {Record: records["total"]},
	}, "t.blobs", nil)
	require.NoError(t, err)
	assert.Contains(t, string(out.Text), `at: "2026-12-21T08:14:03Z"`)
	sealed := readNotebook(t, string(out.Text))
	byKey, ok := sealed.Record("by_key")
	require.True(t, ok)
	assert.True(t, byKey.At.Equal(early.Truncate(time.Second)), byKey.At)
	assert.Equal(t, "abc", byKey.Sent)
	total, ok := sealed.Record("total")
	require.True(t, ok)
	assert.True(t, total.At.IsZero(), "an unknown time is not written")
	assert.Empty(t, mdnotebook.Problems(sealed, mdnotebook.Load(sealed, blobFS(out))))

	again := readNotebook(t, "---\nrecords:\n  a: {blob: x.arrow, at: 2026-12-21T08:14:03Z}\n  b: {blob: x.arrow, at: soon}\n---\n")
	a, _ := again.Record("a")
	assert.Equal(t, 2026, a.At.Year(), "unquoted, the decoder makes a time of it")
	b, _ := again.Record("b")
	assert.True(t, b.At.IsZero())
}

func TestBasisOutdatedLaterShadowAndReorder(t *testing.T) {
	// Record a reads server table t; record t is defined AFTER a.
	text := rec("a", "SELECT * FROM t") + rec("t", "SELECT 1 AS x")
	nb := readNotebook(t, text)
	r := mdnotebook.ReadsOf(nb, nil)
	// Unchanged notebook must not report a outdated in either Outdated or OutdatedIn.
	edited, stale := r.Basis("a").Outdated("a", mdnotebook.StatementHashes(nb))
	assert.False(t, stale, "edited=%q", edited)
	edited, stale = r.Basis("a").OutdatedIn("a", mdnotebook.StatementsOf(nb))
	assert.False(t, stale, "edited=%q", edited)

	// Moving t BEFORE a now shadows server table t -> OutdatedIn detects it.
	moved := readNotebook(t, rec("t", "SELECT 1 AS x")+rec("a", "SELECT * FROM t"))
	edited, stale = r.Basis("a").OutdatedIn("a", mdnotebook.StatementsOf(moved))
	assert.True(t, stale)
	assert.Equal(t, "t", edited)

	// Reordering reader before dependency is detected by OutdatedIn.
	chain := rec("base", "SELECT 1 AS x") + rec("derived", "SELECT x FROM base")
	rc := mdnotebook.ReadsOf(readNotebook(t, chain), nil)
	swapped := readNotebook(t, rec("derived", "SELECT x FROM base")+rec("base", "SELECT 1 AS x"))
	edited, stale = rc.Basis("derived").OutdatedIn("derived", mdnotebook.StatementsOf(swapped))
	assert.True(t, stale)
	assert.Equal(t, "base", edited)

	// Unknown / empty basis is always outdated.
	_, stale = rc.Basis("missing").Outdated("missing", mdnotebook.StatementHashes(swapped))
	assert.True(t, stale)
}

func TestReadsIncludesInOperandAndExcludesLocalCTE(t *testing.T) {
	text := rec("ids", "SELECT 1 AS id") +
		rec("filtered", "SELECT * FROM src WHERE id IN ids") +
		rec("local-cte", "WITH ids AS (SELECT 2 AS id) SELECT id FROM ids")
	r := mdnotebook.ReadsOf(readNotebook(t, text), nil)
	assert.Equal(t, []string{"ids"}, r.Direct("filtered"), "IN operand table links dependency")
	assert.Empty(t, r.Direct("local_cte"), "local WITH CTE does not link earlier record of same name")
	assert.Equal(t, [][]string{{"ids", "filtered"}, {"local_cte"}}, r.Groups())
}

func TestLoadNilFsysDoesNotPanic(t *testing.T) {
	nb := readNotebook(t, "---\nnotebook: 1\nrecords:\n  a: {blob: x.blobs/00000000000000000000000000000000.arrow}\n---\n\n```sql\nSELECT 1\n```\n\n^a\n")
	ld := mdnotebook.Load(nb, nil)
	defer ld.Release()
	assert.NotEmpty(t, ld.Problems)
}
