package recordstore

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAppendDDLTail_MultiStatementKeepsCommentOnCreateTable(t *testing.T) {
	base := "CREATE TABLE IF NOT EXISTS db.t (id UInt64) ENGINE = MergeTree ORDER BY id\nCOMMENT 'boxer-table/1 digest=abc'"

	// Intra-statement clause continues CREATE TABLE before COMMENT.
	intra := AppendDDLTail(base, "SETTINGS index_granularity = 8192")
	require.Equal(t,
		"CREATE TABLE IF NOT EXISTS db.t (id UInt64) ENGINE = MergeTree ORDER BY id SETTINGS index_granularity = 8192\nCOMMENT 'boxer-table/1 digest=abc'",
		intra)

	// Multi-statement tail starting with ';' must follow COMMENT so CREATE TABLE
	// retains its stamp and no trailing orphan COMMENT statement is emitted.
	multi := AppendDDLTail(base, ";\n\nCREATE OR REPLACE VIEW db.v AS SELECT id FROM db.t;\n")
	require.Equal(t,
		base+";\n\nCREATE OR REPLACE VIEW db.v AS SELECT id FROM db.t;\n",
		multi)

	// Combined intra-statement clause plus follow-up statement splits cleanly at ';'.
	mixed := AppendDDLTail(base, "SETTINGS index_granularity = 8192;\nCREATE OR REPLACE VIEW db.v AS SELECT id FROM db.t;")
	require.Equal(t,
		"CREATE TABLE IF NOT EXISTS db.t (id UInt64) ENGINE = MergeTree ORDER BY id SETTINGS index_granularity = 8192\nCOMMENT 'boxer-table/1 digest=abc';\nCREATE OR REPLACE VIEW db.v AS SELECT id FROM db.t;",
		mixed)
}

// A ';' inside a literal, a quoted identifier or a comment does not end the
// CREATE TABLE, so the whole tail goes ahead of the COMMENT clause.
func TestAppendDDLTail_SemicolonInsideQuotesOrComments(t *testing.T) {
	stmt := "CREATE TABLE t (a UInt64) ENGINE = MergeTree" + CommentClause("stamp")
	for _, tail := range []string{
		"SETTINGS storage_policy = 'a;b', index_granularity = 1",
		`SETTINGS storage_policy = 'it\';s'`,
		"SETTINGS storage_policy = 'it'';s'",
		"TTL `a;b` + INTERVAL 1 DAY",
		"/* x; y */ SETTINGS index_granularity = 1",
	} {
		want := "CREATE TABLE t (a UInt64) ENGINE = MergeTree " + tail + CommentClause("stamp")
		if got := AppendDDLTail(stmt, tail); got != want {
			t.Errorf("tail %q:\ngot  %q\nwant %q", tail, got, want)
		}
		second := "; CREATE VIEW v AS SELECT 1"
		if got := AppendDDLTail(stmt, tail+second); got != want+second {
			t.Errorf("tail %q with a second statement:\ngot  %q\nwant %q", tail, got, want+second)
		}
	}
}
