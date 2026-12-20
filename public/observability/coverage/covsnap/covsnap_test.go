package covsnap

import (
	"math"
	"testing"

	"github.com/RoaringBitmap/roaring"
	"github.com/stretchr/testify/require"
)

func TestEnumStrings(t *testing.T) {
	require.Equal(t, "invalid", ModeInvalid.String())
	require.Equal(t, "set", ModeSet.String())
	require.Equal(t, "count", ModeCount.String())
	require.Equal(t, "atomic", ModeAtomic.String())
	require.Equal(t, "regonly", ModeRegOnly.String())
	require.Equal(t, "testmain", ModeTestMain.String())
	require.Equal(t, "invalid", CounterModeE(99).String())

	require.Equal(t, "invalid", GranularityInvalid.String())
	require.Equal(t, "perblock", GranularityPerBlock.String())
	require.Equal(t, "perfunc", GranularityPerFunc.String())
	require.Equal(t, "invalid", GranularityE(99).String())
}

func TestLookupFunc_BoundsAndNil(t *testing.T) {
	var nilMeta *MetaProfile
	_, _, ok := nilMeta.LookupFunc(0, 0)
	require.False(t, ok)

	meta := &MetaProfile{
		Pkgs: []PkgMeta{
			{
				Path: "p",
				Funcs: []FuncMeta{
					{Name: "f"},
				},
			},
		},
	}
	pkg, fn, ok := meta.LookupFunc(0, 0)
	require.True(t, ok)
	require.Equal(t, "p", pkg.Path)
	require.Equal(t, "f", fn.Name)

	_, _, ok = meta.LookupFunc(math.MaxUint32, 0)
	require.False(t, ok)
	_, _, ok = meta.LookupFunc(0, math.MaxUint32)
	require.False(t, ok)
}

func TestAggregateCovered_NilAndRollup(t *testing.T) {
	bm := roaring.BitmapOf(0, 2, 99)
	pkgs, funcs := AggregateCovered(nil, bm)
	require.Empty(t, pkgs)
	require.Empty(t, funcs)

	meta := &MetaProfile{
		TotalUnits: 3,
		TotalStmts: 10,
		Pkgs: []PkgMeta{
			{
				Path:     "a",
				UnitBase: 0,
				NumUnits: 2,
				NumStmts: 7,
				Funcs: []FuncMeta{
					{
						Name:     "f1",
						UnitBase: 0,
						NumStmts: 7,
						Units:    []UnitMeta{{NxStmts: 3}, {NxStmts: 4}},
					},
				},
			},
			{
				Path:     "b",
				UnitBase: 2,
				NumUnits: 1,
				NumStmts: 3,
				Funcs: []FuncMeta{
					{
						Name:     "f2",
						UnitBase: 2,
						NumStmts: 3,
						Units:    []UnitMeta{{NxStmts: 3}},
					},
				},
			},
		},
	}

	pkgs, funcs = AggregateCovered(meta, bm)
	require.Equal(t, []PkgSample{
		{PkgIdx: 0, CoveredUnits: 1, CoveredStmts: 3, CoveredFuncs: 1},
		{PkgIdx: 1, CoveredUnits: 1, CoveredStmts: 3, CoveredFuncs: 1},
	}, pkgs)
	require.Equal(t, []FuncSample{
		{PkgIdx: 0, FuncIdx: 0, CoveredUnits: 1},
		{PkgIdx: 1, FuncIdx: 0, CoveredUnits: 1},
	}, funcs)

	pkgs, funcs = AggregateCovered(meta, nil)
	require.Empty(t, pkgs)
	require.Empty(t, funcs)
}
