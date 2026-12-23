package verify_test

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/base/channels/text"
	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/cogitamus/media/audio"
	"github.com/WillBeebe/fari/wire/million"
	"github.com/WillBeebe/nexum/v3/nex"
)

// TestTwoPeerPureWireMetadataFixture exercises all five Item E scenarios across
// a strict two-peer boundary where the receiver observes ONLY delivered wire
// bytes and negotiated session parameters (zero OnWire/WireEmit/Ledger side
// channels).
func TestTwoPeerPureWireMetadataFixture(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	author, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := author.Public()
	if err != nil {
		t.Fatal(err)
	}

	byteCodec := text.NewByteCodec()
	cfg := channels.Production()
	params, err := text.HandshakeParamsFor(cfg, cfg.Target, 1, byteCodec)
	if err != nil {
		t.Fatal(err)
	}
	agreed, err := codec.Negotiate(params, params)
	if err != nil {
		t.Fatal(err)
	}

	sendDlg, err := text.NewDialogueAdapter(byteCodec)
	if err != nil {
		t.Fatal(err)
	}
	sendCap, err := text.NewCaptionsAdapter(byteCodec, nil)
	if err != nil {
		t.Fatal(err)
	}

	var analyzers [channels.Count]channels.Analyze
	analyzers[channels.Dialogue] = sendDlg.Analyze
	analyzers[channels.Routing] = func(_ context.Context, _ channels.Frame) ([]uint32, error) {
		return make([]uint32, million.Lanes), nil
	}
	analyzers[channels.Captions] = sendCap.Analyze
	// Strict audio sample-level validation rejects NaN PCM so skipped seq creates a sender-local gap.
	analyzers[channels.Audio] = func(_ context.Context, f channels.Frame) ([]uint32, error) {
		for i := 0; i+4 <= len(f.Data); i += 4 {
			v := math.Float32frombits(binary.LittleEndian.Uint32(f.Data[i : i+4]))
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return nil, audio.ErrInvalidPCM
			}
		}
		return make([]uint32, million.Lanes), nil
	}
	analyzers[channels.Noise] = func(_ context.Context, _ channels.Frame) ([]uint32, error) {
		return make([]uint32, million.Lanes), nil
	}
	analyzers[channels.Video] = func(_ context.Context, f channels.Frame) ([]uint32, error) {
		out := make([]uint32, 144*million.Lanes)
		if len(f.Data) > 0 {
			out[0] = uint32(f.Data[0])
		}
		return out, nil
	}
	analyzers[channels.Motion] = func(_ context.Context, f channels.Frame) ([]uint32, error) {
		out := make([]uint32, million.Lanes)
		if len(f.Data) > 0 {
			out[0] = uint32(f.Data[0])
		}
		return out, nil
	}
	analyzers[channels.Still] = func(_ context.Context, _ channels.Frame) ([]uint32, error) {
		return make([]uint32, 144*million.Lanes), nil
	}

	// Pure wire capture: OnWire strips WireEmit/Meta and transmits raw wire bytes ONLY.
	var wireBytes [][]byte
	ws, err := text.StartTypedWireSession(ctx, byteCodec, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreed,
		Budget:  96, // HeaderSizeV2 (60) + 36 bytes forces multi-packet transport fragmentation on long dialogue windows
		OnWire: func(_ context.Context, rawFrame []byte, _ channels.WireEmit) error {
			wireBytes = append(wireBytes, slices.Clone(rawFrame))
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Scenario (a): Skipped source sequence on Audio (seq 0 valid, seq 1 NaN skipped locally, seq 2 valid).
	validAudio := make([]byte, audio.HopFrames*audio.StereoFrameBytes)
	nanAudio := slices.Clone(validAudio)
	binary.LittleEndian.PutUint32(nanAudio[0:4], math.Float32bits(float32(math.NaN())))
	if err := ws.SubmitFrame(channels.Frame{Domain: channels.Audio, Seq: 0, PTS: 10 * time.Millisecond, Data: validAudio}); err != nil {
		t.Fatal(err)
	}
	if err := ws.SubmitFrame(channels.Frame{Domain: channels.Audio, Seq: 1, PTS: 20 * time.Millisecond, Data: nanAudio}); err != nil {
		t.Fatal(err)
	}
	if err := ws.SubmitFrame(channels.Frame{Domain: channels.Audio, Seq: 2, PTS: 30 * time.Millisecond, Data: validAudio}); err != nil {
		t.Fatal(err)
	}

	// Scenario (b): Two same-time captions with distinct CueIDs at identical PTS.
	cueLeftBytes, err := text.MarshalCaptionCue(text.CaptionCue{
		CueID:    "cue-left",
		StartPTS: time.Second,
		EndPTS:   3 * time.Second,
		Revision: 1,
		Final:    false,
		Text:     "Left channel",
	})
	if err != nil {
		t.Fatal(err)
	}
	cueRightBytes, err := text.MarshalCaptionCue(text.CaptionCue{
		CueID:    "cue-right",
		StartPTS: time.Second,
		EndPTS:   3 * time.Second,
		Revision: 1,
		Final:    false,
		Text:     "Right channel",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.SubmitFrame(channels.Frame{Domain: channels.Captions, Seq: 0, PTS: time.Second, Data: cueLeftBytes}); err != nil {
		t.Fatal(err)
	}
	if err := ws.SubmitFrame(channels.Frame{Domain: channels.Captions, Seq: 1, PTS: time.Second, Data: cueRightBytes}); err != nil {
		t.Fatal(err)
	}

	// Scenario (c): Caption correction / revision with full 64-bit application revision (> uint32 max).
	const appRev64 = (uint64(1) << 40) + 2
	corrDraftBytes, err := text.MarshalCaptionCue(text.CaptionCue{
		CueID:    "cue-corr",
		StartPTS: 2 * time.Second,
		EndPTS:   4 * time.Second,
		Revision: 1,
		Final:    false,
		Text:     "Helo",
	})
	if err != nil {
		t.Fatal(err)
	}
	corrFinalBytes, err := text.MarshalCaptionCue(text.CaptionCue{
		CueID:    "cue-corr",
		StartPTS: 2 * time.Second,
		EndPTS:   4 * time.Second,
		Revision: appRev64,
		Final:    true,
		Text:     "Hello corrected",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ws.SubmitFrame(channels.Frame{Domain: channels.Captions, Seq: 2, PTS: 2 * time.Second, Data: corrDraftBytes}); err != nil {
		t.Fatal(err)
	}
	if err := ws.SubmitFrame(channels.Frame{Domain: channels.Captions, Seq: 3, PTS: 2 * time.Second, Data: corrFinalBytes}); err != nil {
		t.Fatal(err)
	}

	// Scenario (d): Fragmented dialogue (long text exceeds Budget=96, causing transport fragmentation).
	longDialogue := "This dialogue message deliberately exceeds the 96-byte packet payload budget (60-byte v2 header plus 36 bytes of packed token payload) so the transport layer must fragment one logical window across multiple ordered signed packets with shared FragGroup and SourceSeq."
	if err := ws.SubmitFrame(channels.Frame{Domain: channels.Dialogue, Seq: 0, PTS: 500 * time.Millisecond, Data: []byte(longDialogue)}); err != nil {
		t.Fatal(err)
	}

	// Scenario (e): Paired Video + Motion with shared ParentPTS (and a separate unpaired frame sharing PTS only).
	const pairParentPTS = 40 * time.Millisecond
	if err := ws.Submit(channels.PairedSubmission(channels.Frame{Domain: channels.Video, Seq: 0, PTS: 40 * time.Millisecond, Data: []byte{77}}, pairParentPTS, channels.NewBytesHandle(9001, []byte{77}, nil, nil))); err != nil {
		t.Fatal(err)
	}
	if err := ws.Submit(channels.PairedSubmission(channels.Frame{Domain: channels.Motion, Seq: 0, PTS: 41 * time.Millisecond, Data: []byte{77}}, pairParentPTS, channels.NewBytesHandle(9001, []byte{77}, nil, nil))); err != nil {
		t.Fatal(err)
	}

	if _, err := ws.CloseAndSeal(ctx); err != nil {
		t.Fatal(err)
	}

	// Receiving end uses ONLY delivered wireBytes, pub, agreed, and textCodec.
	wr, err := text.NewTypedWireReceiver(pub, agreed, byteCodec)
	if err != nil {
		t.Fatal(err)
	}
	recvDlg, err := text.NewDialogueAdapter(byteCodec)
	if err != nil {
		t.Fatal(err)
	}
	recvCapTracker := text.NewCaptionTracker()
	recvCap, err := text.NewCaptionsAdapter(byteCodec, recvCapTracker)
	if err != nil {
		t.Fatal(err)
	}

	var (
		audioResults     []codec.RecvResult
		captionCues      []text.CaptionCue
		captionHeaders   []codec.RecvResult
		dialogueFrags    int
		recoveredDlgText string
		videoRes         *codec.RecvResult
		motionRes        *codec.RecvResult
	)
	for _, raw := range wireBytes {
		res, err := wr.Receive(raw)
		if err != nil {
			t.Fatalf("WireReceiver.Receive failed: %v", err)
		}
		if res.Kind != codec.FrameKindPacket {
			continue
		}
		if channels.Domain(res.Domain) == channels.Dialogue && !res.WindowComplete {
			dialogueFrags++
			continue
		}
		if !res.WindowComplete {
			continue
		}
		switch channels.Domain(res.Domain) {
		case channels.Audio:
			audioResults = append(audioResults, *res)
		case channels.Captions:
			rawBytes, err := text.DecodeWindow(recvCap.Codec(), res.PlainIDs)
			if err != nil {
				t.Fatalf("caption DecodeWindow: %v", err)
			}
			cue, err := text.ParseCaptionCue(rawBytes)
			if err != nil {
				t.Fatalf("ParseCaptionCue: %v", err)
			}
			if err := recvCapTracker.Apply(cue); err != nil {
				t.Fatalf("CaptionTracker.Apply: %v", err)
			}
			captionCues = append(captionCues, cue)
			captionHeaders = append(captionHeaders, *res)
		case channels.Dialogue:
			obs, err := recvDlg.Decode(res.PlainIDs)
			if err != nil {
				t.Fatalf("dialogue Decode: %v", err)
			}
			recoveredDlgText = obs.Text
		case channels.Video:
			r := *res
			videoRes = &r
		case channels.Motion:
			r := *res
			motionRes = &r
		}
	}

	// Verify Scenario (a): wire SourceSeq is contiguous [0, 1] (skipped sender LedgerSeq=1 is unavailable on wire).
	if len(audioResults) != 2 || audioResults[0].SourceSeq != 0 || audioResults[1].SourceSeq != 1 {
		t.Fatalf("expected contiguous wire SourceSeq [0,1] on Audio, got %+v", audioResults)
	}
	if audioResults[0].Revision != 1 || audioResults[1].Revision != 1 {
		t.Fatalf("expected constant transport session revision 1, got %d and %d", audioResults[0].Revision, audioResults[1].Revision)
	}

	// Verify Scenario (b) & (c): same-time distinct cues + 64-bit revision recovered cleanly from payload.
	if len(captionCues) != 4 {
		t.Fatalf("expected 4 recovered captions, got %d", len(captionCues))
	}
	if captionHeaders[0].PTS != captionHeaders[1].PTS || captionCues[0].CueID != "cue-left" || captionCues[1].CueID != "cue-right" {
		t.Fatalf("same-time cues not distinguished cleanly: cues=%+v", captionCues[:2])
	}
	if captionCues[3].CueID != "cue-corr" || captionCues[3].Revision != appRev64 || !captionCues[3].Final || captionCues[3].Text != "Hello corrected" {
		t.Fatalf("caption correction / 64-bit revision not recovered: %+v", captionCues[3])
	}
	if captionHeaders[3].Revision != 1 {
		t.Fatalf("64-bit app revision leaked into 32-bit transport header Revision=%d", captionHeaders[3].Revision)
	}
	// CaptionTracker preserves monotonicity and finality locally across revisions.
	if err := recvCapTracker.Apply(text.CaptionCue{CueID: "cue-corr", StartPTS: 2 * time.Second, EndPTS: 4 * time.Second, Revision: 2, Text: "stale"}); !errors.Is(err, text.ErrCaptionFinalized) {
		t.Fatalf("expected ErrCaptionFinalized on update after final appRev64, got %v", err)
	}
	if err := recvCapTracker.Apply(text.CaptionCue{CueID: "cue-left", StartPTS: time.Second, EndPTS: 3 * time.Second, Revision: 1, Text: "dup"}); !errors.Is(err, text.ErrStaleRevision) {
		t.Fatalf("expected ErrStaleRevision on duplicate non-final revision, got %v", err)
	}

	// Verify Scenario (d): fragmented dialogue reassembled purely from wire bytes.
	if dialogueFrags == 0 || recoveredDlgText != longDialogue {
		t.Fatalf("fragmented dialogue failed: frags=%d text=%q", dialogueFrags, recoveredDlgText)
	}

	// Verify Scenario (e): video/motion pair correlated strictly by explicit HasParentPTS + ParentPTS.
	if videoRes == nil || motionRes == nil {
		t.Fatalf("missing video/motion results: video=%+v motion=%+v", videoRes, motionRes)
	}
	pairedPTS, err := channels.PairWireResultsByParentPTS(*videoRes, *motionRes)
	if err != nil || pairedPTS != pairParentPTS {
		t.Fatalf("PairWireResultsByParentPTS failed: pts=%v err=%v", pairedPTS, err)
	}
	// Never assume capture/pair identity from PTS alone when FlagHasParentPTS is absent.
	if _, err := channels.PairWireResultsByParentPTS(
		codec.RecvResult{Domain: codec.DomainVideo, PTS: pairParentPTS.Nanoseconds(), HasParentPTS: false},
		codec.RecvResult{Domain: codec.DomainMotion, PTS: pairParentPTS.Nanoseconds(), HasParentPTS: false},
	); !errors.Is(err, channels.ErrMissingParentPTS) {
		t.Fatalf("expected ErrMissingParentPTS when HasParentPTS=false, got %v", err)
	}
}

// TestFragmentReassemblyRejectsMismatchedParentPTSMetadata probes the metadata
// consistency gap in codec.Receiver fragment reassembly when fragment 1 tampers
// with ParentPTS / FlagHasParentPTS across an otherwise continuous fragment group.
func TestFragmentReassemblyRejectsMismatchedParentPTSMetadata(t *testing.T) {
	author, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := author.Public()
	if err != nil {
		t.Fatal(err)
	}
	agreed, err := codec.Negotiate(codec.DefaultHandshakeParams(), codec.DefaultHandshakeParams())
	if err != nil {
		t.Fatal(err)
	}

	// Obtain exact segment StreamID and genesis PrevSealDigest from a real Sender packet.
	refTx, err := codec.NewSender(author, agreed, nil)
	if err != nil {
		t.Fatal(err)
	}
	refRes, err := refTx.SendWindow(codec.SendRequest{Domain: codec.DomainDialogue, IDs: []uint32{1, 2, 3}})
	if err != nil {
		t.Fatal(err)
	}
	refWF, err := codec.UnmarshalWireFrame(refRes.WireFrames[0])
	if err != nil {
		t.Fatal(err)
	}

	refEnv, err := codec.UnpackEnvelope(refWF.Packet.PayloadBytes)
	if err != nil {
		t.Fatal(err)
	}

	rx, err := codec.NewReceiver(pub, agreed)
	if err != nil {
		t.Fatal(err)
	}
	psb, err := nex.NewPacketStreamBuilder(author, refWF.Packet.StreamID, nex.PacketKindWork, 0, codec.MaxPayloadBytes)
	if err != nil {
		t.Fatal(err)
	}
	tagBefore := rx.Pool().Tag()
	ts0 := time.Unix(1700000000, 0).UTC()

	env0, err := codec.PackEnvelope(codec.Header{
		Version:   codec.EnvelopeVersion2,
		Domain:    codec.DomainDialogue,
		Profile:   agreed.Params.Profile,
		Flags:     codec.FlagHasParentPTS | codec.FlagFragmented,
		SourceSeq: 0,
		StreamSeq: 0,
		PTS:       500,
		ParentPTS: 400,
		Epoch:     1,
		Revision:  refEnv.Header.Revision,
		StateTag:  tagBefore,
		FragGroup: 7,
		FragIndex: 0,
		FragTotal: 2,
	}, []uint32{1, 2, 3}, codec.MaxPayloadBytes)
	if err != nil {
		t.Fatal(err)
	}
	pkt0, err := psb.AppendPacket(env0, ts0)
	if err != nil {
		t.Fatal(err)
	}
	raw0, err := codec.WireFrame{
		Kind:           codec.FrameKindPacket,
		Epoch:          1,
		Segment:        0,
		SegmentSeq:     0,
		StreamSeq:      0,
		PrevSealDigest: refWF.PrevSealDigest,
		Packet:         &pkt0,
	}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rx.Receive(raw0); err != nil {
		t.Fatalf("fragment 0 rejected unexpectedly: %v", err)
	}

	// Fragment 1 mutates ParentPTS and clears FlagHasParentPTS -> MUST fail with ErrInvalidEnvelope!
	env1, err := codec.PackEnvelope(codec.Header{
		Version:   codec.EnvelopeVersion2,
		Domain:    codec.DomainDialogue,
		Profile:   agreed.Params.Profile,
		Flags:     codec.FlagFragmented | codec.FlagFragmentEnd,
		SourceSeq: 0,
		StreamSeq: 1,
		PTS:       500,
		ParentPTS: 0,
		Epoch:     1,
		Revision:  refEnv.Header.Revision,
		StateTag:  tagBefore,
		FragGroup: 7,
		FragIndex: 1,
		FragTotal: 2,
	}, []uint32{4, 5, 6}, codec.MaxPayloadBytes)
	if err != nil {
		t.Fatal(err)
	}
	pkt1, err := psb.AppendPacket(env1, ts0.Add(time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	raw1, err := codec.WireFrame{
		Kind:           codec.FrameKindPacket,
		Epoch:          1,
		Segment:        0,
		SegmentSeq:     1,
		StreamSeq:      1,
		PrevSealDigest: refWF.PrevSealDigest,
		Packet:         &pkt1,
	}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if res, err := rx.Receive(raw1); !errors.Is(err, codec.ErrInvalidEnvelope) {
		t.Fatalf("fragment 1 with mismatched HasParentPTS/ParentPTS want ErrInvalidEnvelope, got res=%+v err=%v", res, err)
	}
}
