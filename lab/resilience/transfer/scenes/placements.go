package scenes

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// PlacementKind labels the tested deployment topology in ModelDirectory.
type PlacementKind string

const (
	PlacementDiverseCluster   PlacementKind = "diverse_cross_cluster"
	PlacementColocatedSingle  PlacementKind = "colocated_single_source"
	placementRequirementToken               = "scene-vision-inference"
)

// PlacementSummary captures ModelDirectory diversity selection, cluster outage
// survival, PayloadDigest integrity, and frozen g-DNLC-e05 vs private outcomes.
type PlacementSummary struct {
	Kind                      PlacementKind `json:"kind"`
	DirectoryDiversityOK      bool          `json:"directory_diversity_ok"`
	DiversityError            string        `json:"diversity_error,omitempty"`
	OutageHostCluster         string        `json:"outage_host_cluster"`
	OutageTurn                int           `json:"outage_turn"`
	SurvivingModelsAfterFault int           `json:"surviving_models_after_fault"`
	SurvivingModelIDs         []string      `json:"surviving_model_ids"`
	ModifiedReadingsCount     int           `json:"modified_readings_count"`
	RecomputedDigestsValid    bool          `json:"recomputed_digests_valid"`
	WorldsEvaluated           int           `json:"worlds_evaluated"`
	PrivateMeanScore          float64       `json:"private_mean_score"`
	FrozenMeanScore           float64       `json:"frozen_mean_score"`
	FrozenGainVsPrivate       float64       `json:"frozen_gain_vs_private"`
	PrivateUnsupportedTotal   int           `json:"private_unsupported_total"`
	FrozenUnsupportedTotal    int           `json:"frozen_unsupported_total"`
}

// PlacementRequirement returns the strict scene capability requirement used for
// both primary and alternate model placements.
func PlacementRequirement() model.ModelRequirement {
	return model.ModelRequirement{
		Capabilities: []model.Capability{
			model.CapabilityVision,
			model.CapabilityStructuredJSON,
			model.CapabilityDeterministicSeed,
		},
		MinContextTokens:   4096,
		MinOutputTokens:    512,
		RequireJSON:        true,
		RequireSeedSupport: true,
	}
}

// BuildDiverseDirectory constructs a ModelDirectory with primary and alternate
// slots hosted across disjoint providers, endpoints, model families, and clusters.
func BuildDiverseDirectory() (*model.ModelDirectory, error) {
	return model.NewModelDirectory(
		model.ModelCard{
			Identity: model.ModelIdentity{
				ID:            "slot-primary-edge-qwen3",
				Name:          "qwen3-vl:2b-instruct",
				Version:       "v1",
				Wrapper:       "local-ollama",
				WeightsDigest: spec.SHA256Hex([]byte("qwen3-vl:2b-instruct:v1")),
			},
			Domain: model.FailureDomain{
				Provider:        "edge-ollama",
				ServiceEndpoint: "http://edge-cluster-a.local:11434/v1",
				ModelFamily:     "qwen3-vl",
				HostCluster:     "cluster-edge-a",
				Region:          "us-west-local",
				Wrapper:         "local-ollama",
			},
			Capabilities: []model.Capability{
				model.CapabilityVision,
				model.CapabilityStructuredJSON,
				model.CapabilityDeterministicSeed,
			},
			MaxContextTokens: 8192,
			MaxOutputTokens:  2048,
			Local:            true,
			Metadata:         map[string]string{"role": placementRequirementToken},
		},
		model.ModelCard{
			Identity: model.ModelIdentity{
				ID:            "slot-alt-mesh-luna",
				Name:          "gpt-6-luna",
				Version:       "v1",
				Wrapper:       "comlink-rpc",
				WeightsDigest: spec.SHA256Hex([]byte("gpt-6-luna:v1")),
			},
			Domain: model.FailureDomain{
				Provider:        "comlink-luna",
				ServiceEndpoint: "https://mesh-cluster-b.internal/v1",
				ModelFamily:     "gpt-6",
				HostCluster:     "cluster-mesh-b",
				Region:          "us-east-mesh",
				Wrapper:         "comlink-rpc",
			},
			Capabilities: []model.Capability{
				model.CapabilityVision,
				model.CapabilityStructuredJSON,
				model.CapabilityDeterministicSeed,
			},
			MaxContextTokens: 32768,
			MaxOutputTokens:  4096,
			Local:            false,
			Metadata:         map[string]string{"role": placementRequirementToken},
		},
	)
}

