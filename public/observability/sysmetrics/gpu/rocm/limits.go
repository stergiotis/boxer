//go:build linux && gpu_rocm

package rocm

import (
	"encoding/binary"
	"time"

	"github.com/stergiotis/boxer/public/observability/sysmetrics/sysmsnap"
)

// The driver's gpu_metrics table opens with its size, a format and a
// content revision. Format 3 revision 0 is what an integrated GPU of the
// Strix generation reports; its tail holds one counter per limit, each of
// which grows while that limit holds the clocks down. Other formats state
// their limits differently, and are left out.
const (
	metricsV30Size       = 264
	metricsV30LimitsAt   = 228
	metricsFormatV30     = 3
	metricsContentRevV30 = 0
)

// limitCounters are the counters of a v3.0 table, in the table's order.
type limitCounters struct {
	// prochot is the signal that something on the board is too hot.
	prochot uint32
	// sustained, fast and slow are the three power limits.
	sustained uint32
	fast      uint32
	slow      uint32
	// core, gfx and soc are the temperature limits by part.
	core uint32
	gfx  uint32
	soc  uint32
}

// parseLimitCounters reads the counters out of a gpu_metrics table; ok is
// false for a table of another format or a short one.
func parseLimitCounters(table []byte) (lc limitCounters, ok bool) {
	if len(table) < metricsV30Size ||
		binary.LittleEndian.Uint16(table) != metricsV30Size ||
		table[2] != metricsFormatV30 || table[3] != metricsContentRevV30 {
		return
	}
	at := func(i int) uint32 { return binary.LittleEndian.Uint32(table[metricsV30LimitsAt+4*i:]) }
	return limitCounters{prochot: at(0), sustained: at(1), fast: at(2), slow: at(3), core: at(4), gfx: at(5), soc: at(6)}, true
}

// limitGrowthPerSecond is the least growth of a cause's counters that
// counts as holding the clocks down. On a Strix Halo they stand still at
// rest, grow by a few now and then under a CPU load, and by up to about
// 800 a second while a model runs at the power limit.
const limitGrowthPerSecond = 100

// limitReading is a card's counters and when they were read.
type limitReading struct {
	at       time.Time
	counters limitCounters
}

// limitBetween is what held the clocks down between two readings: the
// cause whose counters grew most, if they grew enough.
func limitBetween(before limitReading, now limitReading) sysmsnap.GPULimitE {
	elapsed := now.at.Sub(before.at).Seconds()
	if elapsed <= 0 {
		return sysmsnap.GPULimitNone
	}
	// Unsigned differences, so a counter that wrapped still counts right.
	a, b := &before.counters, &now.counters
	power := uint64(b.sustained-a.sustained) + uint64(b.fast-a.fast) + uint64(b.slow-a.slow)
	heat := uint64(b.prochot-a.prochot) + uint64(b.core-a.core) + uint64(b.gfx-a.gfx) + uint64(b.soc-a.soc)
	switch {
	case float64(max(power, heat)) < limitGrowthPerSecond*elapsed:
		return sysmsnap.GPULimitNone
	case heat > power:
		return sysmsnap.GPULimitHeat
	}
	return sysmsnap.GPULimitPower
}
