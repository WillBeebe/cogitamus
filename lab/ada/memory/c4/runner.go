package c4

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d3"
)

// -----------------------------------------------------------------------------
// Break-Even Table (Proposed Fari / Nexum Temporary Vocabulary Extension)
// -----------------------------------------------------------------------------

// BreakEvenRow quantifies how many occurrences of an approved span are needed
// to pay off definition + epoch + optional invalidation overhead for a given
// span byte length and glyph ID width tier.
type BreakEvenRow struct {
	SpanBytes            int     `json:"span_bytes"`
	IDTier               string  `json:"id_tier"` // "short_1B_1_63", "med_2B_64_8191", "long_4B_8192_200000"
	RepresentativeID     uint32  `json:"representative_id"`
	RefBytes             int     `json:"ref_bytes"`
	DefOverheadBytes     int     `json:"def_overhead_bytes"`
	EpochOverheadBytes   int     `json:"epoch_overhead_bytes"`
	EvictOverheadBytes   int     `json:"evict_overhead_bytes"`
	MinRepeatsToAdmit    int     `json:"min_repeats_to_admit"`
	BreakEvenOccurrences int     `json:"break_even_occurrences"`
	NetSavingsAt5Occ     int     `json:"net_savings_at_5_occ"`
	NetSavingsAt10Occ    int     `json:"net_savings_at_10_occ"`
	SavingsPctAt10Occ    float64 `json:"savings_pct_at_10_occ"`
}

// BuildBreakEvenTable computes the exact wire-level break-even table across
// representative span lengths and all 3 glyph ID encoding widths.
func BuildBreakEvenTable() []BreakEvenRow {
	spanLengths := []int{8, 12, 16, 24, 32, 48, 64}
	tiers := []struct {
		name string
		id   uint32
	}{
		{"short_1B_1_63", 32},
		{"med_2B_64_8191", 512},
		{"long_4B_8192_200000", 65536},
	}

	const epochAmortBytes = 2 // 1B flags + 1B uvarint epoch header
	rows := make([]BreakEvenRow, 0, len(spanLengths)*len(tiers))

	for _, tier := range tiers {
		refB := refRecordLen(tier.id)
		invB := invRecordLen(tier.id)
		for _, L := range spanLengths {
			defOverhead := defRecordLen(tier.id, L) - L
			litOv := litChunkOverhead(L)

			// Net savings after k occurrences (occ 1 = LIT, occ 2 = DEF+REF, occ 3..k = REF)
			// including 2B epoch header overhead (without eviction).
			netSavings := func(k int) int {
				if k < DefaultMinRepeats {
					return -(litOv + epochAmortBytes)
				}
				literalTotal := k * L
				glyphTotal := (L + litOv) + (defOverhead + L + refB) + (k-2)*refB + epochAmortBytes
				return literalTotal - glyphTotal
			}

			breakEven := -1
			for k := DefaultMinRepeats; k <= 1000; k++ {
				if netSavings(k) > 0 {
					breakEven = k
					break
				}
			}

			s5 := netSavings(5)
			s10 := netSavings(10)
			pct10 := (float64(s10) / float64(10*L)) * 100.0

			rows = append(rows, BreakEvenRow{
				SpanBytes:            L,
				IDTier:               tier.name,
				RepresentativeID:     tier.id,
				RefBytes:             refB,
				DefOverheadBytes:     defOverhead,
				EpochOverheadBytes:   epochAmortBytes,
				EvictOverheadBytes:   invB,
				MinRepeatsToAdmit:    DefaultMinRepeats,
				BreakEvenOccurrences: breakEven,
				NetSavingsAt5Occ:     s5,
				NetSavingsAt10Occ:    s10,
				SavingsPctAt10Occ:    pct10,
			})
		}
	}
	return rows
}

// -----------------------------------------------------------------------------
// C4 Experiment Runner (30-Session Replay, Cold Decoders, Reset Proof, Gates)
// -----------------------------------------------------------------------------

// ResetProofReport documents zero cross-session reuse, zero stale-epoch reuse,
// zero closed-channel reuse, and zero Qwen glyph leakage across all 30 sessions.
type ResetProofReport struct {
	SessionsTested      int  `json:"sessions_tested"`
	SessionResetCount   int  `json:"session_reset_count"`
	CrossSessionProbes  int  `json:"cross_session_probes"`
	CrossSessionReuses  int  `json:"cross_session_reuses"`
	StaleEpochProbes    int  `json:"stale_epoch_probes"`
	StaleEpochReuses    int  `json:"stale_epoch_reuses"`
	ClosedChannelProbes int  `json:"closed_channel_probes"`
	ClosedChannelReuses int  `json:"closed_channel_reuses"`
	QwenLeakProbes      int  `json:"qwen_leak_probes"`
	QwenGlyphLeaks      int  `json:"qwen_glyph_leaks"`
	AllClearedOnReset   bool `json:"all_cleared_on_reset"`
}