// BuildColocatedDirectory constructs a ModelDirectory where both primary and
// alternate slots share the same provider, endpoint, model family, and cluster.
func BuildColocatedDirectory() (*model.ModelDirectory, error) {
	sharedDomain := model.FailureDomain{
		Provider:        "shared-single-host",
		ServiceEndpoint: "http://colocated-node-01.local:11434/v1",
		ModelFamily:     "shared-vlm-backbone",
		HostCluster:     "cluster-single-01",
		Region:          "rack-01",
		Wrapper:         "shared-gateway",
	}
	caps := []model.Capability{
		model.CapabilityVision,
		model.CapabilityStructuredJSON,
		model.CapabilityDeterministicSeed,
	}
	return model.NewModelDirectory(
		model.ModelCard{
			Identity: model.ModelIdentity{
				ID:            "slot-primary-colocated",
				Name:          "shared-vlm-primary",
				Version:       "v1",
				Wrapper:       "shared-gateway",
				WeightsDigest: spec.SHA256Hex([]byte("shared-vlm-primary:v1")),
			},
			Domain:           sharedDomain,
			Capabilities:     caps,
			MaxContextTokens: 8192,
			MaxOutputTokens:  2048,
			Local:            true,
			Metadata:         map[string]string{"role": placementRequirementToken},
		},
		model.ModelCard{
			Identity: model.ModelIdentity{
				ID:            "slot-alt-colocated",
				Name:          "shared-vlm-alternate",
				Version:       "v1",
				Wrapper:       "shared-gateway",
				WeightsDigest: spec.SHA256Hex([]byte("shared-vlm-alternate:v1")),
			},
			Domain:           sharedDomain,
			Capabilities:     slices.Clone(caps),
			MaxContextTokens: 8192,
			MaxOutputTokens:  2048,
			Local:            true,
			Metadata:         map[string]string{"role": placementRequirementToken},
		},
	)
}

