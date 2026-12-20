package handoff

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	basememoria "github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/handoff/internal/policy"
)

func TestFariPolicySourcePinAndParity(t *testing.T) {
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	gotHash := fmt.Sprintf("%x", sha256.Sum256(raw))
	if gotHash != policy.SourceSHA256 {
		t.Fatalf("policy.fari SHA-256 = %s, generated SourceSHA256 = %s (regenerate with faric)", gotHash, policy.SourceSHA256)
	}

	// Verify AllowHandoff truth table.
	for _, tc := range []struct {
		pin, tamper, support, valid, want bool
	}{
		{true, false, true, true, true},
		{false, false, true, true, false},
		{true, true, true, true, false},
		{true, false, false, true, false},
		{true, false, true, false, false},
	} {
		got, err := policy.AllowHandoff(tc.pin, tc.tamper, tc.support, tc.valid)
		if err != nil || got != tc.want {
			t.Fatalf("AllowHandoff(%v,%v,%v,%v) = %v,%v; want %v,nil", tc.pin, tc.tamper, tc.support, tc.valid, got, err, tc.want)
		}
	}

	// Verify AbstainPrecision and bounded Count validation.
	if got, err := policy.AbstainPrecision(0, true); err != nil || !got {
		t.Fatalf("AbstainPrecision(0,true) = %v,%v; want true,nil", got, err)
	}
	if got, err := policy.AbstainPrecision(16, false); err != nil || !got {
		t.Fatalf("AbstainPrecision(16,false) = %v,%v; want true,nil", got, err)
	}
	if got, err := policy.AbstainPrecision(16, true); err != nil || got {
		t.Fatalf("AbstainPrecision(16,true) = %v,%v; want false,nil", got, err)
	}
	if _, err := policy.AbstainPrecision(MaxCellVotes+1, true); err == nil {
		t.Fatal("AbstainPrecision accepted out-of-range Count")
	}

	// Verify AcceptPublish and PreserveFrozenWeights.
	if got, err := policy.AcceptPublish(true, false, true, true); err != nil || !got {
		t.Fatalf("AcceptPublish valid = %v,%v; want true,nil", got, err)
	}
	if got, err := policy.AcceptPublish(false, false, true, true); err != nil || got {
		t.Fatalf("AcceptPublish stale = %v,%v; want false,nil", got, err)
	}
	if got, err := policy.AcceptPublish(true, true, true, true); err != nil || got {
		t.Fatalf("AcceptPublish dup = %v,%v; want false,nil", got, err)
	}
	if got, err := policy.PreserveFrozenWeights(true, false); err != nil || !got {
		t.Fatalf("PreserveFrozenWeights(true,false) = %v,%v; want true,nil", got, err)
	}
	if got, err := policy.PreserveFrozenWeights(true, true); err != nil || got {
		t.Fatalf("PreserveFrozenWeights(true,true) = %v,%v; want false,nil", got, err)
	}
}

func makeContrib(id string, cell int, votes TeacherVotes) Contribution {
	var c Contribution
	c.ID = id
	c.Cells[cell] = votes
	return c
}

