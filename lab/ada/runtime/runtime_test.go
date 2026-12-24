package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

func TestPolicySHA256AndFariGoEquivalence(t *testing.T) {
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	gotHex := hex.EncodeToString(sum[:])
	if PolicySourceSHA256() != gotHex {
		t.Fatalf("policy.fari SHA-256 mismatch: generated=%s actual=%s (run go generate)", PolicySourceSHA256(), gotHex)
	}

	// Exhaustive corpus for admit_speculative_job including negative & out-of-range fail-closed values.
	counts := []int{-1, 0, 1, 2, maxPolicyCount, maxPolicyCount + 1}
	bools := []bool{false, true}
	checkedAdmit := 0
	for _, spec := range bools {
		for _, finalWait := range bools {
			for _, qd := range counts {
				for _, ql := range counts {
					for _, unc := range bools {
						for _, recl := range bools {
							for _, busy := range bools {
								got := AdmitSpeculativeJob(spec, finalWait, qd, ql, unc, recl, busy)
								want := admitSpeculativeJobRef(spec, finalWait, qd, ql, unc, recl, busy)
								if got != want {
									t.Fatalf("AdmitSpeculativeJob(%v,%v,%d,%d,%v,%v,%v) = %v, want %v",
										spec, finalWait, qd, ql, unc, recl, busy, got, want)
								}
								checkedAdmit++
							}
						}
					}
				}
			}
		}
	}
	if checkedAdmit == 0 {
		t.Fatal("no admit_speculative_job fixtures checked")
	}

	// Exhaustive corpus for should_skip_preview.
	for _, fw := range bools {
		for _, unc := range bools {
			for _, recl := range bools {
				if got, want := ShouldSkipPreview(fw, unc, recl), shouldSkipPreviewRef(fw, unc, recl); got != want {
					t.Fatalf("ShouldSkipPreview(%v,%v,%v) = %v, want %v", fw, unc, recl, got, want)
				}
			}
		}
	}

	// Exhaustive corpus for decide_audio_reuse including negative & out-of-range fail-closed values.
	for _, pm := range bools {
		for _, wm := range bools {
			for _, miss := range counts {
				for _, trunc := range counts {
					for _, ctxOK := range bools {
						for _, wavOK := range bools {
							got := DecideAudioReuse(pm, wm, miss, trunc, ctxOK, wavOK)
							want := decideAudioReuseRef(pm, wm, miss, trunc, ctxOK, wavOK)
							if got != want {
								t.Fatalf("DecideAudioReuse(%v,%v,%d,%d,%v,%v) = %v, want %v",
									pm, wm, miss, trunc, ctxOK, wavOK, got, want)
							}
						}
					}
				}
			}
		}
	}

	// Exhaustive corpus for should_request_full_wav_once.
	for _, reuse := range bools {
		for _, already := range bools {
			if got, want := ShouldRequestFullWAVOnce(reuse, already), shouldRequestFullWAVOnceRef(reuse, already); got != want {
				t.Fatalf("ShouldRequestFullWAVOnce(%v,%v) = %v, want %v", reuse, already, got, want)
			}
		}
	}
}

