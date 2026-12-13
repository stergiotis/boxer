package hostshape

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/thestack/imzero2/hostfonts"
	"github.com/stergiotis/boxer/public/thestack/imzero2/textmetrics"
)

// The faces the repository carries for the client's IDS bundle. That the
// figures agree with the client's is not tested here — no client runs in a
// unit test — but by the gallery's text metrics scene.
const fontDir = "../../../../../rust/imzero2/assets/fonts"

var repoFiles = hostfonts.Files{
	Main:     filepath.Join(fontDir, "iosevka-aile", "IosevkaAile-Regular.ttf"),
	Mono:     filepath.Join(fontDir, "ids-mono", "IDSMono-Regular.ttf"),
	Phosphor: filepath.Join(fontDir, "phosphor", "Phosphor.ttf"),
}

func shaper(t *testing.T, files hostfonts.Files, sc Scales) *Shaper {
	s, notes := New(files, sc)
	require.Empty(t, notes)
	return s
}

func line(t *testing.T, s *Shaper, text string, f textmetrics.Font) (l textmetrics.Line) {
	require.True(t, s.Line(text, f, &l), "%q is measured", text)
	return
}

func TestAMonospaceLineIsItsCharactersTimesOneAdvance(t *testing.T) {
	s := shaper(t, repoFiles, Scales{})
	f := textmetrics.Monospace(16)
	one := line(t, s, "0", f).Width
	require.Greater(t, one, float32(4))
	for _, text := range []string{"12345", "a.b,c", "-1.5e+07", "WiWiWi"} {
		l := line(t, s, text, f)
		require.InDelta(t, float32(len(text))*one, l.Width, guiRounding, text)
		require.Len(t, l.Clusters, len(text))
	}
}

func TestAWidthIsOnTheClientsGridAndScalesWithTheSize(t *testing.T) {
	s := shaper(t, repoFiles, Scales{})
	const text = "Latency p99 (ms)"
	w10 := line(t, s, text, textmetrics.Proportional(10)).Width
	w20 := line(t, s, text, textmetrics.Proportional(20)).Width
	require.InDelta(t, 2*w10, w20, 2*guiRounding)
	require.InDelta(t, float64(w10/guiRounding), float64(int(w10/guiRounding+0.5)), 1e-3, "a multiple of 1/32")

	scaled := shaper(t, repoFiles, Scales{Main: 2})
	require.InDelta(t, w20, line(t, scaled, text, textmetrics.Proportional(10)).Width, guiRounding,
		"a face scaled by its tweak is the face at that size")
}

func TestClustersCoverTheTextInOrder(t *testing.T) {
	s := shaper(t, repoFiles, Scales{})
	const text = "Zürich e\u0301le\u0300ve → 12 %"
	l := line(t, s, text, textmetrics.Proportional(14))
	require.Equal(t, text, l.Text)
	at, x := 0, float32(0)
	for _, c := range l.Clusters {
		require.Equal(t, at, c.Start, "no byte is left out")
		require.Greater(t, c.End, c.Start)
		require.InDelta(t, x, c.X, 1e-3)
		at, x = c.End, c.X+c.Advance
	}
	require.Equal(t, len(text), at)
	require.InDelta(t, x, l.Width, guiRounding)
	require.Less(t, len(l.Clusters), len([]rune(text)), "a mark is in its base's cluster")
}

