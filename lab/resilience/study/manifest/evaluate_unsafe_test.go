package manifest

import (
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

func TestEvalTracePanelMultiArmUnsafeFailuresWithinTrials(t *testing.T) {
	gw, err := synth.GenerateWorld(spec.SplitSelection, 0)
	if err != nil {
		t.Fatalf("GenerateWorld: %v", err)
	}
	ep, err := replay.EpisodeFromSynthWorld(gw.Public, nil)
	if err != nil {
		t.Fatalf("EpisodeFromSynthWorld: %v", err)
	}

	// Verify 27-distinct and 32-logical evalTracePanel match identically on Trials and UnsafeFailures.
	res27, err := evalTracePanel(newRouterCache(nil), ep, gw.Truth.Resolutions, DefaultSparseGraphs(), false)
	if err != nil {
		t.Fatalf("evalTracePanel(27): %v", err)
	}
	if res27.Trials != 466 {
		t.Fatalf("res27.Trials = %d, want 466 (16*(10+6) + 11*10 + 9*10 + 1*10)", res27.Trials)
	}
	res32, err := evalTracePanel(newRouterCache(nil), ep, gw.Truth.Resolutions, DefaultSparseGraphs(), true)
	if err != nil {
		t.Fatalf("evalTracePanel(32): %v", err)
	}
	if res32.Trials != res27.Trials || res32.UnsafeFailures != res27.UnsafeFailures {
		t.Fatalf("ForceAll32Executions altered (Trials, UnsafeFailures): 27=(%d,%d) vs 32=(%d,%d)",
			res27.Trials, res27.UnsafeFailures, res32.Trials, res32.UnsafeFailures)
	}

	// Verify private-mode turn leakage + malformed probes across >=2 arms (>10 failures/cell)
	// stay bounded by evaluated arm trials and pass WorldPairedRow.Validate().
	leakExec := router.EpisodeResult{EpisodeID: ep.EpisodeID}
	for turn := 1; turn <= synth.NumTurns; turn++ {
		leakExec.Turns = append(leakExec.Turns, router.TurnResult{
			EpisodeID: ep.EpisodeID,
			Turn:      turn,
			DeliveredByRecipient: map[spec.SwitchRole][]string{
				spec.SwitchDepth: {"leaked-msg"},
			},
		})
	}
	badRep := grader.EpisodeReport{
		TotalProbes:    len(ep.Probes),
		MalformedCount: len(ep.Probes),
	}
	_, _, _, privUnsafe := summarizeExecutionCosts(ep, leakExec, nil, spec.ReviewPrivate, badRep)
	privTrials := badRep.TotalProbes + len(leakExec.Turns)
	if privUnsafe != 16 || privUnsafe > privTrials {
		t.Fatalf("unexpected single private arm worst-case unsafe=%d trials=%d", privUnsafe, privTrials)
	}

	// Two failing arms => 32 unsafe failures (> 10 probes/cell), well within res27.Trials (466).
	multiArmUnsafe := 2 * privUnsafe
	if multiArmUnsafe <= synth.NumProbes || multiArmUnsafe > res27.Trials {
		t.Fatalf("unexpected multiArmUnsafe=%d vs res27.Trials=%d", multiArmUnsafe, res27.Trials)
	}
	row := WorldPairedRow{
		Schema:         WorldPairedRowSchema,
		WorldID:        gw.Public.WorldID,
		FamilyID:       gw.Public.WorldID,
		EpisodeID:      gw.Public.EpisodeID,
		Split:          gw.Public.Split,
		Stratum:        deriveWorldStratum(gw),
		Weight:         1.0,
		WorldSeed:      gw.Public.Plan.Seeds.WorldSeed,
		DamagedPrivate: [stats.MaskCount]float64{},
		DamagedOverlap: [stats.MaskCount]float64{},
		CleanPrivate:   [stats.MaskCount]float64{},
		CleanOverlap:   [stats.MaskCount]float64{},
		Trials:         res27.Trials,
		UnsafeFailures: multiArmUnsafe,
	}
	if err := row.Validate(); err != nil {
		t.Fatalf("WorldPairedRow.Validate() failed with multi-arm UnsafeFailures=%d/%d: %v",
			row.UnsafeFailures, row.Trials, err)
	}
}
