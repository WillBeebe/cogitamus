package handoff

import (
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	basehandoff "github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/memoria/bank"
	"github.com/WillBeebe/nexum/v3/nex"
)

func makeInternalLesson(t *testing.T, signer, teacher nex.Identity, rxPub nex.Public, adviceID string, gen uint64, claimRev uint64) AdviceCandidate {
	t.Helper()
	env, err := basehandoff.SealWithIdentities(teacher, rxPub, []uint16{701, 1, uint16(gen), uint16(claimRev)})
	if err != nil {
		t.Fatal(err)
	}
	info, err := basehandoff.OpenVerified(env)
	if err != nil {
		t.Fatal(err)
	}
	_, raw, err := SignSupportRecord(SupportRecord{
		AdviceID: adviceID, AdviceGeneration: gen,
		ArtifactKind: ArtifactKindLesson, ArtifactSchema: LessonArtifactSchema,
		ArtifactDigest: info.Digest, Room: "adv-internal-r1",
		PolicyRevision: "pol-v1",
		Authority:      AuthorityScope{Tenant: "t1", Subject: "s1", Principal: "reader", Purpose: "handoff"},
		WriterProvenance: WriterProvenance{
			SenderID:   info.SenderID,
			WriterIDs:  []string{"teacher-1"},
			SourceKind: InputKindLesson,
		},
		Sources: []SourceBinding{{
			Tenant: "t1", Room: "obs-internal-r1", Schema: bank.Schema,
			Pin: strings.Repeat("d", 64), Generation: 1, PolicyRevision: "pol-v1", InputKind: InputKindObserved,
		}},
		Claims: []ClaimBinding{{Tenant: "t1", ClaimID: "c1", Revision: claimRev}},
	}, signer)
	if err != nil {
		t.Fatal(err)
	}
	return AdviceCandidate{SignedEnvelope: env, SupportRaw: raw}
}

func TestL02VisibilityPointInterruptionAndConcurrentRevocation(t *testing.T) {
	signer, _ := nex.NewIdentity()
	signerPub, _ := signer.Public()
	teacher, _ := nex.NewIdentity()
	teacherPub, _ := teacher.Public()
	rx, _ := nex.NewIdentity()
	rxPub, _ := rx.Public()

	inputs := ApprovedInputs{
		Authority:         AuthorityScope{Tenant: "t1", Subject: "s1", Principal: "reader", Purpose: "handoff"},
		PolicyRevision:    "pol-v1",
		EvalTimeUnix:      100,
		TrustedSigners:    map[string]nex.Public{signerPub.ID(): signerPub},
		TrustedSenders:    map[string]nex.Public{teacherPub.ID(): teacherPub},
		ApprovedWriters:   map[string]bool{"teacher-1": true},
		RevokedIdentities: map[string]bool{},
		Sources: []ApprovedSource{{
			Tenant: "t1", Room: "obs-internal-r1", Schema: bank.Schema,
			Pin: strings.Repeat("d", 64), Generation: 1, PolicyRevision: "pol-v1",
			Authority: AuthorityScope{Tenant: "t1", Subject: "s1", Principal: "reader", Purpose: "handoff"},
			InputKind: InputKindObserved, SupportReconstructible: true, RebuildVerified: true,
		}},
		Claims: []ApprovedClaim{{Tenant: "t1", ClaimID: "c1", Revision: 1}},
	}

	cat := NewAdviceCatalog()
	key := AdviceKey{Tenant: "t1", AdviceID: "vis"}
	c1 := makeInternalLesson(t, signer, teacher, rxPub, "vis", 1, 1)

	// (1) Interruption immediately before Register commit leaves zero visible state or index leaks; retry succeeds.
	sentinel := errors.New("injected_crash_before_commit")
	cat.onRegisterBeforeCommit = func(AdviceKey, uint64) error { return sentinel }
	if _, err := cat.Register(c1); !errors.Is(err, sentinel) {
		t.Fatalf("Register before-commit err=%v, want sentinel", err)
	}
	if _, ok := cat.Status(key); ok || len(cat.byClaim) != 0 || len(cat.bySource) != 0 || len(cat.byIdentity) != 0 {
		t.Fatalf("interrupted Register leaked state: byClaim=%d bySource=%d byIdentity=%d", len(cat.byClaim), len(cat.bySource), len(cat.byIdentity))
	}
	cat.onRegisterBeforeCommit = nil
	if _, err := cat.Register(c1); err != nil {
		t.Fatalf("retry Register: %v", err)
	}

	// (2) Concurrent RevokeClaim while Register(gen 2) is paused before commit blocks gen 2 (no stale resurrection).
	entered := make(chan struct{})
	release := make(chan struct{})
	cat.onRegisterBeforeCommit = func(_ AdviceKey, gen uint64) error {
		if gen == 2 {
			close(entered)
			<-release
		}
		return nil
	}
	c2 := makeInternalLesson(t, signer, teacher, rxPub, "vis", 2, 1)
	regErr := make(chan error, 1)
	go func() {
		_, err := cat.Register(c2)
		regErr <- err
	}()
	<-entered
	if _, err := cat.RevokeClaim("t1", "c1", 2, 2, ReasonStaleRevision); err != nil {
		t.Fatalf("RevokeClaim: %v", err)
	}
	close(release)
	if err := <-regErr; !errors.Is(err, ErrStaleRevision) && !errors.Is(err, ErrGenerationRollback) {
		t.Fatalf("paused Register(gen 2) err=%v, want ErrStaleRevision or ErrGenerationRollback", err)
	}
	if st, ok := cat.Status(key); !ok || st.Status != StatusQuarantined || st.Generation != 1 {
		t.Fatalf("status after blocked concurrent Register = (%+v, %v)", st, ok)
	}
	cat.onRegisterBeforeCommit = nil

	// (3) Concurrent RevokeClaim while Select is paused before commit fails closed.
	selCat := NewAdviceCatalog()
	if _, err := selCat.Register(c1); err != nil {
		t.Fatal(err)
	}
	selEntered := make(chan struct{})
	selRelease := make(chan struct{})
	selCat.onSelectBeforeCommit = func(AdviceKey, uint64) {
		close(selEntered)
		<-selRelease
	}
	selRes := make(chan SelectionResult, 1)
	go func() {
		res, _ := selCat.Select(key, inputs)
		selRes <- res
	}()
	<-selEntered
	if _, err := selCat.RevokeClaim("t1", "c1", 2, 1, ReasonConflict); err != nil {
		t.Fatalf("RevokeClaim during Select: %v", err)
	}
	close(selRelease)
	got := <-selRes
	if got.Record.Eligible || !got.Record.Abstained || !got.Record.Quarantined || got.Record.Reason != ReasonConflict {
		t.Fatalf("paused Select = %+v, want abstained quarantined conflict", got.Record)
	}
}

