package play

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/stergiotis/boxer/public/keelson/runtime/applink"
	"strconv"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"
	"github.com/dustin/go-humanize"
	"github.com/stergiotis/boxer/public/hmi/gloss"
	"github.com/stergiotis/boxer/public/semistructured/cbor/diag"
	"github.com/stergiotis/boxer/public/semistructured/markdown/obsidian"
	"github.com/stergiotis/boxer/public/semistructured/utfsafe"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/codeview"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/color"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/imagedecode"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/leewaywidgets"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/markdown"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/regexsummary"
)

// play_detail_rich.go is the block-face side of ADR-0186 (née ADR-0123's
// content-typed detail cells). A result column named `<label>@<media type>`
// resolves against the gloss catalog (public/hmi/gloss — the parser, the
// gate and every inline face live there); the content family's block faces —
// the markdown widget, the code view, the decoded image — are bound here,
// for the ad-hoc Detail pane and, through RecordCard's block seam,
// for the leeway card:
//
//	SELECT body AS `notes@text/markdown`, thumb AS `shot@image/png` FROM t
//
// Declared, never sniffed. A String column whose text happens to open with '#'
// is not thereby markdown, and a pane that guesses is a pane that is
// confidently wrong on somebody's data.

// richMaxTextBytes bounds a text cell. Past it the cell falls back to the
// ordinary truncated label with the reason attached: the renderers that would
// otherwise take over — a full markdown parse, a syntax highlight, an
// unwrapped label — all scale with the source, and a pane that locks up on a
// row is worse than one that declines it in writing.
const richMaxTextBytes = 1 << 20

// richImageMaxW / richImageMaxH bound an image's *rendered* box, not its
// decode (that is richMaxImagePixels). The box is clamped to the native size
// before use, because FitAspectMaxE scales up as readily as down and a 16×16
// favicon blown up to fill the pane is not a detail view.
const (
	richImageMaxW = 640
	richImageMaxH = 480
)

// richMaxImagePixels bounds the decode. imagedecode checks it against the
// header before allocating, which is the whole point: a 30000×30000 PNG is a
// ~40 KB file and a ~3.6 GB decode.
const richMaxImagePixels = imagedecode.DefaultMaxPixels

// richMarkdownFeatures is the obsidian feature set for a database cell.
//
// Wikilinks and embeds are dropped from the package default: there is no vault
// behind a cell, so NoopResolver would resolve them to `/page` URLs that go
// nowhere. Frontmatter is dropped because a cell is not a note — a leading
// `---` is content here, not metadata.
//
// FeatureGFM is on and buys what it says: tables, strikethrough and task
// lists all render in a declared cell. Footnotes are not part of GFM here:
// they sit behind obsidian.FeatureFootnote (ADR-0255), which this set does
// not include, so `[^1]` stays literal prose in a cell — except that a
// one-word definition (`[^1]: x`) is a CommonMark link reference definition
// and turns the reference into a link.
//
// Math is absent: obsidian.FeatureMath is declared, reserved and consulted by
// nothing, so setting it would change neither the parse nor the render.
const richMarkdownFeatures = obsidian.FeatureGFM |
	obsidian.FeatureCallout |
	obsidian.FeatureHighlight |
	obsidian.FeatureComment

// glossRules is the rule repository the constructor was handed (ADR-0186):
// standing rules and the catalog. Lazily an empty repository over the
// default catalog, so a bare &PlayApp{} in a unit test resolves like a wired
// app with no rule sets does.
func (inst *PlayApp) glossRules() *gloss.Repository {
	if inst.rules == nil {
		inst.rules = gloss.NewRepository(nil)
	}
	return inst.rules
}

// glossCatalog is the catalog every declaration and rule resolves against —
// the repository's.
func (inst *PlayApp) glossCatalog() *gloss.Catalog {
	return inst.glossRules().Catalog()
}

// mediaTypeOnly strips a compact token's parameters: the block-face binding
// keys on the type alone.
func mediaTypeOnly(token string) string {
	if before, _, ok := strings.Cut(token, ";"); ok {
		return before
	}
	return token
}

// hasBlockFace reports whether this pane binds a block face to the media
// type — one built once per (row, column) and held in the cache. The rest of
// the `gloss/*` family shows its inline face, wrapped, under the caption;
// gloss/url and gloss/taggedid are the two presentation glosses with a face
// of their own and nothing to cache (a hyperlink, a split spelled out),
// handled by name where the faces render.
func hasBlockFace(mediaType string) bool {
	switch mediaType {
	case gloss.MediaTypeMarkdown, gloss.MediaTypePlain, gloss.MediaTypeJSON,
		gloss.MediaTypeSQL, gloss.MediaTypeGo, gloss.MediaTypeCBOR,
		gloss.MediaTypeRegexp,
		gloss.MediaTypePNG, gloss.MediaTypeJPEG, gloss.MediaTypeGIF:
		return true
	}
	return gloss.IsWAVMediaType(mediaType)
}