// ApplyClusterOutage mutates a scene clone according to ModelDirectory cluster
// survival under outageFromTurn on outageCluster, recomputing PayloadDigest
// and FrameHashes on every modified reading.
func ApplyClusterOutage(
	w GeneratedSceneWorld,
	kind PlacementKind,
	outageCluster string,
	outageFromTurn int,
) (GeneratedSceneWorld, router.OfflineSchedule, int, bool, error) {
	var dir *model.ModelDirectory
	var err error
	switch kind {
	case PlacementDiverseCluster:
		dir, err = BuildDiverseDirectory()
	case PlacementColocatedSingle:
		dir, err = BuildColocatedDirectory()
	default:
		return GeneratedSceneWorld{}, router.OfflineSchedule{}, 0, false, fmt.Errorf("%w: unknown placement kind %q", ErrInvalidScene, kind)
	}
	if err != nil {
		return GeneratedSceneWorld{}, router.OfflineSchedule{}, 0, false, err
	}

	req := PlacementRequirement()
	var primaryCard, altCard model.ModelCard
	if kind == PlacementDiverseCluster {
		primaryCard, altCard, err = dir.SelectDiversePair(req)
		if err != nil {
			return GeneratedSceneWorld{}, router.OfflineSchedule{}, 0, false, err
		}
	} else {
		cards := dir.List()
		if len(cards) < 2 {
			return GeneratedSceneWorld{}, router.OfflineSchedule{}, 0, false, fmt.Errorf("expected >=2 colocated cards")
		}
		primaryCard = cards[0]
		altCard = cards[1]
	}

	for _, c := range dir.List() {
		if c.Domain.HostCluster == outageCluster {
			if err := dir.SetDisabled(c.Identity.ID, true); err != nil {
				return GeneratedSceneWorld{}, router.OfflineSchedule{}, 0, false, err
			}
		}
	}

	primaryOut := primaryCard.Domain.HostCluster == outageCluster
	altOut := altCard.Domain.HostCluster == outageCluster

	pub := w.Public
	pub.Observations = cloneObservationSlice(w.Public.Observations)
	pub.Views = cloneViewReadingSlice(w.Public.Views)
	if len(pub.Observations) != len(pub.Views) {
		return GeneratedSceneWorld{}, router.OfflineSchedule{}, 0, false, fmt.Errorf("%w: observations/views length mismatch %d != %d", ErrInvalidScene, len(pub.Observations), len(pub.Views))
	}
	obsIdxByID, err := indexSceneObservations(pub.Observations)
	if err != nil {
		return GeneratedSceneWorld{}, router.OfflineSchedule{}, 0, false, err
	}

	sharedRoot := pub.WorldID + "-common-root"
	modifiedCount := 0
	seenViews := make(map[string]struct{}, len(pub.Views))
	for i := range pub.Views {
		vr := &pub.Views[i]
		obsIdx, err := matchViewObservation(pub.Observations, obsIdxByID, *vr, seenViews)
		if err != nil {
			return GeneratedSceneWorld{}, router.OfflineSchedule{}, 0, false, err
		}
		obs := &pub.Observations[obsIdx]
		card := primaryCard
		slotDown := primaryOut
		if vr.View == synth.ViewBeta {
			card = altCard
			slotDown = altOut
		}

		// Reflect ModelDirectory placement metadata cleanly on observation labels.
		obs.Dependencies.ModelFamily = card.Domain.ModelFamily
		obs.Dependencies.Service = card.Domain.ServiceEndpoint
		if kind == PlacementColocatedSingle {
			// Single common-source deployment shares physical upstream dependency chain.
			obs.SourceRoot = sharedRoot
			obs.Dependencies.Device = "shared-device-" + outageCluster
		}

		if slotDown && vr.Turn >= outageFromTurn {
			vr.Object = spec.Unknown
			vr.Color = spec.Unknown
			vr.Horizontal = spec.Unknown
			vr.Vertical = spec.Unknown
			vr.Action = spec.Unknown
			vr.SecondaryObject = spec.Unknown
			vr.SecondaryColor = spec.Unknown
			vr.SecondaryHorizontal = spec.Unknown
			vr.SecondaryVertical = spec.Unknown
			vr.SecondaryAction = spec.Unknown
			if err := RecomputeObservationIntegrity(obs, vr); err != nil {
				return GeneratedSceneWorld{}, router.OfflineSchedule{}, 0, false, err
			}
			obs.Status = spec.ObsMissing
			modifiedCount++
		}
	}

	digestsOK := true
	for i := range pub.Views {
		vr := pub.Views[i]
		obsIdx, ok := obsIdxByID[vr.ObservationID]
		if !ok {
			digestsOK = false
			break
		}
		obs := pub.Observations[obsIdx]
		if err := vr.Validate(); err != nil {
			digestsOK = false
			break
		}
		if obs.PayloadDigest != vr.PayloadDigest || len(obs.FrameHashes) == 0 {
			digestsOK = false
			break
		}
		wantFH, err := vr.ComputeFrameHash()
		if err != nil || obs.FrameHashes[0] != wantFH {
			digestsOK = false
			break
		}
	}

	var rules []router.SlotOfflineRule
	if primaryOut {
		rules = append(rules, router.SlotOfflineRule{Slot: spec.SlotPrimary, FromTurn: outageFromTurn})
	}
	if altOut {
		rules = append(rules, router.SlotOfflineRule{Slot: spec.SlotAlternate, FromTurn: outageFromTurn})
	}
	sched := router.OfflineSchedule{Rules: rules}
	if len(rules) > 0 {
		if err := sched.Validate(); err != nil {
			return GeneratedSceneWorld{}, router.OfflineSchedule{}, 0, false, err
		}
	}

	truth := w.Truth
	offlineSlots := make([]spec.SlotID, 0, 2)
	if primaryOut {
		offlineSlots = append(offlineSlots, spec.SlotPrimary)
	}
	if altOut {
		offlineSlots = append(offlineSlots, spec.SlotAlternate)
	}
	patchTruth := spec.FaultTruth{
		NoiseRegime:  spec.NoiseIndependent,
		OfflineSlots: offlineSlots,
	}
	if kind == PlacementColocatedSingle {
		patchTruth.NoiseRegime = spec.NoiseShared
	}
	truth.Resolutions = cloneResolutionSlice(w.Truth.Resolutions, &patchTruth)

	outWorld := GeneratedSceneWorld{Public: pub, Truth: truth}
	return outWorld, sched, modifiedCount, digestsOK, nil
}

