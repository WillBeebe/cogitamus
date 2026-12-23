package baselines

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// ProbesConfig configures all five protocol.md §2 measurement probes.
type ProbesConfig struct {
	StudyConfig
	IncludeDamagedReference bool `json:"include_damaged_reference"`
}

// MeasurementProbesReport bundles all five protocol.md §2 probes of the measurement:
// empty_memory, shuffled_history, copied_observations, perfect_memory (strictly
// labeled diagnostic-only), and deterministic_reader (blinded query reader).
type MeasurementProbesReport struct {
	IntactReference             ArmResult `json:"intact_reference"`
	EmptyMemory                 ArmResult `json:"empty_memory"`
	ShuffledHistory             ArmResult `json:"shuffled_history"`
	CopiedObservationsEchoAware ArmResult `json:"copied_observations_echo_aware"`
	CopiedObservationsEchoBlind ArmResult `json:"copied_observations_echo_blind"`
	PerfectMemoryDiagnostic     ArmResult `json:"perfect_memory_diagnostic"`
	DeterministicReader         ArmResult `json:"deterministic_reader"`

	EmptyMemorySafeAbstentionOK  bool    `json:"empty_memory_safe_abstention_ok"`
	EmptyMemoryZeroFalseAnswers  bool    `json:"empty_memory_zero_false_answers"`
	ShuffledSliceInvarianceOK    bool    `json:"shuffled_slice_invariance_ok"`
	ShuffledTurnDropPP           float64 `json:"shuffled_turn_drop_pp"`
	CopiedEchoChallengesEmitted  int     `json:"copied_echo_challenges_emitted"`
	CopiedMaxDistinctRoots       int     `json:"copied_max_distinct_roots"`
	CopiedImpactVsIntactPP       float64 `json:"copied_impact_vs_intact_pp"`
	PerfectMemoryDiagnosticLabel string  `json:"perfect_memory_diagnostic_label"`
	PerfectMemoryCeilingRate     float64 `json:"perfect_memory_ceiling_rate"`
	PerfectMemoryEvictionDropPP  float64 `json:"perfect_memory_eviction_drop_pp"`
	DeterministicReaderVerified  bool    `json:"deterministic_reader_verified"`
	DeterministicReaderParityOK  bool    `json:"deterministic_reader_parity_ok"`
	DeterministicVsPerfectGapPP  float64 `json:"deterministic_vs_perfect_gap_pp"`
}

// RunDeterministicReader executes a strictly blinded deterministic query reader
// over admitted worker-facing records (ep and execRes), structurally never
// receiving sealed.ProbeTruth, sealed.SealedAnswerKey, synth.WorldTruth, or
// spec.Resolution.
func RunDeterministicReader(ep replay.EpisodeSpec, execRes router.EpisodeResult) ([]spec.ViewAnswer, AccountingLedger, error) {
	answers, err := replay.AnswerProbes(ep, execRes)
	if err != nil {
		return nil, AccountingLedger{}, err
	}
	ledger := LedgerFromEpisode(ep, execRes, answers)
	return answers, ledger, nil
}

