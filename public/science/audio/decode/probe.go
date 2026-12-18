package decode

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/stergiotis/boxer/public/extbin"
	"github.com/stergiotis/boxer/public/observability/eh"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
	"github.com/stergiotis/boxer/public/science/audio/pcm"
)

// localInputArg guards local filesystem paths against ffmpeg/ffprobe flag
// injection (leading "-") and protocol dispatch (containing ":"). Normal
// paths are returned unchanged.
func localInputArg(path string) (arg string) {
	if strings.HasPrefix(path, "-") || strings.ContainsRune(path, ':') {
		return "file:" + path
	}
	return path
}

// probeArgs asks ffprobe for the three numbers a [pcm.SourceI] needs before
// its first read, and nothing else. input is the recording's path or the
// child's name for an inherited descriptor. The format-level duration is
// requested as well because a container can carry it where the stream does
// not.
func probeArgs(input string) (args []string) {
	return []string{
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=sample_rate,channels,duration:format=duration",
		"-of", "json",
		"-i", localInputArg(input),
	}
}

// probe runs ffprobe over path and returns the format and frame count of its
// first audio stream (ADR-0208 §SD5).
func probe(ctx context.Context, path string) (format pcm.Format, frames int64, err error) {
	out, err := extbin.Ffprobe.Output(ctx, extbin.Opts{}, probeArgs(path)...)
	if err != nil {
		return format, 0, eb.Build().Str("path", path).Errorf("probe recording: %w", err)
	}
	format, frames, err = parseProbe(out)
	if err != nil {
		return format, 0, eb.Build().Str("path", path).Errorf("%w", err)
	}
	return format, frames, nil
}

// probeFd is [probe] over an [FdInputI]: ffprobe inherits a handle of its
// own and is asked about it by its name inside the child. It needs the same
// seeks a path gives it — a duration read from a container's tail, a header
// re-read after inference — which is why the input is a descriptor on a
// seekable object and not a pipe.
func probeFd(ctx context.Context, in FdInputI) (format pcm.Format, frames int64, err error) {
	handle, err := in.Open()
	if err != nil {
		return format, 0, eb.Build().Str("path", in.Name()).Errorf("unable to open the recording for ffprobe: %w", err)
	}
	defer func() { _ = handle.Close() }()
	cmd, err := extbin.Ffprobe.Command(ctx, extbin.Opts{}, probeArgs(childFdPath(childInheritedFd))...)
	if err != nil {
		return format, 0, eb.Build().Str("path", in.Name()).Errorf("unable to resolve ffprobe: %w", err)
	}
	cmd.ExtraFiles = []*os.File{handle}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	if err != nil {
		return format, 0, eb.Build().
			Str("path", in.Name()).
			Str("stderr", strings.TrimSpace(stderr.String())).
			Errorf("probe recording: %w", err)
	}
	format, frames, err = parseProbe(stdout.Bytes())
	if err != nil {
		return format, 0, eb.Build().Str("path", in.Name()).Errorf("%w", err)
	}
	return format, frames, nil
}

// probeOutput is the subset of ffprobe's JSON the probe asks for. ffprobe
// prints most numbers as strings and a few (channels) bare, so every numeric
// field goes through [probeNumber].
type probeOutput struct {
	Streams []probeStream `json:"streams"`
	Format  probeFormat   `json:"format"`
}

type probeStream struct {
	SampleRate probeNumber `json:"sample_rate"`
	Channels   probeNumber `json:"channels"`
	Duration   probeNumber `json:"duration"`
}

type probeFormat struct {
	Duration probeNumber `json:"duration"`
}

// probeNumber is a number ffprobe may print quoted, bare, or as the "N/A"
// placeholder it uses for a value the demuxer did not supply.
type probeNumber struct {
	Value   float64
	Present bool
}

// UnmarshalJSON accepts a JSON number, a JSON string holding one, null, and
// ffprobe's "N/A"; the last three leave Present false.
func (inst *probeNumber) UnmarshalJSON(data []byte) (err error) {
	text := strings.TrimSpace(string(data))
	if text == "null" {
		return nil
	}
	if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' {
		text, err = strconv.Unquote(text)
		if err != nil {
			return eh.Errorf("unable to unquote probed number: %w", err)
		}
		text = strings.TrimSpace(text)
	}
	if text == "" || text == "N/A" {
		return nil
	}
	v, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return eb.Build().Str("text", text).Errorf("probed value is not a number: %w", err)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return eb.Build().Str("text", text).Errorf("probed value is not finite")
	}
	inst.Value = v
	inst.Present = true
	return nil
}

// parseProbe derives the format and frame count from ffprobe's JSON. The
// sample rate and channel count come from the stream; the frame count is
// round(duration × rate) over the stream's duration, falling back to the
// container's. A duration that is absent or zero is an error: the frame count
// is part of the [pcm.SourceI] contract, so a stream of unknown length has no
// representation here.
func parseProbe(data []byte) (format pcm.Format, frames int64, err error) {
	var out probeOutput
	err = json.Unmarshal(data, &out)
	if err != nil {
		return format, 0, eh.Errorf("unable to parse probe output: %w", err)
	}
	if len(out.Streams) == 0 {
		return format, 0, eh.New("no audio stream")
	}
	stream := out.Streams[0]

	rate := stream.SampleRate
	if !rate.Present || math.IsNaN(rate.Value) || math.IsInf(rate.Value, 0) || rate.Value < 1 || rate.Value > float64(math.MaxUint32) {
		return format, 0, eb.Build().
			Bool("present", rate.Present).
			Float64("sampleRate", rate.Value).
			Errorf("probed sample rate is unusable")
	}
	channels := stream.Channels
	if !channels.Present || math.IsNaN(channels.Value) || math.IsInf(channels.Value, 0) || channels.Value < 1 || channels.Value > float64(math.MaxUint16) {
		return format, 0, eb.Build().
			Bool("present", channels.Present).
			Float64("channels", channels.Value).
			Errorf("probed channel count is unusable")
	}
	format = pcm.Format{
		SampleRate: uint32(math.Round(rate.Value)),
		Channels:   uint16(math.Round(channels.Value)),
	}

	duration := stream.Duration
	if !duration.Present || math.IsNaN(duration.Value) || math.IsInf(duration.Value, 0) || duration.Value <= 0 {
		duration = out.Format.Duration
	}
	if !duration.Present || math.IsNaN(duration.Value) || math.IsInf(duration.Value, 0) || duration.Value <= 0 {
		return format, 0, eb.Build().
			Bool("streamDurationPresent", stream.Duration.Present).
			Bool("formatDurationPresent", out.Format.Duration.Present).
			Errorf("probed duration is missing or zero")
	}
	exact := math.Round(duration.Value * float64(format.SampleRate))
	if math.IsNaN(exact) || math.IsInf(exact, 0) || exact < 0 || exact >= float64(math.MaxInt64) {
		return format, 0, eb.Build().
			Float64("durationSeconds", duration.Value).
			Uint32("sampleRate", format.SampleRate).
			Errorf("probed duration does not yield a frame count")
	}
	return format, int64(exact), nil
}
