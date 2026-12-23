package codec

import (
	"errors"
	"slices"
	"testing"

	"github.com/WillBeebe/nexum/v3/nex"
)

func TestItemFValid999999AllModesAndAPIs(t *testing.T) {
	maxValid := uint32(MillionCount - 1) // 999999
	windows := [][]uint32{
		{maxValid},
		{maxValid, 1, 2},
		{1, maxValid, 2},
		{1, 2, maxValid},
		{0, EscapeID - 1, EscapeID, EscapeID + 1, maxValid},
	}

	for _, dynamic := range []bool{false, true} {
		for _, ids := range windows {
			blk, consumed, err := EncodePacket(ids, MaxBlockBytes, dynamic)
			if err != nil || consumed != len(ids) {
				t.Fatalf("EncodePacket(dynamic=%v, ids=%v, 2048) = (len=%d, consumed=%d, err=%v), want full len=%d nil",
					dynamic, ids, len(blk), consumed, err, len(ids))
			}
			got, err := DecodePacket(blk)
			if err != nil || !slices.Equal(got, ids) {
				t.Fatalf("DecodePacket(dynamic=%v, ids=%v) = (%v, %v), want (%v, nil)", dynamic, ids, got, err, ids)
			}
		}
	}

	for _, profile := range []uint8{ProfileFixed, ProfilePacked, ProfileSharedGated} {
		h := Header{Version: EnvelopeVersion2, Domain: DomainDialogue, Profile: profile}
		for _, ids := range windows {
			raw, err := PackEnvelope(h, ids, MaxPayloadBytes)
			if err != nil {
				t.Fatalf("PackEnvelope(profile=%d, ids=%v) failed: %v", profile, ids, err)
			}
			env, err := UnpackEnvelope(raw)
			if err != nil || !slices.Equal(env.IDs, ids) {
				t.Fatalf("UnpackEnvelope(profile=%d) = (%v, %v), want (%v, nil)", profile, env.IDs, err, ids)
			}

			rawPref, consumed, err := PackEnvelopePrefix(h, ids, MaxPayloadBytes)
			if err != nil || consumed != len(ids) || !slices.Equal(rawPref, raw) {
				t.Fatalf("PackEnvelopePrefix(profile=%d, ids=%v) = (consumed=%d, err=%v), want (%d, nil)",
					profile, ids, consumed, err, len(ids))
			}
		}

		p, err := NewPool(profile)
		if err != nil {
			t.Fatalf("NewPool(%d) failed: %v", profile, err)
		}
		if _, err := p.Offer(DomainDialogue, windows[4], MaxPayloadBytes); err != nil {
			t.Fatalf("Pool(%d).Offer(valid 999999) failed: %v", profile, err)
		}
	}
}

func TestItemFInvalid1000000PositionsFixedAndDynamic(t *testing.T) {
	bad := uint32(MillionCount) // 1000000
	cases := []struct {
		name string
		ids  []uint32
	}{
		{name: "first", ids: []uint32{bad, 1, 2}},
		{name: "middle", ids: []uint32{1, bad, 2}},
		{name: "last", ids: []uint32{1, 2, bad}},
	}

	for _, tc := range cases {
		for _, dynamic := range []bool{false, true} {
			for _, budget := range []int{22, 64, MaxBlockBytes} {
				blk, consumed, err := EncodePacket(tc.ids, budget, dynamic)
				if !errors.Is(err, ErrInvalidID) || consumed != 0 || blk != nil {
					t.Errorf("EncodePacket(%s, dynamic=%v, budget=%d) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)",
						tc.name, dynamic, budget, len(blk), consumed, err, ErrInvalidID)
				}
			}

			profile := ProfileFixed
			if dynamic {
				profile = ProfilePacked
			}
			h := Header{Version: EnvelopeVersion2, Domain: DomainDialogue, Profile: profile}
			if raw, consumed, err := PackEnvelopePrefix(h, tc.ids, MaxPayloadBytes); !errors.Is(err, ErrInvalidID) || consumed != 0 || raw != nil {
				t.Errorf("PackEnvelopePrefix(%s, dynamic=%v) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)",
					tc.name, dynamic, len(raw), consumed, err, ErrInvalidID)
			}
			if raw, err := PackEnvelope(h, tc.ids, MaxPayloadBytes); !errors.Is(err, ErrInvalidID) || raw != nil {
				t.Errorf("PackEnvelope(%s, dynamic=%v) = (len=%d, err=%v), want (nil, %v)",
					tc.name, dynamic, len(raw), err, ErrInvalidID)
			}
		}
	}
}

