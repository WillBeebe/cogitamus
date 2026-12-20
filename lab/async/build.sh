#!/usr/bin/env bash
# Keep practice and the positive control off the normal execution path.
set -euo pipefail
fari=${FARI_ROOT:-$(cd "$(dirname "$0")/../../../fari" && pwd)}
src="$fari/wire/internal/observation/internal/mediapolicy/actor.fari"
mkdir -p "${1:?usage: build.sh OUTPUT_DIR}"
out=$(cd "$1" && pwd)
"$fari/scripts/build-observation.sh" "$out"

mutant() {
    local name=$1 old=$2 new=$3 dir="$out/$1-beam"
    mkdir "$dir"
    [[ $(grep -Fc "$old" "$src") == 1 ]]
    sed "s/$old/$new/" "$src" > "$dir/control.fari"
    "$out/faric" erlang -async -o "$dir/media_actor.erl" "$dir/control.fari"
    erlc -Werror -o "$dir" "$dir/media_actor.erl"
    cp "$out/beam/observation_runner.beam" "$dir"
    shasum -a 256 "$dir/control.fari" | cut -d' ' -f1 > "$dir/pin"
    cat > "$out/$name" <<'RUN'
#!/usr/bin/env bash
set -euo pipefail
dir=$(cd "$(dirname "$0")" && pwd)
export OBSERVATION_BEAM_DIR="$dir/$(basename "$0")-beam"
export OBSERVATION_OTP_SHA256=$(cat "$OBSERVATION_BEAM_DIR/pin")
exec "$dir/replay"
RUN
    chmod +x "$out/$name"
}
mutant train 'frame0 >= reference' 'frame0 > reference'
mutant control 'pcm1 >= 1000' 'pcm1 > 1000'

# Same input to both compilers. Split the inclusive threshold into equality
# and strict comparison, spelling the decimal literal with a leading zero.
sed 's/let tone1 = pcm1 >= 1000/let tone1 = match pcm1\
        01000 -> true\
        _     -> pcm1 > 1000\
    end/' "$src" > "$out/decimal.fari"
grep -q '01000 -> true' "$out/decimal.fari"
"$fari/scripts/build-observation.sh" "$out/decimal" "$out/decimal.fari"