// isImageType reports the media types whose block face is a decoded image.
func isImageType(mediaType string) bool {
	return mediaType == gloss.MediaTypePNG || mediaType == gloss.MediaTypeJPEG || mediaType == gloss.MediaTypeGIF
}

// cellRaw returns a cell's undecorated content as a string: the bytes of a
// string or binary value, else the plain rendering, so a nonsense-but-
// harmless `SELECT 42 AS x@text/plain` renders the number rather than
// nothing.
//
// It exists because formatCell must never touch a declared cell: formatCell
// hex-encodes Binary, so reading a one-megabyte PNG through it costs two
// megabytes of string — and the section loop calls it on every column merely
// to test the empty-skip.
//
// The string aliases the Arrow buffer for the string and binary types (see
// gloss.ArrowCell.Raw), so it is valid for the record's lifetime and MUST NOT
// be retained past the frame. The cache stores what it derives, never this.
func cellRaw(rec arrow.RecordBatch, col int, row int64) (raw string, ok bool) {
	cell := gloss.ArrowCell{Arr: rec.Column(col), Row: int(row)}
	if cell.IsNull() {
		return "", false
	}
	if raw, ok = cell.Raw(); ok {
		return raw, true
	}
	return cell.Text(), true
}

// richEntry is one rendered-once artifact. Exactly one of doc / job / pixels
// is live, selected by the declaration's media type — unless reason is set,
// in which case none are and the cell falls back to a truncated label.
type richEntry struct {
	doc    *markdown.Doc
	job    typed.RetainedFffiHolderTyped[c.CodeViewJobS]
	hasJob bool
	// lines is the line count of the *rendered* source behind job, which is
	// not the line count of the cell's text: indented JSON and CBOR
	// diagnostic notation both come from a source that is usually one line.
	// It is what the card reserves height from.
	lines    int
	pixels   []uint32
	widthPx  uint32
	heightPx uint32
	// srcW and srcH are the decoded image's own size, which is what it is
	// laid out by; widthPx and heightPx are the retained pixels', smaller
	// when the entry was reduced to a thumbnail no longer than side on its
	// longer edge (side 0: not reduced).
	srcW, srcH uint32
	side       uint32
	text       string
	reason     string
	// audio is a recording, reduced (ADR-0245 §SD6); its face is drawn by
	// the app, which owns the now-playing session, not by renderBody.
	audio *audioArtifact
}

// richCellCache memoises the artifacts for the columns of ONE row.
//
// Every block face here needs this, and the interning in codeview is not it:
// BuildRetained interns the *already-serialized* buffer
// (unique.Make(string(raw)), fffi2_typed_impl.go:170), so the highlighter and
// the buffer construction still run on every call. markdown.Parse builds a
// segment tree and exists to be hoisted; decoding a PNG per frame is not
// arguable.
//
// Keyed on (executed, row) — the Detail pane shows one row, so the working set
// is that row's columns and needs no LRU to stay bounded. `executed` is the
// same freshness token the pager, the World pane and KanbanDriver's fold key
// on; without it, re-running a query that returns different bytes at the same
// row index would show the old ones.
type richCellCache struct {
	ids     *c.WidgetIdStack
	tracker *c.ImageVersionTracker[string]
	// openLink follows a boxer: link clicked in a markdown cell
	// (ADR-0409); nil leaves every link a hyperlink, for a cache
	// whose owner cannot follow one. linkHover is such a link's hover.
	openLink  func(url string)
	linkHover func(url string) string

	forExecuted time.Time
	forRow      int64
	entries     map[richKey]*richEntry

	// pendingExecuted is stashed by renderDetailTab before dispatch — the
	// PanelI Render signature carries no result metadata (the World and Kanban
	// panes' noteExecuted handoff).
	pendingExecuted time.Time

	// thumbSide, when not zero, reduces every image this cache decodes to a
	// thumbnail no longer than thumbSide on its longer edge, and only the
	// thumbnail is retained: a cache serving many rows at a bounded box
	// (Chat, ADR-0239; Cards, ADR-0245) then costs thumbnails, not
	// originals. Detail, one row at a large box, leaves it zero.
	thumbSide uint32

	// generation bumps whenever the cache is dropped, and is the image
	// widget's contentVersion. The tracker keys by widget id, which is stable
	// per column across rows — so without a changing version, selecting a
	// second row would show the first row's texture.
	generation uint64
}

