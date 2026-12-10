package env

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckValue(t *testing.T) {
	cases := []struct {
		name string
		spec Spec
		raw  string
		ok   bool
	}{
		{"empty is unset", Spec{Type: TypeInt64}, "", true},
		{"bool", Spec{Type: TypeBool}, "true", true},
		{"bool refused", Spec{Type: TypeBool}, "yes", false},
		{"int", Spec{Type: TypeInt64}, "-42", true},
		{"int refused", Spec{Type: TypeInt64}, "4.2", false},
		{"float", Spec{Type: TypeFloat64}, "4.2", true},
		{"float refused", Spec{Type: TypeFloat64}, "four", false},
		{"duration", Spec{Type: TypeDuration}, "1m30s", true},
		{"duration refused", Spec{Type: TypeDuration}, "90", false},
		{"categorial", Spec{Type: TypeCategorialString, Allowed: []string{"a", "b"}}, "b", true},
		{"categorial refused", Spec{Type: TypeCategorialString, Allowed: []string{"a", "b"}}, "c", false},
		{"string", Spec{Type: TypeString}, "anything", true},
		{"path", Spec{Type: TypePath}, "~/x", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckValue(tc.spec, tc.raw)
			if tc.ok {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrInvalidValue)
		})
	}
}

func TestCheckValueMessages(t *testing.T) {
	err := CheckValue(Spec{Type: TypeCategorialString, Allowed: []string{"a", "b"}}, "c")
	assert.Equal(t, `"c" is not one of a, b`, err.Error())
	err = CheckValue(Spec{Type: TypeBool}, "yes")
	assert.Equal(t, `"yes" is not a valid bool`, err.Error())
}
