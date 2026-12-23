package verify

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/base/channels/text"
	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/cogitamus/media/audio"
	"github.com/WillBeebe/cogitamus/media/picture"
	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/nexum/v3/nex"
)

// Workload holds deterministic synthetic observations for all eight channels
// (zero private media, zero recordings, zero lab/* dependencies).
type Workload struct {
	Dialogue []string
	Routing  [][]byte
	Captions []text.CaptionCue
	AudioPCM [][]byte // each 512 stereo float32 LE frames (4096 bytes)
	Video    []picture.RawFrame
	Stills   []picture.RawFrame
}

// DefaultWorkload builds a deterministic multi-round workload across all eight
// channels with realistic repetition (exercising living-vocabulary reuse,
// paired Audio/Noise & Video/Motion ParentPTS, and fresh-state Stills).
func DefaultWorkload(rounds int) Workload {
	if rounds < 1 {
		rounds = 1
	}
	w := Workload{
		Dialogue: make([]string, 0, rounds*2),
		Routing:  make([][]byte, 0, rounds*2),
		Captions: make([]text.CaptionCue, 0, rounds*2),
		AudioPCM: make([][]byte, 0, rounds*4),
		Video:    make([]picture.RawFrame, 0, rounds),
		Stills:   make([]picture.RawFrame, 0, max(2, rounds/2)),
	}

	// Channel 0: multilingual UTF-8 dialogue with recurring phrases.
	phrases := []string{
		"Cogitamus eight-channel production stream verified: alpha beta gamma.",
		"日本語テスト — Cogitamus eight-channel production stream verified: alpha beta.",
		"Ελληνικά & emoji 🚀 — eight-channel production stream verified!",
	}
	for i := range rounds * 2 {
		w.Dialogue = append(w.Dialogue, fmt.Sprintf("%s [turn=%d]", phrases[i%len(phrases)], i))
	}

	// Channel 1: machine routing events with explicit types & unknown keys.
	for i := range rounds * 2 {
		raw := fmt.Sprintf(`{"priority":%d,"model":"cogitamus-prod","route":"lane-%d","context":{"epoch_hint":1,"confidence":0.95},"custom_trace":"tr-%d","observation_only":true}`,
			(i%3)+1, i%2, i)
		w.Routing = append(w.Routing, []byte(raw))
	}

	// Channel 2: timed caption cues with monotonic revisions ending in Final=true.
	for i := range rounds {
		cueID := fmt.Sprintf("cue-%02d", i)
		start := time.Duration(i*200) * time.Millisecond
		end := start + 180*time.Millisecond
		w.Captions = append(w.Captions,
			text.CaptionCue{
				CueID:    cueID,
				StartPTS: start,
				EndPTS:   end,
				Revision: 1,
				Final:    false,
				Text:     fmt.Sprintf("Live caption draft %d", i),
			},
			text.CaptionCue{
				CueID:    cueID,
				StartPTS: start,
				EndPTS:   end,
				Revision: 2,
				Final:    true,
				Text:     fmt.Sprintf("Live caption final %d — verified", i),
			},
		)
	}

	// Channel 3 & 4: 44.1 kHz stereo float32 PCM 512-frame hops (4 quiet hops then tonal).
	for i := range rounds * 4 {
		pcm := make([]float32, audio.HopFrames*2)
		for f := range audio.HopFrames {
			t := float64(i*audio.HopFrames+f) / float64(audio.SampleRate)
			var l, r float64
			if i < 4 {
				// Stationary quiet passage (~-55 dBFS) to certify QuietReference dynamically.
				l = 0.0018 * math.Sin(2*math.Pi*311.0*t+float64(f%7)*0.1)
				r = 0.0017 * math.Cos(2*math.Pi*317.0*t+float64(f%5)*0.1)
			} else {
				// Clean stereo musical tone well inside headroom.
				l = 0.35*math.Sin(2*math.Pi*440.0*t) + 0.15*math.Sin(2*math.Pi*880.0*t)
				r = 0.32*math.Sin(2*math.Pi*554.37*t) + 0.12*math.Cos(2*math.Pi*659.25*t)
			}
			pcm[2*f] = float32(l)
			pcm[2*f+1] = float32(r)
		}
		w.AudioPCM = append(w.AudioPCM, EncodeStereoPCMBytes(pcm))
	}

	// Channel 5 & 6: 1280x720 BT.709 limited-range frames (repeating pattern with mild motion).
	for i := range rounds {
		f := SyntheticPictureFrame(picture.AnalyzerWidth, picture.AnalyzerHeight, picture.BT709Limited(), i%2, 124)
		f.SourceID = "verify-cam-0"
		f.Seq = uint64(i)
		f.PTS = time.Duration(i) * 40 * time.Millisecond
		w.Video = append(w.Video, f)
	}

	// Channel 7: independent still images.
	stillCount := max(2, rounds/2)
	for i := range stillCount {
		s := SyntheticPictureFrame(picture.AnalyzerWidth, picture.AnalyzerHeight, picture.BT709Limited(), 10+(i%2), 118+byte((i%2)*20))
		s.SourceID = fmt.Sprintf("still-%d", i)
		s.Seq = uint64(i)
		s.PTS = time.Duration(i) * 100 * time.Millisecond
		w.Stills = append(w.Stills, s)
	}
	return w
}

