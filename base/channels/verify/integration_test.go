package verify_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/base/channels/text"
	"github.com/WillBeebe/cogitamus/base/channels/verify"
	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/cogitamus/media/audio"
	"github.com/WillBeebe/cogitamus/media/picture"
	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/fari/wire/million"
	"github.com/WillBeebe/nexum/v3/nex"
)

func noopAnalyzers(dlg *text.DialogueAdapter) [channels.Count]channels.Analyze {
	var a [channels.Count]channels.Analyze
	for d := range channels.Count {
		dom := d
		a[dom] = func(_ context.Context, f channels.Frame) ([]uint32, error) {
			return []uint32{uint32(dom) + 1, uint32(f.Seq) + 1, 1, 2, 3, 4, 5, 6}, nil
		}
	}
	if dlg != nil {
		a[channels.Dialogue] = dlg.Analyze
	}
	return a
}

// TestEightChannelEndToEndAndCrossConversationIsolation proves:
//  1. Concurrent two-peer streaming across all 8 production channels (Dialogue,
//     Routing, Captions, Audio, Noise, Video, Motion, Still) reconstructs exact
//     original token IDs on Receiver before intentional edits with zero missing
//     or duplicate events, matching pool Tag(), and Ledger.Len()==0 after seal.
//  2. Text channels decode losslessly with ObservationOnly==true / !CanExecute().
//  3. Paired Audio+Noise and Video+Motion preserve aligned ParentPTS on wire.
//  4. Separate conversations have isolated pools, independent SessionPins, cross-
//     conversation wire frames are rejected without state mutation, and epoch
//     reset leaves zero surviving slots or ownership.
func TestEightChannelEndToEndAndCrossConversationIsolation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	w := verify.DefaultWorkload(3)
	peer, err := verify.NewEightChannelPeer(ctx, verify.PeerConfig{Epoch: 1})
	if err != nil {
		t.Fatalf("NewEightChannelPeer: %v", err)
	}
	rep, err := peer.RunWorkload(ctx, w)
	if err != nil {
		t.Fatalf("RunWorkload: %v", err)
	}

	expectedTotal := uint64(len(w.Dialogue) + len(w.Routing) + len(w.Captions) +
		len(w.AudioPCM)*2 + len(w.Video)*2 + len(w.Stills))
	if rep.Windows != expectedTotal {
		for _, dr := range rep.ByDomain {
			t.Logf("domain %d (%s): sub=%d acc=%d del=%d fail=%d rej=%d drop=%d disc=%d",
				dr.Domain, dr.Name, dr.Submitted, dr.Accepted, dr.Delivered, dr.Failed, dr.RejectedInput, dr.Dropped, dr.Discarded)
		}
		t.Fatalf("windows=%d, want %d", rep.Windows, expectedTotal)
	}
	if rep.ExactIDMatches != expectedTotal {
		t.Fatalf("exact_id_matches=%d, want %d", rep.ExactIDMatches, expectedTotal)
	}
	if rep.MissingCount != 0 || rep.DuplicateCount != 0 {
		t.Fatalf("missing=%d duplicate=%d, want 0/0", rep.MissingCount, rep.DuplicateCount)
	}
	if !rep.TagMatched {
		t.Fatalf("sender/receiver pool Tag mismatch")
	}
	if rep.LedgerActiveAfter != 0 {
		t.Fatalf("ledger active after seal = %d, want 0", rep.LedgerActiveAfter)
	}
	if prov := peer.Receiver.Receiver().ProvisionalCount(); prov != 0 {
		t.Fatalf("receiver provisional packets after seal = %d, want 0", prov)
	}

	// Verify every channel delivered expected counts and lossless Receiver decode.
	for i, want := range w.Dialogue {
		ids, ok := peer.DecodedWindow(channels.Dialogue, uint64(i))
		if !ok {
			t.Fatalf("missing decoded Dialogue window %d", i)
		}
		obs, err := peer.Dialogue.Decode(ids)
		if err != nil {
			t.Fatalf("Dialogue.Decode(%d): %v", i, err)
		}
		if obs.Text != want || !obs.ObservationOnly || obs.CanExecute() {
			t.Fatalf("Dialogue[%d] mismatch: got=%q obsOnly=%v canExec=%v", i, obs.Text, obs.ObservationOnly, obs.CanExecute())
		}
	}
	for i, wantRaw := range w.Routing {
		ids, ok := peer.DecodedWindow(channels.Routing, uint64(i))
		if !ok {
			t.Fatalf("missing decoded Routing window %d", i)
		}
		ev, err := peer.Routing.Decode(ids)
		if err != nil {
			t.Fatalf("Routing.Decode(%d): %v", i, err)
		}
		if !bytes.Equal(ev.Raw, wantRaw) || !ev.ObservationOnly || ev.CanExecute() {
			t.Fatalf("Routing[%d] mismatch or non-observation", i)
		}
		if _, hasUnknown := ev.Unknown["custom_trace"]; !hasUnknown {
			t.Fatalf("Routing[%d] dropped unknown key custom_trace", i)
		}
	}
	for i, wantCue := range w.Captions {
		ids, ok := peer.DecodedWindow(channels.Captions, uint64(i))
		if !ok {
			t.Fatalf("missing decoded Captions window %d", i)
		}
		gotCue, err := peer.RxCaps.AcceptWindow(ids)
		if err != nil {
			t.Fatalf("RxCaps.AcceptWindow(%d): %v", i, err)
		}
		if gotCue.CueID != wantCue.CueID || gotCue.Revision != wantCue.Revision || gotCue.Final != wantCue.Final || gotCue.Text != wantCue.Text {
			t.Fatalf("Captions[%d] got %+v, want %+v", i, gotCue, wantCue)
		}
	}

	// Verify paired ParentPTS alignment on Receiver for Audio+Noise and Video+Motion.
	for i := range w.AudioPCM {
		aPTS, okA := peer.ParentPTSFor(channels.Audio, uint64(i))
		nPTS, okN := peer.ParentPTSFor(channels.Noise, uint64(i))
		if !okA || !okN || aPTS != nPTS {
			t.Fatalf("Audio/Noise[%d] ParentPTS mismatch: audio=(%v,%v) noise=(%v,%v)", i, aPTS, okA, nPTS, okN)
		}
	}
	for i := range w.Video {
		vPTS, okV := peer.ParentPTSFor(channels.Video, uint64(i))
		mPTS, okM := peer.ParentPTSFor(channels.Motion, uint64(i))
		if !okV || !okM || vPTS != mPTS || vPTS != w.Video[i].PTS {
			t.Fatalf("Video/Motion[%d] ParentPTS mismatch: video=(%v,%v) motion=(%v,%v) want=%v", i, vPTS, okV, mPTS, okM, w.Video[i].PTS)
		}
	}

	// Cross-conversation isolation proof: separate conversation B has distinct
	// cryptographic identity & isolated Pool, rejects convA's signed wire frames
	// without state mutation, and epoch rotation produces a distinct SessionPin
	// and zero surviving slots.
	convB, err := verify.NewEightChannelPeer(ctx, verify.PeerConfig{Epoch: 1})
	if err != nil {
		t.Fatalf("NewEightChannelPeer(convB): %v", err)
	}
	defer convB.Wire.Close()

	if reflect.DeepEqual(peer.Pub, convB.Pub) {
		t.Fatalf("independent conversations collided on peer Public key")
	}
	if peer.Wire.Sender().Pool() == convB.Wire.Sender().Pool() {
		t.Fatalf("independent conversations shared Pool instance")
	}
	tagBefore := convB.Receiver.Receiver().Pool().Tag()
	rawA, ok := peer.Wire.Sender().Queue().Get(0)
	if !ok || len(rawA) == 0 {
		t.Fatalf("missing durable wire frame 0 in convA queue")
	}
	if _, err := convB.Receiver.Receive(rawA); err == nil {
		t.Fatalf("expected convB Receiver to reject convA signed wire frame")
	}
	if convB.Receiver.Receiver().Pool().Tag() != tagBefore || convB.Receiver.Receiver().Pool().Stats().Occupied != 0 {
		t.Fatalf("rejected cross-conversation frame mutated convB Pool state")
	}

	// Rotating conversation B onto Epoch 2 yields a distinct SessionPin & empty pool.
	rot, err := convB.Wire.RotateEpoch(ctx, convB.Wire.NextHandshakeParams(), noopAnalyzers(convB.Dialogue))
	if err != nil {
		t.Fatalf("convB RotateEpoch: %v", err)
	}
	defer rot.Next.Close()
	if rot.Agreed.SessionPin == convB.Agreed.SessionPin {
		t.Fatalf("expected distinct SessionPin across epochs")
	}
	if rot.Next.Sender().Pool().Stats().Occupied != 0 {
		t.Fatalf("fresh epoch pool occupied=%d, want 0", rot.Next.Sender().Pool().Stats().Occupied)
	}
	freshPool, _ := codec.NewPool(rot.NewProfile)
	if rot.Next.Sender().Pool().Tag() != freshPool.Tag() {
		t.Fatalf("fresh epoch pool tag %x != clean empty pool tag %x", rot.Next.Sender().Pool().Tag(), freshPool.Tag())
	}
}

