package text_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/base/channels/text"
	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/nexum/v3/nex"
)

type customPinCodec struct {
	name string
	pin  string
}

func (c customPinCodec) Name() string                  { return c.name }
func (c customPinCodec) Pin() string                   { return c.pin }
func (customPinCodec) Encode(b []byte) ([]uint32, error) { return text.NewByteCodec().Encode(b) }
func (customPinCodec) Decode(t []uint32) ([]byte, error) { return text.NewByteCodec().Decode(t) }

func textDialogueAnalyzers(dlg *text.DialogueAdapter) [channels.Count]channels.Analyze {
	cfg := channels.Production()
	var a [channels.Count]channels.Analyze
	a[channels.Dialogue] = dlg.Analyze
	for d := channels.Domain(1); d < channels.Count; d++ {
		words := max(1, cfg.Sources[d].Words)
		a[d] = func(_ context.Context, _ channels.Frame) ([]uint32, error) {
			return make([]uint32, words*8), nil
		}
	}
	return a
}

func TestCarrierIdentityDistinctFromByteCodecPin(t *testing.T) {
	gotCarrier := codec.DefaultTokenizerSHA256()
	wantCarrier := codec.LegacyCarrierIdentitySHA256
	if gotCarrier != wantCarrier {
		t.Fatalf("DefaultTokenizerSHA256() mismatch vs frozen carrier identity: got %s, want %s", gotCarrier, wantCarrier)
	}
	bytePin := text.NewByteCodec().Pin()
	if gotCarrier == bytePin {
		t.Fatalf("carrier identity %s must stay strictly distinct from ByteCodec.Pin() %s", gotCarrier, bytePin)
	}
}

func TestTypedByteCodecAndPinnedDictionarySucceedWhenMatched(t *testing.T) {
	entries := append(text.ByteBaseEntries(),
		text.DictionaryEntry{ID: 300, Bytes: []byte("cogitamus")},
		text.DictionaryEntry{ID: 301, Bytes: []byte("hello")},
	)
	pin, err := text.ComputeDictionaryPin("matched-dict-v1", entries)
	if err != nil {
		t.Fatal(err)
	}
	dict, err := text.NewPinnedDictionary("matched-dict-v1", entries, pin)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		local   text.Codec
		remote  text.Codec
		payload string
	}{
		{"byte_codec", text.NewByteCodec(), text.NewByteCodec(), "hi\x00world"},
		{"pinned_dictionary", dict, dict, "hello cogitamus!"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			author, err := nex.NewIdentity()
			if err != nil {
				t.Fatal(err)
			}
			pub, err := author.Public()
			if err != nil {
				t.Fatal(err)
			}

			cfg := channels.Production()
			pLocal, err := text.HandshakeParamsFor(cfg, cfg.Target, 1, tc.local)
			if err != nil {
				t.Fatalf("HandshakeParamsFor local: %v", err)
			}
			pRemote, err := text.HandshakeParamsFor(cfg, cfg.Target, 1, tc.remote)
			if err != nil {
				t.Fatalf("HandshakeParamsFor remote: %v", err)
			}
			agreed, err := codec.Negotiate(pLocal, pRemote)
			if err != nil {
				t.Fatalf("Negotiate: %v", err)
			}

			dlg, err := text.NewDialogueAdapter(tc.local)
			if err != nil {
				t.Fatal(err)
			}
			wr, err := text.NewTypedWireReceiver(pub, agreed, tc.remote)
			if err != nil {
				t.Fatalf("NewTypedWireReceiver: %v", err)
			}

			var wireFrames [][]byte
			ws, err := text.StartTypedWireSession(ctx, tc.local, textDialogueAnalyzers(dlg), channels.WireOptions{
				Session: channels.SessionOptions{Epoch: 1},
				Author:  author,
				Agreed:  agreed,
				OnWire: func(_ context.Context, raw []byte, _ channels.WireEmit) error {
					wireFrames = append(wireFrames, slices.Clone(raw))
					return nil
				},
			})
			if err != nil {
				t.Fatalf("StartTypedWireSession: %v", err)
			}

			if err := ws.SubmitFrame(channels.Frame{
				Domain: channels.Dialogue,
				Data:   []byte(tc.payload),
				PTS:    10 * time.Millisecond,
			}); err != nil {
				t.Fatalf("SubmitFrame: %v", err)
			}
			if _, err := ws.CloseAndSeal(ctx); err != nil {
				t.Fatalf("CloseAndSeal: %v", err)
			}
			if len(wireFrames) == 0 {
				t.Fatal("expected at least one wire frame")
			}

			var receivedIDs []uint32
			for _, raw := range wireFrames {
				res, err := wr.Receive(raw)
				if err != nil {
					t.Fatalf("WireReceiver.Receive: %v", err)
				}
				if res.WindowComplete {
					receivedIDs = append(receivedIDs, res.PlainIDs...)
				}
			}
			remoteDlg, err := text.NewDialogueAdapter(tc.remote)
			if err != nil {
				t.Fatal(err)
			}
			obs, err := remoteDlg.Decode(receivedIDs)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if string(obs.Raw) != tc.payload {
				t.Fatalf("decoded payload %q != want %q", obs.Raw, tc.payload)
			}
		})
	}
}

