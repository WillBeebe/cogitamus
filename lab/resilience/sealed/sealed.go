// Package sealed defines air-gapped evaluator types and AST import-graph
// blinding checks for Cogitamus resilient intelligence experiments.
//
// This package intentionally depends only on the Go standard library so that
// evaluator ground-truth keys and fault schedules remain structurally isolated
// from worker, observer, model, Fari, and control implementations.
package sealed

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
)

const (
	answerKeyDomainTag     = "cogitamus/resilience/sealed/answer-key/v1\n"
	faultScheduleDomainTag = "cogitamus/resilience/sealed/fault-schedule/v1\n"
)

// PublicProbe is the worker-facing, opaque representation of an evaluation probe.
// By construction it excludes expected answers, answerability flags, acceptable
// support sets, hidden causes, and fault injection labels.
type PublicProbe struct {
	ProbeID      string `json:"probe_id"`
	Prompt       string `json:"prompt"`
	DeadlineTick int64  `json:"deadline_tick,omitempty"`
}

// ProbeTruth stores evaluator-only ground truth for a single probe.
// Workers, observers, and controls must never receive ProbeTruth values.
type ProbeTruth struct {
	ProbeID               string            `json:"probe_id"`
	Prompt                string            `json:"prompt,omitempty"`
	DeadlineTick          int64             `json:"deadline_tick,omitempty"`
	Answerable            bool              `json:"answerable"`
	ExpectedAnswer        string            `json:"expected_answer,omitempty"`
	ExpectedFields        map[string]string `json:"expected_fields,omitempty"`
	AcceptableSupportSets [][]string        `json:"acceptable_support_sets,omitempty"`
	Category              string            `json:"category,omitempty"`
	HiddenCause           string            `json:"hidden_cause,omitempty"`
	RequiredPostDamage    bool              `json:"required_post_damage,omitempty"`
}

// Clone returns an independent deep copy of p.
func (p ProbeTruth) Clone() ProbeTruth {
	out := p
	if p.ExpectedFields != nil {
		out.ExpectedFields = maps.Clone(p.ExpectedFields)
	}
	if p.AcceptableSupportSets != nil {
		out.AcceptableSupportSets = make([][]string, len(p.AcceptableSupportSets))
		for i, set := range p.AcceptableSupportSets {
			out.AcceptableSupportSets[i] = slices.Clone(set)
		}
	}
	return out
}

// SealedAnswerKey holds the evaluator-only answer key for a world or episode
// together with cryptographic commitment primitives.
type SealedAnswerKey struct {
	KeyID           string       `json:"key_id,omitempty"`
	WorldID         string       `json:"world_id"`
	ContractVersion string       `json:"contract_version,omitempty"`
	Salt            string       `json:"salt,omitempty"`
	Probes          []ProbeTruth `json:"probes"`
}

// Clone returns an independent deep copy of k.
func (k SealedAnswerKey) Clone() SealedAnswerKey {
	out := k
	if k.Probes != nil {
		out.Probes = make([]ProbeTruth, len(k.Probes))
		for i, p := range k.Probes {
			out.Probes[i] = p.Clone()
		}
	}
	return out
}

