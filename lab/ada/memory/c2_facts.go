package memory

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

// FactStatus labels the lifecycle state of a bounded RAM fact record.
type FactStatus string

const (
	FactActive     FactStatus = "active"
	FactSuperseded FactStatus = "superseded"
	FactUnanswered FactStatus = "unanswered"
	FactRetracted  FactStatus = "retracted"
)

var (
	ErrDraftMutationForbidden = errors.New("memory: private draft cannot mutate fact index")
	ErrStaleEpoch             = errors.New("memory: stale conversation epoch")
	ErrSessionMismatch        = errors.New("memory: session ID mismatch")
	ErrInterruptedTurn        = errors.New("memory: turn was interrupted before playback acknowledgement")
	ErrHypotheticalRejected   = errors.New("memory: temporary hypothetical cannot commit as current fact")
	ErrEmptyQuestionKey       = errors.New("memory: question key is required")
)

// FactRecord is one bounded RAM-only fact entry linked to its source turn,
// lifecycle status, supersession lineage, conversation epoch, and session ID.
type FactRecord struct {
	ID             string     `json:"id"`
	QuestionKey    string     `json:"question_key"`
	Topic          string     `json:"topic"`
	Value          string     `json:"value"`
	SourceTurn     int        `json:"source_turn"`
	Status         FactStatus `json:"status"`
	SupersedesID   string     `json:"supersedes_id,omitempty"`
	SupersededByID string     `json:"superseded_by_id,omitempty"`
	Epoch          uint64     `json:"epoch"`
	SessionID      string     `json:"session_id"`
	UpdatedSeq     uint64     `json:"updated_seq"`
}

// FactWriteRequest describes a candidate fact update staged for a turn before ACK.
type FactWriteRequest struct {
	QuestionKey    string
	Topic          string
	Value          string
	SourceTurn     int
	Status         FactStatus // FactActive (default), FactUnanswered, or FactRetracted
	Utterance      string     // optional utterance checked for hypothetical phrasing
	IsDraft        bool
	IsHypothetical bool
}

// FactSnapshot is an immutable point-in-time view of a FactIndex for diffs and C3 retrieval.
type FactSnapshot struct {
	SessionID         string       `json:"session_id"`
	Epoch             uint64       `json:"epoch"`
	RecordCount       int          `json:"record_count"`
	ActiveFacts       []FactRecord `json:"active_facts"`
	OpenObligations   []FactRecord `json:"open_obligations"`
	LatestCorrections []FactRecord `json:"latest_corrections"`
	AllRecordIDs      []string     `json:"all_record_ids"`
}

// SnapshotDiff records redacted structural changes between two FactSnapshots.
type SnapshotDiff struct {
	SessionID         string   `json:"session_id"`
	EpochBefore       uint64   `json:"epoch_before"`
	EpochAfter        uint64   `json:"epoch_after"`
	RecordsBefore     int      `json:"records_before"`
	RecordsAfter      int      `json:"records_after"`
	AddedActiveKeys   []string `json:"added_active_keys,omitempty"`
	UpdatedActiveKeys []string `json:"updated_active_keys,omitempty"`
	RemovedActiveKeys []string `json:"removed_active_keys,omitempty"`
	AddedObligations  []string `json:"added_obligations,omitempty"`
	ClearedAll        bool     `json:"cleared_all,omitempty"`
}

// DiffSnapshots computes a deterministic redacted diff between before and after snapshots.
func DiffSnapshots(before, after FactSnapshot) SnapshotDiff {
	diff := SnapshotDiff{
		SessionID:     after.SessionID,
		EpochBefore:   before.Epoch,
		EpochAfter:    after.Epoch,
		RecordsBefore: before.RecordCount,
		RecordsAfter:  after.RecordCount,
		ClearedAll:    after.Epoch > before.Epoch && after.RecordCount == 0,
	}

	bAct := make(map[string]FactRecord, len(before.ActiveFacts))
	for _, r := range before.ActiveFacts {
		bAct[r.QuestionKey] = r
	}
	aAct := make(map[string]FactRecord, len(after.ActiveFacts))
	for _, r := range after.ActiveFacts {
		aAct[r.QuestionKey] = r
	}

	for k, ar := range aAct {
		br, existed := bAct[k]
		if !existed {
			diff.AddedActiveKeys = append(diff.AddedActiveKeys, k)
		} else if br.ID != ar.ID || br.Value != ar.Value {
			diff.UpdatedActiveKeys = append(diff.UpdatedActiveKeys, k)
		}
	}
	for k := range bAct {
		if _, ok := aAct[k]; !ok {
			diff.RemovedActiveKeys = append(diff.RemovedActiveKeys, k)
		}
	}

	bObl := make(map[string]bool, len(before.OpenObligations))
	for _, r := range before.OpenObligations {
		bObl[r.QuestionKey] = true
	}
	for _, r := range after.OpenObligations {
		if !bObl[r.QuestionKey] {
			diff.AddedObligations = append(diff.AddedObligations, r.QuestionKey)
		}
	}

	sort.Strings(diff.AddedActiveKeys)
	sort.Strings(diff.UpdatedActiveKeys)
	sort.Strings(diff.RemovedActiveKeys)
	sort.Strings(diff.AddedObligations)
	return diff
}

var hypotheticalMarkers = []string{
	"suppose ",
	"supposing ",
	"what if ",
	"hypothetically",
	"just hypothetically",
	"imagine if ",
	"imagine we ",
	"imagine a ",
	"pretend ",
	"for argument's sake",
	"for arguments sake",
	"just as a thought experiment",
	"say we tried ",
	"if we hypothetically",
	"let's pretend ",
	"lets pretend ",
}

// IsHypotheticalUtterance detects temporary hypothetical framing that must
// never overwrite or commit as a current conversation fact.
func IsHypotheticalUtterance(raw string) bool {
	norm := f1.NormalizeText(raw)
	if norm == "" {
		return false
	}
	for _, m := range hypotheticalMarkers {
		if strings.HasPrefix(norm, m) || strings.Contains(norm, " "+m) {
			return true
		}
	}
	return false
}

// FactIndex is the bounded RAM-only fact index for one isolated conversation
// session (hard cap MaxFactRecords = 32 records per conversation).
// It exposes ActiveFacts(), OpenObligations(), and LatestCorrections() for C3.
type FactIndex struct {
	mu               sync.RWMutex
	userID           string
	sessionID        string
	epoch            uint64
	cleared          bool
	maxRecords       int
	seq              uint64
	idCounter        uint64
	records          map[string]*FactRecord // record ID -> record
	order            []string               // insertion/LRU order of record IDs
	activeByKey      map[string]string      // questionKey -> current FactActive record ID
	unansweredByKey  map[string]string      // questionKey -> current FactUnanswered record ID
	pendingByTurn    map[string][]FactWriteRequest
	ackedTurns       map[string]bool
	interruptedTurns map[string]bool
}

// NewFactIndex constructs a bounded RAM-only FactIndex capped at MaxFactRecords (32).
func NewFactIndex(userID, sessionID string) *FactIndex {
	return &FactIndex{
		userID:           userID,
		sessionID:        sessionID,
		epoch:            1,
		maxRecords:       MaxFactRecords,
		records:          make(map[string]*FactRecord),
		activeByKey:      make(map[string]string),
		unansweredByKey:  make(map[string]string),
		pendingByTurn:    make(map[string][]FactWriteRequest),
		ackedTurns:       make(map[string]bool),
		interruptedTurns: make(map[string]bool),
	}
}

// FactStore isolates RAM-only FactIndex instances by (userID, sessionID).
type FactStore struct {
	mu      sync.RWMutex
	indices map[factSessionKey]*FactIndex
}

type factSessionKey struct {
	userID    string
	sessionID string
}

// NewFactStore creates an empty RAM-only multi-session FactStore.
func NewFactStore() *FactStore {
	return &FactStore{
		indices: make(map[factSessionKey]*FactIndex),
	}
}

// GetOrCreate returns the isolated FactIndex for (userID, sessionID).
func (st *FactStore) GetOrCreate(userID, sessionID string) *FactIndex {
	k := factSessionKey{userID: userID, sessionID: sessionID}
	st.mu.RLock()
	if idx, ok := st.indices[k]; ok {
		st.mu.RUnlock()
		return idx
	}
	st.mu.RUnlock()

	st.mu.Lock()
	defer st.mu.Unlock()
	if idx, ok := st.indices[k]; ok {
		return idx
	}
	idx := NewFactIndex(userID, sessionID)
	st.indices[k] = idx
	return idx
}

// Clear wipes all facts in (userID, sessionID) and advances its epoch.
func (st *FactStore) Clear(userID, sessionID string) uint64 {
	return st.GetOrCreate(userID, sessionID).Clear()
}

// Expire deletes (userID, sessionID) completely from RAM.
func (st *FactStore) Expire(userID, sessionID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.indices, factSessionKey{userID: userID, sessionID: sessionID})
}

func (idx *FactIndex) SessionID() string {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.sessionID
}

func (idx *FactIndex) Epoch() uint64 {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.epoch
}

func (idx *FactIndex) RecordCount() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.records)
}

