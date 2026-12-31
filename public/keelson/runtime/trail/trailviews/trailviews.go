// Package trailviews composes read-only ClickHouse views over the audit
// trail on `boxer.facts` (ADR-0277): one flat view per trail kind and a
// unified timeline across all of them — data marts, row for row — and four
// aggregates over those: one row per agent action with its outcome, one per
// conversation, one per agent task, one per audited entity. A last data
// mart lists the review marks (ADR-0350 §SD2, proposed).
//
// The trail is written for audit: every row is an entity of leeway
// sections, and reading one attribute means locating it by membership.
// These views do that once, so a reader — a person in play, or an agent
// granted `clickhouse:<host>` — gets one column per attribute, one row per
// event, with a one-line headline it can scan before it drills down.
//
// # Data marts and aggregates
//
// The two classes are named for what a reader may rely on, in the terms of
// ADR-0051's query categories:
//
//   - `dm_…` — a data mart: output rows are 1:1 with `facts` rows and keyed
//     by the fact's own id. The per-kind views select and project; the
//     timeline is the UNION ALL of disjoint per-kind sets (a trail row
//     carries exactly one domain kind). Each carries the facts backbone —
//     id, timestamp, natural key — under its physical names.
//   - `agg_…` — analytical with lineage: each output row is derived from
//     several facts rows and lists them in `facts-ids`, so a reader can go
//     from a digest row to the exact rows behind it.
//
// # Leeway-shaped
//
// Every view is itself a leeway table. Each value column is minted with
// `LW_PLAIN(expr, '<name>', '<canonical type>', 'item:oq')` — an opaque
// plain column whose physical name carries its logical name and canonical
// type (`oq:purpose:s:::0:`) — and its value is cast to that type, so the
// name tells the truth. leeway.columns decodes the views like any leeway
// table, play reaches a column by handle (`opaque:purpose`, `opaque:*`),
// and an `INSERT … SELECT` into a materialized leeway table adopts the
// names unchanged. A reader outside play's pass pipeline quotes the
// physical name instead; [View.Columns] lists both.
//
// # Written against the SQL read surface
//
// The data marts over facts are authored with column handles (ADR-0116)
// and the `LW_GET` family (ADR-0181 §SD3), naming memberships by their
// registered natural key, and every output through `LW_PLAIN`. [prepare]
// expands them client-side against the trail store's generated schema —
// handles to physical names, `LW_GET` to the read-back helpers, names to
// ids, `LW_PLAIN` to minted aliases — as queryrunfacts' history query
// does; a view stores the expanded SELECT, because a server-side view runs
// outside play's pass pipeline.
//
// The timeline and the aggregates read the views below them through
// `{name}` placeholders, resolved to the physical names the upstream view
// minted (the same [lwsql.Composer] `LW_PLAIN` expands through, so the two
// cannot disagree), and mint their own outputs with `LW_PLAIN` again.
//
// # The functions
//
// Four SQL UDFs come with the views and are created ahead of them in
// [Statements]: TRAIL_ATTR and TRAIL_REF read one value out of an audit
// event's parallel attribute or reference arrays, TRAIL_REFS every value
// of one reference type, and TRAIL_VIEWS_VERSION reports [ViewsVersion].
// A view may call them and so may a reader in play. They live outside the
// read surface's `LW_` namespace, which is leeway's, so the surface's
// reconcile neither lists nor reports them.
//
// # Names, and what a view is a snapshot of
//
// The audit trail is general to keelson, and so are the timeline, the
// egress view and the audit-event view. Every view over what the agentic side writes — model calls,
// messages, agent actions, grants, captures, disclosures and the action,
// conversation and task aggregates — carries the agentic tag in its name
// (`…_trail_llm_…`).
//
// ClickHouse expands a SQL UDF into a view's stored query when the view is
// created, so a view keeps the read-surface bodies it was created with.
// Each view is stamped with [Stamp] in its COMMENT; re-posting [Compose]'s
// statements after a surface install is what refreshes them. The same holds
// for this package's own functions, whose bodies [ViewsVersion] covers.
//
// # What the views do not add
//
// They read what the trail records and nothing more: an agent action
// carries its argument digest, not its arguments, and no operation result
// is recorded at all; a message's text is present only when the
// conversation was kept (ADR-0264). A view cannot recover either, and a
// column reading empty is the trail saying so, not the view losing it.
//
// Sensitivity labels are passed through as columns (`confined`,
// `tainted`), not enforced: a view is SQL, and what a reader may do with
// a confined row is the reader's dispatch decision, not the view's.
package trailviews

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammarenv"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/passes"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/sqlvocab"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opwire"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/keelson/runtime/vocab"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/chpack"
	"github.com/stergiotis/boxer/public/semistructured/leeway/chviews"
	"github.com/stergiotis/boxer/public/semistructured/leeway/constructsql"
	"github.com/stergiotis/boxer/public/semistructured/leeway/factsschema"
	factsdml "github.com/stergiotis/boxer/public/semistructured/leeway/factsschema/dml"
	"github.com/stergiotis/boxer/public/semistructured/leeway/lwsql"
	"github.com/stergiotis/boxer/public/semistructured/leeway/lwsqlsurface"
	"github.com/stergiotis/boxer/public/semistructured/leeway/namemint/registry"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/storage/recordstore/evidence/audit"
)

// ViewsVersion is the revision of the views this package composes. Bump it
// whenever a view's columns or meaning change, or a statement that reads it
// would be answered differently, so the stamp a deployed view carries tells
// an operator it predates the build.
const ViewsVersion = 19

// agenticTag marks the views over what the agentic side of keelson writes —
// model calls and their messages, and what agents did under a grant. The
// audit trail itself is general to keelson; these views are the part of it
// that is about agents, and the tag says so in every one of their names.
// It is spelled `llm` today; renaming it is this one constant.
const agenticTag = "llm"

// The class prefixes (ADR-0051's categories): a data mart is 1:1 with facts
// rows; an aggregate derives each row from several and names them.
const (
	prefixDataMart  = "dm_"
	prefixAggregate = "agg_"
)

// The view names, unqualified. Each is created in the database the facts
// table lives in. The general ones — the timeline over every kind, and the
// egress fetches — carry no agentic tag.
const (
	ViewModelCalls       = prefixDataMart + "trail_" + agenticTag + "_model_calls"
	ViewModelMessages    = prefixDataMart + "trail_" + agenticTag + "_model_messages"
	ViewAgentActions     = prefixDataMart + "trail_" + agenticTag + "_agent_actions"
	ViewAgentGrants      = prefixDataMart + "trail_" + agenticTag + "_agent_grants"
	ViewAgentCaptures    = prefixDataMart + "trail_" + agenticTag + "_agent_captures"
	ViewAgentDisclosures = prefixDataMart + "trail_" + agenticTag + "_agent_disclosures"
	ViewHttpFetches      = prefixDataMart + "trail_http_fetches"
	ViewAdhocBundles     = prefixDataMart + "trail_adhoc_bundles"
	ViewLadingPublishes  = prefixDataMart + "trail_lading_publishes"
	ViewAuditEvents      = prefixDataMart + "trail_audit_events"
	// Coverage on the trail (ADR-0343): the build, its function
	// table and the run's growth are general; what an agent command
	// executed is agentic.
	ViewCoverageBuilds       = prefixDataMart + "trail_coverage_builds"
	ViewCoverageFuncs        = prefixDataMart + "trail_coverage_funcs"
	ViewCoverageSamples      = prefixDataMart + "trail_coverage_samples"
	ViewCoverageAgentApplies = prefixDataMart + "trail_" + agenticTag + "_coverage_agent_applies"
	// The run row (ADR-0277 §SD8) with its driver stamp (ADR-0344 §SD5):
	// not a trail kind, but the row every trail row joins through its run,
	// and the stamp is what names a run a job child's. General.
	ViewRuns = prefixDataMart + "trail_runs"
	// The coverage samples of job children, each joined to the job its
	// run ran and the delegation that enqueued it (ADR-0344 §SD5): the
	// attribution mart. Agentic.
	ViewCoverageJobSamples = prefixDataMart + "trail_" + agenticTag + "_coverage_job_samples"
	ViewTimeline           = prefixDataMart + "trail_timeline"
	ViewActionOutcomes     = prefixAggregate + "trail_" + agenticTag + "_agent_action_outcomes"
	ViewConversations      = prefixAggregate + "trail_" + agenticTag + "_conversations"
	ViewTasks              = prefixAggregate + "trail_" + agenticTag + "_tasks"
	// Audit events by entity, and the review marks (ADR-0350 §SD2,
	// proposed): general, over the audit-event mart.
	ViewAuditEntities = prefixAggregate + "trail_audit_entities"
	ViewReviews       = prefixDataMart + "trail_reviews"
)

// AllViewNames lists the views in creation order, unqualified.
func AllViewNames() (names []string) {
	names = make([]string, 0, len(kindViews)+7)
	for _, kv := range kindViews {
		names = append(names, kv.name)
	}
	return append(names, ViewTimeline, ViewActionOutcomes, ViewConversations, ViewTasks, ViewCoverageJobSamples, ViewAuditEntities, ViewReviews)
}

// The functions this package installs (ADR-0350 §SD2, proposed), outside
// the read surface's `LW_` namespace.
const (
	FuncAttr         = "TRAIL_ATTR"
	FuncRef          = "TRAIL_REF"
	FuncRefs         = "TRAIL_REFS"
	FuncViewsVersion = "TRAIL_VIEWS_VERSION"
)

// functions is the roster, in creation order. The bodies are plain array
// expressions over an audit event's parallel columns; an absent key or
// type reads as the empty string, or the empty array.
func functions() (fns []chpack.Function) {
	return []chpack.Function{
		{
			Name:   FuncAttr,
			Params: sqlvocab.Exprs("attr_keys", "attr_values", "attr_key"),
			Body:   "arrayElement(attr_values, indexOf(attr_keys, attr_key))",
			Doc:    "the attribute value at attr_key; '' when the event carries none",
		},
		{
			Name:   FuncRef,
			Params: sqlvocab.Exprs("ref_types", "ref_values", "ref_type"),
			Body:   "arrayElement(ref_values, indexOf(ref_types, ref_type))",
			Doc:    "the first reference value of ref_type; '' when the event carries none",
		},
		{
			Name:   FuncRefs,
			Params: sqlvocab.Exprs("ref_types", "ref_values", "ref_type"),
			Body:   "arrayFilter((v, t) -> t = ref_type, ref_values, ref_types)",
			Doc:    "every reference value of ref_type, in order",
		},
		{
			Name: FuncViewsVersion,
			Body: strconv.Itoa(ViewsVersion),
			Doc:  "the trail views revision, ViewsVersion",
		},
	}
}

