---
type: adr
status: accepted
date: 2026-09-23
reviewed-by: "p@stergiotis"
reviewed-date: 2026-09-23
---

# ADR-0254: Model inference as a keelson capability — `llm.<verb>`, and what a model may touch

## Context

Three records describe apps calling a language model, and none of them
names a capability. [ADR-0216](./0216-mdedit-llm-transformations.md)
(proposed, implemented) has mdedit run text transformations through
`public/llm/openaichat`, kept two packages away so that capslock attributes
the network egress to the transform package "rather than smearing it across
everything mdedit touches"; the feature is gated on `BOXER_MDEDIT_LLM_*`
environment variables. [ADR-0120](./0120-play-natural-language-ask-panel.md)
(proposed, unbuilt) planned the same shape for a play Ask panel: a sibling
package, an endpoint variable as the egress gate, the endpoint host shown
beside the gesture. [ADR-0139](./0139-semantic-layer-text2dsl.md) (deferred,
unbuilt) added an agentic loop in which the model calls tools that read the
introspection tables.

What that shape leaves out is the thing the capability model of
[ADR-0026](./0026-app-runtime-and-capability-subjects.md) exists to make
explicit. No manifest declares that an app sends text to a model; the
broker has nothing to show; no audit row names the app; and the egress is
deliberately placed where the static gate sees the least of it. It is the
position the introspection reads were in before
[ADR-0253](./0253-introspection-table-reads-as-a-bus-capability.md), with
three properties that make it worse:

- **What leaves is context, not bytes.** The operability requirements
  ([aiops-operability R14](../explanation/aiops-operability.md)) say it
  directly: model context is an egress, and the sensitivity mechanism must
  be the single policy point through which anything reaches a model. Today
  every consumer assembles its own prompt and calls its own client; there
  is no point at which a rule about sealed data
  ([ADR-0145](./0145-sealed-app-data.md)) could be applied.
- **The provider is not always a socket.** ADR-0216 was verified against
  LM Studio and Ollama on loopback; an in-process model is a plausible
  future provider. A grant phrased as network access would be wrong for
  one and over-broad for the other.
- **Tool calling inverts the direction.** Once a model can ask the runtime
  to do things (ADR-0139 §SD8/§SD9), whoever executes those calls does so
  with someone's grants. A service that runs them with its own would be a
  confused deputy holding everyone's capabilities.

A generic HTTP egress facility has been planned as a successor boundary
since [ADR-0165](./0165-imzero2-tile-transport-over-fffi2.md) O3 and
[ADR-0204](./0204-leaflet-map-core-port.md) §SD4 Q5 and is still not drawn.
Inference does not wait for it: the subject taxonomy already gates by
resource — `ch.*`, `kafka.*` and `fs.*` are not `net.*` — and a model is a
resource with semantics of its own.

## Design space (QOC)

**Q1 — Where does the gate on model inference sit?**

- *O1 — per-app environment gate, in-app client* (ADR-0120 §SD3, ADR-0216
  §SD3; the status quo). Killed: undeclared, unprompted, unattributed, and
  every consumer repeats the provider configuration and has its own place
  to get the sensitivity rule wrong.
- *O2 — the generic HTTP facility, once drawn.* Killed for inference: it
  gates bytes to a host, not context to a model; it has nothing to say to
  a loopback or in-process provider; and it is not drawn.
- *O3 — a declared `llm.*` cap with the client still in the app.* The
  ADR-0253 O4 shape. Killed: a grant that enforces nothing only turns the
  gate green.
- *O4 — a request/reply family served by a host-side service holding the
  one client.* Chosen.

**Q2 — Who executes a model's tool calls?**

- *The service, with its own grants.* Killed: the confused deputy. The
  service would need every grant any consumer might want a model to use.
- *The service, impersonating the caller.* Killed: the bus has no
  delegation primitive, and inventing one for this is a larger decision
  than the one at hand.
- *The caller, under its own grants, with the service stateless per
  turn.* Chosen — SD5. The model's tool calls come back in the reply; the
  app runs each through the bus client it already holds.

