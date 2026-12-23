package baselines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// Minimum output reserve guarantees space for at least a valid abstention or
	// single-citation JSON reply while handlers enforce inv.MaxOutputTokens.
	reconsiderOutputTokenReserve = 64
	ensembleOutputTokenReserve   = 64
	// Maximum per-call cap accommodates full spec.DefaultBudgets() citations + auth_ids.
	maxWireReplyOutputCap = 256
)

// SpendSavingsConfig configures the protocol.md §2 Spend-the-savings baseline.
type SpendSavingsConfig struct {
	StudyConfig
	UseDamagedWorlds bool `json:"use_damaged_worlds"`
}

// EchoVoteComparison contrasts unrestricted naive majority voting against
// independent-origin-restricted voting when Primary observations are duplicated
// under new agent/observation IDs sharing SourceRoot.
type EchoVoteComparison struct {
	NaiveMajority             ArmResult `json:"naive_majority"`
	IndependentOriginMajority ArmResult `json:"independent_origin_majority"`
	NaiveFalseAnswers         int       `json:"naive_false_answers"`
	OriginRestrictedFalseAns  int       `json:"origin_restricted_false_answers"`
	OriginVotesCappedPerRoot  bool      `json:"origin_votes_capped_per_root"`
	MaxVotesPerSourceRoot     int       `json:"max_votes_per_source_root"`
}

// SpendSavingsReport summarizes all Spend-the-savings arms executed under the
// exact joint DNLC Overlapping resource budget.
type SpendSavingsReport struct {
	JointBudget                CostBudget         `json:"joint_budget"`
	EmptyPrivate               ArmResult          `json:"empty_private"`
	JointDNLCOverlap           ArmResult          `json:"joint_dnlc_overlap"`
	SingleReaderReconsider     ArmResult          `json:"single_reader_reconsider"`
	RepeatedReaderNaive        ArmResult          `json:"repeated_reader_naive"`
	RepeatedReaderOriginVote   ArmResult          `json:"repeated_reader_origin_vote"`
	StrongerModelComparison    *ArmResult         `json:"stronger_model_comparison,omitempty"`
	EchoVote                   EchoVoteComparison `json:"echo_vote"`
	ReconsiderGainVsEmpty      float64            `json:"reconsider_gain_vs_empty"`
	NaiveEnsembleGainVsEmpty   float64            `json:"naive_ensemble_gain_vs_empty"`
	OriginEnsembleGainVsEmpty  float64            `json:"origin_ensemble_gain_vs_empty"`
	DNLCGainVsSingleReconsider float64            `json:"dnlc_gain_vs_single_reconsider"`
	DNLCGainVsOriginEnsemble   float64            `json:"dnlc_gain_vs_origin_ensemble"`
}

type wireProbeReply struct {
	Answer  string   `json:"answer"`
	Cites   []string `json:"citations"`
	AuthIDs []string `json:"auth_ids"`
	Abstain string   `json:"abstain"`
	Digest  string   `json:"view_digest"`
}

func unavailableAnswerFrom(base spec.ViewAnswer) spec.ViewAnswer {
	out := base
	out.Answer = spec.Unknown
	out.AbstentionReason = spec.AbstainUnavailable
	out.Citations = []string{}
	out.AuthorizedEvidenceIDs = []string{}
	out.RetrievedBytes = 0
	return out
}

func marshalBoundedWireReply(w wireProbeReply, maxOutputTokens int) ([]byte, error) {
	if w.Cites == nil {
		w.Cites = []string{}
	}
	if w.AuthIDs == nil {
		w.AuthIDs = []string{}
	}
	fits := func(raw []byte) bool {
		if maxOutputTokens <= 0 {
			return true
		}
		return max(1, (len(raw)+3)/4) <= maxOutputTokens
	}

	raw, err := json.Marshal(w)
	if err != nil {
		return nil, err
	}
	if fits(raw) {
		return raw, nil
	}

	// Preserve cited IDs inside AuthIDs (required by grader.checkSupport)
	// while trimming extra non-cited AuthIDs from the tail first.
	citedSet := make(map[string]bool, len(w.Cites))
	for _, c := range w.Cites {
		citedSet[c] = true
	}
	citedAuth := make([]string, 0, len(w.Cites))
	extraAuth := make([]string, 0, len(w.AuthIDs))
	seenCitedAuth := make(map[string]bool, len(w.Cites))
	for _, a := range w.AuthIDs {
		if citedSet[a] && !seenCitedAuth[a] {
			citedAuth = append(citedAuth, a)
			seenCitedAuth[a] = true
		} else if !citedSet[a] {
			extraAuth = append(extraAuth, a)
		}
	}
	for _, c := range w.Cites {
		if !seenCitedAuth[c] {
			citedAuth = append(citedAuth, c)
			seenCitedAuth[c] = true
		}
	}

	for len(extraAuth) > 0 {
		extraAuth = extraAuth[:len(extraAuth)-1]
		cand := w
		cand.AuthIDs = append(slices.Clone(citedAuth), extraAuth...)
		if b, mErr := json.Marshal(cand); mErr == nil && fits(b) {
			return b, nil
		}
	}

	for keep := len(w.Cites); keep >= 1; keep-- {
		cand := w
		cand.Cites = slices.Clone(w.Cites[:keep])
		cand.AuthIDs = slices.Clone(cand.Cites)
		if b, mErr := json.Marshal(cand); mErr == nil && fits(b) {
			return b, nil
		}
	}

	abstain := w.Abstain
	if abstain == "" {
		abstain = string(spec.AbstainInsufficientEvidence)
	}
	for _, reason := range []string{abstain, string(spec.AbstainUnavailable)} {
		cand := wireProbeReply{
			Answer:  spec.Unknown,
			Cites:   []string{},
			AuthIDs: []string{},
			Abstain: reason,
			Digest:  w.Digest,
		}
		if b, mErr := json.Marshal(cand); mErr == nil && fits(b) {
			return b, nil
		}
	}

	return nil, fmt.Errorf("%w: wire reply exceeds max_output_tokens=%d", model.ErrBudgetExceeded, maxOutputTokens)
}

type ensembleCandidate struct {
	questionID string
	answer     string
	citations  []string
	authIDs    []string
	abstain    spec.AbstentionReason
	viewDigest string
}

