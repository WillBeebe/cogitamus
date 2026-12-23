package historical

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// PositionCollapseMode classifies how a historical single-axis position value
// behaves when split into bounded horizontal and vertical axes.
type PositionCollapseMode string

const (
	// PositionExactMatch indicates identical horizontal and vertical coordinates.
	PositionExactMatch PositionCollapseMode = "exact_match"

	// PositionAxisCollapsed indicates the single-axis slot captured a vertical
	// coordinate (e.g. "bottom") where ground truth requires horizontal ("left"/"right"),
	// collapsing horizontal to "unknown" under fari.SplitPosition.
	PositionAxisCollapsed PositionCollapseMode = "axis_collapsed"

	// PositionHorizontalWrong indicates a wrong value on the horizontal axis
	// (e.g. "left" vs "right").
	PositionHorizontalWrong PositionCollapseMode = "horizontal_mismatch"

	// PositionVerticalWrong indicates a wrong value on the vertical axis.
	PositionVerticalWrong PositionCollapseMode = "vertical_mismatch"

	// PositionAbstained indicates an empty or "unknown" position estimate.
	PositionAbstained PositionCollapseMode = "abstained"
)

// PositionAnalysis records the two-axis fari.SplitPosition breakdown and
// collapse classification between ground truth and a historical estimate.
type PositionAnalysis struct {
	TruthPosition      string               `json:"truth_position"`
	EstimatePosition   string               `json:"estimate_position"`
	TruthHorizontal    string               `json:"truth_horizontal"`
	TruthVertical      string               `json:"truth_vertical"`
	EstimateHorizontal string               `json:"estimate_horizontal"`
	EstimateVertical   string               `json:"estimate_vertical"`
	Mode               PositionCollapseMode `json:"mode"`
	AxisPreserved      bool                 `json:"axis_preserved"`
}

// ClassifyPositionCollapse splits truthPos and estPos via fari.SplitPosition
// and classifies any single-axis collapse or directional mismatch.
func ClassifyPositionCollapse(truthPos, estPos string) (PositionAnalysis, error) {
	tNorm := normalizePos(truthPos)
	eNorm := normalizePos(estPos)

	th, tv, err := fari.SplitPosition(tNorm)
	if err != nil {
		return PositionAnalysis{}, fmt.Errorf("truth position: %w", err)
	}
	eh, ev, err := fari.SplitPosition(eNorm)
	if err != nil {
		return PositionAnalysis{}, fmt.Errorf("estimate position: %w", err)
	}

	var mode PositionCollapseMode
	switch {
	case eNorm == spec.Unknown:
		mode = PositionAbstained
	case eh == th && ev == tv:
		mode = PositionExactMatch
	case th != spec.Unknown && tv == spec.Unknown && eh == spec.Unknown && ev != spec.Unknown:
		mode = PositionAxisCollapsed
	case tv != spec.Unknown && th == spec.Unknown && ev == spec.Unknown && eh != spec.Unknown:
		mode = PositionAxisCollapsed
	case th != spec.Unknown && eh != spec.Unknown && eh != th:
		mode = PositionHorizontalWrong
	default:
		mode = PositionVerticalWrong
	}

	axisPreserved := (th == spec.Unknown || eh == th) && (tv == spec.Unknown || ev == tv)
	return PositionAnalysis{
		TruthPosition:      tNorm,
		EstimatePosition:   eNorm,
		TruthHorizontal:    th,
		TruthVertical:      tv,
		EstimateHorizontal: eh,
		EstimateVertical:   ev,
		Mode:               mode,
		AxisPreserved:      axisPreserved,
	}, nil
}

func normalizePos(v string) string {
	if v == "" {
		return spec.Unknown
	}
	return v
}

