package e3

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	adaruntime "github.com/WillBeebe/cogitamus/lab/ada/runtime"
)

func TestPolicySourceSHA256AndGoVsFariParity(t *testing.T) {
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	wantSHA := hex.EncodeToString(sum[:])
	if got := PolicySourceSHA256(); got != wantSHA {
		t.Fatalf("PolicySourceSHA256 mismatch: got %q want %q (re-run go generate)", got, wantSHA)
	}

	// Exhaustive 2^6 = 64 boolean combinations for select_next_task.
	bools := []bool{false, true}
	for _, capReady := range bools {
		for _, cancelReady := range bools {
			for _, audioUrgent := range bools {
				for _, planReady := range bools {
					for _, uiReady := range bools {
						for _, loadHigh := range bools {
							got := SelectNextTask(capReady, cancelReady, audioUrgent, planReady, uiReady, loadHigh)
							want := selectNextTaskRef(capReady, cancelReady, audioUrgent, planReady, uiReady, loadHigh)
							if got != want {
								t.Fatalf("SelectNextTask(%t,%t,%t,%t,%t,%t)=%s want %s",
									capReady, cancelReady, audioUrgent, planReady, uiReady, loadHigh, got, want)
							}
						}
					}
				}
			}
		}
	}

	// Verify explicit priority ordering & high-load UI deferral.
	if got := SelectNextTask(true, true, true, true, true, true); got != LaneCapture {
		t.Fatalf("expected Capture highest priority, got %s", got)
	}
	if got := SelectNextTask(false, true, true, true, true, true); got != LaneCancel {
		t.Fatalf("expected Cancel ahead of AudioRender/Plan/UI, got %s", got)
	}
	if got := SelectNextTask(false, false, true, true, true, true); got != LaneAudioRender {
		t.Fatalf("expected AudioRender ahead of Plan/UI, got %s", got)
	}
	if got := SelectNextTask(false, false, false, true, true, true); got != LanePlan {
		t.Fatalf("expected Plan ahead of UI, got %s", got)
	}
	if got := SelectNextTask(false, false, false, false, true, true); got != LaneIdle {
		t.Fatalf("expected UI deferred (Idle) under high load, got %s", got)
	}
	if got := SelectNextTask(false, false, false, false, true, false); got != LaneUI {
		t.Fatalf("expected UI scheduled when load_high=false, got %s", got)
	}

	// Broad parity sweep for admit_queue_item including boundary & fail-closed out-of-range inputs.
	depths := []int{-1, 0, 1, 3, 4, 15, 16, maxPolicyCount, maxPolicyCount + 1}
	caps := []int{-1, 0, 1, 4, 16, maxPolicyCount, maxPolicyCount + 1}
	for _, d := range depths {
		for _, c := range caps {
			for _, isCap := range bools {
				for _, underLoad := range bools {
					for _, isEager := range bools {
						got := AdmitQueueItem(d, c, isCap, underLoad, isEager)
						want := admitQueueItemRef(d, c, isCap, underLoad, isEager)
						if got != want {
							t.Fatalf("AdmitQueueItem(depth=%d,cap=%d,capLane=%t,load=%t,eager=%t)=%t want %t",
								d, c, isCap, underLoad, isEager, got, want)
						}
					}
				}
			}
		}
	}
}