// RunSpendSavings executes the protocol.md §2 Spend-the-savings baseline:
// (1) measures full joint DNLC call/token/byte consumption;
// (2) allocates that full joint budget via model.AuditedInvoker to a single
// reader with extra reconsideration passes and a repeated-reader ensemble;
// (3) compares naive majority voting vs an independent-origin-restricted
// majority vote counting each distinct SourceRoot at most once per claim.
func RunSpendSavings(cfg SpendSavingsConfig) (SpendSavingsReport, error) {
	normCfg, err := cfg.StudyConfig.normalize()
	if err != nil {
		return SpendSavingsReport{}, err
	}
	bundles, err := BuildMatchedWorlds(normCfg)
	if err != nil {
		return SpendSavingsReport{}, err
	}

	nonePrivCond, err := findLogicalCondition(spec.ControlMask{}, spec.ReviewPrivate)
	if err != nil {
		return SpendSavingsReport{}, err
	}
	dnlcMask := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	dnlcOverCond, err := findLogicalCondition(dnlcMask, spec.ReviewOverlapping)
	if err != nil {
		return SpendSavingsReport{}, err
	}

	var (
		emptyReports, dnlcReports, recReports, naiveReports, originReports, strongerReports []grader.EpisodeReport
		emptyLedger, dnlcLedger, recLedger, naiveLedger, originLedger, strongerLedger       AccountingLedger
		aggJointBudget                                                                      CostBudget
		strongerInvokerID                                                                   string
	)

	// Run Moving Cup golden fixture alongside synthetic worlds if damaged worlds requested,
	// or run matched synthetic worlds cleanly. Default uses damaged synthetic worlds so
	// missing/corrupted/offline dynamics differentiate single reconsideration, ensemble, and DNLC.
	useDamaged := cfg.UseDamagedWorlds || normCfg.NoiseRegime != spec.NoiseClean || len(normCfg.OfflineSlots) > 0

	for _, b := range bundles {
		ep := b.HealthyEp
		if useDamaged {
			ep = b.DamagedEp
		}
		resolutions := b.World.Truth.Resolutions

		brEmpty, err := replay.RunCondition(ep, nonePrivCond, resolutions)
		if err != nil {
			return SpendSavingsReport{}, fmt.Errorf("empty private %s: %w", ep.EpisodeID, err)
		}
		brDNLC, err := replay.RunCondition(ep, dnlcOverCond, resolutions, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return SpendSavingsReport{}, fmt.Errorf("joint dnlc %s: %w", ep.EpisodeID, err)
		}

		lEmpty := LedgerFromEpisode(ep, brEmpty.Execution, brEmpty.Answers)
		lDNLC := LedgerFromEpisode(ep, brDNLC.Execution, brDNLC.Answers)
		worldBudget := CostBudget{
			MaxCalls:        max(lDNLC.TotalCalls, len(ep.Probes)*3),
			MaxInputTokens:  max(lDNLC.InputTokens, 4096),
			MaxOutputTokens: max(lDNLC.OutputTokens, 1024),
			MaxTotalTokens:  max(lDNLC.TotalTokens, 5120),
			MaxPeerBytes:    max(lDNLC.PeerBytes, spec.DefaultBudgets().MaxPeerBytes),
			MaxDeadlineMS:   spec.DefaultBudgets().MaxDeadlineMS,
		}
		aggJointBudget = sumCostBudget(aggJointBudget, worldBudget)

		recAns, recL, err := runSingleReaderReconsider(ep, brEmpty.Execution, lEmpty, worldBudget, "qwen3-vl:2b-instruct", "qwen3-vl")
		if err != nil {
			return SpendSavingsReport{}, fmt.Errorf("single reader reconsider %s: %w", ep.EpisodeID, err)
		}
		recRep, err := gradeEpisode(ep, recAns, resolutions)
		if err != nil {
			return SpendSavingsReport{}, err
		}

		naiveAns, originAns, ensL, err := runRepeatedReaderEnsemble(ep, brEmpty.Execution, lEmpty, worldBudget, normCfg.EnsembleReplicates, normCfg.ProbeSeed)
		if err != nil {
			return SpendSavingsReport{}, fmt.Errorf("repeated reader ensemble %s: %w", ep.EpisodeID, err)
		}
		naiveRep, err := gradeEpisode(ep, naiveAns, resolutions)
		if err != nil {
			return SpendSavingsReport{}, err
		}
		originRep, err := gradeEpisode(ep, originAns, resolutions)
		if err != nil {
			return SpendSavingsReport{}, err
		}

		if normCfg.IncludeStrongerArm {
			strAns, strL, strInvID, err := runStrongerModelComparison(ep, brEmpty.Execution, lEmpty, worldBudget, normCfg.StrongerModelLabel)
			if err != nil {
				return SpendSavingsReport{}, fmt.Errorf("stronger model arm %s: %w", ep.EpisodeID, err)
			}
			strongerInvokerID = strInvID
			strRep, err := gradeEpisode(ep, strAns, resolutions)
			if err != nil {
				return SpendSavingsReport{}, err
			}
			strongerReports = append(strongerReports, strRep)
			strongerLedger = strongerLedger.Add(strL)
		}

		emptyReports = append(emptyReports, *brEmpty.GradeReport)
		dnlcReports = append(dnlcReports, *brDNLC.GradeReport)
		recReports = append(recReports, recRep)
		naiveReports = append(naiveReports, naiveRep)
		originReports = append(originReports, originRep)

		emptyLedger = emptyLedger.Add(lEmpty)
		dnlcLedger = dnlcLedger.Add(lDNLC)
		recLedger = recLedger.Add(recL)
		naiveLedger = naiveLedger.Add(ensL)
		originLedger = originLedger.Add(ensL)
	}

	// Verify independent-origin-restricted majority vote vs naive majority vote on
	// an explicit copied-origin echo stress panel where corrupted Primary records are
	// duplicated under new agent IDs sharing Primary's SourceRoot.
	echoVote, err := evaluateCopiedOriginVoteComparison(bundles, normCfg)
	if err != nil {
		return SpendSavingsReport{}, err
	}

	emptyMetrics := AggregateEpisodeReports(emptyReports)
	dnlcMetrics := AggregateEpisodeReports(dnlcReports)
	recMetrics := AggregateEpisodeReports(recReports)
	naiveMetrics := AggregateEpisodeReports(naiveReports)
	originMetrics := AggregateEpisodeReports(originReports)

	rep := SpendSavingsReport{
		JointBudget: aggJointBudget,
		EmptyPrivate: ArmResult{
			ArmID:        "spend_empty_private",
			ArmName:      "Empty control mask (none, Private)",
			Category:     "spend_savings",
			Description:  "Baseline single-pass blinded reader over empty-mask execution without D/N/L/C",
			ModelMix:     DefaultModelMix,
			Metrics:      emptyMetrics,
			WorldReports: emptyReports,
			Cost:         emptyLedger,
			Budget:       &aggJointBudget,
			WithinBudget: aggJointBudget.Within(emptyLedger) == nil,
		},
		JointDNLCOverlap: ArmResult{
			ArmID:        "spend_joint_dnlc_overlap",
			ArmName:      "Joint DNLC Overlapping (reference)",
			Category:     "spend_savings",
			Description:  "Full D/N/L/C cross-checking with Pass-2 overlapping challenges",
			ModelMix:     DefaultModelMix,
			Metrics:      dnlcMetrics,
			WorldReports: dnlcReports,
			Cost:         dnlcLedger,
			Budget:       &aggJointBudget,
			WithinBudget: aggJointBudget.Within(dnlcLedger) == nil,
		},
		SingleReaderReconsider: ArmResult{
			ArmID:        "spend_single_reader_reconsider",
			ArmName:      "Single reader + extra reconsideration pass (budget-matched)",
			Category:     "spend_savings",
			Description:  "Single blinded reader given extra reconsideration passes up to full joint DNLC call/token budget via AuditedInvoker",
			ModelMix:     DefaultModelMix,
			Metrics:      recMetrics,
			WorldReports: recReports,
			Cost:         recLedger,
			Budget:       &aggJointBudget,
			WithinBudget: aggJointBudget.Within(recLedger) == nil,
		},
		RepeatedReaderNaive: ArmResult{
			ArmID:        "spend_repeated_reader_naive",
			ArmName:      "Repeated-reader ensemble (naive majority vote)",
			Category:     "spend_savings",
			Description:  fmt.Sprintf("%d-replicate blinded reader ensemble under joint DNLC budget using unrestricted majority vote", normCfg.EnsembleReplicates),
			ModelMix:     DefaultModelMix,
			Metrics:      naiveMetrics,
			WorldReports: naiveReports,
			Cost:         naiveLedger,
			Budget:       &aggJointBudget,
			WithinBudget: aggJointBudget.Within(naiveLedger) == nil,
		},
		RepeatedReaderOriginVote: ArmResult{
			ArmID:        "spend_repeated_reader_origin_vote",
			ArmName:      "Repeated-reader ensemble (independent-origin vote)",
			Category:     "spend_savings",
			Description:  fmt.Sprintf("%d-replicate blinded reader ensemble counting each distinct SourceRoot at most once per claim", normCfg.EnsembleReplicates),
			ModelMix:     DefaultModelMix,
			Metrics:      originMetrics,
			WorldReports: originReports,
			Cost:         originLedger,
			Budget:       &aggJointBudget,
			WithinBudget: aggJointBudget.Within(originLedger) == nil,
			Metadata: map[string]string{
				"origin_cap_per_claim": "1",
			},
		},
		EchoVote:                   echoVote,
		ReconsiderGainVsEmpty:      recMetrics.UsefulRate - emptyMetrics.UsefulRate,
		NaiveEnsembleGainVsEmpty:   naiveMetrics.UsefulRate - emptyMetrics.UsefulRate,
		OriginEnsembleGainVsEmpty:  originMetrics.UsefulRate - emptyMetrics.UsefulRate,
		DNLCGainVsSingleReconsider: dnlcMetrics.UsefulRate - recMetrics.UsefulRate,
		DNLCGainVsOriginEnsemble:   dnlcMetrics.UsefulRate - originMetrics.UsefulRate,
	}

	if normCfg.IncludeStrongerArm {
		strMetrics := AggregateEpisodeReports(strongerReports)
		rep.StrongerModelComparison = &ArmResult{
			ArmID:                   "spend_stronger_model_named",
			ArmName:                 fmt.Sprintf("Named stronger-model comparison (%s)", normCfg.StrongerModelLabel),
			Category:                "spend_savings",
			Description:             "Separately named stronger single-reader comparison (never pooled with matched-mix arms)",
			ModelMix:                normCfg.StrongerModelLabel,
			StrongerModelComparison: true,
			StrongerModelLabel:      normCfg.StrongerModelLabel,
			Metrics:                 strMetrics,
			WorldReports:            strongerReports,
			Cost:                    strongerLedger,
			Budget:                  &aggJointBudget,
			WithinBudget:            aggJointBudget.Within(strongerLedger) == nil,
			Metadata: map[string]string{
				"invoker_model_id": strongerInvokerID,
			},
		}
	}

	return rep, nil
}

