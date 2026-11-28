---
type: adr
status: proposed
date: 2026-11-28
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0412: Sub-runs — a fresh-context run the harness starts for the model, inside the conversation's window, under a narrowed grant

## Context

The design note lists delegation as S13, "sub-runs, forks, handoffs", and
records nothing built ([agent-harness](../adr-background-work/agent-harness.md)
§2.7). A consumer wants a model that plans and hands parts of the work to
workers. Each worker starts from a fresh context, holding only the part it was
given, and the manager and the workers coordinate only through a small shared
document.

On 2026-11-28 the tree offered such a consumer no sanctioned path:

- The chat's loop cannot be reused. Its coordinator and turn function are
  unexported, and its catalog offers only observation
  ([ADR-0265](./0265-chat-app-over-retained-model-calls.md) §SD8).
- A second model caller would break
  [ADR-0318](./0318-model-inference-is-the-harnesss-apps-expose-operations.md)
  §SD1: the harness is the one holder of the model capability, which keeps the
  approvals, ceilings, journal and labels in one place.
- `agentrun.Entry.Parent` is reserved for branching inside one run. It is an
  ordinal in that run, not a link between runs.
- Window-less runs stay out by
  [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)
  §SD11. ADR-0358 deferred child threads until someone answers who holds
  authority once the window is gone.

So the work has to be the harness's own. Two further facts constrain the
design:

- **"Delegation" is taken.** In the agent package, in the model service and
  in the trail's `delegation` component, the word already names the person's
  task grant
  ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
  §SD6). This record uses **sub-run** instead.
- **Read-only is narrower than it sounds.** Play's `query` is a command, with
  effect `run` and fork class `per-instance`. A worker restricted to queries
  can read state but cannot run SQL in a play window it shares with others,
  by the rule of
  [ADR-0315](./0315-coordinator-tools-as-operation-specs-and-a-contract-for-stateful-tools.md)
  §SD5: explore read-only, commit once.

## Decision

We will give the coordinator a tool, `subrun`, that hands a **brief** to a
**sub-run**: a new journal run in the same window and process. The sub-run
starts from a fresh context and is linked on its run row to the call that
started it. It runs on a lane chosen as in
[ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md)
(proposed), under a task derived from the parent's grant that can only narrow
it, and within limits of its own. Its result returns through ADR-0358: a
pending outcome, then `completed`, then a note, then a wake. Parent and
sub-runs share one state, the conversation's artefact, under its
base-revision rule. A sub-run ends when its window or conversation does. That
is the answer for this record to the question of authority after the window
closes: there is no after.

### SD1 — The tool

`subrun` is a tool in the coordinator's registry, in a group that is offered
only when sub-runs are on for the conversation. For the plain chat that is a
setting fixed at the first send, as Apps and Artefact are, because the tools
are declared in the first request. Its seed is `BOXER_CHAT_SUBRUNS`, off by
default. For a chatlet it is the `subruns` key (SD12).

The tool takes:

- `brief`: the work, required, bounded in bytes;
- `title`: what every tool takes;
- `artefact`: `read` or `write`, at most what the conversation allows;
- `rounds`: at most the limit.

The arguments are a Go type whose schema comes from the reflection walk that
operation arguments use. The tool is not an `OperationSpec`, because the
coordinator's tools are not operation specs yet (ADR-0315 §SD1, deferred
there).

The call waits for the call wait of ADR-0358 §SD3. A sub-run that ends within
it answers directly. One still working is `pending`.

### SD2 — A sub-run is a run of its own, linked on its row

The run row gains `ParentRun` and `ParentKey`: the parent's run and the key of
the `subrun` call. Both are immutable and enter the run's digest seed beside
its conversation and owner, so a sub-run cannot be moved to another parent
later. A run without a parent seeds as it did. The sub-run's conversation id
is derived from the parent's and the key, so its trail rows sort under the
parent even where the journal is not joined. Its owner app and coordinator
window are the parent's. The conversation list does not show it, and it is
reached from the parent's transcript.

`Entry.Parent` is not used. Each run has one writer
([ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)
§SD9), and sub-runs work at the same time as their parent. A branch inside
the parent's run would interleave several writers in one chain of ordinals,
and a fresh context would require the projection to exclude most of the run
it reads.

### SD3 — A fresh context: the sub-run's journal and nothing else

A sub-run's projection reads only its own entries. It begins with:

- the sections of a prompt book the harness keeps for sub-runs;
- the tools entry for its tool set (SD4);
- the brief.

The brief is a new entry kind, `brief`, which takes the next ordinal of the
closed enum. It projects in the user role. It carries the writer metadata of
ADR-0311 §SD4, naming the parent run, turn and ordinal that wrote it, and the
parent's label at the moment of the hand-off.

A new kind is needed because neither existing kind fits:

- **`user`** is the person's. Stops fold acknowledgements over it
  ([ADR-0370](./0370-stops-declared-conditions-that-hold-or-end-a-conversation-each-a-query-over-its-run.md)
  §SD3), and ADR-0358 already refused to attribute words to the person.
- **`note`** projects as a system message. A request with no user turn is one
  that many chat templates refuse.

The chatlet's own section is not in the sub-run (Deferred). The brief is what
the worker knows.

### SD4 — Authority: a derived task that only narrows

The dispatcher gains `runtime.agent.derive`. The coordinator presents the
parent's handle, and the host makes a child task that the parent's grant
contains:

- the same actor instance and conversation;
- the parent's entries. On them only operations of class query are allowed,
  and only those whose fork class is `read-shared`;
- no destination at all: a read-shared query answers from the window's
  snapshot and reaches nothing a destination admits, so the narrowest grant
  that works holds none; in particular no `notify:<app>` destination, which
  would make the child a second listener whose copies nobody reads, and the
  dispatcher skips a derived task when it delivers a notification, as a
  second guard;
- calls counted against both the child's budget and the parent's;
- a deadline no later than the parent's;
- revocation whenever the parent's epoch moves.

**A second step, M2.** With `windows: open` (SD12), the child may also launch apps the parent may
launch. Each launch is counted against the parent's launch count. On a window
it opened itself, the child may run commands whose fork class is
`per-instance`, up to the parent's ceiling and never above it. Consequential
commands are never allowed. The first step, M1, ships without it: read-only
sub-runs and artefact reads and writes.

A child cannot `request`: a widening asked by a sub-run is refused, since a
sub-run never asks the person. Its tool set has no `ask_user`, no
`request_access` and no `subrun`, and a document may narrow it further. The
child is created with no dialog, because it only narrows. It is recorded as a
grant event, `derived`, and its row in `keelson('agent_grants')` names its
parent task.

A conversation with no task, Apps off, gives its sub-runs none either. They
can then work on the artefact alone.

The default is read-only: queries on the parent's windows, and reading the
artefact. A worker that has to run SQL needs `windows: open`, for the reason
the Context gives.

### SD5 — Limits of its own

Five limits are added to the profile. The starting values are to be set by
measurement:

- `SubrunsMax`: sub-runs running at once in one conversation, two at first;
- `SubrunRoundsMax`: rounds per sub-run;
- `SubrunTokensMax`: input plus output tokens, as reported, per sub-run;
- `SubrunBriefBytes` and `SubrunResultBytes`.

A sub-run that reaches its rounds or its tokens ends at the end of the call
that reached them, in form `limit`. A `subrun` call beyond `SubrunsMax` is
refused, with the count running.

Depth is one. A sub-run has no `subrun` tool. The profile records
`SubrunDepth` = 1 and refuses any other value until a record takes it up.

**A capability that is off leaves the fingerprint, the golden and what the
model receives unchanged.** The profile's fingerprint covers the registry's
tools except the sub-run group, and none of the limits above. A run's
fingerprint (ADR-0308 §SD5) adds the `subrun` tool and the five limits, with
the depth, only when sub-runs are on for that conversation, as it adds a
preset's digest only for a chatlet's run. A host that never turns sub-runs on
keeps every fingerprint it has. The cost is one ambiguity, stated here so it
is not mistaken for a defect: two profiles that differ only in their sub-run
limits share a profile fingerprint, so the call rows' profile reference and
`keelson('harness_profiles')`'s join do not tell them apart. A run with
sub-runs on is told apart by its run fingerprint, which a resume compares, and
`harness_profiles` lists the limits as fields.

### SD6 — The result returns through ADR-0358

The `subrun` call's outcome is `pending`. When the sub-run ends, a `completed`
entry is written under the call's key:

- its form is how the sub-run ended: `answered`, `limit`, `stopped`, `failed`
  or `unknown`;
- its body is the sub-run's final answer, cut to `SubrunResultBytes`, with one
  line of what the sub-run spent: rounds, tokens and lane;
