// Package e3 implements Ada 07 Track E Wave 3 (E3 · Protect audio deadlines):
// bounded per-lane browser scheduling, strict capture/cancel/audio-deadline priority,
// cancellable quantum-yielding planning, deferred low-value UI/eager renders under load,
// separate Safari AudioWorklet and ScriptProcessor benchmarks, and a clean scheduler
// interface for E4.
package e3

import "github.com/WillBeebe/cogitamus/lab/ada/runtime/e3/internal/e3policy"

//go:generate sh -c "mkdir -p internal/e3policy && faric go -package e3policy policy.fari > internal/e3policy/policy_gen.go"

const maxPolicyCount = 1_000_000_000

// TaskLane identifies a scheduling lane inside the browser runtime.
type TaskLane string

const (
	LaneIdle        TaskLane = "idle"
	LaneCapture     TaskLane = "capture"
	LaneCancel      TaskLane = "cancel"
	LaneAudioRender TaskLane = "audio_render"
	LanePlan        TaskLane = "plan"
	LaneUI          TaskLane = "ui"
)

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return e3policy.SourceSHA256
}

// SelectNextTask evaluates the compiled Fari 4 select_next_task refrain.
// Strictly prioritizes capture, cancellation, and urgent audio render deadlines
// ahead of planning, and defers low-value UI/eager renders when loadHigh is true.
func SelectNextTask(captureReady, cancelReady, audioUrgent, planReady, uiReady, loadHigh bool) TaskLane {
	choice, err := e3policy.SelectNextTask(captureReady, cancelReady, audioUrgent, planReady, uiReady, loadHigh)
	if err != nil {
		return LaneIdle
	}
	switch choice {
	case e3policy.TaskChoiceCapture:
		return LaneCapture
	case e3policy.TaskChoiceCancel:
		return LaneCancel
	case e3policy.TaskChoiceAudioRender:
		return LaneAudioRender
	case e3policy.TaskChoicePlan:
		return LanePlan
	case e3policy.TaskChoiceUI:
		return LaneUI
	default:
		return LaneIdle
	}
}

// AdmitQueueItem evaluates the compiled Fari 4 admit_queue_item refrain.
// Enforces strict bounded queue capacity (queueCap > 0 && queueDepth < queueCap)
// and disables non-capture eager speculative generation under load. Negative or
// out-of-range counts fail closed.
func AdmitQueueItem(queueDepth, queueCap int, isCapture, underLoad, isEagerRender bool) bool {
	if queueDepth < 0 || queueCap < 0 || queueDepth > maxPolicyCount || queueCap > maxPolicyCount {
		return false
	}
	ok, err := e3policy.AdmitQueueItem(uint64(queueDepth), uint64(queueCap), isCapture, underLoad, isEagerRender)
	return err == nil && ok
}

// Pure Go reference implementations retained for exhaustive Go-vs-Fari parity tests.
func selectNextTaskRef(captureReady, cancelReady, audioUrgent, planReady, uiReady, loadHigh bool) TaskLane {
	switch {
	case captureReady:
		return LaneCapture
	case cancelReady:
		return LaneCancel
	case audioUrgent:
		return LaneAudioRender
	case planReady:
		return LanePlan
	case uiReady && !loadHigh:
		return LaneUI
	default:
		return LaneIdle
	}
}

func admitQueueItemRef(queueDepth, queueCap int, isCapture, underLoad, isEagerRender bool) bool {
	if queueDepth < 0 || queueCap < 0 || queueDepth > maxPolicyCount || queueCap > maxPolicyCount {
		return false
	}
	if queueCap <= 0 || queueDepth >= queueCap {
		return false
	}
	if !isCapture && underLoad && isEagerRender {
		return false
	}
	return true
}
