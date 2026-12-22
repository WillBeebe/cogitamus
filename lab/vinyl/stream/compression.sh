#!/usr/bin/env bash
# Compare the same decoder on direct pixels and H.264 round trips.
set -euo pipefail
export LC_ALL=C
cd "$(dirname "$0")"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
go build -o "$work/stream" .
cd "$work"
./stream -simulate > input.gray

samples() {
    od -An -v -w2 -td2 --endian=little "$1"
}

score() {
    local name=$1
    printf '%-9s %s ' "$name" "$(cat "$name.log")"
    paste <(samples direct.pcm) <(samples "$name.pcm") | awk '
        NF != 2 { exit 1 }
        { x += $1; y += $2; xx += $1*$1; yy += $2*$2; xy += $1*$2 }
        END {
            if (NR != 192000) exit 1
            d = (xx - x*x/NR) * (yy - y*y/NR)
            printf "corr=%.6f\n", (d > 0 ? (xy - x*y/NR)/sqrt(d) : 0)
        }'
}

./stream < input.gray > direct.pcm 2> direct.log
score direct
for size in 640x80 160x20 80x10; do
    ffmpeg -nostdin -v error -f rawvideo -pixel_format gray -video_size 640x80 \
        -framerate 50 -i input.gray -an -vf "scale=$size:flags=bicubic" \
        -pix_fmt yuv420p -c:v libx264 -threads 1 -preset medium -crf 23 "$size.mp4"
    ffmpeg -nostdin -v error -i "$size.mp4" -map 0:v:0 -an \
        -vf scale=640:80:flags=bicubic -pix_fmt gray -fps_mode passthrough \
        -f rawvideo pipe:1 | ./stream > "$size.pcm" 2> "$size.log"
    score "$size"
done