func TestExactRenderQuantumCalculations(t *testing.T) {
	cases := []struct {
		name     string
		prof     AudioBackendProfile
		wantRate int
		wantFrm  int
		wantMS   float64
	}{
		{"worklet_48k_128", SafariWorklet48kProfile(), 48000, 128, 128.0 / 48000.0 * 1000.0},
		{"worklet_44k1_128", SafariWorklet44k1Profile(), 44100, 128, 128.0 / 44100.0 * 1000.0},
		{"scriptproc_48k_2048", SafariScriptProcessor48kProfile(), 48000, 2048, 2048.0 / 48000.0 * 1000.0},
		{"scriptproc_44k1_4096", SafariScriptProcessor44k1Profile(), 44100, 4096, 4096.0 / 44100.0 * 1000.0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.prof.SampleRateHz != tc.wantRate || tc.prof.FramesPerQuantum != tc.wantFrm {
				t.Fatalf("profile mismatch: got %d/%d want %d/%d",
					tc.prof.SampleRateHz, tc.prof.FramesPerQuantum, tc.wantRate, tc.wantFrm)
			}
			gotMS, err := RenderQuantumMS(tc.wantRate, tc.wantFrm)
			if err != nil {
				t.Fatalf("RenderQuantumMS error: %v", err)
			}
			if math.Abs(gotMS-tc.wantMS) > 1e-9 {
				t.Fatalf("RenderQuantumMS(%d,%d)=%.6f want %.6f", tc.wantRate, tc.wantFrm, gotMS, tc.wantMS)
			}
			if math.Abs(tc.prof.RenderQuantumMS-tc.wantMS) > 1e-9 {
				t.Fatalf("profile RenderQuantumMS=%.6f want %.6f", tc.prof.RenderQuantumMS, tc.wantMS)
			}
			if err := ValidateBackendProfile(tc.prof); err != nil {
				t.Fatalf("ValidateBackendProfile: %v", err)
			}
		})
	}

	if _, err := RenderQuantumMS(0, 128); err == nil {
		t.Fatal("expected error for 0 sample rate")
	}
	if _, err := RenderQuantumMS(48000, 0); err == nil {
		t.Fatal("expected error for 0 frames")
	}
	if _, err := RenderQuantumMS(-48000, 128); err == nil {
		t.Fatal("expected error for negative sample rate")
	}
}

func TestBoundedQueuesEagerAllowedAndFallbackParity(t *testing.T) {
	worklet := SafariWorklet48kProfile()
	caps := LaneCaps{Capture: 4, Cancel: 2, AudioRender: 2, Plan: 2, UI: 2}

	bnd := NewBrowserScheduler(ModeBoundedPriority, worklet, caps)
	fb := FallbackCappedScheduler(worklet)
	leg := NewBrowserScheduler(ModeLegacyWorker, worklet, caps)

	// Idle: eager generation allowed across all modes when queues have headroom.
	for _, s := range []BrowserScheduler{bnd, fb, leg} {
		s.SetLoad(LoadIdle)
		if !s.EagerAllowed() {
			t.Fatalf("mode %s should allow eager generation while idle", s.Mode())
		}
	}

	// Under animation & CPU load: bounded_priority and fallback_capped MUST disable eager generation.
	for _, load := range []LoadLevel{LoadAnimation, LoadCPULoad} {
		bnd.SetLoad(load)
		fb.SetLoad(load)
		leg.SetLoad(load)
		if bnd.EagerAllowed() {
			t.Fatalf("bounded_priority allowed eager under %s", load)
		}
		if fb.EagerAllowed() {
			t.Fatalf("fallback_capped allowed eager under %s", load)
		}
		if !leg.EagerAllowed() {
			t.Fatalf("legacy_worker control expected eager allowed under %s", load)
		}

		eager := WorkItem{ID: "e1", TurnID: "t1", Lane: LanePlan, IsEagerRender: true, WorkMS: 6.0, PayloadBytes: 2048}
		if ok, reason := bnd.Submit(eager); ok || reason != "eager_disabled_under_load" {
			t.Fatalf("bounded_priority eager submit under %s: ok=%t reason=%q", load, ok, reason)
		}
		if ok, reason := fb.Submit(eager); ok || reason != "eager_disabled_under_load" {
			t.Fatalf("fallback_capped eager submit under %s: ok=%t reason=%q", load, ok, reason)
		}
	}

	// Verify strict bounded queue cap enforcement on bounded_priority.
	bnd.Reset()
	bnd.SetLoad(LoadIdle)
	for i := 0; i < caps.Plan; i++ {
		ok, _ := bnd.Submit(WorkItem{ID: "p", TurnID: "t1", Lane: LanePlan, WorkMS: 2.0, PayloadBytes: 512})
		if !ok {
			t.Fatalf("expected plan item %d admitted under cap %d", i, caps.Plan)
		}
	}
	if ok, _ := bnd.Submit(WorkItem{ID: "p_over", TurnID: "t1", Lane: LanePlan, WorkMS: 2.0, PayloadBytes: 512}); ok {
		t.Fatal("expected plan item exceeding cap to be rejected")
	}
	snap := bnd.Snapshot()
	if snap.PeakQueueDepths[LanePlan] > caps.Plan {
		t.Fatalf("peak plan depth %d exceeded cap %d", snap.PeakQueueDepths[LanePlan], caps.Plan)
	}

	// Concurrent -race safety smoke test on BrowserScheduler interface for E4.
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if i%2 == 0 {
					bnd.SetLoad(LoadCPULoad)
				} else {
					bnd.SetLoad(LoadIdle)
				}
				_ = bnd.EagerAllowed()
				bnd.Submit(WorkItem{ID: "c", TurnID: "t_race", Lane: LaneCapture, WorkMS: 0.15, PayloadBytes: 512})
				bnd.Step(float64(i)*2.667, 1.0)
				_ = bnd.Snapshot()
			}
		}(g)
	}
	wg.Wait()
}

