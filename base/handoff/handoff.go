// Package handoff records a single signed Fari teach frame for offline replay.
// The public identities travel with the frame. This establishes consistency
// within a recording. A receiver must separately pin the expected lesson or
// author before trusting an external recording. The payload is public.
package handoff

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"

	fari "github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

const vocabulary = "cogitamus/base/v1/teach(nonzero-u16:opcode,version,body)"

type recording struct {
	Sender   nex.Public      `json:"sender"`
	Receiver nex.Public      `json:"receiver"`
	Packet   json.RawMessage `json:"packet"`
}

func (r recording) stream() (*fari.Stream, error) {
	// Both public identities are freshly generated for each one-shot call.
	call := nex.Hash([]string{"cogitamus/base/handoff", r.Sender.ID(), r.Receiver.ID()})
	return fari.NewV1(call, nex.Hash(vocabulary), r.Sender, r.Receiver)
}

func valid(tokens []uint16) bool {
	return len(tokens) >= 3 && len(tokens) <= fari.MaxTokensV1 && !slices.Contains(tokens, 0)
}

// Seal signs one versioned lesson with a fresh teacher. Only public identity
// fields and the signed packet are serialized.
func Seal(payload []uint16) ([]byte, error) {
	if !valid(payload) {
		return nil, errors.New("handoff: expected nonzero opcode, version and body in a single frame")
	}
	key, err := nex.NewIdentity()
	if err != nil {
		return nil, err
	}
	var r recording
	r.Sender, err = key.Public()
	if err != nil {
		return nil, err
	}
	listener, err := nex.NewIdentity()
	if err != nil {
		return nil, err
	}
	r.Receiver, err = listener.Public()
	if err != nil {
		return nil, err
	}
	tx, err := r.stream()
	if err != nil {
		return nil, err
	}
	r.Packet, err = tx.Sign(key, "teach", payload, "")
	if err != nil {
		return nil, err
	}
	return json.Marshal(r)
}

// Open verifies the single signed frame before exposing its symbols. The
// caller decodes and checks the particular lesson's opcode, version and shape.
func Open(envelope []byte) ([]uint16, error) {
	_, tokens, _, err := openRecording(envelope)
	if err != nil {
		return nil, err
	}
	return tokens, nil
}

func openRecording(envelope []byte) (recording, []uint16, []byte, error) {
	var compact bytes.Buffer
	if len(envelope) > MaxEnvelopeBytes || json.Compact(&compact, envelope) != nil {
		return recording{}, nil, nil, errors.New("handoff: invalid recording")
	}
	var r recording
	if err := json.Unmarshal(compact.Bytes(), &r); err != nil {
		return recording{}, nil, nil, err
	}
	// Allow indentation but reject duplicate keys, aliases and extra fields.
	canonical, err := json.Marshal(r)
	if err != nil || !bytes.Equal(compact.Bytes(), canonical) {
		return recording{}, nil, nil, errors.New("handoff: noncanonical recording")
	}
	rx, err := r.stream()
	if err != nil {
		return recording{}, nil, nil, err
	}
	f, err := rx.Open(r.Sender.ID(), r.Packet)
	if err != nil {
		return recording{}, nil, nil, err
	}
	if f.Kind != "teach" || f.Seq != 1 || f.ReplyTo != "" || !valid(f.Tokens) {
		return recording{}, nil, nil, errors.New("handoff: expected a single teach frame")
	}
	return r, f.Tokens, canonical, nil
}
