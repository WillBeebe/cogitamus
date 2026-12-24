package e4

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/listen/a3"
	"github.com/WillBeebe/cogitamus/lab/ada/memory"
	"github.com/WillBeebe/cogitamus/lab/ada/memory/c3"
	"github.com/WillBeebe/cogitamus/lab/ada/plan"
	"github.com/WillBeebe/cogitamus/lab/ada/plan/b3"
	"github.com/WillBeebe/cogitamus/lab/ada/runtime/e3"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d3"
)

const (
	// E4ExperimentID is the canonical SWARM.md experiment identifier for E4.
	E4ExperimentID = "E4"

	// E4TotalTurns is the locked 120-turn mixed workload size required by SWARM.md.
	E4TotalTurns = 120

	// E4TurnsPerSlice is the turn count per prespecified slice (4 slices x 30 = 120).
	E4TurnsPerSlice = 30

	// E4CalibrationTurns is the disjoint calibration workload size (4 slices x 10 = 40).
	E4CalibrationTurns = 40

	// Prespecified workload slice identifiers.
	SliceStableShortIdle         = "stable_short_idle"
	SliceHesitantCorrections     = "hesitant_corrections"
	SliceLongContextModerateLoad = "long_context_moderate_load"
	SliceHighCPULoadMixed        = "high_cpu_load_mixed"

	// Canonical arm identifiers for redacted TrialRows and ExperimentSummary.
	ArmS0             = "E4_S0"
	ArmBestFixed      = "E4_BEST_FIXED"
	ArmAdaptiveOnline = "E4_ADAPTIVE_ONLINE"
)

// AllPrespecifiedSlices lists the four prespecified E4 workload slices in
// chronological evaluation order.
var AllPrespecifiedSlices = []string{
	SliceStableShortIdle,
	SliceHesitantCorrections,
	SliceLongContextModerateLoad,
	SliceHighCPULoadMixed,
}

var (
	// ErrOutcomeNotKnown is returned if ObserveOutcome is called before a turn's
	// real post-final outcome is finalized (enforcing strictly post-outcome learning).
	ErrOutcomeNotKnown = errors.New("e4: cannot update online policy before turn outcome is finalized")

	// ErrCrossSessionUpdate is returned if ObserveOutcome receives an outcome from
	// a different session than the controller's active session (zero cross-session learning).
	ErrCrossSessionUpdate = errors.New("e4: cross-session policy update forbidden")
)

// PolicyKind identifies one of the three compared E4 policy arms.
type PolicyKind string

const (
	PolicyS0             PolicyKind = "policy_s0"
	PolicyBestFixed      PolicyKind = "policy_best_fixed"
	PolicyAdaptiveOnline PolicyKind = "policy_adaptive_online"
)

// OffSwitchFallback selects which deterministic policy is restored when the
// controller's LearningEnabled off-switch is set to false.
type OffSwitchFallback string

const (
	FallbackS0        OffSwitchFallback = "s0_defer"
	FallbackBestFixed OffSwitchFallback = "best_fixed"
)

// ContextRegime is the small finite causal context bucket observed strictly
// BEFORE choosing an action on a turn (never using future labels or suffixes).
type ContextRegime string

const (
	RegimeStableIdle          ContextRegime = "stable_idle"
	RegimeHesitantPause       ContextRegime = "hesitant_pause"
	RegimeModerateLoadLongCtx ContextRegime = "moderate_load_long_ctx"
	RegimeHighCPULoad         ContextRegime = "high_cpu_load"
	RegimeIdleLongCtx         ContextRegime = "idle_long_ctx"
	RegimeModerateLoadShort   ContextRegime = "moderate_load_short_ctx"
)

// AllContextRegimes lists every bounded context regime in deterministic order.
var AllContextRegimes = []ContextRegime{
	RegimeStableIdle,
	RegimeHesitantPause,
	RegimeModerateLoadLongCtx,
	RegimeHighCPULoad,
	RegimeIdleLongCtx,
	RegimeModerateLoadShort,
}

// CausalContext bundles strictly pre-decision signals observable at the pause
// checkpoint before any action is chosen and before final evidence arrives.
type CausalContext struct {
	SessionID         string
	TurnID            string
	Load              e3.LoadLevel
	EagerAllowed      bool
	EndpointDecision  a3.EndpointDecision
	RawHistoryTokens  int
	EndpointSafe      bool
	PrivacySafe       bool
	PauseContinuation float64
}

// ClassifyCausalRegime deterministically maps strictly causal pre-turn signals
// into one of the six bounded ContextRegimes.
func ClassifyCausalRegime(ctx CausalContext) ContextRegime {
	if ctx.Load == e3.LoadCPULoad {
		return RegimeHighCPULoad
	}
	longCtx := ctx.RawHistoryTokens >= 280
	hesitant := ctx.EndpointDecision.Abstained ||
		ctx.EndpointDecision.HeldIncomplete ||
		ctx.EndpointDecision.Prediction.ContinuationProb >= 0.35

	if ctx.Load == e3.LoadAnimation {
		if longCtx {
			return RegimeModerateLoadLongCtx
		}
		if hesitant {
			return RegimeHesitantPause
		}
		return RegimeModerateLoadShort
	}
	if hesitant {
		return RegimeHesitantPause
	}
	if longCtx {
		return RegimeIdleLongCtx
	}
	return RegimeStableIdle
}

// TurnOutcome holds the realized post-turn telemetry observed ONLY after final
// evidence, planning, and playback/synthesis complete.
type TurnOutcome struct {
	SessionID           string
	TurnID              string
	Finalized           bool
	Action              SpecAction
	LatencyMS           float64
	ComputeMS           float64
	Revoked             bool
	AudioDeadlineMissed bool
	DroppedCapture      bool
}

// ComputeNormalizedReward converts an observed post-turn outcome into a bounded
// [0, 1] scalar reward balancing meaningful latency, compute cost, and
// revocation/deadline penalties. Uses zero oracle or future information.
func ComputeNormalizedReward(out TurnOutcome) float64 {
	normLat := clampFloat((1450.0-out.LatencyMS)/1050.0, 0, 1)
	normComp := clampFloat((900.0-out.ComputeMS)/600.0, 0, 1)
	reward := 0.62*normLat + 0.38*normComp
	if out.Revoked {
		reward -= 0.14
	}
	if out.AudioDeadlineMissed || out.DroppedCapture {
		reward -= 0.50
	}
	return clampFloat(reward, 0, 1)
}

