package baselines

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// PlaceboConfig configures the protocol.md §2 Communication placebo and
// field-mismatched challenge stress test.
type PlaceboConfig struct {
	StudyConfig
	IncludeMovingCup bool `json:"include_moving_cup"`
}

// placeboAckEnvelope is an uninformative equal-size acknowledgment payload
// serialized and queued over ChallengeEdges in the communication placebo arm.
type placeboAckEnvelope struct {
	Schema    string `json:"schema"`
	EpisodeID string `json:"episode_id"`
	Turn      int    `json:"turn"`
	Recipient string `json:"recipient"`
	Seq       int    `json:"seq"`
	Ack       string `json:"ack"`
	Pad       string `json:"pad"`
}

// PlaceboStats records exact message, queue, serialization, and byte parity
// metrics collected during the communication placebo run.
type PlaceboStats struct {
	DeliveredMessages  int    `json:"delivered_messages"`
	QueuedMessages     int    `json:"queued_messages"`
	ExpectedPeerBytes  int    `json:"expected_peer_bytes"`
	ActualPlaceboBytes int    `json:"actual_placebo_bytes"`
	ExactByteParity    bool   `json:"exact_byte_parity"`
	EdgeSetDigest      string `json:"edge_set_digest"`
	SimulatedQueueMS   int64  `json:"simulated_queue_ms"`
}

// MismatchStats records stress metrics when relevant challenges are replaced
// by field-mismatched challenges over identical ChallengeEdges.
type MismatchStats struct {
	MismatchedPeerChallenges     int `json:"mismatched_peer_challenges"`
	MismatchedProposalChallenges int `json:"mismatched_proposal_challenges"`
	RepairsLostVsRelevant        int `json:"repairs_lost_vs_relevant"`
	SpuriousDisputes             int `json:"spurious_disputes"`
}

// PlaceboScenarioReport captures Private vs Relevant Overlapping vs Communication
// Placebo vs Field-Mismatched Stress on one scenario (e.g., Moving Cup or Synth).
type PlaceboScenarioReport struct {
	ScenarioName          string        `json:"scenario_name"`
	Private               ArmResult     `json:"private"`
	RelevantOverlap       ArmResult     `json:"relevant_overlap"`
	CommunicationPlacebo  ArmResult     `json:"communication_placebo"`
	FieldMismatchedPeer   ArmResult     `json:"field_mismatched_peer"`
	FieldMismatchedStrict ArmResult     `json:"field_mismatched_strict"`
	Placebo               PlaceboStats  `json:"placebo_stats"`
	Mismatch              MismatchStats `json:"mismatch_stats"`
	OverlapGainVsPrivate  float64       `json:"overlap_gain_vs_private"`
	PlaceboGainVsPrivate  float64       `json:"placebo_gain_vs_private"`
	ZeroSpuriousGainOK    bool          `json:"zero_spurious_gain_ok"`
	RelevantVsMismatchPP  float64       `json:"relevant_vs_mismatch_pp"`
}

// PlaceboReport bundles the Moving Cup and matched synthetic world results for
// protocol.md §2 Communication placebo + field-mismatched stress test.
type PlaceboReport struct {
	MovingCup *PlaceboScenarioReport `json:"moving_cup,omitempty"`
	Synth     PlaceboScenarioReport  `json:"synth"`
}

type scenarioEpisode struct {
	ep          replay.EpisodeSpec
	resolutions []spec.Resolution
}

