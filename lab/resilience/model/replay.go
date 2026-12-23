package model

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
)

const ReplayArchiveSchema = "cogitamus/resilience/model-replay/v1"

// ReplayRecord binds an expected canonical Invocation SHA-256 digest to a
// recorded AttestedReply for fail-closed offline replay.
type ReplayRecord struct {
	Key         string        `json:"key,omitempty"`
	InputDigest string        `json:"input_digest"`
	Reply       AttestedReply `json:"reply"`
}

// ReplayArchive is a JSON-serializable collection of ReplayRecords.
type ReplayArchive struct {
	Schema  string         `json:"schema"`
	Model   ModelIdentity  `json:"model,omitempty"`
	Records []ReplayRecord `json:"records"`
}

// MakeReplayRecord builds a fully attested ReplayRecord from inv and reply.
func MakeReplayRecord(inv Invocation, reply AttestedReply) (ReplayRecord, error) {
	inDigest, err := ComputeInputDigest(inv)
	if err != nil {
		return ReplayRecord{}, err
	}
	cp := reply.Clone()
	if cp.InputDigest != "" {
		norm, err := NormalizeSHA256(cp.InputDigest)
		if err != nil || norm != inDigest {
			return ReplayRecord{}, fmt.Errorf("%w: reply input_digest %q != %s", ErrDigestMismatch, cp.InputDigest, inDigest)
		}
	}
	cp.InputDigest = inDigest
	wantOut := ComputeOutputDigest(cp)
	if cp.OutputDigest != "" {
		norm, err := NormalizeSHA256(cp.OutputDigest)
		if err != nil || norm != wantOut {
			return ReplayRecord{}, fmt.Errorf("%w: reply output_digest %q != %s", ErrDigestMismatch, cp.OutputDigest, wantOut)
		}
	}
	cp.OutputDigest = wantOut
	if cp.ReceiptDigest == "" {
		cp.ReceiptDigest = ComputeReceiptDigest(cp)
	}
	return ReplayRecord{
		Key:         inDigest,
		InputDigest: inDigest,
		Reply:       cp,
	}, nil
}

// ReplayAdapter serves previously attested replies by canonical input digest
// and fails closed on cache misses or SHA-256 digest mismatches.
type ReplayAdapter struct {
	card ModelCard
	now  func() time.Time

	mu      sync.RWMutex
	records map[string]ReplayRecord
}

// NewReplayAdapter constructs a ReplayAdapter populated with initial records.
func NewReplayAdapter(card ModelCard, records ...ReplayRecord) (*ReplayAdapter, error) {
	if err := card.Validate(); err != nil {
		return nil, err
	}
	cp := normalizeCardIdentity(card)
	r := &ReplayAdapter{
		card:    cp,
		now:     time.Now,
		records: make(map[string]ReplayRecord, len(records)),
	}
	for _, rec := range records {
		if err := r.PutRecord(rec); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// Card returns a clone of the ReplayAdapter's ModelCard.
func (r *ReplayAdapter) Card() ModelCard {
	return r.card.Clone()
}

// Put computes/verifies SHA-256 commitments for (inv, reply) and stores the record.
func (r *ReplayAdapter) Put(inv Invocation, reply AttestedReply) error {
	rec, err := MakeReplayRecord(inv, reply)
	if err != nil {
		return err
	}
	return r.PutRecord(rec)
}

// PutRecord stores rec indexed by rec.Key (or rec.InputDigest when Key is empty).
// Digest integrity is verified fail-closed during Invoke and VerifyArchive.
func (r *ReplayAdapter) PutRecord(rec ReplayRecord) error {
	key := strings.TrimSpace(rec.Key)
	if key == "" {
		key = strings.TrimSpace(rec.InputDigest)
	}
	if key == "" {
		return fmt.Errorf("%w: replay record missing key and input_digest", ErrInvalidInvocation)
	}
	if strings.HasPrefix(strings.ToLower(key), "sha256:") || len(key) == 64 {
		if norm, err := NormalizeSHA256(key); err == nil {
			key = norm
		}
	}
	cp := ReplayRecord{
		Key:         key,
		InputDigest: rec.InputDigest,
		Reply:       rec.Reply.Clone(),
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.records == nil {
		r.records = make(map[string]ReplayRecord)
	}
	r.records[key] = cp
	return nil
}

// RecordCount returns the number of stored replay records.
func (r *ReplayAdapter) RecordCount() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.records)
}

// ExportArchive returns a deterministically sorted ReplayArchive snapshot.
func (r *ReplayAdapter) ExportArchive() ReplayArchive {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ReplayRecord, 0, len(r.records))
	for _, rec := range r.records {
		out = append(out, ReplayRecord{
			Key:         rec.Key,
			InputDigest: rec.InputDigest,
			Reply:       rec.Reply.Clone(),
		})
	}
	slices.SortFunc(out, func(a, b ReplayRecord) int {
		return cmp.Compare(a.Key, b.Key)
	})
	return ReplayArchive{
		Schema:  ReplayArchiveSchema,
		Model:   r.card.Identity,
		Records: out,
	}
}

// SaveArchive writes the ReplayArchive as canonical indented JSON to w.
func (r *ReplayAdapter) SaveArchive(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r.ExportArchive())
}

