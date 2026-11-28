---
type: adr
status: proposed
date: 2026-11-28
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0411: Notifications — an app a task holds tells the harness something unasked, as labelled data under the grant

## Context

The harness hears from apps only when it asks. A call returns an outcome. An
`Async` command settles later, when the engine asks the window's handler once
per frame
([ADR-0358](./0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md)
§SD1). The task's events
([ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md)
§SD3) say that a window's resources changed, never with what content.
ADR-0358 deferred subscriptions, along with child threads and window-less
runs.

Apps have things to say that no call asked for. A sync service sees a message
arrive. A job runner finishes work someone queued an hour ago. A window's
background fetch fails. A consumer building orchestrated work wants a worker
app to tell the manager that its part is done. Several of these senders are
headless services
([ADR-0352](./0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md)),
which have no frame to be polled in.

What "an app with an existing grant" means, observed on 2026-11-28:

- A task's grant (ADR-0269 §SD6) holds entries keyed by window instance. The
  dispatcher admits an instance only if the window host lists it among its
  open windows. A headless service has an instance key from the same
  allocator (ADR-0352 §SD2), but the window host never lists it, so **no
  grant can name a service**.
- A catalog is served on the render goroutine, one frame at a time. A service
  is never asked for a frame, so it cannot serve operations at all.
- The task event subject is content-free by rule. A coordinator that misses
  an event reads the state again. The chat does not subscribe to it.

The constraints carried from earlier records: the journal is the only source
of what a model receives
([ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)).
App content reaches the model labelled and, where it is marked, delimited as
untrusted (ADR-0269 §SD7). No input from outside widens a grant. And a turn
that nobody asked for is bounded (ADR-0358 §SD5).

## Decision

We will let an app **declare notifications** in its catalog and **send** them
through a host service, `runtime.agent.notify`, from any goroutine. The host
checks the sender's bus identity against the live grants. It delivers a
notification only to tasks whose person approved hearing from that app, and it
holds the content as a labelled result reference. It announces the
notification on the task's event subject without content. The coordinator
reads the content back through `read`, journals a new `notified` entry on
arrival, and tells the model in a note at the next round boundary. A waiting
note wakes a turn by the path completions already use, within the same
limits.

### SD1 — A notification is declared

`app.Manifest` gains `Notifications`, a list of `app.NotificationSpec`. The
list sits beside the operations catalog, not in it (2026-11-28, found in
building): the host and the dispatcher read a non-nil catalog as an app that
serves operations through an engine bound after mount, which a headless app
never has. Each spec has a name, a version, a summary, a payload
type (`reflect.Type`), and three flags:

- `Untrusted`: marks the payload the way an operation's result is marked.
- `Coalesce`: a newer notification of the same name from the same instance
  replaces an older one the model has not read.
- `Wakes`: an arrival may start a turn. Without it, the notification waits for
  the next turn.

Validation follows the operations' rules:

- a name matches the operation-name pattern, is declared once, and is not
  the name of one of the app's operations;
- the payload type has a codec and a schema from the same reflection walk as
  operation arguments (`appops`, `opjson`).

A headless manifest declares notifications with no catalog at all.
`describe_app` lists an app's notifications, with each one's summary and payload schema and
the destination that admits it (SD2). The listing appears only in the answer
for an app that declares notifications.

### SD2 — What admits a notification: a destination the person approved

A grant admits notifications from an app only through a destination,
`notify:<app id>`. The model asks for it in `request_access`'s `destinations`,
as it asks for any destination, or the person adds it. The person's dialog
shows it as "may notify this conversation", with the app and its notification
names.

- **A windowed app** notifies only from instances that are entries of the
  task. Hearing from a window takes holding it.
- **A headless app** notifies from its running instance, the one
  `keelson('services')` lists. The dispatcher learns which instances the
  service host runs through a second source beside the window host's list.

The destination authorises hearing and nothing else. It allows no operation,
capture or read of the service, and it gives the service no reference into
the conversation. In unattended mode
([ADR-0298](./0298-an-unattended-mode-the-host-decides-within-preset-bounds.md)),
the destination is decided like any other.

