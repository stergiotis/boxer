package enginelog

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/stergiotis/boxer/public/functional/option"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ErrMalformedLine is what a line that is not one the server writes decodes
// to: not a JSON object, a member of the wrong type, a time that does not
// parse. A caller counts it and goes on with the next line.
var ErrMalformedLine = errors.New("malformed line")

// decodeOptions are lenient where leniency loses nothing: a member written
// twice keeps the last value, and a user agent with invalid UTF-8 does not
// cost the line. Unknown members are ignored, which is the v2 default.
var decodeOptions = json.JoinOptions(
	jsontext.AllowDuplicateNames(true),
	jsontext.AllowInvalidUTF8(true),
)

// EntryKindE is the `event` member of a request log line.
type EntryKindE uint8

const (
	EntryKindOther EntryKindE = iota
	EntryKindStart
	EntryKindRequest
	EntryKindStop
)

// Entry is one decoded line of the request log: Run for a `start` or a
// `stop`, Request for a `request`. A line naming an event this package
// does not know is EntryKindOther and carries its time only.
type Entry struct {
	Kind    EntryKindE
	Offset  int64
	Ts      time.Time
	Run     Run
	Request Request
}

// entryWire is a request log line as JSON: every member a pointer, so an absent
// member stays distinguishable from a zero one.
type entryWire struct {
	Ts    *string `json:"ts"`
	Event *string `json:"event"`
	Pid   *int64  `json:"pid"`

	Server *struct {
		Ctx   *int64 `json:"ctx"`
		Slots *int64 `json:"slots"`
	} `json:"server"`
	Engine *struct {
		Model *struct {
			Name   *string `json:"name"`
			Family *string `json:"family"`
		} `json:"model"`
		Device *struct {
			Backend *string `json:"backend"`
		} `json:"device"`
	} `json:"engine"`

	Id      *string `json:"id"`
	Method  *string `json:"method"`
	Path    *string `json:"path"`
	Ua      *string `json:"ua"`
	Status  *int64  `json:"status"`
	Outcome *string `json:"outcome"`
	Error   *string `json:"error"`

	Model       *string  `json:"model"`
	Stream      *bool    `json:"stream"`
	Tools       *bool    `json:"tools"`
	Think       *string  `json:"think"`
	ThinkBudget *int64   `json:"think_budget"`
	Images      *int64   `json:"images"`
	MaxTokens   *int64   `json:"max_tokens"`
	Temperature *float64 `json:"temperature"`
	TopP        *float64 `json:"top_p"`
	TopK        *int64   `json:"top_k"`
	MinP        *float64 `json:"min_p"`

	Session *string `json:"session"`
	Turn    *int64  `json:"turn"`
	Step    *int64  `json:"step"`

	PromptTokens  *int64  `json:"prompt_tokens"`
	Slot          *int64  `json:"slot"`
	LiveTokens    *int64  `json:"live_tokens"`
	CommonTokens  *int64  `json:"common_tokens"`
	SlotSession   *string `json:"slot_session"`
	SlotRoute     *string `json:"slot_route"`
	EvictedTokens *int64  `json:"evicted_tokens"`
	CachedTokens  *int64  `json:"cached_tokens"`
	CacheSource   *string `json:"cache_source"`
	CacheMiss     *string `json:"cache_miss"`

	CompletionTokens *int64  `json:"completion_tokens"`
	ThinkTokens      *int64  `json:"think_tokens"`
	DecodeSteps      *int64  `json:"decode_steps"`
	ToolCalls        *int64  `json:"tool_calls"`
	Finish           *string `json:"finish"`

	ParseMs   *float64 `json:"parse_ms"`
	QueueMs   *float64 `json:"queue_ms"`
	PrefillMs *float64 `json:"prefill_ms"`
	TtftMs    *float64 `json:"ttft_ms"`
	DecodeMs  *float64 `json:"decode_ms"`
	PostMs    *float64 `json:"post_ms"`
	TotalMs   *float64 `json:"total_ms"`

	PrefillTps *float64 `json:"prefill_tps"`
	DecodeTps  *float64 `json:"decode_tps"`
}

func opt[T any](p *T) (o option.Option[T]) {
	if p != nil {
		o = option.Some(*p)
	}
	return
}

