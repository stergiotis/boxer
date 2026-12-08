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
- `kind`: `work`, `verify` or `consult` (SD14); `work` when left out;
- `title`: what every tool takes;
- `artefact`: `read` or `write`, at most what the conversation allows;
- `windows`: `off` or `open` (SD4), `off` when left out;
- `rounds`: at most the limit, and two at least.

The schema is written by hand beside the tool, as the coordinator's other
tools' are. The tool is not an `OperationSpec`, because the coordinator's
tools are not operation specs yet (ADR-0315 §SD1, deferred there).

The call waits for the call wait of ADR-0358 §SD3. A sub-run that ends within
it answers directly: its answer is the call's result. One still working is
`pending`. Either way the sub-run's end is recorded the same (SD6).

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

**A second step, M2.** A child derived with windows open — the `subrun`
tool's `windows: open`, which a chatlet must allow (SD12) — may also launch
the apps the parent may launch. It holds no launch entries of its own: the
entry, its mode and its count are the parent's, so each launch is counted
against the parent's launch count, whoever opens. On a window it opened
itself the child may call queries and external reads, unless one declares
the fork class `none`, and the commands whose fork class is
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
(`Manifest.LaunchDestinations`), of those the parent holds. A sub-run that
opens a query window reaches the endpoint its conversation may reach, and
nothing the app does not declare; a `notify:` destination is never among
them.

When the child ends, the windows it opened pass to the parent's task, in
the mode they were opened under, while the parent lives; they were opened
under its count and hold the work it asked for. The parent has not read
them, so its first write to one is refused until it reads. When the parent
ends they pass to the person, as any window a task opened (ADR-0269 §SD6).
The coordinator ends a sub-run's task when the sub-run ends, so the handle
is spent and the hand-over happens then. A window still opening when the
child ends goes the same way, and a call the child prepared is not sent
after its end. A window that closed meanwhile, or that the parent's task
cannot take because it ended, is not passed, and the record line says so.

The first step, M1, shipped without it: read-only sub-runs and artefact
reads and writes.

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

The default is read-only: queries on the parent's windows, and reading the
artefact. A worker that has to run SQL needs `windows: open`, for the reason
the Context gives. A consult never has it. A verifying sub-run may: a check
that runs a query again in a window of its own changes nothing of the work
it checks, whose windows and artefact stay read-only to it.

A sub-run's turn is its only one, so a command of its own that is still
running when its call returns (ADR-0358) is not reported to it later: it is
told to read the window's state, and no pending outcome is kept for it.

### SD5 — Limits of its own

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

A lane's streams bound it further (ADR-0410 §SD12): a `subrun` call is
refused when the sub-runs of the conversation already running on the lane
chosen for it are as many as the lane's streams, naming the lane. On a lane
that carries one call at once, a conversation runs one sub-run at a time
whatever `SubrunsMax` says. The count is the conversation's own; other
windows' calls on the lane are the model service's queue to order.

Depth is one. A sub-run has no `subrun` tool. The profile records
`SubrunDepth` = 1 and refuses any other value until a record takes it up.

**A capability that is off leaves the fingerprint, the golden and what the
model receives unchanged.** The profile's fingerprint covers the registry's
tools except the sub-run group, and none of the limits above. A run's
fingerprint (ADR-0308 §SD5) adds the `subrun` tool, the six limits with the
depth, and the sections a sub-run of each kind is given, only when sub-runs
are on for that conversation, as it adds a
preset's digest only for a chatlet's run. A host that never turns sub-runs on
keeps every fingerprint it has. The cost is one ambiguity, stated here so it
is not mistaken for a defect: two profiles that differ only in their sub-run
limits share a profile fingerprint, so the call rows' profile reference and
`keelson('harness_profiles')`'s join do not tell them apart. A run with
sub-runs on is told apart by its run fingerprint, which a resume compares, and
`harness_profiles` lists the limits as fields.

### SD6 — The result returns through ADR-0358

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
rule of its own.

### SD9 — Rations, moderator, trail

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
sub-run's Stop. The bar counts the sub-runs that are running.

Analytics draws the flow: who worked when. A section **Flow** holds a
timeline with one row for the conversation and one per sub-run, in the
order they started, and on each row a bar per model call, one per round of
tool calls and one per call that waits for the person. Colour says what the
run was doing: the near model, the far model, tools, waiting. A count line
above gives the time taken, the sub-runs by kind, the model calls by lane
and the tokens; a line per row under the picture gives its time, its model
calls with their lane and its tokens, and for a sub-run its title, how it
ended and the windows it opened.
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

