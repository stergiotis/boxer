// Package jsonshred turns a JSON document into leeway's semi-structured
// attributes and back: each leaf is a (path, parameters, value) triple in
// the section of its canonical type, as the leeway-advanced skill's JSON
// mapping describes, and Compose rebuilds the document from the triples
// (plan002 B1).
//
// # The path grammar
//
// A path is a JSON Pointer (RFC 6901): "/" before each step, "~0" for a
// "~" and "~1" for a "/" in an object key. An array step is the
// placeholder "_", and its index is the next of the attribute's
// parameters, in order, so every element of an array shares one path and
// the path stays low-cardinality. A key that is "_" itself is spelled
// "~2", so it never reads as the placeholder. A number kept as its lexical
// form — neither an integer within int64 nor a number a float64 holds at
// its shortest text — carries "~n" at the end of its path. The root is the empty path.
//
// Walk yields the same leaves as Explode with the steps unescaped and a
// number's own text, for a reader with a path grammar or a number
// spelling of its own; PathOf spells the steps back as a path.
//
// # Fidelity
//
// The lossless mode (the zero Options) keeps null, {} and [] as attributes
// of value-less sections, so Compose(Explode(x)) is Canonical(x) byte for
// byte. Canonical is the document with object keys sorted, insignificant
// whitespace dropped, a number whose value is an integer within int64
// written plainly however the document spelled it, other numbers as the
// shortest form that reads back as the same float64 — plain decimal in
// [1e-6, 1e21), an exponent outside, as RFC 8785 does — or as their own
// text when no float64 is that number, and strings as jsontext quotes
// them. Key order is not preserved, and a duplicate key is refused. The
// plain mode drops null, {} and [], under the quotient "absent, null and
// empty are one". Low cardinality is never inferred from the data: a
// string goes to the symbol section only when Options.Symbol says so for
// its path.
package jsonshred

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"io"
	"iter"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// SectionE is the facts section an attribute's value belongs to; String is
// the section's name.
type SectionE uint8

const (
	SectionString SectionE = iota + 1
	SectionSymbol
	SectionI64
	SectionF64
	SectionBool
	SectionNull
	SectionEmptyObject
	SectionEmptyArray
)

var sectionNames = map[SectionE]string{
	SectionString: "stringArray", SectionSymbol: "symbol", SectionI64: "i64Array", SectionF64: "f64Array",
	SectionBool: "bool", SectionNull: "null", SectionEmptyObject: "emptyObject", SectionEmptyArray: "emptyArray",
}

func (inst SectionE) String() string {
	if n, ok := sectionNames[inst]; ok {
		return n
	}
	return "unknown"
}

// Valueless reports whether the section carries no value: null, {} or [].
func (inst SectionE) Valueless() bool {
	return inst == SectionNull || inst == SectionEmptyObject || inst == SectionEmptyArray
}

// Attr is one leaf: its path, the array indices along it, the section of
// its value, and the value — a string for the string and symbol sections
// (the lexical form under a "~n" path), an int64, a float64, a bool, or nil
// for a value-less section.
type Attr struct {
	Path    string
	Params  []uint64
	Section SectionE
	Value   any
}

// Options parameterise Explode and Walk. The zero value is the lossless
// mode with no symbol hint and no array limit.
type Options struct {
	// Plain drops null, {} and [] (the quotient "absent, null and empty
	// are one").
	Plain bool
	// Symbol says which string paths are low-cardinality, from a schema's
	// enum; nil sends every string to the string section.
	Symbol func(path string) bool
	// MaxArrayLen refuses an array of more elements with ErrArrayTooLong,
	// before the first element past it is read; zero is no limit.
	MaxArrayLen uint64
}

// ErrArrayTooLong reports an array of more elements than
// Options.MaxArrayLen.
var ErrArrayTooLong = errors.New("an array longer than the limit")

// NumberSuffix ends the path of a number kept as its lexical form.
const NumberSuffix = "~n"

// Placeholder is the path step of an array element.
const Placeholder = "_"

// EscapeKey spells an object key as a path step.
func EscapeKey(k string) string {
	if k == Placeholder {
		return "~2"
	}
	return strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
}

// UnescapeKey reads a path step back as the object key it spells.
func UnescapeKey(step string) string {
	if step == "~2" {
		return Placeholder
	}
	return strings.ReplaceAll(strings.ReplaceAll(step, "~1", "/"), "~0", "~")
}

// Step is one step from a value to its child: the object key Key, or, when
// Array is set, the array index Index.
type Step struct {
	Key   string
	Index uint64
	Array bool
}

