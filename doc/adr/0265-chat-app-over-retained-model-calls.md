---
type: adr
status: accepted
date: 2026-09-27
reviewed-by: "p@stergiotis"
reviewed-date: 2026-10-07
---

# ADR-0265: A chat app over retained model calls — session-only, and a coordinator of apps

## Context

[ADR-0264](./0264-retained-model-conversations-on-facts.md) lets an app
ask the host to keep its model conversations on `boxer.facts`, and gives
it no verb to read them back: the kept text is a record, read with SQL,
and removable by one statement to check that no app relies on it
(§SD6). Nothing sends retained requests yet.

What chat products offer, and which of it touches the storage, is
surveyed in
[llm-chat-app-requirements-survey](../adr-background-work/llm-chat-app-requirements-survey.md);
the verdicts below follow its v1/defer split.

The parts a chat needs exist separately: `llm.complete` takes a
multi-turn history and returns one answer
([ADR-0254](./0254-model-inference-as-a-keelson-capability.md));
`widgets/chatview`
([ADR-0239](./0239-play-chat-panel-and-chatview-widget.md)) draws a
transcript from a model rebuilt every frame and lets the host draw a
message body itself; `widgets/markdown` renders one; `bgjob` and
`jobprogress` run a request off the render goroutine with a cancel.
What does not exist is a composer, a turn loop, and an app that holds
the two grants.

## Decision

We will build a standalone app, named chat, that holds a conversation
in memory for the length of its window session, sends its turns on
`llm.retain.complete` unless the user turned keeping off for that
conversation, and reads nothing back. With Apps on, a turn is a tool loop
over the host's `runtime.agent` services, and the app is the conversation's
coordinator under ADR-0269 (SD6). With Questions on, the model may ask the
person structured questions through a tool of the app's own (SD7).

### SD1 — A standalone app, not a play pane

The app declares `llm.ClientCaps` and `llm.RetainCaps` and nothing else.
Play stays what it is for conversations: the SQL viewer of what was
kept, through its Chat pane over a query on the `llmMessage` kind.
Putting the chat in play would give play the retain grant and a second
reason to exist beside running SQL; the manifest would no longer say
which of play's gestures keeps text.

### SD2 — The conversation is the app's, for one session

The history the app resends each turn is its state; a new window starts
an empty conversation with a fresh id. The app never reads the
`llmMessage` rows, so it passes the ADR-0264 ditch check by
construction — ditch every row and it behaves the same. Past
conversations are read in play. Resuming one in the app is the
deferred step, and would make the reliance deliberate (SD5).

### SD3 — The turn loop

