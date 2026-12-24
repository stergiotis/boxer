package nbdraft

import (
	"strings"
	"testing"
)

func TestReadingNamesAnUnderscoreInARecordsName(t *testing.T) {
	const query = "# T\n\n```sql\nSELECT 1 AS a\n```\n\n"
	r := Read(1, query+"^qlog_columns\n")
	if len(r.Records) != 0 {
		t.Fatalf("records = %v, want none", r.Records)
	}
	if got := strings.Join(r.Problems, "\n"); !strings.Contains(got, "Write ^qlog-columns; SQL reads the record as qlog_columns") {
		t.Errorf("the problems do not name the cure:\n%s", got)
	}
	r = Read(2, query+"^qlog-columns\n")
	if len(r.Records) != 1 || r.Records[0] != "qlog_columns" || len(r.Problems) != 0 {
		t.Errorf("records = %v, problems = %v", r.Records, r.Problems)
	}
	// Prose that only mentions such a line is not a mistaken name.
	if r = Read(3, query+"^a\n\nA line\n^b_c\n"); len(r.Problems) != 0 {
		t.Errorf("problems = %v, want none", r.Problems)
	}
}
