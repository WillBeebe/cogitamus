package handoff

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/WillBeebe/nexum/v3/nex"
)

func TestSealWithIdentitiesVerifyPinnedAndHistoricalReplay(t *testing.T) {
	sender, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	senderPub, err := sender.Public()
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	receiverPub, err := receiver.Public()
	if err != nil {
		t.Fatal(err)
	}
	rogue, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	roguePub, err := rogue.Public()
	if err != nil {
		t.Fatal(err)
	}

	payload := []uint16{701, 2, 11, 22, 33}
	env, err := SealWithIdentities(sender, receiverPub, payload)
	if err != nil {
		t.Fatalf("SealWithIdentities: %v", err)
	}
	origCopy := bytes.Clone(env)

	// Existing Open remains 100% wire-compatible.
	gotTokens, err := Open(env)
	if err != nil || !slices.Equal(gotTokens, payload) {
		t.Fatalf("Open = (%v, %v), want %v", gotTokens, err, payload)
	}

	info, err := OpenVerified(env)
	if err != nil {
		t.Fatalf("OpenVerified: %v", err)
	}
	wantRaw := sha256.Sum256(env)
	wantRawHex := hex.EncodeToString(wantRaw[:])
	if info.Opcode != 701 || info.Version != 2 || info.SenderID != senderPub.ID() || info.ReceiverID != receiverPub.ID() ||
		info.Digest != wantRawHex || info.RawDigest != wantRawHex || !slices.Equal(info.Tokens, payload) {
		t.Fatalf("unexpected EnvelopeInfo: %+v", info)
	}

	// Pretty-printed copy preserves canonical Digest while changing RawDigest.
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, env, "", "  "); err != nil {
		t.Fatal(err)
	}
	prettyInfo, err := VerifyPinned(pretty.Bytes(), info.Digest, senderPub.ID())
	if err != nil {
		t.Fatalf("VerifyPinned(pretty): %v", err)
	}
	if prettyInfo.Digest != info.Digest || prettyInfo.RawDigest == info.RawDigest {
		t.Fatalf("pretty digest mismatch: canon=%s raw=%s origRaw=%s", prettyInfo.Digest, prettyInfo.RawDigest, info.RawDigest)
	}

	// Negative controls: empty/malformed/wrong pins, tampered payload, retrofitted field, duplicate key, rogue sender.
	otherEnv, err := SealWithIdentities(rogue, receiverPub, payload)
	if err != nil {
		t.Fatal(err)
	}
	otherInfo, err := OpenVerified(otherEnv)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		data     []byte
		digest   string
		senderID string
		wantErr  error
	}{
		{"empty_digest", env, "", senderPub.ID(), ErrDigestMismatch},
		{"upper_digest", env, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", senderPub.ID(), ErrDigestMismatch},
		{"empty_sender", env, info.Digest, "", ErrSenderMismatch},
		{"padded_sender", env, info.Digest, " " + senderPub.ID(), ErrSenderMismatch},
		{"wrong_digest", env, otherInfo.Digest, senderPub.ID(), ErrDigestMismatch},
		{"wrong_sender", env, info.Digest, roguePub.ID(), ErrSenderMismatch},
		{"tampered_payload", bytes.Replace(env, []byte("[701,2,11,22,33]"), []byte("[701,2,11,22,34]"), 1), info.Digest, senderPub.ID(), ErrInvalidEnvelope},
		{"retrofitted_metadata", bytes.Replace(env, []byte("{"), []byte(`{"support":"v1",`), 1), info.Digest, senderPub.ID(), ErrInvalidEnvelope},
		{"duplicate_key", bytes.Replace(env, []byte("{"), []byte(`{"sender":null,`), 1), info.Digest, senderPub.ID(), ErrInvalidEnvelope},
		{"oversized", bytes.Repeat([]byte(" "), MaxEnvelopeBytes+1), info.Digest, senderPub.ID(), ErrInvalidEnvelope},
	}
	for _, tc := range cases {
		if _, err := VerifyPinned(tc.data, tc.digest, tc.senderID); !errors.Is(err, tc.wantErr) {
			t.Errorf("%s: err=%v, want %v", tc.name, err, tc.wantErr)
		}
	}

	// Legacy ephemeral Seal envelope stays replayable historically and strictly outside active selection.
	legacy, err := Seal([]uint16{531, 1, 9, 8})
	if err != nil {
		t.Fatal(err)
	}
	legacyCopy := bytes.Clone(legacy)
	rep, err := ReplayHistorical(legacy)
	if err != nil {
		t.Fatalf("ReplayHistorical: %v", err)
	}
	if !rep.Historical || rep.Mode != HistoricalReplayMode || rep.ActiveEligible || !rep.Legacy || rep.ActiveReason != AbsentSupportReason {
		t.Fatalf("unexpected HistoricalReplay: %+v", rep)
	}
	if !slices.Equal(rep.Info.Tokens, []uint16{531, 1, 9, 8}) {
		t.Fatalf("legacy tokens = %v", rep.Info.Tokens)
	}
	// Mutating returned info cannot affect original bytes.
	rep.Info.Tokens[0] = 999
	rep.Info.Sender.Signing[0] ^= 0xff
	if !bytes.Equal(legacy, legacyCopy) || !bytes.Equal(env, origCopy) {
		t.Fatal("signed envelope bytes were mutated")
	}

	// Invalid sender/receiver identities rejected.
	if _, err := SealWithIdentities(nex.Identity{}, receiverPub, payload); !errors.Is(err, ErrInvalidIdentity) {
		t.Fatalf("zero sender err=%v, want ErrInvalidIdentity", err)
	}
	if _, err := SealWithIdentities(sender, nex.Public{}, payload); !errors.Is(err, ErrInvalidIdentity) {
		t.Fatalf("zero receiver err=%v, want ErrInvalidIdentity", err)
	}
}
