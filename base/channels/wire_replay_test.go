package channels

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/base/codec"
)

func TestItemCWireSessionFullRecoveryReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	t.Run("auto_seals_and_flush_seal", func(t *testing.T) {
		author, pub := testAuthorIdentity(t, "wire-replay-full")
		cfg := Production()
		p := HandshakeParamsFor(cfg, cfg.Target, 1)
		p.SealInterval = 2
		agreed, err := codec.Negotiate(p, p)
		if err != nil {
			t.Fatalf("codec.Negotiate() failed: %v", err)
		}

		var liveRaw [][]byte
		var liveKinds []uint8
		ws, err := StartWireSession(ctx, edgeWordAnalyzers(), WireOptions{
			Session: SessionOptions{Epoch: 1, Disable: Features{Async: true}},
			Author:  author,
			Agreed:  agreed,
			OnWire: func(_ context.Context, raw []byte, emit WireEmit) error {
				liveRaw = append(liveRaw, slices.Clone(raw))
				liveKinds = append(liveKinds, emit.Kind)
				return nil
			},
		})
		if err != nil {
			t.Fatalf("StartWireSession() failed: %v", err)
		}
		defer ws.Close()

		for seq := range uint64(5) {
			if err := ws.SubmitFrame(frame(Dialogue, seq)); err != nil {
				t.Fatalf("ws.SubmitFrame(%d) failed: %v", seq, err)
			}
		}
		if _, err := ws.FlushSeal(ctx); err != nil {
			t.Fatalf("ws.FlushSeal() failed: %v", err)
		}

		wantKinds := []uint8{
			codec.FrameKindPacket, codec.FrameKindPacket, codec.FrameKindSeal,
			codec.FrameKindPacket, codec.FrameKindPacket, codec.FrameKindSeal,
			codec.FrameKindPacket, codec.FrameKindSeal,
		}
		if !slices.Equal(liveKinds, wantKinds) {
			t.Fatalf("live OnWire kinds = %v, want %v", liveKinds, wantKinds)
		}

		// Retransmit remains strictly packet-only.
		pktOnly, err := ws.Retransmit(0)
		if err != nil {
			t.Fatalf("ws.Retransmit(0) failed: %v", err)
		}
		if len(pktOnly) != 5 {
			t.Fatalf("ws.Retransmit(0) count = %d, want 5 packet frames only", len(pktOnly))
		}

		metricsBefore := ws.Metrics()
		tagBefore := ws.Sender().Pool().Tag()

		// Full-recovery paginated ReplayWire must reproduce all 8 emitted wire frames byte-for-byte.
		var replayed []codec.RetransmitRecord
		cur := codec.WireCursor{Epoch: 1}
		for {
			batch, err := ws.ReplayWire(cur, 3)
			if err != nil {
				t.Fatalf("ws.ReplayWire(%+v, 3) failed: %v", cur, err)
			}
			replayed = append(replayed, batch.Records...)
			if !batch.HasMore {
				break
			}
			cur = batch.Next
		}
		if len(replayed) != len(liveRaw) {
			t.Fatalf("ws.ReplayWire total = %d, want %d", len(replayed), len(liveRaw))
		}

		wrFresh, err := NewWireReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewWireReceiver() failed: %v", err)
		}
		for i, rec := range replayed {
			if !bytes.Equal(rec.Raw, liveRaw[i]) {
				t.Fatalf("ws.ReplayWire[%d].Raw != liveRaw[%d]", i, i)
			}
			if _, err := wrFresh.Receive(rec.Raw); err != nil {
				t.Fatalf("wrFresh.Receive(replay[%d]) failed: %v", i, err)
			}
		}

		sealedSeq, hasSealed := wrFresh.Receiver().SealedSeq()
		if !hasSealed || sealedSeq != 4 || wrFresh.Receiver().ProvisionalCount() != 0 {
			t.Fatalf("wrFresh seal state = (sealedSeq=%d, hasSealed=%v, prov=%d), want (4, true, 0)",
				sealedSeq, hasSealed, wrFresh.Receiver().ProvisionalCount())
		}
		if wrFresh.Receiver().Pool().Tag() != tagBefore {
			t.Fatalf("wrFresh.Pool().Tag() = %x, want %x", wrFresh.Receiver().Pool().Tag(), tagBefore)
		}
		if ws.Metrics().SignedBytes != metricsBefore.SignedBytes || ws.Sender().Pool().Tag() != tagBefore {
			t.Fatalf("ws.ReplayWire mutated session metrics or sender pool")
		}
	})

	t.Run("seal_only_loss_checkpoint_recovery", func(t *testing.T) {
		author, pub := testAuthorIdentity(t, "wire-seal-loss")
		cfg := Production()
		p := HandshakeParamsFor(cfg, cfg.Target, 1)
		p.SealInterval = 2
		agreed, err := codec.Negotiate(p, p)
		if err != nil {
			t.Fatalf("codec.Negotiate() failed: %v", err)
		}

		wr, err := NewWireReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewWireReceiver() failed: %v", err)
		}
		dropAfterIdx := 5 // deliver seg0(pkt0,pkt1,seal0) and seg1 packets(pkt2,pkt3), drop seal1 and rest
		var wireIdx int
		ws, err := StartWireSession(ctx, edgeWordAnalyzers(), WireOptions{
			Session: SessionOptions{Epoch: 1, Disable: Features{Async: true}},
			Author:  author,
			Agreed:  agreed,
			OnWire: func(_ context.Context, raw []byte, _ WireEmit) error {
				idx := wireIdx
				wireIdx++
				if idx < dropAfterIdx {
					_, err := wr.Receive(raw)
					return err
				}
				return nil
			},
		})
		if err != nil {
			t.Fatalf("StartWireSession() failed: %v", err)
		}
		defer ws.Close()

		for seq := range uint64(5) {
			if err := ws.SubmitFrame(frame(Dialogue, seq)); err != nil {
				t.Fatalf("ws.SubmitFrame(%d) failed: %v", seq, err)
			}
		}
		if _, err := ws.FlushSeal(ctx); err != nil {
			t.Fatalf("ws.FlushSeal() failed: %v", err)
		}

		cp := wr.Checkpoint()
		if cp.NextStreamSeq != 4 || cp.Segment != 1 || cp.ProvisionalCount != 2 {
			t.Fatalf("wr.Checkpoint() = %+v, want NextStreamSeq=4 Segment=1 ProvisionalCount=2", cp)
		}
		batch, err := ws.ReplayFromCheckpoint(cp, 0)
		if err != nil {
			t.Fatalf("ws.ReplayFromCheckpoint(%+v) failed: %v", cp, err)
		}
		if len(batch.Records) != 3 || batch.Records[0].Kind != codec.FrameKindSeal {
			t.Fatalf("ReplayFromCheckpoint returned %d records starting with kind %v, want [seal1, pkt4, seal2]",
				len(batch.Records), batch.Records[0].Kind)
		}
		for i, rec := range batch.Records {
			if _, err := wr.Receive(rec.Raw); err != nil {
				t.Fatalf("wr.Receive(recovery[%d]) failed: %v", i, err)
			}
		}
		sealedSeq, hasSealed := wr.Receiver().SealedSeq()
		if !hasSealed || sealedSeq != 4 || wr.Receiver().ProvisionalCount() != 0 || wr.Receiver().Pool().Tag() != ws.Sender().Pool().Tag() {
			t.Fatalf("post-recovery wr = (sealedSeq=%d hasSealed=%v prov=%d tag=%x), want (4, true, 0, %x)",
				sealedSeq, hasSealed, wr.Receiver().ProvisionalCount(), wr.Receiver().Pool().Tag(), ws.Sender().Pool().Tag())
		}
	})

	t.Run("pruned_checkpoint_errors", func(t *testing.T) {
		author, pub := testAuthorIdentity(t, "wire-pruned")
		cfg := Production()
		p := HandshakeParamsFor(cfg, cfg.Target, 1)
		p.SealInterval = 2
		agreed, err := codec.Negotiate(p, p)
		if err != nil {
			t.Fatalf("codec.Negotiate() failed: %v", err)
		}
		rb, err := codec.NewRetransmitBufferWithCap(1, "", 3)
		if err != nil {
			t.Fatalf("NewRetransmitBufferWithCap(3) failed: %v", err)
		}
		ws, err := StartWireSession(ctx, edgeWordAnalyzers(), WireOptions{
			Session: SessionOptions{Epoch: 1, Disable: Features{Async: true}},
			Author:  author,
			Agreed:  agreed,
			Queue:   rb,
		})
		if err != nil {
			t.Fatalf("StartWireSession() failed: %v", err)
		}
		defer ws.Close()

		for seq := range uint64(4) {
			if err := ws.SubmitFrame(frame(Dialogue, seq)); err != nil {
				t.Fatalf("ws.SubmitFrame(%d) failed: %v", seq, err)
			}
		}

		wrFresh, err := NewWireReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewWireReceiver() failed: %v", err)
		}
		if _, err := ws.ReplayFromCheckpoint(wrFresh.Checkpoint(), 0); !errors.Is(err, codec.ErrReplayPruned) {
			t.Fatalf("ws.ReplayFromCheckpoint(fresh) = %v, want %v", err, codec.ErrReplayPruned)
		}
	})
}