// RunPlaceboAndMismatch runs the protocol.md §2 Communication placebo and
// field-mismatched challenge stress test on Moving Cup (when enabled) and
// matched synthetic worlds.
func RunPlaceboAndMismatch(cfg PlaceboConfig) (PlaceboReport, error) {
	normCfg, err := cfg.StudyConfig.normalize()
	if err != nil {
		return PlaceboReport{}, err
	}
	bundles, err := BuildMatchedWorlds(normCfg)
	if err != nil {
		return PlaceboReport{}, err
	}

	synthItems := make([]scenarioEpisode, 0, len(bundles))
	for _, b := range bundles {
		ep := injectMissingPrimaryOnMirroredTurns(b.DamagedEp)
		synthItems = append(synthItems, scenarioEpisode{
			ep:          ep,
			resolutions: b.World.Truth.Resolutions,
		})
	}

	synthScenario, err := evaluatePlaceboScenario("matched_synth_damaged", synthItems)
	if err != nil {
		return PlaceboReport{}, fmt.Errorf("synth placebo scenario: %w", err)
	}

	rep := PlaceboReport{
		Synth: synthScenario,
	}

	if cfg.IncludeMovingCup {
		fixPath, err := ResolveMovingCupFixture(normCfg.FixturePath)
		if err != nil {
			return PlaceboReport{}, err
		}
		fix, err := fari.LoadGoldenFixture(fixPath)
		if err != nil {
			return PlaceboReport{}, fmt.Errorf("load moving cup fixture %q: %w", fixPath, err)
		}
		epCup, err := replay.EpisodeFromGoldenFixture(fix)
		if err != nil {
			return PlaceboReport{}, err
		}
		cupScenario, err := evaluatePlaceboScenario("moving_cup_golden", []scenarioEpisode{{
			ep:          epCup,
			resolutions: fix.Rubric.Resolutions,
		}})
		if err != nil {
			return PlaceboReport{}, fmt.Errorf("moving cup placebo scenario: %w", err)
		}
		rep.MovingCup = &cupScenario
	}

	return rep, nil
}

