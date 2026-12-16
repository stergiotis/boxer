---
type: adr
status: proposed
date: 2026-12-16
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to accepted
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to accepted
---

> **Status: proposed — pre-human-review.** Decision under consideration; do not implement as if accepted.

# ADR-0428: Migrating a conversation between lanes is an act the person sees

## Context

A host can offer two models, called lanes
([ADR-0410](./0410-two-model-lanes-near-and-far-each-a-whole-route-chosen-per-call-by-a-pin-or-a-registered-rule.md),
proposed). **Near** is usually a small model on the person's own machine.
**Far** is usually a large one at a provider. A person could already take a
running conversation from one to the other by changing a setting between two
messages. Three things were missing around that change (read from the code on
2026-12-16):

- **Nobody said when to change.** Each failed call was reported by itself, and
  nothing added the failures up. With far down, every message failed on its
  own, after the full timeout if the provider hung.
- **It was hard to see where the content may go.** The journal labels content
  with a sensitivity tier, but the window showed a badge only once the content
  was confined. Nothing said which lane could receive the conversation.
- **A long conversation could get stuck on the smaller model.** The first
  request after the change asks the new model to summarise the history, and
  that request carried the whole history. In a probe with a scripted near model
  of 16,384 tokens, ten turns made on far became a summary request of about
  40,170 tokens.

ADR-0410 §SD6 says the harness does not try another lane when the chosen one
fails. The rule keeps content where the person put it. This record offers a
way out of an outage without giving that up.

## Decision

Changing the lane of a running conversation is a named act: **Migrate to
near**, or **Migrate to far**. The window offers it when it is needed, says
first what it involves, and records it.

| Who | far to near | near to far |
| --- | --- | --- |
| The person | at any time, if near can take it | at any time, if far can take it |
| The harness, unasked | only when far is down and the person has switched this on | never |

A host may also have a lane rule (ADR-0410 §SD7), which picks a lane for each
turn where nothing is pinned. A rule can send a turn to either lane. This
record does not change that; it only makes such a change visible (SD7).

The words used below:

- **Harness**: the part of the chat that runs a conversation's turns and tools.
- **Turn**: everything that happens from one message to its answer.
- **Pin**: a fixed choice of lane, made by the person or by the author of a
  chatlet (a chat window prepared for one task).
- **Tier**: how sensitive the content is, from TLP:CLEAR to TLP:RED
  ([ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md)).
- **Confined**: derived from sealed data. Confined content goes only to a lane
  on this machine or on a host the deployment trusts.

### SD1 — The service measures each lane's health ✓

The model service remembers how each lane's recent calls ended, whichever app
made them, and derives one state. It looks at the last 20 counted calls of the
last 10 minutes, and the first row that applies decides:

| State | When |
| --- | --- |
| `down` | the latest calls are 3 failures in a row, or 2 timeouts in a row, or include a failure that a retry cannot fix; or half or more of at least 6 calls failed |
| `degraded` | a fifth or more of at least 5 calls failed, or the provider limited the rate in one of the latest 5 |
| `ok` | a call was answered |
| `unknown` | none of these |

The numbers were chosen by reasoning, not measured. They are constants in
[health.go](../../public/keelson/runtime/llm/health.go) until use shows they are
wrong.

How a call ended decides how it counts:

| The call ended with | Counts as |
| --- | --- |
| an answer, also one the provider ended early | answered |
| a server error, a refused or broken connection, an unreadable answer | a failure |
| the lane's timeout | a failure, and a timeout |
| a wrong key, no credit, an unknown model | a failure that a retry cannot fix |
| a rate limit | neither; it makes a lane `degraded`, never `down` |
| a refusal by the host, a cancel, a request the provider rejects, an answer over the size limit | not counted |
| a time limit that left the provider less than nine tenths of the lane's timeout | not counted |

The last row covers a caller in a hurry, and a call that spent its time waiting
for a free stream (ADR-0410 §SD12). Neither is the provider's fault.

**Recovery.** A lane that is down gets few calls, so it has little chance to
show that it works again. The service therefore asks it for its list of
models, a request that carries no content. It asks after 30 seconds, then at
doubling intervals of up to 5 minutes.

- If the list arrives, the lane becomes `degraded`. Only an answered call makes
  it `ok`.
