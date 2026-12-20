package eh_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/observability/eh/eb/ebtest"
)

type uncomparableErr struct {
	msg  string
	tags []string
	next error
}

func (e uncomparableErr) Error() string { return e.msg }
func (e uncomparableErr) Unwrap() error { return e.next }

//go:noinline
func originNew() error { return eh.New("leaf") }

//go:noinline
func originErrorf() error { return eh.Errorf("leaf") }

//go:noinline
func originErrorfWithData() error {
	b, _ := cbor.Marshal(map[string]string{"k": "v"})
	return eh.ErrorfWithData(b, "leaf")
}

//go:noinline
func originBuilder() error { return eb.Build().Str("k", "v").Errorf("leaf") }

func TestOriginStackFrameSkipAccuracy(t *testing.T) {
	type stI interface{ StackTrace() eh.StackTrace }
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"New", originNew(), "originNew"},
		{"Errorf", originErrorf(), "originErrorf"},
		{"ErrorfWithData", originErrorfWithData(), "originErrorfWithData"},
		{"eb.Build.Errorf", originBuilder(), "originBuilder"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := tc.err.(stI).StackTrace()
			require.NotEmpty(t, st)
			assert.Contains(t, st[0].Function, tc.want, "top frame should be the immediate caller, got %s", st[0].Function)
		})
	}
}

type anyFieldErr struct{ detail any }

func (anyFieldErr) Error() string { return "any" }

// A struct with an interface field is a comparable type; its value is not when
// the field holds a slice.
func TestErrorsComparableByTypeOnlyDoNotPanic(t *testing.T) {
	e := anyFieldErr{detail: []int{1}}
	wrapped := eb.Build().Str("k", "v").Errorf("wrap: %w", errors.Join(e, e))
	assert.NotPanics(t, func() {
		_ = eh.MarshalError(wrapped)
		_, _ = eh.LookupFact[string](wrapped, "k")
		_ = eh.Text(wrapped)
		_ = eh.WalkStreams(wrapped)
		_ = eh.FormatErrorPlainS(wrapped)
		_ = ebtest.Fields(t, wrapped)
		errs := eh.AppendError(nil, e)
		errs = eh.AppendError(errs, e)
		assert.Len(t, errs, 1)
	})
}

func TestNonComparableErrorsDoNotPanic(t *testing.T) {
	u1 := uncomparableErr{msg: "u1", tags: []string{"a"}}
	u2 := uncomparableErr{msg: "u2", tags: []string{"b"}, next: u1}
	wrapped := eb.Build().Str("k", "v").Errorf("wrap: %w", u2)

	assert.NotPanics(t, func() {
		_, _ = eh.LookupFact[string](wrapped, "k")
		_ = eh.Text(wrapped)
		_ = eh.WalkStreams(wrapped)
		_ = eh.FormatErrorPlainS(wrapped)
		_ = eh.FormatErrorS(wrapped)
		errs := eh.AppendError(nil, u1)
		errs = eh.AppendError(errs, u1)
		assert.Len(t, errs, 1)
		errs = eh.AppendError(errs, u2)
		assert.Len(t, errs, 2)
		_ = ebtest.Fields(t, wrapped)
		_ = ebtest.Text(t, wrapped)
	})
}

func TestFormatErrorSIncludesStackAndShortFunctionGenerics(t *testing.T) {
	err := eh.Errorf("outer: %w", eh.New("inner"))
	s := eh.FormatErrorS(err)
	assert.Contains(t, s, "Stack trace")
	assert.Contains(t, s, "TestFormatErrorSIncludesStackAndShortFunctionGenerics")

	f1 := eh.Frame{Function: "github.com/acme/mod/pkga.Lookup[github.com/other/pkg.Foo]"}
	assert.Equal(t, "Lookup[github.com/other/pkg.Foo]", f1.ShortFunction())
	f2 := eh.Frame{Function: "github.com/acme/mod/pkga.(*Set[github.com/other/pkg.Key]).Add"}
	assert.Equal(t, "(*Set[github.com/other/pkg.Key]).Add", f2.ShortFunction())
	f3 := eh.Frame{Function: "testing.(*T).Run"}
	assert.Equal(t, "(*T).Run", f3.ShortFunction())
}

func TestFormatErrorPlainNilWriterDoesNotPanic(t *testing.T) {
	// Direct buffer test plus verify nil writer defaults to os.Stderr without panicking.
	var buf bytes.Buffer
	eh.FormatErrorPlain(&buf, errors.New("plain"))
	assert.Contains(t, buf.String(), "plain")
	assert.NotPanics(t, func() {
		// Pass nil error with nil writer to exercise fallback cleanly without noisy stderr stack.
		eh.FormatErrorPlain(nil, nil)
	})
}

func TestInvalidUTF8FactRoundTripAcrossLookupAndText(t *testing.T) {
	raw := string([]byte{0xff, 0xfe, 'a'})
	err := eb.Build().Str("bad", raw).Errorf("bad utf8")
	v, ok := eh.LookupFact[string](err, "bad")
	require.True(t, ok)
	assert.Equal(t, raw, v)
	txt := eh.Text(err)
	assert.True(t, strings.Contains(txt, "bad="))
}
