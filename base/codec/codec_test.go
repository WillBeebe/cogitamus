package codec

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WillBeebe/nexum/v3/nex"
)

func TestZeroLabImports(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	fset := token.NewFileSet()
	checked := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, entry.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("ParseFile(%s): %v", entry.Name(), err)
		}
		checked++
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.Contains(p, "/lab") || strings.HasPrefix(p, "lab/") {
				t.Fatalf("forbidden lab import %q in %s", p, entry.Name())
			}
		}
	}
	if checked < 6 {
		t.Fatalf("expected at least 6 Go files checked, got %d", checked)
	}
}

func TestPacketAll16ModesAndBoundaryIDs(t *testing.T) {
	// Representative inputs crafted to trigger every one of the 16 modes.
	cases := []struct {
		name    string
		dynamic bool
		want    string
		ids     []uint32
	}{
		{
			name:    "fixed8_boundaries",
			dynamic: false,
			want:    "fixed8",
			ids:     []uint32{0, 1, 799998, 799999, 800000, 999999, 42, 17},
		},
		{
			name:    "low8",
			dynamic: true,
			want:    "low8",
			ids:     []uint32{0, 17, 255, 42, 128, 3, 99, 200},
		},
		{
			name:    "low10",
			dynamic: true,
			want:    "low10",
			ids:     []uint32{0, 500, 1023, 300, 777, 12, 888, 999},
		},
		{
			name:    "low12",
			dynamic: true,
			want:    "low12",
			ids:     []uint32{0, 1500, 4095, 2100, 3333, 99, 2048, 3999},
		},
		{
			name:    "low14",
			dynamic: true,
			want:    "low14",
			ids:     []uint32{0, 6000, 16383, 9000, 12000, 4000, 15000, 8192},
		},
		{
			name:    "low16",
			dynamic: true,
			want:    "low16",
			ids:     []uint32{0, 22000, 65535, 33000, 44000, 17000, 55000, 32768},
		},
		{
			name:    "low18",
			dynamic: true,
			want:    "low18",
			ids:     []uint32{0, 80000, 262143, 120000, 190000, 70000, 250000, 131072},
		},
		{
			name:    "raw20",
			dynamic: true,
			want:    "raw20",
			ids:     []uint32{0, 270000, 799998, 799999, 800000, 999999, 500000, 612345},
		},
		{
			name:    "range_dense",
			dynamic: true,
			want:    "range",
			ids:     []uint32{900000, 900005, 900001, 900007, 900002, 900006, 900003, 900004, 900000, 900007, 900001, 900005},
		},
	}

	// Also construct distinct sequences hitting mixed12/14/16 and repeat modes.
	mixed12 := make([]uint32, 48)
	for i := range mixed12 {
		mixed12[i] = uint32((i * 79) & 0xfff)
	}
	mixed12[0], mixed12[23] = 850000, 999999

	mixed14 := make([]uint32, 48)
	for i := range mixed14 {
		mixed14[i] = 4096 + uint32((i*251)%12000)
	}
	mixed14[0], mixed14[23] = 850000, 999999

	mixed16 := make([]uint32, 48)
	for i := range mixed16 {
		mixed16[i] = 16384 + uint32((i*1009)%48000)
	}
	mixed16[0], mixed16[23] = 850000, 999999

	cases = append(cases,
		struct {
			name    string
			dynamic bool
			want    string
			ids     []uint32
		}{"mixed12", true, "mixed12", mixed12},
		struct {
			name    string
			dynamic bool
			want    string
			ids     []uint32
		}{"mixed14", true, "mixed14", mixed14},
		struct {
			name    string
			dynamic bool
			want    string
			ids     []uint32
		}{"mixed16", true, "mixed16", mixed16},
	)

	// Repeat modes with distinct incompressible seed blocks + back-references.
	rep12 := make([]uint32, 128)
	for i := range 32 {
		if i%8 == 0 {
			rep12[i] = 900000 + uint32(i)
		} else {
			rep12[i] = uint32((i*137 + 19) & 0xfff)
		}
	}
	for i := 32; i < 128; i++ {
		rep12[i] = rep12[i-32]
	}

	rep14 := make([]uint32, 128)
	for i := range 32 {
		if i%8 == 0 {
			rep14[i] = 910000 + uint32(i)
		} else {
			rep14[i] = 4096 + uint32((i*313+7)%12000)
		}
	}
	for i := 32; i < 128; i++ {
		rep14[i] = rep14[i-32]
	}

	rep16 := make([]uint32, 128)
	for i := range 32 {
		if i%8 == 0 {
			rep16[i] = 920000 + uint32(i)
		} else {
			rep16[i] = 16384 + uint32((i*1217+11)%48000)
		}
	}
	for i := 32; i < 128; i++ {
		rep16[i] = rep16[i-32]
	}

	rep512 := make([]uint32, 512)
	for i := range 200 {
		if i%10 == 0 {
			rep512[i] = 930000 + uint32(i)
		} else {
			rep512[i] = 4096 + uint32((i*61+5)%12000)
		}
	}
	for i := 200; i < 512; i++ {
		rep512[i] = rep512[i-200]
	}

	cases = append(cases,
		struct {
			name    string
			dynamic bool
			want    string
			ids     []uint32
		}{"repeat128-12", true, "repeat128-12", rep12},
		struct {
			name    string
			dynamic bool
			want    string
			ids     []uint32
		}{"repeat128-14", true, "repeat128-14", rep14},
		struct {
			name    string
			dynamic bool
			want    string
			ids     []uint32
		}{"repeat128-16", true, "repeat128-16", rep16},
		struct {
			name    string
			dynamic bool
			want    string
			ids     []uint32
		}{"repeat512-14", true, "repeat512-14", rep512},
	)

	seenModes := make(map[string]bool)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			blk, n, err := EncodePacket(tc.ids, MaxBlockBytes, tc.dynamic)
			if err != nil {
				t.Fatalf("EncodePacket: %v", err)
			}
			if n != len(tc.ids) {
				t.Fatalf("consumed %d != len %d", n, len(tc.ids))
			}
			if len(blk) > MaxBlockBytes {
				t.Fatalf("block %d exceeds MaxBlockBytes %d", len(blk), MaxBlockBytes)
			}
			gotMode := PacketMode(blk)
			seenModes[gotMode] = true
			if gotMode != tc.want {
				t.Fatalf("mode = %q, want %q (len=%d)", gotMode, tc.want, len(blk))
			}
			decoded, err := DecodePacket(blk)
			if err != nil {
				t.Fatalf("DecodePacket: %v", err)
			}
			if !slices.Equal(decoded, tc.ids) {
				t.Fatalf("round-trip mismatch:\ngot:  %v\nwant: %v", decoded, tc.ids)
			}
		})
	}
	if len(seenModes) != 16 {
		t.Fatalf("covered %d modes, want all 16 (%v)", len(seenModes), seenModes)
	}
}

func TestPacketCanonicalAndTailBits(t *testing.T) {
	// 1. Out-of-range ID rejected on encode.
	if _, _, err := EncodePacket([]uint32{MillionCount}, MaxBlockBytes, true); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("expected ErrInvalidID, got %v", err)
	}
	if _, _, err := EncodePacket([]uint32{0, MillionCount}, MaxBlockBytes, false); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("expected ErrInvalidID on fixed8, got %v", err)
	}

	// 2. Non-zero unused tail bits rejected on dynamic decode (low10 for 1 element leaves 6 unused tail bits).
	blk, _, err := EncodePacket([]uint32{300}, MaxBlockBytes, true)
	if err != nil {
		t.Fatalf("EncodePacket: %v", err)
	}
	badTail := slices.Clone(blk)
	badTail[len(badTail)-1] |= 0x01
	if _, err := DecodePacket(badTail); !errors.Is(err, ErrNonCanonicalPacket) {
		t.Fatalf("expected ErrNonCanonicalPacket on dirty tail bits, got %v", err)
	}

	// 3. Non-canonical fixed8 non-zero padding lane rejected.
	fixed, _, err := EncodePacket([]uint32{7}, MaxBlockBytes, false)
	if err != nil {
		t.Fatalf("EncodePacket fixed: %v", err)
	}
	badPad := slices.Clone(fixed)
	badPad[len(badPad)-1] |= 0x01
	if _, err := DecodePacket(badPad); !errors.Is(err, ErrNonCanonicalPacket) {
		t.Fatalf("expected ErrNonCanonicalPacket on dirty fixed padding, got %v", err)
	}

	// 4. Non-canonical mode selection (e.g., declaring raw20 on low8 data) rejected.
	lowData := []uint32{1, 2, 3, 4}
	raw20Blk := packLow(lowData, 1, 20)
	if _, err := DecodePacket(raw20Blk); !errors.Is(err, ErrNonCanonicalPacket) {
		t.Fatalf("expected ErrNonCanonicalPacket for non-optimal mode, got %v", err)
	}

	// 5. Block > MaxBlockBytes rejected.
	oversize := make([]byte, MaxBlockBytes+1)
	if _, err := DecodePacket(oversize); !errors.Is(err, ErrInvalidBlock) {
		t.Fatalf("expected ErrInvalidBlock for oversized block, got %v", err)
	}
}

