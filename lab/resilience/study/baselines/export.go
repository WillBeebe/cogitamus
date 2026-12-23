package baselines

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// RunAllBaselines runs all four protocol.md §2 Additional Baselines end-to-end
// over a shared normalized StudyConfig and signs the resulting SuiteReport
// with deterministic manifest and report digests.
func RunAllBaselines(cfg StudyConfig) (SuiteReport, error) {
	normCfg, err := cfg.normalize()
	if err != nil {
		return SuiteReport{}, err
	}

	manifestDigest, err := spec.DefaultManifest().Digest()
	if err != nil {
		return SuiteReport{}, fmt.Errorf("baselines: manifest digest: %w", err)
	}

	schemaRep, err := RunSchemaOnly(SchemaOnlyConfig{
		StudyConfig: normCfg,
	})
	if err != nil {
		return SuiteReport{}, fmt.Errorf("baselines: schema-only: %w", err)
	}

	spendRep, err := RunSpendSavings(SpendSavingsConfig{
		StudyConfig:      normCfg,
		UseDamagedWorlds: true,
	})
	if err != nil {
		return SuiteReport{}, fmt.Errorf("baselines: spend-savings: %w", err)
	}

	probesRep, err := RunMeasurementProbes(ProbesConfig{
		StudyConfig: normCfg,
	})
	if err != nil {
		return SuiteReport{}, fmt.Errorf("baselines: measurement probes: %w", err)
	}

	placeboRep, err := RunPlaceboAndMismatch(PlaceboConfig{
		StudyConfig:      normCfg,
		IncludeMovingCup: true,
	})
	if err != nil {
		return SuiteReport{}, fmt.Errorf("baselines: placebo stress: %w", err)
	}

	rep := SuiteReport{
		Schema:            SchemaVersion,
		ContractVersion:   spec.ContractVersion,
		ManifestDigest:    manifestDigest,
		Config:            normCfg,
		SchemaOnly:        schemaRep,
		SpendSavings:      spendRep,
		MeasurementProbes: probesRep,
		PlaceboStress:     placeboRep,
	}
	digest, err := spec.CanonicalDigest(rep)
	if err != nil {
		return SuiteReport{}, fmt.Errorf("baselines: canonical digest: %w", err)
	}
	rep.ReportDigest = digest
	return rep, nil
}

// CanonicalJSON serializes r using the repository's canonical JSON encoding.
func (r SuiteReport) CanonicalJSON() ([]byte, error) {
	return spec.CanonicalJSON(r)
}

// ExportJSON encodes r deterministically as formatted UTF-8 JSON with a
// trailing newline.
func ExportJSON(r SuiteReport) ([]byte, error) {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("baselines: marshal json: %w", err)
	}
	return append(raw, '\n'), nil
}

type csvArmEntry struct {
	baseline string
	scenario string
	arm      ArmResult
}