// richKey addresses one artifact of the row: the result column and, on the
// leeway card, which of the column's values — the card shows every attribute
// of a tagged column, one value each, in drive order; the ad-hoc pane shows
// one value per column and uses ordinal 0.
type richKey struct {
	col int
	ord int
}

func (inst richKey) String() string {
	return strconv.Itoa(inst.col) + "-" + strconv.Itoa(inst.ord)
}

func newRichCellCache(ids *c.WidgetIdStack) *richCellCache {
	return &richCellCache{
		ids:     ids,
		tracker: c.NewImageVersionTracker[string](),
		forRow:  -1,
		entries: make(map[richKey]*richEntry, 4),
	}
}

// noteExecuted hands the cache the active result's freshness token before
// dispatch.
func (inst *richCellCache) noteExecuted(t time.Time) { inst.pendingExecuted = t }

// syncTo drops the cache when the row or the result changed.
//
// Nil-receiver-safe: renderDetailPane calls this before every Detail body,
// including the leeway card path that never reaches a declared cell, and the
// tests construct a bare &PlayApp{} for unrelated unit work. Matches the
// nil-guard RenderDefaultDetailContent already keeps on inst.cards.
func (inst *richCellCache) syncTo(row int64) {
	if inst == nil {
		return
	}
	if inst.forRow == row && inst.forExecuted.Equal(inst.pendingExecuted) {
		return
	}
	inst.forRow = row
	inst.forExecuted = inst.pendingExecuted
	clear(inst.entries)
	inst.generation++
}

// entryFor returns the artifact for one declared cell, building it on first
// use. raw is frame-lifetime (see cellRaw); everything retained here is
// derived from it, never it.
func (inst *richCellCache) entryFor(key richKey, d gloss.Declaration, raw string) *richEntry {
	if e, ok := inst.entries[key]; ok {
		return e
	}
	e := buildRichEntry(d, raw, inst.thumbSide)
	inst.entries[key] = e
	return e
}

// shortOf reports whether an image entry was reduced below side while its
// source is larger — built for a box that has since grown.
func (inst *richEntry) shortOf(side uint32) bool {
	return inst.side != 0 && inst.side < side && max(inst.widthPx, inst.heightPx) < max(inst.srcW, inst.srcH)
}

