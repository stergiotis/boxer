package canonform

import (
	"errors"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonwire/runtime"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonwire/runtime/arrowval"
)

var canonFormScalarOpts = arrowval.ScalarOpts{
	ReduceFloat:      true,
	ReduceIPv4Mapped: true,
	Prefix:           "canonform",
}

func scalarOf(ct canonicaltypes.PrimitiveAstNodeI) canonicaltypes.PrimitiveAstNodeI {
	return arrowval.ScalarOf(ct)
}

func writeScalar(cw *runtime.CborWriter, arr arrow.Array, i int, ct canonicaltypes.PrimitiveAstNodeI) (err error) {
	return arrowval.WriteScalar(cw, arr, i, ct, canonFormScalarOpts)
}

// errNoView reports a value column the driver framed but never delivered a
// view for — the sink was driven without the ArrowValueSinkI lane.
var errNoView = errors.New("canonform: value column received no Arrow view; the driver must drive the encoder through ArrowValueSinkI")
