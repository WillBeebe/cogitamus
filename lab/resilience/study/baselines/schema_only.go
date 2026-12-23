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
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// SchemaKind identifies one schema representation compared in the Schema-only baseline.
type SchemaKind string

const (
	SchemaLegacySingleAxis   SchemaKind = "legacy_4code_single_axis"
	SchemaExplicitHorizontal SchemaKind = "explicit_horizontal_4code"
	SchemaTwoAxis            SchemaKind = "separated_two_axis"
	SchemaTwoAxisCoopDNLC    SchemaKind = "separated_two_axis_dnlc_overlap"
)

// HistoricalSchemaArm captures archived and deterministically replayed results for
// one historical schema study condition.
type HistoricalSchemaArm struct {
	StudyID                historical.StudyID `json:"study_id"`
	SchemaKind             SchemaKind         `json:"schema_kind"`
	MemoryArm              string             `json:"memory_arm"`
	ArchivedWriterAll      int                `json:"archived_writer_all"`
	ArchivedWriterViews    int                `json:"archived_writer_views"`
	ArchivedWriterPosition int                `json:"archived_writer_position"`
	AxisCollapsedCount     int                `json:"axis_collapsed_count"`
	ArchivedReaderCorrect  int                `json:"archived_reader_correct"`
	ArchivedReaderTotal    int                `json:"archived_reader_total"`
	ArchivedReaderRate     float64            `json:"archived_reader_rate"`
	ReplayMetrics          AggregateMetrics   `json:"replay_metrics"`
	Cost                   AccountingLedger   `json:"cost"`
}

// SchemaOnlyConfig configures the protocol.md §2 Schema-only baseline.
type SchemaOnlyConfig struct {
	StudyConfig
	IncludeDamagedWorlds bool `json:"include_damaged_worlds"`
}

// SchemaOnlyReport summarizes the Schema-only baseline across matched synthetic
// worlds and pinned historical archives, isolating pure schema gain from cooperation.
type SchemaOnlyReport struct {
	LegacySingleAxis               ArmResult             `json:"legacy_single_axis"`
	ExplicitHorizontal             ArmResult             `json:"explicit_horizontal"`
	SeparatedTwoAxis               ArmResult             `json:"separated_two_axis"`
	SeparatedTwoAxisDNLCOverlap    ArmResult             `json:"separated_two_axis_dnlc_overlap"`
	ExplicitHorizontalGainVsLegacy float64               `json:"explicit_horizontal_gain_vs_legacy"`
	TwoAxisGainVsExplicitHoriz     float64               `json:"two_axis_gain_vs_explicit_horiz"`
	PureSchemaGainTwoAxisVsLegacy  float64               `json:"pure_schema_gain_two_axis_vs_legacy"`
	CooperationGainBeyondTwoAxis   float64               `json:"cooperation_gain_beyond_two_axis"`
	LegacyHorizProbeCount          int                   `json:"legacy_horiz_probe_count"`
	LegacyHorizProbeUsefulRate     float64               `json:"legacy_horiz_probe_useful_rate"`
	ExplicitHorizProbeUsefulRate   float64               `json:"explicit_horiz_probe_useful_rate"`
	ExplicitHorizProbeGainPP       float64               `json:"explicit_horiz_probe_gain_pp"`
	LegacyAxisCollapsedSlots       int                   `json:"legacy_axis_collapsed_slots"`
	ExplicitHorizDroppedVertSlots  int                   `json:"explicit_horiz_dropped_vert_slots"`
	HistoricalArms                 []HistoricalSchemaArm `json:"historical_arms,omitempty"`
	HistoricalExplicitHorizGain    float64               `json:"historical_explicit_horiz_gain"`
	HistoricalTwoAxisReplayGain    float64               `json:"historical_two_axis_replay_gain"`
}