// TestFaultBusyVideoDoesNotBlockAudioAndControl verifies that a continuously
// busy/stalled Video producer triggers bounded stale-work discard on Video
// while Audio, Noise, Dialogue, Routing, and Captions continue flowing freely
// with zero leaks on drain.
func TestFaultBusyVideoDoesNotBlockAudioAndControl(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	author, _ := nex.NewIdentity()
	pub, _ := author.Public()
	prod := channels.Production()
	params := channels.HandshakeParamsFor(prod, prod.Target, 1)
	agreed, err := codec.Negotiate(params, params)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	wr, err := channels.NewWireReceiver(pub, agreed)
	if err != nil {
		t.Fatalf("NewWireReceiver: %v", err)
	}

	dlg, _ := text.NewDialogueAdapter(text.NewByteCodec())
	rt, _ := text.NewRoutingAdapter(text.NewByteCodec())
	capA, _ := text.NewCaptionsAdapter(text.NewByteCodec(), text.NewCaptionTracker())
	audioPipe, _ := audio.NewPipeline(audio.DefaultConfig())
	picPipe, _ := picture.NewPipeline(picture.DefaultPipelineConfig())

	videoEntered := make(chan struct{}, 1)
	releaseVideo := make(chan struct{})

	var analyzers [channels.Count]channels.Analyze
	analyzers[channels.Dialogue] = dlg.Analyze
	analyzers[channels.Routing] = rt.Analyze
	analyzers[channels.Captions] = capA.Analyze
	audioPipe.Attach(&analyzers)
	picPipe.Attach(&analyzers)
	origVideo := analyzers[channels.Video]
	analyzers[channels.Video] = func(actx context.Context, f channels.Frame) ([]uint32, error) {
		select {
		case videoEntered <- struct{}{}:
		default:
		}
		select {
		case <-releaseVideo:
		case <-actx.Done():
			return nil, actx.Err()
		}
		return origVideo(actx, f)
	}

	var rxCounts [channels.Count]atomic.Uint64
	ws, err := channels.StartWireSession(ctx, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreed,
		OnWire: func(_ context.Context, raw []byte, _ channels.WireEmit) error {
			res, err := wr.Receive(raw)
			if err != nil {
				return err
			}
			if res.WindowComplete {
				rxCounts[channels.Domain(res.Domain)].Add(1)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("StartWireSession: %v", err)
	}

	// Saturate Video queue while Video analyzer is stalled.
	rawVid := verify.SyntheticPictureFrame(picture.AnalyzerWidth, picture.AnalyzerHeight, picture.BT709Limited(), 1, 120)
	norm, err := picture.Normalize(rawVid)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	var releases atomic.Int64
	submittedVideo := 0
	videoFullHits := 0
	for i := range 8 {
		sub := channels.Submission{
			Frame: channels.Frame{
				Domain: channels.Video,
				Seq:    uint64(i),
				PTS:    time.Duration(i) * 33 * time.Millisecond,
				Data:   norm.Analyzer,
			},
			HasParentPTS: true,
			ParentPTS:    time.Duration(i) * 33 * time.Millisecond,
			Input: channels.InputHandle{
				ID:        uint64(i),
				Size:      len(norm.Original.Data),
				Ref:       norm,
				OnRelease: func() { releases.Add(1) },
			},
		}
		err := ws.Submit(sub)
		submittedVideo++
		if i == 0 {
			if err != nil {
				t.Fatalf("initial video frame submit failed: %v", err)
			}
			<-videoEntered
		} else if errors.Is(err, channels.ErrFull) {
			videoFullHits++
		} else if err != nil {
			t.Fatalf("unexpected video submit error on frame %d: %v", i, err)
		}
	}
	if videoFullHits == 0 {
		t.Fatalf("expected busy video producer to trigger ErrFull overflow discards")
	}

	// While Video remains completely blocked, push Audio, Noise, Dialogue, Routing, Captions
	// and verify all of them deliver end-to-end promptly!
	w := verify.DefaultWorkload(2)
	for i, msg := range w.Dialogue {
		if err := ws.Submit(channels.Submission{
			Frame: channels.Frame{Domain: channels.Dialogue, Seq: uint64(i), Data: []byte(msg)},
		}); err != nil {
			t.Fatalf("Dialogue submit while video busy: %v", err)
		}
	}
	for i, r := range w.Routing {
		if err := ws.Submit(channels.Submission{
			Frame: channels.Frame{Domain: channels.Routing, Seq: uint64(i), Data: r},
		}); err != nil {
			t.Fatalf("Routing submit while video busy: %v", err)
		}
	}
	for i, c := range w.Captions {
		b, _ := text.MarshalCaptionCue(c)
		if err := ws.Submit(channels.Submission{
			Frame: channels.Frame{Domain: channels.Captions, Seq: uint64(i), PTS: c.StartPTS, Data: b},
			Meta:  c.RevisionMeta(),
		}); err != nil {
			t.Fatalf("Captions submit while video busy: %v", err)
		}
	}
	for i := range 4 {
		if err := audio.SubmitHop(ws.Session(), uint64(i), w.AudioPCM[i], 0); err != nil {
			t.Fatalf("Audio/Noise submit while video busy: %v", err)
		}
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if rxCounts[channels.Dialogue].Load() == uint64(len(w.Dialogue)) &&
			rxCounts[channels.Routing].Load() == uint64(len(w.Routing)) &&
			rxCounts[channels.Captions].Load() == uint64(len(w.Captions)) &&
			rxCounts[channels.Audio].Load() == 4 &&
			rxCounts[channels.Noise].Load() == 4 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if rxCounts[channels.Dialogue].Load() != uint64(len(w.Dialogue)) ||
		rxCounts[channels.Routing].Load() != uint64(len(w.Routing)) ||
		rxCounts[channels.Captions].Load() != uint64(len(w.Captions)) ||
		rxCounts[channels.Audio].Load() != 4 ||
		rxCounts[channels.Noise].Load() != 4 {
		close(releaseVideo)
		ws.Close()
		t.Fatalf("audio/control stalled behind busy video: rx=%v", []uint64{
			rxCounts[channels.Dialogue].Load(),
			rxCounts[channels.Routing].Load(),
			rxCounts[channels.Captions].Load(),
			rxCounts[channels.Audio].Load(),
			rxCounts[channels.Noise].Load(),
		})
	}

	// Unblock video and drain cleanly.
	close(releaseVideo)
	if _, err := ws.CloseAndSeal(ctx); err != nil {
		t.Fatalf("CloseAndSeal: %v", err)
	}
	vm := ws.Metrics().Session.Sources[channels.Video]
	if vm.Discarded == 0 || vm.Bypassed == 0 || vm.Discontinuities == 0 {
		t.Fatalf("expected video discard/bypass/discontinuity counters >0, got %+v", vm)
	}
	if ws.Ledger().Len() != 0 {
		t.Fatalf("ledger leak after drain: Len=%d", ws.Ledger().Len())
	}
	if got := int(releases.Load()); got != submittedVideo {
		t.Fatalf("InputHandle.OnRelease called %d times, want %d", got, submittedVideo)
	}
}

// TestFaultPartialCorruptFramesAndSkewedClocksAVDrift verifies:
//   - Truncated YUV420p frames, odd/NaN PCM, invalid UTF-8 dialogue, and bad
//     routing JSON are cleanly rejected without mutating codec pool state or
//     leaking ledger entries.
//   - Skewed ManualClock + drifting A/V PTS timestamps preserve separate
//     monotonic ArrivalSeq vs PTS and deliver exact authenticated PTS/ParentPTS
//     in v2 wire envelopes.
func TestFaultPartialCorruptFramesAndSkewedClocksAVDrift(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	mc := channels.NewManualClock(time.Unix(1700000000, 0).UTC())
	peer, err := verify.NewEightChannelPeer(ctx, verify.PeerConfig{
		Epoch:   1,
		Disable: channels.Features{Async: true}, // serial for deterministic corruption inspection
		Clock:   mc,
	})
	if err != nil {
		t.Fatalf("NewEightChannelPeer: %v", err)
	}

	// 1. Corrupt picture frame rejected before submission.
	badPic := picture.RawFrame{
		Width:  picture.AnalyzerWidth,
		Height: picture.AnalyzerHeight,
		Color:  picture.BT709Limited(),
		Data:   make([]byte, 512), // truncated
	}
	if _, err := picture.Normalize(badPic); err == nil {
		t.Fatalf("expected picture.Normalize to reject truncated YUV420p frame")
	}

	// 2. Odd-length PCM rejected by audio.SubmitHop.
	if err := audio.SubmitHop(peer.Wire.Session(), 0, []byte{1, 2, 3}, 0); err == nil {
		t.Fatalf("expected audio.SubmitHop to reject odd-length PCM")
	}

	// 3. Submit invalid UTF-8 Dialogue, invalid JSON Routing, NaN PCM Audio,
	//    and truncated Video analyzer bytes through both direct adapters (verifying
	//    exact typed errors) and the live WireSession (verifying non-fatal analyze
	//    failure increments Failed without mutating pool Tag() or leaking Ledger).
	if _, err := peer.Dialogue.Analyze(ctx, channels.Frame{Domain: channels.Dialogue, Seq: 0, Data: []byte{0xff, 0xfe, 0x80}}); !errors.Is(err, text.ErrInvalidUTF8) {
		t.Fatalf("expected Dialogue ErrInvalidUTF8, got %v", err)
	}
	if _, err := peer.Routing.Analyze(ctx, channels.Frame{Domain: channels.Routing, Seq: 0, Data: []byte(`{"broken": `)}); !errors.Is(err, text.ErrInvalidRoutingJSON) {
		t.Fatalf("expected Routing ErrInvalidRoutingJSON, got %v", err)
	}
	nanPCM := make([]byte, audio.HopFrames*audio.StereoFrameBytes)
	binary.LittleEndian.PutUint32(nanPCM[0:4], math.Float32bits(float32(math.NaN())))
	if _, err := peer.Audio.AudioAnalyzer()(ctx, channels.Frame{Domain: channels.Audio, Seq: 0, Data: nanPCM}); !errors.Is(err, audio.ErrInvalidPCM) {
		t.Fatalf("expected Audio ErrInvalidPCM on NaN PCM, got %v", err)
	}
	if _, err := peer.Picture.VideoAnalyzer()(ctx, channels.Frame{Domain: channels.Video, Seq: 0, Data: make([]byte, 128)}); !errors.Is(err, picture.ErrCorruptFrame) {
		t.Fatalf("expected Video ErrCorruptFrame on truncated bytes, got %v", err)
	}

	tagBefore := peer.Wire.Sender().Pool().Tag()
	if err := peer.Wire.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Dialogue, Seq: 0, Data: []byte{0xff, 0xfe, 0x80}},
	}); err != nil {
		t.Fatalf("Dialogue corrupt submit unexpected transport err: %v", err)
	}
	if err := peer.Wire.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Routing, Seq: 0, Data: []byte(`{"broken": `)},
	}); err != nil {
		t.Fatalf("Routing corrupt submit unexpected transport err: %v", err)
	}
	if err := peer.Wire.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Audio, Seq: 0, Data: nanPCM},
	}); err != nil {
		t.Fatalf("Audio corrupt submit unexpected transport err: %v", err)
	}
	if err := peer.Wire.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Video, Seq: 0, Data: make([]byte, 128)},
	}); err != nil {
		t.Fatalf("Video corrupt submit unexpected transport err: %v", err)
	}
	sm := peer.Wire.Metrics().Session.Sources
	for _, dom := range []channels.Domain{channels.Dialogue, channels.Routing, channels.Audio, channels.Video} {
		if sm[dom].Failed != 1 || sm[dom].Delivered != 0 {
			t.Fatalf("corrupt %v metrics: failed=%d delivered=%d, want 1/0", dom, sm[dom].Failed, sm[dom].Delivered)
		}
	}
	if peer.Wire.Sender().Pool().Tag() != tagBefore || peer.Receiver.Receiver().Pool().Tag() != tagBefore {
		t.Fatalf("corrupt frames mutated sender/receiver codec pool state")
	}
	if peer.Wire.Ledger().Len() != 0 {
		t.Fatalf("corrupt frames leaked ledger entries: Len=%d", peer.Wire.Ledger().Len())
	}

	// 4. Skewed clocks & drifting A/V PTS timestamps (separate ArrivalSeq vs PTS).
	w := verify.DefaultWorkload(2)
	mc.Advance(250 * time.Millisecond)
	driftPTSAudio := 120 * time.Millisecond
	driftPTSVideo := 385 * time.Millisecond // +265ms A/V skew relative to audio

	if err := peer.Wire.Submit(channels.Submission{
		Frame:        channels.Frame{Domain: channels.Audio, Seq: 1, PTS: driftPTSAudio, Data: w.AudioPCM[0]},
		HasParentPTS: true,
		ParentPTS:    driftPTSAudio,
	}); err != nil {
		t.Fatalf("submit skewed audio: %v", err)
	}
	mc.Advance(15 * time.Millisecond)
	normV, err := picture.Normalize(w.Video[0])
	if err != nil {
		t.Fatalf("Normalize video: %v", err)
	}
	if err := peer.Wire.Submit(channels.Submission{
		Frame:        channels.Frame{Domain: channels.Video, Seq: 1, PTS: driftPTSVideo, Data: normV.Analyzer},
		HasParentPTS: true,
		ParentPTS:    driftPTSVideo,
		Input:        channels.InputHandle{ID: 1, Size: len(normV.Original.Data), Ref: normV},
	}); err != nil {
		t.Fatalf("submit skewed video: %v", err)
	}
	// Earlier PTS arriving later (non-monotonic PTS vs strictly monotonic ArrivalSeq).
	mc.Advance(10 * time.Millisecond)
	earlierPTS := 90 * time.Millisecond
	if err := peer.Wire.Submit(channels.Submission{
		Frame:        channels.Frame{Domain: channels.Audio, Seq: 2, PTS: earlierPTS, Data: w.AudioPCM[1]},
		HasParentPTS: true,
		ParentPTS:    earlierPTS,
	}); err != nil {
		t.Fatalf("submit out-of-PTS-order audio: %v", err)
	}

	if _, err := peer.Wire.CloseAndSeal(ctx); err != nil {
		t.Fatalf("CloseAndSeal: %v", err)
	}
	gotA0, okA0 := peer.ParentPTSFor(channels.Audio, 0)
	gotA1, okA1 := peer.ParentPTSFor(channels.Audio, 1)
	gotV0, okV0 := peer.ParentPTSFor(channels.Video, 0)
	if !okA0 || !okA1 || !okV0 {
		t.Fatalf("missing authenticated ParentPTS on receiver: ok=%v,%v,%v", okA0, okA1, okV0)
	}
	if gotA0 != driftPTSAudio || gotV0 != driftPTSVideo || gotA1 != earlierPTS {
		t.Fatalf("skewed PTS mismatch: got audio0=%v video0=%v audio1=%v", gotA0, gotV0, gotA1)
	}
	if peer.Wire.Ledger().Len() != 0 {
		t.Fatalf("ledger non-empty after drain: %d", peer.Wire.Ledger().Len())
	}
}

