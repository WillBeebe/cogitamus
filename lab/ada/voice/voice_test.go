package voice

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/internal/voicepolicy"
	"github.com/WillBeebe/fari/wire/million"
)

func TestFariSourcePinAndCorpusAgreement(t *testing.T) {
	src, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(src)
	fileSHA := hex.EncodeToString(sum[:])
	if fileSHA != voicepolicy.SourceSHA256 || fileSHA != PolicySourceSHA256() {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s wrapper=%s (run go generate ./lab/ada/voice/...)",
			fileSHA, voicepolicy.SourceSHA256, PolicySourceSHA256())
	}

	// 1. AcceptProsodyJoin equivalence corpus.
	for _, f0 := range []int{0, 5000, 15000, 15001, 40000} {
		for _, eng := range []int{0, 80, 150, 151} {
			for _, cost := range []int{0, 12, 50, 51} {
				for _, maxCost := range []int{40, 50, 51} {
					for _, clip := range []int{0, 1} {
						for _, wordErr := range []int{0, 1} {
							want := acceptProsodyJoinRef(f0, 15000, eng, 150, cost, maxCost, clip, wordErr)
							gotGo := AcceptProsodyJoin(f0, 15000, eng, 150, cost, maxCost, clip, wordErr)
							gotFari, ferr := voicepolicy.AcceptProsodyJoin(
								uint64(f0), 15000, uint64(eng), 150,
								uint64(cost), uint64(maxCost), uint64(clip), uint64(wordErr),
							)
							if ferr != nil {
								t.Fatalf("voicepolicy.AcceptProsodyJoin error: %v", ferr)
							}
							if gotGo != want || gotFari != want {
								t.Fatalf("AcceptProsodyJoin mismatch (f0=%d eng=%d cost=%d maxCost=%d clip=%d we=%d): go=%v fari=%v want=%v",
									f0, eng, cost, maxCost, clip, wordErr, gotGo, gotFari, want)
							}
						}
					}
				}
			}
		}
	}
	// Negative / out-of-range inputs fail closed.
	if AcceptProsodyJoin(-1, 15000, 10, 150, 10, 50, 0, 0) {
		t.Fatal("negative f0 jump must fail closed")
	}
	if AcceptProsodyJoin(1000, 15000, 10, 150, 51, 50, 0, 0) {
		t.Fatal("first buffer cost > 50 ms must fail")
	}

	// 2. AcceptD1Advancement equivalence corpus.
	for _, listeners := range []int{0, 1, 2, 3, 5} {
		for _, prefs := range []int{0, 15, 16, 20, 24} {
			for _, total := range []int{12, 24} {
				for _, we := range []int{0, 1} {
					for _, clip := range []int{0, 1} {
						for _, cost := range []int{10, 50, 51} {
							want := acceptD1AdvancementRef(listeners, prefs, total, we, clip, cost)
							gotGo := AcceptD1Advancement(listeners, prefs, total, we, clip, cost)
							gotFari, ferr := voicepolicy.AcceptD1Advancement(
								uint64(listeners), uint64(prefs), uint64(total),
								uint64(we), uint64(clip), uint64(cost),
							)
							if ferr != nil {
								t.Fatalf("voicepolicy.AcceptD1Advancement error: %v", ferr)
							}
							if gotGo != want || gotFari != want {
								t.Fatalf("AcceptD1Advancement mismatch: go=%v fari=%v want=%v", gotGo, gotFari, want)
							}
						}
					}
				}
			}
		}
	}
	if AcceptD1Advancement(2, 24, 24, 0, 0, 10) {
		t.Fatal("D1 advancement must return false when listener_count < 3")
	}

	// 3. AcceptPrecisionReduction & OfflinePrecisionReady equivalence corpus.
	for _, bps := range []int{0, 1999, 2000, 4500, 10000} {
		for _, rErr := range []int{0, 1} {
			for _, dErr := range []int{0, 1} {
				for _, wErr := range []int{0, 1} {
					wantOff := offlinePrecisionReadyRef(bps, rErr, dErr, wErr)
					gotOff := OfflinePrecisionReady(bps, rErr, dErr, wErr)
					fariOff, ferr := voicepolicy.OfflinePrecisionReady(uint64(bps), uint64(rErr), uint64(dErr), uint64(wErr))
					if ferr != nil {
						t.Fatalf("voicepolicy.OfflinePrecisionReady error: %v", ferr)
					}
					if gotOff != wantOff || fariOff != wantOff {
						t.Fatalf("OfflinePrecisionReady mismatch: go=%v fari=%v want=%v", gotOff, fariOff, wantOff)
					}

					for _, listeners := range []int{0, 1, 2, 3, 4} {
						for _, losses := range []int{0, 2, 3} {
							for _, maxLoss := range []int{2, 3} {
								want := acceptPrecisionReductionRef(bps, rErr, dErr, wErr, listeners, losses, maxLoss)
								gotGo := AcceptPrecisionReduction(bps, rErr, dErr, wErr, listeners, losses, maxLoss)
								gotFari, perr := voicepolicy.AcceptPrecisionReduction(
									uint64(bps), uint64(rErr), uint64(dErr), uint64(wErr),
									uint64(listeners), uint64(losses), uint64(maxLoss),
								)
								if perr != nil {
									t.Fatalf("voicepolicy.AcceptPrecisionReduction error: %v", perr)
								}
								if gotGo != want || gotFari != want {
									t.Fatalf("AcceptPrecisionReduction mismatch (bps=%d l=%d loss=%d max=%d): go=%v fari=%v want=%v",
										bps, listeners, losses, maxLoss, gotGo, gotFari, want)
								}
							}
						}
					}
				}
			}
		}
	}
	// Strictly require >= 3 listeners for D2 precision reduction.
	if AcceptPrecisionReduction(4500, 0, 0, 0, 0, 0, 2) {
		t.Fatal("AcceptPrecisionReduction must return false when listener_count == 0")
	}
	if AcceptPrecisionReduction(4500, 0, 0, 0, 2, 0, 2) {
		t.Fatal("AcceptPrecisionReduction must return false when listener_count == 2")
	}
	if !AcceptPrecisionReduction(4500, 0, 0, 0, 3, 2, 2) {
		t.Fatal("AcceptPrecisionReduction should accept valid 3-listener <=2/24 loss case")
	}
	if AcceptPrecisionReduction(-100, 0, 0, 0, 3, 0, 2) {
		t.Fatal("negative byte savings must fail closed")
	}
}

