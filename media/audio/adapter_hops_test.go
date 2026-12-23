package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/fari/wire/million"
)

func testSessionAnalyzers(pipe *Pipeline) [channels.Count]channels.Analyze {
	var a [channels.Count]channels.Analyze
	for d := range channels.Count {
		a[d] = func(_ context.Context, _ channels.Frame) ([]uint32, error) {
			return make([]uint32, million.Lanes), nil
		}
	}
	pipe.Attach(&a)
	return a
}

func TestCausalCallbacksRejectNonSingleHopLengthsAndNoStateAdvance(t *testing.T) {
	for _, frameCount := range []int{0, 1, 511, 513, 1024, 2048} {
		t.Run(fmt.Sprintf("frames_%d", frameCount), func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Restore.Enabled = false
			pipe, err := NewPipeline(cfg)
			if err != nil {
				t.Fatal(err)
			}

			var raw []byte
			if frameCount > 0 {
				raw = encodeStereoBytes(makeSineStereo(frameCount, 440, 0.35))
			}
			aFn := pipe.AudioAnalyzer()
			idsA, errA := aFn(context.Background(), channels.Frame{Domain: channels.Audio, Seq: 0, Data: raw})
			if !errors.Is(errA, ErrInvalidPCM) {
				obs, ok := pipe.LastAudio()
				t.Fatalf("frames=%d AudioAnalyzer want ErrInvalidPCM, got ids=%v err=%v lastAudio=(ok=%v hop=%d sample=%d) pushed=%d",
					frameCount, idsA, errA, ok, obs.Hop, obs.SampleIndex, pipe.spec.SamplesPushed())
			}
			if pipe.spec.SamplesPushed() != 0 || pipe.spec.HopsEmitted() != 0 {
				t.Fatalf("frames=%d AudioAnalyzer mutated spec state: pushed=%d hops=%d",
					frameCount, pipe.spec.SamplesPushed(), pipe.spec.HopsEmitted())
			}
			if _, ok := pipe.LastAudio(); ok {
				t.Fatalf("frames=%d AudioAnalyzer populated LastAudio on error", frameCount)
			}

			nFn := pipe.NoiseAnalyzer()
			idsN, errN := nFn(context.Background(), channels.Frame{Domain: channels.Noise, Seq: 0, Data: raw})
			if !errors.Is(errN, ErrInvalidPCM) {
				obs, ok := pipe.LastNoise()
				t.Fatalf("frames=%d NoiseAnalyzer want ErrInvalidPCM, got ids=%v err=%v lastNoise=(ok=%v hop=%d sample=%d) pushed=%d",
					frameCount, idsN, errN, ok, obs.Hop, obs.SampleIndex, pipe.noise.SamplesPushed())
			}
			if pipe.noise.SamplesPushed() != 0 || pipe.noise.HopsEmitted() != 0 {
				t.Fatalf("frames=%d NoiseAnalyzer mutated noise state: pushed=%d hops=%d",
					frameCount, pipe.noise.SamplesPushed(), pipe.noise.HopsEmitted())
			}
			if _, ok := pipe.LastNoise(); ok {
				t.Fatalf("frames=%d NoiseAnalyzer populated LastNoise on error", frameCount)
			}

			// Valid 512-frame block after rejected lengths starts at hop 0, sample 0.
			valid := encodeStereoBytes(makeSineStereo(HopFrames, 440, 0.35))
			if ids, err := aFn(context.Background(), channels.Frame{Domain: channels.Audio, Seq: 1, Data: valid}); err != nil || len(ids) != million.Lanes {
				t.Fatalf("frames=%d follow-up valid AudioAnalyzer failed: ids=%v err=%v", frameCount, ids, err)
			}
			if obs, ok := pipe.LastAudio(); !ok || obs.Hop != 0 || obs.SampleIndex != 0 {
				t.Fatalf("frames=%d follow-up valid AudioAnalyzer misaligned: ok=%v obs=%+v", frameCount, ok, obs)
			}
			if ids, err := nFn(context.Background(), channels.Frame{Domain: channels.Noise, Seq: 1, Data: valid}); err != nil || len(ids) != million.Lanes {
				t.Fatalf("frames=%d follow-up valid NoiseAnalyzer failed: ids=%v err=%v", frameCount, ids, err)
			}
			if obs, ok := pipe.LastNoise(); !ok || obs.Hop != 0 || obs.SampleIndex != 0 {
				t.Fatalf("frames=%d follow-up valid NoiseAnalyzer misaligned: ok=%v obs=%+v", frameCount, ok, obs)
			}
		})
	}
}

