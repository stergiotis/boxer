package env

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidValue marks a value CheckValue refuses: Get would ignore it and
// fall back to the default.
var ErrInvalidValue = errors.New("env: invalid value")

// invalidValueError is CheckValue's error: its text says what is wrong with
// the value alone, so a caller can place it in a message of its own, and it
// matches ErrInvalidValue.
type invalidValueError struct {
	msg string
}

func (inst *invalidValueError) Error() (s string) {
	return inst.msg
}

func (inst *invalidValueError) Is(target error) (ok bool) {
	return target == ErrInvalidValue
}

// CheckValue reports whether raw is a value spec's variable accepts: one
// that parses as the variable's type the way Get parses it, and for a
// categorial variable one of Spec.Allowed. Get silently falls back to the
// default on a value that fails, so a program that writes values for
// another process to read checks them here first. An empty raw is unset
// and passes; a string or path value always passes.
func CheckValue(spec Spec, raw string) (err error) {
	if raw == "" {
		return
	}
	var perr error
	switch spec.Type {
	case TypeBool:
		_, perr = strconv.ParseBool(raw)
	case TypeInt64:
		_, perr = strconv.ParseInt(raw, 10, 64)
	case TypeFloat64:
		_, perr = strconv.ParseFloat(raw, 64)
	case TypeDuration:
		_, perr = time.ParseDuration(raw)
	case TypeCategorialString:
		if !slices.Contains(spec.Allowed, raw) {
			return &invalidValueError{msg: fmt.Sprintf("%q is not one of %s", raw, strings.Join(spec.Allowed, ", "))}
		}
	}
	if perr != nil {
		err = &invalidValueError{msg: fmt.Sprintf("%q is not a valid %s", raw, spec.Type)}
	}
	return
}