// EncodeStereoPCMBytes encodes interleaved stereo float32 samples into little-endian bytes.
func EncodeStereoPCMBytes(pcm []float32) []byte {
	raw := make([]byte, len(pcm)*4)
	for i, v := range pcm {
		binary.LittleEndian.PutUint32(raw[4*i:], math.Float32bits(v))
	}
	return raw
}

// SyntheticPictureFrame builds a deterministic planar YUV420p frame with spatial edges.
func SyntheticPictureFrame(w, h int, color picture.ColorMeta, seed int, baseLuma byte) picture.RawFrame {
	n, err := picture.YUV420pBytes(w, h)
	if err != nil {
		panic(err)
	}
	data := make([]byte, n)
	yBytes := w * h
	lo, hi := 0, 255
	cLo, cHi := 0, 255
	if color.Range == picture.RangeLimited {
		lo, hi = int(picture.LimitedYMin), int(picture.LimitedYMax)
		cLo, cHi = int(picture.LimitedCMin), int(picture.LimitedCMax)
	}
	for y := range h {
		row := y * w
		for x := range w {
			wave := ((x + seed*3) / 16) % 4 * 9
			edge := 0
			if (x+seed*2)%64 < 32 && (y+seed)%48 < 24 {
				edge = 14
			}
			grad := (x * 24 / max(1, w)) + (y * 16 / max(1, h))
			v := int(baseLuma) - 20 + wave + edge + grad
			data[row+x] = byte(min(hi, max(lo, v)))
		}
	}
	cw, ch := w/2, h/2
	uvBytes := cw * ch
	for cy := range ch {
		for cx := range cw {
			idx := cy*cw + cx
			data[yBytes+idx] = byte(min(cHi, max(cLo, 112+(cx+seed)%32)))
			data[yBytes+uvBytes+idx] = byte(min(cHi, max(cLo, 116+(cy+seed)%28)))
		}
	}
	return picture.RawFrame{
		SourceID: "synthetic",
		Width:    w,
		Height:   h,
		Color:    color,
		Data:     data,
	}
}

// PeerConfig configures an end-to-end 8-channel Sender + Receiver test harness.
type PeerConfig struct {
	Epoch         uint64
	Disable       channels.Features
	Clock         channels.Clock
	TextCodec     text.Codec
	CenteredAudio bool // false (default) uses locked production spectral.ModeCausal (0 ms lookahead)
	Budget        int
	Queue         codec.DurableQueue
	QueueFactory  func(epoch uint64) (codec.DurableQueue, error)
}

type windowKey struct {
	domain channels.Domain
	seq    uint64
}

// EightChannelPeer connects all 8 production channel adapters (Dialogue,
// Routing, Captions, Audio, Noise, Video, Motion, Still) through a single
// channels.WireSession (Sender) and an independent channels.WireReceiver
// (Receiver), verifying exact original ID reconstruction, counts-only latency
// separation, and zero cross-conversation leakage.
type EightChannelPeer struct {
	Author   nex.Identity
	Pub      nex.Public
	Agreed   codec.AgreedSession
	Wire     *channels.WireSession
	Receiver *channels.WireReceiver

	TextCodec text.Codec
	Dialogue  *text.DialogueAdapter
	Routing   *text.RoutingAdapter
	Captions  *text.CaptionsAdapter
	RxCaps    *text.CaptionsAdapter
	Audio     *audio.Pipeline
	Picture   *picture.Pipeline

	mu            sync.Mutex
	sentIDs       map[windowKey][]uint32
	sentLedgerSeq map[windowKey]uint64
	submitTime    map[windowKey]time.Time
	rxSeen        map[windowKey]int
	rxDecoded     map[windowKey][]uint32
	rxParentPTS   map[windowKey]time.Duration
	procSamples   [channels.Count][]time.Duration
	e2eSamples    [channels.Count][]time.Duration
	exactMatches  uint64
	duplicates    uint64
	audioTotal    uint64
	audioBypassed uint64
	videoTotal    uint64
	videoBypassed uint64
}

