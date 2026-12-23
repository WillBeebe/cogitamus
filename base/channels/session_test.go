package channels

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLedgerLifecycleAndParentPTS(t *testing.T) {
	clk := NewManualClock(time.Unix(1000, 0).UTC())
	l := NewLedger(clk)

	var relA, relB, relC atomic.Int32
	payloadA := []byte{1, 2, 3}
	hA := NewBytesHandle(10, payloadA, "orig-audio", func() { relA.Add(1) })
	payloadA[0] = 99 // mutate caller slice to verify immutability

	eA, err := l.Put(LedgerEntry{
		Key:            EntryKey{Epoch: 1, Domain: Audio, Seq: 0},
		PTS:            200 * time.Millisecond,
		HasParentPTS:   true,
		ParentPTS:      200 * time.Millisecond,
		HasSampleIndex: true,
		SampleIndex:    0,
		Deadline:       clk.Now().Add(15 * time.Millisecond),
		Input:          hA,
	})
	if err != nil {
		t.Fatal(err)
	}
	if eA.ArrivalSeq != 1 || !eA.ArrivedAt.Equal(clk.Now()) || !slices.Equal(eA.Input.Bytes(), []byte{1, 2, 3}) {
		t.Fatalf("unexpected entry A: %+v", eA)
	}

	// Duplicate (Epoch, Domain, Seq) rejected; different Epoch accepted.
	if _, err := l.Put(LedgerEntry{Key: EntryKey{Epoch: 1, Domain: Audio, Seq: 0}}); !errors.Is(err, ErrDuplicateEntry) {
		t.Fatalf("expected ErrDuplicateEntry, got %v", err)
	}

	clk.Advance(2 * time.Millisecond)
	// Paired Noise arrives after Audio, with earlier PTS than a prior item to confirm ArrivalSeq != PTS.
	eB, err := l.Put(LedgerEntry{
		Key:            EntryKey{Epoch: 1, Domain: Noise, Seq: 0},
		PTS:            100 * time.Millisecond,
		HasParentPTS:   true,
		ParentPTS:      200 * time.Millisecond,
		HasSampleIndex: true,
		SampleIndex:    0,
		Meta: RevisionMeta{
			MessageID:     "msg-1",
			CueID:         "cue-7",
			Revision:      2,
			FragmentIndex: 1,
			FragmentCount: 3,
			Final:         true,
		},
		Input: InputHandle{ID: 11, Size: 512, OnRelease: func() { relB.Add(1) }},
	})
	if err != nil {
		t.Fatal(err)
	}
	if eB.ArrivalSeq != 2 || eB.PTS >= eA.PTS {
		t.Fatalf("arrival order should be independent of PTS: A=%+v B=%+v", eA, eB)
	}

	// Separate epoch shares Seq=0 safely.
	if _, err := l.Put(LedgerEntry{
		Key:   EntryKey{Epoch: 2, Domain: Audio, Seq: 0},
		Input: InputHandle{ID: 12, Size: 512, OnRelease: func() { relC.Add(1) }},
	}); err != nil {
		t.Fatal(err)
	}

	paired := l.ByParentPTS(1, 200*time.Millisecond)
	if len(paired) != 2 || paired[0].Key.Domain != Audio || paired[1].Key.Domain != Noise || paired[1].Meta.CueID != "cue-7" || !paired[1].Meta.Final {
		t.Fatalf("unexpected paired entries: %+v", paired)
	}
	if l.Len() != 3 || l.HighWater() != 3 {
		t.Fatalf("unexpected len=%d hw=%d", l.Len(), l.HighWater())
	}

	out, ok := l.Release(EntryKey{Epoch: 1, Domain: Audio, Seq: 0}, DispositionDelivered)
	if !ok || out.Disposition != DispositionDelivered || relA.Load() != 1 {
		t.Fatalf("release A failed: ok=%v disp=%v rel=%d", ok, out.Disposition, relA.Load())
	}
	// Double release is a no-op and does not double-invoke OnRelease.
	if _, ok := l.Release(EntryKey{Epoch: 1, Domain: Audio, Seq: 0}, DispositionDiscarded); ok || relA.Load() != 1 {
		t.Fatalf("double release invoked hook: rel=%d", relA.Load())
	}

	ep1 := l.ReleaseEpoch(1, DispositionAborted)
	if len(ep1) != 1 || ep1[0].Key.Domain != Noise || relB.Load() != 1 {
		t.Fatalf("ReleaseEpoch(1) failed: %+v relB=%d", ep1, relB.Load())
	}
	all := l.ReleaseAll(DispositionDiscarded)
	if len(all) != 1 || all[0].Key.Epoch != 2 || relC.Load() != 1 {
		t.Fatalf("ReleaseAll failed: %+v relC=%d", all, relC.Load())
	}
	if l.Len() != 0 {
		t.Fatalf("expected empty ledger, got %d", l.Len())
	}
}