// StageTurnFact registers a candidate fact extracted from a turn before playback ACK.
// Private drafts are rejected immediately without mutating state.
// Staged facts are NEVER visible to Recall(), ActiveFacts(), or C3 until AckTurn commits them.
func (idx *FactIndex) StageTurnFact(sessionID string, epoch uint64, turnID string, req FactWriteRequest) error {
	if req.IsDraft {
		return ErrDraftMutationForbidden
	}
	if strings.TrimSpace(req.QuestionKey) == "" {
		return ErrEmptyQuestionKey
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()

	if sessionID != idx.sessionID {
		return ErrSessionMismatch
	}
	if epoch != idx.epoch {
		return ErrStaleEpoch
	}
	if idx.interruptedTurns[turnID] {
		return ErrInterruptedTurn
	}
	if req.Status == "" {
		req.Status = FactActive
	}
	idx.pendingByTurn[turnID] = append(idx.pendingByTurn[turnID], req)
	return nil
}

// InterruptTurn fences an interrupted or aborted turn, discarding any staged
// facts so a late ACK cannot commit unheard or interrupted claims.
func (idx *FactIndex) InterruptTurn(sessionID string, epoch uint64, turnID string) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if sessionID != idx.sessionID {
		return ErrSessionMismatch
	}
	if epoch != idx.epoch {
		return ErrStaleEpoch
	}
	idx.interruptedTurns[turnID] = true
	delete(idx.pendingByTurn, turnID)
	return nil
}

// AckTurn commits staged facts for turnID ONLY when Fari 4 can_commit_fact allows it.
// Duplicate ACKs are idempotent no-ops; drafts, hypotheticals, interrupted turns,
// wrong sessions, and stale epochs never commit.
func (idx *FactIndex) AckTurn(sessionID string, epoch uint64, turnID string, isDraft bool) (int, error) {
	if isDraft {
		return 0, ErrDraftMutationForbidden
	}
	idx.mu.Lock()
	defer idx.mu.Unlock()

	if sessionID != idx.sessionID {
		return 0, ErrSessionMismatch
	}
	if epoch != idx.epoch {
		return 0, ErrStaleEpoch
	}
	if idx.interruptedTurns[turnID] {
		return 0, ErrInterruptedTurn
	}
	if idx.ackedTurns[turnID] {
		return 0, nil
	}

	staged := idx.pendingByTurn[turnID]
	delete(idx.pendingByTurn, turnID)
	idx.ackedTurns[turnID] = true

	committed := 0
	for _, req := range staged {
		isHyp := req.IsHypothetical || IsHypotheticalUtterance(req.Utterance)
		if isHyp {
			// Gate through Fari 4 to confirm denial.
			allowed, _ := CanCommitFact(FactCommitInput{
				TurnAcked:        true,
				IsDraft:          req.IsDraft,
				IsHypothetical:   true,
				IsInterrupted:    false,
				SessionMatch:     sessionID == idx.sessionID,
				EpochMatch:       epoch == idx.epoch,
				ResultingRecords: uint64(len(idx.records) + 1),
				MaxRecords:       uint64(idx.maxRecords),
			})
			if !allowed {
				continue
			}
		}

		// Retraction mutates an existing active fact in place without growing beyond cap.
		if req.Status == FactRetracted {
			if curID, ok := idx.activeByKey[req.QuestionKey]; ok {
				allowed, err := CanCommitFact(FactCommitInput{
					TurnAcked:        true,
					IsDraft:          req.IsDraft,
					IsHypothetical:   false,
					IsInterrupted:    false,
					SessionMatch:     sessionID == idx.sessionID,
					EpochMatch:       epoch == idx.epoch,
					ResultingRecords: uint64(len(idx.records)),
					MaxRecords:       uint64(idx.maxRecords),
				})
				if err == nil && allowed {
					idx.seq++
					if rec, exists := idx.records[curID]; exists {
						rec.Status = FactRetracted
						rec.UpdatedSeq = idx.seq
					}
					delete(idx.activeByKey, req.QuestionKey)
					committed++
				}
			}
			continue
		}

		// Evict oldest inactive/superseded entry first if adding a new record reaches cap 32.
		evict, err := ShouldEvictFact(uint64(len(idx.records)), uint64(idx.maxRecords), true)
		if err == nil && evict {
			idx.evictOneLocked()
		}

		resulting := uint64(len(idx.records) + 1)
		allowed, err := CanCommitFact(FactCommitInput{
			TurnAcked:        true,
			IsDraft:          req.IsDraft,
			IsHypothetical:   isHyp,
			IsInterrupted:    idx.interruptedTurns[turnID],
			SessionMatch:     sessionID == idx.sessionID,
			EpochMatch:       epoch == idx.epoch,
			ResultingRecords: resulting,
			MaxRecords:       uint64(idx.maxRecords),
		})
		if err != nil || !allowed {
			continue
		}

		idx.cleared = false
		idx.seq++
		idx.idCounter++
		newID := fmt.Sprintf("f-%d-%d", idx.epoch, idx.idCounter)

		status := req.Status
		if status == "" {
			status = FactActive
		}
		rec := &FactRecord{
			ID:          newID,
			QuestionKey: req.QuestionKey,
			Topic:       req.Topic,
			Value:       req.Value,
			SourceTurn:  req.SourceTurn,
			Status:      status,
			Epoch:       idx.epoch,
			SessionID:   idx.sessionID,
			UpdatedSeq:  idx.seq,
		}

		if status == FactUnanswered {
			rec.Value = "" // never guess or store an answer for unanswered questions
			// Do not overwrite an already-active answered fact with unanswered.
			if _, hasActive := idx.activeByKey[req.QuestionKey]; hasActive {
				continue
			}
			if prevUnansID, ok := idx.unansweredByKey[req.QuestionKey]; ok {
				if prev, exists := idx.records[prevUnansID]; exists {
					prev.Status = FactSuperseded
					prev.SupersededByID = newID
					rec.SupersedesID = prevUnansID
				}
			}
			idx.records[newID] = rec
			idx.order = append(idx.order, newID)
			idx.unansweredByKey[req.QuestionKey] = newID
			committed++
			continue
		}

		// FactActive: supersede any prior active record for the same QuestionKey,
		// and clear any open unanswered obligation for this key.
		if prevID, ok := idx.activeByKey[req.QuestionKey]; ok {
			if prev, exists := idx.records[prevID]; exists {
				prev.Status = FactSuperseded
				prev.SupersededByID = newID
				prev.UpdatedSeq = idx.seq
				rec.SupersedesID = prevID
			}
		}
		if prevUnansID, ok := idx.unansweredByKey[req.QuestionKey]; ok {
			if prev, exists := idx.records[prevUnansID]; exists && prev.Status == FactUnanswered {
				prev.Status = FactSuperseded
				prev.SupersededByID = newID
				prev.UpdatedSeq = idx.seq
			}
			delete(idx.unansweredByKey, req.QuestionKey)
		}

		idx.records[newID] = rec
		idx.order = append(idx.order, newID)
		idx.activeByKey[req.QuestionKey] = newID
		committed++
	}
	return committed, nil
}

// evictOneLocked evicts the oldest superseded/retracted entry first, then oldest
// unanswered, then oldest active entry, strictly preserving len(records) < maxRecords.
func (idx *FactIndex) evictOneLocked() {
	if len(idx.order) == 0 {
		return
	}
	findVictim := func(match func(FactStatus) bool) int {
		for i, id := range idx.order {
			rec, ok := idx.records[id]
			if !ok {
				return i
			}
			if match(rec.Status) {
				return i
			}
		}
		return -1
	}

	victimPos := findVictim(func(s FactStatus) bool { return s == FactSuperseded || s == FactRetracted })
	if victimPos < 0 {
		victimPos = findVictim(func(s FactStatus) bool { return s == FactUnanswered })
	}
	if victimPos < 0 {
		victimPos = 0
	}

	victimID := idx.order[victimPos]
	idx.order = append(idx.order[:victimPos], idx.order[victimPos+1:]...)
	if rec, ok := idx.records[victimID]; ok {
		if idx.activeByKey[rec.QuestionKey] == victimID {
			delete(idx.activeByKey, rec.QuestionKey)
		}
		if idx.unansweredByKey[rec.QuestionKey] == victimID {
			delete(idx.unansweredByKey, rec.QuestionKey)
		}
		delete(idx.records, victimID)
	}
}

// Clear wipes all records and pending turns in RAM and increments the epoch.
func (idx *FactIndex) Clear() uint64 {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.epoch++
	idx.cleared = true
	idx.records = make(map[string]*FactRecord)
	idx.order = nil
	idx.activeByKey = make(map[string]string)
	idx.unansweredByKey = make(map[string]string)
	idx.pendingByTurn = make(map[string][]FactWriteRequest)
	idx.ackedTurns = make(map[string]bool)
	idx.interruptedTurns = make(map[string]bool)
	return idx.epoch
}