func TestPublishPreviewDuplicateStaleAndSchemaIsolation(t *testing.T) {
	dir := t.TempDir()
	room := "planner-votes-r0"

	c1 := makeContrib("teacher-1", 0, TeacherVotes{0, 1, 15})
	previewV1, err := Preview(dir, room, "", []Contribution{c1})
	if err != nil {
		t.Fatalf("Preview v1: %v", err)
	}
	if cur, err := Current(dir, room); err != nil || cur != "" {
		t.Fatalf("Preview mutated disk: cur=%q err=%v", cur, err)
	}

	v1, err := Publish(dir, room, "", []Contribution{c1})
	if err != nil {
		t.Fatalf("Publish v1: %v", err)
	}
	if v1 != previewV1 {
		t.Fatalf("Publish v1=%s != Preview v1=%s", v1, previewV1)
	}
	if cur, err := Current(dir, room); err != nil || cur != v1 {
		t.Fatalf("Current = %q,%v; want %q", cur, err, v1)
	}

	// Duplicate writer in same batch rejected.
	if _, err := Publish(dir, room, v1, []Contribution{
		makeContrib("teacher-2", 1, TeacherVotes{4, 0, 0}),
		makeContrib("teacher-2", 2, TeacherVotes{0, 4, 0}),
	}); !errors.Is(err, ErrDuplicateContributor) {
		t.Fatalf("intra-batch duplicate error = %v; want ErrDuplicateContributor", err)
	}

	// Duplicate writer across versions rejected.
	if _, err := Publish(dir, room, v1, []Contribution{c1}); !errors.Is(err, ErrDuplicateContributor) {
		t.Fatalf("cross-version duplicate error = %v; want ErrDuplicateContributor", err)
	}

	// Incremental publish merges counts and chains Previous.
	c2 := makeContrib("teacher-2", 0, TeacherVotes{2, 0, 14})
	c2.Cells[4] = TeacherVotes{10, 4, 2}
	previewV2, err := Preview(dir, room, v1, []Contribution{c2})
	if err != nil {
		t.Fatalf("Preview v2: %v", err)
	}
	v2, err := Publish(dir, room, v1, []Contribution{c2})
	if err != nil {
		t.Fatalf("Publish v2: %v", err)
	}
	if v2 != previewV2 {
		t.Fatalf("Publish v2=%s != Preview v2=%s", v2, previewV2)
	}

	// Stale base (v1 and "") rejected.
	for _, stale := range []string{"", v1} {
		if _, err := Publish(dir, room, stale, []Contribution{makeContrib("teacher-3", 0, TeacherVotes{1, 0, 0})}); !errors.Is(err, ErrStaleBase) {
			t.Fatalf("stale base %q error = %v; want ErrStaleBase", stale, err)
		}
	}

	// Open verifies immutable snapshots v1 and v2 independently of Current.
	r1, err := Open(os.DirFS(dir), room, v1)
	if err != nil {
		t.Fatalf("Open v1: %v", err)
	}
	if r1.Previous() != "" || r1.Writers() != 1 {
		t.Fatalf("v1 meta: prev=%q writers=%d", r1.Previous(), r1.Writers())
	}
	r2, err := Open(os.DirFS(dir), room, v2)
	if err != nil {
		t.Fatalf("Open v2: %v", err)
	}
	if r2.Previous() != v1 || r2.Writers() != 2 {
		t.Fatalf("v2 meta: prev=%q writers=%d", r2.Previous(), r2.Writers())
	}
	gotCell0, err := r2.Cell(0, 0)
	if err != nil || gotCell0 != (TeacherVotes{2, 1, 29}) {
		t.Fatalf("v2 cell(0,0) = %v,%v; want [2 1 29]", gotCell0, err)
	}

	// Schema isolation: base/memoria.Read MUST reject cogitamus-votes-v1 snapshots,
	// and handoff.Open MUST reject tell-abc-v1 observed outcome snapshots.
	if _, err := basememoria.Read(dir, room, v1); err == nil {
		t.Fatal("base/memoria.Read accepted a cogitamus-votes-v1 vote bank")
	}
	obsRoom := "observed-truth-v1"
	if err := os.MkdirAll(filepath.Join(dir, obsRoom), 0700); err != nil {
		t.Fatal(err)
	}
	obsJSON := []byte(`{"schema":"tell-abc-v1-eaf8b3fb40684c9f6c4bd9aa15f3c431c1500c30dce6e5c6a5483dd3afb5388f","group":"observed-truth-v1","previous":null,"writers":1,"counts":[12,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"registry":"` + strings.Repeat("a", 64) + `"}`)
	obsPin := sha256Hex(obsJSON)
	if err := os.WriteFile(filepath.Join(dir, obsRoom, obsPin+".json"), obsJSON, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(os.DirFS(dir), obsRoom, obsPin); err == nil {
		t.Fatal("handoff.Open accepted an observed tell-abc-v1 Memoria room")
	}
}

func TestTamperDetectionAndFailSafeFallback(t *testing.T) {
	dir := t.TempDir()
	room := "tamper-room"
	c := makeContrib("teacher-a", 4, TeacherVotes{0, 1, 15}) // context (1,1) prefers C (2)
	v1, err := Publish(dir, room, "", []Contribution{c})
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}

	// Bare student strongly prefers A (0) on context (1,1).
	var weights [9][3]float64
	weights[4] = [3]float64{22.998130798339844, 19.80826759338379, 17.634450912475586}
	student, err := NewLinearFrozenStudent(weights)
	if err != nil {
		t.Fatal(err)
	}
	digestBefore := student.WeightsDigest()

	// Normal verified path flips choice from A (0) to C (2).
	goodPlanner, err := NewPlannerFromDir(student, dir, room, v1, DefaultTemperature)
	if err != nil {
		t.Fatal(err)
	}
	if goodPlanner.VerifyErr() != nil {
		t.Fatalf("unexpected VerifyErr: %v", goodPlanner.VerifyErr())
	}
	goodDec, err := goodPlanner.Decide(1, 1)
	if err != nil || !goodDec.UsedTeacher || goodDec.Abstained || goodDec.Action != 2 {
		t.Fatalf("verified Decide(1,1) = %+v, err=%v; want UsedTeacher=true Action=2", goodDec, err)
	}
	if math.Abs(goodDec.Probabilities[2]-0.7775) > 0.001 {
		t.Fatalf("verified P(C) = %.6f; want ~0.7775", goodDec.Probabilities[2])
	}

	// Build tamper test cases on disk snapshots.
	origBytes, err := os.ReadFile(filepath.Join(dir, room, v1+".json"))
	if err != nil {
		t.Fatal(err)
	}
	tamperVectors := map[string][]byte{
		"one_byte_flip":     bytes.Replace(origBytes, []byte(",15,"), []byte(",14,"), 1),
		"trailing_space":    append(append([]byte(nil), origBytes...), ' '),
		"extra_field":       bytes.Replace(origBytes, []byte(`{"schema":`), []byte(`{"extra":1,"schema":`), 1),
		"duplicate_key":     bytes.Replace(origBytes, []byte(`{"schema":`), []byte(`{"writers":9,"schema":`), 1),
		"oversized_payload": bytes.Repeat([]byte(" "), maxSnapshotBytes+10),
	}
	bareProbs, bareAction, err := BareSoftmax(weights[4])
	if err != nil {
		t.Fatal(err)
	}

	for name, badBytes := range tamperVectors {
		tdir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(tdir, room), 0700); err != nil {
			t.Fatal(err)
		}
		// Write tampered bytes under the trusted pin filename v1.json.
		if err := os.WriteFile(filepath.Join(tdir, room, v1+".json"), badBytes, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(os.DirFS(tdir), room, v1); err == nil {
			t.Fatalf("%s: Open unexpectedly succeeded", name)
		}
		p, err := NewPlannerFromDir(student, tdir, room, v1, DefaultTemperature)
		if err != nil {
			t.Fatalf("%s: NewPlannerFromDir error = %v", name, err)
		}
		if p.VerifyErr() == nil {
			t.Fatalf("%s: expected non-nil VerifyErr", name)
		}
		dec, err := p.Decide(1, 1)
		if err != nil {
			t.Fatalf("%s: Decide error = %v", name, err)
		}
		if dec.UsedTeacher || !dec.Abstained || dec.FallbackReason != "tampered_or_unverified" || dec.VerifyErr == nil {
			t.Fatalf("%s: expected tamper fallback, got %+v", name, dec)
		}
		if dec.Action != bareAction || dec.Probabilities != bareProbs {
			t.Fatalf("%s: fallback diverged from bare student: got (%d,%v) want (%d,%v)", name, dec.Action, dec.Probabilities, bareAction, bareProbs)
		}
	}

	// Noncanonical JSON with matching hash (valid SHA-256 of spaced JSON) must still be rejected as ErrNonCanonical.
	nonCanon := append(append([]byte(nil), origBytes...), ' ')
	nonCanonPin := sha256Hex(nonCanon)
	if err := os.WriteFile(filepath.Join(dir, room, nonCanonPin+".json"), nonCanon, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(os.DirFS(dir), room, nonCanonPin); !errors.Is(err, ErrNonCanonical) {
		t.Fatalf("noncanonical matched-hash error = %v; want ErrNonCanonical", err)
	}

	// Signed Fari envelope round-trip + tamper fallback tests.
	r1, err := Open(os.DirFS(dir), room, v1)
	if err != nil {
		t.Fatal(err)
	}
	env, err := r1.Seal()
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	envPlanner, err := NewPlannerFromEnvelope(student, env, v1, DefaultTemperature)
	if err != nil {
		t.Fatal(err)
	}
	envDec, err := envPlanner.Decide(1, 1)
	if err != nil || !envDec.UsedTeacher || envDec.Action != 2 {
		t.Fatalf("envelope Decide = %+v, err=%v", envDec, err)
	}
	// Wrong pin and tampered envelope bytes both fail safe to bare student.
	wrongPin := strings.Repeat("b", 64)
	tamperedEnv := append([]byte(nil), env...)
	tamperedEnv[len(tamperedEnv)-2] ^= 0x01
	for name, tc := range map[string]struct {
		env []byte
		pin string
	}{
		"wrong_pin":    {env, wrongPin},
		"empty_pin":    {env, ""},
		"tampered_env": {tamperedEnv, v1},
	} {
		if _, err := OpenVoteBank(tc.env, tc.pin); err == nil {
			t.Fatalf("%s: OpenVoteBank unexpectedly succeeded", name)
		}
		p, err := NewPlannerFromEnvelope(student, tc.env, tc.pin, DefaultTemperature)
		if err != nil {
			t.Fatalf("%s: NewPlannerFromEnvelope error = %v", name, err)
		}
		dec, err := p.Decide(1, 1)
		if err != nil || dec.UsedTeacher || !dec.Abstained || dec.Action != bareAction || dec.Probabilities != bareProbs {
			t.Fatalf("%s: unexpected fallback decision %+v, err=%v", name, dec, err)
		}
	}

	// Corrupt writer registry (.ids) must fail next publish.
	if err := os.WriteFile(filepath.Join(dir, room, v1+".ids"), []byte(`["evil"]`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Publish(dir, room, v1, []Contribution{makeContrib("teacher-b", 0, TeacherVotes{1, 0, 0})}); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("corrupt registry publish error = %v; want ErrDigestMismatch", err)
	}

	// Frozen student weights must remain byte-identical.
	if student.WeightsDigest() != digestBefore {
		t.Fatal("frozen student weights mutated during handoff/tamper checks")
	}
}

func TestVisibilityPointInterruptionAndRecovery(t *testing.T) {
	t.Cleanup(func() { publishHook = nil })
	errSimulatedCrash := errors.New("simulated crash")

	// Test interruption on BOTH sides of the visibility point (<room>/current swap)
	// for both initial creation ("") and incremental update (v1 -> v2).
	for _, initial := range []bool{true, false} {
		for _, stage := range []string{"before_ids", "before_snapshot", "before_current", "after_current"} {
			name := fmt.Sprintf("initial=%v/%s", initial, stage)
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				room := "recovery-room"
				base := ""
				var baseCells [9]TeacherVotes
				if !initial {
					c0 := makeContrib("teacher-0", 0, TeacherVotes{5, 1, 0})
					var err error
					base, err = Publish(dir, room, "", []Contribution{c0})
					if err != nil {
						t.Fatalf("seed v1: %v", err)
					}
					baseCells[0] = TeacherVotes{5, 1, 0}
				}

				nextBatch := []Contribution{makeContrib("teacher-1", 0, TeacherVotes{3, 0, 12})}
				wantVersion, err := Preview(dir, room, base, nextBatch)
				if err != nil {
					t.Fatalf("Preview: %v", err)
				}

				// Inject interruption at stage.
				publishHook = func(s string) error {
					if s == stage {
						return errSimulatedCrash
					}
					return nil
				}
				_, err = Publish(dir, room, base, nextBatch)
				publishHook = nil
				if !errors.Is(err, errSimulatedCrash) {
					t.Fatalf("expected simulated crash at %s, got %v", stage, err)
				}

				// Blind retry while abandoned .publishing lock remains must fail with ErrPublisherLocked.
				if _, err := Publish(dir, room, base, nextBatch); !errors.Is(err, ErrPublisherLocked) {
					t.Fatalf("publish while locked = %v; want ErrPublisherLocked", err)
				}

				beforeVisibility := stage != "after_current"
				cur, err := Current(dir, room)
				if err != nil {
					t.Fatalf("Current after crash: %v", err)
				}
				if beforeVisibility && cur != base {
					t.Fatalf("before visibility point: current=%q want base=%q", cur, base)
				}
				if !beforeVisibility && cur != wantVersion {
					t.Fatalf("after visibility point: current=%q want new=%q", cur, wantVersion)
				}

				// Recover abandoned lock and verify consistent visible state.
				recovered, err := RecoverLock(dir, room)
				if err != nil {
					t.Fatalf("RecoverLock: %v", err)
				}

				if beforeVisibility {
					if recovered != base {
						t.Fatalf("RecoverLock before visibility = %q; want %q", recovered, base)
					}
					// Retrying with original base must succeed deterministically to wantVersion.
					got, err := Publish(dir, room, base, nextBatch)
					if err != nil {
						t.Fatalf("retry Publish after recovery: %v", err)
					}
					if got != wantVersion {
						t.Fatalf("retry Publish version=%s; want %s", got, wantVersion)
					}
				} else {
					if recovered != wantVersion {
						t.Fatalf("RecoverLock after visibility = %q; want %q", recovered, wantVersion)
					}
					// Retrying with old base MUST fail with ErrStaleBase (no double counting).
					if _, err := Publish(dir, room, base, nextBatch); !errors.Is(err, ErrStaleBase) {
						t.Fatalf("retry after visibility error = %v; want ErrStaleBase", err)
					}
				}

				// Final visible snapshot must be identical in all four crash paths.
				r, err := Open(os.DirFS(dir), room, wantVersion)
				if err != nil {
					t.Fatalf("Open final %s: %v", wantVersion, err)
				}
				wantCell0 := TeacherVotes{baseCells[0][0] + 3, baseCells[0][1], baseCells[0][2] + 12}
				gotCell0, err := r.Cell(0, 0)
				if err != nil || gotCell0 != wantCell0 {
					t.Fatalf("final cell(0,0) = %v,%v; want %v", gotCell0, err, wantCell0)
				}
			})
		}
	}
}