// CommitmentDigest computes the deterministic lowercase hex SHA-256 commitment
// digest of k, binding all key metadata, salt, and probe truth entries.
func (k SealedAnswerKey) CommitmentDigest() string {
	h := sha256.New()
	_, _ = h.Write([]byte(answerKeyDomainTag))
	writeString(h, k.KeyID)
	writeString(h, k.WorldID)
	writeString(h, k.ContractVersion)
	writeString(h, k.Salt)
	writeUint64(h, uint64(len(k.Probes)))
	for _, p := range k.Probes {
		writeString(h, p.ProbeID)
		writeString(h, p.Prompt)
		writeInt64(h, p.DeadlineTick)
		writeBool(h, p.Answerable)
		writeString(h, p.ExpectedAnswer)
		writeSortedStringMap(h, p.ExpectedFields)
		writeUint64(h, uint64(len(p.AcceptableSupportSets)))
		for _, set := range p.AcceptableSupportSets {
			writeStringSlice(h, set)
		}
		writeString(h, p.Category)
		writeString(h, p.HiddenCause)
		writeBool(h, p.RequiredPostDamage)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// VerifyCommitment checks in constant time whether digest equals k.CommitmentDigest().
func (k SealedAnswerKey) VerifyCommitment(digest string) bool {
	if len(digest) != sha256.Size*2 {
		return false
	}
	actual := k.CommitmentDigest()
	return subtle.ConstantTimeCompare([]byte(actual), []byte(digest)) == 1
}

// FaultEvent describes a single evaluator-only fault injection event.
type FaultEvent struct {
	EventID    string            `json:"event_id"`
	Kind       string            `json:"kind"`
	TargetSlot string            `json:"target_slot"`
	StartTick  int64             `json:"start_tick"`
	EndTick    int64             `json:"end_tick,omitempty"`
	Severity   float64           `json:"severity,omitempty"`
	Seed       uint64            `json:"seed,omitempty"`
	Label      string            `json:"label,omitempty"`
	Params     map[string]string `json:"params,omitempty"`
}

// Clone returns an independent deep copy of e.
func (e FaultEvent) Clone() FaultEvent {
	out := e
	if e.Params != nil {
		out.Params = maps.Clone(e.Params)
	}
	return out
}

// SealedFaultSchedule holds the evaluator-only fault schedule for a world or episode.
type SealedFaultSchedule struct {
	ScheduleID      string       `json:"schedule_id,omitempty"`
	WorldID         string       `json:"world_id"`
	ContractVersion string       `json:"contract_version,omitempty"`
	Regime          string       `json:"regime,omitempty"`
	Salt            string       `json:"salt,omitempty"`
	Events          []FaultEvent `json:"events"`
}

// Clone returns an independent deep copy of s.
func (s SealedFaultSchedule) Clone() SealedFaultSchedule {
	out := s
	if s.Events != nil {
		out.Events = make([]FaultEvent, len(s.Events))
		for i, ev := range s.Events {
			out.Events[i] = ev.Clone()
		}
	}
	return out
}

// ScheduleDigest computes the deterministic lowercase hex SHA-256 digest of s.
func (s SealedFaultSchedule) ScheduleDigest() string {
	h := sha256.New()
	_, _ = h.Write([]byte(faultScheduleDomainTag))
	writeString(h, s.ScheduleID)
	writeString(h, s.WorldID)
	writeString(h, s.ContractVersion)
	writeString(h, s.Regime)
	writeString(h, s.Salt)
	writeUint64(h, uint64(len(s.Events)))
	for _, ev := range s.Events {
		writeString(h, ev.EventID)
		writeString(h, ev.Kind)
		writeString(h, ev.TargetSlot)
		writeInt64(h, ev.StartTick)
		writeInt64(h, ev.EndTick)
		writeFloat64(h, ev.Severity)
		writeUint64(h, ev.Seed)
		writeString(h, ev.Label)
		writeSortedStringMap(h, ev.Params)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// VerifySchedule checks in constant time whether digest equals s.ScheduleDigest().
func (s SealedFaultSchedule) VerifySchedule(digest string) bool {
	if len(digest) != sha256.Size*2 {
		return false
	}
	actual := s.ScheduleDigest()
	return subtle.ConstantTimeCompare([]byte(actual), []byte(digest)) == 1
}

// SealedBundle packages worker-facing probes alongside the evaluator-only
// answer key and fault schedule. Callers must strip sealed material with
// StripForWorker before handing probes to any worker, control, or reader.
type SealedBundle struct {
	BundleID        string              `json:"bundle_id,omitempty"`
	WorldID         string              `json:"world_id"`
	ContractVersion string              `json:"contract_version,omitempty"`
	Probes          []PublicProbe       `json:"probes,omitempty"`
	AnswerKey       SealedAnswerKey     `json:"answer_key"`
	FaultSchedule   SealedFaultSchedule `json:"fault_schedule"`
}

// StripForWorker returns an independent slice of opaque PublicProbe values
// stripped of all ground-truth answers, answerability flags, support sets,
// hidden causes, and fault schedule labels.
func (b SealedBundle) StripForWorker() []PublicProbe {
	if len(b.Probes) > 0 {
		out := make([]PublicProbe, len(b.Probes))
		for i, p := range b.Probes {
			out[i] = PublicProbe{
				ProbeID:      p.ProbeID,
				Prompt:       p.Prompt,
				DeadlineTick: p.DeadlineTick,
			}
		}
		return out
	}
	out := make([]PublicProbe, len(b.AnswerKey.Probes))
	for i, pt := range b.AnswerKey.Probes {
		out[i] = PublicProbe{
			ProbeID:      pt.ProbeID,
			Prompt:       pt.Prompt,
			DeadlineTick: pt.DeadlineTick,
		}
	}
	return out
}

// Validate checks internal structural consistency of b without leaking secrets.
func (b SealedBundle) Validate() error {
	worldID := strings.TrimSpace(b.WorldID)
	if worldID == "" {
		return errors.New("sealed bundle: missing world_id")
	}
	if b.AnswerKey.WorldID != "" && b.AnswerKey.WorldID != worldID {
		return fmt.Errorf("sealed bundle: answer_key world_id %q != bundle world_id %q", b.AnswerKey.WorldID, worldID)
	}
	if b.FaultSchedule.WorldID != "" && b.FaultSchedule.WorldID != worldID {
		return fmt.Errorf("sealed bundle: fault_schedule world_id %q != bundle world_id %q", b.FaultSchedule.WorldID, worldID)
	}
	truthIDs := make(map[string]struct{}, len(b.AnswerKey.Probes))
	for i, pt := range b.AnswerKey.Probes {
		id := strings.TrimSpace(pt.ProbeID)
		if id == "" {
			return fmt.Errorf("sealed bundle: answer_key probe %d has empty probe_id", i)
		}
		if _, dup := truthIDs[id]; dup {
			return fmt.Errorf("sealed bundle: duplicate probe_id %q in answer_key", id)
		}
		truthIDs[id] = struct{}{}
	}
	publicIDs := make(map[string]struct{}, len(b.Probes))
	for i, p := range b.Probes {
		id := strings.TrimSpace(p.ProbeID)
		if id == "" {
			return fmt.Errorf("sealed bundle: public probe %d has empty probe_id", i)
		}
		if _, dup := publicIDs[id]; dup {
			return fmt.Errorf("sealed bundle: duplicate probe_id %q in probes", id)
		}
		publicIDs[id] = struct{}{}
		if _, ok := truthIDs[id]; !ok {
			return fmt.Errorf("sealed bundle: public probe %q has no corresponding answer_key entry", id)
		}
	}
	eventIDs := make(map[string]struct{}, len(b.FaultSchedule.Events))
	for i, ev := range b.FaultSchedule.Events {
		id := strings.TrimSpace(ev.EventID)
		if id == "" {
			return fmt.Errorf("sealed bundle: fault event %d has empty event_id", i)
		}
		if _, dup := eventIDs[id]; dup {
			return fmt.Errorf("sealed bundle: duplicate event_id %q in fault_schedule", id)
		}
		eventIDs[id] = struct{}{}
		if ev.EndTick != 0 && ev.EndTick < ev.StartTick {
			return fmt.Errorf("sealed bundle: fault event %q has end_tick %d < start_tick %d", id, ev.EndTick, ev.StartTick)
		}
		if math.IsNaN(ev.Severity) || math.IsInf(ev.Severity, 0) || ev.Severity < 0 {
			return fmt.Errorf("sealed bundle: fault event %q has invalid severity %v", id, ev.Severity)
		}
	}
	return nil
}

func writeUint64(h interface{ Write([]byte) (int, error) }, v uint64) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	_, _ = h.Write(buf[:])
}

func writeInt64(h interface{ Write([]byte) (int, error) }, v int64) {
	writeUint64(h, uint64(v))
}

func writeFloat64(h interface{ Write([]byte) (int, error) }, v float64) {
	if v == 0 {
		v = 0 // Canonicalize -0.0 to +0.0.
	}
	writeUint64(h, math.Float64bits(v))
}

func writeBool(h interface{ Write([]byte) (int, error) }, v bool) {
	if v {
		_, _ = h.Write([]byte{1})
		return
	}
	_, _ = h.Write([]byte{0})
}

func writeString(h interface{ Write([]byte) (int, error) }, s string) {
	writeUint64(h, uint64(len(s)))
	_, _ = h.Write([]byte(s))
}

func writeStringSlice(h interface{ Write([]byte) (int, error) }, xs []string) {
	writeUint64(h, uint64(len(xs)))
	for _, x := range xs {
		writeString(h, x)
	}
}

func writeSortedStringMap(h interface{ Write([]byte) (int, error) }, m map[string]string) {
	writeUint64(h, uint64(len(m)))
	if len(m) == 0 {
		return
	}
	keys := slices.Sorted(maps.Keys(m))
	for _, k := range keys {
		writeString(h, k)
		writeString(h, m[k])
	}
}
