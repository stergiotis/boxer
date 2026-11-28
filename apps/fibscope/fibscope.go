// Package fibscope is a keelson app for learning the fibonacci-coded tagged-id
// scheme by manipulating it. A tagged id is one 64-bit word: the tag — the
// fibonacci code of (tag value − 1) — sits MSB-aligned in the high bits, the
// per-category body fills the rest. Drag the tag value, the body, or the raw
// id and the app paints the bit layout live, decodes every part, and shows the
// ClickHouse filter the tag folds into.
//
// The app is a pure front-end over the identity packages — it mints nothing and
// touches neither the bus nor the store. Everything on screen is a synchronous
// bit-op over a single uint64 recomputed each frame, so there is no worker, no
// mutex, and no reactive coalescing (unlike the terrainscope app it is modelled
// on). Two dock tabs: "Explore" (build an id and read it back) and "Trade-offs"
// (pick tag values by the id space each category needs).
//
// The scheme, its split contract, and the kill-reasons for the alternatives are
// ADR-0106; the end-to-end recipe (mint, split, query) is
// doc/howto/fibonacci-tagged-ids.md. This app re-argues neither.
//
// Lifecycle: Mount captures the logger and opens the window on a launch
// config's id (launchcfg) or the seed variable's; Frame renders inside the
// host-owned window; Unmount has nothing to release. The operations catalog
// is fibscope_ops.go.
package fibscope

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/dustin/go-humanize"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/stergiotis/boxer/apps/fibscope/launchcfg"
	"github.com/stergiotis/boxer/public/identity/fibonacci"
	"github.com/stergiotis/boxer/public/identity/fibonaccicode"
	"github.com/stergiotis/boxer/public/identity/identifier"
	"github.com/stergiotis/boxer/public/identity/identsql"
	"github.com/stergiotis/boxer/public/keelson/designsystem/styletokens"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
	"github.com/stergiotis/boxer/public/keelson/runtime/widgethandle"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/cbor/buscodec"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/implot"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/problemview"
)

const (
	stageW = float32(920) // width of the plot/table stages
	margin = float32(12)  // vertical breathing room around plots

	// defaultId is the howto's worked example: tag value 12 (code 101011,
	// width 6), body 1. A pleasant, non-trivial starting point.
	defaultId = uint64(12393906174523604993)

	// invalidId is a raw word with no adjacent 11 pair — carries no comma, so
	// it is not a tagged id. Wired to the "invalid" preset as a teaching case.
	invalidId = uint64(42)

	// Dock tab ids — stable across frames (they name entries in egui_dock's
	// persistent layout state).
	dockTabExplore  = uint64(1)
	dockTabTradeoff = uint64(2)

	// advisorMaxExpCeil is one below the advisor's hard ceiling: at 2^60 ids
	// the fitting tag would be narrower than the 2-bit minimum, so
	// SelectFittingTagValueRange rejects it. We clamp the slider below it so
	// the readout stays populated across the whole range.
	advisorMaxExpCeil = float64(uint64(1) << 60)

	sep = "  ·  " // separates inline metric chips in a row
)

// Region colours for the 64-bit strip. The three regions are unordered
// categories, so they come from the IDS qualitative cycle (ADR-0156, L1):
// entries 1, 2 and 3 are the ones that clear 3:1 against the surface under
// both themes, and they differ in lightness as well as hue, so the regions
// read apart at a glance and the comma pops. A word with no comma takes the
// disabled-text role. The packed forms also feed the trade-off plot's series
// (implot styles by u32); RGBA8.AsHex packs the 0xRRGGBBAA color.Hex takes.
var (
	colTagCodeHex = styletokens.QualitativeCycle(1).AsHex() // fibonacci code bits
	colCommaHex   = styletokens.QualitativeCycle(2).AsHex() // the trailing 11 comma
	colBodyHex    = styletokens.QualitativeCycle(3).AsHex() // body bits

	colTagCode = color.Hex(colTagCodeHex)
	colComma   = color.Hex(colCommaHex)
	colBody    = color.Hex(colBodyHex)
	colInvalid = color.Hex(styletokens.NeutralTextDisabled.AsHex())
)

