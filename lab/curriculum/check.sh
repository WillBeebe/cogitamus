#!/usr/bin/env bash
# Check the full benchmark, the archived device run and a new set of workers.
set -euo pipefail
cd "$(dirname "$0")/../.."
tmp="$(mktemp -d)"
trap 'rm -f "$tmp/peer" "$tmp/study"; rmdir "$tmp"' EXIT
go build -mod=readonly -o "$tmp/peer" ./cmd/cogitamus
go build -mod=readonly -o "$tmp/study" ./lab/curriculum
"$tmp/study" bench | cmp - lab/curriculum/results.json
"$tmp/study" diagnose | cmp - lab/curriculum/diagnostic.json
"$tmp/study" audit lab/curriculum/handoffs.json lab/curriculum/memoria
"$tmp/study" replay "$tmp/peer"
