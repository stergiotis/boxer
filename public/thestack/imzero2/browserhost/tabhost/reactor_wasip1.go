//go:build wasip1

package tabhost

import (
	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/public/thestack/imzero2/browserhost"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
)

// registerReactor makes inst the module's setup: a c-shared module runs no
// main, so the worker's setup export runs the program on the arguments it
// wrote (ADR-0263 SD1).
func registerReactor(inst *Program) {
	if inst.opts.Services.Files {
		// Before setup, which is when the worker asks (ADR-0418, proposed).
		browserhost.WantFiles()
	}
	browserhost.SetMain(func(args []string) (step func() int32) {
		// The environment and arguments come from the page link: admit only
		// what a link may set before anything reads them (ADR-0391).
		inst.admitLinkEnvironment()
		keep, refused := admitLinkArgs(args)
		if len(refused) > 0 {
			log.Warn().Strs("args", refused).Msg("tabhost: a page link may not pass these arguments; they are ignored (ADR-0391)")
		}
		return inst.run(keep)
	})
}

// idlFingerprint is the IDL the bindings were generated from; the worker
// compares it with the browser host's before setup and refuses a pair from
// different generations (ADR-0278 SD6).
//
//go:wasmexport idl_fingerprint
func idlFingerprint() int64 {
	fp := c.IdlFingerprint // through a variable: the conversion wraps, as the worker expects
	return int64(fp)
}
