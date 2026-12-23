package faults

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// DefaultCorruptionRate is the default per-source per-observation error
	// probability (20%) for NoiseIndependent and NoiseShared.
	DefaultCorruptionRate = 0.20

	// KindObservationNoise is the SealedFaultSchedule FaultEvent kind for noise injection.
	KindObservationNoise = "observation_noise"

	sharedCommonCauseSourceID = "__shared_source__"
	sharedCauseKind           = "shared_observation_corruption"
)

var (
	// ErrInvalidConfig indicates an invalid fault injector configuration.
	ErrInvalidConfig = errors.New("faults: invalid config")

	// ErrInvalidInput indicates malformed or conflicting input observations.
	ErrInvalidInput = errors.New("faults: invalid observation input")

	// ErrScheduleMismatch indicates a failed schedule commitment verification.
	ErrScheduleMismatch = errors.New("faults: schedule commitment mismatch")
)

var canonicalEstimateFields = [5]spec.EstimateField{
	spec.FieldObject,
	spec.FieldColor,
	spec.FieldHorizontal,
	spec.FieldVertical,
	spec.FieldAction,
}

// Config configures one deterministic fault and noise injection pass.
type Config struct {
	ScheduleID      string
	WorldID         string
	ContractVersion string
	Salt            string
	Seed            uint64
	Regime          spec.NoiseRegime
	CorruptionRate  float64
	OfflineSlots    []spec.SlotID
	OutageStartTurn int
	OutageEndTurn   int
	TargetFields    []spec.EstimateField
}

// ConfigFromRunPlan builds a fault Config pinned to plan's world, contract
// version, and observation seed.
func ConfigFromRunPlan(plan spec.RunPlan, regime spec.NoiseRegime, offlineSlots []spec.SlotID) Config {
	return Config{
		WorldID:         plan.WorldID,
		ContractVersion: plan.ContractVersion,
		Seed:            plan.Seeds.ObservationSeed,
		Regime:          regime,
		CorruptionRate:  DefaultCorruptionRate,
		OfflineSlots:    slices.Clone(offlineSlots),
		OutageStartTurn: DefaultOutageStartTurn,
		OutageEndTurn:   DefaultOutageEndTurn,
	}
}

type normalizedConfig struct {
	scheduleID      string
	worldID         string
	contractVersion string
	salt            string
	seed            uint64
	regime          spec.NoiseRegime
	rate            float64
	offlineSlots    []spec.SlotID
	outageMask      uint8
	startTurn       int
	endTurn         int
	targetFields    []spec.EstimateField
}