// SelectPostFaultSurvivor queries dir for an enabled ModelCard matching req
// after a cluster or slot outage. When allowNotFound is true, model.ErrModelNotFound
// returns an empty slice with nil error; all other errors (and ErrModelNotFound
// when allowNotFound is false) are returned so failures never masquerade as
// zero survivors.
func SelectPostFaultSurvivor(dir *model.ModelDirectory, req model.ModelRequirement, allowNotFound bool) ([]string, error) {
	if dir == nil {
		return nil, fmt.Errorf("%w: nil ModelDirectory", model.ErrModelNotFound)
	}
	card, err := dir.Select(req)
	if err != nil {
		if allowNotFound && errors.Is(err, model.ErrModelNotFound) {
			return []string{}, nil
		}
		return nil, err
	}
	if card.Identity.ID == "" {
		return []string{}, nil
	}
	return []string{card.Identity.ID}, nil
}

// EvaluatePlacements compares diverse cross-cluster placement vs colocated
// single-source outage across the supplied unseen scene worlds via ModelDirectory.
func EvaluatePlacements(worlds []GeneratedSceneWorld) ([]PlacementSummary, error) {
	divDir, err := BuildDiverseDirectory()
	if err != nil {
		return nil, err
	}
	colDir, err := BuildColocatedDirectory()
	if err != nil {
		return nil, err
	}
	return EvaluatePlacementsWithDirectories(worlds, PlacementRequirement(), divDir, colDir)
}

