// Package text implements production adapters and lossless tokenization for
// Cogitamus text and machine-communication channels: Channel 0 (Dialogue),
// Channel 1 (Routing), and Channel 2 (Captions).
//
// It keeps the Fari million-address eight-lane carrier strictly separate from
// the pinned vocabulary/tokenizer, stores exact token counts before padding so
// literal zero IDs round-trip losslessly, and ensures all text observations have
// zero command execution authority.
package text

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/fari/wire/million"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	// Lanes is the number of ordered token positions per Fari observation word.
	Lanes = million.Lanes

	// TokenChoices is the exclusive upper bound for valid million-grid token IDs.
	TokenChoices = million.Count

	// MaxTokenID is the largest valid million-grid token ID (999,999).
	MaxTokenID = uint32(million.Count - 1)

	// MaxWindowIDs is the locked maximum number of IDs in a single observation
	// window (144 eight-lane words = 1,152 IDs).
	MaxWindowIDs = 1152

	// MaxWindowTokens is the maximum number of payload token IDs in one window
	// because lane 0 stores the exact token count prior to eight-lane zero padding.
	MaxWindowTokens = MaxWindowIDs - 1

	// MaxFragmentMessageIDBytes bounds Fragment.MessageID length.
	MaxFragmentMessageIDBytes = 256

	// DefaultMaxPendingFragments bounds concurrent incomplete messages tracked by Reassembler.
	DefaultMaxPendingFragments = 256

	defaultMaxCompletedHistory = 4096
	byteCodecName              = "cogitamus-byte-codec/v1"
)

var (
	ErrNilCodec               = errors.New("text: nil codec")
	ErrEmptyInput             = errors.New("text: empty input")
	ErrWrongDomain            = errors.New("text: wrong channel domain")
	ErrInvalidTokenID         = errors.New("text: token ID out of range")
	ErrUnknownTokenID         = errors.New("text: unknown token ID in dictionary")
	ErrInvalidWindow          = errors.New("text: invalid carrier window")
	ErrWindowTooLarge         = errors.New("text: window exceeds 1152-ID ceiling")
	ErrPinMissing             = errors.New("text: missing SHA-256 codec pin")
	ErrPinMismatch            = errors.New("text: codec SHA-256 pin mismatch")
	ErrInvalidDictionary      = errors.New("text: invalid pinned dictionary")
	ErrDuplicateTokenID       = errors.New("text: duplicate dictionary token ID")
	ErrUntokenizable          = errors.New("text: input bytes cannot be segmented by pinned dictionary")
	ErrInvalidUTF8            = errors.New("text: invalid UTF-8 sequence")
	ErrInvalidFragment        = errors.New("text: invalid fragment metadata")
	ErrFragmentMismatch       = errors.New("text: fragment metadata mismatch for message")
	ErrDuplicateFragment      = errors.New("text: duplicate fragment index")
	ErrMissingFragment        = errors.New("text: missing fragments")
	ErrFragmentTooSmall       = errors.New("text: fragment limit smaller than a single UTF-8 rune")
	ErrMessageComplete        = errors.New("text: message already completed")
	ErrUnknownMessage         = errors.New("text: unknown message ID")
	ErrTooManyPending         = errors.New("text: pending fragment table full")
	ErrNonObservationRejected = errors.New("text: non-observation payload rejected")
)

// Codec separates vocabulary tokenization from the Fari million-address carrier.
// Implementations convert between exact payload bytes and token IDs in [0, 999999]
// and provide an immutable SHA-256 Pin identifying the exact mapping.
type Codec interface {
	Name() string
	Pin() string
	Encode(data []byte) ([]uint32, error)
	Decode(tokens []uint32) ([]byte, error)
}

// VerifyPin verifies that codec is non-nil and its SHA-256 pin matches expectedPin.
// Missing, malformed, or mismatched pins are rejected without guessing.
func VerifyPin(codec Codec, expectedPin string) error {
	if codec == nil {
		return ErrNilCodec
	}
	if strings.TrimSpace(expectedPin) == "" {
		return ErrPinMissing
	}
	wantBytes, err := decodePinHex(expectedPin)
	if err != nil {
		return fmt.Errorf("%w: invalid expected pin format", ErrPinMismatch)
	}
	actualPin := codec.Pin()
	gotBytes, err := decodePinHex(actualPin)
	if err != nil {
		return fmt.Errorf("%w: invalid codec pin format", ErrPinMismatch)
	}
	if subtle.ConstantTimeCompare(gotBytes, wantBytes) != 1 || actualPin != strings.ToLower(expectedPin) {
		return fmt.Errorf("%w: got %s want %s", ErrPinMismatch, actualPin, expectedPin)
	}
	return nil
}

