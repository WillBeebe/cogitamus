package baselines

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

const (
	chachaDomainTag          = "cogitamus/resilience/study/baselines/chacha8/v1\n"
	simulatedCallLatencyMS   = int64(25)
	simulatedPeerQueueTickMS = int64(2)
)

// deriveChaCha8Seed produces a deterministic 32-byte ChaCha8 seed using
// length-prefixed SHA-256 domain separation (zero global math/rand).
func deriveChaCha8Seed(domain string, parts ...string) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(chachaDomainTag))
	writeLenPrefixed(h, domain)
	for _, p := range parts {
		writeLenPrefixed(h, p)
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func newChaCha8RNG(domain string, parts ...string) *rand.Rand {
	seed := deriveChaCha8Seed(domain, parts...)
	return rand.New(rand.NewChaCha8(seed))
}

func writeLenPrefixed(h interface{ Write([]byte) (int, error) }, s string) {
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(s)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(s))
}

// LedgerFromEpisode computes deterministic call, token, evidence-read,
// peer-byte, logical-tick, and wall-time accounting from an executed episode.
func LedgerFromEpisode(ep replay.EpisodeSpec, execRes router.EpisodeResult, answers []spec.ViewAnswer) AccountingLedger {
	var l AccountingLedger
	l.LogicalTicks = int64(len(execRes.Turns))

	// Compute base observer JSON size for deterministic token accounting.
	estBytesByTurnRole := make(map[string]int, len(ep.Estimates))
	for _, e := range ep.Estimates {
		raw, err := e.CanonicalJSON()
		if err == nil {
			estBytesByTurnRole[fmt.Sprintf("%d|%s", e.Turn, e.Role)] = len(raw)
		}
	}

	for _, tr := range execRes.Turns {
		for _, entry := range tr.Roster {
			l.EvidenceReads += entry.Cost.EvidenceReads
			l.InboundPeerBytes += entry.InboundPeerBytes
			l.OutboundPeerBytes += entry.OutboundBytes
			l.PeerBytes += entry.Cost.PeerBytes

			switch entry.Slot {
			case spec.SlotPrimary, spec.SlotAlternate:
				if entry.Cost.Calls > 0 {
					l.ObserverCalls += entry.Cost.Calls
					role := spec.RolePrimary
					if entry.Slot == spec.SlotAlternate {
						role = spec.RoleAlternate
					}
					outB := max(64, estBytesByTurnRole[fmt.Sprintf("%d|%s", tr.Turn, role)])
					l.InputTokens += 96 + entry.Cost.EvidenceReads*48
					l.OutputTokens += (outB + 3) / 4
				}
			case spec.SlotDepth, spec.SlotNoise, spec.SlotLateral, spec.Slot360:
				if entry.Cost.Calls > 0 {
					l.ControlCalls += entry.Cost.Calls
					// Pass 1 + Pass 2 control context & emitted challenge tokens.
					l.InputTokens += entry.Cost.Calls*80 + (entry.InboundPeerBytes+3)/4
					l.OutputTokens += entry.Cost.Calls*24 + (entry.OutboundBytes+3)/4
				}
			}
		}
		for _, ch := range tr.Pass1Challenges {
			if raw, err := ch.CanonicalJSON(); err == nil {
				l.SerializationBytes += len(raw)
			}
		}
		for _, ch := range tr.Pass2Challenges {
			if raw, err := ch.CanonicalJSON(); err == nil {
				l.SerializationBytes += len(raw)
			}
		}
	}

	for _, ans := range answers {
		l.ReaderCalls++
		l.RetrievedBytes += ans.RetrievedBytes
		l.EvidenceReads += len(ans.AuthorizedEvidenceIDs)
		ansBytes := len(ans.Answer) + len(ans.AbstentionReason) + len(ans.Citations)*24 + 32
		if raw, err := ans.CanonicalJSON(); err == nil {
			ansBytes = len(raw)
		}
		l.InputTokens += max(32, (ans.RetrievedBytes+128+3)/4)
		l.OutputTokens += max(8, (ansBytes+3)/4)
	}

	l = l.Finalize()
	l.SimulatedWallMS = int64(l.TotalCalls)*simulatedCallLatencyMS + int64(l.QueuedMessages)*simulatedPeerQueueTickMS
	return l
}

