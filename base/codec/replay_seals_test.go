package codec

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/WillBeebe/nexum/v3/nex"
)

type failingQueueHooks struct {
	*RetransmitBuffer
	failEnqueueErr    error
	failMarkSealedErr error
	enqueueCalls      int
	markSealedCalls   int
}

func (f *failingQueueHooks) EnqueueBatch(records []RetransmitRecord) error {
	f.enqueueCalls++
	if f.failEnqueueErr != nil {
		err := f.failEnqueueErr
		f.failEnqueueErr = nil
		return err
	}
	return f.RetransmitBuffer.EnqueueBatch(records)
}

func (f *failingQueueHooks) MarkSealed(epoch, upTo uint64) error {
	f.markSealedCalls++
	if f.failMarkSealedErr != nil {
		err := f.failMarkSealedErr
		f.failMarkSealedErr = nil
		return err
	}
	return f.RetransmitBuffer.MarkSealed(epoch, upTo)
}

func frameKindsFromRaw(t *testing.T, frames [][]byte) []uint8 {
	t.Helper()
	kinds := make([]uint8, 0, len(frames))
	for i, raw := range frames {
		wf, err := UnmarshalWireFrame(raw)
		if err != nil {
			t.Fatalf("UnmarshalWireFrame(frame[%d]) failed: %v", i, err)
		}
		kinds = append(kinds, wf.Kind)
	}
	return kinds
}