func TestItemFInvalidJustBeyondBudgetAndExactBoundary(t *testing.T) {
	bad := uint32(MillionCount)

	t.Run("fixed8_exact_budget_boundary", func(t *testing.T) {
		// 1 fixed8 word = 2B header + 20B word = 22 bytes (holds 8 IDs).
		ids := []uint32{0, 1, 2, 3, 4, 5, 6, 7, bad}

		// Budget=22 fits exactly 8 IDs; ids[8]=1000000 is strictly beyond budget.
		blk, consumed, err := EncodePacket(ids, 22, false)
		if err != nil || consumed != 8 {
			t.Fatalf("EncodePacket(fixed, budget=22) = (len=%d, consumed=%d, err=%v), want (22, 8, nil)", len(blk), consumed, err)
		}
		got, err := DecodePacket(blk)
		if err != nil || !slices.Equal(got, ids[:8]) {
			t.Fatalf("DecodePacket(fixed prefix) = (%v, %v), want (%v, nil)", got, err, ids[:8])
		}
		// Continuing the stream with ids[consumed:] immediately surfaces ErrInvalidID.
		if b2, n2, err := EncodePacket(ids[consumed:], 22, false); !errors.Is(err, ErrInvalidID) || n2 != 0 || b2 != nil {
			t.Fatalf("EncodePacket(fixed tail, budget=22) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)", len(b2), n2, err, ErrInvalidID)
		}
		// Budget=42 fits 2 fixed8 words (16 IDs), so ids[8] is inside budget -> ErrInvalidID.
		if b3, n3, err := EncodePacket(ids, 42, false); !errors.Is(err, ErrInvalidID) || n3 != 0 || b3 != nil {
			t.Fatalf("EncodePacket(fixed, budget=42) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)", len(b3), n3, err, ErrInvalidID)
		}
		// Tiny budget < 22 returns ErrBudgetTooSmall even if ids[0] is invalid.
		if _, _, err := EncodePacket([]uint32{bad}, 21, false); !errors.Is(err, ErrBudgetTooSmall) {
			t.Fatalf("EncodePacket(fixed, budget=21) = %v, want %v", err, ErrBudgetTooSmall)
		}

		// PackEnvelopePrefix matches fixed budget boundary; PackEnvelope validates whole window up front.
		hFixed := Header{Version: EnvelopeVersion2, Domain: DomainDialogue, Profile: ProfileFixed}
		if env, n, err := PackEnvelopePrefix(hFixed, ids, HeaderSizeV2+2+22); err != nil || n != 8 || len(env) != HeaderSizeV2+2+22 {
			t.Fatalf("PackEnvelopePrefix(fixed, budget=84) = (len=%d, consumed=%d, err=%v), want (84, 8, nil)", len(env), n, err)
		}
		if env, n, err := PackEnvelopePrefix(hFixed, ids, HeaderSizeV2+2+22+2+22); !errors.Is(err, ErrInvalidID) || n != 0 || env != nil {
			t.Fatalf("PackEnvelopePrefix(fixed, budget=108) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)", len(env), n, err, ErrInvalidID)
		}
		if env, err := PackEnvelope(hFixed, ids, HeaderSizeV2+2+22); !errors.Is(err, ErrInvalidID) || env != nil {
			t.Fatalf("PackEnvelope(fixed, budget=84, invalid tail) = (len=%d, err=%v), want (nil, %v)", len(env), err, ErrInvalidID)
		}
	})

	t.Run("dynamic_low8_exact_budget_boundary", func(t *testing.T) {
		// ids[:8] packs to exactly 10 bytes in low8; no valid 9th ID fits in 10 bytes, while 11 bytes can hold a 9th ID.
		ids := []uint32{0, 100, 200, 50, 150, 250, 25, 175, bad}

		blk, consumed, err := EncodePacket(ids, 10, true)
		if err != nil || consumed != 8 || len(blk) != 10 {
			t.Fatalf("EncodePacket(dynamic, budget=10) = (len=%d, consumed=%d, err=%v), want (10, 8, nil)", len(blk), consumed, err)
		}
		got, err := DecodePacket(blk)
		if err != nil || !slices.Equal(got, ids[:8]) {
			t.Fatalf("DecodePacket(dynamic prefix) = (%v, %v), want (%v, nil)", got, err, ids[:8])
		}
		if b2, n2, err := EncodePacket(ids[consumed:], 10, true); !errors.Is(err, ErrInvalidID) || n2 != 0 || b2 != nil {
			t.Fatalf("EncodePacket(dynamic tail, budget=10) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)", len(b2), n2, err, ErrInvalidID)
		}
		if b3, n3, err := EncodePacket(ids, 11, true); !errors.Is(err, ErrInvalidID) || n3 != 0 || b3 != nil {
			t.Fatalf("EncodePacket(dynamic, budget=11) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)", len(b3), n3, err, ErrInvalidID)
		}

		// PackEnvelopePrefix vs atomic PackEnvelope at exact 10B-block envelope budget (72B) and 11B-block budget (73B).
		hDyn := Header{Version: EnvelopeVersion2, Domain: DomainDialogue, Profile: ProfilePacked}
		if env, n, err := PackEnvelopePrefix(hDyn, ids, HeaderSizeV2+2+10); err != nil || n != 8 {
			t.Fatalf("PackEnvelopePrefix(dynamic, budget=72) = (len=%d, consumed=%d, err=%v), want (consumed=8, nil)", len(env), n, err)
		}
		if env, n, err := PackEnvelopePrefix(hDyn, ids, HeaderSizeV2+2+11); !errors.Is(err, ErrInvalidID) || n != 0 || env != nil {
			t.Fatalf("PackEnvelopePrefix(dynamic, budget=73) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)", len(env), n, err, ErrInvalidID)
		}
		if env, err := PackEnvelope(hDyn, ids, HeaderSizeV2+2+10); !errors.Is(err, ErrInvalidID) || env != nil {
			t.Fatalf("PackEnvelope(dynamic, budget=72, invalid tail) = (len=%d, err=%v), want (nil, %v)", len(env), err, ErrInvalidID)
		}
	})

	t.Run("dynamic_mixed12_literal_zero_fits_when_repeat_does_not", func(t *testing.T) {
		// prefix=[1..6, 500000] takes 15B in mixed12.
		// Appending 500000 takes 17B (>16B), whereas appending 0 takes 16B (<=16B)!
		// Therefore budget=16 still has room for a valid 8th ID -> invalid 8th ID must return ErrInvalidID.
		ids := []uint32{1, 2, 3, 4, 5, 6, 500000, bad}

		blk, consumed, err := EncodePacket(ids, 15, true)
		if err != nil || consumed != 7 || len(blk) != 15 {
			t.Fatalf("EncodePacket(mixed12, budget=15) = (len=%d, consumed=%d, err=%v), want (15, 7, nil)", len(blk), consumed, err)
		}
		if b2, n2, err := EncodePacket(ids, 16, true); !errors.Is(err, ErrInvalidID) || n2 != 0 || b2 != nil {
			t.Fatalf("EncodePacket(mixed12, budget=16) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)", len(b2), n2, err, ErrInvalidID)
		}
	})

	t.Run("dynamic_tiny_budgets_and_max_packet_ids", func(t *testing.T) {
		if _, _, err := EncodePacket([]uint32{bad}, 2, true); !errors.Is(err, ErrBudgetTooSmall) {
			t.Errorf("EncodePacket(dynamic, budget=2, [bad]) = %v, want %v", err, ErrBudgetTooSmall)
		}
		if _, _, err := EncodePacket([]uint32{bad}, 3, true); !errors.Is(err, ErrInvalidID) {
			t.Errorf("EncodePacket(dynamic, budget=3, [bad]) = %v, want %v", err, ErrInvalidID)
		}
		if blk, n, err := EncodePacket([]uint32{1, bad}, 3, true); err != nil || n != 1 || len(blk) != 3 {
			t.Errorf("EncodePacket(dynamic, budget=3, [1,bad]) = (len=%d, consumed=%d, err=%v), want (3, 1, nil)", len(blk), n, err)
		}
		if blk, n, err := EncodePacket([]uint32{1, bad}, 4, true); !errors.Is(err, ErrInvalidID) || n != 0 || blk != nil {
			t.Errorf("EncodePacket(dynamic, budget=4, [1,bad]) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)", len(blk), n, err, ErrInvalidID)
		}
		// ids[0]=500000 needs 5B raw20 > budget=4, so budget is too small before reaching ids[1]=bad.
		if _, _, err := EncodePacket([]uint32{500000, bad}, 4, true); !errors.Is(err, ErrBudgetTooSmall) {
			t.Errorf("EncodePacket(dynamic, budget=4, [500000,bad]) = %v, want %v", err, ErrBudgetTooSmall)
		}

		// MaxPacketIDs ceiling: 4095 zeros fit in 6B range mode; ids[4095]=bad is beyond single-block cap.
		zeros := make([]uint32, MaxPacketIDs+1)
		zeros[MaxPacketIDs] = bad
		blk, consumed, err := EncodePacket(zeros, MaxBlockBytes, true)
		if err != nil || consumed != MaxPacketIDs {
			t.Fatalf("EncodePacket(dynamic, MaxPacketIDs+1 with tail bad) = (len=%d, consumed=%d, err=%v), want (consumed=%d, nil)",
				len(blk), consumed, err, MaxPacketIDs)
		}
		if _, _, err := EncodePacket(zeros[consumed:], MaxBlockBytes, true); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("EncodePacket(dynamic, tail after MaxPacketIDs) = %v, want %v", err, ErrInvalidID)
		}
	})

	t.Run("pack_envelope_prefix_multi_block_rejects_invalid_block2", func(t *testing.T) {
		// Create 1000 distinct large IDs (>2048B in dynamic raw20: 1000*2.5B=2500B -> needs 2 blocks)
		// with an invalid ID near the end that falls in block 2 while budget=4096 still has plenty of room.
		ids := make([]uint32, 1000)
		for i := range ids {
			ids[i] = uint32(500000 + i*17)
		}
		ids[995] = bad
		hDyn := Header{Version: EnvelopeVersion2, Domain: DomainDialogue, Profile: ProfilePacked}
		if env, n, err := PackEnvelopePrefix(hDyn, ids, MaxPayloadBytes); !errors.Is(err, ErrInvalidID) || n != 0 || env != nil {
			t.Fatalf("PackEnvelopePrefix(dynamic multi-block, invalid in block 2) = (len=%d, consumed=%d, err=%v), want (nil, 0, %v)",
				len(env), n, err, ErrInvalidID)
		}
	})
}