func TestD1ProsodyContinuity(t *testing.T) {
	// Verify all 64 browser voice specialists (IDs 0..63) across 8 groups.
	specs := AllSpecialists()
	if len(specs) != TotalSpecialists || TotalSpecialists != 64 {
		t.Fatalf("expected 64 specialists, got %d", len(specs))
	}
	seenID := make(map[int]bool, 64)
	groupCounts := make(map[SpecialistGroup]int, 8)
	for _, sp := range specs {
		if sp.ID < 0 || sp.ID >= 64 {
			t.Fatalf("specialist ID out of range [0..63]: %d", sp.ID)
		}
		if seenID[sp.ID] {
			t.Fatalf("duplicate specialist ID %d", sp.ID)
		}
		seenID[sp.ID] = true
		groupCounts[sp.Group]++
	}
	if len(groupCounts) != 8 {
		t.Fatalf("expected 8 specialist groups, got %d", len(groupCounts))
	}
	for g, cnt := range groupCounts {
		if cnt != 8 {
			t.Fatalf("group %s has %d specialists, want 8", g, cnt)
		}
	}

	// Verify 24 utterances split 6/6/6/6 across categories.
	corpus := BuildD1Corpus(42)
	if len(corpus) != 24 {
		t.Fatalf("expected 24 D1 utterances, got %d", len(corpus))
	}
	catCounts := make(map[UtteranceCategory]int)
	for _, u := range corpus {
		catCounts[u.Category]++
	}
	for _, cat := range []UtteranceCategory{CategoryQuestion, CategoryCorrection, CategoryGentlePushback, CategoryExcitedSpeech} {
		if catCounts[cat] != 6 {
			t.Fatalf("category %s count = %d, want 6", cat, catCounts[cat])
		}
	}

	// Run D1 study and verify determinism across two runs.
	res, art, err := RunD1(42, "trackd-wave1")
	if err != nil {
		t.Fatalf("RunD1 failed: %v", err)
	}
	res2, _, err := RunD1(42, "trackd-wave1")
	if err != nil {
		t.Fatalf("RunD1 second run failed: %v", err)
	}
	if len(res.Utterances) != 72 {
		t.Fatalf("expected 72 utterance-mode rows (24x3), got %d", len(res.Utterances))
	}
	for i := range res.Utterances {
		if res.Utterances[i].WAVSHA256 != res2.Utterances[i].WAVSHA256 {
			t.Fatalf("non-deterministic WAV SHA-256 on %s/%s: %s vs %s",
				res.Utterances[i].ClipID, res.Utterances[i].Mode,
				res.Utterances[i].WAVSHA256, res2.Utterances[i].WAVSHA256)
		}
	}

	// Loudness matching (< 0.1 dB delta across all modes).
	if res.MaxCrossModeLoudnessDelta >= 0.1 {
		t.Fatalf("cross-mode loudness delta %.4f dB >= 0.1 dB", res.MaxCrossModeLoudnessDelta)
	}

	resetSum := res.ModeSummaries[ModeReset]
	persistSum := res.ModeSummaries[ModePersistent]
	lookSum := res.ModeSummaries[ModeLookahead]

	// Zero clipping and zero critical word errors across every mode.
	for _, s := range []D1ModeSummary{resetSum, persistSum, lookSum} {
		if s.TotalClippedSamples != 0 {
			t.Fatalf("mode %s had %d clipped samples (want 0)", s.Mode, s.TotalClippedSamples)
		}
		if s.TotalCriticalWordErrors != 0 {
			t.Fatalf("mode %s had %d critical word errors (want 0)", s.Mode, s.TotalCriticalWordErrors)
		}
		if s.MaxLoudnessDeltaDB >= 0.1 {
			t.Fatalf("mode %s loudness deviation %.4f dB >= 0.1 dB from target", s.Mode, s.MaxLoudnessDeltaDB)
		}
	}

	// Lookahead must reduce F0 jump and energy jump vs both reset and persistent.
	if !(lookSum.MedianF0JumpHz < persistSum.MedianF0JumpHz && persistSum.MedianF0JumpHz < resetSum.MedianF0JumpHz) {
		t.Fatalf("expected F0 jump ordering lookahead < persistent < reset; got %.2f, %.2f, %.2f Hz",
			lookSum.MedianF0JumpHz, persistSum.MedianF0JumpHz, resetSum.MedianF0JumpHz)
	}
	if !(lookSum.MedianEnergyJumpDB < persistSum.MedianEnergyJumpDB && persistSum.MedianEnergyJumpDB < resetSum.MedianEnergyJumpDB) {
		t.Fatalf("expected Energy jump ordering lookahead < persistent < reset; got %.2f, %.2f, %.2f dB",
			lookSum.MedianEnergyJumpDB, persistSum.MedianEnergyJumpDB, resetSum.MedianEnergyJumpDB)
	}

	// First-buffer overhead <= 50 ms.
	if res.LookaheadOverheadMS > float64(MaxFirstBufferCostMS) {
		t.Fatalf("lookahead first-buffer overhead %.2f ms exceeds %d ms limit", res.LookaheadOverheadMS, MaxFirstBufferCostMS)
	}
	if lookSum.FariJoinAcceptedCount != 24 {
		t.Fatalf("expected all 24 lookahead joins accepted by Fari guard, got %d/24", lookSum.FariJoinAcceptedCount)
	}

	// Verify join-to-specialist-group map accounts for all 64 specialists on lookahead joins.
	lookMapped := 0
	for _, jm := range res.JoinToSpecialistMap {
		if jm.Mode == ModeLookahead {
			lookMapped++
			if len(jm.ActiveGroupNames) != 8 || len(jm.ActiveSpecialists) != 64 {
				t.Fatalf("lookahead join %s mapped %d groups / %d specialists, want 8 / 64",
					jm.ClipID, len(jm.ActiveGroupNames), len(jm.ActiveSpecialists))
			}
		}
	}
	if lookMapped != 24 {
		t.Fatalf("expected 24 lookahead join specialist maps, got %d", lookMapped)
	}

	// Verify honest pending-listener decision.
	if !res.AcousticsImproved {
		t.Fatal("expected AcousticsImproved == true")
	}
	if res.ListenerScreen.Status != "pending" || res.ListenerScreen.CompletedListeners != 0 {
		t.Fatalf("expected pending listener screen (0/3), got %+v", res.ListenerScreen)
	}
	if res.FariAdvancementAccepted {
		t.Fatal("Fari D1 advancement gate must be false without 3 human listeners")
	}
	if res.Decision != replay.DecisionInconclusive {
		t.Fatalf("D1 decision = %q, want %q (listeners pending)", res.Decision, replay.DecisionInconclusive)
	}
	if len(res.BlindPairs) != 24 {
		t.Fatalf("expected 24 randomized blind pairs, got %d", len(res.BlindPairs))
	}

	// Verify redacted replay.ExperimentArtifact round-trip.
	outDir := filepath.Join(t.TempDir(), "D1", "run1")
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir(D1) failed: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(D1) failed: %v", err)
	}
	if len(loaded.Rows) != 72 || loaded.Summary.Decision != replay.DecisionInconclusive {
		t.Fatalf("unexpected reloaded D1 artifact: rows=%d decision=%q", len(loaded.Rows), loaded.Summary.Decision)
	}

	t.Logf("D1 summary: F0 jump median reset=%.2f Hz, persistent=%.2f Hz, lookahead=%.2f Hz (-%.1f%%); Energy jump median reset=%.2f dB, persistent=%.2f dB, lookahead=%.2f dB (-%.1f%%); loudness delta=%.4f dB; lookahead overhead=%.1f ms; decision=%s",
		resetSum.MedianF0JumpHz, persistSum.MedianF0JumpHz, lookSum.MedianF0JumpHz, res.F0JumpReductionPctVsCtrl,
		resetSum.MedianEnergyJumpDB, persistSum.MedianEnergyJumpDB, lookSum.MedianEnergyJumpDB, res.EngJumpReductionPctVsCtrl,
		res.MaxCrossModeLoudnessDelta, res.LookaheadOverheadMS, res.Decision)
}

