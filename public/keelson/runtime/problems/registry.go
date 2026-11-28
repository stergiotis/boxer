package problems

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// Registry holds every attached board of a process (ADR-0413 §SD3), for
// keelson('app_problems'). The host builds one and hands it to every app it
// mounts under MountKey.
type Registry struct {
	mu     sync.Mutex
	boards map[*Board]struct{}
}

// MountKey is the key the host hands its registry under
// (app.MountContextI.MountValue).
type MountKey struct{}

func NewRegistry() (inst *Registry) {
	inst = &Registry{boards: make(map[*Board]struct{})}
	return
}

// Add lists b.
func (inst *Registry) Add(b *Board) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	inst.boards[b] = struct{}{}
}

// Remove stops listing b.
func (inst *Registry) Remove(b *Board) {
	inst.mu.Lock()
	defer inst.mu.Unlock()
	delete(inst.boards, b)
}

// Row is one record of one board.
type Row struct {
	AppId    app.AppIdT
	Instance uint64
	Entry
}

// Rows lists every record of every board, by app, then instance, then each
// board's own order.
func (inst *Registry) Rows() (rows []Row) {
	if inst == nil {
		return
	}
	inst.mu.Lock()
	boards := make([]*Board, 0, len(inst.boards))
	for b := range inst.boards {
		boards = append(boards, b)
	}
	inst.mu.Unlock()
	slices.SortFunc(boards, func(a *Board, b *Board) int {
		if c := cmp.Compare(a.appId, b.appId); c != 0 {
			return c
		}
		return cmp.Compare(a.instance, b.instance)
	})
	for _, b := range boards {
		for _, e := range b.Snapshot().Entries {
			rows = append(rows, Row{AppId: b.appId, Instance: b.instance, Entry: e})
		}
	}
	return
}

// Attach returns the board of the instance mc mounts (ADR-0413 §SD3). Where
// the host hands a registry, the board is listed in it until the instance's
// lifetime scope has drained; elsewhere — a test's context, a CLI bootstrap
// — only the app reads it. Call it once, in Mount.
func Attach(mc app.MountContextI) (b *Board) {
	b = NewBoard(mc.AppId(), mc.InstanceKey(), mc.Log())
	r, ok := mc.MountValue(MountKey{}).(*Registry)
	if !ok || r == nil {
		return
	}
	scope := mc.Lifetime()
	if scope == nil {
		// Nothing would ever take it off the list; a host that drains
		// hands a scope.
		return
	}
	r.Add(b)
	if !scope.OnDrained(func(context.Context) { r.Remove(b) }) {
		// Already drained: the instance is gone.
		r.Remove(b)
	}
	return
}
