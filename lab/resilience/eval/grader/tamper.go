package grader

import (
	"crypto/subtle"
	"errors"
	"fmt"

	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// ErrTamperDetected indicates an archive commitment, schedule digest, canonical
// contract digest, or cross-record binding failed verification.
var ErrTamperDetected = errors.New("grader: archive tamper or integrity check failed")

// ArchiveDigests stores pinned SHA-256 commitments and canonical contract digests
// for tamper verification of a complete or partial experiment archive.
type ArchiveDigests struct {
	ManifestDigest         string            `json:"manifest_digest,omitempty"`
	PlanDigest             string            `json:"plan_digest,omitempty"`
	AnswerKeyCommitment    string            `json:"answer_key_commitment,omitempty"`
	FaultScheduleDigest    string            `json:"fault_schedule_digest,omitempty"`
	ObservationDigests     map[string]string `json:"observation_digests,omitempty"`
	EstimateDigests        map[string]string `json:"estimate_digests,omitempty"`
	ChallengeDigests       map[string]string `json:"challenge_digests,omitempty"`
	AnswerDigests          map[string]string `json:"answer_digests,omitempty"`
	ReceiptDigests         map[string]string `json:"receipt_digests,omitempty"`
	ResolutionDigests      map[string]string `json:"resolution_digests,omitempty"`
	PracticeOutcomeDigests map[string]string `json:"practice_outcome_digests,omitempty"`
}

// Archive bundles experiment records alongside their expected SHA-256 commitments
// and canonical digests.
type Archive struct {
	Manifest         *spec.Manifest              `json:"manifest,omitempty"`
	Plan             *spec.RunPlan               `json:"plan,omitempty"`
	Bundle           *sealed.SealedBundle        `json:"bundle,omitempty"`
	AnswerKey        *sealed.SealedAnswerKey     `json:"answer_key,omitempty"`
	FaultSchedule    *sealed.SealedFaultSchedule `json:"fault_schedule,omitempty"`
	Observations     []spec.Observation          `json:"observations,omitempty"`
	Estimates        []spec.Estimate             `json:"estimates,omitempty"`
	Challenges       []spec.Challenge            `json:"challenges,omitempty"`
	Answers          []spec.ViewAnswer           `json:"answers,omitempty"`
	Receipts         []spec.Receipt              `json:"receipts,omitempty"`
	Resolutions      []spec.Resolution           `json:"resolutions,omitempty"`
	PracticeOutcomes []spec.PracticeOutcome      `json:"practice_outcomes,omitempty"`
	Digests          ArchiveDigests              `json:"digests"`
}

// CanonicalPayloads holds raw canonical JSON payloads (verified via
// spec.DecodeCanonical) alongside raw SHA-256 commitments for strict
// byte-level archive tamper verification.
type CanonicalPayloads struct {
	PlanJSON        []byte
	AnswerJSONs     map[string][]byte // question_id -> canonical ViewAnswer JSON
	ReceiptJSONs    map[string][]byte // event_id -> canonical Receipt JSON
	ResolutionJSONs map[string][]byte // question_id -> canonical Resolution JSON
}

// SealArchive computes and returns ArchiveDigests for all populated fields of a.
func SealArchive(a Archive) (ArchiveDigests, error) {
	var d ArchiveDigests
	if a.Manifest != nil {
		if err := spec.VerifyManifest(*a.Manifest); err != nil {
			return ArchiveDigests{}, fmt.Errorf("%w: manifest: %v", ErrTamperDetected, err)
		}
		md, err := a.Manifest.Digest()
		if err != nil {
			return ArchiveDigests{}, fmt.Errorf("%w: manifest digest: %v", ErrTamperDetected, err)
		}
		d.ManifestDigest = md
	}
	if a.Plan != nil {
		pd, err := a.Plan.Digest()
		if err != nil {
			return ArchiveDigests{}, fmt.Errorf("%w: run_plan digest: %v", ErrTamperDetected, err)
		}
		d.PlanDigest = pd
	}
	ak := a.AnswerKey
	fs := a.FaultSchedule
	if a.Bundle != nil {
		if err := a.Bundle.Validate(); err != nil {
			return ArchiveDigests{}, fmt.Errorf("%w: sealed bundle: %v", ErrTamperDetected, err)
		}
		if ak == nil {
			cp := a.Bundle.AnswerKey
			ak = &cp
		}
		if fs == nil {
			cp := a.Bundle.FaultSchedule
			fs = &cp
		}
	}
	if ak != nil {
		d.AnswerKeyCommitment = ak.CommitmentDigest()
	}
	if fs != nil {
		d.FaultScheduleDigest = fs.ScheduleDigest()
	}
	var err error
	if d.ObservationDigests, err = sealSlice(a.Observations, func(o spec.Observation) string { return o.ID }); err != nil {
		return ArchiveDigests{}, fmt.Errorf("%w: observations: %v", ErrTamperDetected, err)
	}
	if d.EstimateDigests, err = sealSlice(a.Estimates, func(e spec.Estimate) string { return e.RevisionID }); err != nil {
		return ArchiveDigests{}, fmt.Errorf("%w: estimates: %v", ErrTamperDetected, err)
	}
	if d.ChallengeDigests, err = sealSlice(a.Challenges, func(c spec.Challenge) string { return c.ChallengeID }); err != nil {
		return ArchiveDigests{}, fmt.Errorf("%w: challenges: %v", ErrTamperDetected, err)
	}
	if d.AnswerDigests, err = sealSlice(a.Answers, func(v spec.ViewAnswer) string { return v.QuestionID }); err != nil {
		return ArchiveDigests{}, fmt.Errorf("%w: answers: %v", ErrTamperDetected, err)
	}
	if d.ReceiptDigests, err = sealSlice(a.Receipts, func(r spec.Receipt) string { return r.EventID }); err != nil {
		return ArchiveDigests{}, fmt.Errorf("%w: receipts: %v", ErrTamperDetected, err)
	}
	if d.ResolutionDigests, err = sealSlice(a.Resolutions, func(r spec.Resolution) string { return r.QuestionID }); err != nil {
		return ArchiveDigests{}, fmt.Errorf("%w: resolutions: %v", ErrTamperDetected, err)
	}
	if d.PracticeOutcomeDigests, err = sealSlice(a.PracticeOutcomes, func(po spec.PracticeOutcome) string { return po.OutcomeID }); err != nil {
		return ArchiveDigests{}, fmt.Errorf("%w: practice_outcomes: %v", ErrTamperDetected, err)
	}
	return d, nil
}

// VerifyArchive checks cryptographic commitments and canonical SHA-256 digests
// across the entire archive:
//   - Manifest (if present) against spec.VerifyManifest and ManifestDigest
//   - RunPlan canonical digest and FaultScheduleDigest/ManifestDigest bindings
//   - SealedAnswerKey.VerifyCommitment (constant-time)
//   - SealedFaultSchedule.VerifySchedule (constant-time)
//   - ViewAnswer, Receipt, Observation, Estimate, Challenge, Resolution, PracticeOutcome canonical SHA-256 digests
//   - Observation lineage roots and Receipt parent-event integrity
func VerifyArchive(a Archive) error {
	if a.Manifest == nil && a.Plan == nil && a.Bundle == nil && a.AnswerKey == nil && a.FaultSchedule == nil &&
		len(a.Observations) == 0 && len(a.Estimates) == 0 && len(a.Challenges) == 0 &&
		len(a.Answers) == 0 && len(a.Receipts) == 0 && len(a.Resolutions) == 0 && len(a.PracticeOutcomes) == 0 {
		return fmt.Errorf("%w: archive contains no records", ErrTamperDetected)
	}
	ak, fs, err := resolveAndVerifySealed(a)
	if err != nil {
		return err
	}
	if err := verifyManifestAndPlan(a, ak, fs); err != nil {
		return err
	}
	if err := verifyTypedCollection("observation", a.Observations, a.Digests.ObservationDigests, false, func(o spec.Observation) string { return o.ID }); err != nil {
		return err
	}
	if len(a.Observations) > 0 {
		obsIDs := make([]string, len(a.Observations))
		for i, o := range a.Observations {
			obsIDs[i] = o.ID
		}
		if _, err := spec.DerivedRoots(a.Observations, obsIDs...); err != nil {
			return fmt.Errorf("%w: observation lineage invalid: %v", ErrTamperDetected, err)
		}
	}
	if err := verifyTypedCollection("estimate", a.Estimates, a.Digests.EstimateDigests, false, func(e spec.Estimate) string { return e.RevisionID }); err != nil {
		return err
	}
	if err := verifyTypedCollection("challenge", a.Challenges, a.Digests.ChallengeDigests, false, func(c spec.Challenge) string { return c.ChallengeID }); err != nil {
		return err
	}
	if err := verifyTypedCollection("view_answer", a.Answers, a.Digests.AnswerDigests, true, func(v spec.ViewAnswer) string { return v.QuestionID }); err != nil {
		return err
	}
	if err := verifyTypedCollection("receipt", a.Receipts, a.Digests.ReceiptDigests, true, func(r spec.Receipt) string { return r.EventID }); err != nil {
		return err
	}
	if err := verifyReceiptLineage(a.Receipts); err != nil {
		return err
	}
	if err := verifyTypedCollection("resolution", a.Resolutions, a.Digests.ResolutionDigests, false, func(r spec.Resolution) string { return r.QuestionID }); err != nil {
		return err
	}
	if err := verifyTypedCollection("practice_outcome", a.PracticeOutcomes, a.Digests.PracticeOutcomeDigests, false, func(po spec.PracticeOutcome) string { return po.OutcomeID }); err != nil {
		return err
	}
	return nil
}

// VerifyCanonicalPayloads verifies raw canonical JSON payloads using
// spec.DecodeCanonical (rejecting noncanonical whitespace, unsorted keys,
// duplicate keys, unknown fields, and validation errors) and verifies their
// SHA-256 digests against digests.
func VerifyCanonicalPayloads(p CanonicalPayloads, digests ArchiveDigests) error {
	if len(p.PlanJSON) > 0 {
		var plan spec.RunPlan
		if err := spec.DecodeCanonical(p.PlanJSON, &plan); err != nil {
			return fmt.Errorf("%w: canonical run_plan decode failed: %v", ErrTamperDetected, err)
		}
		if !constantTimeDigestEqual(spec.SHA256Hex(p.PlanJSON), digests.PlanDigest) {
			return fmt.Errorf("%w: canonical run_plan sha256 mismatch", ErrTamperDetected)
		}
	} else if digests.PlanDigest != "" {
		return fmt.Errorf("%w: missing canonical run_plan payload for pinned digest", ErrTamperDetected)
	}

	if err := verifyCanonicalMap[spec.ViewAnswer]("view_answer", p.AnswerJSONs, digests.AnswerDigests, func(v spec.ViewAnswer) string { return v.QuestionID }); err != nil {
		return err
	}
	if err := verifyCanonicalMap[spec.Receipt]("receipt", p.ReceiptJSONs, digests.ReceiptDigests, func(r spec.Receipt) string { return r.EventID }); err != nil {
		return err
	}
	if err := verifyCanonicalMap[spec.Resolution]("resolution", p.ResolutionJSONs, digests.ResolutionDigests, func(r spec.Resolution) string { return r.QuestionID }); err != nil {
		return err
	}
	return nil
}

func resolveAndVerifySealed(a Archive) (*sealed.SealedAnswerKey, *sealed.SealedFaultSchedule, error) {
	ak := a.AnswerKey
	fs := a.FaultSchedule
	if a.Bundle != nil {
		if err := a.Bundle.Validate(); err != nil {
			return nil, nil, fmt.Errorf("%w: sealed bundle invalid: %v", ErrTamperDetected, err)
		}
		if ak == nil {
			cp := a.Bundle.AnswerKey
			ak = &cp
		} else if ak.CommitmentDigest() != a.Bundle.AnswerKey.CommitmentDigest() {
			return nil, nil, fmt.Errorf("%w: answer_key disagrees with sealed bundle", ErrTamperDetected)
		}
		if fs == nil {
			cp := a.Bundle.FaultSchedule
			fs = &cp
		} else if fs.ScheduleDigest() != a.Bundle.FaultSchedule.ScheduleDigest() {
			return nil, nil, fmt.Errorf("%w: fault_schedule disagrees with sealed bundle", ErrTamperDetected)
		}
	}
	if ak != nil {
		if !ak.VerifyCommitment(a.Digests.AnswerKeyCommitment) {
			return nil, nil, fmt.Errorf("%w: SealedAnswerKey commitment verification failed", ErrTamperDetected)
		}
	} else if a.Digests.AnswerKeyCommitment != "" {
		return nil, nil, fmt.Errorf("%w: missing SealedAnswerKey for pinned commitment", ErrTamperDetected)
	}
	if fs != nil {
		if !fs.VerifySchedule(a.Digests.FaultScheduleDigest) {
			return nil, nil, fmt.Errorf("%w: SealedFaultSchedule digest verification failed", ErrTamperDetected)
		}
	} else if a.Digests.FaultScheduleDigest != "" {
		return nil, nil, fmt.Errorf("%w: missing SealedFaultSchedule for pinned schedule digest", ErrTamperDetected)
	}
	return ak, fs, nil
}

func verifyManifestAndPlan(a Archive, ak *sealed.SealedAnswerKey, fs *sealed.SealedFaultSchedule) error {
	if a.Manifest != nil {
		if err := spec.VerifyManifest(*a.Manifest); err != nil {
			return fmt.Errorf("%w: manifest verification failed: %v", ErrTamperDetected, err)
		}
		got, err := a.Manifest.Digest()
		if err != nil {
			return fmt.Errorf("%w: manifest digest failed: %v", ErrTamperDetected, err)
		}
		if !constantTimeDigestEqual(got, a.Digests.ManifestDigest) {
			return fmt.Errorf("%w: manifest digest mismatch", ErrTamperDetected)
		}
	}
	if a.Plan == nil {
		if a.Digests.PlanDigest != "" {
			return fmt.Errorf("%w: missing RunPlan for pinned plan_digest", ErrTamperDetected)
		}
		return nil
	}
	gotPlanDigest, err := a.Plan.Digest()
	if err != nil {
		return fmt.Errorf("%w: run_plan invalid: %v", ErrTamperDetected, err)
	}
	if !constantTimeDigestEqual(gotPlanDigest, a.Digests.PlanDigest) {
		return fmt.Errorf("%w: RunPlan canonical digest mismatch", ErrTamperDetected)
	}
	if a.Digests.ManifestDigest != "" && !constantTimeDigestEqual(a.Plan.ManifestDigest, a.Digests.ManifestDigest) {
		return fmt.Errorf("%w: RunPlan manifest_digest mismatch", ErrTamperDetected)
	}
	if ak != nil && ak.WorldID != "" && ak.WorldID != a.Plan.WorldID {
		return fmt.Errorf("%w: answer_key world_id %q != run_plan world_id %q", ErrTamperDetected, ak.WorldID, a.Plan.WorldID)
	}
	if fs != nil {
		if fs.WorldID != "" && fs.WorldID != a.Plan.WorldID {
			return fmt.Errorf("%w: fault_schedule world_id %q != run_plan world_id %q", ErrTamperDetected, fs.WorldID, a.Plan.WorldID)
		}
		if a.Plan.FaultScheduleDigest != "" && !fs.VerifySchedule(a.Plan.FaultScheduleDigest) {
			return fmt.Errorf("%w: RunPlan fault_schedule_digest does not match SealedFaultSchedule", ErrTamperDetected)
		}
	}
	return nil
}

type canonicalContract interface {
	Validate() error
	Digest() (string, error)
}

func sealSlice[T canonicalContract](items []T, keyFn func(T) string) (map[string]string, error) {
	if len(items) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(items))
	for _, item := range items {
		k := keyFn(item)
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("duplicate key %q", k)
		}
		d, err := item.Digest()
		if err != nil {
			return nil, err
		}
		out[k] = d
	}
	return out, nil
}

