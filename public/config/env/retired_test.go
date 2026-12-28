package env

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckEnviron(t *testing.T) {
	findings := CheckEnviron([]string{
		"SPINNAKER_PLAY_SQL=SELECT 1",
		"BOXER_PLAY_EXPERIMENTS=1",
		"BOXER_NO_SUCH_KNOB_EVER=1",
		"IMZERO2_NO_SUCH_KNOB_EVER=",
		"PATH=/bin",
		"HOME",
	})
	require.Len(t, findings, 3)
	require.Equal(t, EnvFinding{Kind: EnvFindingUnregistered, Name: "BOXER_NO_SUCH_KNOB_EVER"}, findings[0])
	require.Equal(t, EnvFindingRetired, findings[1].Kind)
	require.Equal(t, "BOXER_PLAY_EXPERIMENTS", findings[1].Name)
	require.Empty(t, findings[1].Retired.ReplacedBy)
	require.Equal(t, "SPINNAKER_PLAY_SQL", findings[2].Name)
	require.Equal(t, "BOXER_PLAY_SQL", findings[2].Retired.ReplacedBy)
}

// The server's old name alone would leave a process on the default server,
// so it stops; beside the new one it is only out of date.
func TestARetiredNameThatSaysWhereToWriteStops(t *testing.T) {
	for _, tc := range []struct {
		environ []string
		stops   bool
	}{
		{[]string{"CLICKHOUSE_URL=http://scratch:18123/"}, true},
		{[]string{"CLICKHOUSE_URL=http://scratch:18123/", "CLICKHOUSE_ENDPOINT="}, true},
		{[]string{"CLICKHOUSE_URL=http://scratch:18123/", "CLICKHOUSE_ENDPOINT=http://scratch:18123"}, false},
		{[]string{"SPINNAKER_PLAY_SQL=SELECT 1"}, false},
	} {
		findings := CheckEnviron(tc.environ)
		require.Len(t, findings, 1, tc.environ)
		require.Equal(t, EnvFindingRetired, findings[0].Kind)
		require.Equal(t, tc.stops, findings[0].Stops, tc.environ)
	}
	require.Empty(t, CheckEnviron([]string{"CLICKHOUSE_URL="}))
	for _, r := range RetiredVars() {
		require.False(t, r.Stops && r.ReplacedBy == "", "%s stops a start and names no way on", r.Name)
	}
}

func TestCheckEnvironKnowsNamesThisBinaryDoesNotLink(t *testing.T) {
	require.NotEmpty(t, knownNames)
	require.Empty(t, CheckEnviron([]string{knownNames[0] + "=1"}))
}

func TestRetiredNamesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range RetiredVars() {
		require.False(t, seen[r.Name], r.Name)
		seen[r.Name] = true
	}
}
