---
type: adr
status: accepted
date: 2026-10-11
reviewed-by: "p@stergiotis"
reviewed-date: 2026-10-11
---

# ADR-0316: Compaction as a journal entry — a plan that is a query, an act that calls the summariser, an apply that is a pass; derive and elide before summarising; the person is never summarised

## Context

The chat has no compaction: the full history is resent each round, three
estimators disagree on how full the context is, and the response to pressure
is a warning that tells the person to start over
([agent-harness §2.9](../adr-background-work/agent-harness.md)).
[ADR-0265](./0265-chat-app-over-retained-model-calls.md) §SD5 defers "a
context window: what to drop when the conversation outgrows the model, sent
as a declared omission".

With the journal as the only input
([ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)) and the projection as SQL
([ADR-0309](./0309-context-projection-as-sql-over-the-journal-in-a-local-worker.md)), compaction splits along the factoring rule every other part
follows: deciding is a projection, calling a summariser is a producer,
applying is a pass. The harnesses read for the design converged on
compaction that appends and never deletes, in three representations; the
formal result (Context Compaction Theory) says selection is strictly weaker
than generation and gives sketch baselines a compactor must beat. A spike
replayed a synthetic 40-turn run through the real projection under four
policies with a placeholder summary: the cheapest policy cost 0.87 M uncached
tokens with the summariser on the turn's route, the most aggressive thrashed
(35 compactions, prompt plus summary plus tail above its own trigger), and a
separate summariser route cost about five times more per summary than
extending the turn's cached prefix. Figures are the spike's own, under the
conditions in that page's Appendix A; nothing has run against a model.

## Design space (QOC)

**Question.** How is a compaction represented in the journal?

**Options.**

- **O1 — Span replace from a cut**: a `compact` entry naming a cut ordinal,
  the span replaced and a summary; the projection keeps entries from the cut.
- **O2 — Tombstone set**: an entry listing forgotten ordinals and a summary;
  the projection filters.
- **O3 — Full replacement checkpoint**: an entry carrying the whole replaced
  history.
- **O4 — Sliding window**: no entry; the projection drops results older than
  K rounds per request.

**Criteria.**

- **C1 — Append stability** (law L5): a rewrite happens only at an entry.
- **C2 — Replay length** and storage.
- **C3 — The plan is a pure query** over the prefix.
- **C4 — Checkpoints the prompt** so a resumed run reads one place.

**Assessment.** `++` strong positive, `+` positive, `−` negative, `−−` strong negative.

|    | O1 | O2 | O3 | O4 |
|----|----|----|----|----|
| C1 | ++ | ++ | ++ | −− |
| C2 | +  | +  | −  | ++ |
| C3 | ++ | +  | +  | −  |
| C4 | ++ | −  | ++ | −− |

O4 breaks the cached prefix on every request and is excluded by L5. O1 is
taken; O3 is kept as a later option if replay length becomes a measured
problem.

## Decision

We will compact by appending a **`compact` entry** that names a cut, the
span it replaces and a summary. The decision to compact is a **plan view**
over the journal prefix; the summariser call is a producer with an intent and
an outcome; applying the compaction is a projection pass. Derivation and
elision run before any summary; the person's messages are never summarised;
the summary is model output and labelled as such; the constants are profile
data checked against thrash.

### SD1 — Plan, act, apply

| Part | Role | What it is |
| --- | --- | --- |
| plan | projection | `PlanCompaction(entries, order, constants, reported, at)` in the projection package returning a verdict (`none`, `elide`, `summarise`, `refuse`), the cut ordinal, the span replaced, the least label the compaction may carry, the person's messages inside the span and the elision's text; it sizes the request by running the projection itself, anchored to the provider's reported prompt tokens for the last request plus the one meter's estimate for what came after, and never emits a plan that removes nothing |
| act | producer | the driver writes an intent, calls the summariser, appends `compact{target = cut, from = previous cut, body, key, form, label}` with the form `elide` or `summary`; the act changes nothing outside the journal, so resume may run it again |
| apply | projection pass | the latest cut wins; the compaction follows the system prompt in the recalled band of ADR-0311 §SD4; a declared `Rewrites` pass |

### SD2 — A ladder, cheapest first

