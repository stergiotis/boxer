// Package llm is model inference as a keelson capability (ADR-0254): the
// `runtime.llm.*` request/reply family an app sends completions and audio
// transcriptions through, and the host-side service that answers over
// configured near, far, and transcription lanes (ADR-0410).
//
// The family exists so that every model call is a declared, audited request
// with the app as sender, configured once per host rather than per app, with
// one policy enforcement point for confinement, cell clearances, rationing
// (ADR-0300), and trail recording (ADR-0264, ADR-0277). An app that talks to
// a model declares `runtime.llm.*` capabilities and holds no direct network
// capability.
//
// A lane whose server is local or trusted is told whose conversation state
// each call continues (ADR-0420): the service sends the conversation's name
// in a header, signals completion (`Request.Final`, `Client.Release`), tracks
// active slots (`TableStates`), and accounts for re-read vs changed tokens.
//
// A model's tool calls come back to the caller unexecuted: the loop stays in
// the harness, and every tool executes under the caller's own grants.
package llm
