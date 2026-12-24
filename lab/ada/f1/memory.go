// Package f1 implements "F1 · Ask the opener once" from lab/ada/SWARM.md:
// bounded RAM-only Memoria session tracking, deterministic English intent matching,
// streaming output guarding ahead of delta display and clause splitting, compact
// provider context summaries, and a controlled offline evaluation suite.
package f1

import (
	"errors"
	"sort"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/ada/f1/internal/f1policy"
)

//go:generate sh -c "faric go -package f1policy policy.fari > internal/f1policy/policy_gen.go"

const (
	// IntentOpenTopic is the canonical key for the unsolicited open-topic invitation.
	IntentOpenTopic = "open_topic"

	// MaxOtherIntents caps non-pinned intent keys stored per session in RAM LRU.
	MaxOtherIntents = 32

	// MaxAcknowledgedHistory mirrors the local Elora RAM window of five acknowledged exchanges.
	MaxAcknowledgedHistory = 5
)

// IntentStatus describes the lifecycle state of a tracked question intent in an epoch.
type IntentStatus string

const (
	StatusUnasked    IntentStatus = "unasked"
	StatusReserved   IntentStatus = "reserved"
	StatusPresented  IntentStatus = "presented"
	StatusAnswered   IntentStatus = "answered"
	StatusUnanswered IntentStatus = "unanswered"
	StatusSuppressed IntentStatus = "suppressed"
)

var (
	ErrDraftMutationForbidden = errors.New("f1: private draft cannot reserve or mutate session memory")
	ErrStaleEpoch             = errors.New("f1: stale conversation epoch")
	ErrStoppedTurn            = errors.New("f1: turn was stopped before playback acknowledgement")
	ErrUnknownPendingTurn     = errors.New("f1: no pending exchange for turn")
	ErrEmptyIntent            = errors.New("f1: canonical intent key is required")
)

// IntentRecord is a bounded RAM-only record for one canonical question intent.
// No raw transcripts are stored here.
type IntentRecord struct {
	Intent            string
	Epoch             uint64
	AskedTurnID       string
	Status            IntentStatus
	AnswerTurnID      string
	CorrectionPointer string
	Pinned            bool
	UpdatedSeq        uint64
}

// PendingExchange holds a completed generation awaiting normal playback ACK.
type PendingExchange struct {
	Epoch  uint64
	TurnID string
	Intent string
	Topic  string
}

// ExchangeRef is a compact RAM-only reference to an acknowledged exchange.
type ExchangeRef struct {
	Epoch  uint64
	TurnID string
	Intent string
	Topic  string
}

// SessionLatch separates reserved vs presented state within a conversation epoch
// and tracks lost-receipt resend state.
type SessionLatch struct {
	Epoch           uint64
	ReservedTurnID  string
	ReservedIntent  string
	PresentedTurnID string
	PresentedIntent string
	PendingReceipt  bool
	Suppressed      bool
}

// MemorySnapshot is an immutable point-in-time view used by private drafts
// and provider context formatting without mutating session state.
type MemorySnapshot struct {
	UserID            string
	SessionID         string
	Epoch             uint64
	StateVersion      uint64
	ModelID           string
	OpenTopicEligible bool
	PinnedOpenTopic   *IntentRecord
	OtherIntents      []IntentRecord
	HistoryCount      int
	Latch             SessionLatch
}

// SessionMemory is the bounded, RAM-only Memoria record for one isolated (user, session).
type SessionMemory struct {
	mu               sync.RWMutex
	userID           string
	sessionID        string
	epoch            uint64
	stateVersion     uint64
	seq              uint64
	modelID          string
	pinned           *IntentRecord
	others           map[string]*IntentRecord
	lruOrder         []string
	latch            SessionLatch
	pendingExchanges map[string]PendingExchange
	ackedTurns       map[string]bool
	stoppedTurns     map[string]bool
	history          []ExchangeRef
}

// SessionStore isolates RAM-only SessionMemory records by (userID, sessionID).
type SessionStore struct {
	mu       sync.RWMutex
	sessions map[sessionKey]*SessionMemory
}

