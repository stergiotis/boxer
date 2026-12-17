---
type: adr
status: accepted
date: 2026-12-14
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-17
---

# ADR-0427: A reply's calls run in order and share their journal appends

## Context

A model may ask for several tool calls in one reply. DeepSeek V4.1 Flash
does so routinely
([ADR-0426](./0426-reasoning-kept-in-the-journal-and-sent-back.md),
Context), and the chat's turn loop has accepted such replies since the
tool-mode seam of
[ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md)
§SD2: the seam's one element, `sequentialTools`, runs the calls one after
another. ADR-0310 gave each tool a parallel-safe flag and deferred
"parallel tool execution"; this record takes that question up.

For each call the loop wrote two journal entries, each in an append of its
own: the intent before the call leaves, the outcome after it returns
([ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)).

Where a tool round's time goes was read from a developer's journal store
on 2026-12-14, from the times of consecutive entries. This is an ad hoc
query over one machine's conversations against a local ClickHouse, not a
trial under [doc/trials](../trials/):

- A step that is one journal append and nothing else (a reply to its first
  intent, an outcome to the next intent) took 0.30 s at the median, 0.26 s
  at the tenth percentile and 0.5 s at the ninetieth. The SQL store reads
  and rewrites the run's row around the inserts of each append, whatever
  the append holds.
- A tool that works in the chat's own process (reading the artefact,
  listing windows) took 0.29 s from intent to outcome at the median: the
  append, and nothing measurable of its own.
- A call into a window (`call_operation`) took 0.47 s at the median and
  0.97 s at the ninetieth percentile: the append and about 0.2 s of its
  own at the median. Three in a thousand were still running when the wait
  of
  [ADR-0358](./0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md)
  ended.
- A model call took 2.7 s at the median.
- About one call in seven followed another call of the same reply.

So in these conversations a call's time was mostly the journal's: two
appends, 0.6 s, around work that took between nothing and 0.2 s. Running
the calls of a reply beside one another would have saved the 0.2 s and
kept the 0.6 s, since the store takes one append at a time.

Two more things were found while reading the loop:

- **A stopped turn made the rest of the reply's calls.** The loop did not
  look at the turn's context between calls. A call that goes through the
  bus fails under an ended context; a tool that runs in the chat's process
  does not see it. A test showed the artefact written after the person had
  stopped the turn during the call before.
- **The coordinator kept what the running call found in fields of its
  own**: whether it was refused, whether its result was untrusted, who
  wrote the result, who decided the call, its pending work, its title.
  They were reset per call and read once after it, and some fifty places
  in the chat's tools set them. Two paths outside any call set one of
  them too: reading a notification and ending a sub-run marked the
  conversation as having read untrusted text through the function that
  also marked the running call's result, so a call running at that moment
  had its outcome labelled untrusted whatever it returned. This was read
  from the code, not reproduced.

A later call of a reply is written before the model has seen an earlier
call's result, and the loop makes it whatever the earlier call ended in.
Whether that should stay so was looked at for calls into windows:

- A command expects the revisions of what it writes as the task last
  read them
  ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
  §SD1), and the dispatcher takes a command's own writes as read. So a
  second command of a reply on the same resource is applied after a first
  that was applied, and ends in `conflict` after a first that ended in
  `conflict`, unless it names revisions of its own or its operation
  expects none. A first call that was refused or failed changes nothing
  for the second.
- A developer's trail of agent actions was counted on 2026-12-14, from
  2026-10-04 on, test conversations left out; an ad hoc query like the
  one above, over calls into windows and none of the chat's own tools.
  About one in ten replies that called into a window held two or more
  calls into the same window. In about one in twelve of those an earlier
  call was refused or in conflict and later calls into that window
  followed. Of those later calls about six in ten completed. The most
  frequent pair by far was one operation asked twice with different
  arguments. After a call in `conflict`, each of the few later commands
  into that window ended in `conflict` too.

Nothing told the model any of this: the system prompt had no sentence on
how a reply's calls run, and the parallel-safe flag went into nothing the
model reads.

## Design space (QOC)

**Q1 — What shortens a round of several calls?**

| Option | Saves per extra call, at the medians above | Changes what is recorded | Size of the change |
| --- | --- | --- | --- |
| O1 — nothing | — | no | none |
| **O2 — a call's outcome goes into the next call's append** (chosen) | one append, 0.3 s | no: the same entries in the same order | the loop of `sequentialTools` |
| O3 — run parallel-safe calls beside one another | the calls' own time, 0 to 0.2 s | the order of intents and outcomes | per-call state off the coordinator, in every tool that sets it |
| O4 — all of a reply's intents in one append, then the calls | one append, 0.3 s | yes: a later call's intent no longer reflects an earlier call's result | the loop, and the laws that read intents |

**Q2 — What does a reply's later call do when the turn has ended?**

| Option | A stopped turn changes nothing more | The record says what ran |
| --- | --- | --- |
| O1 — is made (as before) | no | yes |
| **O2 — is not made; the turn ends as cancelled** (chosen) | yes | yes: a call that was not made has no intent |

**Q3 — What does a reply's later call do when an earlier call did not
complete?**

