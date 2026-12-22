---
type: adr
status: accepted
date: 2026-12-21
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-21
---

# ADR-0431: The queue holds every question, the host decides what opens by presence, and one card is shown at a time

## Context

A review of the attention surfaces on 2026-12-21 drove the queue
([ADR-0324](./0324-the-persons-decisions-wait-in-a-host-queue-not-in-modals.md)),
the status
([ADR-0328](./0328-the-persons-status-here-busy-away-changes-what-opens-never-what-is-decided.md))
and the chat's questions
([ADR-0379](./0379-the-chat-window-one-place-for-a-decision-ids-unique-per-conversation-and-what-the-person-reads.md)
§SD1) on the headless host. The defects that needed no decision were fixed
under those ADRs. Two groups remain, each following from a decision.

**Focus stands in for presence.** ADR-0379 §SD1 keeps a question in the chat
window while that window has focus and posts it once focus moves. A person who
leaves the desk does not move focus. Observed:

- The chat asks, the person walks away, and the control reads "Away · Nothing
  waits on you" for as long as the form waits. The away log is empty too.
- A watched conversation's turn that ends in the same situation is reported
  nowhere, because the window counts a turn as seen while it has focus.

The queue knows only what a window tells it, and the window does not know
whether the person is there. The host does: it holds the status and the
active window.

**Cards pile up.** Every item has a card of its own, and cards open at the
same place:

- Three items that opened together lay exactly on top of each other, the
  newest above, although the queue's order is the oldest first. Two presses
  0.6 s apart on one spot decided two different items, the second unread.
- A proposal is offered three times: in its card, in the window's Window menu
  and in the asking app's own list.
- A card has *Acknowledge*, *Shelve*, *Close* and a cross in its title bar.
  *Close* does not stop the escalation, so a card the person closed opens
  again after `BOXER_ATTENTION_ESCALATE`.
- *Open* raises the asking window and leaves the card over it, so one
  question shows two forms.

## Decision

We will post every question to the queue when it is asked, let the host
decide from the person's status and active window whether a card opens, and
show the queue through one card.

### SD1 — A question is posted when it is asked

The chat posts its questions, and its notices for decisions that only the
window can take, at once. It no longer watches its own focus. The window's
form stays, and the first answer settles both, as ADR-0324 §SD5 has it. This
replaces the posting rule of ADR-0379 §SD1; its aim, one place for a decision,
is kept by SD2.

### SD2 — The host opens no card for a form in front of the person

A question whose asking window shows its form opens no card while that window is
the active one, whatever the person's status. The control counts it and says
where it is: "Your turn · 1, in this window". In every other case the rules of
ADR-0324 §SD3 and ADR-0328 §SD2 apply.

- **When the person goes to another window**, the item is already in the queue,
  and a *critical* one opens its card then. *Away* does not use that opening up:
  the person comes back to the form, and its card can still open later.
- **Grant requests, widenings, confirmations and suggestions** have no form in
  a window, so SD2 does not hold their cards back.

The host reads both facts in process, so the wire format does not change.

### SD3 — A watched turn is always reported, and the host clears it

The chat reports a watched turn's end whether or not it has focus, and the host
keeps the highlight. An active window does not say that the person saw it: they
may have left just after they asked, well before idle time ends in *Away*. The
highlight goes once an input follows it while that window is in front. Until
then the control does not point at a window that is in front already. When idle
time ends in *Away*, the away log starts at the last input, not at the moment
the host noticed.

### SD4 — A question in front of the person does not count as a flood

ADR-0324 §SD6 bounds how often the person is interrupted. Posting at once
would make every question of an attended conversation count. An item that SD2
holds back when it arrives is not counted.

### SD5 — One card, in the queue's order

The host shows one card: "1 of 3", with the highest level first and then the
oldest. F8 and *Next* move through it. An arrival changes the count and never
the item on the card. After the person decides, the next item is shown only if
it would have opened by itself. A card whose item ended gives its place to one
that opens by itself after five seconds; an expiry's highlight then stays
(SD11).

### SD6 — A changed card does not take the press meant for the last one

The decision buttons are disabled for about half a second after the card's
item changes. The interval is a starting value; nobody has measured it with
people.

### SD7 — Suggestions of one task in one window are one item

Most suggestions change something inside an app and can be undone there. One
that writes outside it is a suggestion only when the person's grant covers it
already, and its card says that it writes outside the app. The queue
holds one item per task and window, and its card lists the changes, each with
*Accept* and *Reject*. The flood limit counts the item once in its ten-minute
window: counting each change, or each time the item comes back after the person
settled it, would refuse a task they are working with. The Window menu
says how many wait and opens the card; it has no *Accept* of its own.

An answered change keeps its place in the card and says how it turned out, so
nothing moves under the pointer. One runs at a time. Two changes of one resource
expect the same revision, and accepting the first moves it. The dispatcher
carries the later one over that move alone: the first was checked against the
revision the later expects, and reports the one it left. A change by anybody
else makes the later one stale, and an earlier one accepted after a later is
stale too. The card stays when an accepted change was not applied, and says why.
When the task suggests again, that row stays above the new ones.

