package viewpoint

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

type prioritizedChallenge struct {
	priority  int
	challenge spec.Challenge
}

// ValidateChallenge verifies that ch is a valid SwitchThreeSixty challenge
// consistent with in and fail-closed viewpoint invariants.
func ValidateChallenge(ch spec.Challenge, in Input) error {
	if err := ch.Validate(); err != nil {
		return err
	}
	if ch.SourceCheck != spec.SwitchThreeSixty {
		return fmt.Errorf("%w: expected source_check %q, got %q", ErrChallengeRejected, spec.SwitchThreeSixty, ch.SourceCheck)
	}
	switch ch.ReasonCode {
	case spec.ReasonMirroredFrame,
		spec.ReasonReversedOrder,
		spec.ReasonReferentShift,
		spec.ReasonRivalExplanation,
		spec.ReasonUnresolvedRival:
	default:
		return fmt.Errorf("%w: unsupported viewpoint reason_code %q", ErrChallengeRejected, ch.ReasonCode)
	}

	cfg, err := resolveConfig(in)
	if err != nil {
		return err
	}
	if cfg.disabled {
		return fmt.Errorf("%w: Viewpoint Switch C is disabled", ErrChallengeRejected)
	}

	obsByID, err := indexObservations(in.Observations)
	if err != nil {
		return err
	}
	for _, ref := range ch.SupportingRefs {
		if _, ok := obsByID[ref]; !ok {
			return fmt.Errorf("%w: fabricated or unknown supporting_ref %q", ErrChallengeRejected, ref)
		}
	}
	for _, ref := range ch.ConflictingRefs {
		if _, ok := obsByID[ref]; !ok {
			return fmt.Errorf("%w: fabricated or unknown conflicting_ref %q", ErrChallengeRejected, ref)
		}
	}

	res, err := Evaluate(in)
	if err != nil {
		return err
	}

	if res.EpisodeID == "" || ch.EpisodeID != res.EpisodeID {
		return fmt.Errorf("%w: challenge episode_id %q != %q", ErrChallengeRejected, ch.EpisodeID, res.EpisodeID)
	}

	var activePrim *spec.Estimate
	if in.Primary != nil && in.Primary.Status != spec.StatusRetracted {
		activePrim = in.Primary
	}
	var activeAlt *spec.Estimate
	if in.Alternate != nil && in.Alternate.Status != spec.StatusRetracted && in.Alternate.Status != spec.StatusAbstained {
		activeAlt = in.Alternate
	}
	if !matchesActiveRevision(ch.TargetRevisionID, activePrim, activeAlt) {
		return fmt.Errorf("%w: target_revision_id %q does not match active primary or alternate estimate", ErrChallengeRejected, ch.TargetRevisionID)
	}

	var fa *FieldAssessment
	for i := range res.Fields {
		if res.Fields[i].Field == ch.TargetField {
			fa = &res.Fields[i]
			break
		}
	}
	if fa == nil {
		return fmt.Errorf("%w: target_field %q not present in evaluated target_fields", ErrChallengeRejected, ch.TargetField)
	}

	if ch.ReasonCode == spec.ReasonMirroredFrame {
		if ch.TargetField != spec.FieldHorizontal && ch.TargetField != spec.FieldVertical {
			return fmt.Errorf("%w: mirrored_frame cannot target non-spatial field %q", ErrChallengeRejected, ch.TargetField)
		}
		if len(ch.SupportingRefs) == 0 {
			return fmt.Errorf("%w: mirrored_frame requires verified supporting_refs", ErrChallengeRejected)
		}
		if ch.ProposedValue == "" || ch.ProposedValue == spec.Unknown {
			return fmt.Errorf("%w: mirrored_frame requires known proposed_value", ErrChallengeRejected)
		}
		if res.ReferentShifted || res.SharedOrigin || !res.IndependentLineage {
			return fmt.Errorf("%w: mirrored_frame rejected (referent_shifted=%v shared_origin=%v independent=%v)",
				ErrChallengeRejected, res.ReferentShifted, res.SharedOrigin, res.IndependentLineage)
		}
		if !fa.Reconciled || fa.ReasonCode != spec.ReasonMirroredFrame || fa.ProposedValue != ch.ProposedValue {
			return fmt.Errorf("%w: mirrored_frame failed verification on field %q", ErrChallengeRejected, ch.TargetField)
		}
		for _, ref := range ch.SupportingRefs {
			var fd *FrameDiagnostics
			for i := range res.Observations {
				if res.Observations[i].ObservationID == ref {
					fd = &res.Observations[i]
					break
				}
			}
			if fd == nil || !fd.LineageValid || fd.EffectiveStatus != spec.ObsAvailable || !fd.FrameConsistent || fd.AmbiguousMetadata || fd.CausalTimeInverted {
				return fmt.Errorf("%w: mirrored_frame supporting_ref %q lacks verified usable metadata", ErrChallengeRejected, ref)
			}
			if (ch.TargetField == spec.FieldHorizontal && !fd.HorizMirrored) ||
				(ch.TargetField == spec.FieldVertical && !fd.VertMirrored) {
				return fmt.Errorf("%w: mirrored_frame supporting_ref %q not mirrored on %s", ErrChallengeRejected, ref, ch.TargetField)
			}
		}
		return nil
	}

	if ch.ReasonCode == spec.ReasonReversedOrder && !res.OrderReversed {
		return fmt.Errorf("%w: reversed_order rejected when no order inversion exists", ErrChallengeRejected)
	}
	if ch.ReasonCode == spec.ReasonReferentShift && !res.ReferentShifted {
		return fmt.Errorf("%w: referent_shift rejected when no referent shift exists", ErrChallengeRejected)
	}
	if fa.ReasonCode != ch.ReasonCode {
		return fmt.Errorf("%w: reason_code %q rejected on field %q with assessment reason %q", ErrChallengeRejected, ch.ReasonCode, ch.TargetField, fa.ReasonCode)
	}
	if (ch.ReasonCode == spec.ReasonRivalExplanation || ch.ReasonCode == spec.ReasonUnresolvedRival) && !fa.FailedClosed {
		return fmt.Errorf("%w: fail-closed challenge rejected on non-failed-closed field %q", ErrChallengeRejected, ch.TargetField)
	}
	if ch.ReasonCode == spec.ReasonRivalExplanation && ch.ProposedValue != "" {
		return fmt.Errorf("%w: rival_explanation cannot propose replacement value %q", ErrChallengeRejected, ch.ProposedValue)
	}
	if ch.ReasonCode != spec.ReasonReferentShift && ch.ProposedValue != "" && ch.ProposedValue != fa.ProposedValue {
		return fmt.Errorf("%w: proposed_value %q does not match verified value %q on %s", ErrChallengeRejected, ch.ProposedValue, fa.ProposedValue, ch.TargetField)
	}
	return nil
}

