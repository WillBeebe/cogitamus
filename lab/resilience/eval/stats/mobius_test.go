package stats

import (
	"errors"
	"math"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestMaskIndexAndControlMaskRoundTrip(t *testing.T) {
	masks := AllControlMasks()
	seenCodes := make(map[string]struct{}, MaskCount)
	for i, m := range masks {
		if got := MaskIndex(m); got != i {
			t.Fatalf("MaskIndex(%+v) = %d, want %d", m, got, i)
		}
		decoded, err := MaskFromIndex(i)
		if err != nil {
			t.Fatalf("MaskFromIndex(%d): %v", i, err)
		}
		if decoded != m {
			t.Fatalf("MaskFromIndex(%d) = %+v, want %+v", i, decoded, m)
		}
		seenCodes[m.MaskCode()] = struct{}{}
	}
	if len(seenCodes) != MaskCount {
		t.Fatalf("expected %d distinct mask codes, got %d", MaskCount, len(seenCodes))
	}
	for _, bad := range []int{-1, 16, 100} {
		if _, err := MaskFromIndex(bad); !errors.Is(err, spec.ErrInvalidContract) {
			t.Fatalf("MaskFromIndex(%d) error = %v, want ErrInvalidContract", bad, err)
		}
	}
}

func TestMobiusProtocolWorkedExample(t *testing.T) {
	// Exact illustrative example from docs/resilient-intelligence/protocol.md §4:
	// B=40, singletons D=42 (+2), N=43 (+3), L=44 (+4), C=41 (+1) => A=50.
	// Private DNLC=56 => S(private)=6.
	// Overlap DNLC=58 => S(overlap)=8, G=2.
	// Clean G=2 => R=0.
	var priv, ovl [MaskCount]float64
	for i := range MaskCount {
		priv[i] = 40.0
		ovl[i] = 40.0
	}
	setSingletons := func(arr *[MaskCount]float64) {
		arr[MaskIndex(spec.ControlMask{Depth: true})] = 42
		arr[MaskIndex(spec.ControlMask{Noise: true})] = 43
		arr[MaskIndex(spec.ControlMask{Lateral: true})] = 44
		arr[MaskIndex(spec.ControlMask{ThreeSixty: true})] = 41
		// Populate intermediate pairs/triples additively so surplus lands cleanly in 4-way.
		for idx := range MaskCount {
			if idx == 0 || idx == 1 || idx == 2 || idx == 4 || idx == 8 || idx == 15 {
				continue
			}
			sum := 40.0
			if idx&1 != 0 {
				sum += 2
			}
			if idx&2 != 0 {
				sum += 3
			}
			if idx&4 != 0 {
				sum += 4
			}
			if idx&8 != 0 {
				sum += 1
			}
			arr[idx] = sum
		}
	}
	setSingletons(&priv)
	setSingletons(&ovl)
	priv[0b1111] = 56
	ovl[0b1111] = 58

	cmp, err := CompareRouting(priv, ovl)
	if err != nil {
		t.Fatalf("CompareRouting: %v", err)
	}
	if err := cmp.Private.VerifyReconstruction(DefaultReconstructionTolerance); err != nil {
		t.Fatalf("private VerifyReconstruction: %v", err)
	}
	if err := cmp.Overlap.VerifyReconstruction(DefaultReconstructionTolerance); err != nil {
		t.Fatalf("overlap VerifyReconstruction: %v", err)
	}

	if !almostEqual(cmp.Overlap.Baseline, 40, 1e-12) {
		t.Fatalf("Baseline = %v, want 40", cmp.Overlap.Baseline)
	}
	if !almostEqual(cmp.Overlap.AdditivePrediction, 50, 1e-12) {
		t.Fatalf("AdditivePrediction = %v, want 50", cmp.Overlap.AdditivePrediction)
	}
	if !almostEqual(cmp.Private.Surplus, 6, 1e-12) {
		t.Fatalf("S(private) = %v, want 6", cmp.Private.Surplus)
	}
	if !almostEqual(cmp.Overlap.Surplus, 8, 1e-12) {
		t.Fatalf("S(overlap) = %v, want 8", cmp.Overlap.Surplus)
	}
	if !almostEqual(cmp.OverlapGain, 2, 1e-12) {
		t.Fatalf("G = %v, want 2", cmp.OverlapGain)
	}
	if !almostEqual(cmp.BaselineDiscrepancy, 0, 1e-12) || !almostEqual(cmp.SurplusVsGainDiscrepancy, 0, 1e-12) {
		t.Fatalf("expected 0 discrepancies when empty/singletons match, got base=%v surplusVsG=%v",
			cmp.BaselineDiscrepancy, cmp.SurplusVsGainDiscrepancy)
	}

	dmg := CompareCleanAndDamaged(cmp, cmp)
	if !almostEqual(dmg.DamageAdvantage, 0, 1e-12) {
		t.Fatalf("R = %v, want 0", dmg.DamageAdvantage)
	}
}

func TestMobiusHandCalculatedFixtures(t *testing.T) {
	t.Run("additive_fixture", func(t *testing.T) {
		// Exact additive model: Y(T) = 35 + 4*D + 6*N + 2*L + 5*C.
		var scores [MaskCount]float64
		for i := range MaskCount {
			v := 35.0
			if i&1 != 0 {
				v += 4
			}
			if i&2 != 0 {
				v += 6
			}
			if i&4 != 0 {
				v += 2
			}
			if i&8 != 0 {
				v += 5
			}
			scores[i] = v
		}
		d, err := DecomposeMobius(scores)
		if err != nil {
			t.Fatalf("DecomposeMobius: %v", err)
		}
		if err := d.VerifyReconstruction(1e-12); err != nil {
			t.Fatalf("VerifyReconstruction: %v", err)
		}
		if !almostEqual(d.AdditivePrediction, 52, 1e-12) || !almostEqual(d.Surplus, 0, 1e-12) {
			t.Fatalf("got A=%v S=%v, want A=52 S=0", d.AdditivePrediction, d.Surplus)
		}
		for _, p := range d.Pairs {
			if !almostEqual(p.Effect, 0, 1e-12) {
				t.Fatalf("pair %s effect = %v, want 0", p.Code, p.Effect)
			}
		}
		for _, tr := range d.Triples {
			if !almostEqual(tr.Effect, 0, 1e-12) {
				t.Fatalf("triple %s effect = %v, want 0", tr.Code, tr.Effect)
			}
		}
		if !almostEqual(d.FourWay.Effect, 0, 1e-12) {
			t.Fatalf("four-way effect = %v, want 0", d.FourWay.Effect)
		}
		wantLOO := [4]float64{4, 6, 2, 5}
		for i, r := range AllSwitchRoles() {
			loo, err := d.LeaveOneOutLoss(r)
			if err != nil {
				t.Fatalf("LeaveOneOutLoss(%s): %v", r, err)
			}
			if !almostEqual(loo, wantLOO[i], 1e-12) {
				t.Fatalf("LOO(%s) = %v, want %v", r, loo, wantLOO[i])
			}
		}
	})

	t.Run("synergistic_fixture", func(t *testing.T) {
		// Construct exact ground-truth Mobius increments across all 16 subsets,
		// synthesize scores Y(T) = sum_{U<=T} trueEffects[U], and verify recovery.
		trueEffects := [MaskCount]float64{
			0b0000: 30.0, // B
			0b0001: 3.0,  // D
			0b0010: 2.0,  // N
			0b0100: 4.0,  // L
			0b1000: 1.0,  // C
			0b0011: 1.5,  // DN
			0b0101: -0.5, // DL
			0b1001: 6.0,  // DC (dominant pair)
			0b0110: 2.5,  // NL
			0b1010: 0.5,  // NC
			0b1100: 5.0,  // LC
			0b0111: 1.25, // DNL
			0b1011: 2.75, // DNC
			0b1101: 3.5,  // DLC
			0b1110: -1.5, // NLC
			0b1111: 4.0,  // DNLC
		}
		var scores [MaskCount]float64
		for tIdx := range MaskCount {
			sum := 0.0
			for uIdx := 0; uIdx <= tIdx; uIdx++ {
				if (uIdx & tIdx) == uIdx {
					sum += trueEffects[uIdx]
				}
			}
			scores[tIdx] = sum
		}

		d, err := DecomposeMobius(scores)
		if err != nil {
			t.Fatalf("DecomposeMobius: %v", err)
		}
		if err := d.VerifyReconstruction(1e-12); err != nil {
			t.Fatalf("VerifyReconstruction: %v", err)
		}
		for i := range MaskCount {
			if !almostEqual(d.Effects[i], trueEffects[i], 1e-12) {
				t.Fatalf("effect[%d] (%s) = %v, want %v", i, d.Terms[i].Code, d.Effects[i], trueEffects[i])
			}
		}
		// Additive = 30 + (3+2+4+1) = 40; Higher-order sum = 25 -> Y(DNLC) = 65.
		if !almostEqual(d.AdditivePrediction, 40.0, 1e-12) {
			t.Fatalf("AdditivePrediction = %v, want 40", d.AdditivePrediction)
		}
		if !almostEqual(d.Surplus, 25.0, 1e-12) || !almostEqual(d.HigherOrderSum, 25.0, 1e-12) {
			t.Fatalf("Surplus=%v HigherOrderSum=%v, want 25", d.Surplus, d.HigherOrderSum)
		}
		// Leave-one-out for D = sum of effects containing bit 0.
		wantLOOD := 3.0 + 1.5 - 0.5 + 6.0 + 1.25 + 2.75 + 3.5 + 4.0
		gotLOOD, err := d.LeaveOneOutLoss(spec.SwitchDepth)
		if err != nil {
			t.Fatalf("LeaveOneOutLoss(D): %v", err)
		}
		if !almostEqual(gotLOOD, wantLOOD, 1e-12) {
			t.Fatalf("LOO(D) = %v, want %v", gotLOOD, wantLOOD)
		}
	})

	t.Run("harmful_singletons_and_negative_overlap", func(t *testing.T) {
		// Protocol.md §4 warning: "A positive S can arise from harmful singletons."
		// B = 60, each singleton hurts by -10 (score 50) => A = 60 - 40 = 20.
		// Private DNLC = 55 => S(private) = +35 despite joint < baseline!
		// Overlapping DNLC = 51 => G = -4, and clean G = +2 => R = -6.
		var priv, ovl [MaskCount]float64
		for i := range MaskCount {
			priv[i] = 55
			ovl[i] = 55
		}
		priv[0], ovl[0] = 60, 60
		for _, bit := range []int{1, 2, 4, 8} {
			priv[bit], ovl[bit] = 50, 50
		}
		ovl[0b1111] = 51

		dmgCmp, err := CompareRouting(priv, ovl)
		if err != nil {
			t.Fatalf("CompareRouting: %v", err)
		}
		if err := dmgCmp.Private.VerifyReconstruction(1e-12); err != nil {
			t.Fatalf("private VerifyReconstruction: %v", err)
		}
		if err := dmgCmp.Overlap.VerifyReconstruction(1e-12); err != nil {
			t.Fatalf("overlap VerifyReconstruction: %v", err)
		}
		if !almostEqual(dmgCmp.Private.AdditivePrediction, 20, 1e-12) {
			t.Fatalf("A(private) = %v, want 20", dmgCmp.Private.AdditivePrediction)
		}
		if !almostEqual(dmgCmp.Private.Surplus, 35, 1e-12) {
			t.Fatalf("S(private) = %v, want 35", dmgCmp.Private.Surplus)
		}
		if !almostEqual(dmgCmp.OverlapGain, -4, 1e-12) {
			t.Fatalf("G(damaged) = %v, want -4", dmgCmp.OverlapGain)
		}

		// Clean reference where overlap adds +2.
		cleanPriv := priv
		cleanOvl := priv
		cleanOvl[0b1111] = cleanPriv[0b1111] + 2
		cleanCmp, err := CompareRouting(cleanPriv, cleanOvl)
		if err != nil {
			t.Fatalf("CompareRouting clean: %v", err)
		}
		adv := CompareCleanAndDamaged(cleanCmp, dmgCmp)
		if !almostEqual(adv.DamageAdvantage, -6, 1e-12) {
			t.Fatalf("R = %v, want -6", adv.DamageAdvantage)
		}
	})
}

func TestMobiusUnclampedCeilingAndDiscrepancy(t *testing.T) {
	// Protocol.md §4: Do not clamp A(r) at 100%; report the ceiling.
	scoreMap := make(map[spec.ControlMask]float64, MaskCount)
	for _, m := range AllControlMasks() {
		scoreMap[m] = 90.0
	}
	scoreMap[spec.ControlMask{}] = 40.0
	for _, bit := range []int{1, 2, 4, 8} {
		m, _ := MaskFromIndex(bit)
		scoreMap[m] = 65.0 // each +25 over B=40 => A = 40 + 100 = 140
	}
	scoreMap[spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}] = 98.0

	d, err := DecomposeMobiusMap(scoreMap)
	if err != nil {
		t.Fatalf("DecomposeMobiusMap: %v", err)
	}
	if !almostEqual(d.AdditivePrediction, 140.0, 1e-12) {
		t.Fatalf("AdditivePrediction = %v, want unclamped 140.0", d.AdditivePrediction)
	}
	if !d.AdditiveCeilingExceeded || !almostEqual(d.CeilingHeadroom, -40.0, 1e-12) {
		t.Fatalf("ceiling check failed: exceeded=%v headroom=%v", d.AdditiveCeilingExceeded, d.CeilingHeadroom)
	}
	if !almostEqual(d.Surplus, -42.0, 1e-12) {
		t.Fatalf("Surplus = %v, want -42.0", d.Surplus)
	}

	// Discrepancy check when empty & singletons differ between private and overlap.
	privMap := make(map[spec.ControlMask]float64, MaskCount)
	ovlMap := make(map[spec.ControlMask]float64, MaskCount)
	for _, m := range AllControlMasks() {
		privMap[m] = 50.0
		ovlMap[m] = 50.0
	}
	ovlMap[spec.ControlMask{}] = 52.0
	ovlMap[spec.ControlMask{Depth: true}] = 55.0
	ovlMap[spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}] = 64.0
	privMap[spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}] = 60.0

	cmp, err := CompareRoutingMaps(privMap, ovlMap)
	if err != nil {
		t.Fatalf("CompareRoutingMaps: %v", err)
	}
	if !almostEqual(cmp.BaselineDiscrepancy, 2.0, 1e-12) {
		t.Fatalf("BaselineDiscrepancy = %v, want 2.0", cmp.BaselineDiscrepancy)
	}
	if !almostEqual(cmp.OverlapGain, 4.0, 1e-12) {
		t.Fatalf("OverlapGain = %v, want 4.0", cmp.OverlapGain)
	}
	// A(priv)=50, A(ovl)=52 + (55-52) + 3*(50-52) = 49 => A_diff = -1.
	if !almostEqual(cmp.AdditiveDiscrepancy, -1.0, 1e-12) {
		t.Fatalf("AdditiveDiscrepancy = %v, want -1.0", cmp.AdditiveDiscrepancy)
	}
	if !almostEqual(cmp.SurplusVsGainDiscrepancy, cmp.AdditiveDiscrepancy, 1e-12) {
		t.Fatalf("SurplusVsGainDiscrepancy = %v, want %v", cmp.SurplusVsGainDiscrepancy, cmp.AdditiveDiscrepancy)
	}
}