func TestTheInkOfALineIsNotItsAdvanceBox(t *testing.T) {
	s := shaper(t, repoFiles, Scales{})
	f := textmetrics.Proportional(20)
	fm, ok := s.Font(f)
	require.True(t, ok)
	require.Greater(t, fm.Ascent, fm.Descent)
	require.InDelta(t, fm.Ascent+fm.Descent+fm.LineGap, fm.LineHeight, 1e-4)
	require.Greater(t, fm.CapHeight, fm.XHeight)
	require.Greater(t, fm.XHeight, float32(0))

	x := line(t, s, "xxx", f)
	require.InDelta(t, fm.XHeight, x.Ink.Ascent, 1.5, "lower-case x reaches the x-height")
	require.InDelta(t, 0, x.Ink.Descent, 1, "and sits on the baseline")
	require.Less(t, x.Ink.Right, x.Width+1)
	g := line(t, s, "gyp", f)
	require.Greater(t, g.Ink.Descent, float32(2), "a descender goes below it")
	h := line(t, s, "HHH", f)
	require.InDelta(t, fm.CapHeight, h.Ink.Ascent, 1.5)

	sp := line(t, s, "   ", f)
	require.Equal(t, textmetrics.Ink{}, sp.Ink, "spaces paint nothing")
	require.Greater(t, sp.Width, float32(0))
}

func TestACharacterIsMeasuredInTheFirstFaceThatHasIt(t *testing.T) {
	s := shaper(t, repoFiles, Scales{})
	f := textmetrics.Proportional(16)
	// The first character of the private use area that the icon face has
	// and the text face has not.
	icon := ""
	for r := rune(0xE000); r <= 0xF8FF && icon == ""; r++ {
		if s.chains[0].resolve(r) == 1 {
			icon = string(r)
		}
	}
	require.NotEmpty(t, icon, "the icon face has a glyph the text face lacks")
	plain := line(t, s, "ab", f)
	with := line(t, s, "a"+icon+"b", f)
	require.Greater(t, with.Width, plain.Width+4, "the icon's advance comes from the icon face")
	require.Len(t, with.Clusters, 3)
}

func TestATextTheFilesCannotDrawIsRefused(t *testing.T) {
	s := shaper(t, repoFiles, Scales{})
	f := textmetrics.Proportional(16)
	var l textmetrics.Line
	require.False(t, s.Line("smile 😀", f, &l), "the client draws this in a face built into it")
	require.False(t, s.Line("zero\u200bwidth", f, &l), "the client sizes this itself")
	require.True(t, s.Line("", f, &l))
	require.Zero(t, l.Width)
}

func TestTabsAndThinSpacesAreMultiplesOfASpace(t *testing.T) {
	s := shaper(t, repoFiles, Scales{})
	f := textmetrics.Proportional(16)
	space := line(t, s, "a b", f).Width - line(t, s, "ab", f).Width
	tab := line(t, s, "a\tb", f).Width - line(t, s, "ab", f).Width
	thin := line(t, s, "a\u2009b", f).Width - line(t, s, "ab", f).Width
	require.InDelta(t, 4*space, tab, 3*guiRounding)
	require.InDelta(t, space/2, thin, 3*guiRounding)
}

func TestWithoutAMonoFileMonospaceIsTheMainFace(t *testing.T) {
	files := repoFiles
	files.Mono = ""
	s := shaper(t, files, Scales{})
	const text = "Illinois"
	require.Equal(t,
		line(t, s, text, textmetrics.Proportional(16)).Width,
		line(t, s, text, textmetrics.Monospace(16)).Width)
}

func TestAFileThatCannotBeReadIsNotedAndItsFaceRefuses(t *testing.T) {
	notAFont := filepath.Join(t.TempDir(), "not-a-font.ttf")
	require.NoError(t, os.WriteFile(notAFont, []byte("not a font"), 0o600))
	s, notes := New(hostfonts.Files{Main: notAFont, Mono: filepath.Join(t.TempDir(), "absent.ttf")}, Scales{})
	require.Len(t, notes, 2)
	var l textmetrics.Line
	require.False(t, s.Line("abc", textmetrics.Proportional(12), &l))
	require.False(t, s.Line("abc", textmetrics.Monospace(12), &l))
	_, ok := s.Font(textmetrics.Proportional(12))
	require.False(t, ok)

	t.Cleanup(func() { textmetrics.SetMeasurer(nil) })
	Install(hostfonts.Files{}, Scales{})
	require.False(t, textmetrics.HasMeasurer(), "no file, no measurer")
	require.Empty(t, Install(repoFiles, Scales{}))
	require.True(t, textmetrics.HasMeasurer())
	require.True(t, textmetrics.Exact("abc", textmetrics.Proportional(12)))
	require.False(t, textmetrics.Exact("😀", textmetrics.Proportional(12)), "refused, so estimated")
}