- An answered call after a run of failures that made the lane `down` also clears
  the calls before it, so an outage that is over stops counting. A lane that
  fails every other call has no such run, and is still judged by its share of
  failures.
- After a wrong key, missing credit or unknown model the service does not ask,
  since some providers give the list to anyone. Such a lane stays `down` until
  a later call shows otherwise. So does a lane whose provider has no model
  list.
- Silence is not recovery: while a lane is down, or has only its model list to
  show, its calls do not expire.

### SD2 — Health is reported, and stops nothing in the service ✓

The service reports the state, the reason, since when, and the counts behind
it, in three places:

- `describe`, its answer to an app that asks about the lanes;
- an event, when a call or a model list changed the state;
- the table `keelson('llm_lanes')`, which people and agents can query.

A reason names kinds of failure and counts them. It never quotes the provider,
whose words may repeat part of the request.

The service refuses no call because of health. A person may try a lane that is
marked down.

### SD3 — The bar shows the sensitivity, always ✓

From the first message on, the bar has a badge with the conversation's tier.
It also says when the content is confined. The badge's tooltip and the
inspector say what raised the tier, and what each lane may receive:

- *near — may receive this conversation (on this machine)*
- *far — asks you first: the content is TLP:AMBER*
- *far — may not receive this conversation: it is confined*

These lines come from `describe`, which reports for every tier whether a lane
lets the content through, asks the person, or refuses. They are a forecast. The
service still decides each call (ADR-0410 §SD4).

A tier only rises. Migrating to near does not lower it, and does not take back
what far has received. The inspector goes on naming every provider the content
was sent to.

### SD4 — The migration is a decision with its consequences stated ✓

The act is in the Conversation menu and beside the lane in the inspector, once
the conversation has had a turn. It opens a panel under the bar that states:

- **From and to:** the two models, their hosts, and whether each is on this
  machine.
- **Sensitivity:** whether the new lane may receive the conversation, and that
  a remote lane is sent all of it.
- **History:** its size against what the new model holds, and what follows. It
  fits, or long results in it are shortened, or it is summarised, in parts if
  need be, or it does not fit at all.
- **Cost:** the first answer takes longer, since the new model reads the
  conversation from the start.
- **What stays:** running sub-runs finish on the lane they started on.
- **Health:** a warning if the new lane is down itself.

If the new lane may not receive the content, or cannot hold it, the choice is
disabled and the panel says why.

What the person can choose depends on the last turn:

| The last turn | Choices besides Cancel |
| --- | --- |
| was answered | *Migrate* |
| is running | *Migrate after this turn*, *Stop this turn and migrate* |
| failed | *Migrate and send again*, *Migrate only* |

A failed turn may already have used tools. The new model is not shown those
calls ([ADR-0265](./0265-chat-app-over-retained-model-calls.md) §SD3) and may
make them again, so the panel says how many there were.

Choosing sets the person's pin, as the control in Settings does. The migration
itself happens when the next turn starts: at once with *Migrate and send
again*, otherwise with the next message. Until then a line under the bar says
*Your next message migrates this conversation to near*, with a button to stay.

In a chatlet whose author pinned the lane, the act is disabled and says so
(ADR-0410 §SD8).

### SD5 — A history too large for the target is summarised in parts, on the target ✓

The first turn on the new lane prepares the history before it calls the model.
This is the compaction the chat does anyway when a conversation grows too long
([ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md)), now
measured against the new lane.

If the request for a summary would not fit, the new model reads the history in
parts. With each part it gets the summary so far, and it writes a new one. The
last summary is the result. Compaction without a migration works the same way
when its request does not fit.

How the parts are made:

- **Each part is a request of its own,** without the conversation's
  instructions and tools, so that the room goes to the history. Each is
  recorded in the journal with its answer.
- **A part fills three quarters of its room,** because the size is an estimate
  of four bytes to a token. If the provider rejects a part as a bad request, it
  is sent again at half the length, down to a fixed minimum.
- **A tool result too long for a part is cut,** with a mark saying how to
  recall it. The person's and the model's own text is never cut. It goes on in
  the next part.
- **If there would be more than 8 parts,** long tool results are
  replaced by short stubs.
- **The instruction for a part is in the code, not in the prompt book.** The
  book is part of what identifies a run. A new section in it would have made
  every open conversation read-only.

If a part fails, there is no summary, and the next attempt starts at the first
part again.

**When the migration counts.** It stands once the request fits the new lane. If
the request does not fit even after preparation:

- the turn ends before the model is called;
- the conversation stays on its old lane, under its old pin;
- the failed message says why.

A summary that was written but did not help enough stays in the journal and is
used on the old lane. If the new lane's size is unknown, the request is sent
and the provider decides.

The old lane is never asked for the summary. It may be down, and a person who
migrates for privacy has not agreed to one more call there.

### SD6 — When far is down, the window offers the migration; migrating unasked is opt-in ✓

**The notice.** When the conversation's lane goes down, a notice under the bar
says so: *Far is not answering since 14:02: the last 2 calls failed: 2
timeouts.* Its button *Migrate to near…* opens the panel of SD4, and the
message that failed has the same button. *Not now* hides the notice until the
next outage. If near goes down, the window offers far in the same way. There is
no notice where the person has no choice: on a host with one lane, in a chatlet
that pins its lane, or before the conversation's first turn.

Settings and the inspector also mark a lane that is `down` or `degraded`.

**The setting.** *When far is down* has three values. New windows start with
the one in `BOXER_CHAT_FAR_DOWN`.

| Value | What happens |
| --- | --- |
| **Ask me** (default) | the notice, or a question in the queue if the person is away |
| **Migrate to near** | the harness migrates the conversation and sends the unanswered message again |
| **Stay** | no notice about far; messages fail as they would without this record |

**Migrating unasked.** Under *Migrate to near* the harness acts only if all of
these hold, and otherwise does as under *Ask me*:

- far is `down`, and the conversation is on it;
- the lane is not pinned by a chatlet;
- near is not `down`;
- near may receive the content without asking;
- near can hold the history, summarised if need be;
- the person has not chosen *Stay on far* for this outage.

If far is already down when the person is about to write, the notice says
beforehand that the next message migrates the conversation.

A failed turn that had used tools is not sent again by itself, because near
could repeat what the tools did. The conversation then migrates with the next
message.

The pin the harness sets holds for this conversation. The next one starts with
the pin the person had.

**The way back.** When far recovers after a migration made during the outage, a
notice says *Far answers again*, with *Migrate back to far…*. While only far's
model list answers, it says *Far may be answering again*. The harness never goes back by
itself, since that would send content to a provider without anyone choosing it.

**When nobody is there.** A conversation can work while the person is away:
finished work can start a turn, or the host can run a task unattended. If such
a turn fails because far is down and the harness does not migrate, the offer
goes to the host's queue, where questions to the person wait, once the person
is not in the chat window. It is withdrawn if far recovers or another turn
starts. It is not made where near could not take the conversation, or
under *Stay*.

**Limits.** All of this starts only when SD1 calls the lane down. One failure
below the thresholds fails the turn as before, and nobody is asked, even if the
person is away.

### SD7 — The migration is in the journal and in the transcript ✓

Each migration writes one entry to the journal: the two lanes and models, who
chose it and why, the tier, the old lane's health at that moment, and what was
done to the history. A turn that a lane rule sent to another lane is recorded
the same way, naming the rule. A migration that failed is recorded too, with
the reason.

The transcript shows a line above the message that migrated: *Migrated to near
(model) — you chose it while far was not answering*. A failed migration has no
line of its own, since the failed message says what happened. The model is not
told of either (ADR-0410 §SD9).

The Flow picture in Analytics
([ADR-0412](./0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md)
§SD11) marks each migration with a numbered flag, in another colour if it
failed. A numbered line below the picture says what the entry records. The
dataset behind *Open in play* has a row for each mark.

### Stages

- **M1 — Lane health** ✓ SD1 and SD2, without a window.
- **M2 — Summaries in parts** ✓ the summariser of SD5.
- **M3 — The badge and the migration** ✓ SD3, SD4, SD7, and the rest of SD5.
- **M4 — The notice and the setting** ✓ SD6, and the marks in Flow.

## Surfaces — Tier 1

- **`describe`:** each lane gains its health and what it may receive. Fields
  are only added, and an older reader ignores them.
- **The bus:** one event, `runtime.llm.event.lane`. An app declares
  `llm.LaneEventCaps` to hear it.
- **Introspection:** one table, `llm_lanes`.
- **The journal:** one new kind of entry, which is not sent to the model. The
  recorded reason for a lane (`RouteBy`) gains the value `setting:far-down`.
  Existing entries do not change, so their chains still verify.