func TestL02CatalogConcurrentRaceSafety(t *testing.T) {
	signer, _ := nex.NewIdentity()
	signerPub, _ := signer.Public()
	teacher, _ := nex.NewIdentity()
	teacherPub, _ := teacher.Public()
	rx, _ := nex.NewIdentity()
	rxPub, _ := rx.Public()

	inputs := ApprovedInputs{
		Authority:         AuthorityScope{Tenant: "t1", Subject: "s1", Principal: "reader", Purpose: "handoff"},
		PolicyRevision:    "pol-v1",
		EvalTimeUnix:      100,
		TrustedSigners:    map[string]nex.Public{signerPub.ID(): signerPub},
		TrustedSenders:    map[string]nex.Public{teacherPub.ID(): teacherPub},
		ApprovedWriters:   map[string]bool{"teacher-1": true},
		RevokedIdentities: map[string]bool{},
		Sources: []ApprovedSource{{
			Tenant: "t1", Room: "obs-internal-r1", Schema: bank.Schema,
			Pin: strings.Repeat("d", 64), Generation: 1, PolicyRevision: "pol-v1",
			Authority: AuthorityScope{Tenant: "t1", Subject: "s1", Principal: "reader", Purpose: "handoff"},
			InputKind: InputKindObserved, SupportReconstructible: true, RebuildVerified: true,
		}},
		Claims: []ApprovedClaim{{Tenant: "t1", ClaimID: "c1", Revision: 1}},
	}

	cat := NewAdviceCatalog()
	key := AdviceKey{Tenant: "t1", AdviceID: "race"}
	if _, err := cat.Register(makeInternalLesson(t, signer, teacher, rxPub, "race", 1, 1)); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := range 6 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 20 {
				switch id {
				case 0, 1:
					_, _ = cat.Select(key, inputs)
				case 2:
					_ = cat.Decisions()
				case 3:
					_, _ = cat.ReplayHistorical(key, 1)
				case 4:
					_, _ = cat.RecomputeActiveVoteBank("t1", inputs, "out-r1")
				case 5:
					if i == 10 {
						_, _ = cat.RevokeClaim("t1", "c1", 2, 1, ReasonStaleRevision)
					} else {
						_, _ = cat.Register(makeInternalLesson(t, signer, teacher, rxPub, "race", uint64(i+2), uint64(i+2)))
					}
				}
			}
		}(g)
	}
	wg.Wait()
	if len(cat.Decisions()) != 40 {
		t.Fatalf("Decisions len = %d, want 40", len(cat.Decisions()))
	}
}

func makeScopedLesson(t *testing.T, signer, teacher nex.Identity, rxPub nex.Public, tenant, adviceID, srcRoom string, srcGen uint64, claimID string, claimRev uint64, gen uint64) AdviceCandidate {
	t.Helper()
	env, err := basehandoff.SealWithIdentities(teacher, rxPub, []uint16{701, 1, uint16(gen), uint16(claimRev), uint16(srcGen)})
	if err != nil {
		t.Fatal(err)
	}
	info, err := basehandoff.OpenVerified(env)
	if err != nil {
		t.Fatal(err)
	}
	_, raw, err := SignSupportRecord(SupportRecord{
		AdviceID: adviceID, AdviceGeneration: gen,
		ArtifactKind: ArtifactKindLesson, ArtifactSchema: LessonArtifactSchema,
		ArtifactDigest: info.Digest, Room: "adv-scoped-r1",
		PolicyRevision: "pol-v1",
		Authority:      AuthorityScope{Tenant: tenant, Subject: "s1", Principal: "reader", Purpose: "handoff"},
		WriterProvenance: WriterProvenance{
			SenderID:   info.SenderID,
			WriterIDs:  []string{"teacher-1"},
			SourceKind: InputKindLesson,
		},
		Sources: []SourceBinding{{
			Tenant: tenant, Room: srcRoom, Schema: bank.Schema,
			Pin: strings.Repeat("d", 64), Generation: srcGen, PolicyRevision: "pol-v1", InputKind: InputKindObserved,
		}},
		Claims: []ClaimBinding{{Tenant: tenant, ClaimID: claimID, Revision: claimRev}},
	}, signer)
	if err != nil {
		t.Fatal(err)
	}
	return AdviceCandidate{SignedEnvelope: env, SupportRaw: raw}
}

func makeScopedVoteBank(t *testing.T, dir string, signer nex.Identity, tenant, adviceID, vbRoom, srcRoom string, srcGen uint64, claimID string, claimRev uint64, gen uint64, votes TeacherVotes) AdviceCandidate {
	t.Helper()
	var c Contribution
	c.ID = "teacher-1"
	c.Cells[0] = votes
	pin, err := Publish(dir, vbRoom, "", []Contribution{c})
	if err != nil {
		t.Fatal(err)
	}
	r, err := Open(os.DirFS(dir), vbRoom, pin)
	if err != nil {
		t.Fatal(err)
	}
	_, raw, err := SignSupportRecord(SupportRecord{
		AdviceID: adviceID, AdviceGeneration: gen,
		ArtifactKind: ArtifactKindVoteBank, ArtifactSchema: VoteBankSchema,
		ArtifactDigest: pin, Room: vbRoom,
		PolicyRevision: "pol-v1",
		Authority:      AuthorityScope{Tenant: tenant, Subject: "s1", Principal: "reader", Purpose: "handoff"},
		WriterProvenance: WriterProvenance{
			WriterIDs:      []string{"teacher-1"},
			RegistryDigest: r.Registry(),
			SourceKind:     InputKindTeacherVote,
		},
		Sources: []SourceBinding{{
			Tenant: tenant, Room: srcRoom, Schema: bank.Schema,
			Pin: strings.Repeat("d", 64), Generation: srcGen, PolicyRevision: "pol-v1", InputKind: InputKindObserved,
		}},
		Claims: []ClaimBinding{{Tenant: tenant, ClaimID: claimID, Revision: claimRev}},
	}, signer)
	if err != nil {
		t.Fatal(err)
	}
	return AdviceCandidate{VoteBankRoot: os.DirFS(dir), SupportRaw: raw}
}