func normalizeConfig(cfg Config) (normalizedConfig, error) {
	if !spec.IsValidID(cfg.WorldID) {
		return normalizedConfig{}, fmt.Errorf("%w: invalid world_id %q", ErrInvalidConfig, cfg.WorldID)
	}
	if !cfg.Regime.Valid() {
		return normalizedConfig{}, fmt.Errorf("%w: invalid noise regime %q", ErrInvalidConfig, cfg.Regime)
	}
	if math.IsNaN(cfg.CorruptionRate) || math.IsInf(cfg.CorruptionRate, 0) || cfg.CorruptionRate < 0 || cfg.CorruptionRate > 1 {
		return normalizedConfig{}, fmt.Errorf("%w: corruption_rate %v outside [0..1]", ErrInvalidConfig, cfg.CorruptionRate)
	}
	rate := cfg.CorruptionRate
	switch cfg.Regime {
	case spec.NoiseClean:
		rate = 0
	default:
		if rate == 0 {
			rate = DefaultCorruptionRate
		}
	}

	startTurn := cfg.OutageStartTurn
	endTurn := cfg.OutageEndTurn
	if startTurn == 0 {
		startTurn = DefaultOutageStartTurn
	}
	if endTurn == 0 {
		endTurn = DefaultOutageEndTurn
	}
	if startTurn < 1 || endTurn < startTurn || endTurn > spec.DefaultBudgets().MaxObservations {
		return normalizedConfig{}, fmt.Errorf("%w: outage turns [%d..%d] outside [1..%d]", ErrInvalidConfig, startTurn, endTurn, spec.DefaultBudgets().MaxObservations)
	}

	mask, err := MaskForOutageSubset(cfg.OfflineSlots)
	if err != nil {
		return normalizedConfig{}, err
	}
	offline, err := OutageSubsetForMask(mask)
	if err != nil {
		return normalizedConfig{}, err
	}

	targetFields, err := normalizeTargetFields(cfg.TargetFields)
	if err != nil {
		return normalizedConfig{}, err
	}

	contractVersion := cfg.ContractVersion
	if contractVersion == "" {
		contractVersion = spec.ContractVersion
	} else if !spec.IsValidID(contractVersion) {
		return normalizedConfig{}, fmt.Errorf("%w: invalid contract_version %q", ErrInvalidConfig, contractVersion)
	}

	scheduleID := cfg.ScheduleID
	if scheduleID == "" {
		scheduleID = fmt.Sprintf("sched-%s-%s-m%02d", cfg.WorldID, cfg.Regime, mask)
	} else if !spec.IsValidID(scheduleID) {
		return normalizedConfig{}, fmt.Errorf("%w: invalid schedule_id %q", ErrInvalidConfig, scheduleID)
	}

	return normalizedConfig{
		scheduleID:      scheduleID,
		worldID:         cfg.WorldID,
		contractVersion: contractVersion,
		salt:            cfg.Salt,
		seed:            cfg.Seed,
		regime:          cfg.Regime,
		rate:            rate,
		offlineSlots:    offline,
		outageMask:      mask,
		startTurn:       startTurn,
		endTurn:         endTurn,
		targetFields:    targetFields,
	}, nil
}

func normalizeTargetFields(fields []spec.EstimateField) ([]spec.EstimateField, error) {
	if len(fields) == 0 {
		return slices.Clone(canonicalEstimateFields[:]), nil
	}
	seen := make(map[spec.EstimateField]struct{}, len(fields))
	for _, f := range fields {
		if !f.Valid() {
			return nil, fmt.Errorf("%w: invalid target field %q", ErrInvalidConfig, f)
		}
		if _, dup := seen[f]; dup {
			return nil, fmt.Errorf("%w: duplicate target field %q", ErrInvalidConfig, f)
		}
		seen[f] = struct{}{}
	}
	ordered := make([]spec.EstimateField, 0, len(seen))
	for _, f := range canonicalEstimateFields {
		if _, ok := seen[f]; ok {
			ordered = append(ordered, f)
		}
	}
	return ordered, nil
}

// ObservationInput pairs a host observation with its logical slot, optional
// source identifier, and optional clean typed scene attributes. Inputs are never mutated.
type ObservationInput struct {
	Observation spec.Observation
	Slot        spec.SlotID
	SourceID    string
	Fields      map[spec.EstimateField]string
}

// DamagedObservation holds a post-fault observation and its damaged typed
// attributes without sharing mutable backing slices or maps with the input.
type DamagedObservation struct {
	Observation spec.Observation
	Slot        spec.SlotID
	SourceID    string
	Fields      map[spec.EstimateField]string
	Corrupted   bool
	Offline     bool
}

// InjectionResult contains the sealed fault schedule, its cryptographic
// commitment digest, evaluator-only FaultTruth, and damaged observations.
type InjectionResult struct {
	Schedule       sealed.SealedFaultSchedule
	ScheduleDigest string
	Truth          spec.FaultTruth
	Observations   []DamagedObservation
}

// WorkerObservations returns independent deep-copied spec.Observation records
// stripped of all evaluator-only fault flags, schedules, and truth records.
func (r InjectionResult) WorkerObservations() []spec.Observation {
	out := make([]spec.Observation, len(r.Observations))
	for i, item := range r.Observations {
		out[i] = cloneObservation(item.Observation)
	}
	return out
}

