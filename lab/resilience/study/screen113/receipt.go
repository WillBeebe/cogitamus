package screen113

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

type preparedTurn struct {
	Turn              int
	NonControlOffline []spec.SlotID
	TurnObs           []spec.Observation
	Primary           *spec.Estimate
	Alternate         *spec.Estimate
	PriorPrimary      []spec.Estimate
	PriorAlternate    []spec.Estimate
	SeededChallenges  []spec.Challenge
	TurnBlindedDigest string
}

type turnReceiptKey struct {
	TraceTurnDigest  string
	EffectiveMaskIdx uint8
	EffectiveEdges   uint16
}

type preparedTrace struct {
	World             synth.GeneratedWorld
	Regime            spec.NoiseRegime
	OutageMask        uint8
	OutageSlots       []spec.SlotID
	Injection         faults.InjectionResult
	Episode           replay.EpisodeSpec
	PAOfflineSchedule router.OfflineSchedule
	HasControlObsSlot bool
	Turns             []preparedTurn
	PostDamageProbeIDs []string
	MaxTurns          int
	TraceBlindedDigest string
	Budgets           spec.BudgetLimits
	BudgetsDigest     string
	PolicyDigest      string
}

func buildPreparedTrace(
	w synth.GeneratedWorld,
	regime spec.NoiseRegime,
	outageMask uint8,
	outageSlots []spec.SlotID,
	cfg Config,
	budgets spec.BudgetLimits,
	budgetsDigest string,
	policyDigest string,
) (preparedTrace, error) {
	epHealthy, err := replay.EpisodeFromSynthWorld(w.Public, nil)
	if err != nil {
		return preparedTrace{}, err
	}
	postIDs := replay.PostDamageProbeIDsFromSynthTruth(w.Truth)

	faultCfg := faults.ConfigFromRunPlan(w.Public.Plan, regime, outageSlots)
	if cfg.CorruptionRate > 0 {
		faultCfg.CorruptionRate = cfg.CorruptionRate
	}
	if cfg.OutageStartTurn > 0 {
		faultCfg.OutageStartTurn = cfg.OutageStartTurn
	}
	if cfg.OutageEndTurn > 0 {
		faultCfg.OutageEndTurn = cfg.OutageEndTurn
	}

	viewByObs := make(map[string]synth.ViewReading, len(w.Public.Views))
	for _, vr := range w.Public.Views {
		viewByObs[vr.ObservationID] = vr
	}
	inputs := make([]faults.ObservationInput, len(w.Public.Observations))
	for i, obs := range w.Public.Observations {
		vr := viewByObs[obs.ID]
		inputs[i] = faults.ObservationInput{
			Observation: obs,
			Slot:        epHealthy.ObservationSlots[obs.ID],
			SourceID:    obs.SourceRoot,
			Fields: map[spec.EstimateField]string{
				spec.FieldObject:     vr.Object,
				spec.FieldColor:      vr.Color,
				spec.FieldHorizontal: vr.Horizontal,
				spec.FieldVertical:   vr.Vertical,
				spec.FieldAction:     vr.Action,
			},
		}
	}

	inj, err := faults.Inject(faultCfg, inputs)
	if err != nil {
		return preparedTrace{}, fmt.Errorf("fault inject (%s, %s, m%02d): %w", w.Public.WorldID, regime, outageMask, err)
	}

	ep, err := replay.EpisodeFromSynthWorld(w.Public, &inj)
	if err != nil {
		return preparedTrace{}, fmt.Errorf("episode from synth (%s, %s, m%02d): %w", w.Public.WorldID, regime, outageMask, err)
	}
	ep.Plan.Budgets = budgets
	ep.PostDamageProbeIDs = slices.Clone(postIDs)
	normalizeEpisodeInputs(&ep)

	maxTurns := maxTurnFromEpisode(ep)
	traceDigest, err := computeTraceBlindedDigest(ep, w.Truth.Resolutions, maxTurns)
	if err != nil {
		return preparedTrace{}, err
	}
	paSched, hasCtrlObs := filterNonControlOfflineSchedule(ep)
	turns, err := buildPreparedTurns(ep, paSched, maxTurns, budgetsDigest, policyDigest)
	if err != nil {
		return preparedTrace{}, err
	}

	return preparedTrace{
		World:              w,
		Regime:             regime,
		OutageMask:         outageMask,
		OutageSlots:        slices.Clone(outageSlots),
		Injection:          inj,
		Episode:            ep,
		PAOfflineSchedule:  paSched,
		HasControlObsSlot:  hasCtrlObs,
		Turns:              turns,
		PostDamageProbeIDs: postIDs,
		MaxTurns:           maxTurns,
		TraceBlindedDigest: traceDigest,
		Budgets:            budgets,
		BudgetsDigest:      budgetsDigest,
		PolicyDigest:       policyDigest,
	}, nil
}

