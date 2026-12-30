#!/bin/bash
# Drive an ffmpeg binary with the EXACT argv the imzero2 headless encoder emits,
# and decode a stream of every lane again, so "it built" is never mistaken for
# "it runs the pipeline".
#
# Checking `ffmpeg -encoders` is not enough: a build can list every encoder and
# still fail at run time on a missing input device, muxer, filter or bitstream
# filter. Each of those produces a different error and only shows up when the
# real argv runs. This replays all four shapes, per codec lane:
#
#   probe   codeclane.rs  probe_lane()      -f lavfi -i color=... -> -f null -
#   encode  encoderpipe.rs EncoderSink::spawn  BGRA rawvideo pipe:0 -> -f nut pipe:1
#   dump    encoderpipe.rs EncoderTarget::File -> -f h264 (IMZERO2_HEADLESS_H264_OUT)
#   decode  a native viewer: IVF pipe:0 -> RGBA rawvideo pipe:1
#
# The decode shape checks promptness, not only success. The host sends changed
# frames only, so a decoder that holds even one picture back leaves a settled
# screen out of date. Each stream is therefore written in full while its input
# stays OPEN, and all its pictures have to come out before the input is closed.
#
# Lane arguments are transcribed from CodecLane::software(); GOP is
# PERIODIC_IDR_GOP. Keep them in step when that changes.
#
# usage: verify-ffmpeg-lanes.sh [/path/to/ffmpeg]     (default: ffmpeg on PATH,
#        or $IMZERO2_FFMPEG_BIN when set)
set -o pipefail

ff=${1:-${IMZERO2_FFMPEG_BIN:-ffmpeg}}
command -v "$ff" >/dev/null 2>&1 || [ -x "$ff" ] || {
    echo "error: no such ffmpeg: $ff" >&2
    exit 2
}

W=320
H=240
FPS=30
FRAMES=10
GOP=120
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
decode_wait_s=5 # a build that is prompt needs well under a tenth of this
pass=0
fail=0

# name | encoder args | bsf ("" = none)
lanes=(
    "av1|-c:v libsvtav1 -preset 8 -svtav1-params pred-struct=1 -g $GOP -pix_fmt yuv420p|"
    "av1-444|-c:v libaom-av1 -usage realtime -cpu-used 8 -g $GOP -pix_fmt yuv444p|"
    "vp9|-c:v libvpx-vp9 -deadline realtime -cpu-used 8 -lag-in-frames 0 -b:v 6M -g $GOP -pix_fmt yuv420p|"
    "h264|-c:v libopenh264 -rc_mode off -bf 0 -g $GOP -pix_fmt yuv420p|dump_extra=freq=keyframe"
)

report() { # <lane> <shape> <rc> <detail>
    if [ "$3" = 0 ]; then
        pass=$((pass + 1))
        printf '  PASS  %-8s %-7s %s\n' "$1" "$2" "$4"
    else
        fail=$((fail + 1))
        printf '  FAIL  %-8s %-7s %s\n' "$1" "$2" "$4"
    fi
}

echo "== $ff"
"$ff" -hide_banner -version 2>/dev/null | head -1
printf '  %s\n\n' "$(file -b "$(command -v "$ff" || echo "$ff")" 2>/dev/null | cut -c1-64)"

echo "-- probe_lane (codeclane.rs)"
for spec in "${lanes[@]}"; do
    IFS='|' read -r name args bsf <<<"$spec"
    bsfarg=()
    [ -n "$bsf" ] && bsfarg=(-bsf:v "$bsf")
    # shellcheck disable=SC2086
    err=$("$ff" -hide_banner -loglevel error \
        -f lavfi -i "color=c=black:s=256x256:r=30" -frames:v 2 \
        $args "${bsfarg[@]}" -f null - 2>&1)
    report "$name" probe $? "$(echo "$err" | grep -v '^Svt\[' | head -1 | cut -c1-58)"
done

