package visual

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
)

// HarnessConfig configures a Pkg 08 blinded fresh-reader panel run.
type HarnessConfig struct {
	TestdataRoot   string
	ExecutionMode  ExecutionMode // optional; auto-selected from probe if empty
	ProbeEndpoints []string
	HTTPClient     *http.Client
	AuditPolicy    model.AuditPolicy
	Clock          func() time.Time
}

// RunPanel executes both Experiment 1 (frozen reader vs varied evidence across
// original, horizontal, and review studies) and Experiment 2 (frozen evidence
// vs varied readers across disjoint FailureDomains), then scores all trials
// using the independent offline scorer.
func RunPanel(ctx context.Context, cfg HarnessConfig) (*PanelResult, error) {
	if ctx == nil {
		return nil, fmt.Errorf("%w: nil context", ErrInvalidConfig)
	}
	if strings.TrimSpace(cfg.TestdataRoot) == "" {
		return nil, fmt.Errorf("%w: testdata_root is required", ErrInvalidConfig)
	}
	if cfg.ExecutionMode != "" && !cfg.ExecutionMode.Valid() {
		return nil, fmt.Errorf("%w: unsupported execution_mode %q", ErrInvalidConfig, cfg.ExecutionMode)
	}

	archive, err := historical.LoadArchive(cfg.TestdataRoot)
	if err != nil {
		return nil, fmt.Errorf("load historical archive: %w", err)
	}

	probe := ProbeLocalQwen3(ctx, cfg.ProbeEndpoints, cfg.HTTPClient)

	mode := cfg.ExecutionMode
	if mode == "" {
		if probe.Reachable {
			mode = ModeLiveCPUQwen3
		} else {
			mode = ModeArchivedFixture
		}
	}
	phase := PhasePilot
	if mode == ModeLiveCPUQwen3 && probe.Reachable {
		phase = PhaseConfirmation
	}

	clock := cfg.Clock
	if clock == nil {
		clock = func() time.Time {
			return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
		}
	}
	policy := cfg.AuditPolicy
	if policy.DefaultTimeout == 0 {
		policy.DefaultTimeout = 10 * time.Second
	}
	policy.EnforceCapabilities = true

	dir, frozenCard, err := buildReaderDirectory(mode, probe)
	if err != nil {
		return nil, err
	}

	conflicts := detectCommonSourceConflicts(dir.List())

	// Experiment 1: Frozen reader vs varied evidence (original, horizontal, review).
	var frozenTrials []TrialRecord
	for _, studyID := range historical.AllStudies() {
		st := archive.Studies[studyID]
		memByHW := indexMemories(st)
		archivedRecalls := indexRecalls(st.Recalls)
		arms := []string{"qwen", "luna", "oracle", "empty"}

		for _, arm := range arms {
			frozenInvoker, err := buildInvokerForCard(frozenCard, mode, probe, st, arm, cfg.HTTPClient, policy, clock)
			if err != nil {
				return nil, fmt.Errorf("build frozen reader invoker for %s/%s: %w", studyID, arm, err)
			}
			for _, h := range st.Histories {
				mem := resolveMemoryArm(memByHW, h, arm)
				for idx, p := range h.Probes {
					probeNum := idx + 1
					tr, err := runSingleTrial(
						ctx,
						"frozen_reader_varied_evidence",
						studyID,
						arm,
						h,
						probeNum,
						p,
						mem,
						frozenCard,
						frozenInvoker,
						mode,
						archivedRecalls[recallKey{h.ID, probeNum, arm}].RequestSHA256,
					)
					if err != nil {
						return nil, err
					}
					frozenTrials = append(frozenTrials, tr)
				}
			}
		}
	}

	// Experiment 2: Frozen evidence vs varied readers across strictly disjoint FailureDomains.
	req := model.ModelRequirement{
		Capabilities: []model.Capability{
			model.CapabilityText,
			model.CapabilityStructuredJSON,
		},
		RequireJSON: true,
	}
	diverseCards, err := dir.SelectDiverseSet(req, 3)
	if err != nil {
		return nil, fmt.Errorf("select diverse reader set: %w", err)
	}

	origStudy := archive.Studies[historical.StudyOriginal]
	origMemByHW := indexMemories(origStudy)
	origRecalls := indexRecalls(origStudy.Recalls)
	const frozenArm = "luna"

	var variedTrials []TrialRecord
	for _, card := range diverseCards {
		readerMode := modeForVariedCard(card, mode)
		invoker, err := buildInvokerForCard(card, readerMode, probe, origStudy, frozenArm, cfg.HTTPClient, policy, clock)
		if err != nil {
			return nil, fmt.Errorf("build varied reader %s: %w", card.Identity.ID, err)
		}
		for _, h := range origStudy.Histories {
			mem := resolveMemoryArm(origMemByHW, h, frozenArm)
			for idx, p := range h.Probes {
				probeNum := idx + 1
				tr, err := runSingleTrial(
					ctx,
					"frozen_evidence_varied_readers",
					historical.StudyOriginal,
					frozenArm,
					h,
					probeNum,
					p,
					mem,
					card,
					invoker,
					readerMode,
					origRecalls[recallKey{h.ID, probeNum, frozenArm}].RequestSHA256,
				)
				if err != nil {
					return nil, err
				}
				variedTrials = append(variedTrials, tr)
			}
		}
	}

	// Score independently with model access strictly disabled (nil Invoker).
	scorer := OfflineScorer{Invoker: nil}
	scoreReport, err := scorer.Score(archive, frozenTrials, variedTrials, conflicts)
	if err != nil {
		return nil, fmt.Errorf("offline score: %w", err)
	}

	return &PanelResult{
		Schema:                PanelSchema,
		ExecutionMode:         mode,
		RunPhase:              phase,
		Probe:                 probe,
		TestdataManifestSHA:   archive.Verification.ManifestSHA256,
		FrozenReaderCard:      frozenCard,
		VariedReaderCards:     diverseCards,
		FrozenReaderTrials:    frozenTrials,
		VariedReaderTrials:    variedTrials,
		ArmMetrics:            scoreReport.ArmMetrics,
		PairedMetrics:         scoreReport.PairedMetrics,
		ReaderMetrics:         scoreReport.ReaderMetrics,
		CommonSourceConflicts: scoreReport.CommonSourceConflicts,
		FrozenTrialsDigest:    scoreReport.FrozenTrialsDigest,
		VariedTrialsDigest:    scoreReport.VariedTrialsDigest,
		SummaryDigest:         scoreReport.SummaryDigest,
		MatchesArchivedJSON:   scoreReport.MatchesArchivedJSON,
	}, nil
}

