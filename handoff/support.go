package handoff

import (
	"bytes"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	basehandoff "github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/handoff/internal/supportpolicy"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	// SupportRecordSchema identifies the separately versioned advisory lineage
	// and support record. Metadata is NEVER retrofitted into signed lesson or
	// vote-bank bytes.
	SupportRecordSchema = "cogitamus/advice-support/v1"

	// MemorySupportHandoffSchema identifies L01's neutral versioned synthetic
	// support handoff emitted by Memoria's nested mater module.
	MemorySupportHandoffSchema = "memoria/support-handoff/v1"

	// LessonArtifactSchema identifies signed Fari teach-frame lessons produced
	// by cogitamus/base/handoff.
	LessonArtifactSchema = "cogitamus/base/handoff/v1"

	// ArtifactKindVoteBank identifies a cogitamus-votes-v1 vote bank.
	ArtifactKindVoteBank = "vote_bank"
	// ArtifactKindLesson identifies a base/handoff signed lesson frame.
	ArtifactKindLesson = "lesson"

	// InputKindObserved identifies verified observed outcome support.
	InputKindObserved = "observed"
	// InputKindTeacherVote identifies advisory teacher vote predictions.
	InputKindTeacherVote = "teacher_vote"
	// InputKindForecast identifies model/teacher forecasts (never observed outcomes).
	InputKindForecast = "forecast"
	// InputKindHeldOut identifies held-out evaluation answers (never observed outcomes).
	InputKindHeldOut = "held_out"
	// InputKindLesson identifies an advisory lesson artifact.
	InputKindLesson = "lesson"

	// MaxSupportRecordBytes bounds decoded SupportRecord JSON payloads.
	MaxSupportRecordBytes = 64 << 10
	// MaxL01HandoffBytes bounds decoded MemorySupportHandoff JSON payloads.
	MaxL01HandoffBytes = 64 << 10
	// MaxSupportSources caps declared source rooms per SupportRecord.
	MaxSupportSources = 64
	// MaxSupportClaims caps declared claims per SupportRecord or handoff.
	MaxSupportClaims = 256
	// MaxSupportWriters caps unique writers per SupportRecord.
	MaxSupportWriters = 256

	maxJSONDepth           = 16
	maxTokenLen            = 256
	supportRecordSigDomain = "cogitamus/handoff/support-record/v1\x00"
	observedSchemaPrefix   = "tell-abc-v1-"

	// Canonical active-selection and quarantine verdict codes.
	ReasonEligible           = "eligible"
	ReasonAbsentSupport      = "absent_support"
	ReasonStaleRevision      = "stale_revision"
	ReasonConflict           = "conflict"
	ReasonRevokedIdentity    = "revoked_identity"
	ReasonInvalidSupport     = "invalid_support"
	ReasonArtifactMismatch   = "artifact_mismatch"
	ReasonUntrustedAuthority = "untrusted_authority"
	ReasonPolicyMismatch     = "policy_mismatch"
	ReasonSchemaIsolation    = "schema_isolation_violation"
	ReasonGenerationRollback = "generation_rollback"
	ReasonWeightsMutated     = "weights_mutated"
	ReasonUnseenContext      = "unseen_context"
)

var (
	// ErrInvalidSupportRecord reports a malformed, oversized, unsorted, or noncanonical support record.
	ErrInvalidSupportRecord = errors.New("handoff: invalid support record")
	// ErrSupportSignature reports a missing, malformed, or invalid Ed25519 signature or signer mismatch.
	ErrSupportSignature = errors.New("handoff: support record signature invalid")
	// ErrSchemaIsolation reports an attempted crossing between observed outcomes and advisory/forecast/held-out data.
	ErrSchemaIsolation = errors.New("handoff: schema or input-kind isolation violation")
	// ErrGenerationRollback reports an attempted registration or selection rollback to a prior or revoked generation.
	ErrGenerationRollback = errors.New("handoff: advisory generation rollback rejected")
	// ErrStaleRevision reports a claim revision below the persisted monotonic floor for an advice key.
	ErrStaleRevision = errors.New("handoff: stale claim revision")
	// ErrConflict reports conflicting duplicate records or contradictory evidence.
	ErrConflict = errors.New("handoff: conflicting advisory record or evidence")
	// ErrAdviceExists reports an already-registered identical advice generation.
	ErrAdviceExists = errors.New("handoff: advice generation already registered")
	// ErrAdviceNotFound reports a missing advice key or historical generation.
	ErrAdviceNotFound = errors.New("handoff: advice not found")
	// ErrInvalidHandoffInput reports a malformed, tampered, or counter-inconsistent L01 support handoff.
	ErrInvalidHandoffInput = errors.New("handoff: invalid L01 support handoff")
	// ErrRevokedIdentity reports an attempt to register or select advice referencing a revoked identity.
	ErrRevokedIdentity = errors.New("handoff: identity revoked")
	// ErrStaleSource reports an attempt to register advice referencing a source generation below the persisted floor.
	ErrStaleSource = errors.New("handoff: stale source generation")
	// ErrAbsentSupport reports an attempt to register advice referencing a claim or source revoked for absent support.
	ErrAbsentSupport = errors.New("handoff: required support absent or withdrawn")
)

// AuthorityScope binds a support record or source to an explicit tenant,
// subject, principal, and purpose namespace.
type AuthorityScope struct {
	Tenant    string `json:"tenant"`
	Subject   string `json:"subject"`
	Principal string `json:"principal"`
	Purpose   string `json:"purpose"`
}

// Valid reports whether all four authority fields are trimmed, non-empty, bounded tokens.
func (a AuthorityScope) Valid() bool {
	return isTrimmedToken(a.Tenant) &&
		isTrimmedToken(a.Subject) &&
		isTrimmedToken(a.Principal) &&
		isTrimmedToken(a.Purpose)
}

// HandoffClaimRef mirrors L01's neutral claim reference record. When Required
// is true and Digest is non-empty, both the independent ApprovedClaim and the
// declared ClaimBinding at matching Revision must supply the same digest.
type HandoffClaimRef struct {
	ClaimID  string `json:"claim_id"`
	Revision uint64 `json:"revision"`
	Digest   string `json:"digest,omitempty"`
	Required bool   `json:"required"`
}

// HandoffLedgerCounters mirrors L01's neutral observation intake counters.
type HandoffLedgerCounters struct {
	AcceptedObserved  uint64 `json:"accepted_observed"`
	SupersededEvents  uint64 `json:"superseded_events"`
	SourceDuplicates  uint64 `json:"source_duplicates"`
	ExcludedForecasts uint64 `json:"excluded_forecasts"`
	ContestedInputs   uint64 `json:"contested_inputs"`
	ActiveObserved    uint64 `json:"active_observed"`
}

// MemorySupportHandoff is L01's neutral versioned synthetic support artifact
// ("memoria/support-handoff/v1"), decoded without importing memoria/mater.
type MemorySupportHandoff struct {
	Schema                 string                `json:"schema"`
	Room                   string                `json:"room"`
	Pin                    string                `json:"pin"`
	PolicyRevision         string                `json:"policy_revision"`
	Authority              AuthorityScope        `json:"authority"`
	ObservedGeneration     uint64                `json:"observed_generation"`
	Claims                 []HandoffClaimRef     `json:"claims"`
	Writers                int                   `json:"writers"`
	Counts                 [27]int               `json:"counts"`
	Counters               HandoffLedgerCounters `json:"counters"`
	SupportReconstructible bool                  `json:"support_reconstructible"`
	RebuildVerified        bool                  `json:"rebuild_verified"`
	SupportSHA256          string                `json:"support_sha256,omitempty"`
}