### SD8 — Two ways to defer

- **The card's cross** means *seen*. The card closes, does not open again by
  itself, and the escalation stops. The control keeps counting the item and
  marks it when its expiry is near. An item that grows afterwards, such as a task that suggests more, waits again
  from then: the person saw only what there was.
- ***Later*** shelves it for 15 minutes, less if it expires sooner.

*Acknowledge* and *Close* go away. *Open window* raises the asking window and
closes the card when that window holds the form. Other cards then do not open by
themselves for up to a minute, while the person is at that form.

### SD9 — What Busy lets through

*Busy* opens a card for a confirmation of a consequential command, for a
moderator's question, and for a conversation the person marked urgent. This is
what ADR-0328 §SD2 has with the defaults of
[ADR-0323](./0323-attention-levels-one-table-two-scales-configurable-within-a-floor.md)
§SD6. It is restated because suggestions broke through for a while.

### SD10 — The card says who asks for what once, in the person's words

The body of the card says it, and the chrome repeats none of it. A window is
named by its title, with its number only where open windows would share a name,
since a window does not show its number. The conversation is named beside its
colour, in quotation marks, since its title is the app's text and may be a
model's; an app tells the host its conversations' titles, once per change. An expiry is always shown, not only
when it is near. The list starts with what waits; the status, *Levels* and
*Help*, which opens a page on the queue, come under it.

### SD11 — An item that expires leaves a highlight

An item that expires undecided is kept as a highlight, the host's kind
`item.expired`, until the person opens the window that asked or dismisses it. A
card open on the item says it instead, and closing that card drops the
highlight.

## Alternatives

- **The window asks the host for the status and posts when the person is
  away.** Keeps the posting rule in the chat, but every asking app has to
  repeat it, and ADR-0328 §SD4 keeps the status from apps.
- **Post after a delay in which the form is unanswered.** Needs no notion of
  presence, but the delay is either too long to help or short enough to nag a
  person who is reading.
- **Cards that cascade or tile.** Each stays visible, but several open
  questions compete, and the order the queue computed is lost again.
- **A side panel listing the queue.** Nothing overlaps, but it takes width
  from every window for something that is empty most of the time.
- **A cross that only closes, as *Close* does.** The person is asked again
  about something they put away.
- **Suggestions kept out of the queue, in the Window menu alone.** Quieter,
  but a suggestion in a window behind others then waits unseen, which the
  Update of 2026-12-17 in ADR-0324 set out to end.

## Consequences

- A card that says its item no longer waits is still a card the person may be
  reading, so what opens by itself waits behind it until they close it or press
  *Next*.
- The control and the away log are true without the asking app's help.
- An attended conversation's questions now pass through the bus and the
  queue, and are in the queue's relation.
- With the cross meaning *seen*, a person who closes a card absent-mindedly is
  reminded only by the control and near expiry.
- One card hides how different the waiting items are; the list still shows
  them all.
- "In front of the person" is read from the active window and the status. A
  person who reads without touching anything becomes *Away* after
  `BOXER_ATTENTION_AWAY_IDLE`, as before.
- Dated Updates of 2026-12-21 say what this changes in ADR-0324 (§SD2 to §SD4, §SD6), ADR-0328
  (§SD2, §SD3) and ADR-0379 (§SD1).

## Verification plan

Scenes on the headless host: a question
asked and a watched turn ended while the person is away; two presses on one
spot with two items waiting; a task's three suggestions as one item; a card
closed by its cross that stays closed past the escalation interval; *Open*
leaving one form. SD4 and the order of SD5 are held by Go tests of the
attention package.

## Status

Accepted 2026-12-21 and built the same day. It was driven on the headless host
only, and no person has used it yet. A review the same day found five defects in
it. SD2, SD3, SD7 and SD8 were corrected for them, and SD11 was added.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers.

## Updates

### 2026-12-22 — A window may show the form of a suggestion

§SD2 said that suggestions have no form in a window. A window can now draw the
suggestions made to it and pass on the person's answer
([ADR-0433](./0433-one-notebook-window.md) §SD7), and one that does counts as a
window that shows the question's form: while it is the active one, no card opens
and the control says "in this window".

- The rule holds for the item as a whole. One change the window does not draw
  keeps the card.
- It holds only while the window draws. A paused or stalled window loses it.
- Grant requests, widenings and confirmations still have no form in a window,
  nor does a suggestion that writes outside the app.
- §SD6's half second and §SD7's one-at-a-time hold for an answer given in the
  window; the dispatcher checks both.
- §SD7's staleness no longer covers a command declared to take any revision:
  the app holds such a write to what it names, and refuses it there.

## References

- [ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md)
  — the decision widget the cards draw with.
- [ADR-0355](./0355-what-a-long-agentic-task-costs-the-person-and-the-model.md)
  §SD6 — requests that open where the person is working.