| criterion | O1 | O2 | O3 | O4 |
| --- | --- | --- | --- | --- |
| the app is the audited, prompted sender | − | + | + | + |
| one policy point for what reaches a model (R14) | −− | − | −− | ++ |
| covers loopback and in-process providers | + | −− | + | ++ |
| provider configured once | −− | + | −− | ++ |
| new surface | none | a facility | a label | one family, two codecs, one service |

## Decision

### SD1 — One family: `llm.describe`, `llm.complete`

`llm.<verb>` is a request/reply family. `describe` answers what the host
offers — model id, the endpoint's host, whether the provider supports tool
calls and structured output — so an app renders its surface only where a
model exists and can show the host beside the gesture, which is ADR-0216
§SD3's visibility without its environment variable. `complete` is one
chat completion: messages in, one answer out, with tool definitions and
tool calls carried as `openaichat` already models them.

An app declares `llm.ClientCaps()`: the two verbs, publish direction,
**not sticky**. Sending text off the box is a per-session consent the day
a Mount-time prompt exists; ADR-0253's live check recorded that the host
mints manifest caps without one today, so the flag is a statement of
intent, not a behaviour, exactly as ADR-0185's is. The `Reason` names the
purpose ("mdedit: transform the selection through a model").

A streaming verb is deferred (SD7): a bus request is one reply, and a
streamed completion would ride the frame contract of
[ADR-0144](./0144-query-engine-adapters.md) or the task progress subjects,
which is a decision for the first consumer that needs it.

### SD2 — One service, one client, configured once

`runtime.llm` (a new package beside the runtime's other services, working
name `llm`) holds the
repository's one `openaichat.ClientI`, built from a host-level registration
under the ADR-0009 registry: `BOXER_LLM_ENDPOINT`, `BOXER_LLM_MODEL`,
`BOXER_LLM_APIKEY` (sensitive), `BOXER_LLM_MAXTOKENS`, `BOXER_LLM_TIMEOUT`
— ADR-0216's five, lifted from the app to the host and renamed. An
unconfigured host runs the service anyway and answers `describe` with
"no model configured" and `complete` with a refusal, the appstate posture:
a consumer is told rather than left to a timeout, and the surface it
would have rendered stays absent because `describe` said so. Neither the
endpoint nor the model has a default (ADR-0216 §SD3's reason stands: a
wrong default model is worse than a refusal).

The service is where `net/http` lives, which is host-side code where a
network capability is expected. An app that talks to a model shows no
network capability to capslock at all and holds an `llm.*` grant instead,
which is the honest picture.

### SD3 — The sensitivity policy point

Every completion passes through one function before anything leaves, and
it is the only such function in the tree. Its first rule is the sealed-data
wall: a request carries the `queryengine` sensitivity label of the content
it was composed from — `confined` when any of it derives from a sealed
dataset (ADR-0145 §SD3) — and a confined request is refused unless the
provider is exempt by locality, the same rule the query dispatcher applies
(loopback endpoint, or a provider this process started). The label is the
caller's declaration: the service cannot see provenance, so a consumer
that composes from query results is responsible for carrying the run's
label forward, and the play consumer does (SD6).

Attribute masking of `sysmetrics.sensitive`-tagged values
([ADR-0090](./0090-sysmetrics-pubsub-data-plane.md) §SD8) is the second
rule this point is built to hold and is deferred with it; the point exists
so that adding the rule is one change.

### SD4 — Every call is a record

The service records one row per completion: app, instance, purpose,
model, endpoint host, sensitivity, sizes, prompt and completion token
counts, latency, truncation, the refusal or error reason. Message bodies
are not kept by default; `BOXER_LLM_KEEP_MESSAGES` opts a deployment in.
`keelson('llm_calls')` serves the rows (ADR-0094 §SD1), so cost, refusal
rate and who-sent-what are queries; the
[ADR-0239](./0239-play-chat-panel-and-chatview-widget.md) chat pane is the
natural viewer of a stored session once bodies are kept. The bus audits the
request as well, because it is a request.