// Functions is the roster [Statements] installs, in order: each function's
// name, parameters, body and one-line doc. Play's vocabulary registers it
// as a server family (ADR-0350 §SD2).
func Functions() (fns []chpack.Function) { return functions() }

// FunctionNames lists the functions [Statements] creates, in order.
func FunctionNames() (names []string) {
	for _, f := range functions() {
		names = append(names, f.Name)
	}
	return names
}

// FunctionStatements is the CREATE OR REPLACE FUNCTION statements, in
// order. They name no database: a SQL UDF is server-wide.
func FunctionStatements() (stmts []string) {
	for _, f := range functions() {
		stmts = append(stmts, chpack.Statement(f))
	}
	return stmts
}

// Stamp is what every view records in its ClickHouse COMMENT: this
// package's revision and the read-surface revision whose function bodies
// the view inlines. ClickHouse expands a SQL UDF into a view's stored query
// at CREATE time (see chviews), so a view is a snapshot of both; comparing
// system.tables.comment against Stamp is how a stale one is found rather
// than read.
func Stamp() (stamp chviews.Stamp) {
	return chviews.Stamp("keelson trail views v" + strconv.Itoa(ViewsVersion) +
		" over leeway SQL read surface v" + strconv.Itoa(lwsqlsurface.Version))
}

// View is one composed view: its unqualified name, the statement that
// creates it — expanded and ready to post — and its output columns.
type View struct {
	Name    string
	Sql     string
	Columns []Column
}

// Column is one output column of a view: the logical name a handle uses
// (`opaque:<Name>` for a minted column), its canonical type, the ClickHouse
// type its values are cast to, and the physical name it is selected by.
// Backbone columns are the facts table's own and keep their names.
type Column struct {
	Name          string
	CanonicalType string
	ClickHouse    string
	Physical      string
	Backbone      bool
}

// The canonical types the views mint, and the ClickHouse type each value is
// cast to. Kept to the handful the trail needs; a type outside it fails
// composition rather than minting a name the value does not match.
var clickhouseTypes = map[string]string{
	"s":    "String",
	"sh":   "Array(String)",
	"b":    "Bool",
	"u32":  "UInt32",
	"u64":  "UInt64",
	"i64":  "Int64",
	"u32h": "Array(UInt32)",
	"u64h": "Array(UInt64)",
	"z64":  "DateTime64(9, 'UTC')",
}

// castTo renders the cast that makes expr's value match ctype.
func castTo(expr string, ctype string) (out string, err error) {
	ch, ok := clickhouseTypes[ctype]
	if !ok {
		return "", eb.Build().Str("canonicalType", ctype).Errorf("trailviews: no ClickHouse type for canonical type")
	}
	if ctype == "z64" {
		return "toDateTime64(" + expr + ", 9, 'UTC')", nil
	}
	return "CAST(" + expr + ", '" + ch + "')", nil
}

// mintItem is the item kind every minted column declares: an opaque plain
// value — the views carry no identity, routing or lifecycle of their own
// beyond the facts backbone they pass through.
const mintItem = "item:oq"

// minter composes physical names exactly as LW_PLAIN's expansion does.
type minter struct {
	composer *lwsql.Composer
}

func newMinter() (inst minter, err error) {
	c, err := lwsql.NewComposer(lwsql.DefaultTableSegments())
	if err != nil {
		return minter{}, eh.Errorf("trailviews: composer: %w", err)
	}
	return minter{composer: c}, nil
}

// column builds a minted column's description.
func (inst minter) column(name string, ctype string) (c Column, err error) {
	ch, ok := clickhouseTypes[ctype]
	if !ok {
		return Column{}, eb.Build().Str("column", name).Str("canonicalType", ctype).Errorf("trailviews: unsupported canonical type")
	}
	physical, err := inst.composer.PlainColumn(name, ctype, []string{mintItem})
	if err != nil {
		return Column{}, eb.Build().Str("column", name).Errorf("trailviews: mint: %w", err)
	}
	return Column{Name: name, CanonicalType: ctype, ClickHouse: ch, Physical: physical}, nil
}

// output is one projected value, authored: an expression, the logical name
// it is minted under, and its canonical type.
type output struct {
	expr  string
	name  string
	ctype string
}

// mint renders an output as an authored LW_PLAIN call over the cast value.
func (o output) mint() (sql string, err error) {
	cast, err := castTo(o.expr, o.ctype)
	if err != nil {
		return "", eb.Build().Str("column", o.name).Errorf("trailviews: %w", err)
	}
	return fmt.Sprintf("LW_PLAIN(%s, '%s', '%s', '%s')", cast, o.name, o.ctype, mintItem), nil
}

// readShapeE is how a column is read off its section.
type readShapeE uint8

const (
	// readShapeScalar reads a section that stores one value per attribute
	// (`symbol`, `bool`) through LW_GET.
	readShapeScalar readShapeE = iota
	// readShapeFirst reads the single value of an attribute on an array-valued
	// section — the DTO field tagged `unit` — as the first of its run.
	readShapeFirst
	// readShapeList reads every value of an attribute on an array-valued section.
	readShapeList
)

// column is one projected trail attribute: the logical name it is minted
// under, the section its membership lives on, and how it is read.
type column struct {
	name    string
	section string
	memb    registry.RegisteredNaturalKey
	shape   readShapeE
}

// canonicalType is the type a trail attribute is minted with, from its
// section and how it is read: the section fixes the element type, the
// shape whether the value is one element or the run.
func (c column) canonicalType() (ctype string, err error) {
	elem := map[string]string{
		"symbol": "s", "bool": "b", "stringArray": "s", "textArray": "s", "symbolArray": "s",
		"u32Array": "u32", "u64Array": "u64", "i64Array": "i64", "foreignKey": "u64",
		"u32Set": "u32", "u64Set": "u64",
	}[c.section]
	if elem == "" {
		return "", eb.Build().Str("section", c.section).Errorf("trailviews: no canonical type for section")
	}
	if c.shape != readShapeList {
		return elem, nil
	}
	switch elem {
	case "s":
		return "sh", nil
	case "u32":
		return "u32h", nil
	case "u64":
		return "u64h", nil
	}
	return "", eb.Build().Str("section", c.section).Errorf("trailviews: no list type for section")
}

// kindView is a per-kind data mart: the kind membership that selects its
// rows and the attributes it projects beside the shared context columns.
type kindView struct {
	name    string
	kind    registry.RegisteredNaturalKey
	columns []column
	// computed are outputs over the view's own columns, minted after
	// them; a `{name}` in an expression is that column's read.
	computed []output
}

// The handles the authored SQL names directly. Everything else is an LW_
// call, which resolves its own lanes.
const (
	hId         = "`id:id`"
	hNaturalKey = "`id:naturalKey`"
	hTs         = "`timestamp:ts`"
	// hSymLr is the symbol section's membership lane, named so the kind
	// test is a has(): a literal membership test is what the skip index
	// prunes on, and no LW_ call is.
	hSymLr = "`symbol:lr`"
)

// The backbone columns a data mart passes through, by the placeholder name
// a derived view reads them as, and the prefix of their physical name in
// the facts schema.
var backbone = []struct {
	name   string
	prefix string
}{
	{"id", "id:id:"},
	{"ts", "ts:ts:"},
	{"natural-key", "id:naturalKey:"},
}

// plainChannel is the one membership channel every trail attribute rides:
// the generated emitters add each through AddMembershipLowCardRef.
const plainChannel = "chan:low-card-ref"

// contextColumns are the identifiers every trail row may carry
// (ADR-0277 §SD1): Origin always, Conversation and Delegation when the
// writer stated them. Absent components read as type defaults.
var contextColumns = []column{
	{"run", "symbol", vocab.MembRuntimeRun, readShapeScalar},
	{"app", "symbol", vocab.MembRuntimeApp, readShapeScalar},
	{"instance", "u64Array", vocab.MembLifecycleTileKey, readShapeFirst},
	{"conversation", "stringArray", vocab.MembTrailConversation, readShapeFirst},
	{"turn", "stringArray", vocab.MembTrailTurn, readShapeFirst},
	{"round", "u32Array", vocab.MembTrailRound, readShapeFirst},
	{"task", "stringArray", vocab.MembTrailTask, readShapeFirst},
	{"task-epoch", "u64Array", vocab.MembTrailTaskEpoch, readShapeFirst},
	{"task-call", "stringArray", vocab.MembTrailCall, readShapeFirst},
}

// causeColumns are the Cause component (ADR-0277 §SD1): the model call and
// tool call a coordinator says asked for the row. Stated, not verified.
var causeColumns = []column{
	{"cause-model-call", "stringArray", vocab.MembTrailCauseModelCall, readShapeFirst},
	{"cause-tool-call", "stringArray", vocab.MembTrailCauseToolCall, readShapeFirst},
	{"cause-tool-index", "u32Array", vocab.MembTrailCauseToolIndex, readShapeFirst},
}

