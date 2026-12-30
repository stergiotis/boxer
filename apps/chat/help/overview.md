---
type: explanation
audience: end-user
status: draft
title: The chat window
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# The chat window

For someone who asks a model to work on their data and in their windows, and
stays in charge of what it may do: they come here to ask a question and read
the answer, to let the model work in a window and decide what it asks, to get
an artefact out, or to pick up an earlier conversation. They know their data.
They have not read the harness, and the window does not expect them to. This
reading of who the window is for is ADR-0404 §SD7 (proposed); the window has
not been tried with such a person.

A chat window is one conversation with the host's model (ADR-0265). The
window is the presentation and the audit key; the conversation's **run** —
its journal — is the record; a **task**, when the model works in other
windows, is the authority. Open as many windows as you like: each holds
one conversation and runs at most one turn at a time.

The chat is a regular app, not a system one. It holds the model grant
because the person registered it as a coordinator; every other app
declares operations and never calls the model itself (ADR-0318). This book
is for the person at the window and for an agent that shares it: the
[turn machine](turn.md) is what such an agent can read; the
[coordinator](coordinator.md) is how this window's model works in others;
[settings and ceilings](settings.md) say who enforces what; the
[artefact](artefact.md) is the conversation's document; [stops](stops.md)
are the conditions that hold or end a conversation; [sub-runs and lanes](subruns.md)
say how the model hands work to a fresh context and which model answers; the
[model server](model-server.md) view says whether the model's server kept
the conversation's state or read its history again.

## The bar

Above the bar is the window's menu bar, with two menus. **View** opens and
closes the views beside the transcript — Conversations, Settings, Artefact,
Analytics (Definition in a chatlet), Stops and Model server — each checked
while it is open; Artefact is greyed in a conversation started without one.
**Conversation** holds **New conversation**, **Rename**, **Watch**,
**Urgent**, **Migrate** (when two lanes are configured), and **Open in mdedit**.
Its items are the same in every state: before the first message all but New
conversation are greyed, and a line under them says so.

