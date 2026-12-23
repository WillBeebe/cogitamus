package fari

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// GoldenEpisodeSchema identifies the worker-facing golden episode payload schema.
	GoldenEpisodeSchema = "resilience-fari-golden-episode-v1"

	// maxGoldenFixtureBytes bounds JSON fixture decoding to prevent unbounded reads.
	maxGoldenFixtureBytes = 256 * 1024
)

var (
	// ErrGoldenInvalid reports a malformed or inconsistent golden fixture or episode.
	ErrGoldenInvalid = errors.New("fari: invalid golden episode")

	// ErrGoldenVerification reports a mismatch between computed control/grading
	// results and the expected golden rubric.
	ErrGoldenVerification = errors.New("fari: golden verification failed")
)

// PublicProbe is a worker-facing probe containing zero expected answers,
// support sets, or fault labels.
type PublicProbe struct {
	ProbeID      string             `json:"probe_id"`
	QuestionID   string             `json:"question_id"`
	Turn         int                `json:"turn"`
	TargetField  spec.EstimateField `json:"target_field"`
	Prompt       string             `json:"prompt"`
	DeadlineTick int64              `json:"deadline_tick"`
}

// Validate checks PublicProbe identifiers, bounds, and timing.
func (p PublicProbe) Validate() error {
	if !spec.IsValidID(p.ProbeID) || !spec.IsValidID(p.QuestionID) {
		return fmt.Errorf("%w: invalid probe/question id", ErrGoldenInvalid)
	}
	if p.Turn < 1 || p.Turn > Depth {
		return fmt.Errorf("%w: probe %q turn %d outside [1..%d]", ErrGoldenInvalid, p.ProbeID, p.Turn, Depth)
	}
	if !p.TargetField.Valid() {
		return fmt.Errorf("%w: probe %q invalid target_field %q", ErrGoldenInvalid, p.ProbeID, p.TargetField)
	}
	if p.Prompt == "" || len(p.Prompt) > spec.DefaultBudgets().MaxInputTokens {
		return fmt.Errorf("%w: probe %q invalid prompt length", ErrGoldenInvalid, p.ProbeID)
	}
	if p.DeadlineTick <= 0 || p.DeadlineTick > spec.DefaultBudgets().MaxDeadlineMS {
		return fmt.Errorf("%w: probe %q invalid deadline_tick %d", ErrGoldenInvalid, p.ProbeID, p.DeadlineTick)
	}
	return nil
}

// WorkerEpisode contains strictly worker-facing episode records without sealed
// answer keys, acceptable support sets, or fault labels.
type WorkerEpisode struct {
	Schema         string             `json:"schema"`
	ManifestDigest string             `json:"manifest_digest"`
	Plan           spec.RunPlan       `json:"plan"`
	Observations   []spec.Observation `json:"observations"`
	Estimates      []spec.Estimate    `json:"estimates"`
	Challenges     []spec.Challenge   `json:"challenges"`
	Probes         []PublicProbe      `json:"probes"`
	Answers        []spec.ViewAnswer  `json:"answers"`
	Receipts       []spec.Receipt     `json:"receipts"`
}

// TurnExpectation records the hand-gradable expected control resolution for one turn.
type TurnExpectation struct {
	Turn               int            `json:"turn"`
	Subject            string         `json:"subject"`
	Object             string         `json:"object"`
	Color              string         `json:"color"`
	Horizontal         string         `json:"horizontal"`
	Vertical           string         `json:"vertical"`
	Action             string         `json:"action"`
	DistinctRoots      int            `json:"distinct_roots"`
	HorizontalOutcome  ResolveOutcome `json:"horizontal_outcome"`
	ColorOutcome       ResolveOutcome `json:"color_outcome"`
	TemporalVerdict    NoiseVerdict   `json:"temporal_verdict"`
	DuplicateFiltered  bool           `json:"duplicate_filtered"`
	ReflectedFromAlt   bool           `json:"reflected_from_alt"`
	FlickerRepaired    bool           `json:"flicker_repaired"`
	MissingPrimaryAxis bool           `json:"missing_primary_axis"`
	Notes              string         `json:"notes,omitempty"`
}

// GoldenRubric holds the evaluator-side resolutions, practice outcomes, and
// turn-by-turn hand-gradable rubric for a golden fixture.
type GoldenRubric struct {
	Resolutions      []spec.Resolution      `json:"resolutions"`
	PracticeOutcomes []spec.PracticeOutcome `json:"practice_outcomes"`
	TurnExpectations []TurnExpectation      `json:"turn_expectations"`
	ExpectedUseful   int                    `json:"expected_useful"`
	ExpectedTotal    int                    `json:"expected_total"`
}

// GoldenFixture pairs a worker-facing WorkerEpisode with its separate GoldenRubric.
type GoldenFixture struct {
	Episode WorkerEpisode `json:"episode"`
	Rubric  GoldenRubric  `json:"rubric"`
}

