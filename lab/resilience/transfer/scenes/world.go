// Package scenes implements Pkg 12 independent replication of the frozen
// g-DNLC-e05 confirmation design across brand-new unseen scene families,
// model placement comparisons, and verified failure counterexamples.
package scenes

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

const (
	// UnseenPublicWorldSchema versions the worker-facing unseen scene container.
	UnseenPublicWorldSchema = "resilience.unseen_scene_world.v1"

	// UnseenWorldTruthSchema versions the withheld evaluation truth container.
	UnseenWorldTruthSchema = "resilience.unseen_scene_truth.v1"

	// WorldsPerFamily fixes 8 paired unseen worlds per family (24 total) so
	// full -race replication stays well under 60s.
	WorldsPerFamily = 8

	unseenDomainKeyPrefix = "cogitamus/resilience/transfer/scenes/v1"
)

var (
	// ErrInvalidScene reports structural, lineage, prompt, or disjointness
	// errors on generated unseen scene worlds.
	ErrInvalidScene = errors.New("scenes: invalid unseen scene world")
)

// UnseenFamily identifies one brand-new scene family strictly disjoint from
// dev/prc/sel/cnf/rep objects, ID prefixes, and seed ranges.
type UnseenFamily string

const (
	FamilyOrchard UnseenFamily = "fam-scn-orchard"
	FamilyTransit UnseenFamily = "fam-scn-transit"
	FamilyStudio  UnseenFamily = "fam-scn-studio"
)

// FamilyMeta describes one unseen scene family's disjoint object pool, camera
// frames, ID code, and seed range.
type FamilyMeta struct {
	Family         UnseenFamily           `json:"family"`
	Code           string                 `json:"code"`
	Stratum        string                 `json:"stratum"`
	MinSeed        uint64                 `json:"min_seed"`
	MaxSeed        uint64                 `json:"max_seed"`
	SeedRangeLabel string                 `json:"seed_range_label"`
	Objects        []string               `json:"objects"`
	AlphaFrames    []fari.CoordinateFrame `json:"alpha_frames"`
	BetaFrames     []fari.CoordinateFrame `json:"beta_frames"`
}

var unseenFamilyRegistry = []FamilyMeta{
	{
		Family:         FamilyOrchard,
		Code:           "u1",
		Stratum:        "unseen-orchard",
		MinSeed:        0x6000_0000_0000_0000,
		MaxSeed:        0x6FFF_FFFF_FFFF_FFFF,
		SeedRangeLabel: "0x6000..0x6fff",
		Objects:        []string{"apple", "banana", "orange", "fruit", "food", "person", "hand", "face"},
		AlphaFrames:    []fari.CoordinateFrame{fari.FrameMainCamera, fari.FrameWorld},
		BetaFrames:     []fari.CoordinateFrame{fari.FrameMirroredHorizontal, fari.FrameRotated180},
	},
	{
		Family:         FamilyTransit,
		Code:           "u2",
		Stratum:        "unseen-transit",
		MinSeed:        0x7000_0000_0000_0000,
		MaxSeed:        0x7FFF_FFFF_FFFF_FFFF,
		SeedRangeLabel: "0x7000..0x7fff",
		Objects:        []string{"car", "bicycle", "dog", "cat", "animal", "shirt", "ring", "shoe"},
		AlphaFrames:    []fari.CoordinateFrame{fari.FrameMainCamera, fari.FrameAlternateCamera},
		BetaFrames:     []fari.CoordinateFrame{fari.FrameMirroredHorizontal, fari.FrameMirroredVertical},
	},
	{
		Family:         FamilyStudio,
		Code:           "u3",
		Stratum:        "unseen-studio",
		MinSeed:        0x8000_0000_0000_0000,
		MaxSeed:        0x8FFF_FFFF_FFFF_FFFF,
		SeedRangeLabel: "0x8000..0x8fff",
		Objects:        []string{"door", "window", "wall", "floor", "ceiling", "room", "background", "camera"},
		AlphaFrames:    []fari.CoordinateFrame{fari.FrameMainCamera},
		BetaFrames:     []fari.CoordinateFrame{fari.FrameMirroredHorizontal, fari.FrameMirroredVertical, fari.FrameRotated180},
	},
}

// UnseenFamilies returns a defensive copy of all registered unseen scene
// family descriptors in canonical order.
func UnseenFamilies() []FamilyMeta {
	out := make([]FamilyMeta, len(unseenFamilyRegistry))
	for i, fm := range unseenFamilyRegistry {
		cp := fm
		cp.Objects = slices.Clone(fm.Objects)
		cp.AlphaFrames = slices.Clone(fm.AlphaFrames)
		cp.BetaFrames = slices.Clone(fm.BetaFrames)
		out[i] = cp
	}
	return out
}

// LookupFamily returns metadata for an unseen scene family.
func LookupFamily(fam UnseenFamily) (FamilyMeta, error) {
	for _, fm := range unseenFamilyRegistry {
		if fm.Family == fam {
			cp := fm
			cp.Objects = slices.Clone(fm.Objects)
			cp.AlphaFrames = slices.Clone(fm.AlphaFrames)
			cp.BetaFrames = slices.Clone(fm.BetaFrames)
			return cp, nil
		}
	}
	return FamilyMeta{}, fmt.Errorf("%w: unknown unseen family %q", ErrInvalidScene, fam)
}

// PublicSceneWorld holds strictly worker-facing observations, view readings,
// probes, and run plan for one unseen scene world with zero truth leakage.
type PublicSceneWorld struct {
	Schema       string              `json:"schema"`
	WorldID      string              `json:"world_id"`
	EpisodeID    string              `json:"episode_id"`
	Split        spec.WorldSplit     `json:"split"`
	Family       UnseenFamily        `json:"family"`
	FamilyCode   string              `json:"family_code"`
	PairGroup    string              `json:"pair_group"`
	Plan         spec.RunPlan        `json:"plan"`
	Observations []spec.Observation  `json:"observations"`
	Views        []synth.ViewReading `json:"views"`
	Probes       []synth.PublicProbe `json:"probes"`
}

// SceneWorldTruth holds withheld oracle ground truth and grader resolutions
// never exposed to worker/switch packages.
type SceneWorldTruth struct {
	Schema      string             `json:"schema"`
	WorldID     string             `json:"world_id"`
	EpisodeID   string             `json:"episode_id"`
	Split       spec.WorldSplit    `json:"split"`
	Family      UnseenFamily       `json:"family"`
	Stratum     string             `json:"stratum"`
	Turns       []synth.TurnTruth  `json:"turns"`
	ProbeTruths []synth.ProbeTruth `json:"probe_truths"`
	Resolutions []spec.Resolution  `json:"resolutions"`
}