func TestClocksAndSampleClock(t *testing.T) {
	clk := NewManualClock(time.Unix(500, 0).UTC())
	pc := NewPlayoutClock(clk)
	clk.Advance(10 * time.Millisecond)
	if pc.Elapsed() != 10*time.Millisecond {
		t.Fatalf("unexpected elapsed: %v", pc.Elapsed())
	}
	if got, want := pc.DeadlineFor(20*time.Millisecond, 11*time.Millisecond), time.Unix(500, 0).UTC().Add(31*time.Millisecond); !got.Equal(want) {
		t.Fatalf("DeadlineFor=%v want %v", got, want)
	}

	sc := NewSampleClock(0, 0)
	if sc.SampleRate() != 44100 || sc.HopFrames() != 512 {
		t.Fatalf("unexpected sample clock defaults: %d / %d", sc.SampleRate(), sc.HopFrames())
	}
	s0, pts0 := sc.Advance(0)
	if s0 != 0 || pts0 != 0 || sc.Position() != 512 {
		t.Fatalf("unexpected first hop: s0=%d pts0=%v pos=%d", s0, pts0, sc.Position())
	}
	g0, gpts := sc.AdvanceGap(512)
	if g0 != 512 || gpts <= 0 || sc.Position() != 1024 || !sc.HasDiscontinuity() {
		t.Fatalf("unexpected gap advance: g0=%d pos=%d disc=%v", g0, sc.Position(), sc.HasDiscontinuity())
	}
	cnt, samps := sc.Gaps()
	if cnt != 1 || samps != 512 {
		t.Fatalf("unexpected gaps: cnt=%d samps=%d", cnt, samps)
	}
	if !sc.ConsumeDiscontinuity() || sc.HasDiscontinuity() {
		t.Fatal("ConsumeDiscontinuity failed")
	}
	sc.SyncTo(2048, 512)
	if sc.Position() != 2560 {
		t.Fatalf("expected SyncTo position 2560, got %d", sc.Position())
	}
	sc.Reset()
	if sc.Position() != 0 {
		t.Fatalf("expected Reset position 0, got %d", sc.Position())
	}
}

