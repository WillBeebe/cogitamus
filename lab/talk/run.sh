#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
umask 077
work=$(mktemp -d)
trap 'rm -f "$work/mind"; rmdir "$work"' EXIT
export TALK_MIND="$work/mind"
export GOWORK=off
go build -mod=readonly -o "$TALK_MIND" .

# Text and CI never load a speech model or require Python packages.
case "${1:-}" in
  text) python3 -B dialogue.py; exit ;;
  check) python3 -B -m unittest -v test_talk.Conversations; exit ;;
esac

voice() {
  if [[ -n "${VOICE_PYTHON:-}" ]]; then
    "$VOICE_PYTHON" -B "$@"
  else
    uv run --python 3.12 --with-requirements requirements.txt python -B "$@"
  fi
}

if [[ "${1:-}" == setup ]]; then
  voice assets.py --download
  echo 'Voice assets verified. Start the conversation with ./run.sh.'
  exit
fi
python3 -B assets.py
case "${1:-}" in
  test) voice -m unittest -v test_talk ;;
  demo) voice demo.py ;;
  evaluate) voice evaluate.py ;;
  *) voice server.py "$@" ;;
esac