// kindViews are the per-kind data marts, in the order they are created.
// The columns follow each DTO in trail/*_dto.go: the section is the one
// the DTO's tag names, `unit` fields read as first, the rest as list.
var kindViews = []kindView{
	{name: ViewModelCalls, kind: vocab.MembKindLlmCall, columns: []column{
		{"call-id", "stringArray", vocab.MembLlmCallId, readShapeFirst},
		{"parent", "stringArray", vocab.MembLlmCallParent, readShapeFirst},
		{"purpose", "symbol", vocab.MembLlmCallPurpose, readShapeScalar},
		{"sensitivity", "symbol", vocab.MembLlmCallSensitivity, readShapeScalar},
		{"model", "symbol", vocab.MembLlmCallModel, readShapeScalar},
		{"endpoint-host", "symbol", vocab.MembLlmCallEndpointHost, readShapeScalar},
		{"reported-model", "symbol", vocab.MembLlmCallReportedModel, readShapeScalar},
		{"provider-id", "stringArray", vocab.MembLlmCallProviderId, readShapeFirst},
		{"messages", "u32Array", vocab.MembLlmCallMessages, readShapeFirst},
		{"tools", "u32Array", vocab.MembLlmCallTools, readShapeFirst},
		{"tools-digest", "stringArray", vocab.MembLlmCallToolsDigest, readShapeFirst},
		{"max-tokens", "u32Array", vocab.MembLlmCallMaxTokens, readShapeFirst},
		{"prompt-bytes", "u64Array", vocab.MembLlmCallPromptBytes, readShapeFirst},
		{"completion-bytes", "u64Array", vocab.MembLlmCallCompletionBytes, readShapeFirst},
		{"input-tokens", "u32Array", vocab.MembLlmCallInputTokens, readShapeFirst},
		{"output-tokens", "u32Array", vocab.MembLlmCallOutputTokens, readShapeFirst},
		{"tool-calls", "u32Array", vocab.MembLlmCallToolCalls, readShapeFirst},
		{"finish-reason", "symbol", vocab.MembLlmCallFinishReason, readShapeScalar},
		{"elapsed-ms", "u64Array", vocab.MembLlmCallElapsedMs, readShapeFirst},
		{"incomplete", "bool", vocab.MembLlmCallIncomplete, readShapeScalar},
		{"refused", "bool", vocab.MembLlmCallRefused, readShapeScalar},
		{"error", "stringArray", vocab.MembLlmCallError, readShapeList},
		{"retention", "symbol", vocab.MembLlmCallRetention, readShapeScalar},
		{"messages-from", "u32Array", vocab.MembLlmCallRetainedFrom, readShapeFirst},
		{"history-hash", "stringArray", vocab.MembLlmCallHistoryHash, readShapeFirst},
		{"omit-from", "u32Array", vocab.MembLlmCallOmitFrom, readShapeFirst},
		{"omit-to", "u32Array", vocab.MembLlmCallOmitTo, readShapeFirst},
		{"cached-input-tokens", "u32Array", vocab.MembLlmCallCachedInputTokens, readShapeFirst},
		{"reasoning-tokens", "u32Array", vocab.MembLlmCallReasoningTokens, readShapeFirst},
		{"admission", "symbol", vocab.MembLlmCallAdmission, readShapeScalar},
		{"admission-rule", "symbol", vocab.MembLlmCallAdmissionRule, readShapeScalar},
		{"queued-ms", "u64Array", vocab.MembLlmCallQueuedMs, readShapeFirst},
		{"profile", "symbol", vocab.MembLlmCallProfile, readShapeScalar},
		{"route", "symbol", vocab.MembLlmCallRoute, readShapeScalar},
		{"tier", "u32Array", vocab.MembLlmCallTier, readShapeFirst},
		{"approval", "foreignKey", vocab.MembLlmCallApproval, readShapeScalar},
		{"request-entry", "foreignKey", vocab.MembLlmCallRequestEntry, readShapeScalar},
		{"verb", "symbol", vocab.MembLlmCallVerb, readShapeScalar},
		{"audio-media-type", "symbol", vocab.MembLlmCallAudioMediaType, readShapeScalar},
		{"audio-digest", "stringArray", vocab.MembLlmCallAudioDigest, readShapeFirst},
		{"audio-ms", "u64Array", vocab.MembLlmCallAudioMs, readShapeFirst},
		{"speakers", "u32Array", vocab.MembLlmCallSpeakers, readShapeFirst},
		{"served", "symbol", vocab.MembLlmCallServed, readShapeScalar},
		{"state-source", "symbol", vocab.MembLlmCallStateSource, readShapeScalar},
		{"place", "symbol", vocab.MembLlmCallPlace, readShapeScalar},
		{"evicted-tokens", "u32Array", vocab.MembLlmCallEvictedTokens, readShapeFirst},
		{"server-queue-ms", "u64Array", vocab.MembLlmCallServerQueueMs, readShapeFirst},
		{"read-tokens", "u32Array", vocab.MembLlmCallReadTokens, readShapeFirst},
		{"read-ms", "u64Array", vocab.MembLlmCallReadMs, readShapeFirst},
		{"answer-ms", "u64Array", vocab.MembLlmCallAnswerMs, readShapeFirst},
		{"reread-tokens", "u64Array", vocab.MembLlmCallRereadTokens, readShapeFirst},
		{"changed-tokens", "u64Array", vocab.MembLlmCallChangedTokens, readShapeFirst},
	}},
	{name: ViewModelMessages, kind: vocab.MembKindLlmMessage, columns: []column{
		{"call-id", "stringArray", vocab.MembLlmMessageCallId, readShapeFirst},
		{"ordinal", "u32Array", vocab.MembLlmMessageOrdinal, readShapeFirst},
		{"role", "symbol", vocab.MembLlmMessageRole, readShapeScalar},
		{"sensitivity", "symbol", vocab.MembLlmMessageSensitivity, readShapeScalar},
		{"bytes", "u64Array", vocab.MembLlmMessageBytes, readShapeFirst},
		{"digest", "stringArray", vocab.MembLlmMessageDigest, readShapeFirst},
		{"tool-call-id", "stringArray", vocab.MembLlmMessageToolCallId, readShapeFirst},
		{"tool-call-ids", "stringArray", vocab.MembLlmMessageToolCallIds, readShapeList},
		{"tool-names", "symbolArray", vocab.MembLlmMessageToolNames, readShapeList},
		{"images", "stringArray", vocab.MembLlmMessageImages, readShapeList},
		// The body (ADR-0264): present only on a kept conversation's rows.
		{"content", "textArray", vocab.MembLlmMessageContent, readShapeFirst},
		{"reasoning", "textArray", vocab.MembLlmMessageReasoning, readShapeFirst},
		{"tool-calls-json", "textArray", vocab.MembLlmMessageToolCalls, readShapeList},
	}},
	{name: ViewAgentActions, kind: vocab.MembKindAgentAction, columns: []column{
		{"key", "stringArray", vocab.MembAgentActionKey, readShapeFirst},
		{"target-instance", "u64Array", vocab.MembAgentActionInstance, readShapeFirst},
		{"target-app", "symbol", vocab.MembAgentActionApp, readShapeScalar},
		{"operation", "symbol", vocab.MembAgentActionOperation, readShapeScalar},
		{"effect", "symbol", vocab.MembAgentActionEffect, readShapeScalar},
		{"args-digest", "stringArray", vocab.MembAgentActionArgsDigest, readShapeFirst},
		{"decision", "symbol", vocab.MembAgentActionDecision, readShapeScalar},
		{"phase", "symbol", vocab.MembAgentActionPhase, readShapeScalar},
		{"reason", "stringArray", vocab.MembAgentActionReason, readShapeList},
		{"call-title", "stringArray", vocab.MembAgentActionCallTitle, readShapeList},
		{"call-reason", "stringArray", vocab.MembAgentActionCallReason, readShapeList},
		{"consent", "stringArray", vocab.MembAgentActionConsent, readShapeList},
		{"budget-left", "u32Array", vocab.MembAgentActionBudgetLeft, readShapeFirst},
		{"test", "bool", vocab.MembAgentActionTest, readShapeScalar},
		{"tainted", "bool", vocab.MembAgentActionTainted, readShapeScalar},
		{"confined", "bool", vocab.MembAgentActionConfined, readShapeScalar},
	}},
	{name: ViewAgentGrants, kind: vocab.MembKindAgentGrant, columns: []column{
		{"event", "symbol", vocab.MembAgentGrantEvent, readShapeScalar},
		{"request", "stringArray", vocab.MembAgentGrantRequest, readShapeFirst},
		{"plan", "stringArray", vocab.MembAgentGrantPlan, readShapeFirst},
		{"plan-digest", "stringArray", vocab.MembAgentGrantPlanDigest, readShapeFirst},
		{"entries", "stringArray", vocab.MembAgentGrantEntries, readShapeList},
		{"launches", "stringArray", vocab.MembAgentGrantLaunches, readShapeList},
		{"destinations", "stringArray", vocab.MembAgentGrantDestinations, readShapeList},
		{"calls-budget", "u32Array", vocab.MembAgentGrantCallsBudget, readShapeFirst},
		{"deadline-ms", "i64Array", vocab.MembAgentGrantDeadlineMs, readShapeFirst},
		{"decided-by", "symbol", vocab.MembAgentGrantDecidedBy, readShapeScalar},
		{"reason", "stringArray", vocab.MembAgentGrantReason, readShapeList},
	}},
	{name: ViewAgentCaptures, kind: vocab.MembKindAgentCapture, columns: []column{
		{"format", "symbol", vocab.MembAgentCaptureFormat, readShapeScalar},
		{"windows", "u64Array", vocab.MembAgentCaptureWindows, readShapeList},
		{"decision", "symbol", vocab.MembAgentCaptureDecision, readShapeScalar},
		{"policy", "symbol", vocab.MembAgentCapturePolicy, readShapeScalar},
		{"obligations", "stringArray", vocab.MembAgentCaptureObligations, readShapeList},
		{"spans-digest", "stringArray", vocab.MembAgentCaptureSpansDigest, readShapeFirst},
		{"digest", "stringArray", vocab.MembAgentCaptureDigest, readShapeFirst},
		{"bytes", "u64Array", vocab.MembAgentCaptureBytes, readShapeFirst},
		{"phase", "symbol", vocab.MembAgentCapturePhase, readShapeScalar},
		{"reason", "stringArray", vocab.MembAgentCaptureReason, readShapeList},
		{"confined", "bool", vocab.MembAgentCaptureConfined, readShapeScalar},
	}},
	{name: ViewAgentDisclosures, kind: vocab.MembKindAgentDisclosure, columns: []column{
		{"image", "stringArray", vocab.MembAgentDisclosureImage, readShapeFirst},
		{"digest", "stringArray", vocab.MembAgentDisclosureDigest, readShapeFirst},
		{"root-digest", "stringArray", vocab.MembAgentDisclosureRootDigest, readShapeFirst},
		{"source", "symbol", vocab.MembAgentDisclosureSource, readShapeScalar},
		{"width", "u32Array", vocab.MembAgentDisclosureWidth, readShapeFirst},
		{"height", "u32Array", vocab.MembAgentDisclosureHeight, readShapeFirst},
		{"bytes", "u64Array", vocab.MembAgentDisclosureBytes, readShapeFirst},
		{"level", "symbol", vocab.MembAgentDisclosureLevel, readShapeScalar},
		{"local-only", "bool", vocab.MembAgentDisclosureLocalOnly, readShapeScalar},
		{"decision", "symbol", vocab.MembAgentDisclosureDecision, readShapeScalar},
		{"decided-by", "symbol", vocab.MembAgentDisclosureDecidedBy, readShapeScalar},
		{"endpoint", "stringArray", vocab.MembAgentDisclosureEndpoint, readShapeList},
		{"reason", "stringArray", vocab.MembAgentDisclosureReason, readShapeList},
	}},
	{name: ViewHttpFetches, kind: vocab.MembKindHttpFetch, columns: []column{
		{"destination", "symbol", vocab.MembHttpFetchDestination, readShapeScalar},
		{"purpose", "symbol", vocab.MembHttpFetchPurpose, readShapeScalar},
		{"sensitivity", "symbol", vocab.MembHttpFetchSensitivity, readShapeScalar},
		{"method", "symbol", vocab.MembHttpFetchMethod, readShapeScalar},
		{"url", "stringArray", vocab.MembHttpFetchUrl, readShapeFirst},
		{"status", "u32Array", vocab.MembHttpFetchStatus, readShapeFirst},
		{"bytes", "u64Array", vocab.MembHttpFetchBytes, readShapeFirst},
		{"elapsed-ms", "u64Array", vocab.MembHttpFetchElapsedMs, readShapeFirst},
		{"tier", "u32Array", vocab.MembHttpFetchTier, readShapeFirst},
		{"refused", "bool", vocab.MembHttpFetchRefused, readShapeScalar},
		{"error", "stringArray", vocab.MembHttpFetchError, readShapeList},
	}},
	{name: ViewAdhocBundles, kind: vocab.MembKindAdhocDataset, columns: []column{
		{"operation", "symbol", vocab.MembAdhocDatasetOperation, readShapeScalar},
		{"outcome", "symbol", vocab.MembAdhocDatasetOutcome, readShapeScalar},
		{"reason", "stringArray", vocab.MembAdhocDatasetReason, readShapeList},
		{"bundle", "symbol", vocab.MembAdhocDatasetBundle, readShapeScalar},
		{"revision", "u64Array", vocab.MembAdhocDatasetRevision, readShapeFirst},
		{"owner-app", "symbol", vocab.MembAdhocDatasetOwnerApp, readShapeScalar},
		{"owner-instance", "u64Array", vocab.MembAdhocDatasetOwnerInstance, readShapeFirst},
		{"local-names", "stringArray", vocab.MembAdhocDatasetLocalNames, readShapeList},
		{"aliases", "stringArray", vocab.MembAdhocDatasetAliases, readShapeList},
		{"handles", "stringArray", vocab.MembAdhocDatasetHandles, readShapeList},
		{"rows", "u64Array", vocab.MembAdhocDatasetRows, readShapeList},
		{"bytes", "u64Array", vocab.MembAdhocDatasetBytes, readShapeList},
		{"stream-digests", "stringArray", vocab.MembAdhocDatasetStreamDigests, readShapeList},
		{"document-digest", "stringArray", vocab.MembAdhocDatasetDocumentDigest, readShapeFirst},
		{"attested", "bool", vocab.MembAdhocDatasetAttested, readShapeScalar},
		{"in-flight", "bool", vocab.MembAdhocDatasetInFlight, readShapeScalar},
		{"document", "stringArray", vocab.MembAdhocDatasetDocument, readShapeFirst},
		{"source-sql", "stringArray", vocab.MembAdhocDatasetSourceSql, readShapeFirst},
		{"input-handles", "stringArray", vocab.MembAdhocDatasetInputHandles, readShapeList},
		{"input-aliases", "stringArray", vocab.MembAdhocDatasetInputAliases, readShapeList},
		{"input-digests", "stringArray", vocab.MembAdhocDatasetInputDigests, readShapeList},
		{"column-datasets", "u32Array", vocab.MembAdhocDatasetColumnDatasets, readShapeList},
		{"column-names", "stringArray", vocab.MembAdhocDatasetColumnNames, readShapeList},
		{"column-types", "stringArray", vocab.MembAdhocDatasetColumnTypes, readShapeList},
		{"column-nulls", "u64Array", vocab.MembAdhocDatasetColumnNulls, readShapeList},
		{"column-distinct", "u64Array", vocab.MembAdhocDatasetColumnDistinct, readShapeList},
	}},
	{name: ViewLadingPublishes, kind: vocab.MembKindLadingPublish, columns: []column{
		{"tag", "u64Array", vocab.MembLadingPublishTag, readShapeFirst},
		{"mount", "u64Array", vocab.MembLadingPublishMount, readShapeFirst},
		{"snapshot", "u64Array", vocab.MembLadingPublishSnapshot, readShapeFirst},
		{"name", "stringArray", vocab.MembLadingPublishName, readShapeFirst},
		{"ttl-days", "u32Array", vocab.MembLadingPublishTtlDays, readShapeFirst},
		{"tier", "symbol", vocab.MembLadingPublishTier, readShapeScalar},
		{"confined", "bool", vocab.MembLadingPublishConfined, readShapeScalar},
		{"decision", "symbol", vocab.MembLadingPublishDecision, readShapeScalar},
		{"reason", "stringArray", vocab.MembLadingPublishReason, readShapeList},
		{"paths", "stringArray", vocab.MembLadingPublishPaths, readShapeList},
		{"digests", "stringArray", vocab.MembLadingPublishDigests, readShapeList},
		{"bytes", "u64Array", vocab.MembLadingPublishBytes, readShapeFirst},
	}},
	{name: ViewAuditEvents, kind: vocab.MembKindAuditEvent, columns: []column{
		{"domain", "symbol", vocab.MembAuditEventDomain, readShapeScalar},
		{"action", "symbol", vocab.MembAuditEventAction, readShapeScalar},
		{"outcome", "symbol", vocab.MembAuditEventOutcome, readShapeScalar},
		{"principal", "stringArray", vocab.MembAuditEventPrincipal, readShapeFirst},
		{"principal-by", "symbol", vocab.MembAuditEventPrincipalBy, readShapeScalar},
		{"principal-via", "symbol", vocab.MembAuditEventPrincipalVia, readShapeScalar},
		{"origin-by", "symbol", vocab.MembAuditEventOriginBy, readShapeScalar},
		{"purpose", "symbol", vocab.MembAuditEventPurpose, readShapeScalar},
		{"node", "symbol", vocab.MembAuditEventNode, readShapeScalar},
		{"subject", "u64Array", vocab.MembAuditEventSubject, readShapeFirst},
		{"retention", "symbol", vocab.MembAuditEventRetention, readShapeScalar},
		{"ref-types", "stringArray", vocab.MembAuditEventRefTypes, readShapeList},
		{"ref-values", "stringArray", vocab.MembAuditEventRefValues, readShapeList},
		{"attr-keys", "stringArray", vocab.MembAuditEventAttrKeys, readShapeList},
		{"attr-values", "stringArray", vocab.MembAuditEventAttrValues, readShapeList},
	}, computed: []output{
		// The entity a state-changing event changed is its first
		// reference (ADR-0296, the Update of 2026-10-31).
		{"if(length({ref-types}) = 0, '', concat(arrayElement({ref-types}, 1), ':', arrayElement({ref-values}, 1)))", "entity", "s"},
	}},
	{name: ViewCoverageBuilds, kind: vocab.MembKindCoverageBuild, columns: []column{
		{"meta-hash", "symbol", vocab.MembCoverageBuildMetaHash, readShapeScalar},
		{"mode", "symbol", vocab.MembCoverageBuildMode, readShapeScalar},
		{"granularity", "symbol", vocab.MembCoverageBuildGranularity, readShapeScalar},
		{"units", "u64Array", vocab.MembCoverageBuildUnits, readShapeFirst},
		{"stmts", "u64Array", vocab.MembCoverageBuildStmts, readShapeFirst},
		{"funcs", "u64Array", vocab.MembCoverageBuildFuncs, readShapeFirst},
		{"pkgs", "u64Array", vocab.MembCoverageBuildPkgs, readShapeFirst},
		{"build-id", "symbol", vocab.MembCoverageBuildId, readShapeScalar},
		{"vcs-revision", "symbol", vocab.MembCoverageBuildVcsRevision, readShapeScalar},
		{"vcs-modified", "bool", vocab.MembCoverageBuildVcsModified, readShapeScalar},
	}},
	{name: ViewCoverageFuncs, kind: vocab.MembKindCoverageFunc, columns: []column{
		{"meta-hash", "symbol", vocab.MembCoverageFuncMetaHash, readShapeScalar},
		{"pkg", "symbol", vocab.MembCoverageFuncPkg, readShapeScalar},
		{"name", "stringArray", vocab.MembCoverageFuncName, readShapeFirst},
		{"file", "symbol", vocab.MembCoverageFuncFile, readShapeScalar},
		{"lit", "bool", vocab.MembCoverageFuncLit, readShapeScalar},
		{"unit-base", "u32Array", vocab.MembCoverageFuncUnitBase, readShapeFirst},
		{"units", "u32Array", vocab.MembCoverageFuncUnits, readShapeFirst},
		{"stmts", "u32Array", vocab.MembCoverageFuncStmts, readShapeFirst},
		{"unit-st-line", "u32Array", vocab.MembCoverageFuncUnitStLine, readShapeList},
		{"unit-en-line", "u32Array", vocab.MembCoverageFuncUnitEnLine, readShapeList},
		{"unit-stmts", "u32Array", vocab.MembCoverageFuncUnitStmts, readShapeList},
	}},
	{name: ViewCoverageSamples, kind: vocab.MembKindCoverageSample, columns: []column{
		{"meta-hash", "symbol", vocab.MembCoverageSampleMetaHash, readShapeScalar},
		{"seq", "u64Array", vocab.MembCoverageSampleSeq, readShapeFirst},
		{"units", "u32Set", vocab.MembCoverageSampleUnits, readShapeList},
		{"covered-units", "u64Array", vocab.MembCoverageSampleCovUnits, readShapeFirst},
		{"covered-stmts", "u64Array", vocab.MembCoverageSampleCovStmts, readShapeFirst},
		{"covered-funcs", "u64Array", vocab.MembCoverageSampleCovFuncs, readShapeFirst},
	}},
	{name: ViewCoverageAgentApplies, kind: vocab.MembKindCoverageAgentApply, columns: []column{
		{"meta-hash", "symbol", vocab.MembCoverageAgentApplyMetaHash, readShapeScalar},
		{"frame", "u64Array", vocab.MembCoverageAgentApplyFrame, readShapeFirst},
		{"units", "u32Set", vocab.MembCoverageAgentApplyUnits, readShapeList},
		{"changed-units", "u64Array", vocab.MembCoverageAgentApplyChanged, readShapeFirst},
		{"changed-funcs", "u64Array", vocab.MembCoverageAgentApplyFuncs, readShapeFirst},
		{"operation", "symbol", vocab.MembCoverageAgentApplyOperation, readShapeScalar},
		{"phase", "symbol", vocab.MembCoverageAgentApplyPhase, readShapeScalar},
		{"cost-us", "u64Array", vocab.MembCoverageAgentApplyCostUs, readShapeFirst},
	}},
	// The run row is hand-written (chstore.WriteRuntimeStart); its
	// attributes sit on the same sections and channel the trail's do, and
	// its delegation on the trail's own memberships, which the context
	// columns read.
	{name: ViewRuns, kind: vocab.MembKindRuntimeRun, columns: []column{
		{"hostname", "symbol", vocab.MembRunHostname, readShapeScalar},
		{"pid", "u64Array", vocab.MembRunPid, readShapeFirst},
		{"go-version", "symbol", vocab.MembRunGoVersion, readShapeScalar},
		{"vcs-revision", "symbol", vocab.MembRunVcsRevision, readShapeScalar},
		{"vcs-modified", "bool", vocab.MembRunVcsModified, readShapeScalar},
		{"vcs-build-info", "stringArray", vocab.MembRunVcsBuildInfo, readShapeFirst},
		{"module-path", "symbol", vocab.MembRunModulePath, readShapeScalar},
		{"build-id", "symbol", vocab.MembRunBuildId, readShapeScalar},
		{"driver", "symbol", vocab.MembRunDriver, readShapeScalar},
		{"driver-job", "symbol", vocab.MembRunDriverJob, readShapeScalar},
		{"driver-attempt", "u64Array", vocab.MembRunDriverAttempt, readShapeFirst},
		{"driver-job-kind", "symbol", vocab.MembRunDriverJobKind, readShapeScalar},
	}},
}