// VerifyScheduleCommitment checks whether expectedDigest matches sched in
// constant time and returns ErrScheduleMismatch when verification fails.
func VerifyScheduleCommitment(sched sealed.SealedFaultSchedule, expectedDigest string) error {
	if !sched.VerifySchedule(expectedDigest) {
		return ErrScheduleMismatch
	}
	return nil
}

// InjectObservations is a convenience wrapper over Inject for plain
// []spec.Observation streams using an optional ID/SourceRoot -> SlotID lookup.
func InjectObservations(cfg Config, observations []spec.Observation, slotByKey map[string]spec.SlotID) (InjectionResult, error) {
	inputs := make([]ObservationInput, len(observations))
	for i, obs := range observations {
		var slot spec.SlotID
		if slotByKey != nil {
			if s, ok := slotByKey[obs.ID]; ok {
				slot = s
			} else if s, ok := slotByKey[obs.SourceRoot]; ok {
				slot = s
			}
		}
		inputs[i] = ObservationInput{
			Observation: obs,
			Slot:        slot,
			SourceID:    obs.SourceRoot,
		}
	}
	return Inject(cfg, inputs)
}

type workRecord struct {
	inputIdx        int
	obs             spec.Observation
	slot            spec.SlotID
	explicitSource  string
	effectiveSource string
	parentInTurnID  string
	fields          map[spec.EstimateField]string
	corrupted       bool
	offline         bool
	corruptedFields []spec.EstimateField
}