// Hover-help — each concept is explained at the widget that shows it, via
// c.HoverText, rather than in a wall of prose.
const (
	tipIntro     = "A tagged id packs a category (the tag) and a per-category counter (the body) into one 64-bit word. Drag the values below and watch the bits."
	tipTagValue  = "The category. Stored as the fibonacci code of (tag value − 1) in the high bits. Small values get short codes — give hot categories small tags."
	tipBody      = "The per-category counter, in the low bits. Body 0 is reserved, so counting starts at 1. Its ceiling shrinks as the tag gets wider."
	tipRaw       = "The whole id as one UInt64 — type a decimal or 0x-hex value to inspect how it splits, including words that are not valid tagged ids. Exact across the full 64-bit range."
	tipTagValRO  = "Decoded back from the bits. 0 means the word carries no comma and is not a tagged id."
	tipWidthRO   = "Full tag width in bits, including the trailing 11 comma. Frequency-adaptive: value 1 costs 2 bits and leaves 62 for the body; the largest uint32 tags cost 47."
	tipBodyRO    = "The body value, and the largest body this tag can hold: 2^(64−width) − 1."
	tipCode      = "The tag's fibonacci code: a Zeckendorf representation (no two adjacent 1s) closed by the 11 comma. Self-delimiting — the first 11 from the MSB is always the comma."
	tipZeck      = "Every positive integer is a unique sum of non-consecutive Fibonacci numbers (Zeckendorf's theorem). The encoder's two biases cancel, so this sum — the tag's code bits — is the tag value itself."
	tipRange     = "Ids of one tag form a contiguous UInt64 range, so a tag filter is a plain BETWEEN — sargable and index-prunable. Prefix-free codes mean different tags never overlap."
	tipIdRO      = "The composed 64-bit id, decimal and hex."
	tipInvalid   = "This word has no adjacent 11 pair, so it carries no comma and is not a well-formed tagged id — Split returns zeros rather than garbage."
	tipSelfDelim = "Self-delimiting: an id needs no out-of-band width to split. Scan from the MSB; the first 11 pair is the comma."
	tipMaxExp    = "How many distinct ids you expect in the busiest category. The advisor picks the widest tag (the most categories) that still leaves room for this many bodies."
	tipSQL       = "The constant-tag filter folds to a sargable range at expansion time (identsql.ExpandPass) — the same split the Go code does, golden-locked against ClickHouse."
	tipStats     = "Every code width: how many tag values it holds, and the largest body under it. Wider tag ⇒ more categories, fewer ids each."
	tipPlot      = "As the tag widens, body headroom (the body-bits series) falls one bit per bit while tag capacity (the tag-code series) climbs. The thinner line marks the advisor's pick."
	tipExhaust   = "Each rate column is the time to fill one tag's body space at that steady ingress rate — max ids ÷ rate, humanized. Narrow tags are effectively inexhaustible (giga-years); a wide tag at MHz rates fills in seconds."
)

// ingressRates are the typical steady id-creation rates the stats table
// projects a tag's exhaustion time against (Hz = ids per second).
var ingressRates = []struct {
	label string
	hz    float64
}{
	{"100Hz", 1e2},
	{"10kHz", 1e4},
	{"100kHz", 1e5},
	{"1MHz", 1e6},
	{"10MHz", 1e7},
}

// App is the per-window fibscope instance. The only state is the id under
// inspection plus the advisor's magnitude input; everything else derives.
type App struct {
	// ids is the per-instance WidgetIdStack. The host pre-pushes a
	// window-unique salt onto it before every Frame() call (ADR-0026
	// §SD9, windowhost.renderWindowBody), so every widget id the app
	// derives is unique across all concurrently open instances. Captured
	// from ctx.Ids() in Mount; the app must NOT Reset() it.
	ids *c.WidgetIdStack

	logger zerolog.Logger

	// id is the single source of truth on the Explore tab — a TaggedId's raw
	// bits. Tag/body/raw edits all recompose it; an invalid word is kept
	// as-is so its split can be inspected. The raw-id field (c.U64Edit) keeps
	// its own exact text draft inside the widget; the two drag scrubbers keep
	// theirs here (see dragScrubber), because the pointer bound to SendRespVal
	// must outlive the frame it is emitted in.
	id uint64

	// tagScrub and bodyScrub are the stable FFI write-back targets for the tag
	// value and body DragValueU64 scrubbers. Each mirrors a decoded sub-field of
	// id and edits it back; that indirection (draft ≠ the value the widget owns
	// outright) is what forces the dragScrubber re-seed guard.
	tagScrub  dragScrubber
	bodyScrub dragScrubber

	// maxExp backs the Trade-offs log slider (max expected ids per category).
	maxExp float64

	// SQL expansion cache, keyed on the tag value, so the nanopass runs only
	// when the tag changes rather than every frame.
	sqlTV   uint64
	sqlExpr string
	sqlOk   bool
	sqlInit bool

	// statsScrolledWidth is the recommended width the stats table was last
	// scrolled to; re-scrolling only when it changes lets the user scroll the
	// table freely otherwise.
	statsScrolledWidth int

	// problems is the window's problem board (ADR-0413): a seed that was
	// not applied (an event of Mount) and an SQL expansion that failed (a
	// condition of the cached tag value). The chip heads the Explore tab;
	// the SQL readout carries a badge.
	problems     *problems.Board
	problemsChip problemview.State
	problemsSql  problemview.State

	// frameCtx is the current frame's context, through which the buttons
	// route their commands as the person (ADR-0269 §SD8); nil outside a
	// frame.
	frameCtx app.FrameContextI
	// idHandles (tag scrubber, body scrubber, raw field) and maxExpHandle are
	// this frame's input handles, so an agent's write while the person drags
	// or types is a conflict.
	idHandles    [3]widgethandle.WidgetHandle
	maxExpHandle widgethandle.WidgetHandle
}