func runSingleTrial(
	ctx context.Context,
	experiment string,
	study historical.StudyID,
	arm string,
	h historical.RawHistory,
	probeNum int,
	p historical.RawProbe,
	mem historical.RawMemory,
	card model.ModelCard,
	invoker *model.AuditedInvoker,
	mode ExecutionMode,
	archivedReqSHA string,
) (TrialRecord, error) {
	bp := BuildBlindedPrompt(mem, p)
	inv, err := BuildBlindedInvocation(card.Identity.ID, bp)
	if err != nil {
		return TrialRecord{}, err
	}
	if err := VerifyBlindedInvocation(inv, h, arm); err != nil {
		return TrialRecord{}, err
	}
	inDigest, err := inv.Digest()
	if err != nil {
		return TrialRecord{}, err
	}

	reply, invErr := invoker.Invoke(ctx, inv)
	tr := TrialRecord{
		Experiment:        experiment,
		Study:             study,
		MemoryArm:         arm,
		History:           h.ID,
		Probe:             probeNum,
		ProbeKind:         p.Kind,
		ReaderID:          card.Identity.ID,
		Model:             card.Identity,
		FailureDomain:     card.Domain,
		ExecutionMode:     mode,
		InputDigest:       inDigest,
		ArchivedReqSHA256: archivedReqSHA,
		Sources:           []int{},
	}
	if invErr != nil {
		tr.Error = invErr.Error()
		tr.TimedOut = errors.Is(invErr, context.DeadlineExceeded)
		tr.Unsupported = errors.Is(invErr, model.ErrInvalidRequirement) ||
			errors.Is(invErr, model.ErrModelDisabled) ||
			strings.Contains(strings.ToLower(invErr.Error()), "unsupported") ||
			strings.Contains(strings.ToLower(invErr.Error()), "lacks capability")
		return tr, nil
	}

	tr.OutputDigest = reply.OutputDigest
	tr.ReceiptDigest = reply.ReceiptDigest
	tr.LatencyMS = reply.Latency.Milliseconds()
	tr.Usage = reply.Usage
	tr.Replayed = reply.Replayed
	tr.Synthetic = reply.Synthetic

	ans, parseErr := ParseReaderAnswer(reply.Text)
	if parseErr != nil {
		tr.Error = parseErr.Error()
		tr.Answer = spec.Unknown
		return tr, nil
	}
	tr.Answer = ans.Answer
	tr.Sources = ans.Sources
	return tr, nil
}

