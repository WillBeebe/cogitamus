#!/usr/bin/env bash
# Reproduce the study with a sibling Fari checkout. Never edit the compiler.
set -euo pipefail
cd "$(dirname "$0")"
fari=${FARI_ROOT:-"$PWD/../../../fari"}
wire=$(cd "$fari/wire" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# The historical Cogitamus module predates the Fari 4 parser. Build the
# teacher in the module under test without changing either go.mod.
go -C "$wire" run -mod=readonly "$PWD/testdata/teacher.go" > "$tmp/teacher.json"
cmp testdata/teacher.json "$tmp/teacher.json"
go -C "$wire" build -trimpath -mod=readonly -o "$tmp/faric" ./cmd/faric
"$tmp/faric" go -package policy policy.fari > "$tmp/gate.go"
cmp internal/policy/policy_gen.go "$tmp/gate.go"
go test -mod=readonly -count=1 ./...
go build -mod=readonly -o "$tmp/study" ./bench
"$tmp/study" -input "$tmp/teacher.json" > "$tmp/results.json"
cmp results.json "$tmp/results.json"

# Remove the four known answers before the repair run. The student has
# only the teacher's syntax observations and a six-level candidate space.
dir="$wire/fari4/syntax/internal/parsepolicy"
sed -E '/"(prefer|contains|-|percent_of)"[[:space:]]+-> [1-6]$/s/-> [1-6]$/-> ?/' "$dir/policy.fari" > "$tmp/masked.fari"
"$tmp/study" -input "$tmp/teacher.json" -mask "$tmp/masked.fari" > "$tmp/proposal.fari"
cmp "$dir/policy.fari" "$tmp/proposal.fari"
"$tmp/faric" go -package parsepolicy "$tmp/proposal.fari" > "$tmp/proposal.go"
cmp "$dir/policy_gen.go" "$tmp/proposal.go"
go -C "$wire" test -mod=readonly -count=1 ./fari4/syntax
go -C "$wire" run -mod=readonly ./internal/selfhost -seed "$tmp/faric"
echo "Recovered the four masked rows and reproduced the parser library."
