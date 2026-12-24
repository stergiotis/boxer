---
type: explanation
audience: a contributor or integrator meeting boxer's chat and agent machinery for the first time
status: stable
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-17
---

# The agentic layer — what the pieces are, and the choices that shape them

Boxer treats a language model as an untrusted, bounded operator inside a
single-person analytical cell: it can read what windows hold, change them,
run queries, write a document, and ask the person questions, all inside the
same capability runtime (`keelson`), typed data plane (Arrow and ClickHouse),
and tamper-evident record store (`facts`) that already power the apps. Every
model call, tool call, data exit, and human decision passes through one
host-enforced control plane and lands in one queryable audit trail.

This page is the map. It names the parts, says what each is for, and gives
the one reason behind each choice, so that a reader can then open the right
ADR. The ADRs are the record; where this page and an ADR disagree, the ADR
wins. The design study behind most of it is
[agent-harness](../adr-background-work/agent-harness.md); the threat model is
[ADR-0307](../adr/0307-threat-model-for-an-interactive-single-person-cell.md).

## The cast

| Word | Meaning here | Where it is decided |
| --- | --- | --- |
| person | the human at the windows; trusted inside the cell, constrained at its edge | ADR-0307 §SD2 |
| model | the language model; it acts only through tool calls, and its output is untrusted text | ADR-0269, ADR-0307 |
| harness, or coordinator | the one app that runs the model's loop: the chat app. It holds the model grant, writes the journal, enforces the person's settings | [ADR-0265](../adr/0265-chat-app-over-retained-model-calls.md), [ADR-0318](../adr/0318-model-inference-is-the-harnesss-apps-expose-operations.md) |
| app | any other window: play, mdedit, a map. It declares operations and never calls the model itself | [ADR-0269](../adr/0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) |
| task | one unit of delegated work in one conversation, with one grant | ADR-0269 §SD6 |
| grant | the host's record of what a task may do: which windows, which operations, in which mode, with which budgets | ADR-0269 §SD6 |
| run, or journal | one conversation's append-only record, the only thing the model is ever shown | [ADR-0308](../adr/0308-the-run-journal-is-the-only-source-of-model-input.md) |
| cell | one person, one host, one ClickHouse server: the declared boundary everything else is measured against | ADR-0307 §SD1 |

## One turn, end to end

```text
 person types ──▶ chat window ──▶ journal: user entry ──▶ projection ──▶ model service ──▶ model
                                       ▲                                   (wall, ration, trail)
                                       │                                           │
                               outcome entry                               reply with tool calls
                                       │                                           │
                 app window ◀── dispatcher checks the grant ◀── coordinator: intent entry first
```

Every arrow that leaves the host is preceded by a journal entry. That one
rule, "write before you act", is what lets a conversation survive a crash
and lets a reviewer trust the record; most of the rest of this page is a
consequence of it.

## The choices, one at a time

### 1. Only the harness talks to the model

An app that wants model work done on its content does not call the model.
It declares operations that read the content and accept a result, and the
chat does the model work under the person's settings. Model inference is a
declared capability of the host
([ADR-0254](../adr/0254-model-inference-as-a-keelson-capability.md)), and the
chat is meant to be its only app-side holder
([ADR-0318](../adr/0318-model-inference-is-the-harnesss-apps-expose-operations.md)).

*Why:* the loop, the approvals, the journal, the ceilings and the labels
live in one place. A second caller would run beside them, not under them.
That there is one harness is a review convention, not an enforced one; the
ADR says so. That a harness journals is enforced: the model service refuses a
call that does not name the request entry written before it, recording the
same content and lane, and reads the entry's joined label directly from the
journal store (`JournalProof`) so a caller cannot downgrade the policy wall
over the wire
([ADR-0357](../adr/0357-a-model-call-names-the-journal-entry-written-before-it.md));
the dispatcher likewise refuses a call a model asked for that does not name
its intent. This shows what was recorded before it left, not that the
journal was the only source of what was sent.

### 2. Apps expose operations; agents drive them under a grant