func buildReaderDirectory(mode ExecutionMode, probe ProbeResult) (*model.ModelDirectory, model.ModelCard, error) {
	primaryEndpoint := "http://127.0.0.1:8080/v1"
	primaryModelName := "qwen3-4b-gguf"
	if probe.Reachable && probe.MatchedEndpoint != "" {
		primaryEndpoint = probe.MatchedEndpoint
	}
	if probe.Reachable && probe.MatchedModel != "" {
		primaryModelName = probe.MatchedModel
	}

	frozenID := "reader-qwen3-primary"
	frozenVersion := "archived-2026-visual-v1"
	if mode == ModeLiveCPUQwen3 {
		frozenVersion = "live-cpu-qwen3-v1"
	} else if mode == ModeDeterministicRead {
		frozenVersion = "deterministic-v1"
	}

	frozenCard := model.ModelCard{
		Identity: model.ModelIdentity{
			ID:            frozenID,
			Name:          primaryModelName,
			Version:       frozenVersion,
			Wrapper:       "cogitamus-resilience-model",
			WeightsDigest: digestTag("weights:" + frozenID + ":" + frozenVersion),
		},
		Domain: model.FailureDomain{
			Provider:        "local-gguf",
			ServiceEndpoint: primaryEndpoint,
			ModelFamily:     "qwen3",
			HostCluster:     "local-cpu-node-a",
			Region:          "local",
			Wrapper:         "openai-compat",
		},
		Capabilities: []model.Capability{
			model.CapabilityText,
			model.CapabilityStructuredJSON,
			model.CapabilityDeterministicSeed,
		},
		MaxContextTokens: 8192,
		MaxOutputTokens:  1024,
		CostPer1KTokens:  0.0,
		Local:            true,
	}

	// Second diverse reader: pure-Go deterministic symbolic table reader.
	detSymbolic := model.ModelCard{
		Identity: model.ModelIdentity{
			ID:            "reader-det-symbolic",
			Name:          "deterministic-symbolic-reader",
			Version:       "1.0.0",
			Wrapper:       "deterministic-adapter",
			WeightsDigest: digestTag("weights:reader-det-symbolic:1.0.0"),
		},
		Domain: model.FailureDomain{
			Provider:        "cogitamus-symbolic",
			ServiceEndpoint: "local://deterministic/symbolic-v1",
			ModelFamily:     "symbolic-table",
			HostCluster:     "sandbox-cluster-b",
			Region:          "local",
			Wrapper:         "deterministic",
		},
		Capabilities: []model.Capability{
			model.CapabilityText,
			model.CapabilityStructuredJSON,
			model.CapabilityDeterministicSeed,
		},
		MaxContextTokens: 16384,
		MaxOutputTokens:  1024,
		CostPer1KTokens:  0.0,
		Local:            true,
	}

	// Third diverse reader: conservative abstain-on-join deterministic reader.
	detConservative := model.ModelCard{
		Identity: model.ModelIdentity{
			ID:            "reader-det-conservative",
			Name:          "deterministic-conservative-reader",
			Version:       "1.0.0",
			Wrapper:       "deterministic-adapter",
			WeightsDigest: digestTag("weights:reader-det-conservative:1.0.0"),
		},
		Domain: model.FailureDomain{
			Provider:        "cogitamus-conservative",
			ServiceEndpoint: "local://deterministic/conservative-v1",
			ModelFamily:     "conservative-abstain",
			HostCluster:     "sandbox-cluster-c",
			Region:          "local",
			Wrapper:         "deterministic",
		},
		Capabilities: []model.Capability{
			model.CapabilityText,
			model.CapabilityStructuredJSON,
			model.CapabilityDeterministicSeed,
		},
		MaxContextTokens: 16384,
		MaxOutputTokens:  1024,
		CostPer1KTokens:  0.0,
		Local:            true,
	}

	// Fourth card intentionally shares Provider/ModelFamily/HostCluster with
	// frozenCard to exercise and log common-source conflict detection.
	shadowConflict := model.ModelCard{
		Identity: model.ModelIdentity{
			ID:            "reader-qwen3-shadow",
			Name:          primaryModelName + "-shadow",
			Version:       frozenVersion,
			Wrapper:       "cogitamus-resilience-model",
			WeightsDigest: digestTag("weights:reader-qwen3-shadow:" + frozenVersion),
		},
		Domain: model.FailureDomain{
			Provider:        "local-gguf",
			ServiceEndpoint: primaryEndpoint,
			ModelFamily:     "qwen3",
			HostCluster:     "local-cpu-node-a",
			Region:          "local",
			Wrapper:         "openai-compat",
		},
		Capabilities: []model.Capability{
			model.CapabilityText,
			model.CapabilityStructuredJSON,
		},
		MaxContextTokens: 8192,
		MaxOutputTokens:  1024,
		CostPer1KTokens:  0.0,
		Local:            true,
	}

	dir, err := model.NewModelDirectory(frozenCard, detSymbolic, detConservative, shadowConflict)
	if err != nil {
		return nil, model.ModelCard{}, err
	}
	return dir, frozenCard, nil
}

