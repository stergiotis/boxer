---
type: adr
status: accepted
date: 2026-11-28
reviewed-by: "p@stergiotis"
reviewed-date: 2026-12-17
---

# ADR-0410: Two model lanes, near and far — each a whole route, chosen per call by a pin or a registered rule, never past a wall

## Context

The host has one model provider
([ADR-0254](./0254-model-inference-as-a-keelson-capability.md) §SD2): one
endpoint, one model, one client, built from the `BOXER_LLM_*` variables.
[ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md)
§SD4 planned for more: routes, each declaring its capabilities, and the
profile naming a route per purpose — turn, title, summariser, moderator,
verifier. It recorded that this waits for a second route (§SD10). Observed on
2026-11-28: `llm.Request.Route` is copied onto the call row and acted on
nowhere; `llm.Config.Route` is a Go-only field that every deployment leaves at
its zero value; `chat.ProfileT.Route` is empty and fingerprinted; of the
purposes §SD4 lists, only the turn, the title and the summariser make model
calls.

Deployments ask for two models at once: a local one, for content that must not
leave the box and for cheap side calls, and a remote one, for the hard turns.
A consumer building orchestrated work on the chat (a manager model and workers,
[ADR-0412](./0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md))
wants the two roles on different models. The forces:

- What a model receives is the journal's projection
  ([ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md)),
  and the preservation harness's golden (ADR-0310 §SD11) pins it. A host that
  configures one lane must send the same bytes as before.
- The sensitivity wall and the route clearance
  ([ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md),
  [ADR-0312](./0312-exits-sinks-from-the-cell-boundary-approval-tiers-and-exit-budgets.md))
  are evaluated in the model service against one endpoint. With two, each must
  pass its own wall, and no choice of lane may move content past one.
- A choice made silently is a choice nobody can audit. ADR-0254 §SD2 already
  holds that a wrong default model is worse than a refusal.
- The choice of lane is policy, and a consumer repository needs to supply its
  own without editing `apps/chat`.

## Decision

We will configure **two lanes**, `near` and `far`. A lane is a model route
with the whole configuration surface a route needs: one endpoint and one
model. Near and far are roles a deployment assigns, not sizes; a lane is not
a pool of models, and a pattern that wants a second model (a check by a
model other than the one that did the work, a question put to a larger
model) uses the other lane. The unprefixed
`BOXER_LLM_*` variables are the near lane, and a `BOXER_LLM_FAR_*` copy is
the far lane. `llm.Request.Route` names the lane a call goes to, and the
service enforces the walls per lane. The harness chooses a lane for every call.
A pin decides, first a chatlet's and then the person's. Without a pin, a rule
decides: one rule is registered by id and selected for the plain chat, and one
for chatlets. A pin to a lane that is missing, or that would cross a wall, is
refused by name. A rule may answer only a lane that is configured and clears
the call's label. The lane and what chose it are journaled before the call and
shown to the person.

### SD1 — A lane is a whole route; host-wide settings ✓