func TestD2CodecRoundTripAndValidation(t *testing.T) {
	vectors := []ControlVector{
		{F0Hz: 185.25, F0Slope: 4.5, DurationMS: 92.4, EnergyDB: -1.8, SpectralTilt: -7.2, Breathiness: 0.14, VibratoDepth: 0.18, JoinBlend: 0.50},
		{F0Hz: 268.75, F0Slope: 18.2, DurationMS: 118.6, EnergyDB: 3.4, SpectralTilt: -5.1, Breathiness: 0.12, VibratoDepth: 0.28, JoinBlend: 0.90},
		{F0Hz: 60.0, F0Slope: -40.0, DurationMS: 20.0, EnergyDB: -36.0, SpectralTilt: -18.0, Breathiness: 0.0, VibratoDepth: 0.0, JoinBlend: 0.0},
		{F0Hz: 460.0, F0Slope: 40.0, DurationMS: 420.0, EnergyDB: 12.0, SpectralTilt: 6.0, Breathiness: 1.0, VibratoDepth: 1.5, JoinBlend: 1.0},
	}
	axes := AxisSpecs()

	// 1. Test MillionWordFallback header accounting and exact bounds.
	milProf := MillionWordFallback()
	if !milProf.UseMillionWord {
		t.Fatal("MillionWordFallback must set UseMillionWord = true")
	}
	milBytes, err := EncodeControls(vectors, milProf)
	if err != nil {
		t.Fatalf("EncodeControls(million) failed: %v", err)
	}
	wantMilLen := WireHeaderBytes + len(vectors)*million.Size
	if len(milBytes) != wantMilLen {
		t.Fatalf("million.Word serialized len = %d, want %d (8-byte header + %d*20)", len(milBytes), wantMilLen, len(vectors))
	}
	decMil, gotMilProf, err := DecodeControls(milBytes)
	if err != nil {
		t.Fatalf("DecodeControls(million) failed: %v", err)
	}
	if !gotMilProf.UseMillionWord || gotMilProf.Levels != milProf.Levels {
		t.Fatalf("decoded million profile mismatch: %+v", gotMilProf)
	}
	for i := range vectors {
		oa, da := vectors[i].ToArray(), decMil[i].ToArray()
		for ax := 0; ax < AxisCount; ax++ {
			maxStep := (axes[ax].Max - axes[ax].Min) / float64(Precision1000000-1)
			if diff := math.Abs(da[ax] - oa[ax]); diff > maxStep*0.5001 {
				t.Fatalf("million round-trip err phone[%d] axis %s: %.8f > %.8f", i, axes[ax].Name, diff, maxStep*0.5)
			}
		}
	}

	// 2. Test all 4 precision levels x 8 axes (one axis at a time) + MixedWidth.
	profiles := []PrecisionProfile{MixedWidthProfile()}
	for ax := 0; ax < AxisCount; ax++ {
		for _, lv := range SupportedPrecisionLevels() {
			p, perr := SingleAxisProfile(ax, lv)
			if perr != nil {
				t.Fatalf("SingleAxisProfile(%d, %d): %v", ax, lv, perr)
			}
			profiles = append(profiles, p)
		}
	}

	for _, prof := range profiles {
		enc, err := EncodeControls(vectors, prof)
		if err != nil {
			t.Fatalf("EncodeControls(%s): %v", prof.Name, err)
		}
		bitsPerPhone, err := prof.BitsPerPhone()
		if err != nil {
			t.Fatalf("BitsPerPhone(%s): %v", prof.Name, err)
		}
		wantLen := WireHeaderBytes + (len(vectors)*bitsPerPhone+7)/8
		if len(enc) != wantLen {
			t.Fatalf("profile %s serialized len = %d, want %d", prof.Name, len(enc), wantLen)
		}
		dec, gotProf, err := DecodeControls(enc)
		if err != nil {
			t.Fatalf("DecodeControls(%s): %v", prof.Name, err)
		}
		if gotProf.Levels != prof.Levels {
			t.Fatalf("profile %s decoded levels mismatch: got %v want %v", prof.Name, gotProf.Levels, prof.Levels)
		}
		for i := range vectors {
			oa, da := vectors[i].ToArray(), dec[i].ToArray()
			for ax := 0; ax < AxisCount; ax++ {
				maxHalfStep := 0.5 * (axes[ax].Max - axes[ax].Min) / float64(prof.Levels[ax]-1)
				if diff := math.Abs(da[ax] - oa[ax]); diff > maxHalfStep+1e-9 {
					t.Fatalf("profile %s phone[%d] axis %s err %.6f > half-step %.6f",
						prof.Name, i, axes[ax].Name, diff, maxHalfStep)
				}
			}
		}
	}

	// 3. Strict range & malformed wire rejection checks.
	badVec := vectors[0]
	badVec.F0Hz = 59.9
	if _, err := EncodeControls([]ControlVector{badVec}, MixedWidthProfile()); !errors.Is(err, ErrControlRange) {
		t.Fatalf("expected ErrControlRange for F0Hz below min, got %v", err)
	}
	badVec.F0Hz = math.NaN()
	if _, err := EncodeControls([]ControlVector{badVec}, milProf); !errors.Is(err, ErrControlRange) {
		t.Fatalf("expected ErrControlRange for NaN F0Hz, got %v", err)
	}

	// Corrupt header / payload / padding / out-of-range quantized code.
	mixEnc, err := EncodeControls(vectors[:1], MixedWidthProfile())
	if err != nil {
		t.Fatalf("EncodeControls(mixed 1 phone): %v", err)
	}
	// Truncated header.
	if _, _, err := DecodeControls(mixEnc[:4]); !errors.Is(err, ErrDecodeMalformed) {
		t.Fatalf("expected ErrDecodeMalformed on truncated header, got %v", err)
	}
	// Bad magic.
	badMagic := append([]byte(nil), mixEnc...)
	badMagic[0] = 0x00
	if _, _, err := DecodeControls(badMagic); !errors.Is(err, ErrDecodeMalformed) {
		t.Fatalf("expected ErrDecodeMalformed on bad magic, got %v", err)
	}
	// Non-zero trailing padding bits (86 bits -> 2 trailing pad bits in last byte).
	badPad := append([]byte(nil), mixEnc...)
	badPad[len(badPad)-1] |= 0x01
	if _, _, err := DecodeControls(badPad); !errors.Is(err, ErrDecodeMalformed) {
		t.Fatalf("expected ErrDecodeMalformed on non-zero padding bits, got %v", err)
	}
	// Out-of-range quantized symbol in 10-bit field (1023 >= 1000 on axis 1 F0Slope).
	badSym := make([]byte, len(mixEnc))
	copy(badSym, mixEnc[:WireHeaderBytes])
	// Axis 0 is 17 bits (0..16), axis 1 is 10 bits (17..26); write 1023 (0x3FF) into bits 17..26.
	writeBitsMSB(badSym[WireHeaderBytes:], 17, 10, 1023)
	if _, _, err := DecodeControls(badSym); !errors.Is(err, ErrControlRange) {
		t.Fatalf("expected ErrControlRange on decoded code 1023 >= 1000, got %v", err)
	}
	// Unsupported scale version.
	badScale := append([]byte(nil), mixEnc...)
	binary.BigEndian.PutUint16(badScale[4:6], 99)
	if _, _, err := DecodeControls(badScale); !errors.Is(err, ErrDecodeMalformed) {
		t.Fatalf("expected ErrDecodeMalformed on unsupported scale version, got %v", err)
	}
}

