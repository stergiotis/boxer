package play

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A statement whose rows are spelled out in its text reads no source; one
// that reads a table, a dataset or a table function that reaches data does.
func TestReadsNoSource(t *testing.T) {
	for _, c := range []struct {
		sql  string
		none bool
	}{
		{"SELECT 1 AS a", true},
		{"SELECT tupleElement(x, 1) AS id, tupleElement(x, 2) AS rate FROM (SELECT arrayJoin(arrayZip([51, 66], [0.166, 0.2])) AS x)", true},
		{"SELECT number FROM numbers(10)", true},
		{"SELECT * FROM values('a UInt8', 1, 2)", true},
		{"SELECT * FROM testdrive.readings", false},
		{"SELECT count() FROM readings WHERE sensor_id IN (SELECT sensor_id FROM sensors)", false},
		{"SELECT * FROM keelson('drift_daily')", false},
		{"SELECT * FROM url('http://x/y.csv', CSV)", false},
		{"SELECT 1 WHERE 1 IN sensors", false},
		{"this does not parse (", false},
	} {
		assert.Equal(t, c.none, readsNoSource(c.sql), c.sql)
	}
}
