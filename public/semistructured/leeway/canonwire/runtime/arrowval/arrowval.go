// Package arrowval encodes Arrow scalar elements into leeway's canonical CBOR
// representation, shared between canonform (ADR-0201 quotient, with float and
// IPv4-mapped reductions) and canonwire/streamenc (ADR-0210 lossless wire,
// without reductions).
package arrowval

import (
	"math"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonwire/runtime"
	"github.com/stergiotis/boxer/public/semistructured/leeway/ddl/clickhouse/arrowbridge"
)

// ScalarOpts parameterises the two differences between ADR-0201 (canonform)
// and ADR-0210 (canonwire): numeric reduction of floats and IPv4-mapped IPv6
// reduction.
type ScalarOpts struct {
	// ReduceFloat applies dCBOR §2.5 numeric reduction and shortest float
	// width (ADR-0201). When false, floats keep their Arrow width (ADR-0210).
	ReduceFloat bool
	// ReduceIPv4Mapped reduces ::ffff:0:0/96 IPv6 addresses/prefixes to IPv4
	// (ADR-0201). When false, IPv6 stays tag 52 (ADR-0210).
	ReduceIPv4Mapped bool
	// Prefix is the error message prefix (e.g. "canonform" or "streamenc").
	Prefix string
	// NullErrDetail overrides the null-refusal message suffix when non-empty.
	NullErrDetail string
}

// ScalarOf returns ct with its scalar modifier (h / m) cleared — the element
// type of a container column.
func ScalarOf(ct canonicaltypes.PrimitiveAstNodeI) canonicaltypes.PrimitiveAstNodeI {
	switch n := ct.(type) {
	case canonicaltypes.MachineNumericTypeAstNode:
		n.ScalarModifier = canonicaltypes.ScalarModifierNone
		return n
	case *canonicaltypes.MachineNumericTypeAstNode:
		m := *n
		m.ScalarModifier = canonicaltypes.ScalarModifierNone
		return m
	case canonicaltypes.StringAstNode:
		n.ScalarModifier = canonicaltypes.ScalarModifierNone
		return n
	case *canonicaltypes.StringAstNode:
		m := *n
		m.ScalarModifier = canonicaltypes.ScalarModifierNone
		return m
	case canonicaltypes.TemporalTypeAstNode:
		n.ScalarModifier = canonicaltypes.ScalarModifierNone
		return n
	case *canonicaltypes.TemporalTypeAstNode:
		m := *n
		m.ScalarModifier = canonicaltypes.ScalarModifierNone
		return m
	case canonicaltypes.NetworkTypeAstNode:
		n.ScalarModifier = canonicaltypes.ScalarModifierNone
		return n
	case *canonicaltypes.NetworkTypeAstNode:
		m := *n
		m.ScalarModifier = canonicaltypes.ScalarModifierNone
		return m
	}
	return ct
}

// WriteFloatReduced writes a floating-point value in dCBOR §2.5 reduced shape
// (ADR-0201 SD3).
func WriteFloatReduced(cw *runtime.CborWriter, f float64) {
	if cw.Err() != nil {
		return
	}
	if !math.IsInf(f, 0) && !math.IsNaN(f) && f == math.Trunc(f) {
		switch {
		case f >= 0 && f < 18446744073709551616.0: // < 2^64 -> fits uint64 exactly
			cw.WriteUint(uint64(f))
			return
		case f < 0 && f >= -9223372036854775808.0: // >= -2^63 -> fits int64 exactly
			cw.WriteInt(int64(f))
			return
		}
	}
	cw.WriteFloatShortest(f)
}

// WriteScalar writes element i of arr into cw as the canonical CBOR encoding of
// ct under opts. An Arrow null is refused: leeway has no null — absence is
// non-persistence.
func WriteScalar(cw *runtime.CborWriter, arr arrow.Array, i int, ct canonicaltypes.PrimitiveAstNodeI, opts ScalarOpts) (err error) {
	p := opts.Prefix
	if p == "" {
		p = "arrowval"
	}
	if arr.IsNull(i) {
		detail := opts.NullErrDetail
		if detail == "" {
			detail = "null values are not part of the form"
		}
		return eb.Build().Stringer("canonicalType", ct).Stringer("arrowType", arr.DataType()).Errorf("%s: %s", p, detail)
	}
	switch n := ct.(type) {
	case canonicaltypes.MachineNumericTypeAstNode:
		return writeMachineNumeric(cw, arr, i, n, opts, p)
	case *canonicaltypes.MachineNumericTypeAstNode:
		return writeMachineNumeric(cw, arr, i, *n, opts, p)
	case canonicaltypes.StringAstNode:
		return writeStringLike(cw, arr, i, n, p)
	case *canonicaltypes.StringAstNode:
		return writeStringLike(cw, arr, i, *n, p)
	case canonicaltypes.TemporalTypeAstNode:
		return writeTemporal(cw, arr, i, n, p)
	case *canonicaltypes.TemporalTypeAstNode:
		return writeTemporal(cw, arr, i, *n, p)
	case canonicaltypes.NetworkTypeAstNode:
		return writeNetwork(cw, arr, i, n, opts, p)
	case *canonicaltypes.NetworkTypeAstNode:
		return writeNetwork(cw, arr, i, *n, opts, p)
	}
	return eb.Build().Stringer("canonicalType", ct).Errorf("%s: unsupported canonical type", p)
}