// withCause names the kinds whose rows may carry a Cause component.
var withCause = map[string]bool{
	ViewAgentActions:     true,
	ViewAgentGrants:      true,
	ViewAgentCaptures:    true,
	ViewAgentDisclosures: true,
	ViewAdhocBundles:     true,
}

// composer carries what one composition needs: the database the views go
// into, the facts table they read, the minter, and the schemas of the
// views composed so far, which later views read through placeholders.
type composer struct {
	database string
	table    string
	mint     minter
	schemas  map[string][]Column
}

// Compose returns every view over database.table, in creation order: the
// per-kind data marts first, then the timeline over them, then the
// aggregates over those. Empty arguments select the facts table's defaults
// (factsschema). The views are created in the table's database under fixed
// names, so one database holds the views of one facts table.
//
// Each statement is CREATE OR REPLACE and stamped (see [Stamp]): posting
// the list again re-expands every view against the functions installed
// now, which is the whole refresh. The read surface (lwsqlsurface) must be
// installed before, and the facts table must exist.
func Compose(database string, table string) (views []View, err error) {
	if database == "" {
		database = factsschema.DatabaseName
	}
	if table == "" {
		table = factsschema.TableName
	}
	return ComposeFrom(database, database+"."+table)
}

// ComposeFrom is [Compose] with the views in database reading source, a
// database-qualified relation that returns the facts columns — the read
// table of ADR-0402 §SD3, which may be a view in another database. Empty
// arguments select the facts table's defaults.
func ComposeFrom(database string, source string) (views []View, err error) {
	if database == "" {
		database = factsschema.DatabaseName
	}
	if source == "" {
		source = factsschema.QualifiedTableName
	}
	m, err := newMinter()
	if err != nil {
		return nil, err
	}
	inst := &composer{database: database, table: source, mint: m, schemas: map[string][]Column{}}
	for _, kv := range kindViews {
		var v View
		v, err = inst.kindView(kv)
		if err != nil {
			return nil, eb.Build().Str("view", kv.name).Errorf("trailviews: %w", err)
		}
		views = append(views, v)
	}
	for _, d := range []struct {
		name    string
		sources []string
		outputs []output
		body    string
		// mart: the view's rows are its first source's facts rows, 1:1,
		// and it passes the facts backbone through from the alias `s`.
		mart bool
	}{
		{ViewTimeline, kindViewNames(), nil, "", false},
		{ViewActionOutcomes, []string{ViewAgentActions}, outcomesOutputs, outcomesBody, false},
		{ViewConversations, []string{ViewTimeline, ViewActionOutcomes}, conversationsOutputs, conversationsBody, false},
		{ViewTasks, []string{ViewTimeline, ViewActionOutcomes}, tasksOutputs, tasksBody, false},
		{ViewCoverageJobSamples, []string{ViewCoverageSamples, ViewRuns}, jobSamplesOutputs, jobSamplesBody, true},
		{ViewAuditEntities, []string{ViewAuditEvents}, auditEntitiesOutputs, auditEntitiesBody, false},
	} {
		var v View
		if d.name == ViewTimeline {
			v, err = inst.timeline()
		} else {
			v, err = inst.derived(d.name, d.sources, d.outputs, d.body, d.mart)
		}
		if err != nil {
			return nil, eb.Build().Str("view", d.name).Errorf("trailviews: %w", err)
		}
		views = append(views, v)
	}
	v, err := inst.mart(ViewReviews, ViewAuditEvents, reviewsPassThrough, reviewsOutputs, reviewsWhere)
	if err != nil {
		return nil, eb.Build().Str("view", ViewReviews).Errorf("trailviews: %w", err)
	}
	views = append(views, v)
	return views, nil
}