- its label is the sub-run's run label at the end. If the sub-run read
  untrusted content, its answer is wrapped as untrusted, and the parent's
  taint follows (ADR-0269 §SD7).

The note and the wake are ADR-0358 §SD4–§SD5's. The inbox and `wakeDue` are
the path that notifications also use
([ADR-0411](./0411-notifications-an-app-a-task-holds-tells-the-harness-unasked-as-labelled-data-under-the-grant.md)
(proposed)). There is one change to §SD5: a sub-run's completion wakes the
parent even when the conversation holds no task. A completion of an operation
needs a task, because the model holds its grant through one. A sub-run's
completion is the harness's own work and needs none.

Several sub-runs may be outstanding at once, up to `SubrunsMax`. Several
`subrun` calls in one reply each return `pending` in turn, so this needs no
second tool mode.

### SD7 — Shared state is the artefact

A sub-run reads the conversation's artefact with the read tools of
[ADR-0282](./0282-chat-artefact-one-markdown-document-per-conversation.md)
§SD2. It writes only when the call asked for `write` and the conversation's
policy allows writes. Every write names its base revision, so two writers
that crossed see a conflict and read again.

Under *Ask first*, a sub-run's write becomes a proposal for the person to
decide, and the panel names the sub-run that made it. While one proposal
waits, another is refused.

The artefact gains a label: the join of the labels of the runs whose writes it
holds. A read raises the reader's label to it. In a conversation without
sub-runs, the only writer is the parent, whose label already includes its own
writes, so nothing changes there. The revision list names the run that made
each revision. There is no second shared store.

### SD8 — The sub-run's lane

The rule of ADR-0410 is asked about purpose `chat/subrun` at depth 1. The pins
take precedence in this order:

1. a chatlet's `subruns.lane`;
2. the conversation's pin, the chatlet's or the person's;
3. the rule.

The lane is fixed when the sub-run starts. Before any run is made, the harness
checks the lane against the brief's label, which is the parent's at the
hand-off. If the lane would not clear it, the `subrun` call is refused,
naming the pin or rule and the wall. A confined parent can therefore delegate
only to a lane its wall allows. That follows from the brief's label, with no
rule of its own.

### SD9 — Rations, moderator, trail

- **Rations.** A sub-run's model calls carry purpose `chat/subrun`, so they
  are charged to that purpose's account as well as to the lane's (ADR-0410
  §SD10) and the window's app and instance. A rule on the window covers its
  sub-runs.
- **The moderator.** A sub-run's calls come from its conversation's window
  and carry a conversation id of their own, so the repeat, rounds and context
  signals count each sub-run's turn apart from the parent's. Its escalation
  acts on the window (2026-11-28, found in building): it reaches the sub-run
  and the conversation alike — a stop ends the window's tasks, and a derived
  task ends with its parent — and cannot single out one sub-run.
- **The trail.** Call rows carry the sub-run's conversation and turn. Action
  rows name the child task in the trail's `delegation` component, and that
  task's grant row names its parent. The journal views join a sub-run to its
  parent through the run row.

### SD10 — Stop, stops, closing, restart

- **Stop.** The person's Stop ends the running turn and every running sub-run
  of the conversation, each in form `stopped`, and holds wakes back. This
  departs from ADR-0358 §SD6, which leaves an app's work running because the
  person holds that app's window and its cancel. A sub-run is the harness's
  own model work, and no other window holds a cancel for it. Each sub-run also
  has a Stop of its own.
- **Stops.** The stops in force in the conversation (ADR-0370) are in force in
  its sub-runs, checked by the same worker over each sub-run's own run. Nobody
  can answer a form held in a sub-run's name, so a stop whose action would
  wait for the person — `pause` or `ask` — ends the sub-run instead, as
  `stop` does: in form `stopped`, with the stop's name and reason in the
  `completed` entry and so in the note, and no question is put in the
  person's queue for it. `end` and `close` end the sub-run and act on the
  conversation, which the window lands as it lands its own turn's. Without
  this, a chatlet's stops could be escaped by delegating.
- **Closing.** Closing the window, or retiring the conversation, ends its
  sub-runs.
- **Restart.** After a restart, a pending outcome with no `completed` entry is
  settled `unknown` (ADR-0358 §SD6). The sub-run's run is never continued
  (ADR-0308 §SD11) and stays readable.

### SD11 — What the person sees

