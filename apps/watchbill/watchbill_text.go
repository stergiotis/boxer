package watchbill

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/stergiotis/boxer/public/keelson/runtime/watchbill/watchbillstore"
)

// What the window says about a job, apart from how it is drawn: the state in
// a sentence, why a verb does not apply, and times and durations as a person
// reads them. Each function takes the clock, so a test can hold it still.

// troubleStates are the states a person opens the window to look for: an
// attempt or the whole job ended badly.
var troubleStates = []string{watchbillstore.StateFailed, watchbillstore.StateDiscarded, watchbillstore.StateAbandoned}

// meaningOf is one line on what a state says, for the state chips.
func meaningOf(state string) (s string) {
	switch state {
	case watchbillstore.StateQueued:
		return "Waiting for a worker"
	case watchbillstore.StateRunning:
		return "A worker is running it"
	case watchbillstore.StateSucceeded:
		return "Finished well"
	case watchbillstore.StateFailed:
		return "An attempt ended in an error; it runs again by itself"
	case watchbillstore.StateDiscarded:
		return "The last allowed attempt failed; it does not run again unless retried"
	case watchbillstore.StateCancel:
		return "A cancel was asked for and the worker has not stopped the run yet"
	case watchbillstore.StateCancelled:
		return "Stopped by a cancel"
	case watchbillstore.StateAbandoned:
		return "The worker that ran it went silent"
	}
	return
}

// standing says in a sentence or two where the job is and what happens next.
// workers is the last worker read; with known false nothing is said of them.
func standing(j watchbillstore.Job, workers *workerCols, known bool, now time.Time) (s string) {
	attempt := fmt.Sprintf("Attempt %d of %d", j.Attempt, j.MaxAttempts)
	switch j.State {
	case watchbillstore.StateQueued:
		s = "Waiting for a worker, due " + away(j.RunAfter, now) + "."
		if j.RunAfter.After(now) {
			s = "Due " + away(j.RunAfter, now) + "."
		}
	case watchbillstore.StateRunning:
		s = attempt + " is running"
		if known {
			if host := hostOf(workers, j.WorkerRun); host != "" {
				s += " on " + host
			}
		}
		return s + "."
	case watchbillstore.StateSucceeded:
		return "Finished " + away(j.FinishedAt, now) + ", on attempt " + fmt.Sprint(j.Attempt) + " of " + fmt.Sprint(j.MaxAttempts) + "."
	case watchbillstore.StateFailed:
		s = attempt + " failed; the next is due " + away(j.RunAfter, now) + "."
	case watchbillstore.StateDiscarded:
		return attempt + ", the last allowed, failed " + away(j.FinishedAt, now) + ". It does not run again unless you retry it."
	case watchbillstore.StateCancel:
		return "A cancel was asked for; the worker has not stopped the run yet."
	case watchbillstore.StateCancelled:
		return "Cancelled " + away(j.FinishedAt, now) + "."
	case watchbillstore.StateAbandoned:
		return "The worker that ran " + strings.ToLower(attempt[:1]) + attempt[1:] + " went silent."
	default:
		return
	}
	if known && !served(j, workers) {
		s += " No live worker takes this kind on this queue, so it waits until one does."
	}
	return
}

// served says a live worker takes the job's kind on its queue; a worker that
// names no queue takes every one. A worker that is this process and not
// serving takes none.
func served(j watchbillstore.Job, workers *workerCols) (yes bool) {
	for _, w := range workers.All() {
		if w.Alive && (!w.Local || w.Serving) && slices.Contains(w.Kinds, j.Kind) && (len(w.Queues) == 0 || slices.Contains(w.Queues, j.Queue)) {
			return true
		}
	}
	return false
}

func hostOf(workers *workerCols, run string) (host string) {
	for _, w := range workers.All() {
		if w.RunId == run {
			return w.Host
		}
	}
	return
}

func aliveCount(workers *workerCols) (n int) {
	for _, w := range workers.All() {
		if w.Alive {
			n++
		}
	}
	return
}