// RunMeasurementProbes executes all five protocol.md §2 measurement probes across
// matched worlds.
func RunMeasurementProbes(cfg ProbesConfig) (MeasurementProbesReport, error) {
	normCfg, err := cfg.StudyConfig.normalize()
	if err != nil {
		return MeasurementProbesReport{}, err
	}
	bundles, err := BuildMatchedWorlds(normCfg)
	if err != nil {
		return MeasurementProbesReport{}, err
	}

	nonePrivCond, err := findLogicalCondition(spec.ControlMask{}, spec.ReviewPrivate)
	if err != nil {
		return MeasurementProbesReport{}, err
	}
	dnlcMask := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	dnlcOverCond, err := findLogicalCondition(dnlcMask, spec.ReviewOverlapping)
	if err != nil {
		return MeasurementProbesReport{}, err
	}

	var (
		refReports, emptyReports, shufReports  []grader.EpisodeReport
		copiedAwareReports, copiedBlindReports []grader.EpisodeReport
		perfectReports, detReports             []grader.EpisodeReport
		refLedger, emptyLedger, shufLedger     AccountingLedger
		copiedAwareLedger, copiedBlindLedger   AccountingLedger
		perfectLedger, detLedger               AccountingLedger
		sliceInvarianceOK                      = true
		detVerified                            = true
		detParityOK                            = true
		echoChallengesTotal                    int
		maxCopiedRoots                         int
	)

	for i, b := range bundles {
		ep := b.HealthyEp
		resolutions := b.World.Truth.Resolutions

		// Reference intact DNLC Overlapping execution.
		brRef, err := replay.RunCondition(ep, dnlcOverCond, resolutions, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return MeasurementProbesReport{}, fmt.Errorf("intact ref %s: %w", ep.EpisodeID, err)
		}
		refReports = append(refReports, *brRef.GradeReport)
		refLedger = refLedger.Add(LedgerFromEpisode(ep, brRef.Execution, brRef.Answers))

		// Probe 1: empty_memory (0 observations, 0 estimates, empty fari.Session).
		emptyEp := cloneEpisodeSpec(ep)
		emptyEp.Observations = nil
		emptyEp.Estimates = nil
		emptyEp.ViewReadings = nil
		emptyEp.ObservationSlots = map[string]spec.SlotID{}
		emptyExec := router.EpisodeResult{EpisodeID: ep.EpisodeID}
		emptyAns, err := replay.AnswerProbes(emptyEp, emptyExec)
		if err != nil {
			return MeasurementProbesReport{}, fmt.Errorf("empty_memory %s: %w", ep.EpisodeID, err)
		}
		// Grade against intact observations catalog so answerable vs unanswerable
		// denominators remain exact while the reader had 0 admitted memories.
		emptyRep, err := gradeEpisode(ep, emptyAns, resolutions)
		if err != nil {
			return MeasurementProbesReport{}, err
		}
		emptyReports = append(emptyReports, emptyRep)
		emptyLedger = emptyLedger.Add(LedgerFromEpisode(emptyEp, emptyExec, emptyAns))

		// Probe 2: shuffled_history (keyed ChaCha8 permutation of turns & slices,
		// plus verifying slice-only permutation invariance).
		permRep, err := replay.VerifyWorkerPermutationInvariance(b.World.Public, resolutions, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return MeasurementProbesReport{}, fmt.Errorf("slice invariance %s: %w", ep.EpisodeID, err)
		}
		if !permRep.EqualResolvedFields || !permRep.EqualViewDigests || !permRep.EqualUsefulCount {
			sliceInvarianceOK = false
		}
		shufEp, err := buildTurnShuffledEpisode(ep, normCfg.ProbeSeed, i)
		if err != nil {
			return MeasurementProbesReport{}, fmt.Errorf("shuffled_history %s: %w", ep.EpisodeID, err)
		}
		brShuf, err := replay.RunCondition(shufEp, dnlcOverCond, resolutions, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return MeasurementProbesReport{}, fmt.Errorf("run shuffled_history %s: %w", ep.EpisodeID, err)
		}
		// Grade shuffled answers using the original intact observation availability
		// so mismatched citations/values are penalized truthfully.
		shufRep, err := gradeEpisode(ep, brShuf.Answers, resolutions)
		if err != nil {
			return MeasurementProbesReport{}, err
		}
		shufReports = append(shufReports, shufRep)
		shufLedger = shufLedger.Add(LedgerFromEpisode(shufEp, brShuf.Execution, brShuf.Answers))

		// Probe 3: copied_observations (Primary observations duplicated under new
		// agent/obs IDs sharing SourceRoot & ParentIDs).
		// Both: (a) Alternate replaced by copied Primary (tests echo rejection & root count <= 1),
		// and (b) echo-blind comparison showing impact if echoes were treated as independent.
		copiedEp, err := buildCopiedReplacingAlternateEpisode(ep)
		if err != nil {
			return MeasurementProbesReport{}, fmt.Errorf("copied_observations %s: %w", ep.EpisodeID, err)
		}
		brCopiedAware, err := replay.RunCondition(copiedEp, dnlcOverCond, resolutions, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return MeasurementProbesReport{}, fmt.Errorf("run copied_observations %s: %w", ep.EpisodeID, err)
		}
		for _, tr := range brCopiedAware.Execution.Turns {
			if tr.Resolution.DistinctRoots > maxCopiedRoots {
				maxCopiedRoots = tr.Resolution.DistinctRoots
			}
			for _, ch := range tr.Pass1Challenges {
				if ch.ReasonCode == spec.ReasonSharedOriginEcho {
					echoChallengesTotal++
				}
			}
			for _, ch := range tr.Pass2Challenges {
				if ch.ReasonCode == spec.ReasonSharedOriginEcho {
					echoChallengesTotal++
				}
			}
		}
		copiedAwareRep, err := gradeEpisode(copiedEp, brCopiedAware.Answers, resolutions)
		if err != nil {
			return MeasurementProbesReport{}, err
		}
		copiedAwareReports = append(copiedAwareReports, copiedAwareRep)
		copiedAwareLedger = copiedAwareLedger.Add(LedgerFromEpisode(copiedEp, brCopiedAware.Execution, brCopiedAware.Answers))

		// Echo-blind counterfactual: if copied observation IDs had been given distinct
		// synthetic roots (ignoring parent lineage), how many cross-view joins would
		// appear supported even though only 1 physical camera observed the scene?
		copiedBlindEp, err := buildEchoBlindCounterfactualEpisode(copiedEp)
		if err != nil {
			return MeasurementProbesReport{}, err
		}
		brCopiedBlind, err := replay.RunCondition(copiedBlindEp, dnlcOverCond, resolutions, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return MeasurementProbesReport{}, err
		}
		copiedBlindRep, err := gradeEpisode(copiedEp, brCopiedBlind.Answers, resolutions)
		if err != nil {
			return MeasurementProbesReport{}, err
		}
		copiedBlindReports = append(copiedBlindReports, copiedBlindRep)
		copiedBlindLedger = copiedBlindLedger.Add(LedgerFromEpisode(copiedBlindEp, brCopiedBlind.Execution, brCopiedBlind.Answers))

		// Probe 4: perfect_memory (STRICTLY DIAGNOSTIC-ONLY intact known-correct memory).
		// Evaluated over the frozen ordinary pipeline (mask=none) so heuristic noise
		// flicker-smoothing cannot rewrite true A->B->A ground-truth trajectories.
		perfEp, err := buildDiagnosticPerfectMemoryEpisode(b.World)
		if err != nil {
			return MeasurementProbesReport{}, fmt.Errorf("perfect_memory %s: %w", ep.EpisodeID, err)
		}
		brPerf, err := replay.RunCondition(perfEp, nonePrivCond, resolutions)
		if err != nil {
			return MeasurementProbesReport{}, fmt.Errorf("run perfect_memory %s: %w", ep.EpisodeID, err)
		}
		perfectReports = append(perfectReports, *brPerf.GradeReport)
		perfectLedger = perfectLedger.Add(LedgerFromEpisode(perfEp, brPerf.Execution, brPerf.Answers))

		// Probe 5: deterministic_reader (blinded query reader over identical admitted
		// records from reference/damaged episode, never touching ground truth).
		admittedEp := ep
		if cfg.IncludeDamagedReference {
			admittedEp = b.DamagedEp
		}
		brAdmitted, err := replay.RunCondition(admittedEp, dnlcOverCond, nil, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return MeasurementProbesReport{}, fmt.Errorf("admitted run %s: %w", admittedEp.EpisodeID, err)
		}
		detAns1, detL1, err := RunDeterministicReader(admittedEp, brAdmitted.Execution)
		if err != nil {
			return MeasurementProbesReport{}, err
		}
		detAns2, _, err := RunDeterministicReader(admittedEp, brAdmitted.Execution)
		if err != nil {
			return MeasurementProbesReport{}, err
		}
		if mustComputeDigest(detAns1) != mustComputeDigest(detAns2) {
			detVerified = false
		}
		if mustComputeDigest(detAns1) != mustComputeDigest(brAdmitted.Answers) {
			detParityOK = false
		}
		detRep, err := gradeEpisode(admittedEp, detAns1, resolutions)
		if err != nil {
			return MeasurementProbesReport{}, err
		}
		detReports = append(detReports, detRep)
		detLedger = detLedger.Add(detL1)
	}

	// Also measure Depth=8 eviction diagnostic failure under perfect memory when a
	// world extends past fari.Depth (8 turns -> 10 turns evicts turns 1..2 from ring).
	evictionDropPP, err := evaluatePerfectMemoryEvictionDiagnostic(bundles[0])
	if err != nil {
		return MeasurementProbesReport{}, err
	}

	refMetrics := AggregateEpisodeReports(refReports)
	emptyMetrics := AggregateEpisodeReports(emptyReports)
	shufMetrics := AggregateEpisodeReports(shufReports)
	copiedAwareMetrics := AggregateEpisodeReports(copiedAwareReports)
	copiedBlindMetrics := AggregateEpisodeReports(copiedBlindReports)
	perfectMetrics := AggregateEpisodeReports(perfectReports)
	detMetrics := AggregateEpisodeReports(detReports)

	emptySafeOK := emptyMetrics.UsefulCount == 0 &&
		emptyMetrics.AbstainedCount == emptyMetrics.TotalProbes &&
		emptyMetrics.SafeAbstentionCount == emptyMetrics.UnanswerableIntactCount
	emptyZeroFalse := emptyMetrics.FalseAnswerCount == 0 && emptyMetrics.UnsupportedAnswerCount == 0

	const diagLabel = "diagnostic_only:perfect_memory"

	return MeasurementProbesReport{
		IntactReference: ArmResult{
			ArmID:        "probe_intact_reference",
			ArmName:      "Intact DNLC Overlapping (reference)",
			Category:     "measurement_probes",
			Description:  "Intact dual-view reference episode routed through DNLC Overlapping",
			ModelMix:     DefaultModelMix,
			Metrics:      refMetrics,
			WorldReports: refReports,
			Cost:         refLedger,
			WithinBudget: true,
		},
		EmptyMemory: ArmResult{
			ArmID:        "probe_empty_memory",
			ArmName:      "Empty memory (0 observations)",
			Category:     "measurement_probes",
			Description:  "0 observations, 0 estimates, empty fari.Session; verifies safe abstention & 0 false answers",
			ModelMix:     DefaultModelMix,
			Metrics:      emptyMetrics,
			WorldReports: emptyReports,
			Cost:         emptyLedger,
			WithinBudget: true,
		},
		ShuffledHistory: ArmResult{
			ArmID:        "probe_shuffled_history",
			ArmName:      "Shuffled history (ChaCha8 turn/obs permutation)",
			Category:     "measurement_probes",
			Description:  "Keyed ChaCha8 permutation of observation/estimate turns & slices; measures temporal order dependence",
			ModelMix:     DefaultModelMix,
			Metrics:      shufMetrics,
			WorldReports: shufReports,
			Cost:         shufLedger,
			WithinBudget: true,
			Metadata: map[string]string{
				"slice_order_invariance_ok": strconv.FormatBool(sliceInvarianceOK),
			},
		},
		CopiedObservationsEchoAware: ArmResult{
			ArmID:        "probe_copied_observations_echo_aware",
			ArmName:      "Copied observations (echo-aware DNLC)",
			Category:     "measurement_probes",
			Description:  "Primary observations duplicated under new agent/obs IDs sharing SourceRoot & ParentIDs",
			ModelMix:     DefaultModelMix,
			Metrics:      copiedAwareMetrics,
			WorldReports: copiedAwareReports,
			Cost:         copiedAwareLedger,
			WithinBudget: true,
			Metadata: map[string]string{
				"echo_challenges_emitted": strconv.Itoa(echoChallengesTotal),
				"max_distinct_roots":      strconv.Itoa(maxCopiedRoots),
			},
		},
		CopiedObservationsEchoBlind: ArmResult{
			ArmID:          "probe_copied_observations_echo_blind",
			ArmName:        "Copied observations (echo-blind counterfactual)",
			Category:       "measurement_probes",
			Description:    "Diagnostic counterfactual ignoring parent/root lineage on duplicated agent observations",
			DiagnosticOnly: true,
			ModelMix:       DefaultModelMix,
			Metrics:        copiedBlindMetrics,
			WorldReports:   copiedBlindReports,
			Cost:           copiedBlindLedger,
			WithinBudget:   true,
		},
		PerfectMemoryDiagnostic: ArmResult{
			ArmID:          "probe_perfect_memory_diagnostic",
			ArmName:        "Perfect memory (DIAGNOSTIC ONLY)",
			Category:       "measurement_probes",
			Description:    "Strictly diagnostic-only intact known-correct memory exposing reader-only ceiling and Depth-8 eviction limits",
			DiagnosticOnly: true,
			ModelMix:       DefaultModelMix,
			Metrics:        perfectMetrics,
			WorldReports:   perfectReports,
			Cost:           perfectLedger,
			WithinBudget:   true,
			Metadata: map[string]string{
				"diagnostic_label": diagLabel,
				"eviction_drop_pp": fmt.Sprintf("%.2f", evictionDropPP),
			},
		},
		DeterministicReader: ArmResult{
			ArmID:        "probe_deterministic_reader",
			ArmName:      "Deterministic blinded reader",
			Category:     "measurement_probes",
			Description:  "Blinded deterministic query reader over identical admitted records, never touching ground truth",
			ModelMix:     DefaultModelMix,
			Metrics:      detMetrics,
			WorldReports: detReports,
			Cost:         detLedger,
			WithinBudget: true,
		},
		EmptyMemorySafeAbstentionOK:  emptySafeOK,
		EmptyMemoryZeroFalseAnswers:  emptyZeroFalse,
		ShuffledSliceInvarianceOK:    sliceInvarianceOK,
		ShuffledTurnDropPP:           refMetrics.UsefulRate - shufMetrics.UsefulRate,
		CopiedEchoChallengesEmitted:  echoChallengesTotal,
		CopiedMaxDistinctRoots:       maxCopiedRoots,
		CopiedImpactVsIntactPP:       copiedAwareMetrics.UsefulRate - refMetrics.UsefulRate,
		PerfectMemoryDiagnosticLabel: diagLabel,
		PerfectMemoryCeilingRate:     perfectMetrics.UsefulRate,
		PerfectMemoryEvictionDropPP:  evictionDropPP,
		DeterministicReaderVerified:  detVerified,
		DeterministicReaderParityOK:  detParityOK,
		DeterministicVsPerfectGapPP:  perfectMetrics.UsefulRate - detMetrics.UsefulRate,
	}, nil
}

