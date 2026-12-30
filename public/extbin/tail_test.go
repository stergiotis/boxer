package extbin

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTailKeepsTheEnd(t *testing.T) {
	tail := &Tail{Max: 16}
	for _, step := range []struct{ write, want string }{
		{"abcdefgh", "abcdefgh"},
		{"0123456789", "cdefgh0123456789"},
		{strings.Repeat("z", 40), strings.Repeat("z", 16)},
		{"é" + strings.Repeat("y", 15), "?" + strings.Repeat("y", 15)},
		{"\n", strings.Repeat("y", 15)},
	} {
		n, err := tail.Write([]byte(step.write))
		require.NoError(t, err)
		assert.Equal(t, len(step.write), n)
		assert.Equal(t, step.want, tail.String())
	}
}