// buildRichEntry does the once-per-(result, row, column) work: parse, highlight
// or decode. A failure is not an error to log but a string to show — the cell
// falls back to the truncated label carrying the reason. thumbSide, when not
// zero, reduces an image to a thumbnail (richCellCache.thumbSide).
func buildRichEntry(d gloss.Declaration, raw string, thumbSide uint32) *richEntry {
	e := &richEntry{}
	if d.Reason != "" {
		e.reason = d.Reason
		return e
	}
	mt := mediaTypeOnly(d.MediaType)
	isImage := mt == gloss.MediaTypePNG || mt == gloss.MediaTypeJPEG || mt == gloss.MediaTypeGIF
	if gloss.IsWAVMediaType(mt) {
		// Bounded by its own limit, not the text one: a recording is bytes.
		e.audio = buildAudioArtifact(raw)
		e.reason = e.audio.reason
		return e
	}
	if !isImage && len(raw) > richMaxTextBytes {
		e.reason = fmt.Sprintf("%s is over the %s inline limit",
			humanize.IBytes(uint64(len(raw))), humanize.IBytes(richMaxTextBytes))
		return e
	}
	switch mt {
	case gloss.MediaTypeMarkdown:
		e.doc = markdown.ParseWith([]byte(raw), markdown.ParseOptions{Features: richMarkdownFeatures})
	case gloss.MediaTypePlain:
		// EnsureUTF8 for the same reason formatCell does it: a ClickHouse
		// String is byte-arbitrary, and shipping invalid UTF-8 through
		// c.Label breaks the FFFI wire mid-frame.
		e.text = utfsafe.EnsureUTF8(raw)
	case gloss.MediaTypeJSON:
		src := richIndentJSON(raw)
		e.job = codeview.BuildJson(src)
		e.hasJob, e.lines = true, countLines(src)
	case gloss.MediaTypeSQL:
		src := utfsafe.EnsureUTF8(raw)
		e.job = codeview.BuildSql(src)
		e.hasJob, e.lines = true, countLines(src)
	case gloss.MediaTypeGo:
		src := utfsafe.EnsureUTF8(raw)
		e.job = codeview.BuildGo(src)
		e.hasJob, e.lines = true, countLines(src)
	case gloss.MediaTypeRegexp:
		// The pattern itself, run through regexhighlight's RE2 lexer by
		// codeview — group parens coloured by nesting depth, and the two
		// byte-level certainties (a trailing `\`, an unopened `)`) in the
		// error colour. Cloned rather than aliased: the anchor row below the
		// view seeds the explorer with this string and the widget retains it
		// for the life of the process, where raw is good for the frame only
		// (cellRaw).
		src := strings.Clone(utfsafe.EnsureUTF8(raw))
		e.job = codeview.BuildRegex(src)
		e.hasJob, e.lines, e.text = true, countLines(src), src
	case gloss.MediaTypeCBOR:
		// One walk serves both the highlighted job and the line count; a
		// malformed item is not a reason here but a rendering — diag prints
		// what parsed, the failure as an error span and the remainder as
		// hex, which is the whole point of showing a person the bytes.
		spans, _ := diag.Print([]byte(raw), richCborOptions(d))
		e.job = codeview.BuildCborDiagSpans(spans)
		e.hasJob, e.lines = true, countSpanLines(spans)
	case gloss.MediaTypePNG, gloss.MediaTypeJPEG, gloss.MediaTypeGIF:
		if thumbSide > 0 {
			t, err := imagedecode.DecodeThumbnailRGBA8([]byte(raw), richMaxImagePixels, int(thumbSide))
			if err != nil {
				e.reason = err.Error()
				return e
			}
			e.pixels, e.widthPx, e.heightPx = t.Pixels, t.WidthPx, t.HeightPx
			e.srcW, e.srcH, e.side = t.SrcWidthPx, t.SrcHeightPx, thumbSide
			return e
		}
		pixels, w, h, err := imagedecode.DecodeRGBA8([]byte(raw), richMaxImagePixels)
		if err != nil {
			e.reason = err.Error()
			return e
		}
		e.pixels, e.widthPx, e.heightPx, e.srcW, e.srcH = pixels, w, h, w, h
	}
	return e
}

// richIndentJSON pretty-prints a JSON cell, falling back to the source
// verbatim when it does not parse. A column declared application/json that
// holds something else is still worth highlighting as best it can — the
// highlighter degrades to plain spans on a parse error by design.
func richIndentJSON(raw string) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(raw), "", "  "); err != nil {
		return utfsafe.EnsureUTF8(raw)
	}
	return utfsafe.EnsureUTF8(buf.String())
}

// richCborOptions is the block rendering a declared CBOR cell asks for. It
// comes from the bound instance where there is one, so the pretty face and
// the cell's compact face cannot disagree about `;sequence`; a declaration
// that did not bind (Reason set) never reaches here.
func richCborOptions(d gloss.Declaration) diag.Options {
	if inst, ok := d.Instance.(gloss.CborOptionsI); ok {
		return inst.Options(false)
	}
	return diag.Options{TagComments: true}
}

// countLines is the height estimate's line count: the card reserves a row
// per line, and a source with no trailing newline still has a last line.
func countLines(src string) int {
	return strings.Count(src, "\n") + 1
}

// countSpanLines is countLines over spans, so the notation is not
// concatenated a second time only to be counted.
func countSpanLines(spans []diag.Span) int {
	n := 1
	for i := range spans {
		n += strings.Count(spans[i].Text, "\n")
	}
	return n
}

