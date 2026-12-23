package manifest_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/study/manifest"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

func makeCalibrationRows(split spec.WorldSplit, count int, surplusOvl, ovlGain, cleanGain float64, trials int, unsafePerRow int) []manifest.WorldPairedRow {
	meta, err := synth.SplitNamespace(split)
	if err != nil {
		panic(err)
	}
	rows := make([]manifest.WorldPairedRow, 0, count)
	sparseGraphs := manifest.SparseFourControlGraphs()
	for i := range count {
		stratum := "stratum-cam-a"
		if i%2 == 1 {
			stratum = "stratum-cam-b"
		}
		jitter := float64(i%5) - 2.0 // [-2..2]
		baseDmg := 40.0 + jitter
		singleton := 2.5

		var dmgPriv, dmgOvl, clnPriv, clnOvl [stats.MaskCount]float64
		for m := range stats.MaskCount {
			bitsSet := 0
			for b := range 4 {
				if m&(1<<b) != 0 {
					bitsSet++
				}
			}
			dmgPriv[m] = baseDmg + float64(bitsSet)*singleton
			dmgOvl[m] = dmgPriv[m]
			clnPriv[m] = 82.0 + 0.3*jitter + float64(bitsSet)*1.2
			clnOvl[m] = clnPriv[m]
		}
		dmgPriv[0b1111] += 3.0
		dmgOvl[0b1111] += 3.0 + ovlGain + 0.35*jitter
		// Adjust surplus on overlap by shifting singletons slightly if needed so S(ovl) == surplusOvl + jitter.
		curAdditive := dmgOvl[0]
		for b := range 4 {
			curAdditive += dmgOvl[1<<b] - dmgOvl[0]
		}
		targetJoint := curAdditive + surplusOvl + 0.35*jitter
		dmgOvl[0b1111] = targetJoint
		dmgPriv[0b1111] = targetJoint - (ovlGain + 0.25*jitter)

		clnPriv[0b1111] += 1.0
		clnOvl[0b1111] += 1.0 + cleanGain + 0.1*jitter

		sparseMap := make(map[string]float64, len(sparseGraphs))
		for idx, g := range sparseGraphs {
			score := dmgPriv[0b1111] + 0.5 + float64(g.EdgeCount)*0.3
			if idx == 0 {
				score = dmgPriv[0b1111] + 2.5 // strongest 1-edge sparse graph
			}
			if score > dmgOvl[0b1111]-1.0 {
				score = dmgOvl[0b1111] - 1.0
			}
			sparseMap[g.DesignID] = score
		}

		seed := meta.MinSeed + uint64(i) + 1
		worldID := fmt.Sprintf("w-%s-%04d", meta.Code, i)
		epID := fmt.Sprintf("ep-%s-%04d", meta.Code, i)

		rows = append(rows, manifest.WorldPairedRow{
			Schema:                manifest.WorldPairedRowSchema,
			WorldID:               worldID,
			FamilyID:              fmt.Sprintf("fam-%s-%04d", meta.Code, i),
			EpisodeID:             epID,
			Split:                 split,
			SceneFamily:           meta.SceneFamily,
			Stratum:               stratum,
			Weight:                1.0,
			WorldSeed:             seed,
			DamagedCellsEvaluated: 12,
			DamagedPrivate:        dmgPriv,
			DamagedOverlap:        dmgOvl,
			CleanPrivate:          clnPriv,
			CleanOverlap:          clnOvl,
			SparseCompetitorID:    sparseGraphs[0].DesignID,
			SparseCompetitorScore: sparseMap[sparseGraphs[0].DesignID],
			SparseFourControlScores: sparseMap,
			RepeatedReaderScore:   baseDmg + 4.0 + 0.2*jitter,
			RepeatedReaderCleanScore: 79.0 + 0.3*jitter,
			SimpleCompetitors: map[string]manifest.SimpleCompetitorMetrics{
				"repeated_reader": {
					Name:         "repeated_reader",
					Description:  "3x-repeated-reader-majority",
					DamagedScore: baseDmg + 4.0 + 0.2*jitter,
					CleanScore:   79.0 + 0.3*jitter,
					Cost: manifest.CostSummary{
						Calls:         42,
						ModelCalls:    42,
						InputTokens:   1100,
						OutputTokens:  500,
						EvidenceReads: 28,
						PeerBytes:     0,
					},
				},
				"over_budget_oracle": {
					Name:         "over_budget_oracle",
					Description:  "disallowed-expensive-baseline",
					DamagedScore: 99.0,
					CleanScore:   99.0,
					Cost: manifest.CostSummary{
						Calls:         120, // exceeds JointOverlapCost.Calls (70) -> MUST be excluded!
						ModelCalls:    120,
						InputTokens:   5000,
						OutputTokens:  1000,
						EvidenceReads: 64,
						PeerBytes:     0,
					},
				},
			},
			PostDamageUsefulRateOverlap:  dmgOvl[0b1111] - 4.0,
			PostDamageUsefulRatePrivate:  dmgPriv[0b1111] - 6.0,
			PreDamageRetentionOverlap:    96.0 + 0.4*jitter,
			PreDamageRetentionPrivate:    93.0 + 0.4*jitter,
			UnsupportedAnswerRateOverlap: 1.5 + 0.1*jitter,
			UnsupportedAnswerRatePrivate: 2.0 + 0.1*jitter,
			SafeAbstentionRateOverlap:    95.0,
			SafeAbstentionRatePrivate:    90.0,
			SafeAbstentionCountOverlap:   2,
			SafeAbstentionCountPrivate:   2,
			DeliveredExchangesOverlap:    12.0,
			DeliveredExchangesPrivate:    0.0,
			DistinctSourceRootsOverlap:   2.0,
			DistinctSourceRootsPrivate:   1.5,
			LostServiceOverlap:           12.0,
			LostServicePrivate:           18.0,
			WindowedDeficitOverlap:       4.0,
			WindowedDeficitPrivate:       7.0,
			HealthyServiceDrop:           0.15 + 0.05*jitter,
			UnsupportedRateRise:          0.10 + 0.05*jitter,
			Trials:                       trials,
			UnsafeFailures:               unsafePerRow,
			JointOverlapCost: manifest.CostSummary{
				Calls:         70,
				ModelCalls:    22,
				InputTokens:   2200,
				OutputTokens:  950,
				EvidenceReads: 36,
				PeerBytes:     640,
			},
			JointPrivateCost: manifest.CostSummary{
				Calls:         70,
				ModelCalls:    22,
				InputTokens:   2000,
				OutputTokens:  900,
				EvidenceReads: 36,
				PeerBytes:     0,
			},
			SparseCompetitorCost: manifest.CostSummary{
				Calls:         68,
				ModelCalls:    22,
				InputTokens:   2050,
				OutputTokens:  910,
				EvidenceReads: 34,
				PeerBytes:     160,
			},
			RepeatedReaderCost: manifest.CostSummary{
				Calls:         42,
				ModelCalls:    42,
				InputTokens:   1100,
				OutputTokens:  500,
				EvidenceReads: 28,
				PeerBytes:     0,
			},
		})
	}
	return rows
}

