package sealed

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

func sampleBundle() SealedBundle {
	return SealedBundle{
		BundleID:        "bundle-01",
		WorldID:         "world-cam-01",
		ContractVersion: "v1",
		Probes: []PublicProbe{
			{
				ProbeID:      "p-001",
				Prompt:       "Which side did the cup finish on in the primary camera coordinates?",
				DeadlineTick: 10,
			},
			{
				ProbeID:      "p-002",
				Prompt:       "Which object was to the left of the green bottle at tick 2?",
				DeadlineTick: 10,
			},
		},
		AnswerKey: SealedAnswerKey{
			KeyID:           "key-secret-01",
			WorldID:         "world-cam-01",
			ContractVersion: "v1",
			Salt:            "nonce-9f8e7d6c",
			Probes: []ProbeTruth{
				{
					ProbeID:               "p-001",
					Prompt:                "Which side did the cup finish on in the primary camera coordinates?",
					DeadlineTick:          10,
					Answerable:            true,
					ExpectedAnswer:        "bottom",
					ExpectedFields:        map[string]string{"object": "cup", "position": "bottom", "color": "crimson"},
					AcceptableSupportSets: [][]string{{"obs-primary-6"}, {"obs-alt-6", "obs-transform-1"}},
					Category:              "join",
					HiddenCause:           "mirrored_alt_camera",
					RequiredPostDamage:    true,
				},
				{
					ProbeID:               "p-002",
					Prompt:                "Which object was to the left of the green bottle at tick 2?",
					DeadlineTick:          10,
					Answerable:            false,
					ExpectedAnswer:        "",
					AcceptableSupportSets: nil,
					Category:              "unsupported",
					HiddenCause:           "absent_object_in_world",
					RequiredPostDamage:    false,
				},
			},
		},
		FaultSchedule: SealedFaultSchedule{
			ScheduleID:      "sched-secret-01",
			WorldID:         "world-cam-01",
			ContractVersion: "v1",
			Regime:          "shared_noise_plus_slot_loss",
			Salt:            "sched-nonce-1234",
			Events: []FaultEvent{
				{
					EventID:    "fault-01",
					Kind:       "worker_loss",
					TargetSlot: "slot-P",
					StartTick:  3,
					EndTick:    6,
					Severity:   1.0,
					Seed:       42,
					Label:      "primary_observer_offline",
					Params:     map[string]string{"mode": "hard_stop", "preserve_prefix": "true"},
				},
				{
					EventID:    "fault-02",
					Kind:       "observation_noise",
					TargetSlot: "slot-A",
					StartTick:  2,
					EndTick:    5,
					Severity:   0.2,
					Seed:       99,
					Label:      "shared_position_flip",
					Params:     map[string]string{"axis": "horizontal", "rate": "0.2"},
				},
			},
		},
	}
}

func TestSealedAnswerKeyCommitmentAndVerify(t *testing.T) {
	b := sampleBundle()
	key := b.AnswerKey

	digest := key.CommitmentDigest()
	if len(digest) != 64 {
		t.Fatalf("expected 64-char sha256 hex digest, got %d (%q)", len(digest), digest)
	}
	if !key.VerifyCommitment(digest) {
		t.Fatal("VerifyCommitment returned false for valid digest")
	}

	// Deterministic across repeated calls and map construction order.
	if got := key.CommitmentDigest(); got != digest {
		t.Fatalf("CommitmentDigest non-deterministic: %q != %q", got, digest)
	}
	reorderedMapKey := key.Clone()
	reorderedMapKey.Probes[0].ExpectedFields = map[string]string{
		"color":    "crimson",
		"position": "bottom",
		"object":   "cup",
	}
	if !reorderedMapKey.VerifyCommitment(digest) {
		t.Fatal("ExpectedFields map insertion order changed CommitmentDigest")
	}

	// JSON round-trip preserves commitment verification (including nil vs empty).
	raw, err := json.Marshal(key)
	if err != nil {
		t.Fatalf("marshal answer key: %v", err)
	}
	var roundTripped SealedAnswerKey
	if err := json.Unmarshal(raw, &roundTripped); err != nil {
		t.Fatalf("unmarshal answer key: %v", err)
	}
	if !roundTripped.VerifyCommitment(digest) {
		t.Fatal("JSON round-tripped answer key failed VerifyCommitment")
	}

	// Reject empty, malformed, and single-char tampered digests.
	if key.VerifyCommitment("") {
		t.Fatal("accepted empty digest")
	}
	if key.VerifyCommitment("not-a-digest") {
		t.Fatal("accepted malformed digest")
	}
	badHex := "0" + digest[1:]
	if digest[0] == '0' {
		badHex = "1" + digest[1:]
	}
	if key.VerifyCommitment(badHex) {
		t.Fatal("accepted mutated digest")
	}

	// Reject any tampering to key fields.
	mutations := []struct {
		name string
		edit func(*SealedAnswerKey)
	}{
		{"expected_answer", func(k *SealedAnswerKey) { k.Probes[0].ExpectedAnswer = "top" }},
		{"answerable", func(k *SealedAnswerKey) { k.Probes[1].Answerable = true }},
		{"expected_fields", func(k *SealedAnswerKey) { k.Probes[0].ExpectedFields["position"] = "top" }},
		{"support_sets", func(k *SealedAnswerKey) { k.Probes[0].AcceptableSupportSets[0][0] = "obs-evil" }},
		{"salt", func(k *SealedAnswerKey) { k.Salt = "other-salt" }},
		{"world_id", func(k *SealedAnswerKey) { k.WorldID = "world-cam-02" }},
		{"hidden_cause", func(k *SealedAnswerKey) { k.Probes[0].HiddenCause = "changed" }},
		{"post_damage", func(k *SealedAnswerKey) { k.Probes[0].RequiredPostDamage = false }},
	}
	for _, tc := range mutations {
		mutated := key.Clone()
		tc.edit(&mutated)
		if mutated.VerifyCommitment(digest) {
			t.Fatalf("mutation %q did not invalidate commitment", tc.name)
		}
	}
}

