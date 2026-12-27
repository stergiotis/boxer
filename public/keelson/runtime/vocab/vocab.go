// Package vocab is the runtime's leeway natural-key vocabulary per
// ADR-0026 §SD6. Each constant below is a registered membership whose
// uint64 id (via GetId().Value()) is what the generated DML builders'
// AddMembership{LowCardRef,HighCardRef,MixedLowCardRef} methods take.
//
// The string constants in factsschema/memberships.go are the *conceptual*
// names ("runtime.kind.grant", "runtime.subjectFilter.pattern", …) used
// in code documentation and human-facing logs; the camelCase names below
// are the registered NATURAL keys (leeway naming convention requires single
// stylable tokens, not dotted paths).
//
// Built on boxer's namemint/registry pattern — mirrors spinnaker/vdd.
package vocab

import (
	"github.com/stergiotis/boxer/public/identity/tagmint"
	"github.com/stergiotis/boxer/public/semistructured/leeway/namemint/contract"
	"github.com/stergiotis/boxer/public/semistructured/leeway/namemint/registry"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
)

// Contract is the runtime's leeway contract — vcs-managed convention (even
// TagValue ids).
var Contract = contract.NewVcsManagedContract()

// NamingStyle is the canonical form for runtime membership names. Spinnaker
// uses LowerSpinalCase too — keep consistent for cross-table query ergonomics.
const NamingStyle = naming.LowerSpinalCase

// TagValueClaim is this vocabulary's tag value, claimed from the width-32
// class every version-controlled vocabulary claims from (ADR-0183 D0). The
// second of the class, one above vdd's.
//
// It used to be 2, picked by hand — and the jsonbench trial's vocabulary
// independently picked 2 as well, which made every runtime id and every
// jsonbench id identical. They shared no table, so nothing broke; the claim is
// what makes that a refusal instead of a coincidence.
var TagValueClaim = tagmint.MustClaim("keelsonRuntime", 2178310, MaxExpectedMemberships)

// MaxExpectedMemberships is what this vocabulary tells the mint it will need.
// The width-32 class holds about 4.3e9, so the number is headroom rather than
// a quota; it is stated so a future claim from a narrower class is refused
// rather than silently too small.
const MaxExpectedMemberships = 1 << 20

// NkRegistry is the natural-key registry for runtime memberships. All Memb*
// constants below live in this registry.
var NkRegistry = registry.MustNewNaturalKeyRegistry[*contract.VcsManagedContract](
	TagValueClaim, 32, NamingStyle, Contract,
)