type sessionKey struct {
	userID    string
	sessionID string
}

// NewSessionStore constructs an empty RAM-only session store.
func NewSessionStore() *SessionStore {
	return &SessionStore{
		sessions: make(map[sessionKey]*SessionMemory),
	}
}

// GetOrCreate returns the isolated SessionMemory for (userID, sessionID).
func (st *SessionStore) GetOrCreate(userID, sessionID string) *SessionMemory {
	k := sessionKey{userID: userID, sessionID: sessionID}
	st.mu.RLock()
	if s, ok := st.sessions[k]; ok {
		st.mu.RUnlock()
		return s
	}
	st.mu.RUnlock()

	st.mu.Lock()
	defer st.mu.Unlock()
	if s, ok := st.sessions[k]; ok {
		return s
	}
	s := newSessionMemory(userID, sessionID)
	st.sessions[k] = s
	return s
}

// Clear resets the session into a fresh conversation epoch, discarding both latches.
func (st *SessionStore) Clear(userID, sessionID string) uint64 {
	s := st.GetOrCreate(userID, sessionID)
	return s.Clear()
}

// Expire removes the session completely from RAM.
func (st *SessionStore) Expire(userID, sessionID string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	delete(st.sessions, sessionKey{userID: userID, sessionID: sessionID})
}

func newSessionMemory(userID, sessionID string) *SessionMemory {
	return &SessionMemory{
		userID:           userID,
		sessionID:        sessionID,
		epoch:            1,
		stateVersion:     1,
		others:           make(map[string]*IntentRecord),
		latch:            SessionLatch{Epoch: 1},
		pendingExchanges: make(map[string]PendingExchange),
		ackedTurns:       make(map[string]bool),
		stoppedTurns:     make(map[string]bool),
	}
}

func (s *SessionMemory) Epoch() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.epoch
}

func (s *SessionMemory) StateVersion() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stateVersion
}

func (s *SessionMemory) OtherIntentCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.others)
}

func (s *SessionMemory) HistoryCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.history)
}

func (s *SessionMemory) ModelID() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.modelID
}

// SetModel updates the active model identifier without resetting epoch or opener latches.
func (s *SessionMemory) SetModel(modelID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.modelID != modelID {
		s.modelID = modelID
		s.stateVersion++
	}
}

// CanAskOpener evaluates opener eligibility via the compiled Fari 4 refrain.
func (s *SessionMemory) CanAskOpener() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.canAskOpenerLocked()
}

func (s *SessionMemory) canAskOpenerLocked() bool {
	asked := false
	reserved := false
	presented := false
	suppressed := s.latch.Suppressed
	if s.pinned != nil && s.pinned.Epoch == s.epoch {
		switch s.pinned.Status {
		case StatusReserved:
			reserved = true
		case StatusPresented:
			presented = true
			asked = true
		case StatusAnswered, StatusUnanswered:
			asked = true
		case StatusSuppressed:
			suppressed = true
		}
	}
	if s.latch.Epoch == s.epoch && s.latch.ReservedIntent == IntentOpenTopic && s.latch.ReservedTurnID != "" {
		reserved = true
	}
	sessionLatched := s.latch.Epoch == s.epoch && s.latch.PresentedIntent == IntentOpenTopic && s.latch.PresentedTurnID != ""
	ok, err := f1policy.OpenerEligible(s.epoch > 0, asked, reserved, presented, suppressed, sessionLatched)
	return err == nil && ok
}

