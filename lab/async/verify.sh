#!/usr/bin/env bash
# Rebuild both native actors, train from observed practice disagreements,
# and replay the fixed, historical and intentionally divergent cases.
set -euo pipefail
cd "$(dirname "$0")/../.."
lab="$PWD/lab/async"
export FARI_ROOT=${FARI_ROOT:-"$PWD/../fari"}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

"$lab/build.sh" "$tmp"
go -C "$FARI_ROOT/wire" test -mod=readonly -count=1 ./cmd/observation-replay ./internal/observation
go test -mod=readonly -count=1 ./lab/async/...
go build -mod=readonly -o "$tmp/bench" ./lab/async/bench
for pair in clean decimal/clean; do
    echo "Testing $pair"
    if ! "$tmp/bench" -train "$tmp/train" -clean "$tmp/$pair" -control "$tmp/control" > "$tmp/report.json"; then
        cat "$tmp/report.json"
        exit 1
    fi
    cmp "$lab/results.json" "$tmp/report.json"
    "$tmp/$pair" < "$lab/decimal-trace.json" > "$tmp/actual.json"
    cmp "$lab/decimal-after.json" "$tmp/actual.json"
done
"$tmp/bench" -clean "$tmp/clean" -equivalent "$tmp/decimal/clean"
echo 'Both spellings agree on the held-out search and the seven-event replay. The injected OTP fault is still detected.'