// Inject applies deterministic, order-invariant slot outages and observation
// noise to records without mutating inputs, producing sealed.SealedFaultSchedule,
// spec.FaultTruth, and damaged observation streams.
func Inject(cfg Config, records []ObservationInput) (InjectionResult, error) {
	nc, err := normalizeConfig(cfg)
	if err != nil {
		return InjectionResult{}, err
	}

	work, err := prepareWorkRecords(records)
	if err != nil {
		return InjectionResult{}, err
	}

	// Sort working indices into a strictly canonical order so every downstream
	// step is independent of input slice permutation or map iteration order.
	sortedOrder := make([]int, len(work))
	for i := range work {
		sortedOrder[i] = i
	}
	slices.SortFunc(sortedOrder, func(a, b int) int {
		wa, wb := work[a], work[b]
		if wa.obs.Turn != wb.obs.Turn {
			return cmpInt(wa.obs.Turn, wb.obs.Turn)
		}
		if wa.slot != wb.slot {
			return strings.Compare(string(wa.slot), string(wb.slot))
		}
		if wa.effectiveSource != wb.effectiveSource {
			return strings.Compare(wa.effectiveSource, wb.effectiveSource)
		}
		return strings.Compare(wa.obs.ID, wb.obs.ID)
	})

	// Step 1: Apply 6-slot offline outage schedule across [startTurn..endTurn].
	for _, idx := range sortedOrder {
		w := &work[idx]
		if IsSlotOffline(nc.offlineSlots, w.slot, w.obs.Turn, nc.startTurn, nc.endTurn) {
			applyOutage(w)
		}
	}

	outageEvents, err := BuildOutageEvents(nc.worldID, nc.seed, nc.offlineSlots, nc.startTurn, nc.endTurn)
	if err != nil {
		return InjectionResult{}, err
	}

	// Step 2: Apply order-invariant noise injection according to Regime.
	var noiseEvents []sealed.FaultEvent
	hiddenCauses := make([]spec.HiddenCause, 0)

	switch nc.regime {
	case spec.NoiseClean:
		// Zero noise events and zero hidden causes.
	case spec.NoiseIndependent:
		noiseEvents = applyIndependentNoise(nc, work, sortedOrder)
	case spec.NoiseShared:
		noiseEvents, hiddenCauses = applySharedNoise(nc, work, sortedOrder)
	}

	// Step 3: Assemble canonical FaultTruth, SealedFaultSchedule, and outputs.
	corruptedObs := make([]spec.CorruptedObservation, 0)
	for _, idx := range sortedOrder {
		w := work[idx]
		if !w.corrupted {
			continue
		}
		corruptedObs = append(corruptedObs, spec.CorruptedObservation{
			ObservationID: w.obs.ID,
			Fields:        slices.Clone(w.corruptedFields),
		})
	}
	slices.SortFunc(corruptedObs, func(a, b spec.CorruptedObservation) int {
		return strings.Compare(a.ObservationID, b.ObservationID)
	})

	events := make([]sealed.FaultEvent, 0, len(outageEvents)+len(noiseEvents))
	events = append(events, outageEvents...)
	events = append(events, noiseEvents...)

	schedule := sealed.SealedFaultSchedule{
		ScheduleID:      nc.scheduleID,
		WorldID:         nc.worldID,
		ContractVersion: nc.contractVersion,
		Regime:          formatScheduleRegime(nc.regime, nc.outageMask),
		Salt:            nc.salt,
		Events:          events,
	}
	if err := (sealed.SealedBundle{
		WorldID:       nc.worldID,
		FaultSchedule: schedule,
	}).Validate(); err != nil {
		return InjectionResult{}, fmt.Errorf("%w: internal schedule invalid: %v", ErrInvalidConfig, err)
	}

	slices.SortFunc(hiddenCauses, func(a, b spec.HiddenCause) int {
		return strings.Compare(a.CauseID, b.CauseID)
	})

	truth := spec.FaultTruth{
		NoiseRegime:           nc.regime,
		OfflineSlots:          nc.offlineSlots,
		CorruptedObservations: corruptedObs,
		HiddenCauses:          hiddenCauses,
	}

	damaged := make([]DamagedObservation, len(work))
	for i := range work {
		w := work[i]
		if err := w.obs.Validate(); err != nil {
			return InjectionResult{}, fmt.Errorf("%w: damaged observation %q invalid: %v", ErrInvalidInput, w.obs.ID, err)
		}
		var outFields map[spec.EstimateField]string
		if w.fields != nil {
			outFields = maps.Clone(w.fields)
		}
		damaged[w.inputIdx] = DamagedObservation{
			Observation: w.obs,
			Slot:        w.slot,
			SourceID:    w.explicitSource,
			Fields:      outFields,
			Corrupted:   w.corrupted,
			Offline:     w.offline,
		}
	}

	return InjectionResult{
		Schedule:       schedule,
		ScheduleDigest: schedule.ScheduleDigest(),
		Truth:          truth,
		Observations:   damaged,
	}, nil
}