func TestAdaptiveMinimumDecimalPrecision(t *testing.T) {
	cases := []struct {
		name       string
		votes      TeacherVotes
		digits     int
		wantAbst   bool
		wantPlaces int
		wantLeader int
		wantLabels [3]string
	}{
		{
			name:       "unseen_auto_abstains",
			votes:      TeacherVotes{0, 0, 0},
			digits:     Auto,
			wantAbst:   true,
			wantPlaces: Auto,
			wantLeader: -1,
		},
		{
			name:       "unseen_fixed_abstains",
			votes:      TeacherVotes{0, 0, 0},
			digits:     2,
			wantAbst:   true,
			wantPlaces: Auto,
			wantLeader: -1,
		},
		{
			name:       "exact_tie_auto_abstains",
			votes:      TeacherVotes{8, 8, 0},
			digits:     Auto,
			wantAbst:   true,
			wantPlaces: Auto,
			wantLeader: -1,
		},
		{
			name:       "clear_leader_0_places",
			votes:      TeacherVotes{0, 1, 15},
			digits:     Auto,
			wantAbst:   false,
			wantPlaces: 0,
			wantLeader: 2,
			wantLabels: [3]string{"0", "6", "94"},
		},
		{
			name:       "narrow_gap_requires_2_places",
			votes:      TeacherVotes{5001, 4999, 0},
			digits:     Auto,
			wantAbst:   false,
			wantPlaces: 2,
			wantLeader: 0,
			wantLabels: [3]string{"50.01", "49.99", "0.00"},
		},
		{
			name:       "very_narrow_gap_requires_4_places",
			votes:      TeacherVotes{500001, 499999, 0},
			digits:     Auto,
			wantAbst:   false,
			wantPlaces: 4,
			wantLeader: 0,
			wantLabels: [3]string{"50.0001", "49.9999", "0.0000"},
		},
		{
			name:       "fixed_2_places",
			votes:      TeacherVotes{0, 1, 15},
			digits:     2,
			wantAbst:   false,
			wantPlaces: 2,
			wantLeader: 2,
			wantLabels: [3]string{"0.00", "6.25", "93.75"},
		},
		{
			name:       "fixed_5_places",
			votes:      TeacherVotes{1, 1, 1},
			digits:     5,
			wantAbst:   false,
			wantPlaces: 5,
			wantLeader: -1,
			wantLabels: [3]string{"33.33333", "33.33333", "33.33333"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FormatPrecision(tc.votes, tc.digits)
			if err != nil {
				t.Fatalf("FormatPrecision: %v", err)
			}
			if got.Abstained != tc.wantAbst || got.Places != tc.wantPlaces || got.Leader != tc.wantLeader || got.Labels != tc.wantLabels {
				t.Fatalf("got %+v; want abstain=%v places=%d leader=%d labels=%v", got, tc.wantAbst, tc.wantPlaces, tc.wantLeader, tc.wantLabels)
			}
		})
	}

	// FormatPrompt enforces bounded ABC history (zero raw transcripts).
	prompt, res, err := FormatPrompt("BCCBAA", TeacherVotes{0, 1, 15}, Auto)
	if err != nil || res.Abstained || !strings.Contains(prompt, "A 0%, B 6%, C 94%") {
		t.Fatalf("FormatPrompt valid = %q, %+v, %v", prompt, res, err)
	}
	if _, _, err := FormatPrompt("raw call transcript", TeacherVotes{0, 1, 15}, Auto); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("FormatPrompt accepted raw transcript text: err=%v", err)
	}

	// Unverified planner FormatAdvisoryPrompt must abstain cleanly with empty prompt.
	student, err := NewLinearFrozenStudent([9][3]float64{})
	if err != nil {
		t.Fatal(err)
	}
	badPlanner, err := NewPlannerFromDir(student, t.TempDir(), "missing-room", strings.Repeat("a", 64), DefaultTemperature)
	if err != nil {
		t.Fatal(err)
	}
	pPrompt, pRes, err := badPlanner.FormatAdvisoryPrompt("BCCBAA", Auto)
	if err != nil || pPrompt != "" || !pRes.Abstained {
		t.Fatalf("unverified FormatAdvisoryPrompt = %q, %+v, %v; want empty abstention", pPrompt, pRes, err)
	}
}