// Snapshot returns an immutable copy of session state for private drafts and provider summaries.
func (s *SessionMemory) Snapshot() MemorySnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	snap := MemorySnapshot{
		UserID:            s.userID,
		SessionID:         s.sessionID,
		Epoch:             s.epoch,
		StateVersion:      s.stateVersion,
		ModelID:           s.modelID,
		OpenTopicEligible: s.canAskOpenerLocked(),
		HistoryCount:      len(s.history),
		Latch:             s.latch,
	}
	if s.pinned != nil {
		cp := *s.pinned
		snap.PinnedOpenTopic = &cp
	}
	if len(s.others) > 0 {
		snap.OtherIntents = make([]IntentRecord, 0, len(s.others))
		for _, rec := range s.others {
			snap.OtherIntents = append(snap.OtherIntents, *rec)
		}
		sort.Slice(snap.OtherIntents, func(i, j int) bool {
			return snap.OtherIntents[i].UpdatedSeq < snap.OtherIntents[j].UpdatedSeq
		})
	}
	return snap
}

// IsDraftSnapshotValid checks whether a speculative preview snapshot is still fresh.
func (s *SessionMemory) IsDraftSnapshotValid(snap MemorySnapshot) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return snap.Epoch == s.epoch && snap.StateVersion == s.stateVersion
}

// GetIntent returns a copy of the tracked record for intent if present.
func (s *SessionMemory) GetIntent(intent string) (IntentRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if intent == IntentOpenTopic {
		if s.pinned == nil {
			return IntentRecord{}, false
		}
		return *s.pinned, true
	}
	rec, ok := s.others[intent]
	if !ok {
		return IntentRecord{}, false
	}
	return *rec, true
}