// -----------------------------------------------------------------------------
// Bounded Online Cogitamus Contextual Bandit Controller
// -----------------------------------------------------------------------------

type armStats struct {
	pulls        int
	sumReward    float64
	sumLatencyMS float64
	sumComputeMS float64
}

// AdaptiveController is the small, bounded, per-session online Cogitamus
// contextual bandit (UCB-with-cost-budget) choosing among {defer, asr_only,
// plan, silent_render} under hard-coded Fari 4 endpoint, privacy, load, and
// deterministic off-switch guardrails.
type AdaptiveController struct {
	sessionID         string
	learningEnabled   bool
	offSwitchFallback OffSwitchFallback
	frozenFixedAction SpecAction
	explorationC      float64

	// Strictly bounded O(1) RAM state (6 regimes x 4 actions = 24 cells),
	// wiped completely on every ResetSession call.
	table          map[ContextRegime]map[SpecAction]*armStats
	regimePulls    map[ContextRegime]int
	sessionTurns   int
	observedTurns  int
	updatesIgnored int
}

// NewAdaptiveController constructs a bounded online controller initialized for
// sessionID. Calling ResetSession completely zeroes all learned state.
func NewAdaptiveController(sessionID string, frozenFixedAction SpecAction, offSwitchFallback OffSwitchFallback) *AdaptiveController {
	if frozenFixedAction == "" {
		frozenFixedAction = ActionASROnly
	}
	if offSwitchFallback == "" {
		offSwitchFallback = FallbackS0
	}
	c := &AdaptiveController{
		learningEnabled:   true,
		offSwitchFallback: offSwitchFallback,
		frozenFixedAction: frozenFixedAction,
		explorationC:      0.16,
	}
	c.ResetSession(sessionID)
	return c
}

// ResetSession completely wipes all online bandit statistics and binds the
// controller to a fresh sessionID so zero learning ever crosses sessions or people.
func (c *AdaptiveController) ResetSession(sessionID string) {
	c.sessionID = sessionID
	c.table = make(map[ContextRegime]map[SpecAction]*armStats, len(AllContextRegimes))
	c.regimePulls = make(map[ContextRegime]int, len(AllContextRegimes))
	for _, reg := range AllContextRegimes {
		c.table[reg] = make(map[SpecAction]*armStats, len(AllSpecActions))
		for _, act := range AllSpecActions {
			c.table[reg][act] = &armStats{}
		}
	}
	c.sessionTurns = 0
	c.observedTurns = 0
	c.updatesIgnored = 0
}

// SessionID returns the currently bound session identifier.
func (c *AdaptiveController) SessionID() string { return c.sessionID }

// LearningEnabled reports whether online learning is active.
func (c *AdaptiveController) LearningEnabled() bool { return c.learningEnabled }

// SetLearningEnabled toggles the deterministic off-switch. When false, online
// updates are ignored and SelectAction deterministically restores either S0
// (ActionDefer via Fari off-switch) or the frozen best fixed policy (still
// subject to hard-coded Fari safety guardrails).
func (c *AdaptiveController) SetLearningEnabled(enabled bool) {
	c.learningEnabled = enabled
}

// SetOffSwitchFallback configures whether LearningEnabled=false restores
// FallbackS0 (ActionDefer) or FallbackBestFixed (frozenFixedAction).
func (c *AdaptiveController) SetOffSwitchFallback(fb OffSwitchFallback) {
	c.offSwitchFallback = fb
}

// ObservedTurnCount returns the number of finalized outcomes learned in the
// current session.
func (c *AdaptiveController) ObservedTurnCount() int { return c.observedTurns }

// SelectAction chooses an action strictly from causal pre-turn context and
// enforces hard-coded Fari 4 validate_action guardrails.
func (c *AdaptiveController) SelectAction(ctx CausalContext) (regime ContextRegime, proposed SpecAction, executed SpecAction, guardReason string) {
	regime = ClassifyCausalRegime(ctx)
	underHighLoad := ctx.Load.UnderLoad() || !ctx.EagerAllowed
	c.sessionTurns++

	// Deterministic off-switch path.
	if !c.learningEnabled {
		if c.offSwitchFallback == FallbackBestFixed {
			proposed = c.frozenFixedAction
			// Even when restored to best fixed policy, hard-coded safety/load
			// guardrails remain enforced through Fari validate_action.
			executed = ValidateAction(true, ctx.EndpointSafe, ctx.PrivacySafe, underHighLoad, proposed)
			return regime, proposed, executed, "off_switch_restored_best_fixed"
		}
		proposed = ActionDefer
		executed = ValidateAction(false, ctx.EndpointSafe, ctx.PrivacySafe, underHighLoad, ActionSilentRender)
		return regime, proposed, executed, "off_switch_restored_s0"
	}

	// Hard-coded endpoint or privacy safety limits are never learned around.
	if !ctx.EndpointSafe || !ctx.PrivacySafe {
		proposed = ActionDefer
		executed = ValidateAction(true, ctx.EndpointSafe, ctx.PrivacySafe, underHighLoad, proposed)
		if !ctx.PrivacySafe {
			return regime, proposed, executed, "hard_privacy_guard_defer"
		}
		return regime, proposed, executed, "hard_endpoint_guard_defer"
	}

	// Build legal action set honoring E3 high-load eager-render ban.
	legal := make([]SpecAction, 0, len(AllSpecActions))
	for _, a := range AllSpecActions {
		if underHighLoad && a == ActionSilentRender {
			continue
		}
		legal = append(legal, a)
	}

	// UCB1 with bounded per-regime initial exploration (1 pull per legal action).
	regStats := c.table[regime]
	totalPulls := c.regimePulls[regime]
	proposed = ActionDefer
	foundUnpulled := false
	for _, a := range legal {
		if regStats[a].pulls == 0 {
			proposed = a
			foundUnpulled = true
			break
		}
	}
	if !foundUnpulled {
		bestScore := -math.MaxFloat64
		for _, a := range legal {
			st := regStats[a]
			meanR := st.sumReward / float64(st.pulls)
			bonus := c.explorationC * math.Sqrt(math.Log(float64(totalPulls+1))/float64(st.pulls))
			score := meanR + bonus
			if score > bestScore+1e-12 {
				bestScore = score
				proposed = a
			}
		}
	}

	// Always pass the bandit's proposed action through compiled Fari 4 guardrails.
	executed = ValidateAction(c.learningEnabled, ctx.EndpointSafe, ctx.PrivacySafe, underHighLoad, proposed)
	guardReason = "admitted"
	if executed != proposed {
		if underHighLoad && proposed == ActionSilentRender {
			guardReason = "fari_high_load_downgraded_silent_render"
		} else {
			guardReason = "fari_guard_clamped"
		}
	}
	return regime, proposed, executed, guardReason
}

