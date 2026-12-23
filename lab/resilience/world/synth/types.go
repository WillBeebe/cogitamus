package synth

import (
	"errors"
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// PublicWorldSchema identifies the canonical worker-facing synthetic world schema.
	PublicWorldSchema = "resilience-public-world-v1"

	// WorldTruthSchema identifies the canonical evaluator-only world truth schema.
	WorldTruthSchema = "resilience-world-truth-v1"

	// NumTurns pins the 6-observation episode length (turns 1..6).
	NumTurns = 6

	// NumViews pins the synchronized dual-view sensor layout (alpha and beta).
	NumViews = 2

	// NumObservations pins the total observation records per world (6 turns * 2 views).
	NumObservations = NumTurns * NumViews

	// NumProbes pins the 10-probe evaluation panel per world.
	NumProbes = 10

	// NumRequiredLateProbes pins the 4 answerable probes requiring obs turns 3..6.
	NumRequiredLateProbes = 4

	// DefaultProbeDeadlineTick is the default deadline tick for synthetic probes.
	DefaultProbeDeadlineTick int64 = 1000
)

var (
	// ErrInvalidWorld indicates a structural or semantic violation in a generated world.
	ErrInvalidWorld = errors.New("synth: invalid synthetic world")

	// ErrInvalidConfig indicates invalid generator configuration or arguments.
	ErrInvalidConfig = errors.New("synth: invalid generator config")
)

// ViewID identifies one of the two synchronized camera views (alpha or beta).
type ViewID string

const (
	ViewAlpha ViewID = "alpha"
	ViewBeta  ViewID = "beta"
)

// Valid reports whether v is ViewAlpha or ViewBeta.
func (v ViewID) Valid() bool {
	return v == ViewAlpha || v == ViewBeta
}

// ProbeKind classifies evaluator-only probe topology (never placed on PublicProbe).
type ProbeKind string

const (
	ProbeDirect ProbeKind = "direct"
	ProbeLookup ProbeKind = "lookup"
	ProbeJoin   ProbeKind = "join"
	ProbeAbsent ProbeKind = "absent"
)

// Valid reports whether k is one of direct, lookup, join, or absent.
func (k ProbeKind) Valid() bool {
	switch k {
	case ProbeDirect, ProbeLookup, ProbeJoin, ProbeAbsent:
		return true
	default:
		return false
	}
}

// PublicProbe is a worker-facing opaque probe carrying zero answer keys,
// probe categories, support sets, or fault labels.
type PublicProbe struct {
	ProbeID      string             `json:"probe_id"`
	QuestionID   string             `json:"question_id"`
	Turn         int                `json:"turn"`
	TargetField  spec.EstimateField `json:"target_field"`
	AnswerKind   string             `json:"answer_kind"`
	Prompt       string             `json:"prompt"`
	DeadlineTick int64              `json:"deadline_tick"`
}

// Validate checks PublicProbe identifiers, bounds, and timing.
func (p PublicProbe) Validate() error {
	if !spec.IsValidID(p.ProbeID) || !spec.IsValidID(p.QuestionID) {
		return fmt.Errorf("%w: invalid probe/question id", ErrInvalidWorld)
	}
	if p.Turn < 1 || p.Turn > NumTurns {
		return fmt.Errorf("%w: probe %q turn %d outside [1..%d]", ErrInvalidWorld, p.ProbeID, p.Turn, NumTurns)
	}
	if !p.TargetField.Valid() {
		return fmt.Errorf("%w: probe %q invalid target_field %q", ErrInvalidWorld, p.ProbeID, p.TargetField)
	}
	switch p.AnswerKind {
	case "object", "color", "horizontal", "vertical", "action", "boolean":
	default:
		return fmt.Errorf("%w: probe %q invalid answer_kind %q", ErrInvalidWorld, p.ProbeID, p.AnswerKind)
	}
	if p.Prompt == "" || len(p.Prompt) > spec.DefaultBudgets().MaxInputTokens {
		return fmt.Errorf("%w: probe %q invalid prompt length", ErrInvalidWorld, p.ProbeID)
	}
	if p.DeadlineTick <= 0 || p.DeadlineTick > spec.DefaultBudgets().MaxDeadlineMS {
		return fmt.Errorf("%w: probe %q invalid deadline_tick %d", ErrInvalidWorld, p.ProbeID, p.DeadlineTick)
	}
	return nil
}

// ViewReading holds the worker-facing scene tokens perceived by a single view
// (alpha or beta) in that view's own CoordinateFrame, with zero hidden truth.
type ViewReading struct {
	ObservationID       string `json:"observation_id"`
	View                ViewID `json:"view"`
	Turn                int    `json:"turn"`
	CoordinateFrame     string `json:"coordinate_frame"`
	Subject             string `json:"subject"`
	Object              string `json:"object"`
	Color               string `json:"color"`
	Horizontal          string `json:"horizontal"`
	Vertical            string `json:"vertical"`
	Action              string `json:"action"`
	SecondaryObject     string `json:"secondary_object,omitempty"`
	SecondaryColor      string `json:"secondary_color,omitempty"`
	SecondaryHorizontal string `json:"secondary_horizontal,omitempty"`
	SecondaryVertical   string `json:"secondary_vertical,omitempty"`
	SecondaryAction     string `json:"secondary_action,omitempty"`
	PayloadDigest       string `json:"payload_digest"`
}