func prepareWorkRecords(records []ObservationInput) ([]workRecord, error) {
	work := make([]workRecord, len(records))
	byID := make(map[string]int, len(records))

	for i, rec := range records {
		if err := rec.Observation.Validate(); err != nil {
			return nil, fmt.Errorf("%w: observation[%d]: %v", ErrInvalidInput, i, err)
		}
		if _, dup := byID[rec.Observation.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate observation id %q", ErrInvalidInput, rec.Observation.ID)
		}
		if rec.Slot != "" && !rec.Slot.Valid() {
			return nil, fmt.Errorf("%w: observation %q has invalid slot %q", ErrInvalidInput, rec.Observation.ID, rec.Slot)
		}
		if rec.SourceID != "" && !spec.IsValidID(rec.SourceID) {
			return nil, fmt.Errorf("%w: observation %q has invalid source_id %q", ErrInvalidInput, rec.Observation.ID, rec.SourceID)
		}
		for field, val := range rec.Fields {
			if err := spec.ValidateSceneField(field, val); err != nil {
				return nil, fmt.Errorf("%w: observation %q field %q: %v", ErrInvalidInput, rec.Observation.ID, field, err)
			}
		}

		byID[rec.Observation.ID] = i
		var clonedFields map[spec.EstimateField]string
		if rec.Fields != nil {
			clonedFields = maps.Clone(rec.Fields)
		}
		explicitSrc := rec.SourceID
		if explicitSrc == "" {
			explicitSrc = rec.Observation.SourceRoot
		}
		work[i] = workRecord{
			inputIdx:       i,
			obs:            cloneObservation(rec.Observation),
			slot:           rec.Slot,
			explicitSource: explicitSrc,
			fields:         clonedFields,
		}
	}

	// Verify no lineage cycles exist within the batch and resolve order-invariant
	// effectiveSource + same-turn parent links.
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make([]int, len(work))
	var checkCycle func(idx int) error
	checkCycle = func(idx int) error {
		switch state[idx] {
		case visiting:
			return fmt.Errorf("%w: observation lineage cycle at %q", ErrInvalidInput, work[idx].obs.ID)
		case visited:
			return nil
		}
		state[idx] = visiting
		for _, pid := range work[idx].obs.ParentIDs {
			if pIdx, ok := byID[pid]; ok {
				if err := checkCycle(pIdx); err != nil {
					return err
				}
			}
		}
		state[idx] = visited
		return nil
	}
	for i := range work {
		if err := checkCycle(i); err != nil {
			return nil, err
		}
	}

	for i := range work {
		w := &work[i]
		// Link same-turn copy/derivative observations to their root ancestor in the
		// same (SourceRoot, Turn) so copied records inherit parent corruption rather
		// than inventing an independent observation error.
		ancIdx := i
		for len(work[ancIdx].obs.ParentIDs) == 1 {
			pid := work[ancIdx].obs.ParentIDs[0]
			pIdx, ok := byID[pid]
			if !ok {
				break
			}
			p := work[pIdx]
			if p.obs.Turn != w.obs.Turn || p.obs.SourceRoot != w.obs.SourceRoot {
				break
			}
			ancIdx = pIdx
		}
		if ancIdx != i {
			w.parentInTurnID = work[ancIdx].obs.ID
		}
		rootObs := work[ancIdx].obs
		rootExplicit := work[ancIdx].explicitSource
		if records[ancIdx].SourceID != "" {
			w.effectiveSource = rootExplicit
		} else {
			w.effectiveSource = rootObs.SourceRoot + "#" + rootObs.ID
		}
	}

	return work, nil
}

func applyOutage(w *workRecord) {
	w.offline = true
	w.obs.Status = spec.ObsMissing
	w.obs.FrameHashes = []string{}
	w.obs.PayloadDigest = ""
	if w.fields != nil {
		for k := range w.fields {
			w.fields[k] = spec.Unknown
		}
	}
}

