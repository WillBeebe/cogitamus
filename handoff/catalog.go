package handoff

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"

	basehandoff "github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/handoff/internal/supportpolicy"
)

// AdviceStatus describes the lifecycle state of one registered advice generation.
type AdviceStatus string

const (
	// StatusActive indicates the latest registered generation is eligible to be
	// checked against independent ApprovedInputs during active selection.
	StatusActive AdviceStatus = "active"
	// StatusQuarantined indicates the advice generation was withdrawn/quarantined
	// and may not be selected for active use (still replayable historically).
	StatusQuarantined AdviceStatus = "quarantined"
	// StatusSuperseded indicates a strictly newer generation replaced this entry
	// (still replayable historically).
	StatusSuperseded AdviceStatus = "superseded"
	// StatusLegacyHistoricalOnly indicates a legacy lesson registered without a
	// verified SupportRecord; it stays outside active selection and remains
	// replayable with Historical=true.
	StatusLegacyHistoricalOnly AdviceStatus = "legacy_historical_only"

	// ModeActiveSelection marks a SelectionRecord produced by active selection.
	ModeActiveSelection = "active_selection"
)

// AdviceKey uniquely identifies a logical advice stream within a tenant.
// Distinct tenants sharing the same AdviceID remain strictly isolated.
type AdviceKey struct {
	Tenant   string
	AdviceID string
}

// Valid reports whether both Tenant and AdviceID are trimmed non-empty tokens.
func (k AdviceKey) Valid() bool {
	return isTrimmedToken(k.Tenant) && isTrimmedToken(k.AdviceID)
}

func compareAdviceKey(a, b AdviceKey) int {
	return compareTenantName(a.Tenant, a.AdviceID, b.Tenant, b.AdviceID)
}

// AdviceStatusInfo summarizes the latest visible state of an AdviceKey.
type AdviceStatusInfo struct {
	Key              AdviceKey
	Status           AdviceStatus
	Generation       uint64
	HasLegacy        bool
	QuarantineReason string
	QuarantineDetail string
	RevokedGen       uint64
	MaxGen           uint64
}

// SelectionRecord is an immutable append-only audit entry captured on every
// active selection evaluation. Earlier entries are never mutated.
type SelectionRecord struct {
	Sequence             uint64
	Tenant               string
	AdviceID             string
	SelectedGeneration   uint64
	SelectedDigest       string
	Kind                 string
	Mode                 string
	Historical           bool
	Eligible             bool
	Quarantined          bool
	Abstained            bool
	Reason               string
	Detail               string
	EvalTimeUnix         int64
	Decision             *Decision
	WeightsDigestBefore  string
	WeightsDigestAfter   string
	ObservedSnapshotPins map[string]string
}

func (r SelectionRecord) clone() SelectionRecord {
	cp := r
	if r.Decision != nil {
		d := *r.Decision
		cp.Decision = &d
	}
	cp.ObservedSnapshotPins = maps.Clone(r.ObservedSnapshotPins)
	return cp
}

// SelectionResult is returned by AdviceCatalog.Select and SelectAndDecide.
type SelectionResult struct {
	Record         SelectionRecord
	Legacy         bool
	Lesson         *basehandoff.EnvelopeInfo
	VoteBank       *VoteBank
	Support        *SupportRecord
	EnvelopeDigest string
}

// HistoricalAdviceReplay wraps a verified stored historical or legacy advice
// generation for read-only replay. Historical is always true and ActiveEligible
// is always false.
type HistoricalAdviceReplay struct {
	Historical       bool
	Mode             string
	ActiveEligible   bool
	Legacy           bool
	Tenant           string
	AdviceID         string
	Generation       uint64
	Kind             string
	Status           AdviceStatus
	QuarantineReason string
	SignedEnvelope   []byte
	EnvelopeDigest   string
	Lesson           *basehandoff.EnvelopeInfo
	VoteBank         *VoteBank
	Support          *SupportRecord
}

// AdviceRef identifies one eligible advice entry included in a recomputation.
type AdviceRef struct {
	Key            AdviceKey
	Generation     uint64
	ArtifactDigest string
	Room           string
}

// ExcludedAdvice identifies one advice entry omitted during recomputation.
type ExcludedAdvice struct {
	Key        AdviceKey
	Generation uint64
	Legacy     bool
	Reason     string
	Detail     string
}

// RecomputeReport summarizes recomputing a combined advisory VoteBank from
// strictly eligible inputs only.
type RecomputeReport struct {
	OutRoom       string
	Abstained     bool
	Reason        string
	EligibleCount int
	ExcludedCount int
	VoteBank      *VoteBank
	CanonicalPin  string
	Included      []AdviceRef
	Excluded      []ExcludedAdvice
}

type adviceEntry struct {
	key              AdviceKey
	kind             string
	generation       uint64
	legacy           bool
	signedEnvelope   []byte
	voteBankRoot     fs.FS
	supportRaw       []byte
	support          *SupportRecord
	status           AdviceStatus
	quarantineReason string
	quarantineDetail string
}

func (e *adviceEntry) withStatus(status AdviceStatus, reason, detail string) *adviceEntry {
	cp := *e
	cp.status = status
	cp.quarantineReason = reason
	cp.quarantineDetail = detail
	return &cp
}

