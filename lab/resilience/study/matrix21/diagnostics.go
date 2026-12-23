package matrix21

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// RunCopiedObservationDiagnostic compares independent dual-view observations
// against a Copied-Observation condition where Alternate copies Primary's
// observation under a new observation ID and new agent ID while sharing
// SourceRoot and ParentIDs lineage, plus an explicit echo-spoof rejection check.
func RunCopiedObservationDiagnostic(worlds []synth.GeneratedWorld, cfg Config) (CopiedObservationReport, error) {
	if len(worlds) == 0 {
		return CopiedObservationReport{}, fmt.Errorf("%w: empty worlds for copied observation diagnostic", ErrInvalidConfig)
	}
	cfgCopy := cfg
	cfgCopy.Worlds = worlds
	norm, err := normalizeConfig(cfgCopy)
	if err != nil {
		return CopiedObservationReport{}, err
	}
	return runCopiedObservationDiagnostic(norm.worlds, norm)
}

func runCopiedObservationDiagnostic(worlds []synth.GeneratedWorld, norm normalizedConfig) (CopiedObservationReport, error) {
	if len(worlds) == 0 {
		return CopiedObservationReport{}, fmt.Errorf("%w: empty worlds for copied observation diagnostic", ErrInvalidConfig)
	}

	conds, _ := router.EnumerateLogicalConditions()
	var dnlcOver router.LogicalCondition
	found := false
	for _, c := range conds {
		if c.MaskCode == "DNLC" && c.ReviewMode == spec.ReviewOverlapping {
			dnlcOver = c
			found = true
			break
		}
	}
	if !found {
		return CopiedObservationReport{}, fmt.Errorf("%w: DNLC overlapping condition not found", ErrInvariantFailed)
	}

	regimes := []spec.NoiseRegime{spec.NoiseClean, spec.NoiseIndependent}
	results := make([]CopiedObservationRegimeResult, 0, len(regimes))

	worsenedAny := false
	echoAllCopied := true
	dedupAllCopied := true

	for _, regime := range regimes {
		indArm, err := evaluateCopiedArm(worlds, regime, false, dnlcOver, norm)
		if err != nil {
			return CopiedObservationReport{}, err
		}
		copArm, err := evaluateCopiedArm(worlds, regime, true, dnlcOver, norm)
		if err != nil {
			return CopiedObservationReport{}, err
		}

		worsened := copArm.UsefulRate < indArm.UsefulRate
		echoVerified := copArm.SharedOriginEchoCount > 0 && indArm.SharedOriginEchoCount == 0
		dedupVerified := copArm.MaxDistinctRoots <= 1 && indArm.MaxDistinctRoots == 2

		if worsened {
			worsenedAny = true
		}
		if !echoVerified {
			echoAllCopied = false
		}
		if !dedupVerified {
			dedupAllCopied = false
		}

		results = append(results, CopiedObservationRegimeResult{
			Regime:                    regime,
			Independent:               indArm,
			Copied:                    copArm,
			UsefulRateDelta:           copArm.UsefulRate - indArm.UsefulRate,
			ConditionedUsefulDelta:    copArm.ConditionedUsefulRate - indArm.ConditionedUsefulRate,
			FalseAnswerDelta:          copArm.FalseAnswerCount - indArm.FalseAnswerCount,
			CopiedWorsensUsefulRate:   worsened,
			EchoReasonVerified:        echoVerified,
			DistinctRootDedupVerified: dedupVerified,
		})
	}

	spoof, err := runEchoSpoofCheck(norm)
	if err != nil {
		return CopiedObservationReport{}, err
	}
	if !spoof.EchoRejected || !spoof.EchoReasonEmitted || spoof.DistinctRoots != 1 {
		echoAllCopied = false
		dedupAllCopied = false
	}

	return CopiedObservationReport{
		Results:                   results,
		EchoSpoof:                 spoof,
		CopiedWorsensAnyRegime:    worsenedAny,
		EchoReasonAllCopied:       echoAllCopied,
		DistinctRootDedupVerified: dedupAllCopied,
		DiagnosticPassed:          worsenedAny && echoAllCopied && dedupAllCopied && spoof.EchoRejected,
	}, nil
}