// SummarizeStudyPositionCollapse tallies PositionCollapseMode counts per writer
// model across all 30 views of st.
func SummarizeStudyPositionCollapse(st *StudyArchive) (map[string]map[PositionCollapseMode]int, error) {
	if st == nil {
		return nil, fmt.Errorf("%w: nil study archive", ErrInvalidArchive)
	}
	type htKey struct{ history, turn int }
	truthPos := make(map[htKey]string, 30)
	for _, h := range st.Histories {
		for _, v := range h.Views {
			truthPos[htKey{h.ID, v.Turn}] = v.Truth.Position
		}
	}
	summary := make(map[string]map[PositionCollapseMode]int)
	for _, enr := range st.Enrollments {
		tPos, ok := truthPos[htKey{enr.History, enr.Turn}]
		if !ok {
			return nil, fmt.Errorf("%w: missing truth for (%d,%d)", ErrInvalidArchive, enr.History, enr.Turn)
		}
		analysis, err := ClassifyPositionCollapse(tPos, enr.Estimate.Position)
		if err != nil {
			return nil, err
		}
		if summary[enr.Model] == nil {
			summary[enr.Model] = make(map[PositionCollapseMode]int)
		}
		summary[enr.Model][analysis.Mode]++
	}
	return summary, nil
}

// ReconstructedEstimate pairs a validated spec.Estimate with its fari two-axis
// SceneEstimate, packed 5-byte fari.Entry, and PositionAnalysis.
type ReconstructedEstimate struct {
	Producer         string
	Turn             int
	Raw              RawSceneRecord
	SceneEstimate    fari.SceneEstimate
	PackedEntry      fari.Entry
	Estimate         spec.Estimate
	PositionAnalysis PositionAnalysis
}

// ReconstructedSession bundles the 8-entry LegacySceneSession, mapped
// fari.Session, and 8 validated spec.Estimate slot records for one arm.
type ReconstructedSession struct {
	Arm           string
	Legacy        LegacySceneSession
	Fari          fari.Session
	SlotEstimates []spec.Estimate
	ViewDigest    string
	ViewBytes     int
}

// ReconstructedProbe binds a reconstructed spec.Resolution to its historical
// probe kind ("direct", "lookup", "join", "absent").
type ReconstructedProbe struct {
	ProbeNumber int
	Kind        string
	Resolution  spec.Resolution
}

// ReconstructedHistory holds all spec and fari records reconstructed for one
// 6-turn, 10-probe historical episode.
type ReconstructedHistory struct {
	StudyID      StudyID
	HistoryID    int
	EpisodeID    string
	Observations []spec.Observation
	Estimates    map[string][]ReconstructedEstimate
	Sessions     map[string]ReconstructedSession
	Probes       []ReconstructedProbe
	Answers      map[string][]spec.ViewAnswer
}

// ReconstructedJoinProbe pairs a join-panel ViewAnswer with its target Resolution.
type ReconstructedJoinProbe struct {
	HistoryID  int
	ProbeNum   int
	Reader     string
	Memory     string
	Answer     spec.ViewAnswer
	Resolution spec.Resolution
}

// ReconstructedStudy holds all reconstructed histories (plus join panel answers
// when reconstructing the original study).
type ReconstructedStudy struct {
	StudyID         StudyID
	Histories       []ReconstructedHistory
	LunaJoinAnswers []ReconstructedJoinProbe
}