// CanonicalSHA256 computes the deterministic SHA-256 of h excluding SupportSHA256.
func (h MemorySupportHandoff) CanonicalSHA256() (string, error) {
	if h.Schema != MemorySupportHandoffSchema {
		return "", fmt.Errorf("%w: unsupported schema %q", ErrInvalidHandoffInput, h.Schema)
	}
	unsigned := h
	unsigned.SupportSHA256 = ""
	raw, err := json.Marshal(unsigned)
	if err != nil {
		return "", err
	}
	return sha256Hex(raw), nil
}

// DecodeMemorySupportHandoff strictly decodes and digest-verifies an L01
// support handoff payload (rejecting oversize, invalid UTF-8, duplicate keys,
// unknown fields, trailing data, counter divergence, or tampered SupportSHA256).
// Validly hashed records with SupportReconstructible=false or ContestedInputs>0
// are returned so callers can surface the exact absent_support/conflict reason.
func DecodeMemorySupportHandoff(raw []byte) (MemorySupportHandoff, error) {
	if len(raw) == 0 || len(raw) > MaxL01HandoffBytes {
		return MemorySupportHandoff{}, fmt.Errorf("%w: size %d outside [1,%d]", ErrInvalidHandoffInput, len(raw), MaxL01HandoffBytes)
	}
	var h MemorySupportHandoff
	if err := strictDecodeJSON(raw, &h); err != nil {
		return MemorySupportHandoff{}, fmt.Errorf("%w: %v", ErrInvalidHandoffInput, err)
	}
	if h.Schema != MemorySupportHandoffSchema {
		return MemorySupportHandoff{}, fmt.Errorf("%w: unsupported schema %q", ErrInvalidHandoffInput, h.Schema)
	}
	if !validRoomName.MatchString(h.Room) {
		return MemorySupportHandoff{}, fmt.Errorf("%w: invalid room %q", ErrInvalidHandoffInput, h.Room)
	}
	if !validPinHex.MatchString(h.Pin) {
		return MemorySupportHandoff{}, fmt.Errorf("%w: invalid pin", ErrInvalidHandoffInput)
	}
	if !isTrimmedToken(h.PolicyRevision) {
		return MemorySupportHandoff{}, fmt.Errorf("%w: invalid policy_revision", ErrInvalidHandoffInput)
	}
	if !h.Authority.Valid() {
		return MemorySupportHandoff{}, fmt.Errorf("%w: invalid authority scope", ErrInvalidHandoffInput)
	}
	if h.ObservedGeneration == 0 {
		return MemorySupportHandoff{}, fmt.Errorf("%w: observed_generation must be >= 1", ErrInvalidHandoffInput)
	}
	if len(h.Claims) == 0 || len(h.Claims) > MaxSupportClaims {
		return MemorySupportHandoff{}, fmt.Errorf("%w: claims length %d outside [1,%d]", ErrInvalidHandoffInput, len(h.Claims), MaxSupportClaims)
	}
	seen := make(map[string]struct{}, len(h.Claims))
	for _, c := range h.Claims {
		if !isTrimmedToken(c.ClaimID) || c.Revision == 0 {
			return MemorySupportHandoff{}, fmt.Errorf("%w: invalid claim ref %q", ErrInvalidHandoffInput, c.ClaimID)
		}
		if c.Digest != "" && !validPinHex.MatchString(c.Digest) {
			return MemorySupportHandoff{}, fmt.Errorf("%w: invalid claim digest for %q", ErrInvalidHandoffInput, c.ClaimID)
		}
		if _, dup := seen[c.ClaimID]; dup {
			return MemorySupportHandoff{}, fmt.Errorf("%w: duplicate claim %q", ErrInvalidHandoffInput, c.ClaimID)
		}
		seen[c.ClaimID] = struct{}{}
	}
	if h.Writers < 0 {
		return MemorySupportHandoff{}, fmt.Errorf("%w: negative writers", ErrInvalidHandoffInput)
	}
	var sum uint64
	for _, v := range h.Counts {
		if v < 0 {
			return MemorySupportHandoff{}, fmt.Errorf("%w: negative count", ErrInvalidHandoffInput)
		}
		if uint64(v) > math.MaxUint64-sum {
			return MemorySupportHandoff{}, fmt.Errorf("%w: count overflow", ErrInvalidHandoffInput)
		}
		sum += uint64(v)
	}
	if h.SupportReconstructible {
		if sum != h.Counters.ActiveObserved ||
			h.Counters.AcceptedObserved < h.Counters.SupersededEvents ||
			h.Counters.AcceptedObserved-h.Counters.SupersededEvents != h.Counters.ActiveObserved {
			return MemorySupportHandoff{}, fmt.Errorf("%w: count/counter mismatch", ErrInvalidHandoffInput)
		}
	}
	if !validPinHex.MatchString(h.SupportSHA256) {
		return MemorySupportHandoff{}, fmt.Errorf("%w: missing or invalid support_sha256", ErrInvalidHandoffInput)
	}
	want, err := h.CanonicalSHA256()
	if err != nil {
		return MemorySupportHandoff{}, err
	}
	if subtle.ConstantTimeCompare([]byte(want), []byte(h.SupportSHA256)) != 1 {
		return MemorySupportHandoff{}, fmt.Errorf("%w: support_sha256 mismatch", ErrInvalidHandoffInput)
	}
	return h, nil
}

// ApprovedSourceFromHandoff converts a verified L01 MemorySupportHandoff into
// an independent host-supplied ApprovedSource without mutating its counts.
func ApprovedSourceFromHandoff(h MemorySupportHandoff) ApprovedSource {
	return ApprovedSource{
		Tenant:                 h.Authority.Tenant,
		Room:                   h.Room,
		Schema:                 h.Schema,
		Pin:                    h.Pin,
		SupportSHA256:          h.SupportSHA256,
		Generation:             h.ObservedGeneration,
		PolicyRevision:         h.PolicyRevision,
		Authority:              h.Authority,
		InputKind:              InputKindObserved,
		Writers:                h.Writers,
		Counts:                 h.Counts,
		SupportReconstructible: h.SupportReconstructible,
		RebuildVerified:        h.RebuildVerified,
		ContestedInputs:        h.Counters.ContestedInputs,
		SourceClaims:           slices.Clone(h.Claims),
	}
}

// WriterProvenance records the sender identity, sorted unique contributor IDs,
// optional disk writer-registry digest, and advisory source kind of an artifact.
type WriterProvenance struct {
	SenderID       string   `json:"sender_id,omitempty"`
	WriterIDs      []string `json:"writer_ids"`
	RegistryDigest string   `json:"registry_digest,omitempty"`
	SourceKind     string   `json:"source_kind"`
}

// SourceBinding binds an advisory artifact to one upstream observed source room,
// schema, immutable pin, optional L01 handoff digest, generation, and policy.
type SourceBinding struct {
	Tenant         string `json:"tenant"`
	Room           string `json:"room"`
	Schema         string `json:"schema"`
	Pin            string `json:"pin"`
	SupportSHA256  string `json:"support_sha256,omitempty"`
	Generation     uint64 `json:"generation"`
	PolicyRevision string `json:"policy_revision"`
	InputKind      string `json:"input_kind"`
}