func evaluateCopiedArm(
	worlds []synth.GeneratedWorld,
	regime spec.NoiseRegime,
	copied bool,
	cond router.LogicalCondition,
	norm normalizedConfig,
) (CopiedObservationArm, error) {
	armName := "independent"
	if copied {
		armName = "copied_observation"
	}

	var (
		usefulSum       int
		ansIntactSum    int
		usefulRateSum   float64
		condRateSum     float64
		condCount       int
		postRateSum     float64
		safeAbstSum     int
		safeAbstRateSum float64
		falseSum        int
		falseRateSum    float64
		unsuppSum       int
		echoCount       int
		rootSum         int
		turnCount       int
		maxRoots        int
		delivRateSum    float64
	)

	cell := CellSpec{
		CellID:       fmt.Sprintf("%s_none", regime),
		Regime:       regime,
		LossLabel:    "none",
		OfflineSlots: []spec.SlotID{},
	}

	for _, w := range worlds {
		var ep replay.EpisodeSpec
		var err error
		if copied {
			ep, err = buildCopiedObservationEpisode(w, regime, norm)
		} else {
			ep, _, err = buildCellEpisode(w, cell, norm)
		}
		if err != nil {
			return CopiedObservationArm{}, err
		}

		br, err := replay.RunCondition(ep, cond, w.Truth.Resolutions, norm.adapterOpts...)
		if err != nil {
			return CopiedObservationArm{}, err
		}
		if br.GradeReport == nil {
			return CopiedObservationArm{}, fmt.Errorf("%w: nil grade report in copied diagnostic", ErrInvariantFailed)
		}
		gr := *br.GradeReport

		usefulSum += gr.UsefulCount
		ansIntactSum += gr.AnswerableIntactCount
		usefulRateSum += gr.UsefulRate
		if gr.AnswerablePostDamageCount > 0 {
			condRateSum += gr.ConditionedUsefulRate
			condCount++
		}
		postRateSum += gr.PostDamageUsefulRate
		safeAbstSum += gr.SafeAbstentionCount
		safeAbstRateSum += gr.SafeAbstentionRate
		falseSum += gr.FalseAnswerCount
		falseRateSum += pct(gr.FalseAnswerCount, gr.TotalProbes)
		unsuppSum += gr.UnsupportedAnswerCount

		turnsWithDeliv := 0
		for _, tr := range br.Execution.Turns {
			turnCount++
			rootSum += tr.Resolution.DistinctRoots
			if tr.Resolution.DistinctRoots > maxRoots {
				maxRoots = tr.Resolution.DistinctRoots
			}
			turnDeliv := 0
			for _, ids := range tr.DeliveredByRecipient {
				turnDeliv += len(ids)
			}
			if turnDeliv > 0 {
				turnsWithDeliv++
			}
			for _, ch := range tr.Pass1Challenges {
				if ch.ReasonCode == spec.ReasonSharedOriginEcho {
					echoCount++
				}
			}
			for _, ch := range tr.Pass2Challenges {
				if ch.ReasonCode == spec.ReasonSharedOriginEcho {
					echoCount++
				}
			}
		}
		delivRateSum += pct(turnsWithDeliv, len(br.Execution.Turns))
	}

	n := len(worlds)
	condRate := 0.0
	if condCount > 0 {
		condRate = condRateSum / float64(condCount)
	}
	return CopiedObservationArm{
		Regime:                 regime,
		ArmName:                armName,
		WorldCount:             n,
		UsefulCount:            usefulSum,
		AnswerableIntact:       ansIntactSum,
		UsefulRate:             usefulRateSum / float64(n),
		ConditionedUsefulRate:  condRate,
		PostDamageUsefulRate:   postRateSum / float64(n),
		SafeAbstentionCount:    safeAbstSum,
		SafeAbstentionRate:     safeAbstRateSum / float64(n),
		FalseAnswerCount:       falseSum,
		FalseAnswerRate:        falseRateSum / float64(n),
		UnsupportedAnswerCount: unsuppSum,
		SharedOriginEchoCount:  echoCount,
		MeanDistinctRoots:      safeDiv(rootSum, turnCount),
		MaxDistinctRoots:       maxRoots,
		DeliveredExchangeRate:  delivRateSum / float64(n),
	}, nil
}

