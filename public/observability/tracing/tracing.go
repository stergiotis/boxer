package tracing

import (
	"errors"
	"io"
	"iter"
	"strconv"

	"github.com/stergiotis/boxer/public/containers"
	"golang.org/x/exp/trace"
)

// CodeLocation identifies a source file and 1-based line number from a Go execution trace.
type CodeLocation struct {
	File string
	Line uint64
}

// IterateCodeLocations streams distinct file:line locations referenced by stack
// frames in the Go execution trace read from tr. If dedup is non-nil it is used
// and updated to suppress duplicates; otherwise a fresh set is allocated.
// Any reader or decode error is yielded as the second value and ends iteration.
func IterateCodeLocations(tr io.Reader, dedup *containers.HashSet[string]) iter.Seq2[CodeLocation, error] {
	return func(yield func(CodeLocation, error) bool) {
		if dedup == nil {
			dedup = containers.NewHashSet[string](1024)
		}
		for ev, err := range IterateEvents(tr) {
			if err != nil {
				yield(CodeLocation{}, err)
				return
			}
			for frame := range ev.Stack().Frames() {
				file := frame.File
				if file != "" {
					line := frame.Line
					if !dedup.AddEx(file + ":" + strconv.FormatUint(line, 16)) {
						if !yield(CodeLocation{File: file, Line: line}, nil) {
							return
						}
					}
				}
			}
		}
	}
}

// IterateEvents streams events from a Go execution trace read from tr.
// Any reader initialization or non-EOF read error is yielded and terminates iteration.
func IterateEvents(tr io.Reader) iter.Seq2[trace.Event, error] {
	return func(yield func(trace.Event, error) bool) {
		reader, err := trace.NewReader(tr)
		if err != nil {
			yield(trace.Event{}, err)
			return
		}
		for {
			var ev trace.Event
			ev, err = reader.ReadEvent()
			if errors.Is(err, io.EOF) {
				return
			}
			if err != nil {
				yield(trace.Event{}, err)
				return
			}
			if !yield(ev, nil) {
				return
			}
		}
	}
}