func makeScopedInputs(signerPub, teacherPub nex.Public, tenant string, sources map[string]uint64, claims map[string]uint64) ApprovedInputs {
	auth := AuthorityScope{Tenant: tenant, Subject: "s1", Principal: "reader", Purpose: "handoff"}
	in := ApprovedInputs{
		Authority:         auth,
		PolicyRevision:    "pol-v1",
		EvalTimeUnix:      100,
		TrustedSigners:    map[string]nex.Public{signerPub.ID(): signerPub},
		TrustedSenders:    map[string]nex.Public{teacherPub.ID(): teacherPub},
		ApprovedWriters:   map[string]bool{"teacher-1": true},
		RevokedIdentities: map[string]bool{},
	}
	for room, gen := range sources {
		in.Sources = append(in.Sources, ApprovedSource{
			Tenant: tenant, Room: room, Schema: bank.Schema,
			Pin: strings.Repeat("d", 64), Generation: gen, PolicyRevision: "pol-v1",
			Authority: auth, InputKind: InputKindObserved,
			SupportReconstructible: true, RebuildVerified: true,
		})
	}
	for cid, rev := range claims {
		in.Claims = append(in.Claims, ApprovedClaim{Tenant: tenant, ClaimID: cid, Revision: rev})
	}
	return in
}