func TestUnseenContextAbstentionAndBlending(t *testing.T) {
	dir := t.TempDir()
	room := "partial-room"
	// Only cell (0,0) has votes; cell (2,2) is completely unseen [0,0,0].
	c := makeContrib("teacher-0", 0, TeacherVotes{0, 0, 16})
	v1, err := Publish(dir, room, "", []Contribution{c})
	if err != nil {
		t.Fatal(err)
	}

	var weights [9][3]float64
	weights[0] = [3]float64{3.0, 0.5, 0.2} // bare prefers A (0); teacher strongly prefers C (2)
	weights[8] = [3]float64{2.5, 1.0, 0.1} // bare prefers A (0); cell (2,2) unseen
	student, err := NewLinearFrozenStudent(weights)
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPlannerFromDir(student, dir, room, v1, DefaultTemperature)
	if err != nil {
		t.Fatal(err)
	}

	seen, err := p.Decide(0, 0)
	if err != nil || !seen.UsedTeacher || seen.Abstained || seen.Action != 2 || seen.VoteSupport != 16 {
		t.Fatalf("seen context = %+v, err=%v", seen, err)
	}

	unseen, err := p.Decide(2, 2)
	if err != nil {
		t.Fatal(err)
	}
	bareProbs, bareAction, err := BareSoftmax(weights[8])
	if err != nil {
		t.Fatal(err)
	}
	if unseen.UsedTeacher || !unseen.Abstained || unseen.FallbackReason != "unseen_context" || unseen.Action != bareAction || unseen.Probabilities != bareProbs {
		t.Fatalf("unseen context = %+v; want bare (%d,%v) with unseen_context abstention", unseen, bareAction, bareProbs)
	}

	// ScoreStudent matches unseen fallback and rejects unpinned/invalid inputs.
	r, err := Open(os.DirFS(dir), room, v1)
	if err != nil {
		t.Fatal(err)
	}
	probs, act, err := ScoreStudent(r.VoteBank(), 2, 2, weights[8], DefaultTemperature)
	if err != nil || act != bareAction || probs != bareProbs {
		t.Fatalf("ScoreStudent unseen = %v,%d,%v; want bare", probs, act, err)
	}
	if _, _, err := ScoreStudent(VoteBank{Room: room}, 0, 0, weights[0], DefaultTemperature); err == nil {
		t.Fatal("ScoreStudent accepted unpinned VoteBank")
	}
	if _, _, err := ScoreStudent(r.VoteBank(), 0, 0, [3]float64{math.NaN(), 0, 0}, DefaultTemperature); err == nil {
		t.Fatal("ScoreStudent accepted NaN logit")
	}
	if _, _, err := ScoreStudent(r.VoteBank(), 0, 0, weights[0], 0); err == nil {
		t.Fatal("ScoreStudent accepted non-positive temperature")
	}
}

