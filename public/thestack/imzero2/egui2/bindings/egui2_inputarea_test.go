package bindings

import (
	"encoding/binary"
	"math"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
)

func floats(vs ...float32) (p []byte) {
	for _, v := range vs {
		p = binary.LittleEndian.AppendUint32(p, math.Float32bits(v))
	}
	return p
}

func TestInputAreaRowsAreReadPerKind(t *testing.T) {
	for _, tc := range []struct {
		payload []byte
		want    InputAreaRow
	}{
		{append([]byte{3, 18}, "Enter"...), InputAreaRow{Kind: InputAreaKindKey, Pressed: true, Repeat: true, Modifiers: 18, Key: "Enter"}},
		{append([]byte{0, 4}, "A"...), InputAreaRow{Kind: InputAreaKindKey, Modifiers: 4, Key: "A"}},
		{[]byte("é"), InputAreaRow{Kind: InputAreaKindText, Text: "é"}},
		{nil, InputAreaRow{Kind: InputAreaKindPaste}},
		{nil, InputAreaRow{Kind: InputAreaKindCopy}},
		{nil, InputAreaRow{Kind: InputAreaKindCut}},
		{[]byte{5}, InputAreaRow{Kind: InputAreaKindModifiers, Modifiers: 5}},
		{floats(-1.5, 2), InputAreaRow{Kind: InputAreaKindMove, X: -1.5, Y: 2}},
		{append(floats(1, 2), 2, 1, 1), InputAreaRow{Kind: InputAreaKindButton, X: 1, Y: 2, Button: 2, Pressed: true, Modifiers: 1}},
		{nil, InputAreaRow{Kind: InputAreaKindGone}},
		{append(floats(0, -3), 1, 2), InputAreaRow{Kind: InputAreaKindWheel, Y: -3, Unit: 1, Modifiers: 2}},
		{floats(1.25), InputAreaRow{Kind: InputAreaKindZoom, X: 1.25}},
		{[]byte{1}, InputAreaRow{Kind: InputAreaKindFocus, Pressed: true}},
	} {
		row, ok := decodeInputAreaRow(uint8(tc.want.Kind), tc.payload)
		assert.True(t, ok, "%+v", tc.want)
		assert.Equal(t, tc.want, row)
		if n := inputAreaRowSizes[tc.want.Kind]; n > 0 {
			_, ok = decodeInputAreaRow(uint8(tc.want.Kind), tc.payload[:n-1])
			assert.False(t, ok, "too short: %+v", tc.want)
		}
	}
	_, ok := decodeInputAreaRow(200, nil)
	assert.False(t, ok)
}

func TestInputAreaRowsGoToTheirArea(t *testing.T) {
	inst := &StateManager{r33InputAreas: map[uint64][]InputAreaRow{9: {{Kind: InputAreaKindGone}}}}
	inst.collectInputAreaRows([]uint64{1, 2, 7, 1}, []uint8{2, 2, 200, 4}, []uint32{1, 2, 1, 0}, slices.Values([]byte("abc?")))
	assert.Equal(t, map[uint64][]InputAreaRow{
		1: {{Kind: InputAreaKindText, Text: "a"}, {Kind: InputAreaKindCopy}},
		2: {{Kind: InputAreaKindText, Text: "bc"}},
	}, inst.r33InputAreas, "in order, without last frame's and unknown ones")
}
