package agentrunstore

// RouteChoice is where a request entry's call goes and what chose it
// (ADR-0410 (proposed) §SD9, ledger): the lane, the pin or rule, and the
// rule's one line of reason. A component of its own rather than fields of
// RequestMeta, so a request entry written before it keeps its canonical
// form.
type RouteChoice struct {
	_      struct{} `kind:"agentrunRoute"`
	ID     uint64   `lw:",id"`
	Route  string   `lw:"agentrunRouteLane,symbol"`
	By     string   `lw:"agentrunRouteBy,symbol"`
	Reason string   `lw:"agentrunRouteReason,stringArray,unit"`
}