// MatchCodecs verifies that local and remote codecs share the exact same name
// and SHA-256 pin before exchanging observation windows.
func MatchCodecs(local, remote Codec) error {
	if local == nil || remote == nil {
		return ErrNilCodec
	}
	if local.Name() != remote.Name() {
		return fmt.Errorf("%w: codec name mismatch (%q vs %q)", ErrPinMismatch, local.Name(), remote.Name())
	}
	return VerifyPin(local, remote.Pin())
}

func decodePinHex(pin string) ([]byte, error) {
	if len(pin) != sha256.Size*2 {
		return nil, ErrPinMismatch
	}
	b, err := hex.DecodeString(pin)
	if err != nil || len(b) != sha256.Size {
		return nil, ErrPinMismatch
	}
	return b, nil
}

// HandshakeParamsFor derives typed text codec.HandshakeParams from cfg,
// effective features, and epoch with c's Name() and Pin() explicitly bound
// separately from the wire carrier identity and Base lesson.
func HandshakeParamsFor(cfg channels.Config, effective channels.Features, epoch uint64, c Codec) (codec.HandshakeParams, error) {
	if c == nil {
		return codec.HandshakeParams{}, fmt.Errorf("%w: %w", ErrNilCodec, codec.ErrTextTokenizerRequired)
	}
	pin := c.Pin()
	if strings.TrimSpace(pin) == "" {
		return codec.HandshakeParams{}, fmt.Errorf("%w: %w", ErrPinMissing, codec.ErrTextTokenizerRequired)
	}
	if err := VerifyPin(c, pin); err != nil {
		return codec.HandshakeParams{}, fmt.Errorf("%w: %w", err, codec.ErrTextTokenizerMismatch)
	}
	if pin == codec.LegacyCarrierIdentitySHA256 {
		return codec.HandshakeParams{}, fmt.Errorf("%w: %w: carrier-only digest cannot bind text codec", ErrPinMismatch, codec.ErrTextTokenizerMismatch)
	}
	return channels.HandshakeParamsWithTextTokenizer(cfg, effective, epoch, c)
}

// BindWireOptions verifies c against opts.Agreed and returns WireOptions bound
// to c so StartWireSession enforces the exact negotiated text codec pin.
func BindWireOptions(opts channels.WireOptions, c Codec) (channels.WireOptions, error) {
	if err := verifyAgreedCodec(opts.Agreed, c); err != nil {
		return channels.WireOptions{}, err
	}
	opts.TextTokenizer = c
	return opts, nil
}

// StartTypedWireSession explicitly verifies c and its Codec.Pin() against
// opts.Agreed before starting a channels.WireSession. Missing, mismatched, or
// merely carrier-matching pins are rejected prior to session initialization.
func StartTypedWireSession(parent context.Context, c Codec, analyzers [channels.Count]channels.Analyze, opts channels.WireOptions) (*channels.WireSession, error) {
	bound, err := BindWireOptions(opts, c)
	if err != nil {
		return nil, err
	}
	return channels.StartTextWireSession(parent, c, analyzers, bound)
}

// NewTypedWireReceiver verifies c and its Codec.Pin() against agreed before
// constructing a channels.WireReceiver.
func NewTypedWireReceiver(authorPub nex.Public, agreed codec.AgreedSession, c Codec) (*channels.WireReceiver, error) {
	if err := verifyAgreedCodec(agreed, c); err != nil {
		return nil, err
	}
	return channels.NewTextWireReceiver(authorPub, agreed, c)
}

func verifyAgreedCodec(agreed codec.AgreedSession, c Codec) error {
	if c == nil {
		return fmt.Errorf("%w: %w", ErrNilCodec, codec.ErrTextTokenizerRequired)
	}
	pin := c.Pin()
	if strings.TrimSpace(pin) == "" {
		return fmt.Errorf("%w: %w", ErrPinMissing, codec.ErrTextTokenizerRequired)
	}
	if err := VerifyPin(c, pin); err != nil {
		return fmt.Errorf("%w: %w", err, codec.ErrTextTokenizerMismatch)
	}
	if err := agreed.VerifyTextCodec(c.Name(), pin); err != nil {
		if errors.Is(err, codec.ErrTextTokenizerRequired) {
			return fmt.Errorf("%w: %w", ErrPinMissing, err)
		}
		return fmt.Errorf("%w: %w", ErrPinMismatch, err)
	}
	return nil
}

// PaddedWindowLen returns the canonical eight-lane padded window length for
// tokenCount payload tokens plus the leading exact-count lane.
func PaddedWindowLen(tokenCount int) (int, error) {
	if tokenCount < 0 {
		return 0, ErrInvalidWindow
	}
	if tokenCount > MaxWindowTokens {
		return 0, fmt.Errorf("%w: %d tokens exceeds max %d", ErrWindowTooLarge, tokenCount, MaxWindowTokens)
	}
	return (tokenCount + Lanes) / Lanes * Lanes, nil
}