func collectSuiteArms(r SuiteReport) []csvArmEntry {
	entries := []csvArmEntry{
		{baseline: "schema_only", scenario: "synth_none", arm: r.SchemaOnly.LegacySingleAxis},
		{baseline: "schema_only", scenario: "synth_none", arm: r.SchemaOnly.ExplicitHorizontal},
		{baseline: "schema_only", scenario: "synth_none", arm: r.SchemaOnly.SeparatedTwoAxis},
		{baseline: "schema_only", scenario: "synth_dnlc_overlap", arm: r.SchemaOnly.SeparatedTwoAxisDNLCOverlap},
		{baseline: "spend_savings", scenario: "matched_damaged", arm: r.SpendSavings.EmptyPrivate},
		{baseline: "spend_savings", scenario: "matched_damaged", arm: r.SpendSavings.JointDNLCOverlap},
		{baseline: "spend_savings", scenario: "matched_damaged", arm: r.SpendSavings.SingleReaderReconsider},
		{baseline: "spend_savings", scenario: "matched_damaged", arm: r.SpendSavings.RepeatedReaderNaive},
		{baseline: "spend_savings", scenario: "matched_damaged", arm: r.SpendSavings.RepeatedReaderOriginVote},
	}
	if r.SpendSavings.StrongerModelComparison != nil {
		entries = append(entries, csvArmEntry{
			baseline: "spend_savings",
			scenario: "stronger_model_comparison",
			arm:      *r.SpendSavings.StrongerModelComparison,
		})
	}
	entries = append(entries,
		csvArmEntry{baseline: "spend_savings_echo", scenario: "copied_primary_corrupted", arm: r.SpendSavings.EchoVote.NaiveMajority},
		csvArmEntry{baseline: "spend_savings_echo", scenario: "copied_primary_corrupted", arm: r.SpendSavings.EchoVote.IndependentOriginMajority},
		csvArmEntry{baseline: "measurement_probes", scenario: "synth", arm: r.MeasurementProbes.IntactReference},
		csvArmEntry{baseline: "measurement_probes", scenario: "synth", arm: r.MeasurementProbes.EmptyMemory},
		csvArmEntry{baseline: "measurement_probes", scenario: "synth", arm: r.MeasurementProbes.ShuffledHistory},
		csvArmEntry{baseline: "measurement_probes", scenario: "synth", arm: r.MeasurementProbes.CopiedObservationsEchoAware},
		csvArmEntry{baseline: "measurement_probes", scenario: "synth", arm: r.MeasurementProbes.CopiedObservationsEchoBlind},
		csvArmEntry{baseline: "measurement_probes", scenario: "synth", arm: r.MeasurementProbes.PerfectMemoryDiagnostic},
		csvArmEntry{baseline: "measurement_probes", scenario: "synth", arm: r.MeasurementProbes.DeterministicReader},
	)
	if r.PlaceboStress.MovingCup != nil {
		mc := *r.PlaceboStress.MovingCup
		entries = append(entries,
			csvArmEntry{baseline: "placebo_stress", scenario: mc.ScenarioName, arm: mc.Private},
			csvArmEntry{baseline: "placebo_stress", scenario: mc.ScenarioName, arm: mc.RelevantOverlap},
			csvArmEntry{baseline: "placebo_stress", scenario: mc.ScenarioName, arm: mc.CommunicationPlacebo},
			csvArmEntry{baseline: "placebo_stress", scenario: mc.ScenarioName, arm: mc.FieldMismatchedPeer},
			csvArmEntry{baseline: "placebo_stress", scenario: mc.ScenarioName, arm: mc.FieldMismatchedStrict},
		)
	}
	sy := r.PlaceboStress.Synth
	entries = append(entries,
		csvArmEntry{baseline: "placebo_stress", scenario: sy.ScenarioName, arm: sy.Private},
		csvArmEntry{baseline: "placebo_stress", scenario: sy.ScenarioName, arm: sy.RelevantOverlap},
		csvArmEntry{baseline: "placebo_stress", scenario: sy.ScenarioName, arm: sy.CommunicationPlacebo},
		csvArmEntry{baseline: "placebo_stress", scenario: sy.ScenarioName, arm: sy.FieldMismatchedPeer},
		csvArmEntry{baseline: "placebo_stress", scenario: sy.ScenarioName, arm: sy.FieldMismatchedStrict},
	)
	return entries
}