// EvaluatePlacementsWithDirectories runs EvaluatePlacements against explicit
// requirement and ModelDirectory instances, propagating any post-outage Select
// errors (and rejecting non-ErrModelNotFound errors even on colocated outage).
func EvaluatePlacementsWithDirectories(
	worlds []GeneratedSceneWorld,
	req model.ModelRequirement,
	divDir *model.ModelDirectory,
	colDir *model.ModelDirectory,
) ([]PlacementSummary, error) {
	if divDir == nil || colDir == nil {
		return nil, fmt.Errorf("%w: nil ModelDirectory", model.ErrModelNotFound)
	}

	// Verify directory diversity contracts first.
	if _, _, err := divDir.SelectDiversePair(req); err != nil {
		return nil, fmt.Errorf("diverse directory failed pair selection: %w", err)
	}
	if err := divDir.SetDisabled("slot-primary-edge-qwen3", true); err != nil {
		return nil, err
	}
	divSurviving, err := SelectPostFaultSurvivor(divDir, req, false)
	if err != nil {
		return nil, fmt.Errorf("diverse directory post-fault select: %w", err)
	}

	_, _, colPairErr := colDir.SelectDiversePair(req)
	if !errors.Is(colPairErr, model.ErrNoDiverseFailureDomain) {
		return nil, fmt.Errorf("expected ErrNoDiverseFailureDomain for colocated directory, got %v", colPairErr)
	}
	for _, c := range colDir.List() {
		if c.Domain.HostCluster == "cluster-single-01" {
			if err := colDir.SetDisabled(c.Identity.ID, true); err != nil {
				return nil, err
			}
		}
	}
	colSurviving, err := SelectPostFaultSurvivor(colDir, req, true)
	if err != nil {
		return nil, fmt.Errorf("colocated directory post-fault select: %w", err)
	}

	configs := []struct {
		kind          PlacementKind
		diversityOK   bool
		diversityErr  string
		outageCluster string
		survivingIDs  []string
	}{
		{
			kind:          PlacementDiverseCluster,
			diversityOK:   true,
			outageCluster: "cluster-edge-a",
			survivingIDs:  divSurviving,
		},
		{
			kind:          PlacementColocatedSingle,
			diversityOK:   false,
			diversityErr:  colPairErr.Error(),
			outageCluster: "cluster-single-01",
			survivingIDs:  colSurviving,
		},
	}

	summaries := make([]PlacementSummary, 0, len(configs))
	workers := min(runtime.GOMAXPROCS(0), len(worlds))
	if workers < 1 {
		workers = 1
	}

	for _, cfg := range configs {
		type worldOutcome struct {
			modCnt      int
			digOK       bool
			privRate    float64
			frozenRate  float64
			privUnsup   int
			frozenUnsup int
			err         error
		}
		outcomes := make([]worldOutcome, len(worlds))
		jobs := make(chan int, len(worlds))
		for i := range worlds {
			jobs <- i
		}
		close(jobs)

		var wg sync.WaitGroup
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				privRouter, rErr := replay.NewConfiguredRouter(
					replay.WithControlMask(FrozenConfirmationMask()),
					replay.WithPeerDiagnosisForMissingFields(true),
					replay.WithStrictDependencies(true),
				)
				if rErr != nil {
					for idx := range jobs {
						outcomes[idx] = worldOutcome{err: rErr}
					}
					return
				}
				frzRouter, rErr := replay.NewConfiguredRouter(
					replay.WithControlMask(FrozenConfirmationMask()),
					replay.WithChallengeEdges(FrozenConfirmationEdges()...),
					replay.WithPeerDiagnosisForMissingFields(true),
					replay.WithStrictDependencies(true),
				)
				if rErr != nil {
					for idx := range jobs {
						outcomes[idx] = worldOutcome{err: rErr}
					}
					return
				}
				for idx := range jobs {
					modW, sched, modCnt, digOK, err := ApplyClusterOutage(worlds[idx], cfg.kind, cfg.outageCluster, 3)
					if err != nil {
						outcomes[idx] = worldOutcome{err: err}
						continue
					}
					ep, err := EpisodeFromSceneWorld(modW, sched)
					if err != nil {
						outcomes[idx] = worldOutcome{err: err}
						continue
					}
					privRep, err := runArmWithRouter(privRouter, ep, modW.Truth.Resolutions, FrozenConfirmationMask(), nil, spec.ReviewPrivate)
					if err != nil {
						outcomes[idx] = worldOutcome{err: err}
						continue
					}
					frzRep, err := runArmWithRouter(frzRouter, ep, modW.Truth.Resolutions, FrozenConfirmationMask(), FrozenConfirmationEdges(), spec.ReviewOverlapping)
					if err != nil {
						outcomes[idx] = worldOutcome{err: err}
						continue
					}
					outcomes[idx] = worldOutcome{
						modCnt:      modCnt,
						digOK:       digOK,
						privRate:    privRep.UsefulRate,
						frozenRate:  frzRep.UsefulRate,
						privUnsup:   privRep.UnsupportedAnswerCount,
						frozenUnsup: frzRep.UnsupportedAnswerCount,
					}
				}
			}()
		}
		wg.Wait()

		var privSum, frozenSum float64
		var privUnsup, frozenUnsup, modTotal int
		allDigestsOK := true
		for _, o := range outcomes {
			if o.err != nil {
				return nil, o.err
			}
			modTotal += o.modCnt
			if !o.digOK {
				allDigestsOK = false
			}
			privSum += o.privRate
			frozenSum += o.frozenRate
			privUnsup += o.privUnsup
			frozenUnsup += o.frozenUnsup
		}
		n := float64(max(len(worlds), 1))
		summaries = append(summaries, PlacementSummary{
			Kind:                      cfg.kind,
			DirectoryDiversityOK:      cfg.diversityOK,
			DiversityError:            cfg.diversityErr,
			OutageHostCluster:         cfg.outageCluster,
			OutageTurn:                3,
			SurvivingModelsAfterFault: len(cfg.survivingIDs),
			SurvivingModelIDs:         cfg.survivingIDs,
			ModifiedReadingsCount:     modTotal,
			RecomputedDigestsValid:    allDigestsOK,
			WorldsEvaluated:           len(worlds),
			PrivateMeanScore:          privSum / n,
			FrozenMeanScore:           frozenSum / n,
			FrozenGainVsPrivate:       (frozenSum - privSum) / n,
			PrivateUnsupportedTotal:   privUnsup,
			FrozenUnsupportedTotal:    frozenUnsup,
		})
	}
	return summaries, nil
}