// renderRichCell draws one declared cell: a caption line naming the column and
// its declared type, then the rendered body beneath it. Unlike an ordinary
// cell — a Horizontal of label and value — a document needs the full width, so
// the body sits under the caption rather than beside it.
//
// Three bodies: the reason (declared, cannot be honoured — the plain first
// line plus why), a block face when this pane binds one to the media type,
// else the gloss's inline face, wrapped.
func (inst *PlayApp) renderRichCell(col int, d gloss.Declaration, cell gloss.ArrowCell) {
	raw, ok := cell.Raw()
	if !ok {
		raw = cell.Text()
	}
	reason := d.Reason
	if reason == "" {
		if ok, why := d.Instance.Accepts(cell.Kind()); !ok {
			reason = why
		}
	}
	for range c.Vertical().KeepIter() {
		for range c.Horizontal().KeepIter() {
			for rt := range c.RichTextLabel(d.Label) {
				rt.Weak()
			}
			for rt := range c.RichTextLabel(d.MediaType) {
				rt.Small().Weak()
			}
		}
		if reason != "" {
			// The declared render is unavailable: show the cell as it would
			// have looked without the declaration, and say why.
			c.Label(gloss.FirstLine(raw)).Truncate().Send()
			for rt := range c.RichTextLabel(reason) {
				rt.Small().Weak()
			}
			return
		}
		if !hasBlockFace(mediaTypeOnly(d.MediaType)) {
			face := d.Instance.Inline(cell)
			switch mediaTypeOnly(d.MediaType) {
			case gloss.MediaTypeURL:
				// A presentation gloss with a block face of its own: a
				// hyperlink to the value, opened by the host's opener. The
				// inline face is the caption; the URL is the raw value.
				c.HyperlinkTo(face.Text, raw).OpenInNewTab(true).Send()
				return
			case gloss.MediaTypeTaggedId:
				// The other one: the split spelled out, and the whole word
				// in the two spellings a query and a debugger want.
				inst.renderTaggedIdBlock("detail-"+strconv.Itoa(col), inst.taggedIdBlockFor(face, cell))
				return
			}
			if col, toned := toneColor(face.Tone); toned {
				for rt := range c.RichTextLabelColored(col, color.Transparent, face.Text) {
					rt.Monospace()
				}
			} else {
				c.Label(face.Text).Wrap().Send()
			}
			return
		}
		key := richKey{col: col}
		e := inst.richCells.entryFor(key, d, raw)
		if e.reason != "" {
			c.Label(gloss.FirstLine(raw)).Truncate().Send()
			for rt := range c.RichTextLabel(e.reason) {
				rt.Small().Weak()
			}
			return
		}
		if e.audio != nil {
			row := inst.richCells.forRow
			inst.renderAudioFace(inst.richCells.ids, "play-detail-audio-"+key.String(), audioKey("detail", col, row, 0),
				e.audio, audioFaceWidth, audioDetailHeight, func() string { r, _ := cell.Raw(); return r })
			return
		}
		inst.richCells.renderBody(key, d, e)
		if mediaTypeOnly(d.MediaType) == gloss.MediaTypeRegexp {
			inst.renderRegexpAnchor("detail-"+strconv.Itoa(col), d.Label, e.text)
		}
	}
}

// taggedIdBlock is one tagged-id cell's block face, settled before it is
// drawn. The leeway card declares a row's height before the faces are laid
// out, so height() and renderTaggedIdBlock must agree — computing the shape
// once, here, is what keeps them from drifting apart.
type taggedIdBlock struct {
	face  gloss.Inline
	parts gloss.TaggedIdParts
	// split is false for a word that is not a tagged id at all — no
	// fibonacci comma, or a code past the uint32 tag-value domain. The face
	// then shows the plain value in the warning tone and note says why.
	split bool
	note  string
	// copyable is CanCopy at the time the block was built: without a bus the
	// clipboard is unreachable and the buttons are withheld rather than
	// rendered dead.
	copyable bool
}

// taggedIdBlockFor settles one cell's block face.
func (inst *PlayApp) taggedIdBlockFor(face gloss.Inline, cell gloss.CellI) (b taggedIdBlock) {
	b.face = face
	if cell.IsNull() {
		return b
	}
	v, read := gloss.ReadTaggedId(cell)
	if !read {
		b.note = "not a number: no id to split"
		return b
	}
	p, ok := gloss.SplitTaggedId(v)
	if !ok {
		b.note = "not a tagged id: the word carries no fibonacci comma"
		return b
	}
	b.parts, b.split, b.copyable = p, true, inst.CanCopy()
	return b
}

// The tagged-id block's parts, measured against a rendered card row rather
// than assumed: a laid-out line is taller than the font size, and the copy
// row is a button, which is taller again. A row declares its height before
// its faces are laid out, so an underestimate clips — the first cut counted
// the buttons as one more text line and cut them in half.
const (
	taggedIdFaceHeight   = 24.0
	taggedIdLineHeight   = 24.0
	taggedIdButtonHeight = 30.0
)

// height is what the card reserves for the block: the face, the account
// beneath it, and the copy row when there is a clipboard to copy to.
func (inst taggedIdBlock) height() float32 {
	h := taggedIdFaceHeight
	switch {
	case inst.split:
		h += 2 * taggedIdLineHeight
	case inst.note != "":
		h += taggedIdLineHeight
	}
	if inst.split && inst.copyable {
		h += taggedIdButtonHeight
	}
	return float32(h) + cardBlockPad
}