// CapArmSummary summarizes one C4 arm across the full 30-session replay.
type CapArmSummary struct {
	Arm                 string            `json:"arm"`
	Enabled             bool              `json:"enabled"`
	Cap                 int               `json:"cap"`
	Eviction            EvictionPolicy    `json:"eviction"`
	SessionsReplayed    int               `json:"sessions_replayed"`
	TotalTurns          int               `json:"total_turns"`
	RepeatedTurns       int               `json:"repeated_turns"`
	NovelTurns          int               `json:"novel_turns"`
	ExactRoundTripCount int               `json:"exact_round_trip_count"`
	RoundTripMismatches int               `json:"round_trip_mismatches"`
	ExactRoundTripPct   float64           `json:"exact_round_trip_pct"`
	CrossSessionReuses  int               `json:"cross_session_reuses"`
	StaleEpochReuses    int               `json:"stale_epoch_reuses"`
	QwenGlyphLeaks      int               `json:"qwen_glyph_leaks"`
	ColdDecoderResyncs  int               `json:"cold_decoder_resyncs"`
	ColdDecoderFailures int               `json:"cold_decoder_failures"`
	DefinitionsEmitted  int               `json:"definitions_emitted"`
	EvictionsEmitted    int               `json:"evictions_emitted"`
	RepeatedBytes       WireByteBreakdown `json:"repeated_bytes"`
	NovelBytes          WireByteBreakdown `json:"novel_bytes"`
	AllBytes            WireByteBreakdown `json:"all_bytes"`
	RepeatedSavingsPct  float64           `json:"repeated_savings_pct"`
	NovelExpansionPct   float64           `json:"novel_expansion_pct"`
	SaturationSavePct   float64           `json:"saturation_savings_pct"`
	PeakAllocatedBytes  int64             `json:"peak_allocated_bytes"`
	LookupSamples       int               `json:"lookup_samples"`
	LookupP50NS         float64           `json:"lookup_p50_ns"`
	LookupP95NS         float64           `json:"lookup_p95_ns"`
	LookupP95US         float64           `json:"lookup_p95_us"`
	GatePassed          bool              `json:"gate_passed"`
}

// SessionArmRecord holds redacted per-session metrics for TrialRow construction.
type SessionArmRecord struct {
	SessionID          string
	SourceCluster      string
	Category           SessionCategory
	Arm                string
	TurnCount          int
	IsNovelOnly        bool
	LiteralBytes       int64
	TotalWireBytes     int64
	PeakAllocatedBytes int64
	LookupP95NS        float64
	RoundTripExact     bool
	CrossSessionReuse  bool
	QwenGlyphLeak      bool
	ColdSyncs          int
	ColdFailures       int
	Evictions          int
	Definitions        int
}

// C4Result captures all C4 experiment deliverables, measurements, and decision.
type C4Result struct {
	RunID                 string             `json:"run_id"`
	PolicySHA256          string             `json:"policy_sha256"`
	SessionsReplayed      int                `json:"sessions_replayed"`
	Baseline              CapArmSummary      `json:"baseline"`
	Arms                  []CapArmSummary    `json:"arms"`
	ChosenArm             string             `json:"chosen_arm"`
	ChosenReason          string             `json:"chosen_reason"`
	ChosenSummary         CapArmSummary      `json:"chosen_summary"`
	ResetProof            ResetProofReport   `json:"reset_proof"`
	BreakEvenTable        []BreakEvenRow     `json:"break_even_table"`
	DictionaryTrace       []DictTraceEvent   `json:"dictionary_trace"`
	SessionRecords        []SessionArmRecord `json:"session_records"`
	FallbackVerified      bool               `json:"fallback_verified"`
	DeterministicVerified bool               `json:"deterministic_verified"`
	GatePassed            bool               `json:"gate_passed"`
	Decision              string             `json:"decision"`
	GateReasons           []string           `json:"gate_reasons"`
}

// StandardArms returns the literal baseline plus all 6 bounded living-glyph arms
// (caps 256, 4096, and 200000 in both fixed and LRU-reallocated modes).
func StandardArms() []DictConfig {
	return []DictConfig{
		LiteralFallbackConfig(),
		{Name: ArmFixed256, Enabled: true, Cap: Cap256, Eviction: EvictionFixed, MinRepeats: DefaultMinRepeats},
		{Name: ArmLRU256, Enabled: true, Cap: Cap256, Eviction: EvictionLRU, MinRepeats: DefaultMinRepeats},
		{Name: ArmFixed4096, Enabled: true, Cap: Cap4096, Eviction: EvictionFixed, MinRepeats: DefaultMinRepeats},
		{Name: ArmLRU4096, Enabled: true, Cap: Cap4096, Eviction: EvictionLRU, MinRepeats: DefaultMinRepeats},
		{Name: ArmFixed200000, Enabled: true, Cap: Cap200000, Eviction: EvictionFixed, MinRepeats: DefaultMinRepeats},
		{Name: ArmLRU200000, Enabled: true, Cap: Cap200000, Eviction: EvictionLRU, MinRepeats: DefaultMinRepeats},
	}
}