// TestFaultLateAndStaleCaptions verifies stale caption rejection, post-finality
// mutation blocking, and reliable caption seq retention under backpressure.
func TestFaultLateAndStaleCaptions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	mc := channels.NewManualClock(time.Unix(1700000000, 0).UTC())
	peer, err := verify.NewEightChannelPeer(ctx, verify.PeerConfig{
		Epoch:   1,
		Disable: channels.Features{Async: true},
		Clock:   mc,
	})
	if err != nil {
		t.Fatalf("NewEightChannelPeer: %v", err)
	}

	cue1 := text.CaptionCue{CueID: "c-live", StartPTS: 0, EndPTS: 200 * time.Millisecond, Revision: 1, Final: false, Text: "draft one"}
	cue2 := text.CaptionCue{CueID: "c-live", StartPTS: 0, EndPTS: 200 * time.Millisecond, Revision: 2, Final: true, Text: "final text"}
	staleCue := text.CaptionCue{CueID: "c-live", StartPTS: 0, EndPTS: 200 * time.Millisecond, Revision: 1, Final: false, Text: "stale overwrite"}
	postFinal := text.CaptionCue{CueID: "c-live", StartPTS: 0, EndPTS: 200 * time.Millisecond, Revision: 3, Final: true, Text: "post final edit"}

	raw1, _ := text.MarshalCaptionCue(cue1)
	raw2, _ := text.MarshalCaptionCue(cue2)
	rawStale, _ := text.MarshalCaptionCue(staleCue)
	rawPost, _ := text.MarshalCaptionCue(postFinal)

	// Deliver rev 1 and rev 2 (final) cleanly.
	if err := peer.Wire.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Captions, Seq: 0, PTS: cue1.StartPTS, Data: raw1},
		Meta:  cue1.RevisionMeta(),
	}); err != nil {
		t.Fatalf("submit rev 1: %v", err)
	}
	if err := peer.Wire.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Captions, Seq: 1, PTS: cue2.StartPTS, Data: raw2},
		Meta:  cue2.RevisionMeta(),
	}); err != nil {
		t.Fatalf("submit rev 2 (final): %v", err)
	}

	// Stale revision and post-finality mutation must be rejected by adapter
	// and recorded as non-delivered failures in Session without emitting wire packets.
	if _, err := peer.Captions.Analyze(ctx, channels.Frame{Domain: channels.Captions, Seq: 99, Data: rawStale}); !errors.Is(err, text.ErrStaleRevision) && !errors.Is(err, text.ErrCaptionFinalized) {
		t.Fatalf("expected adapter stale/finalized error on stale cue, got %v", err)
	}
	if _, err := peer.Captions.Analyze(ctx, channels.Frame{Domain: channels.Captions, Seq: 100, Data: rawPost}); !errors.Is(err, text.ErrCaptionFinalized) {
		t.Fatalf("expected adapter ErrCaptionFinalized on post-final mutation, got %v", err)
	}
	if err := peer.Wire.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Captions, Seq: 2, PTS: staleCue.StartPTS, Data: rawStale},
		Meta:  staleCue.RevisionMeta(),
	}); err != nil {
		t.Fatalf("submit stale cue unexpected transport err: %v", err)
	}
	if err := peer.Wire.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Captions, Seq: 3, PTS: postFinal.StartPTS, Data: rawPost},
		Meta:  postFinal.RevisionMeta(),
	}); err != nil {
		t.Fatalf("submit post-final cue unexpected transport err: %v", err)
	}

	// Late-deadline caption on a separate cue records DeadlineMisses without corrupting finalized cue state.
	mc.Advance(5 * time.Second)
	lateCue := text.CaptionCue{CueID: "c-late", StartPTS: 500 * time.Millisecond, EndPTS: 700 * time.Millisecond, Revision: 1, Final: false, Text: "late draft"}
	rawLate, _ := text.MarshalCaptionCue(lateCue)
	if err := peer.Wire.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Captions, Seq: 4, PTS: lateCue.StartPTS, Deadline: mc.Now().Add(-time.Second), Data: rawLate},
		Meta:  lateCue.RevisionMeta(),
	}); err != nil {
		t.Fatalf("submit late cue unexpected transport err: %v", err)
	}

	capM := peer.Wire.Metrics().Session.Sources[channels.Captions]
	if capM.Delivered != 2 || capM.Failed != 3 || capM.DeadlineMisses != 1 {
		t.Fatalf("captions metrics: delivered=%d failed=%d deadline_misses=%d, want 2/3/1", capM.Delivered, capM.Failed, capM.DeadlineMisses)
	}

	if _, err := peer.Wire.CloseAndSeal(ctx); err != nil {
		t.Fatalf("CloseAndSeal: %v", err)
	}
	ids0, ok0 := peer.DecodedWindow(channels.Captions, 0)
	ids1, ok1 := peer.DecodedWindow(channels.Captions, 1)
	if !ok0 || !ok1 {
		t.Fatalf("missing valid caption windows on receiver")
	}
	if _, err := peer.RxCaps.AcceptWindow(ids0); err != nil {
		t.Fatalf("RxCaps accept rev1: %v", err)
	}
	finalGot, err := peer.RxCaps.AcceptWindow(ids1)
	if err != nil || !finalGot.Final || finalGot.Text != cue2.Text {
		t.Fatalf("RxCaps accept rev2: got=%+v err=%v", finalGot, err)
	}
	// Receiver tracker also blocks stale replay independently.
	if _, err := peer.RxCaps.AcceptWindow(ids0); !errors.Is(err, text.ErrCaptionFinalized) {
		t.Fatalf("expected Receiver CaptionTracker ErrCaptionFinalized, got %v", err)
	}
}

