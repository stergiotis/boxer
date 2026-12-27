package recordtable

import (
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/colwidth"
)

// AcquireWidths builds and loads a [colwidth.Resolver] from ctx's column-width
// store ([colwidth.StoreOf]) using this package's drag bounds
// ([DragMinWidth], [MaxColumnWidth]) and ctx's mount identity
// ([app.MountContextI.AppId], [app.MountContextI.InstanceKey]).
//
// When ctx is nil or carries no column-width store, res and err are both nil:
// absence of durable storage is not an error and the grid runs on its
// defaults. When building the resolver succeeds and [colwidth.Resolver.Load]
// fails, res is still returned alongside err so drags made this session remain
// usable.
func AcquireWidths(ctx app.MountContextI) (res *colwidth.Resolver, err error) {
	return acquireWidths(ctx, false)
}

// AcquireInstanceWidths is [AcquireWidths] with [colwidth.Opts.InstanceOnly]
// enabled, keeping dragged widths isolated to ctx's instance rather than
// sharing them across tables of the app through the column tier.
func AcquireInstanceWidths(ctx app.MountContextI) (res *colwidth.Resolver, err error) {
	return acquireWidths(ctx, true)
}

func acquireWidths(ctx app.MountContextI, instanceOnly bool) (res *colwidth.Resolver, err error) {
	if ctx == nil {
		return nil, nil
	}
	store := colwidth.StoreOf(ctx)
	if store == nil {
		return nil, nil
	}
	res, err = colwidth.New(app.ContextOf(ctx), store, colwidth.Opts{
		AppId:        ctx.AppId(),
		InstanceKey:  ctx.InstanceKey(),
		InstanceOnly: instanceOnly,
		MinPoints:    float64(DragMinWidth(styletokens.ActiveDensity())),
		MaxPoints:    float64(MaxColumnWidth),
	})
	if err != nil {
		return nil, err
	}
	err = res.Load()
	return res, err
}

// AcquireWidths builds and loads this grid's [colwidth.Resolver] on its first
// call and returns that resolver on every subsequent call, nil when ctx
// carries no column-width store. err is non-nil only on the first call when
// building or loading failed; a load failure still caches and returns the
// resolver so drags work for the session.
//
// Use [AcquireWidths] at the package level instead when sharing one resolver
// across several [State] values.
func (inst *State) AcquireWidths(ctx app.MountContextI) (res *colwidth.Resolver, err error) {
	if inst.widthsInit {
		return inst.widths, nil
	}
	inst.widthsInit = true
	inst.widths, err = AcquireWidths(ctx)
	return inst.widths, err
}

// Widths calls [State.AcquireWidths] and ignores a load error, for passing
// straight to [Input.Widths] in a single-grid app.
func (inst *State) Widths(ctx app.MountContextI) (res *colwidth.Resolver) {
	res, _ = inst.AcquireWidths(ctx)
	return res
}