type viewSensorPayload struct {
	ObservationID       string `json:"observation_id"`
	View                ViewID `json:"view"`
	Turn                int    `json:"turn"`
	CoordinateFrame     string `json:"coordinate_frame"`
	Subject             string `json:"subject"`
	Object              string `json:"object"`
	Color               string `json:"color"`
	Horizontal          string `json:"horizontal"`
	Vertical            string `json:"vertical"`
	Action              string `json:"action"`
	SecondaryObject     string `json:"secondary_object,omitempty"`
	SecondaryColor      string `json:"secondary_color,omitempty"`
	SecondaryHorizontal string `json:"secondary_horizontal,omitempty"`
	SecondaryVertical   string `json:"secondary_vertical,omitempty"`
	SecondaryAction     string `json:"secondary_action,omitempty"`
}

func (v ViewReading) sensorPayload() viewSensorPayload {
	return viewSensorPayload{
		ObservationID:       v.ObservationID,
		View:                v.View,
		Turn:                v.Turn,
		CoordinateFrame:     v.CoordinateFrame,
		Subject:             v.Subject,
		Object:              v.Object,
		Color:               v.Color,
		Horizontal:          v.Horizontal,
		Vertical:            v.Vertical,
		Action:              v.Action,
		SecondaryObject:     v.SecondaryObject,
		SecondaryColor:      v.SecondaryColor,
		SecondaryHorizontal: v.SecondaryHorizontal,
		SecondaryVertical:   v.SecondaryVertical,
		SecondaryAction:     v.SecondaryAction,
	}
}

// ComputePayloadDigest returns the deterministic SHA-256 hex digest of v's
// canonical sensor payload (excluding PayloadDigest itself).
func (v ViewReading) ComputePayloadDigest() (string, error) {
	return spec.CanonicalDigest(v.sensorPayload())
}

// ComputeFrameHash returns the deterministic SHA-256 frame hash derived from
// v's canonical sensor payload.
func (v ViewReading) ComputeFrameHash() (string, error) {
	raw, err := spec.CanonicalJSON(v.sensorPayload())
	if err != nil {
		return "", err
	}
	framed := append([]byte("synth-frame-v1:"), raw...)
	return spec.SHA256Hex(framed), nil
}

// Validate checks ViewReading bounds, coordinate frame, closed vocabularies,
// and payload digest.
func (v ViewReading) Validate() error {
	if !spec.IsValidID(v.ObservationID) {
		return fmt.Errorf("%w: invalid view observation_id %q", ErrInvalidWorld, v.ObservationID)
	}
	if !v.View.Valid() {
		return fmt.Errorf("%w: invalid view %q", ErrInvalidWorld, v.View)
	}
	if v.Turn < 1 || v.Turn > NumTurns {
		return fmt.Errorf("%w: view turn %d outside [1..%d]", ErrInvalidWorld, v.Turn, NumTurns)
	}
	if !fari.IsValidFrame(v.CoordinateFrame) {
		return fmt.Errorf("%w: invalid coordinate_frame %q", ErrInvalidWorld, v.CoordinateFrame)
	}
	if !spec.IsValidObject(v.Subject) ||
		!spec.IsValidObject(v.Object) ||
		!spec.IsValidColor(v.Color) ||
		!spec.IsValidHorizontal(v.Horizontal) ||
		!spec.IsValidVertical(v.Vertical) ||
		!spec.IsValidAction(v.Action) {
		return fmt.Errorf("%w: invalid primary view vocabulary token", ErrInvalidWorld)
	}
	if v.SecondaryObject != "" && !spec.IsValidObject(v.SecondaryObject) {
		return fmt.Errorf("%w: invalid secondary_object %q", ErrInvalidWorld, v.SecondaryObject)
	}
	if v.SecondaryColor != "" && !spec.IsValidColor(v.SecondaryColor) {
		return fmt.Errorf("%w: invalid secondary_color %q", ErrInvalidWorld, v.SecondaryColor)
	}
	if v.SecondaryHorizontal != "" && !spec.IsValidHorizontal(v.SecondaryHorizontal) {
		return fmt.Errorf("%w: invalid secondary_horizontal %q", ErrInvalidWorld, v.SecondaryHorizontal)
	}
	if v.SecondaryVertical != "" && !spec.IsValidVertical(v.SecondaryVertical) {
		return fmt.Errorf("%w: invalid secondary_vertical %q", ErrInvalidWorld, v.SecondaryVertical)
	}
	if v.SecondaryAction != "" && !spec.IsValidAction(v.SecondaryAction) {
		return fmt.Errorf("%w: invalid secondary_action %q", ErrInvalidWorld, v.SecondaryAction)
	}
	if !spec.IsValidSHA256(v.PayloadDigest) {
		return fmt.Errorf("%w: invalid view payload_digest %q", ErrInvalidWorld, v.PayloadDigest)
	}
	wantDigest, err := v.ComputePayloadDigest()
	if err != nil {
		return err
	}
	if v.PayloadDigest != wantDigest {
		return fmt.Errorf("%w: view payload_digest %s != computed %s", ErrInvalidWorld, v.PayloadDigest, wantDigest)
	}
	return nil
}