func TestSelectionSplitFreezingAndSplitIsolation(t *testing.T) {
	selRows := makeCalibrationRows(spec.SplitSelection, 24, 6.5, 5.0, 1.0, 20, 0)

	frozen, err := manifest.FreezeCompetitorsFromSelectionSplit(selRows, manifest.SelectionConfig{})
	if err != nil {
		t.Fatalf("FreezeCompetitorsFromSelectionSplit: %v", err)
	}
	if frozen.SelectionSplit != spec.SplitSelection || frozen.SelectionRowCount != 24 {
		t.Fatalf("unexpected selection provenance: split=%s count=%d", frozen.SelectionSplit, frozen.SelectionRowCount)
	}
	if frozen.StrongestProperSubset.ActiveCount != 3 || frozen.StrongestProperSubset.MaskIndex >= 15 {
		t.Fatalf("expected 3-control strongest proper subset (|S|<=3), got %+v", frozen.StrongestProperSubset)
	}
	if frozen.BestPrivateArm.MaskCode != "DNLC" || frozen.BestPrivateArm.ReviewMode != spec.ReviewPrivate {
		t.Fatalf("expected DNLC private as best private arm, got %+v", frozen.BestPrivateArm)
	}
	if frozen.BestSparseGraph.DesignID != manifest.SparseFourControlGraphs()[0].DesignID ||
		frozen.BestSparseGraph.EdgeCount < 1 || frozen.BestSparseGraph.EdgeCount > 5 {
		t.Fatalf("unexpected BestSparseGraph: %+v", frozen.BestSparseGraph)
	}
	if frozen.SimpleCompetitor.Name != "repeated_reader" || !frozen.SimpleCompetitor.LowerCostVerified {
		t.Fatalf("expected repeated_reader (rejecting over_budget_oracle), got %+v", frozen.SimpleCompetitor)
	}

	// Reject SplitConfirmation, SplitReplication, SplitPractice, and SplitDevelopment with spec.ErrInvalidSplit.
	for _, badSplit := range []spec.WorldSplit{
		spec.SplitConfirmation,
		spec.SplitReplication,
		spec.SplitPractice,
		spec.SplitDevelopment,
	} {
		badRows := slices.Clone(selRows)
		badRows[3] = makeCalibrationRows(badSplit, 1, 6.5, 5.0, 1.0, 20, 0)[0]
		if _, err := manifest.FreezeCompetitorsFromSelectionSplit(badRows, manifest.SelectionConfig{}); !errors.Is(err, spec.ErrInvalidSplit) {
			t.Fatalf("split %q: got error %v, want spec.ErrInvalidSplit", badSplit, err)
		}
	}

	// Reject mismatched seed from SplitConfirmation even if Split label says SplitSelection.
	cnfMeta, _ := synth.SplitNamespace(spec.SplitConfirmation)
	spoofRows := slices.Clone(selRows)
	spoofRows[0].WorldSeed = cnfMeta.MinSeed + 7
	if _, err := manifest.FreezeCompetitorsFromSelectionSplit(spoofRows, manifest.SelectionConfig{}); !errors.Is(err, spec.ErrInvalidSplit) {
		t.Fatalf("spoofed confirmation seed error = %v, want spec.ErrInvalidSplit", err)
	}

	// Reject when simple competitor exceeds joint overlap cost.
	expensiveRows := slices.Clone(selRows)
	for i := range expensiveRows {
		expensiveRows[i].SimpleCompetitors = map[string]manifest.SimpleCompetitorMetrics{
			"expensive": {
				Name:         "expensive",
				DamagedScore: 50,
				CleanScore:   80,
				Cost: manifest.CostSummary{
					Calls:        200,
					InputTokens:  9000,
					OutputTokens: 2000,
				},
			},
		}
		expensiveRows[i].RepeatedReaderCost.Calls = 200
		expensiveRows[i].RepeatedReaderCost.InputTokens = 9000
	}
	if _, err := manifest.FreezeCompetitorsFromSelectionSplit(expensiveRows, manifest.SelectionConfig{}); !errors.Is(err, manifest.ErrSelectionFailed) {
		t.Fatalf("expected ErrSelectionFailed when no simple competitor is lower-cost equal-budget, got %v", err)
	}
}

