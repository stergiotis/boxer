package good

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/dml"
)

// Generated *_store.out.go files are permitted to drive entity frames on the
// shared facts DML builder.
func driveStore(e *dml.InEntityFacts) error {
	e.BeginEntity()
	_, _ = e.TransferRecords(nil)
	return e.CommitEntity()
}