// renderTaggedIdBlock draws gloss/taggedid's block face: the two halves the
// inline face shows, then what they are — the tag value with its fibonacci
// code width, the counter with the room its tag leaves — and the whole word
// in the two spellings that get pasted, decimal for a `WHERE id =` and hex
// for anything reading bits.
//
// scope must be unique per cell: two id columns in one pane would otherwise
// derive the same button ids, and a duplicate id is a silent SendResp, not
// a panic.
func (inst *PlayApp) renderTaggedIdBlock(scope string, b taggedIdBlock) {
	if col, toned := toneColor(b.face.Tone); toned {
		for rt := range c.RichTextLabelColored(col, color.Transparent, b.face.Text) {
			rt.Monospace().Strong()
		}
	} else {
		for rt := range c.RichTextLabel(b.face.Text) {
			rt.Monospace().Strong()
		}
	}
	if !b.split {
		if b.note != "" {
			for rt := range c.RichTextLabel(b.note) {
				rt.Small().Weak()
			}
		}
		return
	}
	p := b.parts
	for rt := range c.RichTextLabel(fmt.Sprintf("tag value %s · %d-bit code",
		humanize.Comma(int64(p.TagValue)), p.TagWidth)) {
		rt.Small().Weak()
	}
	for rt := range c.RichTextLabel(fmt.Sprintf("counter %s of %s",
		humanize.Comma(int64(p.Body)), humanize.Comma(int64(p.MaxBody)))) {
		rt.Small().Weak()
	}
	if !b.copyable {
		return
	}
	dec := strconv.FormatUint(p.Id, 10)
	hex := p.Hex()
	for range c.Horizontal().KeepIter() {
		if c.Button(inst.ids.PrepareStr("play-tid-dec-"+scope), c.Atoms().Text("Copy id").Keep()).
			SendResp().HasPrimaryClicked() {
			inst.copyToClipboard("the id", dec)
		}
		if c.Button(inst.ids.PrepareStr("play-tid-hex-"+scope), c.Atoms().Text("Copy hex").Keep()).
			SendResp().HasPrimaryClicked() {
			inst.copyToClipboard("the id as hex", hex)
		}
	}
}

// renderBody draws the artifact itself.
func (inst *richCellCache) renderBody(key richKey, d gloss.Declaration, e *richEntry) {
	switch mediaTypeOnly(d.MediaType) {
	case gloss.MediaTypeMarkdown:
		if e.doc == nil {
			return
		}
		// One scope per cell, so two cells' documents cannot collide.
		for range c.IdScope(inst.ids.PrepareStr(key.String())) {
			in := markdown.Input{Ids: inst.ids, ScopeKey: "play-detail-md", Doc: e.doc}
			if inst.openLink != nil {
				in.LinkClaims, in.LinkHover = applink.Claimed, inst.linkHover
			}
			for _, l := range markdown.Render(in).Links {
				inst.openLink(l.URL)
			}
		}
	case gloss.MediaTypePlain:
		c.Label(e.text).Wrap().Send()
	case gloss.MediaTypeJSON, gloss.MediaTypeSQL, gloss.MediaTypeGo, gloss.MediaTypeCBOR,
		gloss.MediaTypeRegexp:
		if !e.hasJob {
			return
		}
		c.CodeView(inst.ids.PrepareStr("play-detail-code-"+key.String()), e.job).Send()
	case gloss.MediaTypePNG, gloss.MediaTypeJPEG, gloss.MediaTypeGIF:
		inst.renderImage(key, e, richImageMaxW, richImageMaxH)
	}
}

// renderImage draws a decoded cell image, bounded to maxW × maxH and
// version-tracked.
func (inst *richCellCache) renderImage(key richKey, e *richEntry, maxW, maxH uint32) {
	if len(e.pixels) == 0 {
		return
	}
	imgKey := "play-detail-img-" + key.String()
	// Two separate PrepareStr creators: each is a single-use state machine, so
	// reusing one across Derive() and the Image call panics (the worldmap's
	// note at paintMap).
	imgId := inst.ids.PrepareStr(imgKey).Derive()
	// PixelsToSendFor, not PixelsToSend: the Detail pane is a dock tab, whose
	// body renders every frame into a buffer the host only interprets when the
	// tab is active. A hidden tab's upload is discarded and the idle LRU can
	// evict the texture underneath it, so "sent" is not "received". The For
	// variant consults the host's starved-texture report and re-ships.
	pixels := inst.tracker.PixelsToSendFor(imgKey, imgId, inst.generation, e.pixels)
	// Clamp the box to the native size: FitAspectMaxE scales up to fill the
	// box, and a favicon rendered 640 wide is not a detail view. The
	// source's size, not the retained pixels': a thumbnail is laid out as
	// the image it stands for.
	boxW := min(e.srcW, maxW)
	boxH := min(e.srcH, maxH)
	c.Image(inst.ids.PrepareStr(imgKey),
		e.widthPx, e.heightPx, inst.generation,
		uint8(c.FitAspectMaxE), boxW, boxH,
		uint8(c.FilterLinearE), c.TintNoneRgba, pixels).
		Send()
}

