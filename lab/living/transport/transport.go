// Package transport runs a Nexum live transcript stream between independent
// sender and receiver objects in one process. It measures signed JSON, with
// base64 payloads and a final seal. Network and encryption are outside the test.
package transport

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	streamID = "living-v1"
	// Includes slack beyond a maximal base64 payload and this profile's fields.
	maxJSON = 4*((nex.MaxPacketPayloadBytes+2)/3) + 2048
)

// Session uses one ephemeral signing identity. Serialize calls in stream order.
// Nexum retains packets to validate the final seal. Rotate sessions before the
// stream limit or sooner to bound memory. The dictionary belongs to the caller.
type Session struct {
	tx *nex.PacketStreamBuilder
	rx *nex.PacketStreamVerifier
}

// New pins the sender's public identity directly on the local receiver.
// The zero total denotes an open-ended stream. Payloads can vary per packet.
func New() (*Session, error) {
	key, err := nex.NewIdentity()
	if err != nil {
		return nil, err
	}
	pub, err := key.Public()
	if err != nil {
		return nil, err
	}
	tx, err := nex.NewPacketStreamBuilder(key, streamID, nex.PacketKindTranscript, 0, nex.MaxPacketPayloadBytes)
	if err != nil {
		return nil, err
	}
	rx, err := nex.NewPacketStreamVerifier(pub, streamID, nex.PacketKindTranscript, 0)
	if err != nil {
		return nil, err
	}
	return &Session{tx: tx, rx: rx}, nil
}

// Sign advances the sender and returns exactly one JSON object, no delimiter.
// The byte limit applies to the input, before signatures or JSON encoding.
func (s *Session) Sign(payload []byte) ([]byte, error) {
	packet, err := s.tx.AppendPacket(payload, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	return json.Marshal(packet)
}

// Open returns a packet payload only after sequential verification. A sender
// can still truncate a stream until Seal authenticates the complete sequence.
func (s *Session) Open(frame []byte) ([]byte, error) {
	if len(frame) > maxJSON {
		return nil, errors.New("transport: JSON frame exceeds live profile limit")
	}
	var packet nex.SignedPacket
	if err := json.Unmarshal(frame, &packet); err != nil {
		return nil, err
	}
	if err := s.rx.VerifyNext(packet); err != nil {
		return nil, err
	}
	return packet.PayloadBytes, nil
}

// Seal is terminal. Call it once after every signed packet has been opened.
// A failed verification makes this session unusable. Report seal bytes and
// timing separately since finalization depends on the entire transcript.
func (s *Session) Seal() (int, error) {
	seal, err := s.tx.Seal("")
	if err != nil {
		return 0, err
	}
	data, err := json.Marshal(seal)
	if err != nil {
		return 0, err
	}
	var received nex.PacketStreamSeal
	if err := json.Unmarshal(data, &received); err != nil {
		return 0, err
	}
	return len(data), s.rx.VerifySeal(received)
}