// ClaimBinding binds an advisory artifact to one upstream claim revision and
// optional evidence digest and author identity. When either ClaimBinding or the
// matching ApprovedClaim specifies an AuthorID, both must specify the same value.
type ClaimBinding struct {
	Tenant         string `json:"tenant"`
	ClaimID        string `json:"claim_id"`
	Revision       uint64 `json:"revision"`
	EvidenceDigest string `json:"evidence_digest,omitempty"`
	AuthorID       string `json:"author_id,omitempty"`
}

// SupportRecord is the separately versioned, signed lineage envelope binding a
// lesson or vote bank to its exact digest, schema, policy, room, writer
// provenance, source generations, and claim revisions.
//
// It carries only minimal identifiers, schemas, scopes, digests, expiry, and
// cryptographic authentication—never prompts, transcripts, raw records, or paths.
// Internal signature consistency does NOT establish authority without checking
// against independently pinned ApprovedInputs.
type SupportRecord struct {
	Schema           string           `json:"schema"`
	RecordVersion    uint64           `json:"record_version"`
	AdviceID         string           `json:"advice_id"`
	AdviceGeneration uint64           `json:"advice_generation"`
	ArtifactKind     string           `json:"artifact_kind"`
	ArtifactSchema   string           `json:"artifact_schema"`
	ArtifactDigest   string           `json:"artifact_digest"`
	EnvelopeDigest   string           `json:"envelope_digest,omitempty"`
	Room             string           `json:"room"`
	PolicyRevision   string           `json:"policy_revision"`
	Authority        AuthorityScope   `json:"authority"`
	WriterProvenance WriterProvenance `json:"writer_provenance"`
	Sources          []SourceBinding  `json:"sources"`
	Claims           []ClaimBinding   `json:"claims"`
	ExpiresAtUnix    int64            `json:"expires_at_unix,omitempty"`
	Signer           nex.Public       `json:"signer"`
	SignerID         string           `json:"signer_id"`
	RecordSHA256     string           `json:"record_sha256,omitempty"`
	Signature        string           `json:"signature,omitempty"`
}

// Clone returns a deep copy of r.
func (r SupportRecord) Clone() SupportRecord {
	cp := r
	cp.WriterProvenance.WriterIDs = slices.Clone(r.WriterProvenance.WriterIDs)
	cp.Sources = slices.Clone(r.Sources)
	cp.Claims = slices.Clone(r.Claims)
	cp.Signer = clonePublic(r.Signer)
	return cp
}

// CanonicalSHA256 computes the deterministic SHA-256 of r excluding RecordSHA256 and Signature.
func (r SupportRecord) CanonicalSHA256() (string, error) {
	unsigned := r.Clone()
	unsigned.RecordSHA256 = ""
	unsigned.Signature = ""
	raw, err := json.Marshal(unsigned)
	if err != nil {
		return "", err
	}
	return sha256Hex(raw), nil
}

// CheckObservedIsolation enforces via Fari policy that an upstream observed
// source never aliases the advisory room, uses cogitamus-votes-v1, or carries
// teacher votes, forecasts, or held-out evaluation answers.
func CheckObservedIsolation(advisoryRoom, sourceRoom, sourceSchema, inputKind string) error {
	dec, err := supportpolicy.TryCheckSourceIsolation(supportpolicy.IsolationInput{
		SchemaIsObserved:   strings.HasPrefix(sourceSchema, observedSchemaPrefix) || sourceSchema == MemorySupportHandoffSchema,
		SchemaIsVotesV1:    sourceSchema == VoteBankSchema,
		InputIsObserved:    inputKind == InputKindObserved,
		InputIsTeacherVote: inputKind == InputKindTeacherVote,
		InputIsForecast:    inputKind == InputKindForecast,
		InputIsHeldOut:     inputKind == InputKindHeldOut,
		RoomsDistinct:      advisoryRoom == "" || advisoryRoom != sourceRoom,
	})
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSchemaIsolation, err)
	}
	if !dec.Allowed {
		return fmt.Errorf("%w: %s", ErrSchemaIsolation, dec.Code)
	}
	return nil
}