An app's agent-facing surface is a catalog of **commands** and **queries**
with typed arguments, each declaring an **effect**: none, view, document,
run, or consequential
([ADR-0269](../adr/0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)).
The model works only in windows the person shared for a task, each in a
**mode**: observe, suggest, or act. Every call passes the host's dispatcher,
which checks it against the grant, stamps it, and records it. The person's
own input always lands first; a consequential command is confirmed each
time. Agents also read the desktop as data and may arrange windows
([ADR-0276](../adr/0276-agents-read-and-arrange-windows.md)) and point at
things through an overlay anchored to windows
([ADR-0297](../adr/0297-inscribe-an-overlay-agents-annotate-the-desktop-through.md)).

Beside the windows, a grant names **destinations** — what the task's work
may reach outside them, each placed on the ceiling's ladder by its reach:
this host's tables and datasets (`keelson:<table>`,
`keelson-bundle:<bundle>`), publishing under a name prefix without a
confirmation each (`publish:<prefix>`), a ClickHouse server and the session
tables a task keeps on it (`clickhouse:<host>`,
`clickhouse-session:<host>`), letting programs on this machine read the
ad-hoc datasets whose names start with a prefix (`expose:<prefix>`),
unsolicited notifications from an app (`notify:<app id>`), a local
git repository (`git:<path>`), an egress destination (`http:<name>`) and
the model service (`llm`). A refused call names the destination it lacked,
and the coordinator asks for it.

Apps can also mark selected entry operations as **direct tools**
(`BOXER_CHAT_DIRECT_TOOLS`, [ADR-0429](../adr/0429-direct-tools-app-declared-top-level-tools.md)):
they appear as stable top-level `<app alias>_<operation>` tools whenever Apps
are on, acquire access and open a window on first call, and execute through
the same dispatcher, grant, and ceiling guards as `call_operation`.

*Why not drive the UI by clicking?* A click reaches only widgets, breaks on
a layout change, and cannot be checked against a declared purpose. A
declared operation can be refused, previewed, undone and audited.

An operation can also travel as a **link**: `boxer:open/app/play/query@2?sql=…`
names an app, a command and its arguments, spelled by the app's own codec,
and every surface that renders markdown hands a click on one to the host
([ADR-0409](../adr/0409-links-carry-an-operation-call-one-boxer-scheme-the-host-follows-a-target-the-link-names-and-a-handle-that-keeps-the-authors-grant.md)).
A link a task minted with `make_link` runs under that task's
grant, checked again at the click. Any other link is the person's click on
text someone else wrote: it may change a view, or a new window's document,
and a run is only put in place, marked with who wrote the link. The hover
shows the host's reading of the link, not its words.

### 3. The person sets a ceiling

Before a task starts, the person picks how far a chat's model may go on a
six-step ladder: talk only, read, change the view, edit, run, act outside
([ADR-0280](../adr/0280-a-ceiling-on-what-a-chats-model-may-do-scored-on-a-ladder.md)).
The dispatcher refuses anything above it, whatever the grant says, and
speed is granted separately as a pace.

*Why a ladder:* a person compares two positions by the most powerful thing
each allows. Scoring the grant and the ceiling on one scale lets both be
drawn as two markers on one widget.

### 4. The journal is the only memory

The chat keeps no message list. Prompt sections, the tool set, the person's
words, the model's replies, every intended call and its outcome are
entries of one run, appended and flushed before the act leaves
([ADR-0308](../adr/0308-the-run-journal-is-the-only-source-of-model-input.md)).
Each request to the model is a **projection** of those entries, rebuilt every
time by the Go fold (the SQL projection is its verification twin in the test
lanes, [ADR-0309](../adr/0309-context-projection-as-sql-over-the-journal-in-a-local-worker.md)).
Replies' reasoning traces can also be kept in the journal and replayed to
routes that expect `reasoning_content`
([ADR-0426](../adr/0426-reasoning-kept-in-the-journal-and-sent-back.md)),
and multiple tool calls in one reply run in order while sharing journal
appends ([ADR-0427](../adr/0427-a-replys-calls-run-in-order-and-share-their-journal-appends.md)).
A conversation therefore outlives its process: the Conversations tab lists
runs, and **resume** folds one back, settles each unfinished act by its
effect class, and asks for a grant again as a new task. A run is pinned to a
**structural compatibility fingerprint** (prompt book id, tool names and JSON
parameter schemas, seam element names and order, host limits, confined tier,
and any chatlet preset); a mismatch leaves it readable and not continuing.
The full prompt-book and tool-description **prose digest** is recorded
separately so wording updates inform the person on resume without stranding
saved runs (ADR-0308/ADR-0310 Updates). The fingerprint does not cover the
code behind a seam element, so changing one without renaming it does not
strand a run. The chat's **Keep** setting governs only whether the message
bodies also reach the audit trail; the journal is always written.