func TestItemFAtomicBoundariesNoMutationAndRecovery(t *testing.T) {
	bad := uint32(MillionCount)
	id, err := nex.NewIdentity()
	if err != nil {
		t.Fatalf("nex.NewIdentity() failed: %v", err)
	}
	pub, err := id.Public()
	if err != nil {
		t.Fatalf("id.Public() failed: %v", err)
	}

	for _, profile := range []uint8{ProfileFixed, ProfileSharedGated} {
		p := DefaultHandshakeParams()
		p.Profile = profile
		agreed, err := Negotiate(p, p)
		if err != nil {
			t.Fatalf("Negotiate(profile=%d) failed: %v", profile, err)
		}
		tx, err := NewSender(id, agreed, nil)
		if err != nil {
			t.Fatalf("NewSender(profile=%d) failed: %v", profile, err)
		}
		rx, err := NewReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("NewReceiver(profile=%d) failed: %v", profile, err)
		}

		// Commit 2 valid windows so Pool and Sender hold non-trivial live state.
		for i := range 2 {
			res, err := tx.SendWindow(SendRequest{
				Domain: DomainDialogue,
				IDs:    []uint32{10, 20, 30, 40, uint32(50 + i), 60, 70, 80},
			})
			if err != nil {
				t.Fatalf("initial SendWindow(%d, profile=%d) failed: %v", i, profile, err)
			}
			for _, raw := range res.WireFrames {
				if _, err := rx.Receive(raw); err != nil {
					t.Fatalf("initial rx.Receive(%d, profile=%d) failed: %v", i, profile, err)
				}
			}
		}

		tagBefore := tx.Pool().Tag()
		seqBefore := tx.Pool().Seq()
		statsBefore := tx.Pool().Stats()
		provBefore := tx.ProvisionalCount()
		replayBefore, err := tx.ReplayWire(WireCursor{Epoch: 1}, 0)
		if err != nil {
			t.Fatalf("ReplayWire(before) failed: %v", err)
		}

		// Invalid windows at first, middle, last, and beyond a tight single-fragment budget (84B).
		badWindows := [][]uint32{
			{bad, 1, 2, 3},
			{1, bad, 2, 3},
			{1, 2, 3, bad},
			{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, bad},
		}
		for idx, w := range badWindows {
			// 1) Pool.Offer must reject up front even with a tight budget.
			if off, err := tx.Pool().Offer(DomainDialogue, w, HeaderSizeV2+24); !errors.Is(err, ErrInvalidID) || len(off.WireIDs) != 0 {
				t.Fatalf("profile=%d case=%d Pool.Offer() = (%+v, %v), want zero and %v", profile, idx, off, err, ErrInvalidID)
			}
			// 2) Pool.CommitWindow must reject up front without mutating stats or tag.
			if err := tx.Pool().CommitWindow(DomainDialogue, w, w, false); !errors.Is(err, ErrInvalidID) {
				t.Fatalf("profile=%d case=%d Pool.CommitWindow() = %v, want %v", profile, idx, err, ErrInvalidID)
			}
			// 3) Sender.SendWindow must reject up front with zero mutation (even under tight budget=84).
			if res, err := tx.SendWindow(SendRequest{Domain: DomainDialogue, IDs: w, Budget: HeaderSizeV2 + 24}); !errors.Is(err, ErrInvalidID) || res != nil {
				t.Fatalf("profile=%d case=%d Sender.SendWindow() = (%v, %v), want (nil, %v)", profile, idx, res, err, ErrInvalidID)
			}
		}

		// Invariant check: zero state became visible or mutated across all failed calls.
		replayAfter, err := tx.ReplayWire(WireCursor{Epoch: 1}, 0)
		if err != nil {
			t.Fatalf("ReplayWire(after) failed: %v", err)
		}
		if tx.Pool().Tag() != tagBefore || tx.Pool().Seq() != seqBefore || tx.Pool().Stats() != statsBefore ||
			tx.ProvisionalCount() != provBefore || len(replayAfter.Records) != len(replayBefore.Records) {
			t.Fatalf("profile=%d state mutated on rejected windows: tag %x->%x seq %d->%d prov %d->%d records %d->%d",
				profile, tagBefore, tx.Pool().Tag(), seqBefore, tx.Pool().Seq(), provBefore, tx.ProvisionalCount(),
				len(replayBefore.Records), len(replayAfter.Records))
		}

		// Recovery check: subsequent valid window continues cleanly and matches Receiver.
		validNext := []uint32{10, 20, 30, 40, 999999}
		resNext, err := tx.SendWindow(SendRequest{Domain: DomainDialogue, IDs: validNext})
		if err != nil {
			t.Fatalf("post-rejection SendWindow(profile=%d) failed: %v", profile, err)
		}
		for _, raw := range resNext.WireFrames {
			rr, err := rx.Receive(raw)
			if err != nil {
				t.Fatalf("post-rejection rx.Receive(profile=%d) failed: %v", profile, err)
			}
			if rr.Kind == FrameKindPacket && (!rr.WindowComplete || !slices.Equal(rr.PlainIDs, validNext)) {
				t.Fatalf("post-rejection decoded = %v, want %v", rr.PlainIDs, validNext)
			}
		}
		if rx.Pool().Tag() != tx.Pool().Tag() {
			t.Fatalf("profile=%d post-recovery tag mismatch: rx=%x tx=%x", profile, rx.Pool().Tag(), tx.Pool().Tag())
		}
	}
}