func TestL02CatalogWideTenantFloorsForConcurrentAndNewAdvice(t *testing.T) {
	signer, _ := nex.NewIdentity()
	signerPub, _ := signer.Public()
	teacher, _ := nex.NewIdentity()
	teacherPub, _ := teacher.Public()
	rx, _ := nex.NewIdentity()
	rxPub, _ := rx.Public()

	// (1) Pause FIRST Register(t1/first, X rev 1) with zero indexed subscribers; run RevokeClaim(t1, X, 2, 1, stale_revision).
	cat := NewAdviceCatalog()
	entered := make(chan struct{})
	release := make(chan struct{})
	cat.onRegisterBeforeCommit = func(k AdviceKey, _ uint64) error {
		if k == (AdviceKey{Tenant: "t1", AdviceID: "first"}) {
			close(entered)
			<-release
		}
		return nil
	}
	regErr := make(chan error, 1)
	go func() {
		_, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "first", "obs-a", 1, "claim-x", 1, 1))
		regErr <- err
	}()
	<-entered
	affected, err := cat.RevokeClaim("t1", "claim-x", 2, 1, ReasonStaleRevision)
	if err != nil || len(affected) != 0 {
		t.Fatalf("RevokeClaim with 0 subscribers = (%v, %v), want empty nil", affected, err)
	}
	close(release)
	if err := <-regErr; !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("first Register paused during RevokeClaim err=%v, want ErrStaleRevision", err)
	}
	if _, ok := cat.Status(AdviceKey{Tenant: "t1", AdviceID: "first"}); ok {
		t.Fatal("stale first Register should not have been installed")
	}
	cat.onRegisterBeforeCommit = nil

	// Different AdviceID after withdrawal is also rejected against claim-x rev 1.
	if _, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "other", "obs-a", 1, "claim-x", 1, 1)); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("new AdviceID with stale claim-x rev 1 err=%v, want ErrStaleRevision", err)
	}
	// Monotonicity: RevokeClaim with lower minRevision=1 cannot weaken floor=2.
	if _, err := cat.RevokeClaim("t1", "claim-x", 1, 2, ReasonStaleRevision); err != nil {
		t.Fatal(err)
	}
	if _, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "other2", "obs-a", 1, "claim-x", 1, 1)); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("floor regressed after lower RevokeClaim: err=%v", err)
	}

	// Newer revision recovery (claim-x rev 2) succeeds for both "first" and "other".
	kFirst, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "first", "obs-a", 1, "claim-x", 2, 1))
	if err != nil {
		t.Fatalf("recovery Register(first, rev 2): %v", err)
	}
	if res, err := cat.Select(kFirst, makeScopedInputs(signerPub, teacherPub, "t1", map[string]uint64{"obs-a": 1}, map[string]uint64{"claim-x": 2})); err != nil || !res.Record.Eligible {
		t.Fatalf("recovery Select(first, rev 2) = (%+v, %v)", res, err)
	}

	// Selective isolation within t1: unrelated claim-y rev 1 remains registerable and selectable even across concurrent RevokeClaim(t1, claim-x, 3, ...).
	kUnrel, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "unrel", "obs-a", 1, "claim-y", 1, 1))
	if err != nil {
		t.Fatalf("Register unrelated claim-y: %v", err)
	}
	uEntered := make(chan struct{})
	uRelease := make(chan struct{})
	cat.onSelectBeforeCommit = func(k AdviceKey, _ uint64) {
		if k == kUnrel {
			close(uEntered)
			<-uRelease
		}
	}
	uResCh := make(chan SelectionResult, 1)
	go func() {
		res, _ := cat.Select(kUnrel, makeScopedInputs(signerPub, teacherPub, "t1", map[string]uint64{"obs-a": 1}, map[string]uint64{"claim-y": 1}))
		uResCh <- res
	}()
	<-uEntered
	if _, err := cat.RevokeClaim("t1", "claim-x", 3, 2, ReasonStaleRevision); err != nil {
		t.Fatal(err)
	}
	close(uRelease)
	if uRes := <-uResCh; !uRes.Record.Eligible {
		t.Fatalf("unrelated Select(claim-y) disrupted by RevokeClaim(claim-x): %+v", uRes.Record)
	}
	cat.onSelectBeforeCommit = nil

	// Tenant control: t2 can still register and select claim-x rev 1.
	kT2, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t2", "first", "obs-a", 1, "claim-x", 1, 1))
	if err != nil {
		t.Fatalf("t2 Register(claim-x rev 1): %v", err)
	}
	if res, err := cat.Select(kT2, makeScopedInputs(signerPub, teacherPub, "t2", map[string]uint64{"obs-a": 1}, map[string]uint64{"claim-x": 1})); err != nil || !res.Record.Eligible {
		t.Fatalf("t2 Select(claim-x rev 1) = (%+v, %v)", res, err)
	}

	// (2) Pause FIRST Register(t1/srcfirst, obs-s gen 1) with zero subscribers; run RevokeSource(t1, obs-s, 2, 1, stale_revision).
	sEntered := make(chan struct{})
	sRelease := make(chan struct{})
	cat.onRegisterBeforeCommit = func(k AdviceKey, _ uint64) error {
		if k == (AdviceKey{Tenant: "t1", AdviceID: "srcfirst"}) {
			close(sEntered)
			<-sRelease
		}
		return nil
	}
	sErr := make(chan error, 1)
	go func() {
		_, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "srcfirst", "obs-s", 1, "claim-y", 1, 1))
		sErr <- err
	}()
	<-sEntered
	if aff, err := cat.RevokeSource("t1", "obs-s", 2, 1, ReasonStaleRevision); err != nil || len(aff) != 0 {
		t.Fatalf("RevokeSource with 0 subscribers = (%v, %v)", aff, err)
	}
	close(sRelease)
	if err := <-sErr; !errors.Is(err, ErrStaleSource) {
		t.Fatalf("first Register paused during RevokeSource err=%v, want ErrStaleSource", err)
	}
	cat.onRegisterBeforeCommit = nil
	if _, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "srcother", "obs-s", 1, "claim-y", 1, 1)); !errors.Is(err, ErrStaleSource) {
		t.Fatalf("new AdviceID with stale source err=%v, want ErrStaleSource", err)
	}
	if _, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "srcfirst", "obs-s", 2, "claim-y", 1, 1)); err != nil {
		t.Fatalf("recovery Register(obs-s gen 2): %v", err)
	}
	// Tenant control for source floor.
	if _, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t2", "srcfirst", "obs-s", 1, "claim-y", 1, 1)); err != nil {
		t.Fatalf("t2 Register(obs-s gen 1): %v", err)
	}
	// Unconditional revocations (minVersion == 0) with zero subscribers block all revisions/generations with matching error.
	if _, err := cat.RevokeSource("t1", "obs-blocked", 0, 1, ReasonConflict); err != nil {
		t.Fatal(err)
	}
	if _, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "blk-s", "obs-blocked", 99, "claim-y", 1, 1)); !errors.Is(err, ErrConflict) {
		t.Fatalf("unconditional RevokeSource err=%v, want ErrConflict", err)
	}
	if _, err := cat.RevokeClaim("t1", "claim-blocked", 0, 1, ReasonRevokedIdentity); err != nil {
		t.Fatal(err)
	}
	if _, err := cat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "blk-c", "obs-a", 1, "claim-blocked", 99, 1)); !errors.Is(err, ErrRevokedIdentity) {
		t.Fatalf("unconditional RevokeClaim err=%v, want ErrRevokedIdentity", err)
	}

	// (3) Select and RecomputeActiveVoteBank enforce catalog-level tenant floors against pre-revocation ApprovedInputs
	// even when no per-key floor exists, and RecomputeActiveVoteBank fails closed on concurrent RevokeSource.
	vbDir := t.TempDir()
	rCat := NewAdviceCatalog()
	kVB1, err := rCat.Register(makeScopedVoteBank(t, vbDir, signer, "t1", "vb1", "vbr1", "obs-vb1", 1, "claim-v1", 1, 1, TeacherVotes{5, 0, 0}))
	if err != nil {
		t.Fatal(err)
	}
	kVB2, err := rCat.Register(makeScopedVoteBank(t, vbDir, signer, "t1", "vb2", "vbr2", "obs-vb2", 1, "claim-v2", 1, 1, TeacherVotes{3, 1, 0}))
	if err != nil {
		t.Fatal(err)
	}
	kVBT2, err := rCat.Register(makeScopedVoteBank(t, vbDir, signer, "t2", "vb1", "vbr3", "obs-vb1", 1, "claim-v1", 1, 1, TeacherVotes{7, 0, 0}))
	if err != nil {
		t.Fatal(err)
	}
	staleInT1 := makeScopedInputs(signerPub, teacherPub, "t1", map[string]uint64{"obs-vb1": 1, "obs-vb2": 1}, map[string]uint64{"claim-v1": 1, "claim-v2": 1})
	inT2 := makeScopedInputs(signerPub, teacherPub, "t2", map[string]uint64{"obs-vb1": 1}, map[string]uint64{"claim-v1": 1})

	// Directly advance catalog-level claim floor (leaving per-key floors[kVB1] and status untouched) and verify Select & Recompute both block against staleInT1.
	rCat.mu.Lock()
	advanceDepFloorLocked(rCat.claimFloors, tenantNameKey{tenant: "t1", name: "claim-v1"}, 2, ReasonStaleRevision)
	rCat.mu.Unlock()
	if res, err := rCat.Select(kVB1, staleInT1); err != nil || res.Record.Eligible || res.Record.Reason != ReasonStaleRevision {
		t.Fatalf("Select bypassed catalog claimFloor: (%+v, %v)", res.Record, err)
	}
	rep, err := rCat.RecomputeActiveVoteBank("t1", staleInT1, "out-vb")
	if err != nil || rep.EligibleCount != 1 || rep.ExcludedCount != 1 || rep.Included[0].Key != kVB2 || rep.Excluded[0].Key != kVB1 || rep.Excluded[0].Reason != ReasonStaleRevision {
		t.Fatalf("Recompute bypassed catalog claimFloor: (%+v, %v)", rep, err)
	}
	// t2 unaffected.
	repT2, err := rCat.RecomputeActiveVoteBank("t2", inT2, "out-vb")
	if err != nil || repT2.EligibleCount != 1 || repT2.Included[0].Key != kVBT2 {
		t.Fatalf("t2 Recompute affected by t1 claimFloor: (%+v, %v)", repT2, err)
	}

	// Deterministic hook: pause RecomputeActiveVoteBank for kVB2 while concurrent RevokeSource(t1, obs-vb2, 2, 1, ReasonConflict) fires.
	rcEntered := make(chan struct{})
	rcRelease := make(chan struct{})
	rCat.onRecomputeBeforeCommit = func(k AdviceKey, _ uint64) {
		if k == kVB2 {
			close(rcEntered)
			<-rcRelease
		}
	}
	rcCh := make(chan RecomputeReport, 1)
	go func() {
		r, _ := rCat.RecomputeActiveVoteBank("t1", staleInT1, "out-vb2")
		rcCh <- r
	}()
	<-rcEntered
	if _, err := rCat.RevokeSource("t1", "obs-vb2", 2, 1, ReasonConflict); err != nil {
		t.Fatal(err)
	}
	close(rcRelease)
	rcRep := <-rcCh
	if !rcRep.Abstained || rcRep.EligibleCount != 0 || rcRep.ExcludedCount != 2 {
		t.Fatalf("concurrent RevokeSource leaked kVB2 into Recompute: %+v", rcRep)
	}
}

