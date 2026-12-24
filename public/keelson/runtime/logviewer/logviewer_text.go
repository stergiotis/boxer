package logviewer

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"github.com/stergiotis/boxer/public/hmi/humanfmt"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/factsstore"
	"github.com/stergiotis/boxer/public/thestack/imzero2/egui2/widgets/badge"
)

const noLevel = "—"

// floorLabel is a level floor in the level list.
func floorLabel(lvl zerolog.Level) string {
	switch lvl {
	case zerolog.TraceLevel:
		return "Every level"
	case zerolog.DebugLevel:
		return "Debug and above"
	case zerolog.InfoLevel:
		return "Info and above"
	case zerolog.WarnLevel:
		return "Warnings and above"
	case zerolog.ErrorLevel:
		return "Errors and above"
	case zerolog.FatalLevel:
		return "Fatal and above"
	default:
		return "Panic only"
	}
}

func levelLabel(level string) string {
	if level == "" {
		return noLevel
	}
	return level
}

// levelTone is how loud a level is: warnings and errors stand out, the rest
// does not.
func levelTone(level string) (tone badge.ToneE) {
	lvl, err := zerolog.ParseLevel(level)
	switch {
	case level == "" || err != nil:
		return badge.ToneNeutral
	case lvl == zerolog.WarnLevel:
		return badge.ToneWarning
	case lvl == zerolog.ErrorLevel || lvl == zerolog.FatalLevel || lvl == zerolog.PanicLevel:
		return badge.ToneError
	}
	return badge.ToneNeutral
}

func counted(n uint64, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.FormatUint(n, 10) + " " + many
}

// lineTime is when a line was written, in local time, with the day where it is
// not today.
func lineTime(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	layout := "2006-01-02 15:04:05.000"
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		layout = "15:04:05.000"
	}
	return t.Format(layout)
}

// exactTime is the same in full, local and as the store has it.
func exactTime(t time.Time) string {
	return t.Local().Format("2006-01-02 15:04:05.000000 MST") + "\n" + t.UTC().Format(time.RFC3339Nano)
}

// lineText is a line in one row: the message's first line, and the error's
// where there is one.
func lineText(r *factsstore.LogRow) (s string) {
	s = firstLine(r.Message)
	if e := firstLine(r.Error); e != "" && !strings.Contains(s, e) {
		if s != "" {
			s += " · "
		}
		s += e
	}
	return
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i]) + " …"
	}
	return s
}

// appName is the app's name as its windows carry it, its short id where the
// program does not have it.
func appName(id string) string {
	if m, ok := app.LookupManifest(app.AppIdT(id)); ok && m.Display != "" {
		return m.Display
	}
	return shortAppId(id)
}

// statusText counts the lines shown and says how old they are.
func statusText(shown int, cache *logCache, current filterState, limit int, now time.Time) (s string) {
	if !cache.filled {
		if cache.lastErr != nil {
			return "No lines read so far"
		}
		return "Reading the log…"
	}
	s = counted(uint64(shown), "line", "lines") + " shown"
	if len(cache.rows) >= limit {
		s += fmt.Sprintf(" (only the newest %d are read)", limit)
	}
	if cache.scope != current {
		return s + ", reading for the changed filter…"
	}
	return s + ", read " + humanfmt.Away(cache.refreshedAt, now)
}

// shortCaller is the caller without the directories above the file's own.
func shortCaller(caller string) string {
	i := strings.LastIndexByte(caller, '/')
	if i < 0 {
		return caller
	}
	if j := strings.LastIndexByte(caller[:i], '/'); j >= 0 {
		return caller[j+1:]
	}
	return caller
}