*Why:* a model reply is a nondeterministic event to record, never to
regenerate, and a crash cannot tell "never sent" from "sent, outcome
unknown" unless the intent was written first. The design study's survey of
workflow engines is the evidence
([agentic-workflow-engines-survey](../adr-background-work/agentic-workflow-engines-survey.md)).

### 5. Long conversations are compacted, cheapest step first

When a run outgrows the model's context, a plan picks the cheapest step
that fits: **elide** old tool results to stubs, which a `recall` tool can
bring back; **summarise** the span before a cut with a rolling summary
([ADR-0316](../adr/0316-compaction-as-a-journal-entry-plan-act-apply.md)).
The person's own words are never summarised. The compaction is itself a
journal entry, so a resumed run compacts the same way.

### 6. Everything is on one audit trail, and the record is tamper-evident

Model calls, kept messages, agent actions, grant events and fetches share
the same identifying components on the trail, so the question "which calls
made up this conversation, what did it read, who approved what" is a join
that holds by key ([ADR-0277](../adr/0277-one-audit-trail-for-model-calls-and-agent-work.md)).
A change of state the host makes on the person's or a moderator's word — a
waiting level, a metering rule — is an audit event naming what changed and
its state after, so the state before is the previous event for the same
reference
([ADR-0296](../adr/0296-audit-events-as-a-trail-component.md)'s Update of
2026-10-31).
Each journal entry carries a chain digest over its predecessor, and chain
heads are anchored in a store the organisation holds, so a tampered record
is detectable without trusting the person or the software
([ADR-0314](../adr/0314-tamper-evident-records-chain-digests-and-anchored-heads.md)).
Bodies that could be personal live in a vault and are committed to the
chain under a per-entry key, so erasure destroys the body and the key and
leaves the chain whole
([ADR-0320](../adr/0320-journal-bodies-in-a-vault-committed-to-the-chain-under-a-per-entry-key.md)).
The same chain, vault, marks and anchors are a profile any generated record
store can opt into
([ADR-0327](../adr/0327-evidence-as-a-record-store-profile-chain-vault-marks-seals-and-anchors-any-store-opts-into.md)).
A system app, [`public/keelson/runtime/trailviewer`](../../public/keelson/runtime/trailviewer),
inspects the trail marts, verifies seals and anchor digests, computes
verdicts, and records review marks
([ADR-0350](../adr/0350-a-trail-viewer-one-system-app-over-the-marts-a-case-a-window-a-verdict-and-review-marks.md)),
while `keelson('trail_status')` exposes live trail health, drops, and held
spans to SQL.

With `BOXER_TRAIL_REQUIRED` set, a model call whose rows cannot be written
first is refused, and so is an egress fetch while the trail is not durable
([ADR-0277](../adr/0277-one-audit-trail-for-model-calls-and-agent-work.md)
§SD3). A host whose state table does not open at boot, on a server that
answered, holds its trail: it keeps the rows, refuses that work with a
reason that names the store, the time it has been retried since and the
next attempt, and says no restart is needed; a background retry lands the
rows and the host admits work again, writing the span it held as a
`trail.held` row. App state and the run journal stay in memory for that
run. A host whose facts store did not reach the server at boot is not
retried, and its reason says a restart is needed
([ADR-0408](../adr/0408-a-host-whose-store-does-not-open-at-boot-holds-its-trail-and-keeps-retrying.md)).

### 7. Trust is a label, and the boundary is declared

The threat model names the principals and what is promised against each
adversary: the careless person, the injected agent, the remote provider,
the insider, the tamperer
([ADR-0307](../adr/0307-threat-model-for-an-interactive-single-person-cell.md)).
Three mechanisms carry it:

- **Labels.** Every journal entry carries an integrity level, a
  confidentiality tier in TLP terms, and two provenance marks. Labels join
  upward as entries are read (including across sub-runs and shared artefacts)
  and are lowered only by a journaled **endorsement** the person makes
  ([ADR-0311](../adr/0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md)).
  Content an agent fetched is marked as such; a model's earlier output
  returning through storage is recognised and marked.