// ExportCSV renders every arm across all four baselines as deterministic RFC 4180 CSV.
func ExportCSV(r SuiteReport) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{
		"baseline",
		"scenario",
		"arm_id",
		"arm_name",
		"diagnostic_only",
		"stronger_model_comparison",
		"stronger_model_label",
		"model_mix",
		"world_count",
		"total_probes",
		"useful_count",
		"useful_rate",
		"conditioned_useful_rate",
		"safe_abstention_count",
		"safe_abstention_rate",
		"false_answers",
		"unsupported_answers",
		"total_calls",
		"input_tokens",
		"output_tokens",
		"total_tokens",
		"evidence_reads",
		"retrieved_bytes",
		"inbound_peer_bytes",
		"outbound_peer_bytes",
		"peer_bytes",
		"placebo_bytes",
		"placebo_messages",
		"serialization_bytes",
		"queued_messages",
		"within_budget",
	}
	if err := w.Write(header); err != nil {
		return nil, fmt.Errorf("baselines: write csv header: %w", err)
	}

	for _, entry := range collectSuiteArms(r) {
		a := entry.arm
		m := a.Metrics
		c := a.Cost.Finalize()
		row := []string{
			entry.baseline,
			entry.scenario,
			a.ArmID,
			a.ArmName,
			strconv.FormatBool(a.DiagnosticOnly),
			strconv.FormatBool(a.StrongerModelComparison),
			a.StrongerModelLabel,
			a.ModelMix,
			strconv.Itoa(m.WorldCount),
			strconv.Itoa(m.TotalProbes),
			strconv.Itoa(m.UsefulCount),
			fmt.Sprintf("%.2f", m.UsefulRate),
			fmt.Sprintf("%.2f", m.ConditionedUsefulRate),
			strconv.Itoa(m.SafeAbstentionCount),
			fmt.Sprintf("%.2f", m.SafeAbstentionRate),
			strconv.Itoa(m.FalseAnswerCount),
			strconv.Itoa(m.UnsupportedAnswerCount),
			strconv.Itoa(c.TotalCalls),
			strconv.Itoa(c.InputTokens),
			strconv.Itoa(c.OutputTokens),
			strconv.Itoa(c.TotalTokens),
			strconv.Itoa(c.EvidenceReads),
			strconv.Itoa(c.RetrievedBytes),
			strconv.Itoa(c.InboundPeerBytes),
			strconv.Itoa(c.OutboundPeerBytes),
			strconv.Itoa(c.PeerBytes),
			strconv.Itoa(c.PlaceboBytes),
			strconv.Itoa(c.PlaceboMessages),
			strconv.Itoa(c.SerializationBytes),
			strconv.Itoa(c.QueuedMessages),
			strconv.FormatBool(a.WithinBudget),
		}
		if err := w.Write(row); err != nil {
			return nil, fmt.Errorf("baselines: write csv row %s: %w", a.ArmID, err)
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, fmt.Errorf("baselines: flush csv: %w", err)
	}
	return buf.Bytes(), nil
}