**A chatlet asks in its first dialog through `reach`.** A `notify:`
destination needs `host` reach: the sender runs in this host's process, as a
`keelson:` table does, so `agent.ReachOf` classes the prefix with them. A
chatlet whose `reach` is `host` or wider therefore admits `notify:`
destinations under its ceiling, and no new key is needed for the ceiling. It
cannot pre-approve particular apps: a preset grants nothing (ADR-0364 §SD2),
and a list of apps in the frontmatter would be a grant the person never saw. A
chatlet that wants to hear from an app says so in its prompt, so that the
model names `notify:<app id>` in its first `request_access`, and the person
approves the destinations with the windows, in one dialog at the start. A key
that only listed the apps for the dialog to show is deferred: the reach and
the prompt cover the case without a second place that names apps.

This is the smallest general way to bring a service under a grant. It adds no
new grant shape: the dialog and `keelson('agent_grants')` already show
destinations. A mode would mean nothing for a service, since modes rank
operations and a service serves none.

### SD3 — Sending is a host service, not a frame hook

`runtime.agent.notify` is a request and reply. It carries the notification's
name, its payload as CBOR of the declared type, and the sender's declared
label, which is a tier and whether the content is confined. A sender declares
`agent.NotifyCaps(reason)`, and `agent.Notifier` is its client.

The sender names no task. It does not hold a task's handle and must not
learn one. The host identifies the sender from what the bus stamps, the app
id and the instance, and checks four things:

- the name is declared in that app's registered catalog;
- the payload decodes as the declared type;
- the instance is live;
- the receiving tasks are those that have not been revoked, are at their
  current epoch, have `notify:<app>` among their destinations and, for a
  windowed sender, hold the instance as an entry.

The reply says how many tasks received the notification, and why it went to
none if it did. It names no task.

Nothing here runs on a frame. A window's app calls it from its own goroutine,
and a service calls it from its work.

### SD4 — Bounds at the host

- **Per sender instance**, a rate: `BOXER_AGENT_NOTIFY_RATE` notifications a
  minute, a starting value of 30, to be set by measurement.
- **Per task**, the number of unread notifications held:
  `BOXER_AGENT_NOTIFY_QUEUE`, starting at 16.

When the queue is full, a `Coalesce` notification replaces the oldest unread
one of its name from its instance. Any other is refused, and the sender is told
the queue is full. Every decision is an action row (`keelson('agent_actions')`)
and a trail row, with the decision `notify` and the phase `delivered`,
`coalesced` or `refused`. An epoch bump discards what the task holds. A Stop,
the deadline and closing the coordinator all bump the epoch.

### SD5 — Labels, marks, and no widening

The host keeps the content as a result reference of the task, as it keeps a
call's result, and the label follows the rules for outcomes:

- the sender's declared label is the floor;
- a window's label, as its last snapshot reported it, raises it;
- `Untrusted` marks the content, and reading it wraps it in the delimiters of
  ADR-0269 §SD7.

A notification carries no call, no destination and no reference the
coordinator could pass on. Its content reaches the model framed as what an app
reported, under the prompt's existing rule that untrusted content is data. A
notification therefore cannot widen a grant. All it can do is put labelled
data in front of the model, as a query result does.

### SD6 — Delivery: an event without content, then a read

The task's event subject gains an event kind, `notification`. It carries the
instance, the notification's name, a sequence number and the reference, and no
content, so ADR-0269 §SD3's rule stands. `agent.Event` gains the kind, the name
and the reference. A coordinator subscribes to its task's events and reads each
notification's reference through `read`, which applies the labels, the byte
budgets and the untrusted wrapping that every read does.

### SD7 — Journal first: a `notified` entry, then a note

A new entry kind, `notified`, takes the next ordinal of the closed enum. The
kind golden pins it, and the journal views name it. The coordinator writes it
as soon as the read returns:

- the key is the reference;
- the name is `<app id>/<notification>`;
- the body is the content as read;
- the label is the content's label.

It is not a message: it does not move the projection, so it may land anywhere,
between a reply and its tool results among other places. The model reads a
`note` named `notification` with the same key and label, written at the next
round boundary. This is ADR-0358 §SD4's pair, with the reason that pair gave.
Coalescing is the host's alone (SD4): every arrival the coordinator reads is
a `notified` entry and one note. A note that told several arrivals at once
would leave the earlier ones' `notified` entries without a note, and a resume
would tell them again (SD9); the host's queue already keeps only the latest
of a coalescing name when it fills.

`completed` is not reused. A `completed` entry is the end of a call the model
made, and the fold pairs it with that call's pending outcome (ADR-0358 §SD6).
A notification has no call. Written as `completed`, it would be read by the
fold and by the laws as the settlement of a call that never existed. One law
is added: every `notification` note has an earlier `notified` entry with the
same key and label.