// RunSchemaOnly executes the Schema-only baseline across matched synthetic
// worlds (with empty control mask `none` to isolate schema from cooperation, plus
// DNLC Overlapping on the two-axis schema to separate cooperation gain) and
// pinned historical camera fixtures.
func RunSchemaOnly(cfg SchemaOnlyConfig) (SchemaOnlyReport, error) {
	normCfg, err := cfg.StudyConfig.normalize()
	if err != nil {
		return SchemaOnlyReport{}, err
	}
	bundles, err := BuildMatchedWorlds(normCfg)
	if err != nil {
		return SchemaOnlyReport{}, err
	}

	nonePrivCond, err := findLogicalCondition(spec.ControlMask{}, spec.ReviewPrivate)
	if err != nil {
		return SchemaOnlyReport{}, err
	}
	dnlcMask := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	dnlcOverCond, err := findLogicalCondition(dnlcMask, spec.ReviewOverlapping)
	if err != nil {
		return SchemaOnlyReport{}, err
	}

	var (
		legReports, expReports, twoReports, dnlcReports []grader.EpisodeReport
		legLedger, expLedger, twoLedger, dnlcLedger     AccountingLedger
		totalLegacyCollapsed                            int
		totalExplicitVertDropped                        int
		horizProbeTotal, legHorizUseful, expHorizUseful int
	)

	for _, b := range bundles {
		ep := b.HealthyEp
		if cfg.IncludeDamagedWorlds {
			ep = b.DamagedEp
		}
		resolutions := b.World.Truth.Resolutions

		epLeg, legCollapsed, err := projectEpisodeThroughLegacyRing(ep, false)
		if err != nil {
			return SchemaOnlyReport{}, fmt.Errorf("legacy ring projection %s: %w", ep.EpisodeID, err)
		}
		totalLegacyCollapsed += legCollapsed

		epExp, expVertDropped, err := projectEpisodeThroughLegacyRing(ep, true)
		if err != nil {
			return SchemaOnlyReport{}, fmt.Errorf("explicit horizontal ring projection %s: %w", ep.EpisodeID, err)
		}
		totalExplicitVertDropped += expVertDropped

		brLeg, err := replay.RunCondition(epLeg, nonePrivCond, resolutions)
		if err != nil {
			return SchemaOnlyReport{}, fmt.Errorf("run legacy single axis: %w", err)
		}
		brExp, err := replay.RunCondition(epExp, nonePrivCond, resolutions)
		if err != nil {
			return SchemaOnlyReport{}, fmt.Errorf("run explicit horizontal: %w", err)
		}
		brTwo, err := replay.RunCondition(ep, nonePrivCond, resolutions)
		if err != nil {
			return SchemaOnlyReport{}, fmt.Errorf("run separated two-axis: %w", err)
		}
		brDNLC, err := replay.RunCondition(ep, dnlcOverCond, resolutions, replay.WithPeerDiagnosisForMissingFields(true))
		if err != nil {
			return SchemaOnlyReport{}, fmt.Errorf("run two-axis DNLC overlap: %w", err)
		}

		legGradeByID := make(map[string]grader.ProbeGrade, len(brLeg.GradeReport.ProbeGrades))
		for _, pg := range brLeg.GradeReport.ProbeGrades {
			legGradeByID[pg.ProbeID] = pg
		}
		expGradeByID := make(map[string]grader.ProbeGrade, len(brExp.GradeReport.ProbeGrades))
		for _, pg := range brExp.GradeReport.ProbeGrades {
			expGradeByID[pg.ProbeID] = pg
		}
		for _, p := range ep.Probes {
			if p.TargetField != spec.FieldHorizontal {
				continue
			}
			lg, lOK := legGradeByID[p.QuestionID]
			eg, eOK := expGradeByID[p.QuestionID]
			if lOK && eOK && lg.AnswerableIntact {
				horizProbeTotal++
				legHorizUseful += lg.Useful
				expHorizUseful += eg.Useful
			}
		}

		legReports = append(legReports, *brLeg.GradeReport)
		expReports = append(expReports, *brExp.GradeReport)
		twoReports = append(twoReports, *brTwo.GradeReport)
		dnlcReports = append(dnlcReports, *brDNLC.GradeReport)

		legLedger = legLedger.Add(LedgerFromEpisode(epLeg, brLeg.Execution, brLeg.Answers))
		expLedger = expLedger.Add(LedgerFromEpisode(epExp, brExp.Execution, brExp.Answers))
		twoLedger = twoLedger.Add(LedgerFromEpisode(ep, brTwo.Execution, brTwo.Answers))
		dnlcLedger = dnlcLedger.Add(LedgerFromEpisode(ep, brDNLC.Execution, brDNLC.Answers))
	}

	legMetrics := AggregateEpisodeReports(legReports)
	expMetrics := AggregateEpisodeReports(expReports)
	twoMetrics := AggregateEpisodeReports(twoReports)
	dnlcMetrics := AggregateEpisodeReports(dnlcReports)

	histDir, err := ResolveHistoricalDir(normCfg.HistoricalDir)
	if err != nil {
		return SchemaOnlyReport{}, err
	}
	histArms, histExpGain, histTwoAxisGain, err := evaluateHistoricalSchemas(histDir)
	if err != nil {
		return SchemaOnlyReport{}, err
	}

	return SchemaOnlyReport{
		LegacySingleAxis: ArmResult{
			ArmID:        "schema_legacy_4code",
			ArmName:      "Legacy 4-code single-axis ring (mask=none)",
			Category:     "schema_only",
			Description:  "Original 4-code single-axis position ring (fari.Depth=8), zero controls/cooperation",
			ModelMix:     DefaultModelMix,
			Metrics:      legMetrics,
			WorldReports: legReports,
			Cost:         legLedger,
			WithinBudget: true,
			Metadata: map[string]string{
				"schema_kind":          string(SchemaLegacySingleAxis),
				"axis_collapsed_slots": strconv.Itoa(totalLegacyCollapsed),
				"cooperation_enabled":  "false",
			},
		},
		ExplicitHorizontal: ArmResult{
			ArmID:        "schema_explicit_horizontal_4code",
			ArmName:      "Explicit horizontal wording 4-code ring (mask=none)",
			Category:     "schema_only",
			Description:  "4-code single-axis ring with explicit horizontal wording (eliminates horizontal collapse, drops vertical), zero cooperation",
			ModelMix:     DefaultModelMix,
			Metrics:      expMetrics,
			WorldReports: expReports,
			Cost:         expLedger,
			WithinBudget: true,
			Metadata: map[string]string{
				"schema_kind":            string(SchemaExplicitHorizontal),
				"vertical_dropped_slots": strconv.Itoa(totalExplicitVertDropped),
				"cooperation_enabled":    "false",
			},
		},
		SeparatedTwoAxis: ArmResult{
			ArmID:        "schema_separated_two_axis",
			ArmName:      "Separated two-axis schema (mask=none)",
			Category:     "schema_only",
			Description:  "Separated Horizontal+Vertical fari.Entry[5]uint8 schema with zero controls/cooperation",
			ModelMix:     DefaultModelMix,
			Metrics:      twoMetrics,
			WorldReports: twoReports,
			Cost:         twoLedger,
			WithinBudget: true,
			Metadata: map[string]string{
				"schema_kind":         string(SchemaTwoAxis),
				"cooperation_enabled": "false",
			},
		},
		SeparatedTwoAxisDNLCOverlap: ArmResult{
			ArmID:        "schema_two_axis_dnlc_overlap",
			ArmName:      "Separated two-axis + DNLC overlapping",
			Category:     "schema_only",
			Description:  "Separated two-axis schema with DNLC overlapping cooperation enabled (isolates cooperation gain from schema gain)",
			ModelMix:     DefaultModelMix,
			Metrics:      dnlcMetrics,
			WorldReports: dnlcReports,
			Cost:         dnlcLedger,
			WithinBudget: true,
			Metadata: map[string]string{
				"schema_kind":         string(SchemaTwoAxisCoopDNLC),
				"cooperation_enabled": "true",
			},
		},
		ExplicitHorizontalGainVsLegacy: expMetrics.UsefulRate - legMetrics.UsefulRate,
		TwoAxisGainVsExplicitHoriz:     twoMetrics.UsefulRate - expMetrics.UsefulRate,
		PureSchemaGainTwoAxisVsLegacy:  twoMetrics.UsefulRate - legMetrics.UsefulRate,
		CooperationGainBeyondTwoAxis:   dnlcMetrics.UsefulRate - twoMetrics.UsefulRate,
		LegacyHorizProbeCount:          horizProbeTotal,
		LegacyHorizProbeUsefulRate:     pct(legHorizUseful, horizProbeTotal),
		ExplicitHorizProbeUsefulRate:   pct(expHorizUseful, horizProbeTotal),
		ExplicitHorizProbeGainPP:       pct(expHorizUseful, horizProbeTotal) - pct(legHorizUseful, horizProbeTotal),
		LegacyAxisCollapsedSlots:       totalLegacyCollapsed,
		ExplicitHorizDroppedVertSlots:  totalExplicitVertDropped,
		HistoricalArms:                 histArms,
		HistoricalExplicitHorizGain:    histExpGain,
		HistoricalTwoAxisReplayGain:    histTwoAxisGain,
	}, nil
}