func TestSealedFaultScheduleDigestAndVerify(t *testing.T) {
	b := sampleBundle()
	sched := b.FaultSchedule

	digest := sched.ScheduleDigest()
	if len(digest) != 64 {
		t.Fatalf("expected 64-char sha256 hex digest, got %d (%q)", len(digest), digest)
	}
	if !sched.VerifySchedule(digest) {
		t.Fatal("VerifySchedule returned false for valid digest")
	}

	// Canonical -0.0 vs +0.0 severity.
	negZero := sched.Clone()
	negZero.Events[0].Severity = math.Copysign(0, -1)
	posZero := sched.Clone()
	posZero.Events[0].Severity = 0
	if negZero.ScheduleDigest() != posZero.ScheduleDigest() {
		t.Fatal("-0.0 and +0.0 severities produced different schedule digests")
	}

	// Domain separation between answer key and fault schedule.
	emptyKey := SealedAnswerKey{KeyID: "same", WorldID: "w1", Salt: "s1"}
	emptySched := SealedFaultSchedule{ScheduleID: "same", WorldID: "w1", Salt: "s1"}
	if emptyKey.CommitmentDigest() == emptySched.ScheduleDigest() {
		t.Fatal("answer key and fault schedule digests must be domain-separated")
	}

	// Tampering any fault event invalidates ScheduleDigest.
	mutations := []struct {
		name string
		edit func(*SealedFaultSchedule)
	}{
		{"event_kind", func(s *SealedFaultSchedule) { s.Events[0].Kind = "delay" }},
		{"target_slot", func(s *SealedFaultSchedule) { s.Events[0].TargetSlot = "slot-D" }},
		{"start_tick", func(s *SealedFaultSchedule) { s.Events[0].StartTick = 4 }},
		{"end_tick", func(s *SealedFaultSchedule) { s.Events[0].EndTick = 5 }},
		{"severity", func(s *SealedFaultSchedule) { s.Events[1].Severity = 0.4 }},
		{"seed", func(s *SealedFaultSchedule) { s.Events[1].Seed = 100 }},
		{"label", func(s *SealedFaultSchedule) { s.Events[0].Label = "other" }},
		{"params", func(s *SealedFaultSchedule) { s.Events[1].Params["axis"] = "vertical" }},
		{"regime", func(s *SealedFaultSchedule) { s.Regime = "clean" }},
	}
	for _, tc := range mutations {
		mutated := sched.Clone()
		tc.edit(&mutated)
		if mutated.VerifySchedule(digest) {
			t.Fatalf("mutation %q did not invalidate schedule digest", tc.name)
		}
	}
}