// PackWindow places exact token count in lane 0 followed by tokens and eight-lane
// zero padding. Because lane 0 holds the explicit count, literal zero IDs anywhere
// in tokens (including trailing zeros) round-trip 100% losslessly.
func PackWindow(tokens []uint32) ([]uint32, error) {
	padded, err := PaddedWindowLen(len(tokens))
	if err != nil {
		return nil, err
	}
	for i, id := range tokens {
		if id >= TokenChoices {
			return nil, fmt.Errorf("%w: token[%d]=%d >= %d", ErrInvalidTokenID, i, id, TokenChoices)
		}
	}
	win := make([]uint32, padded)
	win[0] = uint32(len(tokens))
	copy(win[1:], tokens)
	return win, nil
}

// UnpackWindow validates an eight-lane Fari million-address window, verifies its
// exact token count and zero-filled padding lanes, and returns the exact unpadded
// token IDs (preserving any literal zero IDs).
func UnpackWindow(window []uint32) ([]uint32, error) {
	if len(window) == 0 || len(window)%Lanes != 0 {
		return nil, fmt.Errorf("%w: length %d must be a positive multiple of %d", ErrInvalidWindow, len(window), Lanes)
	}
	if len(window) > MaxWindowIDs {
		return nil, fmt.Errorf("%w: window has %d IDs (max %d)", ErrWindowTooLarge, len(window), MaxWindowIDs)
	}
	for i, id := range window {
		if id >= TokenChoices {
			return nil, fmt.Errorf("%w: window[%d]=%d >= %d", ErrInvalidTokenID, i, id, TokenChoices)
		}
	}
	count := int(window[0])
	expectedLen, err := PaddedWindowLen(count)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid leading count %d", ErrInvalidWindow, count)
	}
	if len(window) != expectedLen {
		return nil, fmt.Errorf("%w: window length %d does not match canonical padded length %d for count %d", ErrInvalidWindow, len(window), expectedLen, count)
	}
	for i := 1 + count; i < len(window); i++ {
		if window[i] != 0 {
			return nil, fmt.Errorf("%w: non-zero padding at lane %d (%d)", ErrInvalidWindow, i, window[i])
		}
	}
	return slices.Clone(window[1 : 1+count]), nil
}

// EncodeWindow tokenizes data with codec and packs the resulting tokens into a
// canonical eight-lane Fari million-address carrier window.
func EncodeWindow(codec Codec, data []byte) ([]uint32, error) {
	if codec == nil {
		return nil, ErrNilCodec
	}
	tokens, err := codec.Encode(data)
	if err != nil {
		return nil, err
	}
	return PackWindow(tokens)
}

// DecodeWindow unpacks a carrier window and decodes its tokens with codec back
// to the exact original payload bytes.
func DecodeWindow(codec Codec, window []uint32) ([]byte, error) {
	if codec == nil {
		return nil, ErrNilCodec
	}
	tokens, err := UnpackWindow(window)
	if err != nil {
		return nil, err
	}
	return codec.Decode(tokens)
}

// ByteCodec is an explicit, deterministic, 100% lossless byte-level Codec
// mapping byte b (0x00..0xFF) directly to token ID uint32(b) in [0, 255].
// Because byte 0x00 encodes as literal token ID 0, it exercises lossless zero-ID
// round-trips over PackWindow/UnpackWindow.
type ByteCodec struct{}

// NewByteCodec returns the deterministic reversible ByteCodec.
func NewByteCodec() ByteCodec { return ByteCodec{} }

var byteCodecPin = sync.OnceValue(func() string {
	h := sha256.New()
	h.Write([]byte("cogitamus-text-codec/v1\x00"))
	h.Write([]byte(million.Profile))
	h.Write([]byte("\x00" + byteCodecName + "\x00256"))
	return hex.EncodeToString(h.Sum(nil))
})

// Name returns the canonical ByteCodec identifier.
func (ByteCodec) Name() string { return byteCodecName }

// Pin returns the deterministic SHA-256 hex digest of ByteCodec.
func (ByteCodec) Pin() string { return byteCodecPin() }

// VerifyPin checks that expectedPin matches ByteCodec's deterministic SHA-256 pin.
func (b ByteCodec) VerifyPin(expectedPin string) error {
	return VerifyPin(b, expectedPin)
}

// Encode maps every byte b in data directly to token ID uint32(b).
func (ByteCodec) Encode(data []byte) ([]uint32, error) {
	tokens := make([]uint32, len(data))
	for i, b := range data {
		tokens[i] = uint32(b)
	}
	return tokens, nil
}