func newChallenge(
	cfg evalConfig,
	targetRev string,
	field spec.EstimateField,
	reason spec.ChallengeReason,
	proposed, rival string,
	supp, conf []string,
) spec.Challenge {
	maxRefs := cfg.budgets.MaxSourceRefs
	suppBounded := boundRefs(supp, nil, maxRefs)
	confBounded := boundRefs(conf, suppBounded, maxRefs)

	if proposed != "" && spec.ValidateSceneField(field, proposed) != nil {
		proposed = ""
	}
	if rival != "" && spec.ValidateSceneField(field, rival) != nil {
		rival = ""
	}
	if proposed != "" && rival != "" && proposed == rival {
		rival = ""
	}

	return spec.Challenge{
		ChallengeID:      makeChallengeID(targetRev, field, reason),
		EpisodeID:        cfg.episodeID,
		SourceCheck:      spec.SwitchThreeSixty,
		TargetRevisionID: targetRev,
		TargetField:      field,
		ReasonCode:       reason,
		ProposedValue:    proposed,
		RivalValue:       rival,
		SupportingRefs:   suppBounded,
		ConflictingRefs:  confBounded,
		RemainingRounds:  cfg.remainingRounds,
		ReplyDeadline:    cfg.replyDeadline,
	}
}

func boundRefs(refs, exclude []string, maxRefs int) []string {
	if maxRefs <= 0 || len(refs) == 0 {
		return []string{}
	}
	ex := make(map[string]struct{}, len(exclude))
	for _, id := range exclude {
		ex[id] = struct{}{}
	}
	out := make([]string, 0, min(len(refs), maxRefs))
	for _, id := range sortedUniqueStrings(refs) {
		if !spec.IsValidID(id) {
			continue
		}
		if _, skip := ex[id]; skip {
			continue
		}
		out = append(out, id)
		if len(out) >= maxRefs {
			break
		}
	}
	return out
}