func detectCommonSourceConflicts(cards []model.ModelCard) []CommonSourceConflict {
	var conflicts []CommonSourceConflict
	for i := 0; i < len(cards); i++ {
		for j := i + 1; j < len(cards); j++ {
			if reason, bad := cards[i].Domain.ConflictsWith(cards[j].Domain); bad {
				conflicts = append(conflicts, CommonSourceConflict{
					ReaderA: cards[i].Identity.ID,
					ReaderB: cards[j].Identity.ID,
					Reason:  reason,
				})
			}
		}
	}
	return conflicts
}

func modeForVariedCard(card model.ModelCard, primaryMode ExecutionMode) ExecutionMode {
	if card.Identity.ID == "reader-qwen3-primary" {
		return primaryMode
	}
	return ModeDeterministicRead
}

func buildInvokerForCard(
	card model.ModelCard,
	mode ExecutionMode,
	probe ProbeResult,
	st *historical.StudyArchive,
	arm string,
	httpClient *http.Client,
	policy model.AuditPolicy,
	clock func() time.Time,
) (*model.AuditedInvoker, error) {
	var inner model.ModelInvoker
	switch mode {
	case ModeLiveCPUQwen3:
		baseURL := card.Domain.ServiceEndpoint
		if probe.Reachable && probe.MatchedEndpoint != "" {
			baseURL = probe.MatchedEndpoint
		}
		adapter, err := model.NewOpenAICompatAdapter(model.OpenAICompatConfig{
			Card:       card,
			BaseURL:    baseURL,
			HTTPClient: httpClient,
			Now:        clock,
		})
		if err != nil {
			return nil, err
		}
		inner = adapter

	case ModeArchivedFixture:
		records, err := buildArchivedReplayRecords(card, st, arm, clock)
		if err != nil {
			return nil, err
		}
		adapter, err := model.NewReplayAdapter(card, records...)
		if err != nil {
			return nil, err
		}
		inner = adapter

	case ModeDeterministicRead:
		conservative := strings.Contains(card.Identity.ID, "conservative")
		adapter, err := model.NewDeterministicAdapter(model.DeterministicConfig{
			Card: card,
			Now:  clock,
			Handler: func(ctx context.Context, inv model.Invocation) (model.AttestedReply, error) {
				return deterministicReadHandler(card, inv, conservative, clock)
			},
		})
		if err != nil {
			return nil, err
		}
		inner = adapter

	default:
		return nil, fmt.Errorf("%w: unknown execution mode %q", ErrInvalidConfig, mode)
	}

	return model.NewAuditedInvoker(card, inner, policy, model.WithAuditClock(clock))
}