func TestConcurrentReadsAndContendingPublishes(t *testing.T) {
	dir := t.TempDir()
	room := "concurrent-room"
	v1, err := Publish(dir, room, "", []Contribution{makeContrib("seed-0", 0, TeacherVotes{1, 2, 13})})
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open(os.DirFS(dir), room, v1)
	if err != nil {
		t.Fatal(err)
	}
	var weights [9][3]float64
	weights[0] = [3]float64{4.0, 1.0, 0.5}
	student, err := NewLinearFrozenStudent(weights)
	if err != nil {
		t.Fatal(err)
	}
	planner, err := NewPlannerFromDir(student, dir, room, v1, DefaultTemperature)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	// Concurrent readers & Fari sealing.
	for i := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 25 {
				dec, err := planner.Decide(0, 0)
				if err != nil || !dec.UsedTeacher || dec.Action != 2 {
					t.Errorf("reader %d Decide failed: %+v, %v", id, dec, err)
					return
				}
				cell, err := r.Cell(0, 0)
				if err != nil {
					t.Errorf("reader %d Cell: %v", id, err)
					return
				}
				if _, err := FormatPrecision(cell, Auto); err != nil {
					t.Errorf("reader %d FormatPrecision: %v", id, err)
					return
				}
				env, err := r.Seal()
				if err != nil {
					t.Errorf("reader %d Seal: %v", id, err)
					return
				}
				if _, err := OpenVoteBank(env, v1); err != nil {
					t.Errorf("reader %d OpenVoteBank: %v", id, err)
					return
				}
			}
		}(i)
	}

	// Contending publishers racing on the same base v1: exactly one must win.
	var winners atomic.Int32
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			c := makeContrib(fmt.Sprintf("racer-%d", id), 1, TeacherVotes{0, 10, 0})
			_, err := Publish(dir, room, v1, []Contribution{c})
			if err == nil {
				winners.Add(1)
				return
			}
			if !errors.Is(err, ErrPublisherLocked) && !errors.Is(err, ErrStaleBase) {
				t.Errorf("racer %d unexpected error: %v", id, err)
			}
		}(i)
	}
	wg.Wait()

	if winners.Load() != 1 {
		t.Fatalf("contending publishers winners = %d; want exactly 1", winners.Load())
	}
	cur, err := Current(dir, room)
	if err != nil || cur == "" || cur == v1 {
		t.Fatalf("post-race current = %q, err=%v", cur, err)
	}
	r2, err := Open(os.DirFS(dir), room, cur)
	if err != nil || r2.Writers() != 2 || r2.Previous() != v1 {
		t.Fatalf("post-race snapshot invalid: r2=%v err=%v", r2, err)
	}
}