// Leaf is one leaf of a document: the steps from the root to it, the
// section and the value as Attr holds them, and for a number the text the
// document spells it with. Raw is empty for anything but a number; a number
// kept as its lexical form is the string section with Value and Raw both
// that text.
type Leaf struct {
	Steps   []Step
	Section SectionE
	Value   any
	Raw     string
}

// PathOf spells steps as an attribute's path and parameters, without the
// suffix of a number kept as its lexical form. Params is nil when no step
// is an array step.
func PathOf(steps []Step) (path string, params []uint64) {
	n := 0
	for _, s := range steps {
		if s.Array {
			n++
		}
	}
	if n > 0 {
		params = make([]uint64, 0, n)
		for _, s := range steps {
			if s.Array {
				params = append(params, s.Index)
			}
		}
	}
	return string(appendPath(nil, steps)), params
}

func appendPath(dst []byte, steps []Step) []byte {
	for _, s := range steps {
		dst = append(dst, '/')
		if s.Array {
			dst = append(dst, Placeholder...)
		} else {
			dst = append(dst, EscapeKey(s.Key)...)
		}
	}
	return dst
}

// pointerOf spells steps as an RFC 6901 pointer with the indices written
// out, to name a place in the document in an error.
func pointerOf(steps []Step) string {
	var b strings.Builder
	for _, s := range steps {
		b.WriteByte('/')
		if s.Array {
			b.WriteString(strconv.FormatUint(s.Index, 10))
		} else {
			b.WriteString(strings.ReplaceAll(strings.ReplaceAll(s.Key, "~", "~0"), "/", "~1"))
		}
	}
	return b.String()
}

// Explode reads doc into its attributes, in document order. Invalid JSON,
// a duplicate key, trailing data and an array past opts.MaxArrayLen are
// refused.
func Explode(doc []byte, opts Options) (attrs []Attr, err error) {
	w := walker{opts: opts}
	err = w.run(doc, func(leaf Leaf) bool {
		path, params := PathOf(leaf.Steps)
		switch {
		case leaf.Section == SectionString && leaf.Raw != "":
			path += NumberSuffix
		case leaf.Section == SectionString && opts.Symbol != nil && opts.Symbol(path):
			leaf.Section = SectionSymbol
		}
		attrs = append(attrs, Attr{Path: path, Params: params, Section: leaf.Section, Value: leaf.Value})
		return true
	})
	if err != nil {
		return nil, err
	}
	return attrs, nil
}

// Walk yields the leaves of doc in document order, as Explode reads them,
// with the steps to each leaf in place of its escaped path. Leaf.Steps is
// reused once the loop body returns; clone it to keep it. A string is the
// symbol section when opts.Symbol says so for its path. Invalid JSON, a
// duplicate key, trailing data and an array past opts.MaxArrayLen end the
// sequence with the error, after the leaves read before it; a consumer that
// must not act on part of a document collects the leaves first. Breaking
// out of the loop stops the reading.
func Walk(doc []byte, opts Options) iter.Seq2[Leaf, error] {
	return func(yield func(Leaf, error) bool) {
		w := walker{opts: opts, symbol: opts.Symbol}
		if err := w.run(doc, func(leaf Leaf) bool { return yield(leaf, nil) }); err != nil {
			yield(Leaf{}, err)
		}
	}
}

// errStop ends a walk whose consumer stopped asking for leaves.
var errStop = errors.New("stopped")

// walker reads one document into leaves. symbol, when set, classifies a
// string by its path; Explode applies opts.Symbol itself on the path it
// builds anyway.
type walker struct {
	opts   Options
	symbol func(path string) bool
	yield  func(Leaf) bool
	steps  []Step
	path   []byte
}

func (inst *walker) run(doc []byte, yield func(Leaf) bool) (err error) {
	inst.yield = yield
	dec := jsontext.NewDecoder(bytes.NewReader(doc))
	err = inst.value(dec)
	if errors.Is(err, errStop) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, terr := dec.ReadToken(); terr != io.EOF {
		return eh.Errorf("jsonshred: trailing data after the document")
	}
	return nil
}

func (inst *walker) emit(leaf Leaf) error {
	if inst.opts.Plain && leaf.Section.Valueless() {
		return nil
	}
	leaf.Steps = inst.steps
	if !inst.yield(leaf) {
		return errStop
	}
	return nil
}

