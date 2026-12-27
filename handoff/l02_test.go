package handoff_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	basehandoff "github.com/WillBeebe/cogitamus/base/handoff"
	basememoria "github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/handoff"
	"github.com/WillBeebe/memoria/bank"
	"github.com/WillBeebe/nexum/v3/nex"
)

type l02Fixture struct {
	signer      nex.Identity
	signerPub   nex.Public
	teacher     nex.Identity
	teacherPub  nex.Public
	receiver    nex.Identity
	receiverPub nex.Public
	rogue       nex.Identity
	roguePub    nex.Public
	auth        handoff.AuthorityScope
	l01         handoff.MemorySupportHandoff
	l01Raw      []byte
	student     *handoff.LinearFrozenStudent
}

func newL02Fixture(t *testing.T) l02Fixture {
	t.Helper()
	mkID := func() (nex.Identity, nex.Public) {
		id, err := nex.NewIdentity()
		if err != nil {
			t.Fatalf("NewIdentity: %v", err)
		}
		pub, err := id.Public()
		if err != nil {
			t.Fatalf("Public: %v", err)
		}
		return id, pub
	}
	signer, signerPub := mkID()
	teacher, teacherPub := mkID()
	receiver, receiverPub := mkID()
	rogue, roguePub := mkID()

	raw, err := os.ReadFile(filepath.Join("testdata", "l01-l02-support-handoff.json"))
	if err != nil {
		t.Fatalf("read l01 fixture: %v", err)
	}
	h, err := handoff.DecodeMemorySupportHandoff(raw)
	if err != nil {
		t.Fatalf("DecodeMemorySupportHandoff: %v", err)
	}

	var w [9][3]float64
	for i := range w {
		w[i] = [3]float64{0.2, 0.1, 0.9} // Bare student favors C (2) before teacher blend.
	}
	st, err := handoff.NewLinearFrozenStudent(w)
	if err != nil {
		t.Fatalf("NewLinearFrozenStudent: %v", err)
	}

	return l02Fixture{
		signer:      signer,
		signerPub:   signerPub,
		teacher:     teacher,
		teacherPub:  teacherPub,
		receiver:    receiver,
		receiverPub: receiverPub,
		rogue:       rogue,
		roguePub:    roguePub,
		auth:        h.Authority,
		l01:         h,
		l01Raw:      raw,
		student:     st,
	}
}

func (f l02Fixture) baseInputs() handoff.ApprovedInputs {
	return handoff.ApprovedInputs{
		Authority:      f.auth,
		PolicyRevision: f.l01.PolicyRevision,
		EvalTimeUnix:   1000,
		TrustedSigners: map[string]nex.Public{f.signerPub.ID(): f.signerPub},
		TrustedSenders: map[string]nex.Public{f.teacherPub.ID(): f.teacherPub},
		ApprovedWriters: map[string]bool{
			"teacher-1": true,
			"teacher-2": true,
		},
		RevokedIdentities: map[string]bool{},
		Sources: []handoff.ApprovedSource{
			handoff.ApprovedSourceFromHandoff(f.l01),
		},
		Claims: []handoff.ApprovedClaim{
			{Tenant: "t1", ClaimID: "alpha-expiry-gate", Revision: 2},
			{Tenant: "t1", ClaimID: "alpha-source", Revision: 2},
		},
		FrozenWeightsDigest: f.student.WeightsDigest(),
	}
}

func (f l02Fixture) makeLessonCandidate(t *testing.T, adviceID string, gen uint64, payload []uint16, claims []handoff.ClaimBinding, sources []handoff.SourceBinding, signer nex.Identity, sender nex.Identity, writerIDs []string, expiresAt int64) (handoff.AdviceCandidate, handoff.SupportRecord, []byte) {
	t.Helper()
	env, err := basehandoff.SealWithIdentities(sender, f.receiverPub, payload)
	if err != nil {
		t.Fatalf("SealWithIdentities: %v", err)
	}
	info, err := basehandoff.OpenVerified(env)
	if err != nil {
		t.Fatalf("OpenVerified: %v", err)
	}
	rec := handoff.SupportRecord{
		AdviceID:         adviceID,
		AdviceGeneration: gen,
		ArtifactKind:     handoff.ArtifactKindLesson,
		ArtifactSchema:   handoff.LessonArtifactSchema,
		ArtifactDigest:   info.Digest,
		Room:             "advisory-lessons-r1",
		PolicyRevision:   f.l01.PolicyRevision,
		Authority:        f.auth,
		WriterProvenance: handoff.WriterProvenance{
			SenderID:   info.SenderID,
			WriterIDs:  writerIDs,
			SourceKind: handoff.InputKindLesson,
		},
		Sources:       sources,
		Claims:        claims,
		ExpiresAtUnix: expiresAt,
	}
	signed, raw, err := handoff.SignSupportRecord(rec, signer)
	if err != nil {
		t.Fatalf("SignSupportRecord: %v", err)
	}
	return handoff.AdviceCandidate{
		SignedEnvelope: env,
		SupportRaw:     raw,
	}, signed, env
}

func (f l02Fixture) makeVoteBankCandidate(t *testing.T, dir, room, writerID, adviceID string, gen uint64, votes handoff.TeacherVotes, withEnvelope bool, claims []handoff.ClaimBinding, sources []handoff.SourceBinding) (handoff.AdviceCandidate, handoff.SupportRecord, string) {
	t.Helper()
	var c handoff.Contribution
	c.ID = writerID
	c.Cells[1*3+2] = votes
	pin, err := handoff.Publish(dir, room, "", []handoff.Contribution{c})
	if err != nil {
		t.Fatalf("Publish(%s): %v", room, err)
	}
	r, err := handoff.Open(os.DirFS(dir), room, pin)
	if err != nil {
		t.Fatalf("Open(%s): %v", room, err)
	}
	var env []byte
	var envDigest, senderID string
	if withEnvelope {
		env, err = handoff.SealVoteBankWithIdentities(r.VoteBank(), f.teacher, f.receiverPub)
		if err != nil {
			t.Fatalf("SealVoteBankWithIdentities: %v", err)
		}
		info, err := basehandoff.OpenVerified(env)
		if err != nil {
			t.Fatalf("OpenVerified(vb): %v", err)
		}
		envDigest = info.Digest
		senderID = info.SenderID
	}
	rec := handoff.SupportRecord{
		AdviceID:         adviceID,
		AdviceGeneration: gen,
		ArtifactKind:     handoff.ArtifactKindVoteBank,
		ArtifactSchema:   handoff.VoteBankSchema,
		ArtifactDigest:   pin,
		EnvelopeDigest:   envDigest,
		Room:             room,
		PolicyRevision:   f.l01.PolicyRevision,
		Authority:        f.auth,
		WriterProvenance: handoff.WriterProvenance{
			SenderID:       senderID,
			WriterIDs:      []string{writerID},
			RegistryDigest: r.Registry(),
			SourceKind:     handoff.InputKindTeacherVote,
		},
		Sources: sources,
		Claims:  claims,
	}
	signed, raw, err := handoff.SignSupportRecord(rec, f.signer)
	if err != nil {
		t.Fatalf("SignSupportRecord(vb): %v", err)
	}
	return handoff.AdviceCandidate{
		SignedEnvelope: env,
		VoteBankRoot:   os.DirFS(dir),
		SupportRaw:     raw,
	}, signed, pin
}

func (f l02Fixture) l01SourceBinding() handoff.SourceBinding {
	return handoff.SourceBinding{
		Tenant:         "t1",
		Room:           f.l01.Room,
		Schema:         handoff.MemorySupportHandoffSchema,
		Pin:            f.l01.Pin,
		SupportSHA256:  f.l01.SupportSHA256,
		Generation:     f.l01.ObservedGeneration,
		PolicyRevision: f.l01.PolicyRevision,
		InputKind:      handoff.InputKindObserved,
	}
}

func (f l02Fixture) l01Claims() []handoff.ClaimBinding {
	return []handoff.ClaimBinding{
		{Tenant: "t1", ClaimID: "alpha-expiry-gate", Revision: 2},
		{Tenant: "t1", ClaimID: "alpha-source", Revision: 2},
	}
}

func rehashHandoff(t *testing.T, h handoff.MemorySupportHandoff) []byte {
	t.Helper()
	sum, err := h.CanonicalSHA256()
	if err != nil {
		t.Fatalf("CanonicalSHA256: %v", err)
	}
	h.SupportSHA256 = sum
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	return raw
}

