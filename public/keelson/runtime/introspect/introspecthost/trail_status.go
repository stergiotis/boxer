package introspecthost

import (
	"context"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	"github.com/stergiotis/boxer/public/keelson/runtime/trail"
)

// TableTrailStatus is keelson('trail_status'): live operational status of the
// host's audit trail recorder and its asynchronous bus audit sink.
const TableTrailStatus = "trail_status"

// TrailStatusI is the operational status surface of *trail.Recorder.
type TrailStatusI interface {
	Counts() trail.Counts
	Durable() bool
	Healthy() bool
	Held() bool
	NotDurable() string
}

var _ TrailStatusI = (*trail.Recorder)(nil)

type trailStatusRow struct {
	Run            string
	Durable        bool
	Healthy        bool
	Held           bool
	NotDurable     string
	Buffered       uint64
	Written        uint64
	Dropped        uint64
	Invalid        uint64
	Seals          uint64
	Refused        uint64
	Forwarded      uint64
	ForwardDropped uint64
	BusSinkDropped uint64
}

type trailStatusProvider struct {
	status           TrailStatusI
	run              string
	auditSinkDropped func() uint64
}

func registerTrailStatus(reg *introspect.Registry, deps Deps) (err error) {
	status, _ := deps.Trail.(TrailStatusI)
	return reg.Register(trailStatusProvider{
		status:           status,
		run:              deps.Run,
		auditSinkDropped: deps.AuditSinkDropped,
	})
}

func (trailStatusProvider) Name() string                         { return TableTrailStatus }
func (trailStatusProvider) Freshness() introspect.FreshnessClass { return introspect.FreshnessLive }
func (trailStatusProvider) Schema() *arrow.Schema                { return trailStatusTable(nil).Schema() }

func (inst trailStatusProvider) Snapshot(_ context.Context, proj introspect.Projection) (rec arrow.RecordBatch, err error) {
	var rows []trailStatusRow
	if inst.status != nil {
		c := inst.status.Counts()
		row := trailStatusRow{
			Run:            inst.run,
			Durable:        inst.status.Durable(),
			Healthy:        inst.status.Healthy(),
			Held:           inst.status.Held(),
			NotDurable:     inst.status.NotDurable(),
			Buffered:       c.Buffered,
			Written:        c.Written,
			Dropped:        c.Dropped,
			Invalid:        c.Invalid,
			Seals:          c.Seals,
			Refused:        c.Refused,
			Forwarded:      c.Forwarded,
			ForwardDropped: c.ForwardDropped,
		}
		if inst.auditSinkDropped != nil {
			row.BusSinkDropped = inst.auditSinkDropped()
		}
		rows = append(rows, row)
	}
	rec = trailStatusTable(rows).Build(proj, len(rows))
	return
}

func trailStatusTable(rows []trailStatusRow) *introspect.Table {
	r := func(i int) *trailStatusRow { return &rows[i] }
	return introspect.NewTable().
		String("run", func(i int) string { return r(i).Run }).
		Bool("durable", func(i int) bool { return r(i).Durable }).
		Bool("healthy", func(i int) bool { return r(i).Healthy }).
		Bool("held", func(i int) bool { return r(i).Held }).
		String("not_durable", func(i int) string { return r(i).NotDurable }).
		Uint64("buffered", func(i int) uint64 { return r(i).Buffered }).
		Uint64("written", func(i int) uint64 { return r(i).Written }).
		Uint64("dropped", func(i int) uint64 { return r(i).Dropped }).
		Uint64("invalid", func(i int) uint64 { return r(i).Invalid }).
		Uint64("seals", func(i int) uint64 { return r(i).Seals }).
		Uint64("refused", func(i int) uint64 { return r(i).Refused }).
		Uint64("forwarded", func(i int) uint64 { return r(i).Forwarded }).
		Uint64("forward_dropped", func(i int) uint64 { return r(i).ForwardDropped }).
		Uint64("bus_sink_dropped", func(i int) uint64 { return r(i).BusSinkDropped })
}
