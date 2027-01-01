package bindings

import (
	"bufio"
	"encoding/binary"
	"io"
	"strconv"
	"testing"

	"github.com/stergiotis/boxer/public/thestack/fffi2/runtime"
	"github.com/stergiotis/boxer/public/thestack/fffi2/typed"
)

func installBenchFffi(b *testing.B) (ch *runtime.InlineIoChannel[*runtime.Unmarshaller]) {
	b.Helper()
	unm := runtime.NewUnmarshaller(nil, binary.LittleEndian, nil, nil)
	bw := bufio.NewWriter(io.Discard) // 4 KiB default, matching launch_native.go
	ch = runtime.NewInlineIoChannel(unm, nil, bw, binary.LittleEndian, func(err error) { panic(err) }, nil)
	f := runtime.NewFffi2(ch)
	prev := typed.GetCurrentFffiVar()
	typed.SetCurrentFffiVar(f)
	b.Cleanup(func() {
		if prev != nil {
			typed.SetCurrentFffiVar(prev)
		} else {
			typed.ResetCurrentFffiVar()
		}
	})
	return
}

func BenchmarkRunIsolatedWidgets(b *testing.B) {
	sizes := []int{50, 500, 2000}
	for _, rows := range sizes {
		// Pre-format labels and IDs so strconv doesn't dominate the measurement.
		rowKeys := make([]string, rows)
		rowCbKeys := make([]string, rows)
		rowLabels := make([]string, rows)
		for i := range rows {
			s := strconv.Itoa(i)
			rowKeys[i] = "row-btn-" + s
			rowCbKeys[i] = "row-cb-" + s
			rowLabels[i] = "Row " + s
		}
		checked := make([]bool, rows)

		emit := func(ids *WidgetIdStack) {
			for i := range rows {
				for range Horizontal().KeepIter() {
					Label(rowLabels[i]).Send()
					_ = Button(ids.PrepareStr(rowKeys[i]), Atoms().Text("Act").Keep()).SendResp()
					if i%4 == 0 {
						_ = Checkbox(ids.PrepareStr(rowCbKeys[i]), checked[i], "On").SendRespVal(&checked[i])
					}
				}
			}
		}

		b.Run("rows="+strconv.Itoa(rows)+"/direct", func(b *testing.B) {
			ch := installBenchFffi(b)
			ids := NewWidgetIdStack()
			sm := CurrentApplicationState.StateManager

			// Warm up once.
			seenIds.Clear()
			sm.r10Databinds.Reset()
			ids.Reset()
			emit(ids)
			ch.FlushMessages()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				seenIds.Clear()
				sm.r10Databinds.Reset()
				ids.Reset()
				emit(ids)
				ch.FlushMessages()
			}
		})

		b.Run("rows="+strconv.Itoa(rows)+"/isolated", func(b *testing.B) {
			ch := installBenchFffi(b)
			ids := NewWidgetIdStack()
			sm := CurrentApplicationState.StateManager

			// Warm up once.
			seenIds.Clear()
			sm.r10Databinds.Reset()
			ids.Reset()
			_ = RunIsolated(func() { emit(ids) }, ids)
			ch.FlushMessages()

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				seenIds.Clear()
				sm.r10Databinds.Reset()
				ids.Reset()
				_ = RunIsolated(func() { emit(ids) }, ids)
				ch.FlushMessages()
			}
		})
	}
}