func normalizeEpisodeInputs(ep *replay.EpisodeSpec) {
	slices.SortStableFunc(ep.Observations, func(a, b spec.Observation) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	slices.SortStableFunc(ep.Estimates, func(a, b spec.Estimate) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		if a.Role != b.Role {
			return strings.Compare(string(a.Role), string(b.Role))
		}
		return strings.Compare(a.RevisionID, b.RevisionID)
	})
	slices.SortStableFunc(ep.ViewReadings, func(a, b synth.ViewReading) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ObservationID, b.ObservationID)
	})
	slices.SortStableFunc(ep.Probes, func(a, b fari.PublicProbe) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		return strings.Compare(a.QuestionID, b.QuestionID)
	})
}

func maxTurnFromEpisode(ep replay.EpisodeSpec) int {
	maxTurn := 0
	for _, obs := range ep.Observations {
		if obs.Turn > maxTurn {
			maxTurn = obs.Turn
		}
	}
	for _, est := range ep.Estimates {
		if est.Turn > maxTurn {
			maxTurn = est.Turn
		}
	}
	return maxTurn
}

func computeTraceBlindedDigest(ep replay.EpisodeSpec, resolutions []spec.Resolution, maxTurns int) (string, error) {
	type slotMapping struct {
		ObsID string      `json:"obs_id"`
		Slot  spec.SlotID `json:"slot"`
	}
	obsSlotList := make([]slotMapping, 0, len(ep.ObservationSlots))
	for k, v := range ep.ObservationSlots {
		obsSlotList = append(obsSlotList, slotMapping{ObsID: k, Slot: v})
	}
	slices.SortFunc(obsSlotList, func(a, b slotMapping) int {
		return strings.Compare(a.ObsID, b.ObsID)
	})

	paOfflineByTurn := make([]uint8, maxTurns)
	for turn := 1; turn <= maxTurns; turn++ {
		var m uint8
		if ep.OfflineSchedule.IsOffline(spec.SlotPrimary, turn) {
			m |= 1 << 0
		}
		if ep.OfflineSchedule.IsOffline(spec.SlotAlternate, turn) {
			m |= 1 << 1
		}
		paOfflineByTurn[turn-1] = m
	}

	type resKey struct {
		QuestionID string   `json:"question_id"`
		Answerable bool     `json:"answerable"`
		Expected   string   `json:"expected"`
		Supports   [][]string `json:"supports"`
	}
	rk := make([]resKey, len(resolutions))
	for i, r := range resolutions {
		rk[i] = resKey{
			QuestionID: r.QuestionID,
			Answerable: r.AnswerableIntact,
			Expected:   r.ExpectedValue,
			Supports:   r.AcceptableSupportSets,
		}
	}

	payload := struct {
		EpisodeID          string             `json:"episode_id"`
		Observations       []spec.Observation `json:"observations"`
		Estimates          []spec.Estimate    `json:"estimates"`
		ViewReadings       []synth.ViewReading `json:"view_readings"`
		Probes             []fari.PublicProbe `json:"probes"`
		ObservationSlots   []slotMapping      `json:"observation_slots"`
		SeededChallenges   []spec.Challenge   `json:"seeded_challenges"`
		PAOfflineByTurn    []uint8            `json:"pa_offline_by_turn"`
		PostDamageProbeIDs []string           `json:"post_damage_probe_ids"`
		ResolutionKeys     []resKey           `json:"resolution_keys"`
	}{
		EpisodeID:          ep.EpisodeID,
		Observations:       ep.Observations,
		Estimates:          ep.Estimates,
		ViewReadings:       ep.ViewReadings,
		Probes:             ep.Probes,
		ObservationSlots:   obsSlotList,
		SeededChallenges:   ep.SeededChallenges,
		PAOfflineByTurn:    paOfflineByTurn,
		PostDamageProbeIDs: ep.PostDamageProbeIDs,
		ResolutionKeys:     rk,
	}
	return fastCanonicalDigest(payload)
}