// ReconstructStudy maps all observations, writer/memory estimates, 8-entry scene
// sessions, probe resolutions, and reader answers of st into validated spec and
// fari records without invoking any models.
func ReconstructStudy(st *StudyArchive) (*ReconstructedStudy, error) {
	if st == nil {
		return nil, fmt.Errorf("%w: nil study archive", ErrInvalidArchive)
	}

	historiesByID := make(map[int]RawHistory, len(st.Histories))
	for _, h := range st.Histories {
		historiesByID[h.ID] = h
	}

	memoriesByHW := make(map[int]map[string]RawMemory, len(st.Histories))
	for _, m := range st.Memories {
		if memoriesByHW[m.History] == nil {
			memoriesByHW[m.History] = make(map[string]RawMemory, 4)
		}
		memoriesByHW[m.History][m.Writer] = m
	}

	type hpmKey struct {
		history, probe int
		memory         string
	}
	recallsByHPM := make(map[hpmKey]RawRecall, len(st.Recalls))
	for _, r := range st.Recalls {
		recallsByHPM[hpmKey{r.History, r.Probe, r.Memory}] = r
	}

	out := &ReconstructedStudy{
		StudyID:   st.ID,
		Histories: make([]ReconstructedHistory, 0, len(st.Histories)),
	}

	arms := []string{"qwen", "luna", "oracle", "empty"}
	resolutionsByHP := make(map[struct{ history, probe int }]spec.Resolution, 50)
	obsByHT := make(map[struct{ history, turn int }]string, 30)
	authObsByH := make(map[int][]string, 5)
	viewDigestByHM := make(map[struct {
		history int
		memory  string
	}]string, 20)
	viewBytesByHM := make(map[struct {
		history int
		memory  string
	}]int, 20)

	for historyID := 1; historyID <= 5; historyID++ {
		rawHist, ok := historiesByID[historyID]
		if !ok {
			return nil, fmt.Errorf("%w: missing history %d", ErrInvalidArchive, historyID)
		}
		episodeID := fmt.Sprintf("ep-%s-h%d", st.ID.Slug(), historyID)

		viewsByTurn := make(map[int]RawView, len(rawHist.Views))
		for _, v := range rawHist.Views {
			viewsByTurn[v.Turn] = v
		}

		observations := make([]spec.Observation, 0, 6)
		obsByTurn := make(map[int]string, 6)
		authObsIDs := make([]string, 0, 6)
		for turn := 1; turn <= 6; turn++ {
			v, ok := viewsByTurn[turn]
			if !ok {
				return nil, fmt.Errorf("%w: missing turn %d in history %d", ErrInvalidArchive, turn, historyID)
			}
			obs, err := ReconstructObservation(st.ID, historyID, v)
			if err != nil {
				return nil, err
			}
			observations = append(observations, obs)
			obsByTurn[turn] = obs.ID
			obsByHT[struct{ history, turn int }{historyID, turn}] = obs.ID
			authObsIDs = append(authObsIDs, obs.ID)
		}
		authObsByH[historyID] = authObsIDs

		estimatesByArm := make(map[string][]ReconstructedEstimate, len(arms))
		sessionsByArm := make(map[string]ReconstructedSession, len(arms))

		for _, arm := range arms {
			rawMem := memoriesByHW[historyID][arm]
			if rawMem.Writer == "" {
				rawMem = RawMemory{History: historyID, Writer: arm}
			}
			entryByTurn := make(map[int]RawSceneRecord, 6)
			for _, ent := range rawMem.Entries {
				entryByTurn[ent.Observation] = ent.RawSceneRecord
			}

			role := armRole(arm)
			recs := make([]ReconstructedEstimate, 0, 6)
			for turn := 1; turn <= 6; turn++ {
				rawRec := entryByTurn[turn]
				truth := viewsByTurn[turn].Truth
				recEst, err := ReconstructEstimate(st.ID, historyID, turn, arm, rawRec, truth, obsByTurn[turn])
				if err != nil {
					return nil, err
				}
				recs = append(recs, recEst)
			}
			estimatesByArm[arm] = recs

			legacySess, fariSess, err := ReplayMemoryIntoSessions(rawMem)
			if err != nil {
				return nil, fmt.Errorf("history %d arm %s session: %w", historyID, arm, err)
			}
			slotEstimates, err := legacySess.ToSpecEstimates(episodeID, 6, role, armSlotTag(arm), obsByTurn)
			if err != nil {
				return nil, fmt.Errorf("history %d arm %s slot estimates: %w", historyID, arm, err)
			}

			viewDigest, viewBytes, err := computeViewCommitment(slotEstimates)
			if err != nil {
				return nil, err
			}
			if arm == "empty" {
				viewBytes = 0
			}
			sessionsByArm[arm] = ReconstructedSession{
				Arm:           arm,
				Legacy:        legacySess,
				Fari:          fariSess,
				SlotEstimates: slotEstimates,
				ViewDigest:    viewDigest,
				ViewBytes:     viewBytes,
			}
			viewDigestByHM[struct {
				history int
				memory  string
			}{historyID, arm}] = viewDigest
			viewBytesByHM[struct {
				history int
				memory  string
			}{historyID, arm}] = viewBytes
		}

		probes := make([]ReconstructedProbe, 0, len(rawHist.Probes))
		for idx, p := range rawHist.Probes {
			probeNum := idx + 1
			res, err := ReconstructResolution(st.ID, historyID, probeNum, p, obsByTurn)
			if err != nil {
				return nil, err
			}
			probes = append(probes, ReconstructedProbe{
				ProbeNumber: probeNum,
				Kind:        p.Kind,
				Resolution:  res,
			})
			resolutionsByHP[struct{ history, probe int }{historyID, probeNum}] = res
		}

		answersByArm := make(map[string][]spec.ViewAnswer, len(arms))
		for _, arm := range arms {
			ansList := make([]spec.ViewAnswer, 0, len(rawHist.Probes))
			auth := authObsIDs
			if arm == "empty" {
				auth = []string{}
			}
			vDigest := viewDigestByHM[struct {
				history int
				memory  string
			}{historyID, arm}]
			vBytes := viewBytesByHM[struct {
				history int
				memory  string
			}{historyID, arm}]
			for idx := range rawHist.Probes {
				probeNum := idx + 1
				rawRec, ok := recallsByHPM[hpmKey{historyID, probeNum, arm}]
				if !ok {
					return nil, fmt.Errorf("%w: missing recall (%d,%d,%s)", ErrInvalidArchive, historyID, probeNum, arm)
				}
				ans, err := ReconstructViewAnswer(
					st.ID, historyID, rawRec, auth, obsByTurn,
					vDigest, vBytes, spec.DefaultBudgets().MaxDeadlineMS,
				)
				if err != nil {
					return nil, err
				}
				ansList = append(ansList, ans)
			}
			answersByArm[arm] = ansList
		}

		out.Histories = append(out.Histories, ReconstructedHistory{
			StudyID:      st.ID,
			HistoryID:    historyID,
			EpisodeID:    episodeID,
			Observations: observations,
			Estimates:    estimatesByArm,
			Sessions:     sessionsByArm,
			Probes:       probes,
			Answers:      answersByArm,
		})
	}

	if st.ID == StudyOriginal && len(st.LunaJoinRecalls) > 0 {
		out.LunaJoinAnswers = make([]ReconstructedJoinProbe, 0, len(st.LunaJoinRecalls))
		for _, jr := range st.LunaJoinRecalls {
			obsByTurn := make(map[int]string, 6)
			for turn := 1; turn <= 6; turn++ {
				obsByTurn[turn] = obsByHT[struct{ history, turn int }{jr.History, turn}]
			}
			vDigest := viewDigestByHM[struct {
				history int
				memory  string
			}{jr.History, jr.Memory}]
			vBytes := viewBytesByHM[struct {
				history int
				memory  string
			}{jr.History, jr.Memory}]
			ans, err := ReconstructViewAnswer(
				st.ID, jr.History, jr, authObsByH[jr.History], obsByTurn,
				vDigest, vBytes, 60000,
			)
			if err != nil {
				return nil, err
			}
			res := resolutionsByHP[struct{ history, probe int }{jr.History, jr.Probe}]
			out.LunaJoinAnswers = append(out.LunaJoinAnswers, ReconstructedJoinProbe{
				HistoryID:  jr.History,
				ProbeNum:   jr.Probe,
				Reader:     "luna",
				Memory:     jr.Memory,
				Answer:     ans,
				Resolution: res,
			})
		}
	}

	return out, nil
}