func TestRunE1(t *testing.T) {
	const seed = int64(20260701)
	res, art, err := RunE1(seed, "test-rev-e1")
	if err != nil {
		t.Fatalf("RunE1 failed: %v", err)
	}

	if res.RaceCount != E1RaceCount {
		t.Fatalf("expected %d races, got %d", E1RaceCount, res.RaceCount)
	}
	if res.PairedScenarioCount != E1PairedScenarioCount {
		t.Fatalf("expected %d paired scenarios, got %d", E1PairedScenarioCount, res.PairedScenarioCount)
	}
	if res.Bounded.StrandedJobs != 0 || res.Immediate.StrandedJobs != 0 {
		t.Fatalf("stranded jobs must be 0: bounded=%d immediate=%d", res.Bounded.StrandedJobs, res.Immediate.StrandedJobs)
	}
	if res.Bounded.CrossTurnReplies != 0 || res.Immediate.CrossTurnReplies != 0 {
		t.Fatalf("cross-turn replies must be 0: bounded=%d immediate=%d", res.Bounded.CrossTurnReplies, res.Immediate.CrossTurnReplies)
	}
	if res.Bounded.ExtraWrites != 0 || res.Immediate.ExtraWrites != 0 {
		t.Fatalf("extra writes must be 0: bounded=%d immediate=%d", res.Bounded.ExtraWrites, res.Immediate.ExtraWrites)
	}
	if res.Bounded.WorstAddedFinalQueueWaitMS >= E1MaxWorstAddedFinalQueueWaitMS {
		t.Fatalf("worst added final queue wait %.1f ms >= %.1f ms", res.Bounded.WorstAddedFinalQueueWaitMS, E1MaxWorstAddedFinalQueueWaitMS)
	}
	if res.Gate.DiscardedBusyReductionPct < E1MinDiscardedBusyReductionPct {
		t.Fatalf("median discarded busy reduction %.1f%% < %.1f%% (imm=%.1f ms bnd=%.1f ms)",
			res.Gate.DiscardedBusyReductionPct, E1MinDiscardedBusyReductionPct,
			res.Immediate.MedianDiscardedBusyMS, res.Bounded.MedianDiscardedBusyMS)
	}
	if !res.Gate.Passed || res.Gate.Decision != replay.DecisionAdvance {
		t.Fatalf("expected E1 deterministic gate to pass: %+v", res.Gate)
	}
	if !res.Gate.LiveEloraCheckPending || len(art.Summary.PendingChecks) == 0 {
		t.Fatalf("expected live Elora 12-pair check to be honestly marked pending")
	}

	// Verify real reclamation, slot reuse, cancellation, and backpressure events exist in timeline.
	eventCounts := make(map[string]int)
	for _, ev := range res.Timeline {
		eventCounts[ev.Event]++
	}
	for _, required := range []string{"reclamation_start", "reclamation_complete", "slot_reuse", "cancel_requested", "history_write"} {
		if eventCounts[required] == 0 {
			t.Fatalf("expected timeline to contain %q events, counts=%v", required, eventCounts)
		}
	}
	if res.Bounded.DeniedBackpressure+res.Bounded.SkippedFallback == 0 {
		t.Fatalf("expected bounded policy to exercise backpressure or fallback denials")
	}

	// Verify artifact redaction & disk round-trip.
	outDir := filepath.Join(t.TempDir(), "E1", art.Manifest.RunID)
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir E1: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir E1: %v", err)
	}
	if len(loaded.Rows) != (E1RaceCount+E1PairedScenarioCount)*2 {
		t.Fatalf("expected %d rows, got %d", (E1RaceCount+E1PairedScenarioCount)*2, len(loaded.Rows))
	}

	// Verify determinism on repeated seeded run.
	res2, _, err := RunE1(seed, "test-rev-e1")
	if err != nil {
		t.Fatalf("second RunE1 failed: %v", err)
	}
	if res.Bounded.WorstAddedFinalQueueWaitMS != res2.Bounded.WorstAddedFinalQueueWaitMS ||
		res.Bounded.MedianDiscardedBusyMS != res2.Bounded.MedianDiscardedBusyMS ||
		res.Immediate.MedianDiscardedBusyMS != res2.Immediate.MedianDiscardedBusyMS {
		t.Fatalf("RunE1 is non-deterministic: run1=%+v run2=%+v", res.Bounded, res2.Bounded)
	}

	t.Logf("E1 measurements: imm_worst_wait=%.1fms bnd_worst_wait=%.1fms imm_p50_wait=%.1fms bnd_p50_wait=%.1fms imm_p95_wait=%.1fms bnd_p95_wait=%.1fms imm_med_discard=%.1fms bnd_med_discard=%.1fms reduction=%.1f%% reuse=%d cancel=%d reclaim=%d peak_ram=%dB",
		res.Immediate.WorstAddedFinalQueueWaitMS, res.Bounded.WorstAddedFinalQueueWaitMS,
		res.Immediate.QueueWaitP50MS, res.Bounded.QueueWaitP50MS,
		res.Immediate.QueueWaitP95MS, res.Bounded.QueueWaitP95MS,
		res.Immediate.MedianDiscardedBusyMS, res.Bounded.MedianDiscardedBusyMS,
		res.Gate.DiscardedBusyReductionPct, res.Bounded.SlotReuseEvents, res.Bounded.CanceledJobs,
		res.Bounded.ReclamationEvents, res.Bounded.PeakRAMBytes)
}