// NewAuditedReaderInvoker constructs a fail-closed deterministic ModelInvoker
// wrapped in model.AuditedInvoker enforcing budget limits.
func NewAuditedReaderInvoker(modelID, modelFamily string, budget CostBudget, handler func(context.Context, model.Invocation) (model.AttestedReply, error)) (*model.AuditedInvoker, error) {
	if modelID == "" {
		modelID = "qwen3-vl:2b-instruct"
	}
	if modelFamily == "" {
		modelFamily = "qwen3-vl"
	}
	card := model.ModelCard{
		Identity: model.ModelIdentity{
			ID:      modelID,
			Name:    modelID,
			Version: "v1",
		},
		Domain: model.FailureDomain{
			Provider:        "offline-baseline",
			ServiceEndpoint: "local://baselines/" + modelID,
			ModelFamily:     modelFamily,
			HostCluster:     "local-baselines",
		},
		Capabilities: []model.Capability{
			model.CapabilityText,
			model.CapabilityStructuredJSON,
			model.CapabilityDeterministicSeed,
		},
		MaxContextTokens: spec.DefaultBudgets().MaxInputTokens,
		MaxOutputTokens:  spec.DefaultBudgets().MaxOutputTokens,
	}
	fixedNow := func() time.Time {
		return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	}
	det, err := model.NewDeterministicAdapter(model.DeterministicConfig{
		Card:    card,
		Handler: handler,
		Now:     fixedNow,
	})
	if err != nil {
		return nil, err
	}
	policy := model.AuditPolicy{
		MaxCalls:            budget.MaxCalls,
		MaxInputTokens:      budget.MaxInputTokens,
		MaxOutputTokens:     budget.MaxOutputTokens,
		TotalTokenBudget:    budget.MaxTotalTokens,
		EnforceCapabilities: true,
	}
	return model.NewAuditedInvoker(card, det, policy, model.WithAuditClock(fixedNow))
}

// LedgerFromAuditStats converts AuditedInvoker stats into reader/ensemble
// counters inside an AccountingLedger.
func LedgerFromAuditStats(stats model.AuditStats, retrievedBytes, evidenceReads int, isEnsemble bool) AccountingLedger {
	l := AccountingLedger{
		InputTokens:     stats.InputTokens,
		OutputTokens:    stats.OutputTokens,
		RetrievedBytes:  retrievedBytes,
		EvidenceReads:   evidenceReads,
		SimulatedWallMS: int64(stats.Calls) * simulatedCallLatencyMS,
	}
	if isEnsemble {
		l.EnsembleVoteCalls = stats.Calls
	} else {
		l.ReaderCalls = stats.Calls
	}
	return l.Finalize()
}

// GenerateMatchedWorlds builds Count synthetic worlds for cfg and pairs each
// with its intact (clean) and damaged EpisodeSpecs plus fault InjectionResult.
type MatchedWorldBundle struct {
	World     synth.GeneratedWorld
	HealthyEp replay.EpisodeSpec
	DamagedEp replay.EpisodeSpec
	Injection faults.InjectionResult
	PostIDs   []string
}

