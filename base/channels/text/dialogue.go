package text

import (
	"context"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/WillBeebe/cogitamus/base/channels"
)

// DialogueMessage represents a Channel 0 user dialogue payload prior to
// encoding onto the million-grid carrier.
type DialogueMessage struct {
	MessageID string
	Text      string
}

// DialogueObservation represents a decoded Channel 0 dialogue observation.
// It preserves exact multilingual UTF-8 bytes and carries zero command
// execution authority (ObservationOnly is always true).
type DialogueObservation struct {
	Domain          channels.Domain
	Text            string
	Raw             []byte
	CodecName       string
	CodecPin        string
	ObservationOnly bool
}

// IsObservationOnly reports whether this dialogue observation is strictly
// non-executable.
func (o DialogueObservation) IsObservationOnly() bool {
	return o.ObservationOnly && !o.CanExecute()
}

// CanExecute always returns false; dialogue observations have zero command
// execution authority.
func (DialogueObservation) CanExecute() bool { return false }

// DialogueAdapter implements Channel 0 (Dialogue) lossless UTF-8 validation,
// multilingual tokenization via an explicit Codec, UTF-8-boundary fragmentation,
// and scheduler Analyze callback integration.
type DialogueAdapter struct {
	codec      Codec
	fragmenter *Fragmenter
}

// NewDialogueAdapter constructs a Channel 0 Dialogue adapter bound to codec.
// Callers must pass an explicit ByteCodec or verified PinnedDictionary.
func NewDialogueAdapter(codec Codec) (*DialogueAdapter, error) {
	if codec == nil {
		return nil, ErrNilCodec
	}
	frag, err := NewFragmenter(codec, MaxWindowTokens, 0)
	if err != nil {
		return nil, err
	}
	return &DialogueAdapter{
		codec:      codec,
		fragmenter: frag,
	}, nil
}

// Codec returns the explicit codec configured on this adapter.
func (a *DialogueAdapter) Codec() Codec {
	if a == nil {
		return nil
	}
	return a.codec
}

// Validate checks that data is non-empty strict UTF-8 suitable for Channel 0.
func (DialogueAdapter) Validate(data []byte) error {
	if len(data) == 0 {
		return ErrEmptyInput
	}
	if !utf8.Valid(data) {
		return ErrInvalidUTF8
	}
	return nil
}

// Encode validates msg.Text as strict UTF-8 and encodes it into a single
// packed eight-lane million-address carrier window (<= 1,152 IDs).
func (a *DialogueAdapter) Encode(msg DialogueMessage) ([]uint32, error) {
	if a == nil || a.codec == nil {
		return nil, ErrNilCodec
	}
	return a.EncodeBytes([]byte(msg.Text))
}

// EncodeBytes validates raw as strict UTF-8 and encodes it into a single
// packed eight-lane million-address carrier window (<= 1,152 IDs).
func (a *DialogueAdapter) EncodeBytes(raw []byte) ([]uint32, error) {
	if a == nil || a.codec == nil {
		return nil, ErrNilCodec
	}
	if !utf8.Valid(raw) {
		return nil, ErrInvalidUTF8
	}
	return EncodeWindow(a.codec, raw)
}

// Decode unpacks a Channel 0 carrier window, validates strict UTF-8, and
// returns a strictly non-executable DialogueObservation preserving exact bytes.
func (a *DialogueAdapter) Decode(window []uint32) (DialogueObservation, error) {
	if a == nil || a.codec == nil {
		return DialogueObservation{}, ErrNilCodec
	}
	raw, err := DecodeWindow(a.codec, window)
	if err != nil {
		return DialogueObservation{}, err
	}
	if !utf8.Valid(raw) {
		return DialogueObservation{}, ErrInvalidUTF8
	}
	return DialogueObservation{
		Domain:          channels.Dialogue,
		Text:            string(raw),
		Raw:             slices.Clone(raw),
		CodecName:       a.codec.Name(),
		CodecPin:        a.codec.Pin(),
		ObservationOnly: true,
	}, nil
}

// Fragment splits an oversized multilingual dialogue message strictly at UTF-8
// rune boundaries so each fragment window is valid UTF-8 and <= 1,152 IDs.
func (a *DialogueAdapter) Fragment(messageID string, text string) ([]FragmentWindow, error) {
	if a == nil || a.fragmenter == nil {
		return nil, ErrNilCodec
	}
	return a.fragmenter.FragmentWindows(messageID, []byte(text))
}

// Reassemble validates and decodes a sequence of fragmented Channel 0 carrier
// windows using r and returns a complete DialogueObservation when all fragments
// have arrived.
func (a *DialogueAdapter) Reassemble(r *Reassembler, frag Fragment, window []uint32) (DialogueObservation, bool, error) {
	if a == nil || a.codec == nil {
		return DialogueObservation{}, false, ErrNilCodec
	}
	if r == nil {
		return DialogueObservation{}, false, ErrInvalidFragment
	}
	raw, err := DecodeWindow(a.codec, window)
	if err != nil {
		return DialogueObservation{}, false, err
	}
	if !utf8.Valid(raw) {
		return DialogueObservation{}, false, ErrInvalidUTF8
	}
	frag.Payload = raw
	assembled, done, err := r.Add(frag)
	if err != nil || !done {
		return DialogueObservation{}, false, err
	}
	return DialogueObservation{
		Domain:          channels.Dialogue,
		Text:            string(assembled),
		Raw:             assembled,
		CodecName:       a.codec.Name(),
		CodecPin:        a.codec.Pin(),
		ObservationOnly: true,
	}, true, nil
}

// Analyze implements channels.Analyze for Channel 0 (Dialogue).
func (a *DialogueAdapter) Analyze(ctx context.Context, f channels.Frame) ([]uint32, error) {
	if a == nil || a.codec == nil {
		return nil, ErrNilCodec
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if f.Domain != channels.Dialogue {
		return nil, fmt.Errorf("%w: expected domain %d (dialogue), got %d", ErrWrongDomain, channels.Dialogue, f.Domain)
	}
	if err := a.Validate(f.Data); err != nil {
		return nil, err
	}
	return EncodeWindow(a.codec, f.Data)
}