// EpisodeFromSceneWorld converts a worker-facing GeneratedSceneWorld (plus
// optional OfflineSchedule) into a replay.EpisodeSpec without sealed leakage.
func EpisodeFromSceneWorld(w GeneratedSceneWorld, sched router.OfflineSchedule) (replay.EpisodeSpec, error) {
	pub := w.Public
	if err := pub.Plan.Validate(); err != nil {
		return replay.EpisodeSpec{}, err
	}
	if len(sched.Rules) > 0 {
		if err := sched.Validate(); err != nil {
			return replay.EpisodeSpec{}, err
		}
	}
	obs := cloneObservationSlice(pub.Observations)
	if len(obs) != len(pub.Views) {
		return replay.EpisodeSpec{}, fmt.Errorf("%w: observations/views length mismatch %d != %d", ErrInvalidScene, len(obs), len(pub.Views))
	}
	obsIdxByID, err := indexSceneObservations(obs)
	if err != nil {
		return replay.EpisodeSpec{}, err
	}
	obsSlots := make(map[string]spec.SlotID, len(obs))
	offlineBySlot := make(map[spec.SlotID]int)
	for _, r := range sched.Rules {
		if prev, ok := offlineBySlot[r.Slot]; !ok || r.FromTurn < prev {
			offlineBySlot[r.Slot] = r.FromTurn
		}
	}

	estimates := make([]spec.Estimate, 0, len(pub.Views))
	viewReadings := make([]synth.ViewReading, 0, len(pub.Views))
	seenViews := make(map[string]struct{}, len(pub.Views))

	for _, vr := range pub.Views {
		obsIdx, err := matchViewObservation(obs, obsIdxByID, vr, seenViews)
		if err != nil {
			return replay.EpisodeSpec{}, err
		}
		role := spec.RolePrimary
		slot := spec.SlotPrimary
		if vr.View == synth.ViewBeta {
			role = spec.RoleAlternate
			slot = spec.SlotAlternate
		}
		obsSlots[vr.ObservationID] = slot

		obj, col, horiz, vert, act := vr.Object, vr.Color, vr.Horizontal, vr.Vertical, vr.Action
		status := spec.StatusTentative
		offline := false
		if obs[obsIdx].Status == spec.ObsMissing {
			offline = true
		} else if fromTurn, off := offlineBySlot[slot]; off && (fromTurn <= 1 || vr.Turn >= fromTurn) {
			offline = true
		}
		if offline {
			status = spec.StatusAbstained
			obj, col, horiz, vert, act = spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown, spec.Unknown
		} else {
			viewReadings = append(viewReadings, vr)
		}

		est := spec.Estimate{
			RevisionID: fmt.Sprintf("est-%s-t%d-%s", pub.EpisodeID, vr.Turn, vr.View),
			EpisodeID:  pub.EpisodeID,
			Turn:       vr.Turn,
			Subject:    vr.Subject,
			EventTime:  int64(vr.Turn) * 100,
			Role:       role,
			Object:     obj,
			Color:      col,
			Horizontal: horiz,
			Vertical:   vert,
			Action:     act,
			SourceRefs: []string{vr.ObservationID},
			Status:     status,
		}.WithSyncedUnknowns()
		estimates = append(estimates, est)
	}

	probes := make([]fari.PublicProbe, 0, len(pub.Probes))
	for _, p := range pub.Probes {
		probes = append(probes, fari.PublicProbe{
			ProbeID:      p.ProbeID,
			QuestionID:   p.QuestionID,
			Turn:         p.Turn,
			TargetField:  p.TargetField,
			Prompt:       p.Prompt,
			DeadlineTick: p.DeadlineTick,
		})
	}

	return replay.EpisodeSpec{
		EpisodeID:          pub.EpisodeID,
		Plan:               pub.Plan,
		Observations:       obs,
		Estimates:          estimates,
		ViewReadings:       viewReadings,
		OfflineSchedule:    sched,
		ObservationSlots:   obsSlots,
		Probes:             probes,
		PostDamageProbeIDs: PostDamageProbeIDs(w.Truth),
	}, nil
}