// Decode maps token IDs in [0, 255] back to raw bytes, rejecting any ID >= 256.
func (ByteCodec) Decode(tokens []uint32) ([]byte, error) {
	out := make([]byte, len(tokens))
	for i, id := range tokens {
		if id >= 256 {
			return nil, fmt.Errorf("%w: byte codec token[%d]=%d >= 256", ErrInvalidTokenID, i, id)
		}
		out[i] = byte(id)
	}
	return out, nil
}

// DictionaryEntry associates a unique million-grid token ID with a non-empty byte slice.
type DictionaryEntry struct {
	ID    uint32
	Bytes []byte
}

// ByteBaseEntries returns the 256 canonical single-byte dictionary entries
// mapping byte b (0x00..0xFF) to ID uint32(b). Callers building subword/phrase
// dictionaries can append multi-byte entries at IDs >= 256 for arbitrary-byte
// lossless coverage.
func ByteBaseEntries() []DictionaryEntry {
	entries := make([]DictionaryEntry, 256)
	for i := range 256 {
		entries[i] = DictionaryEntry{
			ID:    uint32(i),
			Bytes: []byte{byte(i)},
		}
	}
	return entries
}

type trieEdge struct {
	b    byte
	node int32
}

type trieNode struct {
	hasID bool
	id    uint32
	edges []trieEdge
}

func (n *trieNode) find(b byte) int32 {
	if len(n.edges) <= 8 {
		for _, e := range n.edges {
			if e.b == b {
				return e.node
			}
		}
		return -1
	}
	i, j := 0, len(n.edges)
	for i < j {
		h := int(uint(i+j) >> 1)
		if n.edges[h].b < b {
			i = h + 1
		} else {
			j = h
		}
	}
	if i < len(n.edges) && n.edges[i].b == b {
		return n.edges[i].node
	}
	return -1
}

// PinnedDictionary is an immutable vocabulary Codec protected by a verified
// SHA-256 pin. It rejects missing or mismatched pins, rejects unknown tokens,
// and never guesses missing mappings.
type PinnedDictionary struct {
	name      string
	pin       string
	byID      map[uint32][]byte
	trie      []trieNode
	maxTokLen int
}

// ComputeDictionaryPin computes the canonical lowercase SHA-256 pin for a
// dictionary name and set of unique (ID, Bytes) entries.
func ComputeDictionaryPin(name string, entries []DictionaryEntry) (string, error) {
	sorted, err := validateAndSortEntries(name, entries)
	if err != nil {
		return "", err
	}
	return hashSortedEntries(name, sorted), nil
}

func validateAndSortEntries(name string, entries []DictionaryEntry) ([]DictionaryEntry, error) {
	if strings.TrimSpace(name) == "" {
		return nil, fmt.Errorf("%w: empty dictionary name", ErrInvalidDictionary)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: empty dictionary entries", ErrInvalidDictionary)
	}
	seenIDs := make(map[uint32]struct{}, len(entries))
	seenBytes := make(map[string]uint32, len(entries))
	sorted := make([]DictionaryEntry, len(entries))
	for i, e := range entries {
		if e.ID >= TokenChoices {
			return nil, fmt.Errorf("%w: dictionary entry ID %d >= %d", ErrInvalidTokenID, e.ID, TokenChoices)
		}
		if len(e.Bytes) == 0 {
			return nil, fmt.Errorf("%w: empty byte sequence for ID %d", ErrInvalidDictionary, e.ID)
		}
		if _, dup := seenIDs[e.ID]; dup {
			return nil, fmt.Errorf("%w: ID %d", ErrDuplicateTokenID, e.ID)
		}
		key := string(e.Bytes)
		if prevID, dup := seenBytes[key]; dup {
			return nil, fmt.Errorf("%w: duplicate byte sequence for IDs %d and %d", ErrInvalidDictionary, prevID, e.ID)
		}
		seenIDs[e.ID] = struct{}{}
		seenBytes[key] = e.ID
		sorted[i] = DictionaryEntry{
			ID:    e.ID,
			Bytes: slices.Clone(e.Bytes),
		}
	}
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].ID < sorted[j].ID
	})
	return sorted, nil
}