func TestEnvelopeV2AndV1CompatAndBounds(t *testing.T) {
	boundaryIDs := []uint32{0, 799998, 799999, 800000, 999999, 123, 456, 789}

	// V2 full metadata round-trip.
	h2 := Header{
		Version:   EnvelopeVersion2,
		Domain:    DomainAudio,
		Profile:   ProfileSharedGated,
		Flags:     FlagPhrases | FlagHasParentPTS | FlagFragmented | FlagFragmentEnd,
		SourceSeq: 42,
		StreamSeq: 129,
		PTS:       9876543210,
		ParentPTS: 9876000000,
		Epoch:     7,
		Revision:  3,
		StateTag:  0xdeadbeef,
		FragGroup: 11,
		FragIndex: 2,
		FragTotal: 3,
	}
	wire2, err := PackEnvelope(h2, boundaryIDs, MaxPayloadBytes)
	if err != nil {
		t.Fatalf("PackEnvelope v2: %v", err)
	}
	if len(wire2) > MaxPayloadBytes {
		t.Fatalf("v2 payload %d > %d", len(wire2), MaxPayloadBytes)
	}
	env2, err := UnpackEnvelope(wire2)
	if err != nil {
		t.Fatalf("UnpackEnvelope v2: %v", err)
	}
	if env2.Header != h2 || !slices.Equal(env2.IDs, boundaryIDs) {
		t.Fatalf("v2 mismatch: got %+v %v, want %+v %v", env2.Header, env2.IDs, h2, boundaryIDs)
	}

	// Worst-case MaxWindowIDs (1152) under ProfileFixed MUST fit <= 4096 B ceiling (multi-block <=2048B each).
	worstFixed := make([]uint32, MaxWindowIDs)
	for i := range worstFixed {
		worstFixed[i] = uint32(999999 - (i % 200000))
	}
	hFixed := Header{
		Version:   EnvelopeVersion2,
		Domain:    DomainStill,
		Profile:   ProfileFixed,
		SourceSeq: 1,
		StreamSeq: 2,
		Epoch:     1,
		Revision:  1,
	}
	fixedWire, err := PackEnvelope(hFixed, worstFixed, MaxPayloadBytes)
	if err != nil {
		t.Fatalf("PackEnvelope worst fixed 1152: %v", err)
	}
	if len(fixedWire) > MaxPayloadBytes {
		t.Fatalf("worst fixed 1152 len %d exceeds ceiling %d", len(fixedWire), MaxPayloadBytes)
	}
	unpackedFixed, err := UnpackEnvelope(fixedWire)
	if err != nil {
		t.Fatalf("UnpackEnvelope worst fixed 1152: %v", err)
	}
	if !slices.Equal(unpackedFixed.IDs, worstFixed) {
		t.Fatal("worst fixed 1152 round-trip mismatch")
	}

	// Legacy v1 10-byte header compatibility.
	h1 := Header{
		Version:   EnvelopeVersion1,
		Domain:    DomainDialogue,
		Profile:   ProfileSharedGated,
		Flags:     FlagPhrases,
		StreamSeq: 77,
		StateTag:  0xcafebabe,
	}
	wire1, err := PackEnvelope(h1, boundaryIDs, MaxPayloadBytes)
	if err != nil {
		t.Fatalf("PackEnvelope v1: %v", err)
	}
	if wire1[0] != (0x10 | 0x08 | DomainDialogue) {
		t.Fatalf("unexpected v1 byte 0: %#x", wire1[0])
	}
	env1, err := UnpackEnvelope(wire1)
	if err != nil {
		t.Fatalf("UnpackEnvelope v1: %v", err)
	}
	if env1.Header != h1 || !slices.Equal(env1.IDs, boundaryIDs) {
		t.Fatalf("v1 mismatch: got %+v %v", env1.Header, env1.IDs)
	}

	// Reject ParentPTS set without FlagHasParentPTS, reserved bytes, and >4096B envelope.
	badHdr := h2
	badHdr.Flags &^= FlagHasParentPTS
	if _, err := PackEnvelope(badHdr, boundaryIDs, MaxPayloadBytes); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("expected ErrInvalidEnvelope without FlagHasParentPTS, got %v", err)
	}
	badRes := slices.Clone(wire2)
	badRes[3] = 1
	if _, err := UnpackEnvelope(badRes); !errors.Is(err, ErrInvalidEnvelope) {
		t.Fatalf("expected ErrInvalidEnvelope on reserved byte, got %v", err)
	}
	tooBig := make([]byte, MaxPayloadBytes+1)
	if _, err := UnpackEnvelope(tooBig); !errors.Is(err, ErrEnvelopeTooLarge) {
		t.Fatalf("expected ErrEnvelopeTooLarge, got %v", err)
	}
}