// Statements is the functions ([FunctionStatements]) and then [Compose],
// as bare statements, for an executor that posts one at a time: a view may
// call a function, and ClickHouse resolves it when the view is created.
func Statements(database string, table string) (stmts []string, err error) {
	if database == "" {
		database = factsschema.DatabaseName
	}
	if table == "" {
		table = factsschema.TableName
	}
	return StatementsFrom(database, database+"."+table)
}

// StatementsFrom is [Statements] with the views in database reading source
// ([ComposeFrom]).
func StatementsFrom(database string, source string) (stmts []string, err error) {
	views, err := ComposeFrom(database, source)
	if err != nil {
		return nil, err
	}
	fns := FunctionStatements()
	stmts = make([]string, 0, len(fns)+len(views))
	stmts = append(stmts, fns...)
	for _, v := range views {
		stmts = append(stmts, v.Sql)
	}
	return stmts, nil
}

func kindViewNames() (names []string) {
	for _, kv := range kindViews {
		names = append(names, kv.name)
	}
	return names
}

// createView wraps an expanded SELECT, closes it with [viewSettings] and
// stamps it. The SELECT is what was expanded; the DDL around it is not part
// of the grammar the passes read.
func (inst *composer) createView(name string, sel string) (sql string) {
	return fmt.Sprintf("CREATE OR REPLACE VIEW %s.%s AS\n%s\nSETTINGS %s\nCOMMENT %s", inst.database, name, sel, viewSettings, Stamp().Literal())
}

// viewSettings closes every view's SELECT, so it applies to any statement
// that reads the view, whoever wrote it.
//
// read_in_order_use_virtual_row = 0: ClickHouse 26.8 fails a read of these
// views that filters and orders by the facts timestamp — Code 48, "Method
// createColumn is not implemented for data type Function(…): While
// executing VirtualRowTransform" — when the columns it reads are decoded
// with a lambda; 26.9 runs the same statement. The virtual row is an
// optimization of the in-order merge of parts, and the read is in order
// without it. A reader held at readonly = 1 does not get a view's settings
// (the server reads the view and leaves them out), so such a reader on 26.8
// sets it in its profile.
const viewSettings = "read_in_order_use_virtual_row = 0"

// backboneColumns are the facts backbone a data mart passes through, under
// the facts table's physical names.
func backboneColumns() (cols []Column, err error) {
	names := factsColumnNames()
	for _, b := range backbone {
		found := false
		for _, n := range names {
			if strings.HasPrefix(n, b.prefix) {
				cols = append(cols, Column{Name: b.name, Physical: n, Backbone: true})
				found = true
				break
			}
		}
		if !found {
			return nil, eb.Build().Str("column", b.prefix).Errorf("trailviews: backbone column not in the facts schema")
		}
	}
	return cols, nil
}

// kindView composes one per-kind data mart: authored with handles, LW_GET
// and LW_PLAIN, then expanded against the facts schema.
func (inst *composer) kindView(kv kindView) (v View, err error) {
	cols := make([]column, 0, len(contextColumns)+len(causeColumns)+len(kv.columns))
	cols = append(cols, contextColumns...)
	if withCause[kv.name] {
		cols = append(cols, causeColumns...)
	}
	cols = append(cols, kv.columns...)

	schema, err := backboneColumns()
	if err != nil {
		return View{}, err
	}
	b := strings.Builder{}
	fmt.Fprintf(&b, "SELECT\n  %s,\n  %s,\n  %s", hId, hTs, hNaturalKey)
	for _, c := range cols {
		var ctype, minted string
		ctype, err = c.canonicalType()
		if err != nil {
			return View{}, eb.Build().Str("column", c.name).Errorf("%w", err)
		}
		minted, err = output{expr: read(c), name: c.name, ctype: ctype}.mint()
		if err != nil {
			return View{}, err
		}
		fmt.Fprintf(&b, ",\n  %s", minted)
		var col Column
		col, err = inst.mint.column(c.name, ctype)
		if err != nil {
			return View{}, err
		}
		schema = append(schema, col)
	}
	for _, o := range kv.computed {
		var minted string
		o.expr, err = ownReads(o.expr, cols)
		if err != nil {
			return View{}, eb.Build().Str("column", o.name).Errorf("%w", err)
		}
		minted, err = o.mint()
		if err != nil {
			return View{}, err
		}
		fmt.Fprintf(&b, ",\n  %s", minted)
		var col Column
		col, err = inst.mint.column(o.name, o.ctype)
		if err != nil {
			return View{}, err
		}
		schema = append(schema, col)
	}
	// The kind test stays an id: has() over the membership lane takes a
	// literal, and it is the term the skip index prunes on.
	fmt.Fprintf(&b, "\nFROM %s\nWHERE has(%s, %d)", inst.table, hSymLr, kv.kind.GetId().Value())

	sel, err := prepare(b.String(), inst.table)
	if err != nil {
		return View{}, err
	}
	inst.schemas[kv.name] = schema
	return View{Name: kv.name, Sql: inst.createView(kv.name, sel), Columns: schema}, nil
}

// ownReads replaces each `{name}` in expr with the authored read of the
// view's column of that name.
func ownReads(expr string, cols []column) (out string, err error) {
	out = placeholder.ReplaceAllStringFunc(expr, func(m string) string {
		name := m[1 : len(m)-1]
		for _, c := range cols {
			if c.name == name {
				return read(c)
			}
		}
		if err == nil {
			err = eb.Build().Str("column", name).Errorf("trailviews: the view has no such column")
		}
		return m
	})
	return out, err
}

