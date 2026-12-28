#!/usr/bin/env bash
# Test the synthesis trainer, verify the pinned Memoria training profile,
# and confirm byte-for-byte reproducibility of Fari's embedded Cogito model.
set -euo pipefail
if [ -n "${FARI_ROOT:-}" ]; then
    FARI_ROOT=$(cd "$FARI_ROOT" && pwd)
fi
cd "$(dirname "$0")/../.."
lab="$PWD/lab/synthesis"
export FARI_ROOT=${FARI_ROOT:-"$PWD/../fari"}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

go vet -mod=readonly ./lab/synthesis/...
go test -race -mod=readonly -count=1 ./lab/synthesis/...
go run -mod=readonly ./lab/synthesis/train \
    -examples "$FARI_ROOT/examples" \
    -manifest "$lab/train/examples-v1.txt" \
    -pool "$lab/memoria" > "$tmp/cogito.model"
cmp "$FARI_ROOT/wire/cmd/faridiff/cogito.model" "$tmp/cogito.model"
echo 'Freshly trained model matches wire/cmd/faridiff/cogito.model byte for byte and Memoria pin verified.'