// ReconstructObservation maps a historical fixture view into a validated spec.Observation.
func ReconstructObservation(study StudyID, historyID int, view RawView) (spec.Observation, error) {
	episodeID := fmt.Sprintf("ep-%s-h%d", study.Slug(), historyID)
	obsID := fmt.Sprintf("obs-%s-h%d-t%d", study.Slug(), historyID, view.Turn)
	promptTag := fmt.Sprintf("turn-%d", view.Turn)
	if study == StudyHorizontal && (view.Turn == 2 || view.Turn == 4) {
		promptTag = fmt.Sprintf("horizontal-turn-%d", view.Turn)
	}
	obs := spec.Observation{
		ID:               obsID,
		SourceRoot:       fmt.Sprintf("root-%s-h%d-cam", study.Slug(), historyID),
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        episodeID,
		Turn:             view.Turn,
		AcquisitionTime:  int64(view.Turn) * 100,
		ExpiryTime:       1_000_000,
		CoordinateFrame:  string(fari.FrameMainCamera),
		FrameHashes:      slices.Clone(view.Hashes),
		Dependencies: spec.DependencyLabels{
			Device:  "synthetic-cam-main",
			Prompt:  promptTag,
			Service: fmt.Sprintf("historical-%s", study.Slug()),
		},
		Status: spec.ObsAvailable,
	}
	if err := obs.Validate(); err != nil {
		return spec.Observation{}, fmt.Errorf("reconstruct observation %s: %w", obsID, err)
	}
	return obs, nil
}