func verifyTypedCollection[T canonicalContract](
	kind string,
	items []T,
	expected map[string]string,
	requireDigests bool,
	keyFn func(T) string,
) error {
	if len(items) == 0 {
		if len(expected) > 0 {
			return fmt.Errorf("%w: %s digests pinned without records", ErrTamperDetected, kind)
		}
		return nil
	}
	if !requireDigests && len(expected) == 0 {
		seen := make(map[string]struct{}, len(items))
		for _, item := range items {
			k := keyFn(item)
			if _, dup := seen[k]; dup {
				return fmt.Errorf("%w: duplicate %s key %q", ErrTamperDetected, kind, k)
			}
			seen[k] = struct{}{}
			if err := item.Validate(); err != nil {
				return fmt.Errorf("%w: %s %q invalid: %v", ErrTamperDetected, kind, k, err)
			}
		}
		return nil
	}
	if len(expected) != len(items) {
		return fmt.Errorf("%w: %s digest map count %d != record count %d", ErrTamperDetected, kind, len(expected), len(items))
	}
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		k := keyFn(item)
		if _, dup := seen[k]; dup {
			return fmt.Errorf("%w: duplicate %s key %q", ErrTamperDetected, kind, k)
		}
		seen[k] = struct{}{}
		want, ok := expected[k]
		if !ok {
			return fmt.Errorf("%w: %s %q missing expected digest", ErrTamperDetected, kind, k)
		}
		got, err := item.Digest()
		if err != nil {
			return fmt.Errorf("%w: %s %q digest failed: %v", ErrTamperDetected, kind, k, err)
		}
		if !constantTimeDigestEqual(got, want) {
			return fmt.Errorf("%w: %s %q canonical digest mismatch", ErrTamperDetected, kind, k)
		}
	}
	return nil
}