func (r SupportRecord) validateStructure() error {
	if r.Schema != SupportRecordSchema || r.RecordVersion != 1 {
		return fmt.Errorf("%w: unsupported schema %q version %d", ErrInvalidSupportRecord, r.Schema, r.RecordVersion)
	}
	if !isTrimmedToken(r.AdviceID) {
		return fmt.Errorf("%w: invalid advice_id", ErrInvalidSupportRecord)
	}
	if r.AdviceGeneration == 0 {
		return fmt.Errorf("%w: advice_generation must be >= 1", ErrInvalidSupportRecord)
	}
	if !validPinHex.MatchString(r.ArtifactDigest) {
		return fmt.Errorf("%w: invalid artifact_digest", ErrInvalidSupportRecord)
	}
	if r.EnvelopeDigest != "" && !validPinHex.MatchString(r.EnvelopeDigest) {
		return fmt.Errorf("%w: invalid envelope_digest", ErrInvalidSupportRecord)
	}
	switch r.ArtifactKind {
	case ArtifactKindVoteBank:
		if r.ArtifactSchema != VoteBankSchema {
			return fmt.Errorf("%w: vote_bank requires schema %q", ErrSchemaIsolation, VoteBankSchema)
		}
		if r.WriterProvenance.SourceKind != InputKindTeacherVote {
			return fmt.Errorf("%w: vote_bank requires source_kind %q", ErrSchemaIsolation, InputKindTeacherVote)
		}
		if r.WriterProvenance.RegistryDigest != "" && !validPinHex.MatchString(r.WriterProvenance.RegistryDigest) {
			return fmt.Errorf("%w: invalid registry_digest", ErrInvalidSupportRecord)
		}
		if r.WriterProvenance.RegistryDigest == "" && r.EnvelopeDigest == "" {
			return fmt.Errorf("%w: vote_bank requires registry_digest or envelope_digest", ErrInvalidSupportRecord)
		}
		if r.EnvelopeDigest != "" && !isTrimmedToken(r.WriterProvenance.SenderID) {
			return fmt.Errorf("%w: envelope-backed vote_bank requires sender_id", ErrInvalidSupportRecord)
		}
	case ArtifactKindLesson:
		if r.ArtifactSchema != LessonArtifactSchema {
			return fmt.Errorf("%w: lesson requires schema %q", ErrSchemaIsolation, LessonArtifactSchema)
		}
		if r.WriterProvenance.SourceKind != InputKindLesson {
			return fmt.Errorf("%w: lesson requires source_kind %q", ErrSchemaIsolation, InputKindLesson)
		}
		if !isTrimmedToken(r.WriterProvenance.SenderID) {
			return fmt.Errorf("%w: lesson requires sender_id", ErrInvalidSupportRecord)
		}
		if r.WriterProvenance.RegistryDigest != "" || r.EnvelopeDigest != "" {
			return fmt.Errorf("%w: lesson must not set registry_digest or envelope_digest", ErrInvalidSupportRecord)
		}
	default:
		return fmt.Errorf("%w: unsupported artifact_kind %q", ErrInvalidSupportRecord, r.ArtifactKind)
	}
	if !validRoomName.MatchString(r.Room) {
		return fmt.Errorf("%w: invalid room %q", ErrInvalidSupportRecord, r.Room)
	}
	if !isTrimmedToken(r.PolicyRevision) {
		return fmt.Errorf("%w: invalid policy_revision", ErrInvalidSupportRecord)
	}
	if !r.Authority.Valid() {
		return fmt.Errorf("%w: invalid authority scope", ErrInvalidSupportRecord)
	}
	if len(r.WriterProvenance.WriterIDs) == 0 || len(r.WriterProvenance.WriterIDs) > MaxSupportWriters {
		return fmt.Errorf("%w: writer_ids count %d outside [1,%d]", ErrInvalidSupportRecord, len(r.WriterProvenance.WriterIDs), MaxSupportWriters)
	}
	for i, w := range r.WriterProvenance.WriterIDs {
		if !validRoomName.MatchString(w) || (i > 0 && w <= r.WriterProvenance.WriterIDs[i-1]) {
			return fmt.Errorf("%w: writer_ids must be valid and strictly sorted unique", ErrInvalidSupportRecord)
		}
	}
	if len(r.Sources) == 0 || len(r.Sources) > MaxSupportSources {
		return fmt.Errorf("%w: sources count %d outside [1,%d]", ErrInvalidSupportRecord, len(r.Sources), MaxSupportSources)
	}
	for i, s := range r.Sources {
		if s.Tenant != r.Authority.Tenant {
			return fmt.Errorf("%w: source[%d] tenant %q != authority tenant %q", ErrInvalidSupportRecord, i, s.Tenant, r.Authority.Tenant)
		}
		if !validRoomName.MatchString(s.Room) || !validPinHex.MatchString(s.Pin) || s.Generation == 0 || !isTrimmedToken(s.PolicyRevision) {
			return fmt.Errorf("%w: invalid source[%d]", ErrInvalidSupportRecord, i)
		}
		if s.SupportSHA256 != "" && !validPinHex.MatchString(s.SupportSHA256) {
			return fmt.Errorf("%w: invalid source[%d] support_sha256", ErrInvalidSupportRecord, i)
		}
		if err := CheckObservedIsolation(r.Room, s.Room, s.Schema, s.InputKind); err != nil {
			return err
		}
		if i > 0 && compareTenantName(s.Tenant, s.Room, r.Sources[i-1].Tenant, r.Sources[i-1].Room) <= 0 {
			return fmt.Errorf("%w: sources must be strictly sorted unique by (tenant, room)", ErrInvalidSupportRecord)
		}
	}
	if len(r.Claims) == 0 || len(r.Claims) > MaxSupportClaims {
		return fmt.Errorf("%w: claims count %d outside [1,%d]", ErrInvalidSupportRecord, len(r.Claims), MaxSupportClaims)
	}
	for i, c := range r.Claims {
		if c.Tenant != r.Authority.Tenant {
			return fmt.Errorf("%w: claim[%d] tenant %q != authority tenant %q", ErrInvalidSupportRecord, i, c.Tenant, r.Authority.Tenant)
		}
		if !isTrimmedToken(c.ClaimID) || c.Revision == 0 {
			return fmt.Errorf("%w: invalid claim[%d]", ErrInvalidSupportRecord, i)
		}
		if c.EvidenceDigest != "" && !validPinHex.MatchString(c.EvidenceDigest) {
			return fmt.Errorf("%w: invalid claim[%d] evidence_digest", ErrInvalidSupportRecord, i)
		}
		if c.AuthorID != "" && !isTrimmedToken(c.AuthorID) {
			return fmt.Errorf("%w: invalid claim[%d] author_id", ErrInvalidSupportRecord, i)
		}
		if i > 0 && compareTenantName(c.Tenant, c.ClaimID, r.Claims[i-1].Tenant, r.Claims[i-1].ClaimID) <= 0 {
			return fmt.Errorf("%w: claims must be strictly sorted unique by (tenant, claim_id)", ErrInvalidSupportRecord)
		}
	}
	if r.ExpiresAtUnix < 0 {
		return fmt.Errorf("%w: negative expires_at_unix", ErrInvalidSupportRecord)
	}
	return nil
}

// VerifyIntegrity verifies structural validity, canonical RecordSHA256, signer
// key validity, and the domain-separated Ed25519 signature. It proves internal
// consistency only and does NOT grant authority without independent ApprovedInputs.
func (r SupportRecord) VerifyIntegrity() error {
	if err := r.validateStructure(); err != nil {
		return err
	}
	if err := r.Signer.Validate(); err != nil {
		return fmt.Errorf("%w: invalid signer key: %v", ErrSupportSignature, err)
	}
	if r.SignerID == "" || r.Signer.ID() != r.SignerID {
		return fmt.Errorf("%w: signer_id mismatch", ErrSupportSignature)
	}
	if !validPinHex.MatchString(r.RecordSHA256) {
		return fmt.Errorf("%w: invalid record_sha256", ErrInvalidSupportRecord)
	}
	want, err := r.CanonicalSHA256()
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(want), []byte(r.RecordSHA256)) != 1 {
		return fmt.Errorf("%w: record_sha256 mismatch", ErrInvalidSupportRecord)
	}
	if !isLowerHex(r.Signature, ed25519.SignatureSize*2) {
		return fmt.Errorf("%w: invalid signature encoding", ErrSupportSignature)
	}
	sigBytes, err := hex.DecodeString(r.Signature)
	if err != nil || len(sigBytes) != ed25519.SignatureSize {
		return fmt.Errorf("%w: invalid signature length", ErrSupportSignature)
	}
	msg := []byte(supportRecordSigDomain + r.RecordSHA256)
	if !ed25519.Verify(r.Signer.Signing, msg, sigBytes) {
		return fmt.Errorf("%w: ed25519 verification failed", ErrSupportSignature)
	}
	return nil
}

// SignSupportRecord validates, canonical-hashes, and signs a separately versioned
// SupportRecord without touching any signed lesson or vote-bank bytes.
func SignSupportRecord(rec SupportRecord, signer nex.Identity) (SupportRecord, []byte, error) {
	pub, err := signer.Public()
	if err != nil {
		return SupportRecord{}, nil, fmt.Errorf("%w: invalid signer: %v", ErrSupportSignature, err)
	}
	cp := rec.Clone()
	cp.Schema = SupportRecordSchema
	cp.RecordVersion = 1
	cp.Signer = clonePublic(pub)
	cp.SignerID = pub.ID()
	cp.RecordSHA256 = ""
	cp.Signature = ""
	if err := cp.validateStructure(); err != nil {
		return SupportRecord{}, nil, err
	}
	digest, err := cp.CanonicalSHA256()
	if err != nil {
		return SupportRecord{}, nil, err
	}
	cp.RecordSHA256 = digest
	sig := ed25519.Sign(signer.Signing, []byte(supportRecordSigDomain+digest))
	cp.Signature = hex.EncodeToString(sig)
	raw, err := json.Marshal(cp)
	if err != nil {
		return SupportRecord{}, nil, err
	}
	if len(raw) > MaxSupportRecordBytes {
		return SupportRecord{}, nil, fmt.Errorf("%w: encoded size %d exceeds %d", ErrInvalidSupportRecord, len(raw), MaxSupportRecordBytes)
	}
	if err := cp.VerifyIntegrity(); err != nil {
		return SupportRecord{}, nil, err
	}
	return cp, raw, nil
}