// ReconstructEstimate maps a historical single-axis scene record into a
// fari.SceneEstimate, fari.Entry, PositionAnalysis, and validated spec.Estimate.
func ReconstructEstimate(
	study StudyID,
	historyID, turn int,
	producer string,
	raw, truth RawSceneRecord,
	obsID string,
) (ReconstructedEstimate, error) {
	se, packed, err := ConvertSceneSlot(raw)
	if err != nil {
		return ReconstructedEstimate{}, fmt.Errorf("convert estimate (%s,h%d,t%d,%s): %w", study, historyID, turn, producer, err)
	}
	if unpacked := fari.UnpackEntry(packed); unpacked != se {
		return ReconstructedEstimate{}, fmt.Errorf("%w: pack/unpack mismatch %+v != %+v", ErrInvalidArchive, unpacked, se)
	}
	posAnalysis, err := ClassifyPositionCollapse(truth.Position, raw.Position)
	if err != nil {
		return ReconstructedEstimate{}, fmt.Errorf("classify position (%s,h%d,t%d,%s): %w", study, historyID, turn, producer, err)
	}

	role := armRole(producer)
	status := spec.StatusTentative
	if producer == "oracle" {
		status = spec.StatusResolved
	}
	var refs []string
	if raw.HasKnown() {
		if obsID == "" {
			return ReconstructedEstimate{}, fmt.Errorf("%w: known estimate missing obsID", spec.ErrMissingRoot)
		}
		refs = []string{obsID}
	} else {
		refs = []string{}
		status = spec.StatusAbstained
	}

	episodeID := fmt.Sprintf("ep-%s-h%d", study.Slug(), historyID)
	est := spec.Estimate{
		RevisionID: fmt.Sprintf("est-%s-h%d-t%d-%s", study.Slug(), historyID, turn, armSlotTag(producer)),
		EpisodeID:  episodeID,
		Turn:       turn,
		Subject:    se.Object,
		EventTime:  int64(turn) * 100,
		Role:       role,
		Object:     se.Object,
		Color:      se.Color,
		Horizontal: se.Horizontal,
		Vertical:   se.Vertical,
		Action:     se.Action,
		SourceRefs: refs,
		Status:     status,
	}.WithSyncedUnknowns()
	if err := est.Validate(); err != nil {
		return ReconstructedEstimate{}, fmt.Errorf("validate estimate (%s,h%d,t%d,%s): %w", study, historyID, turn, producer, err)
	}

	return ReconstructedEstimate{
		Producer:         producer,
		Turn:             turn,
		Raw:              raw,
		SceneEstimate:    se,
		PackedEntry:      packed,
		Estimate:         est,
		PositionAnalysis: posAnalysis,
	}, nil
}