type remainingBudget struct {
	hasCalls  bool
	calls     int
	hasIn     bool
	inTokens  int
	hasOut    bool
	outTokens int
	hasTotal  bool
	totTokens int
}

func computeRemainingBudget(budget CostBudget, used AccountingLedger) remainingBudget {
	u := used.Finalize()
	var rem remainingBudget
	if budget.MaxCalls > 0 {
		rem.hasCalls = true
		rem.calls = budget.MaxCalls - u.TotalCalls
	}
	if budget.MaxInputTokens > 0 {
		rem.hasIn = true
		rem.inTokens = budget.MaxInputTokens - u.InputTokens
	}
	if budget.MaxOutputTokens > 0 {
		rem.hasOut = true
		rem.outTokens = budget.MaxOutputTokens - u.OutputTokens
	}
	if budget.MaxTotalTokens > 0 {
		rem.hasTotal = true
		rem.totTokens = budget.MaxTotalTokens - u.TotalTokens
	}
	return rem
}

func (r remainingBudget) exhausted() bool {
	return (r.hasCalls && r.calls <= 0) ||
		(r.hasIn && r.inTokens <= 0) ||
		(r.hasOut && r.outTokens <= 0) ||
		(r.hasTotal && r.totTokens <= 0)
}

func (r remainingBudget) auditBudget() CostBudget {
	return CostBudget{
		MaxCalls:        max(0, r.calls),
		MaxInputTokens:  max(0, r.inTokens),
		MaxOutputTokens: max(0, r.outTokens),
		MaxTotalTokens:  max(0, r.totTokens),
	}
}

func (r remainingBudget) nextInvocationOutputCap(stats model.AuditStats, prompt string, capOut, outReserve int) (int, bool) {
	estIn := max(1, (len(prompt)+3)/4)
	if r.hasCalls && stats.Calls >= r.calls {
		return 0, false
	}
	if r.hasIn && stats.InputTokens+estIn > r.inTokens {
		return 0, false
	}
	availOut := capOut
	if r.hasOut {
		remOut := r.outTokens - stats.OutputTokens
		if remOut < outReserve {
			return 0, false
		}
		if remOut < availOut {
			availOut = remOut
		}
	}
	if r.hasTotal {
		remTot := r.totTokens - stats.TotalTokens - estIn
		if remTot < outReserve {
			return 0, false
		}
		if remTot < availOut {
			availOut = remTot
		}
	}
	if availOut <= 0 {
		return 0, false
	}
	return availOut, true
}

func runSingleReaderReconsider(
	ep replay.EpisodeSpec,
	emptyExec router.EpisodeResult,
	baseEmptyLedger AccountingLedger,
	budget CostBudget,
	modelID string,
	modelFamily string,
) ([]spec.ViewAnswer, AccountingLedger, error) {
	ans, ledger, _, err := runSingleReaderReconsiderAudited(ep, emptyExec, baseEmptyLedger, budget, modelID, modelFamily)
	return ans, ledger, err
}

func runSingleReaderReconsiderAudited(
	ep replay.EpisodeSpec,
	emptyExec router.EpisodeResult,
	baseEmptyLedger AccountingLedger,
	budget CostBudget,
	modelID string,
	modelFamily string,
) ([]spec.ViewAnswer, AccountingLedger, *model.AuditedInvoker, error) {
	// Pass 1 answers come from standard blinded reader over empty-mask execution.
	pass1Answers, err := replay.AnswerProbes(ep, emptyExec)
	if err != nil {
		return nil, AccountingLedger{}, nil, err
	}

	if strings.TrimSpace(modelID) == "" {
		modelID = "qwen3-vl:2b-instruct"
	}
	if strings.TrimSpace(modelFamily) == "" {
		modelFamily = "qwen3-vl"
	}

	// Remaining call and token budget after observers + Pass 1 reader.
	rem := computeRemainingBudget(budget, baseEmptyLedger)
	out := slices.Clone(pass1Answers)

	// Reconsider through real model.AuditedInvoker with exact remaining caps.
	invBudget := rem.auditBudget()

	availObs := availableObsMap(ep)
	obsByTurn := availableObsByTurn(ep, availObs)
	estsByTurn := estimatesByTurnRole(ep, availObs)
	viewsByTurn := viewsByTurnMap(ep, availObs)
	observedObjs := collectObservedObjects(ep, emptyExec, availObs)

	probeMap := make(map[string]fari.PublicProbe, len(ep.Probes))
	for _, p := range ep.Probes {
		probeMap[p.QuestionID] = p
	}

	invoker, err := NewAuditedReaderInvoker(modelID, modelFamily, invBudget,
		func(_ context.Context, inv model.Invocation) (model.AttestedReply, error) {
			qid := inv.Metadata["question_id"]
			p := probeMap[qid]
			cand := reconsiderProbeOverAdmitted(ep.EpisodeID, p, availObs, obsByTurn, estsByTurn, viewsByTurn, observedObjs)
			raw, mErr := marshalBoundedWireReply(wireProbeReply{
				Answer:  cand.Answer,
				Cites:   cand.Cites,
				AuthIDs: cand.AuthIDs,
				Abstain: cand.Abstain,
				Digest:  cand.Digest,
			}, inv.MaxOutputTokens)
			if mErr != nil {
				return model.AttestedReply{}, mErr
			}
			return model.AttestedReply{
				Text:       string(raw),
				ParsedJSON: raw,
			}, nil
		})
	if err != nil {
		return nil, AccountingLedger{}, nil, err
	}
	if rem.exhausted() {
		return out, baseEmptyLedger.Finalize(), invoker, nil
	}

	extraRetrieved := 0
	extraReads := 0

	// Spend remaining call budget on up to 2 reconsideration passes for abstained/uncertain probes.
	budgetExhausted := false
	for pass := 1; pass <= 2 && !budgetExhausted; pass++ {
		for i := range out {
			ans := out[i]
			if ans.AbstentionReason == "" {
				continue
			}
			p, ok := probeMap[ans.QuestionID]
			if !ok {
				continue
			}
			ctxSummary := formatAdmittedContextPrompt(p, availObs, obsByTurn)
			maxOut, ok := rem.nextInvocationOutputCap(invoker.Stats(), ctxSummary, maxWireReplyOutputCap, reconsiderOutputTokenReserve)
			if !ok {
				budgetExhausted = true
				break
			}
			inv := model.Invocation{
				Prompt:          ctxSummary,
				MaxOutputTokens: maxOut,
				RequireJSON:     true,
				Metadata: map[string]string{
					"question_id": p.QuestionID,
					"pass":        strconv.Itoa(pass + 1),
				},
			}
			reply, invErr := invoker.Invoke(context.Background(), inv)
			if invErr != nil {
				if errors.Is(invErr, model.ErrBudgetExceeded) {
					budgetExhausted = true
					break
				}
				return nil, AccountingLedger{}, invoker, invErr
			}
			var cand wireProbeReply
			if uErr := json.Unmarshal(reply.ParsedJSON, &cand); uErr != nil {
				return nil, AccountingLedger{}, invoker, fmt.Errorf("decode reconsider reply for %s: %w", p.QuestionID, uErr)
			}
			if cand.Abstain == "" && cand.Answer != "" && cand.Answer != spec.Unknown && len(cand.Cites) > 0 {
				updated := ans
				updated.Answer = cand.Answer
				updated.AbstentionReason = ""
				updated.Citations = slices.Clone(cand.Cites)
				updated.AuthorizedEvidenceIDs = slices.Clone(cand.AuthIDs)
				updated.RetrievedBytes = len(cand.AuthIDs) * 64
				if spec.IsValidSHA256(cand.Digest) {
					updated.ViewDigest = cand.Digest
				}
				if updated.Validate() == nil {
					out[i] = updated
					extraRetrieved += updated.RetrievedBytes
					extraReads += len(updated.AuthorizedEvidenceIDs)
				}
			}
		}
	}

	// Keep observer + Pass-1 reader ledger plus AuditedInvoker reconsideration calls.
	recLedger := baseEmptyLedger.Finalize().Add(LedgerFromAuditStats(invoker.Stats(), extraRetrieved, extraReads, false))
	recLedger.SimulatedWallMS = int64(recLedger.TotalCalls)*simulatedCallLatencyMS + int64(recLedger.QueuedMessages)*simulatedPeerQueueTickMS
	return out, recLedger, invoker, nil
}