func executeConfiguredEpisode(
	ep replay.EpisodeSpec,
	resolutions []spec.Resolution,
	mask spec.ControlMask,
	edges []spec.ChallengeEdge,
	reviewMode spec.ReviewMode,
) (grader.EpisodeReport, error) {
	return executeConfiguredEpisodeWithSeeded(ep, resolutions, mask, edges, reviewMode, false)
}

func executeConfiguredEpisodeWithSeeded(
	ep replay.EpisodeSpec,
	resolutions []spec.Resolution,
	mask spec.ControlMask,
	edges []spec.ChallengeEdge,
	reviewMode spec.ReviewMode,
	requireExplicitTransform bool,
) (grader.EpisodeReport, error) {
	r, err := replay.NewConfiguredRouter(
		replay.WithControlMask(mask),
		replay.WithChallengeEdges(edges...),
		replay.WithPeerDiagnosisForMissingFields(true),
		replay.WithStrictDependencies(true),
		replay.WithRequireExplicitTransform(requireExplicitTransform),
	)
	if err != nil {
		return grader.EpisodeReport{}, err
	}

	budgets := ep.Plan.Budgets
	if budgets.MaxChallengesPerCheck <= 0 {
		budgets = spec.DefaultBudgets()
	}

	execRes, err := r.RouteEpisode(router.EpisodeInput{
		EpisodeID:        ep.EpisodeID,
		ControlMask:      mask,
		ReviewMode:       reviewMode,
		ChallengeEdges:   slices.Clone(edges),
		OfflineSchedule:  ep.OfflineSchedule,
		ObservationSlots: ep.ObservationSlots,
		Observations:     ep.Observations,
		Estimates:        ep.Estimates,
		SeededChallenges: ep.SeededChallenges,
		Budgets:          budgets,
	})
	if err != nil {
		return grader.EpisodeReport{}, err
	}

	answers, err := replay.AnswerProbes(ep, execRes)
	if err != nil {
		return grader.EpisodeReport{}, err
	}

	var faultTruth spec.FaultTruth
	if len(resolutions) > 0 {
		faultTruth = resolutions[0].FaultTruth
	}
	opts := []grader.Option{
		grader.WithObservations(ep.Observations),
		grader.WithFaultTruth(faultTruth),
	}
	if len(ep.PostDamageProbeIDs) > 0 {
		opts = append(opts, grader.WithPostDamageProbes(ep.PostDamageProbeIDs...))
	}
	rep, err := grader.GradeEpisodeResolutions(answers, resolutions, opts...)
	if err != nil {
		return grader.EpisodeReport{}, err
	}
	return rep, nil
}