func TestTypedTextSessionRejectsMissingMismatchedAndCarrierPins(t *testing.T) {
	author, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := author.Public()
	if err != nil {
		t.Fatal(err)
	}

	cfg := channels.Production()
	byteCodec := text.NewByteCodec()
	dlg, err := text.NewDialogueAdapter(byteCodec)
	if err != nil {
		t.Fatal(err)
	}
	analyzers := textDialogueAnalyzers(dlg)

	// Missing codec / missing pin / carrier-matching pin rejected before handshake and session start.
	if _, err := text.HandshakeParamsFor(cfg, cfg.Target, 1, nil); !errors.Is(err, text.ErrNilCodec) {
		t.Fatalf("expected ErrNilCodec, got %v", err)
	}
	if _, err := text.HandshakeParamsFor(cfg, cfg.Target, 1, customPinCodec{name: "blank"}); !errors.Is(err, text.ErrPinMissing) {
		t.Fatalf("expected ErrPinMissing for blank pin, got %v", err)
	}
	carrierSpoof := customPinCodec{name: "carrier-spoof", pin: codec.LegacyCarrierIdentitySHA256}
	if _, err := text.HandshakeParamsFor(cfg, cfg.Target, 1, carrierSpoof); !errors.Is(err, text.ErrPinMismatch) || !errors.Is(err, codec.ErrTextTokenizerMismatch) {
		t.Fatalf("expected ErrPinMismatch + ErrTextTokenizerMismatch for carrier digest spoof, got %v", err)
	}

	// Legacy/carrier-only agreement cannot start a typed text session.
	legacyAgreed, err := codec.Negotiate(channels.HandshakeParamsFor(cfg, cfg.Target, 1), channels.HandshakeParamsFor(cfg, cfg.Target, 1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := text.StartTypedWireSession(t.Context(), byteCodec, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  legacyAgreed,
	}); !errors.Is(err, text.ErrPinMissing) || !errors.Is(err, codec.ErrTextTokenizerRequired) {
		t.Fatalf("expected rejection starting typed session from carrier-only agreement, got %v", err)
	}
	if _, err := text.NewTypedWireReceiver(pub, legacyAgreed, byteCodec); !errors.Is(err, text.ErrPinMissing) || !errors.Is(err, codec.ErrTextTokenizerRequired) {
		t.Fatalf("expected rejection creating typed receiver from carrier-only agreement, got %v", err)
	}

	// Passing nil codec or carrier-spoof codec against valid byteAgreed fails fast.
	pByte, err := text.HandshakeParamsFor(cfg, cfg.Target, 1, byteCodec)
	if err != nil {
		t.Fatal(err)
	}
	agreedByte, err := codec.Negotiate(pByte, pByte)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := text.StartTypedWireSession(t.Context(), nil, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreedByte,
	}); !errors.Is(err, text.ErrNilCodec) {
		t.Fatalf("expected ErrNilCodec, got %v", err)
	}
	if _, err := text.StartTypedWireSession(t.Context(), carrierSpoof, analyzers, channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreedByte,
	}); !errors.Is(err, text.ErrPinMismatch) {
		t.Fatalf("expected ErrPinMismatch for carrier spoof codec, got %v", err)
	}
}

