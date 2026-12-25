package compiletime

import (
	"errors"
	"fmt"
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
		err = fmt.Errorf("%s: %w", inst.Prefix, err)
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
