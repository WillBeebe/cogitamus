package supportpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
)

func TestFariSourceDigestMatchesPolicyFile(t *testing.T) {
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	if got := hex.EncodeToString(sum[:]); got != FariSourceDigest {
		t.Fatalf("policy.fari SHA-256 = %s, want FariSourceDigest %s", got, FariSourceDigest)
	}
}

func TestClassifyAdviceSelectionPrecedence(t *testing.T) {
	base := SelectionInput{
		HasSupport:          true,
		SupportValid:        true,
		ArtifactVerified:    true,
		IdentityRevoked:     false,
		AuthorityTrusted:    true,
		PolicyMatch:         true,
		SchemaIsolated:      true,
		HasConflict:         false,
		SupportComplete:     true,
		StaleRevision:       false,
		GenerationRollback:  false,
		ExplicitlyRevoked:   false,
		FrozenWeightsIntact: true,
		HasCellSupport:      true,
	}
	dec, err := TryClassifyAdviceSelection(base)
	if err != nil || !dec.Eligible || dec.Quarantine || dec.HistoricalOnly || dec.Code != "eligible" {
		t.Fatalf("base = (%+v, %v), want eligible", dec, err)
	}

	cases := []struct {
		name           string
		mutate         func(*SelectionInput)
		wantCode       string
		wantQuarantine bool
		wantHistorical bool
	}{
		{"absent_support_verified_legacy", func(in *SelectionInput) { in.HasSupport = false }, "absent_support", true, true},
		{"absent_support_unverified", func(in *SelectionInput) { in.HasSupport = false; in.ArtifactVerified = false }, "absent_support", true, false},
		{"invalid_support_verified", func(in *SelectionInput) { in.SupportValid = false }, "invalid_support", true, true},
		{"artifact_mismatch", func(in *SelectionInput) { in.ArtifactVerified = false }, "artifact_mismatch", true, false},
		{"revoked_identity_beats_untrusted", func(in *SelectionInput) { in.IdentityRevoked = true; in.AuthorityTrusted = false }, "revoked_identity", true, true},
		{"untrusted_authority", func(in *SelectionInput) { in.AuthorityTrusted = false }, "untrusted_authority", true, true},
		{"policy_mismatch", func(in *SelectionInput) { in.PolicyMatch = false }, "policy_mismatch", true, true},
		{"schema_isolation", func(in *SelectionInput) { in.SchemaIsolated = false }, "schema_isolation_violation", true, true},
		{"conflict_beats_absent_and_stale", func(in *SelectionInput) { in.HasConflict = true; in.SupportComplete = false; in.StaleRevision = true }, "conflict", true, true},
		{"incomplete_support", func(in *SelectionInput) { in.SupportComplete = false }, "absent_support", true, true},
		{"stale_revision", func(in *SelectionInput) { in.StaleRevision = true }, "stale_revision", true, true},
		{"explicitly_revoked", func(in *SelectionInput) { in.ExplicitlyRevoked = true }, "stale_revision", true, true},
		{"generation_rollback", func(in *SelectionInput) { in.GenerationRollback = true }, "generation_rollback", true, true},
		{"weights_mutated", func(in *SelectionInput) { in.FrozenWeightsIntact = false }, "weights_mutated", true, false},
		{"unseen_context_not_quarantined", func(in *SelectionInput) { in.HasCellSupport = false }, "unseen_context", false, false},
	}
	for _, tc := range cases {
		in := base
		tc.mutate(&in)
		got, err := TryClassifyAdviceSelection(in)
		if err != nil {
			t.Fatalf("%s: err=%v", tc.name, err)
		}
		if got.Eligible || got.Code != tc.wantCode || got.Quarantine != tc.wantQuarantine || got.HistoricalOnly != tc.wantHistorical {
			t.Errorf("%s: got %+v, want code=%s q=%v h=%v", tc.name, got, tc.wantCode, tc.wantQuarantine, tc.wantHistorical)
		}
	}
}

func TestSourceIsolationAndGenerationRules(t *testing.T) {
	okIn := IsolationInput{SchemaIsObserved: true, InputIsObserved: true, RoomsDistinct: true}
	if d, err := TryCheckSourceIsolation(okIn); err != nil || !d.Allowed || d.Code != "ok" {
		t.Fatalf("okIn = (%+v, %v)", d, err)
	}
	for _, tc := range []struct {
		name string
		in   IsolationInput
		code string
	}{
		{"room_alias", IsolationInput{SchemaIsObserved: true, InputIsObserved: true, RoomsDistinct: false}, "room_alias_violation"},
		{"votes_schema", IsolationInput{SchemaIsVotesV1: true, InputIsObserved: true, RoomsDistinct: true}, "vote_bank_in_observed_source"},
		{"teacher_vote", IsolationInput{SchemaIsObserved: true, InputIsTeacherVote: true, RoomsDistinct: true}, "non_observed_input_rejected"},
		{"forecast", IsolationInput{SchemaIsObserved: true, InputIsForecast: true, RoomsDistinct: true}, "non_observed_input_rejected"},
		{"held_out", IsolationInput{SchemaIsObserved: true, InputIsHeldOut: true, RoomsDistinct: true}, "non_observed_input_rejected"},
		{"unknown", IsolationInput{RoomsDistinct: true}, "unknown_source_kind"},
	} {
		d, err := TryCheckSourceIsolation(tc.in)
		if err != nil || d.Allowed || d.Code != tc.code {
			t.Errorf("%s: got (%+v, %v), want allowed=false code=%s", tc.name, d, err, tc.code)
		}
	}

	if got, err := TryAdmitRevocation(3, 2); err != nil || got != 3 {
		t.Fatalf("AdmitRevocation(3,2) = (%d,%v)", got, err)
	}
	if got, err := TryAdmitRevocation(3, 5); err != nil || got != 5 {
		t.Fatalf("AdmitRevocation(3,5) = (%d,%v)", got, err)
	}
	if ok, _ := TryCanRegisterGeneration(0, 0, 0); ok {
		t.Fatal("gen 0 allowed")
	}
	if ok, _ := TryCanRegisterGeneration(2, 2, 0); ok {
		t.Fatal("gen 2 == max allowed")
	}
	if ok, _ := TryCanRegisterGeneration(2, 1, 2); ok {
		t.Fatal("gen 2 == revoked allowed")
	}
	if ok, _ := TryCanRegisterGeneration(3, 2, 2); !ok {
		t.Fatal("gen 3 rejected")
	}
}