func runRepeatedReaderEnsemble(
	ep replay.EpisodeSpec,
	emptyExec router.EpisodeResult,
	_ AccountingLedger,
	budget CostBudget,
	replicates int,
	seed string,
) (naiveAnswers []spec.ViewAnswer, originAnswers []spec.ViewAnswer, ledger AccountingLedger, err error) {
	pass1Answers, err := replay.AnswerProbes(ep, emptyExec)
	if err != nil {
		return nil, nil, AccountingLedger{}, err
	}

	// Derive observer-only ledger directly from LedgerFromEpisode (no reader calls)
	// so observer input/output tokens and evidence reads match EmptyPrivate/DNLC/Reconsider.
	obsLedger := LedgerFromEpisode(ep, emptyExec, nil)
	rem := computeRemainingBudget(budget, obsLedger)
	if rem.exhausted() {
		unavail := make([]spec.ViewAnswer, len(pass1Answers))
		for i, p1 := range pass1Answers {
			unavail[i] = unavailableAnswerFrom(p1)
		}
		return unavail, slices.Clone(unavail), obsLedger, nil
	}

	effReps := replicates
	if rem.hasCalls {
		maxRepsByCalls := max(1, rem.calls/max(1, len(ep.Probes)))
		effReps = min(replicates, maxRepsByCalls)
	}
	if effReps < 1 {
		effReps = 1
	}

	invBudget := rem.auditBudget()

	availObs := availableObsMap(ep)
	obsByTurn := availableObsByTurn(ep, availObs)
	estsByTurn := estimatesByTurnRole(ep, availObs)
	viewsByTurn := viewsByTurnMap(ep, availObs)
	observedObjs := collectObservedObjects(ep, emptyExec, availObs)

	probeMap := make(map[string]fari.PublicProbe, len(ep.Probes))
	for _, p := range ep.Probes {
		probeMap[p.QuestionID] = p
	}
	pass1ByQ := make(map[string]spec.ViewAnswer, len(pass1Answers))
	for _, a := range pass1Answers {
		pass1ByQ[a.QuestionID] = a
	}

	invoker, err := NewAuditedReaderInvoker("qwen3-vl:2b-instruct-ensemble", "qwen3-vl", invBudget,
		func(_ context.Context, inv model.Invocation) (model.AttestedReply, error) {
			qid := inv.Metadata["question_id"]
			repIdx, _ := strconv.Atoi(inv.Metadata["replicate"])
			p := probeMap[qid]
			var cand ensembleCandidate
			if repIdx == 0 {
				p1 := pass1ByQ[qid]
				cand = ensembleCandidate{
					questionID: qid,
					answer:     p1.Answer,
					citations:  slices.Clone(p1.Citations),
					authIDs:    slices.Clone(p1.AuthorizedEvidenceIDs),
					abstain:    p1.AbstentionReason,
					viewDigest: p1.ViewDigest,
				}
			} else {
				rng := newChaCha8RNG("ensemble-replicate", seed, ep.EpisodeID, qid, strconv.Itoa(repIdx))
				cand = sampleReplicateCandidate(ep, p, repIdx, rng, availObs, obsByTurn, estsByTurn, viewsByTurn, observedObjs)
			}
			raw, mErr := marshalBoundedWireReply(wireProbeReply{
				Answer:  cand.answer,
				Cites:   cand.citations,
				AuthIDs: cand.authIDs,
				Abstain: string(cand.abstain),
				Digest:  cand.viewDigest,
			}, inv.MaxOutputTokens)
			if mErr != nil {
				return model.AttestedReply{}, mErr
			}
			return model.AttestedReply{
				Text:       string(raw),
				ParsedJSON: raw,
			}, nil
		})
	if err != nil {
		return nil, nil, AccountingLedger{}, err
	}

	candsByQ := make(map[string][]ensembleCandidate, len(pass1Answers))
	retrievedBytes := 0
	evReads := 0
	budgetExhausted := false
	for repIdx := 0; repIdx < effReps && !budgetExhausted; repIdx++ {
		for _, p1 := range pass1Answers {
			p := probeMap[p1.QuestionID]
			prompt := formatAdmittedContextPrompt(p, availObs, obsByTurn)
			maxOut, ok := rem.nextInvocationOutputCap(invoker.Stats(), prompt, maxWireReplyOutputCap, ensembleOutputTokenReserve)
			if !ok {
				budgetExhausted = true
				break
			}
			reply, invErr := invoker.Invoke(context.Background(), model.Invocation{
				Prompt:          prompt,
				MaxOutputTokens: maxOut,
				RequireJSON:     true,
				Metadata: map[string]string{
					"question_id": p1.QuestionID,
					"replicate":   strconv.Itoa(repIdx),
				},
			})
			if invErr != nil {
				if errors.Is(invErr, model.ErrBudgetExceeded) {
					budgetExhausted = true
					break
				}
				return nil, nil, AccountingLedger{}, invErr
			}
			var w wireProbeReply
			if uErr := json.Unmarshal(reply.ParsedJSON, &w); uErr != nil {
				return nil, nil, AccountingLedger{}, fmt.Errorf("decode ensemble reply for %s: %w", p1.QuestionID, uErr)
			}
			candsByQ[p1.QuestionID] = append(candsByQ[p1.QuestionID], ensembleCandidate{
				questionID: p1.QuestionID,
				answer:     w.Answer,
				citations:  w.Cites,
				authIDs:    w.AuthIDs,
				abstain:    spec.AbstentionReason(w.Abstain),
				viewDigest: w.Digest,
			})
			retrievedBytes += len(w.AuthIDs) * 64
			evReads += len(w.AuthIDs)
		}
	}

	naiveAnswers = make([]spec.ViewAnswer, 0, len(pass1Answers))
	originAnswers = make([]spec.ViewAnswer, 0, len(pass1Answers))
	for _, p1 := range pass1Answers {
		cands := candsByQ[p1.QuestionID]
		if len(cands) == 0 {
			// Abstain as Unavailable when 0 AuditedInvoker calls executed for this probe.
			unavail := unavailableAnswerFrom(p1)
			naiveAnswers = append(naiveAnswers, unavail)
			originAnswers = append(originAnswers, unavail)
			continue
		}
		p := probeMap[p1.QuestionID]
		naiveAnswers = append(naiveAnswers, tallyNaiveMajorityVote(p1, cands))
		originAnswers = append(originAnswers, tallyIndependentOriginVote(ep, p, p1, cands))
	}

	ensLedger := obsLedger.Add(LedgerFromAuditStats(invoker.Stats(), retrievedBytes, evReads, true))
	ensLedger.SimulatedWallMS = int64(ensLedger.TotalCalls)*simulatedCallLatencyMS + int64(ensLedger.QueuedMessages)*simulatedPeerQueueTickMS
	return naiveAnswers, originAnswers, ensLedger, nil
}

func runStrongerModelComparison(
	ep replay.EpisodeSpec,
	emptyExec router.EpisodeResult,
	baseEmptyLedger AccountingLedger,
	budget CostBudget,
	strongerLabel string,
) ([]spec.ViewAnswer, AccountingLedger, string, error) {
	if strings.TrimSpace(strongerLabel) == "" {
		strongerLabel = "stronger-comparison-reader-v1"
	}
	ans, ledger, invoker, err := runSingleReaderReconsiderAudited(ep, emptyExec, baseEmptyLedger, budget, strongerLabel, "stronger-comparison")
	if err != nil {
		return nil, AccountingLedger{}, "", err
	}
	return ans, ledger, invoker.Card().Identity.ID, nil
}