// TestFaultPacketLossRetransmitDuplicatesAndBadSeals verifies:
//   - Dropped packets trigger ErrOutOfOrderPacket without mutating Receiver pool.
//   - Duplicate packets trigger ErrDuplicatePacket without mutating Receiver pool.
//   - Retransmit recovers all windows and restores identical pool Tag().
//   - Forged-signature seal is rejected without retiring healthy epoch.
//   - Authentic-author damaged/tampered seal returns ErrDamagedTranscript, retires
//     receiver epoch (ErrEpochRetired thereafter), and recovers cleanly on Epoch 2.
func TestFaultPacketLossRetransmitDuplicatesAndBadSeals(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	author, _ := nex.NewIdentity()
	pub, _ := author.Public()
	rogue, _ := nex.NewIdentity()

	prod := channels.Production()
	params1 := channels.HandshakeParamsFor(prod, prod.Target, 1)
	agreed1, err := codec.Negotiate(params1, params1)
	if err != nil {
		t.Fatalf("Negotiate: %v", err)
	}
	wr, err := channels.NewWireReceiver(pub, agreed1)
	if err != nil {
		t.Fatalf("NewWireReceiver: %v", err)
	}

	dlg, _ := text.NewDialogueAdapter(text.NewByteCodec())
	analyzers := noopAnalyzers(dlg)

	var mu sync.Mutex
	var wireFrames [][]byte
	ws, err := channels.StartWireSession(ctx, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1, Disable: channels.Features{Async: true}},
		Author:  author,
		Agreed:  agreed1,
		OnWire: func(_ context.Context, raw []byte, _ channels.WireEmit) error {
			mu.Lock()
			wireFrames = append(wireFrames, slices.Clone(raw))
			mu.Unlock()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("StartWireSession: %v", err)
	}

	for i := range 4 {
		if err := ws.Submit(channels.Submission{
			Frame: channels.Frame{
				Domain: channels.Dialogue,
				Seq:    uint64(i),
				Data:   []byte(fmt.Sprintf("packet loss recovery turn %d — alpha beta gamma", i)),
			},
		}); err != nil {
			t.Fatalf("Submit %d: %v", i, err)
		}
	}
	if len(wireFrames) < 4 {
		t.Fatalf("expected >=4 wire frames, got %d", len(wireFrames))
	}

	// Deliver frame 0 cleanly.
	if _, err := wr.Receive(wireFrames[0]); err != nil {
		t.Fatalf("Receive frame 0: %v", err)
	}
	tagAfter0 := wr.Receiver().Pool().Tag()

	// Duplicate frame 0 -> ErrDuplicatePacket, zero pool mutation.
	if _, err := wr.Receive(wireFrames[0]); !errors.Is(err, codec.ErrDuplicatePacket) {
		t.Fatalf("expected ErrDuplicatePacket on replay, got %v", err)
	}
	if wr.Receiver().Pool().Tag() != tagAfter0 {
		t.Fatalf("duplicate packet mutated Receiver pool Tag")
	}

	// Drop frame 1 and deliver frame 2 -> ErrOutOfOrderPacket, zero pool mutation.
	if _, err := wr.Receive(wireFrames[2]); !errors.Is(err, codec.ErrOutOfOrderPacket) {
		t.Fatalf("expected ErrOutOfOrderPacket on skipped frame, got %v", err)
	}
	if wr.Receiver().Pool().Tag() != tagAfter0 {
		t.Fatalf("out-of-order packet mutated Receiver pool Tag")
	}

	// Forged-signature seal (wrong author) -> rejected WITHOUT retiring healthy epoch!
	rogueSender, err := codec.NewSender(rogue, agreed1, nil)
	if err != nil {
		t.Fatalf("NewSender(rogue): %v", err)
	}
	rogueRes, err := rogueSender.SendWindow(codec.SendRequest{
		Domain: uint8(channels.Dialogue),
		IDs:    []uint32{65, 66, 67, 68, 69, 70, 71, 72},
	})
	if err != nil {
		t.Fatalf("rogue SendWindow: %v", err)
	}
	_ = rogueRes
	forgedSeal, err := rogueSender.FlushSeal()
	if err != nil {
		t.Fatalf("rogue FlushSeal: %v", err)
	}
	if _, err := wr.Receive(forgedSeal); err == nil {
		t.Fatalf("expected forged-author seal to fail")
	}
	if wr.Retired() {
		t.Fatalf("forged third-party seal must NOT retire a healthy epoch")
	}

	// Retransmit missing packets from seq 1 -> recovers cleanly and matches Tag()!
	retrans, err := ws.Retransmit(1)
	if err != nil || len(retrans) < 3 {
		t.Fatalf("Retransmit(1): len=%d err=%v", len(retrans), err)
	}
	for idx, pkt := range retrans {
		if _, err := wr.Receive(pkt); err != nil {
			t.Fatalf("Receive retransmitted packet %d: %v", idx, err)
		}
	}
	if ws.Sender().Pool().Tag() != wr.Receiver().Pool().Tag() {
		t.Fatalf("retransmit recovery Tag mismatch: tx=%x rx=%x", ws.Sender().Pool().Tag(), wr.Receiver().Pool().Tag())
	}

	// Now inject an authentic-author damaged seal (signed by real author over wrong
	// transcript): must return ErrDamagedTranscript and retire Epoch 1!
	badAuthorSender, err := codec.NewSender(author, agreed1, nil)
	if err != nil {
		t.Fatalf("NewSender(badAuthorSender): %v", err)
	}
	if _, err := badAuthorSender.SendWindow(codec.SendRequest{
		Domain: uint8(channels.Dialogue),
		IDs:    []uint32{90, 91, 92, 93, 94, 95, 96, 97},
	}); err != nil {
		t.Fatalf("badAuthorSender SendWindow: %v", err)
	}
	damagedSeal, err := badAuthorSender.FlushSeal()
	if err != nil {
		t.Fatalf("badAuthorSender FlushSeal: %v", err)
	}
	if _, err := wr.Receive(damagedSeal); !errors.Is(err, codec.ErrDamagedTranscript) {
		t.Fatalf("expected ErrDamagedTranscript on authentic-author mismatched seal, got %v", err)
	}
	if !wr.Retired() {
		t.Fatalf("expected Receiver epoch 1 to retire after damaged seal")
	}
	// Further packets on retired epoch must fail with ErrEpochRetired.
	if _, err := wr.Receive(wireFrames[0]); !errors.Is(err, codec.ErrEpochRetired) {
		t.Fatalf("expected ErrEpochRetired on retired Receiver, got %v", err)
	}

	// Recover cleanly by rotating both sides onto fresh Epoch 2!
	rot, err := ws.RotateEpoch(ctx, ws.NextHandshakeParams(), analyzers)
	if err != nil {
		t.Fatalf("RotateEpoch to Epoch 2: %v", err)
	}
	defer rot.Next.Close()
	if err := wr.RotateEpoch(rot.Agreed); err != nil {
		t.Fatalf("WireReceiver.RotateEpoch after retirement: %v", err)
	}
	if wr.Retired() || wr.Epoch() != 2 {
		t.Fatalf("expected recovered active Epoch 2, retired=%v epoch=%d", wr.Retired(), wr.Epoch())
	}

	// Verify fresh Epoch 2 transfers and seals cleanly.
	mu.Lock()
	wireFrames = nil
	mu.Unlock()
	if err := rot.Next.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Dialogue, Seq: 0, Data: []byte("recovered epoch 2 message")},
	}); err != nil {
		t.Fatalf("Epoch 2 Submit: %v", err)
	}
	seal2, err := rot.Next.CloseAndSeal(ctx)
	if err != nil {
		t.Fatalf("Epoch 2 CloseAndSeal: %v", err)
	}
	mu.Lock()
	frames2 := slices.Clone(wireFrames)
	mu.Unlock()
	for _, raw := range frames2 {
		if _, err := wr.Receive(raw); err != nil {
			t.Fatalf("Epoch 2 Receive: %v", err)
		}
	}
	if len(seal2) > 0 && (len(frames2) == 0 || !bytes.Equal(frames2[len(frames2)-1], seal2)) {
		if _, err := wr.Receive(seal2); err != nil {
			t.Fatalf("Epoch 2 Receive seal: %v", err)
		}
	}
	if rot.Next.Sender().Pool().Tag() != wr.Receiver().Pool().Tag() {
		t.Fatalf("Epoch 2 recovered Tag mismatch")
	}
}