// membName is the spelling a membership is named by in an LW_ call: the
// registry's own folded natural key, which the extraction pass resolves
// back to the id before the statement ships (ADR-0171 §SD4).
func membName(m registry.RegisteredNaturalKey) (name string) {
	return string(m.GetNaturalKey())
}

// read renders one column's read expression, authored.
func read(c column) (expr string) {
	switch c.shape {
	case readShapeScalar:
		return fmt.Sprintf("LW_GET('%s', '%s', '%s')", c.section, membName(c.memb), plainChannel)
	case readShapeFirst:
		return fmt.Sprintf("arrayElement(LW_GET_LIST('%s', '%s', '%s'), 1)", c.section, membName(c.memb), plainChannel)
	default:
		return fmt.Sprintf("LW_GET_LIST('%s', '%s', '%s')", c.section, membName(c.memb), plainChannel)
	}
}

// membershipIds resolves the names the views use, over the runtime
// vocabulary — the one vocabulary the trail writes.
type membershipIds struct{}

// LookupMembership is constructsql.MembershipIdsI.
func (membershipIds) LookupMembership(name string) (id uint64, err error) {
	e, err := vocab.NkRegistry.Lookup(naming.StylableName(name))
	if err != nil {
		return 0, eb.Build().Str("name", name).Errorf("trailviews: membership is not in the runtime vocabulary: %w", err)
	}
	return e.GetId().Value(), nil
}

// prepare rewrites an authored per-kind SELECT into the one a view stores:
// handles to physical names, LW_GET calls to the read-back expressions,
// LW_PLAIN calls to minted aliases. All resolve against the trail store's
// generated schema, so a misspelled handle or section fails here rather
// than on the server.
//
// Handles first: the later passes emit physical names, which contain
// colons, and the handle resolver must not read one as a handle.
func prepare(sql string, table string) (out string, err error) {
	database, _, qualified := strings.Cut(table, ".")
	if !qualified || database == "" {
		return "", eb.Build().Str("table", table).Errorf("trailviews: table is not database-qualified")
	}
	resolver := lwsql.NewResolver(passes.NewStaticSchemaProvider(
		map[string][]string{table: factsColumnNames()}))
	return applyPasses(sql,
		passes.ResolveColumnNames(resolver, database, nil),
		constructsql.ExtractExpandPassWithIds(resolver, membershipIds{}, database),
		constructsql.ExpandPass,
	)
}

func applyPasses(sql string, ps ...nanopass.Pass) (out string, err error) {
	out = sql
	for _, pass := range ps {
		out, err = pass.Apply(grammarenv.NewEnvironment(), out)
		if err != nil {
			return "", eb.Build().Str("pass", pass.Name).Errorf("trailviews: pass failed: %w", err)
		}
	}
	return out, nil
}

// factsColumnNames is the facts table's physical column list off the trail
// store's generated Arrow schema — the one its writes go through.
func factsColumnNames() (names []string) {
	fields := factsdml.CreateSchemaFacts().Fields()
	names = make([]string, 0, len(fields))
	for i := range fields {
		names = append(names, fields[i].Name)
	}
	return names
}

// placeholder is `{name}`: a column of a source view, by logical name.
var placeholder = regexp.MustCompile(`\{([a-z0-9-]+)\}`)

// resolve replaces each placeholder in sql with the quoted physical name the
// source views selected that column as. A name must mean one column across
// the sources: two sources spelling it with different types is an error,
// as is a name no source has.
func (inst *composer) resolve(sql string, sources []string) (out string, err error) {
	byName := map[string]Column{}
	for _, s := range sources {
		for _, c := range inst.schemas[s] {
			if prev, ok := byName[c.Name]; ok && prev.Physical != c.Physical {
				return "", eb.Build().Str("column", c.Name).Str("view", s).Errorf("trailviews: column means two things across the sources")
			}
			byName[c.Name] = c
		}
	}
	out = placeholder.ReplaceAllStringFunc(sql, func(m string) string {
		name := m[1 : len(m)-1]
		c, ok := byName[name]
		if !ok {
			if err == nil {
				err = eb.Build().Str("column", name).Errorf("trailviews: no source view has the column")
			}
			return m
		}
		return `"` + c.Physical + `"`
	})
	return out, err
}

// projection renders outputs as minted projection items and records the
// schema they produce.
func (inst *composer) projection(outputs []output) (items []string, schema []Column, err error) {
	for _, o := range outputs {
		var item string
		item, err = o.mint()
		if err != nil {
			return nil, nil, err
		}
		var col Column
		col, err = inst.mint.column(o.name, o.ctype)
		if err != nil {
			return nil, nil, err
		}
		items = append(items, item)
		schema = append(schema, col)
	}
	return items, schema, nil
}

// derived composes an aggregate: body is a SELECT whose projection is the
// `%[1]s` verb, reading its sources through placeholders.
func (inst *composer) derived(name string, sources []string, outputs []output, body string, mart bool) (v View, err error) {
	items, schema, err := inst.projection(outputs)
	if err != nil {
		return View{}, err
	}
	if mart {
		// A data mart keeps the facts backbone under its physical names,
		// as the per-kind views do; the body aliases its facts source `s`.
		bb, berr := backboneColumns()
		if berr != nil {
			return View{}, berr
		}
		raw := make([]string, 0, len(bb))
		for _, c := range bb {
			raw = append(raw, `s."`+c.Physical+`"`)
		}
		items = append(raw, items...)
		schema = append(bb, schema...)
	}
	sql := fmt.Sprintf(body, "  "+strings.Join(items, ",\n  "), inst.database)
	sql, err = inst.resolve(sql, sources)
	if err != nil {
		return View{}, err
	}
	sql, err = applyPasses(sql, constructsql.ExpandPass)
	if err != nil {
		return View{}, err
	}
	inst.schemas[name] = schema
	return View{Name: name, Sql: inst.createView(name, sql), Columns: schema}, nil
}

// mart composes a data mart over one source view: the named source
// columns passed through unchanged — the backbone among them, so the rows
// stay keyed by the facts id — then the minted outputs, over the source
// rows the where clause selects.
func (inst *composer) mart(name string, source string, passThrough []string, outputs []output, where string) (v View, err error) {
	var schema []Column
	refs := make([]string, 0, len(passThrough))
	for _, n := range passThrough {
		found := false
		for _, c := range inst.schemas[source] {
			if c.Name == n {
				schema = append(schema, c)
				found = true
				break
			}
		}
		if !found {
			return View{}, eb.Build().Str("column", n).Str("view", source).Errorf("trailviews: the source view has no such column")
		}
		refs = append(refs, "{"+n+"}")
	}
	items, s, err := inst.projection(outputs)
	if err != nil {
		return View{}, err
	}
	schema = append(schema, s...)
	sql := fmt.Sprintf("SELECT\n  %s,\n  %s\nFROM %s.%s\nWHERE %s", strings.Join(refs, ", "), strings.Join(items, ",\n  "), inst.database, source, where)
	sql, err = inst.resolve(sql, []string{source})
	if err != nil {
		return View{}, err
	}
	sql, err = applyPasses(sql, constructsql.ExpandPass)
	if err != nil {
		return View{}, err
	}
	inst.schemas[name] = schema
	return View{Name: name, Sql: inst.createView(name, sql), Columns: schema}, nil
}

// headlineChars bounds the text a headline quotes, so a timeline row stays
// one scannable line; the full text is in the `text` column.
const headlineChars = 160

// timelineContext are the columns every timeline branch passes through
// unchanged from its per-kind view: the facts backbone and the context.
var timelineContext = []string{"id", "ts", "natural-key", "run", "app", "instance", "conversation", "turn", "round", "task", "task-epoch", "task-call"}

// timelineBranch is one kind's contribution to the timeline: the view it
// reads and the shared outputs computed from that view's columns.
type timelineBranch struct {
	view string
	kind string
	// ref, seq, parentRef, status, subject, headline, text, confined,
	// tainted, tokensIn, tokensOut, elapsedMs — in that order.
	exprs [12]string
}

// timelineShape names and types the computed timeline columns, in the
// order every branch's exprs follows.
var timelineShape = []struct{ name, ctype string }{
	{"ref", "s"}, {"seq", "u32"}, {"parent-ref", "s"}, {"status", "s"}, {"subject", "s"},
	{"headline", "s"}, {"text", "s"}, {"confined", "b"}, {"tainted", "b"},
	{"tokens-in", "u64"}, {"tokens-out", "u64"}, {"elapsed-ms", "u64"},
}