func makeChallengeID(revisionID string, field spec.EstimateField, reason spec.ChallengeReason) string {
	cand := fmt.Sprintf("chal-c-%s-%s-%s", revisionID, field, reason)
	if len(cand) <= spec.MaxIDLen && spec.IsValidID(cand) {
		return cand
	}
	sum := spec.SHA256Hex([]byte(cand))[:16]
	prefix := revisionID
	if len(prefix) > 32 {
		prefix = prefix[:32]
	}
	id := fmt.Sprintf("chal-c-%s-%s-%s", prefix, field, sum)
	if len(id) > spec.MaxIDLen {
		return id[:spec.MaxIDLen]
	}
	return id
}

func boundAndFinalizeChallenges(cands []prioritizedChallenge, cfg evalConfig) ([]spec.Challenge, int, int, error) {
	if len(cands) == 0 {
		return []spec.Challenge{}, 0, 0, nil
	}
	slices.SortFunc(cands, func(a, b prioritizedChallenge) int {
		if a.priority != b.priority {
			return cmp.Compare(a.priority, b.priority)
		}
		if fa, fb := fieldPriority(a.challenge.TargetField), fieldPriority(b.challenge.TargetField); fa != fb {
			return cmp.Compare(fa, fb)
		}
		return compareChallenge(a.challenge, b.challenge)
	})

	total := len(cands)
	limit := min(cfg.maxChallenges, total)
	suppressed := total - limit
	selected := cands[:limit]

	out := make([]spec.Challenge, 0, limit)
	for _, item := range selected {
		if err := item.challenge.Validate(); err != nil {
			return nil, 0, 0, fmt.Errorf("viewpoint: invalid challenge generated on %s: %w", item.challenge.TargetField, err)
		}
		out = append(out, item.challenge)
	}
	slices.SortFunc(out, compareChallenge)
	return out, total, suppressed, nil
}

func reasonPriority(r spec.ChallengeReason) int {
	switch r {
	case spec.ReasonReferentShift:
		return 0
	case spec.ReasonReversedOrder:
		return 1
	case spec.ReasonMirroredFrame:
		return 2
	case spec.ReasonUnresolvedRival:
		return 3
	case spec.ReasonRivalExplanation:
		return 4
	default:
		return 5
	}
}

func fieldPriority(f spec.EstimateField) int {
	switch f {
	case spec.FieldObject:
		return 0
	case spec.FieldHorizontal:
		return 1
	case spec.FieldVertical:
		return 2
	case spec.FieldAction:
		return 3
	case spec.FieldColor:
		return 4
	default:
		return 5
	}
}

func compareChallenge(a, b spec.Challenge) int {
	for _, c := range []int{
		cmp.Compare(a.TargetRevisionID, b.TargetRevisionID),
		cmp.Compare(a.TargetField, b.TargetField),
		cmp.Compare(a.ReasonCode, b.ReasonCode),
		cmp.Compare(a.SourceCheck, b.SourceCheck),
	} {
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(a.ChallengeID, b.ChallengeID)
}