The bar is one row, which takes a second line where the window is narrow.
It reads from what the conversation is to what can be done about it: the
conversation's title once it has one, which a click renames; the **state
chip**, which says where the turn stands — *ready*, *thinking*, *working*,
*your turn*, *answered* and how else a turn ended; what the model may do, in
words ("Model: may edit and run in your windows"), which opens **Settings**;
the marks the conversation carries, **read untrusted content** where it did
and, when a conversation is above CLEAR or runs with two lanes, its tier
badge (**TLP:CLEAR** / **AMBER** / **RED**) and **confined** once it read
sealed data (the state chip's inspector always shows the full label);
**New conversation**; and, while the model holds a task, **Stop task**, the
row's one framed button. The marks are the conversation's: they stay when
the task ends.

The state chip opens an inspector with the conversation's facts, each with a
copy: its **id** — the key every record of this chat carries, in
`keelson('llm_calls')` and `keelson('agent_actions')` under `conversation`
and on the audit trail — with a button that opens its trail rows in play;
what its first message fixed (**Keep** and whether the host kept it,
**Apps**, **Questions**, **Artefact**, **Sub-runs**); the model and the
endpoint it is reached at, and whether that is on this machine; how much of
the model's context the last call used; the conversation's **label**; and,
while the model holds one, the **task**'s id and what it was granted. Under
the facts are the turn's states and how one leads to the next, as a table, a
graph and a history.

The label is the conversation's traffic-light tier (TLP), the highest of
what it has read; it only rises. The inspector names the tier with who it
lets read the conversation ("CLEAR: lets it be shared with anyone."), the
read that raised it, whether the conversation read untrusted content and a
read that brought some, which lane may receive the conversation next, and
the remote providers its content was sent to.
The host checks the label before a model call goes out and before an export
is written; the artefact carries it when it is exported.

Under the bar's row there is at most one notice: why the conversation's
messages are not retained on the trail, or that past conversations remain
resumable from **Conversations** even when trail body retention is off.

When a request reaches the profile's share of the room the conversation
has, which is the route's context less the system text and the tools'
declarations, the chat compacts the conversation before sending it
(ADR-0316): older tool
results become stubs the model can `recall`, and an older span may be
summarised. Your messages are never summarised; inside a long turn the cut
falls between rounds, and your message stays as you wrote it. A step of
the turn says what was done, or **refused** when no cut could bring the
request under, in which case it went out as it was.

A model that reasons before it answers needs room for that in a summary
too. If the step says that the summary failed because its answer was cut
off or held no text, set `BOXER_LLM_SUMMARY_REASONING_TOKENS`
(`BOXER_LLM_FAR_SUMMARY_REASONING_TOKENS` for the far lane), if the model
server accepts `reasoning_budget_tokens`. A model that does not reason and
is cut off each time writes summaries longer than the chat allows; start a
new conversation, or use another model, before the context is full.

## The views beside the transcript

Until something earns room, the transcript and the composer have the
window. A column opens beside them when the model first writes the artefact
or a decision waits in it, and when you open a view from **View** or from
the bar's words; a view opened while another is open joins it as a tab.
A view closes from the **×** on its tab or by unchecking it in **View**, and
the column goes when its last view does. A decision that arrives later
brings the artefact forward again. The transcript, the composer and the
views are tabs of one dock: the dividers drag, a tab can be dragged beside
another or below it, and the window keeps that layout while it is open. The
transcript and the composer have no tab of their own while each fills its
pane alone, and cannot be closed; a view dragged in beside one of them
brings the tabs back. A view you close and open again comes back in the
column, or beside the view you dragged it to.

**Conversations** lists the conversations other chat windows hold and the
runs this host kept, which a click resumes (ADR-0308); a star and a count on
the bar point at a highlight in another conversation, refreshed in the
background even while the Conversations tab is closed. **Analytics** is
toggled in **Settings** (**Show Analytics**) or seeded by
`BOXER_CHAT_ADVANCED`: it shows the conversation's flow — a row for the
conversation and one per sub-run, with a bar per model call and per round
of tools — its agent surface, its context length across the full session
with compaction thresholds and events, and its token and answer statistics
(scoped to the active conversation by default, with a toggle for all
conversations in the window), with **Open in play** on them. Analytics and **Stops** are for
whoever builds the harness; [**Model server**](model-server.md) is for
whoever runs the model's server.

## Decisions

Everything the window asks you to settle with a button is drawn the same
way (ADR-0404 §SD3): what is asked, what it is about, one sentence per answer
saying what it does, any note that the question is out of date, then the
answers, and after them what supports the answer — a diff, a preview. When
the model or the harness asks — a proposed change to the artefact, a
screenshot it wants to see, a stop that fired, a question with a form — no
answer is pre-weighted: each has equal visual weight. When you started the
act and are asked to confirm — such as an export or a lane migration — the
answer that goes ahead is filled; destructive actions such as deleting a
conversation or purging screenshot bytes require a second click to confirm.
An answer that cannot be given stays, greyed, with the reason under it.

## The composer

The composer is a text input with the hint "Message the model — Ctrl+Enter
sends" and **Send** beside it; while a turn runs **Cancel** takes Send's
place and Escape in the input does the same, telling the host to stop the
call. What you type is coloured as markdown, since the transcript draws
every message as markdown. A status line above the input shows an action's
outcome — a copy, an open — and a warning when the context is nearly full.
What went wrong with the window itself — an action that failed, a resume
that did not take, a degraded lane, a conversation that is read-only or was
ended — is a chip on that line in place of the outcome, saying the worst
first and how many more there are; a click lists them all, with the error's
own text under each. A failure stays until you dismiss it; a state of the
conversation goes when the state does. What a turn did not answer is in the
transcript, not on the chip.
While you edit a message you took back, a strip says so, with **Cancel
edit**.

Where the host registers one editor app, such as a terminal, **Edit in**
`<editor>` under Send hands the draft to it (ADR-0365). When Apps are on
and an `mdedit` window is open, an **Edit in mdedit** transformation picker
also appears above the input.

Before the first message the transcript says what the window talks to,
`Chat with <model>` and whether it runs on this machine, and offers the
choices the first message fixes: **Apps**, **Questions**, **Artefact**,
**Sub-runs** and **Keep**, the same options as in Settings. After **Edit**
takes back a conversation's only turn, it says what that conversation was
started with instead. A host without a model says "No model to talk to" and
why.

## The transcript

Your messages and the model's are bubbles; a line beginning `⚙` is what the
model did with a tool — "set sql in window 2 · done", "wrote the artefact ·
revision 1" — with **Details** listing the turn's steps as they were
recorded, tool names and token counts included; the line's hover gives it as
recorded too. A refused or failed call's line is in the error tone, since it
usually names a setting to change. Under each message: **Copy**, which
copies the message as shown, its references marked with how their checks
came out and its citations under it (a copy that cites a claim that did not
hold is held once, with the reason and **Anyway** under the message); on
your last message **Edit**, which takes the turn back and puts its text in
the composer so that sending replaces the answer; on the last reply
**Regenerate**. A message whose turn got no answer shows why, with
**Retry**, **Edit**, **Copy details** and, when the call reached the host's
record, **Open call in play**. A code block has **Copy**, and SQL has
**Open in play**. While a turn runs, a bubble reads "working… N s" with the
step it is on and what the model is doing, the reasoning as the model writes
it unless Settings hides it, and the answer as it streams. Once the turn
calls a tool, its steps are listed under it; a conversation without tools has
no steps to count.

A model call that took ten seconds or longer says what for, on its step and
under the answer: "took 41 s · mostly reading · slow for its size".

- **Mostly** names the stage that took over half of the time: *waiting for
  its turn*, while the server worked for someone else; *reading*, the
  request; or *writing*, the answer. It comes from the server's own figures,
  and is left out for a server that reports none.
- **Normal** or **slow for its size** compares the call with this
  conversation's other calls to the same server, by how much each read and
  wrote. A long request takes long and is still normal. Slow means over 1.6
  times what the others lead one to expect: something else may be using the
  machine. It needs three other calls to compare with.
- **May be going in circles** means that the model made one call three times
  in a turn and got the same answer each time, or that what it writes repeats
  one passage. **Cancel** ends the turn. It is a guess from the text: a poem
  with a refrain can look like it.

## The turn, the journal, and Keep

A **turn** is one message you send and all that answering it takes: with
Apps or Questions on, several model calls and the tool calls between them.
Every model call and tool call of a turn carries the turn's id
(ADR-0277 §SD5), and the failed turn stays in the transcript but is never
resent: the next turn continues from the last reply.

The chat keeps no message list of its own. The conversation's **journal**
(ADR-0308) holds the prompt sections, the tool set, your words, the
model's replies, every intended call and its outcome, each written before
the act leaves; each request to the model is a projection of those entries.
That is what **Conversations** resumes after a crash or a restart,
and what the trail viewer and play read back.

**Keep** governs only whether the message bodies also reach `boxer.facts`
as `llmMessage` rows, to read later in play. It is fixed at the first send,
and the host keeps them only when its `BOXER_LLM_RETAIN` is durable: the
badge reads *keep asked* until the first answer says, then *kept* or *not
kept* with the host's reason, in the state chip's inspector. The journal is
written either way.

## Chatlets and embedded chat

A **chatlet** is this window specialised for one scenario from a committed
markdown document, with its own entry in the launcher (ADR-0364). It starts
with the settings the document names, which also cap what Settings offers:
you can lower them and not raise them. Everything else about what the model
may do stays the same, so the model still asks and you still decide. Before
the first message it shows the document's greeting, starters, and a plain
summary of what the model can and cannot do; a starter or follow-up fills
the composer without sending. **Definition** (in the View menu) shows the
document and settings it runs under. A chatlet's conversations appear in its
own Conversations view, and editing its prompt leaves earlier conversations
read-only.

Another app can embed a chatlet inside its own window (ADR-0368). The pane
works like a chatlet window, names the host app in access dialogs, and keeps
its own Conversations list. A narrow embedded pane replaces the dock with a
compact view-switcher row (**Chat**, **Conversations**, **Settings**,
**Definition**, **Artefact**, plus **View** and **Conversation** menus), and
Ctrl+Enter sends only from the focused composer.

## A question another app hands over

Another app can open a chat window on a question of its own (ADR-0430). The
question waits in the composer and is not sent until you press **Send**, so
you can read it, change it or close the window. When the app hands over a
text as well, it is added to the artefact's texts, the Artefact is on, and
the question names the text as the model sees it. An app may also pin the
lane. Every conversation you start in that window is then bound to it:
**Settings** shows the lane as set by the app that started the conversation,
you cannot move it, and the conversation does not migrate. The binding stays
with the conversation when you resume it in another chat window. The pinned
window in turn resumes only conversations bound to the same lane; open
another chat window for the others. What you copy out of a conversation is
not bound.

## Seeding a window

For scenes and demos a new window takes its starting state from the
environment (ADR-0009): `BOXER_CHAT_DRAFT` puts text in the composer,
`BOXER_CHAT_APPS`, `BOXER_CHAT_QUESTIONS`, `BOXER_CHAT_ARTEFACT` and
`BOXER_CHAT_ADVANCED` turn the options on, and `BOXER_CHAT_FAR_DOWN` sets what
a conversation does when the far lane is down. A chat listed in
`BOXER_AGENT_COORDINATORS` starts with Apps on anyway. On a host a scene
launched, a scripted model answers from a file under `BOXER_LLM_SCRIPT`; the
maintained scenes are
under `apps/chat/scenes`.