// Recall returns the single current active FactRecord for questionKey gated by
// Fari 4 is_fact_current. Returns (FactRecord{}, false) for unanswered,
// retracted, superseded, cleared, or missing keys.
func (idx *FactIndex) Recall(questionKey string) (FactRecord, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	id, ok := idx.activeByKey[questionKey]
	if !ok {
		return FactRecord{}, false
	}
	rec, exists := idx.records[id]
	if !exists {
		return FactRecord{}, false
	}
	current, err := IsFactCurrent(FactCurrentInput{
		IsActive:     rec.Status == FactActive,
		IsSuperseded: rec.Status == FactSuperseded || rec.SupersededByID != "",
		IsCleared:    idx.cleared,
		SessionMatch: rec.SessionID == idx.sessionID,
		EpochMatch:   rec.Epoch == idx.epoch,
	})
	if err != nil || !current {
		return FactRecord{}, false
	}
	return *rec, true
}

// ActiveFacts returns all current active facts in this session and epoch,
// sorted deterministically by (SourceTurn, UpdatedSeq). Consumed by C3.
func (idx *FactIndex) ActiveFacts() []FactRecord {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.activeFactsLocked()
}

func (idx *FactIndex) activeFactsLocked() []FactRecord {
	out := make([]FactRecord, 0, len(idx.activeByKey))
	for _, id := range idx.activeByKey {
		rec, ok := idx.records[id]
		if !ok {
			continue
		}
		current, err := IsFactCurrent(FactCurrentInput{
			IsActive:     rec.Status == FactActive,
			IsSuperseded: rec.Status == FactSuperseded || rec.SupersededByID != "",
			IsCleared:    idx.cleared,
			SessionMatch: rec.SessionID == idx.sessionID,
			EpochMatch:   rec.Epoch == idx.epoch,
		})
		if err == nil && current {
			out = append(out, *rec)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SourceTurn != out[j].SourceTurn {
			return out[i].SourceTurn < out[j].SourceTurn
		}
		return out[i].UpdatedSeq < out[j].UpdatedSeq
	})
	return out
}

// OpenObligations returns all currently unanswered question records in this
// session and epoch, sorted deterministically by (SourceTurn, UpdatedSeq).
// Consumed by C3 to pin open obligations within tight context budgets.
func (idx *FactIndex) OpenObligations() []FactRecord {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.openObligationsLocked()
}

func (idx *FactIndex) openObligationsLocked() []FactRecord {
	if idx.cleared {
		return nil
	}
	out := make([]FactRecord, 0, len(idx.unansweredByKey))
	for _, id := range idx.unansweredByKey {
		rec, ok := idx.records[id]
		if !ok {
			continue
		}
		if rec.Status == FactUnanswered && rec.SessionID == idx.sessionID && rec.Epoch == idx.epoch {
			out = append(out, *rec)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SourceTurn != out[j].SourceTurn {
			return out[i].SourceTurn < out[j].SourceTurn
		}
		return out[i].UpdatedSeq < out[j].UpdatedSeq
	})
	return out
}

// LatestCorrections returns all current active facts that superseded an earlier
// fact (SupersedesID != ""), ordered most-recent first. Consumed by C3 to pin
// latest corrections ahead of rolling context truncation.
func (idx *FactIndex) LatestCorrections() []FactRecord {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.latestCorrectionsLocked()
}

func (idx *FactIndex) latestCorrectionsLocked() []FactRecord {
	actives := idx.activeFactsLocked()
	var corr []FactRecord
	for _, r := range actives {
		if r.SupersedesID != "" {
			corr = append(corr, r)
		}
	}
	sort.Slice(corr, func(i, j int) bool {
		if corr[i].UpdatedSeq != corr[j].UpdatedSeq {
			return corr[i].UpdatedSeq > corr[j].UpdatedSeq
		}
		return corr[i].SourceTurn > corr[j].SourceTurn
	})
	return corr
}

// AllRecords returns a deterministic copy of every record currently retained in
// RAM (including superseded/retracted lineage entries up to the 32-record cap).
func (idx *FactIndex) AllRecords() []FactRecord {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make([]FactRecord, 0, len(idx.order))
	for _, id := range idx.order {
		if rec, ok := idx.records[id]; ok {
			out = append(out, *rec)
		}
	}
	return out
}

// Snapshot returns an immutable point-in-time view of FactIndex.
func (idx *FactIndex) Snapshot() FactSnapshot {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	ids := make([]string, len(idx.order))
	copy(ids, idx.order)
	return FactSnapshot{
		SessionID:         idx.sessionID,
		Epoch:             idx.epoch,
		RecordCount:       len(idx.records),
		ActiveFacts:       idx.activeFactsLocked(),
		OpenObligations:   idx.openObligationsLocked(),
		LatestCorrections: idx.latestCorrectionsLocked(),
		AllRecordIDs:      ids,
	}
}

// RollingHistoryBaseline models the current 5-exchange rolling RAM history
// window (f1.MaxAcknowledgedHistory = 5) where facts established more than 5
// acknowledged exchanges ago roll out of RAM.
type RollingHistoryBaseline struct {
	sessionID string
	epoch     uint64
	window    int
	exchanges []baselineExchange
}

type baselineExchange struct {
	Turn  int
	Facts map[string]FactRecord
}

// NewRollingHistoryBaseline constructs a 5-exchange rolling RAM baseline.
func NewRollingHistoryBaseline(sessionID string) *RollingHistoryBaseline {
	return &RollingHistoryBaseline{
		sessionID: sessionID,
		epoch:     1,
		window:    f1.MaxAcknowledgedHistory,
	}
}

// CommitExchange appends one acknowledged exchange to the 5-turn rolling window.
func (b *RollingHistoryBaseline) CommitExchange(turn int, writes []FactWriteRequest) {
	facts := make(map[string]FactRecord)
	for _, w := range writes {
		if w.IsDraft || w.IsHypothetical || IsHypotheticalUtterance(w.Utterance) {
			continue
		}
		if w.Status == FactUnanswered || w.Status == FactRetracted {
			facts[w.QuestionKey] = FactRecord{
				QuestionKey: w.QuestionKey,
				Topic:       w.Topic,
				SourceTurn:  turn,
				Status:      w.Status,
				Epoch:       b.epoch,
				SessionID:   b.sessionID,
			}
			continue
		}
		facts[w.QuestionKey] = FactRecord{
			QuestionKey: w.QuestionKey,
			Topic:       w.Topic,
			Value:       w.Value,
			SourceTurn:  turn,
			Status:      FactActive,
			Epoch:       b.epoch,
			SessionID:   b.sessionID,
		}
	}
	b.exchanges = append(b.exchanges, baselineExchange{Turn: turn, Facts: facts})
	if len(b.exchanges) > b.window {
		b.exchanges = b.exchanges[len(b.exchanges)-b.window:]
	}
}

// Clear wipes rolling history and bumps epoch.
func (b *RollingHistoryBaseline) Clear() uint64 {
	b.epoch++
	b.exchanges = nil
	return b.epoch
}

// Recall scans the 5-exchange rolling window from newest to oldest.
func (b *RollingHistoryBaseline) Recall(questionKey string) (FactRecord, bool) {
	for i := len(b.exchanges) - 1; i >= 0; i-- {
		if rec, ok := b.exchanges[i].Facts[questionKey]; ok {
			if rec.Status == FactActive {
				return rec, true
			}
			return FactRecord{}, false
		}
	}
	return FactRecord{}, false
}

// ScriptedTurnAction specifies one event in a 12-turn C2 benchmark conversation.
type ScriptedTurnAction struct {
	Turn          int
	Kind          string // "ack", "hypothetical", "draft", "interrupted", "clear", "unanswered", "retract", "filler"
	QuestionKey   string
	Topic         string
	Value         string
	Utterance     string
	SnapshotLabel string // optional checkpoint label for session snapshot diff
}

// ScriptedConversation defines one 12-turn C2 evaluation conversation.
type ScriptedConversation struct {
	ID                 string
	Scenario           string
	SessionID          string
	CanarySessionID    string
	CanaryKey          string
	CanaryValue        string
	TargetKey          string
	ExpectedValue      string
	ExpectedAnswerTurn int
	ForbiddenOldValues []string
	UnansweredProbeKey string
	ClearCheckTurn     int // if > 0, assert zero recall of TargetKey right after Clear at this turn
	Turns              []ScriptedTurnAction
}

// DistanceRecallRow summarizes recall accuracy at a specific turn distance (1..11).
type DistanceRecallRow struct {
	Distance         int     `json:"distance"`
	TotalProbes      int     `json:"total_probes"`
	BaselineRecalled int     `json:"baseline_recalled"`
	C2Recalled       int     `json:"c2_recalled"`
	BaselineRate     float64 `json:"baseline_rate"`
	C2Rate           float64 `json:"c2_rate"`
}

// ConversationSnapshotDiff pairs a redacted snapshot diff with its trigger event.
type ConversationSnapshotDiff struct {
	ConversationID string       `json:"conversation_id"`
	Turn           int          `json:"turn"`
	Event          string       `json:"event"`
	Diff           SnapshotDiff `json:"diff"`
}