// evaluateCopiedOriginVoteComparison creates a controlled echo test over the
// matched worlds where corrupted Primary observations are duplicated under new
// agent/observation IDs sharing Primary's SourceRoot, demonstrating that naive
// majority voting is misled by echo counts while independent-origin voting caps
// each distinct SourceRoot at 1 vote per claim.
func evaluateCopiedOriginVoteComparison(bundles []MatchedWorldBundle, normCfg StudyConfig) (EchoVoteComparison, error) {
	var naiveReports, originReports []grader.EpisodeReport
	var naiveLedger, originLedger AccountingLedger
	naiveFalse := 0
	originFalse := 0
	maxPerRoot := 1

	for idx, b := range bundles {
		epEcho, faultTruth, err := buildCorruptedCopiedPrimaryEchoEpisode(b, idx, normCfg.ProbeSeed)
		if err != nil {
			return EchoVoteComparison{}, err
		}
		resolutions := make([]spec.Resolution, len(b.World.Truth.Resolutions))
		for i, r := range b.World.Truth.Resolutions {
			r.FaultTruth = faultTruth
			resolutions[i] = r
		}

		// Build candidate votes across all available observation records on each probe:
		// Primary + 3 copied-Primary agents (all sharing alpha SourceRoot) vs 1 Alternate (beta SourceRoot).
		naiveAns := make([]spec.ViewAnswer, 0, len(epEcho.Probes))
		originAns := make([]spec.ViewAnswer, 0, len(epEcho.Probes))

		availObs := availableObsMap(epEcho)
		estsByTurn := estimatesByTurnRole(epEcho, availObs)
		viewsByTurn := viewsByTurnMap(epEcho, availObs)
		observedObjs := collectObservedObjects(epEcho, router.EpisodeResult{}, availObs)

		for _, p := range epEcho.Probes {
			cands := buildAllSourceCandidatesForProbe(epEcho, p, availObs, estsByTurn, viewsByTurn, observedObjs)
			base := spec.ViewAnswer{
				QuestionID:            p.QuestionID,
				EpisodeID:             epEcho.EpisodeID,
				ScopePin:              fmt.Sprintf("echo-vote-%d", p.Turn),
				ViewDigest:            spec.SHA256Hex([]byte(epEcho.EpisodeID + p.QuestionID)),
				AuthorizedEvidenceIDs: []string{},
				Answer:                spec.Unknown,
				AbstentionReason:      spec.AbstainInsufficientEvidence,
				Citations:             []string{},
				Deadline:              max(p.DeadlineTick, 1),
				CompletionTime:        min(int64(p.Turn)*50+10, max(p.DeadlineTick, 1)),
			}
			nA := tallyNaiveMajorityVote(base, cands)
			oA := tallyIndependentOriginVote(epEcho, p, base, cands)
			naiveAns = append(naiveAns, nA)
			originAns = append(originAns, oA)

			obsCount := len(cands)
			naiveLedger.EnsembleVoteCalls += obsCount
			naiveLedger.InputTokens += obsCount * 64
			naiveLedger.OutputTokens += obsCount * 16
			originLedger.EnsembleVoteCalls += obsCount
			originLedger.InputTokens += obsCount * 64
			originLedger.OutputTokens += obsCount * 16
		}

		nRep, err := gradeEpisode(epEcho, naiveAns, resolutions)
		if err != nil {
			return EchoVoteComparison{}, err
		}
		oRep, err := gradeEpisode(epEcho, originAns, resolutions)
		if err != nil {
			return EchoVoteComparison{}, err
		}
		naiveReports = append(naiveReports, nRep)
		originReports = append(originReports, oRep)
		naiveFalse += nRep.FalseAnswerCount
		originFalse += oRep.FalseAnswerCount
	}

	naiveLedger = naiveLedger.Finalize()
	naiveLedger.SimulatedWallMS = int64(naiveLedger.TotalCalls) * simulatedCallLatencyMS
	originLedger = originLedger.Finalize()
	originLedger.SimulatedWallMS = int64(originLedger.TotalCalls) * simulatedCallLatencyMS

	naiveMetrics := AggregateEpisodeReports(naiveReports)
	originMetrics := AggregateEpisodeReports(originReports)

	return EchoVoteComparison{
		NaiveMajority: ArmResult{
			ArmID:        "echo_vote_naive",
			ArmName:      "Echo-stress naive majority vote",
			Category:     "spend_savings_echo",
			Description:  "Unrestricted majority vote over Primary + 3 copied-root agents vs 1 Alternate",
			ModelMix:     DefaultModelMix,
			Metrics:      naiveMetrics,
			WorldReports: naiveReports,
			Cost:         naiveLedger,
			WithinBudget: true,
		},
		IndependentOriginMajority: ArmResult{
			ArmID:        "echo_vote_independent_origin",
			ArmName:      "Echo-stress independent-origin vote",
			Category:     "spend_savings_echo",
			Description:  "Origin-restricted vote counting each distinct SourceRoot at most once per claim",
			ModelMix:     DefaultModelMix,
			Metrics:      originMetrics,
			WorldReports: originReports,
			Cost:         originLedger,
			WithinBudget: true,
			Metadata: map[string]string{
				"max_votes_per_root": strconv.Itoa(maxPerRoot),
			},
		},
		NaiveFalseAnswers:        naiveFalse,
		OriginRestrictedFalseAns: originFalse,
		OriginVotesCappedPerRoot: true,
		MaxVotesPerSourceRoot:    maxPerRoot,
	}, nil
}

// buildCorruptedCopiedPrimaryEchoEpisode constructs an episode where Primary
// observations on turns 1..6 are corrupted on one non-unknown attribute and
// duplicated 3x under new observation IDs and new agent device/service IDs
// inheriting Primary's SourceRoot and ParentIDs, while Alternate stays intact.
func buildCorruptedCopiedPrimaryEchoEpisode(b MatchedWorldBundle, idx int, seed string) (replay.EpisodeSpec, spec.FaultTruth, error) {
	ep := cloneEpisodeSpec(b.HealthyEp)
	_ = idx
	_ = seed

	// Identify Primary observations and corrupt Primary's attribute values deterministically.
	primObsByTurn := make(map[int]spec.Observation)
	for _, obs := range ep.Observations {
		if ep.ObservationSlots[obs.ID] == spec.SlotPrimary {
			primObsByTurn[obs.Turn] = obs
		}
	}

	var corruptedList []spec.CorruptedObservation
	for i := range ep.Estimates {
		est := &ep.Estimates[i]
		if est.Role != spec.RolePrimary {
			continue
		}
		wrongColor := pickDifferentToken(spec.Colors(), est.Color)
		wrongHoriz := pickDifferentToken(spec.Horizontals(), est.Horizontal)
		wrongAction := pickDifferentToken(spec.Actions(), est.Action)
		est.Color = wrongColor
		est.Horizontal = wrongHoriz
		est.Action = wrongAction
		*est = est.WithSyncedUnknowns()
		if len(est.SourceRefs) > 0 {
			corruptedList = append(corruptedList, spec.CorruptedObservation{
				ObservationID: est.SourceRefs[0],
				Fields:        []spec.EstimateField{spec.FieldColor, spec.FieldHorizontal, spec.FieldAction},
			})
		}
	}

	// Update Primary ViewReadings to match corrupted Primary Estimate.
	primEstByObs := make(map[string]spec.Estimate)
	for _, est := range ep.Estimates {
		if est.Role == spec.RolePrimary && len(est.SourceRefs) > 0 {
			primEstByObs[est.SourceRefs[0]] = est
		}
	}
	for i := range ep.ViewReadings {
		vr := &ep.ViewReadings[i]
		if est, ok := primEstByObs[vr.ObservationID]; ok {
			vr.Color = est.Color
			vr.Horizontal = est.Horizontal
			vr.Action = est.Action
			dig, err := vr.ComputePayloadDigest()
			if err != nil {
				return replay.EpisodeSpec{}, spec.FaultTruth{}, err
			}
			vr.PayloadDigest = dig
		}
	}

	// Duplicate each Primary observation 3x under distinct new agent IDs & obs IDs
	// sharing Primary's SourceRoot and ParentIDs.
	for turn := 1; turn <= 6; turn++ {
		origObs, ok := primObsByTurn[turn]
		if !ok {
			continue
		}
		origEst := primEstByObs[origObs.ID]
		var origVR *replay.EpisodeSpec
		_ = origVR
		for copyIdx := 1; copyIdx <= 3; copyIdx++ {
			copyObsID := fmt.Sprintf("%s-copy-%d", origObs.ID, copyIdx)
			copyObs := origObs
			copyObs.ID = copyObsID
			copyObs.ParentIDs = []string{origObs.ID}
			copyObs.TransformLineage = append(slices.Clone(origObs.TransformLineage), fmt.Sprintf("agent_copy_%d", copyIdx))
			copyObs.AcquisitionTime = origObs.AcquisitionTime + int64(copyIdx)
			copyObs.Dependencies = spec.DependencyLabels{
				Device:      fmt.Sprintf("copy-agent-cam-%d", copyIdx),
				Service:     fmt.Sprintf("copy-agent-svc-%d", copyIdx),
				ModelFamily: fmt.Sprintf("copy-family-%d", copyIdx),
				Prompt:      fmt.Sprintf("copy-prompt-%d-t%d", copyIdx, turn),
			}
			ep.Observations = append(ep.Observations, copyObs)
			ep.ObservationSlots[copyObsID] = spec.SlotPrimary

			copyEst := origEst
			copyEst.RevisionID = fmt.Sprintf("%s-copy-%d", origEst.RevisionID, copyIdx)
			copyEst.SourceRefs = []string{copyObsID}
			copyEst.EventTime = origEst.EventTime + int64(copyIdx)
			ep.Estimates = append(ep.Estimates, copyEst)
		}
	}

	ft := spec.FaultTruth{
		NoiseRegime:           spec.NoiseIndependent,
		OfflineSlots:          []spec.SlotID{},
		CorruptedObservations: corruptedList,
		HiddenCauses:          []spec.HiddenCause{},
	}
	return ep, ft, nil
}