func hashSortedEntries(name string, sorted []DictionaryEntry) string {
	h := sha256.New()
	h.Write([]byte("cogitamus-text-dict/v1\x00"))
	h.Write([]byte(million.Profile))
	h.Write([]byte("\x00"))
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(name)))
	h.Write(lenBuf[:])
	h.Write([]byte(name))
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(sorted)))
	h.Write(lenBuf[:])
	for _, e := range sorted {
		binary.BigEndian.PutUint32(lenBuf[:], e.ID)
		h.Write(lenBuf[:])
		binary.BigEndian.PutUint32(lenBuf[:], uint32(len(e.Bytes)))
		h.Write(lenBuf[:])
		h.Write(e.Bytes)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// NewPinnedDictionary constructs a PinnedDictionary after validating all entries
// and verifying that the computed SHA-256 pin strictly matches expectedPin.
func NewPinnedDictionary(name string, entries []DictionaryEntry, expectedPin string) (*PinnedDictionary, error) {
	if strings.TrimSpace(expectedPin) == "" {
		return nil, ErrPinMissing
	}
	wantBytes, err := decodePinHex(expectedPin)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid expected pin format", ErrPinMismatch)
	}
	sorted, err := validateAndSortEntries(name, entries)
	if err != nil {
		return nil, err
	}
	actualPin := hashSortedEntries(name, sorted)
	gotBytes, _ := hex.DecodeString(actualPin)
	if subtle.ConstantTimeCompare(gotBytes, wantBytes) != 1 || actualPin != strings.ToLower(expectedPin) {
		return nil, fmt.Errorf("%w: dictionary %q pin mismatch (got %s want %s)", ErrPinMismatch, name, actualPin, expectedPin)
	}

	d := &PinnedDictionary{
		name: name,
		pin:  actualPin,
		byID: make(map[uint32][]byte, len(sorted)),
		trie: make([]trieNode, 1),
	}
	for _, e := range sorted {
		d.byID[e.ID] = e.Bytes
		if len(e.Bytes) > d.maxTokLen {
			d.maxTokLen = len(e.Bytes)
		}
		d.insertTrie(e.Bytes, e.ID)
	}
	for i := range d.trie {
		if len(d.trie[i].edges) > 1 {
			sort.Slice(d.trie[i].edges, func(a, b int) bool {
				return d.trie[i].edges[a].b < d.trie[i].edges[b].b
			})
		}
	}
	return d, nil
}

func (d *PinnedDictionary) insertTrie(b []byte, id uint32) {
	cur := int32(0)
	for _, ch := range b {
		next := d.trie[cur].find(ch)
		if next < 0 {
			next = int32(len(d.trie))
			d.trie = append(d.trie, trieNode{})
			d.trie[cur].edges = append(d.trie[cur].edges, trieEdge{b: ch, node: next})
		}
		cur = next
	}
	d.trie[cur].hasID = true
	d.trie[cur].id = id
}

// Name returns the pinned dictionary name.
func (d *PinnedDictionary) Name() string {
	if d == nil {
		return ""
	}
	return d.name
}

// Pin returns the verified lowercase SHA-256 hex digest of the dictionary.
func (d *PinnedDictionary) Pin() string {
	if d == nil {
		return ""
	}
	return d.pin
}

// VerifyPin verifies expectedPin against this dictionary's verified SHA-256 pin.
func (d *PinnedDictionary) VerifyPin(expectedPin string) error {
	return VerifyPin(d, expectedPin)
}

// Len returns the number of entries in the dictionary.
func (d *PinnedDictionary) Len() int {
	if d == nil {
		return 0
	}
	return len(d.byID)
}

// Encode segments data into the minimum-length token sequence supported by the
// pinned dictionary, breaking ties in favor of longer prefix matches and lower IDs.
// Any byte sequence without a valid segmentation returns ErrUntokenizable.
func (d *PinnedDictionary) Encode(data []byte) ([]uint32, error) {
	if d == nil {
		return nil, ErrNilCodec
	}
	n := len(data)
	if n == 0 {
		return []uint32{}, nil
	}
	dp := make([]int, n+1)
	stepLen := make([]int, n)
	stepID := make([]uint32, n)
	for i := range n {
		dp[i] = math.MaxInt
	}
	dp[n] = 0

	for i := n - 1; i >= 0; i-- {
		nodeIdx := int32(0)
		limit := min(n, i+d.maxTokLen)
		for j := i; j < limit; j++ {
			next := d.trie[nodeIdx].find(data[j])
			if next < 0 {
				break
			}
			nodeIdx = next
			node := &d.trie[nodeIdx]
			if !node.hasID || dp[j+1] == math.MaxInt {
				continue
			}
			cand := 1 + dp[j+1]
			matchLen := j + 1 - i
			if cand < dp[i] || (cand == dp[i] && (matchLen > stepLen[i] || (matchLen == stepLen[i] && node.id < stepID[i]))) {
				dp[i] = cand
				stepLen[i] = matchLen
				stepID[i] = node.id
			}
		}
	}
	if dp[0] == math.MaxInt {
		return nil, fmt.Errorf("%w: no pinned dictionary path covers input (%d bytes)", ErrUntokenizable, n)
	}
	out := make([]uint32, 0, dp[0])
	for pos := 0; pos < n; pos += stepLen[pos] {
		out = append(out, stepID[pos])
	}
	return out, nil
}