// DecodeSupportRecord strictly decodes canonical JSON bytes into a SupportRecord
// and calls VerifyIntegrity. It rejects oversize payloads, invalid UTF-8,
// duplicate keys, unknown fields, trailing tokens, noncanonical formatting
// (other than whitespace indentation), and invalid signatures.
func DecodeSupportRecord(raw []byte) (SupportRecord, error) {
	if len(raw) == 0 || len(raw) > MaxSupportRecordBytes {
		return SupportRecord{}, fmt.Errorf("%w: size %d outside [1,%d]", ErrInvalidSupportRecord, len(raw), MaxSupportRecordBytes)
	}
	var rec SupportRecord
	if err := strictDecodeJSON(raw, &rec); err != nil {
		return SupportRecord{}, fmt.Errorf("%w: %v", ErrInvalidSupportRecord, err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return SupportRecord{}, fmt.Errorf("%w: %v", ErrInvalidSupportRecord, err)
	}
	canonical, err := json.Marshal(rec)
	if err != nil || !bytes.Equal(compact.Bytes(), canonical) {
		return SupportRecord{}, fmt.Errorf("%w: noncanonical JSON", ErrInvalidSupportRecord)
	}
	if err := rec.VerifyIntegrity(); err != nil {
		return SupportRecord{}, err
	}
	return rec, nil
}

// SealVoteBankWithIdentities encodes a VoteBank using the exact same wire format
// as SealVoteBank, sealed under caller-supplied sender and receiver identities
// so receivers can independently pin the teacher's public identity.
func SealVoteBankWithIdentities(vb VoteBank, sender nex.Identity, receiver nex.Public) ([]byte, error) {
	tokens, err := encodeVoteBankTokens(vb)
	if err != nil {
		return nil, err
	}
	return basehandoff.SealWithIdentities(sender, receiver, tokens)
}

// ApprovedSource is an independently approved upstream observed source entry
// supplied by the embedding host (never self-attested from the advice artifact).
type ApprovedSource struct {
	Tenant                 string
	Room                   string
	Schema                 string
	Pin                    string
	SupportSHA256          string
	Generation             uint64
	PolicyRevision         string
	Authority              AuthorityScope
	InputKind              string
	Writers                int
	Counts                 [27]int
	SupportReconstructible bool
	RebuildVerified        bool
	ContestedInputs        uint64
	Revoked                bool
	SourceClaims           []HandoffClaimRef
}

// ApprovedClaim is an independently approved upstream claim revision supplied
// by the embedding host.
type ApprovedClaim struct {
	Tenant          string
	ClaimID         string
	Revision        uint64
	EvidenceDigest  string
	AuthorID        string
	Revoked         bool
	RevokedIdentity bool
	Contested       bool
	ExpiresAtUnix   int64
}

// ApprovedInputs supplies all independent trust roots, revocations, approved
// observed sources, approved claim revisions, and explicit evaluation time.
type ApprovedInputs struct {
	Authority           AuthorityScope
	PolicyRevision      string
	EvalTimeUnix        int64
	TrustedSigners      map[string]nex.Public
	TrustedSenders      map[string]nex.Public
	ApprovedWriters     map[string]bool
	RevokedIdentities   map[string]bool
	Sources             []ApprovedSource
	Claims              []ApprovedClaim
	FrozenWeightsDigest string
}

// AdviceCandidate bundles an unmodified signed artifact (vote-bank snapshot
// root and/or signed Fari envelope) with its separately serialized SupportRecord.
type AdviceCandidate struct {
	Legacy         bool
	SignedEnvelope []byte
	VoteBankRoot   fs.FS
	SupportRaw     []byte
}

// VerificationResult reports the deterministic Fari-governed outcome of
// verifying an AdviceCandidate against independent ApprovedInputs.
type VerificationResult struct {
	Eligible             bool
	Quarantine           bool
	HistoricalOnly       bool
	Legacy               bool
	Reason               string
	Detail               string
	Support              *SupportRecord
	Lesson               *basehandoff.EnvelopeInfo
	VoteBank             *VoteBank
	EnvelopeDigest       string
	ObservedSnapshotPins map[string]string
}

type tenantNameKey struct {
	tenant string
	name   string
}

// VerifyAdvice verifies candidate against independent ApprovedInputs via the
// compiled Fari 5 supportpolicy state machine. Self-consistent recordings
// without matching independent trust roots and current complete inputs fail closed.
func VerifyAdvice(candidate AdviceCandidate, inputs ApprovedInputs) VerificationResult {
	return verifyAdviceWithCell(candidate, inputs, true, true)
}

func verifyAdviceWithCell(candidate AdviceCandidate, inputs ApprovedInputs, frozenWeightsIntact, hasCellSupport bool) VerificationResult {
	in := supportpolicy.SelectionInput{
		HasSupport:          !candidate.Legacy && len(candidate.SupportRaw) > 0,
		FrozenWeightsIntact: frozenWeightsIntact,
		HasCellSupport:      hasCellSupport,
	}
	var detail string
	var lessonInfo *basehandoff.EnvelopeInfo
	var voteBank *VoteBank
	var envDigest string

	if !in.HasSupport {
		if len(candidate.SignedEnvelope) > 0 {
			if info, err := basehandoff.OpenVerified(candidate.SignedEnvelope); err == nil {
				in.ArtifactVerified = true
				lessonInfo = &info
				envDigest = info.Digest
			}
		}
		if candidate.Legacy {
			detail = "legacy_unverified_lineage"
		} else {
			detail = "missing_support_record"
		}
		return finalizeVerification(in, candidate.Legacy, detail, nil, lessonInfo, nil, envDigest, nil)
	}

	rec, err := DecodeSupportRecord(candidate.SupportRaw)
	if err != nil {
		if len(candidate.SignedEnvelope) > 0 {
			if info, oerr := basehandoff.OpenVerified(candidate.SignedEnvelope); oerr == nil {
				in.ArtifactVerified = true
				lessonInfo = &info
				envDigest = info.Digest
			}
		}
		return finalizeVerification(in, false, err.Error(), nil, lessonInfo, nil, envDigest, nil)
	}
	in.SupportValid = true

	// Verify artifact bytes and binding.
	in.SchemaIsolated = true
	var envInfo *basehandoff.EnvelopeInfo
	switch rec.ArtifactKind {
	case ArtifactKindLesson:
		if len(candidate.SignedEnvelope) == 0 {
			detail = "missing_lesson_envelope"
		} else if info, oerr := basehandoff.OpenVerified(candidate.SignedEnvelope); oerr != nil {
			detail = oerr.Error()
		} else if info.Opcode == voteBankOpcode {
			in.ArtifactVerified = true
			in.SchemaIsolated = false
			lessonInfo = &info
			envInfo = &info
			envDigest = info.Digest
			detail = "vote_bank_envelope_used_as_lesson"
		} else if subtle.ConstantTimeCompare([]byte(info.Digest), []byte(rec.ArtifactDigest)) != 1 {
			detail = "lesson_digest_mismatch"
		} else if info.SenderID != rec.WriterProvenance.SenderID {
			detail = "lesson_sender_mismatch"
		} else {
			in.ArtifactVerified = true
			lessonInfo = &info
			envInfo = &info
			envDigest = info.Digest
		}
	case ArtifactKindVoteBank:
		vb, eInfo, artErr := verifyVoteBankArtifact(rec, candidate)
		if artErr != nil {
			detail = artErr.Error()
		} else {
			in.ArtifactVerified = true
			voteBank = &vb
			envInfo = eInfo
			if eInfo != nil {
				envDigest = eInfo.Digest
			}
		}
	}
	if !in.ArtifactVerified {
		recCopy := rec.Clone()
		return finalizeVerification(in, false, detail, &recCopy, lessonInfo, voteBank, envDigest, nil)
	}

	// Check identity revocations across signer, envelope sender, writers, and declared claim authors.
	details := make(map[string]string)
	if detail != "" && !in.SchemaIsolated {
		details[ReasonSchemaIsolation] = detail
	}
	if inputs.RevokedIdentities[rec.SignerID] {
		in.IdentityRevoked = true
		addReasonDetail(details, ReasonRevokedIdentity, "revoked_signer")
	}
	if rec.WriterProvenance.SenderID != "" && inputs.RevokedIdentities[rec.WriterProvenance.SenderID] {
		in.IdentityRevoked = true
		addReasonDetail(details, ReasonRevokedIdentity, "revoked_sender")
	}
	for _, w := range rec.WriterProvenance.WriterIDs {
		if inputs.RevokedIdentities[w] {
			in.IdentityRevoked = true
			addReasonDetail(details, ReasonRevokedIdentity, "revoked_writer:"+w)
		}
	}
	for _, c := range rec.Claims {
		if c.AuthorID != "" && inputs.RevokedIdentities[c.AuthorID] {
			in.IdentityRevoked = true
			addReasonDetail(details, ReasonRevokedIdentity, "revoked_claim_author:"+c.ClaimID)
		}
	}

	// Verify independent authority roots (self-signed recordings fail here).
	in.AuthorityTrusted = true
	if !inputs.Authority.Valid() || rec.Authority != inputs.Authority {
		in.AuthorityTrusted = false
		addReasonDetail(details, ReasonUntrustedAuthority, "authority_scope_mismatch")
	}
	if !isPinnedPublicKey(inputs.TrustedSigners, rec.SignerID, rec.Signer) {
		in.AuthorityTrusted = false
		addReasonDetail(details, ReasonUntrustedAuthority, "untrusted_signer")
	}
	if envInfo != nil {
		if !isPinnedPublicKey(inputs.TrustedSenders, envInfo.SenderID, envInfo.Sender) {
			in.AuthorityTrusted = false
			addReasonDetail(details, ReasonUntrustedAuthority, "untrusted_sender")
		}
	}
	if len(inputs.ApprovedWriters) == 0 {
		in.AuthorityTrusted = false
		addReasonDetail(details, ReasonUntrustedAuthority, "no_approved_writers")
	} else {
		for _, w := range rec.WriterProvenance.WriterIDs {
			if !inputs.ApprovedWriters[w] {
				in.AuthorityTrusted = false
				addReasonDetail(details, ReasonUntrustedAuthority, "unapproved_writer:"+w)
			}
		}
	}

	// Verify policy revision.
	in.PolicyMatch = isTrimmedToken(inputs.PolicyRevision) && rec.PolicyRevision == inputs.PolicyRevision
	if !in.PolicyMatch {
		addReasonDetail(details, ReasonPolicyMismatch, "policy_revision_mismatch")
	}

	// Check explicit record expiry at exact boundary (fail closed if EvalTimeUnix <= 0 when expiry is set).
	if rec.ExpiresAtUnix > 0 && (inputs.EvalTimeUnix <= 0 || inputs.EvalTimeUnix >= rec.ExpiresAtUnix) {
		in.StaleRevision = true
		addReasonDetail(details, ReasonStaleRevision, "support_record_expired")
	}

	// Index independent sources and claims, tracking conflicting duplicates per key.
	srcMap := make(map[tenantNameKey]ApprovedSource, len(inputs.Sources))
	srcConflict := make(map[tenantNameKey]bool)
	for _, s := range inputs.Sources {
		k := tenantNameKey{tenant: s.Tenant, name: s.Room}
		if prev, exists := srcMap[k]; exists {
			if !approvedSourcesEqual(prev, s) {
				srcConflict[k] = true
			}
		} else {
			srcMap[k] = s
		}
	}
	claimMap := make(map[tenantNameKey]ApprovedClaim, len(inputs.Claims))
	claimConflict := make(map[tenantNameKey]bool)
	for _, c := range inputs.Claims {
		k := tenantNameKey{tenant: c.Tenant, name: c.ClaimID}
		if prev, exists := claimMap[k]; exists {
			if prev != c {
				claimConflict[k] = true
			}
		} else {
			claimMap[k] = c
		}
	}

	declaredClaims := make(map[string]ClaimBinding, len(rec.Claims))
	for _, c := range rec.Claims {
		declaredClaims[c.ClaimID] = c
	}

	in.SupportComplete = true
	observedPins := make(map[string]string, len(rec.Sources))
	for _, s := range rec.Sources {
		k := tenantNameKey{tenant: s.Tenant, name: s.Room}
		approved, exists := srcMap[k]
		if !exists {
			in.SupportComplete = false
			addReasonDetail(details, ReasonAbsentSupport, "missing_source:"+s.Room)
			continue
		}
		if srcConflict[k] {
			in.HasConflict = true
			addReasonDetail(details, ReasonConflict, "conflicting_source:"+s.Room)
		}
		if err := CheckObservedIsolation(rec.Room, approved.Room, approved.Schema, approved.InputKind); err != nil || approved.Schema != s.Schema {
			in.SchemaIsolated = false
			addReasonDetail(details, ReasonSchemaIsolation, "source_schema_isolation:"+s.Room)
		}
		if !approved.Authority.Valid() || approved.Tenant != approved.Authority.Tenant || approved.Authority != inputs.Authority {
			in.AuthorityTrusted = false
			addReasonDetail(details, ReasonUntrustedAuthority, "source_authority_mismatch:"+s.Room)
		}
		if approved.PolicyRevision != rec.PolicyRevision || approved.PolicyRevision != s.PolicyRevision {
			in.PolicyMatch = false
			addReasonDetail(details, ReasonPolicyMismatch, "source_policy_mismatch:"+s.Room)
		}
		if approved.ContestedInputs > 0 {
			in.HasConflict = true
			addReasonDetail(details, ReasonConflict, "contested_source:"+s.Room)
		}
		if !approved.SupportReconstructible || !approved.RebuildVerified {
			in.SupportComplete = false
			addReasonDetail(details, ReasonAbsentSupport, "unreconstructible_source:"+s.Room)
		}
		if approved.Revoked {
			in.StaleRevision = true
			addReasonDetail(details, ReasonStaleRevision, "revoked_source:"+s.Room)
		}
		switch {
		case s.Generation == approved.Generation:
			if s.Pin != approved.Pin {
				in.HasConflict = true
				addReasonDetail(details, ReasonConflict, "source_pin_conflict:"+s.Room)
			}
			if approved.SupportSHA256 != "" && s.SupportSHA256 != approved.SupportSHA256 {
				if s.SupportSHA256 == "" {
					in.SupportComplete = false
					addReasonDetail(details, ReasonAbsentSupport, "missing_source_handoff_digest:"+s.Room)
				} else {
					in.HasConflict = true
					addReasonDetail(details, ReasonConflict, "source_handoff_digest_conflict:"+s.Room)
				}
			} else if s.SupportSHA256 != "" && approved.SupportSHA256 == "" {
				in.SupportComplete = false
				addReasonDetail(details, ReasonAbsentSupport, "unpinned_source_handoff_digest:"+s.Room)
			}
		case s.Generation < approved.Generation:
			in.StaleRevision = true
			addReasonDetail(details, ReasonStaleRevision, "stale_source_generation:"+s.Room)
		default:
			in.SupportComplete = false
			addReasonDetail(details, ReasonAbsentSupport, "future_source_generation:"+s.Room)
		}
		// Require every required claim published in the source handoff to be declared and consistent.
		for _, sc := range approved.SourceClaims {
			ck := tenantNameKey{tenant: approved.Tenant, name: sc.ClaimID}
			dc, hasDC := declaredClaims[sc.ClaimID]
			if sc.Required {
				if !hasDC {
					in.SupportComplete = false
					addReasonDetail(details, ReasonAbsentSupport, "undeclared_required_source_claim:"+sc.ClaimID)
				} else if sc.Digest != "" && dc.Revision == sc.Revision {
					if dc.EvidenceDigest == "" {
						in.SupportComplete = false
						addReasonDetail(details, ReasonAbsentSupport, "undeclared_source_claim_digest:"+sc.ClaimID)
					} else if sc.Digest != dc.EvidenceDigest {
						in.HasConflict = true
						addReasonDetail(details, ReasonConflict, "declared_source_claim_digest_conflict:"+sc.ClaimID)
					}
				}
			}
			ac, hasAC := claimMap[ck]
			if !hasAC {
				if sc.Required {
					in.SupportComplete = false
					addReasonDetail(details, ReasonAbsentSupport, "missing_source_claim:"+sc.ClaimID)
				}
				continue
			}
			switch {
			case sc.Revision == ac.Revision:
				if sc.Digest != "" {
					if ac.EvidenceDigest == "" {
						if sc.Required {
							in.SupportComplete = false
							addReasonDetail(details, ReasonAbsentSupport, "missing_source_claim_digest:"+sc.ClaimID)
						}
					} else if sc.Digest != ac.EvidenceDigest {
						in.HasConflict = true
						addReasonDetail(details, ReasonConflict, "source_claim_digest_conflict:"+sc.ClaimID)
					}
				}
			case sc.Revision < ac.Revision:
				in.StaleRevision = true
				addReasonDetail(details, ReasonStaleRevision, "source_claim_stale:"+sc.ClaimID)
			default:
				in.SupportComplete = false
				addReasonDetail(details, ReasonAbsentSupport, "source_claim_future:"+sc.ClaimID)
			}
		}
		observedPins[s.Room] = approved.Pin
	}

	for _, c := range rec.Claims {
		k := tenantNameKey{tenant: c.Tenant, name: c.ClaimID}
		approved, exists := claimMap[k]
		if !exists {
			in.SupportComplete = false
			addReasonDetail(details, ReasonAbsentSupport, "missing_claim:"+c.ClaimID)
			continue
		}
		if claimConflict[k] {
			in.HasConflict = true
			addReasonDetail(details, ReasonConflict, "conflicting_claim:"+c.ClaimID)
		}
		if approved.RevokedIdentity || (approved.AuthorID != "" && inputs.RevokedIdentities[approved.AuthorID]) {
			in.IdentityRevoked = true
			addReasonDetail(details, ReasonRevokedIdentity, "revoked_claim_identity:"+c.ClaimID)
		}
		if c.AuthorID != "" && approved.AuthorID != "" && c.AuthorID != approved.AuthorID {
			in.HasConflict = true
			addReasonDetail(details, ReasonConflict, "claim_author_conflict:"+c.ClaimID)
		} else if (approved.AuthorID != "" && c.AuthorID == "") || (c.AuthorID != "" && approved.AuthorID == "") {
			in.SupportComplete = false
			addReasonDetail(details, ReasonAbsentSupport, "incomplete_claim_author:"+c.ClaimID)
		}
		if approved.Contested {
			in.HasConflict = true
			addReasonDetail(details, ReasonConflict, "contested_claim:"+c.ClaimID)
		}
		if approved.Revoked {
			in.StaleRevision = true
			addReasonDetail(details, ReasonStaleRevision, "revoked_claim:"+c.ClaimID)
		}
		if approved.ExpiresAtUnix > 0 && (inputs.EvalTimeUnix <= 0 || inputs.EvalTimeUnix >= approved.ExpiresAtUnix) {
			in.StaleRevision = true
			addReasonDetail(details, ReasonStaleRevision, "expired_claim:"+c.ClaimID)
		}
		switch {
		case c.Revision == approved.Revision:
			if c.EvidenceDigest != "" && approved.EvidenceDigest != "" && c.EvidenceDigest != approved.EvidenceDigest {
				in.HasConflict = true
				addReasonDetail(details, ReasonConflict, "claim_digest_conflict:"+c.ClaimID)
			} else if (approved.EvidenceDigest != "" && c.EvidenceDigest == "") || (c.EvidenceDigest != "" && approved.EvidenceDigest == "") {
				in.SupportComplete = false
				addReasonDetail(details, ReasonAbsentSupport, "incomplete_claim_digest:"+c.ClaimID)
			}
		case c.Revision < approved.Revision:
			in.StaleRevision = true
			addReasonDetail(details, ReasonStaleRevision, "stale_claim:"+c.ClaimID)
		default:
			in.SupportComplete = false
			addReasonDetail(details, ReasonAbsentSupport, "future_claim:"+c.ClaimID)
		}
	}

	if !in.FrozenWeightsIntact {
		addReasonDetail(details, ReasonWeightsMutated, "frozen_weights_digest_mismatch")
	}
	recCopy := rec.Clone()
	return finalizeVerificationMap(in, false, details, &recCopy, lessonInfo, voteBank, envDigest, observedPins)
}

func finalizeVerification(
	in supportpolicy.SelectionInput,
	legacy bool,
	detail string,
	rec *SupportRecord,
	lesson *basehandoff.EnvelopeInfo,
	vb *VoteBank,
	envDigest string,
	observedPins map[string]string,
) VerificationResult {
	dec, err := supportpolicy.TryClassifyAdviceSelection(in)
	if err != nil {
		return VerificationResult{
			Eligible:       false,
			Quarantine:     true,
			HistoricalOnly: false,
			Legacy:         legacy,
			Reason:         ReasonInvalidSupport,
			Detail:         err.Error(),
		}
	}
	if dec.Eligible {
		detail = ""
	}
	return VerificationResult{
		Eligible:             dec.Eligible,
		Quarantine:           dec.Quarantine,
		HistoricalOnly:       dec.HistoricalOnly,
		Legacy:               legacy,
		Reason:               dec.Code,
		Detail:               detail,
		Support:              rec,
		Lesson:               lesson,
		VoteBank:             vb,
		EnvelopeDigest:       envDigest,
		ObservedSnapshotPins: maps.Clone(observedPins),
	}
}

func verifyVoteBankArtifact(rec SupportRecord, candidate AdviceCandidate) (VoteBank, *basehandoff.EnvelopeInfo, error) {
	if candidate.VoteBankRoot == nil && len(candidate.SignedEnvelope) == 0 {
		return VoteBank{}, nil, errors.New("missing_vote_bank_artifact")
	}
	var diskVB *VoteBank
	if candidate.VoteBankRoot != nil {
		if rec.WriterProvenance.RegistryDigest == "" {
			return VoteBank{}, nil, errors.New("missing_registry_digest_for_disk_vote_bank")
		}
		r, err := Open(candidate.VoteBankRoot, rec.Room, rec.ArtifactDigest)
		if err != nil {
			return VoteBank{}, nil, err
		}
		if r.Registry() != rec.WriterProvenance.RegistryDigest {
			return VoteBank{}, nil, errors.New("registry_digest_mismatch")
		}
		ids, err := readRegistryFS(candidate.VoteBankRoot, rec.Room+"/"+rec.ArtifactDigest+".ids", r.Snapshot())
		if err != nil {
			return VoteBank{}, nil, err
		}
		if !slices.Equal(ids, rec.WriterProvenance.WriterIDs) {
			return VoteBank{}, nil, errors.New("writer_ids_mismatch_registry")
		}
		vb := r.VoteBank()
		diskVB = &vb
	} else if rec.WriterProvenance.RegistryDigest != "" {
		return VoteBank{}, nil, errors.New("vote_bank_root_required_to_verify_registry")
	}

	if len(candidate.SignedEnvelope) > 0 {
		if rec.EnvelopeDigest == "" || rec.WriterProvenance.SenderID == "" {
			return VoteBank{}, nil, errors.New("unexpected_vote_bank_envelope")
		}
		info, err := basehandoff.OpenVerified(candidate.SignedEnvelope)
		if err != nil {
			return VoteBank{}, nil, err
		}
		if subtle.ConstantTimeCompare([]byte(info.Digest), []byte(rec.EnvelopeDigest)) != 1 {
			return VoteBank{}, nil, errors.New("vote_bank_envelope_digest_mismatch")
		}
		if info.SenderID != rec.WriterProvenance.SenderID {
			return VoteBank{}, nil, errors.New("vote_bank_envelope_sender_mismatch")
		}
		vb, err := OpenVoteBank(candidate.SignedEnvelope, rec.ArtifactDigest)
		if err != nil {
			return VoteBank{}, nil, err
		}
		if vb.Room != rec.Room || vb.Pin != rec.ArtifactDigest {
			return VoteBank{}, nil, errors.New("vote_bank_room_or_pin_mismatch")
		}
		if diskVB != nil {
			if vb != *diskVB {
				return VoteBank{}, nil, errors.New("vote_bank_envelope_snapshot_mismatch")
			}
		} else {
			cpin, err := vb.CanonicalPin()
			if err != nil || cpin != rec.ArtifactDigest {
				return VoteBank{}, nil, errors.New("vote_bank_canonical_pin_mismatch")
			}
		}
		return vb, &info, nil
	}
	if rec.EnvelopeDigest != "" {
		return VoteBank{}, nil, errors.New("missing_bound_vote_bank_envelope")
	}
	return *diskVB, nil, nil
}

func readRegistryFS(root fs.FS, name string, snap Snapshot) ([]string, error) {
	if snap.Writers < 1 || snap.Writers > MaxWriters {
		return nil, ErrInvalidSnapshot
	}
	limit := 66*int64(snap.Writers) + 1
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, serr := f.Stat(); serr == nil && info.IsDir() {
		return nil, fmt.Errorf("%w: %s is directory", ErrDigestMismatch, name)
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit || sha256Hex(raw) != snap.Registry {
		return nil, fmt.Errorf("%w: corrupt writer registry", ErrDigestMismatch)
	}
	var ids []string
	if err := json.Unmarshal(raw, &ids); err != nil || len(ids) != snap.Writers {
		return nil, fmt.Errorf("%w: corrupt writer registry", ErrDigestMismatch)
	}
	for i, id := range ids {
		if !validRoomName.MatchString(id) || (i > 0 && id <= ids[i-1]) {
			return nil, fmt.Errorf("%w: invalid writer registry ordering", ErrInvalidSnapshot)
		}
	}
	canonical, err := json.Marshal(ids)
	if err != nil || !bytes.Equal(canonical, raw) {
		return nil, fmt.Errorf("%w: noncanonical writer registry", ErrNonCanonical)
	}
	return ids, nil
}

func approvedSourcesEqual(a, b ApprovedSource) bool {
	return a.Tenant == b.Tenant &&
		a.Room == b.Room &&
		a.Schema == b.Schema &&
		a.Pin == b.Pin &&
		a.SupportSHA256 == b.SupportSHA256 &&
		a.Generation == b.Generation &&
		a.PolicyRevision == b.PolicyRevision &&
		a.Authority == b.Authority &&
		a.InputKind == b.InputKind &&
		a.Writers == b.Writers &&
		a.Counts == b.Counts &&
		a.SupportReconstructible == b.SupportReconstructible &&
		a.RebuildVerified == b.RebuildVerified &&
		a.ContestedInputs == b.ContestedInputs &&
		a.Revoked == b.Revoked &&
		slices.Equal(a.SourceClaims, b.SourceClaims)
}

func isPinnedPublicKey(trusted map[string]nex.Public, id string, actual nex.Public) bool {
	if len(trusted) == 0 || id == "" {
		return false
	}
	pinned, ok := trusted[id]
	if !ok {
		return false
	}
	if err := pinned.Validate(); err != nil || pinned.ID() != id {
		return false
	}
	return subtle.ConstantTimeCompare(pinned.Signing, actual.Signing) == 1 &&
		subtle.ConstantTimeCompare(pinned.Encryption, actual.Encryption) == 1
}

func clonePublic(p nex.Public) nex.Public {
	return nex.Public{
		Signing:    bytes.Clone(p.Signing),
		Encryption: bytes.Clone(p.Encryption),
	}
}

func isTrimmedToken(s string) bool {
	if len(s) == 0 || len(s) > maxTokenLen || strings.TrimSpace(s) != s || !utf8.ValidString(s) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return false
		}
	}
	return true
}