// Membership constants — vocabulary for boxer.facts rows per ADR-0026 §SD6.
var (
	// Kinds (low-card-ref): the attribute value carries the kind label
	// string (e.g. "grant") for readability; the membership id identifies
	// which kind the row belongs to.
	MembKindGrant = NkRegistry.MustBegin("runtimeKindGrant", 0).End()
	// MembKindAudit tagged the bus's per-request rows. Nothing writes it
	// since a bus request became an audit event on the trail (ADR-0296's
	// Update of 2026-10-30), and nothing reads it; the ordinal stays, as
	// every ordinal does.
	MembKindAudit = NkRegistry.MustBegin("runtimeKindAudit", 1).End()
	MembKindState = NkRegistry.MustBegin("runtimeKindState", 2).End()
	MembKindEvent = NkRegistry.MustBegin("runtimeKindEvent", 3).End()
	MembKindLog   = NkRegistry.MustBegin("runtimeKindLog", 4).End()

	// App identity (mixed-low-card-ref + high-card-parameter): LowCardRef
	// is MembRuntimeApp; the HighCardParameter carries the AppIdT bytes.
	MembRuntimeApp = NkRegistry.MustBegin("runtimeApp", 5).End()

	// Grant fields
	MembGrantSubjectPattern = NkRegistry.MustBegin("runtimeSubjectFilterPattern", 6).End()
	MembGrantDirection      = NkRegistry.MustBegin("runtimeSubjectFilterDirection", 7).End()
	MembGrantReason         = NkRegistry.MustBegin("runtimeSubjectFilterReason", 8).End()
	MembGrantSticky         = NkRegistry.MustBegin("runtimeSubjectFilterSticky", 9).End()
	MembGrantedVia          = NkRegistry.MustBegin("runtimeSubjectFilterGrantedVia", 10).End()

	// Audit fields: the retired bus-request kind's (see MembKindAudit).
	MembAuditRequestSubject = NkRegistry.MustBegin("runtimeAuditRequestSubject", 11).End()
	MembAuditResult         = NkRegistry.MustBegin("runtimeAuditResult", 12).End()
	MembAuditLatencyMs      = NkRegistry.MustBegin("runtimeAuditLatencyMs", 13).End()
	MembAuditRequestSizeB   = NkRegistry.MustBegin("runtimeAuditRequestSizeB", 14).End()
	MembAuditResponseSizeB  = NkRegistry.MustBegin("runtimeAuditResponseSizeB", 15).End()

	// Persist fields. On the generated state store (`boxer.persiststate`,
	// ADR-0105 D3a) MembPersistKey tags the key string and MembPersistValue
	// (below, ordinal 73) the value bytes; app identity there is
	// MembRuntimeApp on the Owner component every state row carries. On the
	// legacy boxer.facts state rows PersistKey tagged both the symbol (key)
	// and blob (value) attributes, and PersistTombstone on the bool section
	// marked a key as deleted. Nothing writes the tombstone term any more:
	// the workingset and column-width deletes that were its last writers
	// moved to the state store with ADR-0105's Update of 2026-08-15, where a
	// delete is the generated store's lifecycle tombstone. It stays
	// registered because rows on disk carry it.
	MembPersistKey       = NkRegistry.MustBegin("runtimePersistKey", 16).End()
	MembPersistTombstone = NkRegistry.MustBegin("runtimePersistTombstone", 17).End()

	// Event fields
	MembEventTopic = NkRegistry.MustBegin("runtimeEventTopic", 18).End()

	// Runtime-run identity (kind + per-run fields). MembKindRuntimeRun
	// tags a row that records one process boot — the runtime-started
	// event. MembRuntimeRun is the low-card-ref membership whose symbol
	// value is the run_id; app-lifecycle and captured query-run rows tag
	// themselves with it, so every run-id reader matches one shape.
	MembKindRuntimeRun  = NkRegistry.MustBegin("runtimeKindRuntimeRun", 19).End()
	MembRuntimeRun      = NkRegistry.MustBegin("runtimeRun", 20).End()
	MembRunHostname     = NkRegistry.MustBegin("runtimeRunHostname", 21).End()
	MembRunPid          = NkRegistry.MustBegin("runtimeRunPid", 22).End()
	MembRunGoVersion    = NkRegistry.MustBegin("runtimeRunGoVersion", 23).End()
	MembRunVcsRevision  = NkRegistry.MustBegin("runtimeRunVcsRevision", 24).End()
	MembRunVcsModified  = NkRegistry.MustBegin("runtimeRunVcsModified", 25).End()
	MembRunVcsBuildInfo = NkRegistry.MustBegin("runtimeRunVcsBuildInfo", 26).End()
	MembRunModulePath   = NkRegistry.MustBegin("runtimeRunModulePath", 27).End()

	// Heartbeat (kind only — the row carries no extra payload). A
	// heartbeat row tagged MembKindRuntimeHeartbeat + MembRuntimeRun
	// mixed-LCR(run_id) is emitted periodically while the runtime is
	// alive. Readers compare the latest heartbeat ts to a crash-detection
	// threshold; a runtime-start with no later heartbeats and no stopped
	// app-lifecycle rows indicates a crashed process.
	MembKindRuntimeHeartbeat = NkRegistry.MustBegin("runtimeKindRuntimeHeartbeat", 28).End()

	// App-lifecycle (kind + per-event fields). MembKindAppLifecycle tags
	// the row; MembLifecyclePhase carries "started" / "stopped" on the
	// symbol section; MembLifecycleStopReason carries an optional free-
	// form reason for stop events ("user-close" / "mount-error" /
	// "shutdown"); MembLifecycleTileKey carries the dock-host tile key
	// on the u64 section so two tiles for the same app are
	// distinguishable in the audit trail.
	MembKindAppLifecycle    = NkRegistry.MustBegin("runtimeKindAppLifecycle", 29).End()
	MembLifecyclePhase      = NkRegistry.MustBegin("runtimeLifecyclePhase", 30).End()
	MembLifecycleStopReason = NkRegistry.MustBegin("runtimeLifecycleStopReason", 31).End()
	MembLifecycleTileKey    = NkRegistry.MustBegin("runtimeLifecycleTileKey", 32).End()

	// Log fields — applied on rows tagged MembKindLog by logbridge / chstore.
	// MembLogLevel / MembLogCaller / MembLogService are low-cardinality
	// (process-stable enumerations) and live on the symbol section.
	// MembLogMessage / MembLogError carry free-form text on the string
	// section; MembLogStack is multi-line text. MembLogField is the
	// catch-all for arbitrary user-supplied zerolog fields — always applied
	// as MembershipSpecMixedLowCardRefHighCardParameters with the field
	// NAME as the high-card parameter and the value placed in the typed
	// section that matches the field's CBOR-decoded runtime type.
	MembLogLevel   = NkRegistry.MustBegin("runtimeLogLevel", 33).End()
	MembLogMessage = NkRegistry.MustBegin("runtimeLogMessage", 34).End()
	MembLogCaller  = NkRegistry.MustBegin("runtimeLogCaller", 35).End()
	MembLogError   = NkRegistry.MustBegin("runtimeLogError", 36).End()
	MembLogStack   = NkRegistry.MustBegin("runtimeLogStack", 37).End()
	MembLogService = NkRegistry.MustBegin("runtimeLogService", 38).End()
	MembLogField   = NkRegistry.MustBegin("runtimeLogField", 39).End()

	// Query-run fields (ADR-0115 S1) — applied on rows tagged
	// MembKindQueryRun by the queryrunsd capture pipeline
	// (runtime/queryrunfacts): one fact per terminal system.query_log
	// event. The natural key is the ClickHouse query_id; app / run
	// identity reuses MembRuntimeApp / MembRuntimeRun above, lifted from
	// the client's log_comment stamp (ADR-0115 SD7).
	//
	// Event type ("QueryFinish" / "ExceptionBeforeStart" /
	// "ExceptionWhileProcessing"), query kind ("Select" / "Insert" / …)
	// and the stamped play lane are process-stable enumerations on the
	// symbol section. Counters (duration, IO, result size, peak memory,
	// normalized_query_hash) live on the u64 section; the exception code
	// on the i64 section; exception text, the capped inline query text
	// (interning is deferred to ADR-0112) and the four identity
	// fingerprints on the string section. MembQueryRunProfileEvent is the
	// per-ProfileEvents-counter membership, always applied as
	// MembershipSpecMixedLowCardRefHighCardParameters with the event NAME
	// as the high-card parameter and the count on the u64 section — the
	// MembLogField pattern.
	MembKindQueryRun            = NkRegistry.MustBegin("runtimeKindQueryRun", 40).End()
	MembQueryRunEventType       = NkRegistry.MustBegin("runtimeQueryRunEventType", 41).End()
	MembQueryRunQueryKind       = NkRegistry.MustBegin("runtimeQueryRunQueryKind", 42).End()
	MembQueryRunLane            = NkRegistry.MustBegin("runtimeQueryRunLane", 43).End()
	MembQueryRunDurationMs      = NkRegistry.MustBegin("runtimeQueryRunDurationMs", 44).End()
	MembQueryRunReadRows        = NkRegistry.MustBegin("runtimeQueryRunReadRows", 45).End()
	MembQueryRunReadBytes       = NkRegistry.MustBegin("runtimeQueryRunReadBytes", 46).End()
	MembQueryRunWrittenRows     = NkRegistry.MustBegin("runtimeQueryRunWrittenRows", 47).End()
	MembQueryRunWrittenBytes    = NkRegistry.MustBegin("runtimeQueryRunWrittenBytes", 48).End()
	MembQueryRunResultRows      = NkRegistry.MustBegin("runtimeQueryRunResultRows", 49).End()
	MembQueryRunResultBytes     = NkRegistry.MustBegin("runtimeQueryRunResultBytes", 50).End()
	MembQueryRunMemoryPeakBytes = NkRegistry.MustBegin("runtimeQueryRunMemoryPeakBytes", 51).End()
	MembQueryRunNormalizedHash  = NkRegistry.MustBegin("runtimeQueryRunNormalizedHash", 52).End()
	MembQueryRunExceptionCode   = NkRegistry.MustBegin("runtimeQueryRunExceptionCode", 53).End()
	MembQueryRunExceptionText   = NkRegistry.MustBegin("runtimeQueryRunExceptionText", 54).End()
	MembQueryRunQueryText       = NkRegistry.MustBegin("runtimeQueryRunQueryText", 55).End()
	MembQueryRunAuthoredFp      = NkRegistry.MustBegin("runtimeQueryRunAuthoredFp", 56).End()
	MembQueryRunSentFp          = NkRegistry.MustBegin("runtimeQueryRunSentFp", 57).End()
	MembQueryRunChainFp         = NkRegistry.MustBegin("runtimeQueryRunChainFp", 58).End()
	MembQueryRunEnvFp           = NkRegistry.MustBegin("runtimeQueryRunEnvFp", 59).End()
	MembQueryRunProfileEvent    = NkRegistry.MustBegin("runtimeQueryRunProfileEvent", 60).End()

	// App-launch (kind + per-request fields), ADR-0135 §SD6 — one row per
	// accepted `runtime.windowhost.open` request, written beside the app-lifecycle
	// "started" row. Target app / run identity reuse MembRuntimeApp /
	// MembRuntimeRun; the opened window's key reuses MembLifecycleTileKey
	// so the launch row joins its lifecycle row on the same column.
	// MembLaunchCaller is the requesting app, attributed from the bus
	// envelope (Msg.Sender) — mixed-low-card-ref with the caller AppIdT
	// bytes as the high-card parameter, the MembRuntimeApp pattern.
	// MembLaunchConfigKind carries the config's vocabulary kind name on
	// the symbol section; MembLaunchConfig the raw facts-CBOR config
	// bytes on the blob section (bounded by the host's 64 KiB cap).
	MembKindLaunch       = NkRegistry.MustBegin("runtimeKindLaunch", 61).End()
	MembLaunchCaller     = NkRegistry.MustBegin("runtimeLaunchCaller", 62).End()
	MembLaunchConfigKind = NkRegistry.MustBegin("runtimeLaunchConfigKind", 63).End()
	MembLaunchConfig     = NkRegistry.MustBegin("runtimeLaunchConfig", 64).End()

	// MembLaunchResolvedFromKind is true on a launch row whose request
	// named a kind and no app, so the host resolved the app (ADR-0361
	// §SD2). Absent on a by-id open. Bool section, the MembPersistTombstone
	// pattern.
	MembLaunchResolvedFromKind = NkRegistry.MustBegin("runtimeLaunchResolvedFromKind", 562).End()

	// App-workingset (kind + name), ADR-0148 §SD6 — one row per saved
	// workingset: the launch config that would reproduce the closing
	// window's user-authored state, written at the closing edge exactly as
	// the launch row records the opening edge. The record IS the app's
	// launch-config DTO (§SD2), so the columns that coincide reuse the
	// launch cohort's terms rather than minting parallel ones:
	// MembRuntimeApp / MembRuntimeRun for identity, MembLifecycleTileKey
	// for the closing window's key, MembLaunchConfigKind /
	// MembLaunchConfig for the payload, MembLifecycleStopReason for the
	// save provenance ("user-close" / "shutdown" / …), and
	// MembPersistTombstone on the bool section for a DeleteWorkingset row
	// (the persist-state tombstone pattern). Only two terms are new: the
	// kind tag, and the caller-chosen set name on the symbol section (v1
	// wires exactly one name, "default" — §SD3).
	//
	// That describes the facts rows. Since ADR-0105's Update of 2026-08-15
	// a workingset is a component on the state store instead: the same
	// terms except the kind tag — a kind there is which component a row
	// carries — and the tombstone, which is the store's lifecycle column.
	// The facts rows written before the move stay readable as trail.
	//
	// The ordinals continue the block above rather than reusing any: each
	// registration states its own, and persisted facts rows carry it (the
	// ADR-0135 ordering constraint, now enforced by the registry itself —
	// ADR-0183 D0).
	MembKindWorkingset = NkRegistry.MustBegin("runtimeKindWorkingset", 65).End()
	MembWorkingsetName = NkRegistry.MustBegin("runtimeWorkingsetName", 66).End()

	// Table column-width override (ADR-0151, Update 2026-07-30) — one row
	// per override entry rather than one document per app, so the trail is
	// the history and last-writer-wins lands at entry granularity instead
	// of document granularity. App identity reuses MembRuntimeApp and a
	// cleared override reuses MembPersistTombstone on the bool section, the
	// persist-state tombstone pattern that DeleteWorkingset also follows.
	//
	// The identity of an entry is (app, tier, scope, columnKey). Tier is one
	// of "instance" / "shape" / "column" (§SD1) and is genuinely
	// low-cardinality; scope carries the tableTag for the instance tier and
	// the shape hash for the shape tier, and is empty for the column tier,
	// whose whole point is to apply anywhere in the app. ColumnKey is the
	// blake3short of (name, typeDiscriminator) — a type change is meant to
	// invalidate the override, which falls out of the key rather than
	// needing a rule.
	//
	// Points and FontSize ride the f64 section as a pair because a width is
	// only meaningful against the font it was captured at; resolution
	// rescales proportionally when the two disagree (§SD1).
	//
	// Fresh ordinals for the same reason the workingset terms took theirs:
	// persisted rows carry the id a name was given.
	//
	// As for workingsets, that describes the facts rows: since ADR-0105's
	// Update of 2026-08-15 an override is a component on the state store,
	// reusing every term here except the kind tag and the tombstone.
	MembKindColumnWidth   = NkRegistry.MustBegin("runtimeKindColumnWidth", 67).End()
	MembColWidthTier      = NkRegistry.MustBegin("runtimeColWidthTier", 68).End()
	MembColWidthScope     = NkRegistry.MustBegin("runtimeColWidthScope", 69).End()
	MembColWidthColumnKey = NkRegistry.MustBegin("runtimeColWidthColumnKey", 70).End()
	MembColWidthPoints    = NkRegistry.MustBegin("runtimeColWidthPoints", 71).End()
	MembColWidthFontSize  = NkRegistry.MustBegin("runtimeColWidthFontSize", 72).End()

	// Persist value (ADR-0105, Update 2026-08-15) — the state bytes on the
	// generated persist store's blob section. Minted when that store moved
	// from declaration-order ids to this vocabulary, so a store field
	// reorder can no longer renumber what is on disk; a fresh ordinal
	// rather than a second use of MembPersistKey so the value reads under
	// its own name from SQL.
	MembPersistValue = NkRegistry.MustBegin("runtimePersistValue", 73).End()

	// watchbill (ADR-0223) — the job row and its events on the store-owned
	// watchbill tables. One membership per attribute, because each is its
	// own section there: a section of one attribute is what lets a claim
	// rewrite one array element in place (ADR-0223 §SD3). The owner app and
	// the requester run reuse MembRuntimeApp and MembRuntimeRun; the worker
	// run has a membership of its own so the two runs read apart in SQL.
	MembWatchbillKind          = NkRegistry.MustBegin("watchbillKind", 74).End()
	MembWatchbillSubject       = NkRegistry.MustBegin("watchbillSubject", 75).End()
	MembWatchbillQueue         = NkRegistry.MustBegin("watchbillQueue", 76).End()
	MembWatchbillPriority      = NkRegistry.MustBegin("watchbillPriority", 77).End()
	MembWatchbillMaxAttempts   = NkRegistry.MustBegin("watchbillMaxAttempts", 78).End()
	MembWatchbillBackoff       = NkRegistry.MustBegin("watchbillBackoff", 79).End()
	MembWatchbillBackoffBaseMs = NkRegistry.MustBegin("watchbillBackoffBaseMs", 80).End()
	MembWatchbillTimeoutMs     = NkRegistry.MustBegin("watchbillTimeoutMs", 81).End()
	MembWatchbillArgsKind      = NkRegistry.MustBegin("watchbillArgsKind", 82).End()
	MembWatchbillArgs          = NkRegistry.MustBegin("watchbillArgs", 83).End()
	MembWatchbillState         = NkRegistry.MustBegin("watchbillState", 84).End()
	MembWatchbillAttempt       = NkRegistry.MustBegin("watchbillAttempt", 85).End()
	MembWatchbillRunAfter      = NkRegistry.MustBegin("watchbillRunAfter", 86).End()
	MembWatchbillWorkerRun     = NkRegistry.MustBegin("watchbillWorkerRun", 87).End()
	MembWatchbillFinishedAt    = NkRegistry.MustBegin("watchbillFinishedAt", 88).End()
	MembWatchbillLastError     = NkRegistry.MustBegin("watchbillLastError", 89).End()
	MembWatchbillEventState    = NkRegistry.MustBegin("watchbillEventState", 90).End()
	MembWatchbillEventAttempt  = NkRegistry.MustBegin("watchbillEventAttempt", 91).End()
	MembWatchbillEventWorker   = NkRegistry.MustBegin("watchbillEventWorkerRun", 92).End()
	MembWatchbillEventError    = NkRegistry.MustBegin("watchbillEventError", 93).End()
	MembWatchbillEventNote     = NkRegistry.MustBegin("watchbillEventNote", 94).End()

	// watchbill worker presence (ADR-0237) — one boxer.facts row per worker
	// run at its start and one at a clean stop: what the run drains. The
	// row is append-only; liveness is the run's heartbeat, not a field
	// here. Kind label on the symbol section as the other kinds; the run
	// gets a membership of its own so the store's scan can filter on it
	// without the reflect path; kinds and queues are symbol arrays.
	MembKindWatchbillWorker         = NkRegistry.MustBegin("runtimeKindWatchbillWorker", 95).End()
	MembWatchbillPresenceRun        = NkRegistry.MustBegin("watchbillWorkerRunId", 96).End()
	MembWatchbillPresenceHost       = NkRegistry.MustBegin("watchbillWorkerHost", 97).End()
	MembWatchbillPresencePhase      = NkRegistry.MustBegin("watchbillWorkerPhase", 98).End()
	MembWatchbillPresenceKinds      = NkRegistry.MustBegin("watchbillWorkerKinds", 99).End()
	MembWatchbillPresenceQueues     = NkRegistry.MustBegin("watchbillWorkerQueues", 100).End()
	MembWatchbillPresenceMaxWorkers = NkRegistry.MustBegin("watchbillWorkerMaxWorkers", 101).End()

	// llm calls (ADR-0254 §SD4) — one boxer.facts row per completion the
	// host's model service answered or refused: who asked, why, what it
	// cost, how it ended. Append-only; bodies are not here (a second kind
	// of its own, when kept). Kind label on the symbol section as the other
	// kinds; the call id gets a membership of its own so a scan can filter
	// on it; counts are u32/u64 units, flags bools.
	MembKindLlmCall            = NkRegistry.MustBegin("runtimeKindLlmCall", 102).End()
	MembLlmCallId              = NkRegistry.MustBegin("llmCallId", 103).End()
	MembLlmCallPurpose         = NkRegistry.MustBegin("llmCallPurpose", 106).End()
	MembLlmCallSensitivity     = NkRegistry.MustBegin("llmCallSensitivity", 107).End()
	MembLlmCallModel           = NkRegistry.MustBegin("llmCallModel", 108).End()
	MembLlmCallEndpointHost    = NkRegistry.MustBegin("llmCallEndpointHost", 109).End()
	MembLlmCallMessages        = NkRegistry.MustBegin("llmCallMessages", 110).End()
	MembLlmCallTools           = NkRegistry.MustBegin("llmCallTools", 111).End()
	MembLlmCallPromptBytes     = NkRegistry.MustBegin("llmCallPromptBytes", 112).End()
	MembLlmCallCompletionBytes = NkRegistry.MustBegin("llmCallCompletionBytes", 113).End()
	MembLlmCallInputTokens     = NkRegistry.MustBegin("llmCallInputTokens", 114).End()
	MembLlmCallOutputTokens    = NkRegistry.MustBegin("llmCallOutputTokens", 115).End()
	MembLlmCallToolCalls       = NkRegistry.MustBegin("llmCallToolCalls", 116).End()
	MembLlmCallFinishReason    = NkRegistry.MustBegin("llmCallFinishReason", 117).End()
	MembLlmCallElapsedMs       = NkRegistry.MustBegin("llmCallElapsedMs", 118).End()
	MembLlmCallIncomplete      = NkRegistry.MustBegin("llmCallIncomplete", 119).End()
	MembLlmCallRefused         = NkRegistry.MustBegin("llmCallRefused", 120).End()
	MembLlmCallError           = NkRegistry.MustBegin("llmCallError", 121).End()

	// The vizeval scorecard and judgement memberships (ADR-0266, withdrawn)
	// were retired with the harness (ADR-0289 §SD6); their
	// ordinals (122-149, 243) stay unused.

	// retained model conversations (ADR-0264) — the llmCall row gains the
	// conversation it belongs to, the call it continues, where its kept
	// messages start and the hash over its history; the text is a kind of
	// its own, one boxer.facts row per message, apart from the counts so it
	// can be ditched without touching them (§SD6). Content and reasoning
	// are text; the reply's tool calls and the image digests string arrays.
	MembLlmCallParent         = NkRegistry.MustBegin("llmCallParent", 151).End()
	MembLlmCallRetainedFrom   = NkRegistry.MustBegin("llmCallRetainedFrom", 152).End()
	MembLlmCallHistoryHash    = NkRegistry.MustBegin("llmCallHistoryHash", 153).End()
	MembKindLlmMessage        = NkRegistry.MustBegin("runtimeKindLlmMessage", 154).End()
	MembLlmMessageCallId      = NkRegistry.MustBegin("llmMessageCallId", 155).End()
	MembLlmMessageSensitivity = NkRegistry.MustBegin("llmMessageSensitivity", 158).End()
	MembLlmMessageOrdinal     = NkRegistry.MustBegin("llmMessageOrdinal", 159).End()
	MembLlmMessageRole        = NkRegistry.MustBegin("llmMessageRole", 160).End()
	MembLlmMessageContent     = NkRegistry.MustBegin("llmMessageContent", 161).End()
	MembLlmMessageReasoning   = NkRegistry.MustBegin("llmMessageReasoning", 162).End()
	MembLlmMessageToolCallId  = NkRegistry.MustBegin("llmMessageToolCallId", 163).End()
	MembLlmMessageToolCalls   = NkRegistry.MustBegin("llmMessageToolCalls", 164).End()
	MembLlmMessageImages      = NkRegistry.MustBegin("llmMessageImages", 165).End()
	// A retained call's declared omission (ADR-0264 §SD3): the range of the
	// logical conversation the request left out, so the model saw a window
	// and the kept rows still continue the conversation.
	MembLlmCallOmitFrom = NkRegistry.MustBegin("llmCallOmitFrom", 166).End()
	MembLlmCallOmitTo   = NkRegistry.MustBegin("llmCallOmitTo", 167).End()
	// The action record of the app operations contract (ADR-0269 §SD9):
	// one row per dispatcher decision and one at a call's final phase.
	MembKindAgentAction       = NkRegistry.MustBegin("runtimeKindAgentAction", 168).End()
	MembAgentActionInstance   = NkRegistry.MustBegin("agentActionInstance", 175).End()
	MembAgentActionApp        = NkRegistry.MustBegin("agentActionApp", 176).End()
	MembAgentActionOperation  = NkRegistry.MustBegin("agentActionOperation", 177).End()
	MembAgentActionEffect     = NkRegistry.MustBegin("agentActionEffect", 178).End()
	MembAgentActionArgsDigest = NkRegistry.MustBegin("agentActionArgsDigest", 179).End()
	MembAgentActionDecision   = NkRegistry.MustBegin("agentActionDecision", 180).End()
	MembAgentActionPhase      = NkRegistry.MustBegin("agentActionPhase", 181).End()
	MembAgentActionReason     = NkRegistry.MustBegin("agentActionReason", 182).End()
	MembAgentActionBudgetLeft = NkRegistry.MustBegin("agentActionBudgetLeft", 183).End()
	MembAgentActionTest       = NkRegistry.MustBegin("agentActionTest", 184).End()
	MembAgentActionTainted    = NkRegistry.MustBegin("agentActionTainted", 185).End()
	MembAgentActionConfined   = NkRegistry.MustBegin("agentActionConfined", 186).End()
	// The audit trail (ADR-0277). The context components every trail row
	// composes: which conversation, turn and round a row belongs to; which
	// task, at which epoch, through which dispatcher call; and which model
	// call's reply asked for it. Run, app and window are the Origin
	// component, on MembRuntimeRun, MembRuntimeApp and MembLifecycleTileKey.
	// Identifiers minted per event ride the string section, not the
	// dictionary-encoded symbol section (§SD9).
	//
	// The per-kind spellings these replace — the llmCall and llmMessage app,
	// instance and conversation, the agentAction task, conversation, actor
	// and call ids — were retired with the rows that carried them; their
	// ordinals (104, 105, 150, 156, 157, 169-174) stay unused.
	MembTrailConversation   = NkRegistry.MustBegin("trailConversation", 187).End()
	MembTrailTurn           = NkRegistry.MustBegin("trailTurn", 188).End()
	MembTrailRound          = NkRegistry.MustBegin("trailRound", 189).End()
	MembTrailTask           = NkRegistry.MustBegin("trailTask", 190).End()
	MembTrailTaskEpoch      = NkRegistry.MustBegin("trailTaskEpoch", 191).End()
	MembTrailCall           = NkRegistry.MustBegin("trailCall", 192).End()
	MembTrailCauseModelCall = NkRegistry.MustBegin("trailCauseModelCall", 193).End()
	MembTrailCauseToolCall  = NkRegistry.MustBegin("trailCauseToolCall", 194).End()
	MembTrailCauseToolIndex = NkRegistry.MustBegin("trailCauseToolIndex", 195).End()
	// What the trail adds to the model call and its messages: the retention
	// verdict, the provider's own id and model name, a digest of the tools
	// offered and the token ceiling asked for; per message its size, a
	// digest of its content and the tool calls it issued.
	MembLlmCallRetention      = NkRegistry.MustBegin("llmCallRetention", 196).End()
	MembLlmCallProviderId     = NkRegistry.MustBegin("llmCallProviderId", 197).End()
	MembLlmCallReportedModel  = NkRegistry.MustBegin("llmCallReportedModel", 198).End()
	MembLlmCallToolsDigest    = NkRegistry.MustBegin("llmCallToolsDigest", 199).End()
	MembLlmCallMaxTokens      = NkRegistry.MustBegin("llmCallMaxTokens", 200).End()
	MembLlmMessageBytes       = NkRegistry.MustBegin("llmMessageBytes", 201).End()
	MembLlmMessageDigest      = NkRegistry.MustBegin("llmMessageDigest", 202).End()
	MembLlmMessageToolCallIds = NkRegistry.MustBegin("llmMessageToolCallIds", 203).End()
	MembLlmMessageToolNames   = NkRegistry.MustBegin("llmMessageToolNames", 204).End()
	// The coordinator's key for an agent's call (§SD6), and the grant
	// events: what was asked of the person, what they decided, and how a
	// task ended (§SD2).
	MembAgentActionKey         = NkRegistry.MustBegin("agentActionKey", 205).End()
	MembKindAgentGrant         = NkRegistry.MustBegin("runtimeKindAgentGrant", 206).End()
	MembAgentGrantEvent        = NkRegistry.MustBegin("agentGrantEvent", 207).End()
	MembAgentGrantPlan         = NkRegistry.MustBegin("agentGrantPlan", 208).End()
	MembAgentGrantPlanDigest   = NkRegistry.MustBegin("agentGrantPlanDigest", 209).End()
	MembAgentGrantEntries      = NkRegistry.MustBegin("agentGrantEntries", 210).End()
	MembAgentGrantLaunches     = NkRegistry.MustBegin("agentGrantLaunches", 211).End()
	MembAgentGrantDestinations = NkRegistry.MustBegin("agentGrantDestinations", 212).End()
	MembAgentGrantCallsBudget  = NkRegistry.MustBegin("agentGrantCallsBudget", 213).End()
	MembAgentGrantDeadlineMs   = NkRegistry.MustBegin("agentGrantDeadlineMs", 214).End()
	MembAgentGrantDecidedBy    = NkRegistry.MustBegin("agentGrantDecidedBy", 215).End()
	MembAgentGrantReason       = NkRegistry.MustBegin("agentGrantReason", 216).End()
	// The egress fetch record (ADR-0262 §SD5) as a trail row.
	MembKindHttpFetch        = NkRegistry.MustBegin("runtimeKindHttpFetch", 217).End()
	MembHttpFetchDestination = NkRegistry.MustBegin("httpFetchDestination", 218).End()
	MembHttpFetchPurpose     = NkRegistry.MustBegin("httpFetchPurpose", 219).End()
	MembHttpFetchSensitivity = NkRegistry.MustBegin("httpFetchSensitivity", 220).End()
	MembHttpFetchMethod      = NkRegistry.MustBegin("httpFetchMethod", 221).End()
	MembHttpFetchUrl         = NkRegistry.MustBegin("httpFetchUrl", 222).End()
	MembHttpFetchStatus      = NkRegistry.MustBegin("httpFetchStatus", 223).End()
	MembHttpFetchBytes       = NkRegistry.MustBegin("httpFetchBytes", 224).End()
	MembHttpFetchElapsedMs   = NkRegistry.MustBegin("httpFetchElapsedMs", 225).End()
	MembHttpFetchRefused     = NkRegistry.MustBegin("httpFetchRefused", 226).End()
	MembHttpFetchError       = NkRegistry.MustBegin("httpFetchError", 227).End()
	// The build a run executed: a digest of the running executable (§SD8).
	MembRunBuildId = NkRegistry.MustBegin("runtimeRunBuildId", 228).End()
	// The capture record (ADR-0281 §SD6): one row per window capture, the
	// policy enforcement point's decision and what it handed out.
	MembKindAgentCapture        = NkRegistry.MustBegin("runtimeKindAgentCapture", 229).End()
	MembAgentCaptureFormat      = NkRegistry.MustBegin("agentCaptureFormat", 230).End()
	MembAgentCaptureWindows     = NkRegistry.MustBegin("agentCaptureWindows", 231).End()
	MembAgentCaptureDecision    = NkRegistry.MustBegin("agentCaptureDecision", 232).End()
	MembAgentCapturePolicy      = NkRegistry.MustBegin("agentCapturePolicy", 233).End()
	MembAgentCaptureObligations = NkRegistry.MustBegin("agentCaptureObligations", 234).End()
	MembAgentCaptureSpansDigest = NkRegistry.MustBegin("agentCaptureSpansDigest", 235).End()
	MembAgentCaptureDigest      = NkRegistry.MustBegin("agentCaptureDigest", 236).End()
	MembAgentCaptureBytes       = NkRegistry.MustBegin("agentCaptureBytes", 237).End()
	MembAgentCapturePhase       = NkRegistry.MustBegin("agentCapturePhase", 238).End()
	MembAgentCaptureReason      = NkRegistry.MustBegin("agentCaptureReason", 239).End()
	MembAgentCaptureConfined    = NkRegistry.MustBegin("agentCaptureConfined", 240).End()
	// What the person was shown of an agent's call: the model's one-line
	// title and its stated reason, bounded, kept in every retention mode as
	// the grant's plan is.
	MembAgentActionCallTitle  = NkRegistry.MustBegin("agentActionCallTitle", 241).End()
	MembAgentActionCallReason = NkRegistry.MustBegin("agentActionCallReason", 242).End()
	// The disclosure record (ADR-0287 §SD6): one row per view of a
	// screenshot's pixels a coordinator's model asked for — shown, declined
	// or refused — and what decided it.
	MembKindAgentDisclosure       = NkRegistry.MustBegin("runtimeKindAgentDisclosure", 244).End()
	MembAgentDisclosureImage      = NkRegistry.MustBegin("agentDisclosureImage", 245).End()
	MembAgentDisclosureDigest     = NkRegistry.MustBegin("agentDisclosureDigest", 246).End()
	MembAgentDisclosureRootDigest = NkRegistry.MustBegin("agentDisclosureRootDigest", 247).End()
	MembAgentDisclosureSource     = NkRegistry.MustBegin("agentDisclosureSource", 248).End()
	MembAgentDisclosureWidth      = NkRegistry.MustBegin("agentDisclosureWidth", 249).End()
	MembAgentDisclosureHeight     = NkRegistry.MustBegin("agentDisclosureHeight", 250).End()
	MembAgentDisclosureBytes      = NkRegistry.MustBegin("agentDisclosureBytes", 251).End()
	MembAgentDisclosureLevel      = NkRegistry.MustBegin("agentDisclosureLevel", 252).End()
	MembAgentDisclosureLocalOnly  = NkRegistry.MustBegin("agentDisclosureLocalOnly", 253).End()
	MembAgentDisclosureDecision   = NkRegistry.MustBegin("agentDisclosureDecision", 254).End()
	MembAgentDisclosureDecidedBy  = NkRegistry.MustBegin("agentDisclosureDecidedBy", 255).End()
	MembAgentDisclosureEndpoint   = NkRegistry.MustBegin("agentDisclosureEndpoint", 256).End()
	MembAgentDisclosureReason     = NkRegistry.MustBegin("agentDisclosureReason", 257).End()
	// The ad-hoc bundle record (ADR-0288 §SD5): one row per
	// bundle operation and outcome, with the call context the dispatcher
	// attested and digests of what was stored.
	MembKindAdhocDataset           = NkRegistry.MustBegin("runtimeKindAdhocDataset", 258).End()
	MembAdhocDatasetOperation      = NkRegistry.MustBegin("adhocDatasetOperation", 259).End()
	MembAdhocDatasetOutcome        = NkRegistry.MustBegin("adhocDatasetOutcome", 260).End()
	MembAdhocDatasetReason         = NkRegistry.MustBegin("adhocDatasetReason", 261).End()
	MembAdhocDatasetBundle         = NkRegistry.MustBegin("adhocDatasetBundle", 262).End()
	MembAdhocDatasetRevision       = NkRegistry.MustBegin("adhocDatasetRevision", 263).End()
	MembAdhocDatasetOwnerApp       = NkRegistry.MustBegin("adhocDatasetOwnerApp", 264).End()
	MembAdhocDatasetOwnerInstance  = NkRegistry.MustBegin("adhocDatasetOwnerInstance", 265).End()
	MembAdhocDatasetLocalNames     = NkRegistry.MustBegin("adhocDatasetLocalNames", 266).End()
	MembAdhocDatasetAliases        = NkRegistry.MustBegin("adhocDatasetAliases", 267).End()
	MembAdhocDatasetHandles        = NkRegistry.MustBegin("adhocDatasetHandles", 268).End()
	MembAdhocDatasetRows           = NkRegistry.MustBegin("adhocDatasetRows", 269).End()
	MembAdhocDatasetBytes          = NkRegistry.MustBegin("adhocDatasetBytes", 270).End()
	MembAdhocDatasetStreamDigests  = NkRegistry.MustBegin("adhocDatasetStreamDigests", 271).End()
	MembAdhocDatasetDocumentDigest = NkRegistry.MustBegin("adhocDatasetDocumentDigest", 272).End()
	MembAdhocDatasetAttested       = NkRegistry.MustBegin("adhocDatasetAttested", 273).End()
	MembAdhocDatasetInFlight       = NkRegistry.MustBegin("adhocDatasetInFlight", 274).End()
	MembAdhocDatasetDocument       = NkRegistry.MustBegin("adhocDatasetDocument", 275).End()
	MembAdhocDatasetSourceSql      = NkRegistry.MustBegin("adhocDatasetSourceSql", 276).End()
	MembAdhocDatasetInputHandles   = NkRegistry.MustBegin("adhocDatasetInputHandles", 277).End()
	MembAdhocDatasetInputAliases   = NkRegistry.MustBegin("adhocDatasetInputAliases", 278).End()
	MembAdhocDatasetInputDigests   = NkRegistry.MustBegin("adhocDatasetInputDigests", 279).End()
	MembAdhocDatasetColumnDatasets = NkRegistry.MustBegin("adhocDatasetColumnDatasets", 280).End()
	MembAdhocDatasetColumnNames    = NkRegistry.MustBegin("adhocDatasetColumnNames", 281).End()
	MembAdhocDatasetColumnTypes    = NkRegistry.MustBegin("adhocDatasetColumnTypes", 282).End()
	MembAdhocDatasetColumnNulls    = NkRegistry.MustBegin("adhocDatasetColumnNulls", 283).End()
	// 284, 285 and 287 were a column's minimum, maximum and sample: values
	// of sealed data, which the trail does not keep (ADR-0288
	// §SD5). Retired before they were ever pushed; never reuse them.
	MembAdhocDatasetColumnDistinct = NkRegistry.MustBegin("adhocDatasetColumnDistinct", 286).End()
	MembAgentActionConsent         = NkRegistry.MustBegin("agentActionConsent", 288).End()
	// The request a grant event answers, so what was asked joins what was
	// decided (ADR-0277 §SD2).
	MembAgentGrantRequest = NkRegistry.MustBegin("agentGrantRequest", 289).End()
	// The audit event (ADR-0296 §SD1): a consumer's own vocabulary as
	// values on one generic component — domain and action, outcome, the
	// principal and who vouched for it, the subject, a retention class,
	// typed references and bounded attributes as parallel lists.
	MembKindAuditEvent        = NkRegistry.MustBegin("runtimeKindAuditEvent", 290).End()
	MembAuditEventDomain      = NkRegistry.MustBegin("auditEventDomain", 291).End()
	MembAuditEventAction      = NkRegistry.MustBegin("auditEventAction", 292).End()
	MembAuditEventOutcome     = NkRegistry.MustBegin("auditEventOutcome", 293).End()
	MembAuditEventPrincipal   = NkRegistry.MustBegin("auditEventPrincipal", 294).End()
	MembAuditEventPrincipalBy = NkRegistry.MustBegin("auditEventPrincipalBy", 295).End()
	MembAuditEventPurpose     = NkRegistry.MustBegin("auditEventPurpose", 296).End()
	MembAuditEventNode        = NkRegistry.MustBegin("auditEventNode", 297).End()
	MembAuditEventSubject     = NkRegistry.MustBegin("auditEventSubject", 298).End()
	MembAuditEventRetention   = NkRegistry.MustBegin("auditEventRetention", 299).End()
	MembAuditEventRefTypes    = NkRegistry.MustBegin("auditEventRefTypes", 300).End()
	MembAuditEventRefValues   = NkRegistry.MustBegin("auditEventRefValues", 301).End()
	MembAuditEventAttrKeys    = NkRegistry.MustBegin("auditEventAttrKeys", 302).End()
	MembAuditEventAttrValues  = NkRegistry.MustBegin("auditEventAttrValues", 303).End()
	// What the model call adds for metering and admission (ADR-0300 §SD2,
	// §SD5): the cached and reasoning parts of its tokens as the provider
	// reports them, how the rules admitted it, the rule that decided, and
	// how long it waited in the queue.
	MembLlmCallCachedInputTokens = NkRegistry.MustBegin("llmCallCachedInputTokens", 304).End()
	MembLlmCallReasoningTokens   = NkRegistry.MustBegin("llmCallReasoningTokens", 305).End()
	MembLlmCallAdmission         = NkRegistry.MustBegin("llmCallAdmission", 306).End()
	MembLlmCallAdmissionRule     = NkRegistry.MustBegin("llmCallAdmissionRule", 307).End()
	MembLlmCallQueuedMs          = NkRegistry.MustBegin("llmCallQueuedMs", 308).End()

	// agent run journal (ADR-0308 §SD1) — the run row and its entries on
	// the store-owned agentrun tables, one membership per attribute as the
	// watchbill tables have, so a section is one attribute. The owner app
	// reuses MembRuntimeApp; the label is ADR-0311's (level, tier, two
	// marks) and the chain fields ADR-0314's.
	MembAgentrunCell               = NkRegistry.MustBegin("agentrunCell", 309).End()
	MembAgentrunConversation       = NkRegistry.MustBegin("agentrunConversation", 310).End()
	MembAgentrunCoordinator        = NkRegistry.MustBegin("agentrunCoordinator", 311).End()
	MembAgentrunState              = NkRegistry.MustBegin("agentrunState", 312).End()
	MembAgentrunFingerprint        = NkRegistry.MustBegin("agentrunFingerprint", 313).End()
	MembAgentrunBuild              = NkRegistry.MustBegin("agentrunBuild", 314).End()
	MembAgentrunProfile            = NkRegistry.MustBegin("agentrunProfile", 315).End()
	MembAgentrunSettings           = NkRegistry.MustBegin("agentrunSettings", 316).End()
	MembAgentrunLabelLevel         = NkRegistry.MustBegin("agentrunLabelLevel", 317).End()
	MembAgentrunLabelTier          = NkRegistry.MustBegin("agentrunLabelTier", 318).End()
	MembAgentrunLabelExposure      = NkRegistry.MustBegin("agentrunLabelExposure", 319).End()
	MembAgentrunLabelOrigin        = NkRegistry.MustBegin("agentrunLabelOrigin", 320).End()
	MembAgentrunCreated            = NkRegistry.MustBegin("agentrunCreated", 321).End()
	MembAgentrunLastOrdinal        = NkRegistry.MustBegin("agentrunLastOrdinal", 322).End()
	MembAgentrunClosed             = NkRegistry.MustBegin("agentrunClosed", 323).End()
	MembAgentrunDigest             = NkRegistry.MustBegin("agentrunDigest", 324).End()
	MembAgentrunDeletedBy          = NkRegistry.MustBegin("agentrunDeletedBy", 325).End()
	MembAgentrunDeletedAt          = NkRegistry.MustBegin("agentrunDeletedAt", 326).End()
	MembAgentrunEntryOrdinal       = NkRegistry.MustBegin("agentrunEntryOrdinal", 327).End()
	MembAgentrunEntryAt            = NkRegistry.MustBegin("agentrunEntryAt", 328).End()
	MembAgentrunEntryKind          = NkRegistry.MustBegin("agentrunEntryKind", 329).End()
	MembAgentrunEntryKey           = NkRegistry.MustBegin("agentrunEntryKey", 330).End()
	MembAgentrunEntryRole          = NkRegistry.MustBegin("agentrunEntryRole", 331).End()
	MembAgentrunEntryBody          = NkRegistry.MustBegin("agentrunEntryBody", 332).End()
	MembAgentrunEntryCalls         = NkRegistry.MustBegin("agentrunEntryCalls", 333).End()
	MembAgentrunEntryName          = NkRegistry.MustBegin("agentrunEntryName", 334).End()
	MembAgentrunEntryBook          = NkRegistry.MustBegin("agentrunEntryBook", 335).End()
	MembAgentrunEntryForm          = NkRegistry.MustBegin("agentrunEntryForm", 336).End()
	MembAgentrunEntryTarget        = NkRegistry.MustBegin("agentrunEntryTarget", 337).End()
	MembAgentrunEntryFrom          = NkRegistry.MustBegin("agentrunEntryFrom", 338).End()
	MembAgentrunEntryEffect        = NkRegistry.MustBegin("agentrunEntryEffect", 339).End()
	MembAgentrunEntryTurn          = NkRegistry.MustBegin("agentrunEntryTurn", 340).End()
	MembAgentrunEntryLabelLevel    = NkRegistry.MustBegin("agentrunEntryLabelLevel", 341).End()
	MembAgentrunEntryLabelTier     = NkRegistry.MustBegin("agentrunEntryLabelTier", 342).End()
	MembAgentrunEntryLabelExposure = NkRegistry.MustBegin("agentrunEntryLabelExposure", 343).End()
	MembAgentrunEntryLabelOrigin   = NkRegistry.MustBegin("agentrunEntryLabelOrigin", 344).End()
	MembAgentrunEntryWriterRun     = NkRegistry.MustBegin("agentrunEntryWriterRun", 345).End()
	MembAgentrunEntryWriterTurn    = NkRegistry.MustBegin("agentrunEntryWriterTurn", 346).End()
	MembAgentrunEntryWriterOrdinal = NkRegistry.MustBegin("agentrunEntryWriterOrdinal", 347).End()
	MembAgentrunEntryPrev          = NkRegistry.MustBegin("agentrunEntryPrev", 348).End()
	MembAgentrunEntryDigest        = NkRegistry.MustBegin("agentrunEntryDigest", 349).End()
	MembAgentrunEntryKeyId         = NkRegistry.MustBegin("agentrunEntryKeyId", 350).End()
	MembAgentrunEntryParent        = NkRegistry.MustBegin("agentrunEntryParent", 351).End()
	MembAgentrunEntryAttachments   = NkRegistry.MustBegin("agentrunEntryAttachments", 352).End()
	// The chain commits to body digests, not bodies, so a tombstone keeps
	// it verifying (ADR-0308 §SD8); the run row carries the chain head and
	// a write version so latest-wins needs no clock.
	MembAgentrunEntryBodyDigest  = NkRegistry.MustBegin("agentrunEntryBodyDigest", 353).End()
	MembAgentrunEntryCallsDigest = NkRegistry.MustBegin("agentrunEntryCallsDigest", 354).End()
	MembAgentrunHead             = NkRegistry.MustBegin("agentrunHead", 355).End()
	MembAgentrunVersion          = NkRegistry.MustBegin("agentrunVersion", 356).End()

	// What the model call adds for the harness (ADR-0310 §SD4) and the
	// exits (ADR-0312 §SD3): the profile and route it ran under, the tier
	// the wall saw, and the key of the approval an exit above the
	// clearance went under.
	MembLlmCallProfile  = NkRegistry.MustBegin("llmCallProfile", 357).End()
	MembLlmCallRoute    = NkRegistry.MustBegin("llmCallRoute", 358).End()
	MembLlmCallTier     = NkRegistry.MustBegin("llmCallTier", 359).End()
	MembLlmCallApproval = NkRegistry.MustBegin("llmCallApproval", 360).End()

	// The run row's writer lease (ADR-0319 §SD7): the run that holds the
	// run, its process, and the lease epoch a takeover bumps. In the room
	// 361.. left below the vault's ids; the revision role took no id.
	MembAgentrunHolder    = NkRegistry.MustBegin("agentrunHolder", 361).End()
	MembAgentrunHolderPid = NkRegistry.MustBegin("agentrunHolderPid", 362).End()
	MembAgentrunEpoch     = NkRegistry.MustBegin("agentrunEpoch", 363).End()

	// The vault table (ADR-0320 §SD1): the fields that could be personal,
	// keyed like the entry table, with the opening the chain's
	// commitments open under. Ids from 370 leave room under 361 for the
	// revision role plan002 A1 adds on the entry table.
	MembAgentrunBodyOrdinal = NkRegistry.MustBegin("agentrunBodyOrdinal", 370).End()
	MembAgentrunBodyOpening = NkRegistry.MustBegin("agentrunBodyOpening", 371).End()
	MembAgentrunBodyText    = NkRegistry.MustBegin("agentrunBodyText", 372).End()
	MembAgentrunBodyCalls   = NkRegistry.MustBegin("agentrunBodyCalls", 373).End()

	// The journal's records as components (ADR-0325 §SD1). Ids from 380.
	// The ledger entry's identity and vault commitment, and its attachment references (ADR-0325 §SD1, §SD3, §SD5).
	MembAgentrunEntryId                   = NkRegistry.MustBegin("agentrunEntryId", 380).End()
	MembAgentrunEntryVaultCommitment      = NkRegistry.MustBegin("agentrunEntryVaultCommitment", 381).End()
	MembAgentrunEntryAttachmentMediaTypes = NkRegistry.MustBegin("agentrunEntryAttachmentMediaTypes", 382).End()
	MembAgentrunEntryAttachmentDigests    = NkRegistry.MustBegin("agentrunEntryAttachmentDigests", 383).End()
	// Request metadata (ledger).
	MembAgentrunRequestDigest   = NkRegistry.MustBegin("agentrunRequestDigest", 384).End()
	MembAgentrunRequestMessages = NkRegistry.MustBegin("agentrunRequestMessages", 385).End()
	MembAgentrunRequestTools    = NkRegistry.MustBegin("agentrunRequestTools", 386).End()
	MembAgentrunRequestRound    = NkRegistry.MustBegin("agentrunRequestRound", 387).End()
	MembAgentrunRequestLabel    = NkRegistry.MustBegin("agentrunRequestLabel", 388).End()
	// Reply metadata (ledger).
	MembAgentrunReplyCallId       = NkRegistry.MustBegin("agentrunReplyCallId", 389).End()
	MembAgentrunReplyFinishReason = NkRegistry.MustBegin("agentrunReplyFinishReason", 390).End()
	MembAgentrunReplyInputTokens  = NkRegistry.MustBegin("agentrunReplyInputTokens", 391).End()
	MembAgentrunReplyOutputTokens = NkRegistry.MustBegin("agentrunReplyOutputTokens", 392).End()
	// A summariser's compaction intent (ledger).
	MembAgentrunCompactCut  = NkRegistry.MustBegin("agentrunCompactCut", 393).End()
	MembAgentrunCompactFrom = NkRegistry.MustBegin("agentrunCompactFrom", 394).End()
	MembAgentrunCompactSpan = NkRegistry.MustBegin("agentrunCompactSpan", 395).End()
	// An approval's decision and approver (ledger).
	MembAgentrunApprovalChannel  = NkRegistry.MustBegin("agentrunApprovalChannel", 396).End()
	MembAgentrunApprovalEdge     = NkRegistry.MustBegin("agentrunApprovalEdge", 397).End()
	MembAgentrunApprovalTier     = NkRegistry.MustBegin("agentrunApprovalTier", 398).End()
	MembAgentrunApprovalPath     = NkRegistry.MustBegin("agentrunApprovalPath", 399).End()
	MembAgentrunApprovalApprover = NkRegistry.MustBegin("agentrunApprovalApprover", 400).End()
	MembAgentrunApprovalAt       = NkRegistry.MustBegin("agentrunApprovalAt", 401).End()
	// A head record (ledger).
	MembAgentrunHeadOrdinal   = NkRegistry.MustBegin("agentrunHeadOrdinal", 402).End()
	MembAgentrunHeadDigest    = NkRegistry.MustBegin("agentrunHeadDigest", 403).End()
	MembAgentrunHeadReceiptId = NkRegistry.MustBegin("agentrunHeadReceiptId", 404).End()
	MembAgentrunHeadReceiptAt = NkRegistry.MustBegin("agentrunHeadReceiptAt", 405).End()
	MembAgentrunHeadCadence   = NkRegistry.MustBegin("agentrunHeadCadence", 406).End()
	MembAgentrunHeadDurable   = NkRegistry.MustBegin("agentrunHeadDurable", 407).End()
	// A profile entry, a turn's end and a tool catalog (ledger).
	MembAgentrunProfileFingerprint = NkRegistry.MustBegin("agentrunProfileFingerprint", 408).End()
	MembAgentrunTurnState          = NkRegistry.MustBegin("agentrunTurnState", 409).End()
	MembAgentrunTurnReason         = NkRegistry.MustBegin("agentrunTurnReason", 410).End()
	MembAgentrunToolsNames         = NkRegistry.MustBegin("agentrunToolsNames", 411).End()
	// Tool-call arguments kept as text when they do not parse (vault).
	MembAgentrunBodyArgumentsText = NkRegistry.MustBegin("agentrunBodyArgumentsText", 412).End()
	// An endorsement (vault: it names content by digest, ADR-0320 §SD6).
	MembAgentrunEndorseDigest   = NkRegistry.MustBegin("agentrunEndorseDigest", 413).End()
	MembAgentrunEndorseEpoch    = NkRegistry.MustBegin("agentrunEndorseEpoch", 414).End()
	MembAgentrunEndorseClasses  = NkRegistry.MustBegin("agentrunEndorseClasses", 415).End()
	MembAgentrunEndorsePrevious = NkRegistry.MustBegin("agentrunEndorsePrevious", 416).End()
	MembAgentrunEndorseDiff     = NkRegistry.MustBegin("agentrunEndorseDiff", 417).End()
	// A grant's task and terms (vault).
	MembAgentrunGrantTask         = NkRegistry.MustBegin("agentrunGrantTask", 418).End()
	MembAgentrunGrantHandle       = NkRegistry.MustBegin("agentrunGrantHandle", 419).End()
	MembAgentrunGrantHasTerms     = NkRegistry.MustBegin("agentrunGrantHasTerms", 420).End()
	MembAgentrunGrantCallsBudget  = NkRegistry.MustBegin("agentrunGrantCallsBudget", 421).End()
	MembAgentrunGrantCallsUsed    = NkRegistry.MustBegin("agentrunGrantCallsUsed", 422).End()
	MembAgentrunGrantDeadline     = NkRegistry.MustBegin("agentrunGrantDeadline", 423).End()
	MembAgentrunGrantDestinations = NkRegistry.MustBegin("agentrunGrantDestinations", 424).End()
	MembAgentrunGrantUnattended   = NkRegistry.MustBegin("agentrunGrantUnattended", 425).End()
	// An exit's question and its answer (vault).
	MembAgentrunQuestionText        = NkRegistry.MustBegin("agentrunQuestionText", 426).End()
	MembAgentrunQuestionSink        = NkRegistry.MustBegin("agentrunQuestionSink", 427).End()
	MembAgentrunQuestionTier        = NkRegistry.MustBegin("agentrunQuestionTier", 428).End()
	MembAgentrunQuestionPath        = NkRegistry.MustBegin("agentrunQuestionPath", 429).End()
	MembAgentrunAnswerSink          = NkRegistry.MustBegin("agentrunAnswerSink", 430).End()
	MembAgentrunAnswerTier          = NkRegistry.MustBegin("agentrunAnswerTier", 431).End()
	MembAgentrunAnswerApproved      = NkRegistry.MustBegin("agentrunAnswerApproved", 432).End()
	MembAgentrunAnswerJustification = NkRegistry.MustBegin("agentrunAnswerJustification", 433).End()
	// An approval's justification and request digest (vault).
	MembAgentrunApprovalJustification = NkRegistry.MustBegin("agentrunApprovalJustification", 434).End()
	MembAgentrunApprovalDigest        = NkRegistry.MustBegin("agentrunApprovalDigest", 435).End()
	// A reply's reasoning (vault; ADR-0426 (proposed) §SD1).
	MembAgentrunReasoningText = NkRegistry.MustBegin("agentrunReasoningText", 634).End()
	// A copy record (vault: it names content by digest).
	MembAgentrunCopyDigest    = NkRegistry.MustBegin("agentrunCopyDigest", 436).End()
	MembAgentrunCopyLevel     = NkRegistry.MustBegin("agentrunCopyLevel", 437).End()
	MembAgentrunCopyTier      = NkRegistry.MustBegin("agentrunCopyTier", 438).End()
	MembAgentrunCopySource    = NkRegistry.MustBegin("agentrunCopySource", 439).End()
	MembAgentrunCopyHandle    = NkRegistry.MustBegin("agentrunCopyHandle", 440).End()
	MembAgentrunCopyPlaintext = NkRegistry.MustBegin("agentrunCopyPlaintext", 441).End()
	MembAgentrunCopyRecorded  = NkRegistry.MustBegin("agentrunCopyRecorded", 442).End()
	MembAgentrunCopyApproval  = NkRegistry.MustBegin("agentrunCopyApproval", 443).End()
	MembAgentrunCopyRaw       = NkRegistry.MustBegin("agentrunCopyRaw", 444).End()
	MembAgentrunCopyRefused   = NkRegistry.MustBegin("agentrunCopyRefused", 445).End()
	MembAgentrunCopyReason    = NkRegistry.MustBegin("agentrunCopyReason", 446).End()
	MembAgentrunCopyBytes     = NkRegistry.MustBegin("agentrunCopyBytes", 447).End()
	// A verdict (ledger; ADR-0340 §SD4).
	MembAgentrunVerdictForm     = NkRegistry.MustBegin("agentrunVerdictForm", 511).End()
	MembAgentrunVerdictOutcome  = NkRegistry.MustBegin("agentrunVerdictOutcome", 512).End()
	MembAgentrunVerdictRestsOn  = NkRegistry.MustBegin("agentrunVerdictRestsOn", 513).End()
	MembAgentrunVerdictResult   = NkRegistry.MustBegin("agentrunVerdictResult", 514).End()
	MembAgentrunVerdictDigest   = NkRegistry.MustBegin("agentrunVerdictDigest", 515).End()
	MembAgentrunVerdictSource   = NkRegistry.MustBegin("agentrunVerdictSource", 516).End()
	MembAgentrunVerdictEndpoint = NkRegistry.MustBegin("agentrunVerdictEndpoint", 517).End()
	MembAgentrunVerdictReason   = NkRegistry.MustBegin("agentrunVerdictReason", 518).End()
	// A request's lane and what chose it (ledger; ADR-0410 (proposed) §SD9).
	MembAgentrunRouteLane   = NkRegistry.MustBegin("agentrunRouteLane", 568).End()
	MembAgentrunRouteBy     = NkRegistry.MustBegin("agentrunRouteBy", 569).End()
	MembAgentrunRouteReason = NkRegistry.MustBegin("agentrunRouteReason", 570).End()
	// A sub-run's link to its parent (run row; ADR-0412 (proposed) §SD2).
	MembAgentrunParentRun = NkRegistry.MustBegin("agentrunParentRun", 571).End()
	MembAgentrunParentKey = NkRegistry.MustBegin("agentrunParentKey", 572).End()
	// The evidence profile's components (ADR-0327 §SD2): the
	// chain with its mark and commitments, the written-by component, and
	// the opening on a vault row. The shredded component binds verbatim
	// names and needs no id.
	MembEvidenceKindChain             = NkRegistry.MustBegin("evidenceKindChain", 460).End()
	MembEvidenceChainPrev             = NkRegistry.MustBegin("evidenceChainPrev", 461).End()
	MembEvidenceChainDigest           = NkRegistry.MustBegin("evidenceChainDigest", 462).End()
	MembEvidenceChainScheme           = NkRegistry.MustBegin("evidenceChainScheme", 463).End()
	MembEvidenceChainMark             = NkRegistry.MustBegin("evidenceChainMark", 464).End()
	MembEvidenceChainMarkTarget       = NkRegistry.MustBegin("evidenceChainMarkTarget", 465).End()
	MembEvidenceChainMarkComponent    = NkRegistry.MustBegin("evidenceChainMarkComponent", 466).End()
	MembEvidenceChainHeadDigest       = NkRegistry.MustBegin("evidenceChainHeadDigest", 467).End()
	MembEvidenceChainCommitComponents = NkRegistry.MustBegin("evidenceChainCommitComponents", 468).End()
	MembEvidenceChainCommitments      = NkRegistry.MustBegin("evidenceChainCommitments", 469).End()
	MembEvidenceKindWrittenBy         = NkRegistry.MustBegin("evidenceKindWrittenBy", 470).End()
	MembEvidenceWrittenByRun          = NkRegistry.MustBegin("evidenceWrittenByRun", 471).End()
	MembEvidenceWrittenByApp          = NkRegistry.MustBegin("evidenceWrittenByApp", 472).End()
	MembEvidenceWrittenByInstance     = NkRegistry.MustBegin("evidenceWrittenByInstance", 473).End()
	MembEvidenceWrittenByOriginBy     = NkRegistry.MustBegin("evidenceWrittenByOriginBy", 474).End()
	MembEvidenceWrittenByPrincipal    = NkRegistry.MustBegin("evidenceWrittenByPrincipal", 475).End()
	MembEvidenceWrittenByPrincipalBy  = NkRegistry.MustBegin("evidenceWrittenByPrincipalBy", 476).End()
	MembEvidenceWrittenByPurpose      = NkRegistry.MustBegin("evidenceWrittenByPurpose", 477).End()
	MembEvidenceWrittenByCorrelation  = NkRegistry.MustBegin("evidenceWrittenByCorrelation", 478).End()
	MembEvidenceWrittenByBatch        = NkRegistry.MustBegin("evidenceWrittenByBatch", 479).End()
	MembEvidenceKindOpening           = NkRegistry.MustBegin("evidenceKindOpening", 480).End()
	MembEvidenceOpeningValue          = NkRegistry.MustBegin("evidenceOpeningValue", 481).End()
	// How an audit event's origin was established (ADR-0327
	// §SD6), beside PrincipalBy.
	MembAuditEventOriginBy = NkRegistry.MustBegin("auditEventOriginBy", 482).End()
	// The mechanism that established an audit event's principal, beside
	// PrincipalBy (ADR-0296 Update 2026-10-13).
	MembAuditEventPrincipalVia = NkRegistry.MustBegin("auditEventPrincipalVia", 483).End()
	// The evidence profile's seal component (ADR-0327 §SD5): one
	// row per durable flush of a sealed store, naming the batch's rows.
	MembEvidenceKindSeal       = NkRegistry.MustBegin("evidenceKindSeal", 490).End()
	MembEvidenceSealStream     = NkRegistry.MustBegin("evidenceSealStream", 491).End()
	MembEvidenceSealPrev       = NkRegistry.MustBegin("evidenceSealPrev", 492).End()
	MembEvidenceSealDigest     = NkRegistry.MustBegin("evidenceSealDigest", 493).End()
	MembEvidenceSealScheme     = NkRegistry.MustBegin("evidenceSealScheme", 494).End()
	MembEvidenceSealRowIds     = NkRegistry.MustBegin("evidenceSealRowIds", 495).End()
	MembEvidenceSealRowDigests = NkRegistry.MustBegin("evidenceSealRowDigests", 496).End()
	// The tier the egress wall saw on a fetch (ADR-0312 §SD4), beside the
	// fetch record's other attributes (217–227).
	MembHttpFetchTier = NkRegistry.MustBegin("httpFetchTier", 497).End()
	// The lading publish record (ADR-0341 §SD5): one row per
	// publish into the lading store, written or refused, and why.
	MembKindLadingPublish     = NkRegistry.MustBegin("runtimeKindLadingPublish", 498).End()
	MembLadingPublishTag      = NkRegistry.MustBegin("ladingPublishTag", 499).End()
	MembLadingPublishMount    = NkRegistry.MustBegin("ladingPublishMount", 500).End()
	MembLadingPublishSnapshot = NkRegistry.MustBegin("ladingPublishSnapshot", 501).End()
	MembLadingPublishName     = NkRegistry.MustBegin("ladingPublishName", 502).End()
	MembLadingPublishTtlDays  = NkRegistry.MustBegin("ladingPublishTtlDays", 503).End()
	MembLadingPublishTier     = NkRegistry.MustBegin("ladingPublishTier", 504).End()
	MembLadingPublishConfined = NkRegistry.MustBegin("ladingPublishConfined", 505).End()
	MembLadingPublishDecision = NkRegistry.MustBegin("ladingPublishDecision", 506).End()
	MembLadingPublishReason   = NkRegistry.MustBegin("ladingPublishReason", 507).End()
	MembLadingPublishPaths    = NkRegistry.MustBegin("ladingPublishPaths", 508).End()
	MembLadingPublishDigests  = NkRegistry.MustBegin("ladingPublishDigests", 509).End()
	MembLadingPublishBytes    = NkRegistry.MustBegin("ladingPublishBytes", 510).End()
	// Coverage on the trail (ADR-0343). The build row anchors a
	// coverage meta hash to the binary and its commit (§SD2); the function
	// table resolves a unit id to source (§SD3); a sample is what the
	// sampler's tick found newly covered (§SD4); an agent apply is the set
	// of units one agent command's handler executed (§SD5). Unit sets ride
	// the u32Set section.
	MembKindCoverageBuild           = NkRegistry.MustBegin("runtimeKindCoverageBuild", 519).End()
	MembCoverageBuildMetaHash       = NkRegistry.MustBegin("coverageBuildMetaHash", 520).End()
	MembCoverageBuildMode           = NkRegistry.MustBegin("coverageBuildMode", 521).End()
	MembCoverageBuildGranularity    = NkRegistry.MustBegin("coverageBuildGranularity", 522).End()
	MembCoverageBuildUnits          = NkRegistry.MustBegin("coverageBuildUnits", 523).End()
	MembCoverageBuildStmts          = NkRegistry.MustBegin("coverageBuildStmts", 524).End()
	MembCoverageBuildFuncs          = NkRegistry.MustBegin("coverageBuildFuncs", 525).End()
	MembCoverageBuildPkgs           = NkRegistry.MustBegin("coverageBuildPkgs", 526).End()
	MembCoverageBuildId             = NkRegistry.MustBegin("coverageBuildId", 527).End()
	MembCoverageBuildVcsRevision    = NkRegistry.MustBegin("coverageBuildVcsRevision", 528).End()
	MembCoverageBuildVcsModified    = NkRegistry.MustBegin("coverageBuildVcsModified", 529).End()
	MembKindCoverageFunc            = NkRegistry.MustBegin("runtimeKindCoverageFunc", 530).End()
	MembCoverageFuncMetaHash        = NkRegistry.MustBegin("coverageFuncMetaHash", 531).End()
	MembCoverageFuncPkg             = NkRegistry.MustBegin("coverageFuncPkg", 532).End()
	MembCoverageFuncName            = NkRegistry.MustBegin("coverageFuncName", 533).End()
	MembCoverageFuncFile            = NkRegistry.MustBegin("coverageFuncFile", 534).End()
	MembCoverageFuncLit             = NkRegistry.MustBegin("coverageFuncLit", 535).End()
	MembCoverageFuncUnitBase        = NkRegistry.MustBegin("coverageFuncUnitBase", 536).End()
	MembCoverageFuncUnits           = NkRegistry.MustBegin("coverageFuncUnits", 537).End()
	MembCoverageFuncStmts           = NkRegistry.MustBegin("coverageFuncStmts", 538).End()
	MembCoverageFuncUnitStLine      = NkRegistry.MustBegin("coverageFuncUnitStLine", 539).End()
	MembCoverageFuncUnitEnLine      = NkRegistry.MustBegin("coverageFuncUnitEnLine", 540).End()
	MembCoverageFuncUnitStmts       = NkRegistry.MustBegin("coverageFuncUnitStmts", 541).End()
	MembKindCoverageSample          = NkRegistry.MustBegin("runtimeKindCoverageSample", 542).End()
	MembCoverageSampleMetaHash      = NkRegistry.MustBegin("coverageSampleMetaHash", 543).End()
	MembCoverageSampleSeq           = NkRegistry.MustBegin("coverageSampleSeq", 544).End()
	MembCoverageSampleUnits         = NkRegistry.MustBegin("coverageSampleUnits", 545).End()
	MembCoverageSampleCovUnits      = NkRegistry.MustBegin("coverageSampleCoveredUnits", 546).End()
	MembCoverageSampleCovStmts      = NkRegistry.MustBegin("coverageSampleCoveredStmts", 547).End()
	MembCoverageSampleCovFuncs      = NkRegistry.MustBegin("coverageSampleCoveredFuncs", 548).End()
	MembKindCoverageAgentApply      = NkRegistry.MustBegin("runtimeKindCoverageAgentApply", 549).End()
	MembCoverageAgentApplyMetaHash  = NkRegistry.MustBegin("coverageAgentApplyMetaHash", 550).End()
	MembCoverageAgentApplyFrame     = NkRegistry.MustBegin("coverageAgentApplyFrame", 551).End()
	MembCoverageAgentApplyUnits     = NkRegistry.MustBegin("coverageAgentApplyUnits", 552).End()
	MembCoverageAgentApplyChanged   = NkRegistry.MustBegin("coverageAgentApplyChangedUnits", 553).End()
	MembCoverageAgentApplyFuncs     = NkRegistry.MustBegin("coverageAgentApplyChangedFuncs", 554).End()
	MembCoverageAgentApplyOperation = NkRegistry.MustBegin("coverageAgentApplyOperation", 555).End()
	MembCoverageAgentApplyPhase     = NkRegistry.MustBegin("coverageAgentApplyPhase", 556).End()
	MembCoverageAgentApplyCostUs    = NkRegistry.MustBegin("coverageAgentApplyCostUs", 557).End()

	// The driver stamp on the run row (ADR-0344 §SD5): what drove the run
	// — `host`, `watchbill-worker`, `watchbill-job` — and, for a job child,
	// the job it ran, its attempt and its kind. The job's delegation rides
	// the trail's own memberships (trailTask, trailTaskEpoch, trailCall).
	MembRunDriver        = NkRegistry.MustBegin("runtimeRunDriver", 558).End()
	MembRunDriverJob     = NkRegistry.MustBegin("runtimeRunDriverJob", 559).End()
	MembRunDriverAttempt = NkRegistry.MustBegin("runtimeRunDriverAttempt", 560).End()
	MembRunDriverJobKind = NkRegistry.MustBegin("runtimeRunDriverJobKind", 561).End()

	// What a transcription adds to the model call row (ADR-0383 §SD5): the
	// verb, the audio's media type, digest and length, and how many
	// speakers a diarized answer labelled. The audio itself is never kept.
	MembLlmCallVerb           = NkRegistry.MustBegin("llmCallVerb", 563).End()
	MembLlmCallAudioMediaType = NkRegistry.MustBegin("llmCallAudioMediaType", 564).End()
	MembLlmCallAudioDigest    = NkRegistry.MustBegin("llmCallAudioDigest", 565).End()
	MembLlmCallAudioMs        = NkRegistry.MustBegin("llmCallAudioMs", 566).End()
	MembLlmCallSpeakers       = NkRegistry.MustBegin("llmCallSpeakers", 567).End()

	// The server's own account of a model call (ADR-0420 (proposed) §SD5),
	// each absent when the server reported none: what became of the
	// conversation's state, where reused tokens came from, why the call got
	// its place and what was given up for it, how long it waited, and what
	// the server read and how long reading and answering took.
	MembLlmCallServed        = NkRegistry.MustBegin("llmCallServed", 573).End()
	MembLlmCallStateSource   = NkRegistry.MustBegin("llmCallStateSource", 574).End()
	MembLlmCallPlace         = NkRegistry.MustBegin("llmCallPlace", 575).End()
	MembLlmCallEvictedTokens = NkRegistry.MustBegin("llmCallEvictedTokens", 576).End()
	MembLlmCallServerQueueMs = NkRegistry.MustBegin("llmCallServerQueueMs", 577).End()
	MembLlmCallReadTokens    = NkRegistry.MustBegin("llmCallReadTokens", 578).End()
	MembLlmCallReadMs        = NkRegistry.MustBegin("llmCallReadMs", 579).End()
	MembLlmCallAnswerMs      = NkRegistry.MustBegin("llmCallAnswerMs", 580).End()
	// What a call read again of its conversation's previous prompt, by the
	// model service's own count (ADR-0420 (proposed) §SD5).
	MembLlmCallRereadTokens  = NkRegistry.MustBegin("llmCallRereadTokens", 632).End()
	MembLlmCallChangedTokens = NkRegistry.MustBegin("llmCallChangedTokens", 633).End()
	MembLlmCallRequestEntry  = NkRegistry.MustBegin("llmCallRequestEntry", 635).End()

	// An inference server's own logs as trail rows (ADR-0421 (proposed)):
	// one row per line of its request log (a run's start or stop, a
	// request) and of its expert log. Every row says which file its line
	// was read from and at which byte offset.
	MembKindEngineRun     = NkRegistry.MustBegin("runtimeKindEngineRun", 581).End()
	MembEngineRunFile     = NkRegistry.MustBegin("engineRunFile", 582).End()
	MembEngineRunOffset   = NkRegistry.MustBegin("engineRunOffset", 583).End()
	MembEngineRunEvent    = NkRegistry.MustBegin("engineRunEvent", 584).End()
	MembEngineRunPid      = NkRegistry.MustBegin("engineRunPid", 585).End()
	MembEngineRunModel    = NkRegistry.MustBegin("engineRunModel", 586).End()
	MembEngineRunBackend  = NkRegistry.MustBegin("engineRunBackend", 587).End()
	MembEngineRunContext  = NkRegistry.MustBegin("engineRunContext", 588).End()
	MembEngineRunSlots    = NkRegistry.MustBegin("engineRunSlots", 589).End()
	MembEngineRunLine     = NkRegistry.MustBegin("engineRunLine", 590).End()
	MembKindEngineRequest = NkRegistry.MustBegin("runtimeKindEngineRequest", 591).End()

	MembEngineRequestFile             = NkRegistry.MustBegin("engineRequestFile", 592).End()
	MembEngineRequestOffset           = NkRegistry.MustBegin("engineRequestOffset", 593).End()
	MembEngineRequestResponseId       = NkRegistry.MustBegin("engineRequestResponseId", 594).End()
	MembEngineRequestSession          = NkRegistry.MustBegin("engineRequestSession", 595).End()
	MembEngineRequestTurn             = NkRegistry.MustBegin("engineRequestTurn", 596).End()
	MembEngineRequestStep             = NkRegistry.MustBegin("engineRequestStep", 597).End()
	MembEngineRequestStatus           = NkRegistry.MustBegin("engineRequestStatus", 598).End()
	MembEngineRequestOutcome          = NkRegistry.MustBegin("engineRequestOutcome", 599).End()
	MembEngineRequestFinish           = NkRegistry.MustBegin("engineRequestFinish", 600).End()
	MembEngineRequestModel            = NkRegistry.MustBegin("engineRequestModel", 601).End()
	MembEngineRequestPromptTokens     = NkRegistry.MustBegin("engineRequestPromptTokens", 602).End()
	MembEngineRequestCachedTokens     = NkRegistry.MustBegin("engineRequestCachedTokens", 603).End()
	MembEngineRequestCacheSource      = NkRegistry.MustBegin("engineRequestCacheSource", 604).End()
	MembEngineRequestCompletionTokens = NkRegistry.MustBegin("engineRequestCompletionTokens", 605).End()
	MembEngineRequestSlot             = NkRegistry.MustBegin("engineRequestSlot", 606).End()
	MembEngineRequestSlotRoute        = NkRegistry.MustBegin("engineRequestSlotRoute", 607).End()
	MembEngineRequestEvictedTokens    = NkRegistry.MustBegin("engineRequestEvictedTokens", 608).End()
	MembEngineRequestQueueMs          = NkRegistry.MustBegin("engineRequestQueueMs", 609).End()
	MembEngineRequestPrefillMs        = NkRegistry.MustBegin("engineRequestPrefillMs", 610).End()
	MembEngineRequestDecodeMs         = NkRegistry.MustBegin("engineRequestDecodeMs", 611).End()
	MembEngineRequestTotalMs          = NkRegistry.MustBegin("engineRequestTotalMs", 612).End()
	MembEngineRequestLine             = NkRegistry.MustBegin("engineRequestLine", 613).End()

	MembKindEngineExperts       = NkRegistry.MustBegin("runtimeKindEngineExperts", 614).End()
	MembEngineExpertsFile       = NkRegistry.MustBegin("engineExpertsFile", 615).End()
	MembEngineExpertsOffset     = NkRegistry.MustBegin("engineExpertsOffset", 616).End()
	MembEngineExpertsSession    = NkRegistry.MustBegin("engineExpertsSession", 617).End()
	MembEngineExpertsTurn       = NkRegistry.MustBegin("engineExpertsTurn", 618).End()
	MembEngineExpertsStep       = NkRegistry.MustBegin("engineExpertsStep", 619).End()
	MembEngineExpertsModel      = NkRegistry.MustBegin("engineExpertsModel", 620).End()
	MembEngineExpertsSites      = NkRegistry.MustBegin("engineExpertsSites", 621).End()
	MembEngineExpertsExperts    = NkRegistry.MustBegin("engineExpertsExperts", 622).End()
	MembEngineExpertsK          = NkRegistry.MustBegin("engineExpertsK", 623).End()
	MembEngineExpertsUseKind    = NkRegistry.MustBegin("engineExpertsUseKind", 624).End()
	MembEngineExpertsPhase      = NkRegistry.MustBegin("engineExpertsPhase", 625).End()
	MembEngineExpertsSite       = NkRegistry.MustBegin("engineExpertsSite", 626).End()
	MembEngineExpertsExpert     = NkRegistry.MustBegin("engineExpertsExpert", 627).End()
	MembEngineExpertsSelections = NkRegistry.MustBegin("engineExpertsSelections", 628).End()
	MembEngineExpertsWeight     = NkRegistry.MustBegin("engineExpertsWeight", 629).End()
	MembEngineExpertsRowsPhase  = NkRegistry.MustBegin("engineExpertsRowsPhase", 630).End()
	MembEngineExpertsRows       = NkRegistry.MustBegin("engineExpertsRows", 631).End()

	// What the person did with a window (ADR-0443, proposed): totals the
	// window host writes as the window leaves. The commands and their
	// counts are two lists in one order.
	MembKindWindowUse          = NkRegistry.MustBegin("runtimeKindWindowUse", 636).End()
	MembWindowUseActiveMs      = NkRegistry.MustBegin("windowUseActiveMs", 637).End()
	MembWindowUseLastInputMs   = NkRegistry.MustBegin("windowUseLastInputMs", 638).End()
	MembWindowUseCommands      = NkRegistry.MustBegin("windowUseCommands", 639).End()
	MembWindowUseCommandCounts = NkRegistry.MustBegin("windowUseCommandCounts", 640).End()

	// Who opened a window (ADR-0443, proposed), on its app-lifecycle
	// "started" row: the kind of opener, and the app that asked for it.
	MembLifecycleOpener    = NkRegistry.MustBegin("runtimeLifecycleOpener", 641).End()
	MembLifecycleOpenerApp = NkRegistry.MustBegin("runtimeLifecycleOpenerApp", 642).End()
)

