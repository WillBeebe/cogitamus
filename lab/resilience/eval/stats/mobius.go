// Package stats implements exact Mobius interaction decomposition,
// reproducible 113-graph enumeration, deterministic stratified cluster
// bootstrap inference, and conservative Clopper-Pearson/Rule-of-3 failure
// bounds for Cogitamus resilient intelligence evaluations (Pkg 03).
//
// Package stats imports only the Go standard library and lab/resilience/spec
// (plus sealed in tests for import-blinding checks) and never imports control/*
// or world/*.
package stats

import (
	"errors"
	"fmt"
	"math"
	"math/bits"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// MaskCount is the number of subsets of {D, N, L, C} (2^4 = 16).
	MaskCount = 16

	// DefaultReconstructionTolerance is the default floating-point tolerance
	// for verifying Y(T) = sum_{U<=T} m(U).
	DefaultReconstructionTolerance = 1e-9
)

var (
	// ErrInvalidScore reports a missing, NaN, or infinite score input.
	ErrInvalidScore = errors.New("stats: invalid score")
	// ErrReconstructionMismatch reports a violation of the Mobius identity.
	ErrReconstructionMismatch = errors.New("stats: mobius reconstruction identity mismatch")
)

var switchRoles = [4]spec.SwitchRole{
	spec.SwitchDepth,
	spec.SwitchNoise,
	spec.SwitchLateral,
	spec.SwitchThreeSixty,
}

// Canonical order of the 6 pairs and 4 triples matching protocol.md.
var (
	pairMaskIndices   = [6]int{0b0011, 0b0101, 0b1001, 0b0110, 0b1010, 0b1100} // DN, DL, DC, NL, NC, LC
	tripleMaskIndices = [4]int{0b0111, 0b1011, 0b1101, 0b1110}                 // DNL, DNC, DLC, NLC
)

// AllSwitchRoles returns the four experimental switch roles in canonical
// bit order [D, N, L, C].
func AllSwitchRoles() [4]spec.SwitchRole {
	return switchRoles
}

func roleBit(r spec.SwitchRole) (int, error) {
	switch r {
	case spec.SwitchDepth:
		return 1 << 0, nil
	case spec.SwitchNoise:
		return 1 << 1, nil
	case spec.SwitchLateral:
		return 1 << 2, nil
	case spec.SwitchThreeSixty:
		return 1 << 3, nil
	default:
		return 0, fmt.Errorf("%w: unknown switch role %q", spec.ErrInvalidContract, r)
	}
}