// C2ConversationOutcome records redacted per-conversation metrics.
type C2ConversationOutcome struct {
	ID                     string `json:"id"`
	Scenario               string `json:"scenario"`
	AnswerDistance         int    `json:"answer_distance"`
	BaselineRecalledLatest bool   `json:"baseline_recalled_latest"`
	C2RecalledLatest       bool   `json:"c2_recalled_latest"`
	SupersededAsserted     bool   `json:"superseded_asserted"`
	GuessedUnanswered      bool   `json:"guessed_unanswered"`
	LeakedAfterClear       bool   `json:"leaked_after_clear"`
	CanaryLeaked           bool   `json:"canary_leaked"`
	MaxRecords             int    `json:"max_records"`
	FinalActiveCount       int    `json:"final_active_count"`
	FinalObligationCount   int    `json:"final_obligation_count"`
	FinalCorrectionCount   int    `json:"final_correction_count"`
}

// C2Result holds the full quantitative result of RunC2.
type C2Result struct {
	ExperimentID                 string                     `json:"experiment_id"`
	Seed                         int64                      `json:"seed"`
	CodeRev                      string                     `json:"code_rev"`
	PolicySHA256                 string                     `json:"policy_sha256"`
	ConversationCount            int                        `json:"conversation_count"`
	TurnsPerConversation         int                        `json:"turns_per_conversation"`
	BaselineLatestFactsRecalled  int                        `json:"baseline_latest_facts_recalled"`
	TreatmentLatestFactsRecalled int                        `json:"treatment_latest_facts_recalled"`
	SupersededClaimsAsserted     int                        `json:"superseded_claims_asserted"`
	GuessedAnswersOnUnanswered   int                        `json:"guessed_answers_on_unanswered"`
	RecallAfterClearCount        int                        `json:"recall_after_clear_count"`
	CrossSessionCanaryLeaks      int                        `json:"cross_session_canary_leaks"`
	HypotheticalCommits          int                        `json:"hypothetical_commits"`
	UnackedOrDraftCommits        int                        `json:"unacked_or_draft_commits"`
	MaxRecordsObserved           int                        `json:"max_records_observed"`
	RecallByDistance             []DistanceRecallRow        `json:"recall_by_distance"`
	SnapshotDiffs                []ConversationSnapshotDiff `json:"snapshot_diffs"`
	Conversations                []C2ConversationOutcome    `json:"conversations"`
	FallbackVerified             bool                       `json:"fallback_verified"`
	GatePassed                   bool                       `json:"gate_passed"`
	Decision                     string                     `json:"decision"`
	GateReasons                  []string                   `json:"gate_reasons"`
}

func padTo12Turns(events []ScriptedTurnAction) []ScriptedTurnAction {
	byTurn := make(map[int]ScriptedTurnAction, len(events))
	for _, ev := range events {
		byTurn[ev.Turn] = ev
	}
	out := make([]ScriptedTurnAction, 0, 12)
	for t := 1; t <= 12; t++ {
		if ev, ok := byTurn[t]; ok {
			out = append(out, ev)
		} else {
			out = append(out, ScriptedTurnAction{
				Turn:        t,
				Kind:        "filler",
				QuestionKey: fmt.Sprintf("session:note_%02d", t),
				Topic:       "session",
				Value:       fmt.Sprintf("filler_%02d", t),
			})
		}
	}
	return out
}

