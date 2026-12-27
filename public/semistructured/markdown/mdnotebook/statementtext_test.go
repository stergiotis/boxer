package mdnotebook

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStatementTextTakesOnlyItsEnding(t *testing.T) {
	for body, want := range map[string]string{
		"\nSELECT 1;\n":               "SELECT 1",
		"SELECT 1; -- note":           "SELECT 1",
		"SELECT 1;\n-- note\n-- more": "SELECT 1",
		"SELECT 1; /* a; b */":        "SELECT 1",
		"SELECT 'x;--y'":              "SELECT 'x;--y'",
		"SELECT 'x;\n--y'":            "SELECT 'x;\n--y'",
		"SELECT `a; -- b` FROM t":     "SELECT `a; -- b` FROM t",
		`SELECT 'it\'s; --'`:          `SELECT 'it\'s; --'`,
		"SELECT 'it''s'; -- x":        "SELECT 'it''s'",
		"SELECT 1 -- a; b":            "SELECT 1 -- a; b",
		"SELECT 1 -- a;\nFROM t":      "SELECT 1 -- a;\nFROM t",
		"SELECT 1; SELECT 2":          "SELECT 1; SELECT 2",
		"; -- nothing":                "; -- nothing",
	} {
		assert.Equal(t, want, statementText(body), "%q", body)
	}
}