// MaskIndex returns the canonical 4-bit index in [0, 15] for m
// (D=1, N=2, L=4, C=8).
func MaskIndex(m spec.ControlMask) int {
	idx := 0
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

// MaskFromIndex decodes a canonical 4-bit index in [0, 15] into a ControlMask.
func MaskFromIndex(idx int) (spec.ControlMask, error) {
	if idx < 0 || idx >= MaskCount {
		return spec.ControlMask{}, fmt.Errorf("%w: mask index %d outside [0..15]", spec.ErrInvalidContract, idx)
	}
	return spec.ControlMask{
		Depth:      idx&(1<<0) != 0,
		Noise:      idx&(1<<1) != 0,
		Lateral:    idx&(1<<2) != 0,
		ThreeSixty: idx&(1<<3) != 0,
	}, nil
}

// AllControlMasks returns all 16 subsets of {D, N, L, C} indexed 0..15.
func AllControlMasks() [MaskCount]spec.ControlMask {
	var out [MaskCount]spec.ControlMask
	for i := range MaskCount {
		m, _ := MaskFromIndex(i)
		out[i] = m
	}
	return out
}

// ValidateScores checks that all 16 subset scores are finite numbers.
func ValidateScores(scores [MaskCount]float64) error {
	for i, s := range scores {
		if math.IsNaN(s) || math.IsInf(s, 0) {
			m, _ := MaskFromIndex(i)
			return fmt.Errorf("%w: non-finite score at mask %s (%d): %v", ErrInvalidScore, m.MaskCode(), i, s)
		}
	}
	return nil
}

// ValidatePercentageScores checks that all 16 subset scores are finite and lie
// in [0, 100].
func ValidatePercentageScores(scores [MaskCount]float64) error {
	if err := ValidateScores(scores); err != nil {
		return err
	}
	for i, s := range scores {
		if s < 0 || s > 100 {
			m, _ := MaskFromIndex(i)
			return fmt.Errorf("%w: percentage score %v at mask %s outside [0, 100]", ErrInvalidScore, s, m.MaskCode())
		}
	}
	return nil
}

// ScoresFromMap converts a map covering all 16 ControlMasks into an indexed
// [16]float64 array, validating completeness and finiteness.
func ScoresFromMap(m map[spec.ControlMask]float64) ([MaskCount]float64, error) {
	var out [MaskCount]float64
	if len(m) != MaskCount {
		return out, fmt.Errorf("%w: expected %d masks, got %d", ErrInvalidScore, MaskCount, len(m))
	}
	for i := range MaskCount {
		mask, _ := MaskFromIndex(i)
		v, ok := m[mask]
		if !ok {
			return out, fmt.Errorf("%w: missing score for mask %s", ErrInvalidScore, mask.MaskCode())
		}
		out[i] = v
	}
	if err := ValidateScores(out); err != nil {
		return out, err
	}
	return out, nil
}

// InteractionTerm holds the observed score Y(T), Mobius increment m(T), and
// subset-sum reconstruction sum_{U<=T} m(U) for one subset T of {D, N, L, C}.
type InteractionTerm struct {
	Index         int              `json:"index"`
	Mask          spec.ControlMask `json:"mask"`
	Code          string           `json:"code"`
	Order         int              `json:"order"`
	Score         float64          `json:"score"`
	Effect        float64          `json:"effect"`
	Reconstructed float64          `json:"reconstructed"`
}

// MobiusDecomposition contains the complete exact Mobius transform across all
// 16 subsets of {D, N, L, C}, alongside additive prediction A(r), surplus S(r),
// ceiling check, and leave-one-out losses.
type MobiusDecomposition struct {
	Scores                  [MaskCount]float64      `json:"scores"`
	Effects                 [MaskCount]float64      `json:"effects"`
	Reconstructed           [MaskCount]float64      `json:"reconstructed"`
	Terms                   [MaskCount]InteractionTerm `json:"terms"`
	Baseline                float64                 `json:"baseline"`
	Singletons              [4]InteractionTerm      `json:"singletons"`
	Pairs                   [6]InteractionTerm      `json:"pairs"`
	Triples                 [4]InteractionTerm      `json:"triples"`
	FourWay                 InteractionTerm         `json:"four_way"`
	AdditivePrediction      float64                 `json:"additive_prediction"`
	AdditiveCeilingExceeded bool                    `json:"additive_ceiling_exceeded"`
	CeilingHeadroom         float64                 `json:"ceiling_headroom"`
	Surplus                 float64                 `json:"surplus"`
	HigherOrderSum          float64                 `json:"higher_order_sum"`
	LeaveOneOut             [4]float64              `json:"leave_one_out"`
	MaxReconstructionError  float64                 `json:"max_reconstruction_error"`
}

// DecomposeMobius computes the exact Mobius interaction decomposition over
// all 16 subsets of {D, N, L, C}, verifying Y(T) = sum_{U<=T} m(U).
func DecomposeMobius(scores [MaskCount]float64) (MobiusDecomposition, error) {
	if err := ValidateScores(scores); err != nil {
		return MobiusDecomposition{}, err
	}

	var out MobiusDecomposition
	out.Scores = scores

	// Compute Mobius increments in ascending subset order:
	// m(empty) = Y(empty); m(T) = Y(T) - sum_{U < T} m(U).
	for t := range MaskCount {
		if t == 0 {
			out.Effects[0] = scores[0]
			continue
		}
		properSum := 0.0
		for u := range t {
			if (u & t) == u {
				properSum += out.Effects[u]
			}
		}
		out.Effects[t] = scores[t] - properSum
	}

	// Reconstruct Y_hat(T) = sum_{U <= T} m(U) and record max absolute error.
	maxErr := 0.0
	for t := range MaskCount {
		sum := 0.0
		for u := 0; u <= t; u++ {
			if (u & t) == u {
				sum += out.Effects[u]
			}
		}
		out.Reconstructed[t] = sum
		diff := math.Abs(scores[t] - sum)
		if diff > maxErr {
			maxErr = diff
		}
		mask, _ := MaskFromIndex(t)
		out.Terms[t] = InteractionTerm{
			Index:         t,
			Mask:          mask,
			Code:          mask.MaskCode(),
			Order:         bits.OnesCount(uint(t)),
			Score:         scores[t],
			Effect:        out.Effects[t],
			Reconstructed: sum,
		}
	}
	out.MaxReconstructionError = maxErr

	out.Baseline = out.Effects[0]
	singletonGainSum := 0.0
	for i := range 4 {
		idx := 1 << i
		out.Singletons[i] = out.Terms[idx]
		singletonGainSum += out.Effects[idx]
		out.LeaveOneOut[i] = scores[0b1111] - scores[0b1111^idx]
	}

	higherOrderSum := 0.0
	for i, idx := range pairMaskIndices {
		out.Pairs[i] = out.Terms[idx]
		higherOrderSum += out.Effects[idx]
	}
	for i, idx := range tripleMaskIndices {
		out.Triples[i] = out.Terms[idx]
		higherOrderSum += out.Effects[idx]
	}
	out.FourWay = out.Terms[0b1111]
	higherOrderSum += out.Effects[0b1111]

	// Additive prediction A(r) = B + sum_i [Y(r, i) - B], intentionally unclamped.
	out.AdditivePrediction = out.Baseline + singletonGainSum
	out.AdditiveCeilingExceeded = out.AdditivePrediction > 100.0
	out.CeilingHeadroom = 100.0 - out.AdditivePrediction
	out.Surplus = scores[0b1111] - out.AdditivePrediction
	out.HigherOrderSum = higherOrderSum

	return out, nil
}

// DecomposeMobiusMap converts a ControlMask-keyed score map and computes its
// exact Mobius interaction decomposition.
func DecomposeMobiusMap(scores map[spec.ControlMask]float64) (MobiusDecomposition, error) {
	arr, err := ScoresFromMap(scores)
	if err != nil {
		return MobiusDecomposition{}, err
	}
	return DecomposeMobius(arr)
}

// Term returns the InteractionTerm for mask.
func (d MobiusDecomposition) Term(mask spec.ControlMask) InteractionTerm {
	return d.Terms[MaskIndex(mask)]
}

// Reconstruct returns sum_{U <= mask} m(U).
func (d MobiusDecomposition) Reconstruct(mask spec.ControlMask) float64 {
	return d.Reconstructed[MaskIndex(mask)]
}

// LeaveOneOutLoss returns Y(DNLC) - Y(DNLC \ {r}) for switch role r.
func (d MobiusDecomposition) LeaveOneOutLoss(r spec.SwitchRole) (float64, error) {
	bit, err := roleBit(r)
	if err != nil {
		return 0, err
	}
	idx := bits.TrailingZeros(uint(bit))
	return d.LeaveOneOut[idx], nil
}

// VerifyReconstruction checks that max_T |Y(T) - sum_{U<=T} m(U)| <= tol
// and that the sum of higher-order Mobius terms matches S(r) within tol.
func (d MobiusDecomposition) VerifyReconstruction(tol float64) error {
	if math.IsNaN(tol) || tol < 0 {
		return fmt.Errorf("%w: invalid tolerance %v", ErrInvalidScore, tol)
	}
	if d.MaxReconstructionError > tol {
		return fmt.Errorf("%w: max error %g > tol %g", ErrReconstructionMismatch, d.MaxReconstructionError, tol)
	}
	if diff := math.Abs(d.Surplus - d.HigherOrderSum); diff > tol {
		return fmt.Errorf("%w: surplus %g != higher-order sum %g (diff %g > tol %g)", ErrReconstructionMismatch, d.Surplus, d.HigherOrderSum, diff, tol)
	}
	return nil
}

// RoutingComparison compares private and overlapping review modes across all
// 16 masks, computing overlap gain G = Y(overlap, DNLC) - Y(private, DNLC) and
// baseline/singleton discrepancies.
type RoutingComparison struct {
	Private                  MobiusDecomposition `json:"private"`
	Overlap                  MobiusDecomposition `json:"overlap"`
	OverlapGain              float64             `json:"overlap_gain"`
	BaselineDiscrepancy      float64             `json:"baseline_discrepancy"`
	SingletonDiscrepancies   [4]float64          `json:"singleton_discrepancies"`
	AdditiveDiscrepancy      float64             `json:"additive_discrepancy"`
	SurplusDifference        float64             `json:"surplus_difference"`
	SurplusVsGainDiscrepancy float64             `json:"surplus_vs_gain_discrepancy"`
	MaskDifferences          [MaskCount]float64  `json:"mask_differences"`
	EffectDifferences        [MaskCount]float64  `json:"effect_differences"`
}

// CompareRouting computes Mobius decompositions for private and overlapping
// modes along with G and any baseline/singleton discrepancies.
func CompareRouting(privateScores, overlapScores [MaskCount]float64) (RoutingComparison, error) {
	priv, err := DecomposeMobius(privateScores)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("private scores: %w", err)
	}
	ovl, err := DecomposeMobius(overlapScores)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("overlap scores: %w", err)
	}

	out := RoutingComparison{
		Private:                  priv,
		Overlap:                  ovl,
		OverlapGain:              ovl.Scores[0b1111] - priv.Scores[0b1111],
		BaselineDiscrepancy:      ovl.Baseline - priv.Baseline,
		AdditiveDiscrepancy:      ovl.AdditivePrediction - priv.AdditivePrediction,
		SurplusDifference:        ovl.Surplus - priv.Surplus,
		SurplusVsGainDiscrepancy: (ovl.Scores[0b1111] - priv.Scores[0b1111]) - (ovl.Surplus - priv.Surplus),
	}
	for i := range 4 {
		idx := 1 << i
		out.SingletonDiscrepancies[i] = ovl.Scores[idx] - priv.Scores[idx]
	}
	for i := range MaskCount {
		out.MaskDifferences[i] = ovl.Scores[i] - priv.Scores[i]
		out.EffectDifferences[i] = ovl.Effects[i] - priv.Effects[i]
	}
	return out, nil
}