// NewEightChannelPeer constructs a negotiated two-peer 8-channel production harness.
func NewEightChannelPeer(ctx context.Context, cfg PeerConfig) (*EightChannelPeer, error) {
	if cfg.Epoch == 0 {
		cfg.Epoch = 1
	}
	if cfg.TextCodec == nil {
		cfg.TextCodec = text.NewByteCodec()
	}

	author, err := nex.NewIdentity()
	if err != nil {
		return nil, err
	}
	pub, err := author.Public()
	if err != nil {
		return nil, err
	}

	prod := channels.Production()
	effective := prod.Target.Disable(cfg.Disable)
	localParams := channels.HandshakeParamsFor(prod, effective, cfg.Epoch)
	remoteParams := channels.HandshakeParamsFor(prod, effective, cfg.Epoch)
	agreed, err := codec.Negotiate(localParams, remoteParams)
	if err != nil {
		return nil, err
	}

	wr, err := channels.NewWireReceiver(pub, agreed)
	if err != nil {
		return nil, err
	}

	dlg, err := text.NewDialogueAdapter(cfg.TextCodec)
	if err != nil {
		return nil, err
	}
	rt, err := text.NewRoutingAdapter(cfg.TextCodec)
	if err != nil {
		return nil, err
	}
	capTx, err := text.NewCaptionsAdapter(cfg.TextCodec, text.NewCaptionTracker())
	if err != nil {
		return nil, err
	}
	capRx, err := text.NewCaptionsAdapter(cfg.TextCodec, text.NewCaptionTracker())
	if err != nil {
		return nil, err
	}

	audioCfg := audio.DefaultConfig()
	if cfg.CenteredAudio {
		audioCfg.Mode = spectral.ModeCentered
	}
	audioCfg.Restore.Enabled = effective.Restore
	audioPipe, err := audio.NewPipeline(audioCfg)
	if err != nil {
		return nil, err
	}

	picCfg := picture.DefaultPipelineConfig()
	picCfg.Enhance.Enabled = effective.Enhance
	if cfg.Clock != nil {
		picCfg.Enhance.Clock = cfg.Clock
	}
	picPipe, err := picture.NewPipeline(picCfg)
	if err != nil {
		return nil, err
	}

	peer := &EightChannelPeer{
		Author:        author,
		Pub:           pub,
		Agreed:        agreed,
		Receiver:      wr,
		TextCodec:     cfg.TextCodec,
		Dialogue:      dlg,
		Routing:       rt,
		Captions:      capTx,
		RxCaps:        capRx,
		Audio:         audioPipe,
		Picture:       picPipe,
		sentIDs:       make(map[windowKey][]uint32),
		sentLedgerSeq: make(map[windowKey]uint64),
		submitTime:    make(map[windowKey]time.Time),
		rxSeen:        make(map[windowKey]int),
		rxDecoded:     make(map[windowKey][]uint32),
		rxParentPTS:   make(map[windowKey]time.Duration),
	}

	var baseAnalyzers [channels.Count]channels.Analyze
	baseAnalyzers[channels.Dialogue] = dlg.Analyze
	baseAnalyzers[channels.Routing] = rt.Analyze
	baseAnalyzers[channels.Captions] = capTx.Analyze
	audioPipe.Attach(&baseAnalyzers)
	picPipe.Attach(&baseAnalyzers)

	var analyzers [channels.Count]channels.Analyze
	for d := range channels.Count {
		domain := d
		inner := baseAnalyzers[domain]
		analyzers[domain] = func(actx context.Context, f channels.Frame) ([]uint32, error) {
			t0 := time.Now()
			ids, err := inner(actx, f)
			dur := time.Since(t0)
			if err == nil {
				peer.mu.Lock()
				peer.procSamples[domain] = append(peer.procSamples[domain], dur)
				peer.sentIDs[windowKey{domain: domain, seq: f.Seq}] = slices.Clone(ids)
				if domain == channels.Audio {
					peer.audioTotal++
					if obs, ok := audioPipe.LastAudio(); ok && obs.RestoreStats.Bypassed {
						peer.audioBypassed++
					}
				}
				if domain == channels.Video {
					peer.videoTotal++
					if obs, ok := picPipe.LastVideo(); ok && obs.EnhanceStats.Bypassed {
						peer.videoBypassed++
					}
				}
				peer.mu.Unlock()
			}
			return ids, err
		}
	}

	ws, err := channels.StartWireSession(ctx, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{
			Epoch:   cfg.Epoch,
			Disable: cfg.Disable,
			Clock:   cfg.Clock,
		},
		Author:       author,
		Agreed:       agreed,
		Queue:        cfg.Queue,
		QueueFactory: cfg.QueueFactory,
		Budget:       cfg.Budget,
		OnWire: func(_ context.Context, raw []byte, emit channels.WireEmit) error {
			res, err := wr.Receive(raw)
			if err != nil {
				return err
			}
			if res.WindowComplete {
				peer.recordReceived(res, emit)
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	peer.Wire = ws
	return peer, nil
}

func (p *EightChannelPeer) recordReceived(res *codec.RecvResult, emit channels.WireEmit) {
	now := time.Now()
	d := channels.Domain(res.Domain)
	wk := windowKey{domain: d, seq: res.SourceSeq}
	lk := windowKey{domain: d, seq: emit.LedgerSeq}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.rxSeen[wk]++
	if p.rxSeen[wk] > 1 {
		p.duplicates++
	}
	p.rxDecoded[wk] = slices.Clone(res.PlainIDs)
	p.sentLedgerSeq[wk] = emit.LedgerSeq
	if res.HasParentPTS {
		p.rxParentPTS[wk] = time.Duration(res.ParentPTS)
	}
	if orig, ok := p.sentIDs[lk]; ok && slices.Equal(orig, res.PlainIDs) {
		p.exactMatches++
	}
	if tSub, ok := p.submitTime[lk]; ok {
		p.e2eSamples[d] = append(p.e2eSamples[d], now.Sub(tSub))
	}
}

func (p *EightChannelPeer) noteSubmit(d channels.Domain, seq uint64) {
	p.mu.Lock()
	p.submitTime[windowKey{domain: d, seq: seq}] = time.Now()
	p.mu.Unlock()
}

func waitHeadroom(ctx context.Context, s *channels.Session, d channels.Domain, maxActive uint64) error {
	for s.Metrics().Sources[d].Active >= maxActive {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Microsecond):
		}
	}
	return nil
}

func submitWithRetry(ctx context.Context, fn func() error) error {
	for {
		err := fn()
		if err == nil {
			return nil
		}
		if !errors.Is(err, channels.ErrFull) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}

// RunWorkload drives all eight channels concurrently through p, seals the
// epoch cleanly, and returns a verified counts-only ProfileReport.
func (p *EightChannelPeer) RunWorkload(ctx context.Context, w Workload) (ProfileReport, error) {
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	recordErr := func(err error) {
		if err != nil {
			errCh <- err
		}
	}

	// Channel 0: Dialogue
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i, msg := range w.Dialogue {
			seq := uint64(i)
			p.noteSubmit(channels.Dialogue, seq)
			if err := submitWithRetry(ctx, func() error {
				return p.Wire.Submit(channels.Submission{
					Frame: channels.Frame{
						Domain: channels.Dialogue,
						Seq:    seq,
						PTS:    time.Duration(i*50) * time.Millisecond,
						Data:   []byte(msg),
					},
					Meta: channels.RevisionMeta{MessageID: fmt.Sprintf("dlg-%d", i), Final: true},
				})
			}); err != nil {
				recordErr(fmt.Errorf("dialogue %d: %w", i, err))
				return
			}
		}
	}()

	// Channel 1: Routing
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i, raw := range w.Routing {
			seq := uint64(i)
			p.noteSubmit(channels.Routing, seq)
			if err := submitWithRetry(ctx, func() error {
				return p.Wire.Submit(channels.Submission{
					Frame: channels.Frame{
						Domain: channels.Routing,
						Seq:    seq,
						PTS:    time.Duration(i*50) * time.Millisecond,
						Data:   raw,
					},
					Meta: channels.RevisionMeta{MessageID: fmt.Sprintf("rt-%d", i), Final: true},
				})
			}); err != nil {
				recordErr(fmt.Errorf("routing %d: %w", i, err))
				return
			}
		}
	}()

	// Channel 2: Captions
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i, cue := range w.Captions {
			raw, err := text.MarshalCaptionCue(cue)
			if err != nil {
				recordErr(err)
				return
			}
			seq := uint64(i)
			p.noteSubmit(channels.Captions, seq)
			if err := submitWithRetry(ctx, func() error {
				return p.Wire.Submit(channels.Submission{
					Frame: channels.Frame{
						Domain: channels.Captions,
						Seq:    seq,
						PTS:    cue.StartPTS,
						Data:   raw,
					},
					Meta: cue.RevisionMeta(),
				})
			}); err != nil {
				recordErr(fmt.Errorf("captions %d: %w", i, err))
				return
			}
		}
	}()

	// Channels 3 & 4: Audio + Noise paired hops
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i, pcm := range w.AudioPCM {
			seq := uint64(i)
			if err := waitHeadroom(ctx, p.Wire.Session(), channels.Noise, 2); err != nil {
				recordErr(err)
				return
			}
			if err := waitHeadroom(ctx, p.Wire.Session(), channels.Audio, 2); err != nil {
				recordErr(err)
				return
			}
			p.noteSubmit(channels.Audio, seq)
			p.noteSubmit(channels.Noise, seq)
			if err := audio.SubmitHop(p.Wire.Session(), seq, pcm, 0); err != nil {
				recordErr(fmt.Errorf("audio hop %d: %w", i, err))
				return
			}
		}
	}()

	// Channels 5 & 6: Video + Motion paired frames
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i, rawFrame := range w.Video {
			seq := uint64(i)
			norm, err := picture.Normalize(rawFrame)
			if err != nil {
				recordErr(err)
				return
			}
			if err := waitHeadroom(ctx, p.Wire.Session(), channels.Motion, 1); err != nil {
				recordErr(err)
				return
			}
			if err := waitHeadroom(ctx, p.Wire.Session(), channels.Video, 1); err != nil {
				recordErr(err)
				return
			}
			p.noteSubmit(channels.Video, seq)
			p.noteSubmit(channels.Motion, seq)
			handle := channels.InputHandle{ID: seq, Size: len(norm.Original.Data), Ref: norm}
			if err := p.Wire.Submit(channels.Submission{
				Frame:        channels.Frame{Domain: channels.Motion, Seq: seq, PTS: rawFrame.PTS, Data: norm.Analyzer},
				HasParentPTS: true,
				ParentPTS:    rawFrame.PTS,
				Input:        handle,
			}); err != nil {
				recordErr(fmt.Errorf("motion %d: %w", i, err))
				return
			}
			if err := p.Wire.Submit(channels.Submission{
				Frame:        channels.Frame{Domain: channels.Video, Seq: seq, PTS: rawFrame.PTS, Data: norm.Analyzer},
				HasParentPTS: true,
				ParentPTS:    rawFrame.PTS,
				Input:        handle,
			}); err != nil {
				recordErr(fmt.Errorf("video %d: %w", i, err))
				return
			}
		}
	}()

	// Channel 7: Stills
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i, st := range w.Stills {
			seq := uint64(i)
			p.noteSubmit(channels.Still, seq)
			if err := submitWithRetry(ctx, func() error {
				return picture.SubmitStill(p.Wire.Session(), seq, st, 0)
			}); err != nil {
				recordErr(fmt.Errorf("still %d: %w", i, err))
				return
			}
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		_, _ = p.Wire.CloseAndSeal(ctx)
		return ProfileReport{}, err
	}

	if _, err := p.Wire.CloseAndSeal(ctx); err != nil {
		return ProfileReport{}, err
	}
	return p.BuildReport(), nil
}

