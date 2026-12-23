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

	// LegacyCarrierIdentitySHA256 is the frozen canonical digest derived strictly
	// from the eight-lane million-address wire carrier geometry
	// ("fari/million8/v1|1000000|8|20"). It identifies only the carrier word format,
	// not a text vocabulary mapping or text.Codec.Pin().
	LegacyCarrierIdentitySHA256 = "9df83bbe17f5dda4892b9542a77dd083bc038c9d23eb42e3326db64c4046c31a"

	// AgreementVersionLegacy is the unversioned/carrier-only handshake agreement
	// retained for compatibility with legacy raw-word fixtures.
	AgreementVersionLegacy uint8 = 0

	// AgreementVersionTypedTextV1 explicitly binds a text Codec identity
	// (TextCodecName and TextCodecSHA256 = Codec.Pin()) separately from carrier
	// identity and Base lesson.
	AgreementVersionTypedTextV1 uint8 = 1

	// DefaultSealInterval is the production Nexum v3 segment seal cadence (64 packets).
	DefaultSealInterval = 64

	// MaxSealInterval bounds the maximum unsealed segment length.
	MaxSealInterval = 4096
)

var (
	ErrHandshakeInvalid      = errors.New("codec: invalid handshake parameters")
	ErrHandshakeMismatch     = errors.New("codec: handshake parameter mismatch")
	ErrTextTokenizerRequired = errors.New("codec: typed text tokenizer binding required")
	ErrTextTokenizerMismatch = errors.New("codec: text tokenizer pin mismatch")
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
	AgreementVersion  uint8
	TextCodecName     string
	TextCodecSHA256   string
}

// AgreedSession is the immutable, hash-pinned result of a successful Negotiate().
type AgreedSession struct {
	Params     HandshakeParams
	ConfigPin  string
	SessionPin string
}

// CarrierIdentitySHA256 returns the canonical SHA-256 hex digest identifying
// only the pinned million.Profile eight-lane word carrier geometry. It matches
// LegacyCarrierIdentitySHA256 and does not identify a text tokenizer mapping.
func CarrierIdentitySHA256() string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%d", million.Profile, million.Count, million.Lanes, million.Size)))
	return hex.EncodeToString(sum[:])
}

// DefaultTokenizerSHA256 returns CarrierIdentitySHA256() (frozen as
// LegacyCarrierIdentitySHA256) for backward compatibility with existing
// non-text and historical handshake fixtures. Typed text sessions must bind an
// explicit text Codec.Pin() via WithTextCodec.
func DefaultTokenizerSHA256() string {
	return CarrierIdentitySHA256()
}

// WithTextCodec returns a copy of p upgraded to AgreementVersionTypedTextV1
// with an explicit text Codec name and SHA-256 pin bound separately from the
// carrier identity (TokenizerSHA256 = CarrierIdentitySHA256()) and lesson.
func (p HandshakeParams) WithTextCodec(name, pin string) (HandshakeParams, error) {
	out := p
	out.LessonTokens = slices.Clone(p.LessonTokens)
	out.AgreementVersion = AgreementVersionTypedTextV1
	out.TextCodecName = name
	out.TextCodecSHA256 = pin
	out.TokenizerSHA256 = CarrierIdentitySHA256()
	if err := out.Validate(); err != nil {
		return HandshakeParams{}, err
	}
	return out, nil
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
	switch p.AgreementVersion {
	case AgreementVersionLegacy:
		if p.TextCodecName != "" || p.TextCodecSHA256 != "" {
			return fmt.Errorf("%w: text codec binding requires agreement_version %d", ErrHandshakeInvalid, AgreementVersionTypedTextV1)
		}
	case AgreementVersionTypedTextV1:
		trimmedCodec := strings.TrimSpace(p.TextCodecName)
		if trimmedCodec == "" || trimmedCodec != p.TextCodecName {
			return fmt.Errorf("%w: empty or untrimmed text_codec_name", ErrHandshakeInvalid)
		}
		if !isValidSHA256Hex(p.TextCodecSHA256) {
			return fmt.Errorf("%w: %w: invalid text_codec_sha256 pin", ErrHandshakeInvalid, ErrTextTokenizerMismatch)
		}
		if p.TextCodecSHA256 == LegacyCarrierIdentitySHA256 {
			return fmt.Errorf("%w: %w: text_codec_sha256 cannot reuse carrier-only identity %s", ErrHandshakeInvalid, ErrTextTokenizerMismatch, LegacyCarrierIdentitySHA256)
		}
		if p.TokenizerSHA256 != CarrierIdentitySHA256() {
			return fmt.Errorf("%w: typed text agreement requires carrier identity %s in tokenizer_sha256", ErrHandshakeInvalid, CarrierIdentitySHA256())
		}
	default:
		return fmt.Errorf("%w: unsupported agreement_version %d", ErrHandshakeInvalid, p.AgreementVersion)
	}
	return nil
}