The `subrun` call's line shows its title, its lane, its state and the rounds
and tokens it has used. An expander shows the sub-run's transcript live and
read-only, in the step view the chat draws for its own turns, with the
sub-run's Stop. The bar counts the sub-runs that are running. Analytics
separates sub-run calls by their purpose.

### SD12 — Chatlet reach: three keys, each of which only narrows

- **`lane`** pins the conversation (ADR-0410 §SD8).
- **`subruns`** turns sub-runs on and bounds them. It is a map with the
  subkeys `max`, `rounds`, `tokens`, `lane`, `artefact` (`read` or `write`),
  `windows` (`off` or `open`) and `tools`, a list that narrows the sub-run's
  tool set. An unknown subkey is refused. Each value is the start and the most
  the person can move it to, and a value above the profile's limit is refused.
  Without the key, sub-runs are off.
- **`tools`** is a list that narrows the conversation's own tools. It names
  registry tools and direct operation tools. An unknown name is refused, and
  the list cannot add a tool. It does not govern the operations reached
  through `call_operation`, which the grant governs. It joins the preset's
  digest, so editing it leaves the chatlet's earlier conversations read-only,
  as a changed prompt does (ADR-0364 §SD3).

`watch` is not reused for any of these. It already means a watched
conversation.

### SD13 — Guards against the commonest failures of handed-off work

Published analyses of systems of cooperating models find step repetition
and a mismatch between what an agent says it did and what it did among the
most frequent failures (see References). Three rules answer them; each
holds only with sub-runs on.

- **The record says what a sub-run did.** The `completed` entry, and so the
  note the model reads, ends with a harness-written line: the rounds and
  tokens the sub-run spent, its lane, and the artefact revisions its run
  wrote, in order, or "none". The list comes from the artefact's revision
  record, which names the run per revision (SD7), never from the sub-run's
  text.
- **A repeated brief is refused mechanically.** A `subrun` call is refused
  when its brief, with whitespace runs collapsed and case kept, equals the
  brief of an earlier sub-run of the conversation, the artefact's head
  revision has not moved since that one started, and that one is still
  running or ended `answered` or `limit`; one that `failed`, was `stopped`
  or ended `unknown` may be issued again. A conversation with no artefact
  counts as revision 0, which nothing moves, so there only a changed brief
  makes a new attempt. The refusal names the earlier call and says to change
  the brief or the artefact. It is the tool's own check, not a stop of
  ADR-0370: a stop holds or ends a turn after the fact, while the guard
  refuses one call before any run is made, and its refusal is a tool result
  the model reads and a line the person sees in the transcript. A chatlet
  author reads the rule here and in the how-to; it is not configurable.
- **A sub-run states what it assumed.** It cannot ask the person, so its
  prompt requires its answer to end with a section headed "Assumptions:"
  listing what it assumed and could not settle, or the word none. This is
  prompt-level only: nothing parses or enforces the section. When an answer
  is longer than `SubrunResultBytes`, its head is cut, not its tail, so the
  assumptions are the part that survives.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| the coordinator's tool registry | `subrun`, in a group offered when sub-runs are on | the run fingerprint, only with sub-runs on; the preservation golden unchanged with sub-runs off |
| `agentrun.Run` | `ParentRun`, `ParentKey`; both in the seed | the journal store's generated code and DDL (additive); journal views |
| `agentrun` kinds | `brief` at the next ordinal, projecting as user | the kind golden; the projection's SQL and its Go twin (law L4) |
| `runtime.agent.derive`, `agent.Client.Derive` | added; grant event `derived`; `agent_grants` gains the parent | the dispatcher's decision table (ADR-0283) |
| fork classes (ADR-0315 §SD5) | enforced for child tasks | apps whose operations declare no fork class: refused to sub-runs |
| `chat.ProfileT` | `Subruns*` limits, `SubrunDepth` | in the run fingerprint only with sub-runs on (SD5); existing fingerprints unchanged |
| artefact (ADR-0282) | a label; revisions name their run | the panel |
| chatlet frontmatter | `subruns`, `tools` | `knownKeys` |
| ADR-0009 registry | `BOXER_CHAT_SUBRUNS` | `doc/env-vars.md` |

## Alternatives

- **Export the coordinator, or the turn function, for a consumer to drive.**
  Rejected by ADR-0318 §SD1. The consumer's loop would run beside the
  approvals, ceilings, labels and journal instead of under them.
