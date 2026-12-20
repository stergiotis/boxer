// Package loopback forwards to [github.com/stergiotis/boxer/public/net/loopback]
// so downstream callers continue to share the single process-wide listener gate
// and registry.
//
// Deprecated: import [github.com/stergiotis/boxer/public/net/loopback] directly.
package loopback

import netloopback "github.com/stergiotis/boxer/public/net/loopback"

type (
	Gate         = netloopback.Gate         //boxer:lint disable=CS008 reason="deliberate re-export alias of public/net/loopback; keeps existing keelson and downstream call sites source-compatible while sharing the single process-wide listener registry"
	Exposure     = netloopback.Exposure     //boxer:lint disable=CS008 reason="deliberate re-export alias of public/net/loopback; keeps existing keelson and downstream call sites source-compatible"
	ExposureE    = netloopback.ExposureE    //boxer:lint disable=CS008 reason="deliberate re-export alias of public/net/loopback; keeps existing keelson and downstream call sites source-compatible"
	ListenerInfo = netloopback.ListenerInfo //boxer:lint disable=CS008 reason="deliberate re-export alias of public/net/loopback; keeps existing keelson and downstream call sites source-compatible"
)

const (
	ExposureLoopback   = netloopback.ExposureLoopback
	ExposureUndeclared = netloopback.ExposureUndeclared
	ExposureDeclared   = netloopback.ExposureDeclared
	ExposurePeerTLS    = netloopback.ExposurePeerTLS
)

// IsHost reports whether host names this machine's loopback interface.
func IsHost(host string) (yes bool) {
	return netloopback.IsHost(host)
}

// OpenListeners lists the listeners Gate.Listen opened in this process that
// are not yet closed, in the order they were opened.
func OpenListeners() (out []ListenerInfo) {
	return netloopback.OpenListeners()
}
