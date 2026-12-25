package limit

// LimitE names the budget that stopped an algorithm short.
type LimitE uint8

const (
	// LimitNone: the algorithm ran to completion.
	LimitNone LimitE = iota
	// LimitIterations: the iteration budget ran out before convergence.
	LimitIterations
	// LimitPivots: a sampled algorithm used its pivot budget rather than
	// every source.
	LimitPivots
	// LimitOutput: the output cap was reached; the listing is a prefix.
	LimitOutput
	// LimitContext: the context was cancelled or its deadline passed.
	LimitContext
	// LimitRows: a producer's row budget cut the input; the result covers a
	// uniform subsample of the rows (ADR-0230 §SD1).
	LimitRows
)

// String returns a short human-readable label for the limit reason.
func (inst LimitE) String() string {
	switch inst {
	case LimitNone:
		return "none"
	case LimitIterations:
		return "iterations"
	case LimitPivots:
		return "pivots"
	case LimitOutput:
		return "output"
	case LimitContext:
		return "context"
	case LimitRows:
		return "rows"
	default:
		return "unknown"
	}
}

// Truncation records whether a result stopped short and why (ADR-0229 §SD4,
// ADR-0439 §SD1).
type Truncation struct {
	Truncated bool
	By        LimitE
}

// TruncatedBy constructs a Truncation marking that execution stopped because
// of by.
func TruncatedBy(by LimitE) Truncation {
	return Truncation{Truncated: true, By: by}
}
