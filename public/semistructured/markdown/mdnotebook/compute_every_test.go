package mdnotebook_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// everyDraft has five records: stats is wrong on the server, daily reads
// it, alone reads no record and is wrong on its own, fine reads no record
// and is right, and split is refused before it is sent.
const everyDraft = "# T\n\n" +
	"```sql\nSELECT nope FROM src\n```\n\n^stats\n\n" +
	"```sql\nSELECT day, n FROM stats\n```\n\n^daily\n\n" +
	"```sql\nSELECT alsonope FROM src\n```\n\n^alone\n\n" +
	"```sql\nSELECT k, v FROM src\n```\n\n^fine\n\n" +
	"```sql\nSELECT 1; SELECT 2\n```\n\n^split\n\n" +
	"```sql\nSELECT * FROM split\n```\n\n^after\n"

// everyServer answers as a server would: a statement holding a bad column
// fails on the first one in it, whichever record it is asked for.
func everyServer(t *testing.T, asked *[]string) mdnotebook.RunFunc {
	schema := arrow.NewSchema([]arrow.Field{{Name: "k", Type: arrow.BinaryTypes.String}, {Name: "v", Type: arrow.PrimitiveTypes.Float64}}, nil)
	var mu sync.Mutex
	return func(_ context.Context, statement string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		*asked = append(*asked, statement)
		at, alsoAt := strings.Index(statement, "SELECT nope"), strings.Index(statement, "alsonope")
		switch {
		case at >= 0 && (alsoAt < 0 || at < alsoAt):
			return nil, errors.New("Unknown expression identifier `nope`")
		case alsoAt >= 0:
			return nil, errors.New("Unknown expression identifier `alsonope`")
		case strings.Contains(statement, "FROM split"):
			return nil, errors.New("Unknown table expression identifier 'split'")
		}
		return stream(t, schema, func(b *array.RecordBuilder) {
			b.Field(0).(*array.StringBuilder).Append("a")
			b.Field(1).(*array.Float64Builder).Append(1)
		}), nil
	}
}

// Every record is judged, and each failure is its own record's: a record
// after a bad one is not blamed for it.
func TestComputeEveryNamesEachRecordsOwnFailure(t *testing.T) {
	nb, err := mdnotebook.Read([]byte(everyDraft))
	require.NoError(t, err)
	for _, parallel := range []int{1, 4} {
		var asked []string
		records, err := mdnotebook.Compute(context.Background(), nb, everyServer(t, &asked), mdnotebook.ComputeOptions{Every: true, Parallel: parallel})
		assert.Nil(t, records)
		failed := mdnotebook.Failures(err)
		require.Len(t, failed, 5, "%v", err)
		got := make(map[string]string, len(failed))
		var order []string
		for _, f := range failed {
			got[f.Record] = f.Err.Error()
			order = append(order, f.Record)
		}
		assert.Equal(t, []string{"stats", "daily", "alone", "split", "after"}, order, "in document order")
		assert.Contains(t, got["stats"], "`nope`")
		assert.Contains(t, got["daily"], "reads the record stats")
		assert.Equal(t, "stats", failed[1].Via)
		assert.Contains(t, got["alone"], "`alsonope`", "sent again without the records that failed, the server names this record's own fault")
		assert.NotContains(t, got["alone"], "`nope`")
		assert.Contains(t, got["split"], "does not parse, at line:column of the statement: 1:10", "a statement the reader cannot parse says where")
		assert.Contains(t, got["after"], "reads the record split")
		assert.NotContains(t, got, "fine")
	}
}

// A record that only failed for the one before it answers once that one is
// left out, and a notebook with nothing wrong answers as without Every.
func TestComputeEveryAnswersWhatCanBeAnswered(t *testing.T) {
	nb, err := mdnotebook.Read([]byte(draft))
	require.NoError(t, err)
	var asked, plain []string
	want, err := mdnotebook.Compute(context.Background(), nb, draftServer(t, &plain), mdnotebook.ComputeOptions{})
	require.NoError(t, err)
	var done []string
	records, err := mdnotebook.Compute(context.Background(), nb, draftServer(t, &asked), mdnotebook.ComputeOptions{Every: true,
		Done: func(record string) { done = append(done, record) }})
	require.NoError(t, err)
	assert.Equal(t, plain, asked, "nothing failed, so nothing is asked twice")
	assert.Equal(t, []string{"by_key", "total"}, done)
	require.Len(t, records, len(want))
	for name, rec := range records {
		assert.EqualValues(t, want[name].NumRows(), rec.NumRows())
		rec.Release()
		want[name].Release()
	}
	assert.Nil(t, mdnotebook.Failures(nil))
}