The prompts a model may be asked to run are a table too:
`keelson('llm_prompts')`, one row per registered prompt document with its
book, slug, scope, knobs and system text — a document that failed to parse
as a row carrying the error, so a drifted book is visible rather than
short. `llm_calls.purpose` is spelled `book/slug`, so the two join exactly.

*Built first as an in-process bounded record (the last thousand calls);
the durable kind followed the same day.* `llmCall` is a facts-bound
generated record store
([ADR-0100](./0100-recordstore-generated-leeway-clickhouse-store.md),
ADR-0184 §SD2's externally provisioned shape, the presence store of
ADR-0237 as the template): a `runtimeKindLlmCall` cohort in the runtime
vocabulary, one DTO carrying the counts and the verdict and never the
text, written by the service after each call where the host's persist
backend is the server that holds `boxer.facts`, and left to the ring on
the in-memory fallback. Bodies stay off the table by design: with no
tagged-sensitivity lane in the runtime vocabulary, text that a deployment
keeps belongs on a kind of its own that can be purged or masked without
touching the counts, and that kind is not built. No TTL, ADR-0184 §SD7's
stance. `keelson('llm_calls')` still serves the ring; the durable rows are
the table's own view, read through the service's scan.

### SD5 — A model's tool calls run under the caller's grants

When a request carries tool definitions, the service forwards them and
returns the model's tool calls unexecuted. The loop is the caller's:
ADR-0139 §SD9's in-conversation protocol lives in the orchestrator, in the
app's process, and each call the model makes is executed through the bus
client the app holds — an introspection read through the app's own
`keelson.query.<table>` grants (ADR-0253), a validate tool that is pure
nanopass and needs no grant. The service is stateless per turn and can
never exercise a capability the app lacks. What a model may touch is
therefore exactly what the app declared, which is the answer to Q2 and to
ADR-0139 §SD8's "guarded executor": the guard is the manifest.

A keelson tool surface for *external* agents — the introspection tables
and the validate tool exposed over MCP on stdio — is the same tool set
under a different transport and is deferred to its own ADR (SD7).

### SD6 — The consumers

- **mdedit** (ADR-0216) keeps its prompt book, preview-then-apply and
  one-attempt posture; its transform package swaps the `openaichat` client
  for the `llm` client, drops the five `BOXER_MDEDIT_LLM_*` variables, and
  renders the surface when `describe` reports a model.
- **play** gets its model affordance as a *transformation book* in
  ADR-0216 §SD2's shape rather than ADR-0120's bespoke panel: `explain`,
  `fix this error` and `ask` as prompt documents over the editor buffer,
  one `bgjob`-backed flow with preview and Insert / Replace actions, never
  running generated SQL unseen. ADR-0120's surviving constraints hold
  unchanged: compile-only through the text2sql2 orchestrator with the
  editor-delivery ops (its SD1), grounding owned by the ADR-0139 semantic
  layer (SD4), the nanopass canonical dialect as the target (SD7). The
  orchestrator's `LLMClientI` is implemented over the bus client, and the
  play consumer forwards the sensitivity label of the results a question
  was composed against (SD3).
- The `boxer text2sql` CLI is not an app and keeps calling `openaichat`
  directly; the CLI is host-side code.

### SD7 — Deferred, recorded