// RunWorkloadOrdered submits the exact same eight-channel workload in a fixed
// deterministic interleaved order (round-robin across channels), seals the
// epoch cleanly, and returns a reproducible ProfileReport for matched profile
// 0/1/4/5 comparisons.
func (p *EightChannelPeer) RunWorkloadOrdered(ctx context.Context, w Workload) (ProfileReport, error) {
	maxSteps := max(len(w.Dialogue), len(w.Routing), len(w.Captions), len(w.AudioPCM), len(w.Video), len(w.Stills))
	for i := range maxSteps {
		if i < len(w.Dialogue) {
			seq := uint64(i)
			p.noteSubmit(channels.Dialogue, seq)
			if err := submitWithRetry(ctx, func() error {
				return p.Wire.Submit(channels.Submission{
					Frame: channels.Frame{
						Domain: channels.Dialogue,
						Seq:    seq,
						PTS:    time.Duration(i*50) * time.Millisecond,
						Data:   []byte(w.Dialogue[i]),
					},
					Meta: channels.RevisionMeta{MessageID: fmt.Sprintf("dlg-%d", i), Final: true},
				})
			}); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, fmt.Errorf("ordered dialogue %d: %w", i, err)
			}
		}
		if i < len(w.Routing) {
			seq := uint64(i)
			p.noteSubmit(channels.Routing, seq)
			if err := submitWithRetry(ctx, func() error {
				return p.Wire.Submit(channels.Submission{
					Frame: channels.Frame{
						Domain: channels.Routing,
						Seq:    seq,
						PTS:    time.Duration(i*50) * time.Millisecond,
						Data:   w.Routing[i],
					},
					Meta: channels.RevisionMeta{MessageID: fmt.Sprintf("rt-%d", i), Final: true},
				})
			}); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, fmt.Errorf("ordered routing %d: %w", i, err)
			}
		}
		if i < len(w.Captions) {
			cue := w.Captions[i]
			raw, err := text.MarshalCaptionCue(cue)
			if err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, err
			}
			seq := uint64(i)
			p.noteSubmit(channels.Captions, seq)
			if err := submitWithRetry(ctx, func() error {
				return p.Wire.Submit(channels.Submission{
					Frame: channels.Frame{
						Domain: channels.Captions,
						Seq:    seq,
						PTS:    cue.StartPTS,
						Data:   raw,
					},
					Meta: cue.RevisionMeta(),
				})
			}); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, fmt.Errorf("ordered captions %d: %w", i, err)
			}
		}
		if i < len(w.AudioPCM) {
			seq := uint64(i)
			if err := waitHeadroom(ctx, p.Wire.Session(), channels.Noise, 2); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, err
			}
			if err := waitHeadroom(ctx, p.Wire.Session(), channels.Audio, 2); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, err
			}
			p.noteSubmit(channels.Audio, seq)
			p.noteSubmit(channels.Noise, seq)
			if err := audio.SubmitHop(p.Wire.Session(), seq, w.AudioPCM[i], 0); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, fmt.Errorf("ordered audio hop %d: %w", i, err)
			}
		}
		if i < len(w.Video) {
			rawFrame := w.Video[i]
			seq := uint64(i)
			norm, err := picture.Normalize(rawFrame)
			if err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, err
			}
			if err := waitHeadroom(ctx, p.Wire.Session(), channels.Motion, 1); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, err
			}
			if err := waitHeadroom(ctx, p.Wire.Session(), channels.Video, 1); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, err
			}
			p.noteSubmit(channels.Video, seq)
			p.noteSubmit(channels.Motion, seq)
			handle := channels.InputHandle{ID: seq, Size: len(norm.Original.Data), Ref: norm}
			if err := p.Wire.Submit(channels.Submission{
				Frame:        channels.Frame{Domain: channels.Motion, Seq: seq, PTS: rawFrame.PTS, Data: norm.Analyzer},
				HasParentPTS: true,
				ParentPTS:    rawFrame.PTS,
				Input:        handle,
			}); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, fmt.Errorf("ordered motion %d: %w", i, err)
			}
			if err := p.Wire.Submit(channels.Submission{
				Frame:        channels.Frame{Domain: channels.Video, Seq: seq, PTS: rawFrame.PTS, Data: norm.Analyzer},
				HasParentPTS: true,
				ParentPTS:    rawFrame.PTS,
				Input:        handle,
			}); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, fmt.Errorf("ordered video %d: %w", i, err)
			}
		}
		if i < len(w.Stills) {
			seq := uint64(i)
			p.noteSubmit(channels.Still, seq)
			if err := submitWithRetry(ctx, func() error {
				return picture.SubmitStill(p.Wire.Session(), seq, w.Stills[i], 0)
			}); err != nil {
				_, _ = p.Wire.CloseAndSeal(ctx)
				return ProfileReport{}, fmt.Errorf("ordered still %d: %w", i, err)
			}
		}
	}
	if _, err := p.Wire.CloseAndSeal(ctx); err != nil {
		return ProfileReport{}, err
	}
	return p.BuildReport(), nil
}