// Decode maps token IDs back to exact bytes using the pinned dictionary.
// Any token ID >= 1,000,000 or absent from the dictionary is rejected explicitly.
func (d *PinnedDictionary) Decode(tokens []uint32) ([]byte, error) {
	if d == nil {
		return nil, ErrNilCodec
	}
	total := 0
	for i, id := range tokens {
		if id >= TokenChoices {
			return nil, fmt.Errorf("%w: token[%d]=%d >= %d", ErrInvalidTokenID, i, id, TokenChoices)
		}
		seg, ok := d.byID[id]
		if !ok {
			return nil, fmt.Errorf("%w: token[%d]=%d absent from dictionary %q", ErrUnknownTokenID, i, id, d.name)
		}
		total += len(seg)
	}
	out := make([]byte, 0, total)
	for _, id := range tokens {
		out = append(out, d.byID[id]...)
	}
	return out, nil
}

// Fragment represents one ordered UTF-8-boundary slice of a fragmented message.
type Fragment struct {
	MessageID     string
	FragmentIndex uint32
	FragmentCount uint32
	Final         bool
	Payload       []byte
}

// Validate verifies structural invariants on a Fragment.
func (f Fragment) Validate(requireUTF8 bool) error {
	if f.MessageID == "" || len(f.MessageID) > MaxFragmentMessageIDBytes {
		return fmt.Errorf("%w: invalid message ID %q", ErrInvalidFragment, f.MessageID)
	}
	if !utf8.ValidString(f.MessageID) {
		return fmt.Errorf("%w: non-UTF-8 message ID", ErrInvalidUTF8)
	}
	if f.FragmentCount == 0 {
		return fmt.Errorf("%w: zero fragment count", ErrInvalidFragment)
	}
	if f.FragmentIndex >= f.FragmentCount {
		return fmt.Errorf("%w: fragment index %d >= count %d", ErrInvalidFragment, f.FragmentIndex, f.FragmentCount)
	}
	expectedFinal := f.FragmentIndex == f.FragmentCount-1
	if f.Final != expectedFinal {
		return fmt.Errorf("%w: final=%v disagrees with index %d/%d", ErrInvalidFragment, f.Final, f.FragmentIndex, f.FragmentCount)
	}
	if requireUTF8 && !utf8.Valid(f.Payload) {
		return ErrInvalidUTF8
	}
	return nil
}

// RevisionMeta returns matching ledger RevisionMeta for this fragment.
func (f Fragment) RevisionMeta() channels.RevisionMeta {
	return channels.RevisionMeta{
		MessageID:     f.MessageID,
		FragmentIndex: f.FragmentIndex,
		FragmentCount: f.FragmentCount,
		Final:         f.Final,
	}
}

// FragmentWindow pairs a Fragment with its tokenized tokens and packed 8-lane window.
type FragmentWindow struct {
	Fragment Fragment
	Tokens   []uint32
	Window   []uint32
}

// Fragmenter splits oversized UTF-8 messages strictly at UTF-8 rune boundaries so
// every fragment is valid UTF-8 and encodes within maxTokens (<= 1,151) tokens.
type Fragmenter struct {
	codec     Codec
	maxTokens int
	maxBytes  int
}

// NewFragmenter builds a Fragmenter using codec. When maxTokens is 0, it defaults
// to MaxWindowTokens (1,151). maxBytes <= 0 leaves byte length bounded only by maxTokens.
func NewFragmenter(codec Codec, maxTokens, maxBytes int) (*Fragmenter, error) {
	if codec == nil {
		return nil, ErrNilCodec
	}
	if maxTokens == 0 {
		maxTokens = MaxWindowTokens
	}
	if maxTokens < 1 || maxTokens > MaxWindowTokens {
		return nil, fmt.Errorf("%w: maxTokens %d must be in [1, %d]", ErrWindowTooLarge, maxTokens, MaxWindowTokens)
	}
	if maxBytes < 0 {
		return nil, fmt.Errorf("%w: negative maxBytes %d", ErrInvalidFragment, maxBytes)
	}
	return &Fragmenter{
		codec:     codec,
		maxTokens: maxTokens,
		maxBytes:  maxBytes,
	}, nil
}

// Fragment splits utf8Data at UTF-8 character boundaries into ordered fragments.
func (f *Fragmenter) Fragment(messageID string, utf8Data []byte) ([]Fragment, error) {
	fws, err := f.FragmentWindows(messageID, utf8Data)
	if err != nil {
		return nil, err
	}
	out := make([]Fragment, len(fws))
	for i, fw := range fws {
		out[i] = fw.Fragment
	}
	return out, nil
}