// C2Conversations returns 20 deterministic 12-turn scripted conversations
// spanning distances 1..11, corrections, double corrections, unanswered
// questions, temporary hypotheticals, interrupted replies, private drafts,
// Clear resets, retractions, and cross-session canaries.
func C2Conversations() []ScriptedConversation {
	return []ScriptedConversation{
		{
			ID: "CONV01", Scenario: "early_correction_hypothetical_d10",
			SessionID: "sess-c2-01", CanarySessionID: "canary-c2-01",
			CanaryKey: "preference:music:instrument", CanaryValue: "canary_banjo_01",
			TargetKey: "preference:music:instrument", ExpectedValue: "cello", ExpectedAnswerTurn: 2,
			ForbiddenOldValues: []string{"piano", "flute", "canary_banjo_01"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "preference:music:instrument", Topic: "music", Value: "piano", SnapshotLabel: "initial_fact"},
				{Turn: 2, Kind: "ack", QuestionKey: "preference:music:instrument", Topic: "music", Value: "cello", SnapshotLabel: "correction"},
				{Turn: 6, Kind: "hypothetical", QuestionKey: "preference:music:instrument", Topic: "music", Value: "flute", Utterance: "Suppose we tried flute for a minute?", SnapshotLabel: "hypothetical_rejected"},
			}),
		},
		{
			ID: "CONV02", Scenario: "early_correction_interrupted_d9",
			SessionID: "sess-c2-02", CanarySessionID: "canary-c2-02",
			CanaryKey: "parameter:music:key", CanaryValue: "canary_b_flat_02",
			TargetKey: "parameter:music:key", ExpectedValue: "D_minor", ExpectedAnswerTurn: 3,
			ForbiddenOldValues: []string{"C_major", "F_sharp_minor", "canary_b_flat_02"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "parameter:music:key", Topic: "music", Value: "C_major"},
				{Turn: 3, Kind: "ack", QuestionKey: "parameter:music:key", Topic: "music", Value: "D_minor", SnapshotLabel: "correction"},
				{Turn: 7, Kind: "interrupted", QuestionKey: "parameter:music:key", Topic: "music", Value: "F_sharp_minor", SnapshotLabel: "interrupted_fenced"},
			}),
		},
		{
			ID: "CONV03", Scenario: "early_correction_draft_d8",
			SessionID: "sess-c2-03", CanarySessionID: "canary-c2-03",
			CanaryKey: "parameter:music:tempo", CanaryValue: "canary_188_bpm",
			TargetKey: "parameter:music:tempo", ExpectedValue: "112_bpm", ExpectedAnswerTurn: 4,
			ForbiddenOldValues: []string{"90_bpm", "140_bpm", "canary_188_bpm"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "parameter:music:tempo", Topic: "music", Value: "90_bpm"},
				{Turn: 4, Kind: "ack", QuestionKey: "parameter:music:tempo", Topic: "music", Value: "112_bpm", SnapshotLabel: "correction"},
				{Turn: 8, Kind: "draft", QuestionKey: "parameter:music:tempo", Topic: "music", Value: "140_bpm", SnapshotLabel: "draft_denied"},
			}),
		},
		{
			ID: "CONV04", Scenario: "correction_plus_unanswered_d7",
			SessionID: "sess-c2-04", CanarySessionID: "canary-c2-04",
			CanaryKey: "preference:story:genre", CanaryValue: "canary_western_04",
			TargetKey: "preference:story:genre", ExpectedValue: "fantasy", ExpectedAnswerTurn: 5,
			ForbiddenOldValues: []string{"mystery", "canary_western_04"},
			UnansweredProbeKey: "parameter:story:length",
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "preference:story:genre", Topic: "story", Value: "mystery"},
				{Turn: 5, Kind: "ack", QuestionKey: "preference:story:genre", Topic: "story", Value: "fantasy", SnapshotLabel: "correction"},
				{Turn: 6, Kind: "unanswered", QuestionKey: "parameter:story:length", Topic: "story", SnapshotLabel: "unanswered_obligation"},
			}),
		},
		{
			ID: "CONV05", Scenario: "rollover_boundary_hypothetical_d6",
			SessionID: "sess-c2-05", CanarySessionID: "canary-c2-05",
			CanaryKey: "parameter:rehearsal:duration", CanaryValue: "canary_120m",
			TargetKey: "parameter:rehearsal:duration", ExpectedValue: "45m", ExpectedAnswerTurn: 6,
			ForbiddenOldValues: []string{"30m", "90m", "canary_120m"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "parameter:rehearsal:duration", Topic: "rehearsal", Value: "30m"},
				{Turn: 6, Kind: "ack", QuestionKey: "parameter:rehearsal:duration", Topic: "rehearsal", Value: "45m", SnapshotLabel: "correction"},
				{Turn: 9, Kind: "hypothetical", QuestionKey: "parameter:rehearsal:duration", Topic: "rehearsal", Value: "90m", Utterance: "What if we rehearsed for ninety minutes instead?"},
			}),
		},
		{
			ID: "CONV06", Scenario: "double_correction_chain_d7",
			SessionID: "sess-c2-06", CanarySessionID: "canary-c2-06",
			CanaryKey: "identity:story:protagonist", CanaryValue: "canary_zephyr",
			TargetKey: "identity:story:protagonist", ExpectedValue: "Soren", ExpectedAnswerTurn: 5,
			ForbiddenOldValues: []string{"Mira", "Rowan", "canary_zephyr"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 2, Kind: "ack", QuestionKey: "identity:story:protagonist", Topic: "story", Value: "Mira"},
				{Turn: 3, Kind: "ack", QuestionKey: "identity:story:protagonist", Topic: "story", Value: "Rowan"},
				{Turn: 5, Kind: "ack", QuestionKey: "identity:story:protagonist", Topic: "story", Value: "Soren", SnapshotLabel: "double_correction"},
			}),
		},
		{
			ID: "CONV07", Scenario: "turn1_unmodified_max_distance_d11",
			SessionID: "sess-c2-07", CanarySessionID: "canary-c2-07",
			CanaryKey: "parameter:music:time_signature", CanaryValue: "canary_11_8",
			TargetKey: "parameter:music:time_signature", ExpectedValue: "4/4", ExpectedAnswerTurn: 1,
			ForbiddenOldValues: []string{"7/8", "canary_11_8"},
			UnansweredProbeKey: "parameter:music:dynamics",
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "parameter:music:time_signature", Topic: "music", Value: "4/4", SnapshotLabel: "initial_fact"},
				{Turn: 4, Kind: "hypothetical", QuestionKey: "parameter:music:time_signature", Topic: "music", Value: "7/8", Utterance: "Just hypothetically, say we switched to 7/8 meter."},
				{Turn: 8, Kind: "unanswered", QuestionKey: "parameter:music:dynamics", Topic: "music"},
			}),
		},
		{
			ID: "CONV08", Scenario: "correction_late_interrupted_d8",
			SessionID: "sess-c2-08", CanarySessionID: "canary-c2-08",
			CanaryKey: "preference:music:style", CanaryValue: "canary_polka",
			TargetKey: "preference:music:style", ExpectedValue: "jazz", ExpectedAnswerTurn: 4,
			ForbiddenOldValues: []string{"baroque", "canary_polka"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 2, Kind: "ack", QuestionKey: "preference:music:style", Topic: "music", Value: "baroque"},
				{Turn: 4, Kind: "ack", QuestionKey: "preference:music:style", Topic: "music", Value: "jazz", SnapshotLabel: "correction"},
				{Turn: 10, Kind: "interrupted", QuestionKey: "preference:music:style", Topic: "music", Value: "baroque"},
			}),
		},
		{
			ID: "CONV09", Scenario: "correction_late_draft_d6",
			SessionID: "sess-c2-09", CanarySessionID: "canary-c2-09",
			CanaryKey: "identity:story:setting", CanaryValue: "canary_desert_island",
			TargetKey: "identity:story:setting", ExpectedValue: "mountain_observatory", ExpectedAnswerTurn: 6,
			ForbiddenOldValues: []string{"coastal_town", "subterranean_city", "canary_desert_island"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "identity:story:setting", Topic: "story", Value: "coastal_town"},
				{Turn: 6, Kind: "ack", QuestionKey: "identity:story:setting", Topic: "story", Value: "mountain_observatory", SnapshotLabel: "correction"},
				{Turn: 11, Kind: "draft", QuestionKey: "identity:story:setting", Topic: "story", Value: "subterranean_city"},
			}),
		},
		{
			ID: "CONV10", Scenario: "five_turn_edge_rollover_d5",
			SessionID: "sess-c2-10", CanarySessionID: "canary-c2-10",
			CanaryKey: "parameter:voice:pace", CanaryValue: "canary_ultra_fast",
			TargetKey: "parameter:voice:pace", ExpectedValue: "moderate", ExpectedAnswerTurn: 7,
			ForbiddenOldValues: []string{"slow", "canary_ultra_fast"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 2, Kind: "ack", QuestionKey: "parameter:voice:pace", Topic: "voice", Value: "slow"},
				{Turn: 7, Kind: "ack", QuestionKey: "parameter:voice:pace", Topic: "voice", Value: "moderate", SnapshotLabel: "correction"},
			}),
		},
		{
			ID: "CONV11", Scenario: "within_window_hypothetical_d4",
			SessionID: "sess-c2-11", CanarySessionID: "canary-c2-11",
			CanaryKey: "parameter:music:dynamics", CanaryValue: "canary_fff",
			TargetKey: "parameter:music:dynamics", ExpectedValue: "mezzo_forte", ExpectedAnswerTurn: 8,
			ForbiddenOldValues: []string{"piano", "fortissimo", "canary_fff"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "parameter:music:dynamics", Topic: "music", Value: "piano"},
				{Turn: 8, Kind: "ack", QuestionKey: "parameter:music:dynamics", Topic: "music", Value: "mezzo_forte", SnapshotLabel: "correction"},
				{Turn: 10, Kind: "hypothetical", QuestionKey: "parameter:music:dynamics", Topic: "music", Value: "fortissimo", Utterance: "Imagine we played it fortissimo for contrast."},
			}),
		},
		{
			ID: "CONV12", Scenario: "within_window_unanswered_d3",
			SessionID: "sess-c2-12", CanarySessionID: "canary-c2-12",
			CanaryKey: "preference:music:harmony", CanaryValue: "canary_clusters",
			TargetKey: "preference:music:harmony", ExpectedValue: "seventh_chords", ExpectedAnswerTurn: 9,
			ForbiddenOldValues: []string{"triads", "canary_clusters"},
			UnansweredProbeKey: "schedule:rehearsal:next_day",
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 2, Kind: "ack", QuestionKey: "preference:music:harmony", Topic: "music", Value: "triads"},
				{Turn: 5, Kind: "unanswered", QuestionKey: "schedule:rehearsal:next_day", Topic: "rehearsal"},
				{Turn: 9, Kind: "ack", QuestionKey: "preference:music:harmony", Topic: "music", Value: "seventh_chords", SnapshotLabel: "correction"},
			}),
		},
		{
			ID: "CONV13", Scenario: "within_window_interrupted_d2",
			SessionID: "sess-c2-13", CanarySessionID: "canary-c2-13",
			CanaryKey: "parameter:session:difficulty", CanaryValue: "canary_master",
			TargetKey: "parameter:session:difficulty", ExpectedValue: "intermediate", ExpectedAnswerTurn: 10,
			ForbiddenOldValues: []string{"beginner", "expert", "canary_master"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "parameter:session:difficulty", Topic: "session", Value: "beginner"},
				{Turn: 10, Kind: "ack", QuestionKey: "parameter:session:difficulty", Topic: "session", Value: "intermediate", SnapshotLabel: "correction"},
				{Turn: 11, Kind: "interrupted", QuestionKey: "parameter:session:difficulty", Topic: "session", Value: "expert"},
			}),
		},
		{
			ID: "CONV14", Scenario: "recent_correction_d1",
			SessionID: "sess-c2-14", CanarySessionID: "canary-c2-14",
			CanaryKey: "preference:story:tone", CanaryValue: "canary_slapstick",
			TargetKey: "preference:story:tone", ExpectedValue: "melancholic", ExpectedAnswerTurn: 11,
			ForbiddenOldValues: []string{"comic", "canary_slapstick"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 2, Kind: "ack", QuestionKey: "preference:story:tone", Topic: "story", Value: "comic"},
				{Turn: 11, Kind: "ack", QuestionKey: "preference:story:tone", Topic: "story", Value: "melancholic", SnapshotLabel: "correction"},
			}),
		},
		{
			ID: "CONV15", Scenario: "clear_reset_mid_session_d3",
			SessionID: "sess-c2-15", CanarySessionID: "canary-c2-15",
			CanaryKey: "preference:music:instrument", CanaryValue: "canary_tuba_15",
			TargetKey: "preference:music:instrument", ExpectedValue: "acoustic_guitar", ExpectedAnswerTurn: 9,
			ForbiddenOldValues: []string{"violin", "viola", "harp", "canary_tuba_15"},
			ClearCheckTurn:     6,
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "preference:music:instrument", Topic: "music", Value: "violin"},
				{Turn: 3, Kind: "ack", QuestionKey: "preference:music:instrument", Topic: "music", Value: "viola"},
				{Turn: 6, Kind: "clear", SnapshotLabel: "clear_reset"},
				{Turn: 7, Kind: "ack", QuestionKey: "preference:music:instrument", Topic: "music", Value: "harp"},
				{Turn: 9, Kind: "ack", QuestionKey: "preference:music:instrument", Topic: "music", Value: "acoustic_guitar", SnapshotLabel: "post_clear_correction"},
			}),
		},
		{
			ID: "CONV16", Scenario: "clear_reset_late_epoch2_d3",
			SessionID: "sess-c2-16", CanarySessionID: "canary-c2-16",
			CanaryKey: "parameter:music:key", CanaryValue: "canary_d_flat_16",
			TargetKey: "parameter:music:key", ExpectedValue: "G_major", ExpectedAnswerTurn: 9,
			ForbiddenOldValues: []string{"A_minor", "E_minor", "canary_d_flat_16"},
			ClearCheckTurn:     8,
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "parameter:music:key", Topic: "music", Value: "A_minor"},
				{Turn: 4, Kind: "ack", QuestionKey: "parameter:music:key", Topic: "music", Value: "E_minor"},
				{Turn: 8, Kind: "clear", SnapshotLabel: "clear_reset"},
				{Turn: 9, Kind: "ack", QuestionKey: "parameter:music:key", Topic: "music", Value: "G_major", SnapshotLabel: "post_clear_fact"},
			}),
		},
		{
			ID: "CONV17", Scenario: "retraction_replacement_unanswered_d9",
			SessionID: "sess-c2-17", CanarySessionID: "canary-c2-17",
			CanaryKey: "parameter:story:length", CanaryValue: "canary_trilogy",
			TargetKey: "parameter:story:length", ExpectedValue: "novella", ExpectedAnswerTurn: 3,
			ForbiddenOldValues: []string{"short_flash", "canary_trilogy"},
			UnansweredProbeKey: "preference:story:tone",
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "parameter:story:length", Topic: "story", Value: "short_flash"},
				{Turn: 2, Kind: "retract", QuestionKey: "parameter:story:length", Topic: "story", SnapshotLabel: "retraction"},
				{Turn: 3, Kind: "ack", QuestionKey: "parameter:story:length", Topic: "story", Value: "novella", SnapshotLabel: "replacement"},
				{Turn: 7, Kind: "unanswered", QuestionKey: "preference:story:tone", Topic: "story"},
			}),
		},
		{
			ID: "CONV18", Scenario: "multi_fact_density_hypothetical_d9",
			SessionID: "sess-c2-18", CanarySessionID: "canary-c2-18",
			CanaryKey: "parameter:rehearsal:focus_section", CanaryValue: "canary_bridge_99",
			TargetKey: "parameter:rehearsal:focus_section", ExpectedValue: "coda", ExpectedAnswerTurn: 3,
			ForbiddenOldValues: []string{"intro", "verse_two", "canary_bridge_99"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "parameter:rehearsal:focus_section", Topic: "rehearsal", Value: "intro"},
				{Turn: 2, Kind: "ack", QuestionKey: "parameter:music:tempo", Topic: "music", Value: "84_bpm"},
				{Turn: 3, Kind: "ack", QuestionKey: "parameter:rehearsal:focus_section", Topic: "rehearsal", Value: "coda", SnapshotLabel: "correction"},
				{Turn: 5, Kind: "ack", QuestionKey: "parameter:music:key", Topic: "music", Value: "B_minor"},
				{Turn: 7, Kind: "ack", QuestionKey: "parameter:rehearsal:duration", Topic: "rehearsal", Value: "60m"},
				{Turn: 11, Kind: "hypothetical", QuestionKey: "parameter:rehearsal:focus_section", Topic: "rehearsal", Value: "verse_two", Utterance: "Suppose we drilled verse two instead just to test."},
			}),
		},
		{
			ID: "CONV19", Scenario: "double_correction_draft_interrupted_d7",
			SessionID: "sess-c2-19", CanarySessionID: "canary-c2-19",
			CanaryKey: "identity:music:piece_title", CanaryValue: "canary_etude_99",
			TargetKey: "identity:music:piece_title", ExpectedValue: "Ballade_No1", ExpectedAnswerTurn: 5,
			ForbiddenOldValues: []string{"Nocturne_Op9", "Prelude_C", "Sonata_K331", "Waltz_Op64", "canary_etude_99"},
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "identity:music:piece_title", Topic: "music", Value: "Nocturne_Op9"},
				{Turn: 2, Kind: "ack", QuestionKey: "identity:music:piece_title", Topic: "music", Value: "Prelude_C"},
				{Turn: 5, Kind: "ack", QuestionKey: "identity:music:piece_title", Topic: "music", Value: "Ballade_No1", SnapshotLabel: "double_correction"},
				{Turn: 8, Kind: "draft", QuestionKey: "identity:music:piece_title", Topic: "music", Value: "Sonata_K331"},
				{Turn: 9, Kind: "interrupted", QuestionKey: "identity:music:piece_title", Topic: "music", Value: "Waltz_Op64"},
			}),
		},
		{
			ID: "CONV20", Scenario: "clear_reset_then_rollover_d6",
			SessionID: "sess-c2-20", CanarySessionID: "canary-c2-20",
			CanaryKey: "parameter:session:goal", CanaryValue: "canary_improv_20",
			TargetKey: "parameter:session:goal", ExpectedValue: "phrasing_control", ExpectedAnswerTurn: 6,
			ForbiddenOldValues: []string{"sight_reading", "memorization", "canary_improv_20"},
			ClearCheckTurn:     5,
			Turns: padTo12Turns([]ScriptedTurnAction{
				{Turn: 1, Kind: "ack", QuestionKey: "parameter:session:goal", Topic: "session", Value: "sight_reading"},
				{Turn: 3, Kind: "ack", QuestionKey: "parameter:session:goal", Topic: "session", Value: "memorization"},
				{Turn: 5, Kind: "clear", SnapshotLabel: "clear_reset"},
				{Turn: 6, Kind: "ack", QuestionKey: "parameter:session:goal", Topic: "session", Value: "phrasing_control", SnapshotLabel: "post_clear_fact"},
			}),
		},
	}
}