// BuildReport assembles a verified counts-only ProfileReport after CloseAndSeal.
func (p *EightChannelPeer) BuildReport() ProfileReport {
	wm := p.Wire.Metrics()
	cfg := channels.Production()
	txPool := p.Wire.Sender().Pool()
	rxPool := p.Receiver.Receiver().Pool()
	aggPool := txPool.Stats()

	p.mu.Lock()
	defer p.mu.Unlock()

	var allProc, allE2E []time.Duration
	var byDomain [channels.Count]DomainReport
	for d := range channels.Count {
		sm := wm.Session.Sources[d]
		ds, _ := txPool.DomainStats(uint8(d))
		allProc = append(allProc, p.procSamples[d]...)
		allE2E = append(allE2E, p.e2eSamples[d]...)
		byDomain[d] = DomainReport{
			Domain:          d,
			Name:            cfg.Sources[d].Name,
			Submitted:       sm.Submitted,
			Accepted:        sm.Accepted,
			Retried:         sm.Retried,
			Bypassed:        sm.Bypassed,
			Discarded:       sm.Discarded,
			Dropped:         sm.Dropped,
			Delivered:       sm.Delivered,
			Failed:          sm.Failed,
			RejectedInput:   sm.RejectedInput,
			QueueFull:       sm.QueueFull,
			DeadlineMisses:  sm.DeadlineMisses,
			AnalyzeMisses:   sm.AnalyzeMisses,
			CommitMisses:    sm.CommitMisses,
			Discontinuities: sm.Discontinuities,
			QueueHighWater:  sm.QueueHighWater,
			Processing:      ComputeLatencySummary(p.procSamples[d]),
			EndToEnd:        ComputeLatencySummary(p.e2eSamples[d]),
			PoolOccupied:    ds.Occupied,
			PoolPeak:        ds.Peak,
			PoolAdmits:      ds.Admits,
			PoolHits:        ds.Hits,
			PoolEvicts:      ds.Evicts,
			PoolSkipped:     ds.Skipped,
			PoolUpdates:     ds.Updates,
		}
	}

	missing := uint64(0)
	if wm.WindowsSent > p.exactMatches {
		missing = wm.WindowsSent - p.exactMatches
	}
	audioFallback := 0.0
	if p.audioTotal > 0 {
		audioFallback = float64(p.audioBypassed) / float64(p.audioTotal)
	}
	videoFallback := 0.0
	if p.videoTotal > 0 {
		videoFallback = float64(p.videoBypassed) / float64(p.videoTotal)
	}

	return ProfileReport{
		Profile:           wm.Profile,
		Name:              codec.ProfileName(wm.Profile),
		DisableMask:       p.Wire.EffectiveSettings().DisableMask,
		Windows:           wm.WindowsSent,
		DirectWindows:     wm.DirectWindows,
		PhraseWindows:     wm.PhraseWindows,
		Packets:           wm.PacketsSent,
		Seals:             wm.SealsSent,
		SignedBytes:       wm.SignedBytes,
		PoolMemoryBytes:   wm.PoolMemoryBytes,
		TotalAdmits:       aggPool.Admits,
		TotalHits:         aggPool.Hits,
		TotalEvicts:       aggPool.Evicts,
		TotalSkipped:      aggPool.Skipped,
		Processing:        ComputeLatencySummary(allProc),
		EndToEnd:          ComputeLatencySummary(allE2E),
		AudioFallbackRate: audioFallback,
		VideoFallbackRate: videoFallback,
		ExactIDMatches:    p.exactMatches,
		MissingCount:      missing,
		DuplicateCount:    p.duplicates,
		TagMatched:        txPool.Tag() == rxPool.Tag(),
		LedgerActiveAfter: wm.Session.LedgerActive,
		ByDomain:          byDomain,
	}
}