// AllMembs is the enumerated set of registered runtime memberships. Tests
// iterate to assert invariants (non-zero ids, unique ids).
var AllMembs = []registry.RegisteredNaturalKey{
	MembKindGrant, MembKindAudit, MembKindState, MembKindEvent, MembKindLog,
	MembKindRuntimeRun, MembKindRuntimeHeartbeat, MembKindAppLifecycle,
	MembRuntimeApp, MembRuntimeRun,
	MembGrantSubjectPattern, MembGrantDirection, MembGrantReason, MembGrantSticky, MembGrantedVia,
	MembAuditRequestSubject, MembAuditResult, MembAuditLatencyMs, MembAuditRequestSizeB, MembAuditResponseSizeB,
	MembPersistKey, MembPersistTombstone,
	MembEventTopic,
	MembRunHostname, MembRunPid, MembRunGoVersion, MembRunVcsRevision, MembRunVcsModified, MembRunVcsBuildInfo, MembRunModulePath,
	MembLifecyclePhase, MembLifecycleStopReason, MembLifecycleTileKey,
	MembLogLevel, MembLogMessage, MembLogCaller, MembLogError, MembLogStack, MembLogService, MembLogField,
	MembKindQueryRun, MembQueryRunEventType, MembQueryRunQueryKind, MembQueryRunLane,
	MembQueryRunDurationMs, MembQueryRunReadRows, MembQueryRunReadBytes,
	MembQueryRunWrittenRows, MembQueryRunWrittenBytes, MembQueryRunResultRows, MembQueryRunResultBytes,
	MembQueryRunMemoryPeakBytes, MembQueryRunNormalizedHash,
	MembQueryRunExceptionCode, MembQueryRunExceptionText, MembQueryRunQueryText,
	MembQueryRunAuthoredFp, MembQueryRunSentFp, MembQueryRunChainFp, MembQueryRunEnvFp,
	MembQueryRunProfileEvent,
	MembKindLaunch, MembLaunchCaller, MembLaunchConfigKind, MembLaunchConfig, MembLaunchResolvedFromKind,
	MembKindWorkingset, MembWorkingsetName,
	MembKindColumnWidth, MembColWidthTier, MembColWidthScope,
	MembColWidthColumnKey, MembColWidthPoints, MembColWidthFontSize,
	MembPersistValue,
	MembKindWatchbillWorker, MembWatchbillPresenceRun, MembWatchbillPresenceHost, MembWatchbillPresencePhase,
	MembWatchbillPresenceKinds, MembWatchbillPresenceQueues, MembWatchbillPresenceMaxWorkers,
	MembKindLlmCall, MembLlmCallId, MembLlmCallPurpose, MembLlmCallSensitivity,
	MembLlmCallModel, MembLlmCallEndpointHost, MembLlmCallMessages, MembLlmCallTools, MembLlmCallPromptBytes,
	MembLlmCallCompletionBytes, MembLlmCallInputTokens, MembLlmCallOutputTokens, MembLlmCallToolCalls,
	MembLlmCallFinishReason, MembLlmCallElapsedMs, MembLlmCallIncomplete, MembLlmCallRefused, MembLlmCallError,
	MembLlmCallParent, MembLlmCallRetainedFrom, MembLlmCallHistoryHash,
	MembKindLlmMessage, MembLlmMessageCallId, MembLlmMessageSensitivity,
	MembLlmMessageOrdinal, MembLlmMessageRole, MembLlmMessageContent, MembLlmMessageReasoning,
	MembLlmMessageToolCallId, MembLlmMessageToolCalls, MembLlmMessageImages,
	MembLlmCallOmitFrom, MembLlmCallOmitTo,
	MembKindAgentAction, MembAgentActionInstance,
	MembAgentActionApp, MembAgentActionOperation, MembAgentActionEffect, MembAgentActionArgsDigest,
	MembAgentActionDecision, MembAgentActionPhase, MembAgentActionReason, MembAgentActionBudgetLeft,
	MembAgentActionTest, MembAgentActionTainted, MembAgentActionConfined,
	MembTrailConversation, MembTrailTurn, MembTrailRound, MembTrailTask, MembTrailTaskEpoch, MembTrailCall,
	MembTrailCauseModelCall, MembTrailCauseToolCall, MembTrailCauseToolIndex,
	MembLlmCallRetention, MembLlmCallProviderId, MembLlmCallReportedModel, MembLlmCallToolsDigest, MembLlmCallMaxTokens,
	MembLlmCallProfile, MembLlmCallRoute, MembLlmCallTier, MembLlmCallApproval,
	MembLlmMessageBytes, MembLlmMessageDigest, MembLlmMessageToolCallIds, MembLlmMessageToolNames,
	MembAgentActionKey, MembKindAgentGrant, MembAgentGrantEvent, MembAgentGrantPlan, MembAgentGrantPlanDigest,
	MembAgentGrantEntries, MembAgentGrantLaunches, MembAgentGrantDestinations, MembAgentGrantCallsBudget,
	MembAgentGrantDeadlineMs, MembAgentGrantDecidedBy, MembAgentGrantReason,
	MembKindHttpFetch, MembHttpFetchDestination, MembHttpFetchPurpose, MembHttpFetchSensitivity, MembHttpFetchMethod,
	MembHttpFetchUrl, MembHttpFetchStatus, MembHttpFetchBytes, MembHttpFetchElapsedMs, MembHttpFetchRefused, MembHttpFetchError,
	MembRunBuildId,
	MembKindAgentCapture, MembAgentCaptureFormat, MembAgentCaptureWindows, MembAgentCaptureDecision,
	MembAgentCapturePolicy, MembAgentCaptureObligations, MembAgentCaptureSpansDigest, MembAgentCaptureDigest,
	MembAgentCaptureBytes, MembAgentCapturePhase, MembAgentCaptureReason, MembAgentCaptureConfined,
	MembAgentActionCallTitle, MembAgentActionCallReason,
	MembKindAgentDisclosure, MembAgentDisclosureImage, MembAgentDisclosureDigest, MembAgentDisclosureRootDigest,
	MembAgentDisclosureSource, MembAgentDisclosureWidth, MembAgentDisclosureHeight, MembAgentDisclosureBytes,
	MembAgentDisclosureLevel, MembAgentDisclosureLocalOnly, MembAgentDisclosureDecision, MembAgentDisclosureDecidedBy,
	MembAgentDisclosureEndpoint, MembAgentDisclosureReason,
	MembKindAdhocDataset, MembAdhocDatasetOperation, MembAdhocDatasetOutcome, MembAdhocDatasetReason,
	MembAdhocDatasetBundle, MembAdhocDatasetRevision, MembAdhocDatasetOwnerApp, MembAdhocDatasetOwnerInstance,
	MembAdhocDatasetLocalNames, MembAdhocDatasetAliases, MembAdhocDatasetHandles, MembAdhocDatasetRows,
	MembAdhocDatasetBytes, MembAdhocDatasetStreamDigests, MembAdhocDatasetDocumentDigest, MembAdhocDatasetAttested,
	MembAdhocDatasetInFlight, MembAdhocDatasetDocument, MembAdhocDatasetSourceSql, MembAdhocDatasetInputHandles,
	MembAdhocDatasetInputAliases, MembAdhocDatasetInputDigests, MembAdhocDatasetColumnDatasets,
	MembAdhocDatasetColumnNames, MembAdhocDatasetColumnTypes, MembAdhocDatasetColumnNulls,
	MembAdhocDatasetColumnDistinct, MembAgentActionConsent, MembAgentGrantRequest,
	MembKindAuditEvent, MembAuditEventDomain, MembAuditEventAction, MembAuditEventOutcome,
	MembAuditEventPrincipal, MembAuditEventPrincipalBy, MembAuditEventPurpose, MembAuditEventNode,
	MembAuditEventSubject, MembAuditEventRetention, MembAuditEventRefTypes, MembAuditEventRefValues,
	MembAuditEventAttrKeys, MembAuditEventAttrValues,
	MembLlmCallCachedInputTokens, MembLlmCallReasoningTokens, MembLlmCallAdmission, MembLlmCallAdmissionRule,
	MembLlmCallQueuedMs,
	MembWatchbillKind, MembWatchbillSubject, MembWatchbillQueue, MembWatchbillPriority,
	MembWatchbillMaxAttempts, MembWatchbillBackoff, MembWatchbillBackoffBaseMs, MembWatchbillTimeoutMs,
	MembWatchbillArgsKind, MembWatchbillArgs, MembWatchbillState, MembWatchbillAttempt,
	MembWatchbillRunAfter, MembWatchbillWorkerRun, MembWatchbillFinishedAt, MembWatchbillLastError,
	MembWatchbillEventState, MembWatchbillEventAttempt, MembWatchbillEventWorker, MembWatchbillEventError,
	MembWatchbillEventNote,
	MembAgentrunCell, MembAgentrunConversation, MembAgentrunCoordinator, MembAgentrunState,
	MembAgentrunFingerprint, MembAgentrunBuild, MembAgentrunProfile, MembAgentrunSettings,
	MembAgentrunLabelLevel, MembAgentrunLabelTier, MembAgentrunLabelExposure, MembAgentrunLabelOrigin,
	MembAgentrunCreated, MembAgentrunLastOrdinal, MembAgentrunClosed, MembAgentrunDigest,
	MembAgentrunDeletedBy, MembAgentrunDeletedAt, MembAgentrunEntryOrdinal, MembAgentrunEntryAt,
	MembAgentrunEntryKind, MembAgentrunEntryKey, MembAgentrunEntryRole, MembAgentrunEntryBody,
	MembAgentrunEntryCalls, MembAgentrunEntryName, MembAgentrunEntryBook, MembAgentrunEntryForm,
	MembAgentrunEntryTarget, MembAgentrunEntryFrom, MembAgentrunEntryEffect, MembAgentrunEntryTurn,
	MembAgentrunEntryLabelLevel, MembAgentrunEntryLabelTier, MembAgentrunEntryLabelExposure, MembAgentrunEntryLabelOrigin,
	MembAgentrunEntryWriterRun, MembAgentrunEntryWriterTurn, MembAgentrunEntryWriterOrdinal, MembAgentrunEntryPrev,
	MembAgentrunEntryDigest, MembAgentrunEntryKeyId, MembAgentrunEntryParent, MembAgentrunEntryAttachments,
	MembAgentrunEntryBodyDigest, MembAgentrunEntryCallsDigest, MembAgentrunHead, MembAgentrunVersion,
	MembAgentrunBodyOrdinal, MembAgentrunBodyOpening, MembAgentrunBodyText, MembAgentrunBodyCalls,
	MembAgentrunHolder, MembAgentrunHolderPid, MembAgentrunEpoch,
	MembAgentrunEntryId, MembAgentrunEntryVaultCommitment, MembAgentrunEntryAttachmentMediaTypes, MembAgentrunEntryAttachmentDigests,
	MembAgentrunRequestDigest, MembAgentrunRequestMessages, MembAgentrunRequestTools, MembAgentrunRequestRound,
	MembAgentrunRequestLabel, MembAgentrunReplyCallId, MembAgentrunReplyFinishReason, MembAgentrunReplyInputTokens,
	MembAgentrunReplyOutputTokens, MembAgentrunCompactCut, MembAgentrunCompactFrom, MembAgentrunCompactSpan,
	MembAgentrunApprovalChannel, MembAgentrunApprovalEdge, MembAgentrunApprovalTier, MembAgentrunApprovalPath,
	MembAgentrunApprovalApprover, MembAgentrunApprovalAt, MembAgentrunHeadOrdinal, MembAgentrunHeadDigest,
	MembAgentrunHeadReceiptId, MembAgentrunHeadReceiptAt, MembAgentrunHeadCadence, MembAgentrunHeadDurable,
	MembAgentrunProfileFingerprint, MembAgentrunTurnState, MembAgentrunTurnReason, MembAgentrunToolsNames,
	MembAgentrunBodyArgumentsText, MembAgentrunEndorseDigest, MembAgentrunEndorseEpoch, MembAgentrunEndorseClasses,
	MembAgentrunEndorsePrevious, MembAgentrunEndorseDiff, MembAgentrunGrantTask, MembAgentrunGrantHandle,
	MembAgentrunGrantHasTerms, MembAgentrunGrantCallsBudget, MembAgentrunGrantCallsUsed, MembAgentrunGrantDeadline,
	MembAgentrunGrantDestinations, MembAgentrunGrantUnattended, MembAgentrunQuestionText, MembAgentrunQuestionSink,
	MembAgentrunQuestionTier, MembAgentrunQuestionPath, MembAgentrunAnswerSink, MembAgentrunAnswerTier,
	MembAgentrunAnswerApproved, MembAgentrunAnswerJustification, MembAgentrunApprovalJustification, MembAgentrunApprovalDigest,
	MembAgentrunReasoningText,
	MembAgentrunCopyDigest, MembAgentrunCopyLevel, MembAgentrunCopyTier, MembAgentrunCopySource,
	MembAgentrunCopyHandle, MembAgentrunCopyPlaintext, MembAgentrunCopyRecorded, MembAgentrunCopyApproval,
	MembAgentrunCopyRaw, MembAgentrunCopyRefused, MembAgentrunCopyReason, MembAgentrunCopyBytes,
	MembAgentrunVerdictForm, MembAgentrunVerdictOutcome, MembAgentrunVerdictRestsOn, MembAgentrunVerdictResult,
	MembAgentrunVerdictDigest, MembAgentrunVerdictSource, MembAgentrunVerdictEndpoint, MembAgentrunVerdictReason,
	MembAgentrunRouteLane, MembAgentrunRouteBy, MembAgentrunRouteReason,
	MembAgentrunParentRun, MembAgentrunParentKey,
	MembEvidenceKindChain, MembEvidenceChainPrev, MembEvidenceChainDigest, MembEvidenceChainScheme,
	MembEvidenceChainMark, MembEvidenceChainMarkTarget, MembEvidenceChainMarkComponent, MembEvidenceChainHeadDigest,
	MembEvidenceChainCommitComponents, MembEvidenceChainCommitments, MembEvidenceKindWrittenBy, MembEvidenceWrittenByRun,
	MembEvidenceWrittenByApp, MembEvidenceWrittenByInstance, MembEvidenceWrittenByOriginBy, MembEvidenceWrittenByPrincipal,
	MembEvidenceWrittenByPrincipalBy, MembEvidenceWrittenByPurpose, MembEvidenceWrittenByCorrelation, MembEvidenceWrittenByBatch,
	MembEvidenceKindOpening, MembEvidenceOpeningValue, MembAuditEventOriginBy, MembAuditEventPrincipalVia,
	MembEvidenceKindSeal, MembEvidenceSealStream, MembEvidenceSealPrev, MembEvidenceSealDigest, MembEvidenceSealScheme, MembEvidenceSealRowIds, MembEvidenceSealRowDigests,
	MembHttpFetchTier,
	MembKindLadingPublish, MembLadingPublishTag, MembLadingPublishMount, MembLadingPublishSnapshot, MembLadingPublishName,
	MembLadingPublishTtlDays, MembLadingPublishTier, MembLadingPublishConfined, MembLadingPublishDecision, MembLadingPublishReason,
	MembLadingPublishPaths, MembLadingPublishDigests, MembLadingPublishBytes,
	MembKindCoverageBuild, MembCoverageBuildMetaHash, MembCoverageBuildMode, MembCoverageBuildGranularity,
	MembCoverageBuildUnits, MembCoverageBuildStmts, MembCoverageBuildFuncs, MembCoverageBuildPkgs,
	MembCoverageBuildId, MembCoverageBuildVcsRevision, MembCoverageBuildVcsModified,
	MembKindCoverageFunc, MembCoverageFuncMetaHash, MembCoverageFuncPkg, MembCoverageFuncName, MembCoverageFuncFile,
	MembCoverageFuncLit, MembCoverageFuncUnitBase, MembCoverageFuncUnits, MembCoverageFuncStmts,
	MembCoverageFuncUnitStLine, MembCoverageFuncUnitEnLine, MembCoverageFuncUnitStmts,
	MembKindCoverageSample, MembCoverageSampleMetaHash, MembCoverageSampleSeq, MembCoverageSampleUnits,
	MembCoverageSampleCovUnits, MembCoverageSampleCovStmts, MembCoverageSampleCovFuncs,
	MembKindCoverageAgentApply, MembCoverageAgentApplyMetaHash, MembCoverageAgentApplyFrame, MembCoverageAgentApplyUnits,
	MembCoverageAgentApplyChanged, MembCoverageAgentApplyFuncs, MembCoverageAgentApplyOperation,
	MembCoverageAgentApplyPhase, MembCoverageAgentApplyCostUs,
	MembRunDriver, MembRunDriverJob, MembRunDriverAttempt, MembRunDriverJobKind,
	MembLlmCallVerb, MembLlmCallAudioMediaType, MembLlmCallAudioDigest, MembLlmCallAudioMs, MembLlmCallSpeakers,
	MembLlmCallServed, MembLlmCallStateSource, MembLlmCallPlace, MembLlmCallEvictedTokens,
	MembLlmCallServerQueueMs, MembLlmCallReadTokens, MembLlmCallReadMs, MembLlmCallAnswerMs,
	MembLlmCallRereadTokens, MembLlmCallChangedTokens, MembLlmCallRequestEntry,
	MembKindEngineRun, MembEngineRunFile, MembEngineRunOffset, MembEngineRunEvent, MembEngineRunPid,
	MembEngineRunModel, MembEngineRunBackend, MembEngineRunContext, MembEngineRunSlots, MembEngineRunLine,
	MembKindEngineRequest, MembEngineRequestFile, MembEngineRequestOffset, MembEngineRequestResponseId,
	MembEngineRequestSession, MembEngineRequestTurn, MembEngineRequestStep, MembEngineRequestStatus,
	MembEngineRequestOutcome, MembEngineRequestFinish, MembEngineRequestModel, MembEngineRequestPromptTokens,
	MembEngineRequestCachedTokens, MembEngineRequestCacheSource, MembEngineRequestCompletionTokens,
	MembEngineRequestSlot, MembEngineRequestSlotRoute, MembEngineRequestEvictedTokens, MembEngineRequestQueueMs,
	MembEngineRequestPrefillMs, MembEngineRequestDecodeMs, MembEngineRequestTotalMs, MembEngineRequestLine,
	MembKindEngineExperts, MembEngineExpertsFile, MembEngineExpertsOffset, MembEngineExpertsSession,
	MembEngineExpertsTurn, MembEngineExpertsStep, MembEngineExpertsModel, MembEngineExpertsSites,
	MembEngineExpertsExperts, MembEngineExpertsK, MembEngineExpertsUseKind, MembEngineExpertsPhase,
	MembEngineExpertsSite, MembEngineExpertsExpert, MembEngineExpertsSelections, MembEngineExpertsWeight,
	MembEngineExpertsRowsPhase, MembEngineExpertsRows,
	MembKindWindowUse, MembWindowUseActiveMs, MembWindowUseLastInputMs, MembWindowUseCommands, MembWindowUseCommandCounts,
	MembLifecycleOpener, MembLifecycleOpenerApp,
}