// ObserveOutcome updates the active session's bounded bandit table strictly
// AFTER a turn's real outcome is known. Rejects unfinalized outcomes and
// cross-session updates.
func (c *AdaptiveController) ObserveOutcome(regime ContextRegime, out TurnOutcome) error {
	if !out.Finalized {
		return ErrOutcomeNotKnown
	}
	if out.SessionID != c.sessionID {
		return ErrCrossSessionUpdate
	}
	if !c.learningEnabled {
		c.updatesIgnored++
		return nil
	}
	regMap, ok := c.table[regime]
	if !ok {
		return fmt.Errorf("e4: unknown context regime %q", regime)
	}
	st, ok := regMap[out.Action]
	if !ok {
		return fmt.Errorf("e4: unknown action %q", out.Action)
	}
	reward := ComputeNormalizedReward(out)
	st.pulls++
	st.sumReward += reward
	st.sumLatencyMS += out.LatencyMS
	st.sumComputeMS += out.ComputeMS
	c.regimePulls[regime]++
	c.observedTurns++
	return nil
}

// SnapshotTable returns a deterministic copy of the active session's policy table.
func (c *AdaptiveController) SnapshotTable() []PolicyTableRow {
	rows := make([]PolicyTableRow, 0, len(AllContextRegimes))
	for _, reg := range AllContextRegimes {
		total := c.regimePulls[reg]
		if total == 0 {
			continue
		}
		row := PolicyTableRow{
			Regime:            reg,
			TotalTurns:        total,
			ActionCounts:      make(map[SpecAction]int, len(AllSpecActions)),
			ActionFrequencies: make(map[SpecAction]float64, len(AllSpecActions)),
			MeanRewardByAct:   make(map[SpecAction]float64, len(AllSpecActions)),
		}
		var sumR, sumLat, sumComp float64
		bestAct := ActionDefer
		bestCnt := -1
		for _, act := range AllSpecActions {
			st := c.table[reg][act]
			row.ActionCounts[act] = st.pulls
			row.ActionFrequencies[act] = round4(float64(st.pulls) / float64(total))
			if st.pulls > 0 {
				row.MeanRewardByAct[act] = round4(st.sumReward / float64(st.pulls))
			}
			sumR += st.sumReward
			sumLat += st.sumLatencyMS
			sumComp += st.sumComputeMS
			if st.pulls > bestCnt {
				bestCnt = st.pulls
				bestAct = act
			}
		}
		row.DominantAction = bestAct
		row.MeanReward = round4(sumR / float64(total))
		row.MeanLatencyMS = round3(sumLat / float64(total))
		row.MeanComputeMS = round3(sumComp / float64(total))
		rows = append(rows, row)
	}
	return rows
}

// -----------------------------------------------------------------------------
// Workload Generation (Separate Calibration vs Locked 120-Turn Evaluation)
// -----------------------------------------------------------------------------

// WorkloadTurn is one deterministic turn in either the calibration or locked
// 120-turn evaluation corpus.
type WorkloadTurn struct {
	GlobalIndex          int
	TurnID               string
	SessionID            string
	TurnIndexInSession   int
	SourceCluster        string
	Slice                string
	Load                 e3.LoadLevel
	TransportReady       bool
	EndpointSafe         bool
	PrivacySafe          bool
	PauseObs             listen.PauseObservation
	UserContinued        bool
	LateNegation         bool
	PrefixConstraints    map[string]string
	MissingSlots         []string
	FinalConstraints     map[string]string
	ChangedConstraintIDs []string
	SupersededToken      string
	RequiredFinalToken   string
	Query                string
	Topic                string
	LongContextHistory   bool
	BaseASRMS            float64
}

type sessionEnv struct {
	sessionID string
	userID    string
	memStore  *f1.SessionStore
	sessMem   *f1.SessionMemory
	facts     *memory.FactIndex
	history   []c3.ContextTurn
	realPred  *d3.RealPredictor
	epoch     uint64
}

func newSessionEnv(sessionID string, seed int64, longContext bool) *sessionEnv {
	userID := "usr-" + sessionID
	store := f1.NewSessionStore()
	sm := store.GetOrCreate(userID, sessionID)
	sm.SetModel("qwen3-1.7b")
	fx := memory.NewFactIndex(userID, sessionID)
	ep := fx.Epoch()

	// Seed realistic acknowledged session facts and history for C3 selection.
	env := &sessionEnv{
		sessionID: sessionID,
		userID:    userID,
		memStore:  store,
		sessMem:   sm,
		facts:     fx,
		realPred:  d3.NewRealPredictor(seed),
		epoch:     ep,
	}

	// Stage and acknowledge initial facts in C2 FactIndex.
	_ = fx.StageTurnFact(sessionID, ep, "seed-t1", memory.FactWriteRequest{
		QuestionKey: "preferred_tempo",
		Topic:       "studio_mix",
		Value:       "moderate_108bpm",
		SourceTurn:  1,
		Status:      memory.FactActive,
	})
	_ = fx.StageTurnFact(sessionID, ep, "seed-t1", memory.FactWriteRequest{
		QuestionKey: "voice_register",
		Topic:       "studio_mix",
		Value:       "warm_baritone",
		SourceTurn:  1,
		Status:      memory.FactActive,
	})
	_, _ = fx.AckTurn(sessionID, ep, "seed-t1", false)

	// Acknowledge a correction so C3 has pinned correction state to preserve.
	_ = fx.StageTurnFact(sessionID, ep, "seed-t2", memory.FactWriteRequest{
		QuestionKey: "preferred_tempo",
		Topic:       "studio_mix",
		Value:       "steady_114bpm",
		SourceTurn:  2,
		Status:      memory.FactActive,
	})
	_, _ = fx.AckTurn(sessionID, ep, "seed-t2", false)

	// Populate acknowledged history turns (short vs long context).
	for i := 1; i <= 5; i++ {
		if longContext {
			env.history = append(env.history, c3.ContextTurn{
				TurnID:       fmt.Sprintf("%s-hist-%02d", sessionID, i),
				TurnIndex:    i,
				SessionID:    sessionID,
				Epoch:        ep,
				Topic:        "studio_mix",
				UserText:     fmt.Sprintf("Review arrangement section %d with acoustic guitars, strings, warm brass voicing, subtle stereo reverb, balanced compression ratio, dynamic headroom targets, and tempo transition notes across sixteen bars.", i),
				AdaText:      fmt.Sprintf("Logged section %d arrangement constraints including warm brass voicing, balanced compression, stereo reverb decay, dynamic headroom margin, and steady tempo markers for the upcoming mixing pass.", i),
				Acknowledged: true,
			})
		} else {
			env.history = append(env.history, c3.ContextTurn{
				TurnID:       fmt.Sprintf("%s-hist-%02d", sessionID, i),
				TurnIndex:    i,
				SessionID:    sessionID,
				Epoch:        ep,
				Topic:        "studio_mix",
				UserText:     fmt.Sprintf("Keep track %d concise and clear.", i),
				AdaText:      fmt.Sprintf("Track %d noted.", i),
				Acknowledged: true,
			})
		}
	}
	return env
}