func verifyReceiptLineage(receipts []spec.Receipt) error {
	if len(receipts) == 0 {
		return nil
	}
	byID := make(map[string]spec.Receipt, len(receipts))
	for _, r := range receipts {
		byID[r.EventID] = r
	}
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(receipts))
	var visit func(id string) error
	visit = func(id string) error {
		switch state[id] {
		case visiting:
			return fmt.Errorf("%w: receipt lineage cycle at %q", ErrTamperDetected, id)
		case visited:
			return nil
		}
		state[id] = visiting
		r := byID[id]
		if r.ParentEventID != "" {
			parent, ok := byID[r.ParentEventID]
			if !ok {
				return fmt.Errorf("%w: receipt %q references missing parent %q", ErrTamperDetected, r.EventID, r.ParentEventID)
			}
			if parent.Sequence > r.Sequence || parent.LogicalTime > r.LogicalTime {
				return fmt.Errorf("%w: receipt %q precedes parent %q", ErrTamperDetected, r.EventID, r.ParentEventID)
			}
			if err := visit(r.ParentEventID); err != nil {
				return err
			}
		}
		state[id] = visited
		return nil
	}
	for _, r := range receipts {
		if err := visit(r.EventID); err != nil {
			return err
		}
	}
	return nil
}

func verifyCanonicalMap[T any](kind string, payloads map[string][]byte, expected map[string]string, keyFn func(T) string) error {
	if len(payloads) == 0 && len(expected) == 0 {
		return nil
	}
	if len(payloads) != len(expected) {
		return fmt.Errorf("%w: canonical %s payload count %d != digest count %d", ErrTamperDetected, kind, len(payloads), len(expected))
	}
	for id, raw := range payloads {
		var dst T
		if err := spec.DecodeCanonical(raw, &dst); err != nil {
			return fmt.Errorf("%w: canonical %s %q decode failed: %v", ErrTamperDetected, kind, id, err)
		}
		if keyFn(dst) != id {
			return fmt.Errorf("%w: canonical %s %q key mismatch %q", ErrTamperDetected, kind, id, keyFn(dst))
		}
		want, ok := expected[id]
		if !ok {
			return fmt.Errorf("%w: canonical %s %q missing expected digest", ErrTamperDetected, kind, id)
		}
		if !constantTimeDigestEqual(spec.SHA256Hex(raw), want) {
			return fmt.Errorf("%w: canonical %s %q sha256 mismatch", ErrTamperDetected, kind, id)
		}
	}
	return nil
}

func constantTimeDigestEqual(got, want string) bool {
	if !spec.IsValidSHA256(got) || !spec.IsValidSHA256(want) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
