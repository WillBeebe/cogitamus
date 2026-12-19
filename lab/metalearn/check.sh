#!/usr/bin/env bash
# Regenerate the fixed study, the matched comparisons and the new populations.
set -euo pipefail
cd "$(dirname "$0")/../.."
tmp="$(mktemp -d)"
trap 'rm -f "$tmp/peer" "$tmp/study"; rmdir "$tmp"' EXIT
go build -mod=readonly -o "$tmp/peer" ./cmd/cogitamus
go build -mod=readonly -o "$tmp/study" ./lab/metalearn
"$tmp/study" bench | cmp - lab/metalearn/results.json
"$tmp/study" matched | cmp - lab/metalearn/matched.json
"$tmp/study" strategy | cmp - lab/metalearn/strategy.json
"$tmp/study" audit lab/metalearn/handoffs.json lab/metalearn/memoria
"$tmp/study" replay "$tmp/peer"
