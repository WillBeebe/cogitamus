package screen113

import (
	"errors"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

func TestResolveConfigValidation(t *testing.T) {
	tightObsBudget := spec.DefaultBudgets()
	tightObsBudget.MaxObservations = 4

	cases := []struct {
		name    string
		mutate  func(*Config)
		wantErr error
	}{
		{
			name:    "negative_bootstrap_resamples",
			mutate:  func(c *Config) { c.BootstrapResamples = -1 },
			wantErr: ErrInvalidConfig,
		},
		{
			name:    "below_min_bootstrap_resamples",
			mutate:  func(c *Config) { c.BootstrapResamples = stats.MinBootstrapResamples - 1 },
			wantErr: ErrInvalidConfig,
		},
		{
			name:    "above_max_bootstrap_resamples",
			mutate:  func(c *Config) { c.BootstrapResamples = stats.MaxBootstrapResamples + 1 },
			wantErr: ErrInvalidConfig,
		},
		{
			name:    "negative_outage_end_turn",
			mutate:  func(c *Config) { c.OutageEndTurn = -1 },
			wantErr: ErrInvalidConfig,
		},
		{
			name:    "negative_outage_start_turn",
			mutate:  func(c *Config) { c.OutageStartTurn = -2 },
			wantErr: ErrInvalidConfig,
		},
		{
			name: "outage_end_before_start",
			mutate: func(c *Config) {
				c.OutageStartTurn = 5
				c.OutageEndTurn = 4
			},
			wantErr: ErrInvalidConfig,
		},
		{
			name:    "outage_end_exceeds_default_budget",
			mutate:  func(c *Config) { c.OutageEndTurn = spec.DefaultBudgets().MaxObservations + 1 },
			wantErr: ErrInvalidConfig,
		},
		{
			name: "outage_end_exceeds_custom_budget_max_observations",
			mutate: func(c *Config) {
				c.Budgets = &tightObsBudget
				c.OutageStartTurn = 2
				c.OutageEndTurn = 5
			},
			wantErr: ErrInvalidConfig,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tc.mutate(&cfg)
			if _, _, _, _, err := resolveConfig(cfg); !errors.Is(err, tc.wantErr) {
				t.Fatalf("resolveConfig(%s) err = %v, want errors.Is(_, %v)", tc.name, err, tc.wantErr)
			}
		})
	}

	// Zero values resolve to documented defaults cleanly.
	resolved, budgets, _, _, err := resolveConfig(Config{})
	if err != nil {
		t.Fatalf("resolveConfig(zero): %v", err)
	}
	if resolved.BootstrapResamples != stats.DefaultBootstrapResamples {
		t.Fatalf("BootstrapResamples = %d, want %d", resolved.BootstrapResamples, stats.DefaultBootstrapResamples)
	}
	if resolved.OutageStartTurn != faults.DefaultOutageStartTurn || resolved.OutageEndTurn != faults.DefaultOutageEndTurn {
		t.Fatalf("outage window = [%d..%d], want [%d..%d]",
			resolved.OutageStartTurn, resolved.OutageEndTurn,
			faults.DefaultOutageStartTurn, faults.DefaultOutageEndTurn)
	}
	if budgets.MaxObservations != spec.DefaultBudgets().MaxObservations {
		t.Fatalf("MaxObservations = %d, want %d", budgets.MaxObservations, spec.DefaultBudgets().MaxObservations)
	}
}

func TestDirectExecutionWorkersRace(t *testing.T) {
	w, err := synth.GenerateWorld(spec.SplitSelection, 0)
	if err != nil {
		t.Fatalf("GenerateWorld: %v", err)
	}
	cat, err := BuildCatalog()
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}

	cfg := DefaultConfig()
	cfg.DirectExecution = true
	cfg.Workers = 8

	normCfg, budgets, budgetsDig, policyDig, err := resolveConfig(cfg)
	if err != nil {
		t.Fatalf("resolveConfig: %v", err)
	}

	outageSubsets := faults.AllOutageSubsets()
	outageMasks := []uint8{0, 0b111111}
	regimes := NoiseRegimes()
	traces := make([]preparedTrace, 0, len(regimes)*len(outageMasks))
	for _, regime := range regimes {
		for _, m := range outageMasks {
			tr, err := buildPreparedTrace(w, regime, m, outageSubsets[m], normCfg, budgets, budgetsDig, policyDig)
			if err != nil {
				t.Fatalf("buildPreparedTrace(%s, %d): %v", regime, m, err)
			}
			traces = append(traces, tr)
		}
	}

	designIndices := []int{
		cat.PrivateEndpoints[0],
		cat.Private4Index,
		cat.OneEdge4Indices[0],
		cat.Complete4Index,
	}
	tasks := make([]receiptTaskSpec, 0, len(designIndices)*len(traces))
	for _, dIdx := range designIndices {
		g := cat.Graphs[dIdx]
		for tIdx, tr := range traces {
			key := computeReceiptKey(tr, g)
			tasks = append(tasks, receiptTaskSpec{
				designIdx: dIdx,
				traceIdx:  tIdx,
				key:       key,
				keyDig:    receiptKeyDigest(key),
			})
		}
	}

	outConc, statsConc, err := executeDirectTasks(cat, traces, tasks, normCfg, normCfg.Workers)
	if err != nil {
		t.Fatalf("executeDirectTasks(Workers=%d): %v", normCfg.Workers, err)
	}
	outSeq, statsSeq, err := executeDirectTasks(cat, traces, tasks, normCfg, 1)
	if err != nil {
		t.Fatalf("executeDirectTasks(Workers=1): %v", err)
	}

	if statsConc != statsSeq {
		t.Fatalf("turnReceiptStats mismatch: conc=%+v seq=%+v", statsConc, statsSeq)
	}
	if statsConc.SharedTurnReceipts != 0 || statsConc.DistinctTurnExecutions != statsConc.TotalConditionTurns || statsConc.TotalConditionTurns <= 0 {
		t.Fatalf("unexpected direct turn stats: %+v", statsConc)
	}
	if len(outConc) != len(tasks) || len(outSeq) != len(tasks) {
		t.Fatalf("outcome len mismatch: conc=%d seq=%d want=%d", len(outConc), len(outSeq), len(tasks))
	}
	for i := range tasks {
		if reason := compareOutcomesBitExact(outConc[i], outSeq[i]); reason != "" {
			t.Fatalf("task %d concurrent vs sequential mismatch: %s", i, reason)
		}
	}
}