A streaming verb; a bodies kind beside `llmCall` (SD4); long completions as
a watchbill job kind
([ADR-0223](./0223-watchbill-durable-work-on-facts.md)) so a run survives
the window; attribute masking at the SD3 point; the external tool surface
over MCP; a Mount-time prompt so non-sticky means something; per-purpose
grants (`llm.complete.<purpose>`) if a deployment ever wants to allow
transformation but not free-form asking.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `llm.>` subject family | new, request/reply (SD1) | ADR-0026 §SD3 taxonomy; capinspector's registry, classifier and help page |
| Wire forms | versioned CBOR structs through `buscodec`, the chlocal broker's shape, carrying `openaichat`'s message model as is — a nested request would flatten into a dozen parallel facts columns for no reader's benefit | nothing generated; the call record (SD4) is the flat row |
| Env registry (ADR-0009) | `BOXER_LLM_ENDPOINT/MODEL/APIKEY/MAXTOKENS/TIMEOUT/KEEP_MESSAGES` added; `BOXER_MDEDIT_LLM_*` retired | `doc/env-vars.md` regeneration; any launch script setting the old names |
| `Manifest.Caps` of mdedit and play | +`llm.ClientCaps()`, non-sticky | the capslock app set (mdedit's transform package loses its network capability) |
| `llm/promptbook` | the ADR-0216 §SD2 book mechanism, lifted from `apps/mdedit/transform`, with three scopes added for play | mdedit's package becomes its book plus aliases; the corpus gate tests |
| play's tab set | +`model` (dock id 34), an editor tool beside Snippets | the tab-count pins; the panes menu |
| `text2sql2/orchestrator` | +`ToolClientI`, `ToolExecutorI`, `ToolObserverI`, `Config.Tools`, `Validate` | the openaichat adapter (now a ToolClientI); the ollama adapter stays single-shot |
| `Manifest.Caps` of play | +`keelson.query.sql_passes`, sticky, for the model's reads | the cap-count pin |
| `keelson()` table set | +`llm_calls`, +`llm_prompts` (SD4) | the introspection table docs |
| Runtime vocabulary (`runtime/vocab`) | `runtimeKindLlmCall` and the `llmCall…` cohort, 102–121 | the assignments golden; the `llmfacts` store regenerates from them |
| `boxer.facts` kinds | +`llmCall`, append-shaped, externally provisioned | nothing in chstore; `VerifySchema` is the guard |
| the `llm` runtime package | new service and client | hostboot wiring |

## Alternatives

The QOC section carries the killed options. Two more were weighed:

- **Keep ADR-0120's panel and add the capability under it.** Rejected:
  the panel's decisions that were about the *shape* of an app-side LLM
  surface (sibling package, env gate, config names, bespoke UI) are all
  replaced here, and the ones about *generation* (compile-only, grounding,
  DSL target) are constraints on a consumer, not a panel. A transformation
  book already exists as a shipped shape.
- **Fold this into ADR-0139.** Rejected: the semantic layer is engine-side
  content with no dependency on the runtime; the capability is runtime
  policy. They meet at SD5 and nowhere else.

## Consequences

### Positive

- A model call is a declared, audited request with the app as sender, and
  the provider is configured once per host.
- One place exists where "may this reach a model" is decided, with the
  sealed-data rule on day one.
- A model's tools are bounded by the app's manifest without a delegation
  primitive.

### Negative

- One transport bound: a completion is one reply under a request timeout
  the caller must set long enough for a local model (ADR-0216 chose 120 s),
  and a mid-flight cancel does not reach the provider.
- The tool loop crosses the bus once per model turn; an agentic question
  with a dozen introspection calls is a dozen round trips. Loopback bus
  cost, but recorded.
- The sensitivity label is declared, not derived; a consumer that forgets
  to forward it sends confined content as ordinary. SD3 makes that a
  consumer bug with one place to look, not a new class of bug.

### Neutral

- mdedit's shipped behaviour does not change from the user's side; its
  configuration names do.
- Without a Mount-time prompt the non-sticky flag is inert, as it is for
  ADR-0185.

## Migration — Tier 1

mdedit's transform package is the one shipped consumer. Its five
environment variables are retired in favour of `BOXER_LLM_*`; a host that
still sets the old names sees no transform surface and a registry
diagnostic naming the new ones. `ADR-0120` is withdrawn and `ADR-0139`
is revised in place; nothing built cites either.

## Verification plan — Tier 1

- **Lane: default `go test`.** The service over a fake `openaichat.ClientI`:
  `describe` reports the configured model and refuses when none; a
  confined request is refused against a non-loopback endpoint and served
  against a loopback one; a completion lands one fact row; tool calls come
  back unexecuted. mdedit's transform tests run against the bus client with
  a stub service.
- **Lane: capslock gate.** mdedit reports no `CAPABILITY_NETWORK`; the
  `llm` runtime package is host-side and outside the app set. Green on
  2026-09-23.
- **Live.** A transformation in mdedit against LM Studio or Ollama through
  the host configuration; `keelson('llm_calls')` shows the row.

## Milestones

- **M1 — the family and the service.** ✓ `llm.describe` / `llm.complete`,
  the wire, `BOXER_LLM_*`, hostboot wiring, capinspector entry; mdedit
  migrated.
- **M2 — the record.** ✓ `llm_calls` provider over the in-process record;
  the durable kind deferred.
- **M3 — play's transformation book.** ✓ `explain`, `fix this error`, `ask`
  over the orchestrator with `LLMClientI` on the bus. Built 2026-09-23:
  the prompt book lifted out of mdedit into `llm/promptbook` (mdedit keeps
  its book and the names it reads them by), play's three documents under
  its Model tab, an explain as one completion rendered as markdown, a fix
  and an ask compiled through the orchestrator with the T0 schema harvest
  of the pinned endpoint as grounding until the ADR-0139 layer exists,
  Insert / Replace over the delivery ops, and the buffer's dispatch label
  forwarded as the request's sensitivity.
- **M4 — the tool loop.** ✓ ADR-0139 §SD9 in the orchestrator, tools
  executed through the app's grants. Built 2026-09-23: `ToolClientI` and
  `ToolExecutorI` beside `LLMClientI`, a per-question call budget, the
  tool history kept across repair attempts, an optional `ToolObserverI`;
  play's executor offers `list_tables`, `describe_table`, `validate_sql`
  (pure nanopass) and `keelson_query` over the introspection tables the
  manifest grants (`sql_passes`), every call run in play's process.

## Status

Accepted 2026-09-23, on the build and its tests; the live check against a
model is still outstanding, since no endpoint ran where it was built.
Consolidates the app-side half of ADR-0120 (withdrawn
the same day; its evidence and generation constraints survive here and in
ADR-0139) and takes over ADR-0139 §SD8's guarded executor as SD5.

M1, M2 and M3 built the same day: the family, the service under
`runtime.llm` with `BOXER_LLM_*`, the wire, hostboot and capinspector
wiring, `keelson('llm_calls')` over the in-process record, mdedit migrated
— its transform package completes through the bus client, its five
variables are gone, and `llm.describe` gates the surface — and play's
Model tab over the shared prompt book; M4, the tool loop, the same day.
Two deviations from the text as first proposed are recorded in SD2's wire
row and SD4. Neither consumer has been checked live against a model.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way)
for the edit-policy tiers.

