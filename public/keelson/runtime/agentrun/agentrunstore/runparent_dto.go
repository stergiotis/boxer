package agentrunstore

// RunParent links a sub-run to the parent run and the call that started it
// (ADR-0412 (proposed) §SD2). A component of its own, present only on a
// sub-run's row, so a run without a parent keeps the canonical form its
// chain seed was computed over.
type RunParent struct {
	_         struct{} `kind:"agentrunParent"`
	ID        uint64   `lw:",id"`
	ParentRun uint64   `lw:"agentrunParentRun,runParentRun"`
	ParentKey string   `lw:"agentrunParentKey,runParentKey"`
}