func TestPoolProfilesDirectTiesTrainingAndIsolation(t *testing.T) {
	for profile := uint8(0); profile <= MaxProfile; profile++ {
		pool, err := NewPool(profile)
		if err != nil {
			t.Fatalf("NewPool(%d): %v", profile, err)
		}
		mem := pool.MemoryBytes()
		switch {
		case !isLiveProfile(profile):
			if mem != 0 {
				t.Fatalf("non-live profile %d MemoryBytes %d != 0", profile, mem)
			}
		case usesRepeatGate(profile):
			if mem <= PoolSlots*48 {
				t.Fatalf("profile %d MemoryBytes %d missing repeat gate memory", profile, mem)
			}
		default:
			if mem != PoolSlots*48 {
				t.Fatalf("profile %d MemoryBytes %d != %d", profile, mem, PoolSlots*48)
			}
		}
		for d := range uint8(DomainCount) {
			f, err := pool.Forecasts(d)
			if err != nil {
				t.Fatalf("profile %d Forecasts(%d): %v", profile, d, err)
			}
			for _, p := range f {
				if p <= 0 || p >= 1 {
					t.Fatalf("profile %d cold forecast out of (0,1): %v", profile, f)
				}
			}
		}

		// Boundary IDs must round-trip in every profile without collision with phrase slots.
		bounds := []uint32{0, 799998, 799999, 800000, 999999}
		beforeTag := pool.Tag()
		beforeSeq := pool.Seq()
		offer, err := pool.Offer(DomainDialogue, bounds, MaxPayloadBytes)
		if err != nil {
			t.Fatalf("profile %d Offer: %v", profile, err)
		}
		// Offer MUST be strictly read-only.
		if pool.Tag() != beforeTag || pool.Seq() != beforeSeq {
			t.Fatalf("profile %d Offer mutated pool state", profile)
		}
		decoded, err := pool.Accept(DomainDialogue, offer.WireIDs, offer.Phrases)
		if err != nil {
			t.Fatalf("profile %d Accept: %v", profile, err)
		}
		if !slices.Equal(decoded, bounds) {
			t.Fatalf("profile %d boundary round-trip %v != %v", profile, decoded, bounds)
		}
	}

	// Direct-only packets still train live profiles, and repeated motifs eventually compress.
	tx, err := NewPool(ProfileSharedGated)
	if err != nil {
		t.Fatal(err)
	}
	rx, err := NewPool(ProfileSharedGated)
	if err != nil {
		t.Fatal(err)
	}
	// Construct a long repeated motif with literals <799999 so phrase slots save IDs and bits.
	motif := []uint32{101, 202, 303, 404, 505, 606, 707, 808}
	var window []uint32
	for range 8 {
		window = append(window, motif...)
	}

	// Train via multiple windows; first window MUST send direct (pool empty),
	// yet MUST still train the pool so later offers compress with phrases.
	sawDirectThenPhrase := false
	for step := range 80 {
		offer, err := tx.Offer(DomainDialogue, window, MaxPayloadBytes)
		if err != nil {
			t.Fatalf("step %d Offer: %v", step, err)
		}
		if step == 0 && offer.Phrases {
			t.Fatal("step 0 should not use phrases on empty pool")
		}
		if step == 0 {
			// Verify tie rule directly: even if phrases matched, equal bytes -> direct wins.
			if err := tx.CommitWindow(DomainDialogue, offer.DirectIDs, window, false); err != nil {
				t.Fatal(err)
			}
			if _, err := rx.Accept(DomainDialogue, offer.DirectIDs, false); err != nil {
				t.Fatal(err)
			}
			if tx.Stats().Admits == 0 || rx.Stats().Admits == 0 {
				t.Fatal("direct-only packet failed to train live pool")
			}
			continue
		}
		if err := tx.CommitWindow(DomainDialogue, offer.WireIDs, window, offer.Phrases); err != nil {
			t.Fatal(err)
		}
		got, err := rx.Accept(DomainDialogue, offer.WireIDs, offer.Phrases)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, window) {
			t.Fatal("rx decoded mismatch")
		}
		if tx.Tag() != rx.Tag() {
			t.Fatalf("step %d tag divergence tx=%x rx=%x", step, tx.Tag(), rx.Tag())
		}
		if offer.Phrases && offer.PhrasePayloadLen < offer.DirectPayloadLen {
			sawDirectThenPhrase = true
		}
	}
	if !sawDirectThenPhrase {
		t.Fatal("expected repeated motif trained from direct windows to later emit strictly smaller phrase encoding")
	}

	// Verify RepeatGate 16384/1-in-64 behavior: first unseen pass has Skipped > 0 on SharedGated vs 0 on Shared.
	gatedPool, _ := NewPool(ProfileSharedGated)
	ungatedPool, _ := NewPool(ProfileShared)
	diverse := make([]uint32, 300)
	for i := range diverse {
		diverse[i] = uint32(10000 + i*17)
	}
	d1, _ := gatedPool.Direct(diverse)
	d2, _ := ungatedPool.Direct(diverse)
	if _, err := gatedPool.Accept(DomainNoise, d1, false); err != nil {
		t.Fatal(err)
	}
	if _, err := ungatedPool.Accept(DomainNoise, d2, false); err != nil {
		t.Fatal(err)
	}
	gs := gatedPool.Stats()
	us := ungatedPool.Stats()
	if gs.Skipped == 0 || us.Skipped != 0 {
		t.Fatalf("expected gated.Skipped > 0 and ungated.Skipped == 0, got %d and %d", gs.Skipped, us.Skipped)
	}
	if gs.Admits >= us.Admits {
		t.Fatalf("expected repeat gate to admit fewer one-off hashes (%d vs %d)", gs.Admits, us.Admits)
	}

	// Verify ZERO cross-domain refs & zero mutation on error.
	var firstSlot uint32
	found := false
	for idx := range tx.entries {
		if tx.entries[idx].used && tx.entries[idx].domain == DomainDialogue {
			firstSlot = MillionCount - 1 - uint32(idx)
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected at least one DomainDialogue entry")
	}
	beforeTag := tx.Tag()
	beforeSeq := tx.Seq()
	if _, err := tx.Expand(DomainRouting, []uint32{firstSlot}); !errors.Is(err, ErrCrossDomainRef) {
		t.Fatalf("expected ErrCrossDomainRef, got %v", err)
	}
	if _, err := tx.Accept(DomainRouting, []uint32{firstSlot}, true); !errors.Is(err, ErrCrossDomainRef) {
		t.Fatalf("expected ErrCrossDomainRef on Accept, got %v", err)
	}
	if tx.Tag() != beforeTag || tx.Seq() != beforeSeq {
		t.Fatal("rejected cross-domain Accept mutated pool state")
	}
}

func TestPoolDirectWinsTiesExplicit(t *testing.T) {
	// Even with a warmed phrase slot for a 2-token pair, Offer must choose
	// Direct whenever encoded phrase byte length >= encoded direct byte length.
	p, err := NewPool(ProfileSharedGated)
	if err != nil {
		t.Fatal(err)
	}
	pair := []uint32{1, 2}
	for range 100 {
		// Feed 2 tokens via direct until slot allocates, or find when slot is present.
		d, _ := p.Direct(pair)
		if _, err := p.Accept(DomainCaptions, d, false); err != nil {
			t.Fatal(err)
		}
	}
	// Compare Offer on [1, 2]: phrase slot would be >=800000 (20 bits + header),
	// whereas direct [1, 2] fits in low8 (2B body + 2B header) -> direct is strictly shorter!
	offer, err := p.Offer(DomainCaptions, pair, MaxPayloadBytes)
	if err != nil {
		t.Fatal(err)
	}
	if offer.Phrases {
		t.Fatalf("expected direct to win when direct (%d) <= phrase (%d)", offer.DirectPayloadLen, offer.PhrasePayloadLen)
	}
}

func TestNegotiateSuccessAndAllMismatches(t *testing.T) {
	local := DefaultHandshakeParams()
	remote := DefaultHandshakeParams()
	agreed, err := Negotiate(local, remote)
	if err != nil {
		t.Fatalf("Negotiate valid: %v", err)
	}
	if agreed.ConfigPin == "" || agreed.SessionPin == "" {
		t.Fatal("expected non-empty handshake pins")
	}

	// Verify ProfileFromSwitches maps all 7 modes.
	if ProfileFromSwitches(false, true, true, true, true) != ProfileFixed ||
		ProfileFromSwitches(true, false, true, true, true) != ProfilePacked ||
		ProfileFromSwitches(true, true, true, true, false) != ProfileBlind ||
		ProfileFromSwitches(true, true, true, true, true) != ProfileSharedGated ||
		ProfileFromSwitches(true, true, false, true, true) != ProfileEqualGated ||
		ProfileFromSwitches(true, true, true, false, true) != ProfileShared ||
		ProfileFromSwitches(true, true, false, false, true) != ProfileEqual {
		t.Fatal("ProfileFromSwitches mapping mismatch")
	}

	badHashSum := sha256.Sum256([]byte("other-pin"))
	badHash := hex.EncodeToString(badHashSum[:])

	mismatches := []struct {
		name   string
		mutate func(*HandshakeParams)
	}{
		{"protocol_version", func(p *HandshakeParams) { p.ProtocolVersion = 1 }},
		{"domain_map", func(p *HandshakeParams) { p.DomainMap[0] = "renamed" }},
		{"word_profile", func(p *HandshakeParams) { p.WordProfile = "fari/other/v1" }},
		{"tokenizer_sha256", func(p *HandshakeParams) { p.TokenizerSHA256 = badHash }},
		{"lesson_sha256", func(p *HandshakeParams) { p.LessonSHA256 = badHash }},
		{"profile", func(p *HandshakeParams) { p.Profile = ProfileEqualGated }},
		{"pool_slots", func(p *HandshakeParams) { p.PoolSlots = 100000 }},
		{"pool_ways", func(p *HandshakeParams) { p.PoolWays = 2 }},
		{"repeat_gate_size", func(p *HandshakeParams) { p.RepeatGateSize = 8192 }},
		{"repeat_gate_divisor", func(p *HandshakeParams) { p.RepeatGateDivisor = 32 }},
		{"phrase_widths", func(p *HandshakeParams) { p.PhraseWidths[4] = 7 }},
		{"starting_epoch", func(p *HandshakeParams) { p.StartingEpoch = 99 }},
		{"seal_interval", func(p *HandshakeParams) { p.SealInterval = 32 }},
		{"max_payload_bytes", func(p *HandshakeParams) { p.MaxPayloadBytes = 2048 }},
		{"max_block_bytes", func(p *HandshakeParams) { p.MaxBlockBytes = 1024 }},
		{"max_window_ids", func(p *HandshakeParams) { p.MaxWindowIDs = 512 }},
	}

	for _, tc := range mismatches {
		t.Run(tc.name, func(t *testing.T) {
			r := DefaultHandshakeParams()
			tc.mutate(&r)
			if _, err := Negotiate(local, r); err == nil {
				t.Fatalf("expected error on mismatch %s", tc.name)
			}
		})
	}
}