// DecodedWindow returns the Receiver-reconstructed token IDs for (domain, wireSourceSeq).
func (p *EightChannelPeer) DecodedWindow(d channels.Domain, wireSourceSeq uint64) ([]uint32, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ids, ok := p.rxDecoded[windowKey{domain: d, seq: wireSourceSeq}]
	return slices.Clone(ids), ok
}

// ParentPTSFor returns the authenticated ParentPTS received for (domain, wireSourceSeq).
func (p *EightChannelPeer) ParentPTSFor(d channels.Domain, wireSourceSeq uint64) (time.Duration, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pts, ok := p.rxParentPTS[windowKey{domain: d, seq: wireSourceSeq}]
	return pts, ok
}

// RunProfileComparison executes the identical workload across Profiles 0, 1, 4,
// and 5, populating FixedBaselineBytes, CompressionRatio, and ByteSavingsPct
// relative to Profile 0 (fixed words).
func RunProfileComparison(ctx context.Context, w Workload) ([]ProfileReport, error) {
	order := []uint8{
		codec.ProfileFixed,
		codec.ProfilePacked,
		codec.ProfileSharedGated,
		codec.ProfileEqualGated,
	}
	reports := make([]ProfileReport, 0, len(order))
	var fixedBytes uint64
	for _, prof := range order {
		mask, err := ProfileDisableMask(prof)
		if err != nil {
			return nil, err
		}
		// Run comparison serially (Disable.Async: true) with deterministic ordered
		// submissions so packet order and vocabulary learning across profiles
		// 0, 1, 4, 5 are 100% reproducible.
		mask.Async = true
		peer, err := NewEightChannelPeer(ctx, PeerConfig{
			Epoch:   1,
			Disable: mask,
		})
		if err != nil {
			return nil, err
		}
		rep, err := peer.RunWorkloadOrdered(ctx, w)
		if err != nil {
			return nil, err
		}
		if prof == codec.ProfileFixed {
			fixedBytes = rep.SignedBytes
		}
		reports = append(reports, rep)
	}
	for i := range reports {
		reports[i].FixedBaselineBytes = fixedBytes
		if fixedBytes > 0 {
			reports[i].CompressionRatio = float64(reports[i].SignedBytes) / float64(fixedBytes)
			reports[i].ByteSavingsPct = (1.0 - reports[i].CompressionRatio) * 100.0
		}
	}
	return reports, nil
}