// Reserve atomically reserves an opener intent for a final turn.
// Private drafts are rejected with ErrDraftMutationForbidden without mutating state.
func (s *SessionMemory) Reserve(epoch uint64, turnID, intent string, isDraft bool) (bool, error) {
	if intent == "" {
		return false, ErrEmptyIntent
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if isDraft {
		return false, ErrDraftMutationForbidden
	}
	if epoch != s.epoch {
		return false, ErrStaleEpoch
	}

	alreadyPresented := s.isPresentedLocked(intent)
	alreadySuppressed := s.isSuppressedLocked(intent)
	alreadyReservedOther := s.isReservedOtherTurnLocked(intent, turnID)

	outcome, err := f1policy.DecideLatch(false, false, true, alreadyPresented, alreadySuppressed, alreadyReservedOther, false, false)
	if err != nil {
		return false, err
	}
	if outcome != f1policy.LatchOutcomeMarkReserved {
		return false, nil
	}

	// Idempotent if same turn already holds the reservation.
	if intent == IntentOpenTopic && s.latch.ReservedTurnID == turnID && s.latch.ReservedIntent == intent {
		return true, nil
	}

	s.seq++
	rec := &IntentRecord{
		Intent:      intent,
		Epoch:       s.epoch,
		AskedTurnID: turnID,
		Status:      StatusReserved,
		Pinned:      intent == IntentOpenTopic,
		UpdatedSeq:  s.seq,
	}
	s.putRecordLocked(rec)
	if intent == IntentOpenTopic {
		s.latch.Epoch = s.epoch
		s.latch.ReservedTurnID = turnID
		s.latch.ReservedIntent = intent
	}
	s.stateVersion++
	return true, nil
}

// LatchLocalPresented records local first visible/audible presentation and flags
// PendingReceipt so the client can idempotently resend if the relay receipt is lost.
func (s *SessionMemory) LatchLocalPresented(epoch uint64, turnID, intent string) error {
	if intent == "" {
		return ErrEmptyIntent
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch != s.epoch {
		return ErrStaleEpoch
	}
	if intent == IntentOpenTopic {
		s.latch.Epoch = s.epoch
		if s.latch.PresentedTurnID == "" {
			s.latch.PresentedTurnID = turnID
			s.latch.PresentedIntent = intent
			s.latch.PendingReceipt = true
			s.stateVersion++
		}
	}
	return nil
}

// PendingPresentationResend returns latched presentation details when a receipt was lost.
func (s *SessionMemory) PendingPresentationResend() (epoch uint64, turnID, intent string, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.latch.Epoch == s.epoch && s.latch.PendingReceipt && s.latch.PresentedTurnID != "" {
		return s.latch.Epoch, s.latch.PresentedTurnID, s.latch.PresentedIntent, true
	}
	return 0, "", "", false
}

// MarkPresented idempotently records that the opener was visibly emitted or played.
func (s *SessionMemory) MarkPresented(epoch uint64, turnID, intent string, isDraft bool) (bool, error) {
	if intent == "" {
		return false, ErrEmptyIntent
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	alreadyPresented := s.isServerPresentedLocked(intent)
	mut, err := f1policy.RecordPresented(isDraft, epoch == s.epoch, alreadyPresented)
	if err != nil {
		return false, err
	}
	switch mut {
	case f1policy.MemoryMutationDenyDraft:
		return false, ErrDraftMutationForbidden
	case f1policy.MemoryMutationDenyStaleEpoch:
		return false, ErrStaleEpoch
	case f1policy.MemoryMutationIdempotentNoop:
		// Clear pending resend flag once server confirms receipt.
		if intent == IntentOpenTopic && s.latch.PendingReceipt {
			s.latch.PendingReceipt = false
		}
		return false, nil
	case f1policy.MemoryMutationApply:
		s.seq++
		rec := s.getRecordLocked(intent)
		if rec == nil {
			rec = &IntentRecord{
				Intent:      intent,
				Epoch:       s.epoch,
				AskedTurnID: turnID,
				Pinned:      intent == IntentOpenTopic,
			}
		}
		if rec.AskedTurnID == "" {
			rec.AskedTurnID = turnID
		}
		rec.Status = StatusPresented
		rec.UpdatedSeq = s.seq
		s.putRecordLocked(rec)
		if intent == IntentOpenTopic {
			s.latch.Epoch = s.epoch
			s.latch.PresentedTurnID = turnID
			s.latch.PresentedIntent = intent
			s.latch.PendingReceipt = false
		}
		s.stateVersion++
		return true, nil
	default:
		return false, nil
	}
}

// DiscardUnseenReservation discards a reservation ONLY when stop/error occurred
// before first presentation. If already presented, keeps the presentation latch
// while still stopping pending history commit for the interrupted turn.
func (s *SessionMemory) DiscardUnseenReservation(epoch uint64, turnID, intent string) (bool, error) {
	if intent == "" {
		return false, ErrEmptyIntent
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch != s.epoch {
		return false, ErrStaleEpoch
	}

	// Stop fences this turn from ever committing a late ACK.
	s.stoppedTurns[turnID] = true
	delete(s.pendingExchanges, turnID)

	alreadyPresented := s.isPresentedLocked(intent)
	outcome, err := f1policy.DecideLatch(false, false, true, alreadyPresented, s.isSuppressedLocked(intent), false, true, false)
	if err != nil {
		return false, err
	}
	if outcome != f1policy.LatchOutcomeDiscardReservation {
		return false, nil
	}

	rec := s.getRecordLocked(intent)
	if rec != nil && rec.Status == StatusReserved && rec.AskedTurnID == turnID {
		s.seq++
		rec.Status = StatusUnasked
		rec.AskedTurnID = ""
		rec.UpdatedSeq = s.seq
	}
	if intent == IntentOpenTopic && s.latch.ReservedTurnID == turnID {
		s.latch.ReservedTurnID = ""
		s.latch.ReservedIntent = ""
	}
	s.stateVersion++
	return true, nil
}

// SuppressOnAmbiguousDelivery fails closed when delivery state is ambiguous,
// preventing any further invitations in this epoch.
func (s *SessionMemory) SuppressOnAmbiguousDelivery(epoch uint64, intent string) error {
	if intent == "" {
		return ErrEmptyIntent
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch != s.epoch {
		return ErrStaleEpoch
	}
	outcome, err := f1policy.DecideLatch(false, false, true, s.isPresentedLocked(intent), s.isSuppressedLocked(intent), false, false, true)
	if err != nil {
		return err
	}
	if outcome != f1policy.LatchOutcomeMarkSuppressed {
		return nil
	}
	s.seq++
	rec := s.getRecordLocked(intent)
	if rec == nil {
		rec = &IntentRecord{
			Intent: intent,
			Epoch:  s.epoch,
			Pinned: intent == IntentOpenTopic,
		}
	}
	rec.Status = StatusSuppressed
	rec.UpdatedSeq = s.seq
	s.putRecordLocked(rec)
	if intent == IntentOpenTopic {
		s.latch.Epoch = s.epoch
		s.latch.Suppressed = true
	}
	s.stateVersion++
	return nil
}

// RecordPendingExchange registers a finished response awaiting normal playback ACK.
func (s *SessionMemory) RecordPendingExchange(epoch uint64, turnID, intent, topic string, isDraft bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if isDraft {
		return ErrDraftMutationForbidden
	}
	if epoch != s.epoch {
		return ErrStaleEpoch
	}
	if s.stoppedTurns[turnID] {
		return ErrStoppedTurn
	}
	s.pendingExchanges[turnID] = PendingExchange{
		Epoch:  epoch,
		TurnID: turnID,
		Intent: intent,
		Topic:  topic,
	}
	return nil
}

// AckTurn commits a pending exchange once on normal playback ACK.
// Duplicate ACKs are idempotent no-ops; stopped or stale turns are rejected.
func (s *SessionMemory) AckTurn(epoch uint64, turnID string, isDraft bool) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, validPending := s.pendingExchanges[turnID]
	stopped := s.stoppedTurns[turnID]
	alreadyCommitted := s.ackedTurns[turnID]

	mut, err := f1policy.CommitAck(isDraft, epoch == s.epoch, validPending, stopped, alreadyCommitted)
	if err != nil {
		return false, err
	}
	switch mut {
	case f1policy.MemoryMutationDenyDraft:
		return false, ErrDraftMutationForbidden
	case f1policy.MemoryMutationDenyStaleEpoch:
		if epoch != s.epoch {
			return false, ErrStaleEpoch
		}
		if stopped {
			return false, ErrStoppedTurn
		}
		return false, ErrUnknownPendingTurn
	case f1policy.MemoryMutationIdempotentNoop:
		return false, nil
	case f1policy.MemoryMutationApply:
		pending := s.pendingExchanges[turnID]
		delete(s.pendingExchanges, turnID)
		s.ackedTurns[turnID] = true
		s.history = append(s.history, ExchangeRef{
			Epoch:  pending.Epoch,
			TurnID: pending.TurnID,
			Intent: pending.Intent,
			Topic:  pending.Topic,
		})
		if len(s.history) > MaxAcknowledgedHistory {
			s.history = s.history[len(s.history)-MaxAcknowledgedHistory:]
		}
		s.stateVersion++
		return true, nil
	default:
		return false, nil
	}
}

// LinkAnswer links a subsequent acknowledged user answer to an outstanding intent.
// Unrelated or ambiguous replies (confident == false) mark the intent unanswered.
// Corrections supersede earlier answer pointers while keeping the pointer lineage.
func (s *SessionMemory) LinkAnswer(epoch uint64, intent, answerTurnID string, confident bool, isCorrection bool) error {
	if intent == "" {
		return ErrEmptyIntent
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch != s.epoch {
		return ErrStaleEpoch
	}
	rec := s.getRecordLocked(intent)
	if rec == nil {
		rec = &IntentRecord{
			Intent: intent,
			Epoch:  s.epoch,
			Pinned: intent == IntentOpenTopic,
		}
	}
	s.seq++
	if confident {
		if rec.AnswerTurnID != "" && (isCorrection || rec.AnswerTurnID != answerTurnID) {
			rec.CorrectionPointer = rec.AnswerTurnID
		}
		rec.AnswerTurnID = answerTurnID
		rec.Status = StatusAnswered
	} else {
		rec.Status = StatusUnanswered
	}
	rec.UpdatedSeq = s.seq
	s.putRecordLocked(rec)
	s.stateVersion++
	return nil
}

// RecordOtherIntent records a non-open_topic canonical intent in the bounded 32-key LRU.
// Pinned open_topic is never evicted.
func (s *SessionMemory) RecordOtherIntent(epoch uint64, turnID, intent string, status IntentStatus) error {
	if intent == "" {
		return ErrEmptyIntent
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if epoch != s.epoch {
		return ErrStaleEpoch
	}
	s.seq++
	rec := &IntentRecord{
		Intent:      intent,
		Epoch:       s.epoch,
		AskedTurnID: turnID,
		Status:      status,
		Pinned:      intent == IntentOpenTopic,
		UpdatedSeq:  s.seq,
	}
	s.putRecordLocked(rec)
	s.stateVersion++
	return nil
}

// Clear advances to a fresh conversation epoch and discards both latches and RAM records.
func (s *SessionMemory) Clear() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _ = f1policy.DecideLatch(true, false, true, false, false, false, false, false)
	s.epoch++
	s.stateVersion++
	s.pinned = nil
	s.others = make(map[string]*IntentRecord)
	s.lruOrder = nil
	s.latch = SessionLatch{Epoch: s.epoch}
	s.pendingExchanges = make(map[string]PendingExchange)
	s.ackedTurns = make(map[string]bool)
	s.stoppedTurns = make(map[string]bool)
	s.history = nil
	return s.epoch
}

func (s *SessionMemory) getRecordLocked(intent string) *IntentRecord {
	if intent == IntentOpenTopic {
		return s.pinned
	}
	return s.others[intent]
}

func (s *SessionMemory) putRecordLocked(rec *IntentRecord) {
	if rec.Intent == IntentOpenTopic {
		rec.Pinned = true
		s.pinned = rec
		return
	}
	if _, exists := s.others[rec.Intent]; exists {
		s.others[rec.Intent] = rec
		s.touchLRULocked(rec.Intent)
		return
	}
	s.others[rec.Intent] = rec
	s.lruOrder = append(s.lruOrder, rec.Intent)
	for {
		evict, err := f1policy.ShouldEvictKey(false, uint64(len(s.others)), MaxOtherIntents)
		if err != nil || !evict || len(s.lruOrder) == 0 {
			break
		}
		oldest := s.lruOrder[0]
		s.lruOrder = s.lruOrder[1:]
		if oldest == IntentOpenTopic {
			continue
		}
		delete(s.others, oldest)
	}
}

func (s *SessionMemory) touchLRULocked(intent string) {
	for i, k := range s.lruOrder {
		if k == intent {
			s.lruOrder = append(s.lruOrder[:i], s.lruOrder[i+1:]...)
			break
		}
	}
	s.lruOrder = append(s.lruOrder, intent)
}

func (s *SessionMemory) isServerPresentedLocked(intent string) bool {
	rec := s.getRecordLocked(intent)
	if rec != nil && rec.Epoch == s.epoch {
		if rec.Status == StatusPresented || rec.Status == StatusAnswered || rec.Status == StatusUnanswered {
			return true
		}
	}
	return false
}

func (s *SessionMemory) isPresentedLocked(intent string) bool {
	if s.isServerPresentedLocked(intent) {
		return true
	}
	return intent == IntentOpenTopic && s.latch.Epoch == s.epoch && s.latch.PresentedIntent == IntentOpenTopic && s.latch.PresentedTurnID != ""
}

func (s *SessionMemory) isSuppressedLocked(intent string) bool {
	rec := s.getRecordLocked(intent)
	if rec != nil && rec.Epoch == s.epoch && rec.Status == StatusSuppressed {
		return true
	}
	return intent == IntentOpenTopic && s.latch.Epoch == s.epoch && s.latch.Suppressed
}

func (s *SessionMemory) isReservedOtherTurnLocked(intent, turnID string) bool {
	rec := s.getRecordLocked(intent)
	if rec != nil && rec.Epoch == s.epoch && rec.Status == StatusReserved && rec.AskedTurnID != "" && rec.AskedTurnID != turnID {
		return true
	}
	if intent == IntentOpenTopic && s.latch.Epoch == s.epoch && s.latch.ReservedTurnID != "" && s.latch.ReservedTurnID != turnID {
		return true
	}
	return false
}