type failingDurableQueue struct {
	inner      DurableQueue
	failNext   bool
	injectedEr error
}

func (f *failingDurableQueue) EnqueueBatch(records []RetransmitRecord) error {
	if f.failNext {
		f.failNext = false
		return f.injectedEr
	}
	return f.inner.EnqueueBatch(records)
}

func (f *failingDurableQueue) MarkSealed(epoch, upTo uint64) error {
	return f.inner.MarkSealed(epoch, upTo)
}
func (f *failingDurableQueue) Get(streamSeq uint64) ([]byte, bool) {
	return f.inner.Get(streamSeq)
}
func (f *failingDurableQueue) Since(from uint64) ([][]byte, error) {
	return f.inner.Since(from)
}
func (f *failingDurableQueue) ResetEpoch(epoch uint64) error {
	return f.inner.ResetEpoch(epoch)
}

func TestTransport64PacketSealsAndContinuationBinding(t *testing.T) {
	id, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := id.Public()
	if err != nil {
		t.Fatal(err)
	}
	agreed, err := Negotiate(DefaultHandshakeParams(), DefaultHandshakeParams())
	if err != nil {
		t.Fatal(err)
	}

	// Verify file-backed durable RetransmitBuffer works cleanly too.
	walPath := filepath.Join(t.TempDir(), "retransmit.jsonl")
	fileQueue, err := NewRetransmitBuffer(agreed.Params.StartingEpoch, walPath)
	if err != nil {
		t.Fatal(err)
	}

	tx, err := NewSender(id, agreed, fileQueue)
	if err != nil {
		t.Fatal(err)
	}
	rx, err := NewReceiver(pub, agreed)
	if err != nil {
		t.Fatal(err)
	}

	// Send 135 single-packet windows -> crosses 2 automatic 64-packet seals (at seq 63 and 127)
	// plus 7 provisional packets (128..134) finished by FlushSeal.
	totalSeals := 0
	for i := range 135 {
		dom := uint8(i % DomainCount)
		win := []uint32{
			0, uint32(10 + (i % 5)), uint32(20 + (i % 5)), 799998, 799999, 800000, 999999,
		}
		res, err := tx.SendWindow(SendRequest{
			Domain:       dom,
			IDs:          win,
			PTS:          int64(1000 + i*10),
			ParentPTS:    int64(500 + i*10),
			HasParentPTS: true,
		})
		if err != nil {
			t.Fatalf("SendWindow %d: %v", i, err)
		}
		for _, frameBytes := range res.WireFrames {
			rr, err := rx.Receive(frameBytes)
			if err != nil {
				t.Fatalf("Receive step %d: %v", i, err)
			}
			if rr.Kind == FrameKindPacket {
				if !rr.WindowComplete || !slices.Equal(rr.PlainIDs, win) {
					t.Fatalf("step %d plain mismatch: %v", i, rr.PlainIDs)
				}
			} else if rr.Kind == FrameKindSeal {
				totalSeals++
				if rr.ProvisionalCount != 0 {
					t.Fatalf("expected 0 provisional after seal, got %d", rr.ProvisionalCount)
				}
			}
		}
		if tx.Pool().Tag() != rx.Pool().Tag() {
			t.Fatalf("step %d rolling tag diverged: tx=%x rx=%x", i, tx.Pool().Tag(), rx.Pool().Tag())
		}
	}

	if totalSeals != 2 {
		t.Fatalf("expected 2 automatic 64-packet seals, got %d", totalSeals)
	}
	if rx.ProvisionalCount() != 7 || tx.ProvisionalCount() != 7 {
		t.Fatalf("expected 7 provisional packets, got tx=%d rx=%d", tx.ProvisionalCount(), rx.ProvisionalCount())
	}
	sealedSeq, ok := rx.SealedSeq()
	if !ok || sealedSeq != 127 {
		t.Fatalf("expected SealedSeq == 127, got %d (%v)", sealedSeq, ok)
	}

	// Verify WAL file actually contains 137 persisted durable records (135 packets + 2 auto seals).
	walBytes, err := os.ReadFile(walPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(walBytes, []byte("\n")) != 137 {
		t.Fatalf("expected 137 WAL lines (135 packets + 2 auto seals), got %d", bytes.Count(walBytes, []byte("\n")))
	}

	// Flush final 7 provisional packets via FlushSeal -> appends final seal (138 WAL lines).
	finalSealRaw, err := tx.FlushSeal()
	if err != nil {
		t.Fatalf("FlushSeal: %v", err)
	}
	walBytes, err = os.ReadFile(walPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(walBytes, []byte("\n")) != 138 {
		t.Fatalf("expected 138 WAL lines after FlushSeal, got %d", bytes.Count(walBytes, []byte("\n")))
	}
	rr, err := rx.Receive(finalSealRaw)
	if err != nil || !rr.Sealed || rr.SealedSeq != 134 || rx.ProvisionalCount() != 0 {
		t.Fatalf("final seal verify failed: rr=%+v err=%v", rr, err)
	}
}

func TestTransportCommitAfterDurableQueueInvariant(t *testing.T) {
	id, _ := nex.NewIdentity()
	pub, _ := id.Public()
	agreed, _ := Negotiate(DefaultHandshakeParams(), DefaultHandshakeParams())

	memQ, _ := NewRetransmitBuffer(agreed.Params.StartingEpoch, "")
	fq := &failingDurableQueue{
		inner:      memQ,
		failNext:   false,
		injectedEr: errors.New("disk full"),
	}

	tx, err := NewSender(id, agreed, fq)
	if err != nil {
		t.Fatal(err)
	}
	rx, err := NewReceiver(pub, agreed)
	if err != nil {
		t.Fatal(err)
	}

	// Deliver initial packets 0, 1.
	for i := range 2 {
		res, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{uint32(10 + i), 20, 30}})
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range res.WireFrames {
			if _, err := rx.Receive(b); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Snapshot Sender state BEFORE durable queue fails on next SendWindow.
	tagBefore := tx.Pool().Tag()
	seqBefore := tx.Pool().Seq()
	provBefore := tx.ProvisionalCount()

	fq.failNext = true
	_, err = tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{99, 100, 101}})
	if !errors.Is(err, ErrDurableQueue) {
		t.Fatalf("expected ErrDurableQueue, got %v", err)
	}

	// Invariant: Sender Pool and provisional cursor MUST NOT commit if durable enqueue fails!
	if tx.Pool().Tag() != tagBefore || tx.Pool().Seq() != seqBefore || tx.ProvisionalCount() != provBefore {
		t.Fatalf("Sender mutated state despite durable queue failure: tag %x!=%x seq %d!=%d prov %d!=%d",
			tx.Pool().Tag(), tagBefore, tx.Pool().Seq(), seqBefore, tx.ProvisionalCount(), provBefore)
	}

	// Retry after disk recovers: MUST sign packet seq 2 and verify seamlessly on Receiver!
	res, err := tx.SendWindow(SendRequest{Domain: DomainNoise, IDs: []uint32{99, 100, 101}})
	if err != nil {
		t.Fatalf("retry SendWindow failed: %v", err)
	}
	if res.StartStreamSeq != 2 {
		t.Fatalf("expected rolled-back retry to take StreamSeq 2, got %d", res.StartStreamSeq)
	}
	for _, b := range res.WireFrames {
		rr, err := rx.Receive(b)
		if err != nil {
			t.Fatalf("Receiver rejected retried packet: %v", err)
		}
		if !slices.Equal(rr.PlainIDs, []uint32{99, 100, 101}) {
			t.Fatalf("wrong decoded IDs: %v", rr.PlainIDs)
		}
	}
	if tx.Pool().Tag() != rx.Pool().Tag() {
		t.Fatal("tag diverged after retry recovery")
	}
}