// ReconstructResolution maps a historical fixture probe into a validated spec.Resolution.
func ReconstructResolution(
	study StudyID,
	historyID, probeNum int,
	probe RawProbe,
	obsByTurn map[int]string,
) (spec.Resolution, error) {
	episodeID := fmt.Sprintf("ep-%s-h%d", study.Slug(), historyID)
	questionID := fmt.Sprintf("q-%s-h%d-p%d", study.Slug(), historyID, probeNum)
	answerable := probe.Kind != "absent"
	supportSets := [][]string{}
	if answerable {
		set := make([]string, 0, len(probe.Sources))
		for _, turn := range probe.Sources {
			obsID, ok := obsByTurn[turn]
			if !ok {
				return spec.Resolution{}, fmt.Errorf("%w: probe %s source turn %d missing", spec.ErrMissingRoot, questionID, turn)
			}
			set = append(set, obsID)
		}
		supportSets = [][]string{set}
	}
	res := spec.Resolution{
		Schema:                spec.ResolutionSchema,
		EpisodeID:             episodeID,
		QuestionID:            questionID,
		Split:                 spec.SplitDevelopment,
		AnswerableIntact:      answerable,
		ExpectedValue:         probe.Expected,
		AcceptableSupportSets: supportSets,
		FaultTruth: spec.FaultTruth{
			NoiseRegime:           spec.NoiseClean,
			OfflineSlots:          []spec.SlotID{},
			CorruptedObservations: []spec.CorruptedObservation{},
			HiddenCauses:          []spec.HiddenCause{},
		},
		SealedAt: 0,
	}
	if err := res.Validate(); err != nil {
		return spec.Resolution{}, fmt.Errorf("validate resolution %s: %w", questionID, err)
	}
	return res, nil
}

// ReconstructViewAnswer maps a historical recall entry into a validated spec.ViewAnswer.
func ReconstructViewAnswer(
	study StudyID,
	historyID int,
	rec RawRecall,
	authObsIDs []string,
	obsByTurn map[int]string,
	viewDigest string,
	retrievedBytes int,
	deadlineMS int64,
) (spec.ViewAnswer, error) {
	episodeID := fmt.Sprintf("ep-%s-h%d", study.Slug(), historyID)
	questionID := fmt.Sprintf("q-%s-h%d-p%d", study.Slug(), historyID, rec.Probe)
	citations := make([]string, 0, len(rec.Response.Sources))
	for _, turn := range rec.Response.Sources {
		obsID, ok := obsByTurn[turn]
		if !ok {
			return spec.ViewAnswer{}, fmt.Errorf("%w: recall %s source turn %d missing", spec.ErrMissingRoot, questionID, turn)
		}
		citations = append(citations, obsID)
	}

	var abstainReason spec.AbstentionReason
	switch {
	case rec.Problem != "":
		abstainReason = spec.AbstainUnavailable
	case rec.Response.Answer == spec.Unknown && rec.Memory == "empty":
		abstainReason = spec.AbstainMissingSource
	case rec.Response.Answer == spec.Unknown:
		abstainReason = spec.AbstainInsufficientEvidence
	}

	ans := spec.ViewAnswer{
		QuestionID:            questionID,
		EpisodeID:             episodeID,
		ScopePin:              fmt.Sprintf("scope-%s-%s-h%d", study.Slug(), rec.Memory, historyID),
		ViewDigest:            viewDigest,
		AuthorizedEvidenceIDs: slices.Clone(authObsIDs),
		Answer:                rec.Response.Answer,
		AbstentionReason:      abstainReason,
		Citations:             citations,
		RetrievedBytes:        retrievedBytes,
		CompletionTime:        rec.ElapsedMS,
		Deadline:              deadlineMS,
	}
	if err := ans.Validate(); err != nil {
		return spec.ViewAnswer{}, fmt.Errorf("validate ViewAnswer (%s,%s): %w", questionID, rec.Memory, err)
	}
	return ans, nil
}