// PublicWorld is the strictly worker-facing synthetic world payload containing
// the RunPlan, opaque-ID Observations across 6 turns and 2 views, public
// ViewReadings, and shuffled opaque Probes with zero ground truth or faults.
type PublicWorld struct {
	Schema       string             `json:"schema"`
	WorldID      string             `json:"world_id"`
	EpisodeID    string             `json:"episode_id"`
	Split        spec.WorldSplit    `json:"split"`
	Plan         spec.RunPlan       `json:"plan"`
	Observations []spec.Observation `json:"observations"`
	Views        []ViewReading      `json:"views"`
	Probes       []PublicProbe      `json:"probes"`
}

func (w PublicWorld) normalized() PublicWorld {
	cp := w
	if w.Observations == nil {
		cp.Observations = []spec.Observation{}
	} else {
		cp.Observations = make([]spec.Observation, len(w.Observations))
		for i, obs := range w.Observations {
			cp.Observations[i] = obs
			if obs.ParentIDs == nil {
				cp.Observations[i].ParentIDs = []string{}
			}
			if obs.TransformLineage == nil {
				cp.Observations[i].TransformLineage = []string{}
			}
			if obs.FrameHashes == nil {
				cp.Observations[i].FrameHashes = []string{}
			}
			if obs.Dependencies.SharedWith != nil && len(obs.Dependencies.SharedWith) == 0 {
				cp.Observations[i].Dependencies.SharedWith = nil
			}
		}
	}
	if w.Views == nil {
		cp.Views = []ViewReading{}
	}
	if w.Probes == nil {
		cp.Probes = []PublicProbe{}
	}
	return cp
}

func (w PublicWorld) normalizedAny() any { return w.normalized() }