func computePolicyDigest(policy AdapterPolicy, policyTag string) (string, error) {
	payload := struct {
		Policy    AdapterPolicy `json:"policy"`
		PolicyTag string        `json:"policy_tag"`
	}{
		Policy:    policy,
		PolicyTag: policyTag,
	}
	return fastCanonicalDigest(payload)
}

func filterNonControlOfflineSchedule(ep replay.EpisodeSpec) (router.OfflineSchedule, bool) {
	hasCtrlObs := false
	for _, slot := range ep.ObservationSlots {
		if slot != spec.SlotPrimary && slot != spec.SlotAlternate {
			hasCtrlObs = true
			break
		}
	}
	var rules []router.SlotOfflineRule
	for _, r := range ep.OfflineSchedule.Rules {
		if r.Slot == spec.SlotPrimary || r.Slot == spec.SlotAlternate {
			rules = append(rules, r)
		}
	}
	return router.OfflineSchedule{Rules: rules}, hasCtrlObs
}

func buildPreparedTurns(
	ep replay.EpisodeSpec,
	paSched router.OfflineSchedule,
	maxTurn int,
	budgetsDigest string,
	policyDigest string,
) ([]preparedTurn, error) {
	type slotMapping struct {
		ObsID string      `json:"obs_id"`
		Slot  spec.SlotID `json:"slot"`
	}
	obsSlotList := make([]slotMapping, 0, len(ep.ObservationSlots))
	for k, v := range ep.ObservationSlots {
		obsSlotList = append(obsSlotList, slotMapping{ObsID: k, Slot: v})
	}
	slices.SortFunc(obsSlotList, func(a, b slotMapping) int {
		return strings.Compare(a.ObsID, b.ObsID)
	})

	primByTurn := make(map[int]*spec.Estimate)
	altByTurn := make(map[int]*spec.Estimate)
	estByRev := make(map[string]spec.Estimate, len(ep.Estimates))
	for _, est := range ep.Estimates {
		estByRev[est.RevisionID] = est
		cp := est
		switch est.Role {
		case spec.RolePrimary:
			primByTurn[est.Turn] = &cp
		case spec.RoleAlternate:
			altByTurn[est.Turn] = &cp
		}
	}
	chalsByTurn := make(map[int][]spec.Challenge)
	for _, ch := range ep.SeededChallenges {
		turn := 0
		if est, ok := estByRev[ch.TargetRevisionID]; ok {
			turn = est.Turn
		}
		if turn == 0 {
			turn = 1
		}
		chalsByTurn[turn] = append(chalsByTurn[turn], ch)
	}

	paOfflineByTurn := make([]uint8, maxTurn+1)
	for t := 1; t <= maxTurn+1; t++ {
		var m uint8
		if paSched.IsOffline(spec.SlotPrimary, t) {
			m |= 1 << 0
		}
		if paSched.IsOffline(spec.SlotAlternate, t) {
			m |= 1 << 1
		}
		paOfflineByTurn[t-1] = m
	}

	out := make([]preparedTurn, maxTurn)
	var priorPrim, priorAlt []spec.Estimate
	for turn := 1; turn <= maxTurn; turn++ {
		var turnObs []spec.Observation
		for _, obs := range ep.Observations {
			if obs.Turn > turn+1 {
				continue
			}
			turnObs = append(turnObs, obs)
		}

		priorWithWindow := slices.Clone(priorPrim)
		if nextP, ok := primByTurn[turn+1]; ok && !paSched.IsOffline(spec.SlotPrimary, turn+1) {
			priorWithWindow = append(priorWithWindow, *nextP)
		}
		priorAltWithWindow := slices.Clone(priorAlt)
		if nextA, ok := altByTurn[turn+1]; ok && !paSched.IsOffline(spec.SlotAlternate, turn+1) {
			priorAltWithWindow = append(priorAltWithWindow, *nextA)
		}

		offlinePA := paSched.OfflineSlotsAt(turn)
		primForTurn := primByTurn[turn]
		altForTurn := altByTurn[turn]
		var visiblePrim, visibleAlt *spec.Estimate
		if primForTurn != nil && !paSched.IsOffline(spec.SlotPrimary, turn) {
			visiblePrim = primForTurn
		}
		if altForTurn != nil && !paSched.IsOffline(spec.SlotAlternate, turn) {
			visibleAlt = altForTurn
		}

		seeded := slices.Clone(chalsByTurn[turn])
		limitPA := min(turn+1, len(paOfflineByTurn))
		turnDig, err := fastCanonicalDigest(struct {
			EpisodeID        string             `json:"episode_id"`
			Turn             int                `json:"turn"`
			PAOfflineWindow  []uint8            `json:"pa_offline_window"`
			TurnObs          []spec.Observation `json:"turn_obs"`
			VisiblePrimary   *spec.Estimate     `json:"visible_primary"`
			VisibleAlternate *spec.Estimate     `json:"visible_alternate"`
			PriorPrimary     []spec.Estimate    `json:"prior_primary"`
			PriorAlternate   []spec.Estimate    `json:"prior_alternate"`
			SeededChallenges []spec.Challenge   `json:"seeded_challenges"`
			ObsSlots         []slotMapping      `json:"obs_slots"`
			BudgetsDigest    string             `json:"budgets_digest"`
			PolicyDigest     string             `json:"policy_digest"`
		}{
			EpisodeID:        ep.EpisodeID,
			Turn:             turn,
			PAOfflineWindow:  paOfflineByTurn[:limitPA],
			TurnObs:          turnObs,
			VisiblePrimary:   visiblePrim,
			VisibleAlternate: visibleAlt,
			PriorPrimary:     priorWithWindow,
			PriorAlternate:   priorAltWithWindow,
			SeededChallenges: seeded,
			ObsSlots:         obsSlotList,
			BudgetsDigest:    budgetsDigest,
			PolicyDigest:     policyDigest,
		})
		if err != nil {
			return nil, err
		}

		out[turn-1] = preparedTurn{
			Turn:              turn,
			NonControlOffline: offlinePA,
			TurnObs:           turnObs,
			Primary:           primForTurn,
			Alternate:         altForTurn,
			PriorPrimary:      priorWithWindow,
			PriorAlternate:    priorAltWithWindow,
			SeededChallenges:  seeded,
			TurnBlindedDigest: turnDig,
		}

		if p := primByTurn[turn]; p != nil && !paSched.IsOffline(spec.SlotPrimary, turn) {
			priorPrim = append(priorPrim, *p)
		}
		if a := altByTurn[turn]; a != nil && !paSched.IsOffline(spec.SlotAlternate, turn) {
			priorAlt = append(priorAlt, *a)
		}
	}
	return out, nil
}