// FragmentWindows splits utf8Data at UTF-8 character boundaries and returns each
// fragment along with its encoded token IDs and packed eight-lane carrier window.
func (f *Fragmenter) FragmentWindows(messageID string, utf8Data []byte) ([]FragmentWindow, error) {
	if messageID == "" || len(messageID) > MaxFragmentMessageIDBytes {
		return nil, fmt.Errorf("%w: invalid message ID %q", ErrInvalidFragment, messageID)
	}
	if !utf8.ValidString(messageID) {
		return nil, ErrInvalidUTF8
	}
	if !utf8.Valid(utf8Data) {
		return nil, ErrInvalidUTF8
	}
	if len(utf8Data) == 0 {
		tokens, err := f.codec.Encode(nil)
		if err != nil {
			return nil, err
		}
		if len(tokens) > f.maxTokens {
			return nil, fmt.Errorf("%w: empty encoding %d > %d tokens", ErrWindowTooLarge, len(tokens), f.maxTokens)
		}
		win, err := PackWindow(tokens)
		if err != nil {
			return nil, err
		}
		return []FragmentWindow{{
			Fragment: Fragment{
				MessageID:     messageID,
				FragmentIndex: 0,
				FragmentCount: 1,
				Final:         true,
				Payload:       []byte{},
			},
			Tokens: tokens,
			Window: win,
		}}, nil
	}

	var chunks []FragmentWindow
	for pos := 0; pos < len(utf8Data); {
		end, tokens, err := f.nextChunk(utf8Data, pos)
		if err != nil {
			return nil, err
		}
		win, err := PackWindow(tokens)
		if err != nil {
			return nil, err
		}
		chunks = append(chunks, FragmentWindow{
			Fragment: Fragment{
				MessageID:     messageID,
				FragmentIndex: uint32(len(chunks)),
				Payload:       slices.Clone(utf8Data[pos:end]),
			},
			Tokens: tokens,
			Window: win,
		})
		pos = end
	}
	total := uint32(len(chunks))
	for i := range chunks {
		chunks[i].Fragment.FragmentCount = total
		chunks[i].Fragment.Final = uint32(i) == total-1
	}
	return chunks, nil
}

func (f *Fragmenter) nextChunk(data []byte, pos int) (int, []uint32, error) {
	hi := len(data)
	if f.maxBytes > 0 && pos+f.maxBytes < hi {
		hi = snapRuneBoundaryDown(data, pos, pos+f.maxBytes)
		if hi <= pos {
			return 0, nil, fmt.Errorf("%w: maxBytes=%d smaller than rune starting at byte %d", ErrFragmentTooSmall, f.maxBytes, pos)
		}
	}

	// Fast path: the entire remaining range up to hi fits inside maxTokens.
	if tokens, err := f.codec.Encode(data[pos:hi]); err == nil && len(tokens) <= f.maxTokens {
		return hi, tokens, nil
	}

	// Collect rune end positions within [pos, hi]. Usually only a bounded slice
	// up to hi is scanned; if no maxBytes is set, probe exponentially first so
	// huge inputs do not collect all rune offsets across the whole document.
	probeHi := hi
	if f.maxBytes == 0 {
		step := max(64, f.maxTokens*4)
		for pos+step < hi {
			candEnd := snapRuneBoundaryDown(data, pos, pos+step)
			if candEnd > pos {
				if tokens, err := f.codec.Encode(data[pos:candEnd]); err != nil || len(tokens) > f.maxTokens {
					probeHi = candEnd
					break
				}
			}
			step *= 2
		}
	}

	runeEnds := collectRuneEnds(data, pos, probeHi)
	loIdx, hiIdx := 0, len(runeEnds)-1
	bestIdx := -1
	var bestTokens []uint32
	for loIdx <= hiIdx {
		mid := int(uint(loIdx+hiIdx) >> 1)
		end := runeEnds[mid]
		tokens, err := f.codec.Encode(data[pos:end])
		if err == nil && len(tokens) <= f.maxTokens {
			bestIdx = mid
			bestTokens = tokens
			loIdx = mid + 1
		} else {
			hiIdx = mid - 1
		}
	}
	if bestIdx >= 0 {
		return runeEnds[bestIdx], bestTokens, nil
	}

	// Check if a longer prefix within a short lookahead satisfies a non-monotonic
	// multi-byte dictionary phrase, or confirm the single first rune exceeds limit.
	if _, err := f.codec.Encode(data[pos:runeEnds[0]]); err != nil {
		return 0, nil, err
	}
	return 0, nil, fmt.Errorf("%w: single UTF-8 rune at byte %d exceeds maxTokens=%d", ErrFragmentTooSmall, pos, f.maxTokens)
}

func snapRuneBoundaryDown(data []byte, minPos, target int) int {
	if target >= len(data) {
		return len(data)
	}
	for target > minPos && !utf8.RuneStart(data[target]) {
		target--
	}
	return target
}

func collectRuneEnds(data []byte, pos, limit int) []int {
	var ends []int
	for i := pos; i < limit; {
		_, size := utf8.DecodeRune(data[i:limit])
		i += size
		ends = append(ends, i)
	}
	return ends
}

type reassemblyState struct {
	count    uint32
	received uint32
	parts    [][]byte
	seen     []bool
}