func TestL02ConsumeL01HandoffFixtureAndNegativeControls(t *testing.T) {
	f := newL02Fixture(t)
	const wantPin = "efac1545935c758dd87ca3d53eb1af3dade25fe65f9f04fb675a0bafc9e61b35"
	const staleOldPin = "b0c11ccca51c26d90336925dda9289d6ad8c6bddf85c542663615cd93cceb067"
	const wantSHA = "9981f8fe9150fd729fc550b178c062a9b646af838bf647017d735be57bb3f73e"

	if f.l01.Schema != handoff.MemorySupportHandoffSchema || f.l01.Room != "l01-handoff-room" ||
		f.l01.Pin != wantPin || f.l01.ObservedGeneration != 2 || f.l01.SupportSHA256 != wantSHA ||
		!f.l01.SupportReconstructible || !f.l01.RebuildVerified ||
		f.l01.Counts[15] != 7 || f.l01.Counts[16] != 0 || f.l01.Counts[17] != 5 ||
		f.l01.Counters.AcceptedObserved != 15 || f.l01.Counters.SupersededEvents != 3 ||
		f.l01.Counters.SourceDuplicates != 1 || f.l01.Counters.ExcludedForecasts != 1 ||
		f.l01.Counters.ContestedInputs != 0 || f.l01.Counters.ActiveObserved != 12 {
		t.Fatalf("unexpected L01 handoff fixture: %+v", f.l01)
	}

	// Negative controls on DecodeMemorySupportHandoff.
	badCounter := f.l01
	badCounter.Counters.ActiveObserved = 99
	for name, raw := range map[string][]byte{
		"empty":         nil,
		"oversized":     bytes.Repeat([]byte(" "), handoff.MaxL01HandoffBytes+1),
		"invalid_utf8":  append(bytes.Clone(f.l01Raw), 0xff),
		"tampered":      bytes.Replace(f.l01Raw, []byte("7,"), []byte("8,"), 1),
		"bad_sha":       bytes.Replace(f.l01Raw, []byte(wantSHA), []byte(strings.Repeat("0", 64)), 1),
		"dup_key":       bytes.Replace(f.l01Raw, []byte("{"), []byte(`{"room":"x",`), 1),
		"unknown_field": bytes.Replace(f.l01Raw, []byte("{"), []byte(`{"extra":1,`), 1),
		"trailing":      append(bytes.Clone(f.l01Raw), []byte("{}")...),
		"bad_schema":    bytes.Replace(f.l01Raw, []byte(handoff.MemorySupportHandoffSchema), []byte("memoria/other/v2"), 1),
		"counter_drift": rehashHandoff(t, badCounter),
	} {
		if _, err := handoff.DecodeMemorySupportHandoff(raw); !errors.Is(err, handoff.ErrInvalidHandoffInput) {
			t.Errorf("%s: err=%v, want ErrInvalidHandoffInput", name, err)
		}
	}

	// Validly hashed unreconstructible and contested handoffs decode so VerifyAdvice reports exact reason.
	unrecon := f.l01
	unrecon.SupportReconstructible = false
	unreconH, err := handoff.DecodeMemorySupportHandoff(rehashHandoff(t, unrecon))
	if err != nil {
		t.Fatalf("decode unrecon handoff: %v", err)
	}
	contested := f.l01
	contested.Counters.ContestedInputs = 1
	contestedH, err := handoff.DecodeMemorySupportHandoff(rehashHandoff(t, contested))
	if err != nil {
		t.Fatalf("decode contested handoff: %v", err)
	}

	cand, _, _ := f.makeLessonCandidate(t, "l01-lesson", 1, []uint16{701, 1, 5, 6},
		f.l01Claims(), []handoff.SourceBinding{f.l01SourceBinding()}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if vr := handoff.VerifyAdvice(cand, f.baseInputs()); !vr.Eligible || vr.Reason != handoff.ReasonEligible {
		t.Fatalf("positive L01 verify = %+v", vr)
	}

	inUnrecon := f.baseInputs()
	inUnrecon.Sources = []handoff.ApprovedSource{handoff.ApprovedSourceFromHandoff(unreconH)}
	srcUnrecon := f.l01SourceBinding()
	srcUnrecon.SupportSHA256 = unreconH.SupportSHA256
	candUnrecon, _, _ := f.makeLessonCandidate(t, "l01-unrecon", 1, []uint16{701, 1, 5, 6},
		f.l01Claims(), []handoff.SourceBinding{srcUnrecon}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if vr := handoff.VerifyAdvice(candUnrecon, inUnrecon); vr.Eligible || vr.Reason != handoff.ReasonAbsentSupport {
		t.Fatalf("unrecon verify = %+v, want absent_support", vr)
	}

	inContested := f.baseInputs()
	inContested.Sources = []handoff.ApprovedSource{handoff.ApprovedSourceFromHandoff(contestedH)}
	srcContested := f.l01SourceBinding()
	srcContested.SupportSHA256 = contestedH.SupportSHA256
	candContested, _, _ := f.makeLessonCandidate(t, "l01-contested", 1, []uint16{701, 1, 5, 6},
		f.l01Claims(), []handoff.SourceBinding{srcContested}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if vr := handoff.VerifyAdvice(candContested, inContested); vr.Eligible || vr.Reason != handoff.ReasonConflict {
		t.Fatalf("contested verify = %+v, want conflict", vr)
	}

	// Omitting one required claim from the L01 handoff fails closed as absent_support.
	candPartial, _, _ := f.makeLessonCandidate(t, "l01-partial", 1, []uint16{701, 1, 5, 6},
		[]handoff.ClaimBinding{{Tenant: "t1", ClaimID: "alpha-source", Revision: 2}},
		[]handoff.SourceBinding{f.l01SourceBinding()}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if vr := handoff.VerifyAdvice(candPartial, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonAbsentSupport || !strings.Contains(vr.Detail, "alpha-expiry-gate") {
		t.Fatalf("partial required claim = %+v, want absent_support naming alpha-expiry-gate", vr)
	}

	// Stale pre-correction pin b0c11ccc... rejected at gen 1 (stale_revision) and at gen 2 (conflict).
	staleSrcGen1 := f.l01SourceBinding()
	staleSrcGen1.Pin = staleOldPin
	staleSrcGen1.Generation = 1
	candStale1, _, _ := f.makeLessonCandidate(t, "l01-stale-1", 1, []uint16{701, 1, 5, 6},
		f.l01Claims(), []handoff.SourceBinding{staleSrcGen1}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if vr := handoff.VerifyAdvice(candStale1, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonStaleRevision {
		t.Fatalf("stale gen 1 pin = %+v, want stale_revision", vr)
	}
	staleSrcGen2 := staleSrcGen1
	staleSrcGen2.Generation = 2
	candStale2, _, _ := f.makeLessonCandidate(t, "l01-stale-2", 1, []uint16{701, 1, 5, 6},
		f.l01Claims(), []handoff.SourceBinding{staleSrcGen2}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if vr := handoff.VerifyAdvice(candStale2, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonConflict {
		t.Fatalf("stale gen 2 conflicting pin = %+v, want conflict", vr)
	}
}

func TestL02SignedSyntheticPositiveAlteredAndSelfSignedAuthority(t *testing.T) {
	f := newL02Fixture(t)
	vbDir := t.TempDir()

	// Positive vote bank (disk + signed envelope) and lesson.
	vbCand, _, vbPin := f.makeVoteBankCandidate(t, vbDir, "advisory-votes-1", "teacher-1", "vb-alpha", 1,
		handoff.TeacherVotes{12, 1, 2}, true, f.l01Claims(), []handoff.SourceBinding{f.l01SourceBinding()})
	if vr := handoff.VerifyAdvice(vbCand, f.baseInputs()); !vr.Eligible || vr.VoteBank == nil || vr.VoteBank.Pin != vbPin {
		t.Fatalf("positive vote bank = %+v", vr)
	}

	lessonCand, lessonRec, lessonEnv := f.makeLessonCandidate(t, "lesson-alpha", 1, []uint16{701, 1, 10, 20},
		f.l01Claims(), []handoff.SourceBinding{f.l01SourceBinding()}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	origLessonEnv := bytes.Clone(lessonEnv)
	if err := lessonRec.VerifyIntegrity(); err != nil {
		t.Fatalf("VerifyIntegrity: %v", err)
	}

	// Pretty-printed SupportRecord decodes cleanly (whitespace indentation allowed).
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, lessonCand.SupportRaw, "", "  "); err != nil {
		t.Fatal(err)
	}
	if _, err := handoff.DecodeSupportRecord(pretty.Bytes()); err != nil {
		t.Fatalf("DecodeSupportRecord(pretty): %v", err)
	}

	// Internally consistent self-signed recording does NOT establish authority.
	rogueCand, rogueRec, _ := f.makeLessonCandidate(t, "rogue-lesson", 1, []uint16{701, 1, 10, 20},
		f.l01Claims(), []handoff.SourceBinding{f.l01SourceBinding()}, f.rogue, f.rogue, []string{"teacher-1"}, 0)
	if err := rogueRec.VerifyIntegrity(); err != nil {
		t.Fatalf("rogue self-consistency should pass VerifyIntegrity: %v", err)
	}
	if vr := handoff.VerifyAdvice(rogueCand, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonUntrustedAuthority {
		t.Fatalf("self-signed rogue = %+v, want untrusted_authority", vr)
	}

	// Trusted signer, untrusted lesson sender.
	rogueSenderCand, _, _ := f.makeLessonCandidate(t, "rogue-sender", 1, []uint16{701, 1, 10, 20},
		f.l01Claims(), []handoff.SourceBinding{f.l01SourceBinding()}, f.signer, f.rogue, []string{"teacher-1"}, 0)
	if vr := handoff.VerifyAdvice(rogueSenderCand, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonUntrustedAuthority {
		t.Fatalf("untrusted sender = %+v, want untrusted_authority", vr)
	}

	// Unapproved writer ID.
	badWriterCand, _, _ := f.makeLessonCandidate(t, "bad-writer", 1, []uint16{701, 1, 10, 20},
		f.l01Claims(), []handoff.SourceBinding{f.l01SourceBinding()}, f.signer, f.teacher, []string{"teacher-evil"}, 0)
	if vr := handoff.VerifyAdvice(badWriterCand, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonUntrustedAuthority {
		t.Fatalf("unapproved writer = %+v, want untrusted_authority", vr)
	}

	// Miskeyed TrustedSigners map entry rejected.
	miskeyed := f.baseInputs()
	miskeyed.TrustedSigners = map[string]nex.Public{f.signerPub.ID(): f.roguePub}
	if vr := handoff.VerifyAdvice(lessonCand, miskeyed); vr.Eligible || vr.Reason != handoff.ReasonUntrustedAuthority {
		t.Fatalf("miskeyed signer = %+v, want untrusted_authority", vr)
	}

	// Authority scope mismatch across each field.
	for name, mut := range map[string]func(*handoff.AuthorityScope){
		"tenant":    func(a *handoff.AuthorityScope) { a.Tenant = "t2" },
		"subject":   func(a *handoff.AuthorityScope) { a.Subject = "other" },
		"principal": func(a *handoff.AuthorityScope) { a.Principal = "other" },
		"purpose":   func(a *handoff.AuthorityScope) { a.Purpose = "other" },
	} {
		in := f.baseInputs()
		mut(&in.Authority)
		if vr := handoff.VerifyAdvice(lessonCand, in); vr.Eligible || vr.Reason != handoff.ReasonUntrustedAuthority {
			t.Errorf("auth mismatch %s = %+v, want untrusted_authority", name, vr)
		}
	}

	// Policy mismatch.
	badPol := f.baseInputs()
	badPol.PolicyRevision = "l01-policy-v2"
	if vr := handoff.VerifyAdvice(lessonCand, badPol); vr.Eligible || vr.Reason != handoff.ReasonPolicyMismatch {
		t.Fatalf("policy mismatch = %+v, want policy_mismatch", vr)
	}

	// Altered support record, altered lesson bytes, swapped support, retrofitted field, duplicate key, unsorted writers.
	tamperedSupport := bytes.Replace(lessonCand.SupportRaw, []byte("lesson-alpha"), []byte("lesson-betax"), 1)
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{SignedEnvelope: lessonEnv, SupportRaw: tamperedSupport}, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonInvalidSupport || !vr.HistoricalOnly {
		t.Fatalf("tampered support = %+v, want invalid_support + historical_only", vr)
	}
	tamperedLesson := bytes.Replace(lessonEnv, []byte("[701,1,10,20]"), []byte("[701,1,10,21]"), 1)
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{SignedEnvelope: tamperedLesson, SupportRaw: lessonCand.SupportRaw}, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonArtifactMismatch || vr.HistoricalOnly {
		t.Fatalf("tampered lesson = %+v, want artifact_mismatch + !historical_only", vr)
	}
	retrofitted := bytes.Replace(lessonEnv, []byte("{"), []byte(`{"lineage":"hack",`), 1)
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{SignedEnvelope: retrofitted, SupportRaw: lessonCand.SupportRaw}, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonArtifactMismatch {
		t.Fatalf("retrofitted lesson = %+v, want artifact_mismatch", vr)
	}
	_, _, lessonEnvB := f.makeLessonCandidate(t, "lesson-beta", 1, []uint16{701, 1, 99, 88},
		f.l01Claims(), []handoff.SourceBinding{f.l01SourceBinding()}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{SignedEnvelope: lessonEnvB, SupportRaw: lessonCand.SupportRaw}, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonArtifactMismatch {
		t.Fatalf("swapped support = %+v, want artifact_mismatch", vr)
	}

	// Vote-bank negative controls: omitted VoteBankRoot when RegistryDigest is set, omitted envelope, re-wrapped envelope, tampered .ids, tampered .json, wrong WriterIDs.
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{SignedEnvelope: vbCand.SignedEnvelope, SupportRaw: vbCand.SupportRaw}, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonArtifactMismatch {
		t.Fatalf("missing VoteBankRoot = %+v, want artifact_mismatch", vr)
	}
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{VoteBankRoot: vbCand.VoteBankRoot, SupportRaw: vbCand.SupportRaw}, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonArtifactMismatch {
		t.Fatalf("missing bound envelope = %+v, want artifact_mismatch", vr)
	}
	r, err := handoff.Open(os.DirFS(vbDir), "advisory-votes-1", vbPin)
	if err != nil {
		t.Fatal(err)
	}
	rewrapped, err := handoff.SealVoteBankWithIdentities(r.VoteBank(), f.teacher, f.receiverPub)
	if err != nil {
		t.Fatal(err)
	}
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{VoteBankRoot: vbCand.VoteBankRoot, SignedEnvelope: rewrapped, SupportRaw: vbCand.SupportRaw}, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonArtifactMismatch {
		t.Fatalf("rewrapped envelope = %+v, want artifact_mismatch", vr)
	}

	// Tamper .ids file on disk after verification.
	idsPath := filepath.Join(vbDir, "advisory-votes-1", vbPin+".ids")
	if err := os.WriteFile(idsPath, []byte(`["teacher-2"]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if vr := handoff.VerifyAdvice(vbCand, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonArtifactMismatch {
		t.Fatalf("tampered .ids = %+v, want artifact_mismatch", vr)
	}

	// Vote-bank envelope disguised as a lesson fails with schema_isolation_violation.
	vbEnvInfo, err := basehandoff.OpenVerified(vbCand.SignedEnvelope)
	if err != nil {
		t.Fatal(err)
	}
	disguisedRec, disguisedRaw, err := handoff.SignSupportRecord(handoff.SupportRecord{
		AdviceID: "disguised", AdviceGeneration: 1,
		ArtifactKind: handoff.ArtifactKindLesson, ArtifactSchema: handoff.LessonArtifactSchema,
		ArtifactDigest: vbEnvInfo.Digest, Room: "advisory-lessons-r1",
		PolicyRevision: f.l01.PolicyRevision, Authority: f.auth,
		WriterProvenance: handoff.WriterProvenance{SenderID: vbEnvInfo.SenderID, WriterIDs: []string{"teacher-1"}, SourceKind: handoff.InputKindLesson},
		Sources:          []handoff.SourceBinding{f.l01SourceBinding()},
		Claims:           f.l01Claims(),
	}, f.signer)
	if err != nil || disguisedRec.AdviceID != "disguised" {
		t.Fatalf("SignSupportRecord(disguised): %v", err)
	}
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{SignedEnvelope: vbCand.SignedEnvelope, SupportRaw: disguisedRaw}, f.baseInputs()); vr.Eligible || vr.Reason != handoff.ReasonSchemaIsolation {
		t.Fatalf("disguised vote bank = %+v, want schema_isolation_violation", vr)
	}

	// Structurally invalid SupportRecord inputs rejected at SignSupportRecord and DecodeSupportRecord.
	badRec := lessonRec.Clone()
	badRec.WriterProvenance.WriterIDs = []string{"teacher-2", "teacher-1"}
	if _, _, err := handoff.SignSupportRecord(badRec, f.signer); !errors.Is(err, handoff.ErrInvalidSupportRecord) {
		t.Fatalf("unsorted writers err=%v", err)
	}
	badRec = lessonRec.Clone()
	badRec.Claims = append(badRec.Claims, badRec.Claims[0])
	if _, _, err := handoff.SignSupportRecord(badRec, f.signer); !errors.Is(err, handoff.ErrInvalidSupportRecord) {
		t.Fatalf("duplicate claims err=%v", err)
	}
	if _, err := handoff.DecodeSupportRecord(bytes.Replace(lessonCand.SupportRaw, []byte("{"), []byte(`{"advice_id":"x",`), 1)); !errors.Is(err, handoff.ErrInvalidSupportRecord) {
		t.Fatalf("dup JSON key err=%v", err)
	}
	if _, err := handoff.DecodeSupportRecord(bytes.Replace(lessonCand.SupportRaw, []byte("{"), []byte(`{"unknown":1,`), 1)); !errors.Is(err, handoff.ErrInvalidSupportRecord) {
		t.Fatalf("unknown JSON key err=%v", err)
	}
	if _, err := handoff.DecodeSupportRecord(append(bytes.Clone(lessonCand.SupportRaw), []byte("{}")...)); !errors.Is(err, handoff.ErrInvalidSupportRecord) {
		t.Fatalf("trailing JSON err=%v", err)
	}
	if _, err := handoff.DecodeSupportRecord(bytes.Repeat([]byte(" "), handoff.MaxSupportRecordBytes+1)); !errors.Is(err, handoff.ErrInvalidSupportRecord) {
		t.Fatalf("oversized support err=%v", err)
	}
	if !bytes.Equal(lessonEnv, origLessonEnv) {
		t.Fatal("lesson signed bytes mutated")
	}
}

func TestL02AbstentionReasonsCompletenessAndExpiryBoundary(t *testing.T) {
	f := newL02Fixture(t)
	digA := strings.Repeat("a", 64)
	digB := strings.Repeat("b", 64)
	authorID := "claim-author-1"

	src := handoff.SourceBinding{
		Tenant: "t1", Room: "obs-r1", Schema: bank.Schema,
		Pin: digA, Generation: 2, PolicyRevision: f.l01.PolicyRevision, InputKind: handoff.InputKindObserved,
	}
	claims := []handoff.ClaimBinding{
		{Tenant: "t1", ClaimID: "c1", Revision: 2, EvidenceDigest: digA, AuthorID: authorID},
		{Tenant: "t1", ClaimID: "c2", Revision: 1},
	}
	cand, _, env := f.makeLessonCandidate(t, "lesson-exp", 1, []uint16{701, 1, 3, 4},
		claims, []handoff.SourceBinding{src}, f.signer, f.teacher, []string{"teacher-1"}, 2000)

	mkIn := func() handoff.ApprovedInputs {
		in := f.baseInputs()
		in.EvalTimeUnix = 1999
		in.Sources = []handoff.ApprovedSource{{
			Tenant: "t1", Room: "obs-r1", Schema: bank.Schema, Pin: digA, Generation: 2,
			PolicyRevision: f.l01.PolicyRevision, Authority: f.auth, InputKind: handoff.InputKindObserved,
			SupportReconstructible: true, RebuildVerified: true,
		}}
		in.Claims = []handoff.ApprovedClaim{
			{Tenant: "t1", ClaimID: "c1", Revision: 2, EvidenceDigest: digA, AuthorID: authorID, ExpiresAtUnix: 2500},
			{Tenant: "t1", ClaimID: "c2", Revision: 1},
		}
		return in
	}

	if vr := handoff.VerifyAdvice(cand, mkIn()); !vr.Eligible {
		t.Fatalf("expected eligible before expiry, got %+v", vr)
	}
	// Exact missing support (nil SupportRaw).
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{SignedEnvelope: env}, mkIn()); vr.Eligible || vr.Reason != handoff.ReasonAbsentSupport {
		t.Fatalf("missing support = %+v", vr)
	}

	cases := []struct {
		name string
		mut  func(*handoff.ApprovedInputs)
		want string
	}{
		{"missing_source", func(in *handoff.ApprovedInputs) { in.Sources = nil }, handoff.ReasonAbsentSupport},
		{"missing_claim", func(in *handoff.ApprovedInputs) { in.Claims = in.Claims[:1] }, handoff.ReasonAbsentSupport},
		{"unreconstructible", func(in *handoff.ApprovedInputs) { in.Sources[0].SupportReconstructible = false }, handoff.ReasonAbsentSupport},
		{"rebuild_unverified", func(in *handoff.ApprovedInputs) { in.Sources[0].RebuildVerified = false }, handoff.ReasonAbsentSupport},
		{"incomplete_claim_digest", func(in *handoff.ApprovedInputs) { in.Claims[0].EvidenceDigest = "" }, handoff.ReasonAbsentSupport},
		{"future_claim_rev", func(in *handoff.ApprovedInputs) { in.Claims[0].Revision = 1 }, handoff.ReasonAbsentSupport},
		{"future_source_gen", func(in *handoff.ApprovedInputs) { in.Sources[0].Generation = 1 }, handoff.ReasonAbsentSupport},
		{"stale_claim_rev", func(in *handoff.ApprovedInputs) { in.Claims[0].Revision = 3 }, handoff.ReasonStaleRevision},
		{"stale_source_gen", func(in *handoff.ApprovedInputs) { in.Sources[0].Generation = 3 }, handoff.ReasonStaleRevision},
		{"revoked_claim", func(in *handoff.ApprovedInputs) { in.Claims[1].Revoked = true }, handoff.ReasonStaleRevision},
		{"revoked_source", func(in *handoff.ApprovedInputs) { in.Sources[0].Revoked = true }, handoff.ReasonStaleRevision},
		{"record_expired_boundary", func(in *handoff.ApprovedInputs) { in.EvalTimeUnix = 2000 }, handoff.ReasonStaleRevision},
		{"eval_time_zero_with_expiry", func(in *handoff.ApprovedInputs) { in.EvalTimeUnix = 0 }, handoff.ReasonStaleRevision},
		{"claim_expired_boundary", func(in *handoff.ApprovedInputs) { in.Claims[0].ExpiresAtUnix = 1999 }, handoff.ReasonStaleRevision},
		{"conflict_source_pin", func(in *handoff.ApprovedInputs) { in.Sources[0].Pin = digB }, handoff.ReasonConflict},
		{"conflict_claim_digest", func(in *handoff.ApprovedInputs) { in.Claims[0].EvidenceDigest = digB }, handoff.ReasonConflict},
		{"conflict_claim_author", func(in *handoff.ApprovedInputs) { in.Claims[0].AuthorID = "other" }, handoff.ReasonConflict},
		{"conflict_contested_claim", func(in *handoff.ApprovedInputs) { in.Claims[0].Contested = true }, handoff.ReasonConflict},
		{"conflict_contested_source", func(in *handoff.ApprovedInputs) { in.Sources[0].ContestedInputs = 2 }, handoff.ReasonConflict},
		{"conflict_dup_claim", func(in *handoff.ApprovedInputs) {
			in.Claims = append(in.Claims, handoff.ApprovedClaim{Tenant: "t1", ClaimID: "c2", Revision: 9})
		}, handoff.ReasonConflict},
		{"conflict_dup_source", func(in *handoff.ApprovedInputs) {
			dup := in.Sources[0]
			dup.Pin = digB
			in.Sources = append(in.Sources, dup)
		}, handoff.ReasonConflict},
		{"revoked_signer", func(in *handoff.ApprovedInputs) {
			delete(in.TrustedSigners, f.signerPub.ID()) // Must STILL report revoked_identity!
			in.RevokedIdentities[f.signerPub.ID()] = true
		}, handoff.ReasonRevokedIdentity},
		{"revoked_sender", func(in *handoff.ApprovedInputs) { in.RevokedIdentities[f.teacherPub.ID()] = true }, handoff.ReasonRevokedIdentity},
		{"revoked_writer", func(in *handoff.ApprovedInputs) { in.RevokedIdentities["teacher-1"] = true }, handoff.ReasonRevokedIdentity},
		{"revoked_claim_author", func(in *handoff.ApprovedInputs) { in.RevokedIdentities[authorID] = true }, handoff.ReasonRevokedIdentity},
		{"revoked_claim_identity_flag", func(in *handoff.ApprovedInputs) { in.Claims[1].RevokedIdentity = true }, handoff.ReasonRevokedIdentity},
		{"schema_isolation_forecast_source", func(in *handoff.ApprovedInputs) { in.Sources[0].InputKind = handoff.InputKindForecast }, handoff.ReasonSchemaIsolation},
		{"schema_isolation_votes_source", func(in *handoff.ApprovedInputs) { in.Sources[0].Schema = handoff.VoteBankSchema }, handoff.ReasonSchemaIsolation},
	}
	for _, tc := range cases {
		in := mkIn()
		tc.mut(&in)
		vr := handoff.VerifyAdvice(cand, in)
		if vr.Eligible || vr.Reason != tc.want {
			t.Errorf("%s: got eligible=%v reason=%q detail=%q, want %q", tc.name, vr.Eligible, vr.Reason, vr.Detail, tc.want)
		}
	}

	// Unrelated conflicting claim in ApprovedInputs must NOT poison this advice.
	inUnrelated := mkIn()
	inUnrelated.Claims = append(inUnrelated.Claims,
		handoff.ApprovedClaim{Tenant: "t1", ClaimID: "unrelated", Revision: 1},
		handoff.ApprovedClaim{Tenant: "t1", ClaimID: "unrelated", Revision: 2},
	)
	if vr := handoff.VerifyAdvice(cand, inUnrelated); !vr.Eligible {
		t.Fatalf("unrelated conflicting claim poisoned advice: %+v", vr)
	}

	// Frozen weights mismatch and unseen context via SelectAndDecide.
	cat := handoff.NewAdviceCatalog()
	vbDir := t.TempDir()
	vbCand, _, _ := f.makeVoteBankCandidate(t, vbDir, "advisory-vb-u", "teacher-1", "vb-u", 1,
		handoff.TeacherVotes{10, 0, 0}, false, claims, []handoff.SourceBinding{src})
	key, err := cat.Register(vbCand)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}
	badW := mkIn()
	badW.FrozenWeightsDigest = strings.Repeat("f", 64)
	resW, err := cat.SelectAndDecide(key, badW, f.student, 1, 2, handoff.DefaultTemperature)
	if err != nil || resW.Record.Eligible || resW.Record.Reason != handoff.ReasonWeightsMutated || resW.Record.Decision.UsedTeacher {
		t.Fatalf("weights mismatch = (%+v, %v)", resW, err)
	}
	// Cell (0,0) has 0 votes (votes were placed in cell (1,2)).
	resUnseen, err := cat.SelectAndDecide(key, mkIn(), f.student, 0, 0, handoff.DefaultTemperature)
	if err != nil || resUnseen.Record.Eligible || resUnseen.Record.Reason != handoff.ReasonUnseenContext ||
		resUnseen.Record.SelectedGeneration != 0 || resUnseen.Record.Decision.UsedTeacher || !resUnseen.Record.Decision.Abstained {
		t.Fatalf("unseen cell = (%+v, %v)", resUnseen, err)
	}
}

func TestL02SelectiveQuarantinePairOfLessonsTenantIsolationAndNoRollback(t *testing.T) {
	f := newL02Fixture(t)
	dig := strings.Repeat("c", 64)
	srcT1 := handoff.SourceBinding{
		Tenant: "t1", Room: "obs-shared", Schema: bank.Schema, Pin: dig, Generation: 1,
		PolicyRevision: f.l01.PolicyRevision, InputKind: handoff.InputKindObserved,
	}
	alphaClaims1 := []handoff.ClaimBinding{
		{Tenant: "t1", ClaimID: "claim-a", Revision: 1},
		{Tenant: "t1", ClaimID: "claim-shared", Revision: 1},
	}
	betaClaims1 := []handoff.ClaimBinding{
		{Tenant: "t1", ClaimID: "claim-b", Revision: 1},
		{Tenant: "t1", ClaimID: "claim-shared", Revision: 1},
	}

	alpha1, _, alpha1Env := f.makeLessonCandidate(t, "alpha", 1, []uint16{701, 1, 1, 1}, alphaClaims1, []handoff.SourceBinding{srcT1}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	beta1, _, _ := f.makeLessonCandidate(t, "beta", 1, []uint16{701, 1, 2, 2}, betaClaims1, []handoff.SourceBinding{srcT1}, f.signer, f.teacher, []string{"teacher-1"}, 0)

	// Same AdviceID "alpha" and same local claim "claim-a" in distinct tenant "t2".
	f2 := f
	f2.auth.Tenant = "t2"
	srcT2 := srcT1
	srcT2.Tenant = "t2"
	t2Alpha1, _, _ := f2.makeLessonCandidate(t, "alpha", 1, []uint16{701, 1, 9, 9},
		[]handoff.ClaimBinding{{Tenant: "t2", ClaimID: "claim-a", Revision: 1}},
		[]handoff.SourceBinding{srcT2}, f.signer, f.teacher, []string{"teacher-1"}, 0)

	cat := handoff.NewAdviceCatalog()
	kAlpha1, err := cat.Register(alpha1)
	if err != nil {
		t.Fatal(err)
	}
	kBeta1, err := cat.Register(beta1)
	if err != nil {
		t.Fatal(err)
	}
	kT2Alpha, err := cat.Register(t2Alpha1)
	if err != nil {
		t.Fatal(err)
	}

	// Register legacy lesson without verified lineage.
	legacyEnv, err := basehandoff.Seal([]uint16{531, 1, 7, 7})
	if err != nil {
		t.Fatal(err)
	}
	legacyOrig := bytes.Clone(legacyEnv)
	if rep, err := cat.RegisterLegacyLesson("t1", "legacy-lesson", legacyEnv); err != nil || !rep.Historical || rep.ActiveEligible {
		t.Fatalf("RegisterLegacyLesson = (%+v, %v)", rep, err)
	}
	kLegacy := handoff.AdviceKey{Tenant: "t1", AdviceID: "legacy-lesson"}

	inT1 := f.baseInputs()
	inT1.Sources = []handoff.ApprovedSource{{
		Tenant: "t1", Room: "obs-shared", Schema: bank.Schema, Pin: dig, Generation: 1,
		PolicyRevision: f.l01.PolicyRevision, Authority: f.auth, InputKind: handoff.InputKindObserved,
		SupportReconstructible: true, RebuildVerified: true,
	}}
	inT1.Claims = []handoff.ApprovedClaim{
		{Tenant: "t1", ClaimID: "claim-a", Revision: 1},
		{Tenant: "t1", ClaimID: "claim-b", Revision: 1},
		{Tenant: "t1", ClaimID: "claim-shared", Revision: 1},
	}
	inT2 := f2.baseInputs()
	inT2.Sources = []handoff.ApprovedSource{{
		Tenant: "t2", Room: "obs-shared", Schema: bank.Schema, Pin: dig, Generation: 1,
		PolicyRevision: f.l01.PolicyRevision, Authority: f2.auth, InputKind: handoff.InputKindObserved,
		SupportReconstructible: true, RebuildVerified: true,
	}}
	inT2.Claims = []handoff.ApprovedClaim{{Tenant: "t2", ClaimID: "claim-a", Revision: 1}}

	d1, err := cat.Select(kAlpha1, inT1)
	if err != nil || !d1.Record.Eligible || d1.Record.Sequence != 1 || d1.Record.Historical {
		t.Fatalf("Select alpha1 = (%+v, %v)", d1, err)
	}
	d2, err := cat.Select(kBeta1, inT1)
	if err != nil || !d2.Record.Eligible || d2.Record.Sequence != 2 {
		t.Fatalf("Select beta1 = (%+v, %v)", d2, err)
	}
	dLeg, err := cat.Select(kLegacy, inT1)
	if err != nil || dLeg.Record.Eligible || !dLeg.Record.Abstained || dLeg.Record.Reason != handoff.ReasonAbsentSupport || !dLeg.Legacy {
		t.Fatalf("Select legacy = (%+v, %v)", dLeg, err)
	}

	// Revoke ONLY claim-a in t1: only t1/alpha is quarantined; t1/beta and t2/alpha remain active and eligible.
	affected, err := cat.RevokeClaim("t1", "claim-a", 2, 1, handoff.ReasonStaleRevision)
	if err != nil || !slices.Equal(affected, []handoff.AdviceKey{kAlpha1}) {
		t.Fatalf("RevokeClaim affected=%v err=%v, want [%v]", affected, err, kAlpha1)
	}
	if st, ok := cat.Status(kAlpha1); !ok || st.Status != handoff.StatusQuarantined || st.QuarantineReason != handoff.ReasonStaleRevision {
		t.Fatalf("alpha status = (%+v, %v)", st, ok)
	}
	if st, ok := cat.Status(kBeta1); !ok || st.Status != handoff.StatusActive {
		t.Fatalf("beta status = (%+v, %v)", st, ok)
	}
	if res, err := cat.Select(kBeta1, inT1); err != nil || !res.Record.Eligible {
		t.Fatalf("beta should remain eligible: (%+v, %v)", res, err)
	}
	if res, err := cat.Select(kT2Alpha, inT2); err != nil || !res.Record.Eligible {
		t.Fatalf("t2/alpha should remain eligible: (%+v, %v)", res, err)
	}
	// Passing stale inT1 cannot resurrect quarantined t1/alpha.
	if res, err := cat.Select(kAlpha1, inT1); err != nil || res.Record.Eligible || res.Record.Reason != handoff.ReasonStaleRevision {
		t.Fatalf("quarantined alpha with old inputs = (%+v, %v)", res, err)
	}

	// Earlier decision records are immutable even if caller mutates returned slice.
	snapLog := cat.Decisions()
	snapLog[0].Reason = "mutated"
	snapLog[0].ObservedSnapshotPins["obs-shared"] = "hacked"
	freshLog := cat.Decisions()
	if freshLog[0].Reason != handoff.ReasonEligible || freshLog[0].ObservedSnapshotPins["obs-shared"] != dig {
		t.Fatalf("earlier decision was mutated: %+v", freshLog[0])
	}

	// Rollback & stale claim-floor checks on Register.
	if _, err := cat.Register(alpha1); !errors.Is(err, handoff.ErrAdviceExists) {
		t.Fatalf("duplicate gen 1 err=%v, want ErrAdviceExists", err)
	}
	alpha2Stale, _, _ := f.makeLessonCandidate(t, "alpha", 2, []uint16{701, 1, 3, 3}, alphaClaims1, []handoff.SourceBinding{srcT1}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if _, err := cat.Register(alpha2Stale); !errors.Is(err, handoff.ErrStaleRevision) {
		t.Fatalf("gen 2 stale claim err=%v, want ErrStaleRevision", err)
	}

	// Register gen 2 with updated claim-a rev 2.
	alphaClaims2 := []handoff.ClaimBinding{
		{Tenant: "t1", ClaimID: "claim-a", Revision: 2},
		{Tenant: "t1", ClaimID: "claim-shared", Revision: 1},
	}
	alpha2, _, _ := f.makeLessonCandidate(t, "alpha", 2, []uint16{701, 1, 4, 4}, alphaClaims2, []handoff.SourceBinding{srcT1}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if _, err := cat.Register(alpha2); err != nil {
		t.Fatalf("Register alpha2: %v", err)
	}
	inT1v2 := inT1
	inT1v2.Claims = []handoff.ApprovedClaim{
		{Tenant: "t1", ClaimID: "claim-a", Revision: 2},
		{Tenant: "t1", ClaimID: "claim-b", Revision: 1},
		{Tenant: "t1", ClaimID: "claim-shared", Revision: 1},
	}
	if res, err := cat.Select(kAlpha1, inT1v2); err != nil || !res.Record.Eligible || res.Record.SelectedGeneration != 2 {
		t.Fatalf("Select alpha2 = (%+v, %v)", res, err)
	}

	// Revoke source obs-shared at gen 2: t1/alpha must abstain and NEVER auto-select gen 1.
	if _, err := cat.RevokeSource("t1", "obs-shared", 2, 2, handoff.ReasonStaleRevision); err != nil {
		t.Fatalf("RevokeSource: %v", err)
	}
	if res, err := cat.Select(kAlpha1, inT1v2); err != nil || res.Record.Eligible || res.Record.SelectedGeneration != 0 || res.Record.Reason != handoff.ReasonStaleRevision {
		t.Fatalf("alpha after source revoke = (%+v, %v), must abstain with no fallback to gen 1", res, err)
	}
	// Registering gen 1 after gen 2 fails with ErrGenerationRollback; gen 3 with old source gen 1 fails with ErrStaleSource.
	if _, err := cat.Register(alpha1); !errors.Is(err, handoff.ErrGenerationRollback) {
		t.Fatalf("rollback gen 1 err=%v, want ErrGenerationRollback", err)
	}
	alpha3OldSrc, _, _ := f.makeLessonCandidate(t, "alpha", 3, []uint16{701, 1, 5, 5}, alphaClaims2, []handoff.SourceBinding{srcT1}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if _, err := cat.Register(alpha3OldSrc); !errors.Is(err, handoff.ErrStaleSource) {
		t.Fatalf("gen 3 old source err=%v, want ErrStaleSource", err)
	}

	// Historical replay preserves quarantined gen 1 bytes and legacy gen 0 bytes with Historical=true, ActiveEligible=false.
	if gens := cat.History(kAlpha1); !slices.Equal(gens, []uint64{1, 2}) {
		t.Fatalf("alpha History = %v, want [1 2]", gens)
	}
	hist1, err := cat.ReplayHistorical(kAlpha1, 1)
	if err != nil || !hist1.Historical || hist1.Mode != basehandoff.HistoricalReplayMode || hist1.ActiveEligible ||
		hist1.Legacy || hist1.Status != handoff.StatusQuarantined || hist1.QuarantineReason != handoff.ReasonStaleRevision ||
		!bytes.Equal(hist1.SignedEnvelope, alpha1Env) || !slices.Equal(hist1.Lesson.Tokens, []uint16{701, 1, 1, 1}) {
		t.Fatalf("ReplayHistorical alpha gen 1 = (%+v, %v)", hist1, err)
	}
	histLeg, err := cat.ReplayHistorical(kLegacy, 0)
	if err != nil || !histLeg.Historical || histLeg.ActiveEligible || !histLeg.Legacy ||
		!bytes.Equal(histLeg.SignedEnvelope, legacyOrig) || !slices.Equal(histLeg.Lesson.Tokens, []uint16{531, 1, 7, 7}) {
		t.Fatalf("ReplayHistorical legacy = (%+v, %v)", histLeg, err)
	}
	if _, err := cat.ReplayHistorical(kAlpha1, 99); !errors.Is(err, handoff.ErrAdviceNotFound) {
		t.Fatalf("missing history err=%v", err)
	}

	// RevokeIdentity in t1 blocks t1 registrations with that signer while leaving t2/alpha untouched.
	if _, err := cat.RevokeIdentity("t1", f.signerPub.ID(), 3); err != nil {
		t.Fatalf("RevokeIdentity: %v", err)
	}
	srcT1g2 := srcT1
	srcT1g2.Generation = 2
	alpha3RevSigner, _, _ := f.makeLessonCandidate(t, "alpha", 4, []uint16{701, 1, 6, 6}, alphaClaims2, []handoff.SourceBinding{srcT1g2}, f.signer, f.teacher, []string{"teacher-1"}, 0)
	if _, err := cat.Register(alpha3RevSigner); !errors.Is(err, handoff.ErrRevokedIdentity) {
		t.Fatalf("register with revoked signer err=%v, want ErrRevokedIdentity", err)
	}
	if res, err := cat.Select(kT2Alpha, inT2); err != nil || !res.Record.Eligible {
		t.Fatalf("t2/alpha affected by t1 RevokeIdentity: (%+v, %v)", res, err)
	}
}

func readBankCounts(t *testing.T, r *bank.Reader) [27]int {
	t.Helper()
	var out [27]int
	for a := range 3 {
		for b := range 3 {
			q, err := r.Query(a, b)
			if err != nil {
				t.Fatalf("bank.Query(%d,%d): %v", a, b, err)
			}
			for k := range 3 {
				out[(a*3+b)*3+k] = q.Counts[k]
			}
		}
	}
	return out
}

func sha256File(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func TestL02IsolationCleanReplayAndZeroObservedMutation(t *testing.T) {
	f := newL02Fixture(t)
	obsDir := t.TempDir()
	vbDir := t.TempDir()

	// Publish a real observed Memoria room matching L01's corrected [7, 0, 5] counts at (1, 2).
	var obsEvs [12]bank.Event
	for i := range 7 {
		obsEvs[i] = bank.Event{A: 1, B: 2, Outcome: 0}
	}
	for i := 7; i < 12; i++ {
		obsEvs[i] = bank.Event{A: 1, B: 2, Outcome: 2}
	}
	obsPin, err := bank.Publish(obsDir, "l01-handoff-room", "", []bank.Batch{{ID: "handoff-writer-02", Events: obsEvs}})
	if err != nil {
		t.Fatalf("bank.Publish: %v", err)
	}
	obsJSONPath := filepath.Join(obsDir, "l01-handoff-room", obsPin+".json")
	obsIDSPath := filepath.Join(obsDir, "l01-handoff-room", obsPin+".ids")
	obsJSONBefore := sha256File(t, obsJSONPath)
	obsIDSBefore := sha256File(t, obsIDSPath)
	obsReaderBefore, err := bank.Open(os.DirFS(obsDir), "l01-handoff-room", obsPin)
	if err != nil {
		t.Fatalf("bank.Open: %v", err)
	}
	obsCountsBefore := readBankCounts(t, obsReaderBefore)
	// Confirm cross-repo compatibility: L01 handoff counts equal real Memoria bank counts across all 27 cells.
	if obsCountsBefore != f.l01.Counts {
		t.Fatalf("observed bank counts %v != L01 handoff counts %v", obsCountsBefore, f.l01.Counts)
	}
	if obsPin != f.l01.Pin {
		t.Fatalf("observed bank pin %s != L01 handoff pin %s", obsPin, f.l01.Pin)
	}

	// Cross-schema isolation: handoff.Open rejects observed tell-abc-v1 (field/schema mismatch); bank.Open & base/memoria reject cogitamus-votes-v1.
	if _, err := handoff.Open(os.DirFS(obsDir), "l01-handoff-room", obsPin); err == nil || (!errors.Is(err, handoff.ErrInvalidSnapshot) && !errors.Is(err, handoff.ErrNonCanonical)) {
		t.Fatalf("handoff.Open accepted observed snapshot: %v", err)
	}
	staleL01Src := handoff.SourceBinding{
		Tenant:         "t1",
		Room:           f.l01.Room,
		Schema:         handoff.MemorySupportHandoffSchema,
		Pin:            "b0c11ccca51c26d90336925dda9289d6ad8c6bddf85c542663615cd93cceb067",
		Generation:     1,
		PolicyRevision: f.l01.PolicyRevision,
		InputKind:      handoff.InputKindObserved,
	}
	alpha1Claims := []handoff.ClaimBinding{
		{Tenant: "t1", ClaimID: "alpha-expiry-gate", Revision: 2},
		{Tenant: "t1", ClaimID: "alpha-source", Revision: 1},
	}
	alpha1, _, alpha1Pin := f.makeVoteBankCandidate(t, vbDir, "vb-alpha-r1", "teacher-1", "alpha", 1,
		handoff.TeacherVotes{1, 1, 20}, false, alpha1Claims, []handoff.SourceBinding{staleL01Src})
	if _, err := bank.Open(os.DirFS(vbDir), "vb-alpha-r1", alpha1Pin); err == nil {
		t.Fatal("bank.Open accepted cogitamus-votes-v1 snapshot")
	}
	if _, err := basememoria.Read(vbDir, "vb-alpha-r1", alpha1Pin); err == nil {
		t.Fatal("base/memoria.Read accepted cogitamus-votes-v1 snapshot")
	}

	// CheckObservedIsolation rejects vote-bank schema, teacher_vote, forecast, held_out, and room alias.
	for name, tc := range map[string][4]string{
		"alias":        {"r1", "r1", bank.Schema, handoff.InputKindObserved},
		"votes_schema": {"r1", "r2", handoff.VoteBankSchema, handoff.InputKindObserved},
		"teacher_vote": {"r1", "r2", bank.Schema, handoff.InputKindTeacherVote},
		"forecast":     {"r1", "r2", bank.Schema, handoff.InputKindForecast},
		"held_out":     {"r1", "r2", bank.Schema, handoff.InputKindHeldOut},
	} {
		if err := handoff.CheckObservedIsolation(tc[0], tc[1], tc[2], tc[3]); !errors.Is(err, handoff.ErrSchemaIsolation) {
			t.Errorf("CheckObservedIsolation(%s) err=%v, want ErrSchemaIsolation", name, err)
		}
	}

	// Also confirm SignSupportRecord rejects forecast/held_out/teacher_vote/votes-v1/room-alias sources.
	for _, kind := range []string{handoff.InputKindTeacherVote, handoff.InputKindForecast, handoff.InputKindHeldOut} {
		badSrc := f.l01SourceBinding()
		badSrc.InputKind = kind
		if _, _, err := handoff.SignSupportRecord(handoff.SupportRecord{
			AdviceID: "bad", AdviceGeneration: 1,
			ArtifactKind: handoff.ArtifactKindVoteBank, ArtifactSchema: handoff.VoteBankSchema,
			ArtifactDigest: alpha1Pin, Room: "vb-alpha-r1",
			PolicyRevision: f.l01.PolicyRevision, Authority: f.auth,
			WriterProvenance: handoff.WriterProvenance{WriterIDs: []string{"teacher-1"}, RegistryDigest: strings.Repeat("1", 64), SourceKind: handoff.InputKindTeacherVote},
			Sources:          []handoff.SourceBinding{badSrc},
			Claims:           f.l01Claims(),
		}, f.signer); !errors.Is(err, handoff.ErrSchemaIsolation) {
			t.Errorf("SignSupportRecord(%s) err=%v, want ErrSchemaIsolation", kind, err)
		}
	}

	// Build full catalog: alpha (gen 1 revoked -> gen 2 eligible), beta (eligible), gamma (revoked_identity), delta (stale), legacy (gen 0).
	weightsBefore := f.student.WeightsDigest()
	alpha2, _, _ := f.makeVoteBankCandidate(t, vbDir, "vb-alpha-r2", "teacher-1", "alpha", 2,
		handoff.TeacherVotes{18, 1, 1}, true, f.l01Claims(), []handoff.SourceBinding{f.l01SourceBinding()})
	beta1, _, _ := f.makeVoteBankCandidate(t, vbDir, "vb-beta-r1", "teacher-2", "beta", 1,
		handoff.TeacherVotes{10, 2, 0}, false, f.l01Claims(), []handoff.SourceBinding{f.l01SourceBinding()})
	gammaClaims := []handoff.ClaimBinding{
		{Tenant: "t1", ClaimID: "alpha-expiry-gate", Revision: 2},
		{Tenant: "t1", ClaimID: "alpha-source", Revision: 2, AuthorID: "revoked-author"},
	}
	gamma1, _, _ := f.makeVoteBankCandidate(t, vbDir, "vb-gamma-r1", "teacher-1", "gamma", 1,
		handoff.TeacherVotes{0, 0, 100}, false, gammaClaims, []handoff.SourceBinding{f.l01SourceBinding()})
	deltaClaims := []handoff.ClaimBinding{
		{Tenant: "t1", ClaimID: "alpha-expiry-gate", Revision: 2},
		{Tenant: "t1", ClaimID: "alpha-source", Revision: 1},
	}
	delta1, _, _ := f.makeVoteBankCandidate(t, vbDir, "vb-delta-r1", "teacher-1", "delta", 1,
		handoff.TeacherVotes{0, 100, 0}, false, deltaClaims, []handoff.SourceBinding{f.l01SourceBinding()})
	legacyEnv, err := basehandoff.Seal([]uint16{531, 1, 4, 5})
	if err != nil {
		t.Fatal(err)
	}

	cat := handoff.NewAdviceCatalog()
	for _, c := range []handoff.AdviceCandidate{alpha1, beta1, gamma1, delta1} {
		if _, err := cat.Register(c); err != nil {
			t.Fatalf("Register: %v", err)
		}
	}
	if _, err := cat.RegisterLegacyLesson("t1", "legacy", legacyEnv); err != nil {
		t.Fatal(err)
	}
	// Quarantine pre-correction gen 1 source/claim entries (alpha1 at gen 1, delta1 at rev 1) while preserving beta1/gamma1 at gen 2/rev 2.
	if _, err := cat.RevokeClaim("t1", "alpha-source", 2, 1, handoff.ReasonStaleRevision); err != nil {
		t.Fatal(err)
	}
	if _, err := cat.RevokeSource("t1", "l01-handoff-room", 2, 1, handoff.ReasonStaleRevision); err != nil {
		t.Fatal(err)
	}
	// A brand-new AdviceID referencing the withdrawn gen 1 source is rejected by the tenant-wide floor.
	alphaDup, _, _ := f.makeVoteBankCandidate(t, vbDir, "vb-alpha-dup", "teacher-1", "alpha-new-stale", 1,
		handoff.TeacherVotes{1, 1, 20}, false, f.l01Claims(), []handoff.SourceBinding{staleL01Src})
	if _, err := cat.Register(alphaDup); !errors.Is(err, handoff.ErrStaleSource) {
		t.Fatalf("new AdviceID with stale source gen 1 err=%v, want ErrStaleSource", err)
	}
	if _, err := cat.Register(alpha2); err != nil {
		t.Fatalf("Register alpha2: %v", err)
	}
	// Register delta2 at rev 2 of alpha-source with a separate stale claim-extra rev 1 for Reconcile.
	delta2Claims := []handoff.ClaimBinding{
		{Tenant: "t1", ClaimID: "alpha-expiry-gate", Revision: 2},
		{Tenant: "t1", ClaimID: "alpha-source", Revision: 2},
		{Tenant: "t1", ClaimID: "claim-extra", Revision: 1},
	}
	delta2, _, _ := f.makeVoteBankCandidate(t, vbDir, "vb-delta-r2", "teacher-1", "delta", 2,
		handoff.TeacherVotes{0, 100, 0}, false, delta2Claims, []handoff.SourceBinding{f.l01SourceBinding()})
	if _, err := cat.Register(delta2); err != nil {
		t.Fatalf("Register delta2: %v", err)
	}

	inV2 := f.baseInputs()
	inV2.RevokedIdentities["revoked-author"] = true
	inV2.Claims = append(inV2.Claims, handoff.ApprovedClaim{Tenant: "t1", ClaimID: "claim-extra", Revision: 2})

	// Reconcile quarantines gamma and delta while leaving alpha2 and beta2 active.
	quarantined, err := cat.Reconcile("t1", inV2, 2)
	if err != nil || len(quarantined) != 2 {
		t.Fatalf("Reconcile = (%+v, %v), want 2 quarantined (delta, gamma)", quarantined, err)
	}
	if quarantined[0].Key.AdviceID != "delta" || quarantined[0].Reason != handoff.ReasonStaleRevision ||
		quarantined[1].Key.AdviceID != "gamma" || quarantined[1].Reason != handoff.ReasonRevokedIdentity {
		t.Fatalf("unexpected Reconcile result: %+v", quarantined)
	}

	// Recompute rejects outRoom aliasing observed source room.
	if _, err := cat.RecomputeActiveVoteBank("t1", inV2, "l01-handoff-room"); !errors.Is(err, handoff.ErrSchemaIsolation) {
		t.Fatalf("alias outRoom err=%v, want ErrSchemaIsolation", err)
	}

	// RecomputeActiveVoteBank merges ONLY eligible alpha2 + beta2 = [28, 3, 1] at (1, 2).
	rep, err := cat.RecomputeActiveVoteBank("t1", inV2, "recomputed-votes")
	if err != nil || rep.Abstained || rep.EligibleCount != 2 || rep.ExcludedCount != 3 ||
		rep.VoteBank == nil || rep.VoteBank.Cells[1*3+2] != (handoff.TeacherVotes{28, 3, 1}) {
		t.Fatalf("RecomputeActiveVoteBank = (%+v, %v)", rep, err)
	}
	// Verify SelectAndDecide flips bare student C (2) to A (0) using alpha2.
	sel, err := cat.SelectAndDecide(handoff.AdviceKey{Tenant: "t1", AdviceID: "alpha"}, inV2, f.student, 1, 2, handoff.DefaultTemperature)
	if err != nil || !sel.Record.Eligible || sel.Record.Decision.Action != 0 || !sel.Record.Decision.UsedTeacher {
		t.Fatalf("SelectAndDecide alpha2 = (%+v, %v)", sel, err)
	}

	// Clean replay in a brand-new catalog with ONLY eligible inputs must match bit-for-bit.
	cleanCat := handoff.NewAdviceCatalog()
	if _, err := cleanCat.Register(alpha2); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanCat.Register(beta1); err != nil {
		t.Fatal(err)
	}
	cleanRep, err := cleanCat.RecomputeActiveVoteBank("t1", inV2, "recomputed-votes")
	if err != nil || cleanRep.CanonicalPin != rep.CanonicalPin || *cleanRep.VoteBank != *rep.VoteBank || !slices.Equal(cleanRep.Included, rep.Included) {
		t.Fatalf("clean replay diverged: clean=%+v orig=%+v", cleanRep, rep)
	}
	for a := range 3 {
		for b := range 3 {
			logits, _ := f.student.Score(a, b)
			dOrig, err1 := handoff.Blend(*rep.VoteBank, a, b, logits, handoff.DefaultTemperature)
			dClean, err2 := handoff.Blend(*cleanRep.VoteBank, a, b, logits, handoff.DefaultTemperature)
			if err1 != nil || err2 != nil || dOrig != dClean {
				t.Fatalf("blend (%d,%d) diverged: (%+v,%v) vs (%+v,%v)", a, b, dOrig, err1, dClean, err2)
			}
		}
	}

	// Empty eligible set abstains cleanly.
	emptyCat := handoff.NewAdviceCatalog()
	if emptyRep, err := emptyCat.RecomputeActiveVoteBank("t1", inV2, "recomputed-votes"); err != nil || !emptyRep.Abstained || emptyRep.Reason != handoff.ReasonAbsentSupport {
		t.Fatalf("empty recompute = (%+v, %v)", emptyRep, err)
	}

	// Historical replay of quarantined vote bank alpha gen 1 returns original votes with Historical=true, ActiveEligible=false.
	histVB, err := cat.ReplayHistorical(handoff.AdviceKey{Tenant: "t1", AdviceID: "alpha"}, 1)
	if err != nil || !histVB.Historical || histVB.ActiveEligible || histVB.Status != handoff.StatusQuarantined ||
		histVB.VoteBank == nil || histVB.VoteBank.Cells[1*3+2] != (handoff.TeacherVotes{1, 1, 20}) {
		t.Fatalf("ReplayHistorical alpha gen 1 vb = (%+v, %v)", histVB, err)
	}

	// Envelope-only vote bank (no disk root, CanonicalPin bound) succeeds on matching pin and fails on mismatch.
	envOnlyVB := handoff.VoteBank{Room: "vb-env-only"}
	envOnlyVB.Cells[1*3+2] = handoff.TeacherVotes{9, 1, 0}
	cpin, err := envOnlyVB.CanonicalPin()
	if err != nil {
		t.Fatal(err)
	}
	envOnlyVB.Pin = cpin
	envOnlyBytes, err := handoff.SealVoteBankWithIdentities(envOnlyVB, f.teacher, f.receiverPub)
	if err != nil {
		t.Fatal(err)
	}
	envOnlyInfo, err := basehandoff.OpenVerified(envOnlyBytes)
	if err != nil {
		t.Fatal(err)
	}
	_, envOnlyRaw, err := handoff.SignSupportRecord(handoff.SupportRecord{
		AdviceID: "env-only", AdviceGeneration: 1,
		ArtifactKind: handoff.ArtifactKindVoteBank, ArtifactSchema: handoff.VoteBankSchema,
		ArtifactDigest: cpin, EnvelopeDigest: envOnlyInfo.Digest, Room: "vb-env-only",
		PolicyRevision: f.l01.PolicyRevision, Authority: f.auth,
		WriterProvenance: handoff.WriterProvenance{SenderID: envOnlyInfo.SenderID, WriterIDs: []string{"teacher-1"}, SourceKind: handoff.InputKindTeacherVote},
		Sources:          []handoff.SourceBinding{f.l01SourceBinding()},
		Claims:           f.l01Claims(),
	}, f.signer)
	if err != nil {
		t.Fatal(err)
	}
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{SignedEnvelope: envOnlyBytes, SupportRaw: envOnlyRaw}, inV2); !vr.Eligible || vr.VoteBank.Pin != cpin {
		t.Fatalf("envelope-only vote bank = %+v", vr)
	}
	badPinVB := envOnlyVB
	badPinVB.Pin = strings.Repeat("e", 64)
	badPinBytes, err := handoff.SealVoteBankWithIdentities(badPinVB, f.teacher, f.receiverPub)
	if err != nil {
		t.Fatal(err)
	}
	badPinInfo, err := basehandoff.OpenVerified(badPinBytes)
	if err != nil {
		t.Fatal(err)
	}
	_, badPinRaw, err := handoff.SignSupportRecord(handoff.SupportRecord{
		AdviceID: "env-only-bad-pin", AdviceGeneration: 1,
		ArtifactKind: handoff.ArtifactKindVoteBank, ArtifactSchema: handoff.VoteBankSchema,
		ArtifactDigest: badPinVB.Pin, EnvelopeDigest: badPinInfo.Digest, Room: "vb-env-only",
		PolicyRevision: f.l01.PolicyRevision, Authority: f.auth,
		WriterProvenance: handoff.WriterProvenance{SenderID: badPinInfo.SenderID, WriterIDs: []string{"teacher-1"}, SourceKind: handoff.InputKindTeacherVote},
		Sources:          []handoff.SourceBinding{f.l01SourceBinding()},
		Claims:           f.l01Claims(),
	}, f.signer)
	if err != nil {
		t.Fatal(err)
	}
	if vr := handoff.VerifyAdvice(handoff.AdviceCandidate{SignedEnvelope: badPinBytes, SupportRaw: badPinRaw}, inV2); vr.Eligible || vr.Reason != handoff.ReasonArtifactMismatch {
		t.Fatalf("envelope-only bad canonical pin = %+v, want artifact_mismatch", vr)
	}

	// Confirm ZERO change to observed Memoria snapshot bytes, all 27 counts, L01 fixture, and frozen student weights.
	if sha256File(t, obsJSONPath) != obsJSONBefore || sha256File(t, obsIDSPath) != obsIDSBefore {
		t.Fatal("observed Memoria snapshot bytes changed after advisory operations")
	}
	obsReaderAfter, err := bank.Open(os.DirFS(obsDir), "l01-handoff-room", obsPin)
	if err != nil || readBankCounts(t, obsReaderAfter) != obsCountsBefore {
		t.Fatalf("observed counts changed: (%+v, %v)", obsReaderAfter, err)
	}
	if f.student.WeightsDigest() != weightsBefore {
		t.Fatal("frozen student weights changed")
	}
}

func TestL02RequiredSourceClaimDigestThreeWayMatrix(t *testing.T) {
	f := newL02Fixture(t)
	d1 := strings.Repeat("a", 64)
	d2 := strings.Repeat("b", 64)
	d3 := strings.Repeat("c", 64)

	buildInputs := func(scDigest, acDigest string, required bool, omitAC bool) (handoff.ApprovedInputs, handoff.SourceBinding) {
		t.Helper()
		h := f.l01
		h.Claims = slices.Clone(f.l01.Claims)
		// alpha-source is index 1 in the L01 fixture.
		h.Claims[1].Digest = scDigest
		h.Claims[1].Required = required
		raw := rehashHandoff(t, h)
		decoded, err := handoff.DecodeMemorySupportHandoff(raw)
		if err != nil {
			t.Fatalf("DecodeMemorySupportHandoff: %v", err)
		}
		in := f.baseInputs()
		in.Sources = []handoff.ApprovedSource{handoff.ApprovedSourceFromHandoff(decoded)}
		if omitAC {
			in.Claims = []handoff.ApprovedClaim{in.Claims[0]}
		} else {
			in.Claims[1].EvidenceDigest = acDigest
		}
		src := f.l01SourceBinding()
		src.SupportSHA256 = decoded.SupportSHA256
		return in, src
	}

	cases := []struct {
		name       string
		required   bool
		scDigest   string
		acDigest   string
		dcDigest   string
		omitAC     bool
		omitDC     bool
		dcRev      uint64
		wantOK     bool
		wantReason string
	}{
		// Full matrix when required sc.Digest is provided.
		{"req_full_match", true, d1, d1, d1, false, false, 2, true, handoff.ReasonEligible},
		{"req_both_omitted", true, d1, "", "", false, false, 2, false, handoff.ReasonAbsentSupport},
		{"req_ac_omitted", true, d1, "", d1, false, false, 2, false, handoff.ReasonAbsentSupport},
		{"req_dc_omitted", true, d1, d1, "", false, false, 2, false, handoff.ReasonAbsentSupport},
		{"req_ac_mismatch", true, d1, d2, d1, false, false, 2, false, handoff.ReasonConflict},
		{"req_dc_mismatch", true, d1, d1, d2, false, false, 2, false, handoff.ReasonConflict},
		{"req_both_mismatch_same", true, d1, d2, d2, false, false, 2, false, handoff.ReasonConflict},
		{"req_all_three_differ", true, d1, d2, d3, false, false, 2, false, handoff.ReasonConflict},
		{"req_ac_mismatch_dc_omitted", true, d1, d2, "", false, false, 2, false, handoff.ReasonConflict},
		{"req_ac_omitted_dc_mismatch", true, d1, "", d2, false, false, 2, false, handoff.ReasonConflict},
		{"req_missing_ac_dc_mismatch", true, d1, "", d2, true, false, 2, false, handoff.ReasonConflict},
		{"req_missing_dc_with_digest", true, d1, d1, "", false, true, 2, false, handoff.ReasonAbsentSupport},
		{"req_stale_dc_rev_matching_ac", true, d1, d1, d2, false, false, 1, false, handoff.ReasonStaleRevision},
		{"req_stale_dc_rev_missing_ac_digest", true, d1, "", "", false, false, 1, false, handoff.ReasonAbsentSupport},
		// No-digest-anywhere compatibility and empty source digest controls.
		{"req_no_digest_anywhere", true, "", "", "", false, false, 2, true, handoff.ReasonEligible},
		{"req_sc_empty_downstream_match", true, "", d1, d1, false, false, 2, true, handoff.ReasonEligible},
		{"req_sc_empty_ac_only", true, "", d1, "", false, false, 2, false, handoff.ReasonAbsentSupport},
		{"req_sc_empty_dc_only", true, "", "", d1, false, false, 2, false, handoff.ReasonAbsentSupport},
		{"req_sc_empty_downstream_mismatch", true, "", d1, d2, false, false, 2, false, handoff.ReasonConflict},
		// Optional source claim controls (preserve prior behavior).
		{"opt_sc_digest_omitted_downstream", false, d1, "", "", false, false, 2, true, handoff.ReasonEligible},
		{"opt_sc_digest_conflict", false, d1, d2, d2, false, false, 2, false, handoff.ReasonConflict},
	}

	vbDir := t.TempDir()
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in, src := buildInputs(tc.scDigest, tc.acDigest, tc.required, tc.omitAC)
			claims := f.l01Claims()
			if tc.omitDC {
				claims = []handoff.ClaimBinding{claims[0]}
			} else {
				claims[1].Revision = tc.dcRev
				claims[1].EvidenceDigest = tc.dcDigest
			}
			// Lesson path: VerifyAdvice + AdviceCatalog.Select.
			lesson, _, _ := f.makeLessonCandidate(t, "lesson-"+tc.name, 1, []uint16{901, 1, uint16(i + 1)}, claims, []handoff.SourceBinding{src}, f.signer, f.teacher, []string{"teacher-1"}, 0)
			vr := handoff.VerifyAdvice(lesson, in)
			if vr.Eligible != tc.wantOK || vr.Reason != tc.wantReason {
				t.Fatalf("VerifyAdvice(lesson) = (eligible=%v reason=%s detail=%s), want (%v %s)", vr.Eligible, vr.Reason, vr.Detail, tc.wantOK, tc.wantReason)
			}
			cat := handoff.NewAdviceCatalog()
			key, err := cat.Register(lesson)
			if err != nil {
				t.Fatalf("Register(lesson): %v", err)
			}
			sel, err := cat.Select(key, in)
			if err != nil || sel.Record.Eligible != tc.wantOK || sel.Record.Reason != tc.wantReason {
				t.Fatalf("Select(lesson) = (%+v, %v), want eligible=%v reason=%s", sel.Record, err, tc.wantOK, tc.wantReason)
			}

			// Vote-bank path: VerifyAdvice + AdviceCatalog.Select.
			vbRoom := fmt.Sprintf("vb-dig-%d", i)
			vbCand, _, _ := f.makeVoteBankCandidate(t, vbDir, vbRoom, "teacher-1", "vb-"+tc.name, 1, handoff.TeacherVotes{6, 1, 0}, false, claims, []handoff.SourceBinding{src})
			vrVB := handoff.VerifyAdvice(vbCand, in)
			if vrVB.Eligible != tc.wantOK || vrVB.Reason != tc.wantReason {
				t.Fatalf("VerifyAdvice(vb) = (eligible=%v reason=%s detail=%s), want (%v %s)", vrVB.Eligible, vrVB.Reason, vrVB.Detail, tc.wantOK, tc.wantReason)
			}
			vbKey, err := cat.Register(vbCand)
			if err != nil {
				t.Fatalf("Register(vb): %v", err)
			}
			selVB, err := cat.Select(vbKey, in)
			if err != nil || selVB.Record.Eligible != tc.wantOK || selVB.Record.Reason != tc.wantReason {
				t.Fatalf("Select(vb) = (%+v, %v), want eligible=%v reason=%s", selVB.Record, err, tc.wantOK, tc.wantReason)
			}
		})
	}

	// Catalog RecomputeActiveVoteBank & Reconcile confirm exclusion/quarantine when required source digest is unconfirmed.
	inFull, srcD1 := buildInputs(d1, d1, true, false)
	inOmitAC, _ := buildInputs(d1, "", true, false)
	claimsMatch := f.l01Claims()
	claimsMatch[1].EvidenceDigest = d1
	claimsOmit := f.l01Claims()
	claimsMismatch := f.l01Claims()
	claimsMismatch[1].EvidenceDigest = d2
	vbMatch, _, _ := f.makeVoteBankCandidate(t, vbDir, "vb-rec-ok", "teacher-1", "a-ok", 1, handoff.TeacherVotes{9, 0, 0}, false, claimsMatch, []handoff.SourceBinding{srcD1})
	vbOmit, _, _ := f.makeVoteBankCandidate(t, vbDir, "vb-rec-omit", "teacher-1", "b-omit", 1, handoff.TeacherVotes{0, 9, 0}, false, claimsOmit, []handoff.SourceBinding{srcD1})
	vbBad, _, _ := f.makeVoteBankCandidate(t, vbDir, "vb-rec-bad", "teacher-1", "c-bad", 1, handoff.TeacherVotes{0, 0, 9}, false, claimsMismatch, []handoff.SourceBinding{srcD1})
	rcat := handoff.NewAdviceCatalog()
	for _, c := range []handoff.AdviceCandidate{vbMatch, vbOmit, vbBad} {
		if _, err := rcat.Register(c); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := rcat.RecomputeActiveVoteBank("t1", inFull, "out-dig")
	if err != nil || rep.EligibleCount != 1 || rep.Included[0].Key.AdviceID != "a-ok" || rep.ExcludedCount != 2 ||
		rep.Excluded[0].Reason != handoff.ReasonAbsentSupport || rep.Excluded[1].Reason != handoff.ReasonConflict {
		t.Fatalf("RecomputeActiveVoteBank(inFull) = (%+v, %v), want [a-ok] and excluded [absent_support, conflict]", rep, err)
	}
	repOmit, err := rcat.RecomputeActiveVoteBank("t1", inOmitAC, "out-dig")
	if err != nil || !repOmit.Abstained || repOmit.EligibleCount != 0 || repOmit.ExcludedCount != 3 ||
		repOmit.Excluded[0].Reason != handoff.ReasonAbsentSupport ||
		repOmit.Excluded[1].Reason != handoff.ReasonAbsentSupport ||
		repOmit.Excluded[2].Reason != handoff.ReasonConflict {
		t.Fatalf("RecomputeActiveVoteBank(inOmitAC) = (%+v, %v), want abstained with [absent_support, absent_support, conflict]", repOmit, err)
	}
	quar, err := rcat.Reconcile("t1", inOmitAC, 1)
	if err != nil || len(quar) != 3 {
		t.Fatalf("Reconcile(inOmitAC) = (%+v, %v), want 3 quarantined", quar, err)
	}
}