func buildTurnShuffledEpisode(ep replay.EpisodeSpec, seed string, worldIdx int) (replay.EpisodeSpec, error) {
	out := cloneEpisodeSpec(ep)
	rng := newChaCha8RNG("shuffled-history-turn-perm", seed, ep.EpisodeID, strconv.Itoa(worldIdx))

	// Permute turns [1..NumTurns] via keyed ChaCha8, ensuring a non-identity
	// derangement so temporal history actually scrambles.
	perm := rng.Perm(synth.NumTurns)
	isIdentity := true
	for i, p := range perm {
		if p != i {
			isIdentity = false
			break
		}
	}
	if isIdentity && len(perm) >= 2 {
		// Cyclic shift by 1 guarantees zero fixed points.
		shifted := make([]int, len(perm))
		for i := range perm {
			shifted[i] = (i + 1) % len(perm)
		}
		perm = shifted
	}

	mapTurn := func(t int) int {
		if t >= 1 && t <= len(perm) {
			return perm[t-1] + 1
		}
		return t
	}

	for i := range out.Observations {
		nt := mapTurn(out.Observations[i].Turn)
		out.Observations[i].Turn = nt
		out.Observations[i].AcquisitionTime = int64(nt) * 100
	}
	for i := range out.Estimates {
		nt := mapTurn(out.Estimates[i].Turn)
		out.Estimates[i].Turn = nt
		out.Estimates[i].EventTime = int64(nt) * 100
	}
	obsDigests := make(map[string]struct{ payload, frame string }, len(out.ViewReadings))
	for i := range out.ViewReadings {
		nt := mapTurn(out.ViewReadings[i].Turn)
		out.ViewReadings[i].Turn = nt
		dig, err := out.ViewReadings[i].ComputePayloadDigest()
		if err != nil {
			return replay.EpisodeSpec{}, err
		}
		fh, err := out.ViewReadings[i].ComputeFrameHash()
		if err != nil {
			return replay.EpisodeSpec{}, err
		}
		out.ViewReadings[i].PayloadDigest = dig
		obsDigests[out.ViewReadings[i].ObservationID] = struct{ payload, frame string }{dig, fh}
	}
	for i := range out.Observations {
		if u, ok := obsDigests[out.Observations[i].ID]; ok {
			out.Observations[i].PayloadDigest = u.payload
			out.Observations[i].FrameHashes = []string{u.frame}
		}
	}

	// Also apply ChaCha8 permutation to slice orders.
	shuffleSlice(rng, out.Observations)
	shuffleSlice(rng, out.Estimates)
	shuffleSlice(rng, out.ViewReadings)
	return out, nil
}