func TestPerSourceInputCapsAndReliableBackpressure(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	a := workers()
	blockDialogue := make(chan struct{})
	releaseDialogue := make(chan struct{})
	a[Dialogue] = func(actx context.Context, f Frame) ([]uint32, error) {
		if f.Seq == 0 {
			close(blockDialogue)
			select {
			case <-releaseDialogue:
			case <-actx.Done():
				return nil, actx.Err()
			}
		}
		return []uint32{uint32(f.Data[0]), 0, 0, 0, 0, 0, 0, 0}, nil
	}

	var committed []uint64
	var mu sync.Mutex
	s, err := StartSession(ctx, a, func(_ context.Context, r Result) error {
		if r.Domain == Dialogue {
			mu.Lock()
			committed = append(committed, r.Seq)
			mu.Unlock()
		}
		return nil
	}, SessionOptions{
		InputLimits: [Count]int{Dialogue: 64},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Oversized input rejected BEFORE Submit without consuming sequence 0.
	if err := s.Submit(Submission{Frame: Frame{Domain: Dialogue, Seq: 0, Data: make([]byte, 65)}}); !errors.Is(err, ErrInputTooLarge) || !errors.Is(err, ErrInput) {
		t.Fatalf("expected ErrInputTooLarge, got %v", err)
	}
	if s.NextSeq(Dialogue) != 0 {
		t.Fatalf("oversized input consumed seq: %d", s.NextSeq(Dialogue))
	}

	// Admit seq 0 (held in worker) and fill queue depth (16) with seq 1..16.
	if err := s.SubmitFrame(frame(Dialogue, 0)); err != nil {
		t.Fatal(err)
	}
	<-blockDialogue
	for seq := uint64(1); seq <= 16; seq++ {
		if err := s.SubmitFrame(frame(Dialogue, seq)); err != nil {
			t.Fatalf("submit seq %d failed: %v", seq, err)
		}
	}

	// seq 17 hits ErrFull; reliable policy retains seq 17 and blocks seq 18 ahead of it.
	if err := s.SubmitFrame(frame(Dialogue, 17)); !errors.Is(err, ErrFull) {
		t.Fatalf("expected ErrFull on seq 17, got %v", err)
	}
	if s.NextSeq(Dialogue) != 17 {
		t.Fatalf("expected retained NextSeq=17, got %d", s.NextSeq(Dialogue))
	}
	if err := s.SubmitFrame(frame(Dialogue, 18)); !errors.Is(err, ErrBackpressure) {
		t.Fatalf("expected ErrBackpressure for seq 18 ahead of blocked 17, got %v", err)
	}

	// Unblock worker and retry blocked seq 17 then 18.
	close(releaseDialogue)
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := s.SubmitFrame(frame(Dialogue, 17))
		if err == nil {
			break
		}
		if !errors.Is(err, ErrFull) || time.Now().After(deadline) {
			t.Fatalf("retry seq 17 failed: %v", err)
		}
		time.Sleep(time.Millisecond)
	}
	if err := s.SubmitFrame(frame(Dialogue, 18)); err != nil {
		t.Fatalf("seq 18 after retry failed: %v", err)
	}

	s.Close()
	if err := s.Wait(); err != nil {
		t.Fatal(err)
	}
	if s.Ledger().Len() != 0 {
		t.Fatalf("ledger leak: %d", s.Ledger().Len())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(committed) != 19 {
		t.Fatalf("expected 19 reliable dialogue events, got %d", len(committed))
	}
	for i, seq := range committed {
		if seq != uint64(i) {
			t.Fatalf("reliable order broken at %d: %v", i, committed)
		}
	}
	m := s.Metrics().Sources[Dialogue]
	if m.RejectedInput != 1 || m.QueueFull == 0 || m.Retried == 0 || m.Delivered != 19 || m.Dropped != 0 {
		t.Fatalf("unexpected dialogue metrics: %+v", m)
	}
}

func TestAudioGapVideoDiscardAndStillRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	clk := NewManualClock(time.Unix(2000, 0).UTC())
	a := workers()

	audioBlock := make(chan struct{})
	audioRelease := make(chan struct{})
	var audioDiscSeen atomic.Bool
	a[Audio] = func(actx context.Context, f Frame) ([]uint32, error) {
		if f.Seq == 0 {
			close(audioBlock)
			select {
			case <-audioRelease:
			case <-actx.Done():
				return nil, actx.Err()
			}
		}
		if f.Seq == 5 && DiscontinuityFromContext(actx) {
			audioDiscSeen.Store(true)
		}
		return make([]uint32, 8), nil
	}

	var videoLateTriggered atomic.Bool
	var videoDiscSeen atomic.Bool
	a[Video] = func(actx context.Context, f Frame) ([]uint32, error) {
		if f.Seq == 0 {
			// Advance ManualClock past frame deadline so commit sees a late edit.
			clk.Advance(25 * time.Millisecond)
			videoLateTriggered.Store(true)
		}
		if f.Seq == 2 && DiscontinuityFromContext(actx) {
			videoDiscSeen.Store(true)
		}
		return make([]uint32, 144*8), nil
	}

	stillBlock := make(chan struct{})
	stillRelease := make(chan struct{})
	a[Still] = func(actx context.Context, f Frame) ([]uint32, error) {
		if f.Seq == 0 {
			close(stillBlock)
			select {
			case <-stillRelease:
			case <-actx.Done():
				return nil, actx.Err()
			}
		}
		return make([]uint32, 144*8), nil
	}

	var discCallbacks atomic.Int32
	var lateVideoBypassResult atomic.Bool
	s, err := StartSession(ctx, a, func(_ context.Context, r Result) error {
		if r.Domain == Video && r.Seq == 0 && errors.Is(r.Err, context.DeadlineExceeded) && len(r.IDs) == 0 {
			lateVideoBypassResult.Store(true)
		}
		return nil
	}, SessionOptions{
		Clock:             clk,
		StillRetries:      2,
		StillRetryBackoff: time.Millisecond,
		OnDiscontinuity: func(Domain, uint64) {
			discCallbacks.Add(1)
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Audio: fill worker + 4 queue slots, then seq 5 overflows -> gap + discontinuity.
	if err := s.SubmitFrame(frame(Audio, 0)); err != nil {
		t.Fatal(err)
	}
	<-audioBlock
	for seq := uint64(1); seq <= 4; seq++ {
		if err := s.SubmitFrame(frame(Audio, seq)); err != nil {
			t.Fatal(err)
		}
	}
	var gapReleased atomic.Int32
	if err := s.Submit(Submission{
		Frame: frame(Audio, 5),
		Input: InputHandle{OnRelease: func() { gapReleased.Add(1) }},
	}); !errors.Is(err, ErrFull) {
		t.Fatalf("expected ErrFull on audio saturation, got %v", err)
	}
	if gapReleased.Load() != 1 {
		t.Fatalf("expected audio gap OnRelease=1, got %d", gapReleased.Load())
	}
	gapCnt, gapSamps := s.SampleClock().Gaps()
	if gapCnt != 1 || gapSamps != 512 || s.SampleClock().Position() != 6*512 {
		t.Fatalf("sample clock mismatch: cnt=%d samps=%d pos=%d", gapCnt, gapSamps, s.SampleClock().Position())
	}
	close(audioRelease)

	// Wait briefly until audio drains so seq 5 can be accepted with discontinuity.
	for i := 0; i < 100 && s.Metrics().Sources[Audio].Delivered < 5; i++ {
		time.Sleep(time.Millisecond)
	}
	if err := s.SubmitFrame(frame(Audio, 5)); err != nil {
		t.Fatal(err)
	}

	// Video: seq 0 completes analysis after ManualClock passes its deadline -> late bypass.
	dl := clk.Now().Add(10 * time.Millisecond)
	if err := s.SubmitFrame(Frame{Domain: Video, Seq: 0, Deadline: dl, Data: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200 && !lateVideoBypassResult.Load(); i++ {
		time.Sleep(time.Millisecond)
	}
	if !videoLateTriggered.Load() || !lateVideoBypassResult.Load() {
		t.Fatal("expected video late edit bypass")
	}

	// Video seq 1 already expired before Submit -> ErrStale discarded immediately.
	var staleReleased atomic.Int32
	if err := s.Submit(Submission{
		Frame: Frame{Domain: Video, Seq: 1, Deadline: clk.Now().Add(-time.Millisecond), Data: []byte{2}},
		Input: InputHandle{OnRelease: func() { staleReleased.Add(1) }},
	}); !errors.Is(err, ErrStale) {
		t.Fatalf("expected ErrStale for expired video, got %v", err)
	}
	if staleReleased.Load() != 1 {
		t.Fatalf("expected stale video OnRelease=1, got %d", staleReleased.Load())
	}
	// Next video frame receives discontinuity signal.
	if err := s.SubmitFrame(frame(Video, 2)); err != nil {
		t.Fatal(err)
	}

	// Still: fill worker (seq 0) + queue (seq 1, 2); seq 3 exhausts retries -> explicit ErrFull.
	if err := s.SubmitFrame(frame(Still, 0)); err != nil {
		t.Fatal(err)
	}
	<-stillBlock
	if err := s.SubmitFrame(frame(Still, 1)); err != nil {
		t.Fatal(err)
	}
	if err := s.SubmitFrame(frame(Still, 2)); err != nil {
		t.Fatal(err)
	}
	var stillFailRel atomic.Int32
	if err := s.Submit(Submission{
		Frame: frame(Still, 3),
		Input: InputHandle{OnRelease: func() { stillFailRel.Add(1) }},
	}); !errors.Is(err, ErrFull) {
		t.Fatalf("expected ErrFull on exhausted still retries, got %v", err)
	}
	if stillFailRel.Load() != 1 {
		t.Fatalf("expected still OnRelease=1 on exhaustion, got %d", stillFailRel.Load())
	}
	close(stillRelease)

	s.Close()
	if err := s.Wait(); err != nil {
		t.Fatal(err)
	}
	if s.Ledger().Len() != 0 {
		t.Fatalf("ledger leak: %d", s.Ledger().Len())
	}
	if !audioDiscSeen.Load() || !videoDiscSeen.Load() || discCallbacks.Load() < 2 {
		t.Fatalf("discontinuity propagation failed: audio=%v video=%v cb=%d", audioDiscSeen.Load(), videoDiscSeen.Load(), discCallbacks.Load())
	}

	met := s.Metrics()
	if met.AudioGapCount != 1 || met.AudioGapSamples != 512 {
		t.Fatalf("unexpected audio gap metrics: %+v", met)
	}
	if met.Sources[Video].Discarded != 1 || met.Sources[Video].Bypassed < 2 || met.Sources[Video].AnalyzeMisses != 1 {
		t.Fatalf("unexpected video metrics: %+v", met.Sources[Video])
	}
	if met.Sources[Still].Retried != 2 || met.Sources[Still].Failed != 1 {
		t.Fatalf("unexpected still metrics: %+v", met.Sources[Still])
	}
}

func TestCommitStageLateBypass(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	clk := NewManualClock(time.Unix(3000, 0).UTC())
	a := workers()

	routingEntered := make(chan struct{})
	routingRelease := make(chan struct{})
	var videoCommitErr error
	var videoCommitIDs []uint32

	s, err := StartSession(ctx, a, func(_ context.Context, r Result) error {
		if r.Domain == Routing && r.Seq == 0 {
			close(routingEntered)
			<-routingRelease
		}
		if r.Domain == Video && r.Seq == 0 {
			videoCommitErr = r.Err
			videoCommitIDs = r.IDs
		}
		return nil
	}, SessionOptions{Clock: clk})
	if err != nil {
		t.Fatal(err)
	}

	// Block the single commit goroutine inside Routing seq 0.
	if err := s.SubmitFrame(frame(Routing, 0)); err != nil {
		t.Fatal(err)
	}
	<-routingEntered

	// Submit Video seq 0 with a future deadline; Analyze finishes on time, then
	// advance ManualClock past Video's deadline before unblocking commit.
	dl := clk.Now().Add(10 * time.Millisecond)
	if err := s.SubmitFrame(Frame{Domain: Video, Seq: 0, Deadline: dl, Data: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if e, ok := s.Ledger().Get(EntryKey{Epoch: 0, Domain: Video, Seq: 0}); ok && e.Analyzed {
			break
		}
		time.Sleep(time.Millisecond)
	}
	clk.Advance(20 * time.Millisecond)
	close(routingRelease)

	s.Close()
	if err := s.Wait(); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(videoCommitErr, context.DeadlineExceeded) || len(videoCommitIDs) != 0 {
		t.Fatalf("expected commit-stage deadline bypass with nil IDs, got err=%v ids=%v", videoCommitErr, videoCommitIDs)
	}
	vm := s.Metrics().Sources[Video]
	if vm.CommitMisses != 1 || vm.DeadlineMisses != 1 || vm.Bypassed != 1 || s.Ledger().Len() != 0 {
		t.Fatalf("unexpected commit-miss video metrics: %+v ledger=%d", vm, s.Ledger().Len())
	}
}

func TestSessionOverridesEpochBoundariesAndSerialFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var restoreStates, enhanceStates []bool
	var commitOrder []Domain
	var mu sync.Mutex

	a := workers()
	a[Audio] = func(actx context.Context, f Frame) ([]uint32, error) {
		mc, ok := MediaControlFromContext(actx)
		if !ok {
			return nil, errors.New("missing media control")
		}
		mu.Lock()
		restoreStates = append(restoreStates, mc.Restore)
		mu.Unlock()
		return make([]uint32, 8), nil
	}
	a[Video] = func(actx context.Context, f Frame) ([]uint32, error) {
		mc, ok := MediaControlFromContext(actx)
		if !ok {
			return nil, errors.New("missing media control")
		}
		mu.Lock()
		enhanceStates = append(enhanceStates, mc.Enhance)
		mu.Unlock()
		return make([]uint32, 144*8), nil
	}

	video0Done := make(chan struct{})
	audio0Done := make(chan struct{})
	var commitOnce sync.Once
	var audioOnce sync.Once

	commit := func(_ context.Context, r Result) error {
		mu.Lock()
		commitOrder = append(commitOrder, r.Domain)
		mu.Unlock()
		if r.Domain == Video && r.Seq == 0 {
			commitOnce.Do(func() { close(video0Done) })
		}
		if r.Domain == Audio && r.Seq == 0 {
			audioOnce.Do(func() { close(audio0Done) })
		}
		return r.Err
	}

	// Epoch 0: all production defaults enabled, wire profile 4.
	s0, err := StartSession(ctx, a, commit, SessionOptions{Epoch: 0})
	if err != nil {
		t.Fatal(err)
	}
	es0 := s0.EffectiveSettings()
	if es0.WireProfile != 4 || !es0.Effective.Async || !es0.Effective.Restore || !es0.Effective.Enhance {
		t.Fatalf("unexpected default production settings: %+v", es0)
	}

	// Live media toggles take effect without changing wire profile or ending epoch.
	trMedia := s0.Disable(Features{Restore: true})
	if !trMedia.AppliedLive || trMedia.RequiresNewEpoch || trMedia.ActiveProfile != 4 || trMedia.ActiveEffective.Restore {
		t.Fatalf("unexpected live toggle result: %+v", trMedia)
	}
	if s0.SetVideoEnhancement(false) {
		t.Fatal("expected video enhancement disabled")
	}

	// Wire toggle and Async toggle defer to epoch boundary / handoff.
	trWire := s0.Disable(Features{Shared: true, Async: true})
	if !trWire.RequiresNewEpoch || !trWire.RequiresHandoff || trWire.ActiveProfile != 4 || trWire.PendingProfile != 5 || trWire.PendingEffective.Async {
		t.Fatalf("unexpected wire/async toggle result: %+v", trWire)
	}

	if err := s0.SubmitFrame(frame(Audio, 0)); err != nil {
		t.Fatal(err)
	}
	if err := s0.SubmitFrame(frame(Video, 0)); err != nil {
		t.Fatal(err)
	}
	<-audio0Done
	<-video0Done

	// Re-enable video enhancement live before closing epoch 0.
	if !s0.SetVideoEnhancement(true) {
		t.Fatal("expected video enhancement re-enabled live")
	}

	// Transition cleanly to Epoch 1 (Profile 5, Async=false serial host mode).
	s1, err := s0.DrainAndStartNextEpoch(ctx, a, commit)
	if err != nil {
		t.Fatal(err)
	}
	if s0.Ledger().Len() != 0 {
		t.Fatalf("epoch 0 ledger not empty: %d", s0.Ledger().Len())
	}
	es1 := s1.EffectiveSettings()
	if es1.Epoch != 1 || es1.WireProfile != 5 || es1.Effective.Async || es1.PendingWireSwap || es1.PendingAsyncSwap {
		t.Fatalf("unexpected epoch 1 settings: %+v", es1)
	}

	// Verify serial mode executes synchronously in host order and clones input bytes.
	raw := []byte{7}
	if err := s1.SubmitFrame(Frame{Domain: Video, Seq: 0, Data: raw}); err != nil {
		t.Fatal(err)
	}
	raw[0] = 99
	if err := s1.SubmitFrame(Frame{Domain: Audio, Seq: 0, Data: []byte{8}}); err != nil {
		t.Fatal(err)
	}
	s1.Close()
	if err := s1.Wait(); err != nil {
		t.Fatal(err)
	}
	if s1.Ledger().Len() != 0 {
		t.Fatalf("epoch 1 ledger not empty: %d", s1.Ledger().Len())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(restoreStates) < 2 || restoreStates[0] || restoreStates[1] {
		t.Fatalf("expected Restore=false live across epochs, got %v", restoreStates)
	}
	if len(enhanceStates) < 2 || enhanceStates[0] || !enhanceStates[1] {
		t.Fatalf("expected Enhance=false in epoch0 then true in epoch1, got %v", enhanceStates)
	}
	// Serial mode guaranteed Video finished before Audio started.
	n := len(commitOrder)
	if n < 2 || commitOrder[n-2] != Video || commitOrder[n-1] != Audio {
		t.Fatalf("expected deterministic serial commit order [Video, Audio], got %v", commitOrder)
	}
}

func TestAbortAndFatalCommitReleaseAllLedgerEntries(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	a := workers()
	stillEntered := make(chan struct{})
	a[Still] = func(actx context.Context, _ Frame) ([]uint32, error) {
		close(stillEntered)
		<-actx.Done()
		return nil, actx.Err()
	}

	fatal := errors.New("fatal codec failure")
	s, err := StartSession(ctx, a, func(_ context.Context, r Result) error {
		if r.Domain == Routing {
			return fatal
		}
		return nil
	}, SessionOptions{Epoch: 7})
	if err != nil {
		t.Fatal(err)
	}

	var released atomic.Int32
	if err := s.Submit(Submission{
		Frame: frame(Still, 0),
		Input: InputHandle{OnRelease: func() { released.Add(1) }},
	}); err != nil {
		t.Fatal(err)
	}
	<-stillEntered

	if err := s.Submit(Submission{
		Frame: frame(Routing, 0),
		Input: InputHandle{OnRelease: func() { released.Add(1) }},
	}); err != nil {
		t.Fatal(err)
	}

	waitErr := s.Wait()
	if !errors.Is(waitErr, fatal) {
		t.Fatalf("expected fatal commit error, got %v", waitErr)
	}
	if s.Ledger().Len() != 0 {
		t.Fatalf("ledger leaked %d entries on fatal abort", s.Ledger().Len())
	}
	if released.Load() != 2 {
		t.Fatalf("expected both handles released once, got %d", released.Load())
	}
	if err := s.SubmitFrame(frame(Dialogue, 0)); !errors.Is(err, ErrClosed) {
		t.Fatalf("expected ErrClosed after abort, got %v", err)
	}

	// Verify serial mode fatal commit also aborts session and releases ledger.
	sSer, err := StartSession(ctx, workers(), func(context.Context, Result) error {
		return fatal
	}, SessionOptions{
		Disable: Features{Async: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	var serRel atomic.Int32
	err = sSer.Submit(Submission{
		Frame: frame(Dialogue, 0),
		Input: InputHandle{OnRelease: func() { serRel.Add(1) }},
	})
	if !errors.Is(err, fatal) {
		t.Fatalf("expected fatal serial submit error, got %v", err)
	}
	if !errors.Is(sSer.Wait(), fatal) || sSer.Ledger().Len() != 0 || serRel.Load() != 1 {
		t.Fatalf("serial abort leak: wait=%v len=%d rel=%d", sSer.Wait(), sSer.Ledger().Len(), serRel.Load())
	}
}

func TestWatchSerialNoBusySpinOnCancelWithInFlight(t *testing.T) {
	parent, cancelParent := context.WithCancel(t.Context())
	defer cancelParent()

	entered := make(chan struct{})
	releaseAnalyze := make(chan struct{})
	a := workers()
	a[Dialogue] = func(_ context.Context, _ Frame) ([]uint32, error) {
		close(entered)
		<-releaseAnalyze
		return make([]uint32, 8), nil
	}

	var commitCalled atomic.Int32
	s, err := StartSession(parent, a, func(_ context.Context, _ Result) error {
		commitCalled.Add(1)
		return nil
	}, SessionOptions{
		Disable: Features{Async: true},
	})
	if err != nil {
		t.Fatal(err)
	}

	var firstRel, secondRel atomic.Int32
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- s.Submit(Submission{
			Frame: frame(Dialogue, 0),
			Input: InputHandle{OnRelease: func() { firstRel.Add(1) }},
		})
	}()
	<-entered

	// Hold a second goroutine queued on s.serialMu with serialInFlight == 2.
	secondDone := make(chan error, 1)
	go func() {
		secondDone <- s.Submit(Submission{
			Frame: frame(Routing, 0),
			Input: InputHandle{OnRelease: func() { secondRel.Add(1) }},
		})
	}()
	// Wait until second goroutine has incremented serialInFlight.
	for i := 0; i < 200; i++ {
		s.stateMu.Lock()
		n := s.serialInFlight
		s.stateMu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}

	// Cancel parent context while serialInFlight > 0 and hold for 40ms.
	// Without disabling ctxDone in watchSerial, this spins at 100% CPU (100k+ iterations).
	cancelParent()
	time.Sleep(40 * time.Millisecond)

	iters := s.serialWatchIters.Load()
	if iters > 10 {
		close(releaseAnalyze)
		t.Fatalf("watchSerial busy-spun while serialInFlight > 0: iterations=%d", iters)
	}

	close(releaseAnalyze)
	err1 := <-firstDone
	err2 := <-secondDone
	waitErr := s.Wait()

	if !errors.Is(err1, context.Canceled) {
		t.Fatalf("expected first serial submit to return context.Canceled, got %v", err1)
	}
	if !errors.Is(err2, ErrClosed) {
		t.Fatalf("expected queued second serial submit to return ErrClosed, got %v", err2)
	}
	if !errors.Is(waitErr, context.Canceled) {
		t.Fatalf("expected Wait() context.Canceled, got %v", waitErr)
	}
	if commitCalled.Load() != 0 {
		t.Fatalf("expected cancelled serial frame to skip commit, got %d", commitCalled.Load())
	}
	if s.Ledger().Len() != 0 || firstRel.Load() != 1 || secondRel.Load() != 0 {
		t.Fatalf("inconsistent serial cancel cleanup: len=%d firstRel=%d secondRel=%d", s.Ledger().Len(), firstRel.Load(), secondRel.Load())
	}
}

func TestStillRetryOnReleaseConsistency(t *testing.T) {
	saturateStill := func(t *testing.T, parent context.Context, opts SessionOptions) (*Session, chan struct{}) {
		t.Helper()
		a := workers()
		block := make(chan struct{})
		release := make(chan struct{})
		a[Still] = func(actx context.Context, f Frame) ([]uint32, error) {
			if f.Seq == 0 {
				close(block)
				select {
				case <-release:
				case <-actx.Done():
					return nil, actx.Err()
				}
			}
			return make([]uint32, 144*8), nil
		}
		s, err := StartSession(parent, a, func(context.Context, Result) error { return nil }, opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SubmitFrame(frame(Still, 0)); err != nil {
			t.Fatal(err)
		}
		<-block
		if err := s.SubmitFrame(frame(Still, 1)); err != nil {
			t.Fatal(err)
		}
		if err := s.SubmitFrame(frame(Still, 2)); err != nil {
			t.Fatal(err)
		}
		return s, release
	}

	t.Run("CloseDuringBackoffDoesNotInvokeOnRelease", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		s, release := saturateStill(t, ctx, SessionOptions{
			StillRetries:      5,
			StillRetryBackoff: 15 * time.Millisecond,
		})
		var rel atomic.Int32
		errCh := make(chan error, 1)
		go func() {
			errCh <- s.Submit(Submission{
				Frame: frame(Still, 3),
				Input: InputHandle{OnRelease: func() { rel.Add(1) }},
			})
		}()
		// Wait for at least one ErrFull retry to enter backoff, then Close().
		for i := 0; i < 200 && s.Metrics().Sources[Still].Retried == 0; i++ {
			time.Sleep(time.Millisecond)
		}
		s.Close()
		close(release)
		err := <-errCh
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("expected ErrClosed on Close during backoff, got %v", err)
		}
		if rel.Load() != 0 {
			t.Fatalf("expected OnRelease=0 on ErrClosed, got %d", rel.Load())
		}
		if err := s.Wait(); err != nil {
			t.Fatal(err)
		}
		if s.Ledger().Len() != 0 {
			t.Fatalf("ledger leak: %d", s.Ledger().Len())
		}
	})

	t.Run("ParentCancelDuringBackoffDoesNotInvokeOnRelease", func(t *testing.T) {
		parent, cancelParent := context.WithCancel(t.Context())
		defer cancelParent()
		s, release := saturateStill(t, parent, SessionOptions{
			StillRetries:      5,
			StillRetryBackoff: 50 * time.Millisecond,
		})
		var rel atomic.Int32
		errCh := make(chan error, 1)
		go func() {
			errCh <- s.Submit(Submission{
				Frame: frame(Still, 3),
				Input: InputHandle{OnRelease: func() { rel.Add(1) }},
			})
		}()
		for i := 0; i < 200 && s.Metrics().Sources[Still].Retried == 0; i++ {
			time.Sleep(time.Millisecond)
		}
		cancelParent()
		close(release)
		err := <-errCh
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("expected ErrClosed on parent cancel during backoff, got %v", err)
		}
		if rel.Load() != 0 {
			t.Fatalf("expected OnRelease=0 on parent cancel ErrClosed, got %d", rel.Load())
		}
		if err := s.Wait(); !errors.Is(err, context.Canceled) {
			t.Fatalf("expected Wait() context.Canceled, got %v", err)
		}
		if s.Ledger().Len() != 0 {
			t.Fatalf("ledger leak: %d", s.Ledger().Len())
		}
	})

	t.Run("CallerContextCancelDuringBackoffDoesNotInvokeOnRelease", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		s, release := saturateStill(t, ctx, SessionOptions{
			StillRetries:      5,
			StillRetryBackoff: 50 * time.Millisecond,
		})
		callerCtx, cancelCaller := context.WithCancel(ctx)
		var rel atomic.Int32
		errCh := make(chan error, 1)
		go func() {
			errCh <- s.SubmitContext(callerCtx, Submission{
				Frame: frame(Still, 3),
				Input: InputHandle{OnRelease: func() { rel.Add(1) }},
			})
		}()
		for i := 0; i < 200 && s.Metrics().Sources[Still].Retried == 0; i++ {
			time.Sleep(time.Millisecond)
		}
		cancelCaller()
		err := <-errCh
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
		if rel.Load() != 0 {
			t.Fatalf("expected OnRelease=0 on caller context.Canceled, got %d", rel.Load())
		}
		close(release)
		s.Close()
		if err := s.Wait(); err != nil {
			t.Fatal(err)
		}
		if s.Ledger().Len() != 0 {
			t.Fatalf("ledger leak: %d", s.Ledger().Len())
		}
	})

	t.Run("DeadlineExpiryDuringBackoffInvokesOnReleaseOnce", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		clk := NewManualClock(time.Unix(4000, 0).UTC())
		s, release := saturateStill(t, ctx, SessionOptions{
			Clock:             clk,
			StillRetries:      5,
			StillRetryBackoff: 10 * time.Millisecond,
		})
		var rel atomic.Int32
		errCh := make(chan error, 1)
		go func() {
			errCh <- s.Submit(Submission{
				Frame: Frame{Domain: Still, Seq: 3, Deadline: clk.Now().Add(5 * time.Millisecond), Data: []byte{42}},
				Input: InputHandle{OnRelease: func() { rel.Add(1) }},
			})
		}()
		for i := 0; i < 200 && s.Metrics().Sources[Still].Retried == 0; i++ {
			time.Sleep(time.Millisecond)
		}
		clk.Advance(10 * time.Millisecond)
		err := <-errCh
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected DeadlineExceeded during retry backoff, got %v", err)
		}
		if rel.Load() != 1 {
			t.Fatalf("expected OnRelease=1 on deadline expiry, got %d", rel.Load())
		}
		close(release)
		s.Close()
		if err := s.Wait(); err != nil {
			t.Fatal(err)
		}
		if s.Ledger().Len() != 0 {
			t.Fatalf("ledger leak: %d", s.Ledger().Len())
		}
	})

	t.Run("RetrySucceedsWhenSlotFrees", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		s, release := saturateStill(t, ctx, SessionOptions{
			StillRetries:      10,
			StillRetryBackoff: 2 * time.Millisecond,
		})
		var rel atomic.Int32
		errCh := make(chan error, 1)
		go func() {
			errCh <- s.Submit(Submission{
				Frame: frame(Still, 3),
				Input: InputHandle{OnRelease: func() { rel.Add(1) }},
			})
		}()
		for i := 0; i < 200 && s.Metrics().Sources[Still].Retried == 0; i++ {
			time.Sleep(time.Millisecond)
		}
		close(release)
		if err := <-errCh; err != nil {
			t.Fatalf("expected Still retry to succeed after slot freed, got %v", err)
		}
		s.Close()
		if err := s.Wait(); err != nil {
			t.Fatal(err)
		}
		if rel.Load() != 1 || s.Ledger().Len() != 0 || s.Metrics().Sources[Still].Delivered != 4 || s.Metrics().Sources[Still].Retried == 0 {
			t.Fatalf("unexpected retry success state: rel=%d len=%d metrics=%+v", rel.Load(), s.Ledger().Len(), s.Metrics().Sources[Still])
		}
	})
}