func evaluatePlaceboScenario(name string, items []scenarioEpisode) (PlaceboScenarioReport, error) {
	dnlcMask := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	privCond, err := findLogicalCondition(dnlcMask, spec.ReviewPrivate)
	if err != nil {
		return PlaceboScenarioReport{}, err
	}
	overCond, err := findLogicalCondition(dnlcMask, spec.ReviewOverlapping)
	if err != nil {
		return PlaceboScenarioReport{}, err
	}
	edges := allEdgesForMask(dnlcMask)
	edgeDigest := mustComputeDigest(edges)

	var (
		privReports, overReports, placReports, misPeerReports, misStrictReports []grader.EpisodeReport
		privLedger, overLedger, placLedger, misPeerLedger, misStrictLedger      AccountingLedger
		pStats                                                                  PlaceboStats
		mStats                                                                  MismatchStats
	)
	pStats.EdgeSetDigest = edgeDigest
	pStats.ExactByteParity = true

	for _, item := range items {
		ep := item.ep
		resolutions := item.resolutions

		// 1. DNLC Private reference.
		brPriv, err := replay.RunCondition(ep, privCond, resolutions, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return PlaceboScenarioReport{}, err
		}
		privReports = append(privReports, *brPriv.GradeReport)
		privLedger = privLedger.Add(LedgerFromEpisode(ep, brPriv.Execution, brPriv.Answers))

		// 2. DNLC Overlapping (relevant challenges).
		brOver, err := replay.RunCondition(ep, overCond, resolutions, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return PlaceboScenarioReport{}, err
		}
		overReports = append(overReports, *brOver.GradeReport)
		overLedger = overLedger.Add(LedgerFromEpisode(ep, brOver.Execution, brOver.Answers))

		// 3. Communication Placebo: exact same ChallengeEdges, equal-size uninformative
		// acknowledgment envelopes serialized, queued, and byte-accounted.
		placExec, placAns, placRunStats, err := runInterceptedDNLC(
			ep, dnlcMask, edges, interceptPlaceboAck,
			replay.WithControlMask(dnlcMask),
			replay.WithPeerDiagnosisForMissingFields(true),
		)
		if err != nil {
			return PlaceboScenarioReport{}, err
		}
		placRep, err := gradeEpisode(ep, placAns, resolutions)
		if err != nil {
			return PlaceboScenarioReport{}, err
		}
		placL := LedgerFromEpisode(ep, placExec, placAns)
		placL.PlaceboBytes = placRunStats.placeboBytes
		placL.PlaceboMessages = placRunStats.placeboMessages
		placL.QueuedMessages += placRunStats.queuedMessages
		placL.SerializationBytes += placRunStats.placeboBytes
		placL.SimulatedWallMS += placRunStats.simulatedQueueMS
		placReports = append(placReports, placRep)
		placLedger = placLedger.Add(placL)

		pStats.DeliveredMessages += placRunStats.placeboMessages
		pStats.QueuedMessages += placRunStats.queuedMessages
		pStats.ExpectedPeerBytes += placRunStats.expectedPeerBytes
		pStats.ActualPlaceboBytes += placRunStats.placeboBytes
		pStats.SimulatedQueueMS += placRunStats.simulatedQueueMS
		if !placRunStats.exactParity {
			pStats.ExactByteParity = false
		}

		// 4a. Field-mismatched Pass-2 peer challenges stress test.
		misPeerExec, misPeerAns, misPeerStats, err := runInterceptedDNLC(
			ep, dnlcMask, edges, interceptFieldMismatchPeerOnly,
			replay.WithControlMask(dnlcMask),
			replay.WithPeerDiagnosisForMissingFields(true),
		)
		if err != nil {
			return PlaceboScenarioReport{}, err
		}
		misPeerRep, err := gradeEpisode(ep, misPeerAns, resolutions)
		if err != nil {
			return PlaceboScenarioReport{}, err
		}
		misPeerReports = append(misPeerReports, misPeerRep)
		misPeerLedger = misPeerLedger.Add(LedgerFromEpisode(ep, misPeerExec, misPeerAns))

		// 4b. Field-mismatched end-to-end (both peer challenges + final proposals rotated).
		misStrictExec, misStrictAns, misStrictStats, err := runInterceptedDNLC(
			ep, dnlcMask, edges, interceptFieldMismatchEndToEnd,
			replay.WithControlMask(dnlcMask),
			replay.WithPeerDiagnosisForMissingFields(true),
		)
		if err != nil {
			return PlaceboScenarioReport{}, err
		}
		misStrictRep, err := gradeEpisode(ep, misStrictAns, resolutions)
		if err != nil {
			return PlaceboScenarioReport{}, err
		}
		misStrictReports = append(misStrictReports, misStrictRep)
		misStrictLedger = misStrictLedger.Add(LedgerFromEpisode(ep, misStrictExec, misStrictAns))

		mStats.MismatchedPeerChallenges += misPeerStats.mismatchedPeerChallenges
		mStats.MismatchedProposalChallenges += misStrictStats.mismatchedProposalChallenges
		if brOver.GradeReport.UsefulCount > misStrictRep.UsefulCount {
			mStats.RepairsLostVsRelevant += brOver.GradeReport.UsefulCount - misStrictRep.UsefulCount
		}
		for _, tr := range misStrictExec.Turns {
			for _, f := range tr.Resolution.Fields {
				if f.ConflictDetected && !f.ConflictResolved {
					mStats.SpuriousDisputes++
				}
			}
		}
	}

	privMetrics := AggregateEpisodeReports(privReports)
	overMetrics := AggregateEpisodeReports(overReports)
	placMetrics := AggregateEpisodeReports(placReports)
	misPeerMetrics := AggregateEpisodeReports(misPeerReports)
	misStrictMetrics := AggregateEpisodeReports(misStrictReports)

	overlapGain := overMetrics.UsefulRate - privMetrics.UsefulRate
	placeboGain := placMetrics.UsefulRate - privMetrics.UsefulRate

	return PlaceboScenarioReport{
		ScenarioName: name,
		Private: ArmResult{
			ArmID:        name + "_private",
			ArmName:      "DNLC Private",
			Category:     "placebo_stress",
			Description:  "DNLC switches with zero ChallengeEdges (Private)",
			ModelMix:     DefaultModelMix,
			Metrics:      privMetrics,
			WorldReports: privReports,
			Cost:         privLedger,
			WithinBudget: true,
		},
		RelevantOverlap: ArmResult{
			ArmID:        name + "_relevant_overlap",
			ArmName:      "DNLC Overlapping (relevant challenges)",
			Category:     "placebo_stress",
			Description:  "DNLC switches with informative Pass-2 challenges over ChallengeEdges",
			ModelMix:     DefaultModelMix,
			Metrics:      overMetrics,
			WorldReports: overReports,
			Cost:         overLedger,
			WithinBudget: true,
			Metadata: map[string]string{
				"edge_set_digest": edgeDigest,
			},
		},
		CommunicationPlacebo: ArmResult{
			ArmID:        name + "_communication_placebo",
			ArmName:      "Communication placebo (equal-size acks)",
			Category:     "placebo_stress",
			Description:  "Equal-size uninformative ack envelopes serialized & FIFO-queued over identical ChallengeEdges",
			ModelMix:     DefaultModelMix,
			Metrics:      placMetrics,
			WorldReports: placReports,
			Cost:         placLedger,
			WithinBudget: true,
			Metadata: map[string]string{
				"edge_set_digest":   edgeDigest,
				"exact_byte_parity": strconv.FormatBool(pStats.ExactByteParity),
			},
		},
		FieldMismatchedPeer: ArmResult{
			ArmID:        name + "_field_mismatched_peer",
			ArmName:      "Field-mismatched stress (peer challenges rotated)",
			Category:     "placebo_stress",
			Description:  "Pass-2 peer challenges rotated to a mismatched TargetField over identical ChallengeEdges",
			ModelMix:     DefaultModelMix,
			Metrics:      misPeerMetrics,
			WorldReports: misPeerReports,
			Cost:         misPeerLedger,
			WithinBudget: true,
		},
		FieldMismatchedStrict: ArmResult{
			ArmID:        name + "_field_mismatched_strict",
			ArmName:      "Field-mismatched stress (end-to-end challenges rotated)",
			Category:     "placebo_stress",
			Description:  "Both Pass-2 peer challenges and Pass-2 proposals rotated to mismatched TargetFields",
			ModelMix:     DefaultModelMix,
			Metrics:      misStrictMetrics,
			WorldReports: misStrictReports,
			Cost:         misStrictLedger,
			WithinBudget: true,
		},
		Placebo:              pStats,
		Mismatch:             mStats,
		OverlapGainVsPrivate: overlapGain,
		PlaceboGainVsPrivate: placeboGain,
		ZeroSpuriousGainOK:   placeboGain == 0 && pStats.ExactByteParity,
		RelevantVsMismatchPP: overMetrics.UsefulRate - misStrictMetrics.UsefulRate,
	}, nil
}