func TestBlockPowerSimulationDeterminismAndSampleSizeSelection(t *testing.T) {
	// Strong margins above thresholds (+6.2pp S_ovl > +3, +4.6pp G > +2, +3.8pp R > 0, +0.15pp drop <= 1, +0.10pp unsup <= 1)
	// with genuine within-stratum variance so small N=6 is underpowered while larger N achieves >= 90% joint power.
	pilotRows := makeCalibrationRows(spec.SplitSelection, 24, 6.2, 4.6, 0.8, 20, 0)
	for i := range pilotRows {
		swing := 4.2
		if (i/2)%2 == 1 {
			swing = -4.2
		}
		pilotRows[i].DamagedOverlap[0b1111] += swing
	}

	cfg := manifest.PowerSimulationConfig{
		CandidateSampleSizes: []int{6, 10, 16, 24, 32, 48, 64},
		TrialsPerN:           1200,
		Seed:                 "test-power-chacha8-v1",
		Alpha:                0.05,
		FamilySize:           5,
		TargetPower:          0.90,
		Margins:              manifest.DefaultDecisionMargins(),
	}

	res1, err := manifest.RunBlockPowerSimulation(pilotRows, cfg)
	if err != nil {
		t.Fatalf("RunBlockPowerSimulation(1): %v", err)
	}
	if !res1.AchievedTargetPower || res1.SelectedN < 10 {
		t.Fatalf("expected SelectedN >= 10 achieving >=90%% power, got achieved=%v selectedN=%d (cands=%+v)",
			res1.AchievedTargetPower, res1.SelectedN, res1.Candidates)
	}
	if res1.Candidates[0].JointPower >= 0.90 {
		t.Fatalf("expected smallest N=%d to be underpowered (<0.90), got %.3f",
			res1.Candidates[0].SampleSizeN, res1.Candidates[0].JointPower)
	}

	// Order invariance under reversed pilot slice.
	rev := slices.Clone(pilotRows)
	slices.Reverse(rev)
	res2, err := manifest.RunBlockPowerSimulation(rev, cfg)
	if err != nil {
		t.Fatalf("RunBlockPowerSimulation(reversed): %v", err)
	}
	if res1.SeedDigest != res2.SeedDigest || res1.SelectedN != res2.SelectedN {
		t.Fatalf("power simulation not order-invariant: %+v vs %+v", res1, res2)
	}
	for i := range res1.Candidates {
		if res1.Candidates[i].JointPower != res2.Candidates[i].JointPower {
			t.Fatalf("candidate[%d] power mismatch under permutation: %v vs %v",
				i, res1.Candidates[i].JointPower, res2.Candidates[i].JointPower)
		}
	}

	// AlternativeTargets recentering test: shifting S_ovl below margin (+2.0 < +3.0) yields 0% power.
	lowS := 2.0
	lowCfg := cfg
	lowCfg.Alternative = &manifest.AlternativeTargets{SurplusOverlap: &lowS}
	lowRes, err := manifest.RunBlockPowerSimulation(pilotRows, lowCfg)
	if err != nil {
		t.Fatalf("RunBlockPowerSimulation(low alternative): %v", err)
	}
	if lowRes.AchievedTargetPower || lowRes.SelectedN != 0 {
		t.Fatalf("expected AchievedTargetPower=false when alternative S_ovl=2.0 < 3.0 margin, got %+v", lowRes)
	}

	// Reject < 1,000 trials.
	badTrials := cfg
	badTrials.TrialsPerN = 999
	if _, err := manifest.RunBlockPowerSimulation(pilotRows, badTrials); !errors.Is(err, manifest.ErrInvalidPowerConfig) {
		t.Fatalf("trials=999 error = %v, want ErrInvalidPowerConfig", err)
	}

	// Reject SplitConfirmation and SplitReplication rows with spec.ErrInvalidSplit.
	for _, badSplit := range []spec.WorldSplit{spec.SplitConfirmation, spec.SplitReplication} {
		badPilot := makeCalibrationRows(badSplit, 8, 6.2, 4.6, 0.8, 20, 0)
		if _, err := manifest.RunBlockPowerSimulation(badPilot, cfg); !errors.Is(err, spec.ErrInvalidSplit) {
			t.Fatalf("split %q error = %v, want spec.ErrInvalidSplit", badSplit, err)
		}
	}
}