func TestLongParagraphAndMidTurnCancelStress(t *testing.T) {
	turns, err := BuildE3TurnCorpus(42)
	if err != nil {
		t.Fatalf("BuildE3TurnCorpus: %v", err)
	}

	var longCPU, cancelCPU TurnSpec
	for _, tr := range turns {
		if tr.Load == LoadCPULoad && tr.Shape == TurnLongParagraph {
			longCPU = tr
		}
		if tr.Load == LoadCPULoad && tr.Shape == TurnMidTurnCancel {
			cancelCPU = tr
		}
	}
	if longCPU.TurnID == "" || cancelCPU.TurnID == "" {
		t.Fatal("missing long_paragraph or mid_turn_cancel turn under cpu_load")
	}

	for _, prof := range []AudioBackendProfile{SafariWorklet48kProfile(), SafariScriptProcessor48kProfile()} {
		t.Run("long_paragraph_"+prof.Name, func(t *testing.T) {
			leg := SimulateTurn(ModeLegacyWorker, prof, longCPU, 42)
			bnd := SimulateTurn(ModeBoundedPriority, prof, longCPU, 42)
			fb := SimulateTurn(ModeFallbackCapped, prof, longCPU, 42)

			if bnd.DroppedCaptureFrames != 0 {
				t.Fatalf("%s long paragraph dropped capture frames=%d (want 0)", prof.Name, bnd.DroppedCaptureFrames)
			}
			if bnd.AudioGaps != 0 || bnd.ActualAudioDeadlineMisses != 0 {
				t.Fatalf("%s long paragraph audio gaps=%d actual_audio_misses=%d (want 0)",
					prof.Name, bnd.AudioGaps, bnd.ActualAudioDeadlineMisses)
			}
			if bnd.P95LatenessMS >= leg.P95LatenessMS {
				t.Fatalf("%s long paragraph bounded p95 %.3f ms not lower than legacy %.3f ms",
					prof.Name, bnd.P95LatenessMS, leg.P95LatenessMS)
			}
			if bnd.PeakMemoryBytes >= leg.PeakMemoryBytes {
				t.Fatalf("%s long paragraph bounded peak RAM %d B not lower than legacy %d B",
					prof.Name, bnd.PeakMemoryBytes, leg.PeakMemoryBytes)
			}
			if fb.RejectedEagerTasks == 0 {
				t.Fatalf("%s fallback_capped did not disable eager renders under cpu_load", prof.Name)
			}
			t.Logf("%s long_paragraph: legacy(drops=%d gaps=%d p95=%.2fms ram=%dB) vs bounded(drops=%d gaps=%d actual_audio_miss=%d plan11ms_miss=%d p95=%.2fms ram=%dB) vs fallback(drops=%d gaps=%d p95=%.2fms)",
				prof.Name,
				leg.DroppedCaptureFrames, leg.AudioGaps, leg.P95LatenessMS, leg.PeakMemoryBytes,
				bnd.DroppedCaptureFrames, bnd.AudioGaps, bnd.ActualAudioDeadlineMisses, bnd.PlannerBudgetMisses11MS, bnd.P95LatenessMS, bnd.PeakMemoryBytes,
				fb.DroppedCaptureFrames, fb.AudioGaps, fb.P95LatenessMS,
			)
		})

		t.Run("mid_turn_cancel_"+prof.Name, func(t *testing.T) {
			leg := SimulateTurn(ModeLegacyWorker, prof, cancelCPU, 42)
			bnd := SimulateTurn(ModeBoundedPriority, prof, cancelCPU, 42)

			if !bnd.HasCancel {
				t.Fatalf("%s bounded_priority did not execute mid-turn cancel", prof.Name)
			}
			if bnd.DroppedCaptureFrames != 0 || bnd.AudioGaps != 0 {
				t.Fatalf("%s cancel stress had drops=%d gaps=%d (want 0)", prof.Name, bnd.DroppedCaptureFrames, bnd.AudioGaps)
			}
			if leg.HasCancel && bnd.CancelResponsivenessMS >= leg.CancelResponsivenessMS {
				t.Fatalf("%s bounded cancel %.3f ms not faster than legacy %.3f ms",
					prof.Name, bnd.CancelResponsivenessMS, leg.CancelResponsivenessMS)
			}
			t.Logf("%s mid_turn_cancel: legacy_cancel=%.2fms vs bounded_cancel=%.2fms (cancelled_plans=%d)",
				prof.Name, leg.CancelResponsivenessMS, bnd.CancelResponsivenessMS, bnd.CancelledPlanTasks)
		})
	}
}