// projectEpisodeThroughLegacyRing projects both Estimates and ViewReadings
// through historical.LegacySceneSession (4-code [object, color, position, action],
// fari.Depth=8) and decodes via fari.SplitPosition so the unchosen spatial axis
// collapses cleanly to spec.Unknown.
func projectEpisodeThroughLegacyRing(ep replay.EpisodeSpec, explicitHorizontal bool) (replay.EpisodeSpec, int, error) {
	out := cloneEpisodeSpec(ep)

	// Track per-role 8-entry legacy ring sessions matching memoria/scene.
	primRing := &historical.LegacySceneSession{}
	altRing := &historical.LegacySceneSession{}
	collapsedOrDropped := 0

	byTurnEst := make(map[string]spec.Estimate, len(out.Estimates))
	sortedEsts := slices.Clone(out.Estimates)
	slices.SortStableFunc(sortedEsts, func(a, b spec.Estimate) int {
		if a.Turn != b.Turn {
			return a.Turn - b.Turn
		}
		return strings.Compare(string(a.Role), string(b.Role))
	})

	for i := range sortedEsts {
		est := sortedEsts[i]
		pos, dropped := pickSingleAxisPosition(est.Horizontal, est.Vertical, explicitHorizontal)
		if dropped {
			collapsedOrDropped++
		}
		raw := historical.RawSceneRecord{
			Object:   est.Object,
			Color:    est.Color,
			Position: pos,
			Action:   est.Action,
		}
		ring := primRing
		if est.Role == spec.RoleAlternate {
			ring = altRing
		}
		ring.Remember(raw)
		recalled, _ := ring.Recall(0)
		se, _, err := historical.ConvertSceneSlot(recalled)
		if err != nil {
			return replay.EpisodeSpec{}, 0, err
		}
		est.Object = se.Object
		est.Color = se.Color
		est.Horizontal = se.Horizontal
		est.Vertical = se.Vertical
		est.Action = se.Action
		est = est.WithSyncedUnknowns()
		byTurnEst[est.RevisionID] = est
	}
	for i := range out.Estimates {
		if updated, ok := byTurnEst[out.Estimates[i].RevisionID]; ok {
			out.Estimates[i] = updated
		}
	}

	obsDigestUpdates := make(map[string]struct {
		payload string
		frame   string
	}, len(out.ViewReadings))

	for i := range out.ViewReadings {
		vr := out.ViewReadings[i]
		pPos, _ := pickSingleAxisPosition(vr.Horizontal, vr.Vertical, explicitHorizontal)
		pSe, _, err := historical.ConvertSceneSlot(historical.RawSceneRecord{
			Object:   vr.Object,
			Color:    vr.Color,
			Position: pPos,
			Action:   vr.Action,
		})
		if err != nil {
			return replay.EpisodeSpec{}, 0, err
		}
		vr.Object = pSe.Object
		vr.Color = pSe.Color
		vr.Horizontal = pSe.Horizontal
		vr.Vertical = pSe.Vertical
		vr.Action = pSe.Action

		if vr.SecondaryObject != "" {
			sPos, sDropped := pickSingleAxisPosition(vr.SecondaryHorizontal, vr.SecondaryVertical, explicitHorizontal)
			if sDropped {
				collapsedOrDropped++
			}
			sSe, _, err := historical.ConvertSceneSlot(historical.RawSceneRecord{
				Object:   vr.SecondaryObject,
				Color:    vr.SecondaryColor,
				Position: sPos,
				Action:   vr.SecondaryAction,
			})
			if err != nil {
				return replay.EpisodeSpec{}, 0, err
			}
			vr.SecondaryObject = sSe.Object
			vr.SecondaryColor = sSe.Color
			vr.SecondaryHorizontal = sSe.Horizontal
			vr.SecondaryVertical = sSe.Vertical
			vr.SecondaryAction = sSe.Action
		}
		dig, err := vr.ComputePayloadDigest()
		if err != nil {
			return replay.EpisodeSpec{}, 0, err
		}
		fh, err := vr.ComputeFrameHash()
		if err != nil {
			return replay.EpisodeSpec{}, 0, err
		}
		vr.PayloadDigest = dig
		out.ViewReadings[i] = vr
		obsDigestUpdates[vr.ObservationID] = struct {
			payload string
			frame   string
		}{payload: dig, frame: fh}
	}

	for i := range out.Observations {
		if upd, ok := obsDigestUpdates[out.Observations[i].ID]; ok {
			out.Observations[i].PayloadDigest = upd.payload
			out.Observations[i].FrameHashes = []string{upd.frame}
		}
	}
	return out, collapsedOrDropped, nil
}