func applyIndependentNoise(nc normalizedConfig, work []workRecord, sortedOrder []int) []sealed.FaultEvent {
	type corruptionRecord struct {
		field    spec.EstimateField
		wrongVal string
	}
	rootResults := make(map[string]corruptionRecord)
	events := make([]sealed.FaultEvent, 0)

	// Pass A: Draw independently for root observations (no same-turn ancestor).
	for _, idx := range sortedOrder {
		w := &work[idx]
		if w.offline || w.obs.Status != spec.ObsAvailable || w.parentInTurnID != "" {
			continue
		}
		eligible := eligibleFieldsForRecord(w.fields, nc.targetFields)
		if len(eligible) == 0 {
			continue
		}

		trigKey := DrawKey{
			Seed:     nc.seed,
			WorldID:  nc.worldID,
			SourceID: w.effectiveSource,
			SlotID:   w.slot,
			Turn:     w.obs.Turn,
			Purpose:  "noise_independent_trigger",
		}
		if NewRNG(trigKey.Seed, trigKey.WorldID, trigKey.SourceID, trigKey.SlotID, trigKey.Turn, trigKey.Purpose).Float64() >= nc.rate {
			continue
		}

		fieldRNG := NewRNG(nc.seed, nc.worldID, w.effectiveSource, w.slot, w.obs.Turn, "noise_independent_field")
		field := eligible[fieldRNG.IntN(len(eligible))]

		var excluded map[string]struct{}
		if cleanVal, ok := w.fields[field]; ok && cleanVal != "" && cleanVal != spec.Unknown {
			excluded = map[string]struct{}{cleanVal: {}}
		}
		candidates := vocabCandidates(field, excluded)
		valRNG := NewRNG(nc.seed, nc.worldID, w.effectiveSource, w.slot, w.obs.Turn, "noise_independent_target:"+string(field))
		wrongVal := candidates[valRNG.IntN(len(candidates))]

		applyFieldCorruption(w, field, wrongVal)
		rootResults[w.obs.ID] = corruptionRecord{field: field, wrongVal: wrongVal}
		events = append(events, buildNoiseEvent(
			fmt.Sprintf("noise-ind-t%d-%s", w.obs.Turn, w.obs.ID),
			slotOrUnassigned(w.slot),
			w.obs.Turn,
			nc.rate,
			seedFingerprint(trigKey),
			fmt.Sprintf("independent_%s_corruption", field),
			map[string]string{
				"observation_id": w.obs.ID,
				"source_id":      w.effectiveSource,
				"field":          string(field),
				"target":         wrongVal,
				"regime":         string(spec.NoiseIndependent),
			},
		))
	}

	// Pass B: Propagate same-turn root corruptions to derived copy observations.
	for _, idx := range sortedOrder {
		w := &work[idx]
		if w.offline || w.obs.Status != spec.ObsAvailable || w.parentInTurnID == "" {
			continue
		}
		res, parentCorrupted := rootResults[w.parentInTurnID]
		if !parentCorrupted {
			continue
		}
		applyFieldCorruption(w, res.field, res.wrongVal)
		events = append(events, buildNoiseEvent(
			fmt.Sprintf("noise-ind-t%d-%s", w.obs.Turn, w.obs.ID),
			slotOrUnassigned(w.slot),
			w.obs.Turn,
			nc.rate,
			seedFingerprint(DrawKey{
				Seed:     nc.seed,
				WorldID:  nc.worldID,
				SourceID: w.effectiveSource,
				SlotID:   w.slot,
				Turn:     w.obs.Turn,
				Purpose:  "noise_independent_trigger",
			}),
			fmt.Sprintf("propagated_%s_corruption", res.field),
			map[string]string{
				"observation_id": w.obs.ID,
				"parent_id":      w.parentInTurnID,
				"source_id":      w.effectiveSource,
				"field":          string(res.field),
				"target":         res.wrongVal,
				"regime":         string(spec.NoiseIndependent),
			},
		))
	}

	slices.SortFunc(events, func(a, b sealed.FaultEvent) int {
		if a.StartTick != b.StartTick {
			return cmpInt64(a.StartTick, b.StartTick)
		}
		return strings.Compare(a.EventID, b.EventID)
	})
	return events
}

