package codecdemo

import (
	"iter"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	raruntime "github.com/stergiotis/boxer/public/semistructured/leeway/readaccess/runtime"
)

// fakeAttr is one attribute of a single-row section: its membership id and
// the value it carries.
type fakeAttr[T any] struct {
	memb uint64
	val  T
}

// fakeSection serves one row's attributes of one section through both the
// Attrs and the Membs read interfaces DroneMissionReadRow binds.
type fakeSection[T any] []fakeAttr[T]

func (inst fakeSection[T]) GetNumberOfAttributes(raruntime.EntityIdx) int64 {
	return int64(len(inst))
}

func (inst fakeSection[T]) GetMembValueLowCardRef(_ raruntime.EntityIdx, a raruntime.AttributeIdx) iter.Seq[uint64] {
	return slices.Values([]uint64{inst[a].memb})
}

func (inst fakeSection[T]) GetAttrValueValue(_ raruntime.EntityIdx, a raruntime.AttributeIdx) T {
	return inst[a].val
}

func (inst fakeSection[T]) GetAttrValueSingle(_ raruntime.EntityIdx, a raruntime.AttributeIdx) (T, error) {
	return inst[a].val, nil
}

// DroneMission requires both of its slots. A row carrying none of them is
// not a DroneMission; a row carrying one is a broken DroneMission, and the
// error names the slot it lacks.
func TestDroneMissionReadRowPresence(t *testing.T) {
	status := fakeSection[string]{{memb: kindDroneStatus, val: "IN_TRANSIT"}}
	battery := fakeSection[uint64]{{memb: kindBattery, val: 8500}}
	var noSymbol fakeSection[string]
	var noU64 fakeSection[uint64]

	row, present, err := DroneMissionReadRow(0, status, status, battery, battery)
	require.NoError(t, err)
	require.True(t, present)
	require.Equal(t, DroneMission{Status: "IN_TRANSIT", Battery: 8500}, row)

	row, present, err = DroneMissionReadRow(0, noSymbol, noSymbol, noU64, noU64)
	require.NoError(t, err)
	require.False(t, present)
	require.Equal(t, DroneMission{}, row)

	_, present, err = DroneMissionReadRow(0, status, status, noU64, noU64)
	require.ErrorContains(t, err, "u64Array@battery")
	require.NotContains(t, err.Error(), "symbol@droneStatus")
	require.False(t, present)

	_, present, err = DroneMissionReadRow(0, noSymbol, noSymbol, battery, battery)
	require.ErrorContains(t, err, "symbol@droneStatus")
	require.False(t, present)
}