func TestItemCPacketOnlySemanticsAndFullReplay(t *testing.T) {
	id, err := nex.NewIdentity()
	if err != nil {
		t.Fatalf("nex.NewIdentity() failed: %v", err)
	}
	pub, err := id.Public()
	if err != nil {
		t.Fatalf("id.Public() failed: %v", err)
	}

	t.Run("interval_1", func(t *testing.T) {
		p := DefaultHandshakeParams()
		p.SealInterval = 1
		agreed, err := Negotiate(p, p)
		if err != nil {
			t.Fatalf("Negotiate(SealInterval=1) failed: %v", err)
		}
		rb, err := NewRetransmitBuffer(1, "")
		if err != nil {
			t.Fatalf("NewRetransmitBuffer(1) failed: %v", err)
		}
		tx, err := NewSender(id, agreed, rb)
		if err != nil {
			t.Fatalf("NewSender() failed: %v", err)
		}

		var liveRaw [][]byte
		for i := range 3 {
			res, err := tx.SendWindow(SendRequest{
				Domain: DomainDialogue,
				IDs:    []uint32{uint32(10 + i), 20, 30},
			})
			if err != nil {
				t.Fatalf("tx.SendWindow(%d) failed: %v", i, err)
			}
			liveRaw = append(liveRaw, res.WireFrames...)
		}
		liveKinds := frameKindsFromRaw(t, liveRaw)
		wantLiveKinds := []uint8{FrameKindPacket, FrameKindSeal, FrameKindPacket, FrameKindSeal, FrameKindPacket, FrameKindSeal}
		if !slices.Equal(liveKinds, wantLiveKinds) {
			t.Fatalf("live FrameKinds = %v, want %v", liveKinds, wantLiveKinds)
		}

		// Legacy Get / Since / Retransmit stay strictly packet-only.
		pktOnly, err := tx.Retransmit(0)
		if err != nil {
			t.Fatalf("tx.Retransmit(0) failed: %v", err)
		}
		pktKinds := frameKindsFromRaw(t, pktOnly)
		wantPktKinds := []uint8{FrameKindPacket, FrameKindPacket, FrameKindPacket}
		if !slices.Equal(pktKinds, wantPktKinds) {
			t.Fatalf("tx.Retransmit(0) kinds = %v, want packet-only %v", pktKinds, wantPktKinds)
		}
		for seq := range uint64(3) {
			raw, ok := rb.Get(seq)
			if !ok {
				t.Fatalf("rb.Get(%d) = false, want true", seq)
			}
			wf, err := UnmarshalWireFrame(raw)
			if err != nil || wf.Kind != FrameKindPacket {
				t.Fatalf("rb.Get(%d) kind = %v, err=%v; want FrameKindPacket", seq, wf.Kind, err)
			}
		}

		// Feeding packet-only Retransmit(0) across segment boundaries fails fresh Receiver.
		rxPktOnly, err := NewReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewReceiver() failed: %v", err)
		}
		if _, err := rxPktOnly.Receive(pktOnly[0]); err != nil {
			t.Fatalf("rxPktOnly.Receive(pktOnly[0]) failed: %v", err)
		}
		if _, err := rxPktOnly.Receive(pktOnly[1]); !errors.Is(err, ErrOutOfOrderPacket) {
			t.Fatalf("rxPktOnly.Receive(pktOnly[1]) = %v, want %v when seals omitted", err, ErrOutOfOrderPacket)
		}

		// Snapshot Sender before ReplayWire to verify zero pool/cursor mutation.
		tagBefore := tx.Pool().Tag()
		seqBefore := tx.Pool().Seq()
		provBefore := tx.ProvisionalCount()
		sealedBefore, hasSealedBefore := tx.SealedSeq()

		// Paginate ReplayWire(limit=2) and verify byte-for-byte parity with liveWire.
		var replayed []RetransmitRecord
		cursor := WireCursor{Epoch: 1}
		for {
			batch, err := tx.ReplayWire(cursor, 2)
			if err != nil {
				t.Fatalf("tx.ReplayWire(%+v, 2) failed: %v", cursor, err)
			}
			replayed = append(replayed, batch.Records...)
			if !batch.HasMore {
				break
			}
			cursor = batch.Next
		}
		if len(replayed) != len(liveRaw) {
			t.Fatalf("ReplayWire count = %d, want %d", len(replayed), len(liveRaw))
		}
		rxFresh, err := NewReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewReceiver(fresh) failed: %v", err)
		}
		for i, rec := range replayed {
			if rec.WireSeq != uint64(i) {
				t.Fatalf("replayed[%d].WireSeq = %d, want %d", i, rec.WireSeq, i)
			}
			if !bytes.Equal(rec.Raw, liveRaw[i]) {
				t.Fatalf("replayed[%d].Raw != liveRaw[%d] (seal/packet must not regenerate)", i, i)
			}
			if !rec.Sealed {
				t.Fatalf("replayed[%d].Sealed = false, want true", i)
			}
			if _, err := rxFresh.Receive(rec.Raw); err != nil {
				t.Fatalf("rxFresh.Receive(replayed[%d]) failed: %v", i, err)
			}
		}

		sealedSeq, hasSealed := rxFresh.SealedSeq()
		if !hasSealed || sealedSeq != 2 || rxFresh.ProvisionalCount() != 0 || rxFresh.ExpectedStreamSeq() != 3 {
			t.Fatalf("rxFresh state = (sealedSeq=%d, hasSealed=%v, prov=%d, exp=%d), want (2, true, 0, 3)",
				sealedSeq, hasSealed, rxFresh.ProvisionalCount(), rxFresh.ExpectedStreamSeq())
		}
		if rxFresh.Pool().Tag() != tagBefore || rxFresh.Pool().Seq() != seqBefore {
			t.Fatalf("rxFresh pool = (tag=%x seq=%d), want (%x, %d)", rxFresh.Pool().Tag(), rxFresh.Pool().Seq(), tagBefore, seqBefore)
		}
		sealedAfter, hasSealedAfter := tx.SealedSeq()
		if tx.Pool().Tag() != tagBefore || tx.Pool().Seq() != seqBefore || tx.ProvisionalCount() != provBefore ||
			sealedAfter != sealedBefore || hasSealedAfter != hasSealedBefore {
			t.Fatalf("ReplayWire mutated Sender state")
		}
	})

	t.Run("interval_64_flush_seal", func(t *testing.T) {
		p := DefaultHandshakeParams()
		p.SealInterval = 64
		agreed, err := Negotiate(p, p)
		if err != nil {
			t.Fatalf("Negotiate(SealInterval=64) failed: %v", err)
		}
		tx, err := NewSender(id, agreed, nil)
		if err != nil {
			t.Fatalf("NewSender() failed: %v", err)
		}

		var liveRaw [][]byte
		for i := range 3 {
			res, err := tx.SendWindow(SendRequest{
				Domain: DomainDialogue,
				IDs:    []uint32{uint32(10 + i), 20, 30},
			})
			if err != nil {
				t.Fatalf("tx.SendWindow(%d) failed: %v", i, err)
			}
			liveRaw = append(liveRaw, res.WireFrames...)
		}
		sealRaw, err := tx.FlushSeal()
		if err != nil {
			t.Fatalf("tx.FlushSeal() failed: %v", err)
		}
		liveRaw = append(liveRaw, sealRaw)

		// Retransmit(0) stays packet-only (drops flushed seal).
		pktOnly, err := tx.Retransmit(0)
		if err != nil {
			t.Fatalf("tx.Retransmit(0) failed: %v", err)
		}
		pktKinds := frameKindsFromRaw(t, pktOnly)
		if !slices.Equal(pktKinds, []uint8{FrameKindPacket, FrameKindPacket, FrameKindPacket}) {
			t.Fatalf("tx.Retransmit(0) kinds = %v, want 3 packets only", pktKinds)
		}

		rxFresh, err := NewReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewReceiver() failed: %v", err)
		}
		batch, err := tx.ReplayFromCheckpoint(rxFresh.Checkpoint(), 0)
		if err != nil {
			t.Fatalf("tx.ReplayFromCheckpoint(fresh) failed: %v", err)
		}
		if len(batch.Records) != len(liveRaw) {
			t.Fatalf("ReplayFromCheckpoint len = %d, want %d", len(batch.Records), len(liveRaw))
		}
		for i, rec := range batch.Records {
			if !bytes.Equal(rec.Raw, liveRaw[i]) {
				t.Fatalf("ReplayFromCheckpoint[%d].Raw != liveRaw[%d]", i, i)
			}
			if _, err := rxFresh.Receive(rec.Raw); err != nil {
				t.Fatalf("rxFresh.Receive(record[%d]) failed: %v", i, err)
			}
		}
		sealedSeq, hasSealed := rxFresh.SealedSeq()
		if !hasSealed || sealedSeq != 2 || rxFresh.ProvisionalCount() != 0 {
			t.Fatalf("rxFresh state = (sealedSeq=%d, hasSealed=%v, prov=%d), want (2, true, 0)",
				sealedSeq, hasSealed, rxFresh.ProvisionalCount())
		}
		if rxFresh.Pool().Tag() != tx.Pool().Tag() {
			t.Fatalf("rxFresh.Pool().Tag() = %x, want %x", rxFresh.Pool().Tag(), tx.Pool().Tag())
		}
	})
}