func applySharedNoise(nc normalizedConfig, work []workRecord, sortedOrder []int) ([]sealed.FaultEvent, []spec.HiddenCause) {
	byTurn := make(map[int][]int)
	var turns []int
	for _, idx := range sortedOrder {
		w := work[idx]
		if w.offline || w.obs.Status != spec.ObsAvailable {
			continue
		}
		if _, exists := byTurn[w.obs.Turn]; !exists {
			turns = append(turns, w.obs.Turn)
		}
		byTurn[w.obs.Turn] = append(byTurn[w.obs.Turn], idx)
	}
	slices.Sort(turns)

	events := make([]sealed.FaultEvent, 0)
	causes := make([]spec.HiddenCause, 0)

	for _, turn := range turns {
		indices := byTurn[turn]
		eligible := sharedEligibleFields(work, indices, nc.targetFields)
		if len(eligible) == 0 {
			continue
		}

		trigKey := DrawKey{
			Seed:     nc.seed,
			WorldID:  nc.worldID,
			SourceID: sharedCommonCauseSourceID,
			SlotID:   "",
			Turn:     turn,
			Purpose:  "noise_shared_trigger",
		}
		if NewRNG(trigKey.Seed, trigKey.WorldID, trigKey.SourceID, trigKey.SlotID, trigKey.Turn, trigKey.Purpose).Float64() >= nc.rate {
			continue
		}

		fieldRNG := NewRNG(nc.seed, nc.worldID, sharedCommonCauseSourceID, "", turn, "noise_shared_field")
		field := eligible[fieldRNG.IntN(len(eligible))]

		// Collect all intact values for field across co-affected observations so the
		// coherent wrong target genuinely flips every affected observation.
		intactValues := make(map[string]struct{})
		for _, idx := range indices {
			w := work[idx]
			if v, ok := w.fields[field]; ok && v != "" && v != spec.Unknown {
				intactValues[v] = struct{}{}
			}
		}
		candidates := vocabCandidates(field, intactValues)
		valRNG := NewRNG(nc.seed, nc.worldID, sharedCommonCauseSourceID, "", turn, "noise_shared_target:"+string(field))
		wrongVal := candidates[valRNG.IntN(len(candidates))]

		affectedIDs := make([]string, 0, len(indices))
		slotSet := make(map[string]struct{})
		for _, idx := range indices {
			w := &work[idx]
			if w.fields != nil {
				// If observation only populated a subset of fields and omits field, skip
				// unless no observation in the turn populated field.
				if _, hasField := w.fields[field]; !hasField && len(w.fields) > 0 {
					continue
				}
			}
			applyFieldCorruption(w, field, wrongVal)
			affectedIDs = append(affectedIDs, w.obs.ID)
			slotSet[slotOrUnassigned(w.slot)] = struct{}{}
		}
		if len(affectedIDs) == 0 {
			continue
		}
		slices.Sort(affectedIDs)

		slots := make([]string, 0, len(slotSet))
		for s := range slotSet {
			slots = append(slots, s)
		}
		slices.Sort(slots)

		causeID := fmt.Sprintf("hc-shared-t%d", turn)
		causes = append(causes, spec.HiddenCause{
			CauseID:              causeID,
			Kind:                 sharedCauseKind,
			AffectedObservations: affectedIDs,
		})
		events = append(events, buildNoiseEvent(
			fmt.Sprintf("noise-shared-t%d", turn),
			strings.Join(slots, ","),
			turn,
			nc.rate,
			seedFingerprint(trigKey),
			fmt.Sprintf("shared_%s_corruption", field),
			map[string]string{
				"cause_id":     causeID,
				"observations": strings.Join(affectedIDs, ","),
				"field":        string(field),
				"target":       wrongVal,
				"regime":       string(spec.NoiseShared),
			},
		))
	}

	return events, causes
}

func eligibleFieldsForRecord(fields map[spec.EstimateField]string, allowed []spec.EstimateField) []spec.EstimateField {
	if len(fields) == 0 {
		return slices.Clone(allowed)
	}
	out := make([]spec.EstimateField, 0, len(allowed))
	for _, f := range allowed {
		if val, ok := fields[f]; ok && val != "" && val != spec.Unknown {
			out = append(out, f)
		}
	}
	if len(out) == 0 {
		// Fall back to allowed fields if caller provided only Unknown placeholders.
		return slices.Clone(allowed)
	}
	return out
}

