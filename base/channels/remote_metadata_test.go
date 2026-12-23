package channels

import (
	"errors"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/base/codec"
)

func TestBindTimeRejectsUnavailableMetadataRequirements(t *testing.T) {
	author, pub := testAuthorIdentity(t, "bind-meta")
	cfg := Production()
	params := HandshakeParamsFor(cfg, cfg.Target, 1)
	agreed, err := codec.Negotiate(params, params)
	if err != nil {
		t.Fatal(err)
	}

	unavailable := []struct {
		name string
		req  MetadataRequirements
	}{
		{"remote_ledger_seq", MetadataRequirements{RequireRemoteLedgerSeq: true}},
		{"capture_identity", MetadataRequirements{RequireCaptureIdentity: true}},
		{"app_revision_in_header", MetadataRequirements{RequireAppRevisionInHeader: true}},
		{"dialogue_fragment_meta", MetadataRequirements{RequireDialogueFragmentMeta: true}},
	}
	for _, tc := range unavailable {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateMetadataRequirements(agreed, tc.req); !errors.Is(err, ErrUnavailableMetadata) {
				t.Fatalf("ValidateMetadataRequirements want ErrUnavailableMetadata, got %v", err)
			}
			if _, err := StartWireSession(t.Context(), edgeWordAnalyzers(), WireOptions{
				Session:              SessionOptions{Epoch: 1},
				Author:               author,
				Agreed:               agreed,
				MetadataRequirements: tc.req,
			}); !errors.Is(err, ErrUnavailableMetadata) {
				t.Fatalf("StartWireSession want ErrUnavailableMetadata, got %v", err)
			}
			if _, err := NewWireReceiverWithMetadata(pub, agreed, nil, tc.req); !errors.Is(err, ErrUnavailableMetadata) {
				t.Fatalf("NewWireReceiverWithMetadata want ErrUnavailableMetadata, got %v", err)
			}
		})
	}

	// RequireParentPTS is allowed on EnvelopeVersion2, and rejected if ProtocolVersion < 2.
	if err := ValidateMetadataRequirements(agreed, MetadataRequirements{RequireParentPTS: true}); err != nil {
		t.Fatalf("RequireParentPTS should be supported on v2: %v", err)
	}
	ws, err := StartWireSession(t.Context(), edgeWordAnalyzers(), WireOptions{
		Session:              SessionOptions{Epoch: 1},
		Author:               author,
		Agreed:               agreed,
		MetadataRequirements: MetadataRequirements{RequireParentPTS: true},
	})
	if err != nil {
		t.Fatalf("StartWireSession RequireParentPTS v2 failed: %v", err)
	}
	ws.Close()

	wr, err := NewWireReceiverWithMetadata(pub, agreed, nil, MetadataRequirements{RequireParentPTS: true})
	if err != nil {
		t.Fatalf("NewWireReceiverWithMetadata RequireParentPTS v2 failed: %v", err)
	}

	v1Agreed := agreed
	v1Agreed.Params.ProtocolVersion = codec.EnvelopeVersion1
	if err := ValidateMetadataRequirements(v1Agreed, MetadataRequirements{RequireParentPTS: true}); !errors.Is(err, ErrUnavailableMetadata) {
		t.Fatalf("expected ErrUnavailableMetadata on v1 RequireParentPTS, got %v", err)
	}
	// Fake a v1 agreed epoch rotation probe on MetadataRequirements check directly.
	if wr.Agreed().Params.ProtocolVersion != codec.EnvelopeVersion2 {
		t.Fatal("expected v2 receiver")
	}
}

func TestPairWireResultsNeverInfersCaptureIdentityFromPTS(t *testing.T) {
	const pts = int64(40_000_000)

	// Equal PTS without FlagHasParentPTS MUST NOT pair or infer capture identity.
	_, err := PairWireResultsByParentPTS(
		codec.RecvResult{Domain: codec.DomainVideo, PTS: pts, HasParentPTS: false},
		codec.RecvResult{Domain: codec.DomainMotion, PTS: pts, HasParentPTS: false},
	)
	if !errors.Is(err, ErrMissingParentPTS) {
		t.Fatalf("expected ErrMissingParentPTS when HasParentPTS is false, got %v", err)
	}

	// Asymmetric HasParentPTS also rejected.
	_, err = PairWireResultsByParentPTS(
		codec.RecvResult{Domain: codec.DomainVideo, PTS: pts, ParentPTS: pts, HasParentPTS: true},
		codec.RecvResult{Domain: codec.DomainMotion, PTS: pts, ParentPTS: 0, HasParentPTS: false},
	)
	if !errors.Is(err, ErrMissingParentPTS) {
		t.Fatalf("expected ErrMissingParentPTS when second frame lacks FlagHasParentPTS, got %v", err)
	}

	// Explicit matching ParentPTS succeeds.
	got, err := PairWireResultsByParentPTS(
		codec.RecvResult{Domain: codec.DomainVideo, PTS: pts, ParentPTS: pts, HasParentPTS: true},
		codec.RecvResult{Domain: codec.DomainMotion, PTS: pts + 1_000_000, ParentPTS: pts, HasParentPTS: true},
	)
	if err != nil || got != 40*time.Millisecond {
		t.Fatalf("expected 40ms explicit pair, got %v (%v)", got, err)
	}

	// Mismatched ParentPTS rejected cleanly.
	if _, err := PairWireResultsByParentPTS(
		codec.RecvResult{Domain: codec.DomainVideo, ParentPTS: pts, HasParentPTS: true},
		codec.RecvResult{Domain: codec.DomainMotion, ParentPTS: pts + 1, HasParentPTS: true},
	); !errors.Is(err, ErrUnavailableMetadata) {
		t.Fatalf("expected ErrUnavailableMetadata on mismatched ParentPTS, got %v", err)
	}
}