func computeReceiptKey(tr preparedTrace, g stats.ChallengeGraph) ReceiptKey {
	key := ReceiptKey{
		TraceBlindedDigest: tr.TraceBlindedDigest,
		MaxTurns:           uint8(tr.MaxTurns),
		BudgetsDigest:      tr.BudgetsDigest,
		PolicyDigest:       tr.PolicyDigest,
	}
	for turn := 1; turn <= tr.MaxTurns && turn <= len(key.EffectiveMasks); turn++ {
		var effMask spec.ControlMask
		if g.Mask.Depth && !tr.Episode.OfflineSchedule.IsOffline(spec.SlotDepth, turn) {
			effMask.Depth = true
		}
		if g.Mask.Noise && !tr.Episode.OfflineSchedule.IsOffline(spec.SlotNoise, turn) {
			effMask.Noise = true
		}
		if g.Mask.Lateral && !tr.Episode.OfflineSchedule.IsOffline(spec.SlotLateral, turn) {
			effMask.Lateral = true
		}
		if g.Mask.ThreeSixty && !tr.Episode.OfflineSchedule.IsOffline(spec.Slot360, turn) {
			effMask.ThreeSixty = true
		}
		key.EffectiveMasks[turn-1] = uint8(stats.MaskIndex(effMask))

		offlineAtTurn := tr.Episode.OfflineSchedule.OfflineSlotsAt(turn)
		effEdges := router.FilterChallengeEdges(g.ReviewMode, g.Mask, offlineAtTurn, g.ChallengeEdges)
		key.EffectiveEdges[turn-1] = encodeDirectedEdgeMask(effEdges)
	}
	return key
}

