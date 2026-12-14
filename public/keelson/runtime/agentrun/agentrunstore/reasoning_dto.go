package agentrunstore

// ReasoningRow is the reasoning a reply came with (ADR-0426 (proposed)
// §SD1, vault): a content component of its own beside the body, behind its
// own commitment and opening.
type ReasoningRow struct {
	_         struct{} `kind:"agentrunReasoning"`
	ID        uint64   `lw:",id"`
	Reasoning string   `lw:"agentrunReasoningText,textArray,unit"`
}