- **Exits.** Every edge boxer mediates that leaves the cell is a **sink**
  with a clearance: the remote model route, HTTP egress, clipboard and
  export, peers. The model service evaluates the sensitivity wall against the
  authoritative label proved by the journal (`JournalProof`), and the
  coordinator rechecks confinement mid-turn (`LaneRefusedError`) if a round
  reads confined content on a non-local lane. A guard refuses or holds for
  approval above the clearance; budgets bound how much may leave; canaries
  detect what slipped
  ([ADR-0312](../adr/0312-exits-sinks-from-the-cell-boundary-approval-tiers-and-exit-budgets.md),
  [ADR-0317](../adr/0317-clipboard-and-export-copy-by-reference-and-one-choke-point.md)).
  Screenshots are their own exit: a **Pixels** setting says which captures
  the model may see, and with whose consent
  ([ADR-0287](../adr/0287-chat-pixels-a-setting-for-showing-screenshots-to-the-model.md),
  [ADR-0281](../adr/0281-window-captures-through-one-policy-enforcement-point.md)).
- **The agent schema.** What an agent may read of the host's own tables is
  a generated set of relations under a scope it cannot override, with
  withheld data marked rather than silently absent
  ([ADR-0313](../adr/0313-agent-schema-generated-relations-an-agent-may-read-in-full.md)).

*Why marks and not a wall around the model:* the guards do not depend on
the model's cooperation. An injected model can ask for anything; what it
reaches is decided by labels and clearances it cannot change.

### 8. The harness is data

The turn loop is split at declared **seams**, each a composition shape with
a law: a chain runs in declared order, a guard combines decisions by
maximum so no element can lower another's, a slot holds one provider. Which
elements run, the prompt book, the tool registry and the constants form a
**profile** with a fingerprint, recorded on the run
([ADR-0310](../adr/0310-harness-profile-and-registry-composition-declared-per-seam.md),
[ADR-0335](../adr/0335-profiles-are-handed-to-the-host-a-mount-value-seam-and-a-selector-over-the-registry-in-force.md)).
The coordinator's own tools sit in a registry with a budget and an effect
class each, and a tool that holds state declares its footprint, epochs,
rebuild class, fork class and completion
([ADR-0315](../adr/0315-coordinator-tools-as-operation-specs-and-a-contract-for-stateful-tools.md)).

*Why:* a second compactor, route or tool mode must be selectable and
comparable without a code change in the loop, and a run must say which
composition produced it.

### 9. The person's attention is budgeted

Several conversations may run at once, and any of them may need the
person. Six records shape how that is presented:

- **Levels.** Every event has a level on one of two scales: *attention*
  (data, message, highlight) for events nothing waits on, *waiting* (your
  turn, critical) for events a turn is blocked on. The table is the host's,
  configurable within a floor
  ([ADR-0323](../adr/0323-attention-levels-one-table-two-scales-configurable-within-a-floor.md)).
- **A queue, not modals.** Decisions wait in a host queue, which one card
  shows in order: the person answers, closes it as seen, puts the item off, or
  lets it escalate. A card whose item expires or is settled elsewhere stays and
  says so, and a flood limit bounds how fast a stream may add to the queue
  ([ADR-0324](../adr/0324-the-persons-decisions-wait-in-a-host-queue-not-in-modals.md),
  [ADR-0431](../adr/0431-one-card-at-a-time-by-presence.md)).
- **Status.** Here, Busy or Away changes what opens on its own and starts
  an away log; it never changes what is decided
  ([ADR-0328](../adr/0328-the-persons-status-here-busy-away-changes-what-opens-never-what-is-decided.md)).
- **One place and one grammar for decisions.** Quick questions (`ask_user`
  and held stops) can settle from the queue or the window, while rich
  approvals (exit approvals, artefact proposals, pixel asks) decide inside
  the conversation window with full context and have a card that only opens
  it. All wait in the queue from the start; the host opens no card while the
  window is in front of the person. Every decision card follows one shared
  grammar
  ([ADR-0379](../adr/0379-the-chat-window-one-place-for-a-decision-ids-unique-per-conversation-and-what-the-person-reads.md),
  [ADR-0404](../adr/0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md)).

In the chat window the same levels mark the transcript, fold the trail,
and colour the **roster**: the Conversations tab lists the conversations
other chat windows hold with what their turn is doing, then runs that can
be resumed, then closed ones (ADR-0265, Updates). The precedents, from IRC
clients to alarm management, are in
[juggling-many-agent-streams](../adr-background-work/juggling-many-agent-streams.md).

