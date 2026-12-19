#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
umask 077
unset PYTHONOPTIMIZE
work=$(mktemp -d)
trap 'rm -f "$work/mind"; rmdir "$work"' EXIT
export TALK_MIND="$work/mind"
export GOWORK=off
go build -mod=readonly -o "$TALK_MIND" .

# Text and CI never load a speech model or require Python packages.
case "${1:-}" in
  text) python3 -B dialogue.py; exit ;;
  check) python3 -B -m unittest -v test_talk.Conversations; exit ;;
  collective) python3 -B collective.py; exit ;;
  collective-check) python3 -B collective.py check; exit ;;
  collective-audit) "$TALK_MIND" --collective-audit < "${2:-collective-demo/trace.json}"; exit ;;
  language-check) python3 -B language.py check; exit ;;
  language-audit) "$TALK_MIND" --language-audit < "${2:-language-evidence/device/trace.json}"; exit ;;
  language-text) python3 -B language.py interactive; exit ;;
  events-check) python3 -B event_trials.py check; exit ;;
  events-text) python3 -B event_trials.py interactive; exit ;;
  initiative-text) python3 -B initiative.py; exit ;;
  initiative-check) python3 -B initiative_trials.py; exit ;;
  curiosity-bench) go run -mod=readonly ../curiosity/bench; exit ;;
  curiosity-check) python3 -B curious.py check; exit ;;
  adaptive-bench) go run -mod=readonly ../curiosity/bench -adaptive; exit ;;
  adaptive-selective) go run -mod=readonly ../curiosity/bench -selective; exit ;;
  adaptive-check) python3 -B adaptive.py check; exit ;;
  adaptive-text) shift; python3 -B adaptive.py text "$@"; exit ;;
  adaptive-serve) shift; python3 -B adaptive.py serve "$@"; exit ;;
  adaptive-audit) "$TALK_MIND" --event-audit < "${2:-adaptive-evidence/trace.json}"; exit ;;
  trust-bench) go run -mod=readonly ../trust/bench; exit ;;
  trust-audit) "$TALK_MIND" --trust-audit < "${2:-trust-evidence/trace.json}"; exit ;;
  trust-check) python3 -B trust.py check; exit ;;
  trust-text) python3 -B trust.py text; exit ;;
  trust-serve) shift; python3 -B trust.py serve "$@"; exit ;;
  revision-bench) go run -mod=readonly ../revision/bench; exit ;;
  forgetting-dynamics) go run -mod=readonly ../skepticism/bench -forgetting -dynamics; exit ;;
  forgetting-bench) go run -mod=readonly ../skepticism/bench -forgetting; exit ;;
  forgetting-fixture) go run -mod=readonly ../skepticism/bench -forgetting -fixture; exit ;;
  forgetting-holdout) go run -mod=readonly ../skepticism/bench -forgetting -holdout; exit ;;
  forgetting-audit|forgetting-text|forgetting-check|forgetting-serve) mode=${1#forgetting-}; shift; python3 -B forgetting.py "$mode" "$@"; exit ;;
  skepticism-bench) go run -mod=readonly ../skepticism/bench; exit ;;
  skepticism-recency) go run -mod=readonly ../skepticism/bench -recency; exit ;;
  skepticism-holdout) go run -mod=readonly ../skepticism/bench -holdout; exit ;;
  skepticism-fixture) go run -mod=readonly ../skepticism/bench -fixture; exit ;;
  skepticism-audit|skepticism-text|skepticism-check|skepticism-serve) mode=${1#skepticism-}; shift; python3 -B skepticism.py "$mode" "$@"; exit ;;
  uncertainty-stress) go run -mod=readonly ../uncertainty/bench -stress; exit ;;
  uncertainty-holdout) go run -mod=readonly ../uncertainty/bench -holdout; exit ;;
  uncertainty-bench) go run -mod=readonly ../uncertainty/bench; exit ;;
  uncertainty-fixture) go run -mod=readonly ../uncertainty/bench -fixture; exit ;;
  uncertainty-audit|uncertainty-text|uncertainty-check|uncertainty-serve) mode=${1#uncertainty-}; shift; python3 -B uncertainty.py "$mode" "$@"; exit ;;
  recursive-holdout) go run -mod=readonly ../recursive/bench -holdout; exit ;;
  recursive-bench) go run -mod=readonly ../recursive/bench; exit ;;
  recursive-fixture) go run -mod=readonly ../recursive/bench -fixture; exit ;;
  recursive-audit|recursive-text|recursive-check|recursive-serve) mode=${1#recursive-}; shift; python3 -B recursive.py "$mode" "$@"; exit ;;
  structure-twins) go run -mod=readonly ../structure/twins; exit ;;
  structure-bench) go run -mod=readonly ../structure/bench; exit ;;
  structure-fixture) go run -mod=readonly ../structure/bench -fixture; exit ;;
  structure-audit|structure-text|structure-check|structure-serve) mode=${1#structure-}; shift; python3 -B structure.py "$mode" "$@"; exit ;;
  discovery-bench) go run -mod=readonly ../discovery/bench; exit ;;
  discovery-lineage) go run -mod=readonly ../discovery/lineage; exit ;;
  discovery-fixture) go run -mod=readonly ../discovery/bench -fixture; exit ;;
  discovery-audit|discovery-text|discovery-check|discovery-serve) mode=${1#discovery-}; shift; python3 -B discovery.py "$mode" "$@"; exit ;;
  invention-bench) go run -mod=readonly ../invention/bench; exit ;;
  invention-fixture) go run -mod=readonly ../invention/bench -fixture; exit ;;
  invention-audit|invention-text|invention-check|invention-serve) mode=${1#invention-}; shift; python3 -B invention.py "$mode" "$@"; exit ;;
  verifier-bench) go run -mod=readonly ../verification/bench -verifier; exit ;;
  verifier-holdout) go run -mod=readonly ../verification/bench -verifier-holdout; exit ;;
  verifier-fixture) go run -mod=readonly ../verification/bench -verifier-fixture; exit ;;
  verifier-audit|verifier-text|verifier-check|verifier-serve) mode=${1#verifier-}; shift; python3 -B verifier.py "$mode" "$@"; exit ;;
  humility-bench) go run -mod=readonly ../verification/bench -humility; exit ;;
  humility-fixture) go run -mod=readonly ../verification/bench -humility-fixture; exit ;;
  humility-audit|humility-text|humility-check|humility-serve) mode=${1#humility-}; shift; python3 -B humility.py "$mode" "$@"; exit ;;
  verification-bench) go run -mod=readonly ../verification/bench; exit ;;
  verification-audit|verification-text|verification-check|verification-serve) mode=${1#verification-}; shift; python3 -B verification.py "$mode" "$@"; exit ;;
  intervention-bench) go run -mod=readonly ../intervention/bench; exit ;;
  intervention-audit|intervention-text|intervention-check|intervention-serve) mode=${1#intervention-}; shift; python3 -B intervention.py "$mode" "$@"; exit ;;
  shared-bench) go run -mod=readonly ../shared/bench; exit ;;
  shared-audit|shared-text|shared-check|shared-serve) mode=${1#shared-}; shift; python3 -B shared.py "$mode" "$@"; exit ;;
  calibration-bench) go run -mod=readonly ../calibration/bench; exit ;;
  calibration-audit|calibration-text|calibration-check|calibration-serve) mode=${1#calibration-}; shift; python3 -B calibration.py "$mode" "$@"; exit ;;
  investigation-bench) go run -mod=readonly ../investigation/bench; exit ;;
  investigation-audit|investigation-text|investigation-check|investigation-serve) mode=${1#investigation-}; shift; python3 -B investigation.py "$mode" "$@"; exit ;;
  revision-audit|revision-text|revision-check|revision-serve) mode=${1#revision-}; shift; python3 -B revision.py "$mode" "$@"; exit ;;
  curiosity-text) shift; python3 -B curious.py text "$@"; exit ;;
  curiosity-audit) "$TALK_MIND" --event-audit < "${2:-curiosity-evidence/learned/trace.json}"; exit ;;
  initiative-audit) "$TALK_MIND" --event-audit < "${2:-initiative-evidence/trace.json}"; exit ;;
  events-audit) "$TALK_MIND" --event-audit < "${2:-event-evidence/trace.json}"; exit ;;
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
  collective-demo) voice collective.py demo ;;
  device-peer) shift; voice device.py peer "$@" ;;
  device-demo) shift; voice device.py demo "$@" ;;
  device-serve) shift; voice device.py serve "$@" ;;
  language-demo) shift; voice language.py demo "$@" ;;
  language-spell-demo) shift; voice language.py spell "$@" ;;
  events-demo) shift; voice event_audio.py "$@" ;;
  initiative-demo) shift; voice initiative_audio.py "$@" ;;
  curiosity-demo) shift; voice curious.py demo "$@" ;;
  adaptive-demo) shift; voice adaptive.py demo "$@" ;;
  trust-demo) shift; voice trust.py demo "$@" ;;
  revision-demo) shift; voice revision.py demo "$@" ;;
  forgetting-demo) shift; voice forgetting.py demo "$@" ;;
  skepticism-demo) shift; voice skepticism.py demo "$@" ;;
  uncertainty-demo) shift; voice uncertainty.py demo "$@" ;;
  recursive-demo) shift; voice recursive.py demo "$@" ;;
  structure-demo) shift; voice structure.py demo "$@" ;;
  discovery-demo) shift; voice discovery.py demo "$@" ;;
  invention-demo) shift; voice invention.py demo "$@" ;;
  verifier-demo) shift; voice verifier.py demo "$@" ;;
  humility-demo) shift; voice humility.py demo "$@" ;;
  verification-demo) shift; voice verification.py demo "$@" ;;
  intervention-demo) shift; voice intervention.py demo "$@" ;;
  shared-demo) shift; voice shared.py demo "$@" ;;
  calibration-demo) shift; voice calibration.py demo "$@" ;;
  investigation-demo) shift; voice investigation.py demo "$@" ;;
  curiosity-serve) shift; voice curious.py serve "$@" ;;
  events-panel) voice event_panel.py ;;
  evaluate) voice evaluate.py ;;
  *) voice server.py "$@" ;;
esac