func buildArchivedReplayRecords(card model.ModelCard, st *historical.StudyArchive, arm string, clock func() time.Time) ([]model.ReplayRecord, error) {
	var records []model.ReplayRecord
	seen := make(map[string]struct{})
	memByHW := indexMemories(st)
	recalls := indexRecalls(st.Recalls)
	for _, h := range st.Histories {
		mem := resolveMemoryArm(memByHW, h, arm)
		for idx, p := range h.Probes {
			probeNum := idx + 1
			rec, ok := recalls[recallKey{h.ID, probeNum, arm}]
			if !ok {
				continue
			}
			bp := BuildBlindedPrompt(mem, p)
			inv, err := BuildBlindedInvocation(card.Identity.ID, bp)
			if err != nil {
				return nil, err
			}
			ansBytes, err := json.Marshal(ReaderAnswer{
				Answer:  rec.Response.Answer,
				Sources: nonNilInts(rec.Response.Sources),
			})
			if err != nil {
				return nil, err
			}
			reply := model.AttestedReply{
				Model:         card.Identity,
				FailureDomain: card.Domain,
				Text:          string(ansBytes),
				ParsedJSON:    json.RawMessage(ansBytes),
				Usage: model.TokenUsage{
					InputTokens:  len(inv.Prompt) / 4,
					OutputTokens: len(ansBytes) / 4,
					TotalTokens:  (len(inv.Prompt) + len(ansBytes)) / 4,
				},
				FinishReason: "stop",
				Latency:      time.Duration(rec.ElapsedMS) * time.Millisecond,
				AttestedAt:   clock().UTC(),
				Replayed:     true,
			}
			rr, err := model.MakeReplayRecord(inv, reply)
			if err != nil {
				return nil, err
			}
			if _, dup := seen[rr.InputDigest]; dup {
				continue
			}
			seen[rr.InputDigest] = struct{}{}
			records = append(records, rr)
		}
	}
	return records, nil
}

// deterministicReadHandler answers blinded scene questions purely from the
// BlindedPrompt's observation entries without any external model.
func deterministicReadHandler(card model.ModelCard, inv model.Invocation, conservative bool, clock func() time.Time) (model.AttestedReply, error) {
	var bp BlindedPrompt
	if err := json.Unmarshal([]byte(inv.Prompt), &bp); err != nil {
		return model.AttestedReply{}, err
	}
	ans := solveBlindedPromptDeterministically(bp, conservative)
	ansBytes, err := json.Marshal(ans)
	if err != nil {
		return model.AttestedReply{}, err
	}
	inDigest, err := model.ComputeInputDigest(inv)
	if err != nil {
		return model.AttestedReply{}, err
	}
	reply := model.AttestedReply{
		Model:         card.Identity,
		FailureDomain: card.Domain,
		Text:          string(ansBytes),
		ParsedJSON:    json.RawMessage(ansBytes),
		Usage: model.TokenUsage{
			InputTokens:  len(inv.Prompt) / 4,
			OutputTokens: len(ansBytes) / 4,
			TotalTokens:  (len(inv.Prompt) + len(ansBytes)) / 4,
		},
		FinishReason: "stop",
		InputDigest:  inDigest,
		Latency:      time.Millisecond,
		AttestedAt:   clock().UTC(),
		Synthetic:    true,
	}
	reply.OutputDigest = model.ComputeOutputDigest(reply)
	reply.ReceiptDigest = model.ComputeReceiptDigest(reply)
	return reply, nil
}