// The reasons a verb is greyed.
const (
	whyNoJob       = "Select a job in the list first."
	whyAnswerOut   = "Waiting for the store to answer the last request."
	whyNotFinished = "Retry applies to a finished job."
	whyNotLive     = "Cancel applies to a queued or running job."
	whyRunsAgain   = "It is queued again by itself; cancel applies from then on."
	whyStopping    = "Retry applies once the worker has stopped the run."
)

// verbsFor says why retry and why cancel do not apply, "" where one does;
// line is the reason worth showing beside the two buttons.
func verbsFor(state string, selected bool, inflight int) (retry, cancel, line string) {
	switch {
	case !selected:
		return whyNoJob, whyNoJob, whyNoJob
	case inflight > 0:
		return whyAnswerOut, whyAnswerOut, whyAnswerOut
	case cancellable(state):
		return whyNotFinished, "", whyNotFinished
	case watchbillstore.IsFinal(state):
		return "", whyNotLive, whyNotLive
	case state == watchbillstore.StateCancel:
		return whyStopping, whyStopping, whyStopping
	}
	return whyRunsAgain, whyRunsAgain, whyRunsAgain
}

// moment is the list's one time column: when a finished job finished, when a
// waiting one is due.
func moment(j watchbillstore.Job) (t time.Time) {
	if watchbillstore.IsFinal(j.State) {
		return j.FinishedAt
	}
	return j.RunAfter
}

// momentText is moment as the column shows it.
func momentText(j watchbillstore.Job, now time.Time) (s string) {
	t := moment(j)
	switch {
	case j.State == watchbillstore.StateRunning || j.State == watchbillstore.StateCancel:
		return "now"
	case t.IsZero():
		return ""
	}
	return away(t, now)
}

// away is t seen from now: "in 5 min", "12 min ago".
func away(t, now time.Time) (s string) {
	switch d := t.Sub(now); {
	case t.IsZero():
		return "at an unknown time"
	case d > -time.Second && d < time.Second:
		return "now"
	case d > 0:
		return "in " + span(d)
	default:
		return span(-d) + " ago"
	}
}

// span is a duration in at most two units.
func span(d time.Duration) (s string) {
	const day = 24 * time.Hour
	two := func(big int64, bigUnit string, small int64, smallUnit string) string {
		s := strconv.FormatInt(big, 10) + " " + bigUnit
		if small > 0 {
			s += " " + strconv.FormatInt(small, 10) + " " + smallUnit
		}
		return s
	}
	switch {
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	case d < time.Minute:
		return strconv.FormatInt(int64(d/time.Second), 10) + " s"
	case d < time.Hour:
		return strconv.FormatInt(int64(d/time.Minute), 10) + " min"
	case d < day:
		return two(int64(d/time.Hour), "h", int64(d%time.Hour/time.Minute), "min")
	}
	return two(int64(d/day), "d", int64(d%day/time.Hour), "h")
}

func durationOf(ms uint64) (s string) {
	if ms == 0 {
		return "none"
	}
	return span(time.Duration(ms) * time.Millisecond)
}

// exactly is t to the second, in UTC as the store and the logs have it.
func exactly(t time.Time) (s string) {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02 15:04:05") + " UTC"
}

// trailTime shortens a transition's RFC 3339 time to the day and the
// millisecond; text it cannot read is shown as it came.
func trailTime(at string) (s string) {
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return at
	}
	return t.UTC().Format("Jan 2 15:04:05.000")
}

// attemptsOf is the job's retry policy.
func attemptsOf(j watchbillstore.Job) (s string) {
	s = counted(int(j.MaxAttempts), "attempt", "attempts")
	if j.Backoff != "" && j.Backoff != watchbillstore.BackoffNone && j.MaxAttempts > 1 {
		s += ", " + j.Backoff + " wait from " + durationOf(j.BackoffBaseMs)
	}
	return
}

func counted(n int, one, many string) (s string) {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
