package appcenter

import (
	"fmt"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/windowhost"
)

// secFrames is the frame-time lens (ADR-0261). It has no "Open in play"
// statement: the table is this process's live state, not a trail.
const secFrames = "frames"

// slowFrameUs is where the lens starts warning: the window host's line for
// a slow window, which its notice is reported at (ADR-0351 §SD6).
const slowFrameUs = int64(windowhost.SlowFrame / time.Microsecond)

// frameSummary folds one app's window rows against the loop row.
type frameSummary struct {
	windows int
	// p50Us sums the windows' medians — what the app costs a frame when
	// all of them draw — and worstP95Us is the slowest window's p95. Each
	// is over that window's own recent frames.
	p50Us      int64
	worstP95Us int64
	mountUs    int64
	messages   float64
	// loopP50Us is the render loop's median period, 0 when unread.
	loopP50Us int64
}

func summarizeFrames(fc *frameCols) (s frameSummary) {
	for j, scope := range fc.Scope {
		if scope == "loop" {
			s.loopP50Us = fc.P50Us[j]
			continue
		}
		if fc.Samples[j] == 0 {
			continue
		}
		s.windows++
		s.worstP95Us = max(s.worstP95Us, fc.P95Us[j])
		s.p50Us += fc.P50Us[j]
		s.mountUs = max(s.mountUs, fc.MountUs[j])
		s.messages += fc.MessagesMean[j]
	}
	return
}

func framesSection(p *page) (s section) {
	fc := &p.frames.cols
	f := summarizeFrames(fc)
	s.key = secFrames
	s.tip = "How long drawing its windows takes, over each window's recent frames. Windows are drawn one after another, " +
		"so this time delays all of them; painting the picture, which another process does, is not in it"
	if s.why = notReady(p.frames.state, p.frames.note, f.windows, "No window of it has been drawn in this process."); s.why != "" {
		return
	}
	s.summary = fmt.Sprintf("%s: a frame typically takes %s", countOf(f.windows, "window", "windows"), fmtUs(f.p50Us))
	if f.loopP50Us > 0 {
		s.summary += fmt.Sprintf(", %.0f%% of the %s from one frame to the next", 100*float64(f.p50Us)/float64(f.loopP50Us), fmtUs(f.loopP50Us))
	}
	s.summary += "; one in twenty takes " + fmtUs(f.worstP95Us) + " or more."
	if f.worstP95Us >= slowFrameUs {
		s.summary += " That is past the " + slowFrameText + " where the host warns of a slow window."
	}
	rows := make([]int, 0, len(fc.Scope))
	for j, scope := range fc.Scope {
		if scope != "loop" {
			rows = append(rows, j)
		}
	}
	us := func(header, hover string, v []int64) gridColumn[int] {
		return numCol(header, hover, 115, func(k int) int64 { return v[rows[k]] }, fmtUs)
	}
	s.n = len(rows)
	s.cols = []gridColumn[int]{
		textCol("window", windowHover, 80, func(k int) string { return windowOf(fc.InstanceKey[rows[k]]) }),
		numCol("frames", "How many frames it has drawn", 80, func(k int) int64 { return int64(fc.Frames[rows[k]]) }, plain),
		us("typical frame", "Half of its recent frames take this long or less (the median)", fc.P50Us),
		us("slow frame", "One in twenty of its recent frames takes this long or more (the 95th percentile)", fc.P95Us),
		us("slowest", "The longest of its recent frames", fc.MaxUs),
		us("opening", "How long opening the window took", fc.MountUs),
		numCol("messages", "Messages to the drawing process per frame, on average", 90, func(k int) int64 { return int64(fc.MessagesMean[rows[k]]) }, plain),
	}
	return
}

// fmtUs is a microsecond count at the precision a frame's parts need: µs
// below a millisecond, two decimals of ms up to a second.
func fmtUs(us int64) string {
	switch {
	case us == 0:
		return "—"
	case us < 1000:
		return fmt.Sprintf("%d µs", us)
	case us < 1_000_000:
		return fmt.Sprintf("%.2f ms", float64(us)/1000)
	}
	return fmt.Sprintf("%.2f s", float64(us)/1e6)
}