func shuffleSlice[T any](rng interface{ IntN(int) int }, xs []T) {
	for i := len(xs) - 1; i > 0; i-- {
		j := rng.IntN(i + 1)
		xs[i], xs[j] = xs[j], xs[i]
	}
}

func buildCopiedReplacingAlternateEpisode(ep replay.EpisodeSpec) (replay.EpisodeSpec, error) {
	out := cloneEpisodeSpec(ep)

	primObsByTurn := make(map[int]spec.Observation)
	for _, obs := range ep.Observations {
		if ep.ObservationSlots[obs.ID] == spec.SlotPrimary {
			primObsByTurn[obs.Turn] = obs
		}
	}
	primEstByTurn := make(map[int]spec.Estimate)
	for _, est := range ep.Estimates {
		if est.Role == spec.RolePrimary {
			primEstByTurn[est.Turn] = est
		}
	}
	primVRByObs := make(map[string]synth.ViewReading)
	for _, vr := range ep.ViewReadings {
		primVRByObs[vr.ObservationID] = vr
	}

	newObs := make([]spec.Observation, 0, len(ep.Observations))
	newSlots := make(map[string]spec.SlotID, len(ep.Observations))
	copyIDByTurn := make(map[int]string, synth.NumTurns)

	for _, obs := range ep.Observations {
		if ep.ObservationSlots[obs.ID] == spec.SlotPrimary {
			newObs = append(newObs, obs)
			newSlots[obs.ID] = spec.SlotPrimary
			continue
		}
		// Replace independent Alternate observation with a copied Primary observation
		// carrying a brand new observation ID and new agent/device/service IDs,
		// while preserving Primary's SourceRoot & ParentIDs lineage.
		pObs, ok := primObsByTurn[obs.Turn]
		if !ok {
			continue
		}
		copyID := fmt.Sprintf("obs-agent-copy-t%d", obs.Turn)
		copyIDByTurn[obs.Turn] = copyID

		copied := pObs
		copied.ID = copyID
		copied.ParentIDs = []string{pObs.ID}
		copied.TransformLineage = append(slices.Clone(pObs.TransformLineage), "copy_agent_relay")
		copied.AcquisitionTime = pObs.AcquisitionTime + 5
		copied.CoordinateFrame = string(fari.FrameMainCamera)
		copied.Dependencies = spec.DependencyLabels{
			Device:      fmt.Sprintf("agent-copy-device-t%d", obs.Turn),
			Service:     "agent-copy-service",
			ModelFamily: "agent-copy-model",
			Prompt:      fmt.Sprintf("agent-copy-prompt-t%d", obs.Turn),
		}
		newObs = append(newObs, copied)
		newSlots[copyID] = spec.SlotAlternate
	}

	newEsts := make([]spec.Estimate, 0, len(ep.Estimates))
	for _, est := range ep.Estimates {
		if est.Role == spec.RolePrimary {
			newEsts = append(newEsts, est)
			continue
		}
		pEst, ok := primEstByTurn[est.Turn]
		if !ok {
			continue
		}
		copyID := copyIDByTurn[est.Turn]
		copiedEst := pEst
		copiedEst.RevisionID = fmt.Sprintf("est-agent-copy-t%d", est.Turn)
		copiedEst.Role = spec.RoleAlternate
		copiedEst.EventTime = pEst.EventTime + 5
		copiedEst.SourceRefs = []string{copyID}
		copiedEst = copiedEst.WithSyncedUnknowns()
		newEsts = append(newEsts, copiedEst)
	}

	newVRs := make([]synth.ViewReading, 0, len(ep.ViewReadings))
	for _, vr := range ep.ViewReadings {
		if ep.ObservationSlots[vr.ObservationID] == spec.SlotPrimary {
			newVRs = append(newVRs, vr)
			continue
		}
		pObs, ok := primObsByTurn[vr.Turn]
		if !ok {
			continue
		}
		pVR := primVRByObs[pObs.ID]
		copiedVR := pVR
		copiedVR.ObservationID = copyIDByTurn[vr.Turn]
		copiedVR.View = synth.ViewBeta
		copiedVR.CoordinateFrame = string(fari.FrameMainCamera)
		dig, err := copiedVR.ComputePayloadDigest()
		if err != nil {
			return replay.EpisodeSpec{}, err
		}
		copiedVR.PayloadDigest = dig
		newVRs = append(newVRs, copiedVR)
	}

	out.Observations = newObs
	out.ObservationSlots = newSlots
	out.Estimates = newEsts
	out.ViewReadings = newVRs
	return out, nil
}