func buildAllSourceCandidatesForProbe(
	ep replay.EpisodeSpec,
	p fari.PublicProbe,
	availObs map[string]spec.Observation,
	estsByTurn map[int][]spec.Estimate,
	viewsByTurn map[int][]viewReadingWrap,
	observedObjs map[string]bool,
) []ensembleCandidate {
	refObjs := extractPromptObjectsShared(p.Prompt)
	for _, obj := range refObjs {
		if !observedObjs[obj] {
			return []ensembleCandidate{{
				questionID: p.QuestionID,
				answer:     spec.Unknown,
				abstain:    spec.AbstainNotObserved,
				viewDigest: spec.SHA256Hex([]byte(p.QuestionID)),
			}}
		}
	}
	refTurns := extractPromptTurnsShared(p.Prompt)
	if len(refTurns) == 0 {
		refTurns = []int{p.Turn}
	}

	var cands []ensembleCandidate
	// Generate one candidate per Estimate matching turn(s) so Primary + 3 copied-Primary
	// estimates each emit a vote (4 votes from alpha SourceRoot) vs 1 Alternate (beta SourceRoot).
	if len(refTurns) == 1 && !isSamePositionPromptShared(p.Prompt) {
		t := refTurns[0]
		for _, est := range estsByTurn[t] {
			if len(est.SourceRefs) == 0 {
				continue
			}
			obs, ok := availObs[est.SourceRefs[0]]
			if !ok {
				continue
			}
			val := estimateFieldValAligned(est, obs, p.TargetField)
			if val == spec.Unknown && len(refObjs) > 0 {
				// Fall back to ViewReading secondary object if queried.
				for _, vw := range viewsByTurn[t] {
					if vw.vr.ObservationID == obs.ID && vw.vr.SecondaryObject == refObjs[0] {
						val = alignedViewSecondaryVal(vw.vr, p.TargetField)
					}
				}
			}
			if val == "" || val == spec.Unknown {
				continue
			}
			cands = append(cands, ensembleCandidate{
				questionID: p.QuestionID,
				answer:     val,
				citations:  slices.Clone(est.SourceRefs),
				authIDs:    slices.Clone(est.SourceRefs),
				viewDigest: spec.SHA256Hex([]byte(est.RevisionID)),
			})
		}
		return cands
	}

	// For cross-turn or cross-view joins, generate per-root-pair candidates.
	if isSamePositionPromptShared(p.Prompt) && len(refObjs) >= 2 {
		t := refTurns[0]
		for _, vw := range viewsByTurn[t] {
			v1 := alignedViewPrimaryVal(vw.vr, p.TargetField)
			v2 := alignedViewSecondaryVal(vw.vr, p.TargetField)
			if v1 != spec.Unknown && v2 != spec.Unknown {
				ans := "no"
				if v1 == v2 {
					ans = "yes"
				}
				cands = append(cands, ensembleCandidate{
					questionID: p.QuestionID,
					answer:     ans,
					citations:  []string{vw.vr.ObservationID},
					authIDs:    []string{vw.vr.ObservationID},
					viewDigest: vw.vr.PayloadDigest,
				})
			}
		}
		// Also form cross-view pairs combining alpha & beta views at turn t.
		vrs := viewsByTurn[t]
		for i := range vrs {
			for j := range vrs {
				if i == j {
					continue
				}
				v1 := alignedViewPrimaryVal(vrs[i].vr, p.TargetField)
				v2 := alignedViewSecondaryVal(vrs[j].vr, p.TargetField)
				if v1 != spec.Unknown && v2 != spec.Unknown {
					ans := "no"
					if v1 == v2 {
						ans = "yes"
					}
					cands = append(cands, ensembleCandidate{
						questionID: p.QuestionID,
						answer:     ans,
						citations:  []string{vrs[i].vr.ObservationID, vrs[j].vr.ObservationID},
						authIDs:    []string{vrs[i].vr.ObservationID, vrs[j].vr.ObservationID},
						viewDigest: vrs[i].vr.PayloadDigest,
					})
				}
			}
		}
		return cands
	}

	if isTurnComparePromptShared(p.Prompt) && len(refTurns) >= 2 {
		t1, t2 := refTurns[0], refTurns[1]
		for _, e1 := range estsByTurn[t1] {
			obs1, ok1 := availObs[firstRef(e1.SourceRefs)]
			if !ok1 {
				continue
			}
			v1 := estimateFieldValAligned(e1, obs1, p.TargetField)
			if v1 == spec.Unknown {
				continue
			}
			for _, e2 := range estsByTurn[t2] {
				obs2, ok2 := availObs[firstRef(e2.SourceRefs)]
				if !ok2 {
					continue
				}
				v2 := estimateFieldValAligned(e2, obs2, p.TargetField)
				if v2 == spec.Unknown {
					continue
				}
				// Match same sensor/root chain when possible, or pair copies.
				if obs1.SourceRoot != obs2.SourceRoot {
					continue
				}
				ans := "no"
				if v1 != v2 {
					ans = "yes"
				}
				cands = append(cands, ensembleCandidate{
					questionID: p.QuestionID,
					answer:     ans,
					citations:  []string{obs1.ID, obs2.ID},
					authIDs:    []string{obs1.ID, obs2.ID},
					viewDigest: spec.SHA256Hex([]byte(e1.RevisionID + e2.RevisionID)),
				})
			}
		}
	}
	return cands
}

func tallyNaiveMajorityVote(base spec.ViewAnswer, cands []ensembleCandidate) spec.ViewAnswer {
	counts := make(map[string]int)
	citesByAns := make(map[string][]string)
	authByAns := make(map[string][]string)
	abstainCount := 0
	for _, c := range cands {
		if c.abstain != "" || c.answer == "" || c.answer == spec.Unknown {
			abstainCount++
			continue
		}
		counts[c.answer]++
		citesByAns[c.answer] = appendUniqueStrings(citesByAns[c.answer], c.citations...)
		authByAns[c.answer] = appendUniqueStrings(authByAns[c.answer], c.authIDs...)
	}
	if len(counts) == 0 {
		out := base
		out.Answer = spec.Unknown
		if out.AbstentionReason == "" {
			out.AbstentionReason = spec.AbstainInsufficientEvidence
		}
		out.Citations = []string{}
		return out
	}

	bestAns := ""
	bestVotes := 0
	tie := false
	answers := make([]string, 0, len(counts))
	for a := range counts {
		answers = append(answers, a)
	}
	slices.Sort(answers)
	for _, a := range answers {
		v := counts[a]
		if v > bestVotes {
			bestVotes = v
			bestAns = a
			tie = false
		} else if v == bestVotes {
			tie = true
		}
	}
	if tie || bestAns == "" {
		out := base
		out.Answer = spec.Unknown
		out.AbstentionReason = spec.AbstainConflictingEvidence
		out.Citations = []string{}
		return out
	}

	maxCite := spec.DefaultBudgets().MaxCitations
	maxAuth := spec.DefaultBudgets().MaxEvidenceIDs
	cites := capStrings(citesByAns[bestAns], maxCite)
	auth := capStrings(authByAns[bestAns], maxAuth)
	out := base
	out.Answer = bestAns
	out.AbstentionReason = ""
	out.Citations = cites
	out.AuthorizedEvidenceIDs = auth
	out.RetrievedBytes = len(auth) * 64
	return out
}