func encodeDirectedEdgeMask(edges []spec.ChallengeEdge) uint16 {
	var mask uint16
	for _, e := range edges {
		fi := router.RoleIndex(e.From)
		ti := router.RoleIndex(e.To)
		if fi < 0 || ti < 0 || fi == ti {
			continue
		}
		bit := fi*3 + ti
		if ti > fi {
			bit--
		}
		mask |= 1 << bit
	}
	return mask
}

func receiptKeyDigest(k ReceiptKey) string {
	h := sha256.New()
	_, _ = h.Write([]byte("cogitamus/resilience/study/screen113/receipt/v1\n"))
	writeLenString(h, k.TraceBlindedDigest)
	_, _ = h.Write([]byte{k.MaxTurns})
	_, _ = h.Write(k.EffectiveMasks[:])
	for _, em := range k.EffectiveEdges {
		var b [2]byte
		binary.BigEndian.PutUint16(b[:], em)
		_, _ = h.Write(b[:])
	}
	writeLenString(h, k.BudgetsDigest)
	writeLenString(h, k.PolicyDigest)
	return hex.EncodeToString(h.Sum(nil))
}

func writeLenString(h interface{ Write([]byte) (int, error) }, s string) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], uint32(len(s)))
	_, _ = h.Write(b[:])
	_, _ = h.Write([]byte(s))
}

func buildAdapterOptions(g stats.ChallengeGraph, cfg Config) []replay.AdapterOption {
	opts := make([]replay.AdapterOption, 0, 8+len(cfg.ExtraAdapterOptions))
	opts = append(opts,
		replay.WithControlMask(g.Mask),
		replay.WithChallengeEdges(g.ChallengeEdges...),
	)
	if cfg.Policy.EvaluationTime != 0 {
		opts = append(opts, replay.WithEvaluationTime(cfg.Policy.EvaluationTime))
	}
	if cfg.Policy.ReplyDeadline != 0 {
		opts = append(opts, replay.WithReplyDeadline(cfg.Policy.ReplyDeadline))
	}
	if cfg.Policy.StrictDependencies {
		opts = append(opts, replay.WithStrictDependencies(true))
	}
	if cfg.Policy.RequireExplicitTransform {
		opts = append(opts, replay.WithRequireExplicitTransform(true))
	}
	if cfg.Policy.PeerDiagnosisForMissingField {
		opts = append(opts, replay.WithPeerDiagnosisForMissingFields(true))
	}
	if cfg.Policy.NoiseConfig != nil {
		opts = append(opts, replay.WithNoiseConfig(*cfg.Policy.NoiseConfig))
	}
	opts = append(opts, cfg.ExtraAdapterOptions...)
	return opts
}

