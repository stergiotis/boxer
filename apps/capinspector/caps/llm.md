---
type: explanation
audience: contributors
status: draft
---

> **Status: draft — pre-human-review.** Rendered by the capability
> inspector for the llm cap.

# llm — sending text to a model

[ADR-0254](../../../doc/adr/0254-model-inference-as-a-keelson-capability.md)
makes model inference a declared capability. Before it, an app that called a
model held its own client behind an environment variable, placed where the
static capability gate saw the least of it; no manifest said so and no audit
row named the app.

The agentic harness (`apps/chat`) is the one app that declares the grant
([ADR-0318](../../../doc/adr/0318-model-inference-is-the-harnesss-apps-expose-operations.md)):
another app exposes operations the harness drives instead. The harness
declares the grant with its purpose and calls through the typed client:

```go
Caps: llm.ClientCaps("chat: send the conversation to the host's model"),

func (inst *App) Mount(ctx app.MountContextI) error {
    inst.model = llm.NewClient(ctx.Bus())
    return nil
}

d, err := inst.model.Describe(ctx)          // is a model offered, which, where
res, err := inst.model.Complete(ctx, llm.Request{
    Purpose:  "chat/coordinator",
    Messages: []openaichat.Message{{Role: openaichat.ChatRoleUser, Content: text}},
})
```

## What the schematic shows

- **Subjects.** `runtime.llm.describe` and `runtime.llm.complete`, request/reply. The host
  owns the model and the endpoint; a request carries neither.
  `runtime.llm.cancel` is a publish that stops the sender's own completion in
  flight; the typed client sends it when the caller's context is cancelled.
  `runtime.llm.retain.complete` is `complete` whose conversation the host keeps
  ([ADR-0264](../../../doc/adr/0264-retained-model-conversations-on-facts.md));
  it has two tokens, so no `runtime.llm.*` grant covers it and an app declares
  `llm.RetainCaps(reason)` beside `ClientCaps`.
  `runtime.llm.transcribe` serves audio transcription over a configured
  transcription route.
  `runtime.llm.states` and `runtime.llm.release` inspect and release
  server-side conversation states by name
  ([ADR-0420](../../../doc/adr/0420-lane-states-and-session-names.md)).
  `runtime.llm.ration.{set,list,cancel,ask}` manage metering rules and
  budgets ([ADR-0300](../../../doc/adr/0300-metered-model-calls-and-rules-a-moderator-writes.md)).
  `runtime.llm.event.{call,threshold,lane}` publish call completions, ration
  threshold crossings, and lane health transitions.
- **Backends.** One service, under the id `runtime.llm`, over the
  repository's chat-completion and transcription clients, configured for up to
  two model lanes: **near** (`BOXER_LLM_*`: `BOXER_LLM_ENDPOINT`,
  `BOXER_LLM_MODEL`, `BOXER_LLM_APIKEY`, `BOXER_LLM_MAXTOKENS`,
  `BOXER_LLM_TIMEOUT`, etc.) and **far** (`BOXER_LLM_FAR_*`)
  ([ADR-0410](../../../doc/adr/0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md)).
  Unconfigured, it answers `describe` with the reason and refuses `complete`.

## What guards it

- **One policy point.** A request declares the sensitivity and TLP tier of
  what it was composed from, and the service also checks the journal run's
  own authoritative label when a run is attached. Confined content (sealed
  data, ADR-0145) is refused unless the endpoint is loopback or explicitly
  named in `BOXER_LLM_TRUSTED_HOSTS` (and passes the cell declaration's sink
  clearance or explicit human exit approval, ADR-0312).
- **Tools run under the app's grants.** A model's tool calls come back
  unexecuted; the app runs each through the bus client it holds, so the
  service never exercises a capability the app lacks.
- **Consent and audit.** The grant is not sticky; the call is a request,
  so the bus records it with the app as sender.
- **An agent's work.** A completion an agent's call started carries the
  task's on-behalf-of context, and is refused unless the task is live and
  its grant lists `llm` (ADR-0269 §SD6).

## Where the calls are read

- `keelson('llm_calls')` — every completion this process answered or
  refused: app, purpose, sensitivity, model, sizes, tokens, elapsed, how it
  ended. Prompt and completion text only at `BOXER_LLM_RETAIN=ring` or
  above, and only here; the same row without the text lands on
  `boxer.facts` as the `llmCall` kind wherever the host's persist backend
  reaches it.
- `boxer.facts`, kind `llmMessage` — one row per message of every call,
  only what is new since the call's parent: who spoke, how much, a digest,
  and the tool calls it issued or answers, never the text (ADR-0277). The
  request's rows are written before the request leaves the machine. At
  `BOXER_LLM_RETAIN=durable` a retained request's rows also carry the text.
  Read with SQL; no verb reads it back. The text is kept until removed by
  hand: `trail.DitchBodiesSQL` empties it for every row, or for one app's,
  and leaves the rows — the way to check an app does not rely on it.
- `keelson('llm_lanes')` — configured lanes (near, far, and transcription),
  endpoints, models, context sizes, live health, and tier admissions.
- `keelson('llm_usage')` and `keelson('llm_rations')` — metered account
  totals and active ration rules.
- `keelson('llm_states')` — conversation state slots tracked on model servers.
- `keelson('llm_prompts')` — every registered prompt document: what a
  model may be asked to do here. `purpose` is `book/slug` on both tables.