| Option | Calls withheld that would have completed, at the counts above | Calls spared that would not have |
| --- | --- | --- |
| **O1 — is made** (chosen, as before) | none | none |
| O2 — is not made when the two share a declared resource | about six in ten of those it stops | about four in ten, each cheap and answered with a reason |

## Decision

A reply's calls run one after another, in the reply's order. What a call
leaves to record is written together with the next call's intent. A turn
that has ended makes none of the calls that remain. What a call finds
travels with the call.

### SD1 — The calls of a reply run in order ✓

`sequentialTools` stays the tool mode's one element. The parallel-safe
flags stay declared and unread.

A reply's order carries meaning the model relies on: it asks for access,
opens a window and reads it in one reply, and the effect class and the
task recorded in a call's intent come from the calls before it. The
measured time a concurrent mode would save is small beside the journal's
(Context), and its cost is a change to every tool that reports through
the coordinator. SD5 says what would bring the question back.

A later call is made whatever an earlier one ended in, and answers for
itself (Q3). Withholding it would have withheld more calls that completed
than calls that did not, and the dependence that matters most, a write
that assumed an earlier write, is refused by the revisions of ADR-0269
§SD1.

### SD2 — An outcome is written with the next call's intent ✓

A call's endorsement, where it has one, and its outcome are held until the
next call's intent is ready, and the three are written in one append, in
that order. After the last call the outcome is written with the round's
screenshot entry, where there is one. A reply of N calls takes N + 1
appends, where it took 2N.

Nothing recorded changes: the entries, their order and their content are
those of one append per entry. An intent is recorded before its call
leaves, and an outcome before the call after it leaves. A pending call's
watcher starts once its outcome is written, as before.

What changes is how long an outcome is held in memory: until the next
call's effect class is known, which is a lookup and at most one request
for an app's catalog. A process that dies in between leaves an intent
without an outcome, which a resume already reports as a call that may
have run
([ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)
§SD4).

An entry's time is when it was written, so an outcome's time is up to
that much later than the call's end.

### SD3 — A turn that ended makes none of the remaining calls ✓

Before each call the loop looks at the turn's context. When it has ended,
what the call before left is written, no further call is made, and the
round ends with the context's error, so the turn lands as cancelled. A
call that was not made has no intent and no outcome when the round
returns; if the run is later resumed while that reply remains live,
`settleOpenCalls` ([`chat_resume.go`](../../apps/chat/chat_resume.go))
writes synthetic `never-dispatched` intents and `unknown` outcomes for any
unanswered calls so the projection never sends an orphan tool call.

### SD4 — What a call finds travels with the call ✓

A call's findings (Context) are written to a record of the call's own,
`callFrame` ([`chat_callframe.go`](../../apps/chat/chat_callframe.go),
backed by the UI-free
[`internal/harness.CallFrame`](../../apps/chat/internal/harness/harness.go)),
which the round makes, hands to the tool with the call's origin, and reads
once when it journals the outcome. The coordinator has no function left
that marks "the running call", so a tool can report only on the call it
runs and the compiler finds a tool that does not say which. What is the
conversation's, that it has read untrusted text or confined content, stays
on the coordinator; a notification and a sub-run's answer mark that and no
call.

A watcher that reads a pending call's result after its round has no call
to report to. Its completed entry carries its own label, as before.

### SD5 — Deferred, recorded

- **The other appends of a round.** A round of one call still takes four:
  the request, the reply, the intent, the outcome. Writing the reply with
  the first intent, and the last outcome with the next request, would
  halve them. Between each pair the loop does work that can write entries
  of its own or wait for the person (the stops after a reply; the notes,
  the compaction and the projection before a request), so it needs the
  writer to hold entries that are in the projection and not yet in the
  store. That changes when a reply is durable, and is a decision of its
  own.
- **Calls that run beside one another.** It becomes worth taking up when
  calls with time of their own are common in one reply: several queries
  into windows, or several sub-runs
  ([ADR-0412](./0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md)),
  each of which runs in turn. With SD4 a call's findings no longer stand
  in its way. It still needs a rule for which calls qualify, a rule for
  calls the dispatcher holds for the person, and an order for the
  journal's entries that does not depend on which call ended first. For
  calls into windows the catalog already holds a rule: two calls are
  coupled when one writes a resource the other reads or writes (ADR-0269
  §SD2), given that a command declares every resource it writes, an
  interpreter's session included
  ([ADR-0315](./0315-coordinator-tools-as-operation-specs-and-a-contract-for-stateful-tools.md)
  §SD2), and that a command declaring none is taken to write its whole
  window. The chat's own tools have the parallel-safe flag.
- **Telling the model how a reply's calls run.** One sentence in the
  coordinator's prompt, the same for every tool: the calls of a reply run
  in the order written, each to its end, and no result is seen until all
  have run, so a reply holds only calls that do not need one another's
  results. Prompt prose is tracked separately from structural
  compatibility (`ProfileT.ProseDigest`, ADR-0308/ADR-0310 updates of
  2026-12-17), so this remains deferred only until observed model
  behaviour motivates adding it. A line per direct tool, rendered from the
  operation's writes, would say more and costs a line per tool in every
  request; it waits for something that shows it changes what a model
  writes.