func TestL02TwoBankRecomputeLinearizabilityAndNonzeroConflictFloors(t *testing.T) {
	signer, _ := nex.NewIdentity()
	signerPub, _ := signer.Public()
	teacher, _ := nex.NewIdentity()
	teacherPub, _ := teacher.Public()
	rx, _ := nex.NewIdentity()
	rxPub, _ := rx.Public()
	vbDir := t.TempDir()

	// (1) Two-bank interleaving: A and B share obs-shared gen 1. Pause onRecomputeBeforeCommit on B
	// after A has already been verified, then RevokeSource(t1, obs-shared, 2, 1, stale_revision).
	// Both A and B must be excluded together (matching an empty clean replay), never returning A alone.
	pairCat := NewAdviceCatalog()
	candA := makeScopedVoteBank(t, vbDir, signer, "t1", "bank-a", "vba", "obs-shared", 1, "c1", 1, 1, TeacherVotes{5, 0, 0})
	candB := makeScopedVoteBank(t, vbDir, signer, "t1", "bank-b", "vbb", "obs-shared", 1, "c1", 1, 1, TeacherVotes{3, 1, 0})
	kA, err := pairCat.Register(candA)
	if err != nil {
		t.Fatal(err)
	}
	kB, err := pairCat.Register(candB)
	if err != nil {
		t.Fatal(err)
	}
	inT1 := makeScopedInputs(signerPub, teacherPub, "t1", map[string]uint64{"obs-shared": 1}, map[string]uint64{"c1": 1})
	preRep, err := pairCat.RecomputeActiveVoteBank("t1", inT1, "out-pre")
	if err != nil || preRep.Abstained || preRep.EligibleCount != 2 || preRep.VoteBank.Cells[0] != (TeacherVotes{8, 1, 0}) {
		t.Fatalf("pre-withdrawal recompute = (%+v, %v), want both A+B [8 1 0]", preRep, err)
	}

	bEntered := make(chan struct{})
	bRelease := make(chan struct{})
	pairCat.onRecomputeBeforeCommit = func(k AdviceKey, _ uint64) {
		if k == kB {
			close(bEntered)
			<-bRelease
		}
	}
	repCh := make(chan RecomputeReport, 1)
	go func() {
		r, _ := pairCat.RecomputeActiveVoteBank("t1", inT1, "out-race")
		repCh <- r
	}()
	<-bEntered
	aff, err := pairCat.RevokeSource("t1", "obs-shared", 2, 1, ReasonStaleRevision)
	if err != nil || !slices.Equal(aff, []AdviceKey{kA, kB}) {
		t.Fatalf("RevokeSource affected = (%v, %v), want [A B]", aff, err)
	}
	close(bRelease)
	gotRep := <-repCh
	pairCat.onRecomputeBeforeCommit = nil
	if !gotRep.Abstained || gotRep.Reason != ReasonAbsentSupport || gotRep.EligibleCount != 0 || gotRep.VoteBank != nil ||
		gotRep.ExcludedCount != 2 || gotRep.Excluded[0].Key != kA || gotRep.Excluded[0].Reason != ReasonStaleRevision ||
		gotRep.Excluded[1].Key != kB || gotRep.Excluded[1].Reason != ReasonStaleRevision {
		t.Fatalf("interleaved two-bank recompute = %+v, want empty abstention matching clean replay (both A and B excluded)", gotRep)
	}
	cleanEmpty, err := NewAdviceCatalog().RecomputeActiveVoteBank("t1", inT1, "out-race")
	if err != nil || cleanEmpty.Abstained != gotRep.Abstained || cleanEmpty.Reason != gotRep.Reason || cleanEmpty.CanonicalPin != gotRep.CanonicalPin {
		t.Fatalf("clean replay mismatch: clean=%+v got=%+v", cleanEmpty, gotRep)
	}

	// (2) With an independent bank C plus concurrent Register(D) while B is paused and obs-shared is revoked:
	// recompute excludes BOTH A and B, includes C and newly registered D, and matches a clean replay of {C, D}.
	mixCat := NewAdviceCatalog()
	candC := makeScopedVoteBank(t, vbDir, signer, "t1", "bank-c", "vbc", "obs-indep", 1, "c2", 1, 1, TeacherVotes{2, 4, 0})
	candD := makeScopedVoteBank(t, vbDir, signer, "t1", "bank-d", "vbd", "obs-indep", 1, "c2", 1, 1, TeacherVotes{1, 0, 6})
	candT2 := makeScopedVoteBank(t, vbDir, signer, "t2", "bank-a", "vbt2", "obs-shared", 1, "c1", 1, 1, TeacherVotes{9, 0, 0})
	for _, c := range []AdviceCandidate{candA, candB, candC, candT2} {
		if _, err := mixCat.Register(c); err != nil {
			t.Fatal(err)
		}
	}
	inMix := makeScopedInputs(signerPub, teacherPub, "t1", map[string]uint64{"obs-shared": 1, "obs-indep": 1}, map[string]uint64{"c1": 1, "c2": 1})
	inT2 := makeScopedInputs(signerPub, teacherPub, "t2", map[string]uint64{"obs-shared": 1}, map[string]uint64{"c1": 1})
	mEntered := make(chan struct{})
	mRelease := make(chan struct{})
	mixCat.onRecomputeBeforeCommit = func(k AdviceKey, _ uint64) {
		if k == kB {
			close(mEntered)
			<-mRelease
		}
	}
	mixCh := make(chan RecomputeReport, 1)
	go func() {
		r, _ := mixCat.RecomputeActiveVoteBank("t1", inMix, "out-mix")
		mixCh <- r
	}()
	<-mEntered
	if _, err := mixCat.RevokeSource("t1", "obs-shared", 2, 1, ReasonStaleRevision); err != nil {
		t.Fatal(err)
	}
	if _, err := mixCat.Register(candD); err != nil {
		t.Fatal(err)
	}
	close(mRelease)
	mixRep := <-mixCh
	mixCat.onRecomputeBeforeCommit = nil

	cleanCD := NewAdviceCatalog()
	if _, err := cleanCD.Register(candC); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanCD.Register(candD); err != nil {
		t.Fatal(err)
	}
	wantCD, err := cleanCD.RecomputeActiveVoteBank("t1", inMix, "out-mix")
	if err != nil || mixRep.Abstained || mixRep.EligibleCount != 2 || mixRep.ExcludedCount != 2 ||
		mixRep.CanonicalPin != wantCD.CanonicalPin || *mixRep.VoteBank != *wantCD.VoteBank || !slices.Equal(mixRep.Included, wantCD.Included) {
		t.Fatalf("mix recompute = %+v, want clean {C,D} = %+v", mixRep, wantCD)
	}
	// Distinct tenant t2 unaffected.
	if repT2, err := mixCat.RecomputeActiveVoteBank("t2", inT2, "out-mix"); err != nil || repT2.EligibleCount != 1 {
		t.Fatalf("t2 recompute = (%+v, %v)", repT2, err)
	}

	// (3) Unified unconditional predicate for nonzero conflict and revoked_identity floors across
	// indexed, concurrently registering, and fresh AdviceIDs (plus Select and Recompute).
	uCat := NewAdviceCatalog()
	kIdxC, err := uCat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "idx-c", "obs-ok", 1, "claim-c", 2, 1))
	if err != nil {
		t.Fatal(err)
	}
	cEntered := make(chan struct{})
	cRelease := make(chan struct{})
	uCat.onRegisterBeforeCommit = func(k AdviceKey, _ uint64) error {
		if k == (AdviceKey{Tenant: "t1", AdviceID: "race-c"}) {
			close(cEntered)
			<-cRelease
		}
		return nil
	}
	raceCErr := make(chan error, 1)
	go func() {
		_, err := uCat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "race-c", "obs-ok", 1, "claim-c", 2, 1))
		raceCErr <- err
	}()
	<-cEntered
	// Nonzero minRevision=2 with ReasonConflict is unconditional: must block rev >= 2 for indexed, paused, and fresh IDs.
	if aff, err := uCat.RevokeClaim("t1", "claim-c", 2, 1, ReasonConflict); err != nil || !slices.Equal(aff, []AdviceKey{kIdxC}) {
		t.Fatalf("RevokeClaim(conflict, min=2) = (%v, %v)", aff, err)
	}
	close(cRelease)
	uCat.onRegisterBeforeCommit = nil
	if err := <-raceCErr; !errors.Is(err, ErrConflict) {
		t.Fatalf("paused Register(claim-c rev 2) err=%v, want ErrConflict", err)
	}
	for _, rev := range []uint64{1, 2, 5} {
		if _, err := uCat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "fresh-c", "obs-ok", 1, "claim-c", rev, 1)); !errors.Is(err, ErrConflict) {
			t.Errorf("fresh Register(claim-c rev %d) err=%v, want ErrConflict", rev, err)
		}
	}
	// A later higher stale_revision floor cannot downgrade/unblock an unconditional conflict floor.
	if _, err := uCat.RevokeClaim("t1", "claim-c", 10, 2, ReasonStaleRevision); err != nil {
		t.Fatal(err)
	}
	if _, err := uCat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "fresh-c10", "obs-ok", 1, "claim-c", 10, 1)); !errors.Is(err, ErrConflict) {
		t.Fatalf("fresh Register(claim-c rev 10) after stale follow-up err=%v, want ErrConflict", err)
	}
	// Tenant control: t2 can still register claim-c rev 2.
	if _, err := uCat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t2", "fresh-c", "obs-ok", 1, "claim-c", 2, 1)); err != nil {
		t.Fatalf("t2 Register(claim-c rev 2): %v", err)
	}

	// Nonzero ReasonRevokedIdentity on claim and nonzero ReasonConflict / ReasonRevokedIdentity on source.
	if _, err := uCat.RevokeClaim("t1", "claim-ri", 3, 1, ReasonRevokedIdentity); err != nil {
		t.Fatal(err)
	}
	if _, err := uCat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "fresh-ri", "obs-ok", 1, "claim-ri", 9, 1)); !errors.Is(err, ErrRevokedIdentity) {
		t.Fatalf("fresh Register(claim-ri rev 9) err=%v, want ErrRevokedIdentity", err)
	}
	if _, err := uCat.RevokeSource("t1", "obs-c", 2, 1, ReasonConflict); err != nil {
		t.Fatal(err)
	}
	if _, err := uCat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "fresh-sc", "obs-c", 7, "claim-ok", 1, 1)); !errors.Is(err, ErrConflict) {
		t.Fatalf("fresh Register(obs-c gen 7) err=%v, want ErrConflict", err)
	}
	if _, err := uCat.RevokeSource("t1", "obs-ri", 2, 1, ReasonRevokedIdentity); err != nil {
		t.Fatal(err)
	}
	if _, err := uCat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "fresh-sri", "obs-ri", 7, "claim-ok", 1, 1)); !errors.Is(err, ErrRevokedIdentity) {
		t.Fatalf("fresh Register(obs-ri gen 7) err=%v, want ErrRevokedIdentity", err)
	}
	// Select and RecomputeActiveVoteBank also enforce nonzero conflict source floor at gen >= minVersion without per-key floor.
	kVBConf, err := uCat.Register(makeScopedVoteBank(t, vbDir, signer, "t1", "vb-conf", "vbcf", "obs-live-c", 4, "claim-ok", 1, 1, TeacherVotes{4, 0, 0}))
	if err != nil {
		t.Fatal(err)
	}
	uCat.mu.Lock()
	advanceDepFloorLocked(uCat.sourceFloors, tenantNameKey{tenant: "t1", name: "obs-live-c"}, 2, ReasonConflict)
	uCat.mu.Unlock()
	inConf := makeScopedInputs(signerPub, teacherPub, "t1", map[string]uint64{"obs-live-c": 4}, map[string]uint64{"claim-ok": 1})
	if res, err := uCat.Select(kVBConf, inConf); err != nil || res.Record.Eligible || res.Record.Reason != ReasonConflict {
		t.Fatalf("Select at gen 4 >= nonzero conflict floor 2 = (%+v, %v), want conflict", res.Record, err)
	}
	if rep, err := uCat.RecomputeActiveVoteBank("t1", inConf, "out-conf"); err != nil || !rep.Abstained || rep.ExcludedCount != 1 || rep.Excluded[0].Reason != ReasonConflict {
		t.Fatalf("Recompute at gen 4 >= nonzero conflict floor 2 = (%+v, %v), want conflict", rep, err)
	}
	// Positive contrast: stale_revision with nonzero minRevision=2 remains version-bounded (rev 1 rejected, rev 2 allowed).
	if _, err := uCat.RevokeClaim("t1", "claim-st", 2, 1, ReasonStaleRevision); err != nil {
		t.Fatal(err)
	}
	if _, err := uCat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "st-1", "obs-ok", 1, "claim-st", 1, 1)); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("stale rev 1 err=%v, want ErrStaleRevision", err)
	}
	if _, err := uCat.Register(makeScopedLesson(t, signer, teacher, rxPub, "t1", "st-2", "obs-ok", 1, "claim-st", 2, 1)); err != nil {
		t.Fatalf("stale rev 2 recovery err=%v", err)
	}
}