// timelineBranches are the per-kind branches. `headline` is a one-line
// summary built from the row's own columns; `text` the longer text where
// the kind has one (a message body, a grant plan, a call's title);
// `subject` what the event is about (a purpose, an app.operation, a
// destination); `ref` the row's own identifier and `parent-ref` what it
// hangs off, so a reader can walk from an action to the model call that
// asked for it. Order by (ts, seq): a call's messages share its timestamp
// and seq is their ordinal.
var timelineBranches = []timelineBranch{
	{ViewModelCalls, "llmCall", [12]string{
		"{call-id}", "{round}", "{parent}",
		"multiIf({refused}, 'refused', length({error}) > 0, 'failed', {incomplete}, 'incomplete', {finish-reason})",
		"{purpose}",
		"concat('model call ', {purpose}, ' -> ', {model}, ' (', toString({input-tokens}), ' in / ', toString({output-tokens}), ' out, ', " +
			"toString({tool-calls}), ' tool calls, ', toString({elapsed-ms}), ' ms, ', {finish-reason}, " +
			"if({refused}, ', REFUSED', if(length({error}) > 0, ', FAILED', '')), if({incomplete}, ', INCOMPLETE', ''), ')')",
		"arrayStringConcat({error}, ' | ')",
		"{sensitivity} = 'confined'", "false", "{input-tokens}", "{output-tokens}", "{elapsed-ms}",
	}},
	{ViewModelMessages, "llmMessage", [12]string{
		"concat({call-id}, '#', toString({ordinal}))", "{ordinal}", "{call-id}", "{role}", "{role}",
		fmt.Sprintf("concat({role}, ' message #', toString({ordinal}), "+
			"if(length({tool-names}) > 0, concat(' [', arrayStringConcat({tool-names}, ', '), ']'), ''), "+
			"if({content} != '', concat(': ', substringUTF8(replaceAll({content}, '\\n', ' '), 1, %d)), "+
			"concat(' (', toString({bytes}), ' bytes, text not kept)')))", headlineChars),
		"{content}", "{sensitivity} = 'confined'", "false", "0", "0", "0",
	}},
	{ViewAgentActions, "agentAction", [12]string{
		"{key}", "0", "{cause-model-call}", "{phase}", "concat({target-app}, '.', {operation})",
		"concat({operation}, ' on ', {target-app}, '#', toString({target-instance}), ' [', {effect}, '] ', {decision}, ' -> ', {phase}, " +
			"if(length({call-title}) > 0, concat(': ', arrayStringConcat({call-title}, ' ')), ''), " +
			"if(length({reason}) > 0, concat(' (', arrayStringConcat({reason}, ' | '), ')'), ''))",
		"arrayStringConcat(arrayConcat({call-title}, {call-reason}), '\\n')",
		"{confined}", "{tainted}", "0", "0", "0",
	}},
	{ViewAgentGrants, "agentGrant", [12]string{
		"{plan-digest}", "0", "{cause-model-call}", "{event}", "{event}",
		fmt.Sprintf("concat('grant ', {event}, if({decided-by} != '', concat(' by ', {decided-by}), ''), "+
			"if({plan} != '', concat(': ', substringUTF8(replaceAll({plan}, '\\n', ' '), 1, %d)), ''), "+
			"if(length({destinations}) > 0, concat(' [', arrayStringConcat({destinations}, ', '), ']'), ''))", headlineChars),
		"{plan}", "false", "false", "0", "0", "0",
	}},
	{ViewAgentCaptures, "agentCapture", [12]string{
		"{digest}", "0", "{cause-model-call}", "{phase}", "{format}",
		"concat('capture ', {format}, ' of ', toString(length({windows})), ' window(s) ', {decision}, ' -> ', {phase}, " +
			"if(length({reason}) > 0, concat(' (', arrayStringConcat({reason}, ' | '), ')'), ''))",
		"''", "{confined}", "true", "0", "0", "0",
	}},
	{ViewAgentDisclosures, "agentDisclosure", [12]string{
		"{digest}", "0", "{cause-model-call}", "{decision}", "{source}",
		"concat('disclosure of ', {source}, ' image at level ', {level}, ' ', {decision}, " +
			"if({decided-by} != '', concat(' by ', {decided-by}), ''), " +
			"if(length({endpoint}) > 0, concat(' to ', arrayStringConcat({endpoint}, ', ')), ''))",
		"arrayStringConcat({reason}, ' | ')", "{local-only}", "false", "0", "0", "0",
	}},
	{ViewHttpFetches, "httpFetch", [12]string{
		"{url}", "0", "''", "if({refused}, 'refused', toString({status}))", "{destination}",
		"concat({method}, ' ', {destination}, ' ', {url}, ' -> ', if({refused}, 'refused', toString({status})), " +
			"' (', toString({bytes}), ' bytes, ', toString({elapsed-ms}), ' ms)')",
		"arrayStringConcat({error}, ' | ')", "{sensitivity} = 'confined'", "false", "0", "0", "{elapsed-ms}",
	}},
	{ViewAdhocBundles, "adhocDataset", [12]string{
		"{document-digest}", "0", "{cause-model-call}", "{outcome}", "{bundle}",
		"concat('bundle ', {bundle}, ' ', {operation}, ' r', toString({revision}), ' -> ', {outcome}, " +
			"if(length({local-names}) > 0, concat(' [', arrayStringConcat({local-names}, ', '), ']'), ''), " +
			"if({attested}, ' (attested)', ''), " +
			"if(length({reason}) > 0, concat(' (', arrayStringConcat({reason}, ' | '), ')'), ''))",
		"arrayStringConcat({reason}, ' | ')", "false", "false", "0", "0", "0",
	}},
	{ViewLadingPublishes, "ladingPublish", [12]string{
		"toString({mount})", "0", "''", "{decision}", "{name}",
		"concat('lading publish ', {name}, ' (', toString(length({paths})), ' file(s), ', toString({bytes}), ' bytes) -> ', {decision}, " +
			"if(length({reason}) > 0, concat(' (', arrayStringConcat({reason}, ' | '), ')'), ''))",
		"arrayStringConcat({reason}, ' | ')", "{confined}", "false", "0", "0", "0",
	}},
	{ViewAuditEvents, "auditEvent", [12]string{
		"{principal}", "0", "''", "{outcome}", "concat({domain}, '.', {action})",
		"concat({domain}, ' ', {action}, ' -> ', {outcome}, " +
			"if({subject} != 0, concat(' subject ', toString({subject})), ''), " +
			"if({principal} != '', concat(' by ', {principal}, ' (', {principal-by}, ')'), ''), " +
			"if(length({ref-types}) > 0, concat(' [', arrayStringConcat(arrayMap((rt, rv) -> concat(rt, ':', rv), {ref-types}, {ref-values}), ', '), ']'), ''))",
		"arrayStringConcat(arrayMap((k, v) -> concat(k, '=', v), {attr-keys}, {attr-values}), ' | ')", "false", "false", "0", "0", "0",
	}},
}

// timeline composes the unified timeline: one row per trail event of any
// kind, in a shared shape — a data mart over all of them, since the
// per-kind sets are disjoint and each keeps its facts row's backbone.
//
// The `kind` column carries the trail's own kind label (llmCall,
// agentAction, …), not a view name.
func (inst *composer) timeline() (v View, err error) {
	var branches []string
	var schema []Column
	for i, br := range timelineBranches {
		outputs := []output{{"'" + br.kind + "'", "kind", "s"}}
		for j, shape := range timelineShape {
			outputs = append(outputs, output{br.exprs[j], shape.name, shape.ctype})
		}
		items, s, perr := inst.projection(outputs)
		if perr != nil {
			return View{}, perr
		}
		ctx := make([]string, 0, len(timelineContext))
		for _, c := range timelineContext {
			ctx = append(ctx, "{"+c+"}")
		}
		sel := fmt.Sprintf("SELECT\n  %s,\n  %s\nFROM %s.%s", strings.Join(ctx, ", "), strings.Join(items, ",\n  "), inst.database, br.view)
		sel, err = inst.resolve(sel, []string{br.view})
		if err != nil {
			return View{}, eb.Build().Str("branch", br.view).Errorf("%w", err)
		}
		branches = append(branches, sel)
		if i == 0 {
			for _, c := range timelineContext {
				for _, sc := range inst.schemas[br.view] {
					if sc.Name == c {
						schema = append(schema, sc)
					}
				}
			}
			schema = append(schema, s...)
		}
	}
	sql, err := applyPasses(strings.Join(branches, "\nUNION ALL\n"), constructsql.ExpandPass)
	if err != nil {
		return View{}, err
	}
	inst.schemas[ViewTimeline] = schema
	return View{Name: ViewTimeline, Sql: inst.createView(ViewTimeline, sql), Columns: schema}, nil
}

// The phases of a dispatched operation by what they mean to a reader
// (opwire.ResultE): it happened, it is waiting on someone, or it did not
// happen. Accepted and running are in flight and in none. The chat's
// analytics bucket by the same classification.
var (
	phasesDone    = phaseTuple(opwire.ResultDone)
	phasesWaiting = phaseTuple(opwire.ResultWaiting)
	phasesNotDone = phaseTuple(opwire.ResultNotDone)
)

// phaseTuple is the SQL tuple of the phase names whose result is r.
func phaseTuple(r opwire.ResultE) (sql string) {
	phases := opwire.PhasesOf(r)
	names := make([]string, 0, len(phases))
	for _, p := range phases {
		names = append(names, "'"+p.String()+"'")
	}
	return "(" + strings.Join(names, ", ") + ")"
}

// actionKey is the outcome grouping key. A row with no key — a call the
// dispatcher refused before reading one, a read the coordinator sent
// without one — stands alone, keyed `row:<id>`, rather than all of them
// collapsing into one.
const actionKey = "if({key} = '', concat('row:', toString({id})), {key})"

// The action outcomes aggregate: one row per agent action — per dispatcher
// key — rather than per trail row. The dispatcher writes a row when it
// decides and another when the call reaches its final phase (a call
// refused at dispatch writes only the first), so counting timeline rows
// counts most actions twice; this aggregate is what the digests count.
var outcomesOutputs = []output{
	{actionKey, "action-key", "s"},
	{"any({run})", "run", "s"},
	{"any({app})", "app", "s"},
	{"any({instance})", "instance", "u64"},
	{"anyIf({conversation}, {conversation} != '')", "conversation", "s"},
	{"anyIf({turn}, {turn} != '')", "turn", "s"},
	{"anyIf({task}, {task} != '')", "task", "s"},
	{"max({task-epoch})", "task-epoch", "u64"},
	{"anyIf({task-call}, {task-call} != '')", "task-call", "s"},
	{"anyIf({cause-model-call}, {cause-model-call} != '')", "cause-model-call", "s"},
	{"any({target-app})", "target-app", "s"},
	{"any({target-instance})", "target-instance", "u64"},
	{"any({operation})", "operation", "s"},
	{"any({effect})", "effect", "s"},
	{"min({ts})", "first-ts", "z64"},
	{"max({ts})", "last-ts", "z64"},
	{"arrayMap(e -> e.2, arraySort(groupArray(({ts}, {phase}))))", "phases", "sh"},
	{"argMax({phase}, {ts})", "outcome", "s"},
	{"argMax({phase}, {ts}) IN " + phasesDone, "done", "b"},
	{"argMax({phase}, {ts}) IN " + phasesWaiting, "waiting", "b"},
	{"argMax({phase}, {ts}) IN " + phasesNotDone, "not-done", "b"},
	{"argMaxIf({reason}, {ts}, length({reason}) > 0)", "reason", "sh"},
	{"argMinIf({call-title}, {ts}, length({call-title}) > 0)", "call-title", "sh"},
	{"argMinIf({call-reason}, {ts}, length({call-reason}) > 0)", "call-reason", "sh"},
	{"min({budget-left})", "budget-left", "u32"},
	{"max({test})", "test", "b"},
	{"max({tainted})", "tainted", "b"},
	{"max({confined})", "confined", "b"},
	{"groupArray({id})", "facts-ids", "u64h"},
}

const outcomesBody = `SELECT
%[1]s
FROM %[2]s.` + ViewAgentActions + `
GROUP BY ` + actionKey