A turn appends the user's message to the history and sends the whole
history with the conversation id and the previous reply's call id as
parent, as a background job. Its reply is appended as the assistant
message the next turn echoes, so the service's prefix check (ADR-0264
§SD3) holds and each turn keeps only what is new. One turn runs at a
time; the composer stays editable while it does, so the next message can
be written, and sends once the answer is in. Cancel — or Escape in the
composer — ends the wait and
stops the provider call (`llm.cancel`, ADR-0254's 2026-09-27 update); a
kept turn keeps its messages with the call's error, as a refused one
does (ADR-0264 §SD4). A failed, refused or cancelled turn stays in the
transcript as a failed bubble with the reason, and the next turn
continues from the last successful reply.

**The last turn can be taken back.** Retry sends a failed last turn
again; a failed turn never reached the history, so only the transcript
changes. Regenerate and Edit take back the last *answered* turn: the
history and the parent return to what they were before it, so the next
request is the one that turn sent, naming the same parent — a branch,
which the service keeps beside the first (ADR-0264 §SD3). Regenerate
sends the message again at once; Edit puts it in the composer and marks
the resend edited, and Cancel edit puts the turn back while nothing was
sent since. Only the last turn: an earlier one is in the history every
later turn resent, and taking it back would drop those turns from the
transcript. The transcript shows the branch it is on and no other; a
kept conversation holds both in its rows.

The whole answer arrives at once. Streaming is deferred with ADR-0254
§SD7; until it exists a pending turn is a placeholder bubble with a
spinner and the elapsed time.

The app never shortens the history it sends. A conversation that
outgrows the model's context fails with the provider's error, shown on
the failed bubble with New conversation as the way on. The capability
already accepts a declared window (ADR-0264 §SD3), so a later version
can send one without changing what is stored; choosing the window —
how much to drop, whether to keep the system message — is a decision of
its own (SD5).

### SD4 — What the app shows

- **The transcript** is chatview over the in-memory history in its
  thread layout (ADR-0239, update of 2026-10-05): every message a
  full-width block from the left edge, the person's tinted, under a line
  with the sender and the time; a tool call's line sits at the left edge as
  well. Long answers, code and the tool trail get the pane's width, and
  nothing is right-aligned, so no body is measured. Every message body —
  the user's as well as the model's — is rendered as markdown, with the message's actions under it: Copy on every message,
  Retry and Edit on a failed last turn, Edit on an answered one, and
  Regenerate on the last answer (SD3). A reply's code blocks carry Copy,
  and an `sql` block Open in play, which opens a play window with the
  SQL in its editor, not run: the SQL is the model's, and the person runs
  it. A turn that lands is shown from its start — the question at the
  top of the view, then the answer — rather than at the end of a long
  answer. Before the first send the transcript says what the window talks
  to, whether it keeps, and how to send.
- **A failure is inspectable.** Under the reason, Details shows the
  failure's class, the call's id in the host's call record, when, how
  long the call took, and the error's whole text, selectable; Copy
  details puts them on the clipboard, and Open call in play opens the
  call's row of `keelson('llm_calls')` (ADR-0254, 2026-10-03 update). A
  failure that never reached the service has no call id and no row.
- **What an action did.** Copy and Open run off the render thread; the
  line above the composer says what each did, and a failed one says why
  and stays until dismissed.
- **The composer** is a multi-line text input highlighted as markdown
  with mdedit's lexer (which colours the text's own bytes, where the
  canonicalising highlighter would colour a rewrite), and a Send button
  beside it;
  Ctrl+Enter sends, gated the way play's SQL editor gates Run: the chord
  is read for the whole process and acted on only by the instance whose
  window is focused (`app.WindowFocusI`), so two open chats do not both
  send. A focused text input does not compete for the chord.
- **The conversation's id**, in the bar and in the Settings panel, to
  read and to copy: the key the host's records carry for what the chat
  did ([ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md) §SD1), so a
  person can go from the window to its rows.
- **The model and the host** from `llm.describe`, in the bar, as
  ADR-0254 §SD1 asks; with no model configured the transcript gives the
  reason and there is no composer.
- **Whether a turn was kept.** A reply whose verdict is not kept shows
  the reason until dismissed, once per conversation, so a deployment
  below `durable` is visible rather than silent; the Keep badge's hover
  keeps it after.
- **Keep this conversation**, an option in the Settings panel
  ([ADR-0280](./0280-a-ceiling-on-what-a-chats-model-may-do-scored-on-a-ladder.md) §SD5), on by
  default. Off, the conversation's turns go on `llm.complete` and no
  text is recorded: the audit rows of [ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md) — counts, sizes,
  digests, the conversation and turn ids — are written either way. It is
  the one "no text kept" choice a user has,
  the temporary chat of the products surveyed. It is fixed at the first
  send, so a conversation is kept whole or not at all.
- **The context used**: the last call's input and output tokens against
  the model's context size, which `llm.describe` reports when the host
  knows it (ADR-0254, 2026-10-03 update) — a meter, and from 80 % a line
  above the composer that says the next answer may not fit and New
  conversation is the way on (SD3). Without a size it is a count.
- **The title.** A conversation is called by the first line of its first
  message until the first answer lands; the app then asks the model once
  for a title of a few words — on `llm.complete`, never kept, under the
  sensitivity the conversation holds — and a person's rename wins over
  both. The title lives with the window, like the conversation; keeping
  it is decided with resume (SD5). Its hover says where it came from, and
  why the model's did not land when it did not.
- **Open in mdedit** hands the conversation to a new mdedit window as a
  markdown document (ADR-0178, 2026-10-03 update): the title, the model,
  when it started, whether it was kept, its id, then every message under a
  heading of its own, the tool calls as a list and a failure as a callout
  with its details. It is the branch the window shows. mdedit holds it
  unsaved, apart from the document it keeps.
