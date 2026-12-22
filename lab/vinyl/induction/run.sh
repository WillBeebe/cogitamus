#!/bin/sh
# Usage: run.sh /path/to/output or run.sh to verify both frozen artifacts.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
cd "$here/../../.."
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
export GOWORK=off CGO_ENABLED=0
go -C "${MEMORIA_ROOT:-../memoria}" build -o "$work/memoria" ./cmd/memoria
pkg=./lab/vinyl/induction
go list -mod=readonly -deps "$pkg/play" > "$work/deps"
if grep -E '/vinyl($|/position|/induction/(ear|capture|learn))' "$work/deps"; then
    echo 'player depends on training or fixtures' >&2
    exit 1
fi
go list -mod=readonly -deps "$pkg/organize" > "$work/deps"
if grep '/vinyl/position' "$work/deps"; then
    echo 'organizer depends on composer' >&2
    exit 1
fi
go build -mod=readonly -o "$work/organize" "$pkg/organize"
go build -mod=readonly -o "$work/play" "$pkg/play"
out=${1:-$work}
mkdir -p "$out"
go run -mod=readonly "$pkg/study" -organize "$work/organize" -play "$work/play" \
  -memoria "$work/memoria" -out "$out" -html "$here/study/replay.html"
if [ "$#" -eq 0 ]; then
    cmp "$work/graph.json" "$here/graph.json"
    cmp "$work/results.json" "$here/results.json"
fi