// TestFaultMismatchedDictionaryPins verifies strict pin-mismatch refusal at
// both text.PinnedDictionary/MatchCodecs and codec.Negotiate handshake layers.
func TestFaultMismatchedDictionaryPins(t *testing.T) {
	entriesA := text.ByteBaseEntries()
	pinA, err := text.ComputeDictionaryPin("dict-v1", entriesA)
	if err != nil {
		t.Fatalf("ComputeDictionaryPin A: %v", err)
	}
	dictA, err := text.NewPinnedDictionary("dict-v1", entriesA, pinA)
	if err != nil {
		t.Fatalf("NewPinnedDictionary A: %v", err)
	}
	if _, err := text.NewPinnedDictionary("dict-v1", entriesA, strings.Repeat("0", 64)); !errors.Is(err, text.ErrPinMismatch) {
		t.Fatalf("expected ErrPinMismatch on bad expected pin, got %v", err)
	}

	entriesB := append(text.ByteBaseEntries(), text.DictionaryEntry{ID: 300, Bytes: []byte("cogitamus")})
	pinB, err := text.ComputeDictionaryPin("dict-v2", entriesB)
	if err != nil {
		t.Fatalf("ComputeDictionaryPin B: %v", err)
	}
	dictB, err := text.NewPinnedDictionary("dict-v2", entriesB, pinB)
	if err != nil {
		t.Fatalf("NewPinnedDictionary B: %v", err)
	}
	if err := text.MatchCodecs(dictA, dictB); !errors.Is(err, text.ErrPinMismatch) {
		t.Fatalf("expected MatchCodecs ErrPinMismatch, got %v", err)
	}

	// Codec handshake rejects mismatched TokenizerSHA256, forged LessonSHA256, and mismatched LessonTokens/LessonSHA256.
	local := codec.DefaultHandshakeParams()
	remoteTok := local
	remoteTok.TokenizerSHA256 = pinB
	if _, err := codec.Negotiate(local, remoteTok); !errors.Is(err, codec.ErrHandshakeMismatch) {
		t.Fatalf("expected ErrHandshakeMismatch on tokenizer pin mismatch, got %v", err)
	}
	remoteForgedLesson := local
	remoteForgedLesson.LessonSHA256 = pinA
	if _, err := codec.Negotiate(local, remoteForgedLesson); !errors.Is(err, codec.ErrHandshakeInvalid) {
		t.Fatalf("expected ErrHandshakeInvalid on unmatching lesson pin/tokens, got %v", err)
	}
	altLesson := base.Model{Contrast: 0.42, Persistence: 0.85}.Tokens()
	remoteLesson := local
	remoteLesson.LessonTokens = altLesson
	remoteLesson.LessonSHA256 = codec.ComputeLessonSHA256(altLesson)
	if _, err := codec.Negotiate(local, remoteLesson); !errors.Is(err, codec.ErrHandshakeMismatch) {
		t.Fatalf("expected ErrHandshakeMismatch on lesson pin mismatch, got %v", err)
	}
}

// TestFaultLiveTogglesEpochWireSwitchesAndSerialRollback verifies:
//   - Live media toggles (Restore / Enhance) apply immediately within the active
//     epoch and bypass to exact original media when disabled.
//   - Wire toggles (Profile 4 -> 5 -> 1 -> 0) and Async=false serial rollback
//     enforce epoch-boundary sealing (rejecting unsealed rotation with
//     ErrUnsealedEpoch) and leave zero pool memory on Profiles 1 and 0.
func TestFaultLiveTogglesEpochWireSwitchesAndSerialRollback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	peer, err := verify.NewEightChannelPeer(ctx, verify.PeerConfig{Epoch: 1})
	if err != nil {
		t.Fatalf("NewEightChannelPeer: %v", err)
	}

	// 1. Live media toggles mid-epoch without rotating epoch.
	w := verify.DefaultWorkload(2)
	if err := audio.SubmitHop(peer.Wire.Session(), 0, w.AudioPCM[0], 0); err != nil {
		t.Fatalf("initial audio hop: %v", err)
	}
	if err := picture.SubmitVideoFrame(peer.Wire.Session(), 0, w.Video[0], 0); err != nil {
		t.Fatalf("initial video frame: %v", err)
	}
	// Toggle both Restore & Enhance OFF live.
	peer.Wire.SetAudioRestoration(false)
	peer.Wire.SetVideoEnhancement(false)
	if eff := peer.Wire.EffectiveSettings(); eff.Effective.Restore || eff.Effective.Enhance {
		t.Fatalf("live media toggles did not turn off Restore/Enhance: %+v", eff.Effective)
	}
	if peer.Wire.Epoch() != 1 {
		t.Fatalf("live media toggle unexpectedly rotated epoch to %d", peer.Wire.Epoch())
	}

	// Submit audio & video with live off-switches; verify exact bypass on adapters.
	if err := audio.SubmitHop(peer.Wire.Session(), 1, w.AudioPCM[1], 0); err != nil {
		t.Fatalf("bypassed audio hop: %v", err)
	}
	if err := picture.SubmitVideoFrame(peer.Wire.Session(), 1, w.Video[1], 0); err != nil {
		t.Fatalf("bypassed video frame: %v", err)
	}
	// Wait briefly until both hops/frames commit so LastAudio/LastVideo reflect live toggle.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		aObs, okA := peer.Audio.LastAudio()
		vObs, okV := peer.Picture.LastVideo()
		if okA && aObs.Seq == 1 && okV && vObs.Seq == 1 {
			if !aObs.RestoreStats.Bypassed {
				t.Fatalf("expected live Audio off-switch to bypass restoration")
			}
			if !vObs.EnhanceStats.Bypassed {
				t.Fatalf("expected live Video off-switch to bypass enhancement")
			}
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Toggle back ON live.
	peer.Wire.SetAudioRestoration(true)
	peer.Wire.SetVideoEnhancement(true)
	if eff := peer.Wire.EffectiveSettings(); !eff.Effective.Restore || !eff.Effective.Enhance {
		t.Fatalf("live media toggles did not re-enable Restore/Enhance: %+v", eff.Effective)
	}

	// 2. Receiver must refuse clean epoch rotation while provisional packets are unsealed!
	if peer.Receiver.Receiver().ProvisionalCount() > 0 {
		dummyParams := channels.HandshakeParamsFor(channels.Production(), channels.Production().Target, 2)
		dummyAgreed, _ := codec.Negotiate(dummyParams, dummyParams)
		if err := peer.Receiver.RotateEpoch(dummyAgreed); !errors.Is(err, channels.ErrUnsealedEpoch) {
			t.Fatalf("expected ErrUnsealedEpoch before final seal, got %v", err)
		}
	}

	// 3. Epoch-boundary wire switches: Profile 4 -> 5 (Shared off) -> 1 (Living off + Async=false serial) -> 0 (Packing off).
	type step struct {
		disable     channels.Features
		wantProfile uint8
		wantAsync   bool
		wantZeroMem bool
	}
	steps := []step{
		{disable: channels.Features{Shared: true}, wantProfile: codec.ProfileEqualGated, wantAsync: true, wantZeroMem: false},
		{disable: channels.Features{Living: true, Async: true}, wantProfile: codec.ProfilePacked, wantAsync: false, wantZeroMem: true},
		{disable: channels.Features{Packing: true, Async: true}, wantProfile: codec.ProfileFixed, wantAsync: false, wantZeroMem: true},
	}

	dlg, _ := text.NewDialogueAdapter(text.NewByteCodec())
	simpleAnalyzers := noopAnalyzers(dlg)

	curWire := peer.Wire
	for idx, st := range steps {
		res := curWire.Disable(st.disable)
		if !res.RequiresNewEpoch {
			t.Fatalf("step %d: expected RequiresNewEpoch=true for %+v", idx, st.disable)
		}
		rot, err := curWire.RotateEpoch(ctx, curWire.NextHandshakeParams(), simpleAnalyzers)
		if err != nil {
			t.Fatalf("step %d RotateEpoch: %v", idx, err)
		}
		if err := peer.Receiver.RotateEpoch(rot.Agreed); err != nil {
			rot.Next.Close()
			t.Fatalf("step %d Receiver.RotateEpoch: %v", idx, err)
		}
		curWire = rot.Next
		if curWire.Agreed().Params.Profile != st.wantProfile {
			curWire.Close()
			t.Fatalf("step %d profile=%d, want %d", idx, curWire.Agreed().Params.Profile, st.wantProfile)
		}
		if curWire.EffectiveSettings().Effective.Async != st.wantAsync {
			curWire.Close()
			t.Fatalf("step %d async=%v, want %v", idx, curWire.EffectiveSettings().Effective.Async, st.wantAsync)
		}
		mem := curWire.Sender().Pool().MemoryBytes()
		if st.wantZeroMem && mem != 0 {
			curWire.Close()
			t.Fatalf("step %d expected 0 pool memory, got %d", idx, mem)
		}
		if !st.wantZeroMem && mem <= 0 {
			curWire.Close()
			t.Fatalf("step %d expected >0 pool memory, got %d", idx, mem)
		}
		if err := curWire.Submit(channels.Submission{
			Frame: channels.Frame{Domain: channels.Dialogue, Seq: 0, Data: []byte(fmt.Sprintf("epoch %d profile %d check", curWire.Epoch(), st.wantProfile))},
		}); err != nil {
			curWire.Close()
			t.Fatalf("step %d Submit: %v", idx, err)
		}
	}
	if _, err := curWire.CloseAndSeal(ctx); err != nil {
		t.Fatalf("final CloseAndSeal: %v", err)
	}
	if curWire.Ledger().Len() != 0 {
		t.Fatalf("final ledger leak: Len=%d", curWire.Ledger().Len())
	}
}

