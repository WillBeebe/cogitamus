package faults

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// DefaultOutageStartTurn is the first turn where an offline slot is removed
	// ("just before observation 3 through the end of observation 6").
	DefaultOutageStartTurn = 3

	// DefaultOutageEndTurn is the last turn of the default offline outage window.
	DefaultOutageEndTurn = 6

	// OutageSubsetCount is the total number of subsets over the six neighborhood slots (2^6).
	OutageSubsetCount = 64

	// KindWorkerLoss is the SealedFaultSchedule FaultEvent kind for slot outages.
	KindWorkerLoss = "worker_loss"
)

var neighborhoodSlotsOrder = [6]spec.SlotID{
	spec.SlotPrimary,
	spec.SlotAlternate,
	spec.SlotDepth,
	spec.SlotNoise,
	spec.SlotLateral,
	spec.Slot360,
}

// NeighborhoodSlots returns a fresh copy of the six logical worker/control
// slots (P, A, D, N, L, C) in canonical order.
func NeighborhoodSlots() []spec.SlotID {
	return slices.Clone(neighborhoodSlotsOrder[:])
}

func slotBitIndex(slot spec.SlotID) (int, bool) {
	for i, s := range neighborhoodSlotsOrder {
		if s == slot {
			return i, true
		}
	}
	return -1, false
}

// OutageSubsetForMask returns the canonical offline slot subset for mask in [0..63].
// Bit positions 0..5 map to P, A, D, N, L, C respectively.
func OutageSubsetForMask(mask uint8) ([]spec.SlotID, error) {
	if mask >= OutageSubsetCount {
		return nil, fmt.Errorf("%w: outage mask %d outside [0..%d)", ErrInvalidConfig, mask, OutageSubsetCount)
	}
	out := make([]spec.SlotID, 0, 6)
	for i, slot := range neighborhoodSlotsOrder {
		if (mask & (1 << i)) != 0 {
			out = append(out, slot)
		}
	}
	return out, nil
}

// MaskForOutageSubset converts a slice of neighborhood slots into its canonical
// 6-bit outage mask in [0..63], rejecting duplicate or non-neighborhood slots.
func MaskForOutageSubset(slots []spec.SlotID) (uint8, error) {
	var mask uint8
	for _, s := range slots {
		idx, ok := slotBitIndex(s)
		if !ok {
			return 0, fmt.Errorf("%w: slot %q is not one of P, A, D, N, L, C", ErrInvalidConfig, s)
		}
		bit := uint8(1 << idx)
		if (mask & bit) != 0 {
			return 0, fmt.Errorf("%w: duplicate offline slot %q", ErrInvalidConfig, s)
		}
		mask |= bit
	}
	return mask, nil
}

// CanonicalOfflineSlots validates slots as unique neighborhood slots and returns
// them sorted in canonical (P, A, D, N, L, C) order.
func CanonicalOfflineSlots(slots []spec.SlotID) ([]spec.SlotID, error) {
	mask, err := MaskForOutageSubset(slots)
	if err != nil {
		return nil, err
	}
	return OutageSubsetForMask(mask)
}

// AllOutageSubsets returns all 64 subsets of {P, A, D, N, L, C} in canonical
// bitmask order [0..63].
func AllOutageSubsets() [][]spec.SlotID {
	out := make([][]spec.SlotID, OutageSubsetCount)
	for mask := range uint8(OutageSubsetCount) {
		subset, _ := OutageSubsetForMask(mask)
		out[mask] = subset
	}
	return out
}

// IsSlotOffline reports whether slot is listed in offlineSlots and turn falls
// inside [startTurn, endTurn].
func IsSlotOffline(offlineSlots []spec.SlotID, slot spec.SlotID, turn, startTurn, endTurn int) bool {
	if slot == "" || turn < startTurn || turn > endTurn {
		return false
	}
	return slices.Contains(offlineSlots, slot)
}

// BuildOutageEvents constructs canonical sealed.FaultEvent entries for the given
// offline slots across [startTurn, endTurn].
func BuildOutageEvents(worldID string, seed uint64, slots []spec.SlotID, startTurn, endTurn int) ([]sealed.FaultEvent, error) {
	if !spec.IsValidID(worldID) {
		return nil, fmt.Errorf("%w: invalid world_id %q", ErrInvalidConfig, worldID)
	}
	if startTurn < 1 || endTurn < startTurn || endTurn > spec.DefaultBudgets().MaxObservations {
		return nil, fmt.Errorf("%w: invalid outage turn window [%d..%d]", ErrInvalidConfig, startTurn, endTurn)
	}
	canonical, err := CanonicalOfflineSlots(slots)
	if err != nil {
		return nil, err
	}
	events := make([]sealed.FaultEvent, 0, len(canonical))
	for _, slot := range canonical {
		eventID := fmt.Sprintf("outage-%s-t%d-%d", slot, startTurn, endTurn)
		fp := seedFingerprint(DrawKey{
			Seed:     seed,
			WorldID:  worldID,
			SourceID: "outage",
			SlotID:   slot,
			Turn:     startTurn,
			Purpose:  KindWorkerLoss,
		})
		events = append(events, sealed.FaultEvent{
			EventID:    eventID,
			Kind:       KindWorkerLoss,
			TargetSlot: string(slot),
			StartTick:  int64(startTurn),
			EndTick:    int64(endTurn),
			Severity:   1.0,
			Seed:       fp,
			Label:      fmt.Sprintf("slot_%s_offline_t%d_to_t%d", slot, startTurn, endTurn),
			Params: map[string]string{
				"start_turn":      strconv.Itoa(startTurn),
				"end_turn":        strconv.Itoa(endTurn),
				"mode":            "hard_stop",
				"preserve_prefix": "true",
			},
		})
	}
	return events, nil
}