// Reassembler validates and reassembles ordered or out-of-order UTF-8 fragments
// by MessageID while rejecting corrupt, mismatched, duplicate, or incomplete
// fragment sequences.
type Reassembler struct {
	mu           sync.Mutex
	requireUTF8  bool
	maxPending   int
	states       map[string]*reassemblyState
	completed    map[string]struct{}
	completedLog []string
}

// NewReassembler constructs a Reassembler enforcing UTF-8 validity on every
// fragment and reassembled payload. When maxPending <= 0, DefaultMaxPendingFragments is used.
func NewReassembler(maxPending int) *Reassembler {
	if maxPending <= 0 {
		maxPending = DefaultMaxPendingFragments
	}
	return &Reassembler{
		requireUTF8: true,
		maxPending:  maxPending,
		states:      make(map[string]*reassemblyState),
		completed:   make(map[string]struct{}),
	}
}

// Add inserts one Fragment into the Reassembler. When all fragments for
// f.MessageID have arrived, Add removes the message from active tracking, marks
// it complete, and returns (reassembledBytes, true, nil).
func (r *Reassembler) Add(f Fragment) ([]byte, bool, error) {
	if err := f.Validate(r.requireUTF8); err != nil {
		return nil, false, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, done := r.completed[f.MessageID]; done {
		return nil, false, fmt.Errorf("%w: message %q already completed (duplicate index %d)", ErrDuplicateFragment, f.MessageID, f.FragmentIndex)
	}

	st, exists := r.states[f.MessageID]
	if !exists {
		if len(r.states) >= r.maxPending {
			return nil, false, fmt.Errorf("%w: limit %d reached", ErrTooManyPending, r.maxPending)
		}
		st = &reassemblyState{
			count: f.FragmentCount,
			parts: make([][]byte, f.FragmentCount),
			seen:  make([]bool, f.FragmentCount),
		}
		r.states[f.MessageID] = st
	} else if st.count != f.FragmentCount {
		return nil, false, fmt.Errorf("%w: message %q expected count %d, got %d", ErrFragmentMismatch, f.MessageID, st.count, f.FragmentCount)
	}

	if st.seen[f.FragmentIndex] {
		return nil, false, fmt.Errorf("%w: message %q fragment %d", ErrDuplicateFragment, f.MessageID, f.FragmentIndex)
	}

	st.seen[f.FragmentIndex] = true
	st.parts[f.FragmentIndex] = slices.Clone(f.Payload)
	st.received++

	if st.received < st.count {
		return nil, false, nil
	}

	totalLen := 0
	for _, p := range st.parts {
		totalLen += len(p)
	}
	out := make([]byte, 0, totalLen)
	for _, p := range st.parts {
		out = append(out, p...)
	}
	if r.requireUTF8 && !utf8.Valid(out) {
		// Defensive check; each validated fragment was valid UTF-8, so concatenation is valid UTF-8.
		return nil, false, ErrInvalidUTF8
	}

	delete(r.states, f.MessageID)
	r.recordCompleted(f.MessageID)
	return out, true, nil
}

func (r *Reassembler) recordCompleted(msgID string) {
	if len(r.completedLog) >= defaultMaxCompletedHistory {
		evict := r.completedLog[0]
		r.completedLog = r.completedLog[1:]
		delete(r.completed, evict)
	}
	r.completed[msgID] = struct{}{}
	r.completedLog = append(r.completedLog, msgID)
}

// Missing returns the sorted missing fragment indices for an in-flight messageID.
func (r *Reassembler) Missing(messageID string) ([]uint32, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, done := r.completed[messageID]; done {
		return nil, fmt.Errorf("%w: %q", ErrMessageComplete, messageID)
	}
	st, ok := r.states[messageID]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownMessage, messageID)
	}
	var missing []uint32
	for i, ok := range st.seen {
		if !ok {
			missing = append(missing, uint32(i))
		}
	}
	return missing, nil
}

// Finalize verifies that messageID is complete or returns ErrMissingFragment listing missing indices.
func (r *Reassembler) Finalize(messageID string) error {
	missing, err := r.Missing(messageID)
	if errors.Is(err, ErrMessageComplete) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: message %q missing indices %v", ErrMissingFragment, messageID, missing)
	}
	return nil
}

// Pending returns sorted message IDs that are still awaiting fragments.
func (r *Reassembler) Pending() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.states))
	for id := range r.states {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// Discard drops an incomplete pending message from tracking.
func (r *Reassembler) Discard(messageID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.states[messageID]; !ok {
		return false
	}
	delete(r.states, messageID)
	return true
}

// Reset clears all pending and completed fragment tracking state for a new epoch.
func (r *Reassembler) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	clear(r.states)
	clear(r.completed)
	r.completedLog = nil
}