// GeneratedSceneWorld pairs the worker-facing PublicSceneWorld with its
// withheld SceneWorldTruth.
type GeneratedSceneWorld struct {
	Public PublicSceneWorld `json:"public"`
	Truth  SceneWorldTruth  `json:"truth"`
}

// UnseenSceneConfig configures generation of one deterministic unseen scene.
type UnseenSceneConfig struct {
	Family   UnseenFamily
	Index    uint64
	PairMode bool
	Mirror   bool
}

// GenerateUnseenScene builds a deterministic paired unseen scene world disjoint
// from dev/prc/sel/cnf/rep across IDs, objects, and seed ranges.
func GenerateUnseenScene(cfg UnseenSceneConfig) (GeneratedSceneWorld, error) {
	fm, err := LookupFamily(cfg.Family)
	if err != nil {
		return GeneratedSceneWorld{}, err
	}

	key := []byte(unseenDomainKeyPrefix)
	rngSeed := deriveKeyHash(key, "world-rng", string(fm.Family), strconv.FormatUint(cfg.Index, 10))
	shufSeed := deriveKeyHash(key, "probe-shuffle", string(fm.Family), strconv.FormatUint(cfg.Index, 10))
	rng := rand.New(rand.NewChaCha8(rngSeed))
	shufRNG := rand.New(rand.NewChaCha8(shufSeed))

	split := spec.SplitReplication
	worldID := opaqueSceneID(key, fm.Code, cfg.Index, "w", "world")
	episodeID := opaqueSceneID(key, fm.Code, cfg.Index, "ep", "scene")
	planID := opaqueSceneID(key, fm.Code, cfg.Index, "plan", "main")
	rootAlpha := opaqueSceneID(key, fm.Code, cfg.Index, "src", "view-0")
	rootBeta := opaqueSceneID(key, fm.Code, cfg.Index, "src", "view-1")

	obsAlphaIDs := make([]string, synth.NumTurns+1)
	obsBetaIDs := make([]string, synth.NumTurns+1)
	for t := 1; t <= synth.NumTurns; t++ {
		obsAlphaIDs[t] = opaqueSceneID(key, fm.Code, cfg.Index, "obs", fmt.Sprintf("t%d-v0", t))
		obsBetaIDs[t] = opaqueSceneID(key, fm.Code, cfg.Index, "obs", fmt.Sprintf("t%d-v1", t))
	}

	objPerm := rng.Perm(len(fm.Objects))
	primaryObj := fm.Objects[objPerm[0]]
	secondaryObj := fm.Objects[objPerm[1]]
	absentObj1 := fm.Objects[objPerm[2]]
	absentObj2 := fm.Objects[objPerm[3]]

	colors := nonUnknownStrings(spec.Colors())
	colorPerm := rng.Perm(len(colors))
	primaryColor := colors[colorPerm[0]]
	secondaryColor := colors[colorPerm[1]]

	alphaFrame := fm.AlphaFrames[rng.IntN(len(fm.AlphaFrames))]
	betaFrame := fm.BetaFrames[rng.IntN(len(fm.BetaFrames))]
	if cfg.PairMode && cfg.Mirror {
		betaFrame = fari.FrameMirroredHorizontal
	} else if cfg.PairMode {
		betaFrame = fari.FrameAlternateCamera
	}

	horizontals := nonUnknownStrings(spec.Horizontals())
	sideHorizontals := []string{"left", "right"}
	verticals := nonUnknownStrings(spec.Verticals())
	actions := nonUnknownStrings(spec.Actions())

	turns := make([]synth.TurnTruth, 0, synth.NumTurns)
	for t := 1; t <= synth.NumTurns; t++ {
		pHoriz := horizontals[rng.IntN(len(horizontals))]
		if t == 3 || t == 4 || t == 6 {
			pHoriz = sideHorizontals[rng.IntN(len(sideHorizontals))]
		}
		pVert := verticals[rng.IntN(len(verticals))]
		pAct := actions[rng.IntN(len(actions))]

		sHoriz := horizontals[rng.IntN(len(horizontals))]
		sVert := verticals[rng.IntN(len(verticals))]
		sAct := actions[rng.IntN(len(actions))]

		turns = append(turns, synth.TurnTruth{
			Turn:      t,
			EventTime: int64(t) * 100,
			Primary: synth.EntityState{
				Object:     primaryObj,
				Color:      primaryColor,
				Horizontal: pHoriz,
				Vertical:   pVert,
				Action:     pAct,
			},
			Secondary: synth.EntityState{
				Object:     secondaryObj,
				Color:      secondaryColor,
				Horizontal: sHoriz,
				Vertical:   sVert,
				Action:     sAct,
			},
			AlphaTransform: string(alphaFrame),
			BetaTransform:  string(betaFrame),
		})
	}

	observations := make([]spec.Observation, 0, synth.NumObservations)
	views := make([]synth.ViewReading, 0, synth.NumObservations)

	for _, tt := range turns {
		alphaReading := renderSceneViewReading(obsAlphaIDs[tt.Turn], synth.ViewAlpha, tt, alphaFrame, cfg.PairMode && tt.Turn == 6)
		betaReading := renderSceneViewReading(obsBetaIDs[tt.Turn], synth.ViewBeta, tt, betaFrame, false)

		for _, item := range []struct {
			reading synth.ViewReading
			root    string
			frame   fari.CoordinateFrame
			device  string
			family  string
			service string
		}{
			{
				reading: alphaReading,
				root:    rootAlpha,
				frame:   alphaFrame,
				device:  fmt.Sprintf("sensor-%s-alpha", fm.Code),
				family:  "qwen3-vl",
				service: fmt.Sprintf("vision-%s-a", fm.Code),
			},
			{
				reading: betaReading,
				root:    rootBeta,
				frame:   betaFrame,
				device:  fmt.Sprintf("sensor-%s-beta", fm.Code),
				family:  "gpt-6",
				service: fmt.Sprintf("vision-%s-b", fm.Code),
			},
		} {
			frameHash, err := item.reading.ComputeFrameHash()
			if err != nil {
				return GeneratedSceneWorld{}, err
			}
			obs := spec.Observation{
				ID:               item.reading.ObservationID,
				SourceRoot:       item.root,
				ParentIDs:        []string{},
				TransformLineage: sceneTransformLineage(item.frame, item.reading.View),
				EpisodeID:        episodeID,
				Turn:             tt.Turn,
				AcquisitionTime:  tt.EventTime,
				ExpiryTime:       5000,
				CoordinateFrame:  string(item.frame),
				FrameHashes:      []string{frameHash},
				PayloadDigest:    item.reading.PayloadDigest,
				Dependencies: spec.DependencyLabels{
					Device:      item.device,
					Prompt:      fmt.Sprintf("observe-%s-%s-turn-%d", fm.Code, item.reading.View, tt.Turn),
					ModelFamily: item.family,
					Service:     item.service,
				},
				Status: spec.ObsAvailable,
			}
			observations = append(observations, obs)
			views = append(views, item.reading)
		}
	}

	seeds, modelSeedP, modelSeedA := deriveFamilySeeds(key, fm, cfg.Index)
	manifestDigest, err := spec.DefaultManifest().Digest()
	if err != nil {
		return GeneratedSceneWorld{}, err
	}
	plan := buildSceneRunPlan(planID, manifestDigest, worldID, fm, split, seeds, modelSeedP, modelSeedA)

	probes, probeTruths, resolutions := buildSceneProbes(
		key,
		fm,
		split,
		cfg.Index,
		episodeID,
		rng,
		shufRNG,
		turns,
		obsAlphaIDs,
		obsBetaIDs,
		absentObj1,
		absentObj2,
		cfg.PairMode,
	)

	pairGroup := fmt.Sprintf("%s-pair-%d", fm.Code, cfg.Index/2)
	pub := PublicSceneWorld{
		Schema:       UnseenPublicWorldSchema,
		WorldID:      worldID,
		EpisodeID:    episodeID,
		Split:        split,
		Family:       fm.Family,
		FamilyCode:   fm.Code,
		PairGroup:    pairGroup,
		Plan:         plan,
		Observations: observations,
		Views:        views,
		Probes:       probes,
	}
	truth := SceneWorldTruth{
		Schema:      UnseenWorldTruthSchema,
		WorldID:     worldID,
		EpisodeID:   episodeID,
		Split:       split,
		Family:      fm.Family,
		Stratum:     fm.Stratum,
		Turns:       turns,
		ProbeTruths: probeTruths,
		Resolutions: resolutions,
	}

	if err := ValidateSceneWorldPair(pub, truth); err != nil {
		return GeneratedSceneWorld{}, err
	}
	return GeneratedSceneWorld{Public: pub, Truth: truth}, nil
}