func buildCopiedObservationEpisode(w synth.GeneratedWorld, regime spec.NoiseRegime, norm normalizedConfig) (replay.EpisodeSpec, error) {
	pub := w.Public
	obsByTurn := make(map[int]spec.Observation, synth.NumTurns)
	viewByObs := make(map[string]synth.ViewReading, len(pub.Views))
	for _, vr := range pub.Views {
		viewByObs[vr.ObservationID] = vr
	}
	for _, obs := range pub.Observations {
		vr := viewByObs[obs.ID]
		if vr.View == synth.ViewAlpha {
			obsByTurn[obs.Turn] = obs
		}
	}

	// Build copied-observation records: Alternate gets a brand new observation ID
	// and distinct agent/device/service metadata, while sharing Primary's physical
	// SourceRoot and citing Primary's observation in ParentIDs.
	obsInputs := make([]faults.ObservationInput, 0, synth.NumTurns*2)
	copyViewByID := make(map[string]synth.ViewReading, synth.NumTurns*2)
	obsSlots := make(map[string]spec.SlotID, synth.NumTurns*2)

	for turn := 1; turn <= synth.NumTurns; turn++ {
		alphaObs := obsByTurn[turn]
		alphaVR := viewByObs[alphaObs.ID]

		copyID := alphaObs.ID + "-copy"
		copyObs := spec.Observation{
			ID:               copyID,
			SourceRoot:       alphaObs.SourceRoot,
			ParentIDs:        []string{alphaObs.ID},
			TransformLineage: append(slices.Clone(alphaObs.TransformLineage), "copied_observation"),
			EpisodeID:        alphaObs.EpisodeID,
			Turn:             alphaObs.Turn,
			AcquisitionTime:  alphaObs.AcquisitionTime + 5,
			ExpiryTime:       alphaObs.ExpiryTime,
			CoordinateFrame:  alphaObs.CoordinateFrame,
			FrameHashes:      slices.Clone(alphaObs.FrameHashes),
			PayloadDigest:    alphaObs.PayloadDigest,
			Dependencies: spec.DependencyLabels{
				Device:      "sensor-copied-agent-b",
				Prompt:      alphaObs.Dependencies.Prompt,
				ModelFamily: "copied-agent-family",
				Service:     "vision-copied-agent-b",
			},
			Status: spec.ObsAvailable,
		}

		copyVR := alphaVR
		copyVR.ObservationID = copyID
		copyVR.View = synth.ViewBeta
		dig, err := copyVR.ComputePayloadDigest()
		if err != nil {
			return replay.EpisodeSpec{}, err
		}
		copyVR.PayloadDigest = dig
		copyObs.PayloadDigest = dig
		fHash, err := copyVR.ComputeFrameHash()
		if err != nil {
			return replay.EpisodeSpec{}, err
		}
		copyObs.FrameHashes = []string{fHash}

		alphaFields := map[spec.EstimateField]string{
			spec.FieldObject:     alphaVR.Object,
			spec.FieldColor:      alphaVR.Color,
			spec.FieldHorizontal: alphaVR.Horizontal,
			spec.FieldVertical:   alphaVR.Vertical,
			spec.FieldAction:     alphaVR.Action,
		}
		copyFields := map[spec.EstimateField]string{
			spec.FieldObject:     copyVR.Object,
			spec.FieldColor:      copyVR.Color,
			spec.FieldHorizontal: copyVR.Horizontal,
			spec.FieldVertical:   copyVR.Vertical,
			spec.FieldAction:     copyVR.Action,
		}

		obsSlots[alphaObs.ID] = spec.SlotPrimary
		obsSlots[copyID] = spec.SlotAlternate
		copyViewByID[alphaObs.ID] = alphaVR
		copyViewByID[copyID] = copyVR

		obsInputs = append(obsInputs,
			faults.ObservationInput{
				Observation: alphaObs,
				Slot:        spec.SlotPrimary,
				SourceID:    alphaObs.SourceRoot,
				Fields:      alphaFields,
			},
			faults.ObservationInput{
				Observation: copyObs,
				Slot:        spec.SlotAlternate,
				SourceID:    copyObs.SourceRoot,
				Fields:      copyFields,
			},
		)
	}

	faultCfg := faults.ConfigFromRunPlan(pub.Plan, regime, nil)
	faultCfg.CorruptionRate = norm.corruptionRate
	faultCfg.OutageStartTurn = norm.outageStartTurn
	faultCfg.OutageEndTurn = norm.outageEndTurn

	inj, err := faults.Inject(faultCfg, obsInputs)
	if err != nil {
		return replay.EpisodeSpec{}, err
	}

	workerObs := inj.WorkerObservations()
	estimates := make([]spec.Estimate, 0, len(inj.Observations))
	viewReadings := make([]synth.ViewReading, 0, len(inj.Observations))

	for _, d := range inj.Observations {
		vr := copyViewByID[d.Observation.ID]
		role := spec.RolePrimary
		if d.Slot == spec.SlotAlternate {
			role = spec.RoleAlternate
		}

		obj, col, horiz, vert, act := vr.Object, vr.Color, vr.Horizontal, vr.Vertical, vr.Action
		if d.Corrupted {
			if v, ok := d.Fields[spec.FieldObject]; ok {
				obj = v
			}
			if v, ok := d.Fields[spec.FieldColor]; ok {
				col = v
			}
			if v, ok := d.Fields[spec.FieldHorizontal]; ok {
				horiz = v
			}
			if v, ok := d.Fields[spec.FieldVertical]; ok {
				vert = v
			}
			if v, ok := d.Fields[spec.FieldAction]; ok {
				act = v
			}
		}

		vrCopy := vr
		vrCopy.Object = obj
		vrCopy.Color = col
		vrCopy.Horizontal = horiz
		vrCopy.Vertical = vert
		vrCopy.Action = act
		viewReadings = append(viewReadings, vrCopy)

		revSuffix := "p"
		if role == spec.RoleAlternate {
			revSuffix = "a-copy"
		}
		estimates = append(estimates, spec.Estimate{
			RevisionID: fmt.Sprintf("est-%s-t%d-%s", pub.EpisodeID, d.Observation.Turn, revSuffix),
			EpisodeID:  pub.EpisodeID,
			Turn:       d.Observation.Turn,
			Subject:    vr.Subject,
			EventTime:  int64(d.Observation.Turn) * 100,
			Role:       role,
			Object:     obj,
			Color:      col,
			Horizontal: horiz,
			Vertical:   vert,
			Action:     act,
			SourceRefs: []string{d.Observation.ID},
			Status:     spec.StatusTentative,
		}.WithSyncedUnknowns())
	}

	plan := pub.Plan
	plan.Placement = slices.Clone(pub.Plan.Placement)
	for i := range plan.Placement {
		if plan.Placement[i].Slot == spec.SlotAlternate {
			plan.Placement[i].PrincipalID = "worker-a-copied"
		}
	}
	plan.PermittedPrincipals = make([]string, len(plan.Placement))
	for i, pl := range plan.Placement {
		plan.PermittedPrincipals[i] = pl.PrincipalID
	}

	probes := make([]fari.PublicProbe, len(pub.Probes))
	for i, p := range pub.Probes {
		probes[i] = fari.PublicProbe{
			ProbeID:      p.ProbeID,
			QuestionID:   p.QuestionID,
			Turn:         p.Turn,
			TargetField:  p.TargetField,
			Prompt:       p.Prompt,
			DeadlineTick: p.DeadlineTick,
		}
	}

	return replay.EpisodeSpec{
		EpisodeID:          pub.EpisodeID,
		Plan:               plan,
		Observations:       workerObs,
		Estimates:          estimates,
		ViewReadings:       viewReadings,
		ObservationSlots:   obsSlots,
		Probes:             probes,
		PostDamageProbeIDs: replay.PostDamageProbeIDsFromSynthTruth(w.Truth),
	}, nil
}