func withClaimAuthor(t *testing.T, signer nex.Identity, cand AdviceCandidate, authorID string) AdviceCandidate {
	t.Helper()
	rec, err := DecodeSupportRecord(cand.SupportRaw)
	if err != nil {
		t.Fatal(err)
	}
	rec.Claims[0].AuthorID = authorID
	rec.RecordSHA256 = ""
	rec.Signature = ""
	_, raw, err := SignSupportRecord(rec, signer)
	if err != nil {
		t.Fatal(err)
	}
	cand.SupportRaw = raw
	return cand
}

func withApprovedClaimAuthors(in ApprovedInputs, authors map[string]string) ApprovedInputs {
	in.Claims = slices.Clone(in.Claims)
	for i := range in.Claims {
		if a, ok := authors[in.Claims[i].ClaimID]; ok {
			in.Claims[i].AuthorID = a
		}
	}
	return in
}

func assertExcludedReasonsEqual(t *testing.T, label string, got, want []ExcludedAdvice) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s excluded len=%d (%+v), want %d (%+v)", label, len(got), got, len(want), want)
	}
	for i := range got {
		if got[i].Key != want[i].Key || got[i].Generation != want[i].Generation || got[i].Reason != want[i].Reason || got[i].Legacy != want[i].Legacy {
			t.Fatalf("%s excluded[%d]=%+v, want %+v", label, i, got[i], want[i])
		}
	}
}