- **A limit on the calls of one reply.** There is none. Each result has
  its tool's budget; their sum has no bound.
- **Calls with the same id.** Two calls of one reply with one id, or with
  none, are each run and each answered under that id in live execution. On
  resume, `settleOpenCalls` keys empty-id calls by
  `trail.ToolKey(callId, index)` so they do not collide, while duplicate
  non-empty call ids still collide in `answered[call.Id]`. The vendor's
  API hands distinct ids; a self-hosted server is unchecked.

## Alternatives

- **Run parallel-safe calls beside one another** (Q1 O3). Deferred: see
  SD1 and SD5.
- **Write every intent of a reply first** (Q1 O4). Rejected: an intent
  records the effect class of its call and the task it runs under, and
  both can come from an earlier call of the same reply.
- **Make an append cheaper in the store.** Not looked at here. It would
  help every append, the two of a round's model call included, and is
  independent of this record.
- **Withhold a later call after a coupled call that did not complete**
  (Q3 O2), answering it with an outcome that names the earlier call.
  Rejected on the counts of Context; see SD1.
- **One call per reply, asked of the server.** Not taken: it is all or
  nothing per lane and gives up SD2's saving, and most replies of several
  calls were fine. Whether the lanes in use honour the switch was not
  checked.
- **Write outcomes without waiting for them.** Rejected: the model
  service and the dispatcher check the journal before they act
  ([ADR-0357](./0357-a-model-call-names-the-journal-entry-written-before-it.md),
  [ADR-0358](./0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md)
  §SD7), so an intent has to be in the store before its call leaves, and
  the entries before it with it.

## Consequences

### Positive

- A reply of several calls spends one append less per call after the
  first: 0.3 s each at the median read above.
- A stopped turn writes nothing to the artefact, and makes no other call
  in the chat's process, after the stop.
- An outcome's label comes from its own call alone.

### Negative

- A round of one call, the common case, is as slow as before.
- An outcome is durable slightly later than its call's end (SD2).
- The saving is inferred from the cost of an append. It was not measured
  after the change against a SQL store.

### Neutral

- The profile's fingerprint is unchanged: the tool mode keeps its name,
  and stored runs resume as before.
- The entries of a run written before and after this record have the same
  shape.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| [`sequentialTools`](../../apps/chat/chat_seams.go) | outcomes share the next intent's append; an ended turn stops the loop | — |
| The journal's entries | none in kind, order or content; an outcome's time is its append's | — |
| Chat tool frames ([`chat_callframe.go`](../../apps/chat/chat_callframe.go), [`internal/harness`](../../apps/chat/internal/harness/harness.go)) | a call's findings go to its `callFrame` (`internal/harness.CallFrame`); the coordinator's per-call setters are gone | every tool and helper that reported through them |

## Migration — Tier 1

None. No stored shape, variable or exported symbol changes.

## Open questions

- **OQ1 — What an append costs on other stores and machines.** The figures
  are one machine's. Where an append is cheap, SD2 saves little and costs
  nothing.
- **OQ2 — How often a reply holds several slow calls.** Not read from the
  store. It decides when the second item of SD5 is worth its change.
- **OQ3 — Whether the counts of later calls hold elsewhere.** They are one
  machine's, cover calls into windows only, and one app's operations made
  up most of the pairs.

## Verification plan — Tier 1

- **Lane.** The default `go test` of `apps/chat`.
- **What would fail.**
  - A reply of three calls: the store takes four appends that hold an
    intent or an outcome, in the shapes intent, outcome with intent,
    outcome with intent, outcome; the journal's entries are intent and
    outcome per call, in the reply's order.
  - A turn cancelled while the first of two calls waits: the second, a
    write to the artefact, is not made; the first call's outcome is
    recorded; no model call follows; the turn's error is the cancel.
  - A call's frame: marking the conversation from outside a call, or
    another call's result, leaves it unmarked; a call made without a frame
    keeps nothing and still runs.
  - The chat's existing tests of pending calls, endorsements, screenshots,
    labels and the journal's laws, which run through the same loop.
- **Gap.** Nothing times a round against a SQL store before and after.
  The figures of Context are not a trial.

## Status

Accepted 2026-12-17. SD2, SD3 and SD4 are built; SD1 is the state before
this record; nothing of SD5 is.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## References

- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) §SD1, §SD2 — revisions per resource; an operation's reads and writes
- [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md) — the journal, intents and outcomes, resume
- [ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md) §SD2 — the tool-mode seam and the parallel-safe flag
- [ADR-0315](./0315-coordinator-tools-as-operation-specs-and-a-contract-for-stateful-tools.md) §SD2 — a command declares every resource it writes
- [ADR-0357](./0357-a-model-call-names-the-journal-entry-written-before-it.md) — services check the journal before they act
- [ADR-0358](./0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md) — pending calls and their watchers
- [ADR-0426](./0426-reasoning-kept-in-the-journal-and-sent-back.md) — replies of several calls from DeepSeek V4.1
