package channels_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/nexum/v3/nex"
)

type stubTokenizer struct {
	name string
	pin  string
}

func (s stubTokenizer) Name() string { return s.name }
func (s stubTokenizer) Pin() string  { return s.pin }

func testHexPin(label string) string {
	sum := sha256.Sum256([]byte(label))
	return hex.EncodeToString(sum[:])
}

func noopWordAnalyzers(cfg channels.Config) [channels.Count]channels.Analyze {
	var a [channels.Count]channels.Analyze
	for d := range channels.Count {
		words := max(1, cfg.Sources[d].Words)
		a[d] = func(_ context.Context, _ channels.Frame) ([]uint32, error) {
			return make([]uint32, words*8), nil
		}
	}
	return a
}

func TestWireBoundaryBindsAndEnforcesTextTokenizerWithoutCycle(t *testing.T) {
	author, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := author.Public()
	if err != nil {
		t.Fatal(err)
	}

	cfg := channels.Production()
	analyzers := noopWordAnalyzers(cfg)

	tokA := stubTokenizer{name: "dict-a", pin: testHexPin("dict-a")}
	tokB := stubTokenizer{name: "dict-b", pin: testHexPin("dict-b")}
	carrierTok := stubTokenizer{name: "carrier-only", pin: codec.LegacyCarrierIdentitySHA256}
	emptyTok := stubTokenizer{name: "empty", pin: ""}

	// Legacy carrier-only HandshakeParamsFor + StartWireSession + NewWireReceiver stay compatible.
	legacyParams := channels.HandshakeParamsFor(cfg, cfg.Target, 1)
	legacyAgreed, err := codec.Negotiate(legacyParams, legacyParams)
	if err != nil {
		t.Fatalf("legacy Negotiate: %v", err)
	}
	wsLegacy, err := channels.StartWireSession(t.Context(), analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  legacyAgreed,
	})
	if err != nil {
		t.Fatalf("legacy StartWireSession failed: %v", err)
	}
	wsLegacy.Close()
	if _, err := channels.NewWireReceiver(pub, legacyAgreed); err != nil {
		t.Fatalf("legacy NewWireReceiver failed: %v", err)
	}

	// Typed text handshake fails cleanly on nil, empty pin, or merely carrier-matching pin.
	if _, err := channels.HandshakeParamsWithTextTokenizer(cfg, cfg.Target, 1, nil); !errors.Is(err, codec.ErrTextTokenizerRequired) {
		t.Fatalf("expected ErrTextTokenizerRequired for nil tokenizer, got %v", err)
	}
	if _, err := channels.HandshakeParamsWithTextTokenizer(cfg, cfg.Target, 1, emptyTok); !errors.Is(err, codec.ErrTextTokenizerMismatch) {
		t.Fatalf("expected ErrTextTokenizerMismatch for empty pin, got %v", err)
	}
	if _, err := channels.HandshakeParamsWithTextTokenizer(cfg, cfg.Target, 1, carrierTok); !errors.Is(err, codec.ErrTextTokenizerMismatch) {
		t.Fatalf("expected ErrTextTokenizerMismatch for carrier-only pin, got %v", err)
	}

	// Typed text StartTextWireSession / StartWireSession rejects legacy carrier-only agreement.
	if _, err := channels.StartTextWireSession(t.Context(), tokA, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  legacyAgreed,
	}); !errors.Is(err, codec.ErrTextTokenizerRequired) {
		t.Fatalf("expected ErrTextTokenizerRequired on legacy agreement, got %v", err)
	}
	if _, err := channels.StartWireSession(t.Context(), analyzers, channels.WireOptions{
		Session:       channels.SessionOptions{Epoch: 1},
		Author:        author,
		Agreed:        legacyAgreed,
		TextTokenizer: tokA,
	}); !errors.Is(err, codec.ErrTextTokenizerRequired) {
		t.Fatalf("expected ErrTextTokenizerRequired when WireOptions.TextTokenizer used with legacy Agreed, got %v", err)
	}

	// Valid typed negotiation succeeds for identically configured tokA.
	paramsA, err := channels.HandshakeParamsWithTextTokenizer(cfg, cfg.Target, 1, tokA)
	if err != nil {
		t.Fatalf("HandshakeParamsWithTextTokenizer A: %v", err)
	}
	agreedA, err := codec.Negotiate(paramsA, paramsA)
	if err != nil {
		t.Fatalf("Negotiate A: %v", err)
	}

	// Missing WireOptions.TextTokenizer or untyped NewWireReceiver cannot start from typed agreement.
	if _, err := channels.StartWireSession(t.Context(), analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreedA,
	}); !errors.Is(err, codec.ErrTextTokenizerRequired) {
		t.Fatalf("expected ErrTextTokenizerRequired when WireOptions.TextTokenizer is nil on typed session, got %v", err)
	}
	if _, err := channels.NewWireReceiver(pub, agreedA); !errors.Is(err, codec.ErrTextTokenizerRequired) {
		t.Fatalf("expected ErrTextTokenizerRequired on untyped NewWireReceiver with typed Agreed, got %v", err)
	}

	// Cross-dictionary mismatch rejected at Negotiate, StartTextWireSession, NewTextWireReceiver, and RotateEpoch.
	paramsB, err := channels.HandshakeParamsWithTextTokenizer(cfg, cfg.Target, 2, tokB)
	if err != nil {
		t.Fatalf("HandshakeParamsWithTextTokenizer B: %v", err)
	}
	paramsB1 := paramsB
	paramsB1.StartingEpoch = 1
	if _, err := codec.Negotiate(paramsA, paramsB1); !errors.Is(err, codec.ErrHandshakeMismatch) || !errors.Is(err, codec.ErrTextTokenizerMismatch) {
		t.Fatalf("expected cross-dictionary Negotiate failure, got %v", err)
	}

	if _, err := channels.StartTextWireSession(t.Context(), tokB, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreedA,
	}); !errors.Is(err, codec.ErrTextTokenizerMismatch) {
		t.Fatalf("expected ErrTextTokenizerMismatch starting tokB against agreedA, got %v", err)
	}
	if _, err := channels.NewTextWireReceiver(pub, agreedA, tokB); !errors.Is(err, codec.ErrTextTokenizerMismatch) {
		t.Fatalf("expected ErrTextTokenizerMismatch receiving tokB against agreedA, got %v", err)
	}

	wsA, err := channels.StartTextWireSession(t.Context(), tokA, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreedA,
	})
	if err != nil {
		t.Fatalf("StartTextWireSession A: %v", err)
	}
	wsA.Close()

	wrA, err := channels.NewTextWireReceiver(pub, agreedA, tokA)
	if err != nil {
		t.Fatalf("NewTextWireReceiver A: %v", err)
	}
	agreedB2, err := codec.Negotiate(paramsB, paramsB)
	if err != nil {
		t.Fatal(err)
	}
	if err := wrA.RotateEpoch(agreedB2); !errors.Is(err, codec.ErrTextTokenizerMismatch) {
		t.Fatalf("expected RotateEpoch mismatch on changed dictionary, got %v", err)
	}
}