func TestItemCSealOnlyLossRecoveryMultiSegment(t *testing.T) {
	id, err := nex.NewIdentity()
	if err != nil {
		t.Fatalf("nex.NewIdentity() failed: %v", err)
	}
	pub, err := id.Public()
	if err != nil {
		t.Fatalf("id.Public() failed: %v", err)
	}

	t.Run("auto_seal_only_loss", func(t *testing.T) {
		p := DefaultHandshakeParams()
		p.SealInterval = 1
		agreed, err := Negotiate(p, p)
		if err != nil {
			t.Fatalf("Negotiate() failed: %v", err)
		}
		tx, err := NewSender(id, agreed, nil)
		if err != nil {
			t.Fatalf("NewSender() failed: %v", err)
		}
		rx, err := NewReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewReceiver() failed: %v", err)
		}

		// Segment 0: packet 0 + seal 0 delivered cleanly.
		res0, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{1, 2, 3}})
		if err != nil {
			t.Fatalf("SendWindow(0) failed: %v", err)
		}
		for _, raw := range res0.WireFrames {
			if _, err := rx.Receive(raw); err != nil {
				t.Fatalf("rx.Receive(seg0) failed: %v", err)
			}
		}

		// Segment 1: packet 1 delivered cleanly, ONLY seal 1 dropped!
		res1, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{4, 5, 6}})
		if err != nil {
			t.Fatalf("SendWindow(1) failed: %v", err)
		}
		if _, err := rx.Receive(res1.WireFrames[0]); err != nil {
			t.Fatalf("rx.Receive(seg1 packet) failed: %v", err)
		}
		// Segments 2 and 3 sent on Sender while rx never got seal 1 or packets 2..3.
		res2, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{7, 8, 9}})
		if err != nil {
			t.Fatalf("SendWindow(2) failed: %v", err)
		}
		res3, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{10, 11, 12}})
		if err != nil {
			t.Fatalf("SendWindow(3) failed: %v", err)
		}

		// Packet-only Retransmit(rx.ExpectedStreamSeq()) starts at streamSeq 2 (misses seal 1 at streamSeq 1).
		pktTail, err := tx.Retransmit(rx.ExpectedStreamSeq())
		if err != nil {
			t.Fatalf("tx.Retransmit(%d) failed: %v", rx.ExpectedStreamSeq(), err)
		}
		if gotKinds := frameKindsFromRaw(t, pktTail); !slices.Equal(gotKinds, []uint8{FrameKindPacket, FrameKindPacket}) {
			t.Fatalf("tx.Retransmit(2) kinds = %v, want 2 packets skipping seal 1", gotKinds)
		}

		tagBefore := tx.Pool().Tag()
		seqBefore := tx.Pool().Seq()
		cp := rx.Checkpoint()
		if cp.NextStreamSeq != 2 || cp.Segment != 1 || cp.ProvisionalCount != 1 {
			t.Fatalf("rx.Checkpoint() = %+v, want NextStreamSeq=2 Segment=1 ProvisionalCount=1", cp)
		}

		batch, err := tx.ReplayFromCheckpoint(cp, 0)
		if err != nil {
			t.Fatalf("tx.ReplayFromCheckpoint(%+v) failed: %v", cp, err)
		}
		wantRaw := [][]byte{
			res1.WireFrames[1], // seal 1 (same StreamSeq=1 as packet 1)
			res2.WireFrames[0], // packet 2
			res2.WireFrames[1], // seal 2
			res3.WireFrames[0], // packet 3
			res3.WireFrames[1], // seal 3
		}
		if len(batch.Records) != len(wantRaw) {
			t.Fatalf("ReplayFromCheckpoint len = %d, want %d", len(batch.Records), len(wantRaw))
		}
		for i, rec := range batch.Records {
			if !bytes.Equal(rec.Raw, wantRaw[i]) {
				t.Fatalf("ReplayFromCheckpoint[%d] byte mismatch", i)
			}
			if _, err := rx.Receive(rec.Raw); err != nil {
				t.Fatalf("rx.Receive(recovery[%d]) failed: %v", i, err)
			}
		}

		sealedSeq, hasSealed := rx.SealedSeq()
		if !hasSealed || sealedSeq != 3 || rx.ProvisionalCount() != 0 || rx.Pool().Tag() != tagBefore || rx.Pool().Seq() != seqBefore {
			t.Fatalf("post-recovery rx = (sealedSeq=%d hasSealed=%v prov=%d tag=%x seq=%d), want (3, true, 0, %x, %d)",
				sealedSeq, hasSealed, rx.ProvisionalCount(), rx.Pool().Tag(), rx.Pool().Seq(), tagBefore, seqBefore)
		}
	})

	t.Run("flush_seal_only_loss_then_next_segment", func(t *testing.T) {
		p := DefaultHandshakeParams()
		p.SealInterval = 64
		agreed, err := Negotiate(p, p)
		if err != nil {
			t.Fatalf("Negotiate() failed: %v", err)
		}
		tx, err := NewSender(id, agreed, nil)
		if err != nil {
			t.Fatalf("NewSender() failed: %v", err)
		}
		rx, err := NewReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewReceiver() failed: %v", err)
		}

		for i := range 2 {
			res, err := tx.SendWindow(SendRequest{Domain: DomainDialogue, IDs: []uint32{uint32(100 + i), 101, 102}})
			if err != nil {
				t.Fatalf("SendWindow(%d) failed: %v", i, err)
			}
			if _, err := rx.Receive(res.WireFrames[0]); err != nil {
				t.Fatalf("rx.Receive(%d) failed: %v", i, err)
			}
		}
		// FlushSeal emitted, but dropped before rx!
		seal0Raw, err := tx.FlushSeal()
		if err != nil {
			t.Fatalf("tx.FlushSeal(seg0) failed: %v", err)
		}
		// Segment 1 proceeds on Sender.
		res2, err := tx.SendWindow(SendRequest{Domain: DomainDialogue, IDs: []uint32{200, 201, 202}})
		if err != nil {
			t.Fatalf("SendWindow(2) failed: %v", err)
		}
		seal1Raw, err := tx.FlushSeal()
		if err != nil {
			t.Fatalf("tx.FlushSeal(seg1) failed: %v", err)
		}

		batch, err := tx.ReplayFromCheckpoint(rx.Checkpoint(), 0)
		if err != nil {
			t.Fatalf("tx.ReplayFromCheckpoint(flush seal loss) failed: %v", err)
		}
		want := [][]byte{seal0Raw, res2.WireFrames[0], seal1Raw}
		if len(batch.Records) != len(want) {
			t.Fatalf("ReplayFromCheckpoint len = %d, want %d", len(batch.Records), len(want))
		}
		for i, rec := range batch.Records {
			if !bytes.Equal(rec.Raw, want[i]) {
				t.Fatalf("ReplayFromCheckpoint[%d] byte mismatch vs emitted frame", i)
			}
			if _, err := rx.Receive(rec.Raw); err != nil {
				t.Fatalf("rx.Receive(recovery[%d]) failed: %v", i, err)
			}
		}
		sealedSeq, hasSealed := rx.SealedSeq()
		if !hasSealed || sealedSeq != 2 || rx.ProvisionalCount() != 0 || rx.Pool().Tag() != tx.Pool().Tag() {
			t.Fatalf("post-flush-recovery rx = (sealedSeq=%d hasSealed=%v prov=%d tag=%x), want (2, true, 0, %x)",
				sealedSeq, hasSealed, rx.ProvisionalCount(), rx.Pool().Tag(), tx.Pool().Tag())
		}
	})
}

