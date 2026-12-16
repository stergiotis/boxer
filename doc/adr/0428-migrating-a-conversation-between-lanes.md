---
type: adr
status: proposed
date: 2026-12-16
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0428: Migrating a conversation between lanes is an act the person sees — with the content's sensitivity, the lane's health and what the migration costs

## Context

[ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md)
(proposed) gave the host two model lanes and let a person's pin, moved
between turns, take a running conversation from one to the other. The change
works as a side effect of a setting. Three things are missing around it, read
from the code on 2026-12-16:

- **Nobody is told when to migrate.** Every failed call carries a kind (server,
  timeout, rate limit, authentication), and nothing adds the kinds up. With
  far down, each turn fails by itself, after the lane's whole timeout when the
  provider hangs.
- **The sensitivity that decides where content may go is mostly hidden.** The
  journal labels every entry with a TLP tier
  ([ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md))
  and the run carries their join. The window shows a badge once the content is
  confined; the tier below that, what raised it and which providers have
  received the content are in the state chip's inspector. Nothing says which
  lane may receive the conversation next.
- **A long history may not fit the smaller lane.** The first request after a
  change is the summariser's, and it carries the whole history. In a probe with
  a scripted near of 16,384 tokens, a history of ten turns made on far was
  sent to near as a summary request of 40,170 tokens (estimated). A provider
  that refuses it leaves the turn to go out uncompacted, which is larger than
  the context too, so the conversation is likely stuck on near.

ADR-0410 §SD6 forbids the harness to try another lane when the chosen one
fails. That rule keeps content where the person put it, and this record has to
keep that property while offering a way out.

## Decision

Migrating a conversation is a named act, **Migrate to near** or **Migrate to
far**. The window offers it where the person needs it, says beforehand what it
involves, and records it in the journal. The model service measures each
lane's health. The bar always shows the conversation's sensitivity. The harness migrates
a conversation unasked only from far to near, and only where the person has
switched that on.

### SD1 — The service measures each lane's health ✓

Each lane keeps the outcomes of its recent calls, all callers together, and
derives one state with a line of reason:

| State | When |
| --- | --- |
| `unknown` | no answered call in the window, and neither of the two below |
| `ok` | an answered call in the window, and neither of the two below |
| `degraded` | at least 5 counted calls with a fifth or more failed, or a rate limit among the latest 5 |
| `down` | 3 failures in a row, or 2 timeouts in a row, or at least 6 counted calls with half or more failed, or one failure that repeats by nature |

The window is the last 20 counted calls of the last 10 minutes. These numbers
are starting values chosen by reasoning, not measured; they are constants
until a deployment shows they are wrong.

What counts follows the failure's kind:

- **Failures:** `server`, `timeout`, and `other`: a refused connection, a name
  that does not resolve, a stream that breaks, an answer that does not decode.
- **Failures that repeat by nature:** `auth`, `payment_required` and
  `model_not_found`. One is enough for `down`, since a retry cannot help.