### SD12 — Chatlet reach: three keys, each of which only narrows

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

### SD13 — Guards against the commonest failures of handed-off work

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

### SD14 — Three kinds: work, verify, consult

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
| the coordinator's tool registry | `subrun`, in a group offered when sub-runs are on | the run fingerprint, only with sub-runs on; the preservation golden unchanged with sub-runs off |
| `agentrun.Run` | `ParentRun`, `ParentKey`; both in the seed | the journal store's generated code and DDL (additive); journal views |
| `agentrun` kinds | `brief` at the next ordinal, projecting as user | the kind golden; the projection's SQL and its Go twin (law L4) |
| `runtime.agent.derive`, `agent.Client.Derive` | added; grant event `approved` naming the parent; `agent_grants` gains the parent | the dispatcher's decision table (ADR-0283) |
| fork classes (ADR-0315 §SD5) | enforced for child tasks | a query that declares no fork class is refused to sub-runs; `apptest.QueriesDeclareFork` fails the tree when a registered app's agent-facing query declares none |
| `chat.ProfileT` | `Subruns*` limits, `SubrunDepth` | in the run fingerprint only with sub-runs on (SD5); existing fingerprints unchanged |
| artefact (ADR-0282) | a label; revisions name their run | the panel |
| chatlet frontmatter | `subruns`, `tools` | `knownKeys` |
| lane purposes (ADR-0410 §SD7) | `chat/verify`, `chat/consult` beside `chat/subrun` | lane rules; ration rules that select a purpose |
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
  - A confined parent's `subrun` to a lane that does not clear is refused.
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

- **M1 — Read-only sub-runs**, with the artefact read and written under its
  base-revision rule.
- **M2 — `windows: open`**: launches carved from the parent's and
  per-instance commands on the sub-run's own windows (SD4). Built
  2026-12-08.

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
- **ADR-0315 — §SD5, 2026-12-08.** The queries of the apps in this tree
  declare a fork class, checked by a conformance test.
- **ADR-0318 — §SD1 unchanged.** "Sub-runs are the harness's own model work;
  no second holder is introduced."

## Status

Proposed — awaiting review by the code owner. Milestone M1 is built
(2026-11-28) and M2 (2026-12-08), both against scripted models only. What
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
- An untrusted result is held through a real read at the dispatcher (a
  read-shared query whose spec marks it untrusted comes back so to the
  derived task); the chat's half — the sub-run tainted, its answer wrapped,
  the conversation tainted — is tested with the taint set by hand.
- A stop that would hold a sub-run ends it (SD10), since no view shows a
  sub-run's form.
- On that date the window does not draw a sub-run's live transcript in an expander,
  nor a Stop button per sub-run, nor a count in the bar: the coordinator has
  each sub-run's Stop, and the call's line names the sub-run, its lane and
  how it ended. Since 2026-12-08 the line that counts background work
  carries one Stop for the sub-runs still running after their turn
  answered; before, only a running turn's Cancel reached them.
- The artefact's label joins the labels of the sub-runs' revisions only; the
  conversation's own writes carry its label already.

Added on 2026-12-08, built against scripted models only: SD14's kinds, the
total limit and the streams bound of SD5, the operations in SD13's line, and
`BOXER_CHAT_SUBRUNS` as a registered seed. With it:

- The queries of the apps in this tree declare `read-shared`, so a sub-run
  can read a play, notebook or applet window the conversation holds. Before,
  most declared no class and were refused. Each was declared by its class
  (a query answers from the window's snapshot); none was reviewed for
  whether its content should stay with the conversation, and
  `OperationForkNone` is the way to keep one back.
- A run's fingerprint with sub-runs on changed (the tool's schema, the two
  new sections, the total limit), so a conversation started with sub-runs on
  before that date resumes read-only.
- A resumed conversation counts the sub-runs it started from its run, but
  does not know the artefact's revision at each one's start, so the repeat
  guard does not refuse a repeat of a brief from before the resume.
- No window surface was added: the Settings checkbox, the call's line and
  the note are what the person sees of a kind.
- Of SD11, the Flow section of Analytics is built (2026-12-08), with the
  flow published as `chat_flow` by Open in play; the live transcript under
  the call's line and the count of running sub-runs in the bar are not.
  The Flow section was checked in a scene with a scripted model, at the
  panel's default width, and its capture was read cold once by an agent
  with no context, whose findings on wording were taken; no person of the
  role has read it, and no conversation with more than two sub-runs, two
  lanes or a real model has been drawn.

M2 as built on 2026-12-08, where it differs from what one might assume:

- A window a sub-run opens is opened as the conversation's own `open_window`
  opens one, with no launch configuration. Play starts such a window from
  the ambient workingset (ADR-0315 §SD8's open item), and it saves a window
  whose buffer a command changed as that workingset when the window closes,
  whoever made the command. So in play `per-instance` does not hold for
  the buffer, a pinned parameter and the raised pane: what a sub-run, or
  the conversation's own task, set there can be what the next plain play
  window opens with. Play's declaration predates this record and is left
  as it is; closing the gap is play's (a command made for a task should
  not count as the person's intent). The sub-run's section tells it the
  window may not start empty.
- Which commands a sub-run can make is what each app declared
  `per-instance`; in play the pane option and selection commands declare no
  class and are refused to a sub-run, and `cancel_run`, `set_run_options`
  and `observe_node` were declared with this step. A sub-run's
  `describe_app` names the operations it may call in a window it opened
  and in the conversation's windows.
- A sub-run's window reaches the destinations its app declares for a
  launch, where the conversation's grant holds them when the window opens,
  and nothing else of the grant: in play the endpoint's own tables, and no
  `keelson('…')` table, bundle or data set the conversation published or
  kept. A refusal for a destination tells a sub-run to report it, since it
  cannot ask for more. A play window's
  `query` can keep a session data set when the conversation's grant holds
  that destination; the session is the sub-run's task's and is dropped
  after its end, so a buffer the conversation inherits may name a data set
  that is gone.
- A sub-run's windows are not closed when it ends. Nothing bounds how many
  accumulate but the parent's launch count.
- The hand-over leaves no grant event of its own: the launch's action row
  names the window and the child's task, and the child's `ended` event
  follows.
- The host counts attachments per window. A derived task makes one per
  window it holds, as a grant does, and gives each back at its end or
  detach; a window passed to the parent keeps the one its launch made.
  M1's child made none and gave one back at its end, which M1 never
  reached before the parent's own end.
- The tests in the tree exercise it against a note-taking test app through
  the real dispatcher, and against play's catalog by declaration. A
  reviewer's probe on 2026-12-08, not kept in the tree, ran a derived task
  through play's catalog and handlers against a loopback endpoint: open,
  `query` or `set_sql` and `run`, read the rows, and the schema reads. No
  model has driven it.

A review of the whole change on 2026-12-08 found, and the same day's fixes
closed: a child reading a window its parent had lost; a moderator's
lowering of a child undone at the child's next call; a window opened as
the child ended left in no task; `list` reading a task's windows while a
hand-over wrote them; a claim closing its frame with a doubled mark; a
sub-run's `rounds` not binding below the conversation's least; a long
answer cut inside a character, which the journal refused; and three
effects of a sub-run answering within the call's wait — no `completed`
entry, its label dropped, and an answer beginning `error:` read as the
harness's refusal. Left open by that review:

- The record line lists no artefact reads.
- The wakes limit (ADR-0358 §SD5) counts a sub-run's result as any other,
  so a conversation that starts more sub-runs than it has wakes waits for
  the person's next message for the later answers.
- A chatlet's `subruns` key is not part of its preset digest.

A second review, of M2 alone, on 2026-12-08 found, and the same day's
fixes closed: a moderator's lowering of a child dropped when it equalled
the child's ceiling of that moment, and kept together with the parent's
ceiling of that moment; a detach expiring every task's queued commands in
the window when the detached task had queued none; a launch that waited
its turn opening its window after its task ended; a child taking calls
between its parent's end and its own; an attachment made after the lock
was released; a refusal's next step naming `request_access` to a sub-run;
three prompts and the help page placing the harness's line under the
answer; the record saying "not in your task" of a window it had not
looked for, and listing a command it saw only queued as made; the
person's Stop of the task ending sub-runs without holding wakes back; and
the unchecked stop counting a write that changed nothing. Left open by
that review:

- A derived task's entries and destinations are taken when it is derived
  and when it opens a window: a window passed to the parent later is not
  a sibling's to read, and a destination the parent gains later does not
  reach a window already open.
- A command on the bus as its task ends is not expired, and an attachment
  made for a window whose engine is not up yet is lost; both are older
  than sub-runs and now reach a window that passes to the parent.
- In play, `query` with `keep_as` in a sub-run's window leaves a buffer
  naming a data set that ends with the sub-run; the sub-run's section says
  so and play does not refuse it.
- The end of a sub-run's task waits on the dispatcher for up to its
  timeout while the conversation's window retires.
- The Stop for sub-runs stands beside a count of all background
  operations, not of sub-runs.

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