// TurnControlResult captures the deterministic output of running Fari 2 controls
// and lineage root deduplication on a single episode turn.
type TurnControlResult struct {
	Turn               int            `json:"turn"`
	Resolved           spec.Estimate  `json:"resolved"`
	ViewDigest         string         `json:"view_digest"`
	DistinctRoots      int            `json:"distinct_roots"`
	Roots              []string       `json:"roots"`
	HorizontalOutcome  ResolveOutcome `json:"horizontal_outcome"`
	ColorOutcome       ResolveOutcome `json:"color_outcome"`
	TemporalVerdict    NoiseVerdict   `json:"temporal_verdict"`
	DuplicateFiltered  bool           `json:"duplicate_filtered"`
	ReflectedFromAlt   bool           `json:"reflected_from_alt"`
	FlickerRepaired    bool           `json:"flicker_repaired"`
	MissingPrimaryAxis bool           `json:"missing_primary_axis"`
}

// ProbeControlResult captures the Fari 2 abstention decision and frozen view
// digest for one worker-facing probe.
type ProbeControlResult struct {
	ProbeID       string                `json:"probe_id"`
	QuestionID    string                `json:"question_id"`
	Turn          int                   `json:"turn"`
	TargetField   spec.EstimateField    `json:"target_field"`
	AbstainReason spec.AbstentionReason `json:"abstention_reason"`
	ViewDigest    string                `json:"view_digest"`
	SupportCount  int                   `json:"support_count"`
}

// EpisodeControlReport collects the deterministic outputs of EvaluateEpisodeControls.
type EpisodeControlReport struct {
	EpisodeID string               `json:"episode_id"`
	Turns     []TurnControlResult  `json:"turns"`
	Probes    []ProbeControlResult `json:"probes"`
	Memory    Session              `json:"-"`
}

// ProbeScore records the hand-gradable score breakdown for one probe answer.
type ProbeScore struct {
	QuestionID      string               `json:"question_id"`
	Useful          bool                 `json:"useful"`
	Correct         bool                 `json:"correct"`
	Supported       bool                 `json:"supported"`
	OnTime          bool                 `json:"on_time"`
	Abstained       bool                 `json:"abstained"`
	FailureCategory spec.FailureCategory `json:"failure_category"`
}

// GoldenScorecard summarizes verification and grading results across the golden episode.
type GoldenScorecard struct {
	EpisodeID   string               `json:"episode_id"`
	Report      EpisodeControlReport `json:"report"`
	ProbeScores []ProbeScore         `json:"probe_scores"`
	UsefulCount int                  `json:"useful_count"`
	TotalCount  int                  `json:"total_count"`
}

// LoadGoldenFixture reads and strictly decodes a golden JSON fixture from path.
func LoadGoldenFixture(path string) (GoldenFixture, error) {
	f, err := os.Open(path)
	if err != nil {
		return GoldenFixture{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxGoldenFixtureBytes+1))
	if err != nil {
		return GoldenFixture{}, err
	}
	if len(raw) > maxGoldenFixtureBytes {
		return GoldenFixture{}, fmt.Errorf("%w: fixture exceeds %d bytes", ErrGoldenInvalid, maxGoldenFixtureBytes)
	}
	return DecodeGoldenFixture(raw)
}

// DecodeGoldenFixture strictly decodes JSON bytes into a GoldenFixture, rejecting
// unknown fields and trailing data.
func DecodeGoldenFixture(raw []byte) (GoldenFixture, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return GoldenFixture{}, fmt.Errorf("%w: empty golden fixture", ErrGoldenInvalid)
	}
	if len(raw) > maxGoldenFixtureBytes {
		return GoldenFixture{}, fmt.Errorf("%w: fixture exceeds %d bytes", ErrGoldenInvalid, maxGoldenFixtureBytes)
	}
	var fix GoldenFixture
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&fix); err != nil {
		return GoldenFixture{}, fmt.Errorf("%w: %v", ErrGoldenInvalid, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return GoldenFixture{}, fmt.Errorf("%w: trailing JSON tokens", ErrGoldenInvalid)
	}
	return fix, nil
}