- **A run's settings:** the value of *When far is down*. Like the pin, it is not
  part of what identifies the run.
- **Environment:** `BOXER_CHAT_FAR_DOWN`.
- **ADR-0410 §SD6:** the rule that no other lane is tried gains the exception
  of SD6.

## Alternatives

- **Let the service switch lanes when one fails.** Every app would gain it at
  once. But content would go to a model nobody chose, under a journal entry
  that names the other lane, which the journal check refuses.
- **Migrate automatically by default.** Less waiting in an outage. But a smaller
  model would take over a hard task unnoticed, and the history would be
  summarised for it, which migrating back does not undo.
- **Let far write one last summary.** Far can hold the whole history. But this
  fails in the main case, when far is down, so summaries in parts are needed
  anyway.
- **Test a lane with small completions.** A better sign of health than a model
  list, but it costs money on every idle host.
- **Judge health in each window.** The service would not change. But each window
  would learn of an outage only by failing its own turns.
- **Show the tier only when it blocks something.** A quieter bar. But the person
  would learn of the limit at the moment they need to migrate.

## Consequences

### Positive

- An outage that one window meets is known to all of them.
- The person can see which lane may take the conversation before they need it.
- A long history no longer prevents a migration to a smaller model.

### Negative

- The bar has one more permanent badge, in a row that is short of space.
- Summaries in parts lose more than a single summary does, and take one call
  for each part.
- A host with little traffic notices an outage late, because health needs calls.
- The thresholds may be wrong for some providers, and then a person is offered
  a migration they do not need.

### Neutral

- A host with one lane gains the badge and the health state, but no migration.

## Migration — Tier 1

No data changes. With the default, *Ask me*, nothing is sent anywhere it would
not have gone before. Conversations from before this record have no migration
entries and show no line.

## Verification plan — Tier 1

These tests run with the ordinary Go tests:

| What must hold | Tests |
| --- | --- |
| Outcomes give the states of SD1, and recovery works as described | [health_test.go](../../public/keelson/runtime/llm/health_test.go) |
| The forecast of SD3 is what the service then does, for every tier on both lanes | `TestTheForecastOfALaneIsWhatItsWallsDo` |
| A history larger than the new lane is summarised in parts, and a lane that refuses requests over its size refuses none | `TestAHistoryLargerThanNearsContextIsSummarisedInParts` |
| A failed preparation leaves the lane and the pin as they were | `TestAFailedPreparationLeavesTheConversationWhereItWas` |
| The model is not told | `TestTheModelIsNotToldOfAMigration` |
| The harness never migrates to far, under any value of the setting | `TestTheHarnessMigratesOnlyToNearAndOnlyWhatNearMayReceive` |
| After far recovers, the way back is offered and not taken | `TestFarDownIsSaidAndOffered` |
| An absent person is asked in the queue | `TestAnAbsentPersonIsAskedInTheQueue` |
| Flow marks migrations, failed ones too | `TestTheFlowMarksMigrations` |

Three scenes draw the windows: `chat-migrate`, `chat-far-down` and
`chat-far-down-migrate`. They are run by hand. No scene shows a tier above
TLP:CLEAR, the question in the queue, the notice that far answers again, or a
failed migration.

Nothing here tests a real provider's outage.

## Deferred

- Letting the new model go on from the tool calls of a failed turn.
- Continuing a summary from the parts already read after one failed.
- Showing images in a history read in parts. They are only named.
- Migrating all open conversations at once.
- Judging health by how slow the answers are. Only timeouts count.
- Noticing bad output, such as an answer that repeats itself.
- Migrating a running sub-run.

## Status

Proposed — awaiting review by the code owner.

All four stages are built (2026-12-16) and tested against scripted models and a
host name that does not resolve. On the same day the owner agreed to the two
defaults of SD6, asking first and never migrating to far unasked, and chose the
word *migrate*.

## References

- [ADR-0254](./0254-model-inference-as-a-keelson-capability.md) — the model service.
- [ADR-0312](./0312-exits-sinks-from-the-cell-boundary-approval-tiers-and-exit-budgets.md) — what may leave the host, and approvals.
- [ADR-0404](./0404-what-a-person-reads-in-a-window-a-stated-reader-one-way-to-draw-a-decision-and-the-chat-window-as-the-first-case.md) (proposed) — how the chat window states a decision.