// LoadArchive decodes a ReplayArchive from rd and adds all records into r.
func (r *ReplayAdapter) LoadArchive(rd io.Reader) error {
	var archive ReplayArchive
	if err := json.NewDecoder(rd).Decode(&archive); err != nil {
		return fmt.Errorf("%w: decode replay archive: %v", ErrInvalidResponse, err)
	}
	if archive.Schema != "" && archive.Schema != ReplayArchiveSchema {
		return fmt.Errorf("%w: unsupported replay archive schema %q", ErrInvalidResponse, archive.Schema)
	}
	for _, rec := range archive.Records {
		if err := r.PutRecord(rec); err != nil {
			return err
		}
	}
	return nil
}

// VerifyArchive checks digest integrity of every record currently stored in r.
func (r *ReplayAdapter) VerifyArchive() error {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for key, rec := range r.records {
		if err := verifyReplayRecord(key, rec); err != nil {
			return err
		}
	}
	return nil
}

// Invoke looks up inv by its canonical SHA-256 input digest and fails closed
// on cache miss or digest mismatch.
func (r *ReplayAdapter) Invoke(ctx context.Context, inv Invocation) (AttestedReply, error) {
	if ctx == nil {
		return AttestedReply{}, fmt.Errorf("%w: nil context", ErrInvalidInvocation)
	}
	if err := ctx.Err(); err != nil {
		return AttestedReply{}, err
	}
	if r.card.Disabled {
		return AttestedReply{}, fmt.Errorf("%w: %s", ErrModelDisabled, r.card.Identity.ID)
	}
	if inv.Model != "" && inv.Model != r.card.Identity.ID && inv.Model != r.card.Identity.Name {
		return AttestedReply{}, fmt.Errorf("%w: invocation targets %q, replay card is %q", ErrModelMismatch, inv.Model, r.card.Identity.ID)
	}
	wantInDigest, err := ComputeInputDigest(inv)
	if err != nil {
		return AttestedReply{}, err
	}

	r.mu.RLock()
	rec, ok := r.records[wantInDigest]
	if ok {
		rec = ReplayRecord{
			Key:         rec.Key,
			InputDigest: rec.InputDigest,
			Reply:       rec.Reply.Clone(),
		}
	}
	r.mu.RUnlock()

	if !ok {
		return AttestedReply{}, fmt.Errorf("%w: no replay entry for %s", ErrReplayCacheMiss, wantInDigest)
	}
	if err := verifyReplayRecord(wantInDigest, rec); err != nil {
		return AttestedReply{}, err
	}

	reply := rec.Reply.Clone()
	if reply.Model.ID != "" && reply.Model.ID != r.card.Identity.ID && reply.Model.ID != r.card.Identity.Name {
		return AttestedReply{}, fmt.Errorf("%w: stored reply model %q != replay card %q",
			ErrModelMismatch, reply.Model.ID, r.card.Identity.ID)
	}
	if reply.Model.ID == "" {
		reply.Model = r.card.Identity
	}
	if reply.FailureDomain == (FailureDomain{}) {
		reply.FailureDomain = r.card.Domain
	}
	reply.Replayed = true
	reply.InputDigest = wantInDigest
	reply.OutputDigest = ComputeOutputDigest(reply)
	if reply.AttestedAt.IsZero() {
		reply.AttestedAt = r.now().UTC()
	}
	reply.ReceiptDigest = ComputeReceiptDigest(reply)
	return reply, nil
}

func verifyReplayRecord(expectedInDigest string, rec ReplayRecord) error {
	normWant, err := NormalizeSHA256(expectedInDigest)
	if err != nil {
		return fmt.Errorf("%w: expected input digest %q invalid: %v", ErrDigestMismatch, expectedInDigest, err)
	}
	gotRecIn, err := NormalizeSHA256(rec.InputDigest)
	if err != nil || gotRecIn != normWant {
		return fmt.Errorf("%w: record input_digest %q != %s", ErrDigestMismatch, rec.InputDigest, normWant)
	}
	gotReplyIn, err := NormalizeSHA256(rec.Reply.InputDigest)
	if err != nil || gotReplyIn != normWant {
		return fmt.Errorf("%w: reply input_digest %q != %s", ErrDigestMismatch, rec.Reply.InputDigest, normWant)
	}
	wantOut := ComputeOutputDigest(rec.Reply)
	gotOut, err := NormalizeSHA256(rec.Reply.OutputDigest)
	if err != nil || gotOut != wantOut {
		return fmt.Errorf("%w: reply output_digest %q != %s", ErrDigestMismatch, rec.Reply.OutputDigest, wantOut)
	}
	if rec.Reply.ReceiptDigest != "" {
		wantReceipt := ComputeReceiptDigest(rec.Reply)
		gotReceipt, err := NormalizeSHA256(rec.Reply.ReceiptDigest)
		if err != nil || gotReceipt != wantReceipt {
			return fmt.Errorf("%w: reply receipt_digest mismatch", ErrDigestMismatch)
		}
	}
	return nil
}

func normalizeCardIdentity(card ModelCard) ModelCard {
	cp := card.Clone()
	cp.Identity.ID = strings.TrimSpace(cp.Identity.ID)
	cp.Identity.Name = strings.TrimSpace(cp.Identity.Name)
	if cp.Identity.ID == "" {
		cp.Identity.ID = cp.Identity.Name
	}
	if cp.Identity.Name == "" {
		cp.Identity.Name = cp.Identity.ID
	}
	return cp
}
