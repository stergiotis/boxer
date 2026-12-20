---
type: adr
status: accepted
date: 2026-11-28
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-17
---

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
[ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md),
under a task derived from the parent's grant that can only narrow it, and
within limits of its own. Its result returns through ADR-0358: a pending
outcome, then `completed`, then a note, then a wake. Parent and sub-runs share
one state, the conversation's artefact, under its base-revision rule. A
sub-run ends when its window or conversation does. That is the answer for this
record to the question of authority after the window closes: there is no
after.

### SD1 — The tool ✓

`subrun` is a tool in the coordinator's registry, in a group that is offered
only when sub-runs are on for the conversation. For the plain chat that is a
setting fixed at the first send, as Apps and Artefact are, because the tools
are declared in the first request. Its seed is `BOXER_CHAT_SUBRUNS`, off by
default. For a chatlet it is the `subruns` key (SD12).

The tool takes:

- `brief`: the work, required, bounded in bytes;
- `kind`: `work`, `verify` or `consult` (SD14); `work` when left out;
- `title`: what every tool takes;
- `artefact`: `read` or `write`, at most what the conversation allows;
- `windows`: `off` or `open` (SD4), `off` when left out;
- `rounds`: at most the limit, and two at least.

The schema is written by hand beside the tool, as the coordinator's other
tools' are. The tool is not an `OperationSpec`, because the coordinator's
tools are not operation specs (ADR-0315 §SD1, deferred).

The call waits for the call wait of ADR-0358 §SD3. A sub-run that ends within
it answers directly: its answer is the call's result. One still working is
`pending`. Either way the sub-run's end is recorded the same (SD6).

### SD2 — A sub-run is a run of its own, linked on its row ✓

The run row gains `ParentRun` and `ParentKey`: the parent's run and the key of
the `subrun` call. Both are immutable — `agentrun/service.go` preserves them
across run updates — and enter the run's digest seed beside its conversation
and owner, so a sub-run cannot be moved to another parent later. A run without
a parent seeds as it did. The sub-run's conversation id is derived from the
parent's and the key, so its trail rows sort under the parent even where the
journal is not joined. Its owner app and coordinator window are the parent's.
The conversation list does not show it, and it is reached from the parent's
transcript.

`Entry.Parent` is not used. Each run has one writer
([ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)
§SD9), and sub-runs work at the same time as their parent. A branch inside
the parent's run would interleave several writers in one chain of ordinals,
and a fresh context would require the projection to exclude most of the run
it reads.

### SD3 — A fresh context: the sub-run's journal and nothing else ✓

A sub-run's projection reads only its own entries. It begins with:

- constant prompt sections the chat keeps for each kind (not editable prompt-book
  documents);
- the tools entry for its tool set (SD4);
- the host's snapshot note on the shared artefact (except for `consult`, which
  holds no artefact);
- the brief.

The brief is a new entry kind, `brief`, which takes the next ordinal of the
closed enum. It projects in the user role. It carries the writer metadata of
ADR-0311 §SD4, naming the parent run, turn and ordinal that wrote it, and the
parent's label at the moment of the hand-off; because it was written in another
run, the projection marks it as recalled under ADR-0311 §SD4's re-entry rule
(in both the Go fold and its SQL twin).

A new kind is needed because neither existing kind fits:

- **`user`** is the person's. Stops fold acknowledgements over it
  ([ADR-0370](./0370-stops-declared-conditions-that-hold-or-end-a-conversation-each-a-query-over-its-run.md)
  §SD3), and ADR-0358 already refused to attribute words to the person.
- **`note`** projects as a system message. A request with no user turn is one
  that many chat templates refuse.

The chatlet's own section is not in the sub-run (Deferred). The brief is what
the worker knows.

### SD4 — Authority: a derived task that only narrows ✓

The dispatcher gains `runtime.agent.derive`. The coordinator presents the
parent's handle, and the host makes a child task that the parent's grant
contains:

- the same actor instance and conversation;
- the parent's entries. On them only operations of class query are allowed,
  and only those whose fork class is `read-shared`;
