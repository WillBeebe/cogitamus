package grader

import (
	"fmt"
	"math"
	"math/bits"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const numFactorialMasks = 16

// MaskIndex maps a spec.ControlMask to its canonical 4-bit subset index [0..15]:
// bit 0 = D, bit 1 = N, bit 2 = L, bit 3 = C.
func MaskIndex(m spec.ControlMask) int {
	var idx int
	if m.Depth {
		idx |= 1 << 0
	}
	if m.Noise {
		idx |= 1 << 1
	}
	if m.Lateral {
		idx |= 1 << 2
	}
	if m.ThreeSixty {
		idx |= 1 << 3
	}
	return idx
}

// MaskFromIndex converts a canonical 4-bit index [0..15] into spec.ControlMask.
func MaskFromIndex(idx int) (spec.ControlMask, error) {
	if idx < 0 || idx >= numFactorialMasks {
		return spec.ControlMask{}, fmt.Errorf("%w: mask index %d outside [0..15]", ErrInvalidInput, idx)
	}
	return spec.ControlMask{
		Depth:      idx&(1<<0) != 0,
		Noise:      idx&(1<<1) != 0,
		Lateral:    idx&(1<<2) != 0,
		ThreeSixty: idx&(1<<3) != 0,
	}, nil
}

// InteractionReport holds the exact Möbius interaction decomposition of a 16-mask
// factorial table Y(T) in percentage points [0..100].
type InteractionReport struct {
	Scores                [numFactorialMasks]float64  `json:"scores"`
	Baseline              float64                     `json:"baseline"`
	SingletonGains        map[spec.SwitchRole]float64 `json:"singleton_gains"`
	AdditivePrediction    float64                     `json:"additive_prediction"`
	CeilingExceeded       bool                        `json:"ceiling_exceeded"`
	JointScore            float64                     `json:"joint_score"`
	Surplus               float64                     `json:"surplus"`
	Increments            [numFactorialMasks]float64  `json:"increments"`
	PairIncrements        map[string]float64          `json:"pair_increments"`
	TripleIncrements      map[string]float64          `json:"triple_increments"`
	FourWayIncrement      float64                     `json:"four_way_increment"`
	HigherOrderSurplusSum float64                     `json:"higher_order_surplus_sum"`
	ReconstructedJoint    float64                     `json:"reconstructed_joint"`
	LeaveOneOutLoss       map[spec.SwitchRole]float64 `json:"leave_one_out_loss"`
}

// RoutingComparison summarizes overlap gain G, damage advantage R, and any
// baseline/singleton discrepancy between private and overlapping arms.
type RoutingComparison struct {
	PrivateDamaged      InteractionReport `json:"private_damaged"`
	OverlapDamaged      InteractionReport `json:"overlap_damaged"`
	PrivateHealthy      InteractionReport `json:"private_healthy"`
	OverlapHealthy      InteractionReport `json:"overlap_healthy"`
	OverlapGainDamaged  float64           `json:"overlap_gain_damaged"`
	OverlapGainHealthy  float64           `json:"overlap_gain_healthy"`
	DamageAdvantage     float64           `json:"damage_advantage"`
	BaselineDiscrepancy float64           `json:"baseline_discrepancy"`
}

// ComputeDecomposition computes the exact additive prediction, joint surplus,
// leave-one-out losses, and full 16-subset Möbius interaction increments per
// docs/resilient-intelligence/protocol.md §4.
//
// Input scores[maskIdx] must be finite percentage-point scores in [0, 100].
func ComputeDecomposition(scores [numFactorialMasks]float64) (InteractionReport, error) {
	for i, v := range scores {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
			return InteractionReport{}, fmt.Errorf("%w: score[%d]=%v outside [0,100]", ErrInvalidInput, i, v)
		}
	}

	baseline := scores[0]
	var inc [numFactorialMasks]float64
	inc[0] = baseline
	for mask := 1; mask < numFactorialMasks; mask++ {
		var properSum float64
		for sub := 0; sub < mask; sub++ {
			if (sub & mask) == sub {
				properSum += inc[sub]
			}
		}
		inc[mask] = scores[mask] - properSum
	}

	switches := []struct {
		role spec.SwitchRole
		idx  int
	}{
		{spec.SwitchDepth, 1 << 0},
		{spec.SwitchNoise, 1 << 1},
		{spec.SwitchLateral, 1 << 2},
		{spec.SwitchThreeSixty, 1 << 3},
	}

	singletonGains := make(map[spec.SwitchRole]float64, 4)
	leaveOneOut := make(map[spec.SwitchRole]float64, 4)
	additive := baseline
	for _, sw := range switches {
		gain := scores[sw.idx] - baseline
		singletonGains[sw.role] = gain
		additive += gain
		leaveOneOut[sw.role] = scores[15] - scores[15^sw.idx]
	}

	pairIncrements := make(map[string]float64, 6)
	tripleIncrements := make(map[string]float64, 4)
	var higherOrderSum float64
	reconstructed := inc[0]
	for mask := 1; mask < numFactorialMasks; mask++ {
		reconstructed += inc[mask]
		pop := bits.OnesCount(uint(mask))
		if pop >= 2 {
			higherOrderSum += inc[mask]
		}
		m, _ := MaskFromIndex(mask)
		switch pop {
		case 2:
			pairIncrements[m.MaskCode()] = inc[mask]
		case 3:
			tripleIncrements[m.MaskCode()] = inc[mask]
		}
	}

	joint := scores[15]
	return InteractionReport{
		Scores:                scores,
		Baseline:              baseline,
		SingletonGains:        singletonGains,
		AdditivePrediction:    additive,
		CeilingExceeded:       additive > 100.0,
		JointScore:            joint,
		Surplus:               joint - additive,
		Increments:            inc,
		PairIncrements:        pairIncrements,
		TripleIncrements:      tripleIncrements,
		FourWayIncrement:      inc[15],
		HigherOrderSurplusSum: higherOrderSum,
		ReconstructedJoint:    reconstructed,
		LeaveOneOutLoss:       leaveOneOut,
	}, nil
}