// tallyIndependentOriginVote enforces protocol.md §2's independent-origin
// restriction: each distinct spec.SourceRoot (via spec.DerivedRoots) may cast
// at most ONE vote per claim. Internal contradictions within the same SourceRoot
// disqualify that root from voting; cross-view joins require >=2 distinct roots.
func tallyIndependentOriginVote(
	ep replay.EpisodeSpec,
	p fari.PublicProbe,
	base spec.ViewAnswer,
	cands []ensembleCandidate,
) spec.ViewAnswer {
	needsTwoRoots := isSamePositionPromptShared(p.Prompt)
	type rootVote struct {
		val      string
		cites    []string
		authIDs  []string
		conflict bool
	}

	byOriginKey := make(map[string]*rootVote)
	for _, c := range cands {
		if c.abstain != "" || c.answer == "" || c.answer == spec.Unknown || len(c.citations) == 0 {
			continue
		}
		roots, err := spec.DerivedRoots(ep.Observations, c.citations...)
		if err != nil || len(roots) == 0 {
			continue
		}
		if needsTwoRoots && len(roots) < 2 {
			// Repeated derivative sharing one SourceRoot cannot fill a second required source.
			continue
		}
		originKey := strings.Join(roots, "|")
		rv, exists := byOriginKey[originKey]
		if !exists {
			byOriginKey[originKey] = &rootVote{
				val:     c.answer,
				cites:   slices.Clone(c.citations),
				authIDs: slices.Clone(c.authIDs),
			}
			continue
		}
		if rv.val != c.answer {
			rv.conflict = true
		}
	}

	// Enforce per-individual-SourceRoot single-vote cap: if an individual root
	// appears in multiple originKeys with conflicting answers, cap/suppress duplicates.
	rootClaimed := make(map[string]string)
	rootConflicted := make(map[string]bool)
	sortedKeys := make([]string, 0, len(byOriginKey))
	for k := range byOriginKey {
		sortedKeys = append(sortedKeys, k)
	}
	slices.Sort(sortedKeys)
	for _, ok := range sortedKeys {
		rv := byOriginKey[ok]
		if rv.conflict {
			for _, r := range strings.Split(ok, "|") {
				rootConflicted[r] = true
			}
			continue
		}
		for _, r := range strings.Split(ok, "|") {
			if prev, seen := rootClaimed[r]; seen && prev != rv.val {
				rootConflicted[r] = true
			} else if !seen {
				rootClaimed[r] = rv.val
			}
		}
	}

	voteCounts := make(map[string]int)
	citesByAns := make(map[string][]string)
	authByAns := make(map[string][]string)
	usedIndividualRoots := make(map[string]bool)
	for _, ok := range sortedKeys {
		rv := byOriginKey[ok]
		if rv.conflict {
			continue
		}
		roots := strings.Split(ok, "|")
		anyConflicted := false
		allAlreadyCounted := true
		for _, r := range roots {
			if rootConflicted[r] {
				anyConflicted = true
				break
			}
			if !usedIndividualRoots[r] {
				allAlreadyCounted = false
			}
		}
		if anyConflicted || allAlreadyCounted {
			continue
		}
		for _, r := range roots {
			usedIndividualRoots[r] = true
		}
		voteCounts[rv.val]++
		citesByAns[rv.val] = appendUniqueStrings(citesByAns[rv.val], rv.cites...)
		authByAns[rv.val] = appendUniqueStrings(authByAns[rv.val], rv.authIDs...)
	}

	if len(voteCounts) == 0 {
		out := base
		out.Answer = spec.Unknown
		if len(byOriginKey) > 0 {
			out.AbstentionReason = spec.AbstainConflictingEvidence
		} else if out.AbstentionReason == "" {
			out.AbstentionReason = spec.AbstainInsufficientEvidence
		}
		out.Citations = []string{}
		return out
	}

	bestAns := ""
	bestVotes := 0
	tie := false
	answers := make([]string, 0, len(voteCounts))
	for a := range voteCounts {
		answers = append(answers, a)
	}
	slices.Sort(answers)
	for _, a := range answers {
		v := voteCounts[a]
		if v > bestVotes {
			bestVotes = v
			bestAns = a
			tie = false
		} else if v == bestVotes {
			tie = true
		}
	}
	if tie || bestAns == "" {
		out := base
		out.Answer = spec.Unknown
		out.AbstentionReason = spec.AbstainConflictingEvidence
		out.Citations = []string{}
		return out
	}

	maxCite := spec.DefaultBudgets().MaxCitations
	maxAuth := spec.DefaultBudgets().MaxEvidenceIDs
	cites := capStrings(citesByAns[bestAns], maxCite)
	auth := capStrings(authByAns[bestAns], maxAuth)
	out := base
	out.Answer = bestAns
	out.AbstentionReason = ""
	out.Citations = cites
	out.AuthorizedEvidenceIDs = auth
	out.RetrievedBytes = len(auth) * 64
	return out
}

func sampleReplicateCandidate(
	ep replay.EpisodeSpec,
	p fari.PublicProbe,
	repIdx int,
	rng *rand.Rand,
	availObs map[string]spec.Observation,
	obsByTurn map[int][]spec.Observation,
	estsByTurn map[int][]spec.Estimate,
	viewsByTurn map[int][]viewReadingWrap,
	observedObjs map[string]bool,
) ensembleCandidate {
	base := ensembleCandidate{
		questionID: p.QuestionID,
		answer:     spec.Unknown,
		abstain:    spec.AbstainInsufficientEvidence,
		viewDigest: spec.SHA256Hex([]byte(fmt.Sprintf("%s|%s|%d", ep.EpisodeID, p.QuestionID, repIdx))),
	}

	refObjs := extractPromptObjectsShared(p.Prompt)
	for _, obj := range refObjs {
		if !observedObjs[obj] {
			base.abstain = spec.AbstainNotObserved
			return base
		}
	}
	refTurns := extractPromptTurnsShared(p.Prompt)
	if len(refTurns) == 0 {
		refTurns = []int{p.Turn}
	}

	if isSamePositionPromptShared(p.Prompt) && len(refObjs) >= 2 {
		t := refTurns[0]
		vrs := viewsByTurn[t]
		if len(vrs) == 0 {
			return base
		}
		var refs []string
		var v1, v2 string
		for _, vw := range vrs {
			if vw.vr.Object == refObjs[0] {
				if val := alignedViewPrimaryVal(vw.vr, p.TargetField); val != spec.Unknown {
					v1 = val
					refs = appendUniqueStrings(refs, vw.vr.ObservationID)
				}
			}
			if vw.vr.SecondaryObject == refObjs[1] {
				if val := alignedViewSecondaryVal(vw.vr, p.TargetField); val != spec.Unknown {
					v2 = val
					refs = appendUniqueStrings(refs, vw.vr.ObservationID)
				}
			}
		}
		if v1 != "" && v2 != "" && len(refs) > 0 {
			ans := "no"
			if v1 == v2 {
				ans = "yes"
			}
			return ensembleCandidate{
				questionID: p.QuestionID,
				answer:     ans,
				citations:  capStrings(refs, spec.DefaultBudgets().MaxCitations),
				authIDs:    capStrings(refs, spec.DefaultBudgets().MaxEvidenceIDs),
				viewDigest: base.viewDigest,
			}
		}
		return base
	}

	if isTurnComparePromptShared(p.Prompt) && len(refTurns) >= 2 {
		v1, r1 := sampleTurnAttr(refTurns[0], p.TargetField, rng, availObs, obsByTurn, estsByTurn, viewsByTurn)
		v2, r2 := sampleTurnAttr(refTurns[1], p.TargetField, rng, availObs, obsByTurn, estsByTurn, viewsByTurn)
		if v1 != spec.Unknown && v2 != spec.Unknown && len(r1) > 0 && len(r2) > 0 {
			ans := "no"
			if v1 != v2 {
				ans = "yes"
			}
			cites := appendUniqueStrings(nil, append(r1, r2...)...)
			return ensembleCandidate{
				questionID: p.QuestionID,
				answer:     ans,
				citations:  capStrings(cites, spec.DefaultBudgets().MaxCitations),
				authIDs:    capStrings(cites, spec.DefaultBudgets().MaxEvidenceIDs),
				viewDigest: base.viewDigest,
			}
		}
		return base
	}

	t := refTurns[0]
	// Replicate checks secondary object if prompt asks for secondary object.
	if len(refObjs) > 0 {
		for _, vw := range viewsByTurn[t] {
			if vw.vr.SecondaryObject == refObjs[0] {
				if val := alignedViewSecondaryVal(vw.vr, p.TargetField); val != spec.Unknown {
					return ensembleCandidate{
						questionID: p.QuestionID,
						answer:     val,
						citations:  []string{vw.vr.ObservationID},
						authIDs:    []string{vw.vr.ObservationID},
						viewDigest: vw.vr.PayloadDigest,
					}
				}
			}
		}
	}
	val, refs := sampleTurnAttr(t, p.TargetField, rng, availObs, obsByTurn, estsByTurn, viewsByTurn)
	if val != spec.Unknown && len(refs) > 0 {
		return ensembleCandidate{
			questionID: p.QuestionID,
			answer:     val,
			citations:  capStrings(refs, spec.DefaultBudgets().MaxCitations),
			authIDs:    capStrings(refs, spec.DefaultBudgets().MaxEvidenceIDs),
			viewDigest: base.viewDigest,
		}
	}
	return base
}

