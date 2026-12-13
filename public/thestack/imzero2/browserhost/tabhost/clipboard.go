package tabhost

import (
	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/keelson/runtime/clipboardbroker"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/keelson/runtime/introspect"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// The tab's clipboard: the clipboard broker (ADR-0026, Update 2026-05-30;
// ADR-0317), as on the native host. An app's copy is a request to the
// broker, which records it; the frame loop turns what the broker queued into
// the copy opcode, the Rust host hands the text to the page with the mesh,
// and the page writes it to the browser's clipboard.
//
// A text pasted into the tab does not come this way. The page reads it from
// the browser's paste event and the Rust host gives it to egui as input,
// with or without this service.

// servesClipboard reports whether the clipboard broker answers pattern.
func servesClipboard(pattern string) (yes bool) {
	return pattern == clipboardbroker.SubjectWrite || pattern == clipboardbroker.SubjectResolve
}

// startClipboard puts the clipboard broker on bus, under the policy that
// records every copy and prevents none: a tab has no cell declaration to
// take another from. Its record of copies is keelson('clipboard_copies') in
// reg, the registry the tab answers SQL over, when the tab has one. It
// returns nil when the broker did not start.
func startClipboard(bus *inprocbus.Inst, reg *introspect.Registry) (svc *clipboardbroker.Service) {
	svc, err := clipboardbroker.NewService(bus, log.Logger)
	if err != nil {
		log.Warn().Err(err).Msg("tabhost: clipboard broker start failed; runtime.clipboard.* will be unbound")
		return nil
	}
	if reg != nil {
		if err = clipboardbroker.RegisterIntrospect(reg, svc); err != nil {
			log.Warn().Err(err).Msg("tabhost: the clipboard broker's record of copies is not readable as a table")
		}
	}
	return
}

// copyPending emits one copy opcode per text the broker queued since the
// last frame. The opcode rides the frame's egui context, so it needs no
// panel and no id; the last one of a frame is what the clipboard holds.
func copyPending(svc *clipboardbroker.Service) {
	for _, text := range svc.DrainPending() {
		c.CopyTextToClipboard(text)
	}
}