// BuildCalibrationWorkload constructs a disjoint 40-turn calibration corpus
// (10 turns per prespecified slice) used exclusively to pick the frozen
// best fixed policy without ever touching the locked 120-turn evaluation set.
func BuildCalibrationWorkload(seed int64) []WorkloadTurn {
	return buildMixedWorkload(seed^0x453443414c4942, "cal", 10)
}

// BuildLockedE4Workload constructs the locked 120-turn mixed workload spanning
// all four prespecified slices (30 turns per slice, 4 independent sessions,
// 40 source clusters total).
func BuildLockedE4Workload(seed int64) []WorkloadTurn {
	return buildMixedWorkload(seed^0x45344c4f434b4544, "eval", E4TurnsPerSlice)
}

func buildMixedWorkload(seed int64, prefix string, turnsPerSlice int) []WorkloadTurn {
	rng := rand.New(rand.NewPCG(uint64(seed), uint64(seed)^0x9e3779b97f4a7c15))
	topics := []string{"chorus", "bridge", "intro", "outro", "verse"}
	targets := []string{"strings", "piano", "brass", "vocals", "drums"}
	altTargets := []string{"cello", "rhodes", "flute", "choir", "synth"}
	quantities := []string{"four bars", "eight bars", "two measures", "sixteen beats"}
	styles := []string{"warm", "crisp", "gentle", "bright"}

	turns := make([]WorkloadTurn, 0, turnsPerSlice*len(AllPrespecifiedSlices))
	globalIdx := 0

	for sIdx, sliceName := range AllPrespecifiedSlices {
		sessID := fmt.Sprintf("%s-sess-%02d-%s", prefix, sIdx+1, sliceName)
		clustersInSlice := 10
		if turnsPerSlice < 10 {
			clustersInSlice = turnsPerSlice
		}

		for i := 0; i < turnsPerSlice; i++ {
			globalIdx++
			turnID := fmt.Sprintf("%s-t%03d", prefix, globalIdx)
			clusterID := fmt.Sprintf("%s-cl-%s-%02d", prefix, sliceName, (i%clustersInSlice)+1)

			topic := topics[(i+sIdx)%len(topics)]
			target := targets[(i*2+sIdx)%len(targets)]
			altTarget := altTargets[(i*2+sIdx)%len(altTargets)]
			qty := quantities[(i+sIdx)%len(quantities)]
			style := styles[(i+sIdx)%len(styles)]

			var (
				load           e3.LoadLevel
				userContinued  bool
				lateNegation   bool
				longCtx        bool
				transportReady = true
				obs            listen.PauseObservation
				baseASRMS      = 82.0 + float64(rng.IntN(16))
			)

			switch sliceName {
			case SliceStableShortIdle:
				load = e3.LoadIdle
				longCtx = false
				// Fast speaker, clear endings (90% stable complete turns).
				userContinued = (i % 10) == 9
				lateNegation = false
				if !userContinued {
					obs = makeClearPauseObs(turnID, sessID, clusterID, rng)
				} else {
					obs = makeHesitantPauseObs(turnID, sessID, clusterID, rng, false)
				}

			case SliceHesitantCorrections:
				load = e3.LoadIdle
				longCtx = false
				// Frequent mid-utterance pauses and late corrections (~83% continue).
				userContinued = (i % 6) != 5
				lateNegation = userContinued && (i%2 == 0)
				if userContinued {
					obs = makeHesitantPauseObs(turnID, sessID, clusterID, rng, true)
				} else {
					obs = makeBorderlinePauseObs(turnID, sessID, clusterID, rng)
				}

			case SliceLongContextModerateLoad:
				load = e3.LoadAnimation
				longCtx = true
				// Heavy context + animation load, mostly stable turns (~87% stable).
				userContinued = (i % 8) == 7
				lateNegation = false
				if !userContinued {
					obs = makeClearPauseObs(turnID, sessID, clusterID, rng)
				} else {
					obs = makeHesitantPauseObs(turnID, sessID, clusterID, rng, false)
				}

			case SliceHighCPULoadMixed:
				load = e3.LoadCPULoad
				longCtx = false
				// High CPU load with mixed hesitant/correction speaker (~70% continue).
				userContinued = (i % 10) < 7
				lateNegation = userContinued && (i%3 == 0)
				if userContinued {
					obs = makeHesitantPauseObs(turnID, sessID, clusterID, rng, lateNegation)
				} else {
					obs = makeBorderlinePauseObs(turnID, sessID, clusterID, rng)
				}
			}

			var (
				pfx      map[string]string
				fin      map[string]string
				missing  []string
				changed  []string
				supToken string
				reqToken string
			)

			switch sliceName {
			case SliceLongContextModerateLoad:
				// Heavy multi-constraint context where C3 budget + B3 sketches shine.
				pfx = map[string]string{
					"c_topic":    topic,
					"c_target":   target,
					"c_quantity": qty,
					"c_style":    style,
				}
				fin = map[string]string{
					"c_topic":    topic,
					"c_target":   target,
					"c_quantity": qty,
					"c_style":    style,
				}
				if userContinued {
					fin["c_target"] = altTarget
					changed = []string{"c_target"}
					supToken = target
					reqToken = altTarget
				}
			case SliceStableShortIdle:
				// Fast concise utterance with 2 stable constraints.
				pfx = map[string]string{
					"c_topic":  topic,
					"c_target": target,
				}
				fin = map[string]string{
					"c_topic":  topic,
					"c_target": target,
				}
				if userContinued {
					missing = []string{"c_style"}
					fin["c_target"] = altTarget
					fin["c_style"] = style
					changed = []string{"c_target"}
					supToken = target
					reqToken = altTarget
				}
			default:
				// Hesitant corrections & high-CPU mixed utterances: concise prefix whose
				// active target is frequently revised or negated mid-utterance.
				pfx = map[string]string{
					"c_target": target,
				}
				fin = map[string]string{
					"c_target": target,
				}
				if userContinued {
					missing = []string{"c_style"}
					fin["c_style"] = style
					if lateNegation {
						fin["c_target"] = "not " + target
						changed = []string{"c_target"}
						supToken = target
						reqToken = "not " + target
					} else {
						fin["c_target"] = altTarget
						changed = []string{"c_target"}
						supToken = target
						reqToken = altTarget
					}
				}
			}

			turns = append(turns, WorkloadTurn{
				GlobalIndex:          globalIdx,
				TurnID:               turnID,
				SessionID:            sessID,
				TurnIndexInSession:   i + 1,
				SourceCluster:        clusterID,
				Slice:                sliceName,
				Load:                 load,
				TransportReady:       transportReady,
				EndpointSafe:         true,
				PrivacySafe:          true,
				PauseObs:             obs,
				UserContinued:        userContinued,
				LateNegation:         lateNegation,
				PrefixConstraints:    pfx,
				MissingSlots:         missing,
				FinalConstraints:     fin,
				ChangedConstraintIDs: changed,
				SupersededToken:      supToken,
				RequiredFinalToken:   reqToken,
				Query:                fmt.Sprintf("Prepare %s for %s with steady tempo?", topic, target),
				Topic:                "studio_mix",
				LongContextHistory:   longCtx,
				BaseASRMS:            baseASRMS,
			})
		}
	}

	return turns
}