var _ app.AppI = (*App)(nil)

func newApp() (inst *App) {
	inst = &App{
		ids:                c.NewWidgetIdStack(),
		logger:             log.Logger,
		id:                 defaultId,
		maxExp:             1e6,
		statsScrolledWidth: -1,
	}
	// A board only this window reads, for the tour and tests; Mount
	// replaces it with the registered one.
	inst.problems = problems.NewBoard(manifest.Id, 0, zerolog.Nop())
	return
}

func (inst *App) Manifest() (m app.Manifest) { m = manifest; return }

// Mount wires the window and decides which word it opens on: a launch
// config's wins over the seed variable's, which wins over the worked example
// (ADR-0135 §SD7). A config that does not decode fails the mount rather than
// opening plainly (keelson-app S4); any decoded word is accepted, since a
// word that is not a tagged id is one the window is for.
func (inst *App) Mount(ctx app.MountContextI) (err error) {
	inst.ids = ctx.Ids()
	inst.logger = ctx.Log()
	inst.problems = problems.Attach(ctx)
	if raw := ctx.LaunchConfig(); len(raw) > 0 {
		var cfg launchcfg.FibscopeLaunch
		cfg, err = buscodec.Decode[launchcfg.FibscopeLaunch](raw)
		if err != nil {
			err = eh.Errorf("fibscope: decode launch config: %w", err)
			return
		}
		if cfg.Id != 0 {
			inst.id = cfg.Id
		}
		return
	}
	inst.applySeed(IdSeed.Get())
	return
}

// applySeed opens the window on the seed variable's word; one that does
// not parse is a warning event on the board (logged by the board), and the
// worked example stays. An empty seed does nothing.
func (inst *App) applySeed(seed string) {
	if seed == "" {
		return
	}
	id, perr := parseIdSeed(seed)
	if perr != nil {
		inst.problems.Report("seed", problems.Problem{Code: "seed_invalid", Severity: problems.SeverityWarning,
			Message: idSeedName + " is not a 64-bit decimal or 0x-hex number, so the window opened on the worked example.",
			Cause:   perr, Values: []problems.Value{{Key: "value", Value: seed}}})
		return
	}
	inst.id = id
}

// parseIdSeed reads the seed variable: a decimal or 0x-prefixed hexadecimal
// 64-bit word, as the raw id field takes it.
func parseIdSeed(s string) (id uint64, err error) {
	id, err = strconv.ParseUint(strings.TrimSpace(s), 0, 64)
	return
}

func (inst *App) Unmount(ctx app.MountContextI) (err error) { return }

// Frame renders the app body. The host has already pre-pushed a window-unique
// salt onto inst.ids via c.IdScope (windowhost.renderWindowBody, ADR-0026
// §SD9), so every widget id the app derives from inst.ids is unique across all
// concurrently open instances — the app must not Reset() the stack or wrap the
// body in its own instance salt (doing so would discard the host salt and
// collide with sibling apps that share a label string).
func (inst *App) Frame(ctx app.FrameContextI) (err error) {
	inst.frameCtx = ctx
	inst.renderBody()
	inst.frameCtx = nil
	return
}