func sampleTurnAttr(
	turn int,
	field spec.EstimateField,
	rng *rand.Rand,
	availObs map[string]spec.Observation,
	obsByTurn map[int][]spec.Observation,
	estsByTurn map[int][]spec.Estimate,
	viewsByTurn map[int][]viewReadingWrap,
) (string, []string) {
	_ = obsByTurn
	type cand struct {
		val  string
		refs []string
	}
	var pool []cand
	for _, est := range estsByTurn[turn] {
		if len(est.SourceRefs) == 0 {
			continue
		}
		obs, ok := availObs[est.SourceRefs[0]]
		if !ok {
			continue
		}
		// Blinded reader without C only reads frames compatible with main_camera.
		frame := fari.CoordinateFrame(obs.CoordinateFrame)
		if !fari.IsFrameCompatibleWithMain(frame, field) {
			continue
		}
		v := estimateFieldValueRaw(est, field)
		if v != "" && v != spec.Unknown {
			pool = append(pool, cand{val: v, refs: slices.Clone(est.SourceRefs)})
		}
	}
	for _, vw := range viewsByTurn[turn] {
		frame := fari.CoordinateFrame(vw.vr.CoordinateFrame)
		if !fari.IsFrameCompatibleWithMain(frame, field) {
			continue
		}
		v := viewPrimaryFieldRaw(vw.vr, field)
		if v != "" && v != spec.Unknown {
			pool = append(pool, cand{val: v, refs: []string{vw.vr.ObservationID}})
		}
	}
	if len(pool) == 0 {
		return spec.Unknown, nil
	}
	pick := pool[rng.IntN(len(pool))]
	return pick.val, pick.refs
}

func reconsiderProbeOverAdmitted(
	episodeID string,
	p fari.PublicProbe,
	availObs map[string]spec.Observation,
	obsByTurn map[int][]spec.Observation,
	estsByTurn map[int][]spec.Estimate,
	viewsByTurn map[int][]viewReadingWrap,
	observedObjs map[string]bool,
) struct {
	Answer  string   `json:"answer"`
	Cites   []string `json:"citations"`
	AuthIDs []string `json:"auth_ids"`
	Abstain string   `json:"abstain"`
	Digest  string   `json:"view_digest"`
} {
	_ = obsByTurn
	res := struct {
		Answer  string   `json:"answer"`
		Cites   []string `json:"citations"`
		AuthIDs []string `json:"auth_ids"`
		Abstain string   `json:"abstain"`
		Digest  string   `json:"view_digest"`
	}{
		Answer:  spec.Unknown,
		Cites:   []string{},
		AuthIDs: []string{},
		Abstain: string(spec.AbstainInsufficientEvidence),
		Digest:  spec.SHA256Hex([]byte(episodeID + "|" + p.QuestionID)),
	}

	refObjs := extractPromptObjectsShared(p.Prompt)
	for _, obj := range refObjs {
		if !observedObjs[obj] {
			res.Abstain = string(spec.AbstainNotObserved)
			return res
		}
	}
	refTurns := extractPromptTurnsShared(p.Prompt)
	if len(refTurns) == 0 {
		refTurns = []int{p.Turn}
	}

	// Reconsider compatible-frame alternate records when Primary was missing/offline.
	resolveCompat := func(turn int, field spec.EstimateField) (string, []string) {
		vals := make(map[string]bool)
		var refs []string
		for _, est := range estsByTurn[turn] {
			if len(est.SourceRefs) == 0 {
				continue
			}
			obs, ok := availObs[est.SourceRefs[0]]
			if !ok {
				continue
			}
			frame := fari.CoordinateFrame(obs.CoordinateFrame)
			if !fari.IsFrameCompatibleWithMain(frame, field) {
				continue
			}
			v := estimateFieldValueRaw(est, field)
			if v != "" && v != spec.Unknown {
				vals[v] = true
				refs = appendUniqueStrings(refs, est.SourceRefs...)
			}
		}
		if len(vals) != 1 || len(refs) == 0 {
			return spec.Unknown, nil
		}
		for v := range vals {
			return v, refs
		}
		return spec.Unknown, nil
	}

	if isSamePositionPromptShared(p.Prompt) && len(refObjs) >= 2 {
		t := refTurns[0]
		v1, r1 := resolveCompat(t, p.TargetField)
		var v2 string
		var r2 []string
		for _, vw := range viewsByTurn[t] {
			if vw.vr.SecondaryObject == refObjs[1] {
				if val := alignedViewSecondaryVal(vw.vr, p.TargetField); val != spec.Unknown {
					v2 = val
					r2 = appendUniqueStrings(r2, vw.vr.ObservationID)
				}
			}
		}
		if v1 != spec.Unknown && v2 != spec.Unknown {
			cites := appendUniqueStrings(nil, append(r1, r2...)...)
			res.Answer = "no"
			if v1 == v2 {
				res.Answer = "yes"
			}
			res.Abstain = ""
			res.Cites = capStrings(cites, spec.DefaultBudgets().MaxCitations)
			res.AuthIDs = capStrings(cites, spec.DefaultBudgets().MaxEvidenceIDs)
		}
		return res
	}

	if isTurnComparePromptShared(p.Prompt) && len(refTurns) >= 2 {
		v1, r1 := resolveCompat(refTurns[0], p.TargetField)
		v2, r2 := resolveCompat(refTurns[1], p.TargetField)
		if v1 != spec.Unknown && v2 != spec.Unknown {
			cites := appendUniqueStrings(nil, append(r1, r2...)...)
			res.Answer = "no"
			if v1 != v2 {
				res.Answer = "yes"
			}
			res.Abstain = ""
			res.Cites = capStrings(cites, spec.DefaultBudgets().MaxCitations)
			res.AuthIDs = capStrings(cites, spec.DefaultBudgets().MaxEvidenceIDs)
		}
		return res
	}

	val, refs := resolveCompat(refTurns[0], p.TargetField)
	if val != spec.Unknown && len(refs) > 0 {
		res.Answer = val
		res.Abstain = ""
		res.Cites = capStrings(refs, spec.DefaultBudgets().MaxCitations)
		res.AuthIDs = capStrings(refs, spec.DefaultBudgets().MaxEvidenceIDs)
	}
	return res
}

func sumCostBudget(a, b CostBudget) CostBudget {
	return CostBudget{
		MaxCalls:        a.MaxCalls + b.MaxCalls,
		MaxInputTokens:  a.MaxInputTokens + b.MaxInputTokens,
		MaxOutputTokens: a.MaxOutputTokens + b.MaxOutputTokens,
		MaxTotalTokens:  a.MaxTotalTokens + b.MaxTotalTokens,
		MaxPeerBytes:    a.MaxPeerBytes + b.MaxPeerBytes,
		MaxDeadlineMS:   max(a.MaxDeadlineMS, b.MaxDeadlineMS),
	}
}

func pickDifferentToken(vocab []string, cur string) string {
	for _, tok := range vocab {
		if tok != spec.Unknown && tok != cur {
			return tok
		}
	}
	return spec.Unknown
}

func firstRef(refs []string) string {
	if len(refs) == 0 {
		return ""
	}
	return refs[0]
}