func TestTwoValidDictionariesSameWordFormatMismatchFailsFast(t *testing.T) {
	author, err := nex.NewIdentity()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := author.Public()
	if err != nil {
		t.Fatal(err)
	}

	entriesA := append(text.ByteBaseEntries(), text.DictionaryEntry{ID: 300, Bytes: []byte("alpha")})
	pinA, err := text.ComputeDictionaryPin("vocab-v1", entriesA)
	if err != nil {
		t.Fatal(err)
	}
	dictA, err := text.NewPinnedDictionary("vocab-v1", entriesA, pinA)
	if err != nil {
		t.Fatal(err)
	}

	entriesB := append(text.ByteBaseEntries(), text.DictionaryEntry{ID: 300, Bytes: []byte("beta")})
	pinB, err := text.ComputeDictionaryPin("vocab-v2", entriesB)
	if err != nil {
		t.Fatal(err)
	}
	dictB, err := text.NewPinnedDictionary("vocab-v2", entriesB, pinB)
	if err != nil {
		t.Fatal(err)
	}

	cfg := channels.Production()
	pA, err := text.HandshakeParamsFor(cfg, cfg.Target, 1, dictA)
	if err != nil {
		t.Fatal(err)
	}
	pB, err := text.HandshakeParamsFor(cfg, cfg.Target, 1, dictB)
	if err != nil {
		t.Fatal(err)
	}
	if pA.WordProfile != pB.WordProfile || pA.TokenizerSHA256 != pB.TokenizerSHA256 {
		t.Fatalf("both dictionaries must share the same carrier word format")
	}

	// Cross-dictionary handshake rejects immediately.
	if _, err := codec.Negotiate(pA, pB); !errors.Is(err, codec.ErrHandshakeMismatch) || !errors.Is(err, codec.ErrTextTokenizerMismatch) {
		t.Fatalf("expected cross-dictionary Negotiate failure, got %v", err)
	}

	agreedA, err := codec.Negotiate(pA, pA)
	if err != nil {
		t.Fatal(err)
	}
	agreedB, err := codec.Negotiate(pB, pB)
	if err != nil {
		t.Fatal(err)
	}
	if agreedA.ConfigPin == agreedB.ConfigPin || agreedA.SessionPin == agreedB.SessionPin {
		t.Fatalf("distinct valid dictionaries must produce distinct AgreedSession pins")
	}

	dlgB, err := text.NewDialogueAdapter(dictB)
	if err != nil {
		t.Fatal(err)
	}
	// Starting sender or receiver with dictB against agreedA fails BEFORE starting session.
	if _, err := text.StartTypedWireSession(t.Context(), dictB, textDialogueAnalyzers(dlgB), channels.WireOptions{
		Session: channels.SessionOptions{Epoch: 1},
		Author:  author,
		Agreed:  agreedA,
	}); !errors.Is(err, text.ErrPinMismatch) || !errors.Is(err, codec.ErrTextTokenizerMismatch) {
		t.Fatalf("expected ErrPinMismatch + ErrTextTokenizerMismatch starting dictB against agreedA, got %v", err)
	}
	if _, err := text.NewTypedWireReceiver(pub, agreedA, dictB); !errors.Is(err, text.ErrPinMismatch) || !errors.Is(err, codec.ErrTextTokenizerMismatch) {
		t.Fatalf("expected ErrPinMismatch + ErrTextTokenizerMismatch creating dictB receiver against agreedA, got %v", err)
	}
}