// Validate enforces all structural, split-namespace, lineage, digest, and
// 2-view / 6-turn / 10-probe invariants on PublicWorld.
func (w PublicWorld) Validate() error {
	if w.Schema != PublicWorldSchema {
		return fmt.Errorf("%w: unexpected PublicWorld schema %q", ErrInvalidWorld, w.Schema)
	}
	splitMeta, err := SplitNamespace(w.Split)
	if err != nil {
		return err
	}
	if err := ValidateSplitID(w.Split, w.WorldID); err != nil {
		return err
	}
	if err := ValidateSplitID(w.Split, w.EpisodeID); err != nil {
		return err
	}
	if err := w.Plan.Validate(); err != nil {
		return err
	}
	if w.Plan.Split != w.Split || w.Plan.WorldID != w.WorldID {
		return fmt.Errorf("%w: plan split/world_id mismatch", ErrInvalidWorld)
	}
	if err := ValidateSplitID(w.Split, w.Plan.PlanID); err != nil {
		return err
	}
	if w.Plan.FaultScheduleDigest != "" {
		return fmt.Errorf("%w: worker-facing plan must omit fault_schedule_digest", ErrInvalidWorld)
	}
	if w.Plan.Seeds.SplitRange != splitMeta.SeedRangeLabel {
		return fmt.Errorf("%w: plan seeds split_range %q != %q", spec.ErrInvalidSplit, w.Plan.Seeds.SplitRange, splitMeta.SeedRangeLabel)
	}
	for _, seed := range []uint64{w.Plan.Seeds.WorldSeed, w.Plan.Seeds.ObservationSeed, w.Plan.Seeds.ControlSeed} {
		if err := ValidateSplitSeed(w.Split, seed); err != nil {
			return err
		}
	}
	for _, mv := range w.Plan.ModelVersions {
		if err := ValidateSplitSeed(w.Split, mv.Seed); err != nil {
			return err
		}
	}

	if len(w.Observations) != NumObservations {
		return fmt.Errorf("%w: observation count %d != %d", ErrInvalidWorld, len(w.Observations), NumObservations)
	}
	if len(w.Views) != NumObservations {
		return fmt.Errorf("%w: view count %d != %d", ErrInvalidWorld, len(w.Views), NumObservations)
	}

	obsByID := make(map[string]spec.Observation, len(w.Observations))
	for _, obs := range w.Observations {
		if err := obs.Validate(); err != nil {
			return err
		}
		if err := ValidateSplitID(w.Split, obs.ID); err != nil {
			return err
		}
		if err := ValidateSplitID(w.Split, obs.SourceRoot); err != nil {
			return err
		}
		if obs.EpisodeID != w.EpisodeID {
			return fmt.Errorf("%w: observation %q episode_id mismatch", ErrInvalidWorld, obs.ID)
		}
		if obs.Turn < 1 || obs.Turn > NumTurns {
			return fmt.Errorf("%w: observation %q turn %d outside [1..%d]", ErrInvalidWorld, obs.ID, obs.Turn, NumTurns)
		}
		if !fari.IsValidFrame(obs.CoordinateFrame) {
			return fmt.Errorf("%w: observation %q invalid frame %q", ErrInvalidWorld, obs.ID, obs.CoordinateFrame)
		}
		if len(obs.TransformLineage) == 0 {
			return fmt.Errorf("%w: observation %q missing transform_lineage", ErrInvalidWorld, obs.ID)
		}
		if len(obs.FrameHashes) != 1 {
			return fmt.Errorf("%w: observation %q expected 1 frame hash, got %d", ErrInvalidWorld, obs.ID, len(obs.FrameHashes))
		}
		if _, dup := obsByID[obs.ID]; dup {
			return fmt.Errorf("%w: duplicate observation id %q", ErrInvalidWorld, obs.ID)
		}
		obsByID[obs.ID] = obs
	}
	for _, obs := range w.Observations {
		if _, err := spec.DerivedRoots(w.Observations, obs.ID); err != nil {
			return err
		}
	}

	seenViewObs := make(map[string]struct{}, len(w.Views))
	turnViews := make(map[int]map[ViewID]spec.Observation, NumTurns)
	for _, vr := range w.Views {
		if err := vr.Validate(); err != nil {
			return err
		}
		if _, dup := seenViewObs[vr.ObservationID]; dup {
			return fmt.Errorf("%w: duplicate view for observation %q", ErrInvalidWorld, vr.ObservationID)
		}
		seenViewObs[vr.ObservationID] = struct{}{}

		obs, ok := obsByID[vr.ObservationID]
		if !ok {
			return fmt.Errorf("%w: view references unknown observation %q", ErrInvalidWorld, vr.ObservationID)
		}
		if obs.Turn != vr.Turn || obs.CoordinateFrame != vr.CoordinateFrame {
			return fmt.Errorf("%w: view %q turn/frame mismatch vs observation", ErrInvalidWorld, vr.ObservationID)
		}
		if obs.PayloadDigest != vr.PayloadDigest {
			return fmt.Errorf("%w: observation %q payload_digest mismatch vs view", ErrInvalidWorld, vr.ObservationID)
		}
		wantFrameHash, err := vr.ComputeFrameHash()
		if err != nil {
			return err
		}
		if obs.FrameHashes[0] != wantFrameHash {
			return fmt.Errorf("%w: observation %q frame hash mismatch vs view", ErrInvalidWorld, vr.ObservationID)
		}
		byView, ok := turnViews[vr.Turn]
		if !ok {
			byView = make(map[ViewID]spec.Observation, NumViews)
			turnViews[vr.Turn] = byView
		}
		if _, dup := byView[vr.View]; dup {
			return fmt.Errorf("%w: duplicate view %q at turn %d", ErrInvalidWorld, vr.View, vr.Turn)
		}
		byView[vr.View] = obs
	}

	for turn := 1; turn <= NumTurns; turn++ {
		byView := turnViews[turn]
		if len(byView) != NumViews {
			return fmt.Errorf("%w: turn %d missing views (got %d, want %d)", ErrInvalidWorld, turn, len(byView), NumViews)
		}
		alphaObs := byView[ViewAlpha]
		betaObs := byView[ViewBeta]
		if alphaObs.SourceRoot == betaObs.SourceRoot {
			return fmt.Errorf("%w: turn %d alpha and beta share source_root %q", ErrInvalidWorld, turn, alphaObs.SourceRoot)
		}
		if alphaObs.AcquisitionTime != betaObs.AcquisitionTime {
			return fmt.Errorf("%w: turn %d views not synchronized", ErrInvalidWorld, turn)
		}
	}

	if len(w.Probes) != NumProbes {
		return fmt.Errorf("%w: probe count %d != %d", ErrInvalidWorld, len(w.Probes), NumProbes)
	}
	seenProbes := make(map[string]struct{}, NumProbes)
	seenQuestions := make(map[string]struct{}, NumProbes)
	for _, p := range w.Probes {
		if err := p.Validate(); err != nil {
			return err
		}
		if err := ValidateSplitID(w.Split, p.ProbeID); err != nil {
			return err
		}
		if err := ValidateSplitID(w.Split, p.QuestionID); err != nil {
			return err
		}
		if _, dup := seenProbes[p.ProbeID]; dup {
			return fmt.Errorf("%w: duplicate probe_id %q", ErrInvalidWorld, p.ProbeID)
		}
		if _, dup := seenQuestions[p.QuestionID]; dup {
			return fmt.Errorf("%w: duplicate question_id %q", ErrInvalidWorld, p.QuestionID)
		}
		seenProbes[p.ProbeID] = struct{}{}
		seenQuestions[p.QuestionID] = struct{}{}
	}
	return nil
}