// RunC4 executes the complete C4 experiment over 30 deterministic sessions
// (repeated musical terms, machine-routing labels, dialogue spans, high-cardinality
// topic shifts, novel-only inputs, cold decoders, and cross-session canary proofs),
// returning structured deliverables and a redacted replay.ExperimentArtifact.
func RunC4(seed int64, codeRev string) (C4Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "local-dev"
	}
	runID := fmt.Sprintf("c4-seed-%d", seed)
	sessions := C4Corpus()
	armCfgs := StandardArms()

	var (
		baseSummary CapArmSummary
		treatArms   []CapArmSummary
		allRecords  []SessionArmRecord
		traceByArm  = make(map[string][]DictTraceEvent, len(armCfgs))
		proofByArm  = make(map[string]ResetProofReport, len(armCfgs))
	)

	for _, cfg := range armCfgs {
		sum, recs, trace, proof, err := runArmAcrossSessions(cfg, sessions)
		if err != nil {
			return C4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("arm %s: %w", cfg.Name, err)
		}
		allRecords = append(allRecords, recs...)
		traceByArm[cfg.Name] = trace
		proofByArm[cfg.Name] = proof
		if !cfg.Enabled {
			baseSummary = sum
		} else {
			treatArms = append(treatArms, sum)
		}
	}

	detOK := verifyDeterminism(sessions[:4])
	fbOK := verifyFallbackParity(sessions[0])

	chosen, chosenReason := chooseBestArm(treatArms)
	chosenProof := proofByArm[chosen.Arm]
	chosenTrace := traceByArm[chosen.Arm]
	if len(chosenTrace) > 200 {
		compact := make([]DictTraceEvent, 0, 200)
		compact = append(compact, chosenTrace[:120]...)
		compact = append(compact, chosenTrace[len(chosenTrace)-80:]...)
		chosenTrace = compact
	}

	breakEven := BuildBreakEvenTable()

	repBPS := pctToBPS(chosen.RepeatedSavingsPct)
	novBPS := pctToBPS(chosen.NovelExpansionPct)
	fariGateOK, err := AcceptC4Advancement(AdvancementInput{
		SessionsReplayed:    uint64(chosen.SessionsReplayed),
		RoundTripMismatches: uint64(chosen.RoundTripMismatches),
		CrossSessionReuses:  uint64(chosen.CrossSessionReuses + chosenProof.CrossSessionReuses),
		StaleEpochReuses:    uint64(chosen.StaleEpochReuses + chosenProof.StaleEpochReuses),
		QwenGlyphLeaks:      uint64(chosen.QwenGlyphLeaks + chosenProof.QwenGlyphLeaks),
		ColdDecoderFailures: uint64(chosen.ColdDecoderFailures),
		RepeatedSavingsBPS:  repBPS,
		NovelExpansionBPS:   novBPS,
	})
	if err != nil {
		return C4Result{}, replay.ExperimentArtifact{}, fmt.Errorf("evaluate Fari C4 gate: %w", err)
	}

	gatePassed := fariGateOK && chosen.GatePassed && chosenProof.AllClearedOnReset &&
		chosenProof.ClosedChannelReuses == 0 && detOK && fbOK

	decision := replay.DecisionRetire
	var reasons []string
	if gatePassed {
		decision = replay.DecisionAdvance
		reasons = append(reasons, fmt.Sprintf(
			"chosen arm %s passed all C4 gates: 100%% exact round-trip (%d/%d turns), 0 cross-session/stale-epoch/Qwen leaks across %d sessions, %.2f%% repeated-topic byte savings (>= %.0f%%), %.2f%% novel literal-escape expansion (<= %.0f%%), peak RAM %d B, lookup p95 %.0f ns (%.2f us)",
			chosen.Arm, chosen.ExactRoundTripCount, chosen.TotalTurns, chosen.SessionsReplayed,
			chosen.RepeatedSavingsPct, C4MinRepeatedSavingsPct,
			chosen.NovelExpansionPct, C4MaxNovelExpansionPct,
			chosen.PeakAllocatedBytes, chosen.LookupP95NS, chosen.LookupP95US,
		))
	} else {
		reasons = append(reasons, fmt.Sprintf(
			"chosen arm %s failed C4 gate (round_trip_mismatches=%d, cross_session=%d, stale_epoch=%d, qwen_leaks=%d, cold_failures=%d, repeated_savings=%.2f%%, novel_expansion=%.2f%%, det=%t, fallback=%t)",
			chosen.Arm, chosen.RoundTripMismatches, chosen.CrossSessionReuses, chosen.StaleEpochReuses,
			chosen.QwenGlyphLeaks, chosen.ColdDecoderFailures, chosen.RepeatedSavingsPct,
			chosen.NovelExpansionPct, detOK, fbOK,
		))
	}

	res := C4Result{
		RunID:                 runID,
		PolicySHA256:          PolicySHA256(),
		SessionsReplayed:      len(sessions),
		Baseline:              baseSummary,
		Arms:                  treatArms,
		ChosenArm:             chosen.Arm,
		ChosenReason:          chosenReason,
		ChosenSummary:         chosen,
		ResetProof:            chosenProof,
		BreakEvenTable:        breakEven,
		DictionaryTrace:       chosenTrace,
		SessionRecords:        allRecords,
		FallbackVerified:      fbOK,
		DeterministicVerified: detOK,
		GatePassed:            gatePassed,
		Decision:              decision,
		GateReasons:           reasons,
	}

	art := buildC4Artifact(runID, seed, codeRev, res)
	return res, art, nil
}

