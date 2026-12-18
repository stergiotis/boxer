package algo

import (
	"github.com/stergiotis/boxer/public/analytics/graph/engine"
	"github.com/stergiotis/boxer/public/analytics/limit"
)

func truncatedBy(by limit.LimitE) limit.Truncation {
	return limit.TruncatedBy(by)
}

func engineOrDefault(e *engine.Engine) *engine.Engine {
	if e == nil {
		return engine.New(0)
	}
	return e
}

// fill sets every element of a to v.
func fill[T any](a []T, v T) {
	for i := range a {
		a[i] = v
	}
}