// EvaluateAudioQuality measures real audio restoration quality (clipping repair
// recall & squared-error reduction, clean-passage preservation, loud opening
// without quiet reference, verified quiet-reference denoising, true-peak
// headroom, causal vs centered added delay, and exact original bypass).
func EvaluateAudioQuality(ctx context.Context) (AudioQualitySummary, error) {
	// 1. Loud opening without quiet reference: skips denoising safely, keeps clipping repair.
	loudPipe, err := audio.NewPipeline(audio.DefaultConfig())
	if err != nil {
		return AudioQualitySummary{}, err
	}
	loud := make([]float32, audio.HopFrames*4*2)
	for i := range len(loud) / 2 {
		t := float64(i) / float64(audio.SampleRate)
		v := float32(0.55 * math.Sin(2*math.Pi*440*t))
		loud[2*i] = v
		loud[2*i+1] = v
	}
	_, loudStats, err := loudPipe.RestoreSegment(ctx, loud)
	if err != nil {
		return AudioQualitySummary{}, err
	}
	_, hasQuiet := loudPipe.QuietRef()
	loudSafe := !hasQuiet && !loudStats.Denoised && !loudStats.Bypassed

	// 2. Known hard clipping repair vs clean ground-truth sine wave (600 Hz so
	//    flat clipped peaks stay well inside MaxClipRun = 48 frames at 44.1 kHz).
	const clipFrames = audio.HopFrames * 8
	clean := make([]float32, clipFrames*2)
	clipped := make([]float32, clipFrames*2)
	clipCount := 0
	for i := range clipFrames {
		t := float64(i) / float64(audio.SampleRate)
		v := 0.95 * math.Sin(2*math.Pi*600*t)
		clean[2*i] = float32(v)
		clean[2*i+1] = float32(v)
		c := v
		if c > 0.72 {
			c = 0.72
			clipCount += 2
		} else if c < -0.72 {
			c = -0.72
			clipCount += 2
		}
		clipped[2*i] = float32(c)
		clipped[2*i+1] = float32(c)
	}
	clipRestorer, err := audio.NewRestorer(audio.DefaultRestoreConfig())
	if err != nil {
		return AudioQualitySummary{}, err
	}
	repaired, repStats, err := clipRestorer.Restore(ctx, clipped, nil)
	if err != nil {
		return AudioQualitySummary{}, err
	}
	var errBefore, errAfter float64
	for i := range clean {
		db := float64(clipped[i] - clean[i])
		da := float64(repaired[i] - clean[i])
		errBefore += db * db
		errAfter += da * da
	}
	sqRedDB := 0.0
	if errBefore > 0 && errAfter > 0 {
		sqRedDB = 10.0 * math.Log10(errBefore/errAfter)
	}
	recall := 0.0
	if clipCount > 0 {
		recall = float64(repStats.ClippedDetected) / float64(clipCount)
	}

	// 3. Unaffected clean passage edit rate.
	unclipped := make([]float32, clipFrames*2)
	for i := range clipFrames {
		t := float64(i) / float64(audio.SampleRate)
		v := float32(0.45 * math.Sin(2*math.Pi*440*t))
		unclipped[2*i] = v
		unclipped[2*i+1] = v
	}
	cleanOut, _, err := clipRestorer.Restore(ctx, unclipped, nil)
	if err != nil {
		return AudioQualitySummary{}, err
	}
	editedSamples := 0
	for i := range unclipped {
		if math.Abs(float64(cleanOut[i]-unclipped[i])) > 1e-6 {
			editedSamples++
		}
	}
	unaffectedFrac := float64(editedSamples) / float64(len(unclipped))

	// 4. Verified quiet-reference noise floor reduction.
	mon, err := audio.NewNoiseMonitor(spectral.ModeCausal)
	if err != nil {
		return AudioQualitySummary{}, err
	}
	quiet := make([]float32, audio.HopFrames*6*2)
	for i := range len(quiet) / 2 {
		// Stationary deterministic broadband low-level hiss (~-48 dBFS).
		h1 := float32(0.004 * math.Sin(float64(i)*1.37+float64(i%13)))
		h2 := float32(0.004 * math.Cos(float64(i)*1.73+float64(i%11)))
		quiet[2*i] = h1
		quiet[2*i+1] = h2
	}
	if _, err := mon.PushFrames(quiet); err != nil {
		return AudioQualitySummary{}, err
	}
	qref, ok := mon.QuietRef()
	if !ok || !qref.Verified {
		return AudioQualitySummary{}, errors.New("verify: expected verified QuietReference on stationary quiet passage")
	}
	denRestorer, err := audio.NewRestorer(audio.DefaultRestoreConfig())
	if err != nil {
		return AudioQualitySummary{}, err
	}
	denoised, denStats, err := denRestorer.Restore(ctx, quiet, &qref)
	if err != nil {
		return AudioQualitySummary{}, err
	}
	rmsDB := func(s []float32) float64 {
		var sum float64
		for _, v := range s {
			sum += float64(v) * float64(v)
		}
		rms := math.Sqrt(sum / float64(max(1, len(s))))
		return 20.0 * math.Log10(max(1e-12, rms))
	}

	// 5. Bypass verification (off-switch returns bit-exact original PCM).
	denRestorer.SetEnabled(false)
	bypOut, bypStats, err := denRestorer.Restore(ctx, unclipped, &qref)
	if err != nil {
		return AudioQualitySummary{}, err
	}
	bypassExact := bypStats.Bypassed && bytes.Equal(EncodeStereoPCMBytes(bypOut), EncodeStereoPCMBytes(unclipped))

	// 6. Causal vs centered delay measurement.
	causalPipe, err := audio.NewPipeline(audio.DefaultConfig())
	if err != nil {
		return AudioQualitySummary{}, err
	}
	centeredCfg := audio.DefaultConfig()
	centeredCfg.Mode = spectral.ModeCentered
	centeredPipe, err := audio.NewPipeline(centeredCfg)
	if err != nil {
		return AudioQualitySummary{}, err
	}

	return AudioQualitySummary{
		ClippedDetected:           repStats.ClippedDetected,
		ClippedRepaired:           repStats.ClippedRepaired,
		ClippingRecall:            recall,
		UnaffectedEditedFrac:      unaffectedFrac,
		SqErrorReductionDB:        sqRedDB,
		NoiseFloorBeforeDB:        rmsDB(quiet),
		NoiseFloorAfterDB:         rmsDB(denoised),
		TruePeakBeforeDB:          repStats.TruePeakBeforeDB,
		TruePeakAfterDB:           repStats.TruePeakAfterDB,
		GainAppliedDB:             denStats.GainAppliedDB,
		CausalAddedDelayMS:        float64(causalPipe.AddedDelay()) / float64(time.Millisecond),
		CenteredLookaheadMS:       float64(centeredPipe.AddedDelay()) / float64(time.Millisecond),
		LoudOpeningNoQuietRefSafe: loudSafe,
		BypassBitExact:            bypassExact,
	}, nil
}