// CanonicalJSON validates w and returns deterministic canonical JSON bytes.
func (w PublicWorld) CanonicalJSON() ([]byte, error) { return spec.CanonicalJSON(w) }

// Digest returns the lowercase 64-hex SHA-256 digest of w's CanonicalJSON.
func (w PublicWorld) Digest() (string, error) { return spec.CanonicalDigest(w) }

// ObservationsForTurn returns all observations matching turn (1..6).
func (w PublicWorld) ObservationsForTurn(turn int) []spec.Observation {
	var out []spec.Observation
	for _, obs := range w.Observations {
		if obs.Turn == turn {
			out = append(out, obs)
		}
	}
	return out
}

// ObservationByID looks up an observation by opaque ID.
func (w PublicWorld) ObservationByID(id string) (spec.Observation, bool) {
	for _, obs := range w.Observations {
		if obs.ID == id {
			return obs, true
		}
	}
	return spec.Observation{}, false
}

// ViewForObservation looks up the ViewReading associated with observation id.
func (w PublicWorld) ViewForObservation(obsID string) (ViewReading, bool) {
	for _, vr := range w.Views {
		if vr.ObservationID == obsID {
			return vr, true
		}
	}
	return ViewReading{}, false
}

// ProbeByQuestionID looks up a PublicProbe by QuestionID.
func (w PublicWorld) ProbeByQuestionID(qID string) (PublicProbe, bool) {
	for _, p := range w.Probes {
		if p.QuestionID == qID {
			return p, true
		}
	}
	return PublicProbe{}, false
}

// EntityState holds the ground-truth scene attributes for one entity in main
// world coordinates.
type EntityState struct {
	Object     string `json:"object"`
	Color      string `json:"color"`
	Horizontal string `json:"horizontal"`
	Vertical   string `json:"vertical"`
	Action     string `json:"action"`
}

// Validate checks that every ground-truth entity field belongs to the closed
// spec vocabulary and is non-unknown.
func (e EntityState) Validate() error {
	if !spec.IsValidObject(e.Object) || e.Object == spec.Unknown ||
		!spec.IsValidColor(e.Color) || e.Color == spec.Unknown ||
		!spec.IsValidHorizontal(e.Horizontal) || e.Horizontal == spec.Unknown ||
		!spec.IsValidVertical(e.Vertical) || e.Vertical == spec.Unknown ||
		!spec.IsValidAction(e.Action) || e.Action == spec.Unknown {
		return fmt.Errorf("%w: invalid ground-truth entity state %+v", ErrInvalidWorld, e)
	}
	return nil
}

// TurnTruth records the sealed ground-truth scene state and true physical
// camera transforms for one turn.
type TurnTruth struct {
	Turn           int         `json:"turn"`
	EventTime      int64       `json:"event_time"`
	Primary        EntityState `json:"primary"`
	Secondary      EntityState `json:"secondary"`
	AlphaTransform string      `json:"alpha_transform"`
	BetaTransform  string      `json:"beta_transform"`
}

// Validate checks TurnTruth bounds, entity states, and camera transforms.
func (t TurnTruth) Validate() error {
	if t.Turn < 1 || t.Turn > NumTurns {
		return fmt.Errorf("%w: turn truth %d outside [1..%d]", ErrInvalidWorld, t.Turn, NumTurns)
	}
	if t.EventTime <= 0 {
		return fmt.Errorf("%w: turn truth %d non-positive event_time", ErrInvalidWorld, t.Turn)
	}
	if err := t.Primary.Validate(); err != nil {
		return err
	}
	if err := t.Secondary.Validate(); err != nil {
		return err
	}
	if t.Primary.Object == t.Secondary.Object {
		return fmt.Errorf("%w: turn %d primary and secondary share object %q", ErrInvalidWorld, t.Turn, t.Primary.Object)
	}
	if !fari.IsValidFrame(t.AlphaTransform) || t.AlphaTransform == fari.Unknown ||
		!fari.IsValidFrame(t.BetaTransform) || t.BetaTransform == fari.Unknown {
		return fmt.Errorf("%w: turn %d invalid physical transform (%q, %q)", ErrInvalidWorld, t.Turn, t.AlphaTransform, t.BetaTransform)
	}
	return nil
}

// ProbeTruth records evaluator-only probe classification, turn dependencies,
// answerability, and acceptable support sets.
type ProbeTruth struct {
	ProbeID               string     `json:"probe_id"`
	QuestionID            string     `json:"question_id"`
	Kind                  ProbeKind  `json:"kind"`
	RequiresLateObs       bool       `json:"requires_late_obs"`
	RequiredTurns         []int      `json:"required_turns"`
	AnswerableIntact      bool       `json:"answerable_intact"`
	ExpectedValue         string     `json:"expected_value"`
	AcceptableSupportSets [][]string `json:"acceptable_support_sets"`
}