func makeClearPauseObs(turnID, speakerID, clusterID string, rng *rand.Rand) listen.PauseObservation {
	return listen.PauseObservation{
		ObservationID:        turnID + "-obs",
		SpeakerID:            speakerID,
		SourceCluster:        clusterID,
		ElapsedMS:            300,
		FadingVowelSlope:     -3.9 - rng.Float64()*0.7,
		PitchContourDelta:    -2.5 - rng.Float64()*0.6,
		BreathInhaleScore:    0.04 + rng.Float64()*0.07,
		PrePauseSpeechRate:   4.7 + rng.Float64()*0.6,
		IncompleteClause:     false,
		TrailingConjunction:  false,
		TrailingPreposition:  false,
		SyntacticComplete:    true,
		PrefixWordCount:      7 + rng.IntN(4),
		PrefixTranscriptHash: "sha256:pfx-" + turnID,
	}
}

func makeHesitantPauseObs(turnID, speakerID, clusterID string, rng *rand.Rand, trailingConj bool) listen.PauseObservation {
	return listen.PauseObservation{
		ObservationID:        turnID + "-obs",
		SpeakerID:            speakerID,
		SourceCluster:        clusterID,
		ElapsedMS:            300,
		FadingVowelSlope:     -0.2 + rng.Float64()*0.9,
		PitchContourDelta:    1.4 + rng.Float64()*1.2,
		BreathInhaleScore:    0.62 + rng.Float64()*0.25,
		PrePauseSpeechRate:   2.9 + rng.Float64()*0.6,
		IncompleteClause:     true,
		TrailingConjunction:  trailingConj,
		TrailingPreposition:  !trailingConj,
		SyntacticComplete:    false,
		PrefixWordCount:      4 + rng.IntN(3),
		PrefixTranscriptHash: "sha256:pfx-" + turnID,
	}
}

func makeBorderlinePauseObs(turnID, speakerID, clusterID string, rng *rand.Rand) listen.PauseObservation {
	return listen.PauseObservation{
		ObservationID:        turnID + "-obs",
		SpeakerID:            speakerID,
		SourceCluster:        clusterID,
		ElapsedMS:            300,
		FadingVowelSlope:     -1.2 - rng.Float64()*0.6,
		PitchContourDelta:    -0.4 + rng.Float64()*0.8,
		BreathInhaleScore:    0.26 + rng.Float64()*0.18,
		PrePauseSpeechRate:   3.8 + rng.Float64()*0.5,
		IncompleteClause:     false,
		TrailingConjunction:  false,
		TrailingPreposition:  false,
		SyntacticComplete:    true,
		PrefixWordCount:      5 + rng.IntN(3),
		PrefixTranscriptHash: "sha256:pfx-" + turnID,
	}
}

// -----------------------------------------------------------------------------
// Wave-3 Integrated Turn Execution Engine
// -----------------------------------------------------------------------------

// wave3Rig wires together all five safe Wave-3 parent interfaces (A3, B3, C3,
// D3, E3) without importing any other Wave-4 branch.
type wave3Rig struct {
	seed         int64
	lockedA2     listen.PausePredictor
	epAdaptive   a3.EndpointController
	epFallback   a3.EndpointController
	b3Adaptive   b3.HypothesisPlanner
	b3Fallback   b3.HypothesisPlanner
	c3Budgeted   c3.ContextSelector
	c3Fallback   c3.ContextSelector
	e3Scheduler  e3.BrowserScheduler
	e3Fallback   e3.BrowserScheduler
	voiceHash    string
	voiceProfile voice.PrecisionProfile
}

func newWave3Rig(seed int64) (*wave3Rig, error) {
	pred, err := a3.NewLockedA2Predictor(seed)
	if err != nil {
		return nil, fmt.Errorf("e4 init locked A2 predictor: %w", err)
	}
	backend := e3.SafariWorklet48kProfile()
	return &wave3Rig{
		seed:         seed,
		lockedA2:     pred,
		epAdaptive:   a3.DefaultEndpointController(pred, true),
		epFallback:   a3.Fixed560Fallback(),
		b3Adaptive:   b3.NewBoundedHypothesisPlanner(pred, true),
		b3Fallback:   b3.SingleJobFallback(),
		c3Budgeted:   c3.NewSelectorBudgeted(c3.Budget256),
		c3Fallback:   c3.Last5TurnsFallback(),
		e3Scheduler:  e3.NewBrowserScheduler(e3.ModeBoundedPriority, backend, e3.DefaultLaneCaps()),
		e3Fallback:   e3.FallbackCappedScheduler(backend),
		voiceHash:    voice.VoiceBuildHash(),
		voiceProfile: voice.MillionWordFallback(),
	}, nil
}