type failingDurableQueue struct {
	err error
}

func (f failingDurableQueue) EnqueueBatch([]codec.RetransmitRecord) error { return f.err }
func (f failingDurableQueue) MarkSealed(uint64, uint64) error             { return f.err }
func (f failingDurableQueue) Get(uint64) ([]byte, bool)                   { return nil, false }
func (f failingDurableQueue) Since(uint64) ([][]byte, error)              { return nil, f.err }
func (f failingDurableQueue) ResetEpoch(uint64) error                     { return f.err }

// TestFaultCancellationAndSlowCommitAbortNoLeaks verifies bounded abort, zero
// Ledger leaks, single-shot InputHandle release, and safe epoch retirement under:
//   - slow commit + parent context cancellation, and
//   - fatal DurableQueue commit failure.
func TestFaultCancellationAndSlowCommitAbortNoLeaks(t *testing.T) {
	// Case A: slow OnWire commit interrupted by parent context cancel.
	ctxA, cancelA := context.WithCancel(context.Background())
	authorA, _ := nex.NewIdentity()
	prod := channels.Production()
	params := channels.HandshakeParamsFor(prod, prod.Target, 1)
	agreed, _ := codec.Negotiate(params, params)
	dlg, _ := text.NewDialogueAdapter(text.NewByteCodec())
	analyzers := noopAnalyzers(dlg)

	commitStarted := make(chan struct{}, 1)
	wsA, err := channels.StartWireSession(ctxA, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  authorA,
		Agreed:  agreed,
		OnWire: func(wctx context.Context, _ []byte, _ channels.WireEmit) error {
			select {
			case commitStarted <- struct{}{}:
			default:
			}
			<-wctx.Done()
			return wctx.Err()
		},
	})
	if err != nil {
		t.Fatalf("Case A StartWireSession: %v", err)
	}
	var relA atomic.Int64
	if err := wsA.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Dialogue, Seq: 0, Data: []byte("cancel during slow commit")},
		Input: channels.InputHandle{ID: 1, OnRelease: func() { relA.Add(1) }},
	}); err != nil {
		t.Fatalf("Case A Submit: %v", err)
	}
	<-commitStarted
	cancelA()

	waitDone := make(chan error, 1)
	go func() { waitDone <- wsA.Wait() }()
	select {
	case <-waitDone:
	case <-time.After(3 * time.Second):
		t.Fatalf("Case A: WireSession failed to abort promptly after cancel")
	}
	if wsA.Ledger().Len() != 0 {
		t.Fatalf("Case A: ledger leaked %d entries on cancel", wsA.Ledger().Len())
	}
	if relA.Load() != 1 {
		t.Fatalf("Case A: InputHandle.OnRelease count=%d, want 1", relA.Load())
	}

	// Case B: fatal DurableQueue failure retires Sender before mutating Pool.
	ctxB, cancelB := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelB()
	authorB, _ := nex.NewIdentity()
	wsB, err := channels.StartWireSession(ctxB, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1, Disable: channels.Features{Async: true}},
		Author:  authorB,
		Agreed:  agreed,
		Queue:   failingDurableQueue{err: errors.New("simulated disk full")},
	})
	if err != nil {
		t.Fatalf("Case B StartWireSession: %v", err)
	}
	tagBefore := wsB.Sender().Pool().Tag()
	var relB atomic.Int64
	err = wsB.Submit(channels.Submission{
		Frame: channels.Frame{Domain: channels.Dialogue, Seq: 0, Data: []byte("must fail on durable queue")},
		Input: channels.InputHandle{ID: 2, OnRelease: func() { relB.Add(1) }},
	})
	if !errors.Is(err, codec.ErrDurableQueue) {
		t.Fatalf("Case B: expected ErrDurableQueue, got %v", err)
	}
	_ = wsB.Wait()
	if !wsB.Sender().Retired() {
		t.Fatalf("Case B: expected Sender retired after durable queue failure")
	}
	if wsB.Sender().Pool().Tag() != tagBefore {
		t.Fatalf("Case B: local Pool mutated despite durable queue failure")
	}
	if wsB.Ledger().Len() != 0 {
		t.Fatalf("Case B: ledger leak Len=%d", wsB.Ledger().Len())
	}
	if relB.Load() != 1 {
		t.Fatalf("Case B: InputHandle.OnRelease count=%d, want 1", relB.Load())
	}
}