### SD8 — One wake path

A waiting notification note is one more item in the coordinator's inbox,
beside completions. It wakes a turn exactly when a completion would (ADR-0358
§SD5), and it is held back for the same reasons:

- the person is editing a message they took back;
- the person pressed Stop since they last spoke;
- the task has ended;
- `BOXER_CHAT_WAKES_MAX` wakes have run since the person last spoke. The count
  is shared with completions;
- a stop's action withheld wakes
  ([ADR-0370](./0370-stops-declared-conditions-that-hold-or-end-a-conversation-each-a-query-over-its-run.md)
  §SD4).

A notification declared without `Wakes` never starts a turn and is read at the
next one. The woken turn's line, which is the host's, names the notifications
it carries.

### SD9 — An ended task, a closed conversation, a restart

- **No task.** With no task listening, the host refuses the notification and
  tells the sender why. Nothing is queued for a task that does not exist.
- **A retiring conversation.** A task ends with its conversation's window, so
  arrivals after retirement reach no task. Any read still in flight is
  dropped, and the action record keeps the delivery.
- **A resume.** A `notified` entry with no note is told to the model, marked
  as having arrived before the host stopped, as a completion left untold is.
  The host's references are volatile and do not survive a restart. The
  journal's copy is the record.

### SD10 — What the moderator, the stops and the person see

- **The moderator** sees the model calls of woken turns as calls. It has no
  new signal. A flood of notifications shows up as wakes, bounded by
  `BOXER_CHAT_WAKES_MAX`, and as call rates its rules already cover.
- **Stops** are checked at their fixed points in a woken turn. Their `journal`
  relation includes `notified` entries, so a stop can match on what arrived.
- **The person** sees the `notify:` destinations in the task's row, each
  arrival as a host line in the transcript, and every decision in
  `keelson('agent_actions')`.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `app.Manifest.Notifications`, `app.NotificationSpec` | added beside the catalog | manifest validation |
| `runtime.agent.notify`, `agent.Notifier`, `agent.NotifyCaps` | added | the capability cross-check (ADR-0026 §SD10) |
| task events, `agent.Event` | the `notification` kind; kind, name, ref fields | coordinators that subscribe to events |
| `agent.Config` | a source of the service host's instances | hostboot's wiring |
| grant destinations | `notify:<app id>` | the dialog; `keelson('agent_grants')` |
| `agent.ReachOf` | `notify:` classed as host reach | a chatlet's `reach` admits it |
| `agentrun` kinds | `notified` at the next ordinal | the kind golden; journal views; the law set |
| ADR-0009 registry | `BOXER_AGENT_NOTIFY_RATE`, `BOXER_AGENT_NOTIFY_QUEUE` | `doc/env-vars.md` |
| `describe_app` result | a notifications member for apps that declare some | none for apps that declare none |

## Alternatives

- **Poll the sender each frame**, the shape of `OperationsAsyncI`. Rejected:
  a headless service has no frame, and a window that draws no frame for a
  while would hold back what it had to say.
- **Let the app publish on a subject the chat subscribes to.** Rejected. It
  bypasses the dispatcher, which is the only place that knows which task holds
  which instance under which grant, and it would leave the chat trusting a bus
  identity with no label rule. Routing a message to one task needs that task's
  handle, which no app may hold.
- **A grant entry for a service, with a mode.** Rejected: modes rank
  operations, and a service serves none. A destination says exactly what is
  granted.
- **Admit notifications from any instance the task holds**, without a
  destination. Rejected. The person would approve a window and get a channel
  to the model they were never shown. The destination makes the channel part
  of what the person approves.
- **Content in the event.** Rejected. Events are content-free so that a
  missed one costs only a reread, and the labels and budgets live in `read`.
- **Reuse `completed`.** Rejected under SD7.
- **No bounds.** Rejected. An unsolicited sender is the one input whose volume
  nobody chose.

## Consequences

### Positive

- A service or a window can tell a conversation something without being
  asked, under a grant the person saw, and the record shows every
  notification it sent.
- The wake path is shared, so ADR-0358's limits and Stop also govern
  notifications.

### Negative

- Hearing from an app takes a destination in the grant, which is one more
  thing for the person to approve.
- The chat subscribes to its task's events, and each notification costs a
  `read` round trip.
- A new entry kind, and the views and laws that come with it.