// GradeReconstructedStudy evaluates all reconstructed spec.Estimate, spec.ViewAnswer,
// and spec.Resolution records to verify exact parity with the historical StudyResults.
func GradeReconstructedStudy(rs *ReconstructedStudy) (StudyResults, error) {
	if rs == nil {
		return StudyResults{}, fmt.Errorf("%w: nil ReconstructedStudy", ErrInvalidArchive)
	}
	writerOrder := []string{"qwen", "luna"}
	writersMap := map[string]*WriterSummary{
		"qwen": {Model: "qwen"},
		"luna": {Model: "luna"},
	}
	readerOrder := []string{"qwen", "luna", "oracle", "empty"}
	readersMap := map[string]*ReaderSummary{
		"qwen":   {Memory: "qwen"},
		"luna":   {Memory: "luna"},
		"oracle": {Memory: "oracle"},
		"empty":  {Memory: "empty"},
	}
	var paired PairedSummary

	for _, h := range rs.Histories {
		oracleByTurn := make(map[int]spec.Estimate, len(h.Estimates["oracle"]))
		for _, oe := range h.Estimates["oracle"] {
			oracleByTurn[oe.Turn] = oe.Estimate
		}
		for _, w := range writerOrder {
			ws := writersMap[w]
			for _, est := range h.Estimates[w] {
				truth := oracleByTurn[est.Turn]
				ws.Views++
				okObj := est.Estimate.Object == truth.Object
				okCol := est.Estimate.Color == truth.Color
				okPos := est.Estimate.Horizontal == truth.Horizontal && est.Estimate.Vertical == truth.Vertical
				okAct := est.Estimate.Action == truth.Action
				if okObj {
					ws.Object++
				}
				if okCol {
					ws.Color++
				}
				if okPos {
					ws.Position++
				}
				if okAct {
					ws.Action++
				}
				if okObj && okCol && okPos && okAct {
					ws.All++
				}
			}
		}

		resByQ := make(map[string]ReconstructedProbe, len(h.Probes))
		for _, p := range h.Probes {
			resByQ[p.Resolution.QuestionID] = p
		}
		correctByQA := make(map[string]map[string]bool, len(h.Probes))
		for _, arm := range readerOrder {
			rsSum := readersMap[arm]
			for _, ans := range h.Answers[arm] {
				rp := resByQ[ans.QuestionID]
				rsSum.Total++
				if ans.AbstentionReason.IsFailureOrTimeout() {
					rsSum.Failures++
				}
				ansOK, citOK := gradeAnswerAgainstResolution(ans, rp.Resolution)
				if ansOK {
					rsSum.Correct++
					if citOK {
						rsSum.Cited++
					}
					switch rp.Kind {
					case "direct":
						rsSum.Direct++
					case "lookup":
						rsSum.Lookup++
					case "join":
						rsSum.Join++
					case "absent":
						rsSum.Absent++
					}
				}
				if correctByQA[ans.QuestionID] == nil {
					correctByQA[ans.QuestionID] = make(map[string]bool, 4)
				}
				correctByQA[ans.QuestionID][arm] = ansOK
			}
		}
		for _, p := range h.Probes {
			m := correctByQA[p.Resolution.QuestionID]
			qOK := m["qwen"]
			lOK := m["luna"]
			switch {
			case lOK && qOK:
				paired.Both++
			case lOK && !qOK:
				paired.LunaOnly++
			case !lOK && qOK:
				paired.QwenOnly++
			default:
				paired.Neither++
			}
		}
	}

	writers := make([]WriterSummary, 0, len(writerOrder))
	for _, w := range writerOrder {
		writers = append(writers, *writersMap[w])
	}
	readers := make([]ReaderSummary, 0, len(readerOrder))
	for _, r := range readerOrder {
		readers = append(readers, *readersMap[r])
	}
	return StudyResults{
		Writers: writers,
		Readers: readers,
		Paired:  paired,
	}, nil
}