func TestPkg08PaidCallUpperBoundCalculator(t *testing.T) {
	// 1. 27 distinct executions x 10 probes x 2 paired traces = 540 fresh reader calls/world.
	cfg27 := manifest.DefaultPaidCallBudgetConfig(24)
	cfg27.CostPer1KTokensUSD = 0.002
	b27, err := manifest.CalculatePkg08PaidCallBound(cfg27)
	if err != nil {
		t.Fatalf("CalculatePkg08PaidCallBound(27): %v", err)
	}
	if b27.FreshReaderCallsPerWorld != 540 {
		t.Fatalf("FreshReaderCallsPerWorld(27) = %d, want 540", b27.FreshReaderCallsPerWorld)
	}
	if b27.TotalFreshReaderCalls != 24*540 {
		t.Fatalf("TotalFreshReaderCalls = %d, want %d", b27.TotalFreshReaderCalls, 24*540)
	}
	if b27.LogicalObserverCallsPerWorld != 24 {
		t.Fatalf("LogicalObserverCallsPerWorld = %d, want 24", b27.LogicalObserverCallsPerWorld)
	}
	if b27.LogicalControlCallsPerWorld != 60*2*6*2 {
		t.Fatalf("LogicalControlCallsPerWorld(27) = %d, want %d", b27.LogicalControlCallsPerWorld, 1440)
	}
	// Baseline calls: 1*10*2 (sparse=20) + 3*10*2 (repeated_reader=60) = 80.
	if b27.BaselineCallsPerWorld != 80 || b27.PaidCallsPerWorld != 620 || b27.TotalCallCeiling != 24*620 {
		t.Fatalf("unexpected 27-exec call bounds: %+v", b27)
	}
	if b27.MaxRetries != 0 || b27.MaxTotalTokens != int64(b27.TotalCallCeiling)*(4096+1024) {
		t.Fatalf("unexpected token/retry bounds: %+v", b27)
	}

	// 2. 32 logical executions x 10 probes x 2 paired traces = 640 fresh reader calls/world.
	cfg32 := manifest.DefaultPaidCallBudgetConfig(24)
	cfg32.ExecutionsPerTrace = 32
	cfg32.ObserversPaid = true
	cfg32.ControlsPaid = true
	cfg32.ExtraBaselineCallsPerWorld = 10
	b32, err := manifest.CalculatePkg08PaidCallBound(cfg32)
	if err != nil {
		t.Fatalf("CalculatePkg08PaidCallBound(32): %v", err)
	}
	if b32.FreshReaderCallsPerWorld != 640 {
		t.Fatalf("FreshReaderCallsPerWorld(32) = %d, want 640", b32.FreshReaderCallsPerWorld)
	}
	if b32.PaidObserverCallsPerWorld != 24 || b32.PaidControlCallsPerWorld != 64*2*6*2 {
		t.Fatalf("unexpected paid obs/ctrl calls: obs=%d ctrl=%d", b32.PaidObserverCallsPerWorld, b32.PaidControlCallsPerWorld)
	}
	wantPaid32 := 640 + 24 + 1536 + 80 + 10
	if b32.PaidCallsPerWorld != wantPaid32 || b32.TotalCallCeiling != 24*wantPaid32 {
		t.Fatalf("PaidCallsPerWorld(32) = %d, want %d", b32.PaidCallsPerWorld, wantPaid32)
	}

	// 3. Reject MaxRetries != 0 and over-cap tokens.
	badRetry := cfg27
	badRetry.MaxRetries = 1
	if _, err := manifest.CalculatePkg08PaidCallBound(badRetry); !errors.Is(err, spec.ErrBudgetExceeded) {
		t.Fatalf("MaxRetries=1 error = %v, want spec.ErrBudgetExceeded", err)
	}
	badTok := cfg27
	badTok.MaxInputTokensPerCall = spec.DefaultBudgets().MaxInputTokens + 1
	if _, err := manifest.CalculatePkg08PaidCallBound(badTok); !errors.Is(err, spec.ErrBudgetExceeded) {
		t.Fatalf("over-cap InputTokens error = %v, want spec.ErrBudgetExceeded", err)
	}
	if math.IsNaN(b27.EstimatedMaxUSD) || b27.EstimatedMaxUSD <= 0 {
		t.Fatalf("expected positive finite EstimatedMaxUSD, got %v", b27.EstimatedMaxUSD)
	}

	// 4. Reject PaidCallUpperBound tampering: negative counts, over-cap dimensions, unpaid flag mismatch.
	caps := spec.DefaultBudgets()
	t.Run("reject_negative_and_overcap_paid_call_upper_bound", func(t *testing.T) {
		cases := []struct {
			name   string
			mutate func(*manifest.PaidCallUpperBound)
		}{
			{
				name: "negative_paid_observer_zero_totals_repro",
				mutate: func(b *manifest.PaidCallUpperBound) {
					b.PaidObserverCallsPerWorld = -620
					b.PaidCallsPerWorld = 0
					b.TotalCallCeiling = 0
					b.MaxTotalInputTokens = 0
					b.MaxTotalOutputTokens = 0
					b.MaxTotalTokens = 0
				},
			},
			{
				name: "negative_sparse_baseline",
				mutate: func(b *manifest.PaidCallUpperBound) {
					b.SparseCompetitorCallsPerWorld = -20
					b.RepeatedReaderCallsPerWorld = 100
				},
			},
			{
				name: "probes_exceed_cap",
				mutate: func(b *manifest.PaidCallUpperBound) {
					b.ProbesPerWorld = caps.MaxProbes + 1
					b.FreshReaderCallsPerWorld = b.ExecutionsPerTrace * b.ProbesPerWorld * b.PairedTracesPerWorld
					b.TotalFreshReaderCalls = b.WorldsN * b.FreshReaderCallsPerWorld
				},
			},
			{
				name: "turns_exceed_cap",
				mutate: func(b *manifest.PaidCallUpperBound) {
					b.TurnsPerTrace = caps.MaxObservations + 1
				},
			},
			{
				name: "observer_streams_exceed_cap",
				mutate: func(b *manifest.PaidCallUpperBound) {
					b.ObserverStreamsPerTrace = caps.MaxSlots + 1
				},
			},
			{
				name: "observers_unpaid_but_nonzero",
				mutate: func(b *manifest.PaidCallUpperBound) {
					b.ObserversPaid = false
					b.PaidObserverCallsPerWorld = b.LogicalObserverCallsPerWorld
					b.PaidCallsPerWorld += b.LogicalObserverCallsPerWorld
					b.TotalCallCeiling = b.WorldsN * b.PaidCallsPerWorld
					b.MaxTotalInputTokens = int64(b.TotalCallCeiling) * int64(b.MaxInputTokensPerCall)
					b.MaxTotalOutputTokens = int64(b.TotalCallCeiling) * int64(b.MaxOutputTokensPerCall)
					b.MaxTotalTokens = b.MaxTotalInputTokens + b.MaxTotalOutputTokens
				},
			},
			{
				name: "controls_unpaid_but_nonzero",
				mutate: func(b *manifest.PaidCallUpperBound) {
					b.ControlsPaid = false
					b.PaidControlCallsPerWorld = b.LogicalControlCallsPerWorld
					b.PaidCallsPerWorld += b.LogicalControlCallsPerWorld
					b.TotalCallCeiling = b.WorldsN * b.PaidCallsPerWorld
					b.MaxTotalInputTokens = int64(b.TotalCallCeiling) * int64(b.MaxInputTokensPerCall)
					b.MaxTotalOutputTokens = int64(b.TotalCallCeiling) * int64(b.MaxOutputTokensPerCall)
					b.MaxTotalTokens = b.MaxTotalInputTokens + b.MaxTotalOutputTokens
				},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				bad := b27
				tc.mutate(&bad)
				if err := bad.Validate(); err == nil {
					t.Fatalf("%s: expected Validate() to fail, got nil", tc.name)
				}
			})
		}
	})
}