// regexpAnchorHeight is what the anchor row under a highlighted pattern
// occupies: one line carrying the magnifying glass, the compile-status dot
// and the toggle glyph. A card row declares its height before its faces are
// laid out, so an underestimate clips the toggle out of the cell it belongs
// to — measured against a rendered row, like the tagged-id block's parts.
const regexpAnchorHeight = 24.0

// renderRegexpAnchor draws the second half of gloss/regexp's block face. The
// codeview above it already shows the pattern, highlighted, so the
// regexsummary row is emitted with its own pattern display suppressed: what
// is left is the affordance — the magnifying glass, the compile-status dot,
// and the toggle that opens the regex explorer in a window tethered to this
// cell by a bezier and seeded with this cell's pattern.
//
// The explorer is the standalone regex_explorer body, so its haystack, its
// Test / List / Replace tabs and its clickhouse-local lane come along; the
// bus is what that lane runs on, and without one the Go-side preview still
// works. Seeding is one-way — editing the pattern in the explorer does not
// write back to the result.
//
// label names the window ("regex: <label>"). scope must be unique per cell:
// two pattern columns in one pane would otherwise share one toggle and one
// explorer. pattern must be a string of our own, not a cell's raw view of
// the Arrow buffer — the widget retains what it is seeded with.
func (inst *PlayApp) renderRegexpAnchor(scope string, label string, pattern string) {
	if inst.regexAnchors == nil {
		inst.regexAnchors = map[string]*regexsummary.State{}
	}
	st := inst.regexAnchors[scope]
	if st == nil {
		st = &regexsummary.State{}
		inst.regexAnchors[scope] = st
	}
	regexsummary.Render(regexsummary.Input{
		Ids:         inst.ids,
		ScopeKey:    "regexp-" + scope,
		Pattern:     pattern,
		State:       st,
		Bus:         inst.bus,
		Title:       "regex: " + label,
		HidePattern: true,
	})
}

// firstLineOf is the fallback rendering for text that could not be rendered
// as declared, and the one-line form other panes give an error message:
// gloss.FirstLine, kept under its play name for the callers here.
func firstLineOf(raw string) string {
	return gloss.FirstLine(raw)
}

// The leeway card's block faces (ADR-0186, its 2026-08-15 Update). The card
// declares each row's height before the faces are laid out, so a text
// face's height is estimated from its source lines — cardBlockLineHeight a
// line, at most cardBlockMaxLines of them — and the face scrolls inside the
// area when the estimate runs short (wrapped paragraphs, a heading's larger
// type). Images are boxed smaller than in the ad-hoc pane: a card row is
// not a detail view of one picture.
const (
	cardBlockLineHeight = 18.0
	cardBlockMaxLines   = 12
	cardBlockPad        = 8.0
	cardImageMaxW       = 400
	cardImageMaxH       = 240
)

// cardBlockFace reports whether a resolved column gets a block face on the
// card: bound, its items accepted, and a media type this pane has a face
// for.
func cardBlockFace(gc *glossColumn) bool {
	return gc.glossedElem() && drawsAsBlock(gc.mediaType)
}

// drawsAsBlock reports the media types glossBlock draws as a block outside
// the ad-hoc Detail pane: every block face, and the presentation glosses
// whose block is a control — a link, a tagged id. The leeway card and the
// Cards pane (ADR-0245) both ask it.
func drawsAsBlock(mediaType string) bool {
	return hasBlockFace(mediaType) || mediaType == gloss.MediaTypeURL || mediaType == gloss.MediaTypeTaggedId
}

// cardBlock builds the block face for one card value: the same artifact
// renderRichCell would show for the value's text, keyed by (column, ordinal)
// since the card shows every attribute of a column, with the height the
// card should reserve. text is the value's marshalled text, owned by the
// caller's buffer — retaining it (a plain-text face does) is fine.
func (inst *PlayApp) cardBlock(gc *glossColumn, key richKey, text string, kind gloss.ValueKindE) leewaywidgets.CellBlock {
	return inst.glossBlock(inst.richCells, "card", gc, key, text, kind)
}

