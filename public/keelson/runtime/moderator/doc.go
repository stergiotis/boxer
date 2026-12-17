// Package moderator is the host's built-in moderator (ADR-0302): it subscribes
// to the model service's call events and the agent dispatcher's action records,
// raises loop/cost/error signals, and steps each window up an escalation
// ladder (note, slow, stop) through the rationing and task-stop levers
// (ADR-0300).
//
// [Engine] holds the pure policy without bus dependencies; [Service] feeds it
// live events and executes its decisions.
package moderator
