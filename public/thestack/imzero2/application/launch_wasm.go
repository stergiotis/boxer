//go:build js || wasip1

package application

import (
	"bufio"
	"os"

	"github.com/stergiotis/boxer/public/observability/eh"
)

type nativeProcess struct{}

func (*nativeProcess) close(flush func()) { flush() }

func (inst *Application) launchTransport() error {
	if inst.Config != nil && inst.Config.ClientBinary != "" {
		return eh.Errorf("application: launching an external client binary is not supported on wasm")
	}
	inst.stdout = bufio.NewWriter(os.Stdout)
	inst.stdin = bufio.NewReader(os.Stdin)
	return nil
}