// VerifyTextCodec verifies that this AgreedSession explicitly binds a typed
// text codec with the given non-empty name and SHA-256 Codec.Pin() (and rejects
// carrier-only sessions or carrier-matching digests).
func (a AgreedSession) VerifyTextCodec(name, pin string) error {
	if err := a.Params.Validate(); err != nil {
		return err
	}
	if a.Params.AgreementVersion != AgreementVersionTypedTextV1 {
		return fmt.Errorf("%w: agreed session uses carrier-only agreement_version %d", ErrTextTokenizerRequired, a.Params.AgreementVersion)
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed != name || !isValidSHA256Hex(pin) || pin == LegacyCarrierIdentitySHA256 {
		return fmt.Errorf("%w: invalid local text codec identity %q", ErrTextTokenizerMismatch, name)
	}
	if a.Params.TextCodecName != name || a.Params.TextCodecSHA256 != pin {
		return fmt.Errorf("%w: agreed %s (%s) != local %s (%s)", ErrTextTokenizerMismatch, a.Params.TextCodecName, a.Params.TextCodecSHA256, name, pin)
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
	if local.AgreementVersion != remote.AgreementVersion {
		return AgreedSession{}, fmt.Errorf("%w: %w: agreement_version %d != %d", ErrHandshakeMismatch, ErrTextTokenizerRequired, local.AgreementVersion, remote.AgreementVersion)
	}
	if local.AgreementVersion == AgreementVersionTypedTextV1 {
		if local.TextCodecName != remote.TextCodecName {
			return AgreedSession{}, fmt.Errorf("%w: %w: text_codec_name %q != %q", ErrHandshakeMismatch, ErrTextTokenizerMismatch, local.TextCodecName, remote.TextCodecName)
		}
		if local.TextCodecSHA256 != remote.TextCodecSHA256 {
			return AgreedSession{}, fmt.Errorf("%w: %w: text_codec_sha256 mismatch", ErrHandshakeMismatch, ErrTextTokenizerMismatch)
		}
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
	if p.AgreementVersion == AgreementVersionLegacy {
		fmt.Fprintf(h, "cogitamus-codec/v%d|%s|%s|%s|%d|%d|%d|%d|%d|%v|%d|%d|%d|%d|",
			p.ProtocolVersion, p.WordProfile, p.TokenizerSHA256, p.LessonSHA256,
			p.Profile, p.PoolSlots, p.PoolWays, p.RepeatGateSize, p.RepeatGateDivisor,
			p.PhraseWidths, p.SealInterval, p.MaxPayloadBytes, p.MaxBlockBytes, p.MaxWindowIDs)
	} else {
		fmt.Fprintf(h, "cogitamus-codec/v%d/text%d|%s|%s|%s|%s|%s|%d|%d|%d|%d|%d|%v|%d|%d|%d|%d|",
			p.ProtocolVersion, p.AgreementVersion, p.WordProfile, p.TokenizerSHA256,
			p.TextCodecName, p.TextCodecSHA256, p.LessonSHA256,
			p.Profile, p.PoolSlots, p.PoolWays, p.RepeatGateSize, p.RepeatGateDivisor,
			p.PhraseWidths, p.SealInterval, p.MaxPayloadBytes, p.MaxBlockBytes, p.MaxWindowIDs)
	}
	for i, name := range p.DomainMap {
		fmt.Fprintf(h, "%d=%s;", i, name)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func computeEpochPin(configPin string, epoch uint64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|epoch=%d", configPin, epoch)))
	return hex.EncodeToString(sum[:])
}
