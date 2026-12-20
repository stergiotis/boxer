package base62

import (
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRoundtrip(t *testing.T) {
	rnd := rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	for range 1000 {
		n := rnd.Uint64()
		n2, valid := Encode(n).Decode()
		require.True(t, valid)
		require.Equal(t, n, n2)
	}
}
func TestInvalid(t *testing.T) {
	require.False(t, IsValid(Base62Num("")))
	require.False(t, IsValid(Base62Num("-")))
	require.False(t, IsValid(Base62Num("-0")))
	require.False(t, IsValid(Base62Num("+0")))
	require.False(t, IsValid(Base62Num("+00")))
	require.False(t, IsValid(Base62Num("+1")))
	require.False(t, IsValid(Base62Num("zzzzzzzzzzzzzzzzzzzz")))
	require.False(t, IsValid(Base62Num("_")))
	require.False(t, IsValid(Base62Num("0-")))
	require.False(t, IsValid(Base62Num("0x2")))
	require.False(t, IsValid(Base62Num("+")))
	require.False(t, IsValid(Base62Num("+0")))
	require.False(t, IsValid(Base62Num("+1")))
	_, valid := Decode(Base62Num("+0"))
	require.False(t, valid)
	_, valid = Decode(Base62Num("+1"))
	require.False(t, valid)
}
func TestValid(t *testing.T) {
	require.True(t, IsValid(Base62Num("0")))
	require.True(t, IsValid(Base62Num("z")))
	require.True(t, IsValid(Base62Num("Z")))
	n, valid := Decode(Base62Num("0"))
	require.True(t, valid)
	require.Equal(t, uint64(0), n)
	n, valid = Decode(Base62Num("9"))
	require.True(t, valid)
	require.Equal(t, uint64(9), n)
	n, valid = Decode(Base62Num("f"))
	require.True(t, valid)
	require.Equal(t, uint64(0xf), n)
	n, valid = Decode(Base62Num("Z"))
	require.True(t, valid)
	require.Equal(t, uint64(0x3d), n)
}