### 10. Cost and runaway loops are the host's to bound

Three records carry it.
Model calls are metered per account and admitted, clamped, queued or
refused by rules, with the queue ordered by window state
([ADR-0300](../adr/0300-metered-model-calls-and-rules-a-moderator-writes.md)).
A built-in moderator turns live events into signals, such as a repeated
call or a context that only grows, and climbs an escalation ladder that
tells the person rather than asking them
([ADR-0302](../adr/0302-a-built-in-moderator-loop-signals-and-an-escalation-ladder.md)).
An unattended mode, compiled in by a build tag, lets the host decide grant
requests within a ceiling the person preset, a request for a destination
such as `expose:` included
([ADR-0298](../adr/0298-an-unattended-mode-the-host-decides-within-preset-bounds.md),
[ADR-0407](../adr/0407-an-exposed-dataset-a-program-on-this-machine-reads-an-ad-hoc-dataset-by-alias-and-token.md)
§SD4).

A fourth is the conversation's own and not the host's: a
chat or a chatlet may carry **stops**, named queries over the conversation's
run that hold its turn, end it, end the conversation or close its window when
they return rows the person has not acknowledged
([ADR-0370](../adr/0370-stops-declared-conditions-that-hold-or-end-a-conversation-each-a-query-over-its-run.md)).
A stop reads the words the moderator is not given; it grants nothing and is
no safeguard against a model that means to avoid it.

### 11. A conversation has a workspace

Beside the transcript, a conversation may hold an **artefact**: one
markdown document the model edits with tools, under the ceiling, with a
lint and a diff the person reads
([ADR-0282](../adr/0282-chat-artefact-one-markdown-document-per-conversation.md)).
Screenshots the model collects sit beside it, sealed on disk under a budget
([ADR-0284](../adr/0284-chat-artefact-screenshots-sealed-under-a-budget.md)).
The artefact can be exported to the snapshot store and handed to mdedit
([ADR-0342](../adr/0342-chat-artefact-export-to-lading-and-the-handover-to-mdedit-by-snapshot.md)).
An Analytics tab shows the agent surface and what of it was
granted and used ([ADR-0283](../adr/0283-chat-analytics-the-agent-surface-and-what-was-granted-and-used.md)),
and past conversations are read in play over SQL
([ADR-0239](../adr/0239-play-chat-panel-and-chatview-widget.md),
[ADR-0264](../adr/0264-retained-model-conversations-on-facts.md)).

A task can also keep named intermediate results — a `SELECT` and a name —
whose tables live in a ClickHouse session the host holds for the task and
are made again from their definitions when the session is lost; every window
working for the task reaches the same ones
([ADR-0406](../adr/0406-session-data-sets-named-reads-a-task-keeps-in-a-clickhouse-session-and-makes-again-from-their-definitions.md)). In play the model keeps one with `query`'s `keep_as` and reads
it in later statements as `session('<name>')`.

A result can also leave the host's process for a program on the same
machine — a grader, a script, a ClickHouse server reading it with `url()` —
when the person, or a task under `expose:<prefix>`, **exposes** an ad-hoc
dataset: the host serves it on its loopback port to a request presenting a
token that only the answer to the exposure carries, until it lapses with
the dataset, the window or its lifetime
([ADR-0407](../adr/0407-an-exposed-dataset-a-program-on-this-machine-reads-an-ad-hoc-dataset-by-alias-and-token.md)). A task exposes only what its own call published; every expose
and every read is on the trail. In play the model calls `expose_dataset`
and hands the URL and the `url()` line on in its reply.

### 12. Long work does not hold a turn open

A command declared asynchronous stays `running` after it applies, until the app
says its work settled. A turn's tool call waits for it for a bounded time; past
that the call is **pending**, the turn goes on or ends, and a watcher follows the
work. When it settles, a `completed` entry records it at once, under its label,
and the model reads it in a note at the next round. If no turn is running the
window starts one, within a limit, and not after the person pressed Stop
([ADR-0358](../adr/0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md)).

*Why not let the work outlive the window:* a grant dies with its window instance,
so a turn with no window would need another answer about whose authority it
acts under. Everything here stays inside the window that holds the grant.

### 13. Windows, instances and lifetimes