// parseTime reads the server's UTC times: RFC 3339, with or without
// fractional seconds.
func parseTime(s *string) (t time.Time, ok bool) {
	if s == nil {
		return
	}
	var err error
	t, err = time.Parse(time.RFC3339Nano, *s)
	ok = err == nil
	return
}

// DecodeRequestLogLine decodes one line of the request log found at
// offset. A line that does not decode, or lacks its time or its event,
// returns an error wrapping ErrMalformedLine.
func DecodeRequestLogLine(line []byte, offset int64) (e Entry, err error) {
	var w entryWire
	if uErr := json.Unmarshal(line, &w, decodeOptions); uErr != nil {
		err = eb.Build().Int64("offset", offset).Str("cause", uErr.Error()).Errorf("decode a request log line: %w", ErrMalformedLine)
		return
	}
	ts, ok := parseTime(w.Ts)
	if !ok || w.Event == nil {
		err = eb.Build().Int64("offset", offset).Errorf("a request log line without a time or an event: %w", ErrMalformedLine)
		return
	}
	e.Offset, e.Ts = offset, ts
	switch *w.Event {
	case "start":
		e.Kind = EntryKindStart
		e.Run = runOf(&w)
	case "stop":
		e.Kind = EntryKindStop
		e.Run = Run{Pid: opt(w.Pid)}
	case "request":
		e.Kind = EntryKindRequest
		e.Request = requestOf(&w)
	default:
		e.Kind = EntryKindOther
	}
	return
}

func runOf(w *entryWire) (r Run) {
	r.Pid = opt(w.Pid)
	if w.Server != nil {
		r.Ctx, r.Slots = opt(w.Server.Ctx), opt(w.Server.Slots)
	}
	if w.Engine != nil {
		if w.Engine.Model != nil {
			r.Model, r.Family = opt(w.Engine.Model.Name), opt(w.Engine.Model.Family)
		}
		if w.Engine.Device != nil {
			r.Backend = opt(w.Engine.Device.Backend)
		}
	}
	return
}

func requestOf(w *entryWire) (r Request) {
	r.Id, r.Method, r.Path, r.Ua = opt(w.Id), opt(w.Method), opt(w.Path), opt(w.Ua)
	r.Status, r.Outcome, r.Error = opt(w.Status), opt(w.Outcome), opt(w.Error)
	r.Model, r.Stream, r.Tools, r.Think = opt(w.Model), opt(w.Stream), opt(w.Tools), opt(w.Think)
	r.ThinkBudget, r.Images, r.MaxTokens = opt(w.ThinkBudget), opt(w.Images), opt(w.MaxTokens)
	r.Temperature, r.TopP, r.TopK, r.MinP = opt(w.Temperature), opt(w.TopP), opt(w.TopK), opt(w.MinP)
	r.Session, r.Turn, r.Step = opt(w.Session), opt(w.Turn), opt(w.Step)
	r.PromptTokens, r.Slot, r.LiveTokens, r.CommonTokens = opt(w.PromptTokens), opt(w.Slot), opt(w.LiveTokens), opt(w.CommonTokens)
	r.SlotSession, r.SlotRoute, r.EvictedTokens = opt(w.SlotSession), opt(w.SlotRoute), opt(w.EvictedTokens)
	r.CachedTokens, r.CacheSource, r.CacheMiss = opt(w.CachedTokens), opt(w.CacheSource), opt(w.CacheMiss)
	r.CompletionTokens, r.ThinkTokens, r.DecodeSteps, r.ToolCalls = opt(w.CompletionTokens), opt(w.ThinkTokens), opt(w.DecodeSteps), opt(w.ToolCalls)
	r.Finish = opt(w.Finish)
	r.ParseMs, r.QueueMs, r.PrefillMs, r.TtftMs = opt(w.ParseMs), opt(w.QueueMs), opt(w.PrefillMs), opt(w.TtftMs)
	r.DecodeMs, r.PostMs, r.TotalMs = opt(w.DecodeMs), opt(w.PostMs), opt(w.TotalMs)
	r.PrefillTps, r.DecodeTps = opt(w.PrefillTps), opt(w.DecodeTps)
	return
}