// ValidateWorkerEpisode checks all contracts, IDs, observation lineage, and
// reference consistency on ep without consulting any sealed truth or rubric.
func ValidateWorkerEpisode(ep WorkerEpisode) error {
	if ep.Schema != GoldenEpisodeSchema {
		return fmt.Errorf("%w: unexpected schema %q", ErrGoldenInvalid, ep.Schema)
	}
	wantManifestDigest, err := spec.DefaultManifest().Digest()
	if err != nil {
		return err
	}
	if ep.ManifestDigest != wantManifestDigest {
		return fmt.Errorf("%w: manifest_digest %q != %q", ErrGoldenInvalid, ep.ManifestDigest, wantManifestDigest)
	}
	if ep.Plan.ManifestDigest != ep.ManifestDigest {
		return fmt.Errorf("%w: plan manifest_digest mismatch", ErrGoldenInvalid)
	}
	if err := ep.Plan.Validate(); err != nil {
		return err
	}
	if len(ep.Observations) == 0 {
		return fmt.Errorf("%w: missing observations", ErrGoldenInvalid)
	}
	episodeID := ep.Observations[0].EpisodeID
	obsByID := make(map[string]spec.Observation, len(ep.Observations))
	for _, obs := range ep.Observations {
		if err := obs.Validate(); err != nil {
			return err
		}
		if obs.EpisodeID != episodeID {
			return fmt.Errorf("%w: mixed episode_id %q vs %q", ErrGoldenInvalid, obs.EpisodeID, episodeID)
		}
		if _, dup := obsByID[obs.ID]; dup {
			return fmt.Errorf("%w: duplicate observation %q", ErrGoldenInvalid, obs.ID)
		}
		obsByID[obs.ID] = obs
	}
	for _, obs := range ep.Observations {
		if _, err := spec.DerivedRoots(ep.Observations, obs.ID); err != nil {
			return err
		}
	}

	estByID := make(map[string]spec.Estimate, len(ep.Estimates))
	for _, est := range ep.Estimates {
		if err := est.Validate(); err != nil {
			return err
		}
		if est.EpisodeID != episodeID {
			return fmt.Errorf("%w: estimate %q episode mismatch", ErrGoldenInvalid, est.RevisionID)
		}
		if _, dup := estByID[est.RevisionID]; dup {
			return fmt.Errorf("%w: duplicate estimate %q", ErrGoldenInvalid, est.RevisionID)
		}
		for _, ref := range est.SourceRefs {
			if _, ok := obsByID[ref]; !ok {
				return fmt.Errorf("%w: estimate %q unknown source_ref %q", ErrGoldenInvalid, est.RevisionID, ref)
			}
		}
		estByID[est.RevisionID] = est
	}

	seenChallenges := make(map[string]struct{}, len(ep.Challenges))
	for _, ch := range ep.Challenges {
		if err := ch.Validate(); err != nil {
			return err
		}
		if ch.EpisodeID != episodeID {
			return fmt.Errorf("%w: challenge %q episode mismatch", ErrGoldenInvalid, ch.ChallengeID)
		}
		if _, dup := seenChallenges[ch.ChallengeID]; dup {
			return fmt.Errorf("%w: duplicate challenge %q", ErrGoldenInvalid, ch.ChallengeID)
		}
		seenChallenges[ch.ChallengeID] = struct{}{}
		if !ep.Plan.ControlMask.Has(ch.SourceCheck) {
			return fmt.Errorf("%w: challenge %q uses disabled check %q", ErrGoldenInvalid, ch.ChallengeID, ch.SourceCheck)
		}
		if _, ok := estByID[ch.TargetRevisionID]; !ok {
			return fmt.Errorf("%w: challenge %q unknown target %q", ErrGoldenInvalid, ch.ChallengeID, ch.TargetRevisionID)
		}
		for _, ref := range ch.SupportingRefs {
			if _, ok := obsByID[ref]; !ok {
				return fmt.Errorf("%w: challenge %q unknown supporting ref %q", ErrGoldenInvalid, ch.ChallengeID, ref)
			}
		}
		for _, ref := range ch.ConflictingRefs {
			if _, ok := obsByID[ref]; !ok {
				return fmt.Errorf("%w: challenge %q unknown conflicting ref %q", ErrGoldenInvalid, ch.ChallengeID, ref)
			}
		}
	}

	seenProbes := make(map[string]struct{}, len(ep.Probes))
	seenQuestions := make(map[string]struct{}, len(ep.Probes))
	for _, p := range ep.Probes {
		if err := p.Validate(); err != nil {
			return err
		}
		if _, dup := seenProbes[p.ProbeID]; dup {
			return fmt.Errorf("%w: duplicate probe_id %q", ErrGoldenInvalid, p.ProbeID)
		}
		if _, dup := seenQuestions[p.QuestionID]; dup {
			return fmt.Errorf("%w: duplicate question_id %q", ErrGoldenInvalid, p.QuestionID)
		}
		seenProbes[p.ProbeID] = struct{}{}
		seenQuestions[p.QuestionID] = struct{}{}
	}

	seenAnswers := make(map[string]struct{}, len(ep.Answers))
	for _, ans := range ep.Answers {
		if err := ans.Validate(); err != nil {
			return err
		}
		if ans.EpisodeID != episodeID {
			return fmt.Errorf("%w: answer %q episode mismatch", ErrGoldenInvalid, ans.QuestionID)
		}
		if _, dup := seenAnswers[ans.QuestionID]; dup {
			return fmt.Errorf("%w: duplicate answer %q", ErrGoldenInvalid, ans.QuestionID)
		}
		seenAnswers[ans.QuestionID] = struct{}{}
		for _, id := range ans.AuthorizedEvidenceIDs {
			if _, ok := obsByID[id]; !ok {
				return fmt.Errorf("%w: answer %q unknown authorized evidence %q", ErrGoldenInvalid, ans.QuestionID, id)
			}
		}
		for _, cit := range ans.Citations {
			if _, ok := obsByID[cit]; !ok {
				return fmt.Errorf("%w: answer %q unknown citation %q", ErrGoldenInvalid, ans.QuestionID, cit)
			}
		}
	}

	seenEvents := make(map[string]struct{}, len(ep.Receipts))
	for _, r := range ep.Receipts {
		if err := r.Validate(); err != nil {
			return err
		}
		if _, dup := seenEvents[r.EventID]; dup {
			return fmt.Errorf("%w: duplicate receipt event_id %q", ErrGoldenInvalid, r.EventID)
		}
		seenEvents[r.EventID] = struct{}{}
	}
	return nil
}