func TestItemCRetransmitBufferPruningAndEpochRestartRequired(t *testing.T) {
	id, err := nex.NewIdentity()
	if err != nil {
		t.Fatalf("nex.NewIdentity() failed: %v", err)
	}
	pub, err := id.Public()
	if err != nil {
		t.Fatalf("id.Public() failed: %v", err)
	}

	p := DefaultHandshakeParams()
	p.SealInterval = 2
	agreed, err := Negotiate(p, p)
	if err != nil {
		t.Fatalf("Negotiate(SealInterval=2) failed: %v", err)
	}
	// Each 2-packet segment occupies 3 wire records (pkt, pkt, seal).
	// maxRetained=3 retains exactly the latest complete 2-packet segment boundary.
	rb, err := NewRetransmitBufferWithCap(1, "", 3)
	if err != nil {
		t.Fatalf("NewRetransmitBufferWithCap(3) failed: %v", err)
	}
	tx, err := NewSender(id, agreed, rb)
	if err != nil {
		t.Fatalf("NewSender() failed: %v", err)
	}
	rxFresh, err := NewReceiver(pub, agreed)
	if err != nil {
		t.Fatalf("NewReceiver(fresh) failed: %v", err)
	}
	rxSeg0Sealed, err := NewReceiver(pub, agreed)
	if err != nil {
		t.Fatalf("NewReceiver(seg0Sealed) failed: %v", err)
	}
	rxSeal0Lost, err := NewReceiver(pub, agreed)
	if err != nil {
		t.Fatalf("NewReceiver(seal0Lost) failed: %v", err)
	}

	// Segment 0: pkt0, pkt1, seal0 (3 records -> fits within cap=3).
	for i := range 2 {
		res, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{uint32(10 + i), 11, 12}})
		if err != nil {
			t.Fatalf("SendWindow(%d) failed: %v", i, err)
		}
		for j, raw := range res.WireFrames {
			if _, err := rxSeg0Sealed.Receive(raw); err != nil {
				t.Fatalf("rxSeg0Sealed.Receive(seg0 %d/%d) failed: %v", i, j, err)
			}
			wf, _ := UnmarshalWireFrame(raw)
			if wf.Kind == FrameKindPacket {
				if _, err := rxSeal0Lost.Receive(raw); err != nil {
					t.Fatalf("rxSeal0Lost.Receive(seg0 pkt %d) failed: %v", i, err)
				}
			}
		}
	}

	// Segment 1: pkt2, pkt3, seal1 (total 6 -> prunes exact Segment 0 [pkt0, pkt1, seal0]).
	for i := 2; i < 4; i++ {
		if _, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{uint32(10 + i), 11, 12}}); err != nil {
			t.Fatalf("SendWindow(%d) failed: %v", i, err)
		}
	}

	if _, err := tx.ReplayWire(WireCursor{Epoch: 1, NextWireSeq: 0}, 0); !errors.Is(err, ErrReplayPruned) {
		t.Fatalf("tx.ReplayWire(wireSeq=0) = %v, want %v", err, ErrReplayPruned)
	}
	if _, err := tx.ReplayFromCheckpoint(rxFresh.Checkpoint(), 0); !errors.Is(err, ErrReplayPruned) {
		t.Fatalf("tx.ReplayFromCheckpoint(fresh) = %v, want %v", err, ErrReplayPruned)
	}
	if _, err := tx.ReplayFromCheckpoint(rxSeal0Lost.Checkpoint(), 0); !errors.Is(err, ErrReplayPruned) {
		t.Fatalf("tx.ReplayFromCheckpoint(seal0Lost) = %v, want %v", err, ErrReplayPruned)
	}

	// rxSeg0Sealed already holds seal0 digest and only needs Segment 1 [pkt2, pkt3, seal1].
	batch, err := tx.ReplayFromCheckpoint(rxSeg0Sealed.Checkpoint(), 0)
	if err != nil {
		t.Fatalf("tx.ReplayFromCheckpoint(seg0Sealed) failed: %v", err)
	}
	if got := len(batch.Records); got != 3 {
		t.Fatalf("ReplayFromCheckpoint(seg0Sealed) count = %d, want 3", got)
	}
	for i, rec := range batch.Records {
		if _, err := rxSeg0Sealed.Receive(rec.Raw); err != nil {
			t.Fatalf("rxSeg0Sealed.Receive(seg1[%d]) failed: %v", i, err)
		}
	}
	if rxSeg0Sealed.Pool().Tag() != tx.Pool().Tag() {
		t.Fatalf("rxSeg0Sealed.Pool().Tag() = %x, want %x", rxSeg0Sealed.Pool().Tag(), tx.Pool().Tag())
	}

	// Fresh receiver recovers cleanly after explicit epoch restart.
	if err := tx.RestartEpoch(2, 2); err != nil {
		t.Fatalf("tx.RestartEpoch(2, 2) failed: %v", err)
	}
	if err := rxFresh.RestartEpoch(2, 2); err != nil {
		t.Fatalf("rxFresh.RestartEpoch(2, 2) failed: %v", err)
	}
	res, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{50, 51, 52}})
	if err != nil {
		t.Fatalf("SendWindow(epoch 2) failed: %v", err)
	}
	if _, err := tx.FlushSeal(); err != nil {
		t.Fatalf("FlushSeal(epoch 2) failed: %v", err)
	}
	epoch2Batch, err := tx.ReplayFromCheckpoint(rxFresh.Checkpoint(), 0)
	if err != nil {
		t.Fatalf("ReplayFromCheckpoint(epoch 2) failed: %v", err)
	}
	if len(epoch2Batch.Records) != len(res.WireFrames)+1 {
		t.Fatalf("epoch 2 replay len = %d, want %d", len(epoch2Batch.Records), len(res.WireFrames)+1)
	}
	for i, rec := range epoch2Batch.Records {
		if _, err := rxFresh.Receive(rec.Raw); err != nil {
			t.Fatalf("rxFresh.Receive(epoch 2[%d]) failed: %v", i, err)
		}
	}
	if rxFresh.Pool().Tag() != tx.Pool().Tag() {
		t.Fatalf("epoch 2 tag = %x, want %x", rxFresh.Pool().Tag(), tx.Pool().Tag())
	}
}

