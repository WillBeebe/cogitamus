package codec

import (
	"errors"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/base"
)

func TestLegacyCarrierIdentityFrozenGolden(t *testing.T) {
	const wantGolden = "9df83bbe17f5dda4892b9542a77dd083bc038c9d23eb42e3326db64c4046c31a"
	if LegacyCarrierIdentitySHA256 != wantGolden {
		t.Fatalf("LegacyCarrierIdentitySHA256 drifted: got %s, want %s", LegacyCarrierIdentitySHA256, wantGolden)
	}
	if got := CarrierIdentitySHA256(); got != wantGolden {
		t.Fatalf("CarrierIdentitySHA256() mismatch: got %s, want %s", got, wantGolden)
	}
	if got := DefaultTokenizerSHA256(); got != wantGolden {
		t.Fatalf("DefaultTokenizerSHA256() mismatch: got %s, want %s", got, wantGolden)
	}

	// Historical unversioned defaults stay valid and produce identical pins.
	legacy := DefaultHandshakeParams()
	if legacy.AgreementVersion != AgreementVersionLegacy {
		t.Fatalf("expected AgreementVersionLegacy (0), got %d", legacy.AgreementVersion)
	}
	if legacy.TokenizerSHA256 != wantGolden {
		t.Fatalf("expected legacy carrier digest %s, got %s", wantGolden, legacy.TokenizerSHA256)
	}
	agreed, err := Negotiate(legacy, legacy)
	if err != nil {
		t.Fatalf("legacy Negotiate failed: %v", err)
	}
	if err := agreed.VerifyTextCodec("cogitamus-byte-codec/v1", "9cedcd456e6f5a64f041d2fd2b0cb8789a06f5ee222969ca37fe7a1bacefb612"); !errors.Is(err, ErrTextTokenizerRequired) {
		t.Fatalf("expected ErrTextTokenizerRequired for legacy carrier-only agreement, got %v", err)
	}
}

func TestTypedTextCodecAgreementSeparatesCarrierTokenizerAndLesson(t *testing.T) {
	const (
		bytePin  = "9cedcd456e6f5a64f041d2fd2b0cb8789a06f5ee222969ca37fe7a1bacefb612"
		dictPinA = "1111111111111111111111111111111111111111111111111111111111111111"
		dictPinB = "2222222222222222222222222222222222222222222222222222222222222222"
	)

	baseParams := DefaultHandshakeParams()
	legacyAgreed, err := Negotiate(baseParams, baseParams)
	if err != nil {
		t.Fatalf("legacy Negotiate: %v", err)
	}

	pByte, err := baseParams.WithTextCodec("cogitamus-byte-codec/v1", bytePin)
	if err != nil {
		t.Fatalf("WithTextCodec byte: %v", err)
	}
	if pByte.AgreementVersion != AgreementVersionTypedTextV1 ||
		pByte.TokenizerSHA256 != LegacyCarrierIdentitySHA256 ||
		pByte.TextCodecName != "cogitamus-byte-codec/v1" ||
		pByte.TextCodecSHA256 != bytePin ||
		pByte.LessonSHA256 != DefaultLessonSHA256() {
		t.Fatalf("carrier/text/lesson fields not cleanly separated: %+v", pByte)
	}

	agreedByte, err := Negotiate(pByte, pByte)
	if err != nil {
		t.Fatalf("Negotiate typed byte codec: %v", err)
	}
	if agreedByte.ConfigPin == legacyAgreed.ConfigPin || agreedByte.SessionPin == legacyAgreed.SessionPin {
		t.Fatalf("typed agreement pins must be domain-separated from legacy carrier agreement")
	}
	if err := agreedByte.VerifyTextCodec("cogitamus-byte-codec/v1", bytePin); err != nil {
		t.Fatalf("VerifyTextCodec valid: %v", err)
	}

	// Lesson changes remain independent of carrier and text tokenizer pin.
	altLesson := base.Model{Contrast: 0.42, Persistence: 0.85}.Tokens()
	pAltLesson := pByte
	pAltLesson.LessonTokens = altLesson
	pAltLesson.LessonSHA256 = ComputeLessonSHA256(altLesson)
	if _, err := Negotiate(pByte, pAltLesson); !errors.Is(err, ErrHandshakeMismatch) {
		t.Fatalf("expected ErrHandshakeMismatch on lesson change, got %v", err)
	}
	if agreedAltLesson, err := Negotiate(pAltLesson, pAltLesson); err != nil {
		t.Fatalf("identical alt lesson Negotiate failed: %v", err)
	} else if agreedAltLesson.ConfigPin == agreedByte.ConfigPin {
		t.Fatalf("lesson change must change ConfigPin even with same text codec")
	}

	// Legacy vs typed peer mismatch fails cleanly.
	if _, err := Negotiate(baseParams, pByte); !errors.Is(err, ErrHandshakeMismatch) || !errors.Is(err, ErrTextTokenizerRequired) {
		t.Fatalf("expected ErrHandshakeMismatch + ErrTextTokenizerRequired for legacy vs typed peer, got %v", err)
	}

	// Cross-dictionary mismatch over identical word format fails fast.
	pDictA, err := baseParams.WithTextCodec("dict-alpha", dictPinA)
	if err != nil {
		t.Fatal(err)
	}
	pDictB, err := baseParams.WithTextCodec("dict-beta", dictPinB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Negotiate(pDictA, pDictB); !errors.Is(err, ErrHandshakeMismatch) || !errors.Is(err, ErrTextTokenizerMismatch) {
		t.Fatalf("expected ErrHandshakeMismatch + ErrTextTokenizerMismatch on cross-dictionary negotiate, got %v", err)
	}

	// Invalid bindings: missing name, bad hex, carrier digest masquerade, tampered carrier digest, partial legacy fields.
	if _, err := baseParams.WithTextCodec("   ", bytePin); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("expected ErrHandshakeInvalid for blank name, got %v", err)
	}
	if _, err := baseParams.WithTextCodec("dict", ""); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("expected ErrHandshakeInvalid for missing pin, got %v", err)
	}
	if _, err := baseParams.WithTextCodec("dict", strings.Repeat("Z", 64)); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("expected ErrHandshakeInvalid for non-hex pin, got %v", err)
	}
	if _, err := baseParams.WithTextCodec("carrier-fake", LegacyCarrierIdentitySHA256); !errors.Is(err, ErrHandshakeInvalid) || !errors.Is(err, ErrTextTokenizerMismatch) {
		t.Fatalf("expected rejection of carrier digest as text codec pin, got %v", err)
	}

	tamperedCarrier := pByte
	tamperedCarrier.TokenizerSHA256 = dictPinA
	if err := tamperedCarrier.Validate(); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("expected ErrHandshakeInvalid when typed text overwrites carrier field, got %v", err)
	}

	partialLegacy := baseParams
	partialLegacy.TextCodecSHA256 = bytePin
	if err := partialLegacy.Validate(); !errors.Is(err, ErrHandshakeInvalid) {
		t.Fatalf("expected ErrHandshakeInvalid for unversioned TextCodecSHA256, got %v", err)
	}
}