### Neutral

- The host's notification references are volatile. The journal keeps the
  content.

## Migration — Tier 1

- **Breaks.** A coordinator that subscribes to task events and treats every
  event as a resource change now receives `notification` events as well. It
  should switch on the event kind. Code that switches exhaustively over
  `agentrun.KindE` gains a case.
- **Path.** An app that wants to notify declares specs and the capability,
  and sends with `agent.Notifier`.
- **Regeneration.** The kind golden; `go generate ./public/config/env/...`.
- **Old shape.** Nothing is removed.

## Verification plan — Tier 1

- **Lane.** Default `go test`.
  - The dispatcher: an undeclared name, a payload that does not decode, a
    sender without the destination, a windowed sender that is not an entry,
    a revoked or stale-epoch task — each refused and recorded. A headless
    sender with the destination is delivered. The rate and the queue hold,
    and `Coalesce` replaces.
  - The chat: the event leads to a read, then a `notified` entry, then a note
    at the round boundary. Every condition that withholds a wake withholds
    one. A spec without `Wakes` never wakes. A resume tells an untold
    notification.
  - The kind golden gains `notified` at its ordinal. The new law holds over
    the preservation corpus.
  - The preservation golden is unchanged, since no app in its corpus declares
    a notification.
- **What would fail.** A notification reaching a task without the
  destination. A note with no `notified` entry before it. A wake beyond the
  limit.
- **Gap.** Whether a model reads unsolicited notes sensibly is for use to
  show, as ADR-0358's gap is.

## Deferred

- `keelson('app_notifications')`, the specs as an introspection table;
  `describe_app` lists them meanwhile.
- Coalescing notes in the coordinator (SD7).

- Notifications to a conversation with no window. That is ADR-0308 §SD11's
  window-less run.
- A person's control to mute one app's notifications without removing the
  destination.
- Notifications that carry a reference into the sender's data, such as a
  dataset handle, for the model to read through the app.

## Updates to accepted records

Applied on 2026-11-28 with the stage that built this record, each as a dated
entry under the record's `## Updates`.

- **ADR-0269 — §SD3 and §SD6: a host service an app calls, and a destination
  that admits it.** "`runtime.agent.notify` lets an app tell the tasks that
  hold it something unasked (ADR-0411). A grant admits it only by a
  `notify:<app>` destination. Task events gain a content-free `notification`
  kind. A headless app's running instance can be heard under that
  destination, and is never an entry."
- **ADR-0358 — Deferred: subscriptions.** "Subscriptions are taken by ADR-0411
  for apps under a live grant. A notification note joins the inbox, and §SD5's
  wake limits govern both kinds of note."
- **ADR-0308 — §SD2: a kind added.** "`notified` records an app's
  notification on arrival. It does not move the projection, and the note that
  tells the model carries its key."
- **ADR-0352 — §SD1: a service may be heard.** "A headless app may declare
  notifications on its manifest, with no operations catalog (ADR-0411), and
  a task whose grant names it hears them."

## Status

Proposed — awaiting review by the code owner. SD1–SD10 are built
(2026-11-28) as the sections above describe, against scripted models only;
no running host or window was exercised. The event that announces a
notification also names the sender's app and its declared tier, since read
returns the confined bit and not the tier. A sender calls from a goroutine of
its own: the dispatcher refuses a request from the render goroutine, as it
does every other. A notification whose announcement the dispatcher's event
queue cannot take is not a delivery: the host takes the content and its
unread slot back, records the decision as refused, and tells the sender it
could not announce it now, so the sender may send it again.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0026](./0026-app-runtime-and-capability-subjects.md) — capabilities and their cross-check.
- [ADR-0269](./0269-app-operations-a-command-query-contract-agents-drive-under-a-task-grant.md) — the grant, events, labels.
- [ADR-0298](./0298-an-unattended-mode-the-host-decides-within-preset-bounds.md) — unattended decisions.
- [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md) — the journal.
- [ADR-0352](./0352-services-headless-apps-a-service-host-runs-at-boot-under-a-predicate-composed-with-the-launch-limit.md) — services.
- [ADR-0358](./0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md) — the pending outcome, the note, the wake.
- [ADR-0370](./0370-stops-declared-conditions-that-hold-or-end-a-conversation-each-a-query-over-its-run.md) — stops.
- [ADR-0412](./0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md) (proposed) — sub-runs, whose completions share the wake path.