func TestItemCQueueFailureRollbackSendAndFlush(t *testing.T) {
	id, err := nex.NewIdentity()
	if err != nil {
		t.Fatalf("nex.NewIdentity() failed: %v", err)
	}
	pub, err := id.Public()
	if err != nil {
		t.Fatalf("id.Public() failed: %v", err)
	}

	t.Run("SendWindow_MarkSealed_rollback", func(t *testing.T) {
		p := DefaultHandshakeParams()
		p.SealInterval = 2
		agreed, err := Negotiate(p, p)
		if err != nil {
			t.Fatalf("Negotiate() failed: %v", err)
		}
		walPath := filepath.Join(t.TempDir(), "rollback.jsonl")
		rb, err := NewRetransmitBuffer(1, walPath)
		if err != nil {
			t.Fatalf("NewRetransmitBuffer() failed: %v", err)
		}
		fq := &failingQueueHooks{RetransmitBuffer: rb}
		tx, err := NewSender(id, agreed, fq)
		if err != nil {
			t.Fatalf("NewSender() failed: %v", err)
		}
		rx, err := NewReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewReceiver() failed: %v", err)
		}

		// Window 0 (unsealed packet 0).
		res0, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{1, 2, 3}})
		if err != nil {
			t.Fatalf("SendWindow(0) failed: %v", err)
		}
		if _, err := rx.Receive(res0.WireFrames[0]); err != nil {
			t.Fatalf("rx.Receive(0) failed: %v", err)
		}

		tagBefore := tx.Pool().Tag()
		seqBefore := tx.Pool().Seq()
		provBefore := tx.ProvisionalCount()

		// Failure Case A: EnqueueBatch fails right on the SealInterval=2 boundary batch.
		enqErr := errors.New("boundary enqueue fsync failure")
		fq.failEnqueueErr = enqErr
		if _, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{4, 5, 6}}); !errors.Is(err, ErrDurableQueue) || !errors.Is(err, enqErr) {
			t.Fatalf("SendWindow(1) on EnqueueBatch error = %v, want ErrDurableQueue wrapping %v", err, enqErr)
		}
		if tx.Pool().Tag() != tagBefore || tx.Pool().Seq() != seqBefore || tx.ProvisionalCount() != provBefore {
			t.Fatalf("Sender state after boundary EnqueueBatch error = (tag=%x seq=%d prov=%d), want (%x, %d, %d)",
				tx.Pool().Tag(), tx.Pool().Seq(), tx.ProvisionalCount(), tagBefore, seqBefore, provBefore)
		}

		// Failure Case B: Window 1 triggers automatic SealInterval=2, but MarkSealed fails after EnqueueBatch.
		markErr := errors.New("mark sealed fsync failure")
		fq.failMarkSealedErr = markErr
		if _, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{4, 5, 6}}); !errors.Is(err, ErrDurableQueue) || !errors.Is(err, markErr) {
			t.Fatalf("SendWindow(1) = %v, want ErrDurableQueue wrapping %v", err, markErr)
		}

		// Sender AND RetransmitBuffer must both roll back cleanly.
		if tx.Pool().Tag() != tagBefore || tx.Pool().Seq() != seqBefore || tx.ProvisionalCount() != provBefore {
			t.Fatalf("Sender state after MarkSealed error = (tag=%x seq=%d prov=%d), want (%x, %d, %d)",
				tx.Pool().Tag(), tx.Pool().Seq(), tx.ProvisionalCount(), tagBefore, seqBefore, provBefore)
		}
		snap, err := tx.ReplayWire(WireCursor{Epoch: 1}, 0)
		if err != nil {
			t.Fatalf("tx.ReplayWire() after rollback failed: %v", err)
		}
		if len(snap.Records) != 1 {
			t.Fatalf("ReplayWire len after MarkSealed rollback = %d, want 1", len(snap.Records))
		}

		// Retry Window 1 succeeds cleanly and verifies on Receiver.
		res1, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{4, 5, 6}})
		if err != nil {
			t.Fatalf("retry SendWindow(1) failed: %v", err)
		}
		if res1.StartStreamSeq != 1 || res1.Seals != 1 {
			t.Fatalf("retry SendWindow(1) = (StartStreamSeq=%d Seals=%d), want (1, 1)", res1.StartStreamSeq, res1.Seals)
		}
		for i, raw := range res1.WireFrames {
			if _, err := rx.Receive(raw); err != nil {
				t.Fatalf("rx.Receive(retry[%d]) failed: %v", i, err)
			}
		}
		sealedSeq, hasSealed := rx.SealedSeq()
		if !hasSealed || sealedSeq != 1 || rx.Pool().Tag() != tx.Pool().Tag() {
			t.Fatalf("rx after retry = (sealedSeq=%d hasSealed=%v tag=%x), want (1, true, %x)",
				sealedSeq, hasSealed, rx.Pool().Tag(), tx.Pool().Tag())
		}
	})

	t.Run("FlushSeal_Enqueue_and_MarkSealed_rollback", func(t *testing.T) {
		p := DefaultHandshakeParams()
		p.SealInterval = 64
		agreed, err := Negotiate(p, p)
		if err != nil {
			t.Fatalf("Negotiate() failed: %v", err)
		}
		rb, err := NewRetransmitBuffer(1, "")
		if err != nil {
			t.Fatalf("NewRetransmitBuffer() failed: %v", err)
		}
		fq := &failingQueueHooks{RetransmitBuffer: rb}
		tx, err := NewSender(id, agreed, fq)
		if err != nil {
			t.Fatalf("NewSender() failed: %v", err)
		}
		rx, err := NewReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewReceiver() failed: %v", err)
		}

		if _, err := tx.SendWindow(SendRequest{Domain: DomainDialogue, IDs: []uint32{7, 8, 9}}); err != nil {
			t.Fatalf("SendWindow(0) failed: %v", err)
		}

		enqErr := errors.New("flush enqueue failed")
		fq.failEnqueueErr = enqErr
		if _, err := tx.FlushSeal(); !errors.Is(err, ErrDurableQueue) || !errors.Is(err, enqErr) {
			t.Fatalf("FlushSeal() on EnqueueBatch failure = %v, want ErrDurableQueue wrapping %v", err, enqErr)
		}

		markErr := errors.New("flush mark sealed failed")
		fq.failMarkSealedErr = markErr
		if _, err := tx.FlushSeal(); !errors.Is(err, ErrDurableQueue) || !errors.Is(err, markErr) {
			t.Fatalf("FlushSeal() on MarkSealed failure = %v, want ErrDurableQueue wrapping %v", err, markErr)
		}
		if tx.ProvisionalCount() != 1 {
			t.Fatalf("tx.ProvisionalCount() after FlushSeal failures = %d, want 1", tx.ProvisionalCount())
		}
		snap, err := tx.ReplayWire(WireCursor{Epoch: 1}, 0)
		if err != nil {
			t.Fatalf("tx.ReplayWire() after FlushSeal rollback failed: %v", err)
		}
		if len(snap.Records) != 1 || snap.Records[0].Kind != FrameKindPacket {
			t.Fatalf("ReplayWire records after FlushSeal rollback = %+v, want single FrameKindPacket", snap.Records)
		}

		// Retry FlushSeal succeeds and delivers cleanly to Receiver via ReplayWire.
		if _, err := tx.FlushSeal(); err != nil {
			t.Fatalf("retry tx.FlushSeal() failed: %v", err)
		}
		finalBatch, err := tx.ReplayWire(WireCursor{Epoch: 1}, 0)
		if err != nil {
			t.Fatalf("final ReplayWire() failed: %v", err)
		}
		if len(finalBatch.Records) != 2 || finalBatch.Records[1].Kind != FrameKindSeal {
			t.Fatalf("finalBatch records = %d frames, want [packet, seal]", len(finalBatch.Records))
		}
		for i, rec := range finalBatch.Records {
			if _, err := rx.Receive(rec.Raw); err != nil {
				t.Fatalf("rx.Receive(final[%d]) failed: %v", i, err)
			}
		}
		sealedSeq, hasSealed := rx.SealedSeq()
		if !hasSealed || sealedSeq != 0 || rx.ProvisionalCount() != 0 {
			t.Fatalf("rx after FlushSeal retry = (sealedSeq=%d hasSealed=%v prov=%d), want (0, true, 0)",
				sealedSeq, hasSealed, rx.ProvisionalCount())
		}
	})
}

func TestItemCRetransmitBufferPersistPathTruncates(t *testing.T) {
	walPath := filepath.Join(t.TempDir(), "retransmit.jsonl")
	prior := []byte("{\"epoch\":99,\"stale\":true}\n")
	if err := os.WriteFile(walPath, prior, 0o600); err != nil {
		t.Fatalf("os.WriteFile(%s) failed: %v", walPath, err)
	}
	rb, err := NewRetransmitBufferWithCap(1, walPath, 8)
	if err != nil {
		t.Fatalf("NewRetransmitBufferWithCap(%s) failed: %v", walPath, err)
	}
	after, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatalf("os.ReadFile(%s) failed: %v", walPath, err)
	}
	if len(after) != 0 {
		t.Fatalf("NewRetransmitBufferWithCap(%s) file len = %d, want 0 (O_TRUNC)", walPath, len(after))
	}
	batch, err := rb.ReplayWire(WireCursor{Epoch: 1}, 0)
	if err != nil || len(batch.Records) != 0 {
		t.Fatalf("rb.ReplayWire(empty) = (%d records, %v), want (0, nil)", len(batch.Records), err)
	}
}