func pickSingleAxisPosition(horiz, vert string, explicitHorizontal bool) (pos string, axisDropped bool) {
	hKnown := horiz != "" && horiz != spec.Unknown
	vKnown := vert != "" && vert != spec.Unknown
	if explicitHorizontal {
		if hKnown {
			return horiz, vKnown
		}
		if vKnown {
			return vert, false
		}
		return spec.Unknown, false
	}
	// Unguided legacy 4-code observer: lower-row salience ("bottom") collapses
	// horizontal position to "bottom" (matching StudyOriginal Qwen writing "bottom"
	// for lower-row targets), without granting an unprompted "top" vertical oracle.
	if vKnown && vert == "bottom" {
		return vert, hKnown
	}
	if hKnown {
		return horiz, vKnown
	}
	if vKnown {
		return vert, false
	}
	return spec.Unknown, false
}

func evaluateHistoricalSchemas(histDir string) ([]HistoricalSchemaArm, float64, float64, error) {
	if _, err := historical.VerifyTestdata(histDir); err != nil {
		return nil, 0, 0, fmt.Errorf("verify historical archive %q: %w", histDir, err)
	}
	arch, err := historical.LoadArchive(histDir)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("load historical archive: %w", err)
	}

	origStudy, err := arch.Study(historical.StudyOriginal)
	if err != nil {
		return nil, 0, 0, err
	}
	horizStudy, err := arch.Study(historical.StudyHorizontal)
	if err != nil {
		return nil, 0, 0, err
	}

	origCollapse, err := historical.SummarizeStudyPositionCollapse(origStudy)
	if err != nil {
		return nil, 0, 0, err
	}
	horizCollapse, err := historical.SummarizeStudyPositionCollapse(horizStudy)
	if err != nil {
		return nil, 0, 0, err
	}

	origRS, err := historical.ReconstructStudy(origStudy)
	if err != nil {
		return nil, 0, 0, err
	}
	horizRS, err := historical.ReconstructStudy(horizStudy)
	if err != nil {
		return nil, 0, 0, err
	}

	// Evaluate deterministic blinded query replay over Qwen's archived memory in
	// StudyOriginal vs StudyHorizontal vs Oracle two-axis ceiling.
	origQwenMetrics, origQwenCost, err := replayHistoricalMemory(origStudy, origRS, "qwen", false)
	if err != nil {
		return nil, 0, 0, err
	}
	horizQwenMetrics, horizQwenCost, err := replayHistoricalMemory(horizStudy, horizRS, "qwen", false)
	if err != nil {
		return nil, 0, 0, err
	}
	oracleTwoAxisMetrics, oracleTwoAxisCost, err := replayHistoricalMemory(horizStudy, horizRS, "oracle", true)
	if err != nil {
		return nil, 0, 0, err
	}

	origArchWriter := findWriterSummary(origStudy.Results.Writers, "qwen")
	origArchReader := findReaderSummary(origStudy.Results.Readers, "qwen")
	horizArchWriter := findWriterSummary(horizStudy.Results.Writers, "qwen")
	horizArchReader := findReaderSummary(horizStudy.Results.Readers, "qwen")
	oracleArchReader := findReaderSummary(horizStudy.Results.Readers, "oracle")

	arms := []HistoricalSchemaArm{
		{
			StudyID:                historical.StudyOriginal,
			SchemaKind:             SchemaLegacySingleAxis,
			MemoryArm:              "qwen",
			ArchivedWriterAll:      origArchWriter.All,
			ArchivedWriterViews:    origArchWriter.Views,
			ArchivedWriterPosition: origArchWriter.Position,
			AxisCollapsedCount:     origCollapse["qwen"][historical.PositionAxisCollapsed],
			ArchivedReaderCorrect:  origArchReader.Correct,
			ArchivedReaderTotal:    origArchReader.Total,
			ArchivedReaderRate:     pct(origArchReader.Correct, origArchReader.Total),
			ReplayMetrics:          origQwenMetrics,
			Cost:                   origQwenCost,
		},
		{
			StudyID:                historical.StudyHorizontal,
			SchemaKind:             SchemaExplicitHorizontal,
			MemoryArm:              "qwen",
			ArchivedWriterAll:      horizArchWriter.All,
			ArchivedWriterViews:    horizArchWriter.Views,
			ArchivedWriterPosition: horizArchWriter.Position,
			AxisCollapsedCount:     horizCollapse["qwen"][historical.PositionAxisCollapsed],
			ArchivedReaderCorrect:  horizArchReader.Correct,
			ArchivedReaderTotal:    horizArchReader.Total,
			ArchivedReaderRate:     pct(horizArchReader.Correct, horizArchReader.Total),
			ReplayMetrics:          horizQwenMetrics,
			Cost:                   horizQwenCost,
		},
		{
			StudyID:                historical.StudyHorizontal,
			SchemaKind:             SchemaTwoAxis,
			MemoryArm:              "oracle",
			ArchivedWriterAll:      30,
			ArchivedWriterViews:    30,
			ArchivedWriterPosition: 30,
			AxisCollapsedCount:     0,
			ArchivedReaderCorrect:  oracleArchReader.Correct,
			ArchivedReaderTotal:    oracleArchReader.Total,
			ArchivedReaderRate:     pct(oracleArchReader.Correct, oracleArchReader.Total),
			ReplayMetrics:          oracleTwoAxisMetrics,
			Cost:                   oracleTwoAxisCost,
		},
	}

	histExplicitGain := arms[1].ArchivedReaderRate - arms[0].ArchivedReaderRate
	histTwoAxisReplayGain := horizQwenMetrics.UsefulRate - origQwenMetrics.UsefulRate
	return arms, histExplicitGain, histTwoAxisReplayGain, nil
}

