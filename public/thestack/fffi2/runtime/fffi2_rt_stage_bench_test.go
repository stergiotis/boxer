package runtime

import (
	"bufio"
	"encoding/binary"
	"io"
	"testing"
)

func newBenchInlineChannel() (ch *InlineIoChannel[*Unmarshaller], f *Fffi2[*Unmarshaller]) {
	unm := NewUnmarshaller(nil, binary.NativeEndian, nil, nil)
	bw := bufio.NewWriter(io.Discard) // 4 KiB default, matching launch_native.go
	ch = NewInlineIoChannel(unm, nil, bw, binary.NativeEndian, func(err error) { panic(err) }, nil)
	f = NewFffi2(ch)
	return
}

func BenchmarkStagingWire(b *testing.B) {
	cases := []struct {
		name    string
		msgs    int
		msgSize int
	}{
		{name: "small_50x48B", msgs: 50, msgSize: 48},
		{name: "medium_500x64B", msgs: 500, msgSize: 64},
		{name: "heavy_5000x48B", msgs: 5000, msgSize: 48},
		{name: "huge_5MiB_10x512KiB", msgs: 10, msgSize: 512 * 1024},
	}

	for _, tc := range cases {
		payload := make([]byte, tc.msgSize)
		for i := range payload {
			payload[i] = byte(i)
		}
		totalBytes := int64(tc.msgs) * int64(4+tc.msgSize)

		b.Run(tc.name+"/unstaged", func(b *testing.B) {
			ch, f := newBenchInlineChannel()
			b.SetBytes(totalBytes)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				for j := 0; j < tc.msgs; j++ {
					_ = f.SendIntermediate(payload)
				}
				ch.FlushMessages()
			}
		})

		b.Run(tc.name+"/staged", func(b *testing.B) {
			ch, f := newBenchInlineChannel()
			// Warm up once so steady-state allocs are visible.
			f.BeginStaging()
			for j := 0; j < tc.msgs; j++ {
				_ = f.SendIntermediate(payload)
			}
			f.CommitStaging()
			ch.FlushMessages()

			b.SetBytes(totalBytes)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f.BeginStaging()
				for j := 0; j < tc.msgs; j++ {
					_ = f.SendIntermediate(payload)
				}
				f.CommitStaging()
				ch.FlushMessages()
			}
		})
	}
}