// solveBlindedPromptDeterministically is a lightweight pure-Go reader over
// BlindedEntry rows. When conservative=true it abstains ("unknown") on
// multi-observation join questions to model a distinct reader failure profile.
func solveBlindedPromptDeterministically(bp BlindedPrompt, conservative bool) ReaderAnswer {
	if len(bp.Entries) == 0 {
		return ReaderAnswer{Answer: spec.Unknown, Sources: []int{}}
	}
	q := strings.ToLower(bp.Question)

	// Direct observation lookup: "observation N"
	for _, e := range bp.Entries {
		needle := fmt.Sprintf("observation %d", e.Observation)
		if strings.Contains(q, needle) {
			val := extractRequestedField(q, e)
			if val == "" || val == spec.Unknown {
				return ReaderAnswer{Answer: spec.Unknown, Sources: []int{}}
			}
			return ReaderAnswer{Answer: val, Sources: []int{e.Observation}}
		}
	}

	// Conservative reader abstains on cross-observation / object-search queries.
	if conservative {
		return ReaderAnswer{Answer: spec.Unknown, Sources: []int{}}
	}

	// Most recent entry matching a mentioned object.
	for i := len(bp.Entries) - 1; i >= 0; i-- {
		e := bp.Entries[i]
		if e.Object != "" && e.Object != spec.Unknown && strings.Contains(q, strings.ToLower(e.Object)) {
			val := extractRequestedField(q, e)
			if val != "" && val != spec.Unknown {
				return ReaderAnswer{Answer: val, Sources: []int{e.Observation}}
			}
		}
	}

	return ReaderAnswer{Answer: spec.Unknown, Sources: []int{}}
}

func extractRequestedField(q string, e BlindedEntry) string {
	switch {
	case strings.Contains(q, "color"):
		return e.Color
	case strings.Contains(q, "position") || strings.Contains(q, "where") || strings.Contains(q, "located"):
		return e.Position
	case strings.Contains(q, "action") || strings.Contains(q, "moving") || strings.Contains(q, "still"):
		return e.Action
	case strings.Contains(q, "object") || strings.Contains(q, "what was"):
		return e.Object
	default:
		return spec.Unknown
	}
}

type memKey struct {
	history int
	writer  string
}

func indexMemories(st *historical.StudyArchive) map[memKey]historical.RawMemory {
	out := make(map[memKey]historical.RawMemory, len(st.Memories))
	for _, m := range st.Memories {
		out[memKey{m.History, m.Writer}] = m
	}
	return out
}

func resolveMemoryArm(memByHW map[memKey]historical.RawMemory, h historical.RawHistory, arm string) historical.RawMemory {
	if m, ok := memByHW[memKey{h.ID, arm}]; ok {
		return m
	}
	if arm == "oracle" {
		entries := make([]historical.RawMemoryEntry, 0, len(h.Views))
		for _, v := range h.Views {
			entries = append(entries, historical.RawMemoryEntry{
				Observation:    v.Turn,
				RawSceneRecord: v.Truth,
			})
		}
		return historical.RawMemory{
			History: h.ID,
			Writer:  "oracle",
			Entries: entries,
		}
	}
	return historical.RawMemory{
		History: h.ID,
		Writer:  arm,
		Entries: nil,
	}
}

type recallKey struct {
	history int
	probe   int
	memory  string
}

func indexRecalls(recalls []historical.RawRecall) map[recallKey]historical.RawRecall {
	out := make(map[recallKey]historical.RawRecall, len(recalls))
	for _, r := range recalls {
		out[recallKey{r.History, r.Probe, r.Memory}] = r
	}
	return out
}

func nonNilInts(in []int) []int {
	if len(in) == 0 {
		return []int{}
	}
	return slices.Clone(in)
}

func digestTag(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}