// The conversations aggregate: one row per conversation — its span, what
// ran in it, how its agent actions ended, and its opening question and
// latest answer where the text was kept (ADR-0264).
var conversationsOutputs = []output{
	{"t.conversation", "conversation", "s"},
	{"t.first_ts", "first-ts", "z64"},
	{"t.last_ts", "last-ts", "z64"},
	{"dateDiff('second', t.first_ts, t.last_ts)", "span-s", "i64"},
	{"t.apps", "apps", "sh"},
	{"t.turns", "turns", "u64"},
	{"t.model_calls", "model-call-count", "u64"},
	{"t.calls_not_done", "model-calls-not-done", "u64"},
	{"t.tokens_in", "tokens-in", "u64"},
	{"t.tokens_out", "tokens-out", "u64"},
	{"t.messages", "message-count", "u64"},
	{"t.messages_kept", "messages-kept", "u64"},
	{"a.actions", "actions", "u64"},
	{"a.actions_done", "actions-done", "u64"},
	{"a.actions_waiting", "actions-waiting", "u64"},
	{"a.actions_not_done", "actions-not-done", "u64"},
	{"a.operations", "operations", "sh"},
	{"t.tasks", "tasks", "sh"},
	{"t.any_confined", "any-confined", "b"},
	{"t.any_tainted", "any-tainted", "b"},
	{"t.first_question", "first-question", "s"},
	{"t.last_answer", "last-answer", "s"},
	{"t.facts_ids", "facts-ids", "u64h"},
}

const conversationsBody = `SELECT
%[1]s
FROM (
  SELECT
    {conversation} AS conversation,
    min({ts}) AS first_ts,
    max({ts}) AS last_ts,
    groupUniqArray({app}) AS apps,
    uniqExactIf({turn}, {turn} != '') AS turns,
    countIf({kind} = 'llmCall') AS model_calls,
    countIf({kind} = 'llmCall' AND {status} IN ('refused', 'failed', 'incomplete')) AS calls_not_done,
    sum({tokens-in}) AS tokens_in,
    sum({tokens-out}) AS tokens_out,
    countIf({kind} = 'llmMessage') AS messages,
    countIf({kind} = 'llmMessage' AND {text} != '') AS messages_kept,
    groupUniqArrayIf({task}, {task} != '') AS tasks,
    max({confined}) AS any_confined,
    max({tainted}) AS any_tainted,
    argMinIf({text}, ({ts}, {seq}), {kind} = 'llmMessage' AND {status} = 'user' AND {text} != '') AS first_question,
    argMaxIf({text}, ({ts}, {seq}), {kind} = 'llmMessage' AND {status} = 'assistant' AND {text} != '') AS last_answer,
    groupArray({id}) AS facts_ids
  FROM %[2]s.` + ViewTimeline + `
  WHERE {conversation} != ''
  GROUP BY {conversation}
) AS t
LEFT JOIN (
  SELECT
    {conversation} AS conversation,
    count() AS actions,
    countIf({done}) AS actions_done,
    countIf({waiting}) AS actions_waiting,
    countIf({not-done}) AS actions_not_done,
    groupUniqArray(concat({target-app}, '.', {operation})) AS operations
  FROM %[2]s.` + ViewActionOutcomes + `
  WHERE {conversation} != ''
  GROUP BY {conversation}
) AS a ON a.conversation = t.conversation`

// The tasks aggregate: one row per agent task — the plan the person
// approved, how the grant moved, and what the task did with it.
//
// The model calls and tokens it counts are the delegated ones — calls an
// app made on the task's behalf, stamped with its Delegation. The
// coordinator's own calls that drove the task belong to its conversation,
// not to the task; join through `conversations` to the conversations
// aggregate for those.
var tasksOutputs = []output{
	{"t.task", "task", "s"},
	{"t.first_ts", "first-ts", "z64"},
	{"t.last_ts", "last-ts", "z64"},
	{"dateDiff('second', t.first_ts, t.last_ts)", "span-s", "i64"},
	{"t.conversations", "conversations", "sh"},
	{"t.plan", "plan", "s"},
	{"t.grant_events", "grant-events", "sh"},
	{"t.last_grant_event", "last-grant-event", "s"},
	{"has(t.grant_events, 'ended')", "ended", "b"},
	{"a.actions", "actions", "u64"},
	{"a.actions_done", "actions-done", "u64"},
	{"a.actions_waiting", "actions-waiting", "u64"},
	{"a.actions_not_done", "actions-not-done", "u64"},
	{"a.operations", "operations", "sh"},
	{"a.not_done_reasons", "not-done-reasons", "sh"},
	{"t.captures", "captures", "u64"},
	{"t.delegated_model_calls", "delegated-model-calls", "u64"},
	{"t.delegated_tokens_in", "delegated-tokens-in", "u64"},
	{"t.delegated_tokens_out", "delegated-tokens-out", "u64"},
	{"t.any_confined", "any-confined", "b"},
	{"t.any_tainted", "any-tainted", "b"},
	{"t.facts_ids", "facts-ids", "u64h"},
}

const tasksBody = `SELECT
%[1]s
FROM (
  SELECT
    {task} AS task,
    min({ts}) AS first_ts,
    max({ts}) AS last_ts,
    groupUniqArrayIf({conversation}, {conversation} != '') AS conversations,
    argMinIf({text}, {ts}, {kind} = 'agentGrant' AND {text} != '') AS plan,
    arrayMap(e -> e.2, arraySort(groupArrayIf(({ts}, {status}), {kind} = 'agentGrant'))) AS grant_events,
    argMaxIf({status}, {ts}, {kind} = 'agentGrant') AS last_grant_event,
    countIf({kind} = 'agentCapture') AS captures,
    countIf({kind} = 'llmCall') AS delegated_model_calls,
    sum({tokens-in}) AS delegated_tokens_in,
    sum({tokens-out}) AS delegated_tokens_out,
    max({confined}) AS any_confined,
    max({tainted}) AS any_tainted,
    groupArray({id}) AS facts_ids
  FROM %[2]s.` + ViewTimeline + `
  WHERE {task} != ''
  GROUP BY {task}
) AS t
LEFT JOIN (
  SELECT
    {task} AS task,
    count() AS actions,
    countIf({done}) AS actions_done,
    countIf({waiting}) AS actions_waiting,
    countIf({not-done}) AS actions_not_done,
    groupUniqArray(concat({target-app}, '.', {operation})) AS operations,
    groupUniqArrayIf(concat({operation}, ': ', {outcome}, if(length({reason}) > 0, concat(' (', arrayStringConcat({reason}, ' | '), ')'), '')), {not-done}) AS not_done_reasons
  FROM %[2]s.` + ViewActionOutcomes + `
  WHERE {task} != ''
  GROUP BY {task}
) AS a ON a.task = t.task`

// The job-samples mart (ADR-0344 §SD5): every coverage sample row, with
// the run row's driver stamp beside it. A row whose driver is a job child
// is attributed to the job and, through the job's delegation, to the agent
// task and call that enqueued it; a child row with no job kind is a lost
// claim — boot and shutdown only — the baseline to subtract. 1:1 with the
// samples view, keyed by the sample's own fact id.
var jobSamplesOutputs = []output{
	{"s.{run}", "run", "s"},
	{"s.{meta-hash}", "meta-hash", "s"},
	{"s.{seq}", "seq", "u64"},
	{"s.{units}", "units", "u32h"},
	{"s.{covered-units}", "covered-units", "u64"},
	{"s.{covered-stmts}", "covered-stmts", "u64"},
	{"s.{covered-funcs}", "covered-funcs", "u64"},
	{"r.driver", "driver", "s"},
	{"r.driver_job", "job", "s"},
	{"r.driver_attempt", "attempt", "u64"},
	{"r.driver_job_kind", "job-kind", "s"},
	{"r.task", "task", "s"},
	{"r.task_epoch", "task-epoch", "u64"},
	{"r.task_call", "task-call", "s"},
	{"r.driver = '" + factsstore.DriverWatchbillJob + "'", "job-child", "b"},
	{"r.driver = '" + factsstore.DriverWatchbillJob + "' AND r.driver_job_kind = ''", "baseline", "b"},
}

const jobSamplesBody = `SELECT
%[1]s
FROM %[2]s.` + ViewCoverageSamples + ` AS s
LEFT JOIN (
  SELECT
    {run} AS run,
    {driver} AS driver,
    {driver-job} AS driver_job,
    {driver-attempt} AS driver_attempt,
    {driver-job-kind} AS driver_job_kind,
    {task} AS task,
    {task-epoch} AS task_epoch,
    {task-call} AS task_call
  FROM %[2]s.` + ViewRuns + `
) AS r ON r.run = s.{run}`

// The audit entities aggregate: one row per (domain, entity) — the first
// reference of the events that carry one — with its span, its event count,
// and the action, outcome and attributes of its latest event, which under
// the convention of ADR-0296's Update of 2026-10-31 is the entity's state.
// Latest is by (ts, id), so two events in one instant still order.
var auditEntitiesOutputs = []output{
	{"{domain}", "domain", "s"},
	{"{entity}", "entity", "s"},
	{"min({ts})", "first-ts", "z64"},
	{"max({ts})", "last-ts", "z64"},
	{"count()", "events", "u64"},
	{"argMax({action}, ({ts}, {id}))", "last-action", "s"},
	{"argMax({outcome}, ({ts}, {id}))", "last-outcome", "s"},
	{"argMax({attr-keys}, ({ts}, {id}))", "last-attr-keys", "sh"},
	{"argMax({attr-values}, ({ts}, {id}))", "last-attr-values", "sh"},
	{"groupArray({id})", "facts-ids", "u64h"},
}

const auditEntitiesBody = `SELECT
%[1]s
FROM %[2]s.` + ViewAuditEvents + `
WHERE {entity} != ''
GROUP BY {domain}, {entity}`

// The reviews data mart (ADR-0350 §SD7, proposed): the review domain's
// audit events, one row per mark — the marked row's facts id, the mark,
// why, the exception rule it clears, and who marked it.
var reviewsPassThrough = []string{"id", "ts", "natural-key", "run", "app", "instance", "conversation", "turn", "round", "task", "task-epoch", "task-call", "principal", "principal-by"}

var reviewsOutputs = []output{
	{"toUInt64OrZero(" + FuncRef + "({ref-types}, {ref-values}, '" + audit.ReviewRefTrailRow + "'))", "trail-row", "u64"},
	{"{action}", "mark", "s"},
	{FuncAttr + "({attr-keys}, {attr-values}, '" + audit.ReviewAttrReason + "')", "reason", "s"},
	{FuncAttr + "({attr-keys}, {attr-values}, '" + audit.ReviewAttrRule + "')", "rule", "s"},
}

const reviewsWhere = "{domain} = '" + audit.ReviewDomain + "'"
