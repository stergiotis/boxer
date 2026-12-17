// Package chat is boxer's agentic chat harness (ADR-0265, ADR-0308, ADR-0310):
// one multi-instance conversation window per run over the host's model and
// agent services (`runtime.llm.*`, `runtime.agent.*`).
//
// The run journal (`agentrun`) is the sole source of model input; every turn
// projects messages from journal entries, executes tool calls through the
// host dispatcher under human-approved task grants and ceilings, supports
// artefacts, stops, sub-runs, dual lanes, and lane migration, and enforces
// UI-free domain separation via `apps/chat/internal/{artefact,harness,lanes,stops}`.
package chat
