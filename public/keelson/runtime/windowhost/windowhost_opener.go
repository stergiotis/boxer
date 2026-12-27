package windowhost

import (
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
)

// Opener is who opened a window, stamped on its started row (ADR-0443 §SD4).
type Opener struct {
	By factsstore.OpenerE
	// App is the app that asked, for [factsstore.OpenerApp].
	App app.AppIdT
}

// defaultOpener is who an open that names nobody is by. The launcher, the
// menus and the chords open on the render loop, so it is the person, except
// before the first frame: nobody has seen the desktop yet, and what opens is
// what the host was started with.
func (inst *Inst) defaultOpener() Opener {
	if inst.renderGoroutine.Load() == 0 {
		return Opener{By: factsstore.OpenerHost}
	}
	return Opener{By: factsstore.OpenerPerson}
}

// OpsOpenFrom opens a window for a link the person followed in surface. Like
// any window an app asks for, it is that app's.
func (inst *Inst) OpsOpenFrom(surface app.AppIdT, appId app.AppIdT, kind string, cfg []byte) (key uint64, err error) {
	k, err := inst.openBy(Opener{By: factsstore.OpenerApp, App: surface}, appId, kind, cfg)
	key = uint64(k)
	return
}