## Updates

### 2026-09-23 — the durable `llmCall` kind

SD4's deferral is closed: `llm/llmfacts` is a facts-bound generated store
over the runtime vocabulary's new cohort, written by the service beside
its ring wherever the host's persist backend reaches `boxer.facts`. The
bodies kind stays deferred, and the reason is recorded in SD4.

### 2026-09-27 — `llm.cancel`, and the requester's wait holds

The in-process bus runs a handler on the publisher's goroutine, so a
completion answered inline held the requester for the whole provider call:
neither `Client.Timeout` nor the caller's context could end the wait, and
only the caller's deadline reached the service. The service now answers
`llm.complete` off the requester's goroutine, and a request carries a
cancel key the client mints. Cancelling the caller's context returns at
once and publishes `llm.cancel` with the key, which stops the provider
call; the key is scoped to the sender, so one app cannot stop another's
call. The verb falls under the existing `llm.*` grant. `Service.Close`
cancels the calls in flight and waits for them.

### 2026-10-02 — trusted hosts

§SD3's locality exemption had one form, a loopback endpoint, so a model on
another machine the deployment controls — a GPU box on the LAN — could take
confined content only through an SSH tunnel to `localhost`.
`BOXER_LLM_TRUSTED_HOSTS` lists endpoint hosts, by name or IP and without
port, that the wall treats as it treats loopback. It is narrow by
construction: a host matches by its exact name, never as a suffix; nothing
else about the wall changes; and a provider whose host is not listed is
refused as before, the refusal now saying "neither loopback nor a trusted
host". It is visible: the service logs a warning at start, `llm.describe`
reports `trusted` beside `local`, and the chat's model line says "trusted
host". The agent service reads `local` (ADR-0269 §SD7), so a trusted host's
model also reads confined results rather than handles. The list is the
deployment's declaration that the host is its own; prefer an `https`
endpoint, since the wall does not see the transport.