- **New conversation** clears the transcript and mints a new id.
- **Where past conversations are.** The app says, once, that a closed
  conversation is read in play, since a user expects history to survive
  the window and this one does not — only for a conversation that is
  being kept.

### SD5 — Deferred, recorded

- **Resume and a conversation list**: a host table over the
  `llmMessage` kind, read under a `keelson.query` grant
  ([ADR-0253](./0253-introspection-table-reads-as-a-bus-capability.md))
  and scoped to the caller — the `app_logs` shape.
- **Tools beyond the coordinator's** (SD6): a capture the model views as
  an image, the operations of apps that serve no catalog.
- **Streaming** (ADR-0264 §SD7), and **keeping a title** — decided with
  resume, which is what would read it.
- **Edit and regenerate of an earlier turn**, and **the branches side by
  side** — a regenerated answer's earlier versions, an edited message's
  earlier text. SD3 takes back the last turn only, and shows one branch.
- **A context window** (SD3): what to drop when the conversation
  outgrows the model, sent as a declared omission.
- **A system prompt** of the person's. The only one is the coordinator's
  (SD6), fixed before the first send of a conversation with Apps on, since
  changing it later rewrites ordinal 0 and costs a fully kept turn
  (ADR-0264 §SD3).
- **Deleting a conversation.** Every hosted product surveyed offers it;
  here kept text stays until removed by hand (ADR-0264 §SD6/§SD7). The
  delete is its own decision, taken with ADR-0264's purge policy.
- **Branching into a new conversation**: a parent from another
  conversation. Decided with resume.
- **Sensitivity**: typed text is `ordinary`. A chat that pastes query
  results would have to carry their label, and this one has no way to
  paste them.

### SD6 — The coordinator (ADR-0269)

With Apps on, the model may work in windows the person shares, and only
through the host:

- **Registration.** The person registers the app as a coordinator
  (`BOXER_AGENT_COORDINATORS`); the manifest's `runtime.agent` grant alone
  lets it ask for nothing. A window of a registered chat starts with Apps
  on, since the registration is the intent Apps serves; the person can
  turn it off in the Settings panel before the first send. What the
  model may then do is bounded by the panel's ceiling, which the host
  enforces ([ADR-0280](./0280-a-ceiling-on-what-a-chats-model-may-do-scored-on-a-ladder.md)). A conversation started without Apps is
  marked "no apps" in the bar — its model has no tools and says so when
  asked to open a window — and the empty window says the same before the
  first send.
- **Fixed tools.** `request_access`, `list_windows`, `describe_app`,
  `call_operation`, `open_window` and `stop_task`. Operation schemas load on demand
  through `describe_app`; a call's key is the model's tool-call id.
- **A turn.** Before the first model call the app asks the host for the
  changes others made since the previous turn (`runtime.agent.turn`) and
  puts them before the person's message; then it alternates model calls
  and tool calls for at most the chat's rounds per turn, and the
  transcript shows each tool call as a system line — also when the turn
  stops without an answer, which, unanswered, is not resent. The person
  sets the rounds per turn in Settings, within `BOXER_CHAT_ROUNDS_MIN` and
  `BOXER_CHAT_ROUNDS_MAX` (24 to start with); a change applies from the
  next turn, and the last round offers no tools, so a turn that reaches it
  still answers. The fixed prompt says the rounds are limited without
  naming the number, since the number can change within a conversation.
- **The trail.** While a turn runs, the waiting bubble lists its steps
  as they happen — each model call with its tokens and the tools it asked
  for, each tool call with its title and time, the running one with how
  long it has run — the latest eight one by one and the earlier folded.
  A call that waits on the person — a request for access, a widening, a
  proposal — says "waiting for you" with how long, and what it sent folds
  under it; once done, a wait of a second or more stays on its line.
  A finished step opens to what the model wrote beside its calls, the end
  of its reasoning, the call's arguments and what came back, each bounded
  and selectable, with Copy step where there is something to copy. Once the turn lands, each tool line in
  the transcript keeps its steps under Details: the model call that asked
  for it, on a round's first tool, and the call itself. Steps live with
  the conversation in memory, as the transcript does; the model's answer
  itself is not streamed (ADR-0286).