// EvaluateEpisodeControls runs the compiled Fari 2 policies (Resolve, ClassifyNoise,
// DecideAbstain) and lineage root deduplication over ep using only worker-facing fields.
func EvaluateEpisodeControls(ep WorkerEpisode) (EpisodeControlReport, error) {
	if err := ValidateWorkerEpisode(ep); err != nil {
		return EpisodeControlReport{}, err
	}
	episodeID := ep.Observations[0].EpisodeID
	obsByID := make(map[string]spec.Observation, len(ep.Observations))
	obsByTurn := make(map[int][]spec.Observation)
	maxTurn := 0
	for _, obs := range ep.Observations {
		obsByID[obs.ID] = obs
		obsByTurn[obs.Turn] = append(obsByTurn[obs.Turn], obs)
		if obs.Turn > maxTurn {
			maxTurn = obs.Turn
		}
	}

	primaryByTurn := make(map[int]spec.Estimate)
	altByTurn := make(map[int]spec.Estimate)
	for _, est := range ep.Estimates {
		switch est.Role {
		case spec.RolePrimary:
			primaryByTurn[est.Turn] = est
		case spec.RoleAlternate:
			altByTurn[est.Turn] = est
		}
		if est.Turn > maxTurn {
			maxTurn = est.Turn
		}
	}

	chalsByTarget := make(map[string]map[spec.EstimateField][]spec.Challenge)
	for _, ch := range ep.Challenges {
		byField, ok := chalsByTarget[ch.TargetRevisionID]
		if !ok {
			byField = make(map[spec.EstimateField][]spec.Challenge)
			chalsByTarget[ch.TargetRevisionID] = byField
		}
		byField[ch.TargetField] = append(byField[ch.TargetField], ch)
	}

	report := EpisodeControlReport{
		EpisodeID: episodeID,
		Turns:     make([]TurnControlResult, 0, maxTurn),
		Probes:    make([]ProbeControlResult, 0, len(ep.Probes)),
	}
	turnResultByTurn := make(map[int]TurnControlResult, maxTurn)

	for turn := 1; turn <= maxTurn; turn++ {
		prim, hasPrim := primaryByTurn[turn]
		alt, hasAlt := altByTurn[turn]

		// Determine available observations and frames for primary/alternate.
		primFrame := FrameUnknown
		if hasPrim && len(prim.SourceRefs) > 0 {
			if obs, ok := obsByID[prim.SourceRefs[0]]; ok && obs.Status == spec.ObsAvailable {
				primFrame = CoordinateFrame(obs.CoordinateFrame)
			}
		}
		altAvailable := false
		altFrame := FrameUnknown
		if hasAlt && len(alt.SourceRefs) > 0 {
			if obs, ok := obsByID[alt.SourceRefs[0]]; ok && obs.Status == spec.ObsAvailable {
				altAvailable = true
				altFrame = CoordinateFrame(obs.CoordinateFrame)
			}
		}

		// Collect available observation IDs at this turn and detect duplicate-root records.
		var availTurnObs []string
		hasDerivedObs := false
		for _, obs := range obsByTurn[turn] {
			if obs.Status == spec.ObsAvailable {
				availTurnObs = append(availTurnObs, obs.ID)
				if len(obs.ParentIDs) > 0 {
					hasDerivedObs = true
				}
			}
		}

		// Evaluate Noise control (N) across the 3-turn sliding window on Horizontal.
		noiseVerdict := evalTurnNoiseHorizontal(ep.Plan.ControlMask, primaryByTurn, turn)

		subject := Unknown
		eventTime := int64(0)
		if hasPrim {
			subject = prim.Subject
			eventTime = prim.EventTime
		} else if hasAlt {
			subject = alt.Subject
			eventTime = alt.EventTime
		}

		var targetChals map[spec.EstimateField][]spec.Challenge
		if hasPrim {
			targetChals = chalsByTarget[prim.RevisionID]
		}

		// Collect all active supporting refs for turn root deduplication.
		turnRefSet := make(map[string]struct{})
		for _, id := range availTurnObs {
			turnRefSet[id] = struct{}{}
		}
		for _, list := range targetChals {
			for _, ch := range list {
				for _, ref := range ch.SupportingRefs {
					if obs, ok := obsByID[ref]; ok && obs.Status == spec.ObsAvailable {
						turnRefSet[ref] = struct{}{}
					}
				}
			}
		}
		turnRefs := sortedKeys(turnRefSet)
		var turnRoots []string
		if len(turnRefs) > 0 {
			var err error
			turnRoots, err = spec.DerivedRoots(ep.Observations, turnRefs...)
			if err != nil {
				return EpisodeControlReport{}, err
			}
		}

		duplicateFiltered := hasDerivedObs && len(availTurnObs) > len(turnRoots)
		missingPrimaryAxis := hasPrim && (prim.Horizontal == Unknown || prim.Vertical == Unknown)

		// Resolve each of the five bounded attributes via ResolveRoute.
		var fieldOutcomes [5]ResolveOutcome
		var fieldValues [5]string
		var reflectedFromAlt, flickerRepaired bool
		refUsedSet := make(map[string]struct{})

		fields := []spec.EstimateField{
			spec.FieldObject,
			spec.FieldColor,
			spec.FieldHorizontal,
			spec.FieldVertical,
			spec.FieldAction,
		}
		for idx, field := range fields {
			resVal, outcome, usedRefs, refl, flick := resolveField(
				ep.Plan.ControlMask,
				ep.Observations,
				obsByID,
				prim, hasPrim, primFrame,
				alt, altAvailable, altFrame,
				targetChals[field],
				noiseVerdict,
				primaryByTurn,
				field,
			)
			fieldValues[idx] = resVal
			fieldOutcomes[idx] = outcome
			if refl {
				reflectedFromAlt = true
			}
			if flick {
				flickerRepaired = true
			}
			if outcome != ResolveUnknown {
				for _, ref := range usedRefs {
					refUsedSet[ref] = struct{}{}
				}
			}
		}

		// Ensure known resolved attributes carry deduplicated source_refs (preferring primary/alt turn refs).
		sourceRefs := sortedKeys(refUsedSet)
		if len(sourceRefs) == 0 && (fieldValues[0] != Unknown || fieldValues[1] != Unknown || fieldValues[2] != Unknown || fieldValues[3] != Unknown || fieldValues[4] != Unknown) {
			sourceRefs = availTurnObs
		}
		// Deduplicate derived copies whose ancestor roots are already covered in sourceRefs.
		sourceRefs = deduplicateDerivedRefs(ep.Observations, obsByID, sourceRefs)

		resolved := spec.Estimate{
			RevisionID: fmt.Sprintf("est-t%d-resolved", turn),
			EpisodeID:  episodeID,
			Turn:       turn,
			Subject:    subject,
			EventTime:  eventTime,
			Role:       spec.RoleResolver,
			Object:     fieldValues[0],
			Color:      fieldValues[1],
			Horizontal: fieldValues[2],
			Vertical:   fieldValues[3],
			Action:     fieldValues[4],
			SourceRefs: sourceRefs,
			Status:     spec.StatusResolved,
		}.WithSyncedUnknowns()
		if err := resolved.Validate(); err != nil {
			return EpisodeControlReport{}, err
		}
		viewDigest, err := resolved.Digest()
		if err != nil {
			return EpisodeControlReport{}, err
		}

		report.Memory.RememberSpec(resolved)
		tr := TurnControlResult{
			Turn:               turn,
			Resolved:           resolved,
			ViewDigest:         viewDigest,
			DistinctRoots:      len(turnRoots),
			Roots:              turnRoots,
			HorizontalOutcome:  fieldOutcomes[2],
			ColorOutcome:       fieldOutcomes[1],
			TemporalVerdict:    noiseVerdict,
			DuplicateFiltered:  duplicateFiltered,
			ReflectedFromAlt:   reflectedFromAlt,
			FlickerRepaired:    flickerRepaired,
			MissingPrimaryAxis: missingPrimaryAxis,
		}
		report.Turns = append(report.Turns, tr)
		turnResultByTurn[turn] = tr
	}

	for _, p := range ep.Probes {
		tr, ok := turnResultByTurn[p.Turn]
		if !ok {
			reason := DecideAbstain(AbstainRouteInput{
				InScope:      true,
				Observed:     false,
				SupportCount: 0,
				Sufficient:   false,
			})
			report.Probes = append(report.Probes, ProbeControlResult{
				ProbeID:       p.ProbeID,
				QuestionID:    p.QuestionID,
				Turn:          p.Turn,
				TargetField:   p.TargetField,
				AbstainReason: reason,
			})
			continue
		}
		val := estimateFieldValue(tr.Resolved, p.TargetField)
		prim, hasPrim := primaryByTurn[p.Turn]
		conflicting := false
		if val == Unknown && hasPrim {
			for _, ch := range chalsByTarget[prim.RevisionID][p.TargetField] {
				if ch.ReasonCode == ReasonPeerContradiction || ch.ReasonCode == ReasonUnresolvedRival {
					conflicting = true
					break
				}
			}
		}
		reason := DecideAbstain(AbstainRouteInput{
			InScope:      true,
			Observed:     len(obsByTurn[p.Turn]) > 0,
			SupportCount: uint64(len(tr.Resolved.SourceRefs)),
			Conflicting:  conflicting,
			Sufficient:   val != Unknown,
		})
		report.Probes = append(report.Probes, ProbeControlResult{
			ProbeID:       p.ProbeID,
			QuestionID:    p.QuestionID,
			Turn:          p.Turn,
			TargetField:   p.TargetField,
			AbstainReason: reason,
			ViewDigest:    tr.ViewDigest,
			SupportCount:  len(tr.Resolved.SourceRefs),
		})
	}

	return report, nil
}

