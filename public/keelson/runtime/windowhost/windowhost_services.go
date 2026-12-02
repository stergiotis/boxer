package windowhost

import (
	"strconv"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
)

// The services a window needs (ADR-0414 §SD3). A manifest names
// them in NeedsServices; the host claims each when the window opens, before
// its Mount, and releases the claims at the window's closing edge. The
// window never waits for a service and is never refused for one.

// ServiceClaimsI is the service host as the window host uses it; the
// service host satisfies it, and neither package imports the other.
// Claim must not block: it is called under the window host's lock.
type ServiceClaimsI interface {
	Claim(id app.AppIdT, claim string) (err error)
	Release(id app.AppIdT, claim string)
}

// SetServiceClaims wires the service host. Windows opened before it claim
// nothing.
func (inst *Inst) SetServiceClaims(s ServiceClaimsI) {
	inst.mu.Lock()
	inst.serviceClaims = s
	inst.mu.Unlock()
}

// serviceClaim is the claim of the window keyed key, the service host's
// "window:<key>".
func serviceClaim(key WindowKeyT) (claim string) {
	claim = "window:" + strconv.FormatUint(uint64(key), 10)
	return
}

// claimServicesLocked claims the services w's manifest names. A need the
// service host refuses is logged with its reason and left unmet. Under
// inst.mu.
func (inst *Inst) claimServicesLocked(w *window) {
	if len(w.manifest.NeedsServices) == 0 {
		return
	}
	if inst.serviceClaims == nil {
		inst.logger.Warn().Str("id", string(w.manifest.Id)).Uint64("windowKey", uint64(w.key)).
			Msg("windowhost: the app names services it needs and this host runs none; the window opens without them")
		return
	}
	claim := serviceClaim(w.key)
	for _, need := range w.manifest.NeedsServices {
		if err := inst.serviceClaims.Claim(need, claim); err != nil {
			inst.logger.Warn().Err(err).Str("id", string(w.manifest.Id)).Uint64("windowKey", uint64(w.key)).Str("service", string(need)).
				Msg("windowhost: a service the app needs was not claimed; the window opens without it")
			continue
		}
		w.claimed = append(w.claimed, need)
	}
}

// releaseServices gives back what claimServicesLocked took, once.
func (inst *Inst) releaseServices(w *window) {
	if len(w.claimed) == 0 {
		return
	}
	inst.mu.Lock()
	s := inst.serviceClaims
	inst.mu.Unlock()
	claimed := w.claimed
	w.claimed = nil
	if s == nil {
		return
	}
	claim := serviceClaim(w.key)
	for _, id := range claimed {
		s.Release(id, claim)
	}
}