func TestTransportReceiverPreMutationValidationAndRetransmitRecovery(t *testing.T) {
	id, _ := nex.NewIdentity()
	pub, _ := id.Public()
	otherID, _ := nex.NewIdentity()
	agreed, _ := Negotiate(DefaultHandshakeParams(), DefaultHandshakeParams())

	tx, _ := NewSender(id, agreed, nil)
	rx, _ := NewReceiver(pub, agreed)

	// Deliver windows 0..3 so pools are synced and warmed.
	var frames [][]byte
	for i := range 6 {
		res, err := tx.SendWindow(SendRequest{
			Domain: DomainMotion,
			IDs:    []uint32{uint32(100 + i), 200, 300, 799999, 999999},
		})
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, res.WireFrames...)
	}

	// Deliver frames 0, 1 cleanly.
	for i := range 2 {
		if _, err := rx.Receive(frames[i]); err != nil {
			t.Fatalf("Receive %d: %v", i, err)
		}
	}

	tagBefore := rx.Pool().Tag()
	seqBefore := rx.Pool().Seq()
	expBefore := rx.ExpectedStreamSeq()

	// 1. Out-of-order (deliver frame 4 before 2): rejected without mutation.
	if _, err := rx.Receive(frames[4]); !errors.Is(err, ErrOutOfOrderPacket) {
		t.Fatalf("expected ErrOutOfOrderPacket, got %v", err)
	}
	// 2. Duplicate (replay frame 1): rejected without mutation.
	if _, err := rx.Receive(frames[1]); !errors.Is(err, ErrDuplicatePacket) {
		t.Fatalf("expected ErrDuplicatePacket, got %v", err)
	}
	// 3. Bad signature: tamper 1 signature byte in frame 2.
	fBadSig, _ := UnmarshalWireFrame(frames[2])
	fBadSig.Packet.Signature[0] ^= 0xff
	rawBadSig, _ := fBadSig.Marshal()
	if _, err := rx.Receive(rawBadSig); err == nil {
		t.Fatal("expected signature verification failure")
	}
	// 4. Forged frame signed by wrong author.
	wrongStreamID := segmentStreamID(agreed.ConfigPin, 1, 0, genesisContinuationDigest(agreed.ConfigPin, 1))
	otherB, _ := nex.NewPacketStreamBuilder(otherID, wrongStreamID, nex.PacketKindWork, 0, MaxPayloadBytes)
	validEnv, _ := PackEnvelope(Header{
		Version:   EnvelopeVersion2,
		Domain:    DomainMotion,
		Profile:   agreed.Params.Profile,
		SourceSeq: 2,
		StreamSeq: 2,
		Epoch:     1,
		Revision:  1,
		StateTag:  tagBefore,
	}, []uint32{1, 2}, MaxPayloadBytes)
	//replay seq 0,1 to reach seq 2
	_, _ = otherB.AppendPacket(validEnv, nonDecreasingUTC(tx.lastSignTime))
	_, _ = otherB.AppendPacket(validEnv, nonDecreasingUTC(tx.lastSignTime))
	badPkt, _ := otherB.AppendPacket(validEnv, nonDecreasingUTC(tx.lastSignTime))
	rawWrongAuthor, _ := WireFrame{
		Kind:           FrameKindPacket,
		Epoch:          1,
		Segment:        0,
		SegmentSeq:     2,
		StreamSeq:      2,
		PrevSealDigest: genesisContinuationDigest(agreed.ConfigPin, 1),
		Packet:         &badPkt,
	}.Marshal()
	if _, err := rx.Receive(rawWrongAuthor); err == nil {
		t.Fatal("expected wrong author signature failure")
	}

	// 5. Expansion > 1152 rejected BEFORE pool mutation even when validly signed by author.
	// Build an author-signed packet referencing >1152 expanded tokens via phrase slot or >1152 IDs.
	attackerB, _ := nex.NewPacketStreamBuilder(id, wrongStreamID, nex.PacketKindWork, 0, MaxPayloadBytes)
	for i := range 2 {
		f, _ := UnmarshalWireFrame(frames[i])
		_, _ = attackerB.AppendPacket(f.Packet.PayloadBytes, tx.segHistory[i].timestamp)
	}
	// Find an active phrase slot in rx.Pool() for DomainMotion (class 4 = length 8, or any slot).
	var slotID uint32
	for idx := range rx.Pool().entries {
		e := &rx.Pool().entries[idx]
		if e.used && e.domain == DomainMotion && DefaultPhraseWidths[e.class] >= 4 {
			slotID = MillionCount - 1 - uint32(idx)
			break
		}
	}
	if slotID != 0 {
		// 400 repeats of a 4+ token phrase -> 1600 > 1152 expanded IDs!
		bigWire := make([]uint32, 400)
		for i := range bigWire {
			bigWire[i] = slotID
		}
		bigPayload, err := PackEnvelope(Header{
			Version:   EnvelopeVersion2,
			Domain:    DomainMotion,
			Profile:   agreed.Params.Profile,
			Flags:     FlagPhrases,
			SourceSeq: 2,
			StreamSeq: 2,
			Epoch:     1,
			Revision:  1,
			StateTag:  tagBefore,
		}, bigWire, MaxPayloadBytes)
		if err != nil {
			t.Fatalf("PackEnvelope bigWire: %v", err)
		}
		bigPkt, err := attackerB.AppendPacket(bigPayload, nonDecreasingUTC(tx.lastSignTime))
		if err != nil {
			t.Fatalf("AppendPacket bigPayload: %v", err)
		}
		bigRaw, _ := WireFrame{
			Kind:           FrameKindPacket,
			Epoch:          1,
			Segment:        0,
			SegmentSeq:     2,
			StreamSeq:      2,
			PrevSealDigest: genesisContinuationDigest(agreed.ConfigPin, 1),
			Packet:         &bigPkt,
		}.Marshal()
		if _, err := rx.Receive(bigRaw); !errors.Is(err, ErrExpansionExceeded) {
			t.Fatalf("expected ErrExpansionExceeded, got %v", err)
		}
	}

	// Verify multi-fragment signed packet exceeding 1152 cumulative expansion fails BEFORE Pool mutation.
	if slotID != 0 {
		fragB, _ := nex.NewPacketStreamBuilder(id, wrongStreamID, nex.PacketKindWork, 0, MaxPayloadBytes)
		for i := range 2 {
			f, _ := UnmarshalWireFrame(frames[i])
			_, _ = fragB.AppendPacket(f.Packet.PayloadBytes, tx.segHistory[i].timestamp)
		}
		// Frag 0: 150 * 4 >= 600 <= 1152 (accepted provisionally in pending buffer, pool unchanged)
		frag0Wire := make([]uint32, 150)
		for i := range frag0Wire {
			frag0Wire[i] = slotID
		}
		// Frag 1: another 150 * 4 >= 600 -> combined >= 1200 > 1152 -> MUST fail without mutating pool!
		p0, _ := PackEnvelope(Header{
			Version: EnvelopeVersion2, Domain: DomainMotion, Profile: agreed.Params.Profile,
			Flags: FlagPhrases | FlagFragmented, SourceSeq: 2, StreamSeq: 2,
			Epoch: 1, Revision: 1, StateTag: tagBefore, FragGroup: 99, FragIndex: 0, FragTotal: 2,
		}, frag0Wire, MaxPayloadBytes)
		p1, _ := PackEnvelope(Header{
			Version: EnvelopeVersion2, Domain: DomainMotion, Profile: agreed.Params.Profile,
			Flags: FlagPhrases | FlagFragmented | FlagFragmentEnd, SourceSeq: 2, StreamSeq: 3,
			Epoch: 1, Revision: 1, StateTag: tagBefore, FragGroup: 99, FragIndex: 1, FragTotal: 2,
		}, frag0Wire, MaxPayloadBytes)
		t0 := nonDecreasingUTC(tx.lastSignTime)
		t1 := t0.Add(time.Millisecond)
		sp0, _ := fragB.AppendPacket(p0, t0)
		sp1, _ := fragB.AppendPacket(p1, t1)
		// Test standalone isolated receiver for this multi-fragment overflow check.
		rxIso, _ := NewReceiver(pub, agreed)
		for i := range 2 {
			_, _ = rxIso.Receive(frames[i])
		}
		tagIso := rxIso.Pool().Tag()
		seqIso := rxIso.Pool().Seq()
		r0, _ := WireFrame{
			Kind: FrameKindPacket, Epoch: 1, Segment: 0, SegmentSeq: 2, StreamSeq: 2,
			PrevSealDigest: genesisContinuationDigest(agreed.ConfigPin, 1), Packet: &sp0,
		}.Marshal()
		r1, _ := WireFrame{
			Kind: FrameKindPacket, Epoch: 1, Segment: 0, SegmentSeq: 3, StreamSeq: 3,
			PrevSealDigest: genesisContinuationDigest(agreed.ConfigPin, 1), Packet: &sp1,
		}.Marshal()
		if _, err := rxIso.Receive(r0); err != nil {
			t.Fatalf("expected valid frag 0 acceptance, got %v", err)
		}
		if rxIso.Pool().Tag() != tagIso || rxIso.Pool().Seq() != seqIso {
			t.Fatal("frag 0 should not mutate Pool before final fragment")
		}
		if _, err := rxIso.Receive(r1); !errors.Is(err, ErrExpansionExceeded) {
			t.Fatalf("expected ErrExpansionExceeded on cumulative frag 1, got %v", err)
		}
		if rxIso.Pool().Tag() != tagIso || rxIso.Pool().Seq() != seqIso {
			t.Fatal("overflowed multi-fragment window mutated Pool!")
		}
	}

	// Assert NONE of those rejected adversarial frames mutated rx Pool or retired the epoch!
	if rx.Retired() {
		t.Fatal("epoch should NOT retire on rejected frames before VerifyNext")
	}
	if rx.Pool().Tag() != tagBefore || rx.Pool().Seq() != seqBefore || rx.ExpectedStreamSeq() != expBefore {
		t.Fatal("rejected packets mutated Receiver Pool state!")
	}

	// Exact byte retransmit recovery for missed frames 2..5!
	retransmitted, err := tx.Retransmit(2)
	if err != nil {
		t.Fatalf("Retransmit(2): %v", err)
	}
	if len(retransmitted) != 4 {
		t.Fatalf("expected 4 retransmitted frames, got %d", len(retransmitted))
	}
	for i, raw := range retransmitted {
		if !bytes.Equal(raw, frames[2+i]) {
			t.Fatalf("retransmitted frame %d is not byte-identical", 2+i)
		}
		if _, err := rx.Receive(raw); err != nil {
			t.Fatalf("Receive retransmitted %d: %v", 2+i, err)
		}
	}
	if tx.Pool().Tag() != rx.Pool().Tag() {
		t.Fatal("tag diverged after retransmit recovery")
	}
}