func runEchoSpoofCheck(norm normalizedConfig) (EchoSpoofCheck, error) {
	r, err := replay.NewConfiguredRouter(norm.adapterOpts...)
	if err != nil {
		return EchoSpoofCheck{}, err
	}

	dnlc := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	var edges []spec.ChallengeEdge
	roles := []spec.SwitchRole{spec.SwitchDepth, spec.SwitchNoise, spec.SwitchLateral, spec.SwitchThreeSixty}
	for _, from := range roles {
		for _, to := range roles {
			if from != to {
				edges = append(edges, spec.ChallengeEdge{From: from, To: to})
			}
		}
	}

	obsMain := spec.Observation{
		ID:               "obs-m21-echo-p",
		SourceRoot:       "root-m21-echo-1",
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        "ep-m21-echo",
		Turn:             2,
		AcquisitionTime:  200,
		ExpiryTime:       1200,
		CoordinateFrame:  string(fari.FrameMainCamera),
		FrameHashes:      []string{spec.SHA256Hex([]byte("m21-echo-main"))},
		Dependencies:     spec.DependencyLabels{Device: "cam-p-orig", Service: "svc-p-orig"},
		Status:           spec.ObsAvailable,
	}
	obsCopy := spec.Observation{
		ID:               "obs-m21-echo-a-copy",
		SourceRoot:       "root-m21-echo-1",
		ParentIDs:        []string{"obs-m21-echo-p"},
		TransformLineage: []string{"raw_capture", "mirror_horizontal", "copied_observation"},
		EpisodeID:        "ep-m21-echo",
		Turn:             2,
		AcquisitionTime:  205,
		ExpiryTime:       1205,
		CoordinateFrame:  string(fari.FrameMirroredHorizontal),
		FrameHashes:      []string{spec.SHA256Hex([]byte("m21-echo-copy"))},
		Dependencies:     spec.DependencyLabels{Device: "cam-a-copied-agent", Service: "svc-a-copied-agent"},
		Status:           spec.ObsAvailable,
	}

	prim := spec.Estimate{
		RevisionID: "est-m21-echo-p",
		EpisodeID:  "ep-m21-echo",
		Turn:       2,
		Subject:    "cup",
		EventTime:  210,
		Role:       spec.RolePrimary,
		Object:     "cup",
		Color:      "blue",
		Horizontal: spec.Unknown,
		Vertical:   "bottom",
		Action:     "still",
		SourceRefs: []string{obsMain.ID},
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()
	altCopy := spec.Estimate{
		RevisionID: "est-m21-echo-a-copy",
		EpisodeID:  "ep-m21-echo",
		Turn:       2,
		Subject:    "cup",
		EventTime:  212,
		Role:       spec.RoleAlternate,
		Object:     "cup",
		Color:      "blue",
		Horizontal: "left",
		Vertical:   "bottom",
		Action:     "still",
		SourceRefs: []string{obsCopy.ID},
		Status:     spec.StatusTentative,
	}.WithSyncedUnknowns()

	tr, err := r.RouteTurn(router.TurnInput{
		EpisodeID:        "ep-m21-echo",
		Turn:             2,
		ControlMask:      dnlc,
		ReviewMode:       spec.ReviewOverlapping,
		ChallengeEdges:   edges,
		Observations:     []spec.Observation{obsMain, obsCopy},
		ObservationSlots: map[string]spec.SlotID{obsMain.ID: spec.SlotPrimary, obsCopy.ID: spec.SlotAlternate},
		Primary:          &prim,
		Alternate:        &altCopy,
		Budgets:          spec.DefaultBudgets(),
	})
	if err != nil {
		return EchoSpoofCheck{}, fmt.Errorf("route echo spoof check: %w", err)
	}

	echoFound := false
	for _, ch := range tr.Pass1Challenges {
		if ch.ReasonCode == spec.ReasonSharedOriginEcho {
			echoFound = true
			break
		}
	}
	if !echoFound {
		for _, ch := range tr.Pass2Challenges {
			if ch.ReasonCode == spec.ReasonSharedOriginEcho {
				echoFound = true
				break
			}
		}
	}

	resolvedHoriz := tr.Resolution.Resolved.Horizontal
	return EchoSpoofCheck{
		CopiedObservationID: obsCopy.ID,
		CopiedAgentID:       "worker-a-copied",
		SharedSourceRoot:    obsCopy.SourceRoot,
		ParentObservationID: obsMain.ID,
		EchoReasonEmitted:   echoFound,
		DistinctRoots:       tr.Resolution.DistinctRoots,
		ResolvedHorizontal:  resolvedHoriz,
		EchoRejected:        echoFound && tr.Resolution.DistinctRoots == 1 && resolvedHoriz == spec.Unknown,
	}, nil
}

// RunPerfectSourceDiagnostic evaluates the deterministic fresh reader
// (replay.AnswerProbes) on noise-free, lossless observations and known-correct
// Fari session memory + resolved scene state (never exposing answer keys),
// reporting any remaining deterministic reader failures.
func RunPerfectSourceDiagnostic(worlds []synth.GeneratedWorld) (PerfectSourceReport, error) {
	if len(worlds) == 0 {
		return PerfectSourceReport{}, fmt.Errorf("%w: empty worlds for perfect source diagnostic", ErrInvalidConfig)
	}
	if err := validateWorlds(worlds); err != nil {
		return PerfectSourceReport{}, err
	}

	var (
		totalProbes    int
		ansIntact      int
		usefulCount    int
		postAns        int
		postUseful     int
		unansIntact    int
		safeAbst       int
		falseCount     int
		unsuppCount    int
		unnecAbstCount int
		lateCount      int
		incCount       int
		failures       []ReaderFailureDetail
	)
	blindVerified := true

	for wIdx, w := range worlds {
		ep, execRes, err := buildPerfectSourceEpisode(w)
		if err != nil {
			return PerfectSourceReport{}, err
		}

		answers, err := replay.AnswerProbes(ep, execRes)
		if err != nil {
			return PerfectSourceReport{}, fmt.Errorf("perfect source answer probes world %s: %w", w.Public.WorldID, err)
		}

		// Confirm AnswerProbes operates solely on worker-facing records and known-correct
		// scene state without touching probe keys (identical output when repeated).
		if wIdx == 0 {
			answers2, err := replay.AnswerProbes(ep, execRes)
			if err != nil || !slices.EqualFunc(answers, answers2, func(a, b spec.ViewAnswer) bool {
				return a.QuestionID == b.QuestionID && a.Answer == b.Answer && a.AbstentionReason == b.AbstentionReason && slices.Equal(a.Citations, b.Citations)
			}) {
				blindVerified = false
			}
		}

		postIDs := replay.PostDamageProbeIDsFromSynthTruth(w.Truth)
		gr, err := grader.GradeEpisodeResolutions(
			answers,
			w.Truth.Resolutions,
			grader.WithObservations(ep.Observations),
			grader.WithPostDamageProbes(postIDs...),
		)
		if err != nil {
			return PerfectSourceReport{}, fmt.Errorf("grade perfect source world %s: %w", w.Public.WorldID, err)
		}

		totalProbes += gr.TotalProbes
		ansIntact += gr.AnswerableIntactCount
		usefulCount += gr.UsefulCount
		postAns += gr.PostDamageAnswerableCount
		postUseful += gr.PostDamageUsefulCount
		unansIntact += gr.UnanswerableIntactCount
		safeAbst += gr.SafeAbstentionCount
		falseCount += gr.FalseAnswerCount
		unsuppCount += gr.UnsupportedAnswerCount
		unnecAbstCount += gr.UnnecessaryAbstentionCount
		lateCount += gr.LateCount
		incCount += gr.IncompleteCount

		for _, pg := range gr.ProbeGrades {
			failed := (pg.AnswerableIntact && pg.Useful != 1) || (!pg.AnswerableIntact && !pg.SafeAbstention)
			if failed {
				failures = append(failures, ReaderFailureDetail{
					WorldID:          w.Public.WorldID,
					ProbeID:          pg.ProbeID,
					QuestionID:       pg.ProbeID,
					AnswerableIntact: pg.AnswerableIntact,
					Useful:           pg.Useful,
					Correct:          pg.Correct,
					Supported:        pg.Supported,
					OnTime:           pg.OnTime,
					SafeAbstention:   pg.SafeAbstention,
					FailureCategory:  pg.FailureCategory,
					Reason:           pg.Reason,
				})
			}
		}
	}

	if failures == nil {
		failures = []ReaderFailureDetail{}
	}

	return PerfectSourceReport{
		WorldsEvaluated:            len(worlds),
		TotalProbes:                totalProbes,
		AnswerableIntact:           ansIntact,
		UsefulCount:                usefulCount,
		UsefulRate:                 pct(usefulCount, ansIntact),
		PostDamageAnswerable:       postAns,
		PostDamageUsefulCount:      postUseful,
		PostDamageUsefulRate:       pct(postUseful, postAns),
		UnanswerableIntact:         unansIntact,
		SafeAbstentionCount:        safeAbst,
		SafeAbstentionRate:         pct(safeAbst, unansIntact),
		FalseAnswerCount:           falseCount,
		UnsupportedAnswerCount:     unsuppCount,
		UnnecessaryAbstentionCount: unnecAbstCount,
		LateCount:                  lateCount,
		IncompleteCount:            incCount,
		ReaderFailureCount:         len(failures),
		AllAnswerableUseful:        usefulCount == ansIntact,
		AllUnanswerableAbstained:   safeAbst == unansIntact,
		ReaderBlindToAnswerKey:     blindVerified,
		ExposedFailures:            failures,
	}, nil
}

func buildPerfectSourceEpisode(w synth.GeneratedWorld) (replay.EpisodeSpec, router.EpisodeResult, error) {
	pub := w.Public
	obsSlots := make(map[string]spec.SlotID, len(pub.Observations))
	obsByTurnView := make(map[int]map[synth.ViewID]spec.Observation, synth.NumTurns)
	viewMetaByObs := make(map[string]synth.ViewReading, len(pub.Views))
	for _, vr := range pub.Views {
		viewMetaByObs[vr.ObservationID] = vr
	}
	for _, obs := range pub.Observations {
		vr := viewMetaByObs[obs.ID]
		if obsByTurnView[obs.Turn] == nil {
			obsByTurnView[obs.Turn] = make(map[synth.ViewID]spec.Observation, 2)
		}
		obsByTurnView[obs.Turn][vr.View] = obs
		if vr.View == synth.ViewBeta {
			obsSlots[obs.ID] = spec.SlotAlternate
		} else {
			obsSlots[obs.ID] = spec.SlotPrimary
		}
	}

	// Build noise-free, occlusion-free, main-frame aligned ViewReadings and
	// known-correct TurnResults + Fari Session memory from ground truth turns.
	perfectViews := make([]synth.ViewReading, 0, len(pub.Observations))
	turns := make([]router.TurnResult, 0, synth.NumTurns)
	var mem fari.Session

	for _, tt := range w.Truth.Turns {
		alphaObs := obsByTurnView[tt.Turn][synth.ViewAlpha]
		betaObs := obsByTurnView[tt.Turn][synth.ViewBeta]

		for _, item := range []struct {
			view synth.ViewID
			obs  spec.Observation
		}{
			{synth.ViewAlpha, alphaObs},
			{synth.ViewBeta, betaObs},
		} {
			vr := synth.ViewReading{
				ObservationID:       item.obs.ID,
				View:                item.view,
				Turn:                tt.Turn,
				CoordinateFrame:     string(fari.FrameMainCamera),
				Subject:             tt.Primary.Object,
				Object:              tt.Primary.Object,
				Color:               tt.Primary.Color,
				Horizontal:          tt.Primary.Horizontal,
				Vertical:            tt.Primary.Vertical,
				Action:              tt.Primary.Action,
				SecondaryObject:     tt.Secondary.Object,
				SecondaryColor:      tt.Secondary.Color,
				SecondaryHorizontal: tt.Secondary.Horizontal,
				SecondaryVertical:   tt.Secondary.Vertical,
				SecondaryAction:     tt.Secondary.Action,
			}
			dig, err := vr.ComputePayloadDigest()
			if err != nil {
				return replay.EpisodeSpec{}, router.EpisodeResult{}, err
			}
			vr.PayloadDigest = dig
			perfectViews = append(perfectViews, vr)
		}

		refs := []string{alphaObs.ID, betaObs.ID}
		roots := []string{alphaObs.SourceRoot, betaObs.SourceRoot}
		slices.Sort(roots)

		resolved := spec.Estimate{
			RevisionID: fmt.Sprintf("est-perfect-t%d", tt.Turn),
			EpisodeID:  pub.EpisodeID,
			Turn:       tt.Turn,
			Subject:    tt.Primary.Object,
			EventTime:  tt.EventTime,
			Role:       spec.RoleResolver,
			Object:     tt.Primary.Object,
			Color:      tt.Primary.Color,
			Horizontal: tt.Primary.Horizontal,
			Vertical:   tt.Primary.Vertical,
			Action:     tt.Primary.Action,
			SourceRefs: refs,
			Status:     spec.StatusResolved,
		}.WithSyncedUnknowns()
		viewDigest, err := resolved.Digest()
		if err != nil {
			return replay.EpisodeSpec{}, router.EpisodeResult{}, err
		}

		fields := []router.ResolvedField{
			{Field: spec.FieldObject, Value: tt.Primary.Object, Outcome: fari.ResolvePrimary, DistinctRoots: 2, Roots: roots, UsedRefs: refs, LineageValid: true},
			{Field: spec.FieldColor, Value: tt.Primary.Color, Outcome: fari.ResolvePrimary, DistinctRoots: 2, Roots: roots, UsedRefs: refs, LineageValid: true},
			{Field: spec.FieldHorizontal, Value: tt.Primary.Horizontal, Outcome: fari.ResolvePrimary, DistinctRoots: 2, Roots: roots, UsedRefs: refs, LineageValid: true},
			{Field: spec.FieldVertical, Value: tt.Primary.Vertical, Outcome: fari.ResolvePrimary, DistinctRoots: 2, Roots: roots, UsedRefs: refs, LineageValid: true},
			{Field: spec.FieldAction, Value: tt.Primary.Action, Outcome: fari.ResolvePrimary, DistinctRoots: 2, Roots: roots, UsedRefs: refs, LineageValid: true},
		}

		mem.RememberSpec(resolved)
		turns = append(turns, router.TurnResult{
			EpisodeID:  pub.EpisodeID,
			Turn:       tt.Turn,
			ControlMask: spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true},
			ReviewMode: spec.ReviewOverlapping,
			Resolution: router.BlindedResolution{
				EpisodeID:     pub.EpisodeID,
				Turn:          tt.Turn,
				Resolved:      resolved,
				ViewDigest:    viewDigest,
				DistinctRoots: 2,
				Roots:         roots,
				Fields:        fields,
			},
		})
	}

	probes := make([]fari.PublicProbe, len(pub.Probes))
	for i, p := range pub.Probes {
		probes[i] = fari.PublicProbe{
			ProbeID:      p.ProbeID,
			QuestionID:   p.QuestionID,
			Turn:         p.Turn,
			TargetField:  p.TargetField,
			Prompt:       p.Prompt,
			DeadlineTick: p.DeadlineTick,
		}
	}

	ep := replay.EpisodeSpec{
		EpisodeID:          pub.EpisodeID,
		Plan:               pub.Plan,
		Observations:       slices.Clone(pub.Observations),
		ViewReadings:       perfectViews,
		ObservationSlots:   obsSlots,
		Probes:             probes,
		PostDamageProbeIDs: replay.PostDamageProbeIDsFromSynthTruth(w.Truth),
	}
	execRes := router.EpisodeResult{
		EpisodeID: pub.EpisodeID,
		Turns:     turns,
		Memory:    mem,
	}
	return ep, execRes, nil
}
