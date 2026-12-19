package bad

import (
	"time"

	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/dml"
)

func bypass(e *dml.InEntityFacts) error {
	e.BeginEntity()
	e.SetId(0, nil)
	e.SetTimestamp(time.Time{})
	_, _ = e.TransferRecords(nil)
	return e.CommitEntity()
}