The chat app is multi-instance: each window is one conversation, one run
and at most one turn at a time, and the person opens as many as they like.
The window is the presentation and the audit key; the run is the security
unit; the task is the authority unit. A grant is bound to the window
instance that asked for it and dies when the instance drains its lifetime
scope ([ADR-0322](../adr/0322-app-instances-drain-a-lifetime-scope-between-unmount-and-unload.md)).
Identifiers for runs and entries come from tagged id streams leased from
the one server
([ADR-0319](../adr/0319-tagged-id-streams-leased-through-one-row-on-the-one-clickhouse-server.md)).

### 14. Two model lanes, lane migration, and server state

The host configures up to two model routes, **near** (the unprefixed
`BOXER_LLM_*` variables) and **far** (a `BOXER_LLM_FAR_*` copy), plus an
optional **transcription** route (`runtime.llm.transcribe`) for audio input.
A lane is one endpoint and one model; near and far are roles the deployment
assigns. Every model call names its lane; a chatlet's pin decides first, then
the person's, then a lane rule the deployment selects, which a consuming
repository may register. A lane that is missing or would carry confined
content off the box is refused by name (`LaneRefusedError`, rechecked on
every round); nothing silently falls back. The lane and what chose it are on
the request entry before the call leaves. A lane may be given a number of
**streams**, the calls it carries at once, which the model service enforces
as a ration rule on the lane's account; calls beyond it wait
([ADR-0410](../adr/0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md)).

When the **far** lane stops answering or the person chooses to move a
conversation between lanes, **lane migration** moves it explicitly (with
multi-part compaction if the destination context is smaller) and records the
migration in the journal
([ADR-0428](../adr/0428-migrating-a-conversation-between-lanes.md);
[how-to](../howto/dual-lane-and-migration.md)).
Automatic far-down migration moves only from `far` to `near` (never `near` to
`far`), and only when `near` admits the conversation's label. For local model
servers that retain KV-cache conversation slots by session name, the model
service tracks active names, re-read counts, and explicit release
([ADR-0420](../adr/0420-lane-states-and-session-names.md);
[how-to](../howto/model-server-conversation-state.md)), and an optional
collector (`boxer enginelogd`) ingests server-side engine logs onto the trail
([ADR-0421](../adr/0421-engine-log-ingestion.md)).

*Why:* local and remote models serve different content and costs, and a
choice nobody can audit is the choice this layer exists to prevent.

### 15. An app can tell a conversation something unasked

An app declares notifications on its manifest and sends them through the
host. A task hears an app only when its grant names `notify:<app id>`; a
headless service is heard from its running instance. The content is read
back labelled, recorded as a `notified` entry on arrival and told to the
model in a note, waking a turn within the same limits as a completion
([ADR-0411](../adr/0411-notifications-an-app-a-task-holds-tells-the-harness-unasked-as-labelled-data-under-the-grant.md)).

*Why:* a service has no frame to be asked in, and an unsolicited sender is
the one input whose volume nobody chose, so it is admitted, bounded and
recorded by the host.

### 16. Sub-runs: a fresh context for part of the work

With sub-runs on, the model can hand a brief to a sub-run: a run of its
own in the same window, linked on its row to the call, that sees only the
brief, the artefact and, read-only, the task's windows. It works under a
task derived from the conversation's, which only narrows, and its answer
returns as a pending call does, with the operations it read and the
artefact revisions it wrote listed by the harness. Untrusted taint and
confinement propagate upward from a sub-run to its parent conversation.

A sub-run has one of three kinds. **Work** is the above. **Verify** checks a
claim: the harness, not the model whose work is checked, says what a check
is and frames the claim, and the sub-run changes nothing of the work it
checks. **Consult** is one question with no tools, so the brief is all the
model asked receives. The lane rule places each kind — under the rules
other than the default `near`, and with nothing pinned, a verifier on the
lane the turn is not on, where there are two — and a conversation is limited
in how many sub-runs it starts in all and, by a lane's streams, at once.
Started with windows open, a working or verifying sub-run may also open
windows within the launches the person granted the conversation and make
there the commands an app declares per-instance; those windows pass to the
conversation's task when it ends
([ADR-0412](../adr/0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md);
[how-to](../howto/subruns.md)).

*Why:* parts of a task often need a clean head; doing that work in the
harness keeps every model call under its journal, labels and limits, and
the window's lifetime bounds it.