// AdviceCatalog manages separately versioned advisory support records, active
// selection against independent ApprovedInputs, selective tenant-scoped
// quarantine, append-only immutable decision records, and historical replay.
//
// Visibility-point invariant:
//   - Register performs all JSON/signature/artifact I/O before acquiring mu.
//     A failure prior to commit leaves latest, history, reverse indexes, and
//     floors untouched. Under mu, monotonic floors are re-checked before
//     atomically installing the new entry and archiving any predecessor.
//   - Select performs verification against an immutable entry snapshot outside
//     mu, then re-checks under mu that latest and floor.seq have not advanced;
//     a concurrent revocation or replacement fails closed.
//   - Revocations persist monotonic tenant-scoped claim/source floors and
//     revoked identities independently of currently indexed AdviceKeys, replace
//     pointers in latest with cloned quarantined entries, advance per-key
//     monotonic floors, and never mutate earlier SelectionRecords or stored
//     signed artifact bytes.
type AdviceCatalog struct {
	mu sync.RWMutex

	latest  map[AdviceKey]*adviceEntry
	history map[AdviceKey]map[uint64]*adviceEntry
	legacy  map[AdviceKey]*adviceEntry
	floors  map[AdviceKey]*adviceFloor

	byClaim           map[tenantNameKey]map[AdviceKey]struct{}
	bySource          map[tenantNameKey]map[AdviceKey]struct{}
	byIdentity        map[tenantNameKey]map[AdviceKey]struct{}
	claimFloors       map[tenantNameKey]depFloor
	sourceFloors      map[tenantNameKey]depFloor
	revokedIdentities map[tenantNameKey]bool

	decisions []SelectionRecord

	// Unexported deterministic test hooks invoked immediately before taking
	// the commit lock (nil in production).
	onRegisterBeforeCommit  func(key AdviceKey, gen uint64) error
	onSelectBeforeCommit    func(key AdviceKey, gen uint64)
	onRecomputeBeforeCommit func(key AdviceKey, gen uint64)
}

// NewAdviceCatalog constructs an empty AdviceCatalog.
func NewAdviceCatalog() *AdviceCatalog {
	return &AdviceCatalog{
		latest:            make(map[AdviceKey]*adviceEntry),
		history:           make(map[AdviceKey]map[uint64]*adviceEntry),
		legacy:            make(map[AdviceKey]*adviceEntry),
		floors:            make(map[AdviceKey]*adviceFloor),
		byClaim:           make(map[tenantNameKey]map[AdviceKey]struct{}),
		bySource:          make(map[tenantNameKey]map[AdviceKey]struct{}),
		byIdentity:        make(map[tenantNameKey]map[AdviceKey]struct{}),
		claimFloors:       make(map[tenantNameKey]depFloor),
		sourceFloors:      make(map[tenantNameKey]depFloor),
		revokedIdentities: make(map[tenantNameKey]bool),
	}
}