func replayHistoricalMemory(
	st *historical.StudyArchive,
	rs *historical.ReconstructedStudy,
	arm string,
	useTwoAxis bool,
) (AggregateMetrics, AccountingLedger, error) {
	rawByID := make(map[int]historical.RawHistory, len(st.Histories))
	for _, h := range st.Histories {
		rawByID[h.ID] = h
	}

	var reports []grader.EpisodeReport
	var ledger AccountingLedger

	for _, rh := range rs.Histories {
		rawHist := rawByID[rh.HistoryID]
		sess := rh.Sessions[arm]
		obsByTurn := make(map[int]string, len(rh.Observations))
		for _, obs := range rh.Observations {
			obsByTurn[obs.Turn] = obs.ID
		}

		// Build worker-facing turns strictly from reconstructed memory (zero probe expected answers).
		turns := make([]fari.SceneEstimate, 6)
		for turn := 1; turn <= 6; turn++ {
			offset := 6 - turn
			if useTwoAxis {
				se, ok := sess.Fari.Recall(offset)
				if ok {
					turns[turn-1] = se
				}
			} else {
				rawRec, ok := sess.Legacy.Recall(offset)
				if ok {
					turns[turn-1] = fari.SceneEstimate{
						Object:     normHistToken(rawRec.Object),
						Color:      normHistToken(rawRec.Color),
						Horizontal: normHistToken(rawRec.Position),
						Vertical:   normHistToken(rawRec.Position),
						Action:     normHistToken(rawRec.Action),
					}
				}
			}
		}

		answers := make([]spec.ViewAnswer, 0, len(rh.Probes))
		resolutions := make([]spec.Resolution, 0, len(rh.Probes))
		for idx, rp := range rh.Probes {
			rawP := rawHist.Probes[idx]
			ansVal, cites, abstain := answerHistoricalProbe(rh.EpisodeID, rp.Resolution.QuestionID, rawP.Question, turns, obsByTurn, sess.ViewDigest)
			ans := spec.ViewAnswer{
				QuestionID:            rp.Resolution.QuestionID,
				EpisodeID:             rh.EpisodeID,
				ScopePin:              fmt.Sprintf("hist-%s-%s-h%d", st.ID.Slug(), arm, rh.HistoryID),
				ViewDigest:            sess.ViewDigest,
				AuthorizedEvidenceIDs: slices.Clone(cites),
				Answer:                ansVal,
				AbstentionReason:      abstain,
				Citations:             slices.Clone(cites),
				RetrievedBytes:        len(cites) * 64,
				CompletionTime:        50,
				Deadline:              spec.DefaultBudgets().MaxDeadlineMS,
			}
			if err := ans.Validate(); err != nil {
				return AggregateMetrics{}, AccountingLedger{}, err
			}
			answers = append(answers, ans)
			resolutions = append(resolutions, rp.Resolution)

			ledger.ReaderCalls++
			ledger.RetrievedBytes += ans.RetrievedBytes
			ledger.EvidenceReads += len(cites)
			ledger.InputTokens += 64 + (ans.RetrievedBytes+3)/4
			ledger.OutputTokens += 16
		}
		ledger.ObserverCalls += 6
		ledger.InputTokens += 6 * 96
		ledger.OutputTokens += 6 * 32

		rep, err := grader.GradeEpisodeResolutions(answers, resolutions, grader.WithObservations(rh.Observations))
		if err != nil {
			return AggregateMetrics{}, AccountingLedger{}, err
		}
		reports = append(reports, rep)
	}

	ledger = ledger.Finalize()
	ledger.SimulatedWallMS = int64(ledger.TotalCalls) * simulatedCallLatencyMS
	return AggregateEpisodeReports(reports), ledger, nil
}

