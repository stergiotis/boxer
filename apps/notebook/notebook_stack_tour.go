package notebook

import (
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/apache/arrow-go/v18/arrow"

	"github.com/stergiotis/boxer/public/keelson/runtime/icons"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook"
	"github.com/stergiotis/boxer/public/semistructured/markdown/mdnotebook/samples"
	c "github.com/stergiotis/boxer/public/thestack/imzero2/egui2/bindings"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/demo/apps/registry"
)

func init() {
	registry.Register(registry.Demo{
		Name:     "notebook-cell-editing",
		Category: "Text & code",
		Title:    icons.PhNotebook + " Notebook cells edited in place",
		Stage:    [2]float32{1100, 820},
		Flags:    registry.DemoFlagNeedsLargeArea,
		Kind:     registry.DemoKindDX,
		Description: "The cells of the notebook window, without the window: a click selects a cell and a second one opens it; the arrow keys and " +
			"Enter do the same, and Escape closes it. The scripted agent writes to other cells meanwhile, and the readout says how far the open " +
			"cell strayed from its place, whether it lost the keyboard and what a frame costs. Nothing runs here.",
		Init: func(ids *c.WidgetIdStack) (state any) {
			st := &cellEditingTour{ed: newCellStack(ids, nil)}
			st.ed.say = func(note string) { st.note = note }
			st.load(0)
			return st
		},
		RenderStateful: func(_ *c.WidgetIdStack, state any) { state.(*cellEditingTour).render() },
		SourceFunc:     (*cellEditingTour).render,
	})
}

// cellEditingTexts are the texts the stack is measured on; the last is long.
var cellEditingTexts = []string{"report", "renderers", "long"}

const (
	longTextBytes = 48 << 10
	agentEvery    = 150 * time.Millisecond
	agentWrites   = 16
)

type cellEditingTour struct {
	ed     *cellStack
	chosen int
	box    bool

	agentLeft int
	agentDone int
	agentNext time.Time
	refused   string
	note      string

	frames  []time.Duration
	costs   string
	takeMax time.Duration
}

// cellEditingText reads a sample with its records; "long" is the renderers
// sample repeated, each copy's queries under names of their own.
func cellEditingText(name string) (nb *mdnotebook.Notebook, records map[string]arrow.RecordBatch, err error) {
	file := name
	if name == "long" {
		file = "renderers"
	}
	text, err := fs.ReadFile(samples.FS(), file+".md")
	if err != nil {
		return nil, nil, eh.Errorf("unable to read the sample: %w", err)
	}
	if nb, err = mdnotebook.Read(text); err != nil {
		return nil, nil, eh.Errorf("unable to read the sample: %w", err)
	}
	records = mdnotebook.Load(nb, samples.FS()).Records
	if name != "long" {
		return nb, records, nil
	}
	first := nb
	for n := 2; len(nb.Src) < longTextBytes; n++ {
		// The copies read the first one's records: a presentation cell may.
		for i := range first.Cells {
			spec := specOf(first, i)
			if spec.Kind == mdnotebook.CellKindRecord {
				was := spec.Name
				spec.Name += "_" + strconv.Itoa(n)
				records[spec.Name] = records[was]
			}
			if text, err = mdnotebook.InsertCell(nb, len(nb.Cells), spec); err != nil {
				return nil, nil, eh.Errorf("unable to repeat the sample: %w", err)
			}
			if nb, err = mdnotebook.Read(text); err != nil {
				return nil, nil, eh.Errorf("unable to repeat the sample: %w", err)
			}
		}
	}
	return nb, records, nil
}

func (inst *cellEditingTour) load(i int) {
	inst.chosen, inst.agentLeft, inst.agentDone, inst.refused = i, 0, 0, ""
	inst.frames, inst.costs, inst.takeMax = nil, "", 0
	nb, records, err := cellEditingText(cellEditingTexts[i])
	if err != nil {
		inst.refused = err.Error()
		return
	}
	inst.ed.showWith(nb, records, samples.FS())
}

// agent makes one of the scripted agent's writes: a line more in the first
// text, a table put in above, a line more in the last text.
func (inst *cellEditingTour) agent() {
	ed, n := inst.ed, inst.agentDone+1
	line := "\n\nThe agent wrote line " + strconv.Itoa(n) + "."
	texts := make([]int, 0, len(ed.nb.Cells))
	for i := range ed.nb.Cells {
		if ed.nb.Cells[i].Kind == mdnotebook.CellKindProse {
			texts = append(texts, i)
		}
	}
	write := func(text []byte, err error) error {
		if err == nil {
			_, err = ed.changeText(writer{by: "task:demo", agent: true}, string(text), "")
		}
		return err
	}
	appendTo := func(i int) error {
		spec := specOf(ed.nb, i)
		spec.Text += line
		return write(mdnotebook.ReplaceCell(ed.nb, i, spec))
	}
	var err error
	start := time.Now()
	switch {
	case len(texts) == 0:
	case n%4 == 2 && len(ed.nb.Records) > 0:
		err = write(mdnotebook.InsertCell(ed.nb, texts[0]+1, mdnotebook.CellSpec{
			Kind: mdnotebook.CellKindPresentation, Renderer: mdnotebook.RendererTable, Text: "SELECT * FROM " + ed.nb.Records[0].Name + " LIMIT 2",
		}))
	case n%4 == 3:
		err = appendTo(texts[len(texts)-1])
	default:
		err = appendTo(texts[0])
	}
	inst.takeMax = max(inst.takeMax, time.Since(start))
	if err != nil {
		inst.refused = err.Error()
	}
	inst.agentDone = n
}