// expertWire is an expert log line as JSON. A `uses` entry is a JSON array
// [site, expert, selections, weight sum]; elements past the fourth are
// ignored.
type expertWire struct {
	Time    *string                 `json:"time"`
	Model   *string                 `json:"model"`
	Session *string                 `json:"session"`
	Turn    *int64                  `json:"turn"`
	Step    *int64                  `json:"step"`
	Sites   *uint32                 `json:"sites"`
	Experts *uint32                 `json:"experts"`
	K       *uint32                 `json:"k"`
	Rows    map[string]uint64       `json:"rows"`
	Uses    map[string][][]float64  `json:"uses"`
	Ran     *map[string][][]float64 `json:"ran"`
}

// DecodeExpertLine decodes one expert log line found at offset. A line
// that does not decode, or whose uses are not non-negative integer sites,
// experts and counts with a finite weight, returns an error wrapping
// ErrMalformedLine.
func DecodeExpertLine(line []byte, offset int64) (x ExpertLine, err error) {
	var w expertWire
	if uErr := json.Unmarshal(line, &w, decodeOptions); uErr != nil {
		err = eb.Build().Int64("offset", offset).Str("cause", uErr.Error()).Errorf("decode an expert log line: %w", ErrMalformedLine)
		return
	}
	t, ok := parseTime(w.Time)
	if !ok {
		err = eb.Build().Int64("offset", offset).Errorf("an expert log line without a time: %w", ErrMalformedLine)
		return
	}
	x = ExpertLine{Offset: offset, Time: t, Session: opt(w.Session), Turn: -1, Step: -1}
	if w.Model != nil {
		x.Model = *w.Model
	}
	if w.Turn != nil {
		x.Turn = *w.Turn
	}
	if w.Step != nil {
		x.Step = *w.Step
	}
	if w.Sites != nil {
		x.Sites = *w.Sites
	}
	if w.Experts != nil {
		x.Experts = *w.Experts
	}
	if w.K != nil {
		x.K = *w.K
	}
	if x.Uses, ok = phaseUsesOf(w.Uses, w.Rows); !ok {
		err = eb.Build().Int64("offset", offset).Errorf("an expert log line with a malformed use: %w", ErrMalformedLine)
		return
	}
	if w.Ran != nil {
		if x.Ran, ok = phaseUsesOf(*w.Ran, w.Rows); !ok {
			err = eb.Build().Int64("offset", offset).Errorf("an expert log line with a malformed ran entry: %w", ErrMalformedLine)
			return
		}
		if x.Ran == nil {
			x.Ran = []PhaseUses{}
		}
	}
	return
}

// phaseUsesOf orders the phases of m: the known ones in AllPhases order,
// then any other by name.
func phaseUsesOf(m map[string][][]float64, rows map[string]uint64) (ps []PhaseUses, ok bool) {
	if len(m) == 0 {
		return nil, true
	}
	names := make([]string, 0, len(m))
	for _, p := range AllPhases {
		if _, has := m[string(p)]; has {
			names = append(names, string(p))
		}
	}
	others := make([]string, 0, len(m)-len(names))
	for name := range m {
		if !slices.Contains(AllPhases, PhaseE(name)) {
			others = append(others, name)
		}
	}
	slices.Sort(others)
	names = append(names, others...)

	ps = make([]PhaseUses, 0, len(names))
	for _, name := range names {
		entries := m[name]
		pu := PhaseUses{Phase: PhaseE(name), Uses: make([]Use, 0, len(entries))}
		if n, has := rows[name]; has {
			pu.Rows = option.Some(n)
		}
		for _, e := range entries {
			u, valid := useOf(e)
			if !valid {
				return nil, false
			}
			pu.Uses = append(pu.Uses, u)
		}
		ps = append(ps, pu)
	}
	ok = true
	return
}

func useOf(e []float64) (u Use, ok bool) {
	if len(e) < 4 {
		return
	}
	site, okSite := countOf(e[0], math.MaxUint32)
	expert, okExpert := countOf(e[1], math.MaxUint32)
	sel, okSel := countOf(e[2], 1<<53)
	if !okSite || !okExpert || !okSel || math.IsNaN(e[3]) || math.IsInf(e[3], 0) {
		return
	}
	u = Use{Site: uint32(site), Expert: uint32(expert), Selections: sel, Weight: e[3]}
	ok = true
	return
}

// countOf reads a JSON number that must be a non-negative integer no
// larger than limit.
func countOf(v float64, limit uint64) (n uint64, ok bool) {
	if v < 0 || v != math.Trunc(v) || v > float64(limit) {
		return
	}
	return uint64(v), true
}
