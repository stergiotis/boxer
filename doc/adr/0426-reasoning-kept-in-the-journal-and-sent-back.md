---
type: adr
status: accepted
date: 2026-12-14
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-17
---

# ADR-0426: A reply's reasoning is kept in the journal and sent back with its message

## Context

Since [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)
every message a model receives is projected from the run journal. A
`KindReply` entry carries the reply's text (`Body`) and its tool calls
(`Calls`). The reasoning a reply came with is read by `openaichat`
(`Route.reasoningOf`, under the route's `ReasoningEcho`) and reaches three
places:

- `CompletionResponse.Reasoning`;
- the chat's step view, clipped to its tail (`stepReasoningMax`);
- the trail's `llmMessageReasoning` column
  ([ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md)).

Before this decision, reasoning did not reach the journal and nothing on
the way out carried it: `openaichat.Message` had no member for it and
`wireOutMessage` had none. Every request therefore replayed the earlier
assistant turns of a run, tool rounds included, without the reasoning that
produced them.

For most routes in use this matches what their chat templates do anyway.
The first model seen where it does not is DeepSeek V4.1 Flash (the
`DeepSeek-V4.1-Flash-1214` weights, `deepseek-flash` on the vendor's API).
Its model card, `encoding/encoding.py` (which the card names as
authoritative) with its tests, and the vendor's API documentation were read
on 2026-12-14. Nothing here was run against the model.

- The model makes **parallel tool calls**: several `invoke` elements in one
  `<｜DSML｜ calls>` block, which a server returns as the usual `tool_calls`
  array. The chat already runs such a reply's calls one after another and
  answers each by its `tool_call_id` (`sequentialTools`), and the client
  gathers streamed calls by index. This part needs no change.
- Without tools the encoding drops the reasoning of turns before the latest
  user message. **With tools declared it keeps every assistant turn's
  reasoning**, final answers included, read from `reasoning_content` and
  from no other key.
- The vendor's documentation states the same as a rule: with `tools`, the
  `reasoning_content` of every earlier assistant turn must be sent back,
  "even for turns where the model did not perform a tool call", and a
  request that omits it is answered with a 400. Without `tools` the member
  is ignored.
- A self-hosted server running the published encoding does not fail on a
  missing `reasoning_content`. It renders an empty reasoning block.

Probes against the vendor's API on 2026-12-14 (`deepseek-flash`, effort
`high`; ad hoc requests, not a trial under [doc/trials](../trials/)) showed
the rule as enforced to be narrower than as documented:

- Only assistant messages with tool calls **after the last user-role
  message** are checked.
- A checked message without the member is not refused when its call ids are
  ones the API issued: the server restores the reasoning, and the prompt
  has the token count it has with the member sent. With call ids the API
  did not issue, the request gets the documented 400.
  The restore worked for call ids 2 and 5 minutes old. Ids 10, 20 and 30
  minutes old were accepted too, on replies that had no reasoning to
  restore; older ids were not probed (Q5).
- Before the last user-role message nothing is checked and nothing is
  restored. Reasoning sent there is used; reasoning absent is left out
  without an error.
- An empty string satisfies the check and gives the model no reasoning.
  A tool round the model did not reason before still needs the member.
- The `reasoning` spelling is not read.

The chat app itself, run headless against this API the same day for two
turns of three model calls each, completed both: replies with three and
with two parallel calls were run and answered, and no request carried
reasoning.

So the chat runs against this API without an error in the probed cases, and
loses reasoning without saying so in two places: every earlier turn, and
the running turn's earlier rounds once a note or a screenshot follows a
tool result, since a late system message travels as a user turn under
`LateSystemFold`. It is refused when the call ids are not the API's own,
which a conversation moved onto this endpoint within a turn would send.
Against a self-hosted server the model sees its earlier calls without the
reasoning that led to them. What either costs in answer quality has not
been measured.

Which of the reasoning in a request the model reads is not the client's
to decide. The chat template, or the vendor's server in its place, builds
the prompt: the published encoding keeps every turn's reasoning when tools
are declared and the running turn's otherwise, and other models' templates
drop it. A client decides only whether the request holds it. A template
cannot use what was not sent, and reasoning sent to a template that drops
it costs request bytes and no context.

The harnesses the vendor documents for this model do not rely on the
restore. Claude Code, with which the vendor ran its coding benchmarks, and
Codex use the Messages and Responses shapes, where reasoning travels in
the assistant's own content. Clients on chat completions send
`reasoning_content` back on every assistant message.

The prompt cache is affected too. The cache holds a request's prefix, and
a turn's rounds are cached with their restored reasoning in them. In the
same probes, twelve two-turn conversations carried about 7,000 prompt
tokens of tool results into their second turn. With every reasoning sent
back, the second turn's first request was served from the cache but for
its new tail in 6 of 6. With none sent, the 2 conversations whose tool
round had reasoning lost the cache from that round on (384 tokens served
of about 7,100), and the 4 whose tool round had none kept it. The app's
own run showed the same break: its second turn's first request was served
from the cache up to the first tool round that had reasoning (1,027 of
5,123 prompt tokens missed). Run again with every reasoning sent back, it
missed 215 of 5,591. Each is one run.

## Design space (QOC)

**Q1 — Where is the reasoning kept, so a request can carry it?**

| Option | One source of input (ADR-0308) | Survives resume | Erasure and labels apply |
| --- | --- | --- | --- |
| **O1 — a component of the reply entry** (chosen) | yes | yes | yes, as for the body |
| O2 — read back from the trail | no: a second source | only where the trail kept text | the trail's, not the journal's |
| O3 — in the coordinator's memory | no | no: a resumed run projects other input than the live one did | no |

**Q2 — What goes back on the wire?**

| Option | Follows the published encoding | Needs the server to restore reasoning | The harness decides which turns | Usable where a server rejects the member |
| --- | --- | --- | --- | --- |
| O1 — nothing (as before) | no | yes | — | yes |
| O2 — only assistant turns that called tools | in part | no | yes, a second policy beside the template's | yes, if it can be turned off |
| **O3 — every assistant turn's reasoning, unless the lane says none** (chosen) | yes | no | no: the template does | yes |
| O4 — every assistant turn's reasoning, always | yes | no | no | no |

## Decision

Keep each reply's reasoning, whole, as part of its journal entry. Send it
back on every assistant message, in `reasoning_content`, and leave to the
model's template which of it is read. A lane can be told to send none.

### SD1 — The reply entry keeps the reasoning ✓

A `KindReply` entry gains a `Reasoning` member: the reasoning of the reply,
whole, not the step view's clipped tail. It is a vaulted component of its
own beside the body
([ADR-0320](./0320-journal-bodies-in-a-vault-committed-to-the-chain-under-a-per-entry-key.md),
its update of 2026-10-12): the vault record `ReasoningRow`, behind its own
commitment and opening. An erasure destroys it with the rest of the
entry's content. It carries the reply's label and writer fields
([ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md)
§SD4); reasoning can restate what a tool returned, and it is as trusted as
the reply.

It is kept for every reply, whatever the route declares, so a run written
under one route can be replayed under another. An empty reasoning adds no
component. The chain lists a commitment only for a component an entry has
([ADR-0325](./0325-the-journals-canonical-form-is-the-canonical-wire-over-its-rows.md)),
so an entry written before this record, or without reasoning, keeps its
canonical form and its digest. The vault table gains no column; its stamp
carries a new vocabulary digest.

### SD2 — A lane replays reasoning unless it is told not to ✓

`openaichat.Route` gains `ReasoningReplay`, a `ReasoningReplayE`:

- `ReasoningReplayNone`, the zero value: nothing goes back. A `Route`
  built in code, and every other user of the client package, behaves as
  before.
- `ReasoningReplayAll`: every assistant message goes back with the
  reasoning its reply entry holds, tool rounds and final answers alike.

The model service sets it per lane from `BOXER_LLM_REASONING_REPLAY` and
`BOXER_LLM_FAR_REASONING_REPLAY`, values `all` and `none`, default `all`.
The default is to send because the template decides what is read
(Context), so sending is wrong only for a server that rejects a message
member it does not know. No such server has been met; `none` is for one.
The service does not find out which it is talking to.

A message whose entry holds no reasoning goes back with the member empty.
The vendor's check accepts that, a tool round the model did not reason
before is common, and leaving the member out would hand the message to
the server's restore. No text is made up for it.

### SD3 — It travels as `reasoning_content` ✓

`openaichat.Message` gains `Reasoning`; `wireOutMessage` carries it as
`reasoning_content`, the only spelling the DeepSeek encoding reads. A route that
needs the other spelling, `reasoning`, is a second value added when an
endpoint is seen to need it (SD7, Q4).

### SD4 — The projection carries it, and the route encodes it ✓

The projection's `Message` carries an assistant message's reasoning, in the
fold and in the worker's SQL alike, and `projection.Encode` sets
`openaichat.Message.Reasoning` from it. A reply an edit replaced goes
without: the reasoning led to the text that was replaced. Whether a
message is sent with it is decided where the batch is encoded for a route
([ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md)
§SD4): under `ReasoningReplayNone` it is left out there. The projection
stays route-independent.

A message with reasoning has it in its digest; a message without keeps the
digest it had.

The service's estimate of a request's input (`tokenmeter.EstimateSent`)
counts reasoning where the lane replays it. The compaction plan's estimate
counts it whatever the lane does, since the projection does not know the
lane; where the lane sends none, or the template drops it, the plan is
sized too large until a provider's report anchors it again
([ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md) §SD3).
The context bar shows what the provider reported.

### SD5 — What identifies a request and a conversation ✓

A request's content digest, which its request entry records and the model
service checks
([ADR-0357](./0357-a-model-call-names-the-journal-entry-written-before-it.md)),
is over the messages as the app hands them over, reasoning included.

The hashes that say how much of a request a retained parent already holds
(ADR-0277 §SD3) stay without reasoning. They identify the logical
conversation, and an app that echoes a reply without its reasoning keeps
continuing its parent.

### SD6 — A call without arguments is echoed as the empty object ✓

The published encoding takes a call's `arguments` as a JSON string, which
is what the harness sends, but turns an empty string into a parameter
named `arguments`. The vendor's API hands `{}` for a call without
arguments (probed); a self-hosted server may hand the empty string. The
client sends `{}` for a call whose arguments are empty or blank, on every
route: the member is a JSON document in a string, and the empty string is
not one. Arguments the model sent are echoed as they came. The journal
keeps what the model sent.

### SD7 — Deferred, recorded

- **A narrower scope.** Sending reasoning only on tool rounds, or only for
  the running turn, would cost less context. The vendor's API accepts
  both; whether answers differ is not known. It is a further
  `ReasoningReplayE` value when that is.
- **The `reasoning` spelling.** As SD3.
- **A cap on replayed reasoning.** A long reasoning is sent whole. The meter
  makes the cost visible; a cap waits for a run where it is the problem,
  and for an endpoint that accepts shortened reasoning.
- **Finding out what a server takes.** Nothing probes an endpoint for
  whether it accepts the member, or reads a reply to see where its
  reasoning came from. The lane's variable is set by hand.
- **A compaction estimate per lane.** As SD4.
- **The other wire shapes.** See Alternatives.

Compaction
([ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md)) is
unchanged: the summariser reads bodies as before, and the reasoning of a
compacted prefix leaves the projection with it. A superseded reply's
reasoning goes with the reply.

## Alternatives

- **Read the reasoning from the trail** (Q1 O2). Rejected: the trail is the
  audit record, and ADR-0308 makes the journal the only source of model
  input. The trail also keeps text only for a retained request under a
  durable ceiling.
- **Keep it in memory for the running turn** (Q1 O3). Rejected: a resumed
  run would project different input from the live run that wrote the same
  journal.
- **Send only tool rounds' reasoning** (Q2 O2). Not chosen: the vendor's
  API accepted it in the probes and it kept the cache, but the
  documentation and the published encoding both cover final answers, and
  what leaving those out does to answers is unmeasured (SD7).
- **Always send all reasoning, with no way to turn it off** (Q2 O4).
  Rejected: a server that rejects the member could not be used at all.
- **Send nothing unless a lane asks.** Rejected: it rested on reasoning
  costing context wherever it is sent, which holds only where the template
  keeps it, and left a deployment to learn from lost reasoning that a
  variable was needed.
- **Send reasoning back only to an endpoint whose replies carried it in
  `reasoning_content`.** Not chosen: it needs no variable, but a tool round
  without reasoning still needs the member on the vendor's API, so the
  rule would have to remember the endpoint, not read the reply.
- **Speak the Messages or Responses shape to such an endpoint**, as Claude
  Code and Codex do. Not taken here: the harness has one wire, chat
  completions, and a second is a larger decision than this one. The
  journal component of SD1 is what either shape would read from.
- **Fill a missing reasoning with a placeholder**, a workaround seen in
  other clients. Rejected: it tells the model it reasoned what it did not.
- **Send the raw DSML or `<think>` text inside `content`.** Rejected: it
  depends on one model's template, and servers parse that text as the
  model's output, not as history.

## Consequences

### Positive

- The chat stops depending on an endpoint restoring reasoning from call
  ids, which the vendor's API does only for the running turn and only for
  ids it issued.
- On the vendor's API the second turn's prompt stays in the cache (6 of 6
  probed conversations, against 4 of 6 with nothing sent; see Context).
- A route whose encoding keeps reasoning can be given the history that
  encoding describes.
- The journal holds what the model reasoned, so a resumed run and a live
  run project the same input, and the reasoning is under the journal's
  labels and erasure.

### Negative

- The vault grows by each reply's reasoning, which is often longer than its
  body, on every route, including those that never replay it.
- Where the template keeps reasoning, every earlier turn's reasoning
  takes context; long runs reach compaction sooner.
- A server that rejects the member fails every request with an assistant
  message until its lane's variable says `none`.
- Requests grow by the reasoning on every lane that sends it, whether or
  not the model reads it.
- Whether replay improves answers on a self-hosted DeepSeek V4.1 is not
  known. This record makes it possible; it does not show it helps.

### Neutral

- A lane told `none`, and a `Route` built in code, send the same bytes as
  before.
- The trail's `llmMessageReasoning` is unchanged.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `agentrun.Entry`, its bus form and the vault | a `Reasoning` member; the vault record `ReasoningRow` and the membership `agentrunReasoningText` | the generated vault store, the vocabulary golden, the vault table's stamp |
| `keelson('agent_run_entries')`, `agentrun.EntriesArrow` | `reasoning` string column ([`introspect.go`](../../public/keelson/runtime/agentrun/introspect.go)) | SQL readers and stop queries over `agent_run_entries` |
| `projection.Message`, its digest, `projection.Encode` | an assistant message carries its reasoning | the worker's projection query and its `journal` input table |
| `openaichat.Message`, `openaichat.Route` (exported) | `Reasoning`; `ReasoningReplay` and `ReasoningReplayE` | the request's content digest (ADR-0357) |
| `BOXER_LLM_REASONING_REPLAY`, `BOXER_LLM_FAR_REASONING_REPLAY` | new, `all` (default) or `none` | [doc/env-vars.md](../env-vars.md) |
| The chat-completions request | `reasoning_content` on assistant messages, unless the lane says none | — |

## Migration — Tier 1

A host configured from the environment starts sending `reasoning_content`
on assistant messages. A server that rejects it needs its lane's variable
set to `none`.

Runs written before this record have no reasoning on their replies and
replay with the member empty. Code that builds `openaichat.Message` or
`openaichat.Route` values compiles unchanged; the new members' zero values
keep the old behaviour. A deployed vault table gains no column; its stamp
differs by the vocabulary digest.

## Open questions

- **Q3 — Which other models require or keep reasoning.** Only DeepSeek
  V4.1's encoding and API rule were read.
- **Q4 — What a self-hosted server passes through.** Not found in vLLM's
  documentation: whether `reasoning_content` on an input message reaches
  the prompt encoder, and which parser names serve V4.1's spaced DSML tags.
- **Q5 — How long the vendor's restore lasts.** See Context; beyond 30
  minutes it is not known. With reasoning sent back it no longer decides
  whether a resumed turn is accepted.

## Verification plan — Tier 1

- **Lane.** The default `go test` of `agentrun`, `projection`, `openaichat`,
  `keelson/runtime/llm` and `apps/chat`.
- **What would fail.**
  - The journal: a reply with reasoning reads back with it whole, over the
    bus and from a store; the reasoning has its own commitment and the
    body's is the one it had without; an erased entry has lost it and the
    chain still verifies.
  - The projection: the fold and the worker's SQL agree on which messages
    carry reasoning, on a fixed journal and on generated ones; an edited
    reply goes without; the corpus golden holds the digests of messages
    without reasoning.
  - The route: under `ReasoningReplayAll` the encoded request carries
    `reasoning_content` on every assistant message, empty where the
    message has none, and on no other message; the zero value's request
    equals the one for the same messages without reasoning, byte for byte.
  - The arguments: a call with empty or blank arguments is encoded with
    `{}`, and one with arguments as they came.
  - The lanes: read from the environment both replay, each until its own
    variable says `none`.
  - The chat: over two turns each reply's reasoning is in the journal, the
    second request's assistant message holds the first reply's, and the
    second call continues the first. Through tool rounds, a reply of
    several calls among them, every request carries the reasoning of every
    earlier reply; a second app resuming the run projects the same
    messages and sends the same reasoning.
- **Gap.** No test in the tree runs against a DeepSeek endpoint. The
  vendor's API was probed by hand (Context); a self-hosted server was not.
  Nothing measures answer quality. A trial under
  [doc/trials](../trials/) would be needed before any claim on it, and to
  make the cache figures citable.

## Status

Accepted 2026-12-17. SD1 to SD6 are built; nothing of SD7 is. The vendor's
API was probed the same day (Context); the probes are not in the tree.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md), [ADR-0309](./0309-context-projection-as-sql-over-the-journal-in-a-local-worker.md) — the journal as the only input, and its projection
- [ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md) §SD4, §SD5 — routes with declared capabilities, and the token meter
- [ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md) §SD3 — retained calls and message coverage
- [ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md), [ADR-0320](./0320-journal-bodies-in-a-vault-committed-to-the-chain-under-a-per-entry-key.md), [ADR-0325](./0325-the-journals-canonical-form-is-the-canonical-wire-over-its-rows.md) — labels, the vault, the canonical form
- [ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md) — compaction
- [ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md) — where a route is declared
- DeepSeek-V4.1-Flash-1214 on Hugging Face: model card, `encoding/encoding.py` and its tests (read 2026-12-14)
- DeepSeek API documentation: Thinking Mode, Anthropic API, and the agent integration pages (read 2026-12-14)