- **What the model reads.** Content an app marks untrusted, window titles,
  and every capture arrive between `<<untrusted …>>` delimiters with their
  source, and the fixed system prompt says such content is data. A
  confined result the host would not hand a remote model arrives as a data
  handle. Every model call declares the highest label the conversation
  holds.
- **One task per conversation.** The grant names the conversation; a new
  conversation stops the task, and the app's row shows the task, whether it
  read untrusted content and whether it holds confined content, with Stop.

### SD7 — Questions: the model asks the person with a form

With Questions on, the model is offered `ask_user`: one to four questions,
each with an optional short header, two to six options with an optional
one-line description, and whether several options may be chosen. The app
draws them as a form in the pending bubble — radio buttons for a single
choice, check boxes for several — with a note field under each chosen
option, a line per question for an answer of the person's own, and Answer
and Skip. The shape follows the question tool of Claude Code.

- **No grant.** The tool reaches nothing outside the chat window: what it
  shows is the model's text, and what it returns is what the person
  typed. It is not a `runtime.agent` call and needs no registration.
- **Its own toggle**, beside Apps, fixed at the first send with Keep and
  Apps for the same reason: the system prompt is ordinal 0 (SD5). Either
  toggle makes the turn the tool loop of SD6; with Questions alone,
  `ask_user` is the only tool and the window tools answer that there is
  no such tool. A separate toggle keeps a conversation with neither a plain
  completion, which an endpoint without tool calls still serves.
- **The call waits inside the turn.** The tool call blocks until the person
  answers or skips; the answer, as JSON, is the call's result, and the same
  turn continues. Cancel and New conversation withdraw the question with
  the turn. Answer is refused until every question has a chosen option or
  an answer of the person's own; Skip tells the model to go on and say what
  it assumed.
- **What stays.** The transcript's tool line for the call names each
  question by its header and what was chosen, with the notes. The
  questions and answers are tool messages in the history like any other.

### SD8 — The turn is a declared machine

Where a turn stands was implied by several things at once — the pending
turn, the job running it, the edit in progress, the question form — and
"busy" looked the same whether the model was thinking or a dialog waited on
the person. Two defects came from that: a cancelled turn that left the
window busy for good, because a job back at idle with a turn still pending
was a state nobody had named, and an action taken while the transcript was
drawing.

The turn's states are named: idle; the model, a tool, and "your turn" while
a turn runs; answered, stopped, failed and cancelled for how the last one
ended; editing while the last turn is taken back. The window does not drive
the machine. Each frame observes the state from the pending turn, from what
the coordinator's loop reports it is waiting on, and from the transcript,
and mirrors it — the way play does for its query result. An observation the
declared edges cannot reach is logged as a contradiction of the model.

- **The person** reads it as a chip in the bar, which opens the graph and
  the history of steps. "Your turn" covers a request for access, a question
  form and a call waiting on a confirmation.
- **An agent** that shares the window reads it through the app's operations
  catalog ([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) §SD2):
  the state, and the machine. The catalog offers nothing that sends a
  message or changes a setting.
- **A scene** waits on the state instead of on a line of the transcript.

Keep, Apps and Questions being fixed at the first message is data about a
conversation, not a state of its turn, and the task's grant has the
dispatcher's phases; neither is in this machine. A record of each turn's
outcome on the trail
([ADR-0277](./0277-one-audit-trail-for-model-calls-and-agent-work.md) §SD10) is still deferred;
the machine's steps are those events.

## Alternatives

- **A question that ends the turn** (SD7), its answer starting the next.
  Rejected: the history would hold a turn that begins with a tool message
  rather than the person's, and text typed in the composer while a question
  is open would need its own meaning. A blocking call is what
  `request_access` already does with the host's dialog.
- **`ask_user` always offered, or only with Apps** (SD7). Rejected: always
  would send `tools` on every turn and fail every turn on an endpoint
  without tool calls; only with Apps would tie a tool that needs no grant
  to the one that does.
- **A play pane** (SD1). Rejected for the grant it would add to play.
- **Resume in v1** (SD2). Rejected for now: it needs a read surface
  ADR-0264 chose not to add to the capability, and a session-only chat
  shows the storage working without depending on it.
- **Tools in v1.** Rejected for now: the loop is play's, and lifting it
  is its own change.

## Consequences

### Positive

- The first consumer of ADR-0264 exercises the whole write path, and
  play already reads what it writes.
