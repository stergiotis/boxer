package bad

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/dml"
)

func bypass(e *dml.InEntityFacts) error {
	e.BeginEntity()
	_, _ = e.TransferRecords(nil)
	return e.CommitEntity()
}