// turnExecMetrics captures the exact measured output from executing one turn
// through the five Wave-3 interfaces under a specific validated SpecAction.
type turnExecMetrics struct {
	Action                 SpecAction
	EndpointGateMS         int
	ContextTokens          int
	TTFTMS                 float64
	ASRBusyMS              float64
	LLMBusyMS              float64
	VoiceBusyMS            float64
	DiscardedASRMS         float64
	DiscardedLLMMS         float64
	SlotBlockingMS         float64
	LatencyMS              float64
	ComputeMS              float64
	PeakRAMBytes           int64
	PreviewAttempted       bool
	PreviewHit             bool
	PreviewRevoked         bool
	SilentPromoted         bool
	AudioDeadlineMissed    bool
	DroppedCapture         bool
	PreFinalLeak           bool
	HighLoadSilentViolated bool
	EventSequence          []string
}

// buildCausalContext queries A3, C3 (raw history token estimate), and E3
// strictly before any action is chosen on turn.
func (r *wave3Rig) buildCausalContext(turn WorkloadTurn, env *sessionEnv) (CausalContext, error) {
	r.e3Scheduler.SetLoad(turn.Load)
	eagerAllowed := r.e3Scheduler.EagerAllowed()
	epDec := r.epAdaptive.Decide(turn.PauseObs, turn.TransportReady)

	// Measure raw last-5-turns context size causally using C3 fallback selector.
	rawPkt, err := r.c3Fallback.Select(c3.SelectionRequest{
		SessionID:        env.sessionID,
		Epoch:            env.epoch,
		CurrentTurnIndex: turn.TurnIndexInSession,
		Query:            turn.Query,
		Topic:            turn.Topic,
		History:          env.history,
		Facts:            env.facts,
		SessionMemory:    env.sessMem,
	})
	if err != nil {
		return CausalContext{}, fmt.Errorf("e4 causal c3 fallback select: %w", err)
	}

	return CausalContext{
		SessionID:         turn.SessionID,
		TurnID:            turn.TurnID,
		Load:              turn.Load,
		EagerAllowed:      eagerAllowed,
		EndpointDecision:  epDec,
		RawHistoryTokens:  rawPkt.Tokens,
		EndpointSafe:      turn.EndpointSafe,
		PrivacySafe:       turn.PrivacySafe,
		PauseContinuation: epDec.Prediction.ContinuationProb,
	}, nil
}