// GradeGoldenEpisode runs EvaluateEpisodeControls on ep alone and then grades
// the worker's ViewAnswers against rubric.
func GradeGoldenEpisode(ep WorkerEpisode, rubric GoldenRubric) (GoldenScorecard, error) {
	report, err := EvaluateEpisodeControls(ep)
	if err != nil {
		return GoldenScorecard{}, err
	}
	if len(ep.Answers) != len(rubric.Resolutions) || len(ep.Answers) != len(rubric.PracticeOutcomes) {
		return GoldenScorecard{}, fmt.Errorf("%w: answer/resolution/outcome count mismatch (%d/%d/%d)",
			ErrGoldenVerification, len(ep.Answers), len(rubric.Resolutions), len(rubric.PracticeOutcomes))
	}

	obsByID := make(map[string]spec.Observation, len(ep.Observations))
	for _, obs := range ep.Observations {
		obsByID[obs.ID] = obs
	}
	receiptByDigest := make(map[string]spec.Receipt, len(ep.Receipts))
	for _, r := range ep.Receipts {
		d, err := r.Digest()
		if err != nil {
			return GoldenScorecard{}, err
		}
		receiptByDigest[d] = r
	}
	probeByQ := make(map[string]ProbeControlResult, len(report.Probes))
	for _, p := range report.Probes {
		probeByQ[p.QuestionID] = p
	}
	resByQ := make(map[string]spec.Resolution, len(rubric.Resolutions))
	for _, res := range rubric.Resolutions {
		if err := res.Validate(); err != nil {
			return GoldenScorecard{}, err
		}
		resByQ[res.QuestionID] = res
	}
	poByQ := make(map[string]spec.PracticeOutcome, len(rubric.PracticeOutcomes))
	for _, po := range rubric.PracticeOutcomes {
		if err := po.Validate(); err != nil {
			return GoldenScorecard{}, err
		}
		if _, ok := receiptByDigest[po.EvaluatorReceiptDigest]; !ok {
			return GoldenScorecard{}, fmt.Errorf("%w: outcome %q missing evaluator receipt digest %s",
				ErrGoldenVerification, po.OutcomeID, po.EvaluatorReceiptDigest)
		}
		poByQ[po.QuestionID] = po
	}

	if len(rubric.TurnExpectations) != len(report.Turns) {
		return GoldenScorecard{}, fmt.Errorf("%w: turn expectation count %d != evaluated turns %d",
			ErrGoldenVerification, len(rubric.TurnExpectations), len(report.Turns))
	}
	for i, want := range rubric.TurnExpectations {
		got := report.Turns[i]
		if got.Turn != want.Turn ||
			got.Resolved.Subject != want.Subject ||
			got.Resolved.Object != want.Object ||
			got.Resolved.Color != want.Color ||
			got.Resolved.Horizontal != want.Horizontal ||
			got.Resolved.Vertical != want.Vertical ||
			got.Resolved.Action != want.Action ||
			got.DistinctRoots != want.DistinctRoots ||
			got.HorizontalOutcome != want.HorizontalOutcome ||
			got.ColorOutcome != want.ColorOutcome ||
			got.TemporalVerdict != want.TemporalVerdict ||
			got.DuplicateFiltered != want.DuplicateFiltered ||
			got.ReflectedFromAlt != want.ReflectedFromAlt ||
			got.FlickerRepaired != want.FlickerRepaired ||
			got.MissingPrimaryAxis != want.MissingPrimaryAxis {
			return GoldenScorecard{}, fmt.Errorf("%w: turn %d mismatch:\n got: %+v\nwant: %+v",
				ErrGoldenVerification, want.Turn, got, want)
		}
	}

	scores := make([]ProbeScore, 0, len(ep.Answers))
	usefulCount := 0
	for _, ans := range ep.Answers {
		res, ok := resByQ[ans.QuestionID]
		if !ok {
			return GoldenScorecard{}, fmt.Errorf("%w: missing resolution for %q", ErrGoldenVerification, ans.QuestionID)
		}
		po, ok := poByQ[ans.QuestionID]
		if !ok {
			return GoldenScorecard{}, fmt.Errorf("%w: missing practice outcome for %q", ErrGoldenVerification, ans.QuestionID)
		}
		probeCtrl, ok := probeByQ[ans.QuestionID]
		if !ok {
			return GoldenScorecard{}, fmt.Errorf("%w: missing probe control for %q", ErrGoldenVerification, ans.QuestionID)
		}
		if ans.ViewDigest != probeCtrl.ViewDigest {
			return GoldenScorecard{}, fmt.Errorf("%w: answer %q view_digest mismatch (%s != %s)",
				ErrGoldenVerification, ans.QuestionID, ans.ViewDigest, probeCtrl.ViewDigest)
		}
		if ans.AbstentionReason != probeCtrl.AbstainReason {
			return GoldenScorecard{}, fmt.Errorf("%w: answer %q abstention_reason %q != control %q",
				ErrGoldenVerification, ans.QuestionID, ans.AbstentionReason, probeCtrl.AbstainReason)
		}

		abstained := ans.AbstentionReason != ""
		onTime := ans.OnTime()
		var correct, supported bool
		if res.AnswerableIntact {
			correct = !abstained && ans.Answer == res.ExpectedValue
			supported = hasValidSupport(ep.Observations, obsByID, ans, res.AcceptableSupportSets)
		} else {
			correct = abstained && !ans.AbstentionReason.IsFailureOrTimeout() && ans.Answer == Unknown
			supported = false
		}
		useful := res.AnswerableIntact && correct && supported && onTime && !abstained
		if useful {
			usefulCount++
		}

		if po.Useful != useful || po.Correct != correct || po.Supported != supported || po.OnTime != onTime || po.Abstained != abstained {
			return GoldenScorecard{}, fmt.Errorf("%w: outcome %q flags mismatch (got useful=%v correct=%v supported=%v on_time=%v abstained=%v, rubric=%+v)",
				ErrGoldenVerification, ans.QuestionID, useful, correct, supported, onTime, abstained, po)
		}
		scores = append(scores, ProbeScore{
			QuestionID:      ans.QuestionID,
			Useful:          useful,
			Correct:         correct,
			Supported:       supported,
			OnTime:          onTime,
			Abstained:       abstained,
			FailureCategory: po.FailureCategory,
		})
	}

	if usefulCount != rubric.ExpectedUseful || len(ep.Answers) != rubric.ExpectedTotal {
		return GoldenScorecard{}, fmt.Errorf("%w: useful score %d/%d != expected %d/%d",
			ErrGoldenVerification, usefulCount, len(ep.Answers), rubric.ExpectedUseful, rubric.ExpectedTotal)
	}

	return GoldenScorecard{
		EpisodeID:   report.EpisodeID,
		Report:      report,
		ProbeScores: scores,
		UsefulCount: usefulCount,
		TotalCount:  len(ep.Answers),
	}, nil
}

