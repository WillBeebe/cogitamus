#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
umask 077
unset PYTHONOPTIMIZE
work=$(mktemp -d)
work=$(cd "$work" && pwd)
trap 'rm -rf "$work"' EXIT
export GOWORK=off BRIDGE="$work/bridge"
export FOLDS="$work/folds"
export OMP_NUM_THREADS=1 OPENBLAS_NUM_THREADS=1 VECLIB_MAXIMUM_THREADS=1
mkdir -p "$FOLDS"
go build -mod=readonly -o "$BRIDGE" .
python_env=(uv run --python 3.12 --with-requirements ../requirements.txt)
python_lab() {
  "${python_env[@]}" python -B "$@"
}
if [[ "${1:-}" == benchmark ]]; then
  export FSDD="$(cd "${2:?Pass the FSDD checkout directory}" && pwd)"
  python_lab train.py
  python_lab compare.py
  python_lab windows.py
  python_lab - <<'PY'
import os
from pathlib import Path
import torch
fresh = torch.load(Path(os.environ['FOLDS'])/'jackson.pt', weights_only=True)
shipped = torch.load('ear.pt', weights_only=True)
for key in ('test', 'calibration', 'threshold'):
    if fresh.pop(key) != shipped.pop(key):
        raise ValueError(f'Demo model mismatch for {key}')
torch.testing.assert_close(fresh, shipped, rtol=0, atol=0)
print('Baseline model, acoustic vocabulary and threshold match exactly.')
PY
  exit 0
fi
if [[ "${1:-}" == adapt ]]; then
  export FSDD="$(cd "${2:?Pass the FSDD checkout directory}" && pwd)"
  "${python_env[@]}" --with duckdb==1.4.3 \
    python -B adapt.py "${3:?Pass the Speech Commands validation parquet}" "${4:?Pass the test archive}"
  python_lab transfer.py "$4"
  python_lab pair_check.py
  exit 0
fi
if [[ "${1:-}" == transfer ]]; then
  python_lab transfer.py "${2:?Pass the Speech Commands v0.02 test archive}"
  exit 0
fi
if [[ -n "${VOICE_PYTHON:-}" ]]; then
  export COGITAMUS_VOICE_DIR="${COGITAMUS_VOICE_DIR:-$HOME/.cache/cogitamus/voice-v1}"
  if [[ ! -x "$VOICE_PYTHON" || ! -r "$COGITAMUS_VOICE_DIR/kokoro.onnx" || ! -r "$COGITAMUS_VOICE_DIR/voices.bin" ]]; then
    echo "Check VOICE_PYTHON and COGITAMUS_VOICE_DIR or unset VOICE_PYTHON to use the included replies." >&2
    exit 1
  fi
  echo "Speech output uses local phoneme synthesis."
else
  echo "Speech output uses the three pre-rendered local replies."
fi
case "${1:-}" in
  test) python_lab test_lab.py ;;
  demo) python_lab demo.py ;;
  *) python_lab server.py "$@" ;;
esac