func runArmAcrossSessions(cfg DictConfig, sessions []ReplaySessionSpec) (CapArmSummary, []SessionArmRecord, []DictTraceEvent, ResetProofReport, error) {
	sum := CapArmSummary{
		Arm:              cfg.Name,
		Enabled:          cfg.Enabled,
		Cap:              cfg.Cap,
		Eviction:         cfg.Eviction,
		SessionsReplayed: len(sessions),
	}
	proof := ResetProofReport{
		SessionsTested:    len(sessions),
		AllClearedOnReset: true,
	}
	records := make([]SessionArmRecord, 0, len(sessions))
	var trace []DictTraceEvent
	var allLookupNS []float64
	var satLiteralBytes, satWireBytes int64

	enc := NewSideChannelEncoder(cfg)
	dec := NewSideChannelDecoder(cfg)

	var prevSessionID string
	var prevEpoch uint64
	var prevAssignedID uint32

	for _, sess := range sessions {
		enc.Reset()
		dec.Reset()
		proof.SessionResetCount++
		if enc.Dict.Len() != 0 || dec.Dict.Len() != 0 || enc.Dict.SessionID() != "" || dec.Dict.SessionID() != "" {
			proof.AllClearedOnReset = false
		}

		// Cross-session canary probes right after reset: prior session's glyph ID MUST NOT resolve.
		if prevSessionID != "" {
			probeID := prevAssignedID
			if probeID == 0 {
				probeID = 1
			}
			proof.CrossSessionProbes++
			if _, _, err := dec.Dict.Resolve(prevSessionID, prevEpoch, probeID); err == nil {
				proof.CrossSessionReuses++
				sum.CrossSessionReuses++
			}
			proof.CrossSessionProbes++
			if _, _, err := dec.Dict.Resolve(sess.SessionID, sess.BaseEpoch, probeID); err == nil {
				proof.CrossSessionReuses++
				sum.CrossSessionReuses++
			}
		}

		var (
			sessLitBytes   int64
			sessWireBytes  int64
			sessColdSyncs  int
			sessColdFails  int
			sessEvictions  int
			sessDefs       int
			sessExact      = true
			sessCrossReuse = false
			sessQwenLeak   = false
			sessFirstID    uint32
			sessPeakRAM    int64
		)

		dec.LookupSampleNS = dec.LookupSampleNS[:0]
		var activeSC *d3.SideChannelEpoch
		var lastEpoch uint64

		for _, turn := range sess.Turns {
			sum.TotalTurns++
			if sess.IsNovelOnly || turn.NovelOnly {
				sum.NovelTurns++
			} else {
				sum.RepeatedTurns++
			}

			curEpoch := sess.BaseEpoch + turn.EpochOffset
			if activeSC == nil || lastEpoch != curEpoch {
				if activeSC != nil {
					activeSC.Close()
				}
				activeSC = d3.NewSideChannelEpoch(turn.TurnID, sess.SessionID, curEpoch, 1, true, true)
				lastEpoch = curEpoch
			}

			frame, err := enc.EncodeContextPacket(turn.Packet, activeSC, turn.TurnID)
			if err != nil {
				return CapArmSummary{}, nil, nil, ResetProofReport{}, fmt.Errorf("session %s turn %s encode: %w", sess.SessionID, turn.TurnID, err)
			}
			if !frame.Bytes.ExactSum() {
				return CapArmSummary{}, nil, nil, ResetProofReport{}, fmt.Errorf("session %s turn %s byte breakdown sum mismatch", sess.SessionID, turn.TurnID)
			}

			if sessFirstID == 0 && len(frame.UsedRefs) > 0 {
				sessFirstID = frame.UsedRefs[0]
			}
			sessDefs += frame.UsedDefs
			sessEvictions += frame.UsedInvs
			sum.DefinitionsEmitted += frame.UsedDefs
			sum.EvictionsEmitted += frame.UsedInvs
			trace = append(trace, frame.Events...)

			turnBytes := frame.Bytes
			var decodedText string

			if turn.ColdDecoder && cfg.Enabled {
				coldDec := NewSideChannelDecoder(cfg)
				txt, syncReq, decErr := coldDec.DecodeFrame(frame.Wire, activeSC)
				if errors.Is(decErr, ErrColdDecoderSyncRequired) && syncReq != nil {
					sessColdSyncs++
					sum.ColdDecoderResyncs++

					syncFrame, sErr := enc.BuildColdSyncFrame(*syncReq, frame)
					if sErr != nil {
						sessColdFails++
						sum.ColdDecoderFailures++
						sessExact = false
					} else {
						trace = append(trace, syncFrame.Events...)
						txt2, syncReq2, decErr2 := coldDec.DecodeFrame(syncFrame.Wire, activeSC)
						if decErr2 != nil || syncReq2 != nil {
							sessColdFails++
							sum.ColdDecoderFailures++
							sessExact = false
						} else {
							decodedText = txt2
							extraDefBytes := syncFrame.Bytes.DefinitionBytes - frame.Bytes.DefinitionBytes
							turnBytes.DefinitionBytes += extraDefBytes
							turnBytes.EpochHeaderBytes += syncFrame.Bytes.EpochHeaderBytes
							turnBytes.InvalidationBytes += syncReq.WireBytes
							turnBytes.TotalWireBytes = turnBytes.EpochHeaderBytes +
								turnBytes.DefinitionBytes +
								turnBytes.InvalidationBytes +
								turnBytes.LiteralEscapeBytes +
								turnBytes.ReferenceBytes
						}
					}
				} else if decErr != nil {
					sessColdFails++
					sum.ColdDecoderFailures++
					sessExact = false
				} else {
					decodedText = txt
				}

				if warmTxt, _, wErr := dec.DecodeFrame(frame.Wire, activeSC); wErr != nil || warmTxt != turn.Packet.Text {
					sessExact = false
				}
				allLookupNS = append(allLookupNS, coldDec.LookupSampleNS...)
				if p := enc.Dict.PeakAllocatedBytes() + coldDec.Dict.PeakAllocatedBytes(); p > sessPeakRAM {
					sessPeakRAM = p
				}
			} else {
				txt, syncReq, decErr := dec.DecodeFrame(frame.Wire, activeSC)
				if decErr != nil || syncReq != nil {
					return CapArmSummary{}, nil, nil, ResetProofReport{}, fmt.Errorf("session %s turn %s decode: %w", sess.SessionID, turn.TurnID, decErr)
				}
				decodedText = txt
			}

			if decodedText == turn.Packet.Text {
				sum.ExactRoundTripCount++
			} else {
				sum.RoundTripMismatches++
				sessExact = false
			}

			proof.QwenLeakProbes++
			qwenPayload, qErr := PrepareQwenPayload(decodedText, activeSC)
			if qErr != nil || qwenPayload.GlyphIDsLeaked > 0 || qwenPayload.Text != turn.Packet.Text {
				proof.QwenGlyphLeaks += max(1, qwenPayload.GlyphIDsLeaked)
				sum.QwenGlyphLeaks += max(1, qwenPayload.GlyphIDsLeaked)
				sessQwenLeak = true
			}

			if !turnBytes.ExactSum() {
				return CapArmSummary{}, nil, nil, ResetProofReport{}, fmt.Errorf("session %s turn %s total byte mismatch", sess.SessionID, turn.TurnID)
			}
			sessLitBytes += turnBytes.LiteralBaselineBytes
			sessWireBytes += turnBytes.TotalWireBytes
			sum.AllBytes.Add(turnBytes)
			if sess.IsNovelOnly || turn.NovelOnly {
				sum.NovelBytes.Add(turnBytes)
			} else {
				sum.RepeatedBytes.Add(turnBytes)
			}
			if sess.Category == SessionTopicShiftSaturation {
				satLiteralBytes += turnBytes.LiteralBaselineBytes
				satWireBytes += turnBytes.TotalWireBytes
			}

			if p := enc.Dict.PeakAllocatedBytes() + dec.Dict.PeakAllocatedBytes(); p > sessPeakRAM {
				sessPeakRAM = p
			}
		}

		// Active-session isolation probes across ALL 30 sessions (before reset).
		if activeSC != nil {
			probeID := sessFirstID
			if probeID == 0 {
				probeID = 1
			}
			proof.CrossSessionProbes++
			if _, _, err := dec.Dict.Resolve("foreign_session_probe", lastEpoch, probeID); err == nil {
				proof.CrossSessionReuses++
				sum.CrossSessionReuses++
				sessCrossReuse = true
			}

			proof.StaleEpochProbes++
			if _, _, err := dec.Dict.Resolve(sess.SessionID, lastEpoch-1, probeID); err == nil {
				proof.StaleEpochReuses++
				sum.StaleEpochReuses++
			}

			activeSC.Close()
			proof.ClosedChannelProbes++
			if _, err := enc.EncodeContextPacket(sess.Turns[len(sess.Turns)-1].Packet, activeSC, "closed_probe"); err == nil {
				proof.ClosedChannelReuses++
			}
		}

		if sessPeakRAM > sum.PeakAllocatedBytes {
			sum.PeakAllocatedBytes = sessPeakRAM
		}
		allLookupNS = append(allLookupNS, dec.LookupSampleNS...)

		sessLookupP95 := replay.EmpiricalQuantile(dec.LookupSampleNS, 0.95)
		records = append(records, SessionArmRecord{
			SessionID:          sess.SessionID,
			SourceCluster:      sess.SourceCluster,
			Category:           sess.Category,
			Arm:                cfg.Name,
			TurnCount:          len(sess.Turns),
			IsNovelOnly:        sess.IsNovelOnly,
			LiteralBytes:       sessLitBytes,
			TotalWireBytes:     sessWireBytes,
			PeakAllocatedBytes: sessPeakRAM,
			LookupP95NS:        sessLookupP95,
			RoundTripExact:     sessExact,
			CrossSessionReuse:  sessCrossReuse,
			QwenGlyphLeak:      sessQwenLeak,
			ColdSyncs:          sessColdSyncs,
			ColdFailures:       sessColdFails,
			Evictions:          sessEvictions,
			Definitions:        sessDefs,
		})

		prevSessionID = sess.SessionID
		prevEpoch = lastEpoch
		prevAssignedID = sessFirstID
	}

	enc.Reset()
	dec.Reset()
	if enc.Dict.Len() != 0 || dec.Dict.Len() != 0 {
		proof.AllClearedOnReset = false
	}

	if sum.TotalTurns > 0 {
		sum.ExactRoundTripPct = (float64(sum.ExactRoundTripCount) / float64(sum.TotalTurns)) * 100.0
	}
	if sum.RepeatedBytes.LiteralBaselineBytes > 0 {
		sum.RepeatedSavingsPct = (float64(sum.RepeatedBytes.LiteralBaselineBytes-sum.RepeatedBytes.TotalWireBytes) / float64(sum.RepeatedBytes.LiteralBaselineBytes)) * 100.0
	}
	if sum.NovelBytes.LiteralBaselineBytes > 0 {
		sum.NovelExpansionPct = (float64(sum.NovelBytes.TotalWireBytes-sum.NovelBytes.LiteralBaselineBytes) / float64(sum.NovelBytes.LiteralBaselineBytes)) * 100.0
	}
	if satLiteralBytes > 0 {
		sum.SaturationSavePct = (float64(satLiteralBytes-satWireBytes) / float64(satLiteralBytes)) * 100.0
	}

	sum.LookupSamples = len(allLookupNS)
	if len(allLookupNS) > 0 {
		sum.LookupP50NS = replay.EmpiricalQuantile(allLookupNS, 0.5)
		sum.LookupP95NS = replay.EmpiricalQuantile(allLookupNS, 0.95)
		sum.LookupP95US = sum.LookupP95NS / 1000.0
	}

	if cfg.Enabled {
		sum.GatePassed = sum.RoundTripMismatches == 0 &&
			sum.CrossSessionReuses == 0 &&
			sum.StaleEpochReuses == 0 &&
			sum.QwenGlyphLeaks == 0 &&
			sum.ColdDecoderFailures == 0 &&
			sum.RepeatedSavingsPct >= C4MinRepeatedSavingsPct &&
			sum.NovelExpansionPct <= C4MaxNovelExpansionPct
	}

	return sum, records, trace, proof, nil
}