// EvaluateVideoQuality runs matched plain-scaler, legacy Filter.Apply, and
// production causal Enhancer comparisons across aligned 720p frames.
func EvaluateVideoQuality(ctx context.Context) (VideoQualitySummary, error) {
	refs := make([]picture.RawFrame, 4)
	inputs := make([]picture.RawFrame, 4)
	for i := range refs {
		f := SyntheticPictureFrame(picture.AnalyzerWidth, picture.AnalyzerHeight, picture.BT709Limited(), i, 124)
		f.Seq = uint64(i)
		f.PTS = time.Duration(i) * 40 * time.Millisecond
		refs[i] = f
		inputs[i] = f.Clone()
	}
	rep, err := picture.CompareEnhancers(ctx, picture.DefaultModel(), refs, inputs)
	if err != nil {
		return VideoQualitySummary{}, err
	}
	return VideoQualitySummary{
		Frames:               rep.Frames,
		PlainPSNR:            rep.PlainScaler.PSNR,
		PlainSSIM:            rep.PlainScaler.SSIM,
		LegacyPSNR:           rep.LegacyFilter.PSNR,
		LegacySSIM:           rep.LegacyFilter.SSIM,
		LegacyMeanLumaBias:   rep.LegacyFilter.MeanLumaBias,
		LegacyFlicker:        rep.LegacyTemporal.MeanFlicker,
		CandidatePSNR:        rep.CandidateEnhancer.PSNR,
		CandidateSSIM:        rep.CandidateEnhancer.SSIM,
		CandidateLumaBias:    rep.CandidateEnhancer.MeanLumaBias,
		CandidateFlicker:     rep.CandidateTemporal.MeanFlicker,
		ChromaBitExact:       rep.CandidateEnhancer.ChromaBitExact,
		CandidateBeatsLegacy: rep.CandidateBeatsLegacy,
	}, nil
}