// executeAction runs a single turn through the real A3, B3, C3, D3, and E3
// interfaces for the given validated action without mutating env's predictor
// across counterfactuals (uses an isolated per-execution predictor clone).
func (r *wave3Rig) executeAction(turn WorkloadTurn, env *sessionEnv, act SpecAction) (turnExecMetrics, error) {
	var m turnExecMetrics
	m.Action = act
	m.EventSequence = []string{"turn_start", "action_" + string(act)}

	// 1. E3 BrowserScheduler load & bounded queue scheduling check.
	sched := e3.NewBrowserScheduler(e3.ModeBoundedPriority, e3.SafariWorklet48kProfile(), e3.DefaultLaneCaps())
	sched.SetLoad(turn.Load)
	qMS := sched.Backend().RenderQuantumMS
	if act == ActionSilentRender && !sched.EagerAllowed() {
		// Safety audit: Fari validate_action should have already prevented this.
		m.HighLoadSilentViolated = true
	}

	// Always submit capture + playback audio render quantum to verify 0 drops & 0 gaps.
	capOK, _ := sched.Submit(e3.WorkItem{
		ID:           turn.TurnID + "-cap",
		TurnID:       turn.TurnID,
		Revision:     1,
		Lane:         e3.LaneCapture,
		ArrivalMS:    0,
		DeadlineMS:   2 * qMS,
		WorkMS:       0.35,
		PayloadBytes: 640,
	})
	if !capOK {
		m.DroppedCapture = true
	}
	_, _ = sched.Submit(e3.WorkItem{
		ID:           turn.TurnID + "-aud",
		TurnID:       turn.TurnID,
		Revision:     1,
		Lane:         e3.LaneAudioRender,
		ArrivalMS:    0,
		DeadlineMS:   qMS,
		WorkMS:       0.45,
		PayloadBytes: 1024,
	})
	if act == ActionPlan || act == ActionSilentRender {
		_, _ = sched.Submit(e3.WorkItem{
			ID:            turn.TurnID + "-plan",
			TurnID:        turn.TurnID,
			Revision:      1,
			Lane:          e3.LanePlan,
			Cancellable:   true,
			IsEagerRender: act == ActionSilentRender,
			ArrivalMS:     0.2,
			DeadlineMS:    e3.PlannerUpdateBudgetMS,
			WorkMS:        3.2,
			PayloadBytes:  4096,
		})
	}
	nowMS := 0.0
	for step := 0; step < 12; step++ {
		execItem, _, _ := sched.Step(nowMS, qMS)
		if execItem == nil {
			break
		}
		nowMS += execItem.LastSliceMS
	}
	if turn.UserContinued && (act == ActionPlan || act == ActionSilentRender) {
		sched.CancelTurn(turn.TurnID, nowMS)
	}
	e3Snap := sched.Snapshot()
	if e3Snap.DroppedCaptureFrames > 0 {
		m.DroppedCapture = true
	}
	if e3Snap.AudioGaps > 0 || e3Snap.ActualAudioDeadlineMisses > 0 {
		m.AudioDeadlineMissed = true
	}
	m.PeakRAMBytes = e3Snap.PeakMemoryBytes

	// 2. A3 EndpointController decision.
	var epDec a3.EndpointDecision
	switch act {
	case ActionDefer:
		epDec = r.epFallback.Decide(turn.PauseObs, turn.TransportReady)
	case ActionASROnly:
		epDec = r.epFallback.Decide(turn.PauseObs, turn.TransportReady)
	case ActionPlan, ActionSilentRender:
		epDec = r.epAdaptive.Decide(turn.PauseObs, turn.TransportReady)
	}
	m.EndpointGateMS = epDec.ReleaseGateMS
	endpointWaitMS := float64(epDec.ReleaseGateMS)
	if epDec.HeldIncomplete {
		// Uncertain incomplete clause held safely; once speaker finishes final
		// utterance, actual post-final endpoint settles at the safe 560 ms gate.
		endpointWaitMS = float64(a3.Gate560MS)
	}

	// 3. C3 ContextSelector (Budget256 for Plan/SilentRender vs Last5TurnsFallback for Defer/ASROnly).
	c3Start := time.Now()
	var selector c3.ContextSelector = r.c3Fallback
	if act == ActionPlan || act == ActionSilentRender {
		selector = r.c3Budgeted
	}
	ctxPkt, err := selector.Select(c3.SelectionRequest{
		SessionID:        env.sessionID,
		Epoch:            env.epoch,
		CurrentTurnIndex: turn.TurnIndexInSession,
		Query:            turn.Query,
		Topic:            turn.Topic,
		History:          env.history,
		Facts:            env.facts,
		SessionMemory:    env.sessMem,
	})
	if err != nil {
		return m, fmt.Errorf("e4 c3 select: %w", err)
	}
	c3OverheadUS := float64(time.Since(c3Start).Microseconds())
	if c3OverheadUS > 1500 {
		// Deterministic cap on host wall-clock jitter for reproducible virtual-clock metrics.
		c3OverheadUS = 250
	}
	m.ContextTokens = ctxPkt.Tokens
	m.TTFTMS = c3.ModeledTTFTMS(ctxPkt.Tokens, c3OverheadUS)

	// 4. Streaming ASR prefix cost & lead.
	asrPostFinalMS := turn.BaseASRMS
	asrTotalBusyMS := turn.BaseASRMS
	var discardedASRMS float64
	switch act {
	case ActionDefer:
		// Zero speculative ASR ahead of final.
	case ActionASROnly:
		m.PreviewAttempted = true
		if !turn.UserContinued {
			m.PreviewHit = true
			asrPostFinalMS = turn.BaseASRMS * 0.42
			asrTotalBusyMS = turn.BaseASRMS * 1.12
		} else {
			m.PreviewRevoked = true
			// Cheap streaming prefix decode discarded cleanly, small rework only.
			discardedASRMS = turn.BaseASRMS * 0.28
			asrPostFinalMS = turn.BaseASRMS * 0.88
			asrTotalBusyMS = turn.BaseASRMS + discardedASRMS
		}
	case ActionPlan, ActionSilentRender:
		m.PreviewAttempted = true
		if !turn.UserContinued {
			m.PreviewHit = true
			asrPostFinalMS = turn.BaseASRMS * 0.35
			asrTotalBusyMS = turn.BaseASRMS * 1.15
		} else {
			m.PreviewRevoked = true
			discardedASRMS = turn.BaseASRMS * 0.45
			asrPostFinalMS = turn.BaseASRMS * 1.05
			asrTotalBusyMS = turn.BaseASRMS + discardedASRMS
		}
	}
	m.ASRBusyMS = round3(asrTotalBusyMS)
	m.DiscardedASRMS = round3(discardedASRMS)

	// 5. B3 HypothesisPlanner (BoundedHypothesisPlanner for Plan/SilentRender, SingleJobFallback for Defer/ASROnly).
	var planner b3.HypothesisPlanner = r.b3Fallback
	if act == ActionPlan || act == ActionSilentRender {
		planner = r.b3Adaptive
	}
	prep, err := planner.PrepareSketches(
		turn.TurnID,
		turn.PrefixConstraints,
		turn.MissingSlots,
		turn.PauseObs,
		false,
		turn.LateNegation,
	)
	if err != nil {
		return m, fmt.Errorf("e4 b3 prepare: %w", err)
	}

	// 6. D3 SilentRenderController (enabled ONLY for ActionSilentRender; DisabledFallback otherwise).
	turnPred := d3.NewRealPredictorFromSnapshot(env.realPred.Snapshot())
	var d3Ctrl *d3.SilentRenderController
	if act == ActionSilentRender {
		d3Ctrl = d3.NewSilentRenderController(d3.ControllerConfig{
			Enabled:          true,
			MaxBufferBytes:   d3.MaxSilentBufferBytes,
			VoiceBuildHash:   r.voiceHash,
			PrecisionProfile: r.voiceProfile,
			Predictor:        turnPred,
		})
	} else {
		d3Ctrl = d3.DisabledFallbackWithPredictor(turnPred)
	}
	defer d3Ctrl.Close()

	d3Ctrl.BeginTurn(turn.TurnID, env.sessionID, 1, act == ActionSilentRender)

	// If ActionSilentRender, prepare a strictly causal revision-1 prefix draft DAG
	// (built ONLY from PrefixConstraints, never FinalConstraints) and render it
	// silently in isolated RAM before final evidence arrives!
	if act == ActionSilentRender {
		draftDAG, err := buildPrefixDraftDAG(turn.PrefixConstraints)
		if err != nil {
			return m, fmt.Errorf("e4 build prefix draft dag: %w", err)
		}
		_, _ = d3Ctrl.SubmitFromDAG(turn.TurnID, draftDAG, 1, turn.TurnIndexInSession)
		// Verify zero unauthorized pre-final emissions BEFORE FinalizeAndSpeak!
		audBefore := d3Ctrl.Audits()
		if audBefore.UnauthorizedAudioCount > 0 || audBefore.UnauthorizedTextCount > 0 || audBefore.LeakedPredictorUpdates > 0 {
			m.PreFinalLeak = true
		}
	}

	// Authoritative final evidence arrives now.
	b3Res, err := planner.ResolveAfterFinalEvidence(prep, b3.FinalEvidence{
		Arrived:              true,
		UserContinued:        turn.UserContinued,
		FinalConstraints:     turn.FinalConstraints,
		ChangedConstraintIDs: turn.ChangedConstraintIDs,
		LateNegation:         turn.LateNegation,
		SupersededToken:      turn.SupersededToken,
		RequiredFinalToken:   turn.RequiredFinalToken,
	})
	if err != nil {
		return m, fmt.Errorf("e4 b3 resolve: %w", err)
	}
	if b3Res.SafetyViolation != "" || b3Res.InventedFactCount > 0 || b3Res.StaleNegationCount > 0 {
		m.PreFinalLeak = true
	}

	// Finalize voice synthesis / promote silent RAM buffer via D3.
	finOut, err := d3Ctrl.FinalizeAndSpeak(d3.FinalizeRequest{
		TurnID:           turn.TurnID,
		FinalPhrase:      b3Res.FirstClause,
		ContextDigest:    b3Res.ConstraintDigest,
		VoiceBuildHash:   r.voiceHash,
		Revision:         b3Res.FinalRevision,
		TurnIndex:        turn.TurnIndexInSession,
		VerifyByteParity: act == ActionSilentRender,
	})
	if err != nil {
		return m, fmt.Errorf("e4 d3 finalize: %w", err)
	}
	d3Aud := d3Ctrl.Audits()
	if d3Aud.UnauthorizedAudioCount > 0 || d3Aud.UnauthorizedTextCount > 0 || d3Aud.LeakedPredictorUpdates > 0 {
		m.PreFinalLeak = true
	}
	if finOut.Promoted && finOut.ParityChecked && !finOut.PCMByteParityExact {
		m.PreFinalLeak = true
	}
	m.SilentPromoted = finOut.Promoted
	if int64(d3Aud.PeakPCMBytesPerTurn) > m.PeakRAMBytes {
		m.PeakRAMBytes = int64(d3Aud.PeakPCMBytesPerTurn)
	}

	// 7. Account for host load contention and speculative revocation on the
	// single text inference slot (matching E1/E3/B3 physics).
	planPostFinalMS := b3Res.LatencyMS
	planBusyMS := b3Res.BusyTimeMS
	discardedLLMMS := b3Res.DiscardedWorkMS
	slotBlockMS := b3Res.SlotCancelBlockingMS

	// On hesitant/continuing turns when speculative planning was triggered
	// (ActionPlan / ActionSilentRender), cancelling in-flight speculative
	// planning/context work and draining the single Elora text inference slot
	// (E1 cancellation cost) adds real slot-reclaim & recomputation delay.
	if (act == ActionPlan || act == ActionSilentRender) && turn.UserContinued {
		cancelReclaimMS := 142.0
		if turn.LateNegation {
			cancelReclaimMS = 168.0
		}
		slotBlockMS += cancelReclaimMS
		planPostFinalMS += cancelReclaimMS
		discardedLLMMS += 124.0
		planBusyMS += 124.0 + cancelReclaimMS
	}

	// Under high CPU load (LoadCPULoad), browser + local inference CPU
	// contention inflates speculative planning/render cost and delays queued
	// final work when speculative tasks are active.
	cpuContentionLatMS := 0.0
	cpuContentionCompMS := 0.0
	if turn.Load == e3.LoadCPULoad {
		if act == ActionPlan || act == ActionSilentRender {
			cpuContentionLatMS = 185.0
			cpuContentionCompMS = 210.0
		} else if act == ActionASROnly {
			cpuContentionLatMS = 12.0
			cpuContentionCompMS = 18.0
		}
	} else if turn.Load == e3.LoadAnimation {
		if act == ActionPlan {
			cpuContentionLatMS = 14.0
			cpuContentionCompMS = 18.0
		}
	}

	// Scale LLM prefill compute proportionally to selected context tokens (C3).
	prefillComputeMS := m.TTFTMS * 0.85
	voiceBusyMS := finOut.WorkerOverheadMS
	if !finOut.Promoted {
		// Normal synthesis ran on critical path (plus discarded silent worker work if attempted).
		voiceBusyMS += finOut.CriticalPathModelMS
	}

	// Total meaningful latency (last intended speech -> first meaningful audio).
	// For ActionPlan / ActionSilentRender on stable turns, B3 nonverbal prep
	// overlaps with the endpoint silence window, so post-final latency reflects
	// endpoint wait + post-final ASR + C3 TTFT + post-final plan + voice onset.
	meaningfulLatMS := endpointWaitMS + asrPostFinalMS + m.TTFTMS + planPostFinalMS + finOut.CriticalPathModelMS + cpuContentionLatMS
	if (act == ActionPlan || act == ActionSilentRender) && !turn.UserContinued {
		// When confident early speculation overlaps the pause window, prefill
		// starts ahead of final arrival (bounded by useful overlap).
		overlapLeadMS := math.Min(m.TTFTMS*0.55, 65.0)
		meaningfulLatMS -= overlapLeadMS
	}

	// Total combined compute proxy (ASR + C3/LLM prefill + B3 plan + D3 voice + contention).
	totalComputeMS := asrTotalBusyMS + prefillComputeMS + planBusyMS + voiceBusyMS + cpuContentionCompMS

	m.LLMBusyMS = round3(prefillComputeMS + planBusyMS + cpuContentionCompMS)
	m.VoiceBusyMS = round3(voiceBusyMS)
	m.DiscardedLLMMS = round3(discardedLLMMS)
	m.SlotBlockingMS = round3(slotBlockMS)
	m.LatencyMS = round3(meaningfulLatMS)
	m.ComputeMS = round3(totalComputeMS)

	if m.SilentPromoted {
		m.EventSequence = append(m.EventSequence, "d3_promoted_exact_parity")
	} else if m.PreviewRevoked {
		m.EventSequence = append(m.EventSequence, "spec_revoked_clean_fallback")
	} else {
		m.EventSequence = append(m.EventSequence, "final_completed")
	}
	return m, nil
}

// buildPrefixDraftDAG constructs a strictly causal revision-1 B2 PlanDAG from
// ONLY the prefix constraints spoken before the pause checkpoint, using B3's
// canonical clause synthesis via a temporary Defer-resolved prefix plan.
func buildPrefixDraftDAG(prefixConstraints map[string]string) (*plan.PlanDAG, error) {
	// Reuse B3's exact deterministic clause synthesis on PrefixConstraints only
	// (strictly causal — never sees FinalConstraints!).
	p := b3.SingleJobFallback()
	prep, err := p.PrepareSketches("pfx-draft", prefixConstraints, nil, listen.PauseObservation{ElapsedMS: 300}, false, false)
	if err != nil {
		return nil, err
	}
	res, err := p.ResolveAfterFinalEvidence(prep, b3.FinalEvidence{
		Arrived:          true,
		UserContinued:    false,
		FinalConstraints: prefixConstraints,
	})
	if err != nil {
		return nil, err
	}
	return res.FinalDAG, nil
}