// CompareRoutingMaps converts ControlMask maps for private and overlapping modes
// and delegates to CompareRouting.
func CompareRoutingMaps(privateScores, overlapScores map[spec.ControlMask]float64) (RoutingComparison, error) {
	priv, err := ScoresFromMap(privateScores)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("private scores: %w", err)
	}
	ovl, err := ScoresFromMap(overlapScores)
	if err != nil {
		return RoutingComparison{}, fmt.Errorf("overlap scores: %w", err)
	}
	return CompareRouting(priv, ovl)
}

// DamageComparison captures the damage advantage R = G(damaged) - G(clean)
// from paired clean/healthy and damaged routing comparisons.
type DamageComparison struct {
	Clean              RoutingComparison `json:"clean"`
	Damaged            RoutingComparison `json:"damaged"`
	OverlapGainClean   float64           `json:"overlap_gain_clean"`
	OverlapGainDamaged float64           `json:"overlap_gain_damaged"`
	DamageAdvantage    float64           `json:"damage_advantage"`
}

// CompareCleanAndDamaged computes R = G(damaged) - G(clean) from paired
// clean/healthy and damaged routing comparisons.
func CompareCleanAndDamaged(clean, damaged RoutingComparison) DamageComparison {
	return DamageComparison{
		Clean:              clean,
		Damaged:            damaged,
		OverlapGainClean:   clean.OverlapGain,
		OverlapGainDamaged: damaged.OverlapGain,
		DamageAdvantage:    damaged.OverlapGain - clean.OverlapGain,
	}
}
