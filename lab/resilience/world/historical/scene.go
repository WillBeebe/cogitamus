package historical

import (
	"fmt"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// LegacySceneDepth matches memoria/scene.Depth and fari.Depth (8 slots).
const LegacySceneDepth = fari.Depth

// LegacySlotEntry packs the historical 4-attribute scene entry
// [object, color, position, action] using uint8 vocabulary codes (0 = unknown).
type LegacySlotEntry [4]uint8

// LegacySceneSession is an offline pure-Go reproduction of memoria/scene.Session:
// an 8-entry sliding ring buffer storing 4-byte scene codes with time advancing
// even on all-unknown abstentions and zero-substitution object lookup.
type LegacySceneSession struct {
	recent [LegacySceneDepth]LegacySlotEntry
}

// Remember pushes r into slot 0 and shifts prior entries back by one turn.
// Unknown or out-of-vocabulary attributes encode to 0 and still advance time.
func (s *LegacySceneSession) Remember(r RawSceneRecord) {
	copy(s.recent[1:], s.recent[:LegacySceneDepth-1])
	s.recent[0] = LegacySlotEntry{
		fari.EncodeObject(r.Object),
		fari.EncodeColor(r.Color),
		fari.EncodePosition(r.Position),
		fari.EncodeAction(r.Action),
	}
}

// Recall returns the entry at offset turns back (0 is newest) using
// memoria/scene's empty-string representation for unknown attributes.
func (s *LegacySceneSession) Recall(offset int) (RawSceneRecord, bool) {
	if offset < 0 || offset >= LegacySceneDepth {
		return RawSceneRecord{}, false
	}
	v := s.recent[offset]
	decodeBlank := func(fn func(uint8) string, idx uint8) string {
		if idx == fari.UnknownIndex {
			return ""
		}
		return fn(idx)
	}
	return RawSceneRecord{
		Object:   decodeBlank(fari.DecodeObject, v[0]),
		Color:    decodeBlank(fari.DecodeColor, v[1]),
		Position: decodeBlank(fari.DecodePosition, v[2]),
		Action:   decodeBlank(fari.DecodeAction, v[3]),
	}, v != LegacySlotEntry{}
}

// Find returns the most recent entry matching object (never empty/unknown or
// a substitute object).
func (s *LegacySceneSession) Find(object string) (RawSceneRecord, bool) {
	k := fari.EncodeObject(object)
	if k == fari.UnknownIndex {
		return RawSceneRecord{}, false
	}
	for i, v := range s.recent {
		if v[0] == k {
			return s.Recall(i)
		}
	}
	return RawSceneRecord{}, false
}

// Clear zeroes all eight slots of s.
func (s *LegacySceneSession) Clear() { *s = LegacySceneSession{} }

// RawEntries returns the underlying 8 packed [4]uint8 entries (index 0 newest).
func (s *LegacySceneSession) RawEntries() [LegacySceneDepth]LegacySlotEntry {
	return s.recent
}

// ConvertSceneSlot projects a historical 4-attribute record into a two-axis
// fari.SceneEstimate and packed 5-byte fari.Entry via fari.SplitPosition and
// fari.PackEstimate.
func ConvertSceneSlot(r RawSceneRecord) (fari.SceneEstimate, fari.Entry, error) {
	if err := r.Validate(); err != nil {
		return fari.SceneEstimate{}, fari.Entry{}, err
	}
	norm := r.Normalized()
	horiz, vert, err := fari.SplitPosition(norm.Position)
	if err != nil {
		return fari.SceneEstimate{}, fari.Entry{}, err
	}
	se := fari.SceneEstimate{
		Object:     norm.Object,
		Color:      norm.Color,
		Horizontal: horiz,
		Vertical:   vert,
		Action:     norm.Action,
	}
	packed := fari.PackEstimate(se)
	return se, packed, nil
}

// ToFariSession maps all 8 slots of s from oldest (offset 7) to newest (offset 0)
// into a fari.Session using fari.SplitPosition and fari.PackEstimate.
func (s *LegacySceneSession) ToFariSession() (fari.Session, error) {
	var fs fari.Session
	if s == nil {
		return fs, nil
	}
	for offset := LegacySceneDepth - 1; offset >= 0; offset-- {
		rec, _ := s.Recall(offset)
		se, packed, err := ConvertSceneSlot(rec)
		if err != nil {
			return fari.Session{}, fmt.Errorf("slot offset %d: %w", offset, err)
		}
		if unpacked := fari.UnpackEntry(packed); unpacked != se {
			return fari.Session{}, fmt.Errorf("slot offset %d pack/unpack mismatch: %+v != %+v", offset, unpacked, se)
		}
		fs.Remember(se)
	}
	return fs, nil
}

// ToSpecEstimates projects all 8 slots of s (ordered from offset 0 newest to
// offset 7 oldest) into validated spec.Estimate records. Slots with known
// attributes bind SourceRefs to obsBySlotTurn[turn]; empty/abstained slots
// become spec.StatusAbstained with empty SourceRefs.
func (s *LegacySceneSession) ToSpecEstimates(
	episodeID string,
	newestTurn int,
	role spec.EstimateRole,
	slotTag string,
	obsByTurn map[int]string,
) ([]spec.Estimate, error) {
	if s == nil {
		return nil, fmt.Errorf("%w: nil LegacySceneSession", ErrInvalidArchive)
	}
	if !spec.IsValidID(episodeID) || !spec.IsValidID(slotTag) || !role.Valid() {
		return nil, fmt.Errorf("%w: invalid session conversion metadata", spec.ErrInvalidContract)
	}
	if newestTurn < 1 || newestTurn > LegacySceneDepth {
		return nil, fmt.Errorf("%w: newestTurn %d outside [1..%d]", spec.ErrBudgetExceeded, newestTurn, LegacySceneDepth)
	}
	out := make([]spec.Estimate, 0, LegacySceneDepth)
	for offset := range LegacySceneDepth {
		rec, hasKnown := s.Recall(offset)
		se, _, err := ConvertSceneSlot(rec)
		if err != nil {
			return nil, err
		}
		turn := newestTurn - offset
		// Unpopulated ring slots wrap into logical turns 7..8 so every slot
		// remains within [1..DefaultBudgets().MaxObservations] for validation.
		if turn < 1 {
			turn = LegacySceneDepth + turn
		}
		var refs []string
		status := spec.StatusAbstained
		eventTime := int64(0)
		if hasKnown {
			status = spec.StatusResolved
			if role != spec.RoleResolver {
				status = spec.StatusTentative
			}
			obsID, ok := obsByTurn[turn]
			if !ok {
				return nil, fmt.Errorf("%w: missing observation for turn %d", spec.ErrMissingRoot, turn)
			}
			refs = []string{obsID}
			eventTime = int64(turn) * 100
		} else {
			refs = []string{}
		}
		est := spec.Estimate{
			RevisionID: fmt.Sprintf("slot-%s-%s-o%d", episodeID, slotTag, offset),
			EpisodeID:  episodeID,
			Turn:       turn,
			Subject:    se.Object,
			EventTime:  eventTime,
			Role:       role,
			Object:     se.Object,
			Color:      se.Color,
			Horizontal: se.Horizontal,
			Vertical:   se.Vertical,
			Action:     se.Action,
			SourceRefs: refs,
			Status:     status,
		}.WithSyncedUnknowns()
		if err := est.Validate(); err != nil {
			return nil, fmt.Errorf("slot offset %d estimate validate: %w", offset, err)
		}
		out = append(out, est)
	}
	return out, nil
}

// ReplayMemoryIntoSessions replays a historical RawMemory (or empty arm) into
// paired 8-entry LegacySceneSession and fari.Session instances.
func ReplayMemoryIntoSessions(mem RawMemory) (LegacySceneSession, fari.Session, error) {
	var legacy LegacySceneSession
	if mem.Writer == "empty" || len(mem.Entries) == 0 {
		fs, err := legacy.ToFariSession()
		return legacy, fs, err
	}
	byTurn := make(map[int]RawSceneRecord, len(mem.Entries))
	maxTurn := 0
	for _, ent := range mem.Entries {
		if ent.Observation < 1 || ent.Observation > LegacySceneDepth {
			return LegacySceneSession{}, fari.Session{}, fmt.Errorf("%w: observation %d outside [1..%d]", ErrInvalidArchive, ent.Observation, LegacySceneDepth)
		}
		byTurn[ent.Observation] = ent.RawSceneRecord
		if ent.Observation > maxTurn {
			maxTurn = ent.Observation
		}
	}
	for turn := 1; turn <= maxTurn; turn++ {
		rec := byTurn[turn] // zero value (all unknown) preserves turn alignment
		legacy.Remember(rec)
	}
	fs, err := legacy.ToFariSession()
	if err != nil {
		return LegacySceneSession{}, fari.Session{}, err
	}
	return legacy, fs, nil
}