func executeTurnCondition(tr preparedTrace, g stats.ChallengeGraph, turn int, cfg Config) (router.TurnResult, error) {
	pt := tr.Turns[turn-1]
	offlineAtTurn := tr.Episode.OfflineSchedule.OfflineSlotsAt(turn)
	effMask := effectiveControlMaskAtTurn(g.Mask, tr.Episode.OfflineSchedule, turn)
	effEdges := router.FilterChallengeEdges(g.ReviewMode, g.Mask, offlineAtTurn, g.ChallengeEdges)
	effMode := spec.ReviewPrivate
	if len(effEdges) > 0 {
		effMode = spec.ReviewOverlapping
	}
	effGraph := stats.ChallengeGraph{
		DesignID:       fmt.Sprintf("eff-m%02d", stats.MaskIndex(effMask)),
		Mask:           effMask,
		ReviewMode:     effMode,
		ChallengeEdges: effEdges,
	}
	opts := buildAdapterOptions(effGraph, cfg)
	r, err := replay.NewConfiguredRouter(opts...)
	if err != nil {
		return router.TurnResult{}, fmt.Errorf("new configured router (%s turn %d): %w", g.DesignID, turn, err)
	}
	return r.RouteTurn(router.TurnInput{
		EpisodeID:        tr.Episode.EpisodeID,
		Turn:             turn,
		ControlMask:      effMask,
		ReviewMode:       effMode,
		ChallengeEdges:   effEdges,
		OfflineSlots:     pt.NonControlOffline,
		OfflineSchedule:  tr.PAOfflineSchedule,
		ObservationSlots: tr.Episode.ObservationSlots,
		Observations:     pt.TurnObs,
		Primary:          pt.Primary,
		Alternate:        pt.Alternate,
		PriorPrimary:     pt.PriorPrimary,
		PriorAlternate:   pt.PriorAlternate,
		SeededChallenges: pt.SeededChallenges,
		Budgets:          tr.Budgets,
	})
}

func effectiveControlMaskAtTurn(mask spec.ControlMask, sched router.OfflineSchedule, turn int) spec.ControlMask {
	return spec.ControlMask{
		Depth:      mask.Depth && !sched.IsOffline(spec.SlotDepth, turn),
		Noise:      mask.Noise && !sched.IsOffline(spec.SlotNoise, turn),
		Lateral:    mask.Lateral && !sched.IsOffline(spec.SlotLateral, turn),
		ThreeSixty: mask.ThreeSixty && !sched.IsOffline(spec.Slot360, turn),
	}
}

func finalizeEpisodeFromTurns(
	tr preparedTrace,
	g stats.ChallengeGraph,
	turns []router.TurnResult,
	receiptDig string,
) (ConditionOutcome, error) {
	var mem fari.Session
	for _, res := range turns {
		mem.RememberSpec(res.Resolution.Resolved)
	}
	execRes := router.EpisodeResult{
		EpisodeID: tr.Episode.EpisodeID,
		Turns:     turns,
		Memory:    mem,
	}
	ep := tr.Episode
	answers, err := replay.AnswerProbes(ep, execRes)
	if err != nil {
		return ConditionOutcome{}, fmt.Errorf("answer probes (%s, %s, m%02d): %w", g.DesignID, tr.Regime, tr.OutageMask, err)
	}
	gradeOpts := []grader.Option{
		grader.WithObservations(ep.Observations),
		grader.WithFaultTruth(tr.Injection.Truth),
	}
	if len(tr.PostDamageProbeIDs) > 0 {
		gradeOpts = append(gradeOpts, grader.WithPostDamageProbes(tr.PostDamageProbeIDs...))
	}
	rep, err := grader.GradeEpisodeResolutions(answers, tr.World.Truth.Resolutions, gradeOpts...)
	if err != nil {
		return ConditionOutcome{}, fmt.Errorf("grade episode (%s, %s, m%02d): %w", g.DesignID, tr.Regime, tr.OutageMask, err)
	}
	return summarizeOutcome(receiptDig, tr.Budgets, execRes, answers, rep)
}