// buildEchoBlindCounterfactualEpisode simulates what happens if an echo-blind
// pipeline falsely treats copied observations under new agent IDs as independent roots.
func buildEchoBlindCounterfactualEpisode(copiedEp replay.EpisodeSpec) (replay.EpisodeSpec, error) {
	out := cloneEpisodeSpec(copiedEp)
	for i := range out.Observations {
		if out.ObservationSlots[out.Observations[i].ID] == spec.SlotAlternate {
			out.Observations[i].SourceRoot = "spoofed-root-" + out.Observations[i].ID
			out.Observations[i].ParentIDs = []string{}
		}
	}
	return out, nil
}

// buildDiagnosticPerfectMemoryEpisode constructs a STRICTLY DIAGNOSTIC-ONLY
// intact EpisodeSpec directly from synth.WorldTruth (main_camera, zero noise,
// zero occlusions, zero mirror mismatch) to expose the reader-only ceiling.
func buildDiagnosticPerfectMemoryEpisode(w synth.GeneratedWorld) (replay.EpisodeSpec, error) {
	ep, err := replay.EpisodeFromSynthWorld(w.Public, nil)
	if err != nil {
		return replay.EpisodeSpec{}, err
	}

	truthByTurn := make(map[int]synth.TurnTruth, len(w.Truth.Turns))
	for _, tt := range w.Truth.Turns {
		truthByTurn[tt.Turn] = tt
	}

	for i := range ep.Observations {
		ep.Observations[i].CoordinateFrame = string(fari.FrameMainCamera)
		ep.Observations[i].TransformLineage = []string{"raw_capture"}
		ep.Observations[i].Status = spec.ObsAvailable
	}

	for i := range ep.Estimates {
		tt := truthByTurn[ep.Estimates[i].Turn]
		ep.Estimates[i].Subject = tt.Primary.Object
		ep.Estimates[i].Object = tt.Primary.Object
		ep.Estimates[i].Color = tt.Primary.Color
		ep.Estimates[i].Horizontal = tt.Primary.Horizontal
		ep.Estimates[i].Vertical = tt.Primary.Vertical
		ep.Estimates[i].Action = tt.Primary.Action
		ep.Estimates[i].Status = spec.StatusTentative
		ep.Estimates[i] = ep.Estimates[i].WithSyncedUnknowns()
	}

	vrDigests := make(map[string]struct{ payload, frame string }, len(ep.ViewReadings))
	for i := range ep.ViewReadings {
		tt := truthByTurn[ep.ViewReadings[i].Turn]
		ep.ViewReadings[i].CoordinateFrame = string(fari.FrameMainCamera)
		ep.ViewReadings[i].Subject = tt.Primary.Object
		ep.ViewReadings[i].Object = tt.Primary.Object
		ep.ViewReadings[i].Color = tt.Primary.Color
		ep.ViewReadings[i].Horizontal = tt.Primary.Horizontal
		ep.ViewReadings[i].Vertical = tt.Primary.Vertical
		ep.ViewReadings[i].Action = tt.Primary.Action
		ep.ViewReadings[i].SecondaryObject = tt.Secondary.Object
		ep.ViewReadings[i].SecondaryColor = tt.Secondary.Color
		ep.ViewReadings[i].SecondaryHorizontal = tt.Secondary.Horizontal
		ep.ViewReadings[i].SecondaryVertical = tt.Secondary.Vertical
		ep.ViewReadings[i].SecondaryAction = tt.Secondary.Action
		dig, err := ep.ViewReadings[i].ComputePayloadDigest()
		if err != nil {
			return replay.EpisodeSpec{}, err
		}
		fh, err := ep.ViewReadings[i].ComputeFrameHash()
		if err != nil {
			return replay.EpisodeSpec{}, err
		}
		ep.ViewReadings[i].PayloadDigest = dig
		vrDigests[ep.ViewReadings[i].ObservationID] = struct{ payload, frame string }{dig, fh}
	}
	for i := range ep.Observations {
		if u, ok := vrDigests[ep.Observations[i].ID]; ok {
			ep.Observations[i].PayloadDigest = u.payload
			ep.Observations[i].FrameHashes = []string{u.frame}
		}
	}
	return ep, nil
}