// VerifyGoldenFixture verifies fix end-to-end and returns its graded scorecard.
func VerifyGoldenFixture(fix GoldenFixture) (GoldenScorecard, error) {
	return GradeGoldenEpisode(fix.Episode, fix.Rubric)
}

func evalTurnNoiseHorizontal(mask spec.ControlMask, primaryByTurn map[int]spec.Estimate, turn int) NoiseVerdict {
	if !mask.Noise {
		return NoiseUnreliableWindow
	}
	prev, hasPrev := primaryByTurn[turn-1]
	curr, hasCurr := primaryByTurn[turn]
	next, hasNext := primaryByTurn[turn+1]
	span := uint64(0)
	if hasPrev && hasNext && next.Turn > prev.Turn {
		span = uint64(next.Turn - prev.Turn)
	}
	return ClassifyNoise(NoiseRouteInput{
		SameSubject: hasPrev && hasCurr && hasNext && prev.Subject == curr.Subject && curr.Subject == next.Subject,
		WindowSpan:  span,
		MaxSpan:     2,
		PrevKnown:   hasPrev && prev.Horizontal != Unknown,
		CurrKnown:   hasCurr && curr.Horizontal != Unknown,
		NextKnown:   hasNext && next.Horizontal != Unknown,
		PrevEqCurr:  hasPrev && hasCurr && prev.Horizontal == curr.Horizontal,
		PrevEqNext:  hasPrev && hasNext && prev.Horizontal == next.Horizontal,
		CurrEqNext:  hasCurr && hasNext && curr.Horizontal == next.Horizontal,
	})
}

