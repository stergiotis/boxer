package mdnotebook_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
)

// shortNames stands in for a sender's rewrite: it spells the table `src`
// as the server knows it, and says it passed a step over on a statement
// that holds `hard(`.
func shortNames(_ context.Context, statement string) (sent string, skipped []string) {
	sent = strings.ReplaceAll(statement, "FROM src", "FROM db.src_physical")
	if strings.Contains(statement, "hard(") {
		skipped = []string{"Hard: no such thing"}
	}
	return
}

func TestARecordIsSentAsItsRewriteLeavesIt(t *testing.T) {
	nb, err := mdnotebook.Read([]byte(draft))
	require.NoError(t, err)
	var asked []string
	out, err := mdnotebook.Collect(context.Background(), nb, "t.blobs", draftServer(t, &asked), shortNames)
	require.NoError(t, err)

	require.Len(t, asked, 2)
	assert.Equal(t, "SELECT k, v FROM db.src_physical ORDER BY k FORMAT ArrowStream", asked[0])
	assert.Equal(t, "WITH `by_key` AS (\nSELECT k, v FROM db.src_physical ORDER BY k\n), big AS (SELECT * FROM by_key WHERE v > 1)\nSELECT count() AS n, avg(v) AS mean FROM big FORMAT ArrowStream",
		asked[1], "each record is rewritten on its own, and the rewritten ones are what a later record carries")

	// The frontmatter keeps the hash of what was written, which staleness
	// follows, and beside it the hash of what was sent where the two differ.
	sealed, err := mdnotebook.Read(out.Text)
	require.NoError(t, err)
	assert.Empty(t, sealed.Problems)
	byKey, found := sealed.Record("by_key")
	require.True(t, found)
	assert.Equal(t, mdnotebook.StatementHash("SELECT k, v FROM src ORDER BY k"), byKey.Of)
	assert.Equal(t, mdnotebook.StatementHash("SELECT k, v FROM db.src_physical ORDER BY k"), byKey.Sent)
	total, found := sealed.Record("total")
	require.True(t, found)
	assert.NotEmpty(t, total.Of)
	assert.Empty(t, total.Sent, "a statement the rewrite left as written keeps no second hash")
	assert.Contains(t, string(out.Text), ", sent: ")

	ld := mdnotebook.Load(sealed, blobFS(out))
	defer ld.Release()
	assert.Empty(t, ld.Problems)
	assert.Empty(t, ld.Stale, "what was sent makes nothing stale")

	// Collected again the text is the same, the second hash included.
	again, err := mdnotebook.Collect(context.Background(), sealed, "t.blobs", draftServer(t, &asked), shortNames)
	require.NoError(t, err)
	assert.Equal(t, string(out.Text), string(again.Text))

	// Without a rewrite the statement goes as written and no second hash
	// is kept.
	asked = nil
	plain, err := mdnotebook.Collect(context.Background(), nb, "t.blobs", draftServer(t, &asked), nil)
	require.NoError(t, err)
	assert.Equal(t, "SELECT k, v FROM src ORDER BY k FORMAT ArrowStream", asked[0])
	assert.NotContains(t, string(plain.Text), "sent:")
}

func TestTheBufferIsPrintedAsItIsSent(t *testing.T) {
	nb, err := mdnotebook.Read([]byte(draft))
	require.NoError(t, err)
	written, err := mdnotebook.Buffer(nb)
	require.NoError(t, err)
	assert.Contains(t, written, "FROM src ORDER BY k")
	sent, err := mdnotebook.BufferSent(context.Background(), nb, shortNames)
	require.NoError(t, err)
	assert.Contains(t, sent, "FROM db.src_physical ORDER BY k")
	assert.NotContains(t, sent, "FROM src")
}

func TestAFailedRecordSaysWhatItsRewritePassedOver(t *testing.T) {
	const text = "# T\n\n" +
		"```sql\nSELECT nope, hard(1) FROM src\n```\n\n^stats\n\n" +
		"```sql\nSELECT k, v FROM src\n```\n\n^fine\n"
	nb, err := mdnotebook.Read([]byte(text))
	require.NoError(t, err)
	var asked []string
	for _, every := range []bool{false, true} {
		_, err = mdnotebook.Compute(context.Background(), nb, everyServer(t, &asked), mdnotebook.ComputeOptions{Every: every, Rewrite: shortNames})
		require.Error(t, err)
		failed := mdnotebook.Failures(err)
		require.Len(t, failed, 1, "every=%v", every)
		assert.Equal(t, "stats", failed[0].Record)
		assert.Equal(t, []string{"Hard: no such thing"}, failed[0].Skipped)
		assert.Contains(t, failed[0].Reason(), "Unknown expression identifier `nope`")
		assert.Contains(t, failed[0].Reason(), "passed over: Hard: no such thing")
	}
}

func TestARewriteThatLeavesNoRecordIsThatRecordsFailure(t *testing.T) {
	const text = "# T\n\n" +
		"```sql\nSELECT k, v FROM src\n```\n\n^broken\n\n" +
		"```sql\nSELECT 1 AS k, 2 AS v\n```\n\n^fine\n"
	nb, err := mdnotebook.Read([]byte(text))
	require.NoError(t, err)
	garble := func(_ context.Context, statement string) (string, []string) {
		return strings.ReplaceAll(statement, "FROM src", "FROM src FORMAT TSV"), nil
	}
	var asked []string
	_, err = mdnotebook.Compute(context.Background(), nb, everyServer(t, &asked), mdnotebook.ComputeOptions{Every: true, Rewrite: garble})
	failed := mdnotebook.Failures(err)
	require.Len(t, failed, 1)
	assert.Equal(t, "broken", failed[0].Record)
	assert.Contains(t, failed[0].Reason(), "as it was rewritten for sending cannot be sent")
	assert.Len(t, asked, 1, "the other record is still asked for")

	_, err = mdnotebook.Compute(context.Background(), nb, everyServer(t, &asked), mdnotebook.ComputeOptions{Rewrite: garble})
	failed = mdnotebook.Failures(err)
	require.Len(t, failed, 1)
	assert.Equal(t, "broken", failed[0].Record)
}