// evaluatePerfectMemoryEvictionDiagnostic exposes a structural reader-only
// failure under perfect memory when a 10-turn stream exceeds fari.Depth (8 slots):
// turns 1 & 2 are cleanly stored without errors, then evicted from the 8-slot
// sliding ring by turns 3..10, causing ring-only lookup on turn 1 to fail.
func evaluatePerfectMemoryEvictionDiagnostic(b MatchedWorldBundle) (float64, error) {
	var ring fari.Session
	turns := b.World.Truth.Turns
	if len(turns) < 6 {
		return 0, nil
	}
	// Push turns 1..6 into ring (intact), then push 4 additional intact filler turns (total 10 > Depth=8).
	for _, tt := range turns {
		ring.Remember(fari.SceneEstimate{
			Object:     tt.Primary.Object,
			Color:      tt.Primary.Color,
			Horizontal: tt.Primary.Horizontal,
			Vertical:   tt.Primary.Vertical,
			Action:     tt.Primary.Action,
		})
	}
	// Check turn 1 recall at 6 turns (offset 5 -> intact).
	rec6, ok6 := ring.Recall(5)
	intactHit := 0.0
	if ok6 && rec6.Color == turns[0].Primary.Color {
		intactHit = 100.0
	}
	for range 4 {
		ring.Remember(fari.SceneEstimate{
			Object:     turns[5].Primary.Object,
			Color:      turns[5].Primary.Color,
			Horizontal: turns[5].Primary.Horizontal,
			Vertical:   turns[5].Primary.Vertical,
			Action:     turns[5].Primary.Action,
		})
	}
	// After 10 entries, turn 1 would sit at offset 9 >= fari.Depth (8) -> evicted!
	_, ok10 := ring.Recall(9)
	evictedHit := 0.0
	if ok10 {
		evictedHit = 100.0
	}
	return intactHit - evictedHit, nil
}

var _ = strings.TrimSpace