type replayStats struct {
	decisions     int
	bareCorrect   int
	handoffRight  int
	swappedRight  int
	tamperedRight int
	tamperedAbst  int
	bareLoss      float64
	handoffLoss   float64
}

func runOfflineReplay(t testing.TB) replayStats {
	t.Helper()
	const (
		numRooms        = 32
		numContexts     = 9
		drawsPerContext = 4
		votesPerTeacher = 16
	)
	rng := rand.New(rand.NewPCG(20261220, 7771337))
	dir := t.TempDir()

	// Frozen student has arbitrary fixed logits with zero room-specific knowledge.
	var fixedWeights [9][3]float64
	for ctx := range numContexts {
		fixedWeights[ctx] = [3]float64{
			2.0 + 0.3*float64(ctx%3),
			1.2 + 0.4*float64((ctx+1)%3),
			0.8 + 0.5*float64((ctx+2)%3),
		}
	}
	student, err := NewLinearFrozenStudent(fixedWeights)
	if err != nil {
		t.Fatal(err)
	}
	digestBefore := student.WeightsDigest()

	favorites := make([][numContexts]int, numRooms)
	roomNames := make([]string, numRooms)
	pins := make([]string, numRooms)
	envelopes := make([][]byte, numRooms)

	for roomIdx := range numRooms {
		roomNames[roomIdx] = fmt.Sprintf("replay-room-%02d", roomIdx)
		var contrib Contribution
		contrib.ID = fmt.Sprintf("teacher-14b-r%02d", roomIdx)
		for ctx := range numContexts {
			fav := rng.IntN(3)
			favorites[roomIdx][ctx] = fav
			// Simulate 16 independent teacher forecasts from disjoint 12-sample draws
			// of the 75% favorite / 12.5% non-favorite room law (memoria/handoff/protocol.md).
			for range votesPerTeacher {
				var sample [3]int
				for range 12 {
					u := rng.Float64()
					switch {
					case u < 0.75:
						sample[fav]++
					case u < 0.875:
						sample[(fav+1)%3]++
					default:
						sample[(fav+2)%3]++
					}
				}
				best := 0
				for k := 1; k < 3; k++ {
					if sample[k] > sample[best] {
						best = k
					}
				}
				contrib.Cells[ctx][best]++
			}
		}
		pin, err := Publish(dir, roomNames[roomIdx], "", []Contribution{contrib})
		if err != nil {
			t.Fatalf("Publish %s: %v", roomNames[roomIdx], err)
		}
		pins[roomIdx] = pin
		r, err := Open(os.DirFS(dir), roomNames[roomIdx], pin)
		if err != nil {
			t.Fatalf("Open %s: %v", roomNames[roomIdx], err)
		}
		env, err := r.Seal()
		if err != nil {
			t.Fatalf("Seal %s: %v", roomNames[roomIdx], err)
		}
		envelopes[roomIdx] = env
	}

	var stats replayStats
	for roomIdx := range numRooms {
		planner, err := NewPlannerFromEnvelope(student, envelopes[roomIdx], pins[roomIdx], DefaultTemperature)
		if err != nil {
			t.Fatal(err)
		}
		swappedIdx := (roomIdx + 1) % numRooms
		swappedPlanner, err := NewPlannerFromEnvelope(student, envelopes[swappedIdx], pins[swappedIdx], DefaultTemperature)
		if err != nil {
			t.Fatal(err)
		}
		tamperedEnv := append([]byte(nil), envelopes[roomIdx]...)
		tamperedEnv[len(tamperedEnv)-2] ^= 0x01
		tamperedPlanner, err := NewPlannerFromEnvelope(student, tamperedEnv, pins[roomIdx], DefaultTemperature)
		if err != nil {
			t.Fatal(err)
		}

		for ctx := range numContexts {
			a, b := ctx/3, ctx%3
			bareLogits, err := student.Score(a, b)
			if err != nil {
				t.Fatal(err)
			}
			bareProbs, bareAct, err := BareSoftmax(bareLogits)
			if err != nil {
				t.Fatal(err)
			}
			dec, err := planner.Decide(a, b)
			if err != nil {
				t.Fatal(err)
			}
			swapDec, err := swappedPlanner.Decide(a, b)
			if err != nil {
				t.Fatal(err)
			}
			tampDec, err := tamperedPlanner.Decide(a, b)
			if err != nil {
				t.Fatal(err)
			}
			if tampDec.Action != bareAct || tampDec.Probabilities != bareProbs || !tampDec.Abstained || tampDec.UsedTeacher {
				t.Fatalf("tampered fallback mismatch at room=%d ctx=%d: %+v", roomIdx, ctx, tampDec)
			}

			fav := favorites[roomIdx][ctx]
			for range drawsPerContext {
				u := rng.Float64()
				var truth int
				switch {
				case u < 0.75:
					truth = fav
				case u < 0.875:
					truth = (fav + 1) % 3
				default:
					truth = (fav + 2) % 3
				}
				stats.decisions++
				if bareAct == truth {
					stats.bareCorrect++
				}
				if dec.Action == truth {
					stats.handoffRight++
				}
				if swapDec.Action == truth {
					stats.swappedRight++
				}
				if tampDec.Action == truth {
					stats.tamperedRight++
				}
				if tampDec.Abstained {
					stats.tamperedAbst++
				}
				stats.bareLoss += -math.Log(max(bareProbs[truth], 1e-12))
				stats.handoffLoss += -math.Log(max(dec.Probabilities[truth], 1e-12))
			}
		}
	}

	if student.WeightsDigest() != digestBefore {
		t.Fatal("frozen student weights changed during offline replay")
	}
	stats.bareLoss /= float64(stats.decisions)
	stats.handoffLoss /= float64(stats.decisions)
	return stats
}

