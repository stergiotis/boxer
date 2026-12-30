package adhocdata

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// ADR-0438 §SD3: expose:<prefix> matching enforces the same delimiter
// boundaries as the agent dispatcher's standing consent prefixes.
func TestExposePrefixBoundary(t *testing.T) {
	matches := func(alias string, grantPrefix string) bool {
		if len(grantPrefix) == 0 || len(grantPrefix) > len(alias) || alias[:len(grantPrefix)] != grantPrefix {
			return false
		}
		return exposePrefixBoundary(alias, len(grantPrefix))
	}

	assert.True(t, matches("report_q3", "report_q3"), "exact match")
	assert.True(t, matches("report_q3", "report_"), "trailing underscore delimiter")
	assert.True(t, matches("sales__orders", "sales"), "bundle double-underscore boundary")
	assert.True(t, matches("team/report", "team"), "slash boundary in alias")
	assert.True(t, matches("team/report", "team/"), "trailing slash delimiter")
	assert.True(t, matches("ns:report", "ns"), "colon boundary in alias")
	assert.True(t, matches("a-b", "a-"), "trailing hyphen delimiter")
	assert.True(t, matches("a.b", "a."), "trailing dot delimiter")

	assert.False(t, matches("sales2", "sales"), "must not match alphanumeric continuation")
	assert.False(t, matches("public_secrets", "pub"), "must not match mid-token prefix")
	assert.False(t, matches("alpha", "a"), "single char prefix must not match arbitrary alias")
	assert.False(t, matches("foobar", "foo"), "must not match without delimiter boundary")
}