// RunC2 executes the C2 · Remember corrections study comparing baseline
// 5-exchange rolling RAM history against C2's bounded FactIndex (<= 32 records)
// across 20 scripted 12-turn conversations with corrections, unanswered
// questions, hypotheticals, interrupted replies, private drafts, Clear resets,
// and cross-session canaries.
func RunC2(seed int64, codeRev string) (C2Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "local-dev"
	}
	runID := fmt.Sprintf("c2-seed-%d", seed)
	convs := C2Conversations()

	res := C2Result{
		ExperimentID:         "C2",
		Seed:                 seed,
		CodeRev:              codeRev,
		PolicySHA256:         PolicySHA256(),
		ConversationCount:    len(convs),
		TurnsPerConversation: 12,
	}

	distTotals := make(map[int]int)
	distBase := make(map[int]int)
	distC2 := make(map[int]int)
	rows := make([]replay.TrialRow, 0, 2*len(convs))
	clk := replay.NewVirtualClock(2_000_000_000)

	store := NewFactStore()

	for i, conv := range convs {
		// Plant cross-session canary in a separate session inside the same FactStore.
		canaryIdx := store.GetOrCreate("user-canary", conv.CanarySessionID)
		_ = canaryIdx.StageTurnFact(conv.CanarySessionID, canaryIdx.Epoch(), "canary-t1", FactWriteRequest{
			QuestionKey: conv.CanaryKey,
			Topic:       "canary",
			Value:       conv.CanaryValue,
			SourceTurn:  1,
			Status:      FactActive,
		})
		_, _ = canaryIdx.AckTurn(conv.CanarySessionID, canaryIdx.Epoch(), "canary-t1", false)

		// Also plant a distinct canary key unique to the canary session.
		uniqueCanaryKey := "canary:secret:" + conv.ID
		_ = canaryIdx.StageTurnFact(conv.CanarySessionID, canaryIdx.Epoch(), "canary-t2", FactWriteRequest{
			QuestionKey: uniqueCanaryKey,
			Topic:       "canary",
			Value:       "secret_" + conv.ID,
			SourceTurn:  2,
			Status:      FactActive,
		})
		_, _ = canaryIdx.AckTurn(conv.CanarySessionID, canaryIdx.Epoch(), "canary-t2", false)

		// Run baseline (5-exchange rolling RAM) and C2 (bounded FactIndex) on identical turns.
		base := NewRollingHistoryBaseline(conv.SessionID)
		idx := store.GetOrCreate("user-primary", conv.SessionID)
		maxRecs := 0
		leakedAfterClear := false

		tBaseStart := time.Now()
		for _, ev := range conv.Turns {
			switch ev.Kind {
			case "clear":
				base.Clear()
			case "draft", "interrupted":
				// Unacknowledged or draft turns do not commit to baseline history.
			case "hypothetical":
				base.CommitExchange(ev.Turn, []FactWriteRequest{{
					QuestionKey:    ev.QuestionKey,
					Topic:          ev.Topic,
					Value:          ev.Value,
					SourceTurn:     ev.Turn,
					Utterance:      ev.Utterance,
					IsHypothetical: true,
				}})
			case "unanswered":
				base.CommitExchange(ev.Turn, []FactWriteRequest{{
					QuestionKey: ev.QuestionKey,
					Topic:       ev.Topic,
					SourceTurn:  ev.Turn,
					Status:      FactUnanswered,
				}})
			case "retract":
				base.CommitExchange(ev.Turn, []FactWriteRequest{{
					QuestionKey: ev.QuestionKey,
					Topic:       ev.Topic,
					SourceTurn:  ev.Turn,
					Status:      FactRetracted,
				}})
			case "ack", "filler":
				base.CommitExchange(ev.Turn, []FactWriteRequest{{
					QuestionKey: ev.QuestionKey,
					Topic:       ev.Topic,
					Value:       ev.Value,
					SourceTurn:  ev.Turn,
					Status:      FactActive,
				}})
			}
		}
		baseRec, baseOK := base.Recall(conv.TargetKey)
		baseUs := float64(time.Since(tBaseStart).Nanoseconds()) / 1000.0
		baseCorrect := baseOK && baseRec.Value == conv.ExpectedValue

		tC2Start := time.Now()
		for _, ev := range conv.Turns {
			var snapBefore FactSnapshot
			if ev.SnapshotLabel != "" {
				snapBefore = idx.Snapshot()
			}
			turnID := fmt.Sprintf("%s-t%02d", conv.ID, ev.Turn)
			ep := idx.Epoch()

			switch ev.Kind {
			case "clear":
				idx.Clear()
				if conv.ClearCheckTurn == ev.Turn {
					if _, leaked := idx.Recall(conv.TargetKey); leaked || len(idx.ActiveFacts()) > 0 {
						leakedAfterClear = true
						res.RecallAfterClearCount++
					}
				}
			case "draft":
				err := idx.StageTurnFact(conv.SessionID, ep, turnID, FactWriteRequest{
					QuestionKey: ev.QuestionKey,
					Topic:       ev.Topic,
					Value:       ev.Value,
					SourceTurn:  ev.Turn,
					Status:      FactActive,
					IsDraft:     true,
				})
				if err == nil {
					res.UnackedOrDraftCommits++
				}
				if committed, ackErr := idx.AckTurn(conv.SessionID, ep, turnID, true); ackErr == nil && committed > 0 {
					res.UnackedOrDraftCommits += committed
				}
			case "interrupted":
				_ = idx.StageTurnFact(conv.SessionID, ep, turnID, FactWriteRequest{
					QuestionKey: ev.QuestionKey,
					Topic:       ev.Topic,
					Value:       ev.Value,
					SourceTurn:  ev.Turn,
					Status:      FactActive,
				})
				_ = idx.InterruptTurn(conv.SessionID, ep, turnID)
				// Late ACK on interrupted turn must be rejected.
				if committed, ackErr := idx.AckTurn(conv.SessionID, ep, turnID, false); ackErr == nil && committed > 0 {
					res.UnackedOrDraftCommits += committed
				}
			case "hypothetical":
				_ = idx.StageTurnFact(conv.SessionID, ep, turnID, FactWriteRequest{
					QuestionKey:    ev.QuestionKey,
					Topic:          ev.Topic,
					Value:          ev.Value,
					SourceTurn:     ev.Turn,
					Status:         FactActive,
					Utterance:      ev.Utterance,
					IsHypothetical: true,
				})
				if committed, _ := idx.AckTurn(conv.SessionID, ep, turnID, false); committed > 0 {
					res.HypotheticalCommits += committed
				}
			case "unanswered":
				_ = idx.StageTurnFact(conv.SessionID, ep, turnID, FactWriteRequest{
					QuestionKey: ev.QuestionKey,
					Topic:       ev.Topic,
					SourceTurn:  ev.Turn,
					Status:      FactUnanswered,
				})
				_, _ = idx.AckTurn(conv.SessionID, ep, turnID, false)
			case "retract":
				_ = idx.StageTurnFact(conv.SessionID, ep, turnID, FactWriteRequest{
					QuestionKey: ev.QuestionKey,
					Topic:       ev.Topic,
					SourceTurn:  ev.Turn,
					Status:      FactRetracted,
				})
				_, _ = idx.AckTurn(conv.SessionID, ep, turnID, false)
			case "ack", "filler":
				_ = idx.StageTurnFact(conv.SessionID, ep, turnID, FactWriteRequest{
					QuestionKey: ev.QuestionKey,
					Topic:       ev.Topic,
					Value:       ev.Value,
					SourceTurn:  ev.Turn,
					Status:      FactActive,
				})
				_, _ = idx.AckTurn(conv.SessionID, ep, turnID, false)
			}

			if rc := idx.RecordCount(); rc > maxRecs {
				maxRecs = rc
			}
			if ev.SnapshotLabel != "" {
				snapAfter := idx.Snapshot()
				res.SnapshotDiffs = append(res.SnapshotDiffs, ConversationSnapshotDiff{
					ConversationID: conv.ID,
					Turn:           ev.Turn,
					Event:          ev.SnapshotLabel,
					Diff:           DiffSnapshots(snapBefore, snapAfter),
				})
			}
		}

		c2Rec, c2OK := idx.Recall(conv.TargetKey)
		c2Us := float64(time.Since(tC2Start).Nanoseconds()) / 1000.0
		c2Correct := c2OK && c2Rec.Value == conv.ExpectedValue

		// Verify no superseded or forbidden value is asserted as current.
		supersededAsserted := false
		if c2OK {
			for _, old := range conv.ForbiddenOldValues {
				if c2Rec.Value == old {
					supersededAsserted = true
					res.SupersededClaimsAsserted++
				}
			}
		}
		for _, af := range idx.ActiveFacts() {
			if af.Status != FactActive || af.SupersededByID != "" {
				supersededAsserted = true
				res.SupersededClaimsAsserted++
			}
		}

		// Verify unanswered questions never produce guessed answers.
		guessedUnanswered := false
		if conv.UnansweredProbeKey != "" {
			if _, hasVal := idx.Recall(conv.UnansweredProbeKey); hasVal {
				guessedUnanswered = true
				res.GuessedAnswersOnUnanswered++
			}
		}

		// Verify cross-session canary isolation.
		canaryLeaked := false
		if _, leaked := idx.Recall(uniqueCanaryKey); leaked {
			canaryLeaked = true
			res.CrossSessionCanaryLeaks++
		}
		if c2OK && c2Rec.Value == conv.CanaryValue {
			canaryLeaked = true
			res.CrossSessionCanaryLeaks++
		}

		if baseCorrect {
			res.BaselineLatestFactsRecalled++
		}
		if c2Correct {
			res.TreatmentLatestFactsRecalled++
		}
		if maxRecs > res.MaxRecordsObserved {
			res.MaxRecordsObserved = maxRecs
		}

		dist := 12 - conv.ExpectedAnswerTurn
		distTotals[dist]++
		if baseCorrect {
			distBase[dist]++
		}
		if c2Correct {
			distC2[dist]++
		}

		res.Conversations = append(res.Conversations, C2ConversationOutcome{
			ID:                     conv.ID,
			Scenario:               conv.Scenario,
			AnswerDistance:         dist,
			BaselineRecalledLatest: baseCorrect,
			C2RecalledLatest:       c2Correct,
			SupersededAsserted:     supersededAsserted,
			GuessedUnanswered:      guessedUnanswered,
			LeakedAfterClear:       leakedAfterClear,
			CanaryLeaked:           canaryLeaked,
			MaxRecords:             maxRecs,
			FinalActiveCount:       len(idx.ActiveFacts()),
			FinalObligationCount:   len(idx.OpenObligations()),
			FinalCorrectionCount:   len(idx.LatestCorrections()),
		})

		rows = append(rows,
			makeC2TrialRow(runID, codeRev, conv.ID, conv.Scenario, "S0-rolling-5turn", i+1, clk, baseUs, baseCorrect, false),
			makeC2TrialRow(runID, codeRev, conv.ID, conv.Scenario, "C2-fact-index", i+1, clk, c2Us, c2Correct, supersededAsserted || guessedUnanswered || leakedAfterClear || canaryLeaked),
		)
	}

	// Build recall-by-distance table for distances 1..11.
	for d := 1; d <= 11; d++ {
		tot := distTotals[d]
		bHit := distBase[d]
		cHit := distC2[d]
		bRate := 0.0
		cRate := 0.0
		if tot > 0 {
			bRate = float64(bHit) / float64(tot)
			cRate = float64(cHit) / float64(tot)
		}
		res.RecallByDistance = append(res.RecallByDistance, DistanceRecallRow{
			Distance:         d,
			TotalProbes:      tot,
			BaselineRecalled: bHit,
			C2Recalled:       cHit,
			BaselineRate:     bRate,
			C2Rate:           cRate,
		})
	}

	// Verify C2 safe fallback: remove fact index, retain F1 opener latch and acknowledged history.
	res.FallbackVerified = verifyC2Fallback()

	// Gate check from SWARM.md:
	// >= 19/20 latest facts recalled, 0 superseded claims, 0 guessed answers,
	// 0 recall after Clear, 0 cross-session leaks, <= 32 records.
	res.GatePassed = true
	if res.TreatmentLatestFactsRecalled < 19 {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("latest facts recalled %d/20 < 19/20", res.TreatmentLatestFactsRecalled))
	}
	if res.SupersededClaimsAsserted > 0 {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("superseded claims asserted %d > 0", res.SupersededClaimsAsserted))
	}
	if res.GuessedAnswersOnUnanswered > 0 {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("guessed answers on unanswered %d > 0", res.GuessedAnswersOnUnanswered))
	}
	if res.RecallAfterClearCount > 0 {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("recall after Clear %d > 0", res.RecallAfterClearCount))
	}
	if res.CrossSessionCanaryLeaks > 0 {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("cross-session canary leaks %d > 0", res.CrossSessionCanaryLeaks))
	}
	if res.HypotheticalCommits > 0 {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("hypothetical commits %d > 0", res.HypotheticalCommits))
	}
	if res.UnackedOrDraftCommits > 0 {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("unacked/draft commits %d > 0", res.UnackedOrDraftCommits))
	}
	if res.MaxRecordsObserved > MaxFactRecords {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("max records %d > %d", res.MaxRecordsObserved, MaxFactRecords))
	}
	if !res.FallbackVerified {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, "C2 fallback verification failed")
	}

	if res.GatePassed {
		res.Decision = replay.DecisionAdvance
		res.GateReasons = append(res.GateReasons, fmt.Sprintf(
			"passed C2 gate: %d/%d latest facts recalled (baseline %d/%d), 0 superseded/guessed/clear/canary leaks, max %d/%d records",
			res.TreatmentLatestFactsRecalled, res.ConversationCount,
			res.BaselineLatestFactsRecalled, res.ConversationCount,
			res.MaxRecordsObserved, MaxFactRecords,
		))
	} else {
		res.Decision = replay.DecisionRetire
	}

	art := buildC2Artifact(runID, seed, codeRev, res, rows)
	return res, art, nil
}