echo
echo "-- encoder spawn (encoderpipe.rs) BGRA -> NUT"
for spec in "${lanes[@]}"; do
    IFS='|' read -r name args bsf <<<"$spec"
    bsfarg=()
    [ -n "$bsf" ] && bsfarg=(-bsf:v "$bsf")
    # shellcheck disable=SC2086
    dd if=/dev/urandom bs=$((W * H * 4)) count=$FRAMES 2>/dev/null |
        "$ff" -hide_banner -loglevel error \
            -f rawvideo -pix_fmt bgra -video_size ${W}x${H} -framerate $FPS -i pipe:0 \
            $args "${bsfarg[@]}" -flush_packets 1 -f nut pipe:1 \
            >"$tmp/$name.nut" 2>"$tmp/$name.err"
    rc=$?
    sz=$(stat -c %s "$tmp/$name.nut" 2>/dev/null || echo 0)
    # A NUT stream opens with the ID string "nut/multimedia container\0".
    magic=$(head -c 4 "$tmp/$name.nut" 2>/dev/null | od -An -c | tr -d ' \n')
    if [ "$rc" = 0 ] && [ "$sz" -gt 0 ] && [ "$magic" = "nut/" ]; then
        report "$name" encode 0 "$sz bytes, NUT id string ok"
    else
        report "$name" encode 1 "rc=$rc sz=$sz $(head -1 "$tmp/$name.err" | cut -c1-46)"
    fi
done

echo
echo "-- file dump target (EncoderTarget::File) Annex-B H.264"
dd if=/dev/urandom bs=$((W * H * 4)) count=$FRAMES 2>/dev/null |
    "$ff" -hide_banner -loglevel error \
        -f rawvideo -pix_fmt bgra -video_size ${W}x${H} -framerate $FPS -i pipe:0 \
        -c:v libopenh264 -rc_mode off -bf 0 -g $GOP -pix_fmt yuv420p \
        -bsf:v dump_extra=freq=keyframe -f h264 pipe:1 \
        >"$tmp/out.h264" 2>"$tmp/h264dump.err"
rc=$?
report h264 annexb $rc "$(stat -c %s "$tmp/out.h264" 2>/dev/null || echo 0) bytes"