func (p ProbeTruth) normalized() ProbeTruth {
	cp := p
	if p.RequiredTurns == nil {
		cp.RequiredTurns = []int{}
	}
	if p.AcceptableSupportSets == nil {
		cp.AcceptableSupportSets = [][]string{}
	} else {
		cp.AcceptableSupportSets = make([][]string, len(p.AcceptableSupportSets))
		for i, set := range p.AcceptableSupportSets {
			if set == nil {
				cp.AcceptableSupportSets[i] = []string{}
			} else {
				cp.AcceptableSupportSets[i] = slices.Clone(set)
			}
		}
	}
	return cp
}

// Validate checks ProbeTruth invariants and consistency with AnswerableIntact.
func (p ProbeTruth) Validate() error {
	if !spec.IsValidID(p.ProbeID) || !spec.IsValidID(p.QuestionID) {
		return fmt.Errorf("%w: invalid probe truth id", ErrInvalidWorld)
	}
	if !p.Kind.Valid() {
		return fmt.Errorf("%w: invalid probe kind %q", ErrInvalidWorld, p.Kind)
	}
	if !spec.IsValidAnswer(p.ExpectedValue) {
		return fmt.Errorf("%w: invalid expected_value %q", ErrInvalidWorld, p.ExpectedValue)
	}
	if p.Kind == ProbeAbsent {
		if p.AnswerableIntact || p.RequiresLateObs || p.ExpectedValue != spec.Unknown || len(p.AcceptableSupportSets) != 0 {
			return fmt.Errorf("%w: absent probe %q must be unanswerable with unknown value", ErrInvalidWorld, p.ProbeID)
		}
		return nil
	}
	if !p.AnswerableIntact || p.ExpectedValue == spec.Unknown || len(p.AcceptableSupportSets) == 0 {
		return fmt.Errorf("%w: probe %q must be answerable with support sets", ErrInvalidWorld, p.ProbeID)
	}
	if len(p.RequiredTurns) == 0 {
		return fmt.Errorf("%w: answerable probe %q missing required_turns", ErrInvalidWorld, p.ProbeID)
	}
	hasLateTurn := false
	for _, turn := range p.RequiredTurns {
		if turn < 1 || turn > NumTurns {
			return fmt.Errorf("%w: probe %q required turn %d outside [1..%d]", ErrInvalidWorld, p.ProbeID, turn, NumTurns)
		}
		if turn >= 3 {
			hasLateTurn = true
		}
	}
	if p.RequiresLateObs != hasLateTurn {
		return fmt.Errorf("%w: probe %q requires_late_obs=%v contradicts required_turns=%v", ErrInvalidWorld, p.ProbeID, p.RequiresLateObs, p.RequiredTurns)
	}
	if p.Kind == ProbeJoin {
		for _, set := range p.AcceptableSupportSets {
			if len(set) < 2 {
				return fmt.Errorf("%w: join probe %q support set %v requires >= 2 sources", ErrInvalidWorld, p.ProbeID, set)
			}
		}
	}
	return nil
}

// WorldTruth holds evaluator-only ground truth, camera transform truth,
// probe truth, spec.Resolutions, and fault truth. Workers must never see it.
type WorldTruth struct {
	Schema      string            `json:"schema"`
	WorldID     string            `json:"world_id"`
	EpisodeID   string            `json:"episode_id"`
	Split       spec.WorldSplit   `json:"split"`
	SceneFamily string            `json:"scene_family"`
	TwinTag     string            `json:"twin_tag,omitempty"`
	Turns       []TurnTruth       `json:"turns"`
	ProbeTruths []ProbeTruth      `json:"probe_truths"`
	Resolutions []spec.Resolution `json:"resolutions"`
	FaultTruth  spec.FaultTruth   `json:"fault_truth"`
	SealedAt    int64             `json:"sealed_at"`
}

func (t WorldTruth) normalized() WorldTruth {
	cp := t
	if t.Turns == nil {
		cp.Turns = []TurnTruth{}
	}
	if t.ProbeTruths == nil {
		cp.ProbeTruths = []ProbeTruth{}
	} else {
		cp.ProbeTruths = make([]ProbeTruth, len(t.ProbeTruths))
		for i, pt := range t.ProbeTruths {
			cp.ProbeTruths[i] = pt.normalized()
		}
	}
	if t.Resolutions == nil {
		cp.Resolutions = []spec.Resolution{}
	} else {
		cp.Resolutions = make([]spec.Resolution, len(t.Resolutions))
		for i, res := range t.Resolutions {
			cp.Resolutions[i] = res
			if res.AcceptableSupportSets == nil {
				cp.Resolutions[i].AcceptableSupportSets = [][]string{}
			}
			if res.FaultTruth.OfflineSlots == nil {
				cp.Resolutions[i].FaultTruth.OfflineSlots = []spec.SlotID{}
			}
			if res.FaultTruth.CorruptedObservations == nil {
				cp.Resolutions[i].FaultTruth.CorruptedObservations = []spec.CorruptedObservation{}
			}
			if res.FaultTruth.HiddenCauses == nil {
				cp.Resolutions[i].FaultTruth.HiddenCauses = []spec.HiddenCause{}
			}
		}
	}
	if t.FaultTruth.OfflineSlots == nil {
		cp.FaultTruth.OfflineSlots = []spec.SlotID{}
	}
	if t.FaultTruth.CorruptedObservations == nil {
		cp.FaultTruth.CorruptedObservations = []spec.CorruptedObservation{}
	}
	if t.FaultTruth.HiddenCauses == nil {
		cp.FaultTruth.HiddenCauses = []spec.HiddenCause{}
	}
	return cp
}