type interceptMode int

const (
	interceptPlaceboAck interceptMode = iota
	interceptFieldMismatchPeerOnly
	interceptFieldMismatchEndToEnd
)

type interceptRunStats struct {
	placeboMessages              int
	queuedMessages               int
	expectedPeerBytes            int
	placeboBytes                 int
	exactParity                  bool
	simulatedQueueMS             int64
	mismatchedPeerChallenges     int
	mismatchedProposalChallenges int
}

func runInterceptedDNLC(
	ep replay.EpisodeSpec,
	mask spec.ControlMask,
	edges []spec.ChallengeEdge,
	mode interceptMode,
	opts ...replay.AdapterOption,
) (router.EpisodeResult, []spec.ViewAnswer, interceptRunStats, error) {
	baseReg, err := replay.NewSwitchRegistry(opts...)
	if err != nil {
		return router.EpisodeResult{}, nil, interceptRunStats{}, err
	}

	stats := interceptRunStats{exactParity: true}
	wrappedReg := router.NewRegistry()
	fifoQueue := make([][]byte, 0, 16)

	for _, role := range baseReg.Roles() {
		baseHandler, ok := baseReg.Get(role)
		if !ok {
			continue
		}
		r := role
		if err := wrappedReg.RegisterFunc(r, func(req router.CheckRequest) ([]spec.Challenge, error) {
			if req.Pass == router.Pass1 {
				return baseHandler.Check(req)
			}

			switch mode {
			case interceptPlaceboAck:
				for seq, ch := range req.PeerChallenges {
					rawReal, err := ch.CanonicalJSON()
					if err != nil {
						return nil, err
					}
					ackBytes, err := buildEqualSizeAckJSON(req.EpisodeID, req.Turn, string(req.Role), seq, len(rawReal))
					if err != nil {
						return nil, err
					}
					// Deterministic FIFO enqueue + dequeue to exercise serialization & queueing.
					fifoQueue = append(fifoQueue, ackBytes)
					dequeued := fifoQueue[0]
					fifoQueue = fifoQueue[1:]

					var decoded placeboAckEnvelope
					if err := json.Unmarshal(dequeued, &decoded); err != nil {
						return nil, err
					}
					stats.placeboMessages++
					stats.queuedMessages++
					stats.expectedPeerBytes += len(rawReal)
					stats.placeboBytes += len(dequeued)
					stats.simulatedQueueMS += simulatedPeerQueueTickMS
					if len(dequeued) != len(rawReal) {
						stats.exactParity = false
					}
				}
				// Clear informative peer challenges so Pass 2 sees uninformative ack only.
				req.PeerChallenges = nil
				return baseHandler.Check(req)

			case interceptFieldMismatchPeerOnly, interceptFieldMismatchEndToEnd:
				if len(req.PeerChallenges) > 0 {
					mismatched := make([]spec.Challenge, len(req.PeerChallenges))
					for i, ch := range req.PeerChallenges {
						mismatched[i] = rotateChallengeTargetField(ch)
						stats.mismatchedPeerChallenges++
					}
					req.PeerChallenges = mismatched
				}
				outChals, err := baseHandler.Check(req)
				if err != nil {
					return nil, err
				}
				if mode == interceptFieldMismatchEndToEnd && len(outChals) > 0 {
					rotated := make([]spec.Challenge, len(outChals))
					for i, ch := range outChals {
						rotated[i] = rotateChallengeTargetField(ch)
						stats.mismatchedProposalChallenges++
					}
					return rotated, nil
				}
				return outChals, nil
			}
			return baseHandler.Check(req)
		}); err != nil {
			return router.EpisodeResult{}, nil, interceptRunStats{}, err
		}
	}

	r, err := router.NewRouter(wrappedReg)
	if err != nil {
		return router.EpisodeResult{}, nil, interceptRunStats{}, err
	}

	epIn := buildEpisodeInput(ep, mask, spec.ReviewOverlapping, edges)
	execRes, err := r.RouteEpisode(epIn)
	if err != nil {
		return router.EpisodeResult{}, nil, interceptRunStats{}, err
	}
	answers, err := replay.AnswerProbes(ep, execRes)
	if err != nil {
		return router.EpisodeResult{}, nil, interceptRunStats{}, err
	}
	return execRes, answers, stats, nil
}

