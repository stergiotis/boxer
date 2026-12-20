// Package arrowbridge centralises the ClickHouse-over-Arrow wire
// representation quirks shared by leeway's streaming encoders and readers:
//
//   - Bool arriving as either *array.Boolean or ClickHouse's *array.Uint8;
//   - String / bytes / fixed-width values across String, LargeString, Binary,
//     LargeBinary, and FixedSizeBinary arrays;
//   - UTC timestamps arriving as *array.Timestamp (any Arrow unit), ClickHouse
//     DateTime (*array.Uint32 seconds), or raw epoch *array.Int64;
//   - IPv4 addresses arriving as ClickHouse's big-endian *array.Uint32 or as
//     packed bytes in a binary/string array.
package arrowbridge

import (
	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/unsafeperf"
)

// IsCompatibleWireType reports whether actual is an acceptable Arrow wire type
// for a column expected to carry expected (handling ClickHouse's String/Binary
// wire interchangeability).
func IsCompatibleWireType(expected, actual arrow.Type) bool {
	if actual == expected {
		return true
	}
	return expected == arrow.BINARY && actual == arrow.STRING
}

// ReadBool reads element i of a boolean Arrow column, accepting both standard
// *array.Boolean and ClickHouse's *array.Uint8 wire encoding.
func ReadBool(arr arrow.Array, i int) (v bool, ok bool) {
	switch a := arr.(type) {
	case *array.Boolean:
		return a.Value(i), true
	case *array.Uint8:
		return a.Value(i) != 0, true
	default:
		return false, false
	}
}

// ReadBytes returns the raw bytes of element i of a string- or binary-like
// Arrow array without copying.
func ReadBytes(arr arrow.Array, i int) (b []byte, ok bool) {
	ok = true
	switch a := arr.(type) {
	case *array.String:
		b = unsafeperf.UnsafeStringToBytes(a.Value(i))
	case *array.LargeString:
		b = unsafeperf.UnsafeStringToBytes(a.Value(i))
	case *array.Binary:
		b = a.Value(i)
	case *array.LargeBinary:
		b = a.Value(i)
	case *array.FixedSizeBinary:
		b = a.Value(i)
	default:
		ok = false
	}
	return
}

// FloorDivMod splits v by d (> 0) into floor quotient and non-negative
// remainder, so pre-epoch instants keep nanoseconds in [0, d).
func FloorDivMod(v int64, d int64) (q int64, r int64) {
	q = v / d
	r = v % d
	if r < 0 {
		q--
		r += d
	}
	return
}

// ReadTimestampParts extracts (Unix seconds, non-negative nanoseconds) from
// element i of a temporal Arrow array. Accepts *array.Timestamp (any unit),
// ClickHouse DateTime (*array.Uint32 seconds), and raw epoch *array.Int64
// (nanoseconds at width 64, seconds otherwise).
func ReadTimestampParts(arr arrow.Array, i int, width uint16) (secs int64, nanos int64, err error) {
	switch a := arr.(type) {
	case *array.Timestamp:
		v := int64(a.Value(i))
		switch a.DataType().(*arrow.TimestampType).Unit {
		case arrow.Second:
			secs = v
		case arrow.Millisecond:
			secs, nanos = FloorDivMod(v, 1_000)
			nanos *= 1_000_000
		case arrow.Microsecond:
			secs, nanos = FloorDivMod(v, 1_000_000)
			nanos *= 1_000
		case arrow.Nanosecond:
			secs, nanos = FloorDivMod(v, 1_000_000_000)
		default:
			err = eb.Build().Stringer("arrowType", arr.DataType()).Errorf("arrowbridge: unknown Arrow timestamp unit")
		}
	case *array.Uint32: // ClickHouse DateTime over Arrow: seconds
		secs = int64(a.Value(i))
	case *array.Int64: // raw epoch integer: nanoseconds at width 64, seconds at width 32
		if width == 64 {
			secs, nanos = FloorDivMod(a.Value(i), 1_000_000_000)
		} else {
			secs = a.Value(i)
		}
	default:
		err = eb.Build().Stringer("arrowType", arr.DataType()).Errorf("arrowbridge: Arrow array type not supported for a temporal column")
	}
	return
}

// ReadNetworkPacked reads element i of a network Arrow array into dst (up to 16
// address bytes plus optional trailing CIDR prefix-length byte) and returns
// the packed byte length n. Handles ClickHouse's big-endian *array.Uint32 IPv4
// encoding as well as packed binary/fixed-size-binary/string columns.
func ReadNetworkPacked(arr arrow.Array, i int, ct canonicaltypes.NetworkTypeAstNode, dst *[17]byte) (n int, err error) {
	switch a := arr.(type) {
	case *array.Uint32: // IPv4 as a big-endian uint32 (ClickHouse IPv4 Arrow type)
		if ct.BaseType != canonicaltypes.BaseTypeNetworkIPv4 || ct.CIDRModifier != canonicaltypes.CIDRModifierNone {
			err = eb.Build().Stringer("canonicalType", ct).Stringer("arrowType", arr.DataType()).Errorf("arrowbridge: uint32 carries only a bare IPv4 address")
			return
		}
		v := a.Value(i)
		dst[0], dst[1], dst[2], dst[3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
		n = 4
	default:
		b, ok := ReadBytes(arr, i)
		if !ok || len(b) != ct.ByteWidth() {
			err = eb.Build().Stringer("canonicalType", ct).Stringer("arrowType", arr.DataType()).Int("len", len(b)).Errorf("arrowbridge: network value is not the packed byte width of its canonical type")
			return
		}
		n = copy(dst[:], b)
	}
	return
}
