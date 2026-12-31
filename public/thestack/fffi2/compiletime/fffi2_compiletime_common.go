package compiletime

import (
	"errors"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ErrAccumulator collects errors across code generation steps, tagging each
// recorded error with Prefix when non-empty.
type ErrAccumulator struct {
	errs   []error
	Prefix string
}

func NewErrAccumulator(prefix string) *ErrAccumulator {
	return &ErrAccumulator{Prefix: prefix}
}

func (inst *ErrAccumulator) Merge(err error) {
	if err == nil {
		return
	}
	if inst.Prefix != "" {
		err = eb.Build().Str("prefix", inst.Prefix).Errorf("%s: %w", inst.Prefix, err) //boxer:lint disable=CS013 reason="ErrAccumulator's Error() contract prefixes rendered codegen diagnostics with inst.Prefix"
	}
	inst.errs = append(inst.errs, err)
}

func (inst *ErrAccumulator) Reset() {
	clear(inst.errs)
	inst.errs = inst.errs[:0]
	inst.Prefix = ""
}

func (inst *ErrAccumulator) Err() error {
	return errors.Join(inst.errs...)
}