### 17. Chatlets, embedded chat, user attachments, and citations

- **Chatlets and embedded chat.** A committed Markdown document can
  specialise `apps/chat` into a launcher entry with fixed prompt instructions,
  ceiling caps, lane pins, starters, and stops
  ([ADR-0364](../adr/0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md);
  [how-to](../howto/chatlet-authoring.md)),
  and other apps can embed a chatlet pane directly inside their own window
  ([ADR-0368](../adr/0368-an-embedded-chat-a-chatlet-drawn-in-another-apps-window-under-the-hosts-governance.md)).
- **User-supplied images and texts.** Beside model captures, the person can
  upload PNG/JPEG images
  ([ADR-0385](../adr/0385-images-the-person-adds-to-the-chats-artefact-and-sends-with-a-message.md))
  and read-only Markdown texts
  ([ADR-0422](../adr/0422-texts-beside-the-chat-artefact.md))
  into the artefact's Attachments tab. Both mark the conversation as having
  read untrusted content once sent or read by the model, and artefact
  endorsement covers text, images, and texts together.
- **Citations and grounding checks.** Replies and artefacts that cite
  recorded queries or checks display grounding status; copying or handing
  text to `mdedit` holds once for confirmation when cited claims failed or
  lack verification
  ([ADR-0340](../adr/0340-cited-replies-assertions-the-window-checks-and-verdicts-in-the-journal.md)).

## What bounds a model's SQL at the server

A run an agent's work causes is sent with `readonly=2`, and play and the
other windows that run SQL for an agent classify the statement first
(`analysis.ClassifyQuerySecurity`) and refuse a write or an egress. Both are
checks in the client. `readonly=2` stops writes and DDL; it is not relied on
to stop table functions — `url()`, `s3()`, `remote()`, `file()` — which read
from, and send to, places the person did not name.

Behind those checks is a second one, in the process but outside the app.
An app that runs text a task supplied names the task on the run, and the
name travels with the statement to the fairlead
([ADR-0367](../adr/0367-sql-statements-leave-through-one-fairlead-and-each-is-placed-in-a-stratum.md)),
where every statement leaves the process — over the bus to a local query
process too. A host installs a pass there (`taskread.Pass`) that lets a
statement carrying a task leave only when `analysis.ClassifyQuerySecurity`
proves it a safe read (`QuerySecurityRead`), refusing writes, DDL, and
network or file table functions, and running the fallback classifier
unconditionally when the parser rejects the text
([ADR-0403](../adr/0403-a-statement-a-task-wrote-leaves-only-as-a-read.md)).
The same classifier guards `keelsonquery.Gate` on the host's introspection
endpoint and `tally`. The key is who wrote the text, not who caused the run:
a write an app composes itself on a task's behalf carries no task and is
bounded by the grant, not by this pass.

That pass has the limits of where it sits. The task name is the app's
declaration, so an app that runs a task's SQL without checking or naming it
is not stopped. And a run that leaves the process — play's runs against the
host's own introspection endpoint — is judged at play's exit and again at
`keelsonquery.Gate`, though it arrives at the far side without the task
identity.

The barrier that does not depend on the client is the server's. Run the
host whose agent work should be bounded under a ClickHouse user that holds
no source privileges and reads only what it is granted. The statements
follow ClickHouse's documented grammar and were not run for this page; check
them against the server's version:

```sql
CREATE SETTINGS PROFILE boxer_agent_profile SETTINGS readonly = 2 CONST;
CREATE USER boxer_agent IDENTIFIED WITH sha256_password BY '<secret>'
    SETTINGS PROFILE boxer_agent_profile;
GRANT SELECT ON analytics.* TO boxer_agent;   -- the tables agent work may read
-- Grant nothing else: no SOURCES (FILE, URL, REMOTE, S3, …), which is what
-- the table functions need; no CREATE TEMPORARY TABLE; no access to
-- databases the agent should not read.
```

A deployment that lets tasks keep named data sets in a server session
([ADR-0406](../adr/0406-session-data-sets-named-reads-a-task-keeps-in-a-clickhouse-session-and-makes-again-from-their-definitions.md)) grants `CREATE TEMPORARY TABLE` as well, and leaves the `readonly`
profile out: play sends a task's statement that reads a data set with
`readonly=1`, which the server does not accept from a user a profile holds at
2, and play refuses the statement rather than send it without. The grants
bound the user, and each run carries its level. The service composes those
creates itself around a statement it proved a read, so they leave the process
as the service's own text, and a grant destination of their own,
`clickhouse-session:<host>`, admits them; but the server then no longer
refuses a temporary table a task's own text asks for, and the checks in the
client are what stop one. Those checks read the text as boxer's lexer does;
the one difference from the server found so far — the server nests block
comments — is refused by both classifiers, and others are not ruled out.

