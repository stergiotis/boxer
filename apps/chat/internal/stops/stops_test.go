package stops

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestVetSQLHoldsAStatementToTheRunsRelations(t *testing.T) {
	for _, sql := range []string{
		"SELECT * FROM journal",
		"WITH j AS (SELECT * FROM journal) SELECT count() FROM j",
		"SELECT * FROM journal WHERE turn IN (SELECT turn FROM clock)",
		"WITH k AS (SELECT turn FROM clock) SELECT * FROM journal WHERE turn IN k",
		"SELECT * FROM journal, numbers(3)",
	} {
		assert.NoError(t, VetSQL("s", sql), sql)
	}
	for _, sql := range []string{
		"SELECT * FROM secret",
		"SELECT * FROM db.journal",
		// The WITH name ends with the subquery that declares it.
		"SELECT * FROM journal WHERE 1 IN (WITH secret AS (SELECT 1) SELECT * FROM secret) AND 1 IN (SELECT x FROM secret)",
		"(WITH s AS (SELECT 1) SELECT * FROM s) UNION ALL SELECT * FROM s",
		"SELECT * FROM journal WHERE turn IN secret",
		"SELECT * FROM journal WHERE turn IN db.secret",
		"SELECT * FROM loop(secret)",
		"SELECT * FROM merge('secret')",
	} {
		assert.Error(t, VetSQL("s", sql), sql)
	}
}