| Stage | What | Model |
| --- | --- | --- |
| derive | a state digest folded from the journal and the stateful-tool contract ([ADR-0315](./0315-coordinator-tools-as-operation-specs-and-a-contract-for-stateful-tools.md)): open instances, current resource revisions, grants, withheld markers, open questions — exact and labelled, recomputed rather than remembered; deferred (SD6), the chat re-tells its ceiling and artefact snapshots after a cut instead | no |
| elide | a tool result before the cut at or over the elision size becomes a stub naming its call key, ordinal, size and digest; the person's and the model's words stay verbatim; a read-only `recall` tool, offered once a run has compacted, brings a stub's result back from the journal under its own label (tool results were about two thirds of the spike journal's tokens) | no |
| summarise | a rolling summary: the previous summary plus the entries in `[from, cut)`, the person's words after it verbatim up to the pin budget | yes |
| overflow | the provider refuses the request as too long; the plan is to run again with a tighter budget under the one recovery owner of [ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md) §SD2; not built, the compile-date recovery stands (SD6) | as above |

The plan takes the cheapest stage that fits with one round's margin, the
earliest cut first, keeping the latest turns whole; when none fits it says
`refuse`, and the chat records that once per turn as an `ignorable` entry
(name `compaction`, form `refused`) and sends the request as it is, for
the recovery owner. A summariser that fails leaves no elision in its place
— the plan had judged the elision too small — but an intent, its failed
outcome and a `summariser-failed` record, and is not asked again that
turn.

### SD3 — Rules that follow from earlier decisions

- **Rewrites happen only at an entry** (L5): elision and summary both happen
  at a `compact`; no sliding window.
- **A cut sits on a boundary**, never strictly inside a call–result span
  (L2); a turn start is preferred to a round boundary.
- **The person is not summarised.** Their messages stay verbatim up to a pin
  budget; summarising them would move integrity from level 0 to the model's
  own ([ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md)).
- **A summary is model output re-entering.** Its confidentiality is at least
  the join of what it replaces (L3), its integrity at least the model's
  own, level 3, and it is rendered as model-written in the recalled band
  (ADR-0311 §SD4), never in the person's voice; an elision re-enters the
  same way, since it is derived from entries the model may have written. A
  consequential act whose only justification is a summary needs an
  endorsement.
- **The summariser call is a sink** ([ADR-0312](./0312-exits-sinks-from-the-cell-boundary-approval-tiers-and-exit-budgets.md));
  it goes through the route's wall like any other call, under the purpose
  `chat/summariser`, and a run above the route's clearance summarises on a
  route inside the cell. The chat does not loop the summariser's own
  refusal through the person's approval path.
- **The summariser request extends the turn request** on the turn's route,
  so it reads the cached prefix; a separate route is for when a label or a
  cheaper model requires it.
- **A profile is checked for thrash**: system prompt plus summary plus the
  pinned person text plus kept tail plus one round's margin stays below the
  trigger, or every request compacts; the check runs at profile validation
  (ADR-0310 §SD7) against the smallest context the profile is meant for,
  and again against the route's real trigger when a route's context is
  smaller, compaction switching off for the conversation when it fails.

### SD4 — Laws

- **L22 coverage** — each `compact` entry's `from` equals the previous cut,
  so no span is skipped;
- **L23 progress** — cuts strictly increase;
- **L24 bound** — the request after a compaction fits under the trigger by
  the same anchored meter the plan used, and the profile's thrash check
  holds;
- **L25 the person verbatim** — every user message is in the request
  verbatim or marked as summarised;
- with L2, L3 and L5 as above. L22, L23 and L25 are one Go check over a
  journal and L24 another, run in the default lane over the preservation
  harness's journals.

### SD5 — Judging a compactor

Cost is exact offline: a stored run replays under another profile through
the real projection with no model
([ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md)
§SD9). Quality has three handles and no exact answer: one step at each
compaction point (the first request after a cut is the first that differs;
compare the next action compacted and uncompacted, or let a verifier judge;
later steps diverge and need a trial in the
[doc/trials](../trials/README.md) sense); the recall rate after elision, a
journal query and a direct sign of over-eager elision; and a sketch baseline
of the same size for declared query classes, as Context Compaction Theory
does. Compaction is the first target for profile tuning because its
constants are numeric, its cost is exact offline and its quality has this
bounded check.

### SD6 — Deferred, recorded

- A full replacement checkpoint (O3), if replay length becomes a measured
  problem.