func TestMobiusValidationErrors(t *testing.T) {
	var bad [MaskCount]float64
	bad[3] = math.NaN()
	if _, err := DecomposeMobius(bad); !errors.Is(err, ErrInvalidScore) {
		t.Fatalf("NaN score error = %v, want ErrInvalidScore", err)
	}

	bad[3] = math.Inf(1)
	if _, err := DecomposeMobius(bad); !errors.Is(err, ErrInvalidScore) {
		t.Fatalf("Inf score error = %v, want ErrInvalidScore", err)
	}

	bad[3] = 105
	if err := ValidatePercentageScores(bad); !errors.Is(err, ErrInvalidScore) {
		t.Fatalf("out-of-range percentage error = %v, want ErrInvalidScore", err)
	}

	incomplete := map[spec.ControlMask]float64{{}: 10}
	if _, err := ScoresFromMap(incomplete); !errors.Is(err, ErrInvalidScore) {
		t.Fatalf("incomplete map error = %v, want ErrInvalidScore", err)
	}

	var ok [MaskCount]float64
	d, err := DecomposeMobius(ok)
	if err != nil {
		t.Fatalf("DecomposeMobius(zeros): %v", err)
	}
	if _, err := d.LeaveOneOutLoss(spec.SwitchRole("X")); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("invalid role error = %v, want ErrInvalidContract", err)
	}
	if err := d.VerifyReconstruction(-1); !errors.Is(err, ErrInvalidScore) {
		t.Fatalf("negative tol error = %v, want ErrInvalidScore", err)
	}
	d.MaxReconstructionError = 0.5
	if err := d.VerifyReconstruction(1e-9); !errors.Is(err, ErrReconstructionMismatch) {
		t.Fatalf("tampered error = %v, want ErrReconstructionMismatch", err)
	}
}