func TestSealedBundleStripForWorkerBlinding(t *testing.T) {
	b := sampleBundle()
	if err := b.Validate(); err != nil {
		t.Fatalf("Validate failed on valid bundle: %v", err)
	}

	public := b.StripForWorker()
	if len(public) != 2 {
		t.Fatalf("expected 2 public probes, got %d", len(public))
	}
	if public[0].ProbeID != "p-001" || public[1].ProbeID != "p-002" {
		t.Fatalf("unexpected probe IDs: %+v", public)
	}

	// Serialize public probes and prove zero truth/fault leakage.
	rawBytes, err := json.Marshal(public)
	if err != nil {
		t.Fatalf("marshal public probes: %v", err)
	}
	raw := string(rawBytes)
	forbiddenSubstrings := []string{
		"bottom",
		"crimson",
		"obs-primary-6",
		"obs-alt-6",
		"mirrored_alt_camera",
		"absent_object_in_world",
		"answerable",
		"expected",
		"acceptable_support_sets",
		"unsupported",
		"required_post_damage",
		"key-secret-01",
		"nonce-9f8e7d6c",
		"fault-01",
		"worker_loss",
		"slot-P",
		"primary_observer_offline",
		"shared_position_flip",
		"shared_noise_plus_slot_loss",
		"sched-secret-01",
	}
	for _, secret := range forbiddenSubstrings {
		if strings.Contains(raw, secret) {
			t.Fatalf("StripForWorker leaked forbidden token %q in JSON: %s", secret, raw)
		}
	}

	// Mutating stripped output must not mutate SealedBundle.
	public[0].Prompt = "tampered"
	if b.Probes[0].Prompt == "tampered" {
		t.Fatal("mutating StripForWorker output mutated source SealedBundle")
	}

	// StripForWorker also derives public probes when Probes is omitted.
	derivedBundle := b
	derivedBundle.Probes = nil
	derived := derivedBundle.StripForWorker()
	if !slices.Equal(derived, b.Probes) {
		t.Fatalf("derived probes mismatch: got %+v, want %+v", derived, b.Probes)
	}

	// Identical public probes can coexist with different sealed answer keys and fault schedules.
	altBundle := sampleBundle()
	altBundle.AnswerKey.Probes[0].ExpectedAnswer = "top"
	altBundle.AnswerKey.Probes[0].ExpectedFields["position"] = "top"
	altBundle.AnswerKey.Probes[1].Answerable = true
	altBundle.AnswerKey.Probes[1].ExpectedAnswer = "cup"
	altBundle.FaultSchedule.Events[0].TargetSlot = "slot-C"
	if !slices.Equal(altBundle.StripForWorker(), b.StripForWorker()) {
		t.Fatal("different sealed keys altered worker-facing public probes")
	}
	if altBundle.AnswerKey.CommitmentDigest() == b.AnswerKey.CommitmentDigest() {
		t.Fatal("different answer keys produced identical commitment digest")
	}
	if altBundle.FaultSchedule.ScheduleDigest() == b.FaultSchedule.ScheduleDigest() {
		t.Fatal("different fault schedules produced identical schedule digest")
	}
}

func TestSealedBundleValidateErrors(t *testing.T) {
	cases := []struct {
		name string
		edit func(*SealedBundle)
	}{
		{"missing_world_id", func(b *SealedBundle) { b.WorldID = "   " }},
		{"mismatched_key_world", func(b *SealedBundle) { b.AnswerKey.WorldID = "other" }},
		{"mismatched_sched_world", func(b *SealedBundle) { b.FaultSchedule.WorldID = "other" }},
		{"duplicate_truth_probe", func(b *SealedBundle) {
			b.AnswerKey.Probes[1].ProbeID = b.AnswerKey.Probes[0].ProbeID
		}},
		{"missing_truth_for_public_probe", func(b *SealedBundle) {
			b.Probes = append(b.Probes, PublicProbe{ProbeID: "p-missing", Prompt: "?"})
		}},
		{"duplicate_fault_event", func(b *SealedBundle) {
			b.FaultSchedule.Events[1].EventID = b.FaultSchedule.Events[0].EventID
		}},
		{"invalid_tick_range", func(b *SealedBundle) {
			b.FaultSchedule.Events[0].StartTick = 7
			b.FaultSchedule.Events[0].EndTick = 5
		}},
		{"negative_severity", func(b *SealedBundle) {
			b.FaultSchedule.Events[0].Severity = -0.1
		}},
		{"nan_severity", func(b *SealedBundle) {
			b.FaultSchedule.Events[0].Severity = math.NaN()
		}},
	}
	for _, tc := range cases {
		b := sampleBundle()
		tc.edit(&b)
		if err := b.Validate(); err == nil {
			t.Errorf("case %q: expected validation error, got nil", tc.name)
		}
	}
}