func answerHistoricalProbe(
	episodeID, questionID, question string,
	turns []fari.SceneEstimate,
	obsByTurn map[int]string,
	viewDigest string,
) (string, []string, spec.AbstentionReason) {
	_, _ = episodeID, questionID
	_ = viewDigest
	q := strings.ToLower(question)

	// Extract observation numbers mentioned in the historical probe.
	obsNums := extractHistObsNumbers(q)
	objTarget := extractHistObject(q)

	resolvePos := func(se fari.SceneEstimate) string {
		if se.Horizontal != "" && se.Horizontal != spec.Unknown {
			return se.Horizontal
		}
		if se.Vertical != "" && se.Vertical != spec.Unknown {
			return se.Vertical
		}
		return spec.Unknown
	}
	resolveAttr := func(se fari.SceneEstimate) string {
		switch {
		case strings.Contains(q, "color"):
			return normHistToken(se.Color)
		case strings.Contains(q, "which object"):
			return normHistToken(se.Object)
		case strings.Contains(q, "where") || strings.Contains(q, "position"):
			return resolvePos(se)
		case strings.Contains(q, "still or moving") || strings.Contains(q, "action"):
			return normHistToken(se.Action)
		default:
			return spec.Unknown
		}
	}

	// Same position comparison between two observations ("observations 2 and 5").
	if strings.Contains(q, "same position") && len(obsNums) >= 2 {
		t1, t2 := obsNums[0], obsNums[1]
		if t1 < 1 || t1 > len(turns) || t2 < 1 || t2 > len(turns) {
			return spec.Unknown, []string{}, spec.AbstainNotObserved
		}
		p1 := resolvePos(turns[t1-1])
		p2 := resolvePos(turns[t2-1])
		if p1 == spec.Unknown || p2 == spec.Unknown {
			return spec.Unknown, []string{}, spec.AbstainInsufficientEvidence
		}
		cites := uniqueOrderedIDs(obsByTurn[t1], obsByTurn[t2])
		if p1 == p2 {
			return "yes", cites, ""
		}
		return "no", cites, ""
	}

	// Immediately after / before object occurrence join.
	if objTarget != "" && (strings.Contains(q, "immediately after") || strings.Contains(q, "immediately before")) {
		matchTurn := findHistObjectTurn(turns, objTarget, strings.Contains(q, "most recent"))
		if matchTurn == 0 {
			return spec.Unknown, []string{}, spec.AbstainNotObserved
		}
		targetTurn := matchTurn + 1
		if strings.Contains(q, "immediately before") {
			targetTurn = matchTurn - 1
		}
		if targetTurn < 1 || targetTurn > len(turns) {
			return spec.Unknown, []string{}, spec.AbstainMissingSource
		}
		val := resolveAttr(turns[targetTurn-1])
		if val == spec.Unknown {
			return spec.Unknown, []string{}, spec.AbstainInsufficientEvidence
		}
		return val, uniqueOrderedIDs(obsByTurn[matchTurn], obsByTurn[targetTurn]), ""
	}

	// Direct observation lookup ("observation N").
	if len(obsNums) == 1 {
		t := obsNums[0]
		if t < 1 || t > len(turns) {
			return spec.Unknown, []string{}, spec.AbstainNotObserved
		}
		val := resolveAttr(turns[t-1])
		if val == spec.Unknown {
			return spec.Unknown, []string{}, spec.AbstainInsufficientEvidence
		}
		return val, []string{obsByTurn[t]}, ""
	}

	// Object lookup ("most recent time it was the focus" / "first time it was the focus" / "when it was the focus").
	if objTarget != "" {
		matchTurn := findHistObjectTurn(turns, objTarget, strings.Contains(q, "most recent"))
		if matchTurn == 0 {
			return spec.Unknown, []string{}, spec.AbstainNotObserved
		}
		val := resolveAttr(turns[matchTurn-1])
		if val == spec.Unknown {
			return spec.Unknown, []string{}, spec.AbstainInsufficientEvidence
		}
		return val, []string{obsByTurn[matchTurn]}, ""
	}

	return spec.Unknown, []string{}, spec.AbstainInsufficientEvidence
}