func executeCondition(tr preparedTrace, g stats.ChallengeGraph, cfg Config, receiptDig string) (ConditionOutcome, error) {
	opts := buildAdapterOptions(g, cfg)
	r, err := replay.NewConfiguredRouter(opts...)
	if err != nil {
		return ConditionOutcome{}, fmt.Errorf("new configured router (%s): %w", g.DesignID, err)
	}

	ep := tr.Episode
	in := router.EpisodeInput{
		EpisodeID:        ep.EpisodeID,
		ControlMask:      g.Mask,
		ReviewMode:       g.ReviewMode,
		ChallengeEdges:   slices.Clone(g.ChallengeEdges),
		OfflineSchedule:  ep.OfflineSchedule,
		ObservationSlots: ep.ObservationSlots,
		Observations:     ep.Observations,
		Estimates:        ep.Estimates,
		SeededChallenges: ep.SeededChallenges,
		Budgets:          tr.Budgets,
	}

	execRes, err := r.RouteEpisode(in)
	if err != nil {
		return ConditionOutcome{}, fmt.Errorf("route episode (%s, %s, m%02d): %w", g.DesignID, tr.Regime, tr.OutageMask, err)
	}

	answers, err := replay.AnswerProbes(ep, execRes)
	if err != nil {
		return ConditionOutcome{}, fmt.Errorf("answer probes (%s, %s, m%02d): %w", g.DesignID, tr.Regime, tr.OutageMask, err)
	}

	gradeOpts := []grader.Option{
		grader.WithObservations(ep.Observations),
		grader.WithFaultTruth(tr.Injection.Truth),
	}
	if len(tr.PostDamageProbeIDs) > 0 {
		gradeOpts = append(gradeOpts, grader.WithPostDamageProbes(tr.PostDamageProbeIDs...))
	}
	rep, err := grader.GradeEpisodeResolutions(answers, tr.World.Truth.Resolutions, gradeOpts...)
	if err != nil {
		return ConditionOutcome{}, fmt.Errorf("grade episode (%s, %s, m%02d): %w", g.DesignID, tr.Regime, tr.OutageMask, err)
	}

	return summarizeOutcome(receiptDig, tr.Budgets, execRes, answers, rep)
}

