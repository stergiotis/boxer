package canonform

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonwire/runtime"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonwire/runtime/arrowval"
)

func writeFloatReduced(cw *runtime.CborWriter, f float64) {
	arrowval.WriteFloatReduced(cw, f)
}