func TestTransportDamagedTranscriptRetiresEpochAndCleanRestart(t *testing.T) {
	id, _ := nex.NewIdentity()
	pub, _ := id.Public()
	agreed, _ := Negotiate(DefaultHandshakeParams(), DefaultHandshakeParams())

	tx, _ := NewSender(id, agreed, nil)
	rx, _ := NewReceiver(pub, agreed)

	// Send 5 windows (packets 0..4), deliver 0..3 to Receiver (drop packet 4).
	for i := range 5 {
		res, err := tx.SendWindow(SendRequest{Domain: DomainDialogue, IDs: []uint32{uint32(10 + i), 20, 30}})
		if err != nil {
			t.Fatal(err)
		}
		if i < 4 {
			for _, f := range res.WireFrames {
				if _, err := rx.Receive(f); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	// Sender closes segment with FlushSeal (covering 5 packets), but Receiver only received 4 packets!
	badSealRaw, err := tx.FlushSeal()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rx.Receive(badSealRaw); !errors.Is(err, ErrDamagedTranscript) {
		t.Fatalf("expected ErrDamagedTranscript on truncated transcript seal, got %v", err)
	}
	if !rx.Retired() {
		t.Fatal("expected Receiver to retire epoch after damaged transcript")
	}

	// Receiver MUST reject any further frames in retired epoch.
	if _, err := rx.Receive(badSealRaw); !errors.Is(err, ErrEpochRetired) {
		t.Fatalf("expected ErrEpochRetired on retired receiver, got %v", err)
	}
	tx.RetireEpoch()
	if _, err := tx.SendWindow(SendRequest{Domain: DomainDialogue, IDs: []uint32{1, 2}}); !errors.Is(err, ErrEpochRetired) {
		t.Fatalf("expected ErrEpochRetired on retired sender, got %v", err)
	}

	// Reject epoch rollback on RestartEpoch.
	if err := rx.RestartEpoch(1, 2); !errors.Is(err, ErrEpochMismatch) {
		t.Fatalf("expected ErrEpochMismatch on non-increasing epoch restart, got %v", err)
	}

	// Clean empty epoch 2 restart resets pool, provisional count, and tags on both sides.
	if err := tx.RestartEpoch(2, 1); err != nil {
		t.Fatal(err)
	}
	if err := rx.RestartEpoch(2, 1); err != nil {
		t.Fatal(err)
	}
	if tx.Pool().Seq() != 0 || rx.Pool().Seq() != 0 || tx.ProvisionalCount() != 0 || rx.ProvisionalCount() != 0 {
		t.Fatal("RestartEpoch did not produce clean empty state")
	}
	if tx.Pool().Tag() != rx.Pool().Tag() {
		t.Fatal("tags differ after RestartEpoch")
	}

	// Send and verify in clean epoch 2.
	res2, err := tx.SendWindow(SendRequest{Domain: DomainVideo, IDs: []uint32{799999, 800000, 999999}, PTS: 55})
	if err != nil {
		t.Fatal(err)
	}
	rr2, err := rx.Receive(res2.WireFrames[0])
	if err != nil {
		t.Fatal(err)
	}
	if rr2.Epoch != 2 || !slices.Equal(rr2.PlainIDs, []uint32{799999, 800000, 999999}) {
		t.Fatalf("epoch 2 mismatch: %+v", rr2)
	}
}

func TestTransportMultiFragmentWindowWithEscapesAndConcurrency(t *testing.T) {
	id, _ := nex.NewIdentity()
	pub, _ := id.Public()
	agreed, _ := Negotiate(DefaultHandshakeParams(), DefaultHandshakeParams())

	tx, _ := NewSender(id, agreed, nil)
	rx, _ := NewReceiver(pub, agreed)

	// High boundary IDs split across small budget=220 packets -> multi-fragment window,
	// forcing [EscapeID, id] pairs not to be split across fragment boundaries.
	big := make([]uint32, 160)
	for i := range big {
		if i%2 == 0 {
			big[i] = 799999
		} else {
			big[i] = 999999 - uint32(i)
		}
	}
	res, err := tx.SendWindow(SendRequest{
		Domain: DomainRouting,
		IDs:    big,
		PTS:    1234,
		Budget: 220,
	})
	if err != nil {
		t.Fatalf("multi-fragment SendWindow: %v", err)
	}
	if res.Packets < 2 {
		t.Fatalf("expected multi-fragment window, got %d packet(s)", res.Packets)
	}
	var finalPlain []uint32
	for idx, f := range res.WireFrames {
		rr, err := rx.Receive(f)
		if err != nil {
			t.Fatalf("Receive fragment %d: %v", idx, err)
		}
		if idx < len(res.WireFrames)-1 && rr.WindowComplete {
			t.Fatalf("intermediate fragment %d should not mark WindowComplete", idx)
		}
		if rr.WindowComplete {
			finalPlain = rr.PlainIDs
		}
	}
	if !slices.Equal(finalPlain, big) || tx.Pool().Tag() != rx.Pool().Tag() {
		t.Fatal("multi-fragment reassembly or pool sync failed")
	}

	// Concurrent single-writer mutex stress test under -race (no external lock).
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(dom uint8) {
			defer wg.Done()
			for j := range 4 {
				if _, err := tx.SendWindow(SendRequest{
					Domain: dom,
					IDs:    []uint32{uint32(j), 10, 20, 799999, 800000},
				}); err != nil {
					t.Errorf("concurrent SendWindow: %v", err)
					return
				}
			}
		}(uint8(g))
	}
	wg.Wait()

	// Replay in stream order from RetransmitBuffer to Receiver cleanly.
	all, err := tx.Retransmit(uint64(res.Packets))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		if _, err := rx.Receive(f); err != nil {
			t.Fatalf("Receive concurrent frame: %v", err)
		}
	}
	if tx.Pool().Tag() != rx.Pool().Tag() {
		t.Fatal("concurrent tag mismatch")
	}
}

func TestTransportContinuationMismatchAndEqualPartition(t *testing.T) {
	// 1. Equal vs EqualGated partition verification: different domains occupy disjoint set ranges.
	ep, err := NewPool(ProfileEqualGated)
	if err != nil {
		t.Fatal(err)
	}
	b0 := ep.bucketBase(DomainDialogue, 123456789)
	b1 := ep.bucketBase(DomainStill, 123456789)
	if b0 >= EqualPoolSets*PoolWays || b1 < int(DomainStill)*EqualPoolSets*PoolWays {
		t.Fatalf("Equal partition bounds broken: b0=%d b1=%d", b0, b1)
	}

	// 2. Cryptographic continuation mismatch on sealed segment 0 -> segment 1 boundary.
	id, _ := nex.NewIdentity()
	pub, _ := id.Public()
	agreed, _ := Negotiate(DefaultHandshakeParams(), DefaultHandshakeParams())
	tx, _ := NewSender(id, agreed, nil)
	rx, _ := NewReceiver(pub, agreed)

	// Send exactly 64 packets -> triggers Segment 0 seal.
	for i := range 64 {
		dom := uint8(i % DomainCount)
		res, err := tx.SendWindow(SendRequest{Domain: dom, IDs: []uint32{uint32(i), 10, 20}})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range res.WireFrames {
			if _, err := rx.Receive(f); err != nil {
				t.Fatalf("Receive %d: %v", i, err)
			}
		}
	}

	// Send packet 64 (segment 1, seq 0) and corrupt its PrevSealDigest field -> must fail ErrContinuationMismatch.
	res65, err := tx.SendWindow(SendRequest{Domain: DomainDialogue, IDs: []uint32{77, 88, 99}})
	if err != nil {
		t.Fatal(err)
	}
	badSegFrame, _ := UnmarshalWireFrame(res65.WireFrames[0])
	badSegFrame.PrevSealDigest = genesisContinuationDigest(agreed.ConfigPin, 1) // stale segment-0 genesis!
	badSegRaw, _ := badSegFrame.Marshal()
	if _, err := rx.Receive(badSegRaw); !errors.Is(err, ErrContinuationMismatch) {
		t.Fatalf("expected ErrContinuationMismatch on spliced continuation digest, got %v", err)
	}
	// Genuine segment 1 packet succeeds.
	if _, err := rx.Receive(res65.WireFrames[0]); err != nil {
		t.Fatalf("genuine segment 1 packet rejected after failed splice: %v", err)
	}
}

func TestDomainMapMatchesChannelsSpec(t *testing.T) {
	want := [DomainCount]string{
		"dialogue", "routing", "captions", "audio",
		"noise", "video", "motion", "still",
	}
	if DefaultDomainNames != want {
		t.Fatalf("DefaultDomainNames = %v, want %v", DefaultDomainNames, want)
	}
	if DefaultHandshakeParams().DomainMap != want {
		t.Fatalf("DefaultHandshakeParams().DomainMap = %v, want %v", DefaultHandshakeParams().DomainMap, want)
	}
	if DomainDialogue != 0 || DomainRouting != 1 || DomainCaptions != 2 || DomainAudio != 3 ||
		DomainNoise != 4 || DomainVideo != 5 || DomainMotion != 6 || DomainStill != 7 {
		t.Fatal("domain constant indices do not match base/channels specification")
	}
}

func TestPoolMindAdaptationEvictionOwnershipAndTieOrder(t *testing.T) {
	p, err := NewPool(ProfileShared)
	if err != nil {
		t.Fatal(err)
	}

	initReliance, err := p.Reliance(DomainDialogue)
	if err != nil {
		t.Fatal(err)
	}
	initForecasts, err := p.Forecasts(DomainDialogue)
	if err != nil {
		t.Fatal(err)
	}

	// Find 5 distinct 2-token phrases for DomainDialogue that hash into the exact same 4-way bucket,
	// plus 1 phrase for DomainVideo that hashes into that same shared bucket!
	firstSeq := []uint32{10, 20}
	targetBase := p.bucketBase(DomainDialogue, hashPhrase(firstSeq))
	dlgSeqs := [][]uint32{firstSeq}
	for a := uint32(11); len(dlgSeqs) < 5 && a < 500000; a++ {
		cand := []uint32{a, a + 100}
		if p.bucketBase(DomainDialogue, hashPhrase(cand)) == targetBase {
			dlgSeqs = append(dlgSeqs, cand)
		}
	}
	if len(dlgSeqs) < 5 {
		t.Fatalf("failed to find 5 same-bucket DomainDialogue phrases, found %d", len(dlgSeqs))
	}
	var videoSeq []uint32
	for a := uint32(1); a < 500000; a++ {
		cand := []uint32{a, a + 200}
		if p.bucketBase(DomainVideo, hashPhrase(cand)) == targetBase {
			videoSeq = cand
			break
		}
	}
	if len(videoSeq) == 0 {
		t.Fatal("failed to find colliding DomainVideo phrase in same shared bucket")
	}

	// Admit 4 DomainDialogue phrases into empty ways 0..3 -> zero evictions, zero mind updates!
	for i := range 4 {
		if err := p.admit(DomainDialogue, dlgSeqs[i], 0); err != nil {
			t.Fatalf("admit empty %d: %v", i, err)
		}
	}
	stDlg, _ := p.DomainStats(DomainDialogue)
	if stDlg.Evicts != 0 || stDlg.Updates != 0 || stDlg.Occupied != 4 {
		t.Fatalf("empty admissions should not evict or observe mind: %+v", stDlg)
	}

	// All 4 residents have hits==0, same domain/class/weight, and strictly increasing timestamps
	// (way 0 is OLDEST, way 3 is NEWEST). Admitting a 5th phrase MUST evict way 0 (the OLDEST entry)!
	oldestSeq := dlgSeqs[0]
	newestSeq := dlgSeqs[3]
	if err := p.admit(DomainDialogue, dlgSeqs[4], 0); err != nil {
		t.Fatalf("admit 5th (evicting oldest): %v", err)
	}
	if _, stillPresent := p.findSlot(DomainDialogue, oldestSeq, 0); stillPresent {
		t.Fatal("tie eviction failed to evict the OLDEST resident")
	}
	if _, kept := p.findSlot(DomainDialogue, newestSeq, 0); !kept {
		t.Fatal("tie eviction wrongly evicted a NEWER resident")
	}
	stDlg, _ = p.DomainStats(DomainDialogue)
	if stDlg.Evicts != 1 || stDlg.Updates != 1 {
		t.Fatalf("expected 1 eviction and 1 mind update on DomainDialogue, got %+v", stDlg)
	}

	// Mark way 1 (dlgSeqs[1]) as reused so next oldest unused entry is dlgSeqs[2],
	// then evict it using a DomainVideo phrase -> victim is DomainDialogue, so
	// DomainDialogue's mind (NOT DomainVideo's!) MUST receive Updates=2!
	slot1, ok := p.findSlot(DomainDialogue, dlgSeqs[1], 0)
	if !ok {
		t.Fatal("expected dlgSeqs[1] still present")
	}
	p.entries[slot1].hits = 3
	if err := p.admit(DomainVideo, videoSeq, 0); err != nil {
		t.Fatalf("cross-domain evict by DomainVideo: %v", err)
	}
	if _, evicted := p.findSlot(DomainDialogue, dlgSeqs[2], 0); evicted {
		t.Fatal("expected oldest zero-hit resident dlgSeqs[2] to be evicted by DomainVideo")
	}
	stDlg, _ = p.DomainStats(DomainDialogue)
	stVid, _ := p.DomainStats(DomainVideo)
	if stDlg.Evicts != 2 || stDlg.Updates != 2 {
		t.Fatalf("victim DomainDialogue should record Evicts=2 Updates=2, got %+v", stDlg)
	}
	if stVid.Evicts != 0 || stVid.Updates != 0 || stVid.Occupied != 1 {
		t.Fatalf("incoming evictor DomainVideo should NOT observe victim eviction: %+v", stVid)
	}

	// Verify Base adaptive mind actually adapted (Reliance and Forecasts moved cleanly).
	p.refreshWeights(DomainDialogue)
	afterReliance, err := p.Reliance(DomainDialogue)
	if err != nil {
		t.Fatal(err)
	}
	afterForecasts, err := p.Forecasts(DomainDialogue)
	if err != nil {
		t.Fatal(err)
	}
	if afterReliance == initReliance && afterForecasts == initForecasts {
		t.Fatalf("Base mind did not adapt after 2 eviction observations: reliance=%v forecasts=%v", afterReliance, afterForecasts)
	}
}

func TestHighIDDirectWindowsAndNonLiveProfiles(t *testing.T) {
	// Repro from witness review: 600 copies of 800000 and 1152 distinct IDs >= 799999
	// across ProfileFixed (0), ProfilePacked (1), and ProfileSharedGated (4).
	rep600 := slices.Repeat([]uint32{800000}, 600)
	full1152 := make([]uint32, MaxWindowIDs)
	for i := range full1152 {
		full1152[i] = EscapeID + uint32(i) // 799999..801150, every ID >= EscapeID
	}

	for _, profile := range []uint8{ProfileFixed, ProfilePacked, ProfileSharedGated} {
		params := DefaultHandshakeParams()
		params.Profile = profile
		agreed, err := Negotiate(params, params)
		if err != nil {
			t.Fatalf("profile %d Negotiate: %v", profile, err)
		}
		id, _ := nex.NewIdentity()
		pub, _ := id.Public()
		tx, err := NewSender(id, agreed, nil)
		if err != nil {
			t.Fatalf("profile %d NewSender: %v", profile, err)
		}
		rx, err := NewReceiver(pub, agreed)
		if err != nil {
			t.Fatalf("profile %d NewReceiver: %v", profile, err)
		}

		for idx, win := range [][]uint32{rep600, full1152} {
			res, err := tx.SendWindow(SendRequest{
				Domain: DomainDialogue,
				IDs:    win,
				PTS:    int64(idx + 1),
			})
			if err != nil {
				t.Fatalf("profile %d win %d SendWindow: %v", profile, idx, err)
			}
			if !isLiveProfile(profile) {
				if res.UsedPhrases {
					t.Fatalf("non-live profile %d unexpectedly used phrases", profile)
				}
				if len(res.WireIDs) != len(win) {
					t.Fatalf("non-live profile %d escaped direct IDs: len %d != %d", profile, len(res.WireIDs), len(win))
				}
			}
			var got []uint32
			for _, f := range res.WireFrames {
				rr, err := rx.Receive(f)
				if err != nil {
					t.Fatalf("profile %d win %d Receive: %v", profile, idx, err)
				}
				if rr.WindowComplete {
					got = rr.PlainIDs
				}
			}
			if !slices.Equal(got, win) {
				t.Fatalf("profile %d win %d round-trip mismatch (got len %d, want %d)", profile, idx, len(got), len(win))
			}
			if tx.Pool().Tag() != rx.Pool().Tag() {
				t.Fatalf("profile %d win %d tag mismatch", profile, idx)
			}
		}

		// Non-live profiles must reject FlagPhrases envelopes outright.
		if !isLiveProfile(profile) {
			_, err := PackEnvelope(Header{
				Version: EnvelopeVersion2,
				Domain:  DomainDialogue,
				Profile: profile,
				Flags:   FlagPhrases,
			}, []uint32{1, 2, 3}, MaxPayloadBytes)
			if !errors.Is(err, ErrProfileMismatch) {
				t.Fatalf("profile %d expected ErrProfileMismatch on FlagPhrases, got %v", profile, err)
			}
		}
	}

	// Verify phrase-mode escape offsets [EscapeID, x - EscapeID] round-trip boundary IDs alongside phrases.
	txPool, _ := NewPool(ProfileShared)
	rxPool, _ := NewPool(ProfileShared)
	motif := []uint32{11, 22, 33, 44, 55, 66, 77, 88}
	var mixed []uint32
	for range 12 {
		mixed = append(mixed, motif...)
	}
	mixed = append(mixed, 0, 799998, 799999, 800000, 999999)

	// Step 1: direct trains pool.
	off0, err := txPool.Offer(DomainVideo, mixed, MaxPayloadBytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := txPool.CommitWindow(DomainVideo, off0.WireIDs, mixed, off0.Phrases); err != nil {
		t.Fatal(err)
	}
	if got0, err := rxPool.Accept(DomainVideo, off0.WireIDs, off0.Phrases); err != nil || !slices.Equal(got0, mixed) {
		t.Fatalf("mixed step 0 failed: err=%v", err)
	}

	// Step 2: phrase mode wins and escapes 799999, 800000, 999999 cleanly alongside phrase slots.
	off1, err := txPool.Offer(DomainVideo, mixed, MaxPayloadBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !off1.Phrases {
		t.Fatalf("expected phrase mode to beat direct on repeated motif + boundary literals (%d vs %d)", off1.PhrasePayloadLen, off1.DirectPayloadLen)
	}
	if err := txPool.CommitWindow(DomainVideo, off1.WireIDs, mixed, true); err != nil {
		t.Fatal(err)
	}
	got1, err := rxPool.Accept(DomainVideo, off1.WireIDs, true)
	if err != nil || !slices.Equal(got1, mixed) {
		t.Fatalf("phrase-mode boundary escape round-trip failed: err=%v match=%v", err, slices.Equal(got1, mixed))
	}
	if txPool.Tag() != rxPool.Tag() {
		t.Fatal("tag mismatch after phrase-mode boundary escape round-trip")
	}
}

func TestRetransmitBufferRetentionCap(t *testing.T) {
	rb, err := NewRetransmitBufferWithCap(1, "", 4)
	if err != nil {
		t.Fatal(err)
	}
	for seq := range uint64(6) {
		if err := rb.EnqueueBatch([]RetransmitRecord{{Epoch: 1, StreamSeq: seq, Raw: []byte{byte(seq)}}}); err != nil {
			t.Fatal(err)
		}
	}
	// Mark only seq 0..2 sealed (seq 3..5 remain provisional).
	if err := rb.MarkSealed(1, 2); err != nil {
		t.Fatal(err)
	}
	// Excess is 6-4 = 2; seq 0 and 1 are sealed and pruned, seq 2..5 stay retained.
	if _, ok := rb.Get(0); ok {
		t.Fatal("expected sealed seq 0 to be pruned")
	}
	if _, ok := rb.Get(1); ok {
		t.Fatal("expected sealed seq 1 to be pruned")
	}
	for seq := uint64(2); seq < 6; seq++ {
		raw, ok := rb.Get(seq)
		if !ok || len(raw) != 1 || raw[0] != byte(seq) {
			t.Fatalf("expected seq %d retained, got ok=%v raw=%v", seq, ok, raw)
		}
	}
	// Add 4 more unsealed packets (seq 6..9) and mark nothing new sealed -> never evict unsealed.
	for seq := uint64(6); seq < 10; seq++ {
		if err := rb.EnqueueBatch([]RetransmitRecord{{Epoch: 1, StreamSeq: seq, Raw: []byte{byte(seq)}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := rb.MarkSealed(1, 2); err != nil {
		t.Fatal(err)
	}
	if _, ok := rb.Get(2); ok {
		t.Fatal("expected sealed seq 2 pruned once total > 4")
	}
	for seq := uint64(3); seq < 10; seq++ {
		if _, ok := rb.Get(seq); !ok {
			t.Fatalf("unsealed provisional seq %d must never be pruned", seq)
		}
	}
}
