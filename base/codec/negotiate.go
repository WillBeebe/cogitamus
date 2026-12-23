package codec

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/fari/wire/million"
)

const (
	// DefaultWordProfile is the pinned Fari million-glyph wire profile.
	DefaultWordProfile = million.Profile

	// DefaultSealInterval is the production Nexum v3 segment seal cadence (64 packets).
	DefaultSealInterval = 64

	// MaxSealInterval bounds the maximum unsealed segment length.
	MaxSealInterval = 4096
)

var (
	ErrHandshakeInvalid  = errors.New("codec: invalid handshake parameters")
	ErrHandshakeMismatch = errors.New("codec: handshake parameter mismatch")
)

// HandshakeParams defines all version, domain, vocabulary, hash-pin, pool,
// epoch, and framing parameters that must match before opening a transport.
type HandshakeParams struct {
	ProtocolVersion   uint8
	DomainMap         [DomainCount]string
	WordProfile       string
	TokenizerSHA256   string
	LessonSHA256      string
	LessonTokens      []uint16
	Profile           uint8
	PoolSlots         int
	PoolWays          int
	RepeatGateSize    int
	RepeatGateDivisor int
	PhraseWidths      [5]int
	StartingEpoch     uint64
	SealInterval      int
	MaxPayloadBytes   int
	MaxBlockBytes     int
	MaxWindowIDs      int
}

// AgreedSession is the immutable, hash-pinned result of a successful Negotiate().
type AgreedSession struct {
	Params     HandshakeParams
	ConfigPin  string
	SessionPin string
}

// DefaultTokenizerSHA256 returns the canonical SHA-256 hex digest pinning the
// million.Profile tokenizer specification.
func DefaultTokenizerSHA256() string {
	bundle, err := million.BundleDigest(million.Profile)
	var sum [32]byte
	if err == nil && bundle != "" {
		sum = sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d|%d|%d", million.Profile, bundle, million.Count, million.Lanes, million.Size)))
	} else {
		sum = sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%d", million.Profile, million.Count, million.Lanes, million.Size)))
	}
	return hex.EncodeToString(sum[:])
}

