#!/usr/bin/env bash
# Rebuild and retrain in isolation. Leave the recorded evidence untouched.
set -euo pipefail
cd "$(dirname "$0")"
if [[ $# -gt 1 || ( $# -eq 1 && $1 != --exact ) ]]; then
    echo 'Usage: ./lab/verify.sh [--exact]' >&2
    exit 2
fi
umask 077
work=$(mktemp -d)
work=$(cd "$work" && pwd)
trap 'rm -rf "$work"' EXIT
export PYTHONDONTWRITEBYTECODE=1
unset PYTHONOPTIMIZE

go test -race -count=1 -mod=readonly ./check ./wire ./probe
go vet -mod=readonly ./check ./wire ./probe
go build -mod=readonly -o "$work/wire" ./wire
go build -mod=readonly -o "$work/probe" ./probe
mkdir "$work/lessons" "$work/patch"
cp lessons/*.py "$work/lessons/"
cp patch/pilot.py "$work/patch/"

run_python() {
    uv run --directory "$work" --python 3.12 --with-requirements "$PWD/requirements.txt" python -B "$@"
}

echo "Training Cogitamus teachers and listeners"
run_python "$work/lessons/model.py" > "$work/lessons/train.jsonl"
run_python "$work/lessons/test_lessons.py"
run_python "$work/lessons/replay.py" "$work/wire" > "$work/lessons/results.json"
echo "Testing the extra observation under ambiguity"
run_python "$work/lessons/interaction.py" --fit
run_python "$work/lessons/interaction.py" --wire "$work/wire" --probe "$work/probe" > "$work/lessons/interaction.json"
echo "Training Cogito patch policies"
run_python "$work/patch/pilot.py"
go run -mod=readonly ./check "$work"

for file in lessons/train.jsonl lessons/results.json lessons/interaction.json patch/results.json; do
    if [[ ${1:-} == --exact ]]; then
        diff -u "$file" "$work/$file"
    elif ! cmp -s "$file" "$work/$file"; then
        echo "Byte difference in $file. Run --exact to inspect the diff."
    fi
done
echo "Both pilots completed."