// TestBackwardCompatibilityV1LegacySchedulerAndCLI verifies v1 10-byte envelope
// compatibility, legacy channels.Start scheduler, legacy picture.New/Filter.Apply,
// and legacy spectral.Analyze remain 100% compatible.
func TestBackwardCompatibilityV1LegacySchedulerAndCLI(t *testing.T) {
	// 1. v1 10-byte envelope framing compatibility.
	ids := []uint32{10, 20, 30, 40, 50, 60, 70, 80}
	h1 := codec.Header{
		Version:   codec.EnvelopeVersion1,
		Domain:    uint8(channels.Dialogue),
		Profile:   codec.ProfilePacked,
		Flags:     0,
		StreamSeq: 7,
	}
	if h1.HeaderBytes() != codec.HeaderSizeV1 {
		t.Fatalf("v1 HeaderBytes=%d, want %d", h1.HeaderBytes(), codec.HeaderSizeV1)
	}
	raw, err := codec.PackEnvelope(h1, ids, 0)
	if err != nil {
		t.Fatalf("PackEnvelope v1: %v", err)
	}
	env, err := codec.UnpackEnvelope(raw)
	if err != nil {
		t.Fatalf("UnpackEnvelope v1: %v", err)
	}
	if env.Header.Version != codec.EnvelopeVersion1 || !slices.Equal(env.IDs, ids) {
		t.Fatalf("v1 round-trip mismatch: header=%+v ids=%v", env.Header, env.IDs)
	}

	// 2. Legacy channels.Start scheduler across all 8 domains.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var analyzers [channels.Count]channels.Analyze
	for d := range channels.Count {
		dom := d
		analyzers[dom] = func(_ context.Context, f channels.Frame) ([]uint32, error) {
			return []uint32{uint32(dom), uint32(f.Seq)}, nil
		}
	}
	var committed [channels.Count]uint64
	sched, err := channels.Start(ctx, analyzers, func(_ context.Context, r channels.Result) error {
		committed[r.Domain]++
		return nil
	})
	if err != nil {
		t.Fatalf("legacy channels.Start: %v", err)
	}
	for d := range channels.Count {
		if err := sched.Submit(channels.Frame{Domain: d, Seq: 0, Data: []byte("compat")}); err != nil {
			t.Fatalf("legacy Submit(%v): %v", d, err)
		}
	}
	sched.Close()
	if err := sched.Wait(); err != nil {
		t.Fatalf("legacy Wait: %v", err)
	}
	for d := range channels.Count {
		if committed[d] != 1 {
			t.Fatalf("legacy scheduler domain %v committed=%d, want 1", d, committed[d])
		}
	}

	// 3. Legacy picture.New + Filter.Apply compatibility.
	legacyFilter, err := picture.New(picture.DefaultModel())
	if err != nil {
		t.Fatalf("legacy picture.New: %v", err)
	}
	srcFrame := verify.SyntheticPictureFrame(picture.AnalyzerWidth, picture.AnalyzerHeight, picture.BT709Limited(), 0, 120)
	dst := make([]byte, len(srcFrame.Data))
	words, err := legacyFilter.Apply(srcFrame.Data, dst)
	if err != nil {
		t.Fatalf("legacy Filter.Apply: %v", err)
	}
	if len(words) != picture.Tiles {
		t.Fatalf("legacy Filter.Apply words=%d, want %d", len(words), picture.Tiles)
	}

	// 4. Legacy spectral.Analyze compatibility.
	w := verify.DefaultWorkload(1)
	var pcmBuf bytes.Buffer
	for _, hop := range w.AudioPCM {
		pcmBuf.Write(hop)
	}
	var specHops int
	if err := spectral.Analyze(&pcmBuf, func(_ uint64, _ million.Word) error {
		specHops++
		return nil
	}); err != nil {
		t.Fatalf("legacy spectral.Analyze: %v", err)
	}
	if specHops == 0 {
		t.Fatalf("legacy spectral.Analyze produced 0 hops")
	}
}

// TestMatchedProfiles0145AndDynamicRedistribution proves:
//   - Matched execution of Profiles 0, 1, 4, and 5 on identical inputs reconstructs
//     100% exact windows with Profile 0/1 using 0 pool memory, Profile 5 staying
//     capped <= 25,000 per domain, and Profile 1/4/5 saving signed bytes vs Profile 0.
//   - Under a heavy workload shift (Phase 1 heavy Video -> Phase 2 heavy Dialogue),
//     Profile 4 dynamically borrows >25,000 slots for Video and then evicts/redistributes
//     capacity toward Dialogue (updating adaptive Base minds) while Profile 5 stays
//     strictly partitioned <= 25,000 per domain, with 100% exact Receiver decoding.
func TestMatchedProfiles0145AndDynamicRedistribution(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	// Part A: Matched 8-channel profile comparison across 0, 1, 4, 5.
	w := verify.DefaultWorkload(3)
	reports, err := verify.RunProfileComparison(ctx, w)
	if err != nil {
		t.Fatalf("RunProfileComparison: %v", err)
	}
	if len(reports) != 4 {
		t.Fatalf("got %d profile reports, want 4", len(reports))
	}
	wantOrder := []uint8{codec.ProfileFixed, codec.ProfilePacked, codec.ProfileSharedGated, codec.ProfileEqualGated}
	for i, r := range reports {
		if r.Profile != wantOrder[i] {
			t.Fatalf("report[%d] profile=%d, want %d", i, r.Profile, wantOrder[i])
		}
		if r.ExactIDMatches != r.Windows || r.MissingCount != 0 || r.DuplicateCount != 0 || !r.TagMatched {
			t.Fatalf("profile %d integrity failed: exact=%d/%d missing=%d dup=%d tag=%v",
				r.Profile, r.ExactIDMatches, r.Windows, r.MissingCount, r.DuplicateCount, r.TagMatched)
		}
		if r.LedgerActiveAfter != 0 {
			t.Fatalf("profile %d ledger leak=%d", r.Profile, r.LedgerActiveAfter)
		}
		switch r.Profile {
		case codec.ProfileFixed, codec.ProfilePacked:
			if r.PoolMemoryBytes != 0 {
				t.Fatalf("profile %d expected 0 pool memory, got %d", r.Profile, r.PoolMemoryBytes)
			}
		case codec.ProfileEqualGated:
			for d := range channels.Count {
				if r.ByDomain[d].PoolPeak > codec.PoolSlots/codec.DomainCount {
					t.Fatalf("profile 5 domain %v exceeded equal partition cap: %d", d, r.ByDomain[d].PoolPeak)
				}
			}
		}
		if r.Profile != codec.ProfileFixed && r.SignedBytes >= r.FixedBaselineBytes {
			t.Fatalf("profile %d signed bytes (%d) did not improve on fixed baseline (%d)",
				r.Profile, r.SignedBytes, r.FixedBaselineBytes)
		}
	}

	// Part B: Dynamic capacity redistribution under workload shift (Profile 4 vs Profile 5).
	makeWindow := func(seed uint32, length int) []uint32 {
		out := make([]uint32, length)
		for i := range length {
			out[i] = 1000 + ((seed*131 + uint32(i)*17 + uint32(i*i)*7) % 700000)
		}
		return out
	}

	runPhase := func(tx, rx *codec.Pool, domain uint8, baseSeed uint32, windows int) error {
		for i := range windows {
			plain := makeWindow(baseSeed+uint32(i), 128)
			// Offer each window twice so phrases clear the repeat gate and demonstrate reuse.
			for range 2 {
				offer, err := tx.Offer(domain, plain, 0)
				if err != nil {
					return err
				}
				if err := tx.CommitWindow(domain, offer.WireIDs, plain, offer.Phrases); err != nil {
					return err
				}
				got, err := rx.Accept(domain, offer.WireIDs, offer.Phrases)
				if err != nil {
					return err
				}
				if !slices.Equal(got, plain) {
					return fmt.Errorf("redistribution decode mismatch domain=%d win=%d", domain, i)
				}
			}
		}
		return nil
	}

	tx4, _ := codec.NewPool(codec.ProfileSharedGated)
	rx4, _ := codec.NewPool(codec.ProfileSharedGated)
	tx5, _ := codec.NewPool(codec.ProfileEqualGated)
	rx5, _ := codec.NewPool(codec.ProfileEqualGated)

	// Phase 1: Heavy Video burst (>25,000 repeating n-grams).
	if err := runPhase(tx4, rx4, uint8(channels.Video), 1, 90); err != nil {
		t.Fatalf("Profile 4 Phase 1: %v", err)
	}
	if err := runPhase(tx5, rx5, uint8(channels.Video), 1, 90); err != nil {
		t.Fatalf("Profile 5 Phase 1: %v", err)
	}
	v4Phase1, _ := tx4.DomainStats(uint8(channels.Video))
	v5Phase1, _ := tx5.DomainStats(uint8(channels.Video))
	equalCap := uint64(codec.PoolSlots / codec.DomainCount)
	if v4Phase1.Occupied <= equalCap {
		t.Fatalf("Profile 4 Video did not borrow beyond equal share: occupied=%d <= %d", v4Phase1.Occupied, equalCap)
	}
	if v5Phase1.Occupied > equalCap || v5Phase1.Peak > equalCap {
		t.Fatalf("Profile 5 Video exceeded equal partition cap: occupied=%d peak=%d cap=%d", v5Phase1.Occupied, v5Phase1.Peak, equalCap)
	}
	if tx4.Tag() != rx4.Tag() || tx5.Tag() != rx5.Tag() {
		t.Fatalf("Phase 1 pool Tag mismatch")
	}

	// Phase 2: Shift workload completely from Video to Dialogue; verify shared pool
	// evicts older Video slots and redistributes capacity dynamically to Dialogue.
	if err := runPhase(tx4, rx4, uint8(channels.Dialogue), 50000, 420); err != nil {
		t.Fatalf("Profile 4 Phase 2: %v", err)
	}
	if err := runPhase(tx5, rx5, uint8(channels.Dialogue), 50000, 420); err != nil {
		t.Fatalf("Profile 5 Phase 2: %v", err)
	}
	v4Phase2, _ := tx4.DomainStats(uint8(channels.Video))
	d4Phase2, _ := tx4.DomainStats(uint8(channels.Dialogue))
	d5Phase2, _ := tx5.DomainStats(uint8(channels.Dialogue))

	if d4Phase2.Occupied <= equalCap {
		t.Fatalf("Profile 4 Dialogue failed to expand beyond equal share after shift: occupied=%d <= %d", d4Phase2.Occupied, equalCap)
	}
	if v4Phase2.Occupied >= v4Phase1.Occupied {
		t.Fatalf("Profile 4 failed to redistribute idle Video capacity to Dialogue: video %d -> %d", v4Phase1.Occupied, v4Phase2.Occupied)
	}
	if tx4.Stats().Evicts == 0 || d4Phase2.Updates == 0 {
		t.Fatalf("expected active evictions and Base mind updates during shift: evicts=%d updates=%d", tx4.Stats().Evicts, d4Phase2.Updates)
	}
	if d5Phase2.Occupied > equalCap || d5Phase2.Peak > equalCap {
		t.Fatalf("Profile 5 Dialogue exceeded equal cap: occupied=%d peak=%d", d5Phase2.Occupied, d5Phase2.Peak)
	}
	if tx4.Tag() != rx4.Tag() || tx5.Tag() != rx5.Tag() {
		t.Fatalf("Phase 2 pool Tag mismatch")
	}
	t.Logf("Redistribution verified: Profile4 Video %d->%d Dialogue 0->%d (evicts=%d updates=%d) vs Profile5 Video %d Dialogue %d (cap=%d)",
		v4Phase1.Occupied, v4Phase2.Occupied, d4Phase2.Occupied, tx4.Stats().Evicts, d4Phase2.Updates,
		v5Phase1.Occupied, d5Phase2.Occupied, equalCap)
}