func TestRunE3SeparateBackendsGatesAndRedaction(t *testing.T) {
	const seed int64 = 20260303
	res, art, err := RunE3(seed, "test-rev-e3")
	if err != nil {
		t.Fatalf("RunE3: %v", err)
	}

	// Verify determinism across repeated runs with identical seed.
	res2, _, err := RunE3(seed, "test-rev-e3")
	if err != nil {
		t.Fatalf("RunE3 second run: %v", err)
	}
	if res.AudioWorklet.Gate.P95LatenessReductionPct != res2.AudioWorklet.Gate.P95LatenessReductionPct ||
		res.ScriptProcessor.Gate.P95LatenessReductionPct != res2.ScriptProcessor.Gate.P95LatenessReductionPct ||
		res.AudioWorklet.BoundedPriority.PeakMemoryBytes != res2.AudioWorklet.BoundedPriority.PeakMemoryBytes {
		t.Fatal("RunE3 is not deterministic across identical seeds")
	}

	// Verify 30 turns & E2 + D2 payload consumption.
	if res.TurnCount != 30 {
		t.Fatalf("TurnCount=%d want 30", res.TurnCount)
	}
	if res.PayloadSizing.E2Mode != adaruntime.ModeVerifiedPrefixTail || res.PayloadSizing.E2SampleTransferTotalBytes <= 0 {
		t.Fatalf("unexpected E2 payload sizing: %+v", res.PayloadSizing)
	}
	if res.PayloadSizing.D2ParagraphMixedBytes <= 0 || res.PayloadSizing.D2ParagraphMillionBytes <= res.PayloadSizing.D2ParagraphMixedBytes {
		t.Fatalf("unexpected D2 payload sizing: mixed=%d million=%d",
			res.PayloadSizing.D2ParagraphMixedBytes, res.PayloadSizing.D2ParagraphMillionBytes)
	}

	// Verify BOTH Safari AudioWorklet AND ScriptProcessor fallback separately.
	for _, bench := range []BackendBenchmark{res.AudioWorklet, res.ScriptProcessor} {
		if bench.BoundedPriority.TurnCount != 30 || bench.LegacyWorker.TurnCount != 30 || bench.FallbackCapped.TurnCount != 30 {
			t.Fatalf("%s expected 30 turns per mode", bench.BackendKind)
		}
		if bench.BoundedPriority.DroppedCaptureFrames != 0 {
			t.Fatalf("%s bounded_priority dropped capture frames=%d want 0", bench.BackendKind, bench.BoundedPriority.DroppedCaptureFrames)
		}
		if bench.BoundedPriority.AudioGaps != 0 {
			t.Fatalf("%s bounded_priority audio gaps=%d want 0", bench.BackendKind, bench.BoundedPriority.AudioGaps)
		}
		if bench.BoundedPriority.ActualAudioDeadlineMisses != 0 {
			t.Fatalf("%s bounded_priority actual audio deadline misses=%d want 0", bench.BackendKind, bench.BoundedPriority.ActualAudioDeadlineMisses)
		}
		if bench.Gate.P95LatenessReductionPct < E3MinP95LatenessReductionPct {
			t.Fatalf("%s p95 lateness reduction %.1f%% < %.1f%%", bench.BackendKind, bench.Gate.P95LatenessReductionPct, E3MinP95LatenessReductionPct)
		}
		if !bench.BoundedPriority.AllQueuesWithinCaps {
			t.Fatalf("%s bounded_priority exceeded queue caps: %+v", bench.BackendKind, bench.BoundedPriority.PeakQueueDepths)
		}
		if !bench.Gate.Passed {
			t.Fatalf("%s gate failed: %+v", bench.BackendKind, bench.Gate)
		}
		// Verify legacy worker actually experienced real contention so the comparison is non-trivial.
		if bench.LegacyWorker.AudioGaps == 0 {
			t.Fatalf("%s legacy_worker had 0 audio gaps; workload may be too weak to test deadline protection", bench.BackendKind)
		}
		// Verify fallback disables eager generation under load and bounds queues.
		if bench.FallbackCapped.RejectedEagerTasks == 0 {
			t.Fatalf("%s fallback_capped rejected 0 eager tasks", bench.BackendKind)
		}
	}

	// Verify combined E3 gate & honest pending real Safari browser device check.
	if !res.Gate.Passed || res.Gate.Decision != replay.DecisionAdvance {
		t.Fatalf("expected E3 simulation gate advance, got passed=%t decision=%s reasons=%v",
			res.Gate.Passed, res.Gate.Decision, res.Gate.Reasons)
	}
	if res.Gate.SafariDeviceCheckStatus != "pending" {
		t.Fatalf("expected SafariDeviceCheckStatus=pending, got %q", res.Gate.SafariDeviceCheckStatus)
	}
	foundPending := false
	for _, p := range art.Summary.PendingChecks {
		if strings.Contains(strings.ToLower(p), "safari") && strings.Contains(strings.ToLower(p), "pending") {
			foundPending = true
			break
		}
	}
	if !foundPending {
		t.Fatalf("art.Summary.PendingChecks missing honest pending Safari device check: %v", art.Summary.PendingChecks)
	}

	// Verify artifact write/read round-trip and redaction compliance.
	dir := filepath.Join(t.TempDir(), "results", "E3", art.Manifest.RunID)
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}
	if len(loaded.Rows) != 180 {
		t.Fatalf("expected 180 TrialRows (30 turns x 2 backends x 3 modes), got %d", len(loaded.Rows))
	}
	for _, fname := range []string{"manifest.json", "rows.jsonl", "summary.json", "report.md"} {
		b, err := os.ReadFile(filepath.Join(dir, fname))
		if err != nil {
			t.Fatalf("read %s: %v", fname, err)
		}
		if err := replay.ValidateRedactedText(fname, string(b)); err != nil {
			t.Fatalf("redaction check failed on %s: %v", fname, err)
		}
		if strings.Contains(strings.ToLower(string(b)), "/home/") {
			t.Fatalf("%s leaked home path", fname)
		}
	}

	t.Logf("E3 SUMMARY: decision=%s safari_device_check=%s", res.Gate.Decision, res.Gate.SafariDeviceCheckStatus)
	t.Logf("  AudioWorklet (128@48k=2.667ms, 128@44.1k=2.902ms):")
	t.Logf("    legacy:   drops=%d gaps=%d audio_miss=%d plan11_miss=%d load_p95=%.3fms cancel_p50=%.3fms peak_ram=%dB",
		res.AudioWorklet.LegacyWorker.DroppedCaptureFrames, res.AudioWorklet.LegacyWorker.AudioGaps,
		res.AudioWorklet.LegacyWorker.ActualAudioDeadlineMisses, res.AudioWorklet.LegacyWorker.PlannerBudgetMisses11MS,
		res.AudioWorklet.LegacyWorker.UnderLoadP95LatenessMS, res.AudioWorklet.LegacyWorker.CancelP50MS,
		res.AudioWorklet.LegacyWorker.PeakMemoryBytes)
	t.Logf("    bounded:  drops=%d gaps=%d audio_miss=%d plan11_miss=%d load_p95=%.3fms (-%.1f%%) cancel_p50=%.3fms peak_ram=%dB peaks=%v",
		res.AudioWorklet.BoundedPriority.DroppedCaptureFrames, res.AudioWorklet.BoundedPriority.AudioGaps,
		res.AudioWorklet.BoundedPriority.ActualAudioDeadlineMisses, res.AudioWorklet.BoundedPriority.PlannerBudgetMisses11MS,
		res.AudioWorklet.BoundedPriority.UnderLoadP95LatenessMS, res.AudioWorklet.Gate.P95LatenessReductionPct,
		res.AudioWorklet.BoundedPriority.CancelP50MS, res.AudioWorklet.BoundedPriority.PeakMemoryBytes,
		res.AudioWorklet.BoundedPriority.PeakQueueDepths)
	t.Logf("    fallback: drops=%d gaps=%d audio_miss=%d plan11_miss=%d load_p95=%.3fms cancel_p50=%.3fms peak_ram=%dB",
		res.AudioWorklet.FallbackCapped.DroppedCaptureFrames, res.AudioWorklet.FallbackCapped.AudioGaps,
		res.AudioWorklet.FallbackCapped.ActualAudioDeadlineMisses, res.AudioWorklet.FallbackCapped.PlannerBudgetMisses11MS,
		res.AudioWorklet.FallbackCapped.UnderLoadP95LatenessMS, res.AudioWorklet.FallbackCapped.CancelP50MS,
		res.AudioWorklet.FallbackCapped.PeakMemoryBytes)
	t.Logf("  ScriptProcessor (2048@48k=42.667ms, 4096@44.1k=92.880ms):")
	t.Logf("    legacy:   drops=%d gaps=%d audio_miss=%d plan11_miss=%d load_p95=%.3fms cancel_p50=%.3fms peak_ram=%dB",
		res.ScriptProcessor.LegacyWorker.DroppedCaptureFrames, res.ScriptProcessor.LegacyWorker.AudioGaps,
		res.ScriptProcessor.LegacyWorker.ActualAudioDeadlineMisses, res.ScriptProcessor.LegacyWorker.PlannerBudgetMisses11MS,
		res.ScriptProcessor.LegacyWorker.UnderLoadP95LatenessMS, res.ScriptProcessor.LegacyWorker.CancelP50MS,
		res.ScriptProcessor.LegacyWorker.PeakMemoryBytes)
	t.Logf("    bounded:  drops=%d gaps=%d audio_miss=%d plan11_miss=%d load_p95=%.3fms (-%.1f%%) cancel_p50=%.3fms peak_ram=%dB peaks=%v",
		res.ScriptProcessor.BoundedPriority.DroppedCaptureFrames, res.ScriptProcessor.BoundedPriority.AudioGaps,
		res.ScriptProcessor.BoundedPriority.ActualAudioDeadlineMisses, res.ScriptProcessor.BoundedPriority.PlannerBudgetMisses11MS,
		res.ScriptProcessor.BoundedPriority.UnderLoadP95LatenessMS, res.ScriptProcessor.Gate.P95LatenessReductionPct,
		res.ScriptProcessor.BoundedPriority.CancelP50MS, res.ScriptProcessor.BoundedPriority.PeakMemoryBytes,
		res.ScriptProcessor.BoundedPriority.PeakQueueDepths)
	t.Logf("    fallback: drops=%d gaps=%d audio_miss=%d plan11_miss=%d load_p95=%.3fms cancel_p50=%.3fms peak_ram=%dB",
		res.ScriptProcessor.FallbackCapped.DroppedCaptureFrames, res.ScriptProcessor.FallbackCapped.AudioGaps,
		res.ScriptProcessor.FallbackCapped.ActualAudioDeadlineMisses, res.ScriptProcessor.FallbackCapped.PlannerBudgetMisses11MS,
		res.ScriptProcessor.FallbackCapped.UnderLoadP95LatenessMS, res.ScriptProcessor.FallbackCapped.CancelP50MS,
		res.ScriptProcessor.FallbackCapped.PeakMemoryBytes)
	t.Logf("  E2/D2 Payload Sizing: E2_bytes=%d (fallback=%d) D2_mixed=%dB vs D2_million=%dB (savings=%.1f%%)",
		res.PayloadSizing.E2SampleTransferTotalBytes, res.PayloadSizing.E2FallbackFullWAVBytes,
		res.PayloadSizing.D2ParagraphMixedBytes, res.PayloadSizing.D2ParagraphMillionBytes,
		res.PayloadSizing.D2ByteSavingsPct)
}