// ComputeLessonSHA256 returns the canonical lowercase SHA-256 hex digest of a
// slice of Base lesson tokens.
func ComputeLessonSHA256(tokens []uint16) string {
	h := sha256.New()
	h.Write([]byte("cogitamus-lesson/v1\x00"))
	var buf [2]byte
	for _, t := range tokens {
		binary.BigEndian.PutUint16(buf[:], t)
		h.Write(buf[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// DefaultLessonSHA256 returns the SHA-256 pin for DefaultLessonTokens.
func DefaultLessonSHA256() string {
	return ComputeLessonSHA256(DefaultLessonTokens)
}

// DefaultHandshakeParams returns locked production handshake defaults aligned
// with base/channels/inputs.json.
func DefaultHandshakeParams() HandshakeParams {
	return HandshakeParams{
		ProtocolVersion:   EnvelopeVersion2,
		DomainMap:         DefaultDomainNames,
		WordProfile:       DefaultWordProfile,
		TokenizerSHA256:   DefaultTokenizerSHA256(),
		LessonSHA256:      DefaultLessonSHA256(),
		LessonTokens:      slices.Clone(DefaultLessonTokens),
		Profile:           ProfileSharedGated,
		PoolSlots:         PoolSlots,
		PoolWays:          PoolWays,
		RepeatGateSize:    RepeatGateSize,
		RepeatGateDivisor: RepeatGateDivisor,
		PhraseWidths:      DefaultPhraseWidths,
		StartingEpoch:     1,
		SealInterval:      DefaultSealInterval,
		MaxPayloadBytes:   MaxPayloadBytes,
		MaxBlockBytes:     MaxBlockBytes,
		MaxWindowIDs:      MaxWindowIDs,
	}
}

// ProfileFromSwitches maps Cogitamus feature off-switches (matching
// base/channels/README.md) to one of profiles 0..6.
func ProfileFromSwitches(dynamicPacket, livingPool, sharedPool, repeatGate, adaptiveMinds bool) uint8 {
	if !dynamicPacket {
		return ProfileFixed
	}
	if !livingPool {
		return ProfilePacked
	}
	if !adaptiveMinds {
		return ProfileBlind
	}
	if sharedPool {
		if repeatGate {
			return ProfileSharedGated
		}
		return ProfileShared
	}
	if repeatGate {
		return ProfileEqualGated
	}
	return ProfileEqual
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Validate checks structural validity of a single peer's HandshakeParams.
func (p HandshakeParams) Validate() error {
	if p.ProtocolVersion != EnvelopeVersion2 {
		return fmt.Errorf("%w: unsupported protocol_version %d (want %d)", ErrHandshakeInvalid, p.ProtocolVersion, EnvelopeVersion2)
	}
	seenDomains := make(map[string]struct{}, DomainCount)
	for i, name := range p.DomainMap {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" || trimmed != name {
			return fmt.Errorf("%w: empty or untrimmed domain %d", ErrHandshakeInvalid, i)
		}
		if _, dup := seenDomains[name]; dup {
			return fmt.Errorf("%w: duplicate domain name %q", ErrHandshakeInvalid, name)
		}
		seenDomains[name] = struct{}{}
	}
	if p.WordProfile != million.Profile {
		return fmt.Errorf("%w: unsupported word_profile %q", ErrHandshakeInvalid, p.WordProfile)
	}
	if !isValidSHA256Hex(p.TokenizerSHA256) {
		return fmt.Errorf("%w: invalid tokenizer_sha256 pin", ErrHandshakeInvalid)
	}
	if !isValidSHA256Hex(p.LessonSHA256) {
		return fmt.Errorf("%w: invalid lesson_sha256 pin", ErrHandshakeInvalid)
	}
	if len(p.LessonTokens) > 0 {
		if got := ComputeLessonSHA256(p.LessonTokens); got != p.LessonSHA256 {
			return fmt.Errorf("%w: lesson_tokens hash %s does not match lesson_sha256 %s", ErrHandshakeInvalid, got, p.LessonSHA256)
		}
		if _, err := base.Decode(p.LessonTokens); err != nil {
			return fmt.Errorf("%w: invalid lesson_tokens: %v", ErrHandshakeInvalid, err)
		}
	}
	if p.Profile > MaxProfile {
		return fmt.Errorf("%w: profile %d out of bounds", ErrHandshakeInvalid, p.Profile)
	}
	if p.PoolSlots != PoolSlots {
		return fmt.Errorf("%w: pool_slots %d must be %d", ErrHandshakeInvalid, p.PoolSlots, PoolSlots)
	}
	if p.PoolWays != PoolWays {
		return fmt.Errorf("%w: pool_ways %d must be %d", ErrHandshakeInvalid, p.PoolWays, PoolWays)
	}
	if p.RepeatGateSize != RepeatGateSize {
		return fmt.Errorf("%w: repeat_gate_size %d must be %d", ErrHandshakeInvalid, p.RepeatGateSize, RepeatGateSize)
	}
	if p.RepeatGateDivisor != RepeatGateDivisor {
		return fmt.Errorf("%w: repeat_gate_divisor %d must be %d", ErrHandshakeInvalid, p.RepeatGateDivisor, RepeatGateDivisor)
	}
	if p.PhraseWidths != DefaultPhraseWidths {
		return fmt.Errorf("%w: phrase_widths %v must be %v", ErrHandshakeInvalid, p.PhraseWidths, DefaultPhraseWidths)
	}
	if p.SealInterval < 1 || p.SealInterval > MaxSealInterval {
		return fmt.Errorf("%w: seal_interval %d out of range [1,%d]", ErrHandshakeInvalid, p.SealInterval, MaxSealInterval)
	}
	if p.MaxPayloadBytes < HeaderSizeV2+24 || p.MaxPayloadBytes > MaxPayloadBytes {
		return fmt.Errorf("%w: max_payload_bytes %d out of range", ErrHandshakeInvalid, p.MaxPayloadBytes)
	}
	if p.MaxBlockBytes < 24 || p.MaxBlockBytes > MaxBlockBytes {
		return fmt.Errorf("%w: max_block_bytes %d out of range", ErrHandshakeInvalid, p.MaxBlockBytes)
	}
	if p.MaxWindowIDs < 1 || p.MaxWindowIDs > MaxWindowIDs {
		return fmt.Errorf("%w: max_window_ids %d out of range", ErrHandshakeInvalid, p.MaxWindowIDs)
	}
	return nil
}

// Negotiate validates local and remote HandshakeParams, rejects any mismatch on
// protocol version, 8-domain mapping, word profile, tokenizer/lesson SHA-256
// pins, pool configuration, starting epoch, or seal interval, and returns an
// immutable AgreedSession.
func Negotiate(local, remote HandshakeParams) (AgreedSession, error) {
	if err := local.Validate(); err != nil {
		return AgreedSession{}, fmt.Errorf("local: %w", err)
	}
	if err := remote.Validate(); err != nil {
		return AgreedSession{}, fmt.Errorf("remote: %w", err)
	}

	if local.ProtocolVersion != remote.ProtocolVersion {
		return AgreedSession{}, fmt.Errorf("%w: protocol_version %d != %d", ErrHandshakeMismatch, local.ProtocolVersion, remote.ProtocolVersion)
	}
	if local.DomainMap != remote.DomainMap {
		return AgreedSession{}, fmt.Errorf("%w: domain_map mismatch", ErrHandshakeMismatch)
	}
	if local.WordProfile != remote.WordProfile {
		return AgreedSession{}, fmt.Errorf("%w: word_profile %q != %q", ErrHandshakeMismatch, local.WordProfile, remote.WordProfile)
	}
	if local.TokenizerSHA256 != remote.TokenizerSHA256 {
		return AgreedSession{}, fmt.Errorf("%w: tokenizer_sha256 mismatch", ErrHandshakeMismatch)
	}
	if local.LessonSHA256 != remote.LessonSHA256 {
		return AgreedSession{}, fmt.Errorf("%w: lesson_sha256 mismatch", ErrHandshakeMismatch)
	}
	if len(local.LessonTokens) > 0 && len(remote.LessonTokens) > 0 && !slices.Equal(local.LessonTokens, remote.LessonTokens) {
		return AgreedSession{}, fmt.Errorf("%w: lesson_tokens mismatch", ErrHandshakeMismatch)
	}
	if local.Profile != remote.Profile {
		return AgreedSession{}, fmt.Errorf("%w: profile %d != %d", ErrHandshakeMismatch, local.Profile, remote.Profile)
	}
	if local.PoolSlots != remote.PoolSlots {
		return AgreedSession{}, fmt.Errorf("%w: pool_slots %d != %d", ErrHandshakeMismatch, local.PoolSlots, remote.PoolSlots)
	}
	if local.PoolWays != remote.PoolWays {
		return AgreedSession{}, fmt.Errorf("%w: pool_ways %d != %d", ErrHandshakeMismatch, local.PoolWays, remote.PoolWays)
	}
	if local.RepeatGateSize != remote.RepeatGateSize {
		return AgreedSession{}, fmt.Errorf("%w: repeat_gate_size %d != %d", ErrHandshakeMismatch, local.RepeatGateSize, remote.RepeatGateSize)
	}
	if local.RepeatGateDivisor != remote.RepeatGateDivisor {
		return AgreedSession{}, fmt.Errorf("%w: repeat_gate_divisor %d != %d", ErrHandshakeMismatch, local.RepeatGateDivisor, remote.RepeatGateDivisor)
	}
	if local.PhraseWidths != remote.PhraseWidths {
		return AgreedSession{}, fmt.Errorf("%w: phrase_widths mismatch", ErrHandshakeMismatch)
	}
	if local.StartingEpoch != remote.StartingEpoch {
		return AgreedSession{}, fmt.Errorf("%w: starting_epoch %d != %d", ErrHandshakeMismatch, local.StartingEpoch, remote.StartingEpoch)
	}
	if local.SealInterval != remote.SealInterval {
		return AgreedSession{}, fmt.Errorf("%w: seal_interval %d != %d", ErrHandshakeMismatch, local.SealInterval, remote.SealInterval)
	}
	if local.MaxPayloadBytes != remote.MaxPayloadBytes {
		return AgreedSession{}, fmt.Errorf("%w: max_payload_bytes %d != %d", ErrHandshakeMismatch, local.MaxPayloadBytes, remote.MaxPayloadBytes)
	}
	if local.MaxBlockBytes != remote.MaxBlockBytes {
		return AgreedSession{}, fmt.Errorf("%w: max_block_bytes %d != %d", ErrHandshakeMismatch, local.MaxBlockBytes, remote.MaxBlockBytes)
	}
	if local.MaxWindowIDs != remote.MaxWindowIDs {
		return AgreedSession{}, fmt.Errorf("%w: max_window_ids %d != %d", ErrHandshakeMismatch, local.MaxWindowIDs, remote.MaxWindowIDs)
	}

	agreedParams := local
	agreedParams.LessonTokens = slices.Clone(local.LessonTokens)
	if len(agreedParams.LessonTokens) == 0 {
		agreedParams.LessonTokens = slices.Clone(remote.LessonTokens)
	}

	cfgPin := computeConfigPin(agreedParams)
	sessPin := computeEpochPin(cfgPin, agreedParams.StartingEpoch)
	return AgreedSession{
		Params:     agreedParams,
		ConfigPin:  cfgPin,
		SessionPin: sessPin,
	}, nil
}

func computeConfigPin(p HandshakeParams) string {
	h := sha256.New()
	fmt.Fprintf(h, "cogitamus-codec/v%d|%s|%s|%s|%d|%d|%d|%d|%d|%v|%d|%d|%d|%d|",
		p.ProtocolVersion, p.WordProfile, p.TokenizerSHA256, p.LessonSHA256,
		p.Profile, p.PoolSlots, p.PoolWays, p.RepeatGateSize, p.RepeatGateDivisor,
		p.PhraseWidths, p.SealInterval, p.MaxPayloadBytes, p.MaxBlockBytes, p.MaxWindowIDs)
	for i, name := range p.DomainMap {
		fmt.Fprintf(h, "%d=%s;", i, name)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func computeEpochPin(configPin string, epoch uint64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|epoch=%d", configPin, epoch)))
	return hex.EncodeToString(sum[:])
}