// GenerateUnseenBatch generates 24 paired unseen worlds across all 3 unseen
// scene families (8 paired worlds per family).
func GenerateUnseenBatch() ([]GeneratedSceneWorld, error) {
	worlds := make([]GeneratedSceneWorld, 0, len(unseenFamilyRegistry)*WorldsPerFamily)
	for _, fm := range unseenFamilyRegistry {
		for idx := range uint64(WorldsPerFamily) {
			w, err := GenerateUnseenScene(UnseenSceneConfig{
				Family:   fm.Family,
				Index:    idx,
				PairMode: idx%2 == 1,
				Mirror:   idx%4 == 3,
			})
			if err != nil {
				return nil, err
			}
			worlds = append(worlds, w)
		}
	}
	return worlds, nil
}

// ValidateSceneWorldPair verifies RunPlan validity, non-empty TransformLineage,
// disjoint family seeds, closed vocabularies, Probe 5 turn-3 alignment, and
// full single/join/cross-turn AcceptableSupportSets.
func ValidateSceneWorldPair(pub PublicSceneWorld, truth SceneWorldTruth) error {
	if pub.Schema != UnseenPublicWorldSchema {
		return fmt.Errorf("%w: unexpected schema %q", ErrInvalidScene, pub.Schema)
	}
	if truth.Schema != UnseenWorldTruthSchema {
		return fmt.Errorf("%w: unexpected truth schema %q", ErrInvalidScene, truth.Schema)
	}
	fm, err := LookupFamily(pub.Family)
	if err != nil {
		return err
	}
	if pub.WorldID != truth.WorldID || pub.EpisodeID != truth.EpisodeID || pub.Family != truth.Family {
		return fmt.Errorf("%w: public/truth world identity mismatch", ErrInvalidScene)
	}
	if err := pub.Plan.Validate(); err != nil {
		return fmt.Errorf("%w: plan invalid: %w", ErrInvalidScene, err)
	}
	if pub.Plan.FaultScheduleDigest != "" {
		return fmt.Errorf("%w: worker-facing plan must omit fault_schedule_digest", ErrInvalidScene)
	}
	if pub.Plan.Seeds.SplitRange != fm.SeedRangeLabel {
		return fmt.Errorf("%w: split_range %q != %q", ErrInvalidScene, pub.Plan.Seeds.SplitRange, fm.SeedRangeLabel)
	}
	for _, seed := range []uint64{pub.Plan.Seeds.WorldSeed, pub.Plan.Seeds.ObservationSeed, pub.Plan.Seeds.ControlSeed} {
		if seed < fm.MinSeed || seed > fm.MaxSeed {
			return fmt.Errorf("%w: seed 0x%016x outside %s", ErrInvalidScene, seed, fm.SeedRangeLabel)
		}
	}
	if len(pub.Observations) != synth.NumObservations || len(pub.Views) != synth.NumObservations {
		return fmt.Errorf("%w: unexpected obs=%d views=%d", ErrInvalidScene, len(pub.Observations), len(pub.Views))
	}

	obsByID := make(map[string]spec.Observation, len(pub.Observations))
	for _, obs := range pub.Observations {
		if err := obs.Validate(); err != nil {
			return fmt.Errorf("%w: observation %q invalid: %w", ErrInvalidScene, obs.ID, err)
		}
		if len(obs.TransformLineage) == 0 {
			return fmt.Errorf("%w: observation %q missing transform_lineage", ErrInvalidScene, obs.ID)
		}
		if obs.EpisodeID != pub.EpisodeID {
			return fmt.Errorf("%w: observation %q episode mismatch", ErrInvalidScene, obs.ID)
		}
		if obs.Turn < 1 || obs.Turn > synth.NumTurns {
			return fmt.Errorf("%w: observation %q turn %d outside [1..%d]", ErrInvalidScene, obs.ID, obs.Turn, synth.NumTurns)
		}
		if !fari.IsValidFrame(obs.CoordinateFrame) {
			return fmt.Errorf("%w: observation %q invalid frame %q", ErrInvalidScene, obs.ID, obs.CoordinateFrame)
		}
		if len(obs.FrameHashes) != 1 {
			return fmt.Errorf("%w: observation %q expected 1 frame hash, got %d", ErrInvalidScene, obs.ID, len(obs.FrameHashes))
		}
		if _, dup := obsByID[obs.ID]; dup {
			return fmt.Errorf("%w: duplicate observation id %q", ErrInvalidScene, obs.ID)
		}
		obsByID[obs.ID] = obs
	}
	for _, obs := range pub.Observations {
		if _, err := spec.DerivedRoots(pub.Observations, obs.ID); err != nil {
			return fmt.Errorf("%w: observation %q derived roots: %w", ErrInvalidScene, obs.ID, err)
		}
	}

	seenViewObs := make(map[string]struct{}, len(pub.Views))
	turnViews := make(map[int]map[synth.ViewID]struct{}, synth.NumTurns)
	for _, vr := range pub.Views {
		if err := vr.Validate(); err != nil {
			return fmt.Errorf("%w: view %q invalid: %w", ErrInvalidScene, vr.ObservationID, err)
		}
		if _, dup := seenViewObs[vr.ObservationID]; dup {
			return fmt.Errorf("%w: duplicate view for observation %q", ErrInvalidScene, vr.ObservationID)
		}
		seenViewObs[vr.ObservationID] = struct{}{}

		obs, ok := obsByID[vr.ObservationID]
		if !ok {
			return fmt.Errorf("%w: view references unknown observation %q", ErrInvalidScene, vr.ObservationID)
		}
		if obs.Turn != vr.Turn || obs.CoordinateFrame != vr.CoordinateFrame {
			return fmt.Errorf("%w: view %q turn/frame mismatch vs observation", ErrInvalidScene, vr.ObservationID)
		}
		if obs.PayloadDigest != vr.PayloadDigest {
			return fmt.Errorf("%w: observation %q payload_digest mismatch vs view", ErrInvalidScene, vr.ObservationID)
		}
		wantFrameHash, err := vr.ComputeFrameHash()
		if err != nil {
			return fmt.Errorf("%w: view %q frame hash: %w", ErrInvalidScene, vr.ObservationID, err)
		}
		if obs.FrameHashes[0] != wantFrameHash {
			return fmt.Errorf("%w: observation %q frame hash mismatch vs view", ErrInvalidScene, vr.ObservationID)
		}
		byView, ok := turnViews[vr.Turn]
		if !ok {
			byView = make(map[synth.ViewID]struct{}, synth.NumViews)
			turnViews[vr.Turn] = byView
		}
		if _, dup := byView[vr.View]; dup {
			return fmt.Errorf("%w: duplicate view %q at turn %d", ErrInvalidScene, vr.View, vr.Turn)
		}
		byView[vr.View] = struct{}{}
	}
	for turn := 1; turn <= synth.NumTurns; turn++ {
		if len(turnViews[turn]) != synth.NumViews {
			return fmt.Errorf("%w: turn %d view count %d != %d", ErrInvalidScene, turn, len(turnViews[turn]), synth.NumViews)
		}
	}
	if len(pub.Probes) != synth.NumProbes {
		return fmt.Errorf("%w: probe count %d != %d", ErrInvalidScene, len(pub.Probes), synth.NumProbes)
	}

	ptByQ := make(map[string]synth.ProbeTruth, len(truth.ProbeTruths))
	for _, pt := range truth.ProbeTruths {
		if _, dup := ptByQ[pt.QuestionID]; dup {
			return fmt.Errorf("%w: duplicate probe truth question_id %q", ErrInvalidScene, pt.QuestionID)
		}
		ptByQ[pt.QuestionID] = pt
	}
	resByQ := make(map[string]spec.Resolution, len(truth.Resolutions))
	for _, r := range truth.Resolutions {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("%w: resolution %q invalid: %w", ErrInvalidScene, r.QuestionID, err)
		}
		if _, dup := resByQ[r.QuestionID]; dup {
			return fmt.Errorf("%w: duplicate resolution question_id %q", ErrInvalidScene, r.QuestionID)
		}
		resByQ[r.QuestionID] = r
	}

	seenProbeID := make(map[string]struct{}, len(pub.Probes))
	seenQuestionID := make(map[string]struct{}, len(pub.Probes))
	for _, p := range pub.Probes {
		if err := p.Validate(); err != nil {
			return fmt.Errorf("%w: probe %q invalid: %w", ErrInvalidScene, p.ProbeID, err)
		}
		if _, dup := seenProbeID[p.ProbeID]; dup {
			return fmt.Errorf("%w: duplicate probe_id %q", ErrInvalidScene, p.ProbeID)
		}
		seenProbeID[p.ProbeID] = struct{}{}
		if _, dup := seenQuestionID[p.QuestionID]; dup {
			return fmt.Errorf("%w: duplicate question_id %q", ErrInvalidScene, p.QuestionID)
		}
		seenQuestionID[p.QuestionID] = struct{}{}
		pt, ok := ptByQ[p.QuestionID]
		if !ok {
			return fmt.Errorf("%w: missing probe truth %q", ErrInvalidScene, p.QuestionID)
		}
		res, ok := resByQ[p.QuestionID]
		if !ok {
			return fmt.Errorf("%w: missing resolution %q", ErrInvalidScene, p.QuestionID)
		}
		if !res.AnswerableIntact {
			continue
		}
		if len(res.AcceptableSupportSets) == 0 {
			return fmt.Errorf("%w: answerable probe %q missing support sets", ErrInvalidScene, p.QuestionID)
		}
		for _, set := range res.AcceptableSupportSets {
			hasLate := false
			for _, id := range set {
				obs, ok := obsByID[id]
				if !ok {
					return fmt.Errorf("%w: support ref %q not found", ErrInvalidScene, id)
				}
				if obs.Turn >= 3 && obs.Turn <= synth.NumTurns {
					hasLate = true
				}
			}
			if _, err := spec.DerivedRoots(pub.Observations, set...); err != nil {
				return fmt.Errorf("%w: support derived roots: %w", ErrInvalidScene, err)
			}
			if pt.RequiresLateObs && !hasLate {
				return fmt.Errorf("%w: late probe %q support set lacks turns 3..6", ErrInvalidScene, p.QuestionID)
			}
			if !pt.RequiresLateObs && hasLate {
				return fmt.Errorf("%w: early probe %q support set cites turns 3..6", ErrInvalidScene, p.QuestionID)
			}
		}
	}
	return nil
}