// TestAudioAndVideoQualityRegressionsAndMemoriaExport verifies:
//   - Audio restoration quality (clipping repair, clean-passage preservation,
//     loud-opening safety without quiet ref, verified quiet-ref denoising,
//     causal 0ms vs centered 23.22ms delay, bit-exact bypass).
//   - Video enhancement quality (causal candidate beats legacy Filter.Apply on
//     PSNR/SSIM/luma-bias/flicker and preserves chroma bit-exact).
//   - Isolated Memoria training-counter export verifies offline via memoria.ReadEvents,
//     contains counts only, and strictly rejects held-out data & reserved rooms.
func TestAudioAndVideoQualityRegressionsAndMemoriaExport(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	aq, err := verify.EvaluateAudioQuality(ctx)
	if err != nil {
		t.Fatalf("EvaluateAudioQuality: %v", err)
	}
	if !aq.LoudOpeningNoQuietRefSafe {
		t.Fatalf("loud opening without quiet ref was not handled safely")
	}
	if aq.ClippingRecall < 0.80 || aq.SqErrorReductionDB <= 0 {
		t.Fatalf("audio clipping repair regression: recall=%.3f sqRed=%.2fdB", aq.ClippingRecall, aq.SqErrorReductionDB)
	}
	if aq.UnaffectedEditedFrac > 0.01 {
		t.Fatalf("clean audio passage over-edited: %.4f%%", aq.UnaffectedEditedFrac*100)
	}
	if aq.NoiseFloorAfterDB >= aq.NoiseFloorBeforeDB {
		t.Fatalf("verified quiet-ref denoising did not lower noise floor: %.2f -> %.2f dB", aq.NoiseFloorBeforeDB, aq.NoiseFloorAfterDB)
	}
	if aq.CausalAddedDelayMS != 0 || aq.CenteredLookaheadMS < 20.0 {
		t.Fatalf("unexpected audio delay measurement: causal=%.2fms centered=%.2fms", aq.CausalAddedDelayMS, aq.CenteredLookaheadMS)
	}
	if !aq.BypassBitExact {
		t.Fatalf("audio off-switch bypass was not bit-exact")
	}

	vq, err := verify.EvaluateVideoQuality(ctx)
	if err != nil {
		t.Fatalf("EvaluateVideoQuality: %v", err)
	}
	if !vq.CandidateBeatsLegacy || !vq.ChromaBitExact {
		t.Fatalf("video quality regression: beats_legacy=%v chroma_exact=%v (legacy PSNR=%.2f bias=%+.2f vs cand PSNR=%.2f bias=%+.3f)",
			vq.CandidateBeatsLegacy, vq.ChromaBitExact, vq.LegacyPSNR, vq.LegacyMeanLumaBias, vq.CandidatePSNR, vq.CandidateLumaBias)
	}
	if math.Abs(vq.CandidateLumaBias) > 0.5 {
		t.Fatalf("candidate luma bias exceeded 0.5 codes: %+.3f", vq.CandidateLumaBias)
	}

	// Isolated Memoria training counter export (dedicated temp poolDir).
	p1 := [3][]int{
		make([]int, 12),
		make([]int, 12),
		make([]int, 12),
	}
	p4 := [3][]int{
		make([]int, 12),
		make([]int, 12),
		make([]int, 12),
	}
	for s := range 3 {
		for i := range 12 {
			p1[s][i] = 120
			if i%3 != 0 {
				p4[s][i] = 84 // adaptive living win
			} else {
				p4[s][i] = 120 // direct tie
			}
		}
	}
	events, err := verify.BuildTrainingCounterEvents(p1, p4)
	if err != nil {
		t.Fatalf("BuildTrainingCounterEvents: %v", err)
	}

	poolDir := t.TempDir()
	// Reject held-out data leak.
	if _, err := verify.ExportTrainingCounters(poolDir, verify.TrainingCounterBatch{
		Room:      verify.DefaultTrainingRoom,
		IsHeldOut: true,
		Events:    events,
	}); !errors.Is(err, verify.ErrHeldOutLeak) {
		t.Fatalf("expected ErrHeldOutLeak for held-out batch, got %v", err)
	}
	// Reject reserved / evaluation room names.
	for _, badRoom := range []string{"living-pool-v1", "held-out-eval", "prod-eval-v1"} {
		if _, err := verify.ExportTrainingCounters(poolDir, verify.TrainingCounterBatch{
			Room:   badRoom,
			Events: events,
		}); !errors.Is(err, verify.ErrInvalidTrainingRoom) {
			t.Fatalf("expected ErrInvalidTrainingRoom for %q, got %v", badRoom, err)
		}
	}

	// Valid isolated training export + offline verification.
	exp, err := verify.ExportTrainingCounters(poolDir, verify.TrainingCounterBatch{
		Room:   verify.DefaultTrainingRoom,
		Events: events,
	})
	if err != nil {
		t.Fatalf("ExportTrainingCounters: %v", err)
	}
	if !exp.Verified || exp.Room != verify.DefaultTrainingRoom || len(exp.Pin) != 64 {
		t.Fatalf("invalid Memoria export result: %+v", exp)
	}
	rawSnap, err := os.ReadFile(exp.SnapshotPath)
	if err != nil {
		t.Fatalf("read exported snapshot: %v", err)
	}
	var snapObj map[string]any
	if err := json.Unmarshal(rawSnap, &snapObj); err != nil {
		t.Fatalf("unmarshal exported snapshot: %v", err)
	}
	// Confirm counts-only schema fields (zero raw payloads/weights).
	for _, forbidden := range []string{"payload", "traffic", "pcm", "yuv", "weights", "tokens"} {
		if _, exists := snapObj[forbidden]; exists {
			t.Fatalf("exported Memoria snapshot contains forbidden field %q", forbidden)
		}
	}
}

// TestProductionEvidenceReport produces the complete, reproducible counts-only
// evidence report required by base/channels/SWARM.md and TEMP-SWARM-PROMPT.md.
func TestProductionEvidenceReport(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	w := verify.DefaultWorkload(3)
	profiles, err := verify.RunProfileComparison(ctx, w)
	if err != nil {
		t.Fatalf("RunProfileComparison: %v", err)
	}
	aq, err := verify.EvaluateAudioQuality(ctx)
	if err != nil {
		t.Fatalf("EvaluateAudioQuality: %v", err)
	}
	vq, err := verify.EvaluateVideoQuality(ctx)
	if err != nil {
		t.Fatalf("EvaluateVideoQuality: %v", err)
	}

	// Build training-only counter observations (separate from held-out evaluation).
	var p1Counts, p4Counts [3][]int
	for s := range 3 {
		p1Counts[s] = make([]int, 12)
		p4Counts[s] = make([]int, 12)
		for i := range 12 {
			p1Counts[s][i] = int(profiles[1].SignedBytes)
			p4Counts[s][i] = int(profiles[2].SignedBytes)
		}
	}
	events, err := verify.BuildTrainingCounterEvents(p1Counts, p4Counts)
	if err != nil {
		t.Fatalf("BuildTrainingCounterEvents: %v", err)
	}
	exp, err := verify.ExportTrainingCounters(t.TempDir(), verify.TrainingCounterBatch{
		Room:   verify.DefaultTrainingRoom,
		Events: events,
	})
	if err != nil {
		t.Fatalf("ExportTrainingCounters: %v", err)
	}

	rep := verify.EvidenceReport{
		WordProfile:      codec.DefaultWordProfile,
		TokenizerSHA256:  codec.DefaultTokenizerSHA256(),
		LessonSHA256:     codec.DefaultLessonSHA256(),
		Profiles:         profiles,
		AudioQuality:     aq,
		VideoQuality:     vq,
		TrainingRoom:     exp.Room,
		TrainingPin:      exp.Pin,
		TrainingCounts:   exp.Counts,
		TrainingVerified: exp.Verified,
	}

	rawJSON, err := rep.JSON()
	if err != nil {
		t.Fatalf("EvidenceReport.JSON: %v", err)
	}
	if len(rawJSON) == 0 || !rep.TrainingVerified {
		t.Fatalf("invalid EvidenceReport output")
	}
	t.Log("\n" + rep.Summary())
}