func TestD2PrecisionStudy(t *testing.T) {
	res, art, err := RunD2(42, "trackd-wave2")
	if err != nil {
		t.Fatalf("RunD2 failed: %v", err)
	}
	res2, _, err := RunD2(42, "trackd-wave2")
	if err != nil {
		t.Fatalf("RunD2 second run failed: %v", err)
	}

	if res.PhraseCount != 24 {
		t.Fatalf("expected 24 phrases, got %d", res.PhraseCount)
	}
	if len(res.OneAxisSweep) != 32 {
		t.Fatalf("expected 32 one-axis sweep entries (8x4), got %d", len(res.OneAxisSweep))
	}

	// Verify monotonic MAE reduction as precision rises 64 -> 1000 -> 100000 -> 1000000 per axis.
	for ax := 0; ax < AxisCount; ax++ {
		base := ax * 4
		for step := 0; step < 3; step++ {
			cur := res.OneAxisSweep[base+step]
			next := res.OneAxisSweep[base+step+1]
			if cur.RangeErrors != 0 || cur.DecodeErrors != 0 || cur.WordErrors != 0 {
				t.Fatalf("axis %s precision %d had errors: range=%d decode=%d word=%d",
					cur.AxisName, cur.Precision, cur.RangeErrors, cur.DecodeErrors, cur.WordErrors)
			}
			if next.MaxError > cur.MaxError+1e-12 {
				t.Fatalf("axis %s max error increased from %d (%.6f) to %d (%.6f)",
					cur.AxisName, cur.Precision, cur.MaxError, next.Precision, next.MaxError)
			}
		}
	}

	// Verify exact header accounting on baseline and mixed-width summaries.
	wantBaseBytes := res.PhraseCount*WireHeaderBytes + res.TotalPhones*million.Size
	if res.BaselineSummary.SerializedBytes != wantBaseBytes {
		t.Fatalf("baseline serialized bytes = %d, want %d", res.BaselineSummary.SerializedBytes, wantBaseBytes)
	}
	if res.MixedWidthSummary.ByteSavingsPct < 20.0 || res.MixedWidthSummary.ByteSavingsBPS < MinD2ByteSavingsBPS {
		t.Fatalf("mixed-width byte savings %.2f%% (%d bps) < 20%% gate",
			res.MixedWidthSummary.ByteSavingsPct, res.MixedWidthSummary.ByteSavingsBPS)
	}
	if res.MixedWidthSummary.RangeErrors != 0 || res.MixedWidthSummary.DecodeErrors != 0 || res.MixedWidthSummary.WordErrors != 0 {
		t.Fatalf("mixed-width had non-zero errors: %+v", res.MixedWidthSummary)
	}

	// Verify reference vector stability and VoiceBuildHash stability.
	if len(res.ReferenceVectors) < 5 {
		t.Fatalf("expected >= 5 reference vectors, got %d", len(res.ReferenceVectors))
	}
	if res.ReferenceDigestSHA256 != res2.ReferenceDigestSHA256 {
		t.Fatalf("reference vector digest not deterministic: %s vs %s", res.ReferenceDigestSHA256, res2.ReferenceDigestSHA256)
	}
	if res.VoiceBuildHash != VoiceBuildHash() || res.VoiceBuildHash == "" {
		t.Fatalf("VoiceBuildHash unstable: %q vs %q", res.VoiceBuildHash, VoiceBuildHash())
	}

	// Verify fallback is versioned million.Word.
	if !res.FallbackProfile.UseMillionWord || res.FallbackProfile.Levels != MillionWordFallback().Levels {
		t.Fatalf("fallback profile must be versioned million.Word, got %+v", res.FallbackProfile)
	}

	// Verify honest pending-listener decision.
	if !res.OfflineReady {
		t.Fatal("expected OfflineReady == true")
	}
	if res.FariReductionAccepted {
		t.Fatal("Fari D2 precision reduction gate must be false without 3 human listeners")
	}
	if res.ListenerScreen.Status != "pending" || res.ListenerScreen.CompletedListeners != 0 {
		t.Fatalf("expected pending listener screen (0/3), got %+v", res.ListenerScreen)
	}
	if res.Decision != replay.DecisionInconclusive {
		t.Fatalf("D2 decision = %q, want %q (3-listener blind screen pending)", res.Decision, replay.DecisionInconclusive)
	}

	// Verify redacted replay.ExperimentArtifact round-trip.
	outDir := filepath.Join(t.TempDir(), "D2", "run1")
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir(D2) failed: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(D2) failed: %v", err)
	}
	if len(loaded.Rows) != 48 || loaded.Summary.Decision != replay.DecisionInconclusive {
		t.Fatalf("unexpected reloaded D2 artifact: rows=%d decision=%q", len(loaded.Rows), loaded.Summary.Decision)
	}

	t.Logf("D2 summary: phrases=%d phones=%d; baseline=%d B (headers incl.), mixed_width=%d B (-%.2f%%, %d bps); enc=%.1f ns/ph dec=%.1f ns/ph; acoustic SNR=%.1f dB; refDigest=%s; decision=%s",
		res.PhraseCount, res.TotalPhones,
		res.BaselineSummary.SerializedBytes, res.MixedWidthSummary.SerializedBytes,
		res.MixedWidthSummary.ByteSavingsPct, res.MixedWidthSummary.ByteSavingsBPS,
		res.MixedWidthSummary.EncodeNSPerPhone, res.MixedWidthSummary.DecodeNSPerPhone,
		res.MixedWidthSummary.MeanAcousticSNRDB, res.ReferenceDigestSHA256[:16], res.Decision)
}