func TestItemFNoQuadraticTailScan(t *testing.T) {
	// 1) A 50,000-ID slice with an invalid sentinel at index 49,999 must never scan the distant tail.
	const bigN = 50000
	big := make([]uint32, bigN)
	for i := range bigN - 1 {
		big[i] = uint32((i * 97) % MillionCount)
	}
	big[bigN-1] = MillionCount

	blkDyn, nDyn, err := EncodePacket(big, 64, true)
	if err != nil || nDyn == 0 || nDyn >= 1000 {
		t.Fatalf("EncodePacket(dynamic, 50k with tail bad, budget=64) = (len=%d, consumed=%d, err=%v), want small valid prefix", len(blkDyn), nDyn, err)
	}
	if decoded, err := DecodePacket(blkDyn); err != nil || !slices.Equal(decoded, big[:nDyn]) {
		t.Fatalf("DecodePacket(dynamic 50k prefix) failed: err=%v len=%d want %d", err, len(decoded), nDyn)
	}

	blkFix, nFix, err := EncodePacket(big, 82, false)
	if err != nil || nFix != 32 {
		t.Fatalf("EncodePacket(fixed, 50k with tail bad, budget=82) = (len=%d, consumed=%d, err=%v), want consumed=32", len(blkFix), nFix, err)
	}
	if decoded, err := DecodePacket(blkFix); err != nil || !slices.Equal(decoded, big[:nFix]) {
		t.Fatalf("DecodePacket(fixed 50k prefix) failed: err=%v", err)
	}

	// 2) Full streaming prefix loop over 12,000 valid IDs at small budget=64 proves bounded per-block work.
	const streamN = 12000
	streamIDs := big[:streamN]
	var roundTrip []uint32
	for rem := streamIDs; len(rem) > 0; {
		blk, n, err := EncodePacket(rem, 64, true)
		if err != nil || n == 0 {
			t.Fatalf("streaming EncodePacket(dynamic, rem=%d, budget=64) = (n=%d, err=%v)", len(rem), n, err)
		}
		part, err := DecodePacket(blk)
		if err != nil {
			t.Fatalf("streaming DecodePacket(rem=%d) failed: %v", len(rem), err)
		}
		roundTrip = append(roundTrip, part...)
		rem = rem[n:]
	}
	if !slices.Equal(roundTrip, streamIDs) {
		t.Fatalf("streaming dynamic prefix round-trip mismatch: got len %d, want %d", len(roundTrip), len(streamIDs))
	}
}
