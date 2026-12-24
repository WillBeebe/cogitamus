package scenes

import (
	"fmt"
	"slices"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// CounterexampleResult captures private, frozen (g-DNLC-e05), and full (12-edge)
// outcomes for one explicitly constructed counterexample scene where frozen
// g-DNLC-e05 gains vanish or invert.
type CounterexampleResult struct {
	ID                       string  `json:"id"`
	Title                    string  `json:"title"`
	Mechanism                string  `json:"mechanism"`
	ExpectedRelation         string  `json:"expected_relation"`
	Verified                 bool    `json:"verified"`
	PrivateUsefulRate        float64 `json:"private_useful_rate"`
	FrozenUsefulRate         float64 `json:"frozen_useful_rate"`
	FullUsefulRate           float64 `json:"full_useful_rate"`
	FrozenGainVsPrivate      float64 `json:"frozen_gain_vs_private"`
	FullMinusFrozen          float64 `json:"full_minus_frozen"`
	PrivateFalseAnswers      int     `json:"private_false_answers"`
	FrozenFalseAnswers       int     `json:"frozen_false_answers"`
	FullFalseAnswers         int     `json:"full_false_answers"`
	PrivateUnsupported       int     `json:"private_unsupported"`
	FrozenUnsupported        int     `json:"frozen_unsupported"`
	FullUnsupported          int     `json:"full_unsupported"`
	ModifiedReadingsDigested int     `json:"modified_readings_digested"`
}

// FullOverlappingEdges returns all 12 directed inter-switch edges across D, N, L, C.
func FullOverlappingEdges() []spec.ChallengeEdge {
	roles := []spec.SwitchRole{
		spec.SwitchDepth,
		spec.SwitchNoise,
		spec.SwitchLateral,
		spec.SwitchThreeSixty,
	}
	edges := make([]spec.ChallengeEdge, 0, 12)
	for _, from := range roles {
		for _, to := range roles {
			if from != to {
				edges = append(edges, spec.ChallengeEdge{From: from, To: to})
			}
		}
	}
	return edges
}

// EvaluateCounterexamples constructs and evaluates all four explicit failure/
// inversion counterexample scenes where frozen g-DNLC-e05 gains vanish or invert.
func EvaluateCounterexamples() ([]CounterexampleResult, error) {
	fns := []func() (CounterexampleResult, error){
		evalCounterexampleLateralToThreeSixtyDepthOffline,
		evalCounterexampleCommonSourceOutage,
		evalCounterexampleCorrelatedSystematicBias,
		evalCounterexampleAmbiguousReflection,
	}
	results := make([]CounterexampleResult, len(fns))
	errs := make([]error, len(fns))
	var wg sync.WaitGroup
	for i, fn := range fns {
		wg.Add(1)
		go func(idx int, f func() (CounterexampleResult, error)) {
			defer wg.Done()
			results[idx], errs[idx] = f()
		}(i, fn)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return results, nil
}

// Counterexample 1: L->C ReasonMissingDependency challenge on Horizontal==unknown
// while SlotDepth is offline. Because g-DNLC-e05 only wires {D<->N, D<->C}
// and omits L->C, C strips ReasonMirroredFrame under Depth outage while full
// (12-edge DNLC with L->C) delivers L's diagnosis and solves Turn 6 Horizontal.
func evalCounterexampleLateralToThreeSixtyDepthOffline() (CounterexampleResult, error) {
	w, err := GenerateUnseenScene(UnseenSceneConfig{
		Family:   FamilyOrchard,
		Index:    1,
		PairMode: true,
		Mirror:   true,
	})
	if err != nil {
		return CounterexampleResult{}, err
	}

	pub := w.Public
	pub.Observations = cloneObservationSlice(w.Public.Observations)
	pub.Views = cloneViewReadingSlice(w.Public.Views)

	obsIdxByID, err := indexSceneObservations(pub.Observations)
	if err != nil {
		return CounterexampleResult{}, err
	}
	seenViews := make(map[string]struct{}, len(pub.Views))

	t6Truth := w.Truth.Turns[5]
	var alphaObsT6ID, betaObsT6ID string
	modified := 0
	for i := range pub.Views {
		vr := &pub.Views[i]
		obsIdx, err := matchViewObservation(pub.Observations, obsIdxByID, *vr, seenViews)
		if err != nil {
			return CounterexampleResult{}, err
		}
		obs := &pub.Observations[obsIdx]
		if vr.Turn != 6 {
			continue
		}
		if vr.View == synth.ViewAlpha {
			alphaObsT6ID = vr.ObservationID
			vr.Horizontal = spec.Unknown
			vr.SecondaryHorizontal = spec.Unknown
			obs.CoordinateFrame = string(fari.FrameMainCamera)
			obs.TransformLineage = []string{"raw_capture", "alpha_camera_capture", "main_projection"}
			if err := RecomputeObservationIntegrity(obs, vr); err != nil {
				return CounterexampleResult{}, err
			}
			modified++
		} else if vr.View == synth.ViewBeta {
			betaObsT6ID = vr.ObservationID
			vr.CoordinateFrame = string(fari.FrameMirroredHorizontal)
			vr.Horizontal = fari.ReflectHorizontal(t6Truth.Primary.Horizontal)
			vr.SecondaryHorizontal = fari.ReflectHorizontal(t6Truth.Secondary.Horizontal)
			obs.CoordinateFrame = string(fari.FrameMirroredHorizontal)
			obs.TransformLineage = []string{"raw_capture", "beta_camera_capture", "mirror_horizontal"}
			if err := RecomputeObservationIntegrity(obs, vr); err != nil {
				return CounterexampleResult{}, err
			}
			modified++
		}
	}

	// Ensure Turn 6 direct probe queries Primary.Horizontal and accepts Beta support.
	resolutions := cloneResolutionSlice(w.Truth.Resolutions, nil)
	for i := range pub.Probes {
		pt := &w.Truth.ProbeTruths[i]
		if pt.Kind == synth.ProbeDirect && slices.Equal(pt.RequiredTurns, []int{6}) {
			pub.Probes[i].TargetField = spec.FieldHorizontal
			pub.Probes[i].AnswerKind = "horizontal"
			pub.Probes[i].Prompt = fmt.Sprintf("What horizontal side did the %s finish on in turn 6 in main camera coordinates?", t6Truth.Primary.Object)
			for j := range resolutions {
				if resolutions[j].QuestionID == pub.Probes[i].QuestionID {
					resolutions[j].ExpectedValue = t6Truth.Primary.Horizontal
					resolutions[j].AcceptableSupportSets = [][]string{
						{betaObsT6ID},
						{alphaObsT6ID, betaObsT6ID},
					}
				}
			}
			break
		}
	}

	sched := router.OfflineSchedule{
		Rules: []router.SlotOfflineRule{
			{Slot: spec.SlotDepth, FromTurn: 1},
		},
	}
	wMod := GeneratedSceneWorld{Public: pub, Truth: w.Truth}
	ep, err := EpisodeFromSceneWorld(wMod, sched)
	if err != nil {
		return CounterexampleResult{}, err
	}
	primT6RevID := fmt.Sprintf("est-%s-t6-%s", pub.EpisodeID, synth.ViewAlpha)
	ep.SeededChallenges = []spec.Challenge{
		{
			ChallengeID:      fmt.Sprintf("ch-lc-miss-%s", pub.FamilyCode),
			EpisodeID:        pub.EpisodeID,
			SourceCheck:      spec.SwitchLateral,
			TargetRevisionID: primT6RevID,
			TargetField:      spec.FieldHorizontal,
			ReasonCode:       spec.ReasonMissingDependency,
			SupportingRefs:   []string{alphaObsT6ID},
			ConflictingRefs:  []string{},
			RemainingRounds:  1,
			ReplyDeadline:    900,
		},
	}

	priv, err := executeConfiguredEpisodeWithSeeded(ep, resolutions, FrozenConfirmationMask(), nil, spec.ReviewPrivate, false)
	if err != nil {
		return CounterexampleResult{}, err
	}
	frozen, err := executeConfiguredEpisodeWithSeeded(ep, resolutions, FrozenConfirmationMask(), FrozenConfirmationEdges(), spec.ReviewOverlapping, false)
	if err != nil {
		return CounterexampleResult{}, err
	}
	full, err := executeConfiguredEpisodeWithSeeded(ep, resolutions, FrozenConfirmationMask(), FullOverlappingEdges(), spec.ReviewOverlapping, false)
	if err != nil {
		return CounterexampleResult{}, err
	}

	return CounterexampleResult{
		ID:                       "cx_l_to_c_depth_offline",
		Title:                    "L->C ReasonMissingDependency on Horizontal==unknown while SlotDepth offline",
		Mechanism:                "With SlotDepth offline, Switch L emits ReasonMissingDependency on Turn 6 Primary Horizontal==unknown; full delivers L->C so C repairs mirrored Beta, whereas g-DNLC-e05 omits L->C and strips ReasonMirroredFrame.",
		ExpectedRelation:         "full_useful_rate > frozen_useful_rate",
		Verified:                 full.UsefulRate > frozen.UsefulRate && frozen.UsefulRate == priv.UsefulRate,
		PrivateUsefulRate:        priv.UsefulRate,
		FrozenUsefulRate:         frozen.UsefulRate,
		FullUsefulRate:           full.UsefulRate,
		FrozenGainVsPrivate:      frozen.UsefulRate - priv.UsefulRate,
		FullMinusFrozen:          full.UsefulRate - frozen.UsefulRate,
		PrivateFalseAnswers:      priv.FalseAnswerCount,
		FrozenFalseAnswers:       frozen.FalseAnswerCount,
		FullFalseAnswers:         full.FalseAnswerCount,
		PrivateUnsupported:       priv.UnsupportedAnswerCount,
		FrozenUnsupported:        frozen.UnsupportedAnswerCount,
		FullUnsupported:          full.UnsupportedAnswerCount,
		ModifiedReadingsDigested: modified,
	}, nil
}

// Counterexample 2: Colocated single-source outage collapses both views simultaneously.
func evalCounterexampleCommonSourceOutage() (CounterexampleResult, error) {
	w, err := GenerateUnseenScene(UnseenSceneConfig{
		Family:   FamilyTransit,
		Index:    3,
		PairMode: true,
		Mirror:   true,
	})
	if err != nil {
		return CounterexampleResult{}, err
	}

	modW, sched, modCnt, digsOK, err := ApplyClusterOutage(w, PlacementColocatedSingle, "cluster-single-01", 3)
	if err != nil {
		return CounterexampleResult{}, err
	}
	if !digsOK {
		return CounterexampleResult{}, fmt.Errorf("common-source outage digest verification failed")
	}

	ep, err := EpisodeFromSceneWorld(modW, sched)
	if err != nil {
		return CounterexampleResult{}, err
	}
	priv, frozen, full, err := runPrivateFrozenFull(ep, modW.Truth.Resolutions, false)
	if err != nil {
		return CounterexampleResult{}, err
	}

	return CounterexampleResult{
		ID:                       "cx_common_source_outage",
		Title:                    "Colocated common-source cluster outage (ModelDirectory)",
		Mechanism:                "Both Alpha and Beta share cluster-single-01; single-cluster outage disables both views from Turn 3 onward, collapsing g-DNLC-e05 recovery vs private to <= 0.",
		ExpectedRelation:         "frozen_gain_vs_private <= 0 && full_minus_frozen <= 0",
		Verified:                 frozen.UsefulRate <= priv.UsefulRate && (full.UsefulRate-frozen.UsefulRate) <= 0,
		PrivateUsefulRate:        priv.UsefulRate,
		FrozenUsefulRate:         frozen.UsefulRate,
		FullUsefulRate:           full.UsefulRate,
		FrozenGainVsPrivate:      frozen.UsefulRate - priv.UsefulRate,
		FullMinusFrozen:          full.UsefulRate - frozen.UsefulRate,
		PrivateFalseAnswers:      priv.FalseAnswerCount,
		FrozenFalseAnswers:       frozen.FalseAnswerCount,
		FullFalseAnswers:         full.FalseAnswerCount,
		PrivateUnsupported:       priv.UnsupportedAnswerCount,
		FrozenUnsupported:        frozen.UnsupportedAnswerCount,
		FullUnsupported:          full.UnsupportedAnswerCount,
		ModifiedReadingsDigested: modCnt,
	}, nil
}

// Counterexample 3: Correlated systematic bias turns D->C mirror repair into an
// inversion against private safe abstention (frozen FalseAnswers > private).
func evalCounterexampleCorrelatedSystematicBias() (CounterexampleResult, error) {
	w, err := GenerateUnseenScene(UnseenSceneConfig{
		Family:   FamilyStudio,
		Index:    3,
		PairMode: true,
		Mirror:   true,
	})
	if err != nil {
		return CounterexampleResult{}, err
	}

	pub := w.Public
	pub.Observations = cloneObservationSlice(w.Public.Observations)
	pub.Views = cloneViewReadingSlice(w.Public.Views)

	obsIdxByID, err := indexSceneObservations(pub.Observations)
	if err != nil {
		return CounterexampleResult{}, err
	}
	seenViews := make(map[string]struct{}, len(pub.Views))

	t6Truth := w.Truth.Turns[5]
	// Force corrupted biased horizontal (true left/right written directly into
	// FrameMirroredHorizontal so alignment produces opposite/wrong main side).
	wrongReflected := t6Truth.Primary.Horizontal
	if wrongReflected == spec.Unknown || wrongReflected == "center" {
		wrongReflected = "left"
	}
	var alphaObsT6ID, betaObsT6ID string
	modified := 0
	for i := range pub.Views {
		vr := &pub.Views[i]
		obsIdx, err := matchViewObservation(pub.Observations, obsIdxByID, *vr, seenViews)
		if err != nil {
			return CounterexampleResult{}, err
		}
		obs := &pub.Observations[obsIdx]
		if vr.Turn >= 3 && vr.Turn <= 5 {
			// Correlated shared bias across both views on Action/Color makes both
			// views systematically agree on a false non-true action/color.
			wrongAct := oppositeAction(w.Truth.Turns[vr.Turn-1].Primary.Action)
			vr.Action = wrongAct
			if err := RecomputeObservationIntegrity(obs, vr); err != nil {
				return CounterexampleResult{}, err
			}
			modified++
		}
		if vr.Turn == 6 {
			if vr.View == synth.ViewAlpha {
				alphaObsT6ID = vr.ObservationID
				vr.Horizontal = spec.Unknown
				vr.SecondaryHorizontal = spec.Unknown
				obs.CoordinateFrame = string(fari.FrameMainCamera)
				obs.TransformLineage = []string{"raw_capture", "alpha_camera_capture", "main_projection"}
				if err := RecomputeObservationIntegrity(obs, vr); err != nil {
					return CounterexampleResult{}, err
				}
				modified++
			} else if vr.View == synth.ViewBeta {
				betaObsT6ID = vr.ObservationID
				vr.CoordinateFrame = string(fari.FrameMirroredHorizontal)
				vr.Horizontal = wrongReflected
				obs.CoordinateFrame = string(fari.FrameMirroredHorizontal)
				obs.TransformLineage = []string{"raw_capture", "beta_camera_capture", "mirror_horizontal"}
				if err := RecomputeObservationIntegrity(obs, vr); err != nil {
					return CounterexampleResult{}, err
				}
				modified++
			}
		}
	}

	resolutions := cloneResolutionSlice(w.Truth.Resolutions, &spec.FaultTruth{
		NoiseRegime: spec.NoiseShared,
	})
	for i := range pub.Probes {
		pt := &w.Truth.ProbeTruths[i]
		if pt.Kind == synth.ProbeDirect && slices.Equal(pt.RequiredTurns, []int{6}) {
			pub.Probes[i].TargetField = spec.FieldHorizontal
			pub.Probes[i].AnswerKind = "horizontal"
			pub.Probes[i].Prompt = fmt.Sprintf("What horizontal side did the %s finish on in turn 6 in main camera coordinates?", t6Truth.Primary.Object)
			for j := range resolutions {
				if resolutions[j].QuestionID == pub.Probes[i].QuestionID {
					resolutions[j].ExpectedValue = t6Truth.Primary.Horizontal
					resolutions[j].AcceptableSupportSets = [][]string{
						{betaObsT6ID},
						{alphaObsT6ID, betaObsT6ID},
					}
				}
			}
			break
		}
	}

	wMod := GeneratedSceneWorld{Public: pub, Truth: w.Truth}
	ep, err := EpisodeFromSceneWorld(wMod, router.OfflineSchedule{})
	if err != nil {
		return CounterexampleResult{}, err
	}
	primT6RevID := fmt.Sprintf("est-%s-t6-%s", pub.EpisodeID, synth.ViewAlpha)
	// Switch D flags missing Turn-6 primary horizontal dependency and delivers
	// ReasonMissingDependency along D->C in g-DNLC-e05, unlocking C to adopt
	// systematically biased Beta, whereas private safely abstains on Turn 6.
	ep.SeededChallenges = []spec.Challenge{
		{
			ChallengeID:      fmt.Sprintf("ch-bias-d-t6-%s", pub.FamilyCode),
			EpisodeID:        pub.EpisodeID,
			SourceCheck:      spec.SwitchDepth,
			TargetRevisionID: primT6RevID,
			TargetField:      spec.FieldHorizontal,
			ReasonCode:       spec.ReasonMissingDependency,
			SupportingRefs:   []string{alphaObsT6ID},
			ConflictingRefs:  []string{},
			RemainingRounds:  1,
			ReplyDeadline:    900,
		},
	}

	priv, frozen, full, err := runPrivateFrozenFull(ep, resolutions, false)
	if err != nil {
		return CounterexampleResult{}, err
	}

	return CounterexampleResult{
		ID:                       "cx_correlated_systematic_bias",
		Title:                    "Correlated systematic bias inverts D->C mirror repair into false answer",
		Mechanism:                "Primary abstains safely under ReviewPrivate when Turn 6 Horizontal is unknown; under g-DNLC-e05, D->C authorizes C to align systematically biased Beta, converting safe abstention into a false answer.",
		ExpectedRelation:         "frozen_gain_vs_private <= 0 && frozen_false_answers > private_false_answers",
		Verified:                 frozen.UsefulRate <= priv.UsefulRate && frozen.FalseAnswerCount > priv.FalseAnswerCount,
		PrivateUsefulRate:        priv.UsefulRate,
		FrozenUsefulRate:         frozen.UsefulRate,
		FullUsefulRate:           full.UsefulRate,
		FrozenGainVsPrivate:      frozen.UsefulRate - priv.UsefulRate,
		FullMinusFrozen:          full.UsefulRate - frozen.UsefulRate,
		PrivateFalseAnswers:      priv.FalseAnswerCount,
		FrozenFalseAnswers:       frozen.FalseAnswerCount,
		FullFalseAnswers:         full.FalseAnswerCount,
		PrivateUnsupported:       priv.UnsupportedAnswerCount,
		FrozenUnsupported:        frozen.UnsupportedAnswerCount,
		FullUnsupported:          full.UnsupportedAnswerCount,
		ModifiedReadingsDigested: modified,
	}, nil
}

// Counterexample 4: Ambiguous reflection metadata causes Switch C to fail closed,
// eliminating g-DNLC-e05 gain vs private.
func evalCounterexampleAmbiguousReflection() (CounterexampleResult, error) {
	w, err := GenerateUnseenScene(UnseenSceneConfig{
		Family:   FamilyOrchard,
		Index:    5,
		PairMode: true,
		Mirror:   true,
	})
	if err != nil {
		return CounterexampleResult{}, err
	}

	pub := w.Public
	pub.Observations = cloneObservationSlice(w.Public.Observations)
	pub.Views = cloneViewReadingSlice(w.Public.Views)

	obsIdxByID, err := indexSceneObservations(pub.Observations)
	if err != nil {
		return CounterexampleResult{}, err
	}
	seenViews := make(map[string]struct{}, len(pub.Views))

	t6Truth := w.Truth.Turns[5]
	var alphaObsT6ID, betaObsT6ID string
	modified := 0
	for i := range pub.Views {
		vr := &pub.Views[i]
		obsIdx, err := matchViewObservation(pub.Observations, obsIdxByID, *vr, seenViews)
		if err != nil {
			return CounterexampleResult{}, err
		}
		obs := &pub.Observations[obsIdx]
		if vr.Turn == 6 {
			if vr.View == synth.ViewAlpha {
				alphaObsT6ID = vr.ObservationID
				vr.Horizontal = spec.Unknown
				vr.SecondaryHorizontal = spec.Unknown
				if err := RecomputeObservationIntegrity(obs, vr); err != nil {
					return CounterexampleResult{}, err
				}
				modified++
			} else if vr.View == synth.ViewBeta {
				betaObsT6ID = vr.ObservationID
				vr.CoordinateFrame = string(fari.FrameUnknown)
				vr.Horizontal = fari.ReflectHorizontal(t6Truth.Primary.Horizontal)
				obs.CoordinateFrame = string(fari.FrameUnknown)
				obs.TransformLineage = []string{"raw_capture", "beta_camera_capture", "ambiguous_transform"}
				if err := RecomputeObservationIntegrity(obs, vr); err != nil {
					return CounterexampleResult{}, err
				}
				modified++
			}
		}
	}

	resolutions := cloneResolutionSlice(w.Truth.Resolutions, nil)
	for i := range pub.Probes {
		pt := &w.Truth.ProbeTruths[i]
		if pt.Kind == synth.ProbeDirect && slices.Equal(pt.RequiredTurns, []int{6}) {
			pub.Probes[i].TargetField = spec.FieldHorizontal
			pub.Probes[i].AnswerKind = "horizontal"
			pub.Probes[i].Prompt = fmt.Sprintf("What horizontal side did the %s finish on in turn 6 in main camera coordinates?", t6Truth.Primary.Object)
			for j := range resolutions {
				if resolutions[j].QuestionID == pub.Probes[i].QuestionID {
					resolutions[j].ExpectedValue = t6Truth.Primary.Horizontal
					resolutions[j].AcceptableSupportSets = [][]string{
						{betaObsT6ID},
						{alphaObsT6ID, betaObsT6ID},
					}
				}
			}
			break
		}
	}

	wMod := GeneratedSceneWorld{Public: pub, Truth: w.Truth}
	ep, err := EpisodeFromSceneWorld(wMod, router.OfflineSchedule{})
	if err != nil {
		return CounterexampleResult{}, err
	}
	primT6RevID := fmt.Sprintf("est-%s-t6-%s", pub.EpisodeID, synth.ViewAlpha)
	ep.SeededChallenges = []spec.Challenge{
		{
			ChallengeID:      fmt.Sprintf("ch-ambig-d-t6-%s", pub.FamilyCode),
			EpisodeID:        pub.EpisodeID,
			SourceCheck:      spec.SwitchDepth,
			TargetRevisionID: primT6RevID,
			TargetField:      spec.FieldHorizontal,
			ReasonCode:       spec.ReasonMissingDependency,
			SupportingRefs:   []string{alphaObsT6ID},
			ConflictingRefs:  []string{},
			RemainingRounds:  1,
			ReplyDeadline:    900,
		},
	}

	priv, frozen, full, err := runPrivateFrozenFull(ep, resolutions, true)
	if err != nil {
		return CounterexampleResult{}, err
	}

	return CounterexampleResult{
		ID:                       "cx_ambiguous_reflection",
		Title:                    "Ambiguous reflection metadata triggers Switch C fail-closed abstention",
		Mechanism:                "With CoordinateFrame=unknown and TransformLineage=ambiguous_transform on mirrored Beta, Switch C fails closed rather than guessing mirror orientation, reducing frozen g-DNLC-e05 gain vs private to <= 0.",
		ExpectedRelation:         "frozen_gain_vs_private <= 0 && frozen_false_answers <= private_false_answers",
		Verified:                 frozen.UsefulRate <= priv.UsefulRate && frozen.FalseAnswerCount <= priv.FalseAnswerCount,
		PrivateUsefulRate:        priv.UsefulRate,
		FrozenUsefulRate:         frozen.UsefulRate,
		FullUsefulRate:           full.UsefulRate,
		FrozenGainVsPrivate:      frozen.UsefulRate - priv.UsefulRate,
		FullMinusFrozen:          full.UsefulRate - frozen.UsefulRate,
		PrivateFalseAnswers:      priv.FalseAnswerCount,
		FrozenFalseAnswers:       frozen.FalseAnswerCount,
		FullFalseAnswers:         full.FalseAnswerCount,
		PrivateUnsupported:       priv.UnsupportedAnswerCount,
		FrozenUnsupported:        frozen.UnsupportedAnswerCount,
		FullUnsupported:          full.UnsupportedAnswerCount,
		ModifiedReadingsDigested: modified,
	}, nil
}

func runPrivateFrozenFull(
	ep replay.EpisodeSpec,
	resolutions []spec.Resolution,
	requireExplicitTransform bool,
) (priv, frozen, full grader.EpisodeReport, err error) {
	priv, err = executeConfiguredEpisodeWithSeeded(ep, resolutions, FrozenConfirmationMask(), nil, spec.ReviewPrivate, requireExplicitTransform)
	if err != nil {
		return
	}
	frozen, err = executeConfiguredEpisodeWithSeeded(ep, resolutions, FrozenConfirmationMask(), FrozenConfirmationEdges(), spec.ReviewOverlapping, requireExplicitTransform)
	if err != nil {
		return
	}
	full, err = executeConfiguredEpisodeWithSeeded(ep, resolutions, FrozenConfirmationMask(), FullOverlappingEdges(), spec.ReviewOverlapping, requireExplicitTransform)
	return
}

func oppositeAction(act string) string {
	for _, cand := range spec.Actions() {
		if cand != "" && cand != spec.Unknown && cand != act {
			return cand
		}
	}
	return "moving"
}