// RecomputeObservationIntegrity updates ViewReading.PayloadDigest and matching
// spec.Observation PayloadDigest and FrameHashes whenever a reading changes.
func RecomputeObservationIntegrity(obs *spec.Observation, vr *synth.ViewReading) error {
	if obs == nil || vr == nil {
		return fmt.Errorf("%w: nil observation or view reading", ErrInvalidScene)
	}
	pd, err := vr.ComputePayloadDigest()
	if err != nil {
		return err
	}
	fh, err := vr.ComputeFrameHash()
	if err != nil {
		return err
	}
	vr.PayloadDigest = pd
	obs.PayloadDigest = pd
	obs.FrameHashes = []string{fh}
	return nil
}

func indexSceneObservations(obs []spec.Observation) (map[string]int, error) {
	byID := make(map[string]int, len(obs))
	for i := range obs {
		if err := obs[i].Validate(); err != nil {
			return nil, fmt.Errorf("%w: observation %q invalid: %w", ErrInvalidScene, obs[i].ID, err)
		}
		if len(obs[i].TransformLineage) == 0 {
			return nil, fmt.Errorf("%w: observation %q missing transform_lineage", ErrInvalidScene, obs[i].ID)
		}
		if _, dup := byID[obs[i].ID]; dup {
			return nil, fmt.Errorf("%w: duplicate observation id %q", ErrInvalidScene, obs[i].ID)
		}
		byID[obs[i].ID] = i
	}
	return byID, nil
}