func (inst *App) renderBody() {
	for range c.PanelCentralInside().KeepIter() {
		for dock := range c.DockArea(inst.ids.PrepareStr("fib-dock")) {
			dock.InitRoot(dockTabExplore, dockTabTradeoff)
			for range dock.Tab(dockTabExplore, "Explore") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderExplore()
				}
			}
			for range dock.Tab(dockTabTradeoff, "Trade-offs") {
				for range c.ScrollArea().Vscroll(true).AutoShrink(false, false).KeepIter() {
					inst.renderTradeoff()
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Explore tab
// ---------------------------------------------------------------------------

// decoded is the full split of one id, computed once per render from inst.id.
type decoded struct {
	id       uint64
	valid    bool
	tag      identifier.IdTag
	tagValue identifier.TagValue
	tagWidth int
	body     identifier.UntaggedId
	maxBody  uint64
	bits     string // 64 chars, MSB first
}

// decode splits id into every part the readout needs. It is total: an invalid
// (comma-less) word comes back valid=false with zero tag/body, never garbage.
func decode(id uint64) (d decoded) {
	tid := identifier.TaggedId(id)
	d.id = id
	d.valid = tid.IsValid()
	d.tag, d.body = tid.Split()
	d.tagValue = d.tag.GetValue()
	d.tagWidth = tid.GetTagWidth()
	d.maxBody = uint64(d.tag.GetMaxPossibleIdIncl())
	d.bits = fmt.Sprintf("%064b", id)
	return
}

func (inst *App) renderExplore() {
	metric("A tagged id packs a category and a per-category counter into one 64-bit UInt64.", tipIntro)
	inst.applyProblemResult(problemview.RenderChip(problemview.Input{Ids: inst.ids, ScopeKey: "problems",
		Problems: inst.problems.Snapshot(), State: &inst.problemsChip}))
	c.Separator().Send()
	inst.renderControls()

	// Re-decode after the controls so the strip and readout reflect this
	// frame's edits (the drag widgets themselves lag one frame, as usual for
	// immediate-mode).
	d := decode(inst.id)

	c.Separator().Send()
	inst.renderBitStrip(d)
	c.Separator().Send()
	inst.renderSplitReadout(d)
	c.Separator().Send()
	inst.renderSQL(d)
}

// dragScrubber is the stable write-back state for a DragValueU64 whose value is
// a decoded sub-field of inst.id rather than a field the widget owns outright.
// Across the FFFI boundary a databinding write lands one frame after the edit
// (imzero2 skill §12, "Stable Pointers for Delayed FFI State"), so the pointer
// handed to SendRespVal must outlive the frame — a plain local re-seeded from
// the decode each frame is written back into a dead pointer and the edit is
// lost, then re-seeded to the old value on the frame HasChanged finally fires.
// draft is that surviving pointer; reflects is the decoded value draft mirrors,
// kept so an external edit to inst.id (a preset, the raw-id field, the *other*
// scrubber) is distinguished from this scrubber's own in-flight drag — only the
// former re-seeds. No frontend-cache override (cf. c.U64Edit's "Stubborn Text")
// is needed: DragValueU64 is a controlled widget that re-reads Go's value every
// frame and retains nothing between them.
type dragScrubber struct {
	draft    uint64 // bound to SendRespVal; the frontend writes the edit here
	reflects uint64 // the inst.id sub-field draft was last seeded from / committed to
	init     bool
}

// sync reconciles the scrubber with cur — the value freshly decoded from
// inst.id this frame — and returns the value to display. It re-seeds only when
// cur diverges from what the draft already reflects, so a drag whose write is
// still one frame behind (draft ahead of the decode) is not clobbered, while a
// genuine external change to inst.id is picked up. Call once per frame, before
// rendering the widget.
func (inst *dragScrubber) sync(cur uint64) uint64 {
	if !inst.init || inst.reflects != cur {
		inst.draft = cur
		inst.reflects = cur
		inst.init = true
	}
	return inst.draft
}

// commit records that this scrubber's edit resolved to res — the sub-field
// decoded back out of inst.id after the app applied (and possibly clamped) the
// draft. Snapping draft and reflects to res shows a clamped edit's true result
// next frame and marks the change as self-inflicted, so sync does not re-seed
// over it.
func (inst *dragScrubber) commit(res uint64) {
	inst.draft = res
	inst.reflects = res
}

func (inst *App) renderControls() {
	d := decode(inst.id)
	for range c.Horizontal().KeepIter() {
		tv := inst.tagScrub.sync(uint64(d.tagValue))
		inst.idHandles[0] = widgethandle.Make(inst.ids.PrepareStr("tagval").Derive())
		for range c.HoverText(tipTagValue).KeepIter() {
			if c.DragValueU64(inst.ids.PrepareStr("tagval"), tv).Speed(1).Prefix("tag ").
				SendRespVal(&inst.tagScrub.draft).HasChanged() {
				inst.setTagValue(inst.tagScrub.draft)
				inst.tagScrub.commit(uint64(decode(inst.id).tagValue))
			}
		}
		b := inst.bodyScrub.sync(uint64(d.body))
		inst.idHandles[1] = widgethandle.Make(inst.ids.PrepareStr("body").Derive())
		for range c.HoverText(tipBody).KeepIter() {
			if c.DragValueU64(inst.ids.PrepareStr("body"), b).Speed(1).Prefix("body ").
				SendRespVal(&inst.bodyScrub.draft).HasChanged() {
				inst.setBody(inst.bodyScrub.draft)
				inst.bodyScrub.commit(uint64(decode(inst.id).body))
			}
		}
	}
	for range c.Horizontal().KeepIter() {
		inst.idHandles[2] = widgethandle.Make(inst.ids.PrepareStr("raw").Derive())
		for range c.HoverText(tipRaw).KeepIter() {
			// c.U64Edit is exact across the whole uint64 range (a tagged id is
			// always > 2^53) and manages its own text draft — including
			// re-seeding when inst.id changes from a preset or a tag/body edit
			// (its "Stubborn Text" override). Decimal or 0x-hex both parse.
			_ = c.U64Edit(inst.ids.PrepareStr("raw"), inst.id).
				DesiredWidth(320).HintText("id — decimal or 0x-hex").
				SendRespVal(&inst.id)
		}
		// The worked example is the one action the tab leads with (L2);
		// the invalid word is the teaching case beside it.
		if c.Button(inst.ids.PrepareStr("preset-ex"), c.Atoms().Text("Example").Keep()).
			Kind(c.ButtonKindPrimary).SendResp().HasPrimaryClicked() {
			gestureOr(inst, opSetId, SetIdArgs{Id: defaultId}, func() { inst.id = defaultId })
		}
		if c.Button(inst.ids.PrepareStr("preset-inv"), c.Atoms().Text("Invalid").Keep()).
			SendResp().HasPrimaryClicked() {
			gestureOr(inst, opSetId, SetIdArgs{Id: invalidId}, func() { inst.id = invalidId })
		}
	}
}

// setTagValue recomposes the id with tag value tv (clamped to the valid tag
// domain), preserving the body where it still fits under the new tag width.
func (inst *App) setTagValue(tv uint64) {
	if tv < 1 {
		tv = 1
	}
	if tv > uint64(identifier.MaxTagValue) {
		tv = uint64(identifier.MaxTagValue)
	}
	tag := identifier.TagValue(tv).GetTag()
	_, body := identifier.TaggedId(inst.id).Split()
	inst.id = composeId(tag, uint64(body))
}

// setBody recomposes the id with a new body under the current tag. An invalid
// id has no tag region to hold a body, so the edit is ignored there.
func (inst *App) setBody(b uint64) {
	tag, _ := identifier.TaggedId(inst.id).Split()
	if tag == 0 {
		return
	}
	inst.id = composeId(tag, b)
}

// composeId ORs a body under a tag, masking the body to the tag's body region
// first. We OR directly rather than call identifier.UntaggedId.AddTag (which
// panics on overlap, ADR-0106 SD1) so a UI drag can never crash the app.
func composeId(tag identifier.IdTag, body uint64) (id uint64) {
	return uint64(tag) | (body & uint64(tag.GetMaxPossibleIdIncl()))
}

// bitRun is one contiguous, single-colour segment of the 64-bit strip. emph
// underlines the run — used to mark the comma inline. A separate caret line
// below the strip cannot be relied on: the host renders the "monospace" style
// with the proportional main font by default (MONO_FONT unset), so a
// spaces-plus-caret line drifts out of column alignment with the digits, and
// the drift changes with the tag width.
type bitRun struct {
	text string
	col  color.Color
	emph bool
}

// bitRuns segments the MSB-first bit string into the tag code (minus comma),
// the 11 comma, and the body. A comma-less word is one neutral run — there is
// no tag to colour.
func bitRuns(bits string, valid bool, tagWidth int) (runs []bitRun) {
	if !valid || tagWidth < 2 || tagWidth > len(bits) {
		return []bitRun{{text: bits, col: colInvalid}}
	}
	w := tagWidth
	return []bitRun{
		{text: bits[:w-2], col: colTagCode}, // empty for the width-2 tag (value 1)
		{text: bits[w-2 : w], col: colComma, emph: true},
		{text: bits[w:], col: colBody},
	}
}

func (inst *App) renderBitStrip(d decoded) {
	// The comma is marked inline (amber + underline) rather than by a caret
	// line below — see bitRun.emph for why a separate line would not stay
	// column-aligned.
	a := c.Atoms()
	for _, r := range bitRuns(d.bits, d.valid, d.tagWidth) {
		if r.text == "" {
			continue
		}
		run := a.BeginRichTextColored(r.col, color.Transparent, r.text).Monospace()
		if r.emph {
			run = run.Underline()
		}
		a = run.End()
	}
	c.LabelAtoms(a.Keep()).Send()
	inst.renderBitLegend(d)
}

func (inst *App) renderBitLegend(d decoded) {
	// Every run is wrapped in BeginRichText[Colored]…End — the one-shot
	// RichTextColored/Text forms desync the atom sub-loop (the Rust
	// interpreter rejects a Text method inside a richTextColored scope).
	if !d.valid {
		c.LabelAtoms(c.Atoms().
			BeginRichTextColored(colInvalid, color.Transparent, "■ ").End().
			BeginRichText("no comma — inspecting raw bits").End().
			Keep()).Send()
		return
	}
	c.LabelAtoms(c.Atoms().
		BeginRichTextColored(colTagCode, color.Transparent, "■").End().
		BeginRichText(" fibonacci code   ").End().
		BeginRichTextColored(colComma, color.Transparent, "■").End().
		BeginRichText(" comma (11)   ").End().
		BeginRichTextColored(colBody, color.Transparent, "■").End().
		BeginRichText(" body").End().
		Keep()).Send()
}

func (inst *App) renderSplitReadout(d decoded) {
	if !d.valid {
		metric(fmt.Sprintf("not a tagged id — 0x%016x carries no comma", d.id), tipInvalid)
		metric("Scanning from the MSB, a tagged id must contain an adjacent 11 pair (the comma). This word has none.", tipSelfDelim)
		return
	}
	for range c.Horizontal().KeepIter() {
		metric(fmt.Sprintf("tag value %d", d.tagValue), tipTagValRO)
		c.Label(sep).Send()
		metric(fmt.Sprintf("tag width %d bits", d.tagWidth), tipWidthRO)
		c.Label(sep).Send()
		metric(fmt.Sprintf("body %d / %s max", uint64(d.body), humanSci(d.maxBody)), tipBodyRO)
	}
	for range c.Horizontal().KeepIter() {
		metric("fibonacci code "+d.bits[:d.tagWidth], tipCode)
		c.Label(sep).Send()
		metric("Zeckendorf "+zeckExplain(d.tagValue), tipZeck)
	}
	lo := uint64(d.tag)
	hi := lo | d.maxBody
	for range c.Horizontal().KeepIter() {
		metric(fmt.Sprintf("same-tag range %d … %d", lo, hi), tipRange)
		c.Label(sep).Send()
		metric(fmt.Sprintf("id %d = 0x%016x", d.id, d.id), tipIdRO)
	}
}

func (inst *App) renderSQL(d decoded) {
	if !d.valid {
		metric("SQL decode applies to valid tagged ids only.", tipSQL)
		return
	}
	tv := uint64(d.tagValue)
	if !inst.sqlInit || inst.sqlTV != tv {
		inst.expandSQL(tv)
	}
	kvMono(fmt.Sprintf("filter LW_ID_HAS_TAG(id, %d)", tv), "", tipSQL)
	if !inst.sqlOk {
		// Why is the board's record; the badge opens it.
		for range c.Horizontal().KeepIter() {
			metric("expands to: not available", tipSQL)
			inst.applyProblemResult(problemview.RenderBadge(problemview.Input{Ids: inst.ids, ScopeKey: "problems-sql",
				Problems: inst.problems.Snapshot(), State: &inst.problemsSql, Anchor: anchorSql, Title: "SQL"}))
		}
		return
	}
	kvMono("expands to", inst.sqlExpr, tipSQL)
}

// anchorSql is the anchor of the SQL readout's records.
const anchorSql = "sql"

// expandSQL runs the expansion pass for tag value tv once and states the
// outcome on the board: a failure is a condition of the cached tag value,
// cleared by the next expansion that succeeds.
func (inst *App) expandSQL(tv uint64) {
	expr, err := identsql.ExpandPass.Run(fmt.Sprintf("SELECT LW_ID_HAS_TAG(id, %d) FROM t", tv))
	inst.sqlExpr, inst.sqlOk = expr, err == nil
	inst.sqlTV = tv
	inst.sqlInit = true
	inst.problems.Check("sql", err, problems.Problem{Code: "sql_expansion_failed", Anchor: anchorSql,
		Message: fmt.Sprintf("The SQL filter for tag value %d did not expand, so its expansion is not shown. The id readout above is unaffected.", tv),
		Values:  []problems.Value{{Key: "tag_value", Value: strconv.FormatUint(tv, 10)}}})
}

// applyProblemResult applies what a problemview part reported. fibscope's
// records carry no remedy, so only a dismissal is acted on.
func (inst *App) applyProblemResult(res problemview.Result) {
	if res.Dismiss != 0 {
		inst.problems.Dismiss(res.Dismiss)
	}
}

// ---------------------------------------------------------------------------
// Trade-offs tab
// ---------------------------------------------------------------------------

func (inst *App) renderTradeoff() {
	metric("Pick tag values by the id space each category needs: a narrow tag leaves a huge body but few categories; a wide tag is the reverse.", tipStats)
	c.Separator().Send()

	inst.maxExpHandle = widgethandle.Make(inst.ids.PrepareStr("maxexp").Derive())
	for range c.HoverText(tipMaxExp).KeepIter() {
		_ = c.SliderF64(inst.ids.PrepareStr("maxexp"), inst.maxExp, 1, advisorMaxExpCeil).
			Logarithmic(true).Text("max ids / category").FixedDecimals(0).
			SendRespVal(&inst.maxExp)
	}

	maxExpU := clampMaxExp(inst.maxExp)
	lo, hiExcl, err := fibonacci.SelectFittingTagValueRange(maxExpU)
	recWidth := 0
	if err == nil {
		recWidth = lo.GetTag().GetTagWidth()
		nTags := uint64(hiExcl) - uint64(lo)
		maxBodies := uint64(1)<<(64-recWidth) - 1
		for range c.Horizontal().KeepIter() {
			metric(fmt.Sprintf("use tag width %d bits", recWidth), tipWidthRO)
			c.Label(sep).Send()
			metric(fmt.Sprintf("tag values %d … %d (%s categories)", lo, hiExcl-1, humanSci(nTags)), tipStats)
			c.Label(sep).Send()
			metric(fmt.Sprintf("up to %s ids / category", humanSci(maxBodies)), tipBodyRO)
		}
		metric("Give the hottest categories the smallest tag values in that range — they compress tightest.", tipTagValue)
	} else {
		metric("advisor: "+err.Error(), tipMaxExp)
	}

	c.Separator().Send()
	inst.renderTradeoffPlot(recWidth)
	c.Separator().Send()
	inst.renderStatsTable(recWidth)
}

func (inst *App) renderTradeoffPlot(recWidth int) {
	metric("ID space vs tag capacity across every code width", tipPlot)
	var xs, bodyBits, tagBits []float64
	for _, cl := range fibonacci.WidthClasses() {
		xs = append(xs, float64(cl.Width))
		bodyBits = append(bodyBits, float64(64-cl.Width)) // log2(max ids/tag) == 64−width
		tagBits = append(tagBits, math.Log2(float64(max(uint64(1), cl.TagValueCount))))
	}
	c.AddSpace(margin)
	// ADR-0149 SD7: this plot moved off the egui_plot bridge onto the
	// implot port (pan/zoom/fit and the clickable legend come with it).
	// The series colors mirror the bit-strip regions above.
	p := implot.Begin(inst.ids, "##tradeoff", stageW, 240)
	p.SetupAxes("tag width (bits)", "bits (log2)", implot.AxisFlagsNone, implot.AxisFlagsNone)
	p.SetNextColor(colBodyHex).SetNextWeight(2)
	p.Line("body headroom (log2 ids/tag)", xs, bodyBits)
	p.SetNextColor(colTagCodeHex).SetNextWeight(2)
	p.Line("tag capacity (log2 tag values)", xs, tagBits)
	if recWidth >= 2 {
		p.SetNextColor(colCommaHex).SetNextWeight(1.5)
		p.InfLinesV("your pick", []float64{float64(recWidth)})
	}
	p.End()
	c.AddSpace(margin)
}

func (inst *App) renderStatsTable(recWidth int) {
	metric("Time to exhaust one tag's id space at typical ingress rates (the rightmost columns):", tipExhaust)

	c.TableColumn().Exact(24).Send()    // recommended-row marker
	c.TableColumn().Initial(50).Send()  // tag bits
	c.TableColumn().Initial(165).Send() // tag value range
	c.TableColumn().Initial(78).Send()  // # tag values
	c.TableColumn().Initial(86).Send()  // max ids / tag
	c.TableColumn().Initial(72).Send()  // code overhead
	for range ingressRates[:len(ingressRates)-1] {
		c.TableColumn().Initial(70).Send() // per-rate exhaustion time
	}
	c.TableColumn().Remainder().Send() // last rate

	c.TableHeaderText("").Send()
	c.TableHeaderText("tag bits").Send()
	c.TableHeaderText("tag value range").Send()
	c.TableHeaderText("# tag values").Send()
	c.TableHeaderText("max ids / tag").Send()
	c.TableHeaderText("overhead").Send()
	for _, r := range ingressRates {
		c.TableHeaderText(r.label).Send()
	}

	classes := fibonacci.WidthClasses()
	markerRow := -1
	for i, cl := range classes {
		marker := ""
		if cl.Width == recWidth {
			marker = icons.PhCaretRight
			markerRow = i
		}
		c.TableCellText(marker).Send()
		c.TableCellText(fmt.Sprintf("%d", cl.Width)).Send()
		c.TableCellText(fmt.Sprintf("%d … %d", cl.TagValueMinIncl, cl.TagValueMaxIncl)).Send()
		c.TableCellText(humanSci(cl.TagValueCount)).Send()
		c.TableCellText(humanSci(cl.MaxBodyIncl)).Send()
		c.TableCellText(fmt.Sprintf("%.2f×", cl.EncodingOverhead)).Send()
		for _, r := range ingressRates {
			c.TableCellText(humanizeExhaust(float64(cl.MaxBodyIncl) / r.hz)).Send()
		}
	}
	rows := len(classes)

	t := c.Table(inst.ids.PrepareStr("stats"), 20, uint64(rows)).Striped(true).Vscroll(true).MaxScrollHeight(320)
	// Scroll the recommended row into view when it changes, but leave the user
	// free to scroll otherwise.
	if markerRow >= 0 && recWidth != inst.statsScrolledWidth {
		t = t.ScrollToRow(uint64(markerRow))
		inst.statsScrolledWidth = recWidth
	}
	t.Send()
}

// ---------------------------------------------------------------------------
// Pure helpers
// ---------------------------------------------------------------------------

// clampMaxExp maps the log-slider float into the advisor's valid domain
// [1, 2^60) so the readout never hits the "too large" rejection at the slider's
// top end.
func clampMaxExp(f float64) (n uint64) {
	if !(f >= 1) { // also catches NaN
		return 1
	}
	if f >= advisorMaxExpCeil {
		return uint64(advisorMaxExpCeil) - 1
	}
	return uint64(f)
}

// zeckExplain renders the tag value as its unique sum of non-consecutive
// Fibonacci numbers. The encoder's two biases cancel (it codes tagValue−1 but
// biases +1 internally), so the Zeckendorf sum of the tag's code bits is the
// tag value itself (ADR-0106; howto §LW_ID_*) — the code literally spells it
// out.
func zeckExplain(tagValue identifier.TagValue) (s string) {
	if tagValue == 0 {
		return "—"
	}
	z, _ := fibonaccicode.EncodeZeckendorf(uint64(tagValue))
	parts := make([]string, 0, 8)
	for i := 63; i >= 0; i-- {
		if z&(uint64(1)<<uint(i)) != 0 {
			parts = append(parts, fmt.Sprintf("%d", fibonaccicode.DecodeZeckendorfV(uint64(1)<<uint(i))))
		}
	}
	return fmt.Sprintf("%d = %s", tagValue, strings.Join(parts, " + "))
}

// humanSci renders a count compactly: small values exact, large ones in three
// significant figures.
func humanSci(n uint64) (s string) {
	if n < 100000 {
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("%.3g", float64(n))
}

// humanizeExhaust renders a time-to-exhaust (in seconds) compactly. The values
// span ~19 orders of magnitude (a wide tag at 10 MHz fills in milliseconds; a
// narrow tag at 100 Hz outlasts the age of the universe), so go-humanize SI
// formatting carries the two open-ended extremes — sub-minute as ms/s, and
// years as yr/kyr/Myr/Gyr (the geology-standard abbreviations) — with a plain
// minute/hour/day ladder in between.
func humanizeExhaust(secs float64) (s string) {
	const (
		minute = 60.0
		hour   = 60 * minute
		day    = 24 * hour
		year   = 365.25 * day
	)
	switch {
	case secs < minute:
		return humanize.SIWithDigits(secs, 1, "s")
	case secs < hour:
		return fmt.Sprintf("%.1f min", secs/minute)
	case secs < day:
		return fmt.Sprintf("%.1f h", secs/hour)
	case secs < year:
		return fmt.Sprintf("%.1f d", secs/day)
	default:
		return humanize.SIWithDigits(secs/year, 1, "yr")
	}
}

// metric renders a label carrying a hover tooltip — used for every displayed
// quantity so the reader can learn what each part means. (terrainscope idiom.)
func metric(text string, tip string) {
	for range c.HoverText(tip).KeepIter() {
		c.Label(text).Send()
	}
}

// kvMono renders "key: <monospace value>" with a hover tooltip. An empty value
// renders the key alone (used for the SQL macro line).
func kvMono(key string, val string, tip string) {
	for range c.HoverText(tip).KeepIter() {
		a := c.Atoms().BeginRichText(key).End()
		if val != "" {
			a = a.BeginRichText(": ").End().BeginRichText(val).Monospace().End()
		}
		c.LabelAtoms(a.Keep()).Send()
	}
}