// BuildMatchedWorlds deterministically generates and injects faults across
// cfg.WorldCount worlds without exposing sealed truth to worker records.
func BuildMatchedWorlds(cfg StudyConfig) ([]MatchedWorldBundle, error) {
	norm, err := cfg.normalize()
	if err != nil {
		return nil, err
	}
	out := make([]MatchedWorldBundle, 0, norm.WorldCount)
	for i := range norm.WorldCount {
		genCfg := synth.GeneratorConfig{
			Split: norm.Split,
			Index: norm.StartIndex + uint64(i),
			Key:   norm.SynthKey,
		}
		w, err := synth.Generate(genCfg)
		if err != nil {
			return nil, fmt.Errorf("generate world %d: %w", i, err)
		}
		epHealthy, err := replay.EpisodeFromSynthWorld(w.Public, nil)
		if err != nil {
			return nil, fmt.Errorf("healthy episode %d: %w", i, err)
		}
		postIDs := replay.PostDamageProbeIDsFromSynthTruth(w.Truth)
		epHealthy.PostDamageProbeIDs = postIDs

		inj, err := InjectWorldFaults(w, epHealthy, norm.NoiseRegime, norm.OfflineSlots, norm.CorruptionRate)
		if err != nil {
			return nil, fmt.Errorf("inject faults world %d: %w", i, err)
		}
		epDamaged, err := replay.EpisodeFromSynthWorld(w.Public, &inj)
		if err != nil {
			return nil, fmt.Errorf("damaged episode %d: %w", i, err)
		}
		epDamaged.PostDamageProbeIDs = postIDs

		out = append(out, MatchedWorldBundle{
			World:     w,
			HealthyEp: epHealthy,
			DamagedEp: epDamaged,
			Injection: inj,
			PostIDs:   postIDs,
		})
	}
	return out, nil
}

// InjectWorldFaults executes deterministic order-invariant fault and noise
// injection over w using eval/faults.
func InjectWorldFaults(
	w synth.GeneratedWorld,
	ep replay.EpisodeSpec,
	regime spec.NoiseRegime,
	offlineSlots []spec.SlotID,
	corruptionRate float64,
) (faults.InjectionResult, error) {
	fCfg := faults.ConfigFromRunPlan(w.Public.Plan, regime, offlineSlots)
	if corruptionRate > 0 {
		fCfg.CorruptionRate = corruptionRate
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
			Slot:        ep.ObservationSlots[obs.ID],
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
	return faults.Inject(fCfg, inputs)
}

func gradeEpisode(ep replay.EpisodeSpec, answers []spec.ViewAnswer, resolutions []spec.Resolution) (grader.EpisodeReport, error) {
	opts := []grader.Option{
		grader.WithObservations(ep.Observations),
	}
	if len(resolutions) > 0 {
		opts = append(opts, grader.WithFaultTruth(resolutions[0].FaultTruth))
	}
	if postIDs := replay.ResolvePostDamageProbeIDs(ep, resolutions); len(postIDs) > 0 {
		opts = append(opts, grader.WithPostDamageProbes(postIDs...))
	}
	return grader.GradeEpisodeResolutions(answers, resolutions, opts...)
}

func findLogicalCondition(mask spec.ControlMask, mode spec.ReviewMode) (router.LogicalCondition, error) {
	conds, _ := router.EnumerateLogicalConditions()
	for _, c := range conds {
		if c.Mask == mask && c.ReviewMode == mode {
			return c, nil
		}
	}
	return router.LogicalCondition{}, fmt.Errorf("logical condition (%s, %s) not found", mask.MaskCode(), mode)
}

func allEdgesForMask(mask spec.ControlMask) []spec.ChallengeEdge {
	roles := []spec.SwitchRole{spec.SwitchDepth, spec.SwitchNoise, spec.SwitchLateral, spec.SwitchThreeSixty}
	var out []spec.ChallengeEdge
	for _, from := range roles {
		if !mask.Has(from) {
			continue
		}
		for _, to := range roles {
			if from != to && mask.Has(to) {
				out = append(out, spec.ChallengeEdge{From: from, To: to})
			}
		}
	}
	return out
}

func cloneEpisodeSpec(ep replay.EpisodeSpec) replay.EpisodeSpec {
	cp := ep
	cp.Observations = slices.Clone(ep.Observations)
	for i := range cp.Observations {
		cp.Observations[i].ParentIDs = slices.Clone(cp.Observations[i].ParentIDs)
		cp.Observations[i].TransformLineage = slices.Clone(cp.Observations[i].TransformLineage)
		cp.Observations[i].FrameHashes = slices.Clone(cp.Observations[i].FrameHashes)
		cp.Observations[i].Dependencies.SharedWith = slices.Clone(cp.Observations[i].Dependencies.SharedWith)
	}
	cp.Estimates = slices.Clone(ep.Estimates)
	for i := range cp.Estimates {
		cp.Estimates[i].SourceRefs = slices.Clone(cp.Estimates[i].SourceRefs)
	}
	cp.ViewReadings = slices.Clone(ep.ViewReadings)
	cp.SeededChallenges = slices.Clone(ep.SeededChallenges)
	cp.OfflineSchedule.Rules = slices.Clone(ep.OfflineSchedule.Rules)
	if ep.ObservationSlots != nil {
		cp.ObservationSlots = make(map[string]spec.SlotID, len(ep.ObservationSlots))
		for k, v := range ep.ObservationSlots {
			cp.ObservationSlots[k] = v
		}
	}
	cp.Probes = slices.Clone(ep.Probes)
	cp.PostDamageProbeIDs = slices.Clone(ep.PostDamageProbeIDs)
	return cp
}

// ResolveResilienceRoot locates lab/resilience relative to explicit, cwd, or source path.
func ResolveResilienceRoot(explicit string) (string, error) {
	if explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		if hasResilienceLayout(abs) {
			return abs, nil
		}
		sub := filepath.Join(abs, "lab", "resilience")
		if hasResilienceLayout(sub) {
			return sub, nil
		}
		return "", fmt.Errorf("resilience root %q lacks lab/resilience layout", explicit)
	}
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for {
			if hasResilienceLayout(dir) {
				return dir, nil
			}
			sub := filepath.Join(dir, "lab", "resilience")
			if hasResilienceLayout(sub) {
				return sub, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		cand := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
		if hasResilienceLayout(cand) {
			return cand, nil
		}
	}
	return "", fmt.Errorf("unable to locate lab/resilience root")
}

// ResolveHistoricalDir locates lab/resilience/world/historical/testdata cleanly.
func ResolveHistoricalDir(explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		return explicit, nil
	}
	root, err := ResolveResilienceRoot("")
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "world", "historical", "testdata"), nil
}