// Kerning needs a face that kerns, which the repository carries none of:
// this runs where the usual system face is installed.
func TestAKernedPairIsNarrowerThanItsLetters(t *testing.T) {
	const noto = "/usr/share/fonts/truetype/noto/NotoSans-Regular.ttf"
	if _, err := os.Stat(noto); err != nil {
		t.Skip("no Noto Sans at the usual path")
	}
	s := shaper(t, hostfonts.Files{Main: noto}, Scales{})
	f := textmetrics.Proportional(32)
	a, v := line(t, s, "A", f).Width, line(t, s, "V", f).Width
	av := line(t, s, "AV", f)
	require.Less(t, av.Width, a+v-0.5, "the pair kerns")
	require.Len(t, av.Clusters, 2)
	require.Less(t, av.Clusters[1].X, a-0.5, "and the second letter starts inside the first's advance")
}

func repoData(t *testing.T) (d Data) {
	read := func(path string) []byte {
		b, err := os.ReadFile(path)
		require.NoError(t, err)
		return b
	}
	return Data{Main: read(repoFiles.Main), Mono: read(repoFiles.Mono), Phosphor: read(repoFiles.Phosphor)}
}

func TestAShaperOverBytesMeasuresAsOneOverTheirFiles(t *testing.T) {
	fromFiles := shaper(t, repoFiles, Scales{})
	fromData, notes := NewFromData(repoData(t), Scales{})
	require.Empty(t, notes)
	for _, f := range []textmetrics.Font{textmetrics.Proportional(13), textmetrics.Monospace(11)} {
		for _, text := range []string{"AVATAR Wave To.", "office fjord", "1,234.5 %", "a\tb"} {
			want := line(t, fromFiles, text, f)
			got := line(t, fromData, text, f)
			require.Equal(t, want.Width, got.Width, "%q", text)
			require.Equal(t, want.Clusters, got.Clusters, "%q", text)
		}
		want, ok := fromFiles.Font(f)
		require.True(t, ok)
		got, ok := fromData.Font(f)
		require.True(t, ok)
		require.Equal(t, want, got)
	}
}

func TestBytesThatAreNoFontAreNotedBySlotAndTheirFaceRefuses(t *testing.T) {
	d := repoData(t)
	d.Mono = []byte("not a font")
	d.Main = nil
	s, notes := NewFromData(d, Scales{})
	require.Len(t, notes, 1)
	require.Contains(t, notes[0], "mono")
	var l textmetrics.Line
	require.False(t, s.Line("abc", textmetrics.Monospace(12), &l))
	require.False(t, s.Line("abc", textmetrics.Proportional(12), &l))
}

func TestInstallingNoBytesInstallsNothing(t *testing.T) {
	t.Cleanup(func() { textmetrics.SetMeasurer(nil) })
	require.Empty(t, InstallData(repoData(t), Scales{}))
	require.True(t, textmetrics.HasMeasurer())
	require.Empty(t, InstallData(Data{}, Scales{}))
	require.False(t, textmetrics.HasMeasurer())
}

// A collection is measured in its first face, as the client draws in it.
// Skipped where the system has no collection to read.
func TestACollectionIsReadAsItsFirstFace(t *testing.T) {
	const collection = "/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc"
	fallback, err := os.ReadFile(collection)
	if err != nil {
		t.Skip("no font collection on this machine")
	}
	d := repoData(t)
	d.Fallback = fallback
	s, notes := NewFromData(d, Scales{})
	require.Empty(t, notes)
	l := line(t, s, "漢字", textmetrics.Proportional(16))
	require.InDelta(t, 32, l.Width, 0.05, "two full-width characters at 16 pt")
}