// buildEqualSizeAckJSON constructs an uninformative JSON acknowledgment whose
// byte length matches targetLen exactly when targetLen >= minimalAckLen.
func buildEqualSizeAckJSON(episodeID string, turn int, recipient string, seq, targetLen int) ([]byte, error) {
	env := placeboAckEnvelope{
		Schema:    "resilience-placebo-ack-v1",
		EpisodeID: episodeID,
		Turn:      turn,
		Recipient: recipient,
		Seq:       seq,
		Ack:       "ok",
		Pad:       "",
	}
	baseRaw, err := json.Marshal(env)
	if err != nil {
		return nil, err
	}
	if len(baseRaw) == targetLen {
		return baseRaw, nil
	}
	if len(baseRaw) < targetLen {
		env.Pad = strings.Repeat("0", targetLen-len(baseRaw))
		padded, err := json.Marshal(env)
		if err != nil {
			return nil, err
		}
		return padded, nil
	}
	// Compact fallback if targetLen is unusually small.
	compact := fmt.Sprintf(`{"ack":1,"p":%q}`, "")
	if len(compact) <= targetLen {
		pad := strings.Repeat("0", targetLen-len(compact))
		return []byte(fmt.Sprintf(`{"ack":1,"p":%q}`, pad)), nil
	}
	return baseRaw, nil
}