// ResolveMovingCupFixture locates lab/resilience/fari/testdata/moving_cup_golden.json cleanly.
func ResolveMovingCupFixture(explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		return explicit, nil
	}
	root, err := ResolveResilienceRoot("")
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "fari", "testdata", "moving_cup_golden.json"), nil
}

func hasResilienceLayout(dir string) bool {
	for _, sub := range []string{"sealed", "replay", "fari", "world"} {
		st, err := os.Stat(filepath.Join(dir, sub))
		if err != nil || !st.IsDir() {
			return false
		}
	}
	return true
}

// buildEpisodeInput builds a deterministic router.EpisodeInput matching replay.RunCondition.
func buildEpisodeInput(ep replay.EpisodeSpec, mask spec.ControlMask, mode spec.ReviewMode, edges []spec.ChallengeEdge) router.EpisodeInput {
	obs := slices.Clone(ep.Observations)
	slices.SortStableFunc(obs, func(a, b spec.Observation) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	ests := slices.Clone(ep.Estimates)
	slices.SortStableFunc(ests, func(a, b spec.Estimate) int {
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
	for i := range ests {
		ests[i] = ests[i].WithSyncedUnknowns()
	}
	budgets := ep.Plan.Budgets
	if budgets.MaxChallengesPerCheck <= 0 {
		budgets = spec.DefaultBudgets()
	}
	return router.EpisodeInput{
		EpisodeID:        ep.EpisodeID,
		ControlMask:      mask,
		ReviewMode:       mode,
		ChallengeEdges:   slices.Clone(edges),
		OfflineSchedule:  ep.OfflineSchedule,
		ObservationSlots: ep.ObservationSlots,
		Observations:     obs,
		Estimates:        ests,
		SeededChallenges: slices.Clone(ep.SeededChallenges),
		Budgets:          budgets,
	}
}

// ensureUnusedFariImport keeps fari dependency clean if needed.
var _ = fari.Depth