Point the host at it with `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD_FILE`.
A host has one ClickHouse identity, so the person's own runs on that host
are bounded the same way; a deployment that wants the person unbounded and
the agent bounded runs them on separate hosts: the pass above refuses a
task's non-read in the client, and only a second identity bounds it at the
server.

## What is deliberately not there

The design study lists these as sketched, not designed; each needs its own
record before code
([agent-harness §2.7, §6](../adr-background-work/agent-harness.md)):

- **Sub-runs beyond one level, or outside the window** (§16): a sub-run
  starts none, and none outlives its window. The trail's `delegation`
  component names the agent task a row is work of, a sub-run's derived task
  among them; it is not this item.
- **Fan-out and selection**: several samples of one request, verified and
  chosen by a rule. A verifying sub-run (§16) checks one result; it does not
  choose among several.
- **Automatic escalation from near to far**: a turn automatically promoted
  to a stronger remote lane after failures. A consult (§16) is the model's
  own decision, and far-down migration (§14, ADR-0428) moves only from `far`
  to `near`, never `near` to `far`.
- **A sub-run that changes a window the conversation holds, or makes a
  consequential command**: it changes only windows it opened, with the
  commands an app declares per-instance (§16).
- **Concurrent execution of tool calls** within one turn. Multiple tool
  calls in one reply run in order and share journal appends (ADR-0427), and
  pending async calls (§12) overlap in the background, but the tool-mode
  seam runs each round's dispatch sequentially.
- **Cross-run memory**: a model reading another conversation's journal.
- **Window-less or scheduled runs**: a conversation with no window to show
  it (ADR-0308 §SD11).

## How it is exercised

The headless host runs **scenes**: a scripted model answers from a file,
the driver clicks and reads the accessibility tree, and the trace asserts
what the person would see. The chat's scenes are under
[apps/chat/scenes](../../apps/chat/scenes); the step vocabulary is in the
[imzero2-drive skill](../skills/imzero2-drive/SKILL.md). A coordinator
driven by hand, [apps/agentconsole](../../apps/agentconsole), exercises an
app's catalog and the dispatcher without a model. Settings arrive through
the `BOXER_CHAT_*`, `BOXER_AGENT_*`, `BOXER_LLM_*`, `BOXER_ATTENTION_*`,
`BOXER_TRAIL_*`, `BOXER_CELL_*`, and `BOXER_EGRESS_*` families in
[env-vars](../env-vars.md).

## Reading order

| If you want to… | Start at |
| --- | --- |
| add an operation or direct tool to an app | [app-operations-and-direct-tools](../howto/app-operations-and-direct-tools.md), ADR-0269 §SD1–SD2, and play's catalog ([ADR-0270](../adr/0270-play-operations-catalog-and-agent-limits.md)) |
| author a chatlet or embedded chat pane | [chatlet-authoring](../howto/chatlet-authoring.md), ADR-0364, and ADR-0368 |
| configure dual lanes and lane migration | [dual-lane-and-migration](../howto/dual-lane-and-migration.md), ADR-0410, and ADR-0428 |
| change what the model is told | ADR-0308, ADR-0309, then the prompt book under [apps/chat/prompts](../../apps/chat/prompts) |
| add a coordinator tool | ADR-0315, then the tool registry in [apps/chat](../../apps/chat) |
| understand a refusal | ADR-0269 §SD5–SD6, ADR-0280, ADR-0312 |
| review the audit trail and seals | ADR-0277, ADR-0314, and [ADR-0350](../adr/0350-a-trail-viewer-one-system-app-over-the-marts-a-case-a-window-a-verdict-and-review-marks.md) |
| read a conversation back | ADR-0308 §SD10, ADR-0313 |
| judge a security claim | ADR-0307, then ADR-0311, ADR-0312, and ADR-0403 |
| extend to several cooperating agents | [subruns](../howto/subruns.md), this page's "What is deliberately not there", then agent-harness §2.4 and §6 |
