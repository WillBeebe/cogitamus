package channels

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/nexum/v3/nex"
)

func testAuthorIdentity(t *testing.T, _ string) (nex.Identity, nex.Public) {
	t.Helper()
	id, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := id.Public()
	if err != nil {
		t.Fatal(err)
	}
	return id, pub
}

func edgeWordAnalyzers() [Count]Analyze {
	cfg := Production()
	var a [Count]Analyze
	for d := range Count {
		domain := d
		words := max(1, cfg.Sources[domain].Words)
		a[domain] = func(_ context.Context, f Frame) ([]uint32, error) {
			word := []uint32{0, 799998, 799999, 800000, 999999, uint32(domain), uint32(f.Data[0]), 42}
			return slices.Repeat(word, words), nil
		}
	}
	return a
}

func TestWireSessionHandshakeAndAllEightDomains(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	author, pub := testAuthorIdentity(t, "wire-sender-a")
	cfg := Production()
	local := HandshakeParamsFor(cfg, cfg.Target, 1)
	remote := HandshakeParamsFor(cfg, cfg.Target, 1)
	agreed, err := codec.Negotiate(local, remote)
	if err != nil {
		t.Fatal(err)
	}

	wr, err := NewWireReceiver(pub, agreed)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var emits []WireEmit
	var received []*codec.RecvResult
	var sealsVerified int

	ws, err := StartWireSession(ctx, edgeWordAnalyzers(), WireOptions{
		Session: SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreed,
		OnWire: func(_ context.Context, raw []byte, emit WireEmit) error {
			res, err := wr.Receive(raw)
			if err != nil {
				return err
			}
			mu.Lock()
			emits = append(emits, emit)
			if res.Kind == codec.FrameKindSeal && res.Sealed {
				sealsVerified++
			}
			if res.WindowComplete {
				received = append(received, res)
			}
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var released atomic.Int32
	parentAudioPTS := 100 * time.Millisecond
	parentVideoPTS := 200 * time.Millisecond

	// Submit two rounds across all eight channels (second round reuses live phrases).
	for round := uint64(0); round < 2; round++ {
		for d := range Count {
			sub := Submission{
				Frame: Frame{
					Domain: d,
					Seq:    round,
					PTS:    time.Duration(round+1) * 10 * time.Millisecond,
					Data:   []byte{7},
				},
				Meta: RevisionMeta{
					MessageID:     "msg-1",
					CueID:         "cue-9",
					Revision:      1,
					FragmentIndex: 0,
					FragmentCount: 1,
					Final:         true,
				},
				Input: InputHandle{OnRelease: func() { released.Add(1) }},
			}
			if d == Audio || d == Noise {
				sub.HasParentPTS = true
				sub.ParentPTS = parentAudioPTS
			}
			if d == Video || d == Motion {
				sub.HasParentPTS = true
				sub.ParentPTS = parentVideoPTS
			}
			if err := ws.Submit(sub); err != nil {
				t.Fatalf("submit d=%d round=%d: %v", d, round, err)
			}
		}
	}

	finalSeal, err := ws.CloseAndSeal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(finalSeal) == 0 {
		t.Fatal("expected non-empty final seal")
	}
	if ws.Ledger().Len() != 0 {
		t.Fatalf("ledger leaked %d entries", ws.Ledger().Len())
	}
	if released.Load() != 16 {
		t.Fatalf("expected 16 InputHandle releases, got %d", released.Load())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 16 {
		t.Fatalf("expected 16 complete received windows, got %d", len(received))
	}
	if sealsVerified != 1 || wr.Receiver().ProvisionalCount() != 0 {
		t.Fatalf("expected final seal verified with 0 provisional, got seals=%d prov=%d", sealsVerified, wr.Receiver().ProvisionalCount())
	}
	if ws.Sender().Pool().Tag() != wr.Receiver().Pool().Tag() {
		t.Fatalf("sender/receiver pool tags diverged: tx=%x rx=%x", ws.Sender().Pool().Tag(), wr.Receiver().Pool().Tag())
	}

	// Verify v2 authenticated envelope bound SourceSeq, PTS, ParentPTS, Epoch, Revision, and exact edge IDs.
	var sawAudioParent, sawVideoParent bool
	for _, r := range received {
		if r.Epoch != 1 || r.Revision != 1 {
			t.Fatalf("unexpected epoch/revision: %+v", r)
		}
		if Domain(r.Domain) == Audio && r.HasParentPTS && time.Duration(r.ParentPTS) == parentAudioPTS {
			sawAudioParent = true
		}
		if Domain(r.Domain) == Video && r.HasParentPTS && time.Duration(r.ParentPTS) == parentVideoPTS {
			sawVideoParent = true
		}
		wantWord := []uint32{0, 799998, 799999, 800000, 999999, uint32(r.Domain), 7, 42}
		want := slices.Repeat(wantWord, max(1, cfg.Sources[r.Domain].Words))
		if !slices.Equal(r.PlainIDs, want) {
			t.Fatalf("domain %d decoded IDs mismatch", r.Domain)
		}
	}
	if !sawAudioParent || !sawVideoParent {
		t.Fatalf("missing paired ParentPTS on receiver: audio=%v video=%v", sawAudioParent, sawVideoParent)
	}
	for _, em := range emits {
		if em.Kind == codec.FrameKindPacket {
			if em.Header == nil || em.Header.Version != codec.EnvelopeVersion2 || em.Header.Epoch != 1 || em.Meta.CueID != "cue-9" || !em.Meta.Final {
				t.Fatalf("missing authenticated v2 header or ledger metadata: %+v", em)
			}
		}
	}

	met := ws.Metrics()
	if met.WindowsSent != 16 || met.PhraseWindows == 0 || met.SealsSent != 1 || met.SignedBytes == 0 || met.Session.LedgerActive != 0 {
		t.Fatalf("unexpected wire metrics: %+v", met)
	}
}

func TestWireSessionValidationRejectsMismatches(t *testing.T) {
	author, _ := testAuthorIdentity(t, "wire-validate")
	cfg := Production()
	p := HandshakeParamsFor(cfg, cfg.Target, 2)
	agreed, err := codec.Negotiate(p, p)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := StartWireSession(t.Context(), edgeWordAnalyzers(), WireOptions{
		Session: SessionOptions{Epoch: 1}, // disagrees with agreed epoch 2
		Author:  author,
		Agreed:  agreed,
	}); !errors.Is(err, codec.ErrEpochMismatch) {
		t.Fatalf("expected ErrEpochMismatch, got %v", err)
	}

	if _, err := StartWireSession(t.Context(), edgeWordAnalyzers(), WireOptions{
		Session: SessionOptions{Epoch: 2, Disable: Features{Packing: true}}, // profile 0 != agreed profile 4
		Author:  author,
		Agreed:  agreed,
	}); !errors.Is(err, codec.ErrProfileMismatch) {
		t.Fatalf("expected ErrProfileMismatch, got %v", err)
	}

	if _, err := StartWireSession(t.Context(), edgeWordAnalyzers(), WireOptions{
		Session: SessionOptions{Epoch: 2},
		Author:  author,
		Agreed:  agreed,
		Budget:  32, // smaller than v2 header + 24
	}); !errors.Is(err, codec.ErrBudgetTooSmall) {
		t.Fatalf("expected ErrBudgetTooSmall, got %v", err)
	}
}

func TestWireSessionFragmentationAnd64PacketContinuationSeals(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	author, pub := testAuthorIdentity(t, "wire-frag-seal")
	cfg := Production()
	p := HandshakeParamsFor(cfg, cfg.Target, 1)
	agreed, err := codec.Negotiate(p, p)
	if err != nil {
		t.Fatal(err)
	}
	wr, err := NewWireReceiver(pub, agreed)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var fragmentedPackets, autoSeals, completedWindows int

	// 144-word video frame with distinct values fragments cleanly under a 512-byte budget,
	// producing >64 packets across 14 windows to exercise 64-packet continuation seals.
	a := edgeWordAnalyzers()
	a[Video] = func(_ context.Context, f Frame) ([]uint32, error) {
		out := make([]uint32, 144*8)
		for i := range out {
			out[i] = uint32((int(f.Seq)*131 + i*9973) % 1000000)
		}
		return out, nil
	}

	ws, err := StartWireSession(ctx, a, WireOptions{
		Session: SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreed,
		Budget:  512,
		OnWire: func(_ context.Context, raw []byte, emit WireEmit) error {
			res, err := wr.Receive(raw)
			if err != nil {
				return err
			}
			mu.Lock()
			if emit.Kind == codec.FrameKindPacket && emit.Header != nil && emit.Header.Flags&codec.FlagFragmented != 0 {
				fragmentedPackets++
			}
			if res.Kind == codec.FrameKindSeal && res.Sealed {
				autoSeals++
			}
			if res.WindowComplete {
				completedWindows++
			}
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	for seq := uint64(0); seq < 14; seq++ {
		for {
			err := ws.SubmitFrame(Frame{Domain: Video, Seq: seq, PTS: time.Duration(seq) * 33 * time.Millisecond, Data: []byte{byte(seq + 1)}})
			if err == nil {
				break
			}
			if !errors.Is(err, ErrFull) {
				t.Fatalf("video seq %d failed: %v", seq, err)
			}
			time.Sleep(time.Millisecond)
		}
	}

	if _, err := ws.CloseAndSeal(ctx); err != nil {
		t.Fatal(err)
	}
	if ws.Ledger().Len() != 0 {
		t.Fatalf("ledger leak: %d", ws.Ledger().Len())
	}

	mu.Lock()
	defer mu.Unlock()
	if completedWindows != 14 || fragmentedPackets == 0 || autoSeals < 2 {
		t.Fatalf("expected fragmented windows and multi-segment seals: windows=%d fragPkts=%d seals=%d", completedWindows, fragmentedPackets, autoSeals)
	}
	if ws.Sender().Pool().Tag() != wr.Receiver().Pool().Tag() || wr.Receiver().ProvisionalCount() != 0 {
		t.Fatalf("post-seal state mismatch: txTag=%x rxTag=%x prov=%d", ws.Sender().Pool().Tag(), wr.Receiver().Pool().Tag(), wr.Receiver().ProvisionalCount())
	}
}

type failingDurableQueue struct {
	*codec.RetransmitBuffer
	failOnStreamSeq uint64
	failErr         error
}

func (q *failingDurableQueue) EnqueueBatch(records []codec.RetransmitRecord) error {
	for _, rec := range records {
		if rec.StreamSeq >= q.failOnStreamSeq {
			return q.failErr
		}
	}
	return q.RetransmitBuffer.EnqueueBatch(records)
}

func TestWireSessionDurableQueueCommitInvariant(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	author, pub := testAuthorIdentity(t, "wire-durable")
	cfg := Production()
	p := HandshakeParamsFor(cfg, cfg.Target, 1)
	agreed, err := codec.Negotiate(p, p)
	if err != nil {
		t.Fatal(err)
	}

	// Side 1: DurableQueue fails BEFORE local pool commit on streamSeq == 2.
	rb, err := codec.NewRetransmitBuffer(1, "")
	if err != nil {
		t.Fatal(err)
	}
	diskErr := errors.New("simulated fsync error")
	fq := &failingDurableQueue{RetransmitBuffer: rb, failOnStreamSeq: 2, failErr: diskErr}

	wr, err := NewWireReceiver(pub, agreed)
	if err != nil {
		t.Fatal(err)
	}

	ws, err := StartWireSession(ctx, edgeWordAnalyzers(), WireOptions{
		Session: SessionOptions{Epoch: 1, Disable: Features{Async: true}}, // deterministic order
		Author:  author,
		Agreed:  agreed,
		Queue:   fq,
		OnWire: func(_ context.Context, raw []byte, _ WireEmit) error {
			_, err := wr.Receive(raw)
			return err
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	var rel atomic.Int32
	for seq := uint64(0); seq < 2; seq++ {
		if err := ws.Submit(Submission{
			Frame: frame(Dialogue, seq),
			Input: InputHandle{OnRelease: func() { rel.Add(1) }},
		}); err != nil {
			t.Fatalf("seq %d failed: %v", seq, err)
		}
	}

	preFailTag := ws.Sender().Pool().Tag()
	preFailSeq := ws.Sender().Pool().Seq()
	if preFailTag != wr.Receiver().Pool().Tag() || preFailSeq != 2 {
		t.Fatalf("pre-failure divergence: txTag=%x rxTag=%x seq=%d", preFailTag, wr.Receiver().Pool().Tag(), preFailSeq)
	}

	// StreamSeq 2 fails durable enqueue -> local Pool MUST NOT mutate, epoch aborts, ledger releases entry.
	err = ws.Submit(Submission{
		Frame: frame(Dialogue, 2),
		Input: InputHandle{OnRelease: func() { rel.Add(1) }},
	})
	if !errors.Is(err, codec.ErrDurableQueue) || !errors.Is(err, diskErr) {
		t.Fatalf("expected ErrDurableQueue wrapping diskErr, got %v", err)
	}
	waitErr := ws.Wait()
	if !errors.Is(waitErr, codec.ErrDurableQueue) {
		t.Fatalf("expected Wait() ErrDurableQueue, got %v", waitErr)
	}
	if ws.Sender().Pool().Tag() != preFailTag || ws.Sender().Pool().Seq() != preFailSeq {
		t.Fatalf("local pool mutated despite durable queue failure: tag %x->%x seq %d->%d", preFailTag, ws.Sender().Pool().Tag(), preFailSeq, ws.Sender().Pool().Seq())
	}
	if !ws.Sender().Retired() || ws.Ledger().Len() != 0 || rel.Load() != 3 {
		t.Fatalf("post-durable-failure cleanup bad: retired=%v len=%d rel=%d", ws.Sender().Retired(), ws.Ledger().Len(), rel.Load())
	}

	// Side 2: OnWire sink fails AFTER durable enqueue -> exact signed bytes remain durable in Queue,
	// while epoch retires and aborts cleanly with zero ledger leak.
	rb2, err := codec.NewRetransmitBuffer(1, "")
	if err != nil {
		t.Fatal(err)
	}
	sinkErr := errors.New("network send broken")
	ws2, err := StartWireSession(ctx, edgeWordAnalyzers(), WireOptions{
		Session: SessionOptions{Epoch: 1, Disable: Features{Async: true}},
		Author:  author,
		Agreed:  agreed,
		Queue:   rb2,
		OnWire: func(_ context.Context, _ []byte, _ WireEmit) error {
			return sinkErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var rel2 atomic.Int32
	if err := ws2.Submit(Submission{
		Frame: frame(Routing, 0),
		Input: InputHandle{OnRelease: func() { rel2.Add(1) }},
	}); !errors.Is(err, sinkErr) {
		t.Fatalf("expected sinkErr, got %v", err)
	}
	if !errors.Is(ws2.Wait(), sinkErr) || !ws2.Sender().Retired() || ws2.Ledger().Len() != 0 || rel2.Load() != 1 {
		t.Fatalf("sink-failure cleanup bad: retired=%v len=%d rel=%d", ws2.Sender().Retired(), ws2.Ledger().Len(), rel2.Load())
	}
	// Signed packet 0 was already durably queued prior to OnWire delivery.
	if raw0, ok := rb2.Get(0); !ok || len(raw0) == 0 {
		t.Fatal("expected durably queued signed packet 0 to remain retrievable after sink error")
	}
}

func TestWireSessionSkippedObservationsNeverMutateCodec(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	clk := NewManualClock(time.Unix(5000, 0).UTC())
	author, pub := testAuthorIdentity(t, "wire-skip")
	cfg := Production()
	p := HandshakeParamsFor(cfg, cfg.Target, 1)
	agreed, err := codec.Negotiate(p, p)
	if err != nil {
		t.Fatal(err)
	}
	wr, err := NewWireReceiver(pub, agreed)
	if err != nil {
		t.Fatal(err)
	}

	a := edgeWordAnalyzers()
	a[Audio] = func(_ context.Context, f Frame) ([]uint32, error) {
		if f.Seq == 1 {
			return []uint32{1}, nil // invalid word length -> ErrOutput
		}
		return []uint32{10, 20, 30, 40, 50, 60, 70, 80}, nil
	}

	var dispositions []WireDisposition
	var rxCount int
	ws, err := StartWireSession(ctx, a, WireOptions{
		Session: SessionOptions{Epoch: 1, Clock: clk, Disable: Features{Async: true}},
		Author:  author,
		Agreed:  agreed,
		OnWire: func(_ context.Context, raw []byte, _ WireEmit) error {
			res, err := wr.Receive(raw)
			if err != nil {
				return err
			}
			if res.WindowComplete {
				rxCount++
			}
			return nil
		},
		OnDisposition: func(_ context.Context, disp WireDisposition) error {
			dispositions = append(dispositions, disp)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Seq 0: valid. Seq 1: ErrOutput (skipped without mutating codec). Seq 2: valid.
	for seq := uint64(0); seq < 3; seq++ {
		if err := ws.SubmitFrame(frame(Audio, seq)); err != nil {
			t.Fatalf("audio seq %d: %v", seq, err)
		}
	}
	// Dialogue seq 0: expired before commit (reliable domain delivers DeadlineExceeded to commit).
	if err := ws.SubmitFrame(Frame{Domain: Dialogue, Seq: 0, Deadline: clk.Now().Add(-time.Millisecond), Data: []byte{1}}); err != nil {
		t.Fatal(err)
	}

	if _, err := ws.CloseAndSeal(ctx); err != nil {
		t.Fatal(err)
	}
	if len(dispositions) != 2 || !errors.Is(dispositions[0].Err, ErrOutput) || !errors.Is(dispositions[1].Err, context.DeadlineExceeded) {
		t.Fatalf("unexpected skipped dispositions: %+v", dispositions)
	}
	if rxCount != 2 || ws.Metrics().SkippedObservations != 2 || ws.Sender().Pool().Tag() != wr.Receiver().Pool().Tag() || ws.Ledger().Len() != 0 {
		t.Fatalf("codec state diverged on skipped observations: rx=%d skip=%d txTag=%x rxTag=%x",
			rxCount, ws.Metrics().SkippedObservations, ws.Sender().Pool().Tag(), wr.Receiver().Pool().Tag())
	}
}

func TestWireSessionLiveMediaVsEpochBoundaryRenegotiation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	author, pub := testAuthorIdentity(t, "wire-rotate")
	cfg := Production()

	// Epoch 1: Profile 4 (all production defaults, Async=true).
	p1 := HandshakeParamsFor(cfg, cfg.Target, 1)
	agreed1, err := codec.Negotiate(p1, p1)
	if err != nil {
		t.Fatal(err)
	}
	wr, err := NewWireReceiver(pub, agreed1)
	if err != nil {
		t.Fatal(err)
	}

	var restoreSeen atomic.Int32
	a := edgeWordAnalyzers()
	origAudio := a[Audio]
	a[Audio] = func(actx context.Context, f Frame) ([]uint32, error) {
		if mc, ok := MediaControlFromContext(actx); ok && !mc.Restore {
			restoreSeen.Add(1)
		}
		return origAudio(actx, f)
	}

	onWire := func(_ context.Context, raw []byte, _ WireEmit) error {
		_, err := wr.Receive(raw)
		return err
	}

	ws1, err := StartWireSession(ctx, a, WireOptions{
		Session: SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreed1,
		OnWire:  onWire,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1) Live media toggle applies immediately with NO epoch boundary or wire profile change.
	trMedia := ws1.Disable(Features{Restore: true})
	if !trMedia.AppliedLive || trMedia.RequiresNewEpoch || trMedia.ActiveProfile != 4 {
		t.Fatalf("unexpected live media toggle: %+v", trMedia)
	}
	if ws1.SetVideoEnhancement(false) {
		t.Fatal("expected video enhancement disabled live")
	}

	// 2) Wire toggle (Shared -> Profile 5) MUST defer until RotateEpoch.
	trWire := ws1.Disable(Features{Shared: true})
	if !trWire.RequiresNewEpoch || trWire.ActiveProfile != 4 || trWire.PendingProfile != 5 {
		t.Fatalf("unexpected wire toggle: %+v", trWire)
	}

	if err := ws1.SubmitFrame(frame(Audio, 0)); err != nil {
		t.Fatal(err)
	}
	// Wait until Audio 0 commits so receiver has 1 provisional packet on Epoch 1.
	for i := 0; i < 200 && wr.Receiver().ProvisionalCount() == 0; i++ {
		time.Sleep(time.Millisecond)
	}
	if restoreSeen.Load() == 0 {
		t.Fatal("expected live Restore=false observed during epoch 1")
	}

	// 3) Receiver refuses clean rotation while Epoch 1 still has unsealed provisional packets.
	p2 := ws1.NextHandshakeParams()
	agreed2, err := codec.Negotiate(p2, p2)
	if err != nil {
		t.Fatal(err)
	}
	if err := wr.RotateEpoch(agreed2); !errors.Is(err, ErrUnsealedEpoch) {
		t.Fatalf("expected ErrUnsealedEpoch before final seal, got %v", err)
	}

	// 4) Sender RotateEpoch drains, seals Epoch 1 (via OnWire -> wr verifies seal!), negotiates, and starts Epoch 2 (Profile 5).
	rot2, err := ws1.RotateEpoch(ctx, p2, a)
	if err != nil {
		t.Fatal(err)
	}
	if rot2.OldEpoch != 1 || rot2.NewEpoch != 2 || rot2.OldProfile != 4 || rot2.NewProfile != 5 || len(rot2.FinalSeal) == 0 {
		t.Fatalf("unexpected epoch 1->2 rotation: %+v", rot2)
	}
	if ws1.Ledger().Len() != 0 || !ws1.Sender().Retired() {
		t.Fatalf("old epoch 1 not cleanly drained/retired: len=%d retired=%v", ws1.Ledger().Len(), ws1.Sender().Retired())
	}
	// Now Epoch 1's final seal was verified -> wr.RotateEpoch succeeds into clean empty Profile 5!
	if err := wr.RotateEpoch(rot2.Agreed); err != nil {
		t.Fatalf("receiver rotate to epoch 2 failed: %v", err)
	}

	ws2 := rot2.Next
	if err := ws2.SubmitFrame(frame(Video, 0)); err != nil {
		t.Fatal(err)
	}

	// 5) Rotate Epoch 2 (Profile 5) -> Epoch 3 (Profile 1: Living disabled).
	ws2.Disable(Features{Living: true})
	p3 := ws2.NextHandshakeParams()
	if p3.Profile != codec.ProfilePacked {
		t.Fatalf("expected ProfilePacked (1), got %d", p3.Profile)
	}
	rot3, err := ws2.RotateEpoch(ctx, p3, a)
	if err != nil {
		t.Fatal(err)
	}
	if err := wr.RotateEpoch(rot3.Agreed); err != nil {
		t.Fatal(err)
	}
	ws3 := rot3.Next
	if ws3.Metrics().PoolMemoryBytes != 0 {
		t.Fatalf("expected 0 pool memory on Profile 1, got %d", ws3.Metrics().PoolMemoryBytes)
	}
	if err := ws3.SubmitFrame(frame(Dialogue, 0)); err != nil {
		t.Fatal(err)
	}

	// 6) Rotate Epoch 3 (Profile 1) -> Epoch 4 (Profile 0 + Async=false serial fallback).
	tr4 := ws3.Disable(Features{Packing: true, Async: true})
	if !tr4.RequiresNewEpoch || !tr4.RequiresHandoff || tr4.PendingProfile != 0 {
		t.Fatalf("unexpected profile 0 + serial toggle: %+v", tr4)
	}
	// Verify mismatched remote peer is rejected during RotateEpoch after draining/sealing Epoch 3.
	badRemote := ws3.NextHandshakeParams()
	badRemote.Profile = codec.ProfileSharedGated // mismatch against ProfileFixed (0)
	if _, err := ws3.RotateEpoch(ctx, badRemote, a); !errors.Is(err, codec.ErrHandshakeMismatch) {
		t.Fatalf("expected ErrHandshakeMismatch on mismatched remote profile, got %v", err)
	}
	// Epoch 3 was already sealed & retired; now negotiate Epoch 4 cleanly directly on both ends.
	p4 := ws3.NextHandshakeParams()
	agreed4, err := codec.Negotiate(p4, p4)
	if err != nil {
		t.Fatal(err)
	}
	if err := wr.RotateEpoch(agreed4); err != nil {
		t.Fatal(err)
	}
	ws4, err := StartWireSession(ctx, a, WireOptions{
		Session: ws3.Session().NextEpochOptions(),
		Author:  author,
		Agreed:  agreed4,
		OnWire:  onWire,
	})
	if err != nil {
		t.Fatal(err)
	}
	if ws4.EffectiveSettings().Effective.Async || ws4.EffectiveSettings().WireProfile != 0 {
		t.Fatalf("expected serial Profile 0 on epoch 4: %+v", ws4.EffectiveSettings())
	}
	if err := ws4.SubmitFrame(frame(Captions, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := ws4.CloseAndSeal(ctx); err != nil {
		t.Fatal(err)
	}
	if ws4.Ledger().Len() != 0 || ws4.Sender().Pool().Tag() != wr.Receiver().Pool().Tag() || wr.Receiver().ProvisionalCount() != 0 {
		t.Fatalf("epoch 4 final mismatch: len=%d txTag=%x rxTag=%x prov=%d",
			ws4.Ledger().Len(), ws4.Sender().Pool().Tag(), wr.Receiver().Pool().Tag(), wr.Receiver().ProvisionalCount())
	}
}

func TestWireSessionRetransmitAndDamagedEpochRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	author, pub := testAuthorIdentity(t, "wire-retransmit")
	cfg := Production()
	p1 := HandshakeParamsFor(cfg, cfg.Target, 1)
	agreed1, err := codec.Negotiate(p1, p1)
	if err != nil {
		t.Fatal(err)
	}
	wr, err := NewWireReceiver(pub, agreed1)
	if err != nil {
		t.Fatal(err)
	}

	var sent [][]byte
	ws, err := StartWireSession(ctx, edgeWordAnalyzers(), WireOptions{
		Session: SessionOptions{Epoch: 1, Disable: Features{Async: true}},
		Author:  author,
		Agreed:  agreed1,
		OnWire: func(_ context.Context, raw []byte, _ WireEmit) error {
			sent = append(sent, raw)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	for seq := uint64(0); seq < 4; seq++ {
		if err := ws.SubmitFrame(frame(Dialogue, seq)); err != nil {
			t.Fatal(err)
		}
	}

	// Deliver packet 0, drop packet 1, deliver packet 2 -> receiver rejects out-of-order without mutating.
	if _, err := wr.Receive(sent[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := wr.Receive(sent[2]); !errors.Is(err, codec.ErrOutOfOrderPacket) {
		t.Fatalf("expected ErrOutOfOrderPacket on gap, got %v", err)
	}
	// Duplicate packet 0 rejected cleanly.
	if _, err := wr.Receive(sent[0]); !errors.Is(err, codec.ErrDuplicatePacket) {
		t.Fatalf("expected ErrDuplicatePacket, got %v", err)
	}

	// Retransmit exact pre-signed bytes from streamSeq 1 without mutating Sender.Pool.
	preRetxTag := ws.Sender().Pool().Tag()
	retransmitted, err := ws.Retransmit(wr.Receiver().ExpectedStreamSeq())
	if err != nil || len(retransmitted) != 3 {
		t.Fatalf("retransmit failed: n=%d err=%v", len(retransmitted), err)
	}
	if ws.Sender().Pool().Tag() != preRetxTag {
		t.Fatal("Retransmit mutated sender pool")
	}
	for _, raw := range retransmitted {
		if _, err := wr.Receive(raw); err != nil {
			t.Fatalf("retransmitted frame rejected: %v", err)
		}
	}
	if ws.Sender().Pool().Tag() != wr.Receiver().Pool().Tag() {
		t.Fatal("sender/receiver diverged after retransmit recovery")
	}

	// Seal epoch 1, then feed a damaged/wrong-epoch seal to force receiver epoch retirement,
	// and verify clean recovery onto Epoch 2 via WireReceiver.RotateEpoch.
	seal1, err := ws.CloseAndSeal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wf, err := codec.UnmarshalWireFrame(seal1)
	if err != nil {
		t.Fatal(err)
	}
	wf.Epoch = 99 // valid author signature on Seal, but mismatched frame epoch -> retires receiver epoch
	badSeal, err := wf.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wr.Receive(badSeal); !errors.Is(err, codec.ErrDamagedTranscript) {
		t.Fatalf("expected ErrDamagedTranscript, got %v", err)
	}
	if !wr.Retired() {
		t.Fatal("expected receiver epoch retired after damaged transcript")
	}

	// Recover cleanly onto empty Epoch 2 despite retired Epoch 1 having provisional packets.
	p2 := HandshakeParamsFor(cfg, cfg.Target, 2)
	agreed2, err := codec.Negotiate(p2, p2)
	if err != nil {
		t.Fatal(err)
	}
	if err := wr.RotateEpoch(agreed2); err != nil {
		t.Fatalf("expected clean recovery onto epoch 2, got %v", err)
	}
	if wr.Retired() || wr.Epoch() != 2 || wr.Receiver().ExpectedStreamSeq() != 0 {
		t.Fatalf("unexpected recovered receiver state: retired=%v epoch=%d seq=%d", wr.Retired(), wr.Epoch(), wr.Receiver().ExpectedStreamSeq())
	}
}

func TestWireSessionManifestEnvelopeBounds(t *testing.T) {
	cfg := Production()
	p := HandshakeParamsFor(cfg, cfg.Target, 1)
	if int(p.ProtocolVersion) != cfg.Transport.EnvelopeVersion {
		t.Fatalf("ProtocolVersion=%d, want %d", p.ProtocolVersion, cfg.Transport.EnvelopeVersion)
	}
	// Verify StartWireSession rejects out-of-range envelope versions cleanly.
	badAgreed, err := codec.Negotiate(p, p)
	if err != nil {
		t.Fatal(err)
	}
	badAgreed.Params.ProtocolVersion = uint8(cfg.Transport.EnvelopeVersion + 1)
	id, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StartWireSession(t.Context(), edgeWordAnalyzers(), WireOptions{
		Session: SessionOptions{Epoch: 1},
		Author:  id,
		Agreed:  badAgreed,
	}); err == nil {
		t.Fatal("expected StartWireSession to reject unsupported envelope version")
	}
}