Per lane: endpoint, model, API key, max tokens, reasoning effort, timeout,
context tokens, streams (SD12), the route's declared capabilities
(`openaichat.Route`, whose `Id` is the lane's id) and, for tests, the client
that replaces the endpoint — plus later per-lane extensions (`States` and
`SessionHeader` in [ADR-0420](./0420-lane-states-and-session-names.md),
`ReasoningReplay` in
[ADR-0426](./0426-reasoning-kept-in-the-journal-and-sent-back.md)). Each
describes a provider or a model, and two providers differ on every one.

Host-wide, with the reason each stays one:

- **Trusted hosts.** Trust is a property of a machine, not of the lane that
  reaches it. One list feeds the cell declaration
  ([ADR-0307](./0307-threat-model-for-an-interactive-single-person-cell.md)),
  and each lane's endpoint is matched against it. A second list could trust a
  host for one lane and not for the other, and no threat model distinguishes
  the two.
- **Retain** ([ADR-0264](./0264-retained-model-conversations-on-facts.md)). It
  is the ceiling on what this host keeps of the text it sends, so it is about
  the host's storage, not the provider's.
- **Moderators, the unruled policy and the ledger**
  ([ADR-0300](./0300-metered-model-calls-and-rules-a-moderator-writes.md)).
  There is one ledger. Rules select by lane through an account (SD10).
- **The trail, the journal checker and the approval checker.** There is one
  record and one journal.
- **The kept-calls bound.** It bounds one in-process ring.
- **Transcription** ([ADR-0383](./0383-speech-to-text-as-an-llm-verb-a-transcription-route-of-its-own-the-openai-and-vllm-shape-one-transcript.md)).
  It is a route of its own and is not a lane.

### SD2 — The unprefixed variables are the near lane; far is the prefixed copy ✓

The far lane is configured by `BOXER_LLM_FAR_ENDPOINT`, `BOXER_LLM_FAR_MODEL`,
`BOXER_LLM_FAR_APIKEY` (sensitive), `BOXER_LLM_FAR_MAXTOKENS`,
`BOXER_LLM_FAR_REASONING_EFFORT`, `BOXER_LLM_FAR_TIMEOUT`,
`BOXER_LLM_FAR_CONTEXT_TOKENS`, and `BOXER_LLM_FAR_STREAMS` (SD12), joined
by per-lane extensions in ADR-0420 and ADR-0426. All are declared through
the ADR-0009 registry and listed in [doc/env-vars.md](../env-vars.md). Each
declares its own default, equal to its near counterpart's default. It does
not inherit the value the near variable is set to: a far lane with no key of
its own sends no key, rather than the near lane's, because a sensitive value
has one name per consumer (the rule on `BOXER_LLM_APIKEY`). Like the near
lane, the far lane is configured only when both its endpoint and its model
are set.

A deployment that sets only the unprefixed variables has one lane, near, and
behaves as before (SD11). In `llm.Config` the top-level fields remain the near
lane, so code that builds a config keeps compiling. A `Far` field of type
`llm.LaneConfig` carries the copy.

The names describe a role and carry no promise about where a lane runs. A near
lane on a remote host is remote. Every wall reads the lane's endpoint and never
its name (SD4).

### SD3 — `Request.Route` names the lane ✓

`Route` is the lane's id: `near`, `far`, or empty. Empty means near, so a
caller that names no lane is served as before, and the row records `near`. An
id that names no lane is refused, and so is a lane that is not configured. The
refusal names the lane and the variables that would configure it. No caller
learns of a missing lane through a call that quietly went elsewhere.

One name for one thing: the lane's id is the route id on the `llmCall` row,
on the journal's request entry (SD9), in the ration account (SD10) and in the
sink an approval binds to (SD4). No field beside `Route` carries it. ADR-0310
used "route" for a declared provider with capabilities, and a lane is exactly
that, given a name the host configures.

### SD4 — Each lane passes its own wall ✓

The service holds an exit route per lane: the endpoint, its host, whether it
is loopback or a trusted host, and the clearance the cell declaration gives it.
The rule of ADR-0254 §SD3, under which confined content leaves only for a local
provider, and the tier wall of ADR-0312 §SD2 are both evaluated against the
lane the call names. An approval binds to its sink, which is the lane's host,
so approving an exit to one lane never covers another. The cell declaration
lists every remote lane as a model-route sink, and `keelson('sinks')` shows
both. Nothing in the service reroutes: a call refused at a wall is refused.

### SD5 — `describe` reports every lane ✓

`llm.Description` gains the list of lanes (`Lanes`) and `AllLocal()` (true
iff every configured chat lane is local or trusted, wired to
`agent.Config.ModelLocal` in `hostboot` to gate confined data-handle access
across lanes). For each lane it gives the id, whether the lane is configured
or why not, the model, the endpoint host, local, trusted, max tokens, the
timeout, its streams (SD12), and the context size with its source (extended
with `States`/`StatesSource`/`SessionHeader` in ADR-0420 and
`Health`/`Admits` in
[ADR-0428](./0428-migrating-a-conversation-between-lanes.md)). The top-level
fields stay the near lane's, for readers of the old shape. Each lane probes
its endpoint's model list for its context size once, as the one lane did. A
client that names no wait of its own waits as long as the requested lane's
timeout plus the reply margin. In `apps/chat`, `activeModel()` evaluates
remote-model and pixel-policy checks against the lane the conversation is
heading to (`laneAhead()`), not only the near lane.

### SD6 — The harness chooses per call: pins first, then the rule, then the checks ✓

For each call, the harness decides in a fixed order:

1. a chatlet's pin (SD8);
2. the person's pin (SD8);
3. the rule selected for the window's kind (SD7).

Then it checks the lane the first of these named. The lane must be configured,
and it must clear the call's label at the sealed-data wall: confined content
goes only to a lane that is loopback or a trusted host, as `describe` reports
it. If the lane fails either check, no call is made. The turn fails, and its
line names the pin or the rule, the lane, and the check that failed. The
harness does not try another lane, except that a person can have it migrate a
conversation from far to near when far is down (ADR-0428 §SD6). Its check is
not the enforcement: the service's wall decides (SD4), and the harness checks
first only so that the refusal names the choice that caused it.

Two checks stay outside the harness's lane check because the single route
already handled them: the tier wall stays in the service so a tier above a
lane's clearance can still be approved via ADR-0312 §SD3, and a lane whose
context is below `CompactContextFloor` adapts or disables compaction rather
than refusing (ADR-0316).

A pin binds every model call of the conversation: the turn, the title and the
summariser. A pin to near made for privacy must not let the title leave for
far.

A turn's lane is chosen when the turn starts and holds for all its rounds,
with one safety recheck: if a tool result makes the conversation confined
mid-turn while running on a non-local lane, the harness re-checks the lane
before the next round and refuses (`LaneRefusedError`) rather than sending
confined content off-host (the same per-round confinement recheck applies to
sub-runs in `chooseLane`). A pin moved during a turn applies from the next
one.

The summariser goes to the lane of the turn it compacts for. Its request
extends the turn's, so on that lane it reads the cached prefix (ADR-0316 §SD3);
on another lane the whole history is read from the start, by a model whose
context may be smaller. No rule is asked about it, and its request entry
records the turn's lane and what chose that. The lane is checked again for the
summary's label; if it no longer clears, no summary is made, and no other lane
is tried. The title's request is a short one of its own with no cached prefix
to read, so its lane is chosen per call. (Decided by the owner on 2026-12-13;
before, the built-in rules sent summaries to near.)

### SD7 — Rules are registered, selected per window kind, and answer among configured lanes ✓

A rule is a function, `harness.LaneRuleT`, from a `harness.LaneQuestion` to a
`harness.LaneAnswer`. A consumer registers rules with
`harness.RegisterLaneRule(id, rule)`, in ADR-0310 §SD1's registry shape: a
duplicate id is refused and order does not matter. Registration happens from a
host's wiring site, before the chat first builds its profile, and is refused
after that, so a rule cannot appear in the middle of a run.

The question carries:

- the purpose, spelled as the call row spells it (`chat/turn`, `chat/title`,
  and a sub-run's by its kind: `chat/subrun`, `chat/verify`, `chat/consult`,
  [ADR-0412](./0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md)
  §SD14); the summariser is not asked about (SD6);
- the window's app id, and whether it is a chatlet;
- the depth (0 for the conversation, 1 for a sub-run of ADR-0412);
- the call's label: tier, confined, tainted;
- each lane's id, whether it is configured, its model, endpoint host, local,
  trusted, context size, streams, and whether it clears the call's label;
- the lane the conversation's previous turn used;
- for a sub-run, the lane of the turn that starts it.

It carries no pin, since a rule is consulted only when nothing is pinned. The
answer is a lane and one line of reason. An error, or an answer outside the
configured lanes that clear the label, is a refusal, by the guard rule of
ADR-0310 §SD1 that an error is the strongest refusal.

Four rules are built in. Each answers far only when far is configured and
clears the call, and otherwise answers near and names the reason. Titles
always go to near.

| Rule | Turn | `chat/subrun` | `chat/consult` | `chat/verify` |
| --- | --- | --- | --- | --- |
| **`near`** | near | near | near | near |
| **`far-turns`** | far | far | far | the other lane |
| **`far-plans`** | far | near | far | the other lane |
| **`near-asks-far`** | near | near | far | the other lane |

- **`near`** is the default for both window kinds, and with it a host behaves
  as it did with one provider.
- **`far-turns`** puts the conversation and what it hands off on far.
- **`far-plans`** puts the conversation on far and its working sub-runs on
  near: the turn plans and reads results, and the steps are carried out on
  the near model.
- **`near-asks-far`** keeps the conversation and its working sub-runs on
  near and sends a consult to far: the near model does the work and puts a
  question to the far model when it chooses to.

"The other lane" for a verifying sub-run is the lane its starting turn is
not on, when that lane is configured and clears the call; otherwise the
turn's own lane. A check by the model that did the work is a weaker check,
so the sub-run's record names the model and says which of the two it was
(ADR-0412 §SD13). No rule escalates by itself: a consult is a call the model
makes, and a host-driven escalation after failures is not built.

The profile selects a rule for each window kind, with two fields: `LaneRule`
for the plain chat and `ChatletLaneRule` for chatlets. By the ADR-0310 Update
of 2026-10-11 these are limits the person cannot move, so they are the
profile's, resolved from `BOXER_CHAT_LANE_RULE` and `BOXER_CHATLET_LANE_RULE`,
both defaulting to `near`. An id that is not registered is refused when the
profile is built. The window then offers no model and names the variable and
the registered ids, because a misspelt rule must not read as the default rule.
The two kinds are selected separately because a chatlet is a scenario someone
wrote down, whereas the plain chat is the person's open-ended tool. A
deployment may want the scenarios on far and the open chat on near, or the
other way round.

### SD8 — Pins: the person's in Settings, a chatlet's binds ✓

**The person** pins in Settings under *Model*: Automatic (which names the rule
in force), Near or Far. Only configured lanes are offered. The value at the
first send goes on the run row with the other settings (ADR-0308 §SD6). After
that, each request entry records the lane and whether a pin or the rule chose
it (SD9), and a resume restores the latest pin from those entries (`pin:person`,
`setting:far-down`, and migration entries per ADR-0428). A pin set and never
used before the conversation closed is not kept.

**A chatlet** pins with the frontmatter key `lane: near|far`. The pin binds:
Settings shows the lane as set by the chatlet and offers no other. The argument
comes from what "a preset only narrows" means in `chat.Preset`: each permission
is both the window's start and the most the person can move it to
([ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md)
§SD2). A lane is an unordered choice. For an unordered choice, a preset can
narrow only to a set, and the one set a document can state without knowing the
deployment is a single lane. A document whose pinned lane the host does not
configure still constructs, since the document cannot know the deployment.
The window then says the lane is not configured and refuses to send. It does
not fall back.

A pin is not in the run's fingerprint. Like a starting setting, it changes
where calls go, not what the model reads.

### SD9 — Recorded before the call, shown to the person ✓

The journal's request entry (`agentrun.RequestMeta`) gains `Route`, `RouteBy`
and `RouteReason`. `RouteBy` is `pin:chatlet`, `pin:person`, `rule:<id>`, or
`setting:far-down` where the harness migrated the conversation under the
person's setting (ADR-0428 §SD6). `RouteReason` is one line of why.
They are written before the call leaves, as ADR-0357 requires of the entry. On the ledger they are a component
of their own, `agentrunRoute`, written only when a lane is named, rather than
three more fields of the request's component: a field added to that component
would change the canonical form of every request entry written before it, and
those entries' chains would no longer verify. The model service's journal check is widened
to compare the call's route with the route its request entry records. A
mismatch is refused, so the record of where a call went is checked and not
only stated. The `llmCall` row carries the lane as its `route`.

The chat bar's inspector names the lane, its model and what chose it,
whenever there is a choice to name: when the far lane is configured, or when
something other than the near rule chose. Settings offers the pin only when
more than one lane is configured. When the lane changes between turns, the
transcript shows a line of the host's, as a woken turn's line is the host's
([ADR-0358](./0358-asynchronous-operations-a-pending-outcome-and-a-turn-a-completion-wakes.md),
Update of 2026-11-07); ADR-0428 §SD7 says what it holds. The model
is not told its lane, because that would change what it receives, and nothing it does depends on the lane.

### SD10 — What a lane change does mid-conversation ✓

- **The context meter and compaction.** The meter shows the conversation's
  share of the lane the next turn will use. The compaction trigger
  (`CompactTriggerPercent` of the context) is evaluated for each request
  against that request's lane, so a move to a smaller lane compacts at the
  next round. A lane below the profile's floor is not refused (SD6).
- **Provider quirks.** Reasoning echo and late-system handling are the lane's
  client's encoding of a provider-neutral projection. A change of lane
  re-encodes the same journal and rewrites no entry.
- **Prefix caching.** A change of lane forfeits the provider's cached prefix.
  The turn-fixed lane (SD6) limits changes to turn boundaries, and
  `CachedInputTokens` on the rows shows the cost.
- **The profile entry and the fingerprint.** The lane is a per-call choice
  recorded on the rows, not part of the fingerprint. The two rule ids enter
  the profile's fingerprint only when they differ from `near`, so the default
  profile keeps the fingerprint its runs were pinned to. Changing the selected
  rule strands the runs started under the old one, by ADR-0310 §SD9.
- **Rations.** The ledger gains an account kind `route`, keyed by the lane
  (and `ration_service.go` treats `AccountKindRoute` alongside `AccountKindRun`
  as affecting the caller's own calls). A rule such as `route:far` budgets the
  remote lane apart. The ledger rebuild reads the lane from the rows.
- **The moderator.** The context signal of
  [ADR-0302](./0302-a-built-in-moderator-loop-signals-and-an-escalation-ladder.md)
  §SD3 compares each call with its own lane's context size.
- **Streaming** is per lane, by its client.
- **Tests.** `llm.Config{Client: …, Far: llm.LaneConfig{…, Client: …}}` runs
  two scripted clients, one per lane. The preservation harness keeps its one
  lane.

### SD11 — One lane configured: byte-identical ✓

The general invariant, which
[ADR-0411](./0411-notifications-an-app-a-task-holds-tells-the-harness-unasked-as-labelled-data-under-the-grant.md)
and ADR-0412 also keep: a capability that is off leaves the fingerprint, the
preservation golden and what the model receives unchanged. For lanes, "off" is
a host with only near configured and the `near` rule selected.

With only near configured and the built-in `near` rule, every call names near
and is encoded by the same client, with the same model, max tokens and
reasoning effort. No prompt section, note or tool mentions lanes. The
preservation harness's golden does not change. What does change is metadata
no model reads: the request entry's new fields (SD9), and `route` = `near` on
new call rows, where it was empty.

### SD12 — Streams: how many calls a lane carries at once ✓

A lane has a number of **streams**: the calls its endpoint is given at once.
`BOXER_LLM_STREAMS` sets the near lane's and `BOXER_LLM_FAR_STREAMS` the far
lane's. The default, 0, sets no limit, which is the behaviour before this
section. The setting exists because the two kinds of endpoint differ: a
model served on the host's own hardware often decodes one request at a time,
and a second request sent to it either queues inside the engine, out of the
host's sight, or slows both; a hosted endpoint takes many.

The model service enforces it with what ADR-0300 already has. For a lane
with streams set, the service installs a concurrency rule on the lane's
`route` account, with the id `lane-streams:<lane>` and the author `host`. A
call past the limit waits in the ledger's queue and is granted, when a
stream frees, by window class and then by arrival (ADR-0300 §SD6). The rule is the deployment's: the service
refuses a moderator's or a caller's attempt to set or ask a rule under that
id prefix. A moderator can still add a stricter rule of its own on the same
account.

The limit is per lane and per host, so it counts every caller: two windows
on a one-stream lane take turns. Time spent waiting counts against the
call's timeout, as any ration wait does, so a deployment that sets one
stream on a slow model should size the lane's timeout (`BOXER_LLM_TIMEOUT`,
`BOXER_LLM_FAR_TIMEOUT`) for a call that waits behind another.

`describe` reports each lane's streams, and the lane question carries them.
The chat uses them once: it does not start a sub-run on a lane whose streams
its running sub-runs already fill (ADR-0412 §SD5), since a sub-run started
only to wait in the queue spends its timeout there. The conversation's own
turn is not held back by this; its next call queues behind its sub-run on a
one-stream lane.

A streams setting is not part of the profile's fingerprint: like the
endpoint and the model, it is the deployment's, and it changes no request.

## Surfaces — Tier 1

| Surface | Change | Moves with it |
| --- | --- | --- |
| `llm.Config`, `llm.LaneConfig` | `Far` added; top-level fields are the near lane; `Streams` per lane | tests building a config: none required |
| ADR-0009 registry | `BOXER_LLM_FAR_*` lane variables; `BOXER_CHAT_LANE_RULE`, `BOXER_CHATLET_LANE_RULE`; `BOXER_LLM_STREAMS`, `BOXER_LLM_FAR_STREAMS` | [doc/env-vars.md](../env-vars.md) regenerated; contracts snapshot (additive) |
| `llm.Request.Route` | becomes the lane; unknown or unconfigured lanes refused | callers that put an arbitrary id there |
| `llm.Description`, `runtime.llm.describe` wire | gains `Lanes` and `AllLocal()`; top-level fields unchanged | chat model readout, `hostboot` `ModelLocal`, client wait |
| cell declaration, `keelson('sinks')` | one model-route sink per remote lane | ADR-0312's sink table |
| `agentrun.RequestMeta`, the `agentrunRoute` ledger component | gains `Route`, `RouteBy`, `RouteReason`; memberships 568–570 | the journal store's generated code; the vocabulary golden; the entry table's stamp |
| `llm.JournalCheckerI` | `CheckRequest` takes the call's lane (returning `JournalProof`) | checkers of a module's own |
| `ration` account kinds | `route` added; `affectsSelf` covers `AccountKindRoute` | rule wire parsing; the ledger rebuild |
| `harness` | `LaneRuleT`, `LaneQuestion`, `LaneAnswer`, `RegisterLaneRule`, four built-ins | the chat's profile validation |
| `ration` | a host-authored concurrency rule per lane with streams; a queued decision names the rule that held it | the service's rule wire: the id prefix is refused to callers |
| `chat.ProfileT` | `Route` retired (its fingerprint slot keeps writing empty); `LaneRule`, `ChatletLaneRule` | `keelson('harness_profiles')` |
| chatlet frontmatter | `lane` | `knownKeys`; the chatlet book's tests |

## Alternatives

- **N lanes from one structured variable** (a JSON list of routes). Rejected.
  The ADR-0009 registry declares every variable statically, and a family of
  names minted from data cannot be declared, documented or marked sensitive.
  Two lanes are declarable, and the requirement is two.
- **Both lanes prefixed (`BOXER_LLM_NEAR_*`), with the unprefixed names kept as
  aliases.** Rejected: two names for one value, and a deployment would have to
  learn which one wins.
- **A configurable name for the unprefixed lane.** Rejected. Pins and rules
  name lanes, so a chatlet's `lane: far` would mean different things on
  different hosts.
- **Falling back to near when far is missing or refused.** Rejected by the
  requirement and by ADR-0254 §SD2's reasoning. A fallback that a person
  cannot see is the silent choice this record exists to prevent.
- **Several rules composed as a chain or a first claim.** Rejected. The result
  would depend on the order they were declared in. A consumer who wants
  composition writes one rule that calls others, so that the order is in their
  code where it can be read.
- **The rule run by the model service.** Rejected. The service does not know
  what a purpose means, whether a window is a chatlet, or how deep a sub-run
  is, and the harness must journal the choice before the call leaves
  (ADR-0357). The service enforces; the harness chooses.
- **A route per purpose as a profile constant** (ADR-0310 §SD4's wording).
  Rejected in favour of the rule. A constant cannot react to the label, to
  whether far is configured, or to depth. `near` and `far-turns` cover the
  constant cases.
- **The model choosing its lane through a tool.** Not taken: it would let
  model output decide where the conversation's content goes. Deferred.
- **A lane chosen per round.** Rejected: provider caches would churn, and a
  turn's reasoning would be split across providers.
- **A `Lane` field beside `Route`.** Rejected: the two would always be equal.

## Consequences

### Positive

- A deployment can keep confined and cheap work on a local model and send hard
  turns elsewhere, and the record says which call went where, chosen by what.
- ADR-0310 §SD4's second route exists, and "turns on far against turns on
  near" becomes a `GROUP BY` over the rows' `route`.
- Rations can budget the remote lane by itself.

### Negative

- A pinned or rule-chosen lane that is missing, or that fails a check, fails
  the turn. A host with a single lane configured cannot run a chatlet pinned
  to the other one.
- Two context sizes, two timeouts and two sets of quirks have to be kept in
  view, and the window must show which one applies.
- A change of lane forfeits a cached prefix.
- The window reads the near lane for whether the host offers a model, so a
  host that configures far alone offers none in the chat. It says why:
  `describe`'s reason, which the window shows, is "the far lane is configured
  and the near lane is not; set BOXER_LLM_ENDPOINT and BOXER_LLM_MODEL", and a
  call to near is refused with the same words. A deployment configures near
  first.

### Neutral

- Locality stays a property of the endpoint. The lane names promise nothing
  about locality.

## Migration — Tier 1

- **Breaks.** A caller that set `llm.Request.Route` to an id other than
  empty, `near` or `far` is refused. On 2026-11-28 the only caller in the tree
  that set it was the chat, and it set it to empty. `keelson('llm_calls').route`
  reads `near` on new rows, where older rows read empty.
- **Path.** Nothing to do for a one-provider deployment. To add the far lane,
  set its endpoint and model, then select `far-turns`, or a registered rule,
  through `BOXER_CHAT_LANE_RULE` and `BOXER_CHATLET_LANE_RULE`.
- **Regeneration.** The journal store's generated code for `RequestMeta`;
  `go generate ./public/config/env/...` for the variables.
- **Old shape.** `chat.ProfileT.Route` is removed. Its fingerprint slot keeps
  writing an empty value, so existing fingerprints hold.

## Verification plan — Tier 1

- **Lane.** Default `go test`. For the service: a call to each lane goes to
  that lane's client. An unknown lane and an unconfigured one are refused,
  with the lane and the variables named. The wall is checked per lane. An
  approval for one lane is refused on the other. `describe` lists both lanes.
  For the harness: the registry refuses duplicates and registration after the
  freeze, and an answer outside the configured lanes is refused. For the chat:
  pin precedence; a turn keeps its lane across rounds and refuses mid-turn if
  confined on a non-local lane; a pin to a lane that does not clear the label
  fails the turn naming the pin; resume restores the person's pin. The
  preservation golden is unchanged. The env-var golden and the contracts diff
  show additive entries only.
- **Scenes.** Headless two-lane scenes in `apps/chat/scenes/`
  (`chat-far-down`, `chat-migrate`, `chat-far-down-migrate`) exercise Settings,
  the inspector, and lane migration against scripted lanes.
- **What would fail.** A call going to a lane other than the one recorded (the
  journal check). A fingerprint change for the default profile. Any change to
  the golden.
  For streams: with one stream, a second call to the lane waits until the
  first returns and its decision names the streams rule, the other lane is
  not held, and the rule id is refused to a caller. For the rules: each
  built-in's answer per purpose, with far present, absent and not clearing.
- **Gap.** Whether `far-turns`, `far-plans` or `near-asks-far` puts the right
  work on the right model is for use to judge; no test can. Two real remote
  providers and live stream contention have not been measured in a trial.

## Deferred

- The moderator's own `describe` keeps the near lane's wait: a far lane much
  slower to answer `describe` than near leaves the moderator without the far
  lane's context size until a later tick asks again.
- More than two lanes, and a lane that is a pool of models. A deployment
  that wants a third model for checks has no place to put it.
- A lane the model chooses.
- Streams the host measures instead of being told.
- A rule that escalates a turn to the other lane after failures.
- A retain ceiling per lane.
- Rules that read the conversation's history beyond its previous lane.

## Updates to accepted records

Applied on 2026-11-28 and 2026-12-08 as dated `## Updates` entries in
[ADR-0254](./0254-model-inference-as-a-keelson-capability.md),
[ADR-0300](./0300-metered-model-calls-and-rules-a-moderator-writes.md),
[ADR-0302](./0302-a-built-in-moderator-loop-signals-and-an-escalation-ladder.md),
[ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md),
and [ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md).

## Status

Accepted 2026-12-17. SD1–SD12 are built and verified
with scripted clients and headless two-lane scenes (2026-11-28, SD12 on
2026-12-08, mid-turn confinement recheck and `AllLocal()` on 2026-12-17);
two real remote providers have not been benchmarked together.

Status lifecycle: `Proposed → Accepted → (Deferred | Deprecated | Superseded by ADR-XXXX)`.
See [DOCUMENTATION_STANDARD §1 ADR](../DOCUMENTATION_STANDARD.md#architecture-decision-records-why-it-is-this-way) for the edit-policy tiers (Tier 1 in-place / Tier 2 dated `## Updates` entry / Tier 3 new superseding ADR).

## References

- [ADR-0009](./0009-environment-variable-registry.md) — the variable registry.
- [ADR-0254](./0254-model-inference-as-a-keelson-capability.md) — the model service and its wall.
- [ADR-0300](./0300-metered-model-calls-and-rules-a-moderator-writes.md), [ADR-0302](./0302-a-built-in-moderator-loop-signals-and-an-escalation-ladder.md) — rations and the moderator.
- [ADR-0308](./0308-the-run-journal-is-the-only-source-of-model-input.md), [ADR-0357](./0357-a-model-call-names-the-journal-entry-written-before-it.md) — the journal and the check against it.
- [ADR-0310](./0310-harness-profile-and-registry-composition-declared-per-seam.md) — routes, profiles, registry shapes.
- [ADR-0311](./0311-labels-integrity-levels-tlp-tiers-marks-and-endorsement.md), [ADR-0312](./0312-exits-sinks-from-the-cell-boundary-approval-tiers-and-exit-budgets.md) — labels, sinks and approvals.
- [ADR-0316](./0316-compaction-as-a-journal-entry-plan-act-apply.md) — compaction and its floor.
- [ADR-0364](./0364-chatlets-the-chat-specialised-by-a-committed-markdown-document.md) — chatlets.
- [ADR-0412](./0412-sub-runs-a-fresh-context-run-the-harness-starts-for-the-model-inside-the-conversations-window.md) — sub-runs, the other caller of the rule.
- [ADR-0420](./0420-lane-states-and-session-names.md) — per-lane states and session names.
- [ADR-0426](./0426-reasoning-kept-in-the-journal-and-sent-back.md) — per-lane reasoning replay.
- [ADR-0428](./0428-migrating-a-conversation-between-lanes.md) — lane health and explicit migration.
- [agent-harness](../adr-background-work/agent-harness.md) §2.7 S5 — model access.