- The app holds two grants and no read access, which is easy to review.

### Negative

- Closing the window ends the conversation in the app; it survives only
  as rows to read in play.
- Without streaming, a long answer from a local model is a long wait
  behind a spinner.
- A long conversation ends in an error rather than degrading, until a
  window exists.
- A cancelled turn is kept like a failed one and has no successor. The
  call row's error says it was cancelled, which is what tells it from a
  regenerated answer the user did not follow; a reader that looks only
  at the message rows cannot.

### Neutral

- Nothing in the host changes; the app is a consumer.

## Verification plan — Tier 1

- **Lane: default `go test`.** The turn loop against the llm service
  over a fake provider and an in-process bus: a second turn names the
  first reply's call id as parent and resends it verbatim; a failed
  turn is not a parent; New conversation mints a new id; a conversation
  with Keep off sends nothing on `llm.retain.*`. A taken-back turn's
  next request is the one it sent, from the same parent; Cancel edit puts
  it back; a failure carries its kind and call id.
- **Lane: scene.** The scenes under `apps/chat/scenes` answer from the
  scripted model (`BOXER_LLM_SCRIPT`, ADR-0269 M6): a turn sent, its SQL
  opened in play, the answer regenerated, the turn edited and put back;
  and, against an endpoint that refuses the connection, a failure's
  details copied and its call record opened in play; the model's title
  replacing the first line, a stated context of two tokens filled, and
  the conversation opened in mdedit.
- **What would fail.** A reply appended differently from how it came
  back makes every turn keep its whole history; the fake-provider test
  pins it by checking `MessagesFrom` on the second call.

## Status

Accepted 2026-10-07. Revised in place on
2026-10-01 for ADR-0269's M5: the coordinator of SD6, built and tested
against a scripted model over the host's services. Revised in place on 2026-10-03: the last turn
taken back (SD3), message actions, inspectable failures and the layout of
SD4, built and scene-run; and the title, the context meter and Open in
mdedit of SD4.

Built 2026-09-27 as the chat app beside the other apps. The default lane passes: the turn loop against the llm service over
an in-process bus, and — over clickhouse-local with the ceiling durable —
a second turn keeping only its new messages. A headless run against a
stub OpenAI-compatible endpoint on loopback sent a turn with Ctrl+Enter,
showed the pending bubble and Cancel, drew the markdown reply, the
context count and the not-kept reason under `ring`; it is the first run
of the ADR-0254 capability against an endpoint. It is not a maintained
scene, since the scene runner has no model stub to start. Two additions
to the text above:

- `BOXER_CHAT_DRAFT` seeds the composer, because the driver cannot focus
  an empty unnamed text input — play's `BOXER_PLAY_SQL` shape.
- The Keep badge shows what the host did: a keep the host declined reads
  "not kept", beside the reason, and one with no verdict yet "keep asked".
- While a turn runs, Cancel takes Send's place — a button cannot be
  disabled here.

Revised in place on 2026-10-04 for SD7, built and tested against a scripted
model: the form's validation and reply, and a turn that waits for the form,
is skipped, or is cancelled while it waits.

Revised in place on 2026-10-05 for SD4: the transcript in chatview's
thread layout instead of a dialogue of bubbles. Revised in place on
2026-10-05 for SD6: the trail of a turn, live and kept
on its tool lines, and the rounds per turn as a setting in a configured
range; built, unit-tested against a scripted model, and scene-run in
[chat-trail](../../apps/chat/scenes/chat-trail.scene.md), whose scripted
model holds one reply back (`delayMs`) so the turn can be looked at while it
runs.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## Updates

### 2026-10-02 — refusals the model can act on, and typed operation tools

Runs of a trial protocol over play (GLM-4.6, two tasks; the protocol has
since left the tree, ADR-0269 update of this date) found every examined
failure at a refusal that said what was wrong but not what to do: a
`call` with no `args`, a run whose destination the grant lacked, a grant
asking for nothing. The coordinator changed:

- **`call` is `call_operation`,** and it refuses keys beside `window` and
  `operation` by name instead of dropping them; a refusal of a call with no
  `args` says where arguments go.