func writeMachineNumeric(cw *runtime.CborWriter, arr arrow.Array, i int, ct canonicaltypes.MachineNumericTypeAstNode, opts ScalarOpts, p string) (err error) {
	switch ct.Width {
	case 8, 16, 32, 64:
	default:
		return eb.Build().Stringer("canonicalType", ct).Errorf("%s: numeric width not supported", p)
	}
	switch a := arr.(type) {
	case *array.Uint8:
		cw.WriteUint(uint64(a.Value(i)))
	case *array.Uint16:
		cw.WriteUint(uint64(a.Value(i)))
	case *array.Uint32:
		cw.WriteUint(uint64(a.Value(i)))
	case *array.Uint64:
		cw.WriteUint(a.Value(i))
	case *array.Int8:
		cw.WriteInt(int64(a.Value(i)))
	case *array.Int16:
		cw.WriteInt(int64(a.Value(i)))
	case *array.Int32:
		cw.WriteInt(int64(a.Value(i)))
	case *array.Int64:
		cw.WriteInt(a.Value(i))
	case *array.Float16:
		if opts.ReduceFloat {
			WriteFloatReduced(cw, float64(a.Value(i).Float32()))
		} else {
			cw.WriteF32(a.Value(i).Float32())
		}
	case *array.Float32:
		if opts.ReduceFloat {
			WriteFloatReduced(cw, float64(a.Value(i)))
		} else {
			cw.WriteF32(a.Value(i))
		}
	case *array.Float64:
		if opts.ReduceFloat {
			WriteFloatReduced(cw, a.Value(i))
		} else {
			cw.WriteF64(a.Value(i))
		}
	default:
		return eb.Build().Stringer("canonicalType", ct).Stringer("arrowType", arr.DataType()).Errorf("%s: Arrow array type not supported for a machine-numeric column", p)
	}
	return
}

func writeStringLike(cw *runtime.CborWriter, arr arrow.Array, i int, ct canonicaltypes.StringAstNode, p string) (err error) {
	switch ct.BaseType {
	case canonicaltypes.BaseTypeStringBool:
		if ct.WidthModifier != canonicaltypes.WidthModifierNone {
			return eb.Build().Stringer("canonicalType", ct).Errorf("%s: bit strings not supported", p)
		}
		v, ok := arrowbridge.ReadBool(arr, i)
		if !ok {
			return eb.Build().Stringer("canonicalType", ct).Stringer("arrowType", arr.DataType()).Errorf("%s: Arrow array type not supported for a bool column", p)
		}
		cw.WriteBool(v)
	case canonicaltypes.BaseTypeStringUtf8:
		b, ok := arrowbridge.ReadBytes(arr, i)
		if !ok {
			return eb.Build().Stringer("canonicalType", ct).Stringer("arrowType", arr.DataType()).Errorf("%s: Arrow array type not supported for a text column", p)
		}
		cw.WriteText(b)
	case canonicaltypes.BaseTypeStringBytes:
		b, ok := arrowbridge.ReadBytes(arr, i)
		if !ok {
			return eb.Build().Stringer("canonicalType", ct).Stringer("arrowType", arr.DataType()).Errorf("%s: Arrow array type not supported for a bytes column", p)
		}
		cw.WriteBytes(b)
	default:
		return eb.Build().Stringer("canonicalType", ct).Errorf("%s: unsupported string-like base type", p)
	}
	return
}

func writeTemporal(cw *runtime.CborWriter, arr arrow.Array, i int, ct canonicaltypes.TemporalTypeAstNode, p string) (err error) {
	if ct.BaseType != canonicaltypes.BaseTypeTemporalUtcDatetime {
		return eb.Build().Stringer("canonicalType", ct).Errorf("%s: temporal base type not supported", p)
	}
	secs, nanos, err := arrowbridge.ReadTimestampParts(arr, i, uint16(ct.Width))
	if err != nil {
		return eb.Build().Stringer("canonicalType", ct).Errorf("%s: %w", p, err)
	}
	cw.WriteTemporalParts(secs, nanos)
	return
}

const ipv4MappedPrefixLen = 96

func isIPv4Mapped(addr []byte) bool {
	if len(addr) != 16 {
		return false
	}
	for _, b := range addr[:10] {
		if b != 0 {
			return false
		}
	}
	return addr[10] == 0xff && addr[11] == 0xff
}

func writeNetwork(cw *runtime.CborWriter, arr arrow.Array, i int, ct canonicaltypes.NetworkTypeAstNode, opts ScalarOpts, p string) (err error) {
	var addr [17]byte
	n, err := arrowbridge.ReadNetworkPacked(arr, i, ct, &addr)
	if err != nil {
		return eb.Build().Stringer("canonicalType", ct).Errorf("%s: %w", p, err)
	}
	addrLen := n
	prefix := -1
	if ct.CIDRModifier == canonicaltypes.CIDRModifierVariable {
		addrLen = n - 1
		prefix = int(addr[addrLen])
	}
	tag := runtime.TagIPv4
	if ct.BaseType == canonicaltypes.BaseTypeNetworkIPv6 {
		tag = runtime.TagIPv6
		if opts.ReduceIPv4Mapped && addrLen == 16 && isIPv4Mapped(addr[:16]) && (prefix < 0 || prefix >= ipv4MappedPrefixLen) {
			copy(addr[:4], addr[12:16])
			addrLen = 4
			tag = runtime.TagIPv4
			if prefix >= 0 {
				prefix -= ipv4MappedPrefixLen
			}
		}
	}
	cw.Tag(tag)
	if prefix < 0 {
		cw.WriteBytes(addr[:addrLen])
		return
	}
	cw.WritePrefixContent(addr[:addrLen], prefix)
	return
}