func TestE1SkipPreviewFallbackAndBackpressure(t *testing.T) {
	limits := DefaultStageBackpressureLimits()
	_, paired := buildE1Scenarios(42)

	for _, sc := range paired {
		out := runE1Trial(sc, PolicySkipPreviewFallback, limits, "AB")
		if out.StrandedJobs != 0 || out.CrossTurnReplies != 0 || out.ExtraWrites != 0 {
			t.Fatalf("fallback safety violation on %s: %+v", sc.ID, out)
		}
		if out.FinalQueueWaitMS != 0 {
			t.Fatalf("fallback expected 0 ms added final queue wait on %s, got %.1f", sc.ID, out.FinalQueueWaitMS)
		}
		if out.DiscardedASRMS != 0 || out.DiscardedLLMMS != 0 {
			t.Fatalf("fallback expected 0 ms discarded busy on %s, got asr=%.1f llm=%.1f", sc.ID, out.DiscardedASRMS, out.DiscardedLLMMS)
		}
		if out.SkippedFallback == 0 {
			t.Fatalf("fallback expected skipped_fallback > 0 on %s", sc.ID)
		}
	}

	// Verify uncertain capacity causes PolicyBoundedFinalPriority to skip preview cleanly.
	uncertain := e1Scenario{
		ID:              "uncertain_slot_test",
		Cluster:         "uncertain",
		Stage:           StageBackpressure,
		UploadMS:        30,
		WhisperMS:       120,
		QwenTTFTMS:      140,
		QwenInterTokMS:  15,
		QwenCancelLagMS: 45,
		Preview1AtMS:    0,
		FinalAtMS:       60,
		SlotUncertain:   true,
	}
	out := runE1Trial(uncertain, PolicyBoundedFinalPriority, limits, "AB")
	if out.SkippedFallback == 0 || out.FinalQueueWaitMS != 0 || out.DiscardedASRMS != 0 || out.DiscardedLLMMS != 0 {
		t.Fatalf("expected uncertain capacity to skip preview cleanly: %+v", out)
	}
}

func TestE2IncrementalSincByteForByte(t *testing.T) {
	rates := []int{16000, 44100, 48000}
	durations := []int{850, 1750, 3600, 6800}
	splitPcts := []int{25, 50, 75, 83, 95, 100}

	for _, rate := range rates {
		for _, durMS := range durations {
			full := synthesizeDeterministicClip("sinc-test-"+string(rune(rate/100))+"-"+string(rune(durMS)), rate, durMS)
			canonicalWAV, err := capture.BuildCanonicalWAV(full, rate)
			if err != nil {
				t.Fatalf("BuildCanonicalWAV(%d,%d): %v", rate, durMS, err)
			}

			for _, pct := range splitPcts {
				split := (len(full) * pct) / 100
				previewSrc := full[:split]
				tailSrc := full[split:]

				prevPCM, ctx, err := IncrementalSincPreview(previewSrc, rate)
				if err != nil {
					t.Fatalf("IncrementalSincPreview(rate=%d dur=%d split=%d%%): %v", rate, durMS, pct, err)
				}

				var reconstructed []byte
				if pct == 100 {
					reconstructed, err = wrapCanonicalWAV(prevPCM)
				} else {
					tailPCM, totalOut, err2 := IncrementalSincTail(ctx, tailSrc)
					if err2 != nil {
						t.Fatalf("IncrementalSincTail(rate=%d dur=%d split=%d%%): %v", rate, durMS, pct, err2)
					}
					combined := make([]byte, ctx.SafePrefixOutLen*2+len(tailPCM))
					copy(combined, prevPCM[:ctx.SafePrefixOutLen*2])
					copy(combined[ctx.SafePrefixOutLen*2:], tailPCM)
					if len(combined) != totalOut*2 {
						t.Fatalf("length mismatch: combined=%d want=%d", len(combined), totalOut*2)
					}
					reconstructed, err = wrapCanonicalWAV(combined)
				}
				if err != nil {
					t.Fatalf("wrapCanonicalWAV: %v", err)
				}
				if !capture.EqualPCM16WAV(reconstructed, canonicalWAV) {
					t.Fatalf("byte-for-byte mismatch for rate=%d dur=%dms split=%d%% (len got=%d want=%d)",
						rate, durMS, pct, len(reconstructed), len(canonicalWAV))
				}
			}
		}
	}
}