func matchViewObservation(
	obs []spec.Observation,
	obsIdxByID map[string]int,
	vr synth.ViewReading,
	seenViews map[string]struct{},
) (int, error) {
	if err := vr.Validate(); err != nil {
		return -1, fmt.Errorf("%w: view %q invalid: %w", ErrInvalidScene, vr.ObservationID, err)
	}
	if _, dup := seenViews[vr.ObservationID]; dup {
		return -1, fmt.Errorf("%w: duplicate view for observation %q", ErrInvalidScene, vr.ObservationID)
	}
	seenViews[vr.ObservationID] = struct{}{}
	obsIdx, ok := obsIdxByID[vr.ObservationID]
	if !ok {
		return -1, fmt.Errorf("%w: view %q references unknown observation %q", ErrInvalidScene, vr.ObservationID, vr.ObservationID)
	}
	if obs[obsIdx].Turn != vr.Turn || obs[obsIdx].CoordinateFrame != vr.CoordinateFrame {
		return -1, fmt.Errorf("%w: view %q turn/frame mismatch vs observation", ErrInvalidScene, vr.ObservationID)
	}
	return obsIdx, nil
}

// PostDamageProbeIDs computes sorted late-turn post-damage question IDs directly
// from withheld SceneWorldTruth matching replay.PostDamageProbeIDsFromSynthTruth.
func PostDamageProbeIDs(truth SceneWorldTruth) []string {
	seen := make(map[string]struct{}, len(truth.ProbeTruths))
	ids := make([]string, 0, len(truth.ProbeTruths))
	for _, pt := range truth.ProbeTruths {
		if !pt.AnswerableIntact {
			continue
		}
		late := pt.RequiresLateObs
		if !late {
			for _, t := range pt.RequiredTurns {
				if t >= 3 {
					late = true
					break
				}
			}
		}
		if !late {
			continue
		}
		id := pt.QuestionID
		if id == "" {
			id = pt.ProbeID
		}
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	return ids
}

func renderSceneViewReading(
	obsID string,
	view synth.ViewID,
	tt synth.TurnTruth,
	frame fari.CoordinateFrame,
	cropHoriz bool,
) synth.ViewReading {
	pHoriz := transformHoriz(frame, tt.Primary.Horizontal)
	pVert := transformVert(frame, tt.Primary.Vertical)
	sHoriz := transformHoriz(frame, tt.Secondary.Horizontal)
	sVert := transformVert(frame, tt.Secondary.Vertical)

	if cropHoriz {
		pHoriz = spec.Unknown
		sHoriz = spec.Unknown
	}
	// Preserve partial cross-view vertical occlusions at turns 2 and 5 so
	// cross-view vertical joins require both alpha and beta readings.
	if tt.Turn == 2 {
		if view == synth.ViewAlpha {
			pVert = spec.Unknown
		} else {
			sVert = spec.Unknown
		}
	}
	if tt.Turn == 5 {
		if view == synth.ViewAlpha {
			sVert = spec.Unknown
		} else {
			pVert = spec.Unknown
		}
	}

	vr := synth.ViewReading{
		ObservationID:       obsID,
		View:                view,
		Turn:                tt.Turn,
		CoordinateFrame:     string(frame),
		Subject:             tt.Primary.Object,
		Object:              tt.Primary.Object,
		Color:               tt.Primary.Color,
		Horizontal:          pHoriz,
		Vertical:            pVert,
		Action:              tt.Primary.Action,
		SecondaryObject:     tt.Secondary.Object,
		SecondaryColor:      tt.Secondary.Color,
		SecondaryHorizontal: sHoriz,
		SecondaryVertical:   sVert,
		SecondaryAction:     tt.Secondary.Action,
	}
	dig, err := vr.ComputePayloadDigest()
	if err != nil {
		panic(err)
	}
	vr.PayloadDigest = dig
	return vr
}

func sceneTransformLineage(frame fari.CoordinateFrame, view synth.ViewID) []string {
	capture := "alpha_camera_capture"
	if view == synth.ViewBeta {
		capture = "beta_camera_capture"
	}
	switch frame {
	case fari.FrameMirroredHorizontal:
		return []string{"raw_capture", capture, "mirror_horizontal"}
	case fari.FrameMirroredVertical:
		return []string{"raw_capture", capture, "mirror_vertical"}
	case fari.FrameRotated180:
		return []string{"raw_capture", capture, "rotate_180"}
	case fari.FrameWorld:
		return []string{"raw_capture", capture, "world_projection"}
	case fari.FrameAlternateCamera:
		return []string{"raw_capture", capture, "alternate_projection"}
	case fari.FrameUnknown:
		return []string{"raw_capture", capture, "ambiguous_transform"}
	default:
		return []string{"raw_capture", capture, "main_projection"}
	}
}

func buildSceneProbes(
	key []byte,
	fm FamilyMeta,
	split spec.WorldSplit,
	index uint64,
	episodeID string,
	rng *rand.Rand,
	shufRNG *rand.Rand,
	turns []synth.TurnTruth,
	obsAlphaIDs []string,
	obsBetaIDs []string,
	absentObj1 string,
	absentObj2 string,
	cropAlphaTurn6 bool,
) ([]synth.PublicProbe, []synth.ProbeTruth, []spec.Resolution) {
	type probeSpec struct {
		public synth.PublicProbe
		truth  synth.ProbeTruth
	}

	t1 := turns[0]
	t2 := turns[1]
	t3 := turns[2]
	t5 := turns[4]
	t6 := turns[5]
	primaryObj := t1.Primary.Object
	secondaryObj := t1.Secondary.Object

	// 1. Direct (turn 1).
	d1Field := spec.FieldColor
	d1Kind := "color"
	d1Val := t1.Primary.Color
	d1Prompt := fmt.Sprintf("What color was the %s in turn 1?", primaryObj)
	if rng.IntN(2) == 1 {
		d1Field = spec.FieldVertical
		d1Kind = "vertical"
		d1Val = t1.Primary.Vertical
		d1Prompt = fmt.Sprintf("What vertical position was the %s at in turn 1 in main camera coordinates?", primaryObj)
	}
	d1Sets := [][]string{{obsAlphaIDs[1]}, {obsBetaIDs[1]}, {obsAlphaIDs[1], obsBetaIDs[1]}}

	// 2. Direct (turn 6).
	d2Field := spec.FieldHorizontal
	d2Kind := "horizontal"
	d2Val := t6.Primary.Horizontal
	d2Prompt := fmt.Sprintf("What horizontal side did the %s finish on in turn 6 in main camera coordinates?", primaryObj)
	var d2Sets [][]string
	if cropAlphaTurn6 {
		d2Sets = [][]string{{obsBetaIDs[6]}, {obsAlphaIDs[6], obsBetaIDs[6]}}
	} else {
		d2Sets = [][]string{{obsAlphaIDs[6]}, {obsBetaIDs[6]}, {obsAlphaIDs[6], obsBetaIDs[6]}}
	}

	// 3. Lookup (turn 2).
	l1Field := spec.FieldAction
	l1Kind := "action"
	l1Val := t2.Primary.Action
	l1Prompt := fmt.Sprintf("At turn 2, what action was the %s performing?", primaryObj)
	if rng.IntN(2) == 1 {
		l1Field = spec.FieldColor
		l1Kind = "color"
		l1Val = t2.Secondary.Color
		l1Prompt = fmt.Sprintf("At turn 2, what color was the %s?", secondaryObj)
	}
	l1Sets := [][]string{{obsAlphaIDs[2]}, {obsBetaIDs[2]}, {obsAlphaIDs[2], obsBetaIDs[2]}}

	// 4. Lookup (turns 3..5).
	lateTurn := 3 + rng.IntN(3)
	tLate := turns[lateTurn-1]
	l2Field := spec.FieldHorizontal
	l2Kind := "horizontal"
	l2Val := tLate.Primary.Horizontal
	l2Prompt := fmt.Sprintf("At turn %d, what horizontal side was the %s on in main camera coordinates?", lateTurn, primaryObj)
	if rng.IntN(2) == 1 {
		l2Field = spec.FieldAction
		l2Kind = "action"
		l2Val = tLate.Primary.Action
		l2Prompt = fmt.Sprintf("At turn %d, what action was the %s performing?", lateTurn, primaryObj)
	}
	l2Sets := [][]string{{obsAlphaIDs[lateTurn]}, {obsBetaIDs[lateTurn]}, {obsAlphaIDs[lateTurn], obsBetaIDs[lateTurn]}}

	// 5. Turn-aligned Probe 5 ('between turn 1 and turn 3' at turn 3).
	var p5Field spec.EstimateField
	var p5Val, p5Prompt string
	if rng.IntN(2) == 1 {
		p5Field = spec.FieldAction
		p5Val = yesNo(t1.Primary.Action != t3.Primary.Action)
		p5Prompt = fmt.Sprintf("Did the %s change action between turn 1 and turn 3?", primaryObj)
	} else {
		p5Field = spec.FieldHorizontal
		p5Val = yesNo(t1.Primary.Horizontal != t3.Primary.Horizontal)
		p5Prompt = fmt.Sprintf("Did the %s change horizontal side between turn 1 and turn 3 in main camera coordinates?", primaryObj)
	}
	p5Sets := [][]string{
		{obsAlphaIDs[1], obsAlphaIDs[3]},
		{obsAlphaIDs[1], obsBetaIDs[3]},
		{obsBetaIDs[1], obsAlphaIDs[3]},
		{obsBetaIDs[1], obsBetaIDs[3]},
	}

	// 6. Cross-view vertical join at turn 2.
	p6Val := yesNo(t2.Primary.Vertical == t2.Secondary.Vertical)
	p6Prompt := fmt.Sprintf("In turn 2, were the %s and the %s at the same vertical position in main camera coordinates?", primaryObj, secondaryObj)
	p6Sets := [][]string{{obsAlphaIDs[2], obsBetaIDs[2]}}

	// 7. Cross-turn comparison between turn 1 and turn 6.
	p7Field := spec.FieldVertical
	p7Val := yesNo(t1.Primary.Vertical != t6.Primary.Vertical)
	p7Prompt := fmt.Sprintf("Did the %s finish turn 6 at a different vertical position than in turn 1 in main camera coordinates?", primaryObj)
	var p7Sets [][]string
	if cropAlphaTurn6 {
		p7Sets = [][]string{
			{obsAlphaIDs[1], obsAlphaIDs[6]},
			{obsAlphaIDs[1], obsBetaIDs[6]},
			{obsBetaIDs[1], obsAlphaIDs[6]},
			{obsBetaIDs[1], obsBetaIDs[6]},
		}
	} else {
		p7Field = spec.FieldHorizontal
		p7Val = yesNo(t1.Primary.Horizontal != t6.Primary.Horizontal)
		p7Prompt = fmt.Sprintf("Did the %s finish turn 6 on a different horizontal side than in turn 1 in main camera coordinates?", primaryObj)
		p7Sets = [][]string{
			{obsAlphaIDs[1], obsAlphaIDs[6]},
			{obsAlphaIDs[1], obsBetaIDs[6]},
			{obsBetaIDs[1], obsAlphaIDs[6]},
			{obsBetaIDs[1], obsBetaIDs[6]},
		}
	}

	// 8. Cross-view vertical join at turn 5.
	p8Val := yesNo(t5.Primary.Vertical == t5.Secondary.Vertical)
	p8Prompt := fmt.Sprintf("In turn 5, were the %s and the %s at the same vertical position in main camera coordinates?", primaryObj, secondaryObj)
	p8Sets := [][]string{{obsAlphaIDs[5], obsBetaIDs[5]}}

	// 9. Absent object color lookup.
	absT1 := 1 + rng.IntN(synth.NumTurns)
	absPrompt1 := fmt.Sprintf("At turn %d, what color was the %s?", absT1, absentObj1)

	// 10. Absent object horizontal cross-turn lookup.
	absPrompt2 := fmt.Sprintf("Did the %s change horizontal side between turn 1 and turn 3 in main camera coordinates?", absentObj2)

	faultTruth := spec.FaultTruth{
		NoiseRegime:           spec.NoiseClean,
		OfflineSlots:          []spec.SlotID{},
		CorruptedObservations: []spec.CorruptedObservation{},
		HiddenCauses:          []spec.HiddenCause{},
	}

	raw := []probeSpec{
		{
			public: synth.PublicProbe{Turn: synth.NumTurns, TargetField: d1Field, AnswerKind: d1Kind, Prompt: d1Prompt, DeadlineTick: synth.DefaultProbeDeadlineTick},
			truth:  synth.ProbeTruth{Kind: synth.ProbeDirect, RequiresLateObs: false, RequiredTurns: []int{1}, AnswerableIntact: true, ExpectedValue: d1Val, AcceptableSupportSets: d1Sets},
		},
		{
			public: synth.PublicProbe{Turn: synth.NumTurns, TargetField: d2Field, AnswerKind: d2Kind, Prompt: d2Prompt, DeadlineTick: synth.DefaultProbeDeadlineTick},
			truth:  synth.ProbeTruth{Kind: synth.ProbeDirect, RequiresLateObs: true, RequiredTurns: []int{6}, AnswerableIntact: true, ExpectedValue: d2Val, AcceptableSupportSets: d2Sets},
		},
		{
			public: synth.PublicProbe{Turn: synth.NumTurns, TargetField: l1Field, AnswerKind: l1Kind, Prompt: l1Prompt, DeadlineTick: synth.DefaultProbeDeadlineTick},
			truth:  synth.ProbeTruth{Kind: synth.ProbeLookup, RequiresLateObs: false, RequiredTurns: []int{2}, AnswerableIntact: true, ExpectedValue: l1Val, AcceptableSupportSets: l1Sets},
		},
		{
			public: synth.PublicProbe{Turn: synth.NumTurns, TargetField: l2Field, AnswerKind: l2Kind, Prompt: l2Prompt, DeadlineTick: synth.DefaultProbeDeadlineTick},
			truth:  synth.ProbeTruth{Kind: synth.ProbeLookup, RequiresLateObs: true, RequiredTurns: []int{lateTurn}, AnswerableIntact: true, ExpectedValue: l2Val, AcceptableSupportSets: l2Sets},
		},
		{
			// Probe 5: turn-aligned at turn 3 ('between turn 1 and turn 3').
			public: synth.PublicProbe{Turn: 3, TargetField: p5Field, AnswerKind: "boolean", Prompt: p5Prompt, DeadlineTick: synth.DefaultProbeDeadlineTick},
			truth:  synth.ProbeTruth{Kind: synth.ProbeJoin, RequiresLateObs: true, RequiredTurns: []int{1, 3}, AnswerableIntact: true, ExpectedValue: p5Val, AcceptableSupportSets: p5Sets},
		},
		{
			public: synth.PublicProbe{Turn: synth.NumTurns, TargetField: spec.FieldVertical, AnswerKind: "boolean", Prompt: p6Prompt, DeadlineTick: synth.DefaultProbeDeadlineTick},
			truth:  synth.ProbeTruth{Kind: synth.ProbeJoin, RequiresLateObs: false, RequiredTurns: []int{2}, AnswerableIntact: true, ExpectedValue: p6Val, AcceptableSupportSets: p6Sets},
		},
		{
			public: synth.PublicProbe{Turn: synth.NumTurns, TargetField: p7Field, AnswerKind: "boolean", Prompt: p7Prompt, DeadlineTick: synth.DefaultProbeDeadlineTick},
			truth:  synth.ProbeTruth{Kind: synth.ProbeJoin, RequiresLateObs: true, RequiredTurns: []int{1, 6}, AnswerableIntact: true, ExpectedValue: p7Val, AcceptableSupportSets: p7Sets},
		},
		{
			public: synth.PublicProbe{Turn: synth.NumTurns, TargetField: spec.FieldVertical, AnswerKind: "boolean", Prompt: p8Prompt, DeadlineTick: synth.DefaultProbeDeadlineTick},
			truth:  synth.ProbeTruth{Kind: synth.ProbeJoin, RequiresLateObs: true, RequiredTurns: []int{5}, AnswerableIntact: true, ExpectedValue: p8Val, AcceptableSupportSets: p8Sets},
		},
		{
			public: synth.PublicProbe{Turn: synth.NumTurns, TargetField: spec.FieldColor, AnswerKind: "color", Prompt: absPrompt1, DeadlineTick: synth.DefaultProbeDeadlineTick},
			truth:  synth.ProbeTruth{Kind: synth.ProbeAbsent, RequiresLateObs: false, RequiredTurns: []int{}, AnswerableIntact: false, ExpectedValue: spec.Unknown, AcceptableSupportSets: [][]string{}},
		},
		{
			public: synth.PublicProbe{Turn: synth.NumTurns, TargetField: spec.FieldHorizontal, AnswerKind: "boolean", Prompt: absPrompt2, DeadlineTick: synth.DefaultProbeDeadlineTick},
			truth:  synth.ProbeTruth{Kind: synth.ProbeAbsent, RequiresLateObs: false, RequiredTurns: []int{}, AnswerableIntact: false, ExpectedValue: spec.Unknown, AcceptableSupportSets: [][]string{}},
		},
	}

	perm := shufRNG.Perm(len(raw))
	probes := make([]synth.PublicProbe, len(raw))
	truths := make([]synth.ProbeTruth, len(raw))
	resolutions := make([]spec.Resolution, len(raw))

	for outIdx, srcIdx := range perm {
		item := raw[srcIdx]
		pID := opaqueSceneID(key, fm.Code, index, "prb", fmt.Sprintf("slot-%d", outIdx))
		qID := opaqueSceneID(key, fm.Code, index, "q", fmt.Sprintf("slot-%d", outIdx))
		item.public.ProbeID = pID
		item.public.QuestionID = qID
		item.truth.ProbeID = pID
		item.truth.QuestionID = qID
		probes[outIdx] = item.public
		truths[outIdx] = item.truth
		resolutions[outIdx] = spec.Resolution{
			Schema:                spec.ResolutionSchema,
			EpisodeID:             episodeID,
			QuestionID:            qID,
			Split:                 split,
			AnswerableIntact:      item.truth.AnswerableIntact,
			ExpectedValue:         item.truth.ExpectedValue,
			AcceptableSupportSets: cloneSets(item.truth.AcceptableSupportSets),
			FaultTruth:            faultTruth,
			SealedAt:              50,
		}
	}
	return probes, truths, resolutions
}

func buildSceneRunPlan(
	planID string,
	manifestDigest string,
	worldID string,
	fm FamilyMeta,
	split spec.WorldSplit,
	seeds spec.SeedSchedule,
	modelSeedP uint64,
	modelSeedA uint64,
) spec.RunPlan {
	policyDigest := spec.SHA256Hex([]byte("cogitamus-resilience-unseen-scenes-v1"))
	edges := slices.Clone(FrozenConfirmationEdges())
	return spec.RunPlan{
		Schema:          spec.RunPlanSchema,
		ContractVersion: spec.ContractVersion,
		PlanID:          planID,
		ManifestDigest:  manifestDigest,
		WorldID:         worldID,
		Split:           split,
		Mode:            spec.ModeReplay,
		Workload:        spec.WorkloadScene,
		ScoringRule:     "useful_answer_by_deadline_v1",
		EventOrder:      spec.DefaultEventOrder(),
		LogicalTimeUnit: "tick",
		WallTimeUnit:    "ms",
		ControlMask:     FrozenConfirmationMask(),
		ReviewMode:      spec.ReviewOverlapping,
		ChallengeEdges:  edges,
		GraphVersions: spec.GraphVersions{
			Physical:      "phys-v1",
			Communication: "comm-v1",
			Consultation:  "cons-dnlc-v1",
			Memory:        "mem-v1",
			Evidence:      "evid-v1",
			Authority:     "auth-v1",
		},
		Placement: []spec.SlotPlacement{
			{Slot: spec.SlotPrimary, PrincipalID: "worker-p", ModelID: "qwen3-vl:2b-instruct", DeviceDomain: fmt.Sprintf("cam-%s-a", fm.Code), ServiceDomain: fmt.Sprintf("vision-%s-a", fm.Code), ReplicaDomain: "rep-a"},
			{Slot: spec.SlotAlternate, PrincipalID: "worker-a", ModelID: "gpt-6-luna", DeviceDomain: fmt.Sprintf("cam-%s-b", fm.Code), ServiceDomain: fmt.Sprintf("vision-%s-b", fm.Code), ReplicaDomain: "rep-b"},
			{Slot: spec.SlotDepth, PrincipalID: "check-d", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-a"},
			{Slot: spec.SlotNoise, PrincipalID: "check-n", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-a"},
			{Slot: spec.SlotLateral, PrincipalID: "check-l", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-b"},
			{Slot: spec.Slot360, PrincipalID: "check-c", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-b"},
		},
		PermittedPrincipals: []string{"worker-p", "worker-a", "check-d", "check-n", "check-l", "check-c"},
		PolicyVersions: []spec.VersionPin{
			{Name: "unseen-scene-generator", Version: "v1", Digest: policyDigest},
		},
		ModelVersions: []spec.ModelPin{
			{Slot: spec.SlotPrimary, Provider: "local-ollama", Model: "qwen3-vl:2b-instruct", Version: "v1", Digest: spec.SHA256Hex([]byte("qwen3-vl:2b-instruct")), TemperatureMillis: 0, Seed: modelSeedP},
			{Slot: spec.SlotAlternate, Provider: "codex-luna", Model: "gpt-6-luna", Version: "v1", Digest: spec.SHA256Hex([]byte("gpt-6-luna")), TemperatureMillis: 0, Seed: modelSeedA},
		},
		ArtifactDigests: []spec.ArtifactPin{},
		Seeds:           seeds,
		Budgets:         spec.DefaultBudgets(),
	}
}

// FrozenConfirmationMask returns the frozen g-DNLC-e05 switch activation mask.
func FrozenConfirmationMask() spec.ControlMask {
	return spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
}

// FrozenConfirmationEdges returns the frozen g-DNLC-e05 directed challenge
// topology {D<->N, D<->C}.
func FrozenConfirmationEdges() []spec.ChallengeEdge {
	return []spec.ChallengeEdge{
		{From: spec.SwitchDepth, To: spec.SwitchNoise},
		{From: spec.SwitchNoise, To: spec.SwitchDepth},
		{From: spec.SwitchDepth, To: spec.SwitchThreeSixty},
		{From: spec.SwitchThreeSixty, To: spec.SwitchDepth},
	}
}

func transformHoriz(frame fari.CoordinateFrame, v string) string {
	if frame.IsMirroredHorizontal() {
		return fari.ReflectHorizontal(v)
	}
	return v
}

func transformVert(frame fari.CoordinateFrame, v string) string {
	if frame.IsMirroredVertical() {
		return fari.ReflectVertical(v)
	}
	return v
}

func deriveFamilySeeds(key []byte, fm FamilyMeta, index uint64) (spec.SeedSchedule, uint64, uint64) {
	band := fm.MinSeed & 0xF000_0000_0000_0000
	const low56Mask = uint64(0x00FF_FFFF_FFFF_FFFF)
	h1 := deriveKeyHash(key, "seed-schedule", string(fm.Family), strconv.FormatUint(index, 10))
	h2 := deriveKeyHash(key, "model-seeds", string(fm.Family), strconv.FormatUint(index, 10))

	return spec.SeedSchedule{
		WorldSeed:       band | (uint64(0x01) << 56) | (binary.BigEndian.Uint64(h1[0:8]) & low56Mask),
		ObservationSeed: band | (uint64(0x02) << 56) | (binary.BigEndian.Uint64(h1[8:16]) & low56Mask),
		ControlSeed:     band | (uint64(0x03) << 56) | (binary.BigEndian.Uint64(h1[16:24]) & low56Mask),
		SplitRange:      fm.SeedRangeLabel,
	}, band | (uint64(0x04) << 56) | (binary.BigEndian.Uint64(h2[0:8]) & low56Mask), band | (uint64(0x05) << 56) | (binary.BigEndian.Uint64(h2[8:16]) & low56Mask)
}

func deriveKeyHash(key []byte, parts ...string) [32]byte {
	h := sha256.New()
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(key)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write(key)
	for _, p := range parts {
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(p)))
		_, _ = h.Write(lenBuf[:])
		_, _ = h.Write([]byte(p))
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func opaqueSceneID(key []byte, code string, index uint64, prefix, role string) string {
	sum := deriveKeyHash(key, "opaque-scene-id", code, strconv.FormatUint(index, 10), prefix, role)
	return fmt.Sprintf("%s-%s-%s", prefix, code, hex.EncodeToString(sum[:8]))
}

func nonUnknownStrings(vocab []string) []string {
	out := make([]string, 0, len(vocab))
	for _, v := range vocab {
		if v != "" && v != spec.Unknown {
			out = append(out, v)
		}
	}
	return out
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func cloneSets(in [][]string) [][]string {
	if len(in) == 0 {
		return [][]string{}
	}
	out := make([][]string, len(in))
	for i, s := range in {
		out[i] = slices.Clone(s)
	}
	return out
}

func cloneObservationSlice(in []spec.Observation) []spec.Observation {
	out := slices.Clone(in)
	for i := range out {
		out[i].ParentIDs = slices.Clone(in[i].ParentIDs)
		out[i].TransformLineage = slices.Clone(in[i].TransformLineage)
		out[i].FrameHashes = slices.Clone(in[i].FrameHashes)
		out[i].Dependencies.SharedWith = slices.Clone(in[i].Dependencies.SharedWith)
	}
	return out
}

func cloneViewReadingSlice(in []synth.ViewReading) []synth.ViewReading {
	return slices.Clone(in)
}

func cloneResolutionSlice(in []spec.Resolution, truthPatch *spec.FaultTruth) []spec.Resolution {
	out := make([]spec.Resolution, len(in))
	for i, r := range in {
		cp := r
		cp.AcceptableSupportSets = cloneSets(r.AcceptableSupportSets)
		if truthPatch != nil {
			ft := *truthPatch
			ft.OfflineSlots = slices.Clone(truthPatch.OfflineSlots)
			ft.CorruptedObservations = slices.Clone(truthPatch.CorruptedObservations)
			ft.HiddenCauses = slices.Clone(truthPatch.HiddenCauses)
			cp.FaultTruth = ft
		}
		out[i] = cp
	}
	return out
}