// Register validates candidate's separately signed SupportRecord and artifact
// binding, then atomically installs it as the latest generation for its
// (Tenant, AdviceID) key. Legacy lessons without a SupportRecord must be
// registered via RegisterLegacyLesson instead.
func (c *AdviceCatalog) Register(candidate AdviceCandidate) (AdviceKey, error) {
	if candidate.Legacy || len(candidate.SupportRaw) == 0 {
		return AdviceKey{}, fmt.Errorf("%w: active registration requires a signed SupportRecord", ErrInvalidSupportRecord)
	}
	rec, err := DecodeSupportRecord(candidate.SupportRaw)
	if err != nil {
		return AdviceKey{}, err
	}
	switch rec.ArtifactKind {
	case ArtifactKindLesson:
		if len(candidate.SignedEnvelope) == 0 {
			return AdviceKey{}, fmt.Errorf("%w: missing lesson envelope", ErrInvalidInput)
		}
		info, oerr := basehandoff.OpenVerified(candidate.SignedEnvelope)
		if oerr != nil {
			return AdviceKey{}, oerr
		}
		if info.Opcode == voteBankOpcode {
			return AdviceKey{}, fmt.Errorf("%w: vote-bank envelope cannot register as lesson", ErrSchemaIsolation)
		}
		if info.Digest != rec.ArtifactDigest {
			return AdviceKey{}, fmt.Errorf("%w: lesson digest mismatch", ErrDigestMismatch)
		}
		if info.SenderID != rec.WriterProvenance.SenderID {
			return AdviceKey{}, fmt.Errorf("%w: lesson sender mismatch", ErrInvalidSupportRecord)
		}
	case ArtifactKindVoteBank:
		if _, _, aerr := verifyVoteBankArtifact(rec, candidate); aerr != nil {
			return AdviceKey{}, fmt.Errorf("%w: %v", ErrDigestMismatch, aerr)
		}
	}

	key := AdviceKey{Tenant: rec.Authority.Tenant, AdviceID: rec.AdviceID}
	recCopy := rec.Clone()
	entry := &adviceEntry{
		key:            key,
		kind:           rec.ArtifactKind,
		generation:     rec.AdviceGeneration,
		signedEnvelope: bytes.Clone(candidate.SignedEnvelope),
		voteBankRoot:   candidate.VoteBankRoot,
		supportRaw:     bytes.Clone(candidate.SupportRaw),
		support:        &recCopy,
		status:         StatusActive,
	}

	c.mu.RLock()
	hook := c.onRegisterBeforeCommit
	c.mu.RUnlock()
	if hook != nil {
		if herr := hook(key, rec.AdviceGeneration); herr != nil {
			return AdviceKey{}, herr
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if prev, ok := c.latest[key]; ok && prev.generation == rec.AdviceGeneration {
		if prev.support != nil && prev.support.RecordSHA256 == rec.RecordSHA256 &&
			prev.support.ArtifactDigest == rec.ArtifactDigest &&
			bytes.Equal(prev.signedEnvelope, entry.signedEnvelope) {
			return AdviceKey{}, ErrAdviceExists
		}
		return AdviceKey{}, ErrConflict
	}
	if revokedID := c.firstRevokedIdentityLocked(key.Tenant, &rec); revokedID != "" {
		return AdviceKey{}, fmt.Errorf("%w: identity %q revoked in tenant %q", ErrRevokedIdentity, revokedID, key.Tenant)
	}
	floor := c.floors[key]
	var maxGen, revokedGen uint64
	if floor != nil {
		maxGen = floor.maxGen
		revokedGen = floor.revokedGen
	}
	okGen, ferr := supportpolicy.TryCanRegisterGeneration(rec.AdviceGeneration, maxGen, revokedGen)
	if ferr != nil || !okGen {
		return AdviceKey{}, fmt.Errorf("%w: gen %d (max=%d revoked=%d)", ErrGenerationRollback, rec.AdviceGeneration, maxGen, revokedGen)
	}
	if err := c.checkDependencyFloorsErrorLocked(key.Tenant, &rec, floor); err != nil {
		return AdviceKey{}, err
	}

	if prev, exists := c.latest[key]; exists {
		archived := prev
		if prev.status == StatusActive {
			archived = prev.withStatus(StatusSuperseded, "", "")
		}
		if c.history[key] == nil {
			c.history[key] = make(map[uint64]*adviceEntry)
		}
		c.history[key][prev.generation] = archived
		c.removeIndexesLocked(key, prev.support)
	}
	c.latest[key] = entry
	c.addIndexesLocked(key, entry.support)
	f := c.ensureFloorLocked(key)
	f.maxGen = rec.AdviceGeneration
	f.seq++
	return key, nil
}

// RegisterLegacyLesson records a legacy signed lesson without a verified
// SupportRecord strictly for historical replay. It never enters the active
// selection path and never modifies the signed envelope bytes.
func (c *AdviceCatalog) RegisterLegacyLesson(tenant, adviceID string, envelope []byte) (basehandoff.HistoricalReplay, error) {
	key := AdviceKey{Tenant: tenant, AdviceID: adviceID}
	if !key.Valid() {
		return basehandoff.HistoricalReplay{}, fmt.Errorf("%w: invalid tenant or advice_id", ErrInvalidInput)
	}
	rep, err := basehandoff.ReplayHistorical(envelope)
	if err != nil {
		return basehandoff.HistoricalReplay{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if prev, exists := c.legacy[key]; exists {
		if bytes.Equal(prev.signedEnvelope, envelope) {
			return basehandoff.HistoricalReplay{}, ErrAdviceExists
		}
		return basehandoff.HistoricalReplay{}, ErrConflict
	}
	c.legacy[key] = &adviceEntry{
		key:            key,
		kind:           ArtifactKindLesson,
		generation:     0,
		legacy:         true,
		signedEnvelope: bytes.Clone(envelope),
		status:         StatusLegacyHistoricalOnly,
	}
	return rep, nil
}

func (c *AdviceCatalog) addIndexesLocked(key AdviceKey, rec *SupportRecord) {
	if rec == nil {
		return
	}
	for _, cl := range rec.Claims {
		addKeySet(c.byClaim, tenantNameKey{tenant: key.Tenant, name: cl.ClaimID}, key)
		if cl.AuthorID != "" {
			addKeySet(c.byIdentity, tenantNameKey{tenant: key.Tenant, name: cl.AuthorID}, key)
		}
	}
	for _, s := range rec.Sources {
		addKeySet(c.bySource, tenantNameKey{tenant: key.Tenant, name: s.Room}, key)
	}
	addKeySet(c.byIdentity, tenantNameKey{tenant: key.Tenant, name: rec.SignerID}, key)
	if rec.WriterProvenance.SenderID != "" {
		addKeySet(c.byIdentity, tenantNameKey{tenant: key.Tenant, name: rec.WriterProvenance.SenderID}, key)
	}
	for _, w := range rec.WriterProvenance.WriterIDs {
		addKeySet(c.byIdentity, tenantNameKey{tenant: key.Tenant, name: w}, key)
	}
}

func (c *AdviceCatalog) removeIndexesLocked(key AdviceKey, rec *SupportRecord) {
	if rec == nil {
		return
	}
	for _, cl := range rec.Claims {
		delKeySet(c.byClaim, tenantNameKey{tenant: key.Tenant, name: cl.ClaimID}, key)
		if cl.AuthorID != "" {
			delKeySet(c.byIdentity, tenantNameKey{tenant: key.Tenant, name: cl.AuthorID}, key)
		}
	}
	for _, s := range rec.Sources {
		delKeySet(c.bySource, tenantNameKey{tenant: key.Tenant, name: s.Room}, key)
	}
	delKeySet(c.byIdentity, tenantNameKey{tenant: key.Tenant, name: rec.SignerID}, key)
	if rec.WriterProvenance.SenderID != "" {
		delKeySet(c.byIdentity, tenantNameKey{tenant: key.Tenant, name: rec.WriterProvenance.SenderID}, key)
	}
	for _, w := range rec.WriterProvenance.WriterIDs {
		delKeySet(c.byIdentity, tenantNameKey{tenant: key.Tenant, name: w}, key)
	}
}

func addKeySet(m map[tenantNameKey]map[AdviceKey]struct{}, tk tenantNameKey, k AdviceKey) {
	set, ok := m[tk]
	if !ok {
		set = make(map[AdviceKey]struct{})
		m[tk] = set
	}
	set[k] = struct{}{}
}

func delKeySet(m map[tenantNameKey]map[AdviceKey]struct{}, tk tenantNameKey, k AdviceKey) {
	if set, ok := m[tk]; ok {
		delete(set, k)
		if len(set) == 0 {
			delete(m, tk)
		}
	}
}

func validRevocationReason(reason string) bool {
	switch reason {
	case ReasonStaleRevision, ReasonConflict, ReasonRevokedIdentity, ReasonAbsentSupport:
		return true
	default:
		return false
	}
}

func admitRevocationMax(cur, trigger uint64) uint64 {
	next, err := supportpolicy.TryAdmitRevocation(cur, trigger)
	if err != nil {
		return max(cur, trigger)
	}
	return next
}

func (c *AdviceCatalog) quarantineEntryLocked(key AdviceKey, entry *adviceEntry, triggerGen uint64, reason, detail string) {
	c.latest[key] = entry.withStatus(StatusQuarantined, reason, detail)
	f := c.ensureFloorLocked(key)
	f.revokedGen = admitRevocationMax(f.revokedGen, triggerGen)
	f.revokedGen = admitRevocationMax(f.revokedGen, entry.generation)
	f.seq++
}

// RevokeClaim persists a monotonic tenant+claim revocation floor independently
// of currently indexed advice and synchronously quarantines ONLY advice in
// tenant whose latest entry depends on claimID matching the same predicate:
// unconditional (all revisions) when minRevision == 0 or reason is
// conflict/revoked_identity, otherwise revision < minRevision. Unrelated
// advice and distinct tenants sharing claimID remain untouched.
func (c *AdviceCatalog) RevokeClaim(tenant, claimID string, minRevision, triggerGen uint64, reason string) ([]AdviceKey, error) {
	if !isTrimmedToken(tenant) || !isTrimmedToken(claimID) || triggerGen == 0 || !validRevocationReason(reason) {
		return nil, fmt.Errorf("%w: invalid RevokeClaim arguments", ErrInvalidInput)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	tk := tenantNameKey{tenant: tenant, name: claimID}
	incoming := advanceDepFloorLocked(c.claimFloors, tk, minRevision, reason)
	var affected []AdviceKey
	for key := range c.byClaim[tk] {
		entry, ok := c.latest[key]
		if !ok || entry.support == nil {
			continue
		}
		var depRev uint64
		var hasDep bool
		for _, cl := range entry.support.Claims {
			if cl.ClaimID == claimID {
				depRev = cl.Revision
				hasDep = true
				break
			}
		}
		if !hasDep || !depFloorMatches(incoming, depRev) {
			continue
		}
		if entry.status == StatusActive {
			c.quarantineEntryLocked(key, entry, triggerGen, reason, "claim_revoked:"+claimID)
			affected = append(affected, key)
		} else {
			f := c.ensureFloorLocked(key)
			f.revokedGen = admitRevocationMax(f.revokedGen, triggerGen)
			f.seq++
		}
		if minRevision > 0 {
			f := c.ensureFloorLocked(key)
			if minRevision > f.minClaimRevs[claimID] {
				f.minClaimRevs[claimID] = minRevision
			}
		}
	}
	slices.SortFunc(affected, compareAdviceKey)
	return affected, nil
}

// RevokeSource persists a monotonic tenant+room revocation floor independently
// of currently indexed advice and synchronously quarantines ONLY advice in
// tenant whose latest entry depends on the observed source room matching the
// same predicate: unconditional (all generations) when minGeneration == 0 or
// reason is conflict/revoked_identity, otherwise generation < minGeneration.
// Unrelated advice and distinct tenants remain untouched.
func (c *AdviceCatalog) RevokeSource(tenant, room string, minGeneration, triggerGen uint64, reason string) ([]AdviceKey, error) {
	if !isTrimmedToken(tenant) || !validRoomName.MatchString(room) || triggerGen == 0 || !validRevocationReason(reason) {
		return nil, fmt.Errorf("%w: invalid RevokeSource arguments", ErrInvalidInput)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	tk := tenantNameKey{tenant: tenant, name: room}
	incoming := advanceDepFloorLocked(c.sourceFloors, tk, minGeneration, reason)
	var affected []AdviceKey
	for key := range c.bySource[tk] {
		entry, ok := c.latest[key]
		if !ok || entry.support == nil {
			continue
		}
		var depGen uint64
		var hasDep bool
		for _, s := range entry.support.Sources {
			if s.Room == room {
				depGen = s.Generation
				hasDep = true
				break
			}
		}
		if !hasDep || !depFloorMatches(incoming, depGen) {
			continue
		}
		if entry.status == StatusActive {
			c.quarantineEntryLocked(key, entry, triggerGen, reason, "source_revoked:"+room)
			affected = append(affected, key)
		} else {
			f := c.ensureFloorLocked(key)
			f.revokedGen = admitRevocationMax(f.revokedGen, triggerGen)
			f.seq++
		}
		if minGeneration > 0 {
			f := c.ensureFloorLocked(key)
			if minGeneration > f.minSourceGens[room] {
				f.minSourceGens[room] = minGeneration
			}
		}
	}
	slices.SortFunc(affected, compareAdviceKey)
	return affected, nil
}

// RevokeIdentity synchronously quarantines ONLY advice in tenant referencing
// identityID as signer, envelope sender, writer, or claim author.
func (c *AdviceCatalog) RevokeIdentity(tenant, identityID string, triggerGen uint64) ([]AdviceKey, error) {
	if !isTrimmedToken(tenant) || !isTrimmedToken(identityID) || triggerGen == 0 {
		return nil, fmt.Errorf("%w: invalid RevokeIdentity arguments", ErrInvalidInput)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.revokedIdentities[tenantNameKey{tenant: tenant, name: identityID}] = true
	var affected []AdviceKey
	for key := range c.byIdentity[tenantNameKey{tenant: tenant, name: identityID}] {
		entry, ok := c.latest[key]
		if !ok {
			continue
		}
		if entry.status == StatusActive {
			c.quarantineEntryLocked(key, entry, triggerGen, ReasonRevokedIdentity, "identity_revoked")
			affected = append(affected, key)
		} else {
			f := c.ensureFloorLocked(key)
			f.revokedGen = admitRevocationMax(f.revokedGen, triggerGen)
			f.seq++
		}
	}
	slices.SortFunc(affected, compareAdviceKey)
	return affected, nil
}

// Reconcile evaluates every currently active non-legacy entry in tenant against
// independent ApprovedInputs and quarantines any that fail verification with
// their exact Fari reason code. Unrelated or still-valid entries stay active.
func (c *AdviceCatalog) Reconcile(tenant string, inputs ApprovedInputs, triggerGen uint64) ([]ExcludedAdvice, error) {
	if !isTrimmedToken(tenant) || triggerGen == 0 {
		return nil, fmt.Errorf("%w: invalid Reconcile arguments", ErrInvalidInput)
	}
	c.mu.RLock()
	type snapItem struct {
		key          AdviceKey
		entry        *adviceEntry
		floorSeq     uint64
		claimFloors  map[string]depFloor
		sourceFloors map[string]depFloor
	}
	var items []snapItem
	for k, e := range c.latest {
		if k.Tenant == tenant && e.status == StatusActive {
			var fseq uint64
			f := c.floors[k]
			if f != nil {
				fseq = f.seq
			}
			cf, sf := c.snapshotMergedFloorsLocked(tenant, f)
			items = append(items, snapItem{key: k, entry: e, floorSeq: fseq, claimFloors: cf, sourceFloors: sf})
		}
	}
	mergedInputs := c.withRevokedIdentitiesLocked(tenant, inputs)
	c.mu.RUnlock()
	slices.SortFunc(items, func(a, b snapItem) int { return compareAdviceKey(a.key, b.key) })

	var quarantined []ExcludedAdvice
	for _, it := range items {
		vr := verifyAdviceWithCell(AdviceCandidate{
			SignedEnvelope: it.entry.signedEnvelope,
			VoteBankRoot:   it.entry.voteBankRoot,
			SupportRaw:     it.entry.supportRaw,
		}, mergedInputs, true, true)
		if vr.Eligible && vr.Support != nil {
			applyDepFloors(&vr, it.claimFloors, it.sourceFloors)
		}
		if vr.Eligible || !vr.Quarantine {
			continue
		}
		c.mu.Lock()
		cur := c.latest[it.key]
		var curSeq uint64
		if f := c.floors[it.key]; f != nil {
			curSeq = f.seq
		}
		if cur == it.entry && curSeq == it.floorSeq && cur.status == StatusActive {
			c.quarantineEntryLocked(it.key, cur, triggerGen, vr.Reason, vr.Detail)
			quarantined = append(quarantined, ExcludedAdvice{
				Key:        it.key,
				Generation: cur.generation,
				Reason:     vr.Reason,
				Detail:     vr.Detail,
			})
		}
		c.mu.Unlock()
	}
	return quarantined, nil
}

// Select evaluates the latest registered generation for key against independent
// ApprovedInputs and appends an immutable SelectionRecord. It NEVER falls back
// to an earlier generation and NEVER selects legacy lessons without verified lineage.
func (c *AdviceCatalog) Select(key AdviceKey, inputs ApprovedInputs) (SelectionResult, error) {
	return c.selectInternal(key, inputs, nil, 0, 0, DefaultTemperature)
}

// SelectAndDecide evaluates a registered vote-bank advice entry against
// independent ApprovedInputs and, when eligible, blends it with student logits
// without mutating frozen weights. On abstention or quarantine it falls back
// cleanly to BareSoftmax with FallbackReason set to the exact withdrawal reason.
func (c *AdviceCatalog) SelectAndDecide(key AdviceKey, inputs ApprovedInputs, student *LinearFrozenStudent, a, b int, temp float64) (SelectionResult, error) {
	if student == nil {
		return SelectionResult{}, fmt.Errorf("%w: nil frozen student", ErrInvalidInput)
	}
	if a < 0 || a > 2 || b < 0 || b > 2 {
		return SelectionResult{}, fmt.Errorf("%w: context (%d,%d) outside [0..2]", ErrInvalidInput, a, b)
	}
	if err := validateTemp(temp); err != nil {
		return SelectionResult{}, err
	}
	return c.selectInternal(key, inputs, student, a, b, temp)
}

func (c *AdviceCatalog) selectInternal(key AdviceKey, inputs ApprovedInputs, student *LinearFrozenStudent, a, b int, temp float64) (SelectionResult, error) {
	if !key.Valid() {
		return SelectionResult{}, fmt.Errorf("%w: invalid advice key", ErrInvalidInput)
	}
	var logits [3]float64
	var bareProbs [3]float64
	var bareAction int
	var weightsBefore string
	if student != nil {
		var err error
		logits, err = student.Score(a, b)
		if err != nil {
			return SelectionResult{}, err
		}
		bareProbs, bareAction, err = BareSoftmax(logits)
		if err != nil {
			return SelectionResult{}, err
		}
		weightsBefore = student.WeightsDigest()
	}

	c.mu.RLock()
	entry := c.latest[key]
	_, hasLegacy := c.legacy[key]
	var floorSeq, revokedGen uint64
	f := c.floors[key]
	if f != nil {
		floorSeq = f.seq
		revokedGen = f.revokedGen
	}
	claimFloors, sourceFloors := c.snapshotMergedFloorsLocked(key.Tenant, f)
	mergedInputs := c.withRevokedIdentitiesLocked(key.Tenant, inputs)
	hook := c.onSelectBeforeCommit
	c.mu.RUnlock()

	if entry == nil {
		detail := "advice_not_registered"
		if hasLegacy {
			detail = "legacy_unverified_lineage"
		}
		rec := SelectionRecord{
			Tenant:              key.Tenant,
			AdviceID:            key.AdviceID,
			Mode:                ModeActiveSelection,
			Historical:          false,
			Eligible:            false,
			Quarantined:         hasLegacy,
			Abstained:           true,
			Reason:              ReasonAbsentSupport,
			Detail:              detail,
			EvalTimeUnix:        inputs.EvalTimeUnix,
			WeightsDigestBefore: weightsBefore,
			WeightsDigestAfter:  weightsBefore,
		}
		if student != nil {
			rec.Decision = &Decision{
				Action:         bareAction,
				Probabilities:  bareProbs,
				UsedTeacher:    false,
				Abstained:      true,
				FallbackReason: ReasonAbsentSupport,
			}
		}
		stored := c.appendDecision(rec)
		return SelectionResult{Record: stored, Legacy: hasLegacy}, nil
	}

	if student != nil && entry.kind != ArtifactKindVoteBank {
		return SelectionResult{}, fmt.Errorf("%w: SelectAndDecide requires vote_bank advice, got %q", ErrInvalidInput, entry.kind)
	}

	if entry.status == StatusQuarantined || entry.generation <= revokedGen {
		reason := entry.quarantineReason
		if reason == "" {
			reason = ReasonStaleRevision
		}
		detail := entry.quarantineDetail
		if detail == "" && entry.generation <= revokedGen {
			detail = "generation_at_or_below_revoked_floor"
		}
		rec := SelectionRecord{
			Tenant:              key.Tenant,
			AdviceID:            key.AdviceID,
			Kind:                entry.kind,
			Mode:                ModeActiveSelection,
			Historical:          false,
			Eligible:            false,
			Quarantined:         true,
			Abstained:           true,
			Reason:              reason,
			Detail:              detail,
			EvalTimeUnix:        inputs.EvalTimeUnix,
			WeightsDigestBefore: weightsBefore,
			WeightsDigestAfter:  weightsBefore,
		}
		if student != nil {
			rec.Decision = &Decision{
				Action:         bareAction,
				Probabilities:  bareProbs,
				UsedTeacher:    false,
				Abstained:      true,
				FallbackReason: reason,
			}
		}
		stored := c.appendDecision(rec)
		return SelectionResult{Record: stored}, nil
	}

	frozenOK := true
	if student != nil && inputs.FrozenWeightsDigest != "" && weightsBefore != inputs.FrozenWeightsDigest {
		frozenOK = false
	}

	vr := verifyAdviceWithCell(AdviceCandidate{
		SignedEnvelope: entry.signedEnvelope,
		VoteBankRoot:   entry.voteBankRoot,
		SupportRaw:     entry.supportRaw,
	}, mergedInputs, frozenOK, true)

	// Enforce persisted monotonic claim-revision and source-generation floors
	// (both tenant-wide and per-key) even if the caller passes older ApprovedInputs.
	if vr.Eligible && vr.Support != nil {
		applyDepFloors(&vr, claimFloors, sourceFloors)
	}

	if hook != nil {
		hook(key, entry.generation)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	cur := c.latest[key]
	var curSeq, curRevGen uint64
	curFloor := c.floors[key]
	if curFloor != nil {
		curSeq = curFloor.seq
		curRevGen = curFloor.revokedGen
	}
	if cur != entry || curSeq != floorSeq || entry.generation <= curRevGen {
		vr.Eligible = false
		vr.Quarantine = true
		if cur == nil {
			vr.Reason = ReasonAbsentSupport
			vr.Detail = "advice_removed_concurrently"
		} else if cur.status == StatusQuarantined && cur.quarantineReason != "" {
			vr.Reason = cur.quarantineReason
			vr.Detail = "concurrent_quarantine"
		} else {
			vr.Reason = ReasonStaleRevision
			vr.Detail = "concurrent_catalog_change"
		}
	} else if vr.Support != nil {
		c.applyLockedRevocations(key.Tenant, &vr, curFloor, inputs.Claims)
	}

	rec := SelectionRecord{
		Tenant:               key.Tenant,
		AdviceID:             key.AdviceID,
		Kind:                 entry.kind,
		Mode:                 ModeActiveSelection,
		Historical:           false,
		Eligible:             vr.Eligible,
		Quarantined:          vr.Quarantine,
		Abstained:            !vr.Eligible,
		Reason:               vr.Reason,
		Detail:               vr.Detail,
		EvalTimeUnix:         inputs.EvalTimeUnix,
		WeightsDigestBefore:  weightsBefore,
		ObservedSnapshotPins: maps.Clone(vr.ObservedSnapshotPins),
	}
	if vr.Eligible && vr.Support != nil {
		rec.SelectedGeneration = entry.generation
		rec.SelectedDigest = vr.Support.ArtifactDigest
	}
	if student != nil {
		if vr.Eligible && vr.VoteBank != nil {
			dec, derr := Blend(*vr.VoteBank, a, b, logits, temp)
			if derr != nil {
				return SelectionResult{}, derr
			}
			weightsAfter := student.WeightsDigest()
			rec.WeightsDigestAfter = weightsAfter
			if weightsAfter != weightsBefore {
				rec.Eligible = false
				rec.Abstained = true
				rec.SelectedGeneration = 0
				rec.SelectedDigest = ""
				rec.Reason = ReasonWeightsMutated
				rec.Detail = "frozen_weights_digest_changed"
				rec.Decision = &Decision{
					Action:         bareAction,
					Probabilities:  bareProbs,
					UsedTeacher:    false,
					Abstained:      true,
					FallbackReason: ReasonWeightsMutated,
				}
			} else {
				decCopy := dec
				rec.Decision = &decCopy
				if dec.Abstained && dec.FallbackReason == ReasonUnseenContext {
					rec.Eligible = false
					rec.Abstained = true
					rec.SelectedGeneration = 0
					rec.SelectedDigest = ""
					rec.Reason = ReasonUnseenContext
				}
			}
		} else {
			rec.WeightsDigestAfter = student.WeightsDigest()
			rec.Decision = &Decision{
				Action:         bareAction,
				Probabilities:  bareProbs,
				UsedTeacher:    false,
				Abstained:      true,
				FallbackReason: rec.Reason,
			}
		}
	}
	stored := c.appendDecisionLocked(rec)
	out := SelectionResult{
		Record:         stored,
		EnvelopeDigest: vr.EnvelopeDigest,
	}
	if stored.Eligible {
		out.Lesson = vr.Lesson
		if vr.VoteBank != nil {
			vb := *vr.VoteBank
			out.VoteBank = &vb
		}
		if vr.Support != nil {
			sc := vr.Support.Clone()
			out.Support = &sc
		}
	}
	return out, nil
}

func (c *AdviceCatalog) appendDecision(rec SelectionRecord) SelectionRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.appendDecisionLocked(rec)
}

func (c *AdviceCatalog) appendDecisionLocked(rec SelectionRecord) SelectionRecord {
	rec.Sequence = uint64(len(c.decisions)) + 1
	stored := rec.clone()
	c.decisions = append(c.decisions, stored)
	return stored.clone()
}

// Decisions returns a defensive deep copy of the append-only decision history.
// Mutating the returned slice, maps, or Decision pointers never mutates catalog state.
func (c *AdviceCatalog) Decisions() []SelectionRecord {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]SelectionRecord, len(c.decisions))
	for i, d := range c.decisions {
		out[i] = d.clone()
	}
	return out
}

// Status returns the current visible status summary for key.
func (c *AdviceCatalog) Status(key AdviceKey) (AdviceStatusInfo, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry, ok := c.latest[key]
	_, hasLegacy := c.legacy[key]
	f := c.floors[key]
	if !ok && !hasLegacy {
		return AdviceStatusInfo{}, false
	}
	info := AdviceStatusInfo{Key: key, HasLegacy: hasLegacy}
	if f != nil {
		info.RevokedGen = f.revokedGen
		info.MaxGen = f.maxGen
	}
	if !ok {
		info.Status = StatusLegacyHistoricalOnly
		return info, true
	}
	info.Status = entry.status
	info.Generation = entry.generation
	info.QuarantineReason = entry.quarantineReason
	info.QuarantineDetail = entry.quarantineDetail
	return info, true
}

// History returns the sorted list of stored generations for key (including 0
// when a legacy unverified-lineage lesson is present).
func (c *AdviceCatalog) History(key AdviceKey) []uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var gens []uint64
	if _, ok := c.legacy[key]; ok {
		gens = append(gens, 0)
	}
	for g := range c.history[key] {
		gens = append(gens, g)
	}
	if cur, ok := c.latest[key]; ok {
		gens = append(gens, cur.generation)
	}
	slices.Sort(gens)
	return slices.Compact(gens)
}

// ReplayHistorical verifies and returns an immutable stored historical or legacy
// advice generation without mutating signed bytes or earlier decisions. Pass
// generation == 0 for a legacy lesson. Returned output is always marked
// Historical=true, Mode="historical_replay", and ActiveEligible=false.
func (c *AdviceCatalog) ReplayHistorical(key AdviceKey, generation uint64) (HistoricalAdviceReplay, error) {
	if !key.Valid() {
		return HistoricalAdviceReplay{}, fmt.Errorf("%w: invalid advice key", ErrInvalidInput)
	}
	c.mu.RLock()
	var entry *adviceEntry
	if generation == 0 {
		entry = c.legacy[key]
	} else if cur, ok := c.latest[key]; ok && cur.generation == generation {
		entry = cur
	} else if hist, ok := c.history[key]; ok {
		entry = hist[generation]
	}
	c.mu.RUnlock()
	if entry == nil {
		return HistoricalAdviceReplay{}, fmt.Errorf("%w: %s/%s gen %d", ErrAdviceNotFound, key.Tenant, key.AdviceID, generation)
	}

	out := HistoricalAdviceReplay{
		Historical:       true,
		Mode:             basehandoff.HistoricalReplayMode,
		ActiveEligible:   false,
		Legacy:           entry.legacy,
		Tenant:           key.Tenant,
		AdviceID:         key.AdviceID,
		Generation:       entry.generation,
		Kind:             entry.kind,
		Status:           entry.status,
		QuarantineReason: entry.quarantineReason,
		SignedEnvelope:   bytes.Clone(entry.signedEnvelope),
	}
	if entry.support != nil {
		sc := entry.support.Clone()
		out.Support = &sc
	}
	switch entry.kind {
	case ArtifactKindLesson:
		info, err := basehandoff.OpenVerified(entry.signedEnvelope)
		if err != nil {
			return HistoricalAdviceReplay{}, err
		}
		if entry.support != nil && info.Digest != entry.support.ArtifactDigest {
			return HistoricalAdviceReplay{}, ErrDigestMismatch
		}
		out.Lesson = &info
		out.EnvelopeDigest = info.Digest
	case ArtifactKindVoteBank:
		if entry.support == nil {
			return HistoricalAdviceReplay{}, ErrInvalidSupportRecord
		}
		vb, envInfo, err := verifyVoteBankArtifact(*entry.support, AdviceCandidate{
			SignedEnvelope: entry.signedEnvelope,
			VoteBankRoot:   entry.voteBankRoot,
		})
		if err != nil {
			return HistoricalAdviceReplay{}, err
		}
		out.VoteBank = &vb
		if envInfo != nil {
			out.EnvelopeDigest = envInfo.Digest
		}
	default:
		return HistoricalAdviceReplay{}, ErrInvalidSupportRecord
	}
	return out, nil
}

type stagedVoteBank struct {
	key        AdviceKey
	generation uint64
	vr         VerificationResult
}

func aggregateRecomputeReport(outRoom string, included []stagedVoteBank, excluded []ExcludedAdvice) (RecomputeReport, error) {
	rep := RecomputeReport{
		OutRoom:       outRoom,
		Excluded:      excluded,
		ExcludedCount: len(excluded),
	}
	var merged [9]TeacherVotes
	for _, item := range included {
		for _, s := range item.vr.Support.Sources {
			if s.Room == outRoom {
				return RecomputeReport{}, fmt.Errorf("%w: outRoom %q aliases source room", ErrSchemaIsolation, outRoom)
			}
		}
		for i := range 9 {
			var cellSum uint64
			for j := range 3 {
				sum := uint64(merged[i][j]) + uint64(item.vr.VoteBank.Cells[i][j])
				if sum > MaxCellVotes {
					return RecomputeReport{}, fmt.Errorf("%w: cell %d overflow during recompute", ErrCellLimit, i)
				}
				merged[i][j] = uint32(sum)
				cellSum += sum
			}
			if cellSum > MaxCellVotes {
				return RecomputeReport{}, fmt.Errorf("%w: cell %d exceeds %d during recompute", ErrCellLimit, i, MaxCellVotes)
			}
		}
		rep.Included = append(rep.Included, AdviceRef{
			Key:            item.key,
			Generation:     item.generation,
			ArtifactDigest: item.vr.Support.ArtifactDigest,
			Room:           item.vr.Support.Room,
		})
		rep.EligibleCount++
	}
	if rep.EligibleCount == 0 {
		rep.Abstained = true
		rep.Reason = ReasonAbsentSupport
		return rep, nil
	}
	vb := VoteBank{Room: outRoom, Cells: merged}
	pin, err := vb.CanonicalPin()
	if err != nil {
		return RecomputeReport{}, err
	}
	vb.Pin = pin
	rep.VoteBank = &vb
	rep.CanonicalPin = pin
	rep.Reason = ReasonEligible
	return rep, nil
}

// RecomputeActiveVoteBank recomputes a fresh combined advisory VoteBank for
// outRoom using strictly eligible, non-quarantined, non-legacy vote-bank entries
// in tenant (sorted deterministically by AdviceID). Candidate I/O and signature
// verification run outside mu; every candidate is then revalidated together
// against a single locked catalog snapshot before any votes are aggregated
// (retrying if newly registered/replaced active vote banks appear), so a
// recomputed bank always matches one consistent evidence head and clean replay.
// Excluded and legacy entries are recorded with their reasons. Never mutates
// observed outcomes.
func (c *AdviceCatalog) RecomputeActiveVoteBank(tenant string, inputs ApprovedInputs, outRoom string) (RecomputeReport, error) {
	if !isTrimmedToken(tenant) || !validRoomName.MatchString(outRoom) {
		return RecomputeReport{}, fmt.Errorf("%w: invalid tenant or outRoom", ErrInvalidInput)
	}
	for _, s := range inputs.Sources {
		if s.Tenant == tenant && s.Room == outRoom {
			return RecomputeReport{}, fmt.Errorf("%w: outRoom %q aliases observed source room", ErrSchemaIsolation, outRoom)
		}
	}

	const maxRecomputeAttempts = 64
	type toVerify struct {
		key          AdviceKey
		entry        *adviceEntry
		claimFloors  map[string]depFloor
		sourceFloors map[string]depFloor
	}
	// Cache verification results by immutable *adviceEntry pointer across retries
	// within this call; locked revalidation always runs against live catalog state.
	verified := make(map[*adviceEntry]VerificationResult)

	for range maxRecomputeAttempts {
		c.mu.RLock()
		keySet := make(map[AdviceKey]struct{})
		for k := range c.latest {
			if k.Tenant == tenant {
				keySet[k] = struct{}{}
			}
		}
		for k := range c.legacy {
			if k.Tenant == tenant {
				keySet[k] = struct{}{}
			}
		}
		keys := make([]AdviceKey, 0, len(keySet))
		for k := range keySet {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareAdviceKey)

		var pending []toVerify
		for _, k := range keys {
			entry := c.latest[k]
			if entry == nil || entry.kind != ArtifactKindVoteBank || entry.status != StatusActive {
				continue
			}
			f := c.floors[k]
			if f != nil && entry.generation <= f.revokedGen {
				continue
			}
			if _, ok := verified[entry]; ok {
				continue
			}
			cf, sf := c.snapshotMergedFloorsLocked(tenant, f)
			pending = append(pending, toVerify{key: k, entry: entry, claimFloors: cf, sourceFloors: sf})
		}

		if len(pending) == 0 {
			var included []stagedVoteBank
			var excluded []ExcludedAdvice
			for _, k := range keys {
				entry := c.latest[k]
				if entry == nil {
					if _, hasLegacy := c.legacy[k]; hasLegacy {
						excluded = append(excluded, ExcludedAdvice{
							Key:    k,
							Legacy: true,
							Reason: ReasonAbsentSupport,
							Detail: "legacy_unverified_lineage",
						})
					}
					continue
				}
				if entry.kind != ArtifactKindVoteBank {
					continue
				}
				f := c.floors[k]
				var revGen uint64
				if f != nil {
					revGen = f.revokedGen
				}
				if entry.status != StatusActive || entry.generation <= revGen {
					reason := entry.quarantineReason
					if reason == "" {
						reason = ReasonStaleRevision
					}
					excluded = append(excluded, ExcludedAdvice{
						Key:        k,
						Generation: entry.generation,
						Reason:     reason,
						Detail:     entry.quarantineDetail,
					})
					continue
				}
				vr := verified[entry]
				if vr.Support != nil {
					c.applyLockedRevocations(tenant, &vr, f, inputs.Claims)
				}
				if !vr.Eligible || vr.VoteBank == nil || vr.Support == nil {
					excluded = append(excluded, ExcludedAdvice{
						Key:        k,
						Generation: entry.generation,
						Reason:     vr.Reason,
						Detail:     vr.Detail,
					})
					continue
				}
				included = append(included, stagedVoteBank{key: k, generation: entry.generation, vr: vr})
			}
			c.mu.RUnlock()
			return aggregateRecomputeReport(outRoom, included, excluded)
		}

		mergedInputs := c.withRevokedIdentitiesLocked(tenant, inputs)
		recomputeHook := c.onRecomputeBeforeCommit
		c.mu.RUnlock()

		for _, p := range pending {
			vr := verifyAdviceWithCell(AdviceCandidate{
				SignedEnvelope: p.entry.signedEnvelope,
				VoteBankRoot:   p.entry.voteBankRoot,
				SupportRaw:     p.entry.supportRaw,
			}, mergedInputs, true, true)
			if vr.Eligible && vr.Support != nil {
				applyDepFloors(&vr, p.claimFloors, p.sourceFloors)
			}
			if recomputeHook != nil {
				recomputeHook(p.key, p.entry.generation)
			}
			verified[p.entry] = vr
		}
	}
	return RecomputeReport{}, fmt.Errorf("%w: concurrent catalog churn prevented consistent recompute snapshot", ErrConflict)
}

// ListKeys returns all sorted logical AdviceKeys in tenant (active, quarantined, or legacy).
func (c *AdviceCatalog) ListKeys(tenant string) []AdviceKey {
	if !isTrimmedToken(tenant) {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	set := make(map[AdviceKey]struct{})
	for k := range c.latest {
		if k.Tenant == tenant {
			set[k] = struct{}{}
		}
	}
	for k := range c.legacy {
		if k.Tenant == tenant {
			set[k] = struct{}{}
		}
	}
	out := make([]AdviceKey, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b AdviceKey) int { return strings.Compare(a.AdviceID, b.AdviceID) })
	return out
}