// glossBlock is cardBlock over any artifact cache: the Chat pane (ADR-0239)
// draws the same faces inside a bubble from a cache of its own, keyed by
// message rather than by the one row the Detail card shows. prefix keeps the
// two panes' widget-id scopes apart when both show a face for one key.
func (inst *PlayApp) glossBlock(cache *richCellCache, prefix string, gc *glossColumn, key richKey, text string, kind gloss.ValueKindE) leewaywidgets.CellBlock {
	if gc.mediaType == gloss.MediaTypeURL {
		face := gc.inst.Inline(gloss.TextCell{S: text, K: kind})
		url := strings.TrimSpace(text)
		return leewaywidgets.CellBlock{Render: func() {
			c.HyperlinkTo(face.Text, url).OpenInNewTab(true).Send()
		}}
	}
	if gc.mediaType == gloss.MediaTypeTaggedId {
		cell := gloss.TextCell{S: text, K: kind}
		b := inst.taggedIdBlockFor(gc.inst.Inline(cell), cell)
		scope := prefix + "-" + key.String()
		return leewaywidgets.CellBlock{
			Height: b.height(),
			Render: func() {
				// PushId, as the text faces below do: the buttons sit inside
				// a cell that may hold several of the column's values.
				for range c.PushId(cache.ids.PrepareStr("play-" + prefix + "-tid-" + scope)).KeepIter() {
					inst.renderTaggedIdBlock(scope, b)
				}
			},
		}
	}
	d, _ := gc.declaration(gc.label)
	e := cache.entryFor(key, d, text)
	if e.reason != "" {
		// Declared, cannot be honoured: the first line and why, as the
		// ad-hoc pane shows it.
		first, reason := gloss.FirstLine(text), e.reason
		return leewaywidgets.CellBlock{Height: 2*cardBlockLineHeight + cardBlockPad, Render: func() {
			c.Label(first).Truncate().Send()
			for rt := range c.RichTextLabel(reason) {
				rt.Small().Weak()
			}
		}}
	}
	mt := gc.mediaType
	scope := "play-" + prefix + "-block-" + key.String()
	if e.audio != nil {
		// text is the caller's for the frame, and the face reads it only
		// inside this frame's Render, when the user starts the recording.
		akey := audioKey(prefix, key.col, int64(cache.generation), key.ord)
		return leewaywidgets.CellBlock{Height: audioDetailHeight + cardBlockPad, Render: func() {
			inst.renderAudioFace(cache.ids, scope, akey, e.audio, audioFaceWidth, audioDetailHeight, func() string { return text })
		}}
	}
	if isImageType(mt) {
		return leewaywidgets.CellBlock{Height: float32(min(e.srcH, cardImageMaxH)) + cardBlockPad, Render: func() {
			for range c.PushId(cache.ids.PrepareStr(scope)).KeepIter() {
				cache.renderImage(key, e, cardImageMaxW, cardImageMaxH)
			}
		}}
	}
	// The rendered artifact's line count where the entry knows it (the code
	// views render an indented or pretty-printed source, not the cell's
	// text); the text's own otherwise.
	srcLines := e.lines
	if srcLines == 0 {
		srcLines = countLines(text)
	}
	lines := min(srcLines, cardBlockMaxLines)
	height := float32(lines)*cardBlockLineHeight + cardBlockPad
	// gloss/regexp's face is the highlighted pattern *and* the explorer's
	// anchor, so the row reserves the anchor's line as well.
	anchored := mt == gloss.MediaTypeRegexp
	if anchored {
		height += regexpAnchorHeight
	}
	return leewaywidgets.CellBlock{Height: height, Render: func() {
		// PushId keeps the ScrollArea's egui id apart from a sibling block's
		// in the same cell; the vertical scroll takes what the estimate
		// missed, and AutoShrink lets a short face stop short.
		for range c.PushId(cache.ids.PrepareStr(scope)).KeepIter() {
			// A bubble is as wide as its text; a card's cell is given its width.
			for range c.ScrollArea().Vscroll(true).AutoShrink(prefix == chatBlockPrefix, true).KeepIter() {
				cache.renderBody(key, d, e)
			}
			if anchored {
				// Outside the scroll area: the anchor is the cell's
				// affordance, not part of the pattern that scrolls under it.
				inst.renderRegexpAnchor(scope, gc.label, e.text)
			}
		}
	}}
}