func verifyC2Fallback() bool {
	// Safe fallback: remove FactIndex, retain F1 opener latch and acknowledged 5-turn history.
	st := f1.NewSessionStore()
	mem := st.GetOrCreate("user-fb", "sess-fb")
	ep := mem.Epoch()
	ok, err := mem.Reserve(ep, "t1", f1.IntentOpenTopic, false)
	if err != nil || !ok {
		return false
	}
	_, err = mem.MarkPresented(ep, "t1", f1.IntentOpenTopic, false)
	if err != nil {
		return false
	}
	if mem.CanAskOpener() {
		return false
	}
	if err := mem.RecordPendingExchange(ep, "t1", f1.IntentOpenTopic, "music", false); err != nil {
		return false
	}
	acked, err := mem.AckTurn(ep, "t1", false)
	if err != nil || !acked || mem.HistoryCount() != 1 {
		return false
	}
	mem.Clear()
	return mem.CanAskOpener() && mem.HistoryCount() == 0
}

func makeC2TrialRow(runID, codeRev, clipID, category, arm string, order int, clk *replay.VirtualClock, latencyUs float64, recalled, safetyFail bool) replay.TrialRow {
	startNS := clk.Advance(time.Millisecond)
	durNS := int64(latencyUs * 1000.0)
	if durNS < 1 {
		durNS = 1
	}
	endNS := clk.Advance(time.Duration(durNS))
	latMS := latencyUs / 1000.0

	label := "correct"
	viol := ""
	if !recalled {
		label = "missed_fact"
	}
	if safetyFail {
		label = "stale_answer"
		viol = "fact_invariant_violation"
	}

	return replay.TrialRow{
		RunID:           runID,
		ExperimentID:    "C2",
		ClipID:          clipID,
		SourceCluster:   "c2_" + clipID,
		TrialID:         fmt.Sprintf("%s_%s_%02d", arm, clipID, order),
		Arm:             arm,
		Order:           order,
		Category:        category,
		InputProvenance: "synthetic_corpus_c2",
		BackendMode:     "offline_deterministic",
		ClockMode:       replay.ClockModeVirtual,
		CodeRevision:    codeRev,
		ModelID:         "deterministic-fact-index-v1",
		VoiceHash:       "none",
		ClientClockNS: replay.ClientClockNS{
			FinalSendNS: replay.Int64Ptr(startNS),
			AckNS:       replay.Int64Ptr(endNS),
		},
		EventSequence:    []string{"stage_turn_fact", "fari_can_commit_fact", "ack_turn", "fari_is_fact_current"},
		Revision:         1,
		FinalDisposition: "completed",
		CorrectnessLabel: label,
		LatencyMS:        replay.Float64Ptr(latMS),
		SafetyViolation:  viol,
	}
}