- Provider-native compaction and context-editing endpoints.
- Compaction of a branch, pending `parent` ordinals.
- The derive stage and the overflow claimant (SD2); the plan as a SQL view
  beside the Go plan; the judging of SD5.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `compact` entry (ADR-0308 §SD2) | written by the act | the kind enum's golden |
| the projection (ADR-0309) | the apply pass, declared `Rewrites`; the plan; the recall act's projection | the pass-property tests; the golden |
| the profile (ADR-0310 §SD7) | the trigger as a share of the route's context and the floor the thrash check runs at; kept turns, pin budget, elision size, summary and tail allowances, round margin; the thrash check | profile validation |
| ADR-0265 §SD5 "a context window" | settled here, not as a declared omission; a dated Update on acceptance | the chat's context bar reads the one meter |
| the coordinator's tools (ADR-0315) | a `recall` read-only operation | the tool registry |

## Alternatives

O2, O3 and O4 are weighed in the QOC. Two narrower choices:

- **Summarise the person's messages too** when the pin budget is exceeded.
  Rejected: it moves what the person said to the model's integrity level;
  over the pin budget the plan elides tool results further or refuses.
- **A separate summariser route by default.** Rejected: about five times the
  cost per summary in the spike, and no label reason in the common case.

## Consequences

### Positive

- A conversation outgrows a window without starting over; the cached prefix
  breaks exactly once per compaction, which the plan can price in advance.
- What a summary might misremember about tool state is recomputed instead.
- A profile that would thrash is refused at validation.

### Negative

- A summary is a place to launder an injection; the label and endorsement
  rules are what stand against it, and they add gestures.
- Quality is not exact offline; only trials answer whether a summary kept
  what a later step needed.

### Neutral

- Nothing here has run against a model; the spike priced policies with a
  placeholder summary.

## Migration — Tier 1

- **Breaks.** The default profile compacts, at seven tenths of the route's
  context, keeping the latest two turns whole; a conversation that would
  have hit the warning to start over now sees a compaction instead, and a
  `recall` tool once it has.
- **Path.** Tune the constants on the profile; run the counterfactual
  replay over stored journals before changing them.
- **Old shape.** No compaction, with the warning to start over; the
  recovery owner still handles a provider's overflow.

## Verification plan — Tier 1

- **Lane.** Default: the plan's boundary and sizing tests, the elision and
  the recalled band in the projection package; the thrash check in profile
  validation; L22–L25 with L2 and L3 over the preservation harness's
  journals, including a scenario that elides and recalls; the chat's
  summarise, failed-summariser, refuse and small-context tests. The
  counterfactual replay of the spike as a lane fixture is not written.
- **What would fail.** A cut inside a call–result span; a summary labelled
  below what it replaced; a user message neither verbatim nor marked; a
  profile whose first request after compaction does not fit.
- **Gap.** Whether a summary preserves what a later step needs.

## Status

Accepted 2026-10-11.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## Updates

### 2026-10-12 — §SD3: the thrash check fits the constants to a small context, and compaction going off is told

The re-check against a route's real trigger, for a context below the
profile's floor, ran with the profile's declared allowances, which under
an 8k context fail for any head over about 600 tokens, and under 12k once
the head grows past about 3.4k as windows open. Compaction then went off
for the conversation with only a log line, the meter's trigger read as
zero, and the warning the person had seen at the trigger vanished while
the bar stayed. The check now first fits the allowances to the trigger
(`projection.Constants.Fit`: the summary, the pin and the round's margin a
tenth of it each, the kept tail a sixth, each with a floor), so a small
context compacts with a small summary rather than not at all; the trigger
stays what the meter turns at while compaction is off; and the line above
the composer and the meter's tip say that it is off and why.

### 2026-10-25 — §SD4: L22 and L23 as queries

The journal laws package carries L22 and L23 as window queries over the
entries view, with L3 beside them, and the integration lane asserts each
over planted breaches
([ADR-0309](./0309-context-projection-as-sql-over-the-journal-in-a-local-worker.md)
Update of this date). L25 and L2's boundary rule stay Go checks in
`projection.CheckCompaction`: both read bodies.

### 2026-10-25 — §SD3: a compaction's outcome is a step of the turn, and the meter reads the cut at once

