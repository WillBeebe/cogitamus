package handoff

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	// MaxEnvelopeBytes is the maximum accepted byte length of a signed teach recording.
	MaxEnvelopeBytes = 128 << 10

	// HistoricalReplayMode marks replay output produced without active selection authority.
	HistoricalReplayMode = "historical_replay"

	// AbsentSupportReason marks a legacy or unsupported envelope ineligible for active selection.
	AbsentSupportReason = "absent_support"
)

var (
	// ErrInvalidEnvelope reports a malformed, oversized, noncanonical, or badly signed recording.
	ErrInvalidEnvelope = errors.New("handoff: invalid signed envelope")
	// ErrDigestMismatch reports a verified envelope whose canonical SHA-256 differs from expectedDigest.
	ErrDigestMismatch = errors.New("handoff: envelope digest mismatch")
	// ErrSenderMismatch reports a verified envelope whose sender identity differs from expectedSenderID.
	ErrSenderMismatch = errors.New("handoff: envelope sender mismatch")
	// ErrInvalidIdentity reports a malformed or low-order sender or receiver identity.
	ErrInvalidIdentity = errors.New("handoff: invalid identity")
)

// EnvelopeInfo describes a cryptographically verified teach recording without
// modifying its existing signed wire format. Internal consistency of the
// recording alone does NOT establish authority; callers must separately pin
// expected digests, trusted sender identities, and a verified support record.
type EnvelopeInfo struct {
	Tokens     []uint16
	Opcode     uint16
	Version    uint16
	Sender     nex.Public
	SenderID   string
	ReceiverID string
	// Digest is the lowercase 64-hex SHA-256 of the verified canonical compact recording JSON.
	Digest string
	// RawDigest is the lowercase 64-hex SHA-256 of the exact input envelope bytes.
	RawDigest string
}

// HistoricalReplay wraps a verified legacy or historical lesson recording for
// read-only replay. Historical is always true and ActiveEligible is always false.
type HistoricalReplay struct {
	Historical     bool
	Mode           string
	ActiveEligible bool
	Legacy         bool
	ActiveReason   string
	Info           EnvelopeInfo
}

// SealWithIdentities signs one versioned lesson using caller-supplied sender and
// receiver identities without changing the existing recording wire schema. The
// returned canonical JSON envelope is fully compatible with Open and OpenVerified.
func SealWithIdentities(sender nex.Identity, receiver nex.Public, payload []uint16) ([]byte, error) {
	if !valid(payload) {
		return nil, errors.New("handoff: expected nonzero opcode, version and body in a single frame")
	}
	pub, err := sender.Public()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidIdentity, err)
	}
	if err := receiver.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidIdentity, err)
	}
	r := recording{
		Sender:   pub,
		Receiver: receiver,
	}
	tx, err := r.stream()
	if err != nil {
		return nil, err
	}
	r.Packet, err = tx.Sign(sender, "teach", payload, "")
	if err != nil {
		return nil, err
	}
	return json.Marshal(r)
}

// OpenVerified verifies a signed recording and returns defensive copies of its
// payload tokens, public sender key, identity IDs, and canonical SHA-256 digest.
// Existing signed bytes are never altered.
func OpenVerified(envelope []byte) (EnvelopeInfo, error) {
	r, tokens, canonical, err := openRecording(envelope)
	if err != nil {
		return EnvelopeInfo{}, fmt.Errorf("%w: %v", ErrInvalidEnvelope, err)
	}
	if err := r.Sender.Validate(); err != nil {
		return EnvelopeInfo{}, fmt.Errorf("%w: sender: %v", ErrInvalidIdentity, err)
	}
	if err := r.Receiver.Validate(); err != nil {
		return EnvelopeInfo{}, fmt.Errorf("%w: receiver: %v", ErrInvalidIdentity, err)
	}
	canonSum := sha256.Sum256(canonical)
	rawSum := sha256.Sum256(envelope)
	return EnvelopeInfo{
		Tokens:  slices.Clone(tokens),
		Opcode:  tokens[0],
		Version: tokens[1],
		Sender: nex.Public{
			Signing:    bytes.Clone(r.Sender.Signing),
			Encryption: bytes.Clone(r.Sender.Encryption),
		},
		SenderID:   r.Sender.ID(),
		ReceiverID: r.Receiver.ID(),
		Digest:     hex.EncodeToString(canonSum[:]),
		RawDigest:  hex.EncodeToString(rawSum[:]),
	}, nil
}

// VerifyPinned verifies envelope against both an independently supplied
// lowercase 64-hex canonical digest and a non-empty expected sender ID.
// Both pins are mandatory so self-consistent envelopes cannot self-authorize.
func VerifyPinned(envelope []byte, expectedDigest, expectedSenderID string) (EnvelopeInfo, error) {
	if !isLowerHex64(expectedDigest) {
		return EnvelopeInfo{}, fmt.Errorf("%w: expected lowercase 64-hex digest", ErrDigestMismatch)
	}
	if expectedSenderID == "" || strings.TrimSpace(expectedSenderID) != expectedSenderID {
		return EnvelopeInfo{}, fmt.Errorf("%w: expected non-empty sender ID", ErrSenderMismatch)
	}
	info, err := OpenVerified(envelope)
	if err != nil {
		return EnvelopeInfo{}, err
	}
	if subtle.ConstantTimeCompare([]byte(info.Digest), []byte(expectedDigest)) != 1 {
		return EnvelopeInfo{}, fmt.Errorf("%w: got %s want %s", ErrDigestMismatch, info.Digest, expectedDigest)
	}
	if subtle.ConstantTimeCompare([]byte(info.SenderID), []byte(expectedSenderID)) != 1 {
		return EnvelopeInfo{}, fmt.Errorf("%w: got %s want %s", ErrSenderMismatch, info.SenderID, expectedSenderID)
	}
	return info, nil
}

// ReplayHistorical opens an existing legacy or historical signed lesson without
// requiring a support record or mutating signed bytes. The returned record is
// explicitly marked Historical=true and ActiveEligible=false so legacy lessons
// remain replayable while staying outside active selection.
func ReplayHistorical(envelope []byte) (HistoricalReplay, error) {
	info, err := OpenVerified(envelope)
	if err != nil {
		return HistoricalReplay{}, err
	}
	return HistoricalReplay{
		Historical:     true,
		Mode:           HistoricalReplayMode,
		ActiveEligible: false,
		Legacy:         true,
		ActiveReason:   AbsentSupportReason,
		Info:           info,
	}, nil
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