// CompareRoutingAndDamage evaluates OverlapGain G in damaged and healthy runs
// along with DamageAdvantage R = G(damaged) - G(healthy).
func CompareRoutingAndDamage(
	privateDamaged, overlapDamaged, privateHealthy, overlapHealthy [numFactorialMasks]float64,
) (RoutingComparison, error) {
	pd, err := ComputeDecomposition(privateDamaged)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("private damaged: %w", err)
	}
	od, err := ComputeDecomposition(overlapDamaged)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("overlap damaged: %w", err)
	}
	ph, err := ComputeDecomposition(privateHealthy)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("private healthy: %w", err)
	}
	oh, err := ComputeDecomposition(overlapHealthy)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("overlap healthy: %w", err)
	}

	gDamaged := od.JointScore - pd.JointScore
	gHealthy := oh.JointScore - ph.JointScore
	return RoutingComparison{
		PrivateDamaged:      pd,
		OverlapDamaged:      od,
		PrivateHealthy:      ph,
		OverlapHealthy:      oh,
		OverlapGainDamaged:  gDamaged,
		OverlapGainHealthy:  gHealthy,
		DamageAdvantage:     gDamaged - gHealthy,
		BaselineDiscrepancy: (od.Surplus - pd.Surplus) - gDamaged,
	}, nil
}

// ScoresFromReports extracts the 16-mask percentage-point UsefulRate table from
// graded EpisodeReports indexed by MaskIndex.
func ScoresFromReports(reports map[int]EpisodeReport) ([numFactorialMasks]float64, error) {
	var scores [numFactorialMasks]float64
	for idx := range numFactorialMasks {
		rep, ok := reports[idx]
		if !ok {
			return scores, fmt.Errorf("%w: missing EpisodeReport for mask index %d", ErrInvalidInput, idx)
		}
		scores[idx] = rep.UsefulRate
	}
	return scores, nil
}

// MarginalErrorRate computes the percentage [0..100] of observations corrupted
// for a source slice of observations given FaultTruth.
func MarginalErrorRate(sourceObsIDs []string, ft spec.FaultTruth) (float64, error) {
	if len(sourceObsIDs) == 0 {
		return 0, fmt.Errorf("%w: empty sourceObsIDs", ErrInvalidInput)
	}
	corrupted := make(map[string]bool, len(ft.CorruptedObservations))
	for _, co := range ft.CorruptedObservations {
		corrupted[co.ObservationID] = len(co.Fields) > 0
	}
	var bad int
	for _, id := range sourceObsIDs {
		if corrupted[id] {
			bad++
		}
	}
	return pct(bad, len(sourceObsIDs)), nil
}
