package scene

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/thestack/imzero2/carrierclient"
	"github.com/stergiotis/boxer/public/thestack/imzero2/scene/layoutcheck"
)

// LayoutFinding is a layout finding and the capture it was found in.
type LayoutFinding struct {
	Capture string
	layoutcheck.Finding
}

func (inst LayoutFinding) String() string {
	return inst.Capture + ": " + inst.Finding.String()
}

// LayoutReport is what CheckLayout found in one scene's captures.
type LayoutReport struct {
	// Checked are the captures whose tree sidecar was read.
	Checked []string
	// Missing are tree sidecars the trace asks for that are not in the
	// output directory.
	Missing  []string
	Findings []LayoutFinding
	// Excused are findings one of the scene's layout exceptions covers.
	Excused []LayoutFinding
	// Advisory are findings that do not fail a scene, reported beside the
	// result: those of an invariant that never does
	// (layoutcheck.InvariantE.Blocking), and every one in a capture whose
	// step does not ask for the tree.
	Advisory []LayoutFinding
}

// Err is nil when nothing was found, and otherwise lists every finding.
func (inst LayoutReport) Err() error {
	if len(inst.Findings) == 0 {
		return nil
	}
	return eb.Build().Int("findings", len(inst.Findings)).Int("excused", len(inst.Excused)).
		Errorf("layout invariants do not hold: %w", findingsError(inst.Findings))
}

// findingsError carries the findings one per line, so the scene command's
// error rendering prints them as a list.
type findingsError []LayoutFinding

func (inst findingsError) Error() string {
	var b strings.Builder
	for _, f := range inst {
		b.WriteString("\n  " + f.String())
	}
	return b.String()
}

// CheckLayout applies the layout invariants (ADR-0363 M1) to every capture of
// the scene, reading the tree sidecars from outDir, and sorts the findings by
// the scene's layout exceptions. A step that asks for the tree says that its
// capture has to hold the invariants; the runner writes the tree of the
// others too, and their findings are advisory. The
// viewport each capture is checked against is the scene's size as changed by
// any `resize` step before it. A capture that also wrote an svg sidecar is
// checked for elided text too.
func CheckLayout(doc *Doc, outDir string) (rep LayoutReport, err error) {
	w, h, err := doc.Spec.Dimensions()
	if err != nil {
		return rep, err
	}
	vw, vh := float32(w), float32(h)
	for i, st := range doc.Steps {
		if st.Do == "resize" && st.W > 0 {
			vw = st.W
			if st.H > 0 {
				vh = st.H
			}
			continue
		}
		if st.Do != "capture" || st.Text == "" || !slices.Contains(st.Sidecars, carrierclient.SidecarTree) {
			continue
		}
		capture := CaptureStem(st.Text)
		treePath := filepath.Join(outDir, carrierclient.SidecarFile(st.Text, carrierclient.SidecarTree))
		f, e := os.Open(treePath)
		if os.IsNotExist(e) {
			rep.Missing = append(rep.Missing, filepath.Base(treePath))
			continue
		}
		if e != nil {
			return rep, eb.Build().Str("path", treePath).Errorf("unable to open the tree sidecar: %w", e)
		}
		nodes, e := layoutcheck.ReadTree(f)
		_ = f.Close()
		if e != nil {
			return rep, eb.Build().Str("path", treePath).Errorf("unable to read the tree sidecar: %w", e)
		}
		findings := layoutcheck.Check(nodes, layoutcheck.Options{ViewportW: vw, ViewportH: vh})
		if slices.Contains(st.Sidecars, carrierclient.SidecarSVG) || slices.Contains(st.Sidecars, carrierclient.SidecarSVGFonts) {
			svgPath := filepath.Join(outDir, carrierclient.SidecarFile(st.Text, carrierclient.SidecarSVG))
			var runs []layoutcheck.TextRun
			if runs, err = readSVGRuns(svgPath); err != nil {
				return rep, err
			}
			findings = append(findings, layoutcheck.CheckElided(nodes, runs)...)
		}
		rep.Checked = append(rep.Checked, capture)
		kept, excused := layoutcheck.Apply(capture, findings, doc.Spec.LayoutExceptions)
		for _, k := range kept {
			if k.Invariant.Blocking() && !doc.treeAdded[i] {
				rep.Findings = append(rep.Findings, LayoutFinding{Capture: capture, Finding: k})
			} else {
				rep.Advisory = append(rep.Advisory, LayoutFinding{Capture: capture, Finding: k})
			}
		}
		for _, x := range excused {
			rep.Excused = append(rep.Excused, LayoutFinding{Capture: capture, Finding: x})
		}
	}
	return rep, nil
}

