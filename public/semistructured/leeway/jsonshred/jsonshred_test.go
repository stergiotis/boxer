package jsonshred

import (
	"encoding/json/jsontext"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"
)

func TestExplodeTheSkillsExample(t *testing.T) {
	attrs, err := Explode([]byte(`{"hostname":"server-alpha","tags":["production","eu-west"],"metrics":{"cpu":45.5,"mem":80,"error":null},"active":true}`), Options{})
	require.NoError(t, err)
	assert.Equal(t, []Attr{
		{Path: "/hostname", Params: nil, Section: SectionString, Value: "server-alpha"},
		{Path: "/tags/_", Params: []uint64{0}, Section: SectionString, Value: "production"},
		{Path: "/tags/_", Params: []uint64{1}, Section: SectionString, Value: "eu-west"},
		{Path: "/metrics/cpu", Params: nil, Section: SectionF64, Value: 45.5},
		{Path: "/metrics/mem", Params: nil, Section: SectionI64, Value: int64(80)},
		{Path: "/metrics/error", Params: nil, Section: SectionNull, Value: nil},
		{Path: "/active", Params: nil, Section: SectionBool, Value: true},
	}, attrs)
}

// Each fidelity rule of the package doc, as an input and the canonical
// document Compose rebuilds.
func TestRoundTripRules(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"sorted keys, no whitespace", `{ "b" : 1, "a" : [ 2 , 3 ] }`, `{"a":[2,3],"b":1}`},
		{"escaped keys", `{"a/b":1,"c~d":2,"_":3,"~n":4}`, `{"_":3,"a/b":1,"c~d":2,"~n":4}`},
		{"nested arrays", `[[1,[2]],[]]`, `[[1,[2]],[]]`},
		{"empty containers and null", `{"o":{},"a":[],"n":null,"s":""}`, `{"a":[],"n":null,"o":{},"s":""}`},
		{"integer beyond int64", `{"big":18446744073709551616}`, `{"big":18446744073709551616}`},
		{"a decimal float64 cannot hold", `0.12345678901234567890123`, `0.12345678901234567890123`},
		{"shortest float", `[1.0, 1e0, -0.0, 0.1, 1e21, 2.5e-7]`, `[1,1,-0,0.1,1e+21,2.5e-07]`},
		{"one spelling per value", `[1e6, 1000000.0, 1234567.5, 0.00005, 1e20]`, `[1000000,1000000,1234567.5,0.00005,100000000000000000000]`},
		{"out of range float", `1e400`, `1e400`},
		{"root scalar", `"x"`, `"x"`},
		{"unicode", `{"k":"é\u0000"}`, `{"k":"é\u0000"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			attrs, err := Explode([]byte(c.in), Options{})
			require.NoError(t, err)
			got, err := Compose(attrs)
			require.NoError(t, err)
			assert.Equal(t, c.want, string(got))
			canon, err := Canonical([]byte(c.in))
			require.NoError(t, err)
			assert.Equal(t, c.want, string(canon), "Canonical agrees without the attributes")
		})
	}
}

func TestPathsAndSuffixes(t *testing.T) {
	attrs, err := Explode([]byte(`{"_":{"x":[[1]]},"n":18446744073709551616}`), Options{})
	require.NoError(t, err)
	assert.Equal(t, "/~2/x/_/_", attrs[0].Path)
	assert.Equal(t, []uint64{0, 0}, attrs[0].Params)
	assert.Equal(t, "/n~n", attrs[1].Path)
	assert.Equal(t, SectionString, attrs[1].Section)
	assert.Equal(t, "18446744073709551616", attrs[1].Value)
	assert.Equal(t, "a/b", UnescapeKey(EscapeKey("a/b")))
	assert.Equal(t, "~1", UnescapeKey(EscapeKey("~1")))
	assert.Equal(t, "_", UnescapeKey(EscapeKey("_")))
}

func TestPlainModeDropsTheValueless(t *testing.T) {
	attrs, err := Explode([]byte(`{"a":null,"b":{},"c":[],"d":1}`), Options{Plain: true})
	require.NoError(t, err)
	assert.Equal(t, []Attr{{Path: "/d", Section: SectionI64, Value: int64(1)}}, attrs)
}

func TestSymbolOnlyWhenHinted(t *testing.T) {
	enum := func(path string) bool { return path == "/state" }
	attrs, err := Explode([]byte(`{"state":"open","note":"open"}`), Options{Symbol: enum})
	require.NoError(t, err)
	assert.Equal(t, SectionSymbol, attrs[0].Section)
	assert.Equal(t, SectionString, attrs[1].Section, "the same value elsewhere is not a symbol")
	doc, err := Compose(attrs)
	require.NoError(t, err)
	assert.Equal(t, `{"note":"open","state":"open"}`, string(doc))
}

func TestRefusals(t *testing.T) {
	for _, in := range []string{`{"a":1,"a":2}`, `{"a":`, `[1,]`, `1 2`, ``, `{"a":1} x`} {
		_, err := Explode([]byte(in), Options{})
		assert.Error(t, err, "%q", in)
	}
	for _, attrs := range [][]Attr{
		{},
		{{Path: "/a", Section: SectionI64, Value: int64(1)}, {Path: "/a/b", Section: SectionI64, Value: int64(2)}},
		{{Path: "/a/_", Params: []uint64{1}, Section: SectionI64, Value: int64(1)}},
		{{Path: "/a/_", Section: SectionI64, Value: int64(1)}},
		{{Path: "/a", Params: []uint64{0}, Section: SectionI64, Value: int64(1)}},
		{{Path: "/a", Section: SectionI64, Value: "1"}},
		{{Path: "/a~n", Section: SectionString, Value: "nope"}},
		{{Path: "/a", Section: SectionI64, Value: int64(1)}, {Path: "/a", Section: SectionI64, Value: int64(1)}},
		{{Path: "/a/_", Params: []uint64{0}, Section: SectionI64, Value: int64(1)}, {Path: "/a/b", Section: SectionI64, Value: int64(1)}},
	} {
		_, err := Compose(attrs)
		assert.Error(t, err, "%+v", attrs)
	}
}

// genValue draws a JSON value, written with random key order and spacing,
// to depth.
func genValue(t *rapid.T, depth int) string {
	kinds := []string{"null", "bool", "int", "big", "float", "string"}
	if depth > 0 {
		kinds = append(kinds, "object", "array")
	}
	ws := func() string { return rapid.SampledFrom([]string{"", " ", "\n\t "}).Draw(t, "ws") }
	switch rapid.SampledFrom(kinds).Draw(t, "kind") {
	case "null":
		return "null"
	case "bool":
		return strconv.FormatBool(rapid.Bool().Draw(t, "b"))
	case "int":
		return strconv.FormatInt(rapid.Int64().Draw(t, "i"), 10)
	case "big":
		return "1" + strings.Repeat("0", rapid.IntRange(19, 40).Draw(t, "zeros"))
	case "float":
		f := rapid.Float64().Draw(t, "f")
		if math.IsInf(f, 0) || math.IsNaN(f) {
			f = 0.5
		}
		return strconv.FormatFloat(f, rapid.SampledFrom([]byte{'e', 'f', 'g'}).Draw(t, "fmt"), -1, 64)
	case "string":
		q, _ := jsontext.AppendQuote(nil, rapid.String().Draw(t, "s"))
		return string(q)
	case "object":
		n := rapid.IntRange(0, 4).Draw(t, "n")
		keys := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"a", "b", "_", "~", "/", "~n", "x/y", "é", ""}), n, n, rapid.ID[string]).Draw(t, "keys")
		parts := make([]string, 0, n)
		for _, k := range keys {
			q, _ := jsontext.AppendQuote(nil, k)
			parts = append(parts, ws()+string(q)+ws()+":"+genValue(t, depth-1))
		}
		return "{" + strings.Join(parts, ",") + ws() + "}"
	default:
		n := rapid.IntRange(0, 4).Draw(t, "n")
		parts := make([]string, 0, n)
		for range n {
			parts = append(parts, ws()+genValue(t, depth-1)+ws())
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
}

func sortedAttrs(attrs []Attr) []Attr {
	out := slices.Clone(attrs)
	slices.SortFunc(out, func(a, b Attr) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return slices.Compare(a.Params, b.Params)
	})
	return out
}

// The lossless law: Compose(Explode(x)) is Canonical(x), and exploding the
// canonical document gives the same attributes back, in any order.
func TestLosslessRoundTripProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		doc := genValue(t, 3)
		attrs, err := Explode([]byte(doc), Options{})
		if err != nil {
			t.Fatalf("explode %q: %v", doc, err)
		}
		got, err := Compose(attrs)
		if err != nil {
			t.Fatalf("compose %q: %v", doc, err)
		}
		want, err := Canonical([]byte(doc))
		if err != nil {
			t.Fatalf("canonical %q: %v", doc, err)
		}
		if string(got) != string(want) {
			t.Fatalf("%q composed as %q, canonical %q", doc, got, want)
		}
		again, err := Explode(got, Options{})
		if err != nil {
			t.Fatalf("explode the canonical %q: %v", got, err)
		}
		if a, b := sortedAttrs(attrs), sortedAttrs(again); !assert.ObjectsAreEqual(a, b) {
			t.Fatalf("%q exploded unlike its canonical form", doc)
		}
	})
}

func FuzzLosslessRoundTrip(f *testing.F) {
	for _, s := range []string{`{"a":[1,{"_":null}],"b":"x"}`, `[[],{}]`, `1e400`, `0.1`, `18446744073709551616`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		attrs, err := Explode(doc, Options{})
		if err != nil {
			return
		}
		got, err := Compose(attrs)
		require.NoError(t, err)
		want, err := Canonical(doc)
		require.NoError(t, err)
		require.Equal(t, string(want), string(got))
	})
}

// A number is classified by its value, not its spelling: an integer
// written with an exponent is the integer, which is how the canonical form
// writes it back, and negative zero stays a float, whose sign the
// canonical form keeps. Either way the canonical form explodes as the
// document did.
func TestNumbersAreClassifiedByValue(t *testing.T) {
	for _, c := range []struct {
		raw string
		sec SectionE
		v   any
	}{
		{"1e+02", SectionI64, int64(100)},
		{"1e+00", SectionI64, int64(1)},
		{"100.0", SectionI64, int64(100)},
		{"1e+21", SectionF64, 1e21},
		{"1000000", SectionI64, int64(1000000)},
		{"1000000.0", SectionI64, int64(1000000)},
		{"1e6", SectionI64, int64(1000000)},
		{"123456789.0", SectionI64, int64(123456789)},
		{"9.223372036854775807e18", SectionI64, int64(math.MaxInt64)},
		{"-9.223372036854775808e18", SectionI64, int64(math.MinInt64)},
		{"9223372036854775808", SectionString, "9223372036854775808"},
		{"1000000000000000000000", SectionF64, 1e21},
		{"12345678901234567890123", SectionString, "12345678901234567890123"},
		{"1234567.5", SectionF64, 1234567.5},
		{"5e-05", SectionF64, 0.00005},
		{"1e-400", SectionString, "1e-400"},
		{"1e-999999999", SectionString, "1e-999999999"},
		{"-0", SectionF64, math.Copysign(0, -1)},
		{"-0.0", SectionF64, math.Copysign(0, -1)},
	} {
		sec, v := Number(c.raw)
		assert.Equal(t, c.sec, sec, c.raw)
		assert.Equal(t, c.v, v, c.raw)
		attrs, err := Explode([]byte(c.raw), Options{})
		require.NoError(t, err)
		canon, err := Canonical([]byte(c.raw))
		require.NoError(t, err)
		again, err := Explode(canon, Options{})
		require.NoError(t, err)
		assert.Equal(t, attrs, again, "%s and its canonical form %s explode alike", c.raw, canon)
	}
}

// Walk yields the leaves Explode makes, with steps in place of the escaped
// path and a number's own text.
func TestWalkSteps(t *testing.T) {
	doc := []byte(`{"a/b":[1.50,{}],"_":"x","big":18446744073709551616,"n":-0}`)
	type visit struct {
		steps []Step
		leaf  Leaf
	}
	var got []visit
	for leaf, err := range Walk(doc, Options{}) {
		require.NoError(t, err)
		steps := slices.Clone(leaf.Steps)
		leaf.Steps = nil
		got = append(got, visit{steps, leaf})
	}
	assert.Equal(t, []visit{
		{[]Step{{Key: "a/b"}, {Index: 0, Array: true}}, Leaf{Section: SectionF64, Value: 1.5, Raw: "1.50"}},
		{[]Step{{Key: "a/b"}, {Index: 1, Array: true}}, Leaf{Section: SectionEmptyObject}},
		{[]Step{{Key: "_"}}, Leaf{Section: SectionString, Value: "x"}},
		{[]Step{{Key: "big"}}, Leaf{Section: SectionString, Value: "18446744073709551616", Raw: "18446744073709551616"}},
		{[]Step{{Key: "n"}}, Leaf{Section: SectionF64, Value: math.Copysign(0, -1), Raw: "-0"}},
	}, got)
	path, params := PathOf(got[0].steps)
	assert.Equal(t, "/a~1b/_", path)
	assert.Equal(t, []uint64{0}, params)
	path, params = PathOf(got[2].steps)
	assert.Equal(t, "/~2", path)
	assert.Nil(t, params, "no array step, no parameters")
	path, _ = PathOf(nil)
	assert.Equal(t, "", path, "the root is the empty path")
}

// Walk honours Plain and Symbol as Explode does, ends with the error after
// the leaves before it, and stops reading when the loop breaks.
func TestWalkOptionsErrorsAndBreak(t *testing.T) {
	var secs []SectionE
	for leaf, err := range Walk([]byte(`{"s":"a","t":"a","z":null}`), Options{Plain: true, Symbol: func(p string) bool { return p == "/s" }}) {
		require.NoError(t, err)
		secs = append(secs, leaf.Section)
	}
	assert.Equal(t, []SectionE{SectionSymbol, SectionString}, secs)

	var leaves int
	var errs []error
	for _, err := range Walk([]byte(`[1,2,`), Options{}) {
		if err != nil {
			errs = append(errs, err)
			continue
		}
		leaves++
	}
	assert.Equal(t, 2, leaves, "the leaves before the error")
	assert.Len(t, errs, 1, "one error, last")

	sova := 0
	for _, err := range Walk([]byte(`[1,2,3] trailing`), Options{}) {
		require.NoError(t, err)
		sova++
		break
	}
	assert.Equal(t, 1, sova, "a break stops the walk before the trailing data is read")
}

// MaxArrayLen refuses the first element past the limit, at any depth,
// naming the element by its pointer.
func TestMaxArrayLen(t *testing.T) {
	_, err := Explode([]byte(`[1,2,3]`), Options{MaxArrayLen: 3})
	require.NoError(t, err)
	for doc, pointer := range map[string]string{
		`[1,2,3,4]`:             "/3",
		`{"a/b":[[],[],[],{}]}`: "/a~1b/3",
		`[[1,2,3,4]]`:           "/0/3",
		`[[],[],[],`:            "/3",
	} {
		_, err = Explode([]byte(doc), Options{MaxArrayLen: 3})
		require.ErrorIs(t, err, ErrArrayTooLong, doc)
		got, ok := eh.LookupFact[string](err, "pointer")
		assert.True(t, ok, doc)
		assert.Equal(t, pointer, got, doc)
	}
	_, err = Explode([]byte(`[1,2,3,4]`), Options{})
	assert.NoError(t, err, "zero is no limit")
}

// An empty container takes no member, whichever attribute comes first.
func TestComposeEmptyContainerOrderFree(t *testing.T) {
	for _, empty := range []SectionE{SectionEmptyObject, SectionEmptyArray} {
		e := Attr{Path: "/a", Section: empty}
		for _, member := range []Attr{
			{Path: "/a/b", Section: SectionI64, Value: int64(1)},
			{Path: "/a/_", Params: []uint64{0}, Section: SectionNull},
		} {
			_, err := Compose([]Attr{e, member})
			assert.Error(t, err, "%v then %v", e, member)
			_, err = Compose([]Attr{member, e})
			assert.Error(t, err, "%v then %v", member, e)
		}
	}
}

// An index is an entry, not an allocation of its size: a large one is a
// missing element, and elements compose in any order.
func TestComposeLargeIndex(t *testing.T) {
	_, err := Compose([]Attr{{Path: "/_", Params: []uint64{1 << 40}, Section: SectionNull}})
	require.Error(t, err)
	idx, ok := eh.LookupFact[uint64](err, "index")
	assert.True(t, ok)
	assert.Equal(t, uint64(0), idx, "the first missing index")
	doc, err := Compose([]Attr{
		{Path: "/_", Params: []uint64{1}, Section: SectionNull},
		{Path: "/_", Params: []uint64{0}, Section: SectionBool, Value: true},
	})
	require.NoError(t, err)
	assert.Equal(t, `[true,null]`, string(doc))
}

// genOptions draws the options Walk and Explode share, other than a limit.
func genOptions(t *rapid.T) Options {
	opts := Options{Plain: rapid.Bool().Draw(t, "plain")}
	if rapid.Bool().Draw(t, "symbol") {
		opts.Symbol = func(path string) bool { return strings.Contains(path, "a") }
	}
	return opts
}

// Walk and Explode agree on every document: the steps spell the path and
// the parameters, a number kept as text carries the suffix, and the
// section and value are the same.
func TestWalkAgreesWithExplodeProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		doc := []byte(genValue(t, 3))
		opts := genOptions(t)
		attrs, err := Explode(doc, opts)
		if err != nil {
			t.Fatalf("explode %q: %v", doc, err)
		}
		var walked []Attr
		for leaf, werr := range Walk(doc, opts) {
			if werr != nil {
				t.Fatalf("walk %q: %v", doc, werr)
			}
			path, params := PathOf(leaf.Steps)
			if leaf.Raw != "" && leaf.Section == SectionString {
				path += NumberSuffix
			}
			walked = append(walked, Attr{Path: path, Params: params, Section: leaf.Section, Value: leaf.Value})
		}
		if !assert.ObjectsAreEqual(attrs, walked) {
			t.Fatalf("%q: explode %+v, walk %+v", doc, attrs, walked)
		}
	})
}

func countOf(steps []string, step string) (n int) {
	for _, s := range steps {
		if s == step {
			n++
		}
	}
	return
}

// longestArray is the most elements of any array in a document's
// attributes.
func longestArray(attrs []Attr) (n uint64) {
	for _, a := range attrs {
		for _, p := range a.Params {
			n = max(n, p+1)
		}
	}
	return
}

// The limit is exact: the longest array of a document passes a limit of
// its own length and is refused one below it.
func TestMaxArrayLenProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		doc := []byte(genValue(t, 3))
		attrs, err := Explode(doc, Options{})
		if err != nil {
			t.Fatalf("explode %q: %v", doc, err)
		}
		longest := longestArray(attrs)
		if longest == 0 {
			return
		}
		limited, err := Explode(doc, Options{MaxArrayLen: longest})
		if err != nil || !assert.ObjectsAreEqual(attrs, limited) {
			t.Fatalf("%q at its own limit %d: %v", doc, longest, err)
		}
		if longest > 1 {
			if _, err = Explode(doc, Options{MaxArrayLen: longest - 1}); !errors.Is(err, ErrArrayTooLong) {
				t.Fatalf("%q below its limit %d: %v", doc, longest, err)
			}
		}
	})
}

// Compose does not depend on attribute order, and an empty container
// added above any attribute is refused wherever it is inserted.
func TestComposeOrderFreeProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		doc := genValue(t, 3)
		attrs, err := Explode([]byte(doc), Options{})
		if err != nil {
			t.Fatalf("explode %q: %v", doc, err)
		}
		want, err := Canonical([]byte(doc))
		if err != nil {
			t.Fatalf("canonical %q: %v", doc, err)
		}
		shuffled := rapid.Permutation(attrs).Draw(t, "shuffled")
		got, err := Compose(shuffled)
		if err != nil || string(got) != string(want) {
			t.Fatalf("%q shuffled composed as %q (%v), canonical %q", doc, got, err, want)
		}
		a := rapid.SampledFrom(attrs).Draw(t, "below")
		steps := strings.Split(strings.TrimSuffix(a.Path, NumberSuffix), "/")[1:]
		if len(steps) == 0 {
			return
		}
		depth := rapid.IntRange(0, len(steps)-1).Draw(t, "depth")
		prefix := "/" + strings.Join(steps[:depth], "/")
		if depth == 0 {
			prefix = ""
		}
		params := a.Params[:countOf(steps[:depth], Placeholder)]
		empty := Attr{Path: prefix, Params: params, Section: rapid.SampledFrom([]SectionE{SectionEmptyObject, SectionEmptyArray}).Draw(t, "empty")}
		at := rapid.IntRange(0, len(shuffled)).Draw(t, "at")
		withEmpty := slices.Insert(slices.Clone(shuffled), at, empty)
		if _, err = Compose(withEmpty); err == nil {
			t.Fatalf("%q: an empty container at %q above %q composed", doc, prefix, a.Path)
		}
	})
}