- **Rate limits** make a lane `degraded`, never `down`.
- **Not counted:** refusals by a wall or a rule, the person's cancel,
  `bad_request` (the request's fault, such as a prompt too large), an answer
  over the byte limit, and a call whose time ran out before the provider had
  nine tenths of the lane's timeout.
- An answer ended early counts as answered.

The last of these covers a caller that allows less than the lane does, and a
call that waited for a stream (ADR-0410 §SD12): that wait counts against the
call's timeout and is not the provider's.

A completion answered after a run of failures that alone made the lane `down`
starts the window afresh, so an outage that is over does not keep the lane
down by its share. A lane that fails every other call has no such run and
stays judged by its share.

A lane that is down gets few calls, so it cannot show that it recovered. While
a lane is down the service asks its model list, which carries no content,
after 30 seconds and then at doubling intervals up to 5 minutes. An answer
moves the lane to `degraded`; only an answered completion makes it `ok`. A
provider without a model list stays `down` until a person tries it. So does a
lane that is down by a failure that repeats: some providers serve the model
list without a key, so it says nothing about a key or a credit. While a lane
is down, or is degraded by its model list alone, its calls do not age out of
the window, since silence is no sign of recovery.

### SD2 — Health is reported, and stops nothing in the service ✓

`describe` gains each lane's state, its reason, since when, and the counts
behind it. A reason names kinds of failure and counts; the provider's own
words, which may quote the request, stay on the failed call. A change of state that a call or a probe made is published as an event beside
the call events, and an introspection table, `keelson('llm_lanes')`, lists the lanes with the same columns, so an agent
and a person read the same numbers. The service refuses no call because of
health: a person may try a lane that is marked down.

### SD3 — The bar shows the sensitivity, always ✓

The conversation's tier is a badge in the bar from the first message on, in
place of the badge that appears only when content is confined. Its tooltip and
the inspector say what raised it, as they do already, and gain one line per
lane for what that lane may receive:

- *near — may receive this conversation (on this machine)*
- *far — asks you first: the content is TLP:AMBER*
- *far — may not receive this conversation: it is confined*

`describe` reports per lane what its walls do with content of each tier,
confined or not: let it through, ask the person, or refuse. The lines read
that. They are a forecast; the walls still
decide (ADR-0410 §SD4). The tier only rises. Migrating to near does not lower it
and does not take back what far has received, and the inspector keeps naming
far among the providers the content was sent to.

### SD4 — The migration is a decision with its consequences stated ✓

The act is in the Conversation menu and at the lane's name in the inspector,
and a notice offers it (SD6). It opens one `decision.Render` panel:

- **from and to**, each with model, host, and whether it is on this machine;
- **sensitivity**: the tier, and whether the target may receive it. A target
  that may not is shown disabled with the reason;
- **history**: its size against the target's context, as one of *fits*, *will
  be summarised first*, or *will be summarised in N parts first*;
- **what stays**: running sub-runs finish on the lane they started on;
- **what it costs**: the target reads the history from the start.

While a turn runs the choices are *Migrate after this turn* and *Stop this
turn and migrate*. After a turn that failed, the choice is *Migrate and send
again*, which sends the message again on the target, as Retry does, or
*Migrate only*. A turn that got no answer is not in what the model is sent
([ADR-0265](./0265-chat-app-over-retained-model-calls.md) §SD3), so the target
does not see the failed turn's tool calls and may make them again. The panel
says how many there were.

A migration chosen and not made yet is a line under the bar, *Your next message
migrates this conversation to near*, with a way back. It appears for a pin set
in Settings too.

Choosing sets the person's pin, so the Settings control and the act are one
handler with one effect. A chatlet that pins its lane offers no migration and says
so; its author decided (ADR-0410 §SD8).

### SD5 — A history too large for the target is summarised in parts, on the target

Preparation runs at the start of the first turn on the new lane, before its
model call. Where the summary
request would not fit the target's context with its answer, the summariser
reads the history in parts that do, each part together with the summary so
far. The result is one compact entry, as
[ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md) has it;
every part's call has its own intent, request and outcome, and the outcome
keeps the summary so far. The same applies to any compaction whose request
does not fit, with or without a migration.

Four choices, taken in building it (2026-12-16):

- **A part is a request of its own.** It carries neither the conversation's
  head nor its tools: there is no prefix a server could have kept, and the
  room goes to the history. It goes out under a name used once, so a server
  that keeps states by name does not give the conversation's to it.
- **What is too long for a part.** A tool result is cut, with a mark that
  `recall` brings it back. The person's and the model's own text goes on in
  the next part, since no recall reaches it. A history of more than 8 parts is
  read with its long tool results as stubs, as an elision has them.
- **A part fills three quarters of its room**, counted at four bytes a token.
  A part the provider rejects as a bad request is read again at half the
  length, down to a least size, since text can be denser than the estimate and
  a context smaller than the host was told.
- **The instruction for a part is in the code, not in the prompt book.** The
  book is part of the fingerprint a run is pinned to; a new section would make
  every open conversation read-only for a case most never meet.

A part that fails leaves no compaction, as a failed summary does, and the next
turn starts over from the first part.

The migration takes effect when preparation succeeds, which is when the request
fits the target's context; a summary that failed while the history fits
anyway does not stop it. If preparation fails, the turn ends without a model
call, the lane and the person's pin go back to what they were, and the failed
message says why. A request over the estimate but within the context, and one
to a lane whose context is unknown, are the provider's to judge. A summary that
was written and still left the request too large stays in the journal, so the
conversation goes on from it on its old lane.

The lane being left is never asked to write the summary. It may be down, and a
person who migrates for privacy has not agreed to one more call there.

### SD6 — When far is down, the window offers the migration; migrating unasked is opt-in ✓

The window subscribes to the lane events of SD2. With the conversation on a
lane that is `down`, the bar carries a notice such as *Far is not answering
since 14:02: the last 2 calls failed: 2 timeouts*, with *Migrate to near…*,
which opens the panel of SD4. The message that was not answered carries the
same offer. *Not now* puts the notice away for that outage. A lane that is
`down` or `degraded` has a badge at its name, in Settings and in the state
chip's inspector; a lane that is well has none.

A setting, *When far is down*, has three values, seeded by
`BOXER_CHAT_FAR_DOWN`:

- **Ask me** (default): the notice above.
- **Migrate to near**: the harness migrates the conversation itself, prepares
  it as in SD5 and starts the unanswered turn again. It does so when near
  answers, may receive the content without a question and holds the history,
  for a lane that a rule chose or the person pinned, never for a chatlet's
  pin. With far already down, the next message migrates, and the notice says so
  beforehand, with *Stay on far*. Where a condition does not hold, it is *Ask me*.
- **Stay**: failures show as they do without this record, and no notice for far.

A turn that had called tools is not started again unasked: near is not shown
those calls and may repeat them. The conversation migrates with the next message.

The harness never migrates a conversation from near to far, and never back to far
when far recovers. Either would send content to another party without anyone
choosing it. On recovery the notice becomes *Far answers again*, with *Migrate
back to far…*; while only far's model list answers, it says *may be*.

A conversation running unattended, or a turn that finished work started,
follows the same setting; under *Ask me* it stops and puts the offer in the
host's queue, as a question does, once the person is not in its window.

All of this waits for SD1 to call the lane down. A single failure below its
thresholds fails the turn as before, unattended ones included: nothing is
offered, and nobody is asked. Sub-runs keep the lane they were started on.

### SD7 — The migration is in the journal and in the transcript ✓

A migration writes one entry outside the projection: from, to, who chose it (the
person, or the setting), why, the tier, the health state at that moment, and
the preparation's result. The transcript draws it as a line of the host's:
*Migrated to near (model) — far was not answering*, above the message whose turn
made it. A failed preparation writes the entry in its other form, and no
line. A turn that a lane rule sent to another lane is recorded the same way,
naming the rule. This is the line ADR-0410
§SD9 deferred. The model is not told, as §SD9 decided.

The Flow picture in Analytics (ADR-0412 §SD11) marks each migration with a
numbered flag, the failed ones in another colour, and says under the picture
what the entry records. A failed migration has no line in the transcript, so this
is where a person finds it. The dataset *Open in play* publishes has a row per
mark.

### Stages

- **M1 — Lane health.** ✓ SD1 and SD2, with no window.
- **M2 — Summaries in parts.** ✓ SD5's summariser, which also mends the pin that
  exists.
- **M3 — The sensitivity badge and the migration.** ✓ SD3, SD4 and SD7.
- **M4 — The notice and the setting.** ✓ SD6, and SD7's marks in the Flow picture.

## Surfaces — Tier 1

- `llm.Description` and its wire form: per lane, health and clearance fields.
  Added fields only; an older reader ignores them.
- The bus: one event subject under the model service's events.
- Introspection: one table for the lanes.
- The journal: one new entry form outside the projection. No existing entry
  changes, so existing chains verify and no model input changes.
- The run's settings: the value of SD6, outside the fingerprint as the pin is.
- ADR-0410 §SD6: *the harness does not try another lane* gains the opt-in
  exception of SD6.

## Alternatives

- **Fail over in the service.** One place, and every app would gain it. It
  would send content to a model nobody chose, under a request entry that names
  the other lane, which the journal check refuses.
- **Migrate automatically by default.** Less waiting when far is down. A smaller
  model would take over a hard task unnoticed, and the history would be
  compacted for it, which migrating back does not undo.
- **Let far write one last summary.** Far holds the history cached and fits
  it. It fails in the case this record is most about, far being down, so
  summaries in parts are needed either way; having both is a second path to
  test and a question of consent.
- **Probe lanes with small completions.** A better sign of health than a model
  list, at a cost on every idle host.
- **Judge health in each window.** No service change. Each window would learn
  of an outage by failing its own turns.
- **Show the tier only when it blocks something.** A quieter bar. The person
  would learn of the limit at the moment they need to migrate.

## Consequences

### Positive

- An outage seen by one window is known to all of them.
- A person sees which lane may take the conversation before they need it.
- A migration to a smaller model no longer depends on the history's length.

### Negative

- The bar gains a permanent badge, in a row that is short on space.
- Summaries in parts lose more than one summary does, and take one call per
  part on the slower model.
- A host with little traffic learns of an outage late: health needs calls.
- The health thresholds can be wrong for a provider, and a person can be
  offered a migration they did not need.

### Neutral

- A host with one lane gains the tier badge and the health state, and no migration.

## Migration — Tier 1

None for data. The default, *Ask me*, sends nothing anywhere it would not have
gone. Conversations resumed from before have no migration entries and show no line.

## Verification plan — Tier 1

- Health: a table test from outcome sequences to states, one case per kind in
  SD1, with a clock the test sets.
- Summaries in parts: a scripted lane that **refuses** a request over its
  context, with a history several times its size; no request exceeds it and
  the turn is answered.
- The migration: far then near with the history intact, the entry and the line;
  preparation that fails leaves the lane unchanged.
- Never unasked: near down, and far recovered, migrate nothing under any value of
  the setting.
- The forecast of SD3 agrees with the service's walls for every tier and lane.
- Scenes: the notice with the panel open, and the badge per tier, read cold.
- No lane covers a real provider's outage.

## Deferred

- Letting the target go on from a failed turn's tool calls.
- Going on from the parts already read after one failed.
- Images in a history read in parts: they are named and not shown.
- Migrating all open conversations at once. Each window decides for itself; the
  setting covers an outage.
- Health by response time. Only timeouts count.
- Detecting degenerate output, such as an answer that repeats itself.
- Migrating a running sub-run.

## Status

Proposed — awaiting review by the code owner. M1 to M4 are built (2026-12-16),
tested against scripted providers only; the scene `chat-migrate` draws the panel
over a far lane whose host name does not resolve, and `chat-far-down` and
`chat-far-down-migrate` draw the notice and the setting at work. The question
to an absent person (SD6) has a test for when it is asked and no scene. The owner agreed on 2026-12-16 to the two
defaults of SD6, asking first and never migrating to far unasked, and chose the
word *migrate*.

## References

- [ADR-0254](./0254-model-inference-as-a-keelson-capability.md) — the model service and its wall.
- [ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md), [ADR-0312](./0312-exits-sinks-from-the-cell-boundary-approval-tiers-and-exit-budgets.md) — labels, clearances and approvals.
- [ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md) — compaction.
- [ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md) (proposed) — what the chat window shows.
- [ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md) (proposed) — the lanes.