func readSVGRuns(path string) (runs []layoutcheck.TextRun, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, eb.Build().Str("path", path).Errorf("unable to open the svg sidecar: %w", err)
	}
	defer func() { _ = f.Close() }()
	if runs, err = layoutcheck.ReadSVGText(f); err != nil {
		return nil, eb.Build().Str("path", path).Errorf("unable to read the svg sidecar: %w", err)
	}
	return runs, nil
}

// Summary is one line for the scene command's status column: how many
// captures were checked, and how many findings exceptions covered.
func (inst LayoutReport) Summary() string {
	if len(inst.Checked) == 0 {
		return ""
	}
	s := "layout: " + strconv.Itoa(len(inst.Checked)) + " checked"
	if len(inst.Excused) > 0 {
		s += ", " + strconv.Itoa(len(inst.Excused)) + " excused"
	}
	if len(inst.Advisory) > 0 {
		s += ", " + strconv.Itoa(len(inst.Advisory)) + " advisory"
	}
	return s
}

// LayoutFindingsFile is where a run writes every layout finding of its scenes,
// advisory and excused ones included: one JSON object per line
// ([LayoutFindingRecord]), so two runs can be counted and compared.
const LayoutFindingsFile = "layout.jsonl"

// LayoutFindingRecord is one line of [LayoutFindingsFile].
type LayoutFindingRecord struct {
	Scene     string `json:"scene"`
	Capture   string `json:"capture"`
	Invariant string `json:"invariant"`
	// Status is "fails", "advisory" or "excused".
	Status string `json:"status"`
	// Window names the window the node is in, empty for none.
	Window string `json:"window"`
	Node   string `json:"node"`
	Other  string `json:"other,omitempty"`
	Detail string `json:"detail"`
}

// WriteLayoutFindings writes [LayoutFindingsFile] for the scenes of a run.
func WriteLayoutFindings(outDir string, results []Result) (err error) {
	var b bytes.Buffer
	for _, r := range results {
		for _, g := range []struct {
			status string
			fs     []LayoutFinding
		}{{"fails", r.Layout.Findings}, {"advisory", r.Layout.Advisory}, {"excused", r.Layout.Excused}} {
			for _, f := range g.fs {
				rec := LayoutFindingRecord{Scene: r.Doc.Name, Capture: f.Capture, Invariant: string(f.Invariant),
					Status: g.status, Window: f.Window, Node: f.Node.Label(), Detail: f.Detail}
				if f.Other != nil {
					rec.Other = f.Other.Label()
				}
				var line []byte
				if line, err = json.Marshal(rec); err != nil {
					return eh.Errorf("unable to encode a layout finding: %w", err)
				}
				b.Write(append(line, '\n'))
			}
		}
	}
	if err = os.WriteFile(filepath.Join(outDir, LayoutFindingsFile), b.Bytes(), 0o644); err != nil {
		return eh.Errorf("unable to write the layout findings: %w", err)
	}
	return nil
}

// LayoutTotals is one line for the end of a run: the captures checked and the
// findings per invariant, excused ones left out. Empty when nothing was
// checked.
func LayoutTotals(results []Result) string {
	checked := 0
	counts := make(map[layoutcheck.InvariantE]int, len(layoutcheck.AllInvariants))
	for _, r := range results {
		checked += len(r.Layout.Checked)
		for _, f := range r.Layout.Findings {
			counts[f.Invariant]++
		}
		for _, f := range r.Layout.Advisory {
			counts[f.Invariant]++
		}
	}
	if checked == 0 {
		return ""
	}
	parts := make([]string, 0, len(layoutcheck.AllInvariants))
	for _, inv := range layoutcheck.AllInvariants {
		if n := counts[inv]; n > 0 {
			parts = append(parts, string(inv)+" "+strconv.Itoa(n))
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "no findings")
	}
	return "layout: " + strconv.Itoa(checked) + " captures checked: " + strings.Join(parts, ", ")
}