func (inst *walker) value(dec *jsontext.Decoder) (err error) {
	switch dec.PeekKind() {
	case '{':
		if _, err = dec.ReadToken(); err != nil {
			return eh.Errorf("jsonshred: %w", err)
		}
		empty := true
		for dec.PeekKind() != '}' {
			tok, terr := dec.ReadToken()
			if terr != nil {
				return eh.Errorf("jsonshred: %w", terr)
			}
			empty = false
			inst.steps = append(inst.steps, Step{Key: tok.String()})
			if err = inst.value(dec); err != nil {
				return
			}
			inst.steps = inst.steps[:len(inst.steps)-1]
		}
		if _, err = dec.ReadToken(); err != nil {
			return eh.Errorf("jsonshred: %w", err)
		}
		if empty {
			return inst.emit(Leaf{Section: SectionEmptyObject})
		}
	case '[':
		if _, err = dec.ReadToken(); err != nil {
			return eh.Errorf("jsonshred: %w", err)
		}
		var i uint64
		for dec.PeekKind() != ']' {
			inst.steps = append(inst.steps, Step{Index: i, Array: true})
			if inst.opts.MaxArrayLen > 0 && i >= inst.opts.MaxArrayLen {
				return eb.Build().Str("pointer", pointerOf(inst.steps)).Uint64("maxArrayLen", inst.opts.MaxArrayLen).Errorf("refuse an array element: %w", ErrArrayTooLong)
			}
			if err = inst.value(dec); err != nil {
				return
			}
			inst.steps = inst.steps[:len(inst.steps)-1]
			i++
		}
		if _, err = dec.ReadToken(); err != nil {
			return eh.Errorf("jsonshred: %w", err)
		}
		if i == 0 {
			return inst.emit(Leaf{Section: SectionEmptyArray})
		}
	case 'n':
		if _, err = dec.ReadToken(); err != nil {
			return eh.Errorf("jsonshred: %w", err)
		}
		return inst.emit(Leaf{Section: SectionNull})
	case 't', 'f':
		tok, terr := dec.ReadToken()
		if terr != nil {
			return eh.Errorf("jsonshred: %w", terr)
		}
		return inst.emit(Leaf{Section: SectionBool, Value: tok.Bool()})
	case '"':
		tok, terr := dec.ReadToken()
		if terr != nil {
			return eh.Errorf("jsonshred: %w", terr)
		}
		sec := SectionString
		if inst.symbol != nil {
			inst.path = appendPath(inst.path[:0], inst.steps)
			if inst.symbol(string(inst.path)) {
				sec = SectionSymbol
			}
		}
		return inst.emit(Leaf{Section: sec, Value: tok.String()})
	case '0':
		raw, verr := dec.ReadValue()
		if verr != nil {
			return eh.Errorf("jsonshred: %w", verr)
		}
		text := string(raw)
		sec, v := Number(text)
		return inst.emit(Leaf{Section: sec, Value: v, Raw: text})
	default:
		// The decoder's own error names what is wrong with the input.
		if _, err = dec.ReadToken(); err != nil {
			return eh.Errorf("jsonshred: %w", err)
		}
		return eh.Errorf("jsonshred: unexpected token")
	}
	return
}

// Number classifies a JSON number by its value, not its spelling: an
// integer within int64 is SectionI64 however it is written (`1e6`,
// `1000000.0` and `9.223372036854775807e18` included); another number that
// a float64 holds exactly, at the shortest text that reads back as it, is
// SectionF64; anything else keeps its text, SectionString. So one value has
// one section and one canonical spelling. Negative zero stays a float64,
// whose sign the canonical form keeps. A number whose exponent is beyond
// ±maxExactExponent keeps its text: the exact test would build a power of
// ten that large.
func Number(raw string) (sec SectionE, v any) {
	if !strings.ContainsAny(raw, ".eE") {
		if i, err := strconv.ParseInt(raw, 10, 64); err == nil {
			if i == 0 && strings.HasPrefix(raw, "-") {
				return SectionF64, math.Copysign(0, -1)
			}
			return SectionI64, i
		}
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return SectionString, raw
	}
	want, ok := exactRat(raw)
	if !ok {
		return SectionString, raw
	}
	if want.IsInt() && want.Num().IsInt64() && !(f == 0 && math.Signbit(f)) {
		return SectionI64, want.Num().Int64()
	}
	got, ok := new(big.Rat).SetString(FormatFloat(f))
	if !ok || want.Cmp(got) != 0 {
		return SectionString, raw
	}
	return SectionF64, f
}

// maxExactExponent bounds the decimal exponent Number tests exactly. A
// float64 spans about 1e-324 to 1e308, so a number beyond the bound is not
// one a float64 holds, and its text is kept either way.
const maxExactExponent = 400

