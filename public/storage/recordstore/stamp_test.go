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