### 2026-10-02 — a question to a query is the coordinator's

§SD6 gave play's Model tab three prompts. `ask` is withdrawn from the book:
the chat app of [ADR-0265](./0265-chat-app-over-retained-model-calls.md),
driving a shared play window under ADR-0269, covers what it did and what
ADR-0120 deferred — several turns, a model that sees the result it asked
for — and the two paths would otherwise each need the grounding of
ADR-0139. What the coordinator lacked was what M4 had given the tab: schema
reads and a validate that run nothing. Those are now play operations
(ADR-0270, update of this date), with leeway sections and handles added, so
a coordinator explores without writing into the person's buffer.

The trade is recorded rather than hidden. The tab's `ask` never ran
generated SQL; a coordinator's `run` does, bounded by the task grant and
play's agent limits rather than by a preview. `explain` and `fix this
error` stay, as one-click transformations over the buffer, with the M4 tool
loop behind `fix`.

### 2026-10-03 — a failure names its call

A failed or refused completion now says which row of the call record it
is: a refusal's reply carries the call id, and the client returns a
provider failure as `llm.CallError` — the failure kind, the provider's
reason, the call id and the elapsed time — which unwraps to the
`openaichat` sentinel it was, so classification by `errors.Is` is
unchanged. `RefusedError` gained the call id; `llm.CallIdOf` reads it from
either. A caller can show where a failure is recorded and open it, as the
chat app does (ADR-0265 §SD4). A failure that never reached the service — a
bus timeout, a cancel before the reply — has no call id.

### 2026-10-03 — `llm.describe` reports the context size

`llm.describe` reports the model's context size — what a whole request,
prompt and answer, has to fit — and where the figure came from:
`BOXER_LLM_CONTEXT_TOKENS` when the deployment states it, otherwise one
request for the endpoint's model list at service start, read from the field
the server reports it in (`loaded_context_length`, `max_model_len`,
`context_length` and the like; `ProbeContextTokens`). The model list of
the OpenAI API names none, and the size then stays unknown (0). The probe
is skipped when the service's client replaces the endpoint, as the scripted
model and tests do. A chat uses the size to say how full its conversation
is (ADR-0265 §SD4); the service itself enforces nothing with it.

### 2026-10-03 — an answer cut off before any text says why

An answer the provider ends early with no text — `finish_reason` `length` or
`content_filter` — came back as the generic "completion did not finish
normally", classed `other`. A reasoning model that spends the whole ceiling
thinking produced exactly that on a one-line question. Such a failure is now
the kind `incomplete`, unwrapping to `openaichat.ErrIncompleteCompletion`,
and its reason — on the reply and on the call record — says how the answer
ended, the output tokens it spent against the call's ceiling
(`BOXER_LLM_MAXTOKENS` when the request names none), and whether the model
spent them reasoning. The reasoning text returns on `CallError.Reasoning`
for inspection. An early end that does carry text is still an answer marked
`Incomplete`, as before.

### 2026-10-04 — the call record is a trail row

The `llmCall` row of §SD4 is written through the audit trail's recorder
([ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md)): who asked is the row's `Origin` component — run, app and
window — and the conversation, turn and round a request names are recorded on
either subject. Each call also writes a row per new message, without text,
before the request is sent to the provider; `BOXER_TRAIL_REQUIRED` decides
whether a call proceeds when that write fails. The row gains the provider's
completion id and reported model, a digest of the tools offered, and the token
ceiling. `keelson('llm_calls')` shows the same, and whether a call's rows are
durable. `llm/llmfacts` is gone; the store is `runtime/trail`.

### 2026-10-06 — `BOXER_LLM_TIMEOUT` governs the client's wait too

`BOXER_LLM_TIMEOUT` used to bound the service alone: a client that named
no `Client.Timeout` waited a fixed `DefaultTimeout`, so a deployment that
raised the variable for a slow local model still saw its apps give up
first, and the provider call ran on to the service's bound for an answer
no one read. `llm.describe` now reports the service's bound, and such a
client waits that long plus `ReplyMargin`, so the caller receives the
service's timeout with its call id. A client whose wait expires for any
reason publishes `llm.cancel`, as it already did when its context ended.
An explicit `Client.Timeout` or an earlier context deadline still wins.

### 2026-10-07 — a request carries provider-specific members

`Request.Extra` carries members the service merges verbatim into the
provider's request, as `openaichat.CompletionRequest.Extra` does. A
downstream that moved its own calls onto the service sends two of them to a
local llama.cpp server: `dry_multiplier` 0, because a DRY penalty tuned for
chat corrupts the verbatim quotes an extraction or a cited answer copies from
its context, and `chat_template_kwargs.enable_thinking` false, because
`EnableThinking` false omits the kwarg and a chat template that defaults
reasoning on then spends the whole token ceiling thinking. The members cross
the bus as one JSON object, so a nested member keeps its shape through the
CBOR codec. The host still names the model: a member that collides with one
the request sets fails the encode, and a provider that rejects members it does
not know fails the call. The call record does not keep the members, as it
keeps none of the sampling settings.

### 2026-10-07 — play's Model tab and the text2sql packages are removed

§SD6's play consumer is withdrawn. After the 2026-10-02 update it held
`explain` and `fix this error`, both of which a chat driving a shared play
window does with play's own operations. Its tool loop had become a second,
weaker copy of those operations' `list_tables` and `describe_table`, agents
could not reach it, and it was never checked live against a model. The
property the update kept it for, a fix that runs nothing, is a chat whose
ceiling stops at *edit* ([ADR-0280](./0280-a-ceiling-on-what-a-chats-model-may-do-scored-on-a-ladder.md)).
Play no longer declares `llm.complete` or the `keelson.query` grant on
`sql_passes`; dock tab id 34 is retired. mdedit remains the prompt-book
consumer.

The tab was the only caller of the `text2sql2` orchestrator, so §SD6's
"compile-only through the text2sql2 orchestrator" and §SD5's loop in it have
no subject left. The `text2sql2` and `text2sql` packages are deleted; the
Surfaces row and the References entry that name the orchestrator describe
code that is gone. `Validate` moved into play as the check behind
`validate_sql`. The `boxer text2sql` CLI §SD6 left on `openaichat`
in fact called a local Ollama server directly, beside this service, and
goes too. The service still returns tool calls unexecuted for the caller
to run, as §SD5 decided; the loop that remains is the chat's
([ADR-0265](./0265-chat-app-over-retained-model-calls.md)), whose tools are
other apps' operations run under a task grant
([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)).

### 2026-10-11 — the client grant is the harness's

[ADR-0318](./0318-model-inference-is-the-harnesss-apps-expose-operations.md)
narrows SD1's "an app declares the grant": the agentic harness is the one
app that holds `llm.ClientCaps`, and another app that wants model work done
on its content exposes operations the harness drives. mdedit, the first
consumer this record names, no longer holds the grant. The rule is not
enforced; the service still answers any app whose manifest declares it.

### 2026-10-28 — streaming lands beside the reply

The streaming verb SD1 and SD7 deferred is
[ADR-0286](./0286-streamed-model-answers-over-a-private-inbox.md), with the
chat as its first consumer. It rides neither the frame contract nor the
task progress subjects SD1 named: a request may name a private inbox the
service publishes advisory deltas to, and the one reply stays the answer.

### 2026-11-19 — a third verb, `llm.transcribe`, on a route of its own

The family gains speech to text,
[ADR-0383](./0383-speech-to-text-as-an-llm-verb-a-transcription-route-of-its-own-the-openai-and-vllm-shape-one-transcript.md):
a transcription route configured apart from SD2's one provider, under the same `llm.*` grant. SD3's policy point is now one
function both verbs call rather than code inline in the completion's
handler, so "the only such function in the tree" holds for both.

### 2026-11-28 — §SD2 has two lanes

The host's one provider becomes two lanes, near and far ([ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md) (proposed)). The
variables of §SD2 are the near lane, and a `BOXER_LLM_FAR_*` copy
configures the far lane; `llm.Request.Route` names the lane a call goes
to, and a lane the host does not configure is refused by name. §SD3's wall
is evaluated for the lane a call names, and `describe` lists the lanes.

### 2026-12-11 — a completion names its conversation to a local endpoint

A completion whose request carries a conversation sends it as the
`X-DS4-Session` header ([`llm.SessionHeader`](../../public/keelson/runtime/llm/lanes.go)),
which the ds4 server uses to label its records per conversation and turn,
among them which MoE experts each request routed to. Other servers ignore
the header. It goes only to a lane that §SD3's wall counts as local
(loopback or a trusted host): a conversation id is a correlation key a
remote provider has no use for. An id no header value may carry (a control
character) is dropped rather than failing the call. The header travels
outside the body, so the prompt size, the canaries and an approval's
digest are unchanged; `openaichat.CompletionRequest.Headers` carries it, and
the client's own `Content-Type`, `Accept` and `Authorization` win over a
header of the same name.

### 2026-12-13 — a side call goes by a name of its own

A server may keep a conversation's state for the requests under its
name: a request under the name a slot holds then stays in that slot even
where it shares little with it, on the reading that the conversation
rewrote its own history. A call that belongs to a conversation without
continuing its messages, such as the chat's title call, went out under
the conversation's name with a prompt of its own, and was given the
conversation's slot; the next turn then read its history again.
`llm.Request.SideCall` names such a call, and the header carries
`<conversation>/<side call>` for it. Records are unchanged: the call
row, the trail and the ration accounts keep the conversation's id. A
sub-run's conversation id already has that slash form
(`<conversation>/subrun/<key>`), so a server may read a name that
extends another by `/…` as that conversation's child. The rule that a
server should not give up a parent's state for its own child is the
server's to make; this record only fixes the form of the name.

### 2026-12-13 — the name header is a lane setting

The header a completion names its conversation with is named by a setting
of the lane (`BOXER_LLM_SESSION_HEADER`, `BOXER_LLM_FAR_SESSION_HEADER`),
`X-Boxer-Session` by default
([`llm.DefaultSessionHeader`](../../public/keelson/runtime/llm/lanes.go)),
and its meaning is specified by ADR-0420 (proposed) §SD2 and §SD7 for any
server. A deployment whose server reads another name sets the lane's
variable to it; a server that reads the name the entry of 2026-12-11
gives receives unnamed calls until it does. The value `none` sends no
name, which a deployment sets for a remote provider it lists as trusted:
§SD3's wall counts such a provider as local, so its calls would carry the
conversation's name. A name that is not a header name, or one the client
sets itself, is refused when the lane is built.

## References

- [ADR-0026](./0026-app-runtime-and-capability-subjects.md) — §SD3 the taxonomy this family joins, §SD7 the broker, §SD10 capslock.
- [ADR-0253](./0253-introspection-table-reads-as-a-bus-capability.md) — the same move for table reads; the grants a model's tools run under.
- [ADR-0216](./0216-mdedit-llm-transformations.md) — the shipped consumer; the transformation-book shape play adopts.
- [ADR-0120](./0120-play-natural-language-ask-panel.md) (withdrawn) — the evidence review and the generation constraints SD6 keeps.
- [ADR-0139](./0139-semantic-layer-text2dsl.md) (deferred) — grounding, and the tool protocol SD5 places.
- [ADR-0145](./0145-sealed-app-data.md) — the sensitivity label and the locality rule SD3 copies.
- [ADR-0090](./0090-sysmetrics-pubsub-data-plane.md) §SD8 — the masking rule SD3 is built to hold.
- [ADR-0165](./0165-imzero2-tile-transport-over-fffi2.md) O3, [ADR-0204](./0204-leaflet-map-core-port.md) §SD4 — the HTTP facility this does not wait for.
- [aiops-operability](../explanation/aiops-operability.md) R14 — model context is an egress.
- `public/llm/openaichat` — the client the service wraps; `public/db/clickhouse/text2sql2/orchestrator` — the loop SD5 places.