func TestL02AsymmetricClaimAuthorAndIdentityRevocationRace(t *testing.T) {
	signer, _ := nex.NewIdentity()
	signerPub, _ := signer.Public()
	teacher, _ := nex.NewIdentity()
	teacherPub, _ := teacher.Public()
	rx, _ := nex.NewIdentity()
	rxPub, _ := rx.Public()
	vbDir := t.TempDir()

	// (1) Matching AuthorID presence and value when either side specifies an author.
	candA := makeScopedVoteBank(t, vbDir, signer, "t1", "bank-a", "vaa", "obs-s", 1, "c1", 1, 1, TeacherVotes{5, 0, 0})
	candB := withClaimAuthor(t, signer, makeScopedVoteBank(t, vbDir, signer, "t1", "bank-b", "vab", "obs-s", 1, "c1", 1, 1, TeacherVotes{2, 3, 0}), "author-x")
	candC := withClaimAuthor(t, signer, makeScopedVoteBank(t, vbDir, signer, "t1", "bank-c", "vac", "obs-i", 1, "c2", 1, 1, TeacherVotes{1, 1, 4}), "author-y")
	candT2 := withClaimAuthor(t, signer, makeScopedVoteBank(t, vbDir, signer, "t2", "bank-b", "vat2", "obs-s", 1, "c1", 1, 1, TeacherVotes{7, 0, 0}), "author-x")
	lessonA := makeScopedLesson(t, signer, teacher, rxPub, "t1", "lesson-a", "obs-s", 1, "c1", 1, 1)

	baseIn := makeScopedInputs(signerPub, teacherPub, "t1", map[string]uint64{"obs-s": 1, "obs-i": 1}, map[string]uint64{"c1": 1, "c2": 1})
	inX := withApprovedClaimAuthors(baseIn, map[string]string{"c1": "author-x", "c2": "author-y"})
	inNoAuthor := withApprovedClaimAuthors(baseIn, map[string]string{"c1": "", "c2": "author-y"})
	inWrongAuthor := withApprovedClaimAuthors(baseIn, map[string]string{"c1": "author-other", "c2": "author-y"})
	inT2 := withApprovedClaimAuthors(makeScopedInputs(signerPub, teacherPub, "t2", map[string]uint64{"obs-s": 1}, map[string]uint64{"c1": 1}), map[string]string{"c1": "author-x"})

	if vr := VerifyAdvice(candA, inX); vr.Eligible || vr.Reason != ReasonAbsentSupport || vr.Detail != "incomplete_claim_author:c1" {
		t.Fatalf("VerifyAdvice(A omitting X, approved X) = (%v, %s, %s), want absent_support/incomplete_claim_author:c1", vr.Eligible, vr.Reason, vr.Detail)
	}
	if vr := VerifyAdvice(candB, inNoAuthor); vr.Eligible || vr.Reason != ReasonAbsentSupport || vr.Detail != "incomplete_claim_author:c1" {
		t.Fatalf("VerifyAdvice(B declaring X, approved empty) = (%v, %s, %s), want absent_support/incomplete_claim_author:c1", vr.Eligible, vr.Reason, vr.Detail)
	}
	if vr := VerifyAdvice(candB, inWrongAuthor); vr.Eligible || vr.Reason != ReasonConflict || vr.Detail != "claim_author_conflict:c1" {
		t.Fatalf("VerifyAdvice(B declaring X, approved other) = (%v, %s, %s), want conflict/claim_author_conflict:c1", vr.Eligible, vr.Reason, vr.Detail)
	}
	if vr := VerifyAdvice(candB, inX); !vr.Eligible {
		t.Fatalf("VerifyAdvice(B declaring X, approved X) = (%v, %s, %s), want eligible", vr.Eligible, vr.Reason, vr.Detail)
	}

	// (2) Asymmetric two-bank recompute race (A omits X, B declares X): pause on B, RevokeIdentity(t1, author-x, 1).
	asymCat := NewAdviceCatalog()
	kA, err := asymCat.Register(candA)
	if err != nil {
		t.Fatal(err)
	}
	kB, err := asymCat.Register(candB)
	if err != nil {
		t.Fatal(err)
	}
	preAsym, err := asymCat.RecomputeActiveVoteBank("t1", inX, "out-pre")
	if err != nil || preAsym.Abstained || preAsym.EligibleCount != 1 || preAsym.Included[0].Key != kB || preAsym.ExcludedCount != 1 || preAsym.Excluded[0].Key != kA || preAsym.Excluded[0].Reason != ReasonAbsentSupport {
		t.Fatalf("pre-revocation asymmetric recompute = (%+v, %v), want only B eligible and A absent_support", preAsym, err)
	}
	runPausedIdentityRevoke := func(cat *AdviceCatalog, pauseKey AdviceKey, in ApprovedInputs, outRoom string) RecomputeReport {
		t.Helper()
		entered := make(chan struct{})
		release := make(chan struct{})
		cat.onRecomputeBeforeCommit = func(k AdviceKey, _ uint64) {
			if k == pauseKey {
				close(entered)
				<-release
			}
		}
		ch := make(chan RecomputeReport, 1)
		go func() {
			r, _ := cat.RecomputeActiveVoteBank("t1", in, outRoom)
			ch <- r
		}()
		<-entered
		if _, err := cat.RevokeIdentity("t1", "author-x", 1); err != nil {
			t.Fatal(err)
		}
		close(release)
		got := <-ch
		cat.onRecomputeBeforeCommit = nil
		return got
	}
	gotAsym := runPausedIdentityRevoke(asymCat, kB, inX, "out-asym")
	freshAsym, err := asymCat.RecomputeActiveVoteBank("t1", inX, "out-asym")
	if err != nil || !gotAsym.Abstained || gotAsym.EligibleCount != 0 || gotAsym.VoteBank != nil ||
		gotAsym.Abstained != freshAsym.Abstained || gotAsym.Reason != freshAsym.Reason || gotAsym.CanonicalPin != freshAsym.CanonicalPin {
		t.Fatalf("asymmetric recompute = %+v, fresh = (%+v, %v)", gotAsym, freshAsym, err)
	}
	assertExcludedReasonsEqual(t, "asymmetric", gotAsym.Excluded, freshAsym.Excluded)
	if gotAsym.Excluded[0].Reason != ReasonRevokedIdentity || gotAsym.Excluded[1].Reason != ReasonRevokedIdentity {
		t.Fatalf("asymmetric excluded reasons = %+v, want both revoked_identity", gotAsym.Excluded)
	}

	// (3) Asymmetric pair + independent C (author-y) + distinct tenant t2 control.
	mixCat := NewAdviceCatalog()
	for _, c := range []AdviceCandidate{candA, candB, candC, candT2} {
		if _, err := mixCat.Register(c); err != nil {
			t.Fatal(err)
		}
	}
	gotMix := runPausedIdentityRevoke(mixCat, kB, inX, "out-mix")
	freshMix, err := mixCat.RecomputeActiveVoteBank("t1", inX, "out-mix")
	if err != nil || gotMix.Abstained || gotMix.EligibleCount != 1 || gotMix.CanonicalPin != freshMix.CanonicalPin ||
		*gotMix.VoteBank != *freshMix.VoteBank || !slices.Equal(gotMix.Included, freshMix.Included) {
		t.Fatalf("mixed asymmetric recompute = %+v, fresh = (%+v, %v)", gotMix, freshMix, err)
	}
	assertExcludedReasonsEqual(t, "mixed-asymmetric", gotMix.Excluded, freshMix.Excluded)
	if repT2, err := mixCat.RecomputeActiveVoteBank("t2", inT2, "out-mix"); err != nil || repT2.EligibleCount != 1 {
		t.Fatalf("t2 recompute after t1 RevokeIdentity = (%+v, %v)", repT2, err)
	}

	// (4) Symmetric two-bank identity race (both declare author-x, both eligible pre-revocation).
	symCat := NewAdviceCatalog()
	if _, err := symCat.Register(withClaimAuthor(t, signer, candA, "author-x")); err != nil {
		t.Fatal(err)
	}
	if _, err := symCat.Register(candB); err != nil {
		t.Fatal(err)
	}
	if preSym, err := symCat.RecomputeActiveVoteBank("t1", inX, "out-sym-pre"); err != nil || preSym.EligibleCount != 2 {
		t.Fatalf("pre-revocation symmetric recompute = (%+v, %v), want 2 eligible", preSym, err)
	}
	gotSym := runPausedIdentityRevoke(symCat, kB, inX, "out-sym")
	freshSym, err := symCat.RecomputeActiveVoteBank("t1", inX, "out-sym")
	if err != nil || !gotSym.Abstained || gotSym.EligibleCount != 0 || gotSym.Reason != freshSym.Reason {
		t.Fatalf("symmetric recompute = %+v, fresh = (%+v, %v)", gotSym, freshSym, err)
	}
	assertExcludedReasonsEqual(t, "symmetric", gotSym.Excluded, freshSym.Excluded)

	// (5) Paused Select regressions: A (omitting X), B (declaring X), and lessonA (omitting X), plus t2 control.
	for _, tc := range []struct {
		name string
		cand AdviceCandidate
	}{
		{"vote_bank_omitting_author", candA},
		{"vote_bank_declaring_author", candB},
		{"lesson_omitting_author", lessonA},
	} {
		sCat := NewAdviceCatalog()
		k, err := sCat.Register(tc.cand)
		if err != nil {
			t.Fatalf("%s register: %v", tc.name, err)
		}
		kT2, err := sCat.Register(candT2)
		if err != nil {
			t.Fatalf("%s register t2: %v", tc.name, err)
		}
		entered := make(chan struct{})
		release := make(chan struct{})
		sCat.onSelectBeforeCommit = func(gotKey AdviceKey, _ uint64) {
			if gotKey == k {
				close(entered)
				<-release
			}
		}
		resCh := make(chan SelectionResult, 1)
		go func() {
			r, _ := sCat.Select(k, inX)
			resCh <- r
		}()
		<-entered
		if _, err := sCat.RevokeIdentity("t1", "author-x", 1); err != nil {
			t.Fatalf("%s RevokeIdentity: %v", tc.name, err)
		}
		close(release)
		gotSel := <-resCh
		sCat.onSelectBeforeCommit = nil
		freshSel, err := sCat.Select(k, inX)
		if err != nil || gotSel.Record.Eligible || gotSel.Record.Reason != ReasonRevokedIdentity || freshSel.Record.Reason != ReasonRevokedIdentity {
			t.Fatalf("%s paused Select = %+v, fresh = (%+v, %v), want revoked_identity", tc.name, gotSel.Record, freshSel.Record, err)
		}
		if t2Sel, err := sCat.Select(kT2, inT2); err != nil || !t2Sel.Record.Eligible {
			t.Fatalf("%s t2 Select = (%+v, %v), want eligible", tc.name, t2Sel.Record, err)
		}
	}

	// (6) Defense-in-depth: applyLockedRevocations rejects a cached Eligible result via approved claim author
	// and preserves higher-precedence artifact_mismatch when unverified.
	recA, err := DecodeSupportRecord(candA.SupportRaw)
	if err != nil {
		t.Fatal(err)
	}
	asymCat.mu.RLock()
	cachedVR := VerificationResult{Eligible: true, Reason: ReasonEligible, Support: &recA}
	asymCat.applyLockedRevocations("t1", &cachedVR, nil, inX.Claims)
	unverifiedVR := VerificationResult{Eligible: false, Reason: ReasonArtifactMismatch, Support: &recA}
	asymCat.applyLockedRevocations("t1", &unverifiedVR, nil, inX.Claims)
	asymCat.mu.RUnlock()
	if cachedVR.Eligible || cachedVR.Reason != ReasonRevokedIdentity {
		t.Fatalf("cached Eligible with revoked approved author = %+v, want revoked_identity", cachedVR)
	}
	if unverifiedVR.Reason != ReasonArtifactMismatch {
		t.Fatalf("unverified artifact_mismatch overwritten with %+v", unverifiedVR)
	}
}