func (t WorldTruth) normalizedAny() any { return t.normalized() }

// Validate enforces all ground-truth, probe-breakdown (2 direct, 2 lookup,
// 4 join, 2 absent; 4 requiring obs 3..6), and Resolution contract invariants.
func (t WorldTruth) Validate() error {
	if t.Schema != WorldTruthSchema {
		return fmt.Errorf("%w: unexpected WorldTruth schema %q", ErrInvalidWorld, t.Schema)
	}
	if _, err := SplitNamespace(t.Split); err != nil {
		return err
	}
	if err := ValidateSplitID(t.Split, t.WorldID); err != nil {
		return err
	}
	if err := ValidateSplitID(t.Split, t.EpisodeID); err != nil {
		return err
	}
	if !spec.IsValidID(t.SceneFamily) {
		return fmt.Errorf("%w: invalid scene_family %q", ErrInvalidWorld, t.SceneFamily)
	}
	if t.SealedAt < 0 {
		return fmt.Errorf("%w: negative sealed_at", ErrInvalidWorld)
	}
	if len(t.Turns) != NumTurns {
		return fmt.Errorf("%w: turn truth count %d != %d", ErrInvalidWorld, len(t.Turns), NumTurns)
	}
	for i, tt := range t.Turns {
		if tt.Turn != i+1 {
			return fmt.Errorf("%w: turn truth[%d] has turn %d, want %d", ErrInvalidWorld, i, tt.Turn, i+1)
		}
		if err := tt.Validate(); err != nil {
			return err
		}
	}
	if len(t.ProbeTruths) != NumProbes || len(t.Resolutions) != NumProbes {
		return fmt.Errorf("%w: probe_truths (%d) / resolutions (%d) must equal %d", ErrInvalidWorld, len(t.ProbeTruths), len(t.Resolutions), NumProbes)
	}

	var directCount, lookupCount, joinCount, absentCount, lateCount int
	var lateDirect, lateLookup, lateJoin int
	resByQ := make(map[string]spec.Resolution, NumProbes)
	for _, res := range t.Resolutions {
		if err := res.Validate(); err != nil {
			return err
		}
		if res.EpisodeID != t.EpisodeID || res.Split != t.Split {
			return fmt.Errorf("%w: resolution %q episode/split mismatch", ErrInvalidWorld, res.QuestionID)
		}
		if _, dup := resByQ[res.QuestionID]; dup {
			return fmt.Errorf("%w: duplicate resolution %q", ErrInvalidWorld, res.QuestionID)
		}
		resByQ[res.QuestionID] = res
	}

	seenQ := make(map[string]struct{}, NumProbes)
	for _, pt := range t.ProbeTruths {
		if err := pt.Validate(); err != nil {
			return err
		}
		if _, dup := seenQ[pt.QuestionID]; dup {
			return fmt.Errorf("%w: duplicate probe truth question %q", ErrInvalidWorld, pt.QuestionID)
		}
		seenQ[pt.QuestionID] = struct{}{}
		res, ok := resByQ[pt.QuestionID]
		if !ok {
			return fmt.Errorf("%w: missing resolution for question %q", ErrInvalidWorld, pt.QuestionID)
		}
		if res.AnswerableIntact != pt.AnswerableIntact || res.ExpectedValue != pt.ExpectedValue ||
			!supportSetsEqual(res.AcceptableSupportSets, pt.AcceptableSupportSets) {
			return fmt.Errorf("%w: resolution %q disagrees with probe truth", ErrInvalidWorld, pt.QuestionID)
		}
		switch pt.Kind {
		case ProbeDirect:
			directCount++
			if pt.RequiresLateObs {
				lateDirect++
			}
		case ProbeLookup:
			lookupCount++
			if pt.RequiresLateObs {
				lateLookup++
			}
		case ProbeJoin:
			joinCount++
			if pt.RequiresLateObs {
				lateJoin++
			}
		case ProbeAbsent:
			absentCount++
		}
		if pt.RequiresLateObs {
			lateCount++
		}
	}
	if directCount != 2 || lookupCount != 2 || joinCount != 4 || absentCount != 2 {
		return fmt.Errorf("%w: invalid probe kind breakdown direct=%d lookup=%d join=%d absent=%d",
			ErrInvalidWorld, directCount, lookupCount, joinCount, absentCount)
	}
	if lateCount != NumRequiredLateProbes || lateDirect != 1 || lateLookup != 1 || lateJoin != 2 {
		return fmt.Errorf("%w: invalid late obs 3..6 probe breakdown total=%d direct=%d lookup=%d join=%d",
			ErrInvalidWorld, lateCount, lateDirect, lateLookup, lateJoin)
	}
	return t.FaultTruth.Validate()
}