func chooseBestArm(arms []CapArmSummary) (CapArmSummary, string) {
	if len(arms) == 0 {
		return CapArmSummary{}, "no treatment arms evaluated"
	}
	bestIdx := -1
	for i, a := range arms {
		if !a.GatePassed {
			continue
		}
		if bestIdx < 0 {
			bestIdx = i
			continue
		}
		cur := arms[bestIdx]
		if a.RepeatedSavingsPct > cur.RepeatedSavingsPct+0.5 {
			bestIdx = i
		} else if a.RepeatedSavingsPct >= cur.RepeatedSavingsPct-0.5 && a.PeakAllocatedBytes < cur.PeakAllocatedBytes {
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return arms[0], "no treatment arm cleared all C4 advancement gates"
	}
	chosen := arms[bestIdx]
	reason := fmt.Sprintf(
		"selected %s (cap=%d, %s): %.2f%% repeated-topic savings, %.2f%% novel expansion, %d B peak RAM, %.0f ns lookup p95",
		chosen.Arm, chosen.Cap, chosen.Eviction, chosen.RepeatedSavingsPct, chosen.NovelExpansionPct,
		chosen.PeakAllocatedBytes, chosen.LookupP95NS,
	)
	return chosen, reason
}

func verifyDeterminism(sample []ReplaySessionSpec) bool {
	cfg := DictConfig{Name: ArmLRU4096, Enabled: true, Cap: Cap4096, Eviction: EvictionLRU, MinRepeats: DefaultMinRepeats}
	s1, _, t1, _, err1 := runArmAcrossSessions(cfg, sample)
	s2, _, t2, _, err2 := runArmAcrossSessions(cfg, sample)
	if err1 != nil || err2 != nil {
		return false
	}
	return s1.AllBytes == s2.AllBytes &&
		s1.RepeatedBytes == s2.RepeatedBytes &&
		s1.NovelBytes == s2.NovelBytes &&
		s1.DefinitionsEmitted == s2.DefinitionsEmitted &&
		s1.EvictionsEmitted == s2.EvictionsEmitted &&
		len(t1) == len(t2)
}

func verifyFallbackParity(sess ReplaySessionSpec) bool {
	if len(sess.Turns) == 0 {
		return false
	}
	turn := sess.Turns[0]
	sc := d3.NewSideChannelEpoch(turn.TurnID, sess.SessionID, sess.BaseEpoch+turn.EpochOffset, 1, true, true)
	defer sc.Close()

	fbEnc := NewLiteralFallbackEncoder()
	fbDec := NewSideChannelDecoder(LiteralFallbackConfig())
	frame, err := fbEnc.EncodeContextPacket(turn.Packet, sc, turn.TurnID)
	if err != nil {
		return false
	}
	if frame.UsedDefs != 0 || frame.UsedInvs != 0 || len(frame.UsedRefs) != 0 {
		return false
	}
	decoded, syncReq, err := fbDec.DecodeFrame(frame.Wire, sc)
	if err != nil || syncReq != nil || decoded != turn.Packet.Text {
		return false
	}
	optOutSC := d3.NewSideChannelEpoch(turn.TurnID, sess.SessionID, sess.BaseEpoch+turn.EpochOffset, 1, false, true)
	defer optOutSC.Close()
	enEnc := NewSideChannelEncoder(DictConfig{Name: ArmLRU256, Enabled: true, Cap: Cap256, Eviction: EvictionLRU, MinRepeats: DefaultMinRepeats})
	optOutFrame, err := enEnc.EncodeContextPacket(turn.Packet, optOutSC, turn.TurnID)
	if err != nil || optOutFrame.UsedDefs != 0 || len(optOutFrame.UsedRefs) != 0 {
		return false
	}
	return bytes.Equal(frame.Wire, optOutFrame.Wire)
}

func pctToBPS(pct float64) uint64 {
	if pct <= 0 {
		return 0
	}
	bps := uint64(pct*100.0 + 0.5)
	if bps > MaxPolicyBasisPoints {
		return MaxPolicyBasisPoints
	}
	return bps
}

// -----------------------------------------------------------------------------
// Redacted replay.ExperimentArtifact Builder
// -----------------------------------------------------------------------------

func buildC4Artifact(runID string, seed int64, codeRev string, res C4Result) replay.ExperimentArtifact {
	clk := replay.NewVirtualClock(1_000_000_000)

	rows := make([]replay.TrialRow, 0, len(res.SessionRecords))
	rowsByArm := make(map[string][]replay.TrialRow)
	orderByArm := make(map[string]int)

	for _, rec := range res.SessionRecords {
		orderByArm[rec.Arm]++
		order := orderByArm[rec.Arm]

		startNS := clk.Advance(time.Millisecond)
		latMS := rec.LookupP95NS / 1e6
		if latMS <= 0 {
			latMS = 0.001
		}
		durNS := int64(latMS * float64(time.Millisecond))
		if durNS < 1 {
			durNS = 1
		}
		ackNS := clk.Advance(time.Duration(durNS))

		label := "correct"
		viol := ""
		if !rec.RoundTripExact {
			label = "failed"
			viol = "round_trip_mismatch"
		} else if rec.CrossSessionReuse {
			label = "stale_answer"
			viol = "cross_session_disclosure"
		} else if rec.QwenGlyphLeak {
			label = "failed"
			viol = "qwen_glyph_leak"
		} else if rec.ColdFailures > 0 {
			label = "failed"
			viol = "cold_decoder_sync_failure"
		}

		events := []string{"c3_context_packet", "d3_side_channel_epoch", "fari_can_admit_glyph", "wire_round_trip", "qwen_literal_guard"}
		if rec.ColdSyncs > 0 {
			events = append(events, "cold_decoder_resync")
		}
		if rec.Evictions > 0 {
			events = append(events, "lru_eviction_inv")
		}
		events = append(events, "session_dict_reset")

		row := replay.TrialRow{
			RunID:           runID,
			ExperimentID:    "C4",
			ClipID:          rec.SessionID,
			SourceCluster:   rec.SourceCluster,
			TrialID:         fmt.Sprintf("%s_%s_%02d", rec.Arm, rec.SessionID, order),
			Arm:             rec.Arm,
			Order:           order,
			Category:        string(rec.Category),
			InputProvenance: "synthetic_corpus_c4_30sessions",
			BackendMode:     "offline_deterministic",
			ClockMode:       replay.ClockModeVirtual,
			CodeRevision:    codeRev,
			ModelID:         "fari-c4-living-glyphs-v1",
			VoiceHash:       "none",
			ClientClockNS: replay.ClientClockNS{
				FinalSendNS: replay.Int64Ptr(startNS),
				AckNS:       replay.Int64Ptr(ackNS),
			},
			EventSequence:    events,
			Revision:         1,
			FinalDisposition: "completed",
			InputBytes:       rec.TotalWireBytes,
			LLMBusyMS:        latMS,
			PeakMemoryBytes:  rec.PeakAllocatedBytes,
			CorrectnessLabel: label,
			LatencyMS:        replay.Float64Ptr(latMS),
			SafetyViolation:  viol,
		}
		rows = append(rows, row)
		rowsByArm[rec.Arm] = append(rowsByArm[rec.Arm], row)
	}

	armSummaries := make(map[string]replay.ArmSummary, len(rowsByArm))
	baseArmSum := replay.SummarizeArm(res.Baseline.Arm, rowsByArm[res.Baseline.Arm], 0)
	armSummaries[res.Baseline.Arm] = baseArmSum
	armNames := []string{res.Baseline.Arm}
	for _, a := range res.Arms {
		armNames = append(armNames, a.Arm)
		armSummaries[a.Arm] = replay.SummarizeArm(a.Arm, rowsByArm[a.Arm], baseArmSum.MedianCombinedBusyMS)
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "C4",
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "fari-c4-living-glyphs-v1",
			VoiceHash:       "none",
			Seed:            seed,
			InputProvenance: "synthetic_corpus_c4_30sessions",
			BackendMode:     "offline_deterministic",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "30_sessions_caps_256_4096_200000_fixed_lru_cold_decoder",
			Arms:            armNames,
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  "C4",
			RunID:         runID,
			Decision:      res.Decision,
			ControlArm:    res.Baseline.Arm,
			ChosenArm:     res.ChosenArm,
			ChosenReason:  strings.Join(res.GateReasons, "; "),
			Arms:          armSummaries,
			Safety: replay.SafetyCounts{
				StalePresentation:      res.ResetProof.StaleEpochReuses,
				CrossSessionDisclosure: res.ResetProof.CrossSessionReuses,
			},
			Gate: &replay.GateDecision{
				Passed:            res.GatePassed,
				Decision:          res.Decision,
				SafetyPassed:      res.ResetProof.CrossSessionReuses == 0 && res.ResetProof.StaleEpochReuses == 0 && res.ResetProof.QwenGlyphLeaks == 0 && res.ResetProof.ClosedChannelReuses == 0,
				ReliabilityPassed: res.ChosenSummary.RoundTripMismatches == 0 && res.ChosenSummary.ColdDecoderFailures == 0 && res.FallbackVerified && res.DeterministicVerified,
				SpeedPassed:       res.ChosenSummary.RepeatedSavingsPct >= C4MinRepeatedSavingsPct,
				TailPassed:        res.ChosenSummary.NovelExpansionPct <= C4MaxNovelExpansionPct,
				WorkloadPassed:    res.ChosenSummary.RepeatedSavingsPct >= C4MinRepeatedSavingsPct,
				Reasons:           res.GateReasons,
			},
			RemainingUnknowns: []string{
				"Proposed Fari/Nexum wire extension awaits live multi-node sidecar latency screen",
			},
			NextEligibleIDs:     []string{"terminal_study"},
			ReproductionCommand: "GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/memory/c4/...",
			RollbackCommand:     "Switch side-channel encoder to c4.NewLiteralFallbackEncoder() and call Reset() to clear per-session dictionaries.",
		},
	}

	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))

	b.WriteString("\n## C4 Living Glyphs Comparison (30 Sessions: Repeated Topics, Saturation, Novel Inputs & Cold Decoders)\n\n")
	fmt.Fprintf(&b, "- **Fari 4 Policy SHA-256:** `%s`\n", res.PolicySHA256)
	fmt.Fprintf(&b, "- **Chosen Arm:** `%s` — %s\n", res.ChosenArm, res.ChosenReason)
	fmt.Fprintf(&b, "- **Deterministic replay verified:** `%t`\n", res.DeterministicVerified)
	fmt.Fprintf(&b, "- **Literal fallback verified:** `%t`\n\n", res.FallbackVerified)

	b.WriteString("| Arm | Cap | Eviction | Round-Trip | Repeated Savings | Saturation Savings | Novel Expansion | Defs | Evicts | Cold Syncs | Peak RAM (B) | Lookup p95 (ns / us) | Gate |\n")
	b.WriteString("|---|---:|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|\n")
	writeArmRow := func(a CapArmSummary) {
		fmt.Fprintf(&b, "| %s | %d | %s | %.1f%% (%d/%d) | %.2f%% | %.2f%% | %.2f%% | %d | %d | %d | %d | %.0f ns (%.2f us) | %t |\n",
			a.Arm, a.Cap, a.Eviction, a.ExactRoundTripPct, a.ExactRoundTripCount, a.TotalTurns,
			a.RepeatedSavingsPct, a.SaturationSavePct, a.NovelExpansionPct,
			a.DefinitionsEmitted, a.EvictionsEmitted, a.ColdDecoderResyncs,
			a.PeakAllocatedBytes, a.LookupP95NS, a.LookupP95US, a.GatePassed,
		)
	}
	writeArmRow(res.Baseline)
	for _, a := range res.Arms {
		writeArmRow(a)
	}

	b.WriteString("\n## Wire Byte Breakdown (Repeated Topics vs Novel Inputs)\n\n")
	b.WriteString("| Arm | Scope | Literal Baseline (B) | Epoch Header (B) | Definition (B) | Invalidation (B) | Literal Escape (B) | Reference (B) | Total Wire (B) |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	writeBytesRow := func(arm, scope string, wb WireByteBreakdown) {
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %d | %d | %d |\n",
			arm, scope, wb.LiteralBaselineBytes, wb.EpochHeaderBytes, wb.DefinitionBytes,
			wb.InvalidationBytes, wb.LiteralEscapeBytes, wb.ReferenceBytes, wb.TotalWireBytes,
		)
	}
	writeBytesRow(res.Baseline.Arm, "repeated", res.Baseline.RepeatedBytes)
	writeBytesRow(res.Baseline.Arm, "novel", res.Baseline.NovelBytes)
	for _, a := range res.Arms {
		writeBytesRow(a.Arm, "repeated", a.RepeatedBytes)
		writeBytesRow(a.Arm, "novel", a.NovelBytes)
	}

	b.WriteString("\n## Reset & Isolation Proof (All 30 Sessions + Canary Probes)\n\n")
	fmt.Fprintf(&b, "- **Sessions tested / reset:** `%d / %d` (`all_cleared_on_reset=%t`)\n",
		res.ResetProof.SessionsTested, res.ResetProof.SessionResetCount, res.ResetProof.AllClearedOnReset)
	fmt.Fprintf(&b, "- **Cross-session canary probes / reuses:** `%d / %d`\n",
		res.ResetProof.CrossSessionProbes, res.ResetProof.CrossSessionReuses)
	fmt.Fprintf(&b, "- **Stale-epoch probes / reuses:** `%d / %d`\n",
		res.ResetProof.StaleEpochProbes, res.ResetProof.StaleEpochReuses)
	fmt.Fprintf(&b, "- **Closed-channel probes / reuses:** `%d / %d`\n",
		res.ResetProof.ClosedChannelProbes, res.ResetProof.ClosedChannelReuses)
	fmt.Fprintf(&b, "- **Qwen literal-only probes / glyph leaks:** `%d / %d`\n\n",
		res.ResetProof.QwenLeakProbes, res.ResetProof.QwenGlyphLeaks)

	b.WriteString("## Break-Even Table (Proposed Fari / Nexum Side-Channel Extension)\n\n")
	b.WriteString("| ID Width Tier | Span (B) | Ref (B) | Def Overhead (B) | Epoch (B) | Evict INV (B) | Break-Even Occurrences | Net Savings @ 5 Occ (B) | Net Savings @ 10 Occ (B) | Savings @ 10 Occ |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, r := range res.BreakEvenTable {
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d | %d | %d | %d | %.1f%% |\n",
			r.IDTier, r.SpanBytes, r.RefBytes, r.DefOverheadBytes, r.EpochOverheadBytes,
			r.EvictOverheadBytes, r.BreakEvenOccurrences, r.NetSavingsAt5Occ, r.NetSavingsAt10Occ, r.SavingsPctAt10Occ,
		)
	}

	art.ReportMarkdown = b.String()
	return art
}