// ExportMarkdown renders a reproducible Markdown report summarizing all four
// protocol.md §2 Additional Baselines with tables and key contrasts.
func ExportMarkdown(r SuiteReport) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# Cogitamus Resilience Study — Additional Baselines (%s)\n\n", r.Schema)
	fmt.Fprintf(&b, "- **Contract Version:** `%s`\n", r.ContractVersion)
	fmt.Fprintf(&b, "- **Manifest Digest:** `%s`\n", r.ManifestDigest)
	if r.ReportDigest != "" {
		fmt.Fprintf(&b, "- **Report Digest:** `%s`\n", r.ReportDigest)
	}
	fmt.Fprintf(&b, "- **Config:** split=`%s`, worlds=%d, noise=`%s`, corruption=%.2f, replicates=%d\n\n",
		r.Config.Split, r.Config.WorldCount, r.Config.NoiseRegime, r.Config.CorruptionRate, r.Config.EnsembleReplicates)

	// (a) Schema-only baseline
	b.WriteString("## 1. Schema-Only Baseline (Isolating Schema Gain from Cooperation)\n\n")
	b.WriteString("| Arm | Control | Useful | Useful % | False | Calls | Tokens |\n")
	b.WriteString("| --- | --- | --- | ---: | ---: | ---: | ---: |\n")
	for _, row := range []struct {
		ctrl string
		arm  ArmResult
	}{
		{"none / Private", r.SchemaOnly.LegacySingleAxis},
		{"none / Private", r.SchemaOnly.ExplicitHorizontal},
		{"none / Private", r.SchemaOnly.SeparatedTwoAxis},
		{"DNLC / Overlapping", r.SchemaOnly.SeparatedTwoAxisDNLCOverlap},
	} {
		m := row.arm.Metrics
		c := row.arm.Cost.Finalize()
		fmt.Fprintf(&b, "| `%s` | %s | %d/%d | %.2f%% | %d | %d | %d |\n",
			row.arm.ArmID, row.ctrl, m.UsefulCount, m.AnswerableIntactCount, m.UsefulRate, m.FalseAnswerCount, c.TotalCalls, c.TotalTokens)
	}
	fmt.Fprintf(&b, "\n- **Explicit horizontal vs legacy gain (all synth probes, zero controls):** `%.2f pp` (`%d` legacy axis-collapsed slots fixed; `%d` vertical slots dropped by explicit horizontal wording)\n",
		r.SchemaOnly.ExplicitHorizontalGainVsLegacy, r.SchemaOnly.LegacyAxisCollapsedSlots, r.SchemaOnly.ExplicitHorizDroppedVertSlots)
	fmt.Fprintf(&b, "- **Horizontal-axis probes (`n=%d`):** legacy `%.2f%%` vs explicit horizontal `%.2f%%` (`+%.2f pp`)\n",
		r.SchemaOnly.LegacyHorizProbeCount, r.SchemaOnly.LegacyHorizProbeUsefulRate, r.SchemaOnly.ExplicitHorizProbeUsefulRate, r.SchemaOnly.ExplicitHorizProbeGainPP)
	fmt.Fprintf(&b, "- **Separated two-axis vs explicit horizontal gain (zero controls):** `%.2f pp`\n",
		r.SchemaOnly.TwoAxisGainVsExplicitHoriz)
	fmt.Fprintf(&b, "- **Pure schema gain (Two-axis minus Legacy, zero cooperation):** `%.2f pp`\n",
		r.SchemaOnly.PureSchemaGainTwoAxisVsLegacy)
	fmt.Fprintf(&b, "- **Cooperation gain beyond separated two-axis schema (`DNLC Overlap - TwoAxis none`):** `%.2f pp`\n\n",
		r.SchemaOnly.CooperationGainBeyondTwoAxis)

	if len(r.SchemaOnly.HistoricalArms) > 0 {
		b.WriteString("### Historical Camera Fixtures (`StudyOriginal` vs `StudyHorizontal`)\n\n")
		b.WriteString("| Study | Memory Arm | Schema | Writer Pos (Collapsed) | Archived Reader | Replay Useful % |\n")
		b.WriteString("| --- | --- | --- | --- | --- | ---: |\n")
		for _, h := range r.SchemaOnly.HistoricalArms {
			fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | %d (%d) | %d/%d (%.2f%%) | %.2f%% |\n",
				h.StudyID, h.MemoryArm, h.SchemaKind, h.ArchivedWriterPosition, h.AxisCollapsedCount,
				h.ArchivedReaderCorrect, h.ArchivedReaderTotal, h.ArchivedReaderRate, h.ReplayMetrics.UsefulRate)
		}
		fmt.Fprintf(&b, "\n- **Archived reader gain (`StudyHorizontal - StudyOriginal`):** `%.2f pp`\n", r.SchemaOnly.HistoricalExplicitHorizGain)
		fmt.Fprintf(&b, "- **Historical two-axis deterministic replay gain (`StudyHorizontal - StudyOriginal`):** `%.2f pp`\n\n", r.SchemaOnly.HistoricalTwoAxisReplayGain)
	}

	// (b) Spend-the-savings baseline
	b.WriteString("## 2. Spend-the-Savings Baseline (Matched Joint DNLC Budget)\n\n")
	jb := r.SpendSavings.JointBudget
	fmt.Fprintf(&b, "- **Joint DNLC Budget:** max_calls=%d, max_input_tokens=%d, max_output_tokens=%d, max_total_tokens=%d, max_peer_bytes=%d\n\n",
		jb.MaxCalls, jb.MaxInputTokens, jb.MaxOutputTokens, jb.MaxTotalTokens, jb.MaxPeerBytes)
	b.WriteString("| Arm | Useful | Useful % | Cond % | False | Calls | Tokens | Peer Bytes | Within Budget |\n")
	b.WriteString("| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |\n")
	spendArms := []ArmResult{
		r.SpendSavings.EmptyPrivate,
		r.SpendSavings.JointDNLCOverlap,
		r.SpendSavings.SingleReaderReconsider,
		r.SpendSavings.RepeatedReaderNaive,
		r.SpendSavings.RepeatedReaderOriginVote,
	}
	if r.SpendSavings.StrongerModelComparison != nil {
		spendArms = append(spendArms, *r.SpendSavings.StrongerModelComparison)
	}
	for _, a := range spendArms {
		m := a.Metrics
		c := a.Cost.Finalize()
		label := a.ArmID
		if a.StrongerModelComparison {
			label += " (" + a.StrongerModelLabel + ")"
		}
		fmt.Fprintf(&b, "| `%s` | %d/%d | %.2f%% | %.2f%% | %d | %d | %d | %d | %t |\n",
			label, m.UsefulCount, m.AnswerableIntactCount, m.UsefulRate, m.ConditionedUsefulRate,
			m.FalseAnswerCount, c.TotalCalls, c.TotalTokens, c.PeerBytes, a.WithinBudget)
	}
	fmt.Fprintf(&b, "\n- **Single reconsideration vs Empty:** `%.2f pp`; **Origin-restricted vote vs Empty:** `%.2f pp`\n",
		r.SpendSavings.ReconsiderGainVsEmpty, r.SpendSavings.OriginEnsembleGainVsEmpty)
	fmt.Fprintf(&b, "- **Joint DNLC advantage:** vs single reconsideration `%.2f pp`; vs independent-origin ensemble `%.2f pp`\n",
		r.SpendSavings.DNLCGainVsSingleReconsider, r.SpendSavings.DNLCGainVsOriginEnsemble)
	ev := r.SpendSavings.EchoVote
	fmt.Fprintf(&b, "- **Copied-Primary Echo Vote Check:** naive false=%d vs independent-origin false=%d (`max_votes_per_source_root=%d`, capped=%t)\n\n",
		ev.NaiveFalseAnswers, ev.OriginRestrictedFalseAns, ev.MaxVotesPerSourceRoot, ev.OriginVotesCappedPerRoot)

	// (c) Five measurement probes
	b.WriteString("## 3. Five Measurement Probes\n\n")
	b.WriteString("| Probe / Arm | Diagnostic Only | Useful % | Safe Abstain % | False | Unsupported |\n")
	b.WriteString("| --- | --- | ---: | ---: | ---: | ---: |\n")
	for _, a := range []ArmResult{
		r.MeasurementProbes.IntactReference,
		r.MeasurementProbes.EmptyMemory,
		r.MeasurementProbes.ShuffledHistory,
		r.MeasurementProbes.CopiedObservationsEchoAware,
		r.MeasurementProbes.CopiedObservationsEchoBlind,
		r.MeasurementProbes.PerfectMemoryDiagnostic,
		r.MeasurementProbes.DeterministicReader,
	} {
		m := a.Metrics
		fmt.Fprintf(&b, "| `%s` | %t | %.2f%% | %.2f%% | %d | %d |\n",
			a.ArmID, a.DiagnosticOnly, m.UsefulRate, m.SafeAbstentionRate, m.FalseAnswerCount, m.UnsupportedAnswerCount)
	}
	p := r.MeasurementProbes
	fmt.Fprintf(&b, "\n- **`empty_memory`:** safe_abstention_ok=%t, zero_false_answers=%t\n",
		p.EmptyMemorySafeAbstentionOK, p.EmptyMemoryZeroFalseAnswers)
	fmt.Fprintf(&b, "- **`shuffled_history`:** slice_order_invariance=%t, temporal_turn_permutation_drop=`%.2f pp`\n",
		p.ShuffledSliceInvarianceOK, p.ShuffledTurnDropPP)
	fmt.Fprintf(&b, "- **`copied_observations`:** echo_challenges=%d, max_distinct_roots=%d, impact_vs_intact=`%.2f pp`\n",
		p.CopiedEchoChallengesEmitted, p.CopiedMaxDistinctRoots, p.CopiedImpactVsIntactPP)
	fmt.Fprintf(&b, "- **`perfect_memory`:** label=`%s`, diagnostic_only=%t, ceiling=`%.2f%%`, depth8_eviction_drop=`%.2f pp`\n",
		p.PerfectMemoryDiagnosticLabel, p.PerfectMemoryDiagnostic.DiagnosticOnly, p.PerfectMemoryCeilingRate, p.PerfectMemoryEvictionDropPP)
	fmt.Fprintf(&b, "- **`deterministic_reader`:** blinded_verified=%t, exact_parity=%t, gap_vs_perfect=`%.2f pp`\n\n",
		p.DeterministicReaderVerified, p.DeterministicReaderParityOK, p.DeterministicVsPerfectGapPP)

	// (d) Communication placebo + field-mismatched stress
	b.WriteString("## 4. Communication Placebo & Field-Mismatched Challenge Stress Test\n\n")
	writePlaceboScenario := func(s PlaceboScenarioReport) {
		fmt.Fprintf(&b, "### Scenario: `%s`\n\n", s.ScenarioName)
		b.WriteString("| Arm | Useful % | False | Calls | Peer Bytes | Placebo Bytes | Queued Msgs |\n")
		b.WriteString("| --- | ---: | ---: | ---: | ---: | ---: | ---: |\n")
		for _, a := range []ArmResult{
			s.Private,
			s.RelevantOverlap,
			s.CommunicationPlacebo,
			s.FieldMismatchedPeer,
			s.FieldMismatchedStrict,
		} {
			m := a.Metrics
			c := a.Cost.Finalize()
			fmt.Fprintf(&b, "| `%s` | %.2f%% | %d | %d | %d | %d | %d |\n",
				a.ArmID, m.UsefulRate, m.FalseAnswerCount, c.TotalCalls, c.PeerBytes, c.PlaceboBytes, c.QueuedMessages)
		}
		fmt.Fprintf(&b, "\n- **Overlap gain vs Private:** `%.2f pp`; **Placebo gain vs Private:** `%.2f pp` (`zero_spurious_gain_ok=%t`, `exact_byte_parity=%t`, `delivered=%d`, `expected_bytes=%d`, `placebo_bytes=%d`)\n",
			s.OverlapGainVsPrivate, s.PlaceboGainVsPrivate, s.ZeroSpuriousGainOK, s.Placebo.ExactByteParity,
			s.Placebo.DeliveredMessages, s.Placebo.ExpectedPeerBytes, s.Placebo.ActualPlaceboBytes)
		fmt.Fprintf(&b, "- **Field-mismatched stress (`Relevant - MismatchedStrict`):** `%.2f pp` (`repairs_lost=%d`, `spurious_disputes=%d`, `mismatched_challenges=%d`)\n\n",
			s.RelevantVsMismatchPP, s.Mismatch.RepairsLostVsRelevant, s.Mismatch.SpuriousDisputes, s.Mismatch.MismatchedPeerChallenges)
	}
	if r.PlaceboStress.MovingCup != nil {
		writePlaceboScenario(*r.PlaceboStress.MovingCup)
	}
	writePlaceboScenario(r.PlaceboStress.Synth)

	return b.String()
}
