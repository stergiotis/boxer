package streamenc

import (
	"errors"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonwire/runtime"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonwire/runtime/arrowval"
)

var streamEncScalarOpts = arrowval.ScalarOpts{
	ReduceFloat:      false,
	ReduceIPv4Mapped: false,
	Prefix:           "streamenc",
}

func scalarOf(ct canonicaltypes.PrimitiveAstNodeI) canonicaltypes.PrimitiveAstNodeI {
	return arrowval.ScalarOf(ct)
}

func writeScalar(cw *runtime.CborWriter, arr arrow.Array, i int, ct canonicaltypes.PrimitiveAstNodeI) (err error) {
	return arrowval.WriteScalar(cw, arr, i, ct, streamEncScalarOpts)
}

// errNoView reports a value column the driver framed but never delivered a
// view for — the sink was driven without the ArrowValueSinkI lane.
var errNoView = errors.New("streamenc: value column received no Arrow view; the driver must drive the encoder through ArrowValueSinkI")