func extractHistObsNumbers(q string) []int {
	words := strings.FieldsFunc(q, func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	})
	var nums []int
	for i := 0; i < len(words); i++ {
		if (words[i] == "observation" || words[i] == "observations") && i+1 < len(words) {
			if n, err := strconv.Atoi(words[i+1]); err == nil && n > 0 {
				nums = append(nums, n)
			}
			// Handle "observations 2 and 5".
			if i+3 < len(words) && words[i+2] == "and" {
				if n2, err := strconv.Atoi(words[i+3]); err == nil && n2 > 0 {
					nums = append(nums, n2)
				}
			}
		}
	}
	return nums
}

func extractHistObject(q string) string {
	tokens := strings.Fields(q)
	for i := 0; i+1 < len(tokens); i++ {
		w := strings.Trim(tokens[i], "?,.:;!\"'()")
		if w != "the" {
			continue
		}
		cand := strings.Trim(tokens[i+1], "?,.:;!\"'()")
		if cand == "focus" || cand == "final" || cand == "first" || cand == "most" {
			continue
		}
		if spec.IsValidObject(cand) && cand != spec.Unknown {
			return cand
		}
	}
	return ""
}

func findHistObjectTurn(turns []fari.SceneEstimate, obj string, mostRecent bool) int {
	if mostRecent {
		for i := len(turns) - 1; i >= 0; i-- {
			if turns[i].Object == obj {
				return i + 1
			}
		}
		return 0
	}
	for i := 0; i < len(turns); i++ {
		if turns[i].Object == obj {
			return i + 1
		}
	}
	return 0
}

func uniqueOrderedIDs(ids ...string) []string {
	var out []string
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func normHistToken(v string) string {
	if v == "" {
		return spec.Unknown
	}
	return v
}

func findWriterSummary(ws []historical.WriterSummary, model string) historical.WriterSummary {
	for _, w := range ws {
		if w.Model == model {
			return w
		}
	}
	return historical.WriterSummary{}
}

func findReaderSummary(rs []historical.ReaderSummary, mem string) historical.ReaderSummary {
	for _, r := range rs {
		if r.Memory == mem {
			return r
		}
	}
	return historical.ReaderSummary{}
}

var _ = synth.NumTurns
var _ = router.Pass1