echo
echo "-- decode (native viewer) IVF -> RGBA, input held open"
# Three 128x64 frames, red then green then blue, from each lane's software
# encoder with the lane arguments above, packets wrapped as IVF.
streams=(
    "av1|REtJRgAAIABBVjAxgABAAB4AAAABAAAAAwAAAAAAAAAoAAAAAAAAAAAAAAASAAoKAAAAAy//xq+YBDIYEACYQQKKEECAAAQAlc6bFdsbFhdjfNNATAAAAAEAAAAAAAAAEgAyIygCACSSSR1GAgccMMIAAAwAE/1rrqu/qRMM9D9iHegoL01lMiMwAgQJJAAqjgCCBBAQAABgABeTsB6+wjat9KklJTfYOcAbcgUAAAACAAAAAAAAABIAGgGI"
    "av1-444|REtJRgAAIABBVjAxgABAAB4AAAABAAAAAwAAAAAAAAAsAAAAAAAAAAAAAAASAAoKIAAAAy//za+QIDIcEACIAAQQQRAAALRVVRBQWGaUuGw6fSUlsLm/GCIAAAABAAAAAAAAABIAMh4wA4CA/fg6gACyyyxQIJQAArJ54jJAiUI4QynEE1QkAAAAAgAAAAAAAAASADIgMAQBBX34OoAAssssUCCUAAmwZxpAKNEdUlScCGkQBOA="
    "vp9|REtJRgAAIABWUDkwgABAAB4AAAABAAAAAwAAAAAAAABjAAAAAAAAAAAAAACCSYNCAAfwA/YGOCQcGEIAACBAAGtD//+zDhZPEWrqFjx5GCScxvzxNa/oJXHZnbujyVb//8TnqOesgbh/zGRGnMee0BDiQVnnQBfCMEkhVwBf////0y1/////7FMDnriQ8AD+AAAAAQAAAAAAAACGAECSnChJQAADcAAAFi3///+L3P////F7n////i9z////xe5////4vc///4vc///4vc///4vc////8Xuf//8Xuf//8Xuf//8Xuf///+L3P//+L3P//+L3P//+L3P/////4OR////wcj////g5H//8HI//////VNR////+qaj////9U1H///qmhnz///i9z////xe5////4vc////8Xuf//8Xuf//8Xuf//8Xuf//8Xuf//8Xuf//8Xuf//8Xuf//8Xuf//8Xuf//8Xuf//8Xuf//8Xuf////g5H////ByP//4OR///ByP////1TUf////qmo///9U1H///qmgAOMAAAACAAAAAAAAAIYAQJKcLErAAANwAAAXU////x1////jr////HX///+Ov///8df//0+///p9///T7////HX//9Pv//6ff//0+////x1///T7//+n3//9Pv/////+1x/////7XH/////tcf///7XH//////pkJ////9MhP////pkJ///pj0t///8df///46////x1////jr//+n3//9Pv//6ff//0+///p9///T7//+n3//9Pv//6ff//0+///p9///T7/////a4/////9rj////a4////2uP/////TIT////6ZCf//6ZCf//6Y8A"
    "h264|REtJRgAAIABIMjY0gABAAB4AAAABAAAAAwAAAAAAAABJAAAAAAAAAAAAAAAAAAABZ0LAFIxoIJIB4RCNQAAAAAFozjyAAAAAAWW4AAR4jFAAEFOOAAIBscAAQaJOTk5OTk5OuuuuuuuuuuuuuuuuuuuuuuuvPQAAAAEAAAAAAAAAAAAAAWHgAH5HxuKAAIBEcAAQO44AAgp4nxPifE+J8T4nz+fz+fz+fz+fz+fz+fz+fz+fz+fz+fz+fz+fwDwAAAACAAAAAAAAAAAAAAFh4AC+R8bigACFrHAAEGiOAAVxPifE+J8T4nxPn8/n8/n8/n8/n8/n8/n8/n8/n8/n8/n8/n8/gA=="
)
want_bytes=$((128 * 64 * 4 * 3))
decode_argv=(
    -hide_banner -loglevel error
    # Before the input: read no more than the header, decode on one thread.
    -probesize 32 -analyzeduration 0 -threads 1 -flags low_delay
    -f ivf -i pipe:0 -fps_mode passthrough
    # After the input: the rawvideo ENCODER threads by frame, which would hold
    # the last picture back.
    -threads 1 -flush_packets 1 -f rawvideo -pix_fmt rgba pipe:1
)
# Main colour channel of the centre pixel of picture $2 in file $1.
centre() {
    local rgb
    rgb=$(od -An -tu1 -j $((128 * 64 * 4 * $2 + (128 * 32 + 64) * 4)) -N 3 "$1")
    # shellcheck disable=SC2086
    set -- $rgb
    if [ "${1:-0}" -gt 200 ] && [ "$2" -lt 60 ] && [ "$3" -lt 60 ]; then echo red
    elif [ "${2:-0}" -gt 200 ] && [ "$1" -lt 60 ] && [ "$3" -lt 60 ]; then echo green
    elif [ "${3:-0}" -gt 200 ] && [ "$1" -lt 60 ] && [ "$2" -lt 60 ]; then echo blue
    else echo "rgb(${*:-none})"; fi
}
for spec in "${streams[@]}"; do
    IFS='|' read -r name b64 <<<"$spec"
    fifo="$tmp/$name.fifo"
    out="$tmp/$name.rgba"
    : >"$out"
    mkfifo "$fifo"
    # Read-write, so that opening does not block and end of input is ours to give.
    exec 9<>"$fifo"
    "$ff" "${decode_argv[@]}" <"$fifo" >"$out" 2>"$tmp/$name.dec.err" 9>&- &
    pid=$!
    base64 -d <<<"$b64" >&9
    deadline=$((SECONDS + decode_wait_s))
    while [ "$(stat -c %s "$out")" -lt "$want_bytes" ] && [ "$SECONDS" -lt "$deadline" ] &&
        kill -0 "$pid" 2>/dev/null; do
        sleep 0.02
    done
    open_bytes=$(stat -c %s "$out")
    exec 9>&-
    wait "$pid"
    rc=$?
    err=$(head -1 "$tmp/$name.dec.err" | cut -c1-58)
    shown=$((open_bytes / (want_bytes / 3)))
    if [ "$rc" != 0 ]; then
        report "$name" decode 1 "rc=$rc $err"
    elif [ "$open_bytes" != "$want_bytes" ]; then
        report "$name" decode 1 "$shown of 3 pictures before the input closed"
    else
        colours="$(centre "$out" 0) $(centre "$out" 1) $(centre "$out" 2)"
        [ "$colours" = "red green blue" ]
        report "$name" decode $? "3 of 3 pictures at once: $colours"
    fi
done

if [ "$fail" = 0 ]; then
    echo "all $pass checks passed"
    exit 0
fi
echo "$pass passed, $fail FAILED"
echo
echo "A failing h264 lane on an AV1+VP9-only build is expected: CodecLane::best"
echo "resolves H.264 to the encoderless mesh lane there. Any other failure means"
echo "this ffmpeg is missing a component the headless encoder needs. A failing"
echo "decode line alone means a native viewer cannot use it; encoding is unaffected."
exit 1