// A cancelled run is a cancelled run, not a list of failed records.
func TestComputeEveryCancelledIsNotAFailureOfRecords(t *testing.T) {
	nb, err := mdnotebook.Read([]byte(draft))
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	records, err := mdnotebook.Compute(ctx, nb, func(ctx context.Context, _ string) ([]byte, error) {
		cancel()
		return nil, ctx.Err()
	}, mdnotebook.ComputeOptions{Every: true})
	assert.Nil(t, records)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, mdnotebook.Failures(err))
}

// A group that fails takes no other with it, and each statement is rewritten
// once however many groups carry it.
func TestComputeGroupsLandEachOnItsOwn(t *testing.T) {
	nb, err := mdnotebook.Read([]byte("```sql\nSELECT a FROM src\n```\n\n^one\n\n```sql\nSELECT a FROM one\n```\n\n^two\n\n```sql\nSELECT nope FROM src\n```\n\n^bad\n\n```sql\nSELECT b FROM src\n```\n\n^last\n"))
	require.NoError(t, err)
	groups := mdnotebook.ReadsOf(nb, nil).Groups()
	require.Equal(t, [][]string{{"one", "two"}, {"bad"}, {"last"}}, groups)
	var mu sync.Mutex
	rewrites := make(map[string]int)
	rewrite := func(_ context.Context, statement string) (string, []string) {
		mu.Lock()
		defer mu.Unlock()
		rewrites[statement]++
		return statement, nil
	}
	var asked []string
	got := make(map[string]mdnotebook.GroupResult)
	mdnotebook.ComputeGroups(context.Background(), nb, groups, everyServer(t, &asked), mdnotebook.ComputeOptions{Parallel: 2, Rewrite: rewrite}, func(r mdnotebook.GroupResult) {
		got[r.Group[0]] = r
	})
	require.Len(t, got, 3)
	require.NoError(t, got["one"].Err)
	assert.Len(t, got["one"].Records, 2)
	assert.Len(t, got["one"].Sent, 2)
	require.NoError(t, got["last"].Err)
	assert.Len(t, got["last"].Records, 1)
	failed := mdnotebook.Failures(got["bad"].Err)
	require.Len(t, failed, 1)
	assert.Equal(t, "bad", failed[0].Record)
	assert.Len(t, rewrites, 4)
	for statement, n := range rewrites {
		assert.Equal(t, 1, n, statement)
	}
	for _, r := range got {
		for _, rec := range r.Records {
			rec.Release()
		}
	}
}

func TestComputeGroupsInvalidHyphenatedIdAndEmptyGroup(t *testing.T) {
	nb, err := mdnotebook.Read([]byte("```sql\nSELECT 1 AS x\n```\n\n^1-bad\n\n```sql\nSELECT 2 AS y\n```\n\n^ok\n"))
	require.NoError(t, err)
	groups := append([][]string{{}}, mdnotebook.ReadsOf(nb, nil).Groups()...)
	var got []mdnotebook.GroupResult
	mdnotebook.ComputeGroups(context.Background(), nb, groups, everyServer(t, new([]string)), mdnotebook.ComputeOptions{Parallel: 2}, func(r mdnotebook.GroupResult) {
		got = append(got, r)
	})
	require.Len(t, got, 2, "empty group skipped, both real groups reported")
	var sawBadErr, sawOk bool
	for _, r := range got {
		if r.Group[0] == "1_bad" {
			require.Error(t, r.Err, "invalid hyphenated id must fail instead of returning empty success")
			sawBadErr = true
		}
		if r.Group[0] == "ok" {
			require.NoError(t, r.Err)
			sawOk = true
		}
		for _, rec := range r.Records {
			rec.Release()
		}
	}
	assert.True(t, sawBadErr)
	assert.True(t, sawOk)
}

func TestComputeEveryDoesNotShadowBadRecordAgainstPhysicalTable(t *testing.T) {
	nb, err := mdnotebook.Read([]byte("```sql\nSELECT 1; SELECT 2\n```\n\n^split\n\n```sql\nSELECT * FROM split\n```\n\n^after\n"))
	require.NoError(t, err)
	schema := arrow.NewSchema([]arrow.Field{{Name: "v", Type: arrow.PrimitiveTypes.Int64}}, nil)
	var sent []string
	// Server happily answers SELECT * FROM split as if a physical table `split` existed.
	srv := func(_ context.Context, stmt string) ([]byte, error) {
		sent = append(sent, stmt)
		return stream(t, schema, func(b *array.RecordBuilder) {
			b.Field(0).(*array.Int64Builder).Append(42)
		}), nil
	}
	recs, err := mdnotebook.Compute(context.Background(), nb, srv, mdnotebook.ComputeOptions{Every: true})
	assert.Nil(t, recs)
	assert.Empty(t, sent, "record reading a bad record must not be sent to the server")
	failed := mdnotebook.Failures(err)
	require.Len(t, failed, 2)
	assert.Equal(t, "split", failed[0].Record)
	assert.Equal(t, "after", failed[1].Record)
	assert.Equal(t, "split", failed[1].Via)
}