- **A chat window per worker.** Rejected. Each window would need its own grant
  from the person, one dialog per worker. The person would see windows instead
  of one plan, and nothing would link a worker's run to the call that wanted
  it.
- **Agents inviting each other into channels, over a ledger of commands merged
  as operational transforms.** Rejected. It is a distributed protocol for a
  problem in which one program, the harness, starts every sub-run and one
  revisioned document holds the shared state. The base-revision rule already
  turns a crossed write into a conflict that the writer resolves by reading
  again.
- **A branch of the parent's run, on `Entry.Parent`.** Rejected under SD2.
- **Sub-runs on the parent's task handle, narrowed by the chat.** Rejected.
  The narrowing would be only as strong as the chat's code. The derived task
  puts it where every other limit is enforced, in the dispatcher.
- **A synchronous sub-run that holds the parent's turn.** Rejected for the
  reason ADR-0358 gives for long work.
- **A sub-run lane chosen by the model.** Deferred, with ADR-0410's model-
  chosen lane.
- **Fan-out with `candidate`, `verdict` and `select`** (S18). Not part of
  this record. Several sub-runs on one brief would be the candidates, but
  nothing would select among them: the design note's rule is no selection
  signal, no ensemble (agent-harness §5.4). It would need a verifier for the
  purpose, declared as a read-only act, and a selection rule as a query over
  `candidate` and `verdict` entries.

## Consequences

### Positive

- A model can plan and hand work to fresh contexts, and every model call stays
  inside the harness and its record.
- The grant a sub-run works under can be read in `agent_grants`, and it is
  contained in the parent's grant by construction.
- Notifications and sub-run results wake the parent by one path, with one set
  of limits.

### Negative

- More model calls per conversation, bounded by `SubrunsMax`, the per-sub-run
  limits, and the wakes limit on how often results restart the parent.
- A read-only worker cannot run SQL in a shared play window. Running it needs
  `windows: open`, which costs windows.
- Profiles that differ only in their sub-run limits share a profile
  fingerprint (SD5); the run fingerprint tells their sub-run conversations
  apart.

### Neutral

- A sub-run is a run, so every journal view, law and trail query covers it
  without change.

## Migration — Tier 1

- **Breaks.** No fingerprint changes: a conversation started before resumes
  as it did. Code that switches exhaustively over `agentrun.KindE`
  gains a case. An app's operations that declare no fork class are refused to
  sub-runs.
- **Path.** Declare fork classes on the operations a sub-run should reach.
- **Regeneration.** The journal store; the kind golden;
  `go generate ./public/config/env/...`.
- **Old shape.** Nothing is removed.

## Verification plan — Tier 1

- **Lane.** Default `go test`, on scripted models only.
  - A sub-run's first request holds only its own journal.
  - The brief projects as user and carries the parent's label and writer.
  - A `subrun` call that ends within the wait answers directly. A longer one
    is `pending`, then `completed`, then a note, then a wake, including in a
    conversation with no task.
  - A derived task refuses a command on a shared window, a widening, and a
    launch beyond the parent's count. It dies with the parent's epoch.
  - `SubrunsMax`, the rounds and the tokens each end or refuse.
  - The person's Stop ends every sub-run.
  - A preset's stop fires inside a sub-run.
  - Crossed artefact writes conflict.
  - A confined parent's `subrun` to a lane that does not clear is refused.
  - The kind golden gains `brief`. The preservation golden is unchanged.
- **What would fail.** A sub-run's request carrying any entry of its parent's.
  A child task reaching anything its parent cannot. A sub-run outliving its
  window.
- **Gap.** Whether briefs written by a model are good enough for a fresh
  context to do the work is for trials to measure.

## Milestones

- **M1 — Read-only sub-runs**, with the artefact read and written under its
  base-revision rule.
- **M2 — `windows: open`**: launches carved from the parent's and
  per-instance commands on the sub-run's own windows (SD4).

## Deferred

- **Window-less sub-runs and runs that outlive their window.** These need an
  authority that outlives the window, and ADR-0308 §SD11 keeps them out.
- **Depth greater than one.**
- **A worker section from the chatlet's document.**
- **A lane chosen by the model.**
- **Fan-out and selection.** See Alternatives for what they would need.

## Updates to accepted records

Applied on 2026-11-28 with the stage that built milestone M1, each as a
dated entry under the record's `## Updates`.

