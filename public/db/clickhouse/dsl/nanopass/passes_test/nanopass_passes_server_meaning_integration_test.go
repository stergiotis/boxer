//go:build integration

package passes_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
)

func TestCanonicalizeFullKeepsTheRows(t *testing.T) {
	cli := getClickHouseClient(t)
	for _, tc := range meaningCases {
		if strings.HasPrefix(tc.sql, "SET ") {
			continue // two statements, which the HTTP interface does not take
		}
		t.Run(tc.name, func(t *testing.T) {
			canonical, err := passes.CanonicalizeFull(100).Run(tc.sql)
			require.NoError(t, err)
			unparenthesised, err := passes.RemoveRedundantParens.Run(tc.sql)
			require.NoError(t, err)
			want, err := cli.Query(context.Background(), tc.sql)
			require.NoError(t, err)
			for _, sql := range []string{canonical, unparenthesised} {
				got, err := cli.Query(context.Background(), sql)
				require.NoError(t, err, sql)
				assert.Equal(t, string(want), string(got), sql)
			}
		})
	}
}