- **A refusal carries `next`:** the tool to call and its arguments —
  `request_access` with the destinations a run needs, or the operation's
  argument schema. A grant request naming nothing to open says to name the
  app.
- **A call identical to one refused since the last call that was not** is
  answered without being made again; GLM-4.6 had repeated one refused call
  eighteen times.
- **`describe_app` returns schemas as JSON objects,** not text holding
  JSON.
- **Operation tools** (`BOXER_CHAT_OPERATION_TOOLS`, off by default): each
  operation of a window in the task is also a typed tool,
  `w<window>_<operation>`, beside the fixed tools. It is an experiment, not a
  default: the tool list then changes from call to call.
- **`read_help`** reads the apps' help over `runtime.agent.help`
  (ADR-0269, update of this date): a search across the apps, an app's
  documents, or one section; `describe_app` marks the apps that have help,
  and the prompt says so. It is the apps' documentation, so it is not
  delimited as untrusted and does not taint the conversation.

### 2026-10-02 — statistics, and their handover to play

A **Statistics** panel beside the transcript shows the window's token and
answer statistics across its conversations: the turns, how many were
answered, the model calls and their tokens, and empirical distributions —
the `ecdf` widget, with its confidence band once it is computed — of the
answer time per turn and the input and output tokens per call. A
distribution needs two values with some spread; until then the panel says
so. Records live as long as the window and are kept on the render thread.

**Open in play** publishes them on demand as two ad-hoc datasets
(ADR-0240), `chat_turns` (one row per turn: outcome, rounds, tool calls,
tokens, wall time) and `chat_calls` (one row per model call), and opens a
play window on the turns. Every chat window publishes under those two
aliases, and a play window follows the newest. `BOXER_CHAT_ADVANCED=false`
hides the panel and the button; the manifest still declares the publish
and open grants, which are then unused.

### 2026-10-02 — a turn ends with an answer; play's reference in the prompt

A turn that used every round ended with no answer and a failure line: in
one observed turn 24 rounds of tool calls, 98k input tokens and 268 seconds
left nothing to read. The last round now offers no tools (`tool_choice`
`none`) and the host asks for the answer with what was found and what is
open; the note goes to that call only and is not resent. The prompt names
the bound, and the waiting line shows the round, "round 7 of 24", so a long
turn reads as working.

The prompt also carries the reference an agent needs before it writes SQL
in play: `keelson('<table>')` reads the host's own tables, with
`keelson('tables')` and `keelson('columns')` to discover them, and which
destination a run needs; and that play's `list_snippets`, `read_snippet`
and `list_functions` (ADR-0270, update of this date) hold worked queries and
the functions a query may call.

### 2026-10-02 — titled calls, and a task that ended

Every tool takes an optional `title`, a few words the person reads while
the call runs ("round 3 of 24 · Reading play's buffer") and in the
transcript after it. The coordinator strips it before dispatching, so it
reaches no app and does not make two calls differ for the repeat check; an
operation with a `title` argument of its own keeps it and its calls go
untitled.

A conversation outlives its task: when a call answers that the task ended
or its handle is unknown (ADR-0269 `TaskGone`), the coordinator forgets the
grant and the next `request_access` asks for a new task; a late task is
extended by `request_access` instead (ADR-0269, update of this date).

### 2026-10-08 — a call that waits on the person waits with the turn

A held call — a widening, a late task's request for more time, a
proposal — was watched for ten seconds, after which the model read
`input_required` and went on; the person's later approval ran the call,
and no turn read its outcome. A model that retried then made it twice. A
call that waits on the person now waits as long as the turn runs, as
`ask_user` does: the host expires an undecided widening, and stopping the
turn withdraws the call (`cancel`, ADR-0269, update of this date). The
ten-second bound stays for a call that does not wait on the person,
counted from the person's decision.

The repeat check now holds within a turn: a new turn starts without the
calls refused before it. The person's message is a change, and a grant
request that expired while they were away must reach their dialog again
when they ask for it.

### 2026-10-12 — levels, the host's queue and the roster

[ADR-0323](./0323-attention-levels-one-table-two-scales-configurable-within-a-floor.md)
gives every step of a turn a level from one table the host holds. The
window reads it for the transcript's mark per line, for folding the trail's
*data* steps, and for each conversation's level in the roster: the highest
reached since the person last looked. A window marks what landed while it
had no focus as "new since you looked", and **Watch** raises the
conversation's finished turns to *highlight*, which the host's control
counts when the turn ends unseen.