func summarizeOutcome(
	receiptDig string,
	budgets spec.BudgetLimits,
	execRes router.EpisodeResult,
	answers []spec.ViewAnswer,
	rep grader.EpisodeReport,
) (ConditionOutcome, error) {
	var delivered, p1, p2, ctrlCalls, obsCalls, inBytes, outBytes, totalBytes, evidReads int
	var disputedFields, disputedRootsSum int
	withinCap := true

	type turnBlinded struct {
		Turn            int                          `json:"turn"`
		ActiveEdges     []spec.ChallengeEdge         `json:"active_edges"`
		Pass1ReqDigests map[spec.SwitchRole]string   `json:"pass1_req"`
		Pass2ReqDigests map[spec.SwitchRole]string   `json:"pass2_req"`
		Pass1Challenges []spec.Challenge             `json:"pass1"`
		Delivered       map[spec.SwitchRole][]string `json:"delivered"`
		Pass2Challenges []spec.Challenge             `json:"pass2"`
		Suppressed      []spec.Challenge             `json:"suppressed"`
		Resolution      router.BlindedResolution     `json:"resolution"`
	}
	blindedTurns := make([]turnBlinded, len(execRes.Turns))

	for i, tr := range execRes.Turns {
		blindedTurns[i] = turnBlinded{
			Turn:            tr.Turn,
			ActiveEdges:     tr.ActiveEdges,
			Pass1ReqDigests: tr.Pass1RequestDigests,
			Pass2ReqDigests: tr.Pass2RequestDigests,
			Pass1Challenges: tr.Pass1Challenges,
			Delivered:       tr.DeliveredByRecipient,
			Pass2Challenges: tr.Pass2Challenges,
			Suppressed:      tr.SuppressedChallenges,
			Resolution:      tr.Resolution,
		}
		p1 += len(tr.Pass1Challenges)
		p2 += len(tr.Pass2Challenges)
		for _, ids := range tr.DeliveredByRecipient {
			delivered += len(ids)
		}
		for _, slotEntry := range tr.Roster {
			if slotEntry.Slot == spec.SlotPrimary || slotEntry.Slot == spec.SlotAlternate {
				obsCalls += slotEntry.Cost.Calls
			} else {
				ctrlCalls += slotEntry.Cost.Calls
			}
			inBytes += slotEntry.InboundPeerBytes
			outBytes += slotEntry.OutboundBytes
			totalBytes += slotEntry.Cost.PeerBytes
			evidReads += slotEntry.Cost.EvidenceReads
			if slotEntry.InboundPeerBytes > budgets.MaxPeerBytes ||
				slotEntry.Cost.PeerBytes > budgets.MaxPeerBytes ||
				slotEntry.Cost.Calls > budgets.MaxCalls {
				withinCap = false
			}
		}
		for _, rf := range tr.Resolution.Fields {
			if rf.ConflictDetected {
				disputedFields++
				disputedRootsSum += rf.DistinctRoots
			}
		}
	}

	memEntries := make([]fari.SceneEstimate, 0, fari.Depth)
	for off := range fari.Depth {
		if se, ok := execRes.Memory.Recall(off); ok {
			memEntries = append(memEntries, se)
		}
	}
	memDig, err := fastCanonicalDigest(memEntries)
	if err != nil {
		return ConditionOutcome{}, err
	}
	ansDig, err := fastCanonicalDigest(answers)
	if err != nil {
		return ConditionOutcome{}, err
	}
	execDig, err := fastCanonicalDigest(struct {
		Turns        []turnBlinded       `json:"turns"`
		MemoryDigest string              `json:"memory_digest"`
		AnswersDig   string              `json:"answers_digest"`
		UsefulCount  int                 `json:"useful_count"`
		ProbeGrades  []grader.ProbeGrade `json:"probe_grades"`
	}{
		Turns:        blindedTurns,
		MemoryDigest: memDig,
		AnswersDig:   ansDig,
		UsefulCount:  rep.UsefulCount,
		ProbeGrades:  rep.ProbeGrades,
	})
	if err != nil {
		return ConditionOutcome{}, err
	}

	return ConditionOutcome{
		ReceiptDigest:             receiptDig,
		BlindedExecutionDigest:    execDig,
		AnswersDigest:             ansDig,
		UsefulCount:               rep.UsefulCount,
		AnswerableIntactCount:     rep.AnswerableIntactCount,
		UsefulRate:                rep.UsefulRate,
		ConditionedUsefulCount:    rep.ConditionedUsefulCount,
		AnswerablePostDamageCount: rep.AnswerablePostDamageCount,
		ConditionedUsefulRate:     rep.ConditionedUsefulRate,
		PreDamageUsefulCount:      rep.PreDamageUsefulCount,
		PreDamageAnswerableCount:  rep.PreDamageAnswerableCount,
		PreDamageUsefulRate:       rep.PreDamageUsefulRate,
		PostDamageUsefulCount:     rep.PostDamageUsefulCount,
		PostDamageAnswerableCount: rep.PostDamageAnswerableCount,
		PostDamageUsefulRate:      rep.PostDamageUsefulRate,
		SafeAbstentionCount:       rep.SafeAbstentionCount,
		SafeAbstentionRate:        rep.SafeAbstentionRate,
		UnnecessaryAbstentions:    rep.UnnecessaryAbstentionCount,
		FalseAnswerCount:          rep.FalseAnswerCount,
		UnsupportedAnswerCount:    rep.UnsupportedAnswerCount,
		LateCount:                 rep.LateCount,
		TimedOutCount:             rep.TimedOutCount,
		UnavailableCount:          rep.UnavailableCount,
		MalformedCount:            rep.MalformedCount,
		IncompleteCount:           rep.IncompleteCount,
		DeliveredChallenges:       delivered,
		Pass1Challenges:           p1,
		Pass2Challenges:           p2,
		ControlCalls:              ctrlCalls,
		ObserverCalls:             obsCalls,
		InboundPeerBytes:          inBytes,
		OutboundPeerBytes:         outBytes,
		TotalPeerBytes:            totalBytes,
		EvidenceReads:             evidReads,
		DisputedFields:            disputedFields,
		DisputedFieldRootsSum:     disputedRootsSum,
		TurnCount:                 len(execRes.Turns),
		MaxMessageBudget:          budgets.MaxChallengesPerCheck,
		MaxPeerBytesBudget:        budgets.MaxPeerBytes,
		MaxCallsBudget:            budgets.MaxCalls,
		BudgetObservedWithinCap:   withinCap,
		Answers:                   slices.Clone(answers),
		Report:                    rep,
		ProbeGrades:               slices.Clone(rep.ProbeGrades),
		MemoryDigest:              memDig,
	}, nil
}

func fastCanonicalDigest(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return spec.SHA256Hex(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}