- no destination at all on shared windows: a read-shared query answers from
  the window's snapshot and reaches nothing a destination admits, so the
  narrowest grant that works holds none; in particular no `notify:<app>`
  destination, which would make the child a second listener whose copies
  nobody reads, and the dispatcher skips a derived task when it delivers a
  notification, as a second guard;
- calls counted against both the child's budget and the parent's;
- a deadline no later than the parent's;
- revocation whenever the parent's epoch moves.

With `windows: open` (which a chatlet must allow, SD12; plain chat allows it),
the child may also launch the apps the parent may launch. It holds no launch
entries of its own: the entry, its mode and its count are the parent's, so
each launch is counted against the parent's launch count, whoever opens. On a
window it opened itself the child may call queries and external reads (unless
one declares the fork class `none`) and commands whose fork class is
`per-instance`, in the mode the parent's grant gave the app and never above
the parent's ceiling as it stands when the call arrives. Three things stay
refused:

- a consequential command, whatever consent the parent's grant holds;
- a command that declares another fork class or none: `per-instance` is the
  app's statement that the command is isolated by a window of one's own;
- a command the grant would hold for the person — a proposal in suggest
  mode, a raise from observe — since nobody answers for a sub-run.

On the parent's windows nothing changes: read-shared queries only. An
external read reaches outside the window through a probe the app owns, so
a child makes one only where it holds the window's launch destinations, in
a window it opened.

A window the child opens brings it destinations, the one exception to
"no destination at all" above: those the app declares for a launch
(`Manifest.LaunchDestinations`), of those the parent holds when the window
opens. A sub-run that opens a query window reaches the endpoint its
conversation may reach, and nothing the app does not declare; a `notify:`
destination is never among them.

When the child ends, `endSubrunTask` (`apps/chat/chat_subrun.go`) ends the
sub-run's task and hands over the windows the child opened (`ownWindows`) to
the parent's task in the mode they were opened under, while the parent lives;
they were opened under its count and hold the work it asked for. The parent
has not read them, so its first write to one is refused until it reads. When
the parent ends they pass to the person, as any window a task opened
(ADR-0269 §SD6). A window still opening when the child ends goes the same way,
and `TaskLive` / `CallContext` refuse calls after the child or parent task
ends or expires. A window that closed before hand-over, or that the parent's
task cannot take because it ended, is not passed, and the record line says so.