func rotateChallengeTargetField(ch spec.Challenge) spec.Challenge {
	cp := ch
	cp.SupportingRefs = slices.Clone(ch.SupportingRefs)
	cp.ConflictingRefs = slices.Clone(ch.ConflictingRefs)
	switch ch.TargetField {
	case spec.FieldHorizontal:
		cp.TargetField = spec.FieldVertical
	case spec.FieldVertical:
		cp.TargetField = spec.FieldColor
	case spec.FieldColor:
		cp.TargetField = spec.FieldAction
	case spec.FieldAction:
		cp.TargetField = spec.FieldObject
	default:
		cp.TargetField = spec.FieldHorizontal
	}
	if cp.ProposedValue != "" {
		cp.ProposedValue = validNonUnknownForField(cp.TargetField, 0)
	}
	if cp.RivalValue != "" {
		cp.RivalValue = validNonUnknownForField(cp.TargetField, 1)
		if cp.RivalValue == cp.ProposedValue {
			cp.RivalValue = ""
		}
	}
	return cp
}

func validNonUnknownForField(field spec.EstimateField, pickIdx int) string {
	var vocab []string
	switch field {
	case spec.FieldObject:
		vocab = spec.Objects()
	case spec.FieldColor:
		vocab = spec.Colors()
	case spec.FieldHorizontal:
		vocab = spec.Horizontals()
	case spec.FieldVertical:
		vocab = spec.Verticals()
	case spec.FieldAction:
		vocab = spec.Actions()
	}
	var valid []string
	for _, tok := range vocab {
		if tok != spec.Unknown {
			valid = append(valid, tok)
		}
	}
	if len(valid) == 0 {
		return ""
	}
	return valid[pickIdx%len(valid)]
}

// injectMissingPrimaryOnMirroredTurns drops Primary horizontal/vertical on one
// turn where Alternate is in a mirrored coordinate frame so D->C overlapping
// challenge repair is exercised cleanly across synthetic worlds.
func injectMissingPrimaryOnMirroredTurns(ep replay.EpisodeSpec) replay.EpisodeSpec {
	out := cloneEpisodeSpec(ep)
	mirroredTurns := make(map[int]fari.CoordinateFrame)
	for _, obs := range out.Observations {
		if out.ObservationSlots[obs.ID] == spec.SlotAlternate {
			fr := fari.CoordinateFrame(obs.CoordinateFrame)
			if fr.IsMirroredHorizontal() || fr.IsMirroredVertical() {
				mirroredTurns[obs.Turn] = fr
			}
		}
	}
	if len(mirroredTurns) == 0 {
		return out
	}

	// Pick turn 2 (or earliest mirrored turn) where Primary is still online, drop
	// Primary's mirrored axis coordinate to Unknown (leaving Alternate as sole
	// mirrored source needing D->C peer diagnosis + repair).
	targetTurn := 0
	for t := 1; t <= 6; t++ {
		if _, ok := mirroredTurns[t]; ok && !out.OfflineSchedule.IsOffline(spec.SlotPrimary, t) {
			targetTurn = t
			break
		}
	}
	if targetTurn == 0 {
		return out
	}
	fr := mirroredTurns[targetTurn]
	for i := range out.Estimates {
		est := &out.Estimates[i]
		if est.Role == spec.RolePrimary && est.Turn == targetTurn && est.Status != spec.StatusAbstained {
			if fr.IsMirroredHorizontal() {
				est.Horizontal = spec.Unknown
			} else if fr.IsMirroredVertical() {
				est.Vertical = spec.Unknown
			}
			*est = est.WithSyncedUnknowns()
		}
	}
	for i := range out.ViewReadings {
		vr := &out.ViewReadings[i]
		if out.ObservationSlots[vr.ObservationID] == spec.SlotPrimary && vr.Turn == targetTurn {
			if fr.IsMirroredHorizontal() {
				vr.Horizontal = spec.Unknown
			} else if fr.IsMirroredVertical() {
				vr.Vertical = spec.Unknown
			}
			if dig, err := vr.ComputePayloadDigest(); err == nil {
				vr.PayloadDigest = dig
			}
		}
	}
	return out
}