func (inst *cellEditingTour) render() {
	ed := inst.ed
	for range c.IdScope(ed.ids.PrepareStr("cell-editing-tour")) {
		for range c.HorizontalTop().KeepIter() {
			for i, name := range cellEditingTexts {
				if c.RadioButton(ed.ids.PrepareStr("text-"+name), c.Atoms().Text("text "+name).Keep(), inst.chosen == i).SendRespVal(&inst.box).HasPrimaryClicked() {
					inst.load(i)
				}
			}
			label := "Start the agent"
			if inst.agentLeft > 0 {
				label = "Stop the agent"
			}
			if c.Button(ed.ids.PrepareStr("agent"), c.Atoms().Text(label).Keep()).SendResp().HasPrimaryClicked() {
				if inst.agentLeft > 0 {
					inst.agentLeft = 0
				} else {
					inst.agentLeft, inst.agentDone, inst.refused, inst.takeMax = agentWrites, 0, "", 0
					ed.place.steady.reset()
					inst.frames = inst.frames[:0]
				}
			}
			if c.Button(ed.ids.PrepareStr("measure"), c.Atoms().Text("Measure from now").Keep()).SendResp().HasPrimaryClicked() {
				ed.place.steady.reset()
				ed.focusLost = 0
				inst.frames, inst.takeMax = inst.frames[:0], 0
			}
		}
		if ed.nb == nil {
			c.Label(inst.refused).Send()
			break
		}
		if inst.agentLeft > 0 {
			if now := time.Now(); now.After(inst.agentNext) {
				inst.agent()
				inst.agentLeft--
				inst.agentNext = now.Add(agentEvery)
			}
			c.RequestRepaint()
		}
		inst.renderReadout()
		start := time.Now()
		ed.Render(1000, 600)
		inst.count(time.Since(start))
	}
}

func (inst *cellEditingTour) count(d time.Duration) {
	inst.frames = append(inst.frames, d)
	if n := len(inst.frames); n%30 == 0 {
		s := slices.Sorted(slices.Values(inst.frames[max(0, n-600):]))
		inst.costs = fmt.Sprintf("frame: median %.2f ms, p95 %.2f ms, most %.2f ms over %d", ms(s[len(s)/2]), ms(s[len(s)*95/100]), ms(s[len(s)-1]), len(s))
	}
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func (inst *cellEditingTour) renderReadout() {
	ed := inst.ed
	text := ed.desk.text()
	name := func(key uint64) string {
		if i := ed.indexOf(key); i >= 0 {
			return strconv.Itoa(i)
		}
		return "none"
	}
	st := ed.place.steady
	for _, line := range []string{
		fmt.Sprintf("cells: %d, selected: %s, open: %s, bytes: %d", len(ed.nb.Cells), name(ed.selected), name(ed.open), len(text)),
		fmt.Sprintf("agent: %d writes, agent lines in the text: %d, take: most %.2f ms", inst.agentDone, strings.Count(string(text), "The agent wrote line"), ms(inst.takeMax)),
		fmt.Sprintf("place: off by %.1f, strayed %.1f at most, in %d frames, %d in a row, keyboard lost: %d", st.off, st.most, st.frames, st.runMax, ed.focusLost),
		"cost: " + inst.costs,
		"note: " + strings.TrimSpace(inst.note+" "+inst.refused),
	} {
		c.Label(line).Selectable(false).Send()
	}
	open := ""
	if ed.openKey() != 0 {
		spec, _ := ed.typed()
		open = spec.Text
	}
	if len(open) > 160 {
		open = "…" + open[len(open)-160:]
	}
	c.Label("tail: " + strings.ReplaceAll(open, "\n", "⏎")).Selectable(false).Send()
}

// specOf is cell i as it could be written again.
func specOf(nb *mdnotebook.Notebook, i int) (spec mdnotebook.CellSpec) {
	cell := &nb.Cells[i]
	spec = mdnotebook.CellSpec{Kind: cell.Kind, Text: cell.Body, Name: cell.Name, Renderer: cell.Renderer}
	if cell.Kind == mdnotebook.CellKindProse {
		spec.Text = nb.Text(i)
	}
	return
}

// showWith puts a notebook on the desk with results that are at hand, as of
// its text. records keeps its references.
func (inst *cellStack) showWith(nb *mdnotebook.Notebook, records map[string]arrow.RecordBatch, files fs.FS) {
	inst.letGo()
	inst.reset()
	if inst.sheet.load("demo", string(nb.Src), "") != nil {
		return
	}
	inst.files = files
	reads := mdnotebook.ReadsOf(inst.nb, inst.tables)
	inst.held = make(map[string]heldResult, len(records))
	for name, rec := range records {
		rec.Retain()
		inst.held[name] = heldResult{record: rec, basis: reads.Basis(name)}
	}
	inst.redraw()
}