[ADR-0324](./0324-the-persons-decisions-wait-in-a-host-queue-not-in-modals.md)
puts an `ask_user` question (SD7) in the host's queue as well as in the
pending bubble. A question of one single choice of two to six options is
answered in its card; the first answer wins, as a tool result the same as
one given in the window, and the other surface withdraws its form. A
question past the flood limit is not asked: the model is told the person
is not taking questions now, and to say what it assumed.

The Conversations panel is a roster: conversations held by a chat window
first, with what each window's turn is doing, its colour and its pace, and
Raise; then the open runs no window holds, which Resume continues; then the
closed ones.

### 2026-10-12 — a whole `ask_user` form in the host's card

The host's card answers the whole form, not only a single choice
(ADR-0324, update of the same date): up to four questions, single or
multiple choice. The window's "or answer in your own words" field has no
counterpart in the card; a form that needs the person's words, such as an
exit approval's justification, is answered in the window only.

### 2026-10-12 — the window's body is a dock

The chat window's panes were fixed: the composer a bottom panel, the
Conversations, Settings, Analytics and Artefact panels side panels of set
widths, opened by the bar's toggles. The body is now one dock, as play's
is: the transcript, the composer split below it, and the four as tabs of a
column beside them. Every divider drags; the initial fractions are a
preset, and once the person drags one the dock's own state wins for the
window's life. The composer's input fills its pane. The bar stays fixed,
and its buttons bring a tab to the front. The tab set is fixed when the
dock is first built — a tab declared later lands beside the transcript —
so a tab whose feature is off stays and says how to turn it on. Work a
tab does only while it is in front, such as the roster's refresh, reads
whether it was drawn last frame.

### 2026-10-13 — the tabs without buttons in the bar

The bar's Conversations, Settings, Analytics and Artefact buttons only
brought their tab to the front, which the tab strip does; they are gone.
What they carried moved to the tabs: the Artefact tab's title says when a
change waits, the Conversations tab's counts the highlights. The scale of
what the model may do stays in the bar, and its line opens the Settings
tab. The dock draws no close buttons, as no tab closes, so the column's
four titles fit at the window's default width.

### 2026-10-27 — what SD5 deferred, and which later records settled it

SD5 stands as written at acceptance; most of its items have since been
decided elsewhere, and [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)'s
table of affected records asked this entry to say which. SD2's "the
history the app resends each turn is its state" is superseded in substance
by the same record: the conversation's only input is its run journal, and
the app holds no message list.

- **Resume and a conversation list** — ADR-0308 §SD4–§SD6, and the
  Conversations tab as the roster of
  [ADR-0324](./0324-the-persons-decisions-wait-in-a-host-queue-not-in-modals.md) background §3.1.
  Not through `llmMessage` under a `keelson.query` grant, as SD5 expected,
  but through the run journal's service.
- **Keeping a title** — the model's title is one journaled call under the
  first turn (SD4, revision of 2026-10-03); its outcome carries the title,
  and a resumed run reads it back, under a rename the roster kept where
  there is one (`adoptTitle`).
- **A context window** — compaction as journal entries,
  [ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md).
- **A system prompt** — the host's is a prompt book of sections,
  [ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md) §SD6,
  written to the journal as `section` entries. A prompt of the person's own
  stays deferred.
- **Deleting a conversation** — a tombstone, ADR-0308 §SD8: bodies emptied,
  chain and heads kept.
- **A capture the model views as an image** — `artefact_capture`
  ([ADR-0284](./0284-chat-artefact-screenshots-sealed-under-a-budget.md) §SD3)
  and `artefact_view_image` under the Pixels setting
  ([ADR-0287](./0287-chat-pixels-a-setting-for-showing-screenshots-to-the-model.md)).
  The operations of apps that serve no catalog stay out of reach, by
  [ADR-0318](./0318-model-inference-is-the-harnesss-apps-expose-operations.md)'s
  rule that an app takes part by exposing operations.
- **Sensitivity** — the labels of
  [ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md):
  typed text is still level 0, and what an app returns or a route discloses
  carries its level and tier beside it.