func isLowerHex(s string, wantLen int) bool {
	if len(s) != wantLen {
		return false
	}
	for i := 0; i < wantLen; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func compareTenantName(t1, n1, t2, n2 string) int {
	if c := strings.Compare(t1, t2); c != 0 {
		return c
	}
	return strings.Compare(n1, n2)
}

func finalizeVerificationMap(
	in supportpolicy.SelectionInput,
	legacy bool,
	details map[string]string,
	rec *SupportRecord,
	lesson *basehandoff.EnvelopeInfo,
	vb *VoteBank,
	envDigest string,
	observedPins map[string]string,
) VerificationResult {
	res := finalizeVerification(in, legacy, "", rec, lesson, vb, envDigest, observedPins)
	if !res.Eligible && details != nil {
		res.Detail = details[res.Reason]
	}
	return res
}

func addReasonDetail(m map[string]string, reason, detail string) {
	if _, exists := m[reason]; !exists && detail != "" {
		m[reason] = detail
	}
}

func strictDecodeJSON(raw []byte, dst any) error {
	if !utf8.Valid(raw) {
		return errors.New("invalid UTF-8")
	}
	scan := json.NewDecoder(bytes.NewReader(raw))
	if err := checkNoDuplicateKeys(scan, 0); err != nil {
		return err
	}
	if _, err := scan.Token(); err != io.EOF {
		return errors.New("trailing JSON data")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing JSON data")
	}
	return nil
}

func checkNoDuplicateKeys(dec *json.Decoder, depth int) error {
	if depth > maxJSONDepth {
		return errors.New("JSON nesting too deep")
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return err
			}
			key, ok := kt.(string)
			if !ok {
				return errors.New("expected object key")
			}
			if _, dup := seen[key]; dup {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[key] = struct{}{}
			if err := checkNoDuplicateKeys(dec, depth+1); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	case '[':
		for dec.More() {
			if err := checkNoDuplicateKeys(dec, depth+1); err != nil {
				return err
			}
		}
		_, err := dec.Token()
		return err
	default:
		return fmt.Errorf("unexpected delimiter %q", delim)
	}
}