func TestOfflineReplayAccuracyLift(t *testing.T) {
	stats := runOfflineReplay(t)
	if stats.decisions != 1152 {
		t.Fatalf("decisions = %d; want 1152", stats.decisions)
	}
	bareAcc := float64(stats.bareCorrect) / float64(stats.decisions)
	handoffAcc := float64(stats.handoffRight) / float64(stats.decisions)
	swappedAcc := float64(stats.swappedRight) / float64(stats.decisions)
	t.Logf("offline replay (N=%d): bare=%d (%.2f%%, loss=%.3f) handoff=%d (%.2f%%, loss=%.3f) swapped=%d (%.2f%%) tampered_fallback=%d/%d (abstained=%d)",
		stats.decisions,
		stats.bareCorrect, 100*bareAcc, stats.bareLoss,
		stats.handoffRight, 100*handoffAcc, stats.handoffLoss,
		stats.swappedRight, 100*swappedAcc,
		stats.tamperedRight, stats.decisions, stats.tamperedAbst)

	// Prove strong accuracy lift and lower log loss with frozen weights.
	if handoffAcc-bareAcc < 0.30 {
		t.Fatalf("insufficient accuracy lift: handoff=%.4f bare=%.4f", handoffAcc, bareAcc)
	}
	if stats.handoffLoss >= stats.bareLoss {
		t.Fatalf("handoff log loss %.4f not lower than bare %.4f", stats.handoffLoss, stats.bareLoss)
	}
	// Prove room specificity: swapped-room pin must not beat correct-room pin.
	if handoffAcc-swappedAcc < 0.25 {
		t.Fatalf("insufficient room specificity: handoff=%.4f swapped=%.4f", handoffAcc, swappedAcc)
	}
	// Prove tamper fail-safe matches bare frozen student identically.
	if stats.tamperedRight != stats.bareCorrect || stats.tamperedAbst != stats.decisions {
		t.Fatalf("tampered fallback failed to match bare student: tampered=%d bare=%d abst=%d", stats.tamperedRight, stats.bareCorrect, stats.tamperedAbst)
	}
}

func BenchmarkOfflineReplay(b *testing.B) {
	for b.Loop() {
		stats := runOfflineReplay(b)
		if stats.handoffRight <= stats.bareCorrect {
			b.Fatalf("expected accuracy lift, got handoff=%d bare=%d", stats.handoffRight, stats.bareCorrect)
		}
	}
}