- **ADR-0269 — §SD6: a derived task.** "`runtime.agent.derive` makes a child
  task that the parent's grant contains: queries on its entries, read-shared
  only; launches and per-instance commands only as the coordinator allows;
  never a widening. It is revoked with the parent's epoch (ADR-0412)."
- **ADR-0308 — §SD2 and §SD11.** "`brief` is added as a kind, projecting in
  the user role. A sub-run (ADR-0412) is a run in its parent's window, linked
  on its row. It is not a window-less run, and nothing continues it after a
  restart."
- **ADR-0358 — §SD5, §SD6, Deferred.** "A sub-run's completion wakes the
  parent without a task. The person's Stop ends running sub-runs, unlike app
  work. Child threads are taken as sub-runs inside the window (ADR-0412)."
- **ADR-0282 — §SD1 and §SD2.** "The artefact carries the join of its
  writers' labels, and a sub-run may write under the base-revision rule."
- **ADR-0315 — §SD5.** "Fork classes are enforced for the child tasks of
  sub-runs."
- **ADR-0370 — §SD6.** "The stops in force in a conversation are in force in
  its sub-runs."
- **ADR-0364 — frontmatter keys.** "`subruns` and `tools` (ADR-0412 §SD12)."
- **ADR-0318 — §SD1 unchanged.** "Sub-runs are the harness's own model work;
  no second holder is introduced."

## Status

Proposed — awaiting review by the code owner. Milestone M1 is built
(2026-11-28) against scripted models only; M2 (`windows: open`) is not. What
building it found, which the sections above now say or which differs from
them:

- The sub-run's prompt is a section the chat keeps as a constant, not a
  document of the prompt book, since it is not offered for editing.
- A sub-run's first request carries, beside its section and its brief, the
  host's snapshot note on the shared artefact (where it stands), which the
  context injector writes for every run that holds one; nothing of the
  conversation's history reaches it.
- The brief, written by the conversation's model in another run, reaches the
  sub-run marked as recalled from that run, by ADR-0311 §SD4's re-entry rule;
  the Go fold and the SQL twin agree on it.
- The derived task's grant event is `approved`, decided by the host, with
  the parent named in its reason: the trail's event vocabulary is closed,
  and the `parent` column of `keelson('agent_grants')` carries the link.
- An untrusted result is held through a real read at the dispatcher (a
  read-shared query whose spec marks it untrusted comes back so to the
  derived task); the chat's half — the sub-run tainted, its answer wrapped,
  the conversation tainted — is tested with the taint set by hand.
- A stop that would hold a sub-run ends it (SD10), since no view shows a
  sub-run's form.
- On that date the window does not draw a sub-run's live transcript in an expander,
  nor a Stop button per sub-run, nor a count in the bar: the coordinator has
  each sub-run's Stop, the person's Stop ends them all, and the call's line
  names the sub-run, its lane and how it ended.
- The artefact's label joins the labels of the sub-runs' revisions only; the
  conversation's own writes carry its label already.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0265](./0265-chat-app-over-retained-model-calls.md) — the chat and its turn loop.
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) — the grant and its dispatcher.
- [ADR-0282](./0282-chat-artefact-one-markdown-document-per-conversation.md) — the artefact.
- [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md) — the journal, one writer per run, what stays out.
- [ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md) — labels and writer metadata.
- [ADR-0315](./0315-coordinator-tools-as-operation-specs-and-a-contract-for-stateful-tools.md) — fork classes.
- [ADR-0318](./0318-model-inference-is-the-harnesss-apps-expose-operations.md) — one holder of the model capability.
- [ADR-0358](./0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md) — pending, completed, note, wake.
- [ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md) — chatlets.
- [ADR-0370](./0370-stops-declared-conditions-that-hold-or-end-a-conversation-each-a-query-over-its-run.md) — stops.
- [ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md) (proposed) — lanes.
- [ADR-0411](./0411-notifications-an-app-a-task-holds-tells-the-harness-unasked-as-labelled-data-under-the-grant.md) (proposed) — notifications.
- [agent-harness](../adr-background-work/agent-harness.md) §1.4, §2.7 S13 and S18, §5.4, §6 — the design note.
- Related work, not drawn on: "zero-shot self-orchestration with ledger-based control", arXiv 2608.26480 — a manager model coordinating fresh-context workers through a shared ledger.
- Motivation for SD13: "Why Do Multi-Agent LLM Systems Fail?", arXiv 2503.13657 — among its most frequent failure modes, step repetition and a mismatch between reasoning and action.