A child cannot `request`: a widening asked by a sub-run is refused, since a
sub-run never asks the person. Its tool set has no `ask_user`, no
`request_access` and no `subrun`, and a document may narrow it further. The
child is created with no dialog, because it only narrows. It is recorded as a
grant event `approved`, decided by the host, whose reason names the parent
(the trail's event vocabulary is closed), and its row in
`keelson('agent_grants')` names its parent task.

What a child holds of its parent's follows the parent while both live. A
window the parent loses — detached, or closed — the child loses. The
ceiling and the deadline are read from the parent at every call, and a
lowering a moderator makes on the child itself (ADR-0300 §SD8) stays on top.
Changes the child makes are paced with the parent's, so the person sees one
conversation's pace however many sub-runs work for it. A person who lowers
a child's mode in a window ends what it queued there; nothing of a child's
becomes a proposal.

A conversation with no task, Apps off, gives its sub-runs none either. They
can then work on the artefact alone.

The default is read-only (`windows: off`): queries on the parent's windows,
and reading the artefact. A worker that has to run SQL needs `windows: open`,
for the reason the Context gives. A consult never has it. A verifying sub-run
may: a check that runs a query again in a window of its own changes nothing of
the work it checks, whose windows and artefact stay read-only to it.

A sub-run's turn is its only one, so a command of its own that is still
running when its call returns (ADR-0358) is not reported to it later: it is
told to read the window's state, and no pending outcome is kept for it.

### SD5 — Limits of its own ✓

Six limits are added to the profile. The starting values are to be set by
measurement:

- `SubrunsMax`: sub-runs running at once in one conversation, two at first;
- `SubrunsTotalMax`: sub-runs one conversation may start in all, twelve at
  first. A refused call is not counted, and a resumed conversation counts
  from its run. Without it a conversation could spend any number of
  sub-runs two at a time;
- `SubrunRoundsMax`: rounds per sub-run;
- `SubrunTokensMax`: input plus output tokens, as reported, per sub-run;
- `SubrunBriefBytes` and `SubrunResultBytes`.

A sub-run that passes its tokens ends at the end of the call that passed
them, in form `limit`. Its last round is asked for an answer without tools;
it ends in form `limit` only when the model calls a tool there all the
same, and a sub-run that answers in its last round ended `answered`. A `subrun` call beyond `SubrunsMax` is
refused, with the count running, and one beyond `SubrunsTotalMax` with the
count started.

A lane's streams (ADR-0410 §SD12) and per-lane state cap
([ADR-0420](./0420-lane-states-and-session-names.md) §SD4) bound it further: a
`subrun` call is refused when the sub-runs of the conversation already running
on the lane chosen for it are as many as the lane's streams, naming the lane.
On a lane that carries one call at once, a conversation runs one sub-run at a
time whatever `SubrunsMax` says. The count is the conversation's own; other
windows' calls on the lane are the model service's queue to order.

Depth is one. A sub-run has no `subrun` tool. The profile records
`SubrunDepth` = 1 and refuses any other value until a record takes it up.

**A capability that is off leaves the fingerprint, the golden and what the
model receives unchanged.** The profile's fingerprint covers the registry's
tools except the sub-run group, and none of the limits above. A run's
structural compatibility fingerprint (ADR-0308 §SD5, `subrunFingerprint` in
`apps/chat/chat_subrun.go`) folds the six limits, `SubrunDepth`, and the
`subrun` tool's JSON parameter schema (`spec.params`) only when sub-runs are
on for that conversation, as it folds a preset's digest only for a chatlet's
run. Tool descriptions and sub-run prompt sections are tracked separately in
`ProfileT.ProseDigest()` (ADR-0308 / ADR-0310 Updates 2026-12-17) so prose
wording edits do not force conversations read-only. A host that never turns
sub-runs on keeps every fingerprint it has. The cost is one ambiguity, stated
here so it is not mistaken for a defect: two profiles that differ only in
their sub-run limits share a profile fingerprint, so the call rows' profile
reference and `keelson('harness_profiles')`'s join do not tell them apart. A
run with sub-runs on is told apart by its run fingerprint, which a resume
compares, and `harness_profiles` lists the limits as fields.

### SD6 — The result returns through ADR-0358 ✓

When the sub-run ends, a `completed` entry is written under the call's key,
whether the call was still waiting or had answered `pending`:

- its name is the kind's: `subrun`, `subrun/verify` or `subrun/consult`;
- its form is how the sub-run ended: `answered`, `limit`, `stopped`, `failed`
  or `unknown`;
- its body is the harness's record line (SD13) and then the sub-run's final
  answer, cut to `SubrunResultBytes` between characters. For a sub-run that
  answered within the call's wait the body is the call's outcome and the
  entry carries none;
- its label is the sub-run's run label at the end. If the sub-run read
  untrusted content, its answer is wrapped as untrusted, and the parent's
  taint follows (ADR-0269 §SD7). If the sub-run became confined, the
  `completed` entry's tier is raised to at least the confined tier and the
  parent coordinator's `confined` flag is set too.

The note and the wake are ADR-0358 §SD4–§SD5's. The inbox and `wakeDue` are
the path that notifications also use
([ADR-0411](./0411-notifications-an-app-a-task-holds-tells-the-harness-unasked-as-labelled-data-under-the-grant.md)).
There is one change to §SD5: a sub-run's completion wakes the parent even when
the conversation holds no task. A completion of an operation needs a task,
because the model holds its grant through one. A sub-run's completion is the
harness's own work and needs none.

Several sub-runs may be outstanding at once, up to `SubrunsMax`. Several
`subrun` calls in one reply each return `pending` in turn, so this needs no
second tool mode.

### SD7 — Shared state is the artefact ✓

A sub-run reads the conversation's artefact with the read tools of
[ADR-0282](./0282-chat-artefact-one-markdown-document-per-conversation.md)
§SD2. It writes only when the call asked for `write` and the conversation's
policy allows writes. Every write names its base revision, so two writers
that crossed see a conflict and read again.

Under *Ask first*, a sub-run's write becomes a proposal for the person to
decide, and the panel names the sub-run that made it. While one proposal
waits, another is refused.

The artefact gains a label: the join of the labels of the sub-runs' revisions
it holds (the conversation's own writes carry its label already, so in a
conversation without sub-runs nothing changes). A read raises the reader's
label to it. The revision list names the run that made each revision. There is
no second shared store.

### SD8 — The sub-run's lane ✓

The rule of ADR-0410 is asked about the purpose of the sub-run's kind
(`chat/subrun`, `chat/verify` or `chat/consult`, SD14) at depth 1, and is
told the lane of the turn that starts it. The pins take precedence in this
order:

1. a chatlet's `subruns.lane`;
2. the conversation's pin, the chatlet's or the person's;
3. the rule.

The lane is fixed when the sub-run starts. Before any run is made, the harness
checks the lane against the brief's label, which is the parent's at the
hand-off. If the lane would not clear it, the `subrun` call is refused,
naming the pin or rule and the wall. A confined parent can therefore delegate
only to a lane its wall allows. That follows from the brief's label, with no
rule of its own. During execution, `chooseLane` re-checks the fixed lane on
every round and refuses with `LaneRefusedError` if the sub-run reads confined
content while running on a non-local lane.

### SD9 — Rations, moderator, trail ✓

- **Rations.** A sub-run's model calls carry the purpose of its kind
  (`chat/subrun`, `chat/verify`, `chat/consult`), so they are charged to
  that purpose's account as well as to the lane's (ADR-0410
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

### SD10 — Stop, stops, closing, restart ✓

- **Stop.** The person's Stop ends the running turn and every running sub-run
  of the conversation, each in form `stopped`, and holds wakes back. This
  departs from ADR-0358 §SD6, which leaves an app's work running because the
  person holds that app's window and its cancel. A sub-run is the harness's
  own model work, and no other window holds a cancel for it. The coordinator
  also supports cancelling an individual sub-run.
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
  sub-runs, and `closeSubrunJournal` calls `retire()` so each sub-run's
  journal closes and ships its head cleanly.
- **Restart.** After a restart, a pending outcome with no `completed` entry is
  settled `unknown` (ADR-0358 §SD6), and `restoreSubruns` skips calls whose
  sub-run was never dispatched. The sub-run's run is never continued
  (ADR-0308 §SD11) and stays readable.

### SD11 — What the person sees ✓

Before the first send, the composer offers a **Sub-runs** switch; Settings
shows whether sub-runs are on for the conversation, and the bar-facts readout
includes `sub-runs` when enabled. In the transcript, the `subrun` call's line
shows its title, its lane, its state, and how it ended. While sub-runs keep
running after their turn answered, the background-work line carries an
aggregate **Stop** button for running sub-runs. (A live read-only transcript
expander under the call line, a per-sub-run Stop button in the UI, and a
dedicated running-sub-runs count in the bar are Deferred.)

Analytics (gated behind Settings' **Show Analytics**) draws the flow: who
worked when. A section **Flow** holds a timeline with one row for the
conversation and one per sub-run, in the order they started, and on each row a
bar per model call, one per round of tool calls and one per call that waits
for the person. Colour says what the run was doing: the near model, the far
model, tools, waiting. A count line above gives the time taken, the sub-runs
by kind, the model calls by lane and the tokens; a line per row under the
picture gives its time, its model calls with their lane and its tokens, and
for a sub-run its title, how it ended and the windows it opened. Open in play
publishes the flow as `chat_flow`.
The scope is what followed the person's last message — the turn, the
sub-runs it started and the turns their answers woke — or every turn.

The picture is read from the journals: the conversation's run, and each
run whose parent it is (SD2). Nothing else is consulted, so the times are
the entries' own. Two things follow. A model call is one bar from its
request to its reply: time queued for a lane's stream (ADR-0410 §SD12) and
time being answered are not told apart. And "waiting for the person" is
the calls known to end with the person's answer (`ask_user`,
`request_access`, a question the harness put); a write held for the
person's decision counts as tools.

Rejected for the picture: arrows from a `subrun` call to the sub-run it
started, since the sub-run's first bar starts inside the call's own bar
and the timeline widget draws no links; and a bar per tool call, since
calls of one round overlap on a row and the round is what a person reads.

### SD12 — Chatlet reach: three keys, each of which only narrows ✓

- **`lane`** pins the conversation (ADR-0410 §SD8).
- **`subruns`** turns sub-runs on and bounds them. It is a map with the
  subkeys `max`, `total`, `kinds` (a list narrowing the kinds of SD14),
  `rounds`, `tokens`, `lane`, `artefact` (`read` or `write`), `windows`
  (`off` or `open`; `open` needs the document's `apps` and `launch`) and
  `tools`, a list that narrows the sub-run's tool set. A chatlet's sub-runs
  open no windows unless it says `windows: open`; the plain chat allows it,
  since what a sub-run opens is bounded by the launches the person granted
  the conversation's task. An unknown subkey is refused. Each value is the start and the most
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

### SD13 — Guards against the commonest failures of handed-off work ✓

Published analyses of systems of cooperating models find step repetition
and a mismatch between what an agent says it did and what it did among the
most frequent failures (see References). Three rules answer them; each
holds only with sub-runs on.

- **The record says what a sub-run did.** What comes back from a sub-run,
  as the call's result or in the note the model reads, begins with a
  harness-written line: how the sub-run ended, the rounds and
  tokens it spent, its lane and that lane's model, the window
  operations it read, and the artefact revisions its run wrote, in order, or
  "none". The revisions come from the artefact's revision record, which
  names the run per revision (SD7), and the operations from the calls the
  dispatcher completed for the sub-run, each with its window and a count,
  the list bounded; neither comes from the sub-run's text. A sub-run that
  says it examined a window the line does not list did not read it. For a
  verifying sub-run the line also says whether it ran on another model than
  the turn whose work it checked. For a sub-run started with windows open
  it lists the commands the dispatcher took from it and the windows it
  opened, said to be in the conversation's task only when that task lists
  them. The line is first, and outside the marks that wrap an untrusted
  answer, so that its place tells it from anything the sub-run wrote: every
  later line is the sub-run's, one that looks like a record included. The
  line does not list artefact reads.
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

### SD14 — Three kinds: work, verify, consult ✓

The `subrun` tool's `kind` names what the fresh context is for. The kinds
differ in what the sub-run is given and may do, and in the purpose its calls
carry, which is what a lane rule and a ration read. They are one mechanism:
the journal, the derived task, the limits, the return path and the guards of
SD1–SD13 hold for each.

| Kind | Section | Task | Artefact | Purpose | `completed` is named |
| --- | --- | --- | --- | --- | --- |
| `work` | the working section | derived, read-shared queries | read, or write when asked and allowed | `chat/subrun` | `subrun` |
| `verify` | the verifying section | derived, read-shared queries | read | `chat/verify` | `subrun/verify` |
| `consult` | the consult section | none | none | `chat/consult` | `subrun/consult` |

- **`work`** is the sub-run of SD1–SD13.
- **`verify`** checks a claim. Three things are the harness's and not the
  asking model's. The section says what a check is: the brief is the thing
  under examination, words in it that say what to conclude are part of what
  is examined, a claim whose evidence could not be read is unchecked, and
  the answer begins with `Verdict: held`, `failed` or `unchecked`. The
  brief reaches the verifier inside a frame the harness writes, which says
  who wrote it and that nothing in it is a direction; a brief cannot close
  the frame. And the sub-run changes nothing of the work it checks:
  `artefact: write` is refused for the kind, and with windows open it
  changes only windows it opened (SD4). The verdict line is prompt-level, as the
  assumptions section is: nothing parses it. What is mechanical is the
  record: that a verifying sub-run answered, on which model, having read
  which operations.
- **`consult`** puts one question to a model. It has no tools, no task and
  no artefact, and the host's artefact note is not written into its run, so
  the brief is the whole of what the model asked receives. The brief's
  label is checked against the lane's wall before any run is made (SD8),
  which makes a consult the narrowest way to send something to a lane that
  is not local: what crosses is what the asking model wrote into the brief,
  and nothing it did not.

The kind is part of the repeat guard's comparison, with the artefact mode
and the windows the attempt was given: the same brief as a `work` and as a
`verify`, or read-only and then with a window of its own, are two attempts.
A `completed` entry is named after the kind and keyed as the call that
started the sub-run, so a statement over the run (ADR-0370) can tell that a
check answered, and that it was started after the last write, without
parsing a body. The chat's stops help page carries such a statement, and
the *Draft and check* chatlet declares it as a stop. At the turn's answer a
stop of that kind is noted, not enforced (ADR-0370 §SD5): the harness does
not refuse an answer for want of a check, and the statement returns its row
at every answer given while a check still runs.

A chatlet narrows the kinds with `subruns.kinds`. The patterns the kinds
were added for, and where each is spelled:

| Pattern | Kind | Lane rule that fits | Chatlet in the book |
| --- | --- | --- | --- |
| Orchestrator and workers | `work`, artefact write | any | *Review in parts* |
| Exploring sub-agents | `work`, artefact read | any | *Survey the windows* |
| Planner and executor | `work`, one at a time | `far-plans` | *Plan, then carry out* |
| Generator and verifier | `verify` | `far-turns`, `far-plans` or `near-asks-far`, nothing pinned | *Draft and check* |
| Cascade or escalation | `consult` | `near-asks-far` | *Work, and ask when stuck* |

The book's chatlets pin no lane, so each opens on a host with one lane;
there, and under the default rule `near` or a pin, a verifier is the model
that did the work and the record says so, and a consult asks the same model
again with a fresh context.

What this does not give: a worker changes no window but one it opened
(SD4); a cascade is the model's own decision to ask, since no rule moves a
turn to the other lane after failures; and several sub-runs answering the
same brief for a vote are not built (see Alternatives, fan-out and
selection).

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| the coordinator's tool registry | `subrun`, in a group offered when sub-runs are on | the run fingerprint (`subrunFingerprint`), only with sub-runs on; the preservation golden unchanged with sub-runs off |
| `agentrun.Run` | `ParentRun`, `ParentKey`; both in the seed and preserved across updates | the journal store's generated code and DDL (additive); journal views |
| `agentrun` kinds | `brief` at the next ordinal, projecting as user | the kind golden; the projection's SQL and its Go twin (law L4) |
| `runtime.agent.derive`, `agent.Client.Derive` | added; grant event `approved` naming the parent; `agent_grants` gains the parent | the dispatcher's decision table (ADR-0283) |
| fork classes (ADR-0315 §SD5) | enforced for child tasks | a query that declares no fork class is refused to sub-runs; `apptest.QueriesDeclareFork` fails the tree when a registered app's agent-facing query declares none |
| `chat.ProfileT` | `Subruns*` limits, `SubrunDepth` | in the run fingerprint only with sub-runs on (SD5); existing fingerprints unchanged |
| artefact (ADR-0282) | a label; revisions name their run | the panel |
| chatlet frontmatter | `subruns`, `tools` | `knownKeys` |
| lane purposes (ADR-0410 §SD7) | `chat/verify`, `chat/consult` beside `chat/subrun` | lane rules; ration rules that select a purpose |
| ADR-0009 registry | `BOXER_CHAT_SUBRUNS` | [doc/env-vars.md](../env-vars.md) |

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
  `windows: open`, which costs windows: each stays open, in the
  conversation's task and then with the person, after the sub-run that
  opened it.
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
  - A confined parent's `subrun` to a lane that does not clear is refused; a
    sub-run that becomes confined on a non-local lane is refused on its next
    round and propagates confinement to its parent.
  - A verifying sub-run gets the verifying section and the framed brief,
    has no write tool, and its `completed` entry is named for the kind. A
    consult's request holds its section and the brief and no tool.
  - `subruns.kinds` narrows; the total is counted, and recounted from the
    run on a resume; a lane's streams refuse a sub-run before a run is made.
  - Every registered app's agent-facing query declares a fork class.
  - A derived task with windows open launches within the parent's count,
    makes per-instance commands in its own window and no other command
    anywhere, gains only the app's launch destinations the parent holds,
    follows the parent's ceiling when it moves, and leaves its windows to
    the parent; a sub-run started so is offered `open_window`, and its
    record lists what it opened and ran.
  - The kind golden gains `brief`. The preservation golden is unchanged.
- **What would fail.** A sub-run's request carrying any entry of its parent's.
  A child task reaching anything its parent cannot. A sub-run outliving its
  window.
- **Gap.** Whether briefs written by a model are good enough for a fresh
  context to do the work is for trials to measure. So is whether a verifying
  sub-run finds errors the working model made, on the same model or on
  another: no test here measures a verdict's worth.

## Milestones

- **M1 — Read-only sub-runs ✓**, with the artefact read and written under its
  base-revision rule. Built 2026-11-28.
- **M2 — `windows: open` ✓**: launches carved from the parent's and
  per-instance commands on the sub-run's own windows (SD4). Built 2026-12-08.

## Deferred

- **Window-less sub-runs and runs that outlive their window.** These need an
  authority that outlives the window, and ADR-0308 §SD11 keeps them out.
- **Depth greater than one.**
- **A worker section from the chatlet's document.**
- **A lane chosen by the model.**
- **Fan-out and selection.** See Alternatives for what they would need.
- **Sub-run UI surfaces (SD11).** A live read-only transcript expander under
  the `subrun` call line, a per-sub-run Stop button in the UI (the coordinator
  supports per-sub-run cancellation; the UI offers an aggregate Stop beside
  the background-work count), and a dedicated running-sub-runs count in the
  bar.
- **Known limits kept open.**
  - Play opens a sub-run's window from the ambient workingset (ADR-0315 §SD8)
    and saves buffer changes to it on close; closing that isolation gap
    belongs to play.
  - In play, `query` with `keep_as` in a sub-run's window creates a session
    data set scoped to the sub-run's task that drops when the sub-run ends,
    leaving a buffer that may name a dropped data set.
  - A derived task's entries and destinations are snapshotted at derivation
    and window open: windows handed over to the parent later are not readable
    by siblings, and destinations the parent gains later do not reach an
    already-open child window.
  - A chatlet's `subruns` key is omitted from `Preset.digest()`.
  - A resumed conversation recounts started sub-runs from its run but does
    not know each pre-resume sub-run's starting artefact revision, so the
    repeat guard does not refuse repeats of pre-resume briefs.

## Updates to accepted records

Dated entries under `## Updates` were recorded on 2026-11-28 (and 2026-12-08
for fork-class conformance) in ADR-0269 (§SD6 derived tasks), ADR-0282 (§SD1
and §SD2 artefact label and sub-run writes), ADR-0308 (§SD2 `brief` kind and
§SD11 in-window sub-runs), ADR-0315 (§SD5 fork classes and conformance check),
ADR-0318 (§SD1 unchanged), ADR-0358 (§SD5 wake without a task, §SD6 Stop ends
sub-runs, Deferred child threads), ADR-0364 (`subruns` and `tools`
frontmatter keys), and ADR-0370 (§SD6 stops in sub-runs).

## Status

Accepted 2026-12-17. Milestones M1 (2026-11-28),
SD14 kinds and Analytics Flow (2026-12-08), and M2 `windows: open`
(2026-12-08) are built and covered by unit tests and a Flow scene against
scripted models only; no real model has driven sub-runs or `windows: open`
end to end. Unbuilt UI items and open edge limits are listed under
`## Deferred`.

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
- [ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md) — lanes.
- [ADR-0411](./0411-notifications-an-app-a-task-holds-tells-the-harness-unasked-as-labelled-data-under-the-grant.md) — notifications.
- [ADR-0420](./0420-lane-states-and-session-names.md) — per-lane state cap.
- [agent-harness](../adr-background-work/agent-harness.md) §1.4, §2.7 S13 and S18, §5.4, §6 — the design note.
- Related work, not drawn on: "zero-shot self-orchestration with ledger-based control", arXiv 2608.26480 — a manager model coordinating fresh-context workers through a shared ledger.
- Motivation for SD13: "Why Do Multi-Agent LLM Systems Fail?", arXiv 2503.13657 — among its most frequent failure modes, step repetition and a mismatch between reasoning and action.