func TestE2FaultRecoveryAndSingleFullWAVFallback(t *testing.T) {
	full := synthesizeDeterministicClip("fault-test-44k", 44100, 4200)
	preview := full[:len(full)*80/100]
	canonical, err := capture.BuildCanonicalWAV(full, 44100)
	if err != nil {
		t.Fatalf("BuildCanonicalWAV: %v", err)
	}
	wan := DefaultE2NetworkProfiles()[1]

	// 1. Reorder + Duplicate + Drop + Truncate recoverable faults on verified_prefix_tail.
	tr := NewAudioTransport(ModeVerifiedPrefixTail)
	faultCases := []struct {
		name   string
		faults FaultProfile
	}{
		{"reorder", FaultProfile{ReorderPackets: true, DropSeqIndex: -1, DuplicateSeqIndex: -1, TruncateSeqIndex: -1}},
		{"duplicate", FaultProfile{DropSeqIndex: -1, DuplicateSeqIndex: 0, TruncateSeqIndex: -1}},
		{"drop_and_retransmit", FaultProfile{DropSeqIndex: 1, DuplicateSeqIndex: -1, TruncateSeqIndex: -1}},
		{"truncate_and_retransmit", FaultProfile{DropSeqIndex: -1, DuplicateSeqIndex: -1, TruncateSeqIndex: 0}},
		{"combined_faults", FaultProfile{ReorderPackets: true, DropSeqIndex: 0, DuplicateSeqIndex: 1, TruncateSeqIndex: 2}},
	}
	for _, tc := range faultCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := tr.Transfer(AudioTransferRequest{
				SessionID:      "sess_fault",
				TurnID:         "turn_" + tc.name,
				Revision:       1,
				SrcSampleRate:  44100,
				PreviewSamples: preview,
				FinalSamples:   full,
				Network:        wan,
				Faults:         tc.faults,
			})
			if err != nil {
				t.Fatalf("Transfer(%s) failed: %v", tc.name, err)
			}
			if !res.Metrics.ByteForByteVerified || res.Metrics.UndetectedDiff {
				t.Fatalf("Transfer(%s) byte-for-byte check failed: %+v", tc.name, res.Metrics)
			}
			if !capture.EqualPCM16WAV(res.ReconstructedWAV, canonical) {
				t.Fatalf("Transfer(%s) reconstructed WAV != canonical", tc.name)
			}
			if !res.Metrics.ReuseApproved || res.Metrics.FullWAVFallbackCount != 0 {
				t.Fatalf("Transfer(%s) expected reuse recovery without full fallback: %+v", tc.name, res.Metrics)
			}
		})
	}

	// 2. Persistent prefix mismatch & corrupted resampling context -> exact SINGLE full-WAV fallback.
	fallbackCases := []struct {
		name   string
		faults FaultProfile
	}{
		{"persistent_prefix_mismatch", FaultProfile{DropSeqIndex: -1, DuplicateSeqIndex: -1, TruncateSeqIndex: -1, PersistentMismatch: true}},
		{"corrupt_resample_context", FaultProfile{DropSeqIndex: -1, DuplicateSeqIndex: -1, TruncateSeqIndex: -1, CorruptContext: true}},
	}
	for _, tc := range fallbackCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := tr.Transfer(AudioTransferRequest{
				SessionID:      "sess_fb",
				TurnID:         "turn_" + tc.name,
				Revision:       2,
				SrcSampleRate:  44100,
				PreviewSamples: preview,
				FinalSamples:   full,
				Network:        wan,
				Faults:         tc.faults,
			})
			if err != nil {
				t.Fatalf("Transfer(%s) failed: %v", tc.name, err)
			}
			if res.Metrics.ReuseApproved {
				t.Fatalf("Transfer(%s) must reject reuse", tc.name)
			}
			if res.Metrics.FullWAVFallbackCount != 1 {
				t.Fatalf("Transfer(%s) must request full final WAV exactly once, got %d", tc.name, res.Metrics.FullWAVFallbackCount)
			}
			if !res.Metrics.ByteForByteVerified || res.Metrics.UndetectedDiff || !capture.EqualPCM16WAV(res.ReconstructedWAV, canonical) {
				t.Fatalf("Transfer(%s) fallback WAV must match canonical byte-for-byte", tc.name)
			}
		})
	}

	// 3. Unrecovered truncated chunk directly into ReconstructFinal must be rejected by DecideAudioReuse.
	t.Run("unrecovered_truncation_rejected", func(t *testing.T) {
		local := NewAudioTransport(ModeVerifiedPrefixTail)
		pPkts, err := local.SendPreview("sess_ut", "turn_ut", 1, preview, 44100)
		if err != nil {
			t.Fatalf("SendPreview: %v", err)
		}
		fPkts, err := local.SendFinal("sess_ut", "turn_ut", 1, full, 44100)
		if err != nil {
			t.Fatalf("SendFinal: %v", err)
		}
		fPkts[0].Payload = fPkts[0].Payload[:len(fPkts[0].Payload)/2]
		_, m, err := local.ReconstructFinal(append(pPkts, fPkts...))
		if err == nil || m.ReuseApproved {
			t.Fatalf("expected unrecovered truncated chunk to be rejected: err=%v metrics=%+v", err, m)
		}
		if m.PacketsTruncated == 0 {
			t.Fatalf("expected PacketsTruncated > 0, got %+v", m)
		}
	})

	// 4. Explicit FullWAVFallback() interface check.
	fb := FullWAVFallback()
	if fb.Mode() != ModeFullWAV {
		t.Fatalf("FullWAVFallback().Mode() = %s, want %s", fb.Mode(), ModeFullWAV)
	}
	resFB, err := fb.Transfer(AudioTransferRequest{
		SessionID:      "sess_direct_fb",
		TurnID:         "turn_direct_fb",
		Revision:       1,
		SrcSampleRate:  44100,
		PreviewSamples: preview,
		FinalSamples:   full,
		Network:        wan,
		Faults:         NoFaults(),
	})
	if err != nil || !capture.EqualPCM16WAV(resFB.ReconstructedWAV, canonical) {
		t.Fatalf("FullWAVFallback transfer failed: err=%v exact=%v", err, resFB.Metrics.ByteForByteVerified)
	}
}