Still deferred, as SD5 has them: **streaming**
([ADR-0286](./0286-streamed-model-answers-over-a-private-inbox.md),
proposed — the client's stream verb exists, the service and the chat's use
of it do not); **edit and regenerate of an earlier turn** and **the
branches side by side**, which wait on branch-aware projection over a
`parent` ordinal ([ADR-0309](./0309-context-projection-as-sql-over-the-journal-in-a-local-worker.md) §SD8);
**branching into a new conversation**; and **a system prompt of the
person's**.

### 2026-11-07 — the host says where the model stands: the apps and desktop notes

A conversation with Apps opened the same way every time: `list_windows`,
refused for want of a task; `describe_app` with no arguments; then
`request_access`, `open_window` and a read of the window. In benchmark takes
of the SECO data-quality tasks (a downstream repository's agent
benchmark plan) six to twenty-one calls came before the first that did any
work, 30–80 % of a short task's calls. `describe_app` with no arguments
answers with every app and every operation, 165 091 characters on that host:
the first model call read 9 k input tokens, the second 49.5 k, and every call
after carried the 40 k, two thirds of a short conversation's input.

Two snapshots join the context injector of
[ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md)
§SD11, ahead of the ceiling, told when they are news like the others and
again after a compaction or an unread turn:

- **apps** — every app the model can work with, one line each: its id,
  name and summary, and whether it has help or no operations. 58 apps took
  6 547 characters.
- **desktop** — whether the model has a task and, when it has, the windows
  the task holds, by window, app, mode and load. Titles are left out: they
  are the apps' and the person's text (ADR-0269 §SD7), which a note of the
  host's does not carry, so telling it taints nothing.

The coordinator prompt now points to the notes and names `describe_app` with
no arguments as long, for the app at hand instead. Both notes need Apps on;
a conversation that only asks questions is told neither.

An A/B on the benchmark's five tasks (deepseek-v4-flash, three attempts an
arm, the same host built with and without the notes): no attempt with the
notes made the whole-list call, where every attempt without them made it
once; input tokens fell from 4.78 M to 2.73 M an attempt and from 75.5 k to
37.9 k a call, active time by 64 s, with correctness unchanged within noise
(8.27 against 8.00 figures). The calls before the first that works stayed at
five to seven: the notes make them cheaper, not fewer. Seeing one app's
operations, the model guessed another's arguments more often, each costing a
refusal that carries the schema.

### 2026-12-13 — the last round is asked in words first

The update of 2026-10-02 gave the last round no tools (`tool_choice`
`none`) beside the host's note. Some servers render that choice by
leaving the tool definitions out of the prompt, which changes the
request from its start: a provider's cached prefix is lost, and a local
server holding the conversation reads all of it again, on the one
request of a turn that is longest. The last round now goes out as every
other round does, tools and choice unchanged, with the note as its last
message; the note already says that no tool can be called. A reply that
calls a tool all the same is not kept, and the round is asked once more
with the choice named, as before this update, so a turn that used every
round still ends in an answer and only that case pays for the changed
request. A call on that second asking stops the turn, as a call on the
last round did. The second asking is not counted as one of the turn's
rounds. Not measured: how often a model calls a tool against the note.

## References

- [ADR-0264](./0264-retained-model-conversations-on-facts.md) — what the app sends and why it reads nothing back.
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) — the contract the coordinator of SD6 drives apps under.
- [ADR-0254](./0254-model-inference-as-a-keelson-capability.md) — the capability, its timeout, and `llm.cancel`.
- [ADR-0239](./0239-play-chat-panel-and-chatview-widget.md) — the transcript widget and play's pane as the reader.
- [LLM chat app requirements survey](../adr-background-work/llm-chat-app-requirements-survey.md) — the requirements, and which touch the storage model.
- [ADR-0253](./0253-introspection-table-reads-as-a-bus-capability.md) — the grant a resume would read under.
- [ADR-0282](./0282-chat-artefact-one-markdown-document-per-conversation.md) — the artefact: a markdown document per conversation, a fourth option fixed at the first send.
- [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md) — the run journal as the conversation's only input; resume, deletion; what it settles of SD5 (update of 2026-10-27).
- [ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md) — the prompt book and the tool registry; the harness profile.
- [ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md) — compaction, the context window SD5 deferred.
