package gloss

import (
	"bytes"
	"strings"
	"testing"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/apache/arrow-go/v18/arrow/array"
	"github.com/apache/arrow-go/v18/arrow/float16"
	"github.com/apache/arrow-go/v18/arrow/memory"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestArrowCellRawStringAndBinary(t *testing.T) {
	mem := memory.NewGoAllocator()
	payload := "# Title\n\nbody"

	t.Run("String", func(t *testing.T) {
		b := array.NewStringBuilder(mem)
		defer b.Release()
		b.Append(payload)
		arr := b.NewArray()
		defer arr.Release()
		c := ArrowCell{Arr: arr, Row: 0}
		raw, ok := c.Raw()
		require.True(t, ok)
		assert.Equal(t, payload, raw)
		assert.Equal(t, ValueKindText, c.Kind())
		assert.Equal(t, payload, c.Text())
	})
	t.Run("Binary keeps bytes and is not hex", func(t *testing.T) {
		b := array.NewBinaryBuilder(mem, arrow.BinaryTypes.Binary)
		defer b.Release()
		blob := "\x89PNG\r\n\x1a\n\xff\xfe"
		b.Append([]byte(blob))
		arr := b.NewArray()
		defer arr.Release()
		c := ArrowCell{Arr: arr, Row: 0}
		raw, ok := c.Raw()
		require.True(t, ok)
		assert.Equal(t, blob, raw, "the decoder needs the bytes, not a sanitised rendering")
		assert.NotEqual(t, c.Text(), raw, "Text hex-encodes binary")
		assert.Equal(t, ValueKindBytes, c.Kind())
	})
	t.Run("Dictionary of strings", func(t *testing.T) {
		dt := &arrow.DictionaryType{IndexType: arrow.PrimitiveTypes.Int32, ValueType: arrow.BinaryTypes.String}
		b := array.NewDictionaryBuilder(mem, dt).(*array.BinaryDictionaryBuilder)
		defer b.Release()
		require.NoError(t, b.AppendString("low"))
		arr := b.NewArray()
		defer arr.Release()
		c := ArrowCell{Arr: arr, Row: 0}
		raw, ok := c.Raw()
		require.True(t, ok)
		assert.Equal(t, "low", raw)
		assert.Equal(t, ValueKindText, c.Kind(), "a dictionary reads as its value type")
	})
}

func TestArrowCellNumeric(t *testing.T) {
	mem := memory.NewGoAllocator()
	fb := array.NewFloat64Builder(mem)
	defer fb.Release()
	fb.Append(21.5)
	fb.AppendNull()
	farr := fb.NewArray()
	defer farr.Release()

	c := ArrowCell{Arr: farr, Row: 0}
	v, ok := c.Float64()
	require.True(t, ok)
	assert.Equal(t, 21.5, v)
	assert.Equal(t, ValueKindNumeric, c.Kind())
	_, ok = c.Raw()
	assert.False(t, ok, "a float has no raw bytes; callers fall back to Text")
	assert.Equal(t, "21.5", c.Text())

	null := ArrowCell{Arr: farr, Row: 1}
	assert.True(t, null.IsNull())
	_, ok = null.Float64()
	assert.False(t, ok)
	assert.Equal(t, "", null.Text())

	oob := ArrowCell{Arr: farr, Row: 7}
	assert.True(t, oob.IsNull(), "out of range reads as null")

	ub := array.NewUint64Builder(mem)
	defer ub.Release()
	ub.Append(42)
	ub.Append(1 << 63)
	uarr := ub.NewArray()
	defer uarr.Release()
	i, ok := ArrowCell{Arr: uarr, Row: 0}.Int64()
	require.True(t, ok)
	assert.Equal(t, int64(42), i)
	_, ok = ArrowCell{Arr: uarr, Row: 1}.Int64()
	assert.False(t, ok, "a uint64 past int64 does not wrap")
	f, ok := ArrowCell{Arr: uarr, Row: 1}.Float64()
	require.True(t, ok)
	assert.Equal(t, float64(1<<63), f)
}

func TestTextCell(t *testing.T) {
	c := TextCell{S: "21.5", K: ValueKindNumeric}
	v, ok := c.Float64()
	require.True(t, ok)
	assert.Equal(t, 21.5, v)
	_, ok = c.Int64()
	assert.False(t, ok)
	raw, ok := c.Raw()
	require.True(t, ok)
	assert.Equal(t, "21.5", raw)
	assert.False(t, c.IsNull())

	_, ok = TextCell{S: "abc"}.Float64()
	assert.False(t, ok)
}

func TestKindOfArrow(t *testing.T) {
	assert.Equal(t, ValueKindNumeric, KindOfArrow(arrow.PrimitiveTypes.Float32))
	assert.Equal(t, ValueKindNumeric, KindOfArrow(arrow.PrimitiveTypes.Uint8))
	assert.Equal(t, ValueKindText, KindOfArrow(arrow.BinaryTypes.LargeString))
	assert.Equal(t, ValueKindBytes, KindOfArrow(&arrow.FixedSizeBinaryType{ByteWidth: 16}))
	assert.Equal(t, ValueKindTemporal, KindOfArrow(&arrow.TimestampType{Unit: arrow.Millisecond}))
	assert.Equal(t, ValueKindTemporal, KindOfArrow(arrow.FixedWidthTypes.Date32))
	assert.Equal(t, ValueKindBool, KindOfArrow(arrow.FixedWidthTypes.Boolean))
	assert.Equal(t, ValueKindOther, KindOfArrow(arrow.ListOf(arrow.PrimitiveTypes.Float64)), "a list is applied to its items by the host, not glossed whole")
	assert.Equal(t, ValueKindOther, KindOfArrow(nil))
	assert.Equal(t, ValueKindText, KindOfArrow(&arrow.DictionaryType{IndexType: arrow.PrimitiveTypes.Int32, ValueType: arrow.BinaryTypes.String}))
	assert.Equal(t, ValueKindText, KindOfArrow(arrow.BinaryTypes.StringView))
	assert.Equal(t, ValueKindBytes, KindOfArrow(arrow.BinaryTypes.BinaryView))
	assert.Equal(t, ValueKindNumeric, KindOfArrow(arrow.FixedWidthTypes.Float16))
	assert.Equal(t, ValueKindNumeric, KindOfArrow(&arrow.Decimal32Type{Precision: 7, Scale: 2}))
	assert.Equal(t, ValueKindNumeric, KindOfArrow(&arrow.Decimal64Type{Precision: 15, Scale: 4}))
}

func TestArrowCellDictionaryViewsAndFloat16(t *testing.T) {
	mem := memory.NewGoAllocator()

	t.Run("Dictionary of ints and null dictionary entry", func(t *testing.T) {
		vb := array.NewInt64Builder(mem)
		defer vb.Release()
		vb.Append(42)
		vb.AppendNull()
		dictVals := vb.NewArray()
		defer dictVals.Release()

		ib := array.NewInt32Builder(mem)
		defer ib.Release()
		ib.Append(0)
		ib.Append(1) // valid index pointing at a null dictionary entry
		ib.AppendNull()
		indices := ib.NewArray()
		defer indices.Release()

		dt := &arrow.DictionaryType{IndexType: arrow.PrimitiveTypes.Int32, ValueType: arrow.PrimitiveTypes.Int64}
		dictArr := array.NewDictionaryArray(dt, indices, dictVals)
		defer dictArr.Release()

		c0 := ArrowCell{Arr: dictArr, Row: 0}
		assert.False(t, c0.IsNull())
		assert.Equal(t, ValueKindNumeric, c0.Kind())
		assert.Equal(t, "42", c0.Text())

		c1 := ArrowCell{Arr: dictArr, Row: 1}
		assert.True(t, c1.IsNull(), "a row pointing at a null dictionary value is null")
		assert.Equal(t, "", c1.Text())

		c2 := ArrowCell{Arr: dictArr, Row: 2}
		assert.True(t, c2.IsNull())
		assert.Equal(t, "", c2.Text())
	})

	t.Run("StringView BinaryView and Float16", func(t *testing.T) {
		svb := array.NewStringViewBuilder(mem)
		defer svb.Release()
		svb.Append("inline")
		svb.Append("longer than twelve bytes for out-of-line view")
		svarr := svb.NewArray()
		defer svarr.Release()
		assert.Equal(t, "inline", FormatArrowElem(svarr, 0))
		assert.Equal(t, "longer than twelve bytes for out-of-line view", FormatArrowElem(svarr, 1))

		bvb := array.NewBinaryViewBuilder(mem)
		defer bvb.Release()
		bvb.Append([]byte{0xde, 0xad, 0xbe, 0xef})
		bvarr := bvb.NewArray()
		defer bvarr.Release()
		assert.Equal(t, "deadbeef", FormatArrowElem(bvarr, 0))

		f16b := array.NewFloat16Builder(mem)
		defer f16b.Release()
		f16b.Append(float16.New(3.5))
		f16arr := f16b.NewArray()
		defer f16arr.Release()
		assert.Equal(t, "3.5", FormatArrowElem(f16arr, 0))
	})
}

// byteCell is a cell of raw bytes, the shape an Arrow binary column hands a
// face. TextCell.Raw returns S as-is, so it carries bytes as well as text.
func byteCell(s string) TextCell { return TextCell{S: s, K: ValueKindBytes} }

// The un-glossed rendering of bytes is whole for identifier-sized values and
// bounded past that: it runs per visible cell per frame (ADR-0245).
func TestFormatArrowElemBoundsBinary(t *testing.T) {
	b := array.NewBinaryBuilder(memory.NewGoAllocator(), arrow.BinaryTypes.Binary)
	defer b.Release()
	small := bytes.Repeat([]byte{0xab}, FormatBinaryMaxBytes)
	b.Append(small)
	b.Append(bytes.Repeat([]byte{0xcd}, 1<<20))
	arr := b.NewArray()
	defer arr.Release()

	assert.Equal(t, strings.Repeat("ab", FormatBinaryMaxBytes), FormatArrowElem(arr, 0), "at the bound: whole")
	big := FormatArrowElem(arr, 1)
	assert.True(t, strings.HasPrefix(big, strings.Repeat("cd", FormatBinaryMaxBytes)))
	assert.True(t, strings.HasSuffix(big, "… (1.0 MiB)"), big)
	assert.Less(t, len(big), 2*FormatBinaryMaxBytes+32)
}