func TestRunE2(t *testing.T) {
	const seed = int64(20260702)
	res, art, err := RunE2(seed, "test-rev-e2")
	if err != nil {
		t.Fatalf("RunE2 failed: %v", err)
	}

	if res.ShortClipCount != E2ShortClipCount || res.LongClipCount != E2LongClipCount {
		t.Fatalf("expected 20 short + 20 long clips, got %d + %d", res.ShortClipCount, res.LongClipCount)
	}
	if len(res.ByteLedger) != (E2ShortClipCount+E2LongClipCount)*2 {
		t.Fatalf("expected 80 byte ledger entries, got %d", len(res.ByteLedger))
	}
	for _, entry := range res.ByteLedger {
		if !entry.ByteForByteOK {
			t.Fatalf("ledger entry %s/%s failed byte-for-byte check", entry.ClipID, entry.NetworkProfile)
		}
	}

	// Validate NexumAudioPacketV1 fixtures.
	if len(res.PacketFixtures) == 0 {
		t.Fatal("expected non-empty NexumAudioPacketV1 fixtures")
	}
	for i, pkt := range res.PacketFixtures {
		if err := pkt.Validate(); err != nil {
			t.Fatalf("PacketFixtures[%d] invalid: %v", i, err)
		}
	}

	// Check E2 advancement gates.
	if res.Gate.MedianStableBytesReductionPct < E2MinStableByteReductionPct {
		t.Fatalf("stable median byte reduction %.1f%% < %.1f%%", res.Gate.MedianStableBytesReductionPct, E2MinStableByteReductionPct)
	}
	if !res.Gate.ZeroUndetectedAudioDiffs {
		t.Fatalf("expected 0 undetected audio differences")
	}
	if !res.Gate.P95RegressionWithin25MS {
		t.Fatalf("p95 latency regression %.1f ms > %.1f ms", res.Gate.P95LatencyRegressionMS, E2MaxP95LatencyRegressionMS)
	}
	if !res.Gate.ExactSingleFullWAVFallback {
		t.Fatalf("expected exact single full-WAV fallback across all 100%%-miss trials")
	}
	if !res.Gate.Passed || res.Gate.Decision != replay.DecisionAdvance {
		t.Fatalf("expected E2 gate to pass: %+v", res.Gate)
	}

	// Verify 100%-miss report populated cleanly.
	if res.AllMiss.Transfers != 80 || res.AllMiss.ExactSingleFallbacks != 80 || res.AllMiss.UndetectedAudioDiffs != 0 {
		t.Fatalf("unexpected 100%%-miss report: %+v", res.AllMiss)
	}

	// Verify fault injection was exercised across the run.
	if res.PrefixTail.PacketsReordered == 0 || res.PrefixTail.PacketsDuplicated == 0 ||
		res.PrefixTail.PacketsLost == 0 || res.PrefixTail.PacketsTruncated == 0 {
		t.Fatalf("expected all 4 fault classes exercised: %+v", res.PrefixTail)
	}

	// Verify artifact redaction & disk round-trip.
	outDir := filepath.Join(t.TempDir(), "E2", art.Manifest.RunID)
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir E2: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir E2: %v", err)
	}
	if len(loaded.Rows) != 80*3 {
		t.Fatalf("expected 240 rows (80 transfers x 3 modes), got %d", len(loaded.Rows))
	}

	// Verify deterministic packet generation & transfer on repeated call.
	detClip := synthesizeDeterministicClip("e2-det-check", 44100, 1400)
	detReq := AudioTransferRequest{
		SessionID:      "sess_det",
		TurnID:         "turn_det",
		Revision:       1,
		SrcSampleRate:  44100,
		PreviewSamples: detClip[:len(detClip)*80/100],
		FinalSamples:   detClip,
		Network:        DefaultE2NetworkProfiles()[1],
		Faults:         FaultProfile{ReorderPackets: true, DropSeqIndex: 0, DuplicateSeqIndex: 1, TruncateSeqIndex: 0},
	}
	tr := NewAudioTransport(ModeVerifiedPrefixTail)
	d1, err := tr.Transfer(detReq)
	if err != nil {
		t.Fatalf("det Transfer 1: %v", err)
	}
	d2, err := tr.Transfer(detReq)
	if err != nil {
		t.Fatalf("det Transfer 2: %v", err)
	}
	if d1.Metrics != d2.Metrics || !capture.EqualPCM16WAV(d1.ReconstructedWAV, d2.ReconstructedWAV) {
		t.Fatalf("Transfer is non-deterministic: m1=%+v m2=%+v", d1.Metrics, d2.Metrics)
	}

	t.Logf("E2 measurements: stable_med_bytes full=%.0f seq=%.0f prefix_tail=%.0f (reduction=%.1f%%) | p95_lat full=%.1fms seq=%.1fms prefix_tail=%.1fms (delta=%.1fms) | 100%%-miss full=%dB prefix_tail=%dB overhead=%+.2f%% (%d/%d single fallbacks)",
		res.FullWAV.StableMedianTotalBytes, res.SequencedChunks.StableMedianTotalBytes, res.PrefixTail.StableMedianTotalBytes,
		res.Gate.MedianStableBytesReductionPct,
		res.FullWAV.FinalLatencyP95MS, res.SequencedChunks.FinalLatencyP95MS, res.PrefixTail.FinalLatencyP95MS,
		res.Gate.P95LatencyRegressionMS,
		res.AllMiss.FullWAVTotalBytes, res.AllMiss.PrefixTailTotalBytes, res.AllMiss.OverheadPctVsFullWAV,
		res.AllMiss.ExactSingleFallbacks, res.AllMiss.Transfers)
}