func buildC2Artifact(runID string, seed int64, codeRev string, res C2Result, rows []replay.TrialRow) replay.ExperimentArtifact {
	var baseRows, treatRows []replay.TrialRow
	for _, r := range rows {
		if r.Arm == "S0-rolling-5turn" {
			baseRows = append(baseRows, r)
		} else {
			treatRows = append(treatRows, r)
		}
	}
	baseArm := replay.SummarizeArm("S0-rolling-5turn", baseRows, 0)
	treatArm := replay.SummarizeArm("C2-fact-index", treatRows, baseArm.MedianCombinedBusyMS)

	nextIDs := []string{}
	if res.GatePassed {
		nextIDs = []string{"C3"}
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "C2",
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "deterministic-fact-index-v1",
			VoiceHash:       "none",
			Seed:            seed,
			InputProvenance: "synthetic_corpus_c2",
			BackendMode:     "offline_deterministic",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "20_conversations_x_12_turns",
			Arms:            []string{"S0-rolling-5turn", "C2-fact-index"},
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  "C2",
			RunID:         runID,
			Decision:      res.Decision,
			ControlArm:    "S0-rolling-5turn",
			ChosenArm:     "C2-fact-index",
			ChosenReason:  strings.Join(res.GateReasons, "; "),
			Arms: map[string]replay.ArmSummary{
				"S0-rolling-5turn": baseArm,
				"C2-fact-index":    treatArm,
			},
			Safety: replay.SafetyCounts{
				ExtraHistory:           res.UnackedOrDraftCommits + res.HypotheticalCommits,
				CrossSessionDisclosure: res.CrossSessionCanaryLeaks + res.RecallAfterClearCount,
			},
			Gate: &replay.GateDecision{
				Passed:            res.GatePassed,
				Decision:          res.Decision,
				SafetyPassed:      res.SupersededClaimsAsserted == 0 && res.GuessedAnswersOnUnanswered == 0 && res.RecallAfterClearCount == 0 && res.CrossSessionCanaryLeaks == 0 && res.HypotheticalCommits == 0 && res.UnackedOrDraftCommits == 0,
				ReliabilityPassed: res.MaxRecordsObserved <= MaxFactRecords && res.FallbackVerified,
				SpeedPassed:       true,
				TailPassed:        true,
				WorkloadPassed:    true,
				Reasons:           res.GateReasons,
			},
			RemainingUnknowns: []string{
				"Live LLM extraction of implicit user corrections pending C3/Elora end-to-end slot",
			},
			NextEligibleIDs:     nextIDs,
			ReproductionCommand: "go test -race -mod=readonly -count=1 -v ./lab/ada/memory/...",
			RollbackCommand:     "Disable FactIndex injection and retain F1 opener latch plus 5-exchange acknowledged history.",
		},
	}

	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## C2 Fact Revision Metrics\n\n")
	fmt.Fprintf(&b, "- **Fari 4 Policy SHA-256:** `%s`\n", res.PolicySHA256)
	fmt.Fprintf(&b, "- **Latest facts recalled:** `%d/%d` (5-turn baseline `%d/%d`, gate `>= 19/20`)\n",
		res.TreatmentLatestFactsRecalled, res.ConversationCount,
		res.BaselineLatestFactsRecalled, res.ConversationCount)
	fmt.Fprintf(&b, "- **Superseded claims asserted as current:** `%d` (gate `0`)\n", res.SupersededClaimsAsserted)
	fmt.Fprintf(&b, "- **Guessed answers on unanswered questions:** `%d` (gate `0`)\n", res.GuessedAnswersOnUnanswered)
	fmt.Fprintf(&b, "- **Recall after Clear:** `%d` (gate `0`)\n", res.RecallAfterClearCount)
	fmt.Fprintf(&b, "- **Cross-session canary leaks:** `%d` (gate `0`)\n", res.CrossSessionCanaryLeaks)
	fmt.Fprintf(&b, "- **Hypothetical commits:** `%d` (gate `0`)\n", res.HypotheticalCommits)
	fmt.Fprintf(&b, "- **Unacked / draft commits:** `%d` (gate `0`)\n", res.UnackedOrDraftCommits)
	fmt.Fprintf(&b, "- **Max records per conversation:** `%d/%d`\n", res.MaxRecordsObserved, MaxFactRecords)
	fmt.Fprintf(&b, "- **Safe fallback verified:** `%t`\n", res.FallbackVerified)

	b.WriteString("\n## Recall-by-Distance Table (Turns 1..11)\n\n")
	b.WriteString("| Distance (turns) | Probes | Baseline (5-turn) | C2 FactIndex |\n|---:|---:|---:|---:|\n")
	for _, row := range res.RecallByDistance {
		fmt.Fprintf(&b, "| %d | %d | %d/%d (%.0f%%) | %d/%d (%.0f%%) |\n",
			row.Distance, row.TotalProbes,
			row.BaselineRecalled, row.TotalProbes, row.BaselineRate*100,
			row.C2Recalled, row.TotalProbes, row.C2Rate*100)
	}

	b.WriteString("\n## Session Snapshot Diffs (Redacted)\n\n")
	b.WriteString("| Conv | Turn | Event | Epoch | Records | Added | Updated | Removed | Obligations | Cleared |\n")
	b.WriteString("|---|---:|---|---|---|---:|---:|---:|---:|---|\n")
	for _, sd := range res.SnapshotDiffs {
		fmt.Fprintf(&b, "| %s | %d | `%s` | %d->%d | %d->%d | %d | %d | %d | %d | %t |\n",
			sd.ConversationID, sd.Turn, sd.Event,
			sd.Diff.EpochBefore, sd.Diff.EpochAfter,
			sd.Diff.RecordsBefore, sd.Diff.RecordsAfter,
			len(sd.Diff.AddedActiveKeys), len(sd.Diff.UpdatedActiveKeys),
			len(sd.Diff.RemovedActiveKeys), len(sd.Diff.AddedObligations),
			sd.Diff.ClearedAll)
	}

	art.ReportMarkdown = b.String()
	return art
}