func sharedEligibleFields(work []workRecord, indices []int, allowed []spec.EstimateField) []spec.EstimateField {
	// Prefer fields populated across every available observation in the turn so
	// shared corruption hits all sources uniformly; fall back to the union.
	counts := make(map[spec.EstimateField]int, len(allowed))
	withFields := 0
	for _, idx := range indices {
		elig := eligibleFieldsForRecord(work[idx].fields, allowed)
		if len(work[idx].fields) > 0 {
			withFields++
		}
		for _, f := range elig {
			counts[f]++
		}
	}
	if withFields == 0 {
		return slices.Clone(allowed)
	}
	intersection := make([]spec.EstimateField, 0, len(allowed))
	union := make([]spec.EstimateField, 0, len(allowed))
	for _, f := range allowed {
		c := counts[f]
		if c == len(indices) {
			intersection = append(intersection, f)
		}
		if c > 0 {
			union = append(union, f)
		}
	}
	if len(intersection) > 0 {
		return intersection
	}
	return union
}

func vocabCandidates(field spec.EstimateField, exclude map[string]struct{}) []string {
	var base []string
	switch field {
	case spec.FieldObject:
		base = spec.Objects()
	case spec.FieldColor:
		base = spec.Colors()
	case spec.FieldHorizontal:
		base = spec.Horizontals()
	case spec.FieldVertical:
		base = spec.Verticals()
	case spec.FieldAction:
		base = spec.Actions()
	}
	candidates := make([]string, 0, len(base))
	for _, tok := range base {
		if tok == spec.Unknown {
			continue
		}
		if _, skip := exclude[tok]; skip {
			continue
		}
		candidates = append(candidates, tok)
	}
	if len(candidates) > 0 {
		return candidates
	}
	// Fallback when exclusions exhaust a small axis vocabulary: allow any known token.
	for _, tok := range base {
		if tok != spec.Unknown {
			candidates = append(candidates, tok)
		}
	}
	return candidates
}

func applyFieldCorruption(w *workRecord, field spec.EstimateField, wrongVal string) {
	w.corrupted = true
	if !slices.Contains(w.corruptedFields, field) {
		w.corruptedFields = append(w.corruptedFields, field)
		slices.Sort(w.corruptedFields)
	}
	if w.fields != nil {
		w.fields[field] = wrongVal
	}
	if len(w.obs.FrameHashes) > 0 {
		for i, fh := range w.obs.FrameHashes {
			w.obs.FrameHashes[i] = spec.SHA256Hex([]byte(fmt.Sprintf("corrupt-frame|%d|%s|%s|%s", i, fh, field, wrongVal)))
		}
	}
	w.obs.PayloadDigest = spec.SHA256Hex([]byte(fmt.Sprintf(
		"corrupt-payload|%s|%s|%s|%s",
		w.obs.PayloadDigest,
		strings.Join(w.obs.FrameHashes, ","),
		field,
		wrongVal,
	)))
}

func buildNoiseEvent(eventID, targetSlot string, turn int, rate float64, fp uint64, label string, params map[string]string) sealed.FaultEvent {
	return sealed.FaultEvent{
		EventID:    eventID,
		Kind:       KindObservationNoise,
		TargetSlot: targetSlot,
		StartTick:  int64(turn),
		EndTick:    int64(turn),
		Severity:   rate,
		Seed:       fp,
		Label:      label,
		Params:     params,
	}
}

func formatScheduleRegime(regime spec.NoiseRegime, outageMask uint8) string {
	return fmt.Sprintf("%s_outage_m%02d", regime, outageMask)
}

func slotOrUnassigned(slot spec.SlotID) string {
	if slot == "" {
		return "unassigned"
	}
	return string(slot)
}

func cloneObservation(o spec.Observation) spec.Observation {
	cp := o
	cp.ParentIDs = nonNilStrings(o.ParentIDs)
	cp.TransformLineage = nonNilStrings(o.TransformLineage)
	cp.FrameHashes = nonNilStrings(o.FrameHashes)
	if o.Dependencies.SharedWith != nil {
		cp.Dependencies.SharedWith = slices.Clone(o.Dependencies.SharedWith)
	}
	return cp
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}