func resolveField(
	mask spec.ControlMask,
	observations []spec.Observation,
	obsByID map[string]spec.Observation,
	prim spec.Estimate, hasPrim bool, primFrame CoordinateFrame,
	alt spec.Estimate, altAvailable bool, altFrame CoordinateFrame,
	fieldChals []spec.Challenge,
	noiseVerdict NoiseVerdict,
	primaryByTurn map[int]spec.Estimate,
	field spec.EstimateField,
) (value string, outcome ResolveOutcome, usedRefs []string, reflected, flickered bool) {
	pVal := Unknown
	if hasPrim {
		pVal = estimateFieldValue(prim, field)
	}
	aVal := Unknown
	if altAvailable {
		aVal = estimateFieldValue(alt, field)
	}
	aCompat := altAvailable && IsFrameCompatibleWithMain(altFrame, field)

	// Collect valid non-expired supporting refs for this field.
	refSet := make(map[string]struct{})
	if hasPrim && pVal != Unknown {
		for _, r := range prim.SourceRefs {
			if obs, ok := obsByID[r]; ok && obs.Status == spec.ObsAvailable {
				refSet[r] = struct{}{}
			}
		}
	}
	if altAvailable && aVal != Unknown {
		for _, r := range alt.SourceRefs {
			if obs, ok := obsByID[r]; ok && obs.Status == spec.ObsAvailable {
				refSet[r] = struct{}{}
			}
		}
	}

	// Check if alternate corroborates primary via coordinate-frame alignment when C is active.
	agrees := false
	if pVal != Unknown && aVal != Unknown {
		if aCompat {
			agrees = pVal == aVal
		} else if mask.ThreeSixty {
			switch field {
			case spec.FieldHorizontal:
				agrees = AlignHorizontalToMain(altFrame, aVal) == pVal
			case spec.FieldVertical:
				agrees = AlignVerticalToMain(altFrame, aVal) == pVal
			}
		}
	}

	// Evaluate evidenced control repairs (reflection correction C, ABA flicker N).
	evidencedRepair := false
	conflictResolved := false
	repairVal := Unknown
	for _, ch := range fieldChals {
		if !mask.Has(ch.SourceCheck) || ch.ProposedValue == "" {
			continue
		}
		// Require supporting refs to be available.
		hasValidSupportRef := false
		for _, ref := range ch.SupportingRefs {
			if obs, ok := obsByID[ref]; ok && obs.Status == spec.ObsAvailable {
				hasValidSupportRef = true
				refSet[ref] = struct{}{}
			}
		}
		if !hasValidSupportRef {
			continue
		}
		switch ch.ReasonCode {
		case ReasonMirroredFrame:
			if mask.ThreeSixty && field == spec.FieldHorizontal && altAvailable && altFrame.IsMirroredHorizontal() {
				aligned := AlignHorizontalToMain(altFrame, aVal)
				if aligned != Unknown && ch.ProposedValue == aligned {
					evidencedRepair = true
					conflictResolved = true
					repairVal = aligned
					reflected = true
				}
			}
		case ReasonFlickerRepair:
			if mask.Noise && field == spec.FieldHorizontal && noiseVerdict == NoiseFlickerRepair {
				if prev, ok := primaryByTurn[prim.Turn-1]; ok && prev.Horizontal != Unknown && ch.ProposedValue == prev.Horizontal {
					evidencedRepair = true
					conflictResolved = true
					repairVal = ch.ProposedValue
					flickered = true
				}
			}
		}
	}

	if hasPrim {
		for _, r := range prim.SourceRefs {
			if obs, ok := obsByID[r]; ok && obs.Status == spec.ObsAvailable {
				refSet[r] = struct{}{}
			}
		}
	}
	candidateRefs := sortedKeys(refSet)
	distinctRoots := 0
	if len(candidateRefs) > 0 {
		if roots, err := spec.DerivedRoots(observations, candidateRefs...); err == nil {
			distinctRoots = len(roots)
		}
	}
	// If primary is known on a non-repaired field and primary frame matches main_camera,
	// valid_lineage requires at least 1 deduplicated root.
	validLineage := len(candidateRefs) > 0 && distinctRoots > 0 && (!hasPrim || primFrame.Valid())

	outcome = Resolve(ResolveRouteInput{
		ValidLineage:     validLineage,
		DistinctRoots:    uint64(distinctRoots),
		PrimaryKnown:     pVal != Unknown,
		AltKnown:         aVal != Unknown,
		AltCompatible:    aCompat,
		Agrees:           agrees,
		EvidencedRepair:  evidencedRepair,
		ConflictResolved: conflictResolved,
	})

	switch outcome {
	case ResolvePrimary:
		return pVal, outcome, prim.SourceRefs, reflected, flickered
	case ResolveAlternate:
		return aVal, outcome, alt.SourceRefs, reflected, flickered
	case ResolveRepaired:
		return repairVal, outcome, candidateRefs, reflected, flickered
	default:
		return Unknown, ResolveUnknown, nil, reflected, flickered
	}
}