func TestSubmitHopRejectsBadLengthsAndPreservesOriginals(t *testing.T) {
	cfg := DefaultConfig()
	pipe, err := NewPipeline(cfg)
	if err != nil {
		t.Fatal(err)
	}
	noopCommit := func(context.Context, channels.Result) error { return nil }
	s, err := channels.StartSession(t.Context(), testSessionAnalyzers(pipe), noopCommit, channels.SessionOptions{Epoch: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		s.Close()
		_ = s.Wait()
	}()

	for _, frameCount := range []int{0, 1, 511, 513, 1024, 2048} {
		var raw []byte
		if frameCount > 0 {
			raw = encodeStereoBytes(makeSineStereo(frameCount, 440, 0.25))
		}
		if disp, err := SubmitHopWithDisposition(s, 0, raw, 0); !errors.Is(err, ErrInvalidPCM) || disp.NoiseAccepted || disp.AudioAccepted || disp.Paired {
			t.Fatalf("frames=%d SubmitHopWithDisposition want ErrInvalidPCM and no submit, got disp=%+v err=%v", frameCount, disp, err)
		}
		if s.SampleClock().Position() != 0 || s.NextSeq(channels.Audio) != 0 || s.NextSeq(channels.Noise) != 0 {
			t.Fatalf("frames=%d SubmitHop mutated session clocks/seqs: pos=%d audioSeq=%d noiseSeq=%d",
				frameCount, s.SampleClock().Position(), s.NextSeq(channels.Audio), s.NextSeq(channels.Noise))
		}
	}

	valid := encodeStereoBytes(makeSineStereo(HopFrames, 550, 0.30))
	origCopy := append([]byte(nil), valid...)
	disp, err := SubmitHopWithDisposition(s, 0, valid, 50*time.Millisecond)
	if err != nil || !disp.Paired || !disp.NoiseAccepted || !disp.AudioAccepted || disp.SampleIndex != 0 {
		t.Fatalf("valid SubmitHopWithDisposition failed: disp=%+v err=%v", disp, err)
	}
	// Mutating caller slice must not corrupt preserved original PCM.
	clear(valid)
	if !bytes.Equal(disp.OriginalPCM, origCopy) {
		t.Fatal("SubmitHop did not preserve immutable copy of OriginalPCM")
	}
}

func TestPartialSubmitHopFailureNoDuplicateRetryNoFalsePair(t *testing.T) {
	cfg := DefaultConfig()
	pipe, err := NewPipeline(cfg)
	if err != nil {
		t.Fatal(err)
	}

	audioBlockCh := make(chan struct{})
	audioEntered := make(chan struct{}, 8)
	analyzers := testSessionAnalyzers(pipe)
	origAudio := analyzers[channels.Audio]
	analyzers[channels.Audio] = func(ctx context.Context, f channels.Frame) ([]uint32, error) {
		select {
		case audioEntered <- struct{}{}:
		default:
		}
		<-audioBlockCh
		return origAudio(ctx, f)
	}

	noopCommit := func(context.Context, channels.Result) error { return nil }
	s, err := channels.StartSession(t.Context(), analyzers, noopCommit, channels.SessionOptions{Epoch: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		s.Close()
		_ = s.Wait()
	}()

	// Queue 4 audio hops + 1 running -> audio queue (depth 4) is saturated, while Noise drains freely.
	block := encodeStereoBytes(makeSineStereo(HopFrames, 440, 0.25))
	for seq := uint64(0); seq < 5; seq++ {
		if err := SubmitHop(s, seq, block, 0); err != nil {
			t.Fatalf("setup SubmitHop seq=%d failed: %v", seq, err)
		}
		if seq == 0 {
			<-audioEntered
		}
	}

	// Seq 5: Noise succeeds, Audio fails with ErrFull -> explicit partial failure without duplicate retry or false pair.
	hop5 := encodeStereoBytes(makeSineStereo(HopFrames, 880, 0.25))
	hop5Copy := append([]byte(nil), hop5...)
	disp, err := SubmitHopWithDisposition(s, 5, hop5, 0)
	clear(hop5)

	close(audioBlockCh)

	if !errors.Is(err, ErrPartialSubmit) || !errors.Is(err, channels.ErrFull) {
		t.Fatalf("expected ErrPartialSubmit + ErrFull, got disp=%+v err=%v", disp, err)
	}
	var partial *HopSubmitError
	if !errors.As(err, &partial) {
		t.Fatalf("expected *HopSubmitError, got %T", err)
	}
	if !partial.NoiseAccepted || partial.AudioAccepted || partial.Seq != 5 || partial.SampleIndex != 5*HopFrames {
		t.Fatalf("unexpected *HopSubmitError: %+v", partial)
	}
	if disp.NoiseAccepted != true || disp.AudioAccepted != false || disp.Paired || disp.SampleIndex != 5*HopFrames {
		t.Fatalf("unexpected partial HopDisposition: %+v", disp)
	}
	if !bytes.Equal(disp.OriginalPCM, hop5Copy) || !bytes.Equal(partial.OriginalPCM, hop5Copy) {
		t.Fatal("partial failure did not preserve immutable original PCM")
	}

	s.Close()
	if waitErr := s.Wait(); waitErr != nil {
		t.Fatalf("session wait failed: %v", waitErr)
	}

	met := s.Metrics()
	// Noise submitted exactly 6 times (0..5), Audio submitted 6 times (0..4 accepted, 5 dropped once -> no retry loop).
	if met.Sources[channels.Noise].Submitted != 6 || met.Sources[channels.Noise].Accepted != 6 {
		t.Fatalf("unexpected noise metrics (duplicate retry?): %+v", met.Sources[channels.Noise])
	}
	if met.Sources[channels.Audio].Submitted != 6 || met.Sources[channels.Audio].Accepted != 5 || met.Sources[channels.Audio].Dropped != 1 {
		t.Fatalf("unexpected audio metrics (false pair?): %+v", met.Sources[channels.Audio])
	}
	if met.Sources[channels.Audio].Discontinuities == 0 {
		t.Fatalf("expected Audio discontinuity recorded after partial SubmitHop failure (metrics=%+v)", met.Sources[channels.Audio])
	}
}

func TestChunkAdapterArbitraryChunkingShortFinalAndCenteredLookahead(t *testing.T) {
	// 1. Causal ChunkAdapter across 511, 512, 513, 1024, 2048 frames and odd-byte chunking.
	for _, totalFrames := range []int{511, 512, 513, 1024, 2048} {
		t.Run(fmt.Sprintf("causal_%d", totalFrames), func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.Restore.Enabled = false
			refPipe, err := NewPipeline(cfg)
			if err != nil {
				t.Fatal(err)
			}
			refCA, err := refPipe.NewChunkAdapter()
			if err != nil {
				t.Fatal(err)
			}

			fullPCM := makeSineStereo(totalFrames, 660, 0.30)
			fullBytes := encodeStereoBytes(fullPCM)

			refPush, err := refCA.PushBytes(fullBytes)
			if err != nil {
				t.Fatal(err)
			}
			refFlush, err := refCA.Flush()
			if err != nil {
				t.Fatal(err)
			}
			refHops := append(refPush.Hops, refFlush.Hops...)

			wantFull := totalFrames / HopFrames
			wantShort := 0
			if totalFrames%HopFrames != 0 {
				wantShort = 1
			}
			if len(refPush.Hops) != wantFull || len(refFlush.Hops) != wantShort {
				t.Fatalf("frames=%d got full=%d flush=%d, want %d and %d",
					totalFrames, len(refPush.Hops), len(refFlush.Hops), wantFull, wantShort)
			}
			if totalFrames == 511 && (!refPush.Waiting || refPush.PendingFrames != 511) {
				t.Fatalf("511 frames should wait without emitting: %+v", refPush)
			}
			for i, h := range refHops {
				wantIdx := uint64(i * HopFrames)
				wantShortFlag := i == len(refHops)-1 && wantShort == 1
				wantFrames := HopFrames
				if wantShortFlag {
					wantFrames = totalFrames % HopFrames
				}
				if h.SampleIndex != wantIdx || h.ShortHop != wantShortFlag || h.Frames != wantFrames || !h.Paired {
					t.Fatalf("hop[%d] mismatch: got %+v (want idx=%d short=%v frames=%d)",
						i, h, wantIdx, wantShortFlag, wantFrames)
				}
				if h.ParentPTS != SampleIndexToPTS(wantIdx, cfg.SampleRate) {
					t.Fatalf("hop[%d] ParentPTS %v != expected", i, h.ParentPTS)
				}
				byteLo := int(wantIdx) * StereoFrameBytes
				byteHi := byteLo + wantFrames*StereoFrameBytes
				if !bytes.Equal(h.OriginalPCM, fullBytes[byteLo:byteHi]) {
					t.Fatalf("hop[%d] OriginalPCM mismatch", i)
				}
			}

			// Re-run the same byte stream split into ragged non-aligned chunks (3, 7, 17, 509 bytes...).
			splitPipe, err := NewPipeline(cfg)
			if err != nil {
				t.Fatal(err)
			}
			splitCA, err := splitPipe.NewChunkAdapter()
			if err != nil {
				t.Fatal(err)
			}
			chunkSizes := []int{3, 7, 17, 509, 1021, 3001}
			var gotHops []HopDisposition
			for off, stepIdx := 0, 0; off < len(fullBytes); stepIdx++ {
				sz := min(chunkSizes[stepIdx%len(chunkSizes)], len(fullBytes)-off)
				res, err := splitCA.PushBytes(append([]byte(nil), fullBytes[off:off+sz]...))
				if err != nil {
					t.Fatalf("ragged push off=%d: %v", off, err)
				}
				gotHops = append(gotHops, res.Hops...)
				off += sz
			}
			fl, err := splitCA.Flush()
			if err != nil {
				t.Fatal(err)
			}
			gotHops = append(gotHops, fl.Hops...)
			if len(gotHops) != len(refHops) {
				t.Fatalf("ragged chunk count %d != ref %d", len(gotHops), len(refHops))
			}
			for i := range refHops {
				if gotHops[i].SampleIndex != refHops[i].SampleIndex ||
					gotHops[i].Word != refHops[i].Word ||
					gotHops[i].Noise.Word != refHops[i].Noise.Word ||
					!bytes.Equal(gotHops[i].OriginalPCM, refHops[i].OriginalPCM) {
					t.Fatalf("ragged hop[%d] diverged from reference", i)
				}
			}
		})
	}

	// Non-finite chunk error preserves existing buffered bytes and causes zero advance.
	cfg := DefaultConfig()
	pipe, err := NewPipeline(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := pipe.NewChunkAdapter()
	if err != nil {
		t.Fatal(err)
	}
	part := encodeStereoBytes(makeSineStereo(100, 440, 0.2))
	if _, err := ca.PushBytes(part); err != nil {
		t.Fatal(err)
	}
	nanBlock := make([]byte, 8)
	binary.LittleEndian.PutUint32(nanBlock[0:4], math.Float32bits(float32(math.NaN())))
	if _, err := ca.PushBytes(nanBlock); !errors.Is(err, ErrInvalidPCM) {
		t.Fatalf("expected ErrInvalidPCM on NaN chunk, got %v", err)
	}
	if ca.PendingFrames() != 100 || pipe.spec.SamplesPushed() != 100 {
		t.Fatalf("NaN chunk mutated pending frames (%d) or spec samples (%d)", ca.PendingFrames(), pipe.spec.SamplesPushed())
	}

	// Centered lookahead buffering + flush: waiting for lookahead is not a lost hop.
	ccfg := DefaultConfig()
	ccfg.Mode = spectral.ModeCentered
	ccfg.Restore.Enabled = false
	cpipe, err := NewPipeline(ccfg)
	if err != nil {
		t.Fatal(err)
	}
	cca, err := cpipe.NewChunkAdapter()
	if err != nil {
		t.Fatal(err)
	}
	block := encodeStereoBytes(makeSineStereo(HopFrames, 440, 0.3))
	b1, err := cca.PushBytes(block)
	if err != nil {
		t.Fatalf("centered first 512 push unexpected err: %v", err)
	}
	if !b1.Waiting || len(b1.Hops) != 0 || b1.PendingFrames != HopFrames {
		t.Fatalf("centered push 1 should wait cleanly with 0 lost hops: %+v", b1)
	}
	b2, err := cca.PushBytes(block)
	if err != nil {
		t.Fatalf("centered second 512 push failed: %v", err)
	}
	if len(b2.Hops) != 1 || b2.Hops[0].SampleIndex != 0 || b2.Hops[0].Lookahead != spectral.CenteredLookahead {
		t.Fatalf("centered push 2 expected hop 0 idx 0 lookahead 1024, got %+v", b2)
	}
	bFlush, err := cca.Flush()
	if err != nil {
		t.Fatalf("centered flush failed: %v", err)
	}
	if len(bFlush.Hops) != 2 || bFlush.Hops[0].SampleIndex != 512 || bFlush.Hops[1].SampleIndex != 1024 {
		t.Fatalf("centered flush expected hops at 512 and 1024, got %+v", bFlush.Hops)
	}
}

func TestFullSessionPathArbitraryChunkingAndShortFinalHop(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Restore.Enabled = false
	pipe, err := NewPipeline(cfg)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	parents := make(map[channels.EntryKey]time.Duration)
	samples := make(map[channels.EntryKey]uint64)
	var commitCount atomic.Uint64

	analyzers := testSessionAnalyzers(pipe)
	commit := func(ctx context.Context, r channels.Result) error {
		commitCount.Add(1)
		e, ok := channels.EntryFromContext(ctx)
		if !ok {
			return fmt.Errorf("missing ledger entry for %+v", r)
		}
		mu.Lock()
		parents[e.Key] = e.ParentPTS
		samples[e.Key] = e.SampleIndex
		mu.Unlock()
		return nil
	}

	s, err := channels.StartSession(t.Context(), analyzers, commit, channels.SessionOptions{Epoch: 1})
	if err != nil {
		t.Fatal(err)
	}

	// Feed 1,025 frames (2 full hops + 1 trailing frame) in arbitrary ragged byte splits.
	fullBytes := encodeStereoBytes(makeSineStereo(1025, 520, 0.25))
	sc, err := NewSessionChunker(s, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	splits := []int{5, 199, 4096, 3900, len(fullBytes)}
	var emitted []*HopDisposition
	for i, off := 0, 0; off < len(fullBytes); i++ {
		hi := min(off+splits[i%len(splits)], len(fullBytes))
		res, pushErr := sc.PushBytes(append([]byte(nil), fullBytes[off:hi]...))
		if pushErr != nil {
			t.Fatalf("SessionChunker PushBytes off=%d: %v", off, pushErr)
		}
		for idx := range res.Submitted {
			h := res.Submitted[idx]
			emitted = append(emitted, &h)
		}
		off = hi
	}
	if len(emitted) != 2 {
		t.Fatalf("expected 2 full session hops before short flush, got %d", len(emitted))
	}

	s.Close()
	if err := s.Wait(); err != nil {
		t.Fatal(err)
	}
	if s.Ledger().Len() != 0 || commitCount.Load() != 4 {
		t.Fatalf("unexpected ledger=%d commitCount=%d", s.Ledger().Len(), commitCount.Load())
	}
	for seq := uint64(0); seq < 2; seq++ {
		ka := channels.EntryKey{Epoch: 1, Domain: channels.Audio, Seq: seq}
		kn := channels.EntryKey{Epoch: 1, Domain: channels.Noise, Seq: seq}
		if parents[ka] != parents[kn] || samples[ka] != seq*HopFrames || samples[kn] != seq*HopFrames {
			t.Fatalf("session hop %d misaligned: audio=(%v,%d) noise=(%v,%d)", seq, parents[ka], samples[ka], parents[kn], samples[kn])
		}
	}

	// Explicit deliberate final short hop flush covers sample 1024 (1 trailing frame).
	shortDisp, err := sc.FlushShortHop(pipe)
	if err != nil || shortDisp == nil || !shortDisp.ShortHop || shortDisp.Frames != 1 || shortDisp.SampleIndex != 1024 || !shortDisp.Paired {
		t.Fatalf("unexpected short hop flush: disp=%+v err=%v", shortDisp, err)
	}
}