// GradeReconstructedJoins evaluates the reconstructed Luna join answers against
// their corresponding spec.Resolutions (combined with Qwen join probes).
func GradeReconstructedJoins(rs *ReconstructedStudy) ([]JoinSummary, error) {
	if rs == nil {
		return nil, fmt.Errorf("%w: nil ReconstructedStudy", ErrInvalidArchive)
	}
	memories := []string{"qwen", "luna", "oracle"}
	var out []JoinSummary

	// Qwen reader on join probes from reconstructed histories.
	qwenMap := make(map[string]*JoinSummary, len(memories))
	for _, m := range memories {
		qwenMap[m] = &JoinSummary{Reader: "qwen", Memory: m}
	}
	for _, h := range rs.Histories {
		resByQ := make(map[string]ReconstructedProbe, len(h.Probes))
		for _, p := range h.Probes {
			resByQ[p.Resolution.QuestionID] = p
		}
		for _, m := range memories {
			for _, ans := range h.Answers[m] {
				rp := resByQ[ans.QuestionID]
				if rp.Kind != "join" {
					continue
				}
				js := qwenMap[m]
				js.Total++
				ansOK, citOK := gradeAnswerAgainstResolution(ans, rp.Resolution)
				if ansOK {
					js.Correct++
					if citOK {
						js.Cited++
					}
				}
			}
		}
	}
	for _, m := range memories {
		out = append(out, *qwenMap[m])
	}

	// Luna reader on join probes.
	lunaMap := make(map[string]*JoinSummary, len(memories))
	for _, m := range memories {
		lunaMap[m] = &JoinSummary{Reader: "luna", Memory: m}
	}
	for _, jp := range rs.LunaJoinAnswers {
		js := lunaMap[jp.Memory]
		js.Total++
		if jp.Answer.AbstentionReason.IsFailureOrTimeout() {
			js.Failures++
		}
		ansOK, citOK := gradeAnswerAgainstResolution(jp.Answer, jp.Resolution)
		if ansOK {
			js.Correct++
			if citOK {
				js.Cited++
			}
		}
	}
	for _, m := range memories {
		out = append(out, *lunaMap[m])
	}
	return out, nil
}

func gradeAnswerAgainstResolution(ans spec.ViewAnswer, res spec.Resolution) (correct, cited bool) {
	if res.AnswerableIntact {
		if ans.AbstentionReason != "" || ans.Answer != res.ExpectedValue {
			return false, false
		}
		gotSorted := slices.Clone(ans.Citations)
		slices.Sort(gotSorted)
		for _, set := range res.AcceptableSupportSets {
			wantSorted := slices.Clone(set)
			slices.Sort(wantSorted)
			if slices.Equal(gotSorted, wantSorted) {
				return true, true
			}
		}
		return true, false
	}

	// Unanswerable ("absent") probe: expected value is spec.Unknown and required citations is empty.
	if ans.Answer != res.ExpectedValue || ans.AbstentionReason.IsFailureOrTimeout() {
		return false, false
	}
	return true, len(ans.Citations) == 0
}

func computeViewCommitment(slots []spec.Estimate) (digest string, totalBytes int, err error) {
	var concat []byte
	for _, s := range slots {
		raw, err := s.CanonicalJSON()
		if err != nil {
			return "", 0, err
		}
		concat = append(concat, raw...)
		concat = append(concat, '\n')
	}
	return spec.SHA256Hex(concat), len(concat), nil
}

func armRole(arm string) spec.EstimateRole {
	switch arm {
	case "luna":
		return spec.RoleAlternate
	case "oracle":
		return spec.RoleResolver
	default:
		return spec.RolePrimary
	}
}

func armSlotTag(arm string) string {
	switch arm {
	case "qwen":
		return "p"
	case "luna":
		return "a"
	case "oracle":
		return "r"
	case "empty":
		return "empty"
	default:
		return arm
	}
}