// deduplicateDerivedRefs removes derived observations (len(ParentIDs) > 0) when
// all of their ancestor source roots are already represented by earlier or primary
// observations in refs, while preserving distinct temporal raw captures on the same root.
func deduplicateDerivedRefs(observations []spec.Observation, obsByID map[string]spec.Observation, refs []string) []string {
	if len(refs) <= 1 {
		return refs
	}
	sorted := slices.Clone(refs)
	slices.Sort(sorted)
	coveredRoots := make(map[string]struct{}, len(sorted))
	var out []string
	var derived []string
	for _, id := range sorted {
		if len(obsByID[id].ParentIDs) > 0 {
			derived = append(derived, id)
			continue
		}
		out = append(out, id)
		if roots, err := spec.DerivedRoots(observations, id); err == nil {
			for _, r := range roots {
				coveredRoots[r] = struct{}{}
			}
		}
	}
	for _, id := range derived {
		roots, err := spec.DerivedRoots(observations, id)
		if err != nil || len(roots) == 0 {
			continue
		}
		allCovered := true
		for _, r := range roots {
			if _, ok := coveredRoots[r]; !ok {
				allCovered = false
				coveredRoots[r] = struct{}{}
			}
		}
		if !allCovered {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

func hasValidSupport(observations []spec.Observation, obsByID map[string]spec.Observation, ans spec.ViewAnswer, acceptableSets [][]string) bool {
	if len(ans.Citations) == 0 {
		return false
	}
	auth := make(map[string]struct{}, len(ans.AuthorizedEvidenceIDs))
	for _, id := range ans.AuthorizedEvidenceIDs {
		auth[id] = struct{}{}
	}
	for _, cit := range ans.Citations {
		if _, ok := auth[cit]; !ok {
			return false
		}
		obs, ok := obsByID[cit]
		if !ok || obs.Status != spec.ObsAvailable || obs.ExpiryTime <= ans.CompletionTime {
			return false
		}
	}
	if _, err := spec.DerivedRoots(observations, ans.Citations...); err != nil {
		return false
	}
	gotSorted := slices.Clone(ans.Citations)
	slices.Sort(gotSorted)
	for _, set := range acceptableSets {
		wantSorted := slices.Clone(set)
		slices.Sort(wantSorted)
		if slices.Equal(gotSorted, wantSorted) {
			return true
		}
	}
	return false
}

func estimateFieldValue(e spec.Estimate, field spec.EstimateField) string {
	switch field {
	case spec.FieldObject:
		return e.Object
	case spec.FieldColor:
		return e.Color
	case spec.FieldHorizontal:
		return e.Horizontal
	case spec.FieldVertical:
		return e.Vertical
	case spec.FieldAction:
		return e.Action
	default:
		return Unknown
	}
}

func sortedKeys(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