// exactRat is raw as an exact rational, or false when it is not a number or
// its exponent is beyond ±maxExactExponent.
func exactRat(raw string) (r *big.Rat, ok bool) {
	if i := strings.IndexAny(raw, "eE"); i >= 0 {
		exp, err := strconv.ParseInt(raw[i+1:], 10, 32)
		if err != nil || exp > maxExactExponent || exp < -maxExactExponent {
			return nil, false
		}
	}
	return new(big.Rat).SetString(raw)
}

// FormatFloat is a float64 as Compose and Canonical write it: the shortest
// text that reads back as the same float64, in plain decimal for a
// magnitude in [1e-6, 1e21) and with an exponent outside it, the ranges
// RFC 8785 (the ECMAScript number form) uses. Zero is plain.
func FormatFloat(f float64) string {
	if a := math.Abs(f); a == 0 || (a >= 1e-6 && a < 1e21) {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// node is one value of the document Compose rebuilds.
type node struct {
	object map[string]*node
	// array holds the elements by index, so an index from an attribute
	// costs one entry however large it is; write wants 0..len-1.
	array map[uint64]*node
	leaf  []byte
	// isObject and isArray mark a container that holds no child.
	isObject, isArray bool
}

// Compose rebuilds the canonical document from attributes, in any order.
// An attribute whose path does not fit the others — a leaf where a
// container is, a member of a container another attribute says is empty,
// an array with a missing index, parameters that do not match the
// placeholders — is refused.
func Compose(attrs []Attr) (doc []byte, err error) {
	var root *node
	for _, a := range attrs {
		if err = place(&root, a); err != nil {
			return nil, eb.Build().Str("path", a.Path).Errorf("jsonshred: %w", err)
		}
	}
	if root == nil {
		return nil, eh.Errorf("jsonshred: no attributes to compose")
	}
	return write(nil, root)
}

func place(root **node, a Attr) (err error) {
	path := a.Path
	numberText := strings.HasSuffix(path, NumberSuffix)
	if numberText {
		path = strings.TrimSuffix(path, NumberSuffix)
	}
	leaf, err := leafOf(a, numberText)
	if err != nil {
		return
	}
	var steps []string
	if path != "" {
		if !strings.HasPrefix(path, "/") {
			return eh.Errorf("a path starts with /")
		}
		steps = strings.Split(path[1:], "/")
	}
	if *root == nil {
		*root = &node{}
	}
	n, params := *root, a.Params
	for _, step := range steps {
		if n.leaf != nil || n.isObject || n.isArray {
			return eh.Errorf("a member of a value or of an empty container")
		}
		if step == Placeholder {
			if n.object != nil {
				return eh.Errorf("an array where an object is")
			}
			if len(params) == 0 {
				return eh.Errorf("fewer parameters than array steps")
			}
			idx := params[0]
			params = params[1:]
			if n.array == nil {
				n.array = make(map[uint64]*node)
			}
			c := n.array[idx]
			if c == nil {
				c = &node{}
				n.array[idx] = c
			}
			n = c
			continue
		}
		if n.array != nil {
			return eh.Errorf("an object where an array is")
		}
		if n.object == nil {
			n.object = make(map[string]*node)
		}
		key := UnescapeKey(step)
		if n.object[key] == nil {
			n.object[key] = &node{}
		}
		n = n.object[key]
	}
	if len(params) != 0 {
		return eh.Errorf("more parameters than array steps")
	}
	if n.leaf != nil || n.object != nil || n.array != nil || n.isObject || n.isArray {
		return eh.Errorf("two attributes at one place")
	}
	switch a.Section {
	case SectionEmptyObject:
		n.isObject = true
	case SectionEmptyArray:
		n.isArray = true
	default:
		n.leaf = leaf
	}
	return
}

func leafOf(a Attr, numberText bool) (leaf []byte, err error) {
	bad := func() ([]byte, error) {
		return nil, eb.Build().Stringer("section", a.Section).Errorf("a value of the wrong type for its section")
	}
	switch a.Section {
	case SectionString, SectionSymbol:
		s, ok := a.Value.(string)
		if !ok {
			return bad()
		}
		if numberText {
			if !jsontext.Value(s).IsValid() || jsontext.Value(s).Kind() != '0' {
				return nil, eh.Errorf("a ~n path whose value is not a number")
			}
			return []byte(s), nil
		}
		return jsontext.AppendQuote(nil, s)
	case SectionI64:
		i, ok := a.Value.(int64)
		if !ok {
			return bad()
		}
		return strconv.AppendInt(nil, i, 10), nil
	case SectionF64:
		f, ok := a.Value.(float64)
		if !ok {
			return bad()
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, eh.Errorf("non-finite float64 cannot be represented in JSON")
		}
		return []byte(FormatFloat(f)), nil
	case SectionBool:
		b, ok := a.Value.(bool)
		if !ok {
			return bad()
		}
		return strconv.AppendBool(nil, b), nil
	case SectionNull:
		return []byte("null"), nil
	case SectionEmptyObject, SectionEmptyArray:
		return nil, nil
	}
	return nil, eb.Build().Stringer("section", a.Section).Errorf("an unknown section")
}

func write(dst []byte, n *node) (out []byte, err error) {
	switch {
	case n.leaf != nil:
		return append(dst, n.leaf...), nil
	case n.object != nil || n.isObject:
		keys := make([]string, 0, len(n.object))
		for k := range n.object {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		dst = append(dst, '{')
		for i, k := range keys {
			if i > 0 {
				dst = append(dst, ',')
			}
			if dst, err = jsontext.AppendQuote(dst, k); err != nil {
				return
			}
			dst = append(dst, ':')
			if dst, err = write(dst, n.object[k]); err != nil {
				return
			}
		}
		return append(dst, '}'), nil
	case n.array != nil || n.isArray:
		dst = append(dst, '[')
		for i := range uint64(len(n.array)) {
			c := n.array[i]
			if c == nil {
				return nil, eb.Build().Uint64("index", i).Errorf("jsonshred: an array element is missing")
			}
			if i > 0 {
				dst = append(dst, ',')
			}
			if dst, err = write(dst, c); err != nil {
				return
			}
		}
		return append(dst, ']'), nil
	}
	return nil, eh.Errorf("jsonshred: an empty node")
}

// Canonical is the canonical form of doc that Compose(Explode(doc)) yields
// in the lossless mode, computed without the attributes: the reference the
// round-trip tests hold Compose to.
func Canonical(doc []byte) (out []byte, err error) {
	dec := jsontext.NewDecoder(bytes.NewReader(doc))
	n, err := canonicalValue(dec)
	if err != nil {
		return
	}
	if _, terr := dec.ReadToken(); terr != io.EOF {
		return nil, eh.Errorf("jsonshred: trailing data after the document")
	}
	return write(nil, n)
}

func canonicalValue(dec *jsontext.Decoder) (n *node, err error) {
	switch dec.PeekKind() {
	case '{':
		if _, err = dec.ReadToken(); err != nil {
			return nil, eh.Errorf("jsonshred: %w", err)
		}
		n = &node{isObject: true, object: make(map[string]*node)}
		for dec.PeekKind() != '}' {
			tok, terr := dec.ReadToken()
			if terr != nil {
				return nil, eh.Errorf("jsonshred: %w", terr)
			}
			if n.object[tok.String()], err = canonicalValue(dec); err != nil {
				return
			}
		}
		_, err = dec.ReadToken()
	case '[':
		if _, err = dec.ReadToken(); err != nil {
			return nil, eh.Errorf("jsonshred: %w", err)
		}
		n = &node{isArray: true, array: make(map[uint64]*node)}
		for dec.PeekKind() != ']' {
			c, cerr := canonicalValue(dec)
			if cerr != nil {
				return nil, cerr
			}
			n.array[uint64(len(n.array))] = c
		}
		_, err = dec.ReadToken()
	case '0':
		raw, verr := dec.ReadValue()
		if verr != nil {
			return nil, eh.Errorf("jsonshred: %w", verr)
		}
		sec, v := Number(string(raw))
		var leaf []byte
		switch sec {
		case SectionI64:
			leaf = strconv.AppendInt(nil, v.(int64), 10)
		case SectionF64:
			leaf = []byte(FormatFloat(v.(float64)))
		default:
			leaf = []byte(v.(string))
		}
		n = &node{leaf: leaf}
	case '"':
		tok, terr := dec.ReadToken()
		if terr != nil {
			return nil, eh.Errorf("jsonshred: %w", terr)
		}
		leaf, qerr := jsontext.AppendQuote(nil, tok.String())
		if qerr != nil {
			return nil, eh.Errorf("jsonshred: %w", qerr)
		}
		n = &node{leaf: leaf}
	default:
		tok, terr := dec.ReadToken()
		if terr != nil {
			return nil, eh.Errorf("jsonshred: %w", terr)
		}
		n = &node{leaf: []byte(tok.String())}
	}
	if err != nil {
		err = eh.Errorf("jsonshred: %w", err)
	}
	return
}
