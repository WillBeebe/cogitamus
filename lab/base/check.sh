#!/usr/bin/env bash
# Rebuild every deterministic artifact. Verify the recorded signed lesson
# and compare a fresh, separate receiver's decisions with the device run.
set -euo pipefail
cd "$(dirname "$0")/../.."
tmp="$(mktemp -d)"
trap 'rm -f "$tmp/cogitamus" "$tmp/questions" "$tmp/scales"; rmdir "$tmp"' EXIT
go build -mod=readonly -o "$tmp/cogitamus" ./cmd/cogitamus
go build -mod=readonly -o "$tmp/questions" ./lab/curiosity/bench
go build -mod=readonly -o "$tmp/scales" ./lab/skepticism/bench
d=lab/base
"$tmp/scales" -base-source | cmp - "$d/source.jsonl"
"$tmp/cogitamus" train -pool "$d/memoria" < "$d/source.jsonl" | cmp - "$d/lineage.jsonl"
"$tmp/questions" -base "$d/lesson.json" < "$d/lineage.jsonl" | cmp - "$d/results.json"
"$tmp/questions" -base-adapt "$d/lesson.json" < "$d/lineage.jsonl" | cmp - "$d/adaptation.json"
"$tmp/questions" -base-witness "$d/lesson.json" "$tmp/cogitamus" | cmp - "$d/device.jsonl"
"$tmp/scales" -base-retention "$d/lesson.json" < "$d/lineage.jsonl" | cmp - "$d/retention.json"
echo "Verified instrument tapes, Memoria snapshots, signed Fari model, cross-domain scores, device choices and source retention."