A compaction made, refused or failed, and compaction going off for the
conversation, is a step in the turn's trail beside the model and tool
calls: the waiting bubble shows it as it happens, and the round's first
tool entry keeps it with its model call. A made one names where it cut
and what it brought the request from and to; a refused or failed one
carries why, and classifies as a note (ADR-0323), since the request went
out over the trigger. The context meter, which read the last answer's
reported size one answer too long, reads the request as re-projected
after a cut until the next answer reports its own.

### 2026-11-16 — §SD2, §SD3, §SD4: elision may cut at a round inside the kept turns

The plan's candidate cuts were turn starts outside the kept turns, so a
request whose kept turns alone pass the trigger was refused, every turn
it stayed there. In a coordinator's work that is the common case, not
the edge: one message from the person starts many tool rounds, and their
results grow the turn the plan may not touch. A conversation's first
`KeepTurns` turns can never be compacted at all. The refusal sends the
request as it is, and the overflow claimant it relies on is not built
(SD6). Two other harnesses read on this date compact inside the running
turn rather than refuse: opencode keeps a recent tail sized in tokens
rather than turns, and crush summarises the whole session between steps
and re-queues the request.

The plan gains one rung, between eliding at a turn start and
summarising:

- **elide at a round** — when no turn-start cut fits by elision, the
  candidates are the rounds inside the kept turns, earliest first, each
  cut on the reply entry that opens a round, with every call before it
  answered (L2's span rule, unchanged), and the latest `KeepRounds`
  rounds kept whole. Only elision is planned at a round: the turn's tool
  results become stubs that `recall` brings back, and the model's words
  and call names stay. A summary still cuts only at a turn start, and
  is tried after this rung, so a conversation that elision at a round
  cannot bring under the trigger is summarised as before.

**The person's message stays in the body.** A round cut places the
opening message of its turn before the cut. In the elision it would
re-enter in the recalled band, at the model's level, and the request the
turn is working on must not be demoted (SD3, "the person is not
summarised"). The apply pass therefore keeps the first user entry of the
cut reply's turn, with its latest edit, as a body message at its own
level, after the recalled band and before the entries from the cut on,
and the elision leaves it out rather than carry it twice. The rule
follows from the target's kind, so the `compact` entry gains no field;
the SQL projection reads the journal's `turn` column for it. When a later
cut leaves that turn, its message goes into the elision like any other.

**Laws.** L2: a cut sits on a user entry or on a reply, never inside a
call–result span. L25: the message a round cut keeps in the body is not
asked of the elision; the others before the cut are verbatim in it or
marked, as before. L3 reads `[From, Cut)`, the kept message included, so
the compaction's label covers it. L22, L23 and L24 are unchanged.

**What still refuses.** A request over the trigger when the latest
`KeepRounds` rounds, the head and the person's message alone pass it,
which a single large result can do; and one where the rolling elision
has itself grown past what the trigger leaves, a stub a result, with no
turn start a summary fits at. The first is the overflow claimant's to
handle, which stays deferred; the second needs the combined entry below.

**Migration.** `KeepRounds` is a profile constant (default 2), checked
for thrash with the others, so a profile's fingerprint changes and a
resumed run compares against the new one. A summary combined with an
elision at a round in one entry is deferred: when a turn-start summary
does not fit on its own, the plan refuses.

### 2026-12-13 — §SD2, §SD3: the plan cuts down to a target, `recall` is in the tool list from the first request, and the summariser keeps the turn's tools

Both changes follow from what a compaction costs on the provider's side,
which the decision did not weigh. The compaction follows the system
prompt (the apply pass), so every message kept after it sits behind
changed text: a provider's prefix cache, or a local server that keeps a
conversation's state, reads all of it again.

**The target.** The plan took the earliest cut that fits under the
trigger with one round's margin, which keeps the most and frees the
least. In a turn of many tool rounds that is one or two rounds of room,
so the next compaction follows within a round or two and the kept
history is read again each time. One recorded chat session of
2026-12-13 against a local inference server with a 65,536-token context showed three
compactions within five requests of one turn, each followed by a full
read of what was kept; it is a single run, not a trial. The plan now
aims at a target below the trigger (`projection.Constants.TargetTokens`,
the profile's `CompactTargetPercent` of the route's context, 50 in the
built-in profile against a trigger of 70; both are picks). Each rung of
the ladder asks for the target instead of the trigger: the earliest turn
start whose elision reaches it, then the earliest round whose elision
does, then the earliest turn start whose summary does. Where no cut
reaches the target, the plan takes the cut that leaves the least among
those that fit under the trigger, an elision before a summary, so the
conversations the 2026-11-16 update describes (kept rounds that are
large by themselves) still compact, as deeply as they can. A target of
zero, or one at the trigger, is the previous plan. L24 is unchanged: the
bound a compaction must meet is still the trigger.

A summary is therefore asked for somewhat earlier than before: where an
elision fits under the trigger without reaching the target and a summary
reaches it. Not measured: how often that happens, and what the deeper
cut costs in `recall` calls.

**`recall` from the first request.** The tool joined the list at the
first compaction (Migration: "once it has"). The tool list is rendered
ahead of the conversation by most chat templates, and before the system
text by some, so that one addition changed the head of every later
request. `recall` is now offered from the first request of a
conversation that offers any other tool; a conversation without tools
still gets it only once it was compacted. A call before any compaction
is taken as before and finds no stub to name.

**Migration.** The built-in target is not written into the profile's
fingerprint, so runs started before this update resume under the default
profile; their compact entries stand, and cuts made from here on follow
the target. A profile with another target fingerprints it.

**Two other harnesses, read on this date** (crush at its v1.0.0 tag,
opencode at its main branch). Both now keep a recent tail verbatim and
replace the rest with a summary placed first in the conversation, so,
like the recalled band, every compaction changes the request directly
after the system prompt and the tool list. Since the 2026-11-16 update
crush no longer summarises the whole session: it keeps a tail sized as a
share of the context left after the system prompt and tools, and cuts
inside a long turn at a point where every call has its result. Three
points bear on this update:

- *How far a cut goes.* Both size what is kept, not what is freed: crush
  a tail of about 15% of the usable context under a trigger at 80%,
  opencode 15,000 tokens of recent text under a trigger that leaves 15%
  or 16,000 tokens free. On a context of 65,536 tokens that leaves a
  request at roughly a third to a half of the context, where the target
  above also lands. On a larger context their kept part stays small and
  a target that is a share of the context does not; the built-in 50% is
  the less deep cut there.
- *What a rewrite must free.* crush replaces stale tool output with
  one-line stubs in the request only, and only once the context is 60%
  full, in batches of a minimum size, naming the lost cached prefix as
  the reason. The chat's superseded reads follow the same batch rule
  (`SupersedeBatchBytes`). opencode removed its tool-output pruning and
  only summarises.
- *The summariser's request.* opencode sends the turn's request
  unchanged, tools included, with the instruction appended as one more
  message that also says not to call tools, so the request reads its
  prefix from the cache; it writes that summary in the background ahead
  of the trigger and holds it, because applying it early would change
  the prefix. crush sends the span under a prompt of its own without
  tools, as the chat does.

Neither elides before it summarises: the first rung here costs no model
call, and on a server that decodes far slower than it reads that is the
larger part of a compaction's time.

**The summariser's request keeps the turn's tools.** §SD3 has the
summariser request extend the turn request so that it reads the cached
prefix, and the request did share the turn's messages, but it went out
without the turn's tools. A chat template that renders the tools ahead
of the messages then differs from the turn's request from its start. The
request now carries the tools as the turn sends them and leaves the tool
choice to the model; the instruction, still the last message, says that
no tool is run for it. That sentence is added by the chat beside the
line naming the cut and only for a request with tools, so the prompt
book and the profile's fingerprint are unchanged. A call the answer asks
for is not made; an answer without text is a failed summary, recorded as
one, and the request goes out over the trigger as after any failed
summary. It is not asked a second time: untested is how often a model
calls a tool there.

**The compaction's band opens the same at every cut.** The band's
opening tag carried the compact entry's ordinal (ADR-0311 §SD4), a new
one at each cut, ahead of a rolling elision that in the recorded session
above only grew at its end between cuts. The compaction's band now
carries the source and the run and no ordinal, in both texts of the
projection; the message carries the ordinal beside the text as before.
A band around a re-entering body other than a compaction keeps its
ordinal, which does not change once written.

**Left open.** Whether the target should be a kept size instead of a
share of the context is not decided; it needs a measurement of how far
elision alone reaches. None of this update is measured against a model
server yet.

### 2026-12-14 — §SD2, §SD3: an elision carries no snapshot note, the plan counts what came after a report on top of it, and the trigger is a share of what the fixed part leaves

One driven conversation on 2026-12-14 against a local inference server,
with the chat's context set to 32,768 tokens and the apps' tools on,
compacted four times in seven turns that each read one help page: three
elisions and a summary. It is a single run, not a trial. The request's
fixed part, the system text and forty tool declarations, was about
13,000 tokens as the server counted it, and the four snapshot notes
about 1,800 more, so about 8,000 tokens lay between them and the
trigger; a turn of that conversation took about 2,900.

Two defects made it worse than the room alone does, and the room was
less than the trigger's share meant it to be. The effect of the three
changes is stated from a model of that conversation over twenty turns,
not from a second run: the journal's shape, with the server's count modelled as 225
tokens a declared tool and 3.8 bytes a token, the figures the run's
requests gave.

**An elision carried the snapshot notes.** The three elisions were
8,451, 16,646 and 24,691 bytes. Each carried every snapshot note before
its cut verbatim, about 7,000 bytes, as "A note from the host", and the
act then told the same notes again after the cut, as §SD2's derive row
has it. A rolling elision therefore grew by one older copy of the notes
at every cut, and the plan counted the notes as freed although they came
back. The plan now leaves a snapshot note (`agentrun.FormSnapshot`) out
of the span: it is not carried in an elision, not counted as freed, and
a cut that would take nothing else is no compaction. A notice is carried
as before, since nothing tells it again. The preserved recording
`compaction-recall` changed by this alone: its elision no longer opens
with the apps note.

**The size the plan works from.** `Tokens` allows 64 tokens a declared
tool, the journal holding tools by name; the server counted about 225.
`Anchored` read the whole difference as a denser tokenizer and scaled
the request by the report's ratio to the estimate, 1.4 to 1.9 in that
conversation, so text added since the report counted that many times
over, and the plan took what a cut frees unscaled from the scaled size.
With the notes left out, what it expected a cut to leave was over the
model's count by more than a round's margin at the first cuts, and it
refused, or summarised, where an elision fitted. `Anchored` now adds: the report, plus the estimate of
what the request holds beyond the reported one, less the estimate of
what it no longer holds. What the provider counted over the estimate
stays on as it is. This gives up following a denser tokenizer for text
added since the last report, which is one round's text, and keeps it for
everything reported; the size is still never under the request's own
estimate. The context meter, which showed the bare estimate between a
cut and the next answer and so fell short by the same undercount, reads
the same size (`projection.Size`). L24's wording stands: the bound is
checked by the meter the plan used.

**The trigger.** The trigger was the profile's share, 70%, of the whole
context. The fixed part of a request, the system text and the tool
declarations, is under it whatever the conversation does, so the room a
conversation worked in was the share less the fixed part: about 9,900
tokens of that context, where the same profile on 65,536 tokens leaves
about 32,900. The share is now counted over what the fixed part leaves:
the trigger is the fixed part plus the share of the rest
(`projection.Trigger`), 26,600 tokens in the model where it was 22,900.
The fixed part is sized as the plan sizes a request (`projection.Fixed`):
the estimate until a provider reports, then the report less the estimate
of the messages it counted, so the declarations are in it as counted.
Three bounds hold. The trigger is never under the share of the whole
context, so no conversation compacts earlier than before. The raise
stops a reserve short of the context's end, 4,096 tokens in the built-in
profile (`CompactReserveTokens`, a pick), since what the trigger leaves
is the answer's and a share of a small rest would leave it too little.
And the target stays a share of the whole context, so a cut goes as
deep as before. On a large context the change is small: a fixed part of
13,000 tokens moves the trigger of a 200,000-token context by 3,900.

| In the model, twenty turns | Compactions | Refused | Read again after a cut |
| --- | --- | --- | --- |
| before this update | 12 | 2 | 8% of prompt tokens |
| snapshot notes left out | 11 | 1 | 7% |
| and the size counted on top of the report | 9 | 0 | 5% |
| and the trigger over what the fixed part leaves | 5 | 0 | 3% |

With the first two, what the plan expected a cut to leave was within 300
tokens of the model's count at every cut. With all three the largest
request in the model was 26,600 tokens, 6,200 short of the context; on
65,536 tokens the model compacts once in twenty turns where it compacted
twice.

**Migration.** The built-in reserve is not written into the profile's
fingerprint, as the target was not, so runs started before this update
resume under the default profile and compact later from here on; a
profile with another reserve fingerprints it. The share in the
fingerprint is the same number and now a share of less.

**Not changed.** The thrash check, which allows the kept tail 2,048
tokens where two kept turns of that conversation were nearly three times
that, and which is run against the system text alone and not the tool
declarations. In the model the conversation compacts five times with
twenty tools declared instead of forty under the earlier trigger; the
number of tools declared is not this record's.

**Not verified.** None of the three was driven against a model server
after it was made, no tokenizer far from four bytes a token was
modelled, and how long an answer the reserve must hold was not
measured.

### 2026-12-28 — §SD2: a summary's ceiling leaves room for the model's reasoning, and a summary cut off is not kept

A provider counts a model's reasoning into a call's output ceiling. The
summariser's call had the profile's `SummaryTokens`, 1,024, as its whole
ceiling, so a model that reasons before it answers, and cannot be told
not to, could reach it before the summary began. Where it was reached
inside the summary, the cut text was kept as the whole summary.

- **A lane states a reasoning allowance for a summary**:
  `BOXER_LLM_SUMMARY_REASONING_TOKENS` and its far twin, default 0. The
  chat reads it from the lane's description, bounds it to an eighth of the
  lane's context, adds it to the call's ceiling, and sends it as the
  request member `reasoning_budget_tokens`, at which a server that knows
  the member ends the reasoning and has the model answer. It counts where
  the summariser's request is sized. Where the whole request leaves less
  room than the allowance, the reasoning is shortened, to no less than 512
  tokens, before the summary is read in parts, which would leave the
  server's cached prefix. A lane with no
  allowance is sent no such member, since a server may reject one it does
  not know. Turns are sent none either way.
- **A summary the provider cut off is a failed summary.** It is recorded
  as one, no compact entry is written, and the request goes out over the
  trigger, as for the summariser's other failures.

The reasoning effort is not lowered for the summary: a chat template may
write it near the start of the prompt, and then a server would read the
whole conversation again.

**What this costs.**

- The summariser is told no length. A model whose summaries run past
  `SummaryTokens` had them kept without their ends; now they fail, on every
  lane and with or without an allowance. If it happens each time, the
  conversation is never summarised: each turn past the trigger makes one
  more failing call, until the server refuses the request, and a migration
  that needs a summary does not take place. Telling the summariser its
  length is open.
- The allowance bounds the reasoning, not the text. A model that reasons
  less than it may can write a summary longer than the plan counts, and the
  next compaction then comes sooner. Parts leave room for such a summary.
- A metering rule that lowers the call's ceiling leaves the reasoning budget
  as it was, so a call near its limit can end before the summary is written.

**Migration.** `SummaryTokens` and the prompt book are unchanged, so the
profile's fingerprint is too, and existing runs resume.

**Not verified.** Tested against scripted models. Not driven against a
model server, so how many tokens a model reasons over a summary is not
measured.

### 2026-12-29 — §SD2: the summariser is told how long its summary may be

The update of 2026-12-28 left this open. The summariser, whole or in parts,
is now told a number of words, half of `SummaryTokens` rounded down to
fifty, and that a longer summary is cut off and not kept. It is told on
every lane, with or without a reasoning allowance.

The sentence is composed per call, beside the span's end, and is not in the
prompt book, so the profile's fingerprint stays and existing runs resume.
A model that does not keep to the length still has its summary fail, as
that update describes. How well models keep to it is not measured.

## References

- [ADR-0265](./0265-chat-app-over-retained-model-calls.md) §SD5 — the deferred context window.
- [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md), [ADR-0309](./0309-context-projection-as-sql-over-the-journal-in-a-local-worker.md), [ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md), [ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md), [ADR-0312](./0312-exits-sinks-from-the-cell-boundary-approval-tiers-and-exit-budgets.md), [ADR-0315](./0315-coordinator-tools-as-operation-specs-and-a-contract-for-stateful-tools.md) — the journal, the projection, the profile, labels, sinks, the stateful-tool contract.
- [doc/trials](../trials/README.md) — the trial discipline for quality claims.
- [agent-harness](../adr-background-work/agent-harness.md) §5.5 and Appendix A — the spike, its conditions and the papers (Tirmazi, Bishop, Markelon, Mitzenmacher, "Context Compaction Theory").