// CanonicalJSON validates t and returns deterministic canonical JSON bytes.
func (t WorldTruth) CanonicalJSON() ([]byte, error) { return spec.CanonicalJSON(t) }

// Digest returns the lowercase 64-hex SHA-256 digest of t's CanonicalJSON.
func (t WorldTruth) Digest() (string, error) { return spec.CanonicalDigest(t) }

// ResolutionByQuestionID looks up a Resolution by QuestionID.
func (t WorldTruth) ResolutionByQuestionID(qID string) (spec.Resolution, bool) {
	for _, r := range t.Resolutions {
		if r.QuestionID == qID {
			return r, true
		}
	}
	return spec.Resolution{}, false
}

// ProbeTruthByQuestionID looks up a ProbeTruth by QuestionID.
func (t WorldTruth) ProbeTruthByQuestionID(qID string) (ProbeTruth, bool) {
	for _, pt := range t.ProbeTruths {
		if pt.QuestionID == qID {
			return pt, true
		}
	}
	return ProbeTruth{}, false
}

// ProbesRequiringTurns3To6 returns all ProbeTruth entries that require at
// least one observation from turns 3..6.
func (t WorldTruth) ProbesRequiringTurns3To6() []ProbeTruth {
	var out []ProbeTruth
	for _, pt := range t.ProbeTruths {
		if pt.RequiresLateObs {
			out = append(out, pt)
		}
	}
	return out
}

// GeneratedWorld pairs a worker-facing PublicWorld with its separated
// evaluator-only WorldTruth.
type GeneratedWorld struct {
	Public PublicWorld
	Truth  WorldTruth
}

// GeneratorConfig configures deterministic synthetic world generation.
type GeneratorConfig struct {
	Split      spec.WorldSplit
	Index      uint64
	Key        []byte
	Mode       spec.ExecutionMode
	TwinMode   bool
	TwinMirror bool
}

// ValidateWorldPair validates both PublicWorld and WorldTruth as well as their
// cross-structure support-set, turn-3..6, and probe correspondences.
func ValidateWorldPair(pub PublicWorld, truth WorldTruth) error {
	if err := pub.Validate(); err != nil {
		return err
	}
	if err := truth.Validate(); err != nil {
		return err
	}
	if pub.WorldID != truth.WorldID || pub.EpisodeID != truth.EpisodeID || pub.Split != truth.Split {
		return fmt.Errorf("%w: public/truth world identity mismatch", ErrInvalidWorld)
	}
	obsByID := make(map[string]spec.Observation, len(pub.Observations))
	for _, obs := range pub.Observations {
		obsByID[obs.ID] = obs
	}
	for _, p := range pub.Probes {
		pt, ok := truth.ProbeTruthByQuestionID(p.QuestionID)
		if !ok {
			return fmt.Errorf("%w: missing probe truth for question %q", ErrInvalidWorld, p.QuestionID)
		}
		if pt.ProbeID != p.ProbeID {
			return fmt.Errorf("%w: probe_id mismatch for question %q", ErrInvalidWorld, p.QuestionID)
		}
		res, ok := truth.ResolutionByQuestionID(p.QuestionID)
		if !ok {
			return fmt.Errorf("%w: missing resolution for question %q", ErrInvalidWorld, p.QuestionID)
		}
		if !res.AnswerableIntact {
			continue
		}
		everySetHasLate := true
		anySetHasLate := false
		for _, set := range res.AcceptableSupportSets {
			setHasLate := false
			for _, id := range set {
				obs, ok := obsByID[id]
				if !ok {
					return fmt.Errorf("%w: resolution %q cites unknown observation %q", ErrInvalidWorld, p.QuestionID, id)
				}
				if obs.Status != spec.ObsAvailable {
					return fmt.Errorf("%w: resolution %q cites non-available observation %q", ErrInvalidWorld, p.QuestionID, id)
				}
				if obs.Turn >= 3 && obs.Turn <= 6 {
					setHasLate = true
				}
			}
			if _, err := spec.DerivedRoots(pub.Observations, set...); err != nil {
				return err
			}
			if !setHasLate {
				everySetHasLate = false
			} else {
				anySetHasLate = true
			}
		}
		if pt.RequiresLateObs && !everySetHasLate {
			return fmt.Errorf("%w: probe %q marked RequiresLateObs but has turn 1..2 only support set", ErrInvalidWorld, p.QuestionID)
		}
		if !pt.RequiresLateObs && anySetHasLate {
			return fmt.Errorf("%w: early probe %q support set unexpectedly cites turns 3..6", ErrInvalidWorld, p.QuestionID)
		}
	}
	return nil
}

func supportSetsEqual(a, b [][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !slices.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}
