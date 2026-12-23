package visual

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
)

// OfflineScorer reproduces every metric and SHA-256 digest from recorded trials
// and archived ground truth with model access strictly disabled.
type OfflineScorer struct {
	// Invoker must always remain nil; if non-nil, Score fails closed with
	// ErrOfflineModelAccess to guarantee zero model calls during scoring.
	Invoker model.ModelInvoker
}

// Score reproduces all ArmMetrics, PairedMetrics, ReaderMetrics, and canonical
// SHA-256 digests without invoking any model.
func (s OfflineScorer) Score(
	archive *historical.Archive,
	frozenTrials []TrialRecord,
	variedTrials []TrialRecord,
	conflicts []CommonSourceConflict,
) (*OfflineScoreReport, error) {
	if s.Invoker != nil {
		return nil, ErrOfflineModelAccess
	}
	return ScoreOffline(archive, frozenTrials, variedTrials, conflicts)
}

// ScoreOffline independently scores frozen-reader and varied-reader trials
// against archive ground truth with zero model access.
func ScoreOffline(
	archive *historical.Archive,
	frozenTrials []TrialRecord,
	variedTrials []TrialRecord,
	conflicts []CommonSourceConflict,
) (*OfflineScoreReport, error) {
	if archive == nil {
		return nil, fmt.Errorf("%w: nil historical archive", ErrInvalidConfig)
	}

	type shpKey struct {
		study   historical.StudyID
		history int
		probe   int
	}
	probes := make(map[shpKey]historical.RawProbe, 150)
	for _, id := range historical.AllStudies() {
		st, ok := archive.Studies[id]
		if !ok || st == nil {
			return nil, fmt.Errorf("%w: archive missing study %s", ErrInvalidConfig, id)
		}
		for _, h := range st.Histories {
			for idx, p := range h.Probes {
				probes[shpKey{id, h.ID, idx + 1}] = p
			}
		}
	}

	// Score Experiment 1: Frozen reader vs varied evidence.
	type armKey struct {
		study historical.StudyID
		arm   string
	}
	armMap := make(map[armKey]*ArmMetrics)
	type hpKey struct {
		study   historical.StudyID
		history int
		probe   int
	}
	correctBySHP := make(map[hpKey]map[string]bool)

	for _, tr := range frozenTrials {
		probe, ok := probes[shpKey{tr.Study, tr.History, tr.Probe}]
		if !ok {
			return nil, fmt.Errorf("unknown probe (%s, h=%d, p=%d)", tr.Study, tr.History, tr.Probe)
		}
		ak := armKey{tr.Study, tr.MemoryArm}
		am, ok := armMap[ak]
		if !ok {
			am = &ArmMetrics{Study: tr.Study, MemoryArm: tr.MemoryArm}
			armMap[ak] = am
		}
		am.Total++
		am.TotalTokens += tr.Usage.EffectiveTotal()
		am.EstimatedUSD += tr.Usage.EstimatedUSD
		if tr.Error != "" {
			am.Failures++
		}
		if tr.TimedOut {
			am.Timeouts++
		}
		if tr.Unsupported {
			am.Unsupported++
		}

		ansOK := tr.Error == "" && strings.EqualFold(strings.TrimSpace(tr.Answer), strings.TrimSpace(probe.Expected))
		srcOK := sameIntSet(tr.Sources, probe.Sources)
		if ansOK {
			am.Correct++
			if srcOK {
				am.Cited++
			}
			switch probe.Kind {
			case "direct":
				am.Direct++
			case "lookup":
				am.Lookup++
			case "join":
				am.Join++
			case "absent":
				am.Absent++
			}
		}
		hk := hpKey{tr.Study, tr.History, tr.Probe}
		if correctBySHP[hk] == nil {
			correctBySHP[hk] = make(map[string]bool, 4)
		}
		correctBySHP[hk][tr.MemoryArm] = ansOK
	}

	armOrder := map[string]int{"qwen": 0, "luna": 1, "oracle": 2, "empty": 3}
	studyOrder := map[historical.StudyID]int{
		historical.StudyOriginal:   0,
		historical.StudyHorizontal: 1,
		historical.StudyReview:     2,
	}

	armMetrics := make([]ArmMetrics, 0, len(armMap))
	for _, am := range armMap {
		if am.Total > 0 {
			am.Accuracy = float64(am.Correct) / float64(am.Total)
			am.CitationRate = float64(am.Cited) / float64(am.Total)
		}
		armMetrics = append(armMetrics, *am)
	}
	slices.SortFunc(armMetrics, func(a, b ArmMetrics) int {
		if c := cmp.Compare(studyOrder[a.Study], studyOrder[b.Study]); c != 0 {
			return c
		}
		if c := cmp.Compare(armOrder[a.MemoryArm], armOrder[b.MemoryArm]); c != 0 {
			return c
		}
		return cmp.Compare(a.MemoryArm, b.MemoryArm)
	})

	// Paired Luna vs Qwen comparison per study.
	var pairedMetrics []PairedMetrics
	for _, id := range historical.AllStudies() {
		st := archive.Studies[id]
		pm := PairedMetrics{
			Study: id,
			ArmA:  "luna",
			ArmB:  "qwen",
		}
		for _, h := range st.Histories {
			for idx := range h.Probes {
				arms := correctBySHP[hpKey{id, h.ID, idx + 1}]
				if len(arms) == 0 {
					continue
				}
				pm.Total++
				lOK := arms["luna"]
				qOK := arms["qwen"]
				switch {
				case lOK && qOK:
					pm.Both++
				case lOK && !qOK:
					pm.AOnly++
				case !lOK && qOK:
					pm.BOnly++
				default:
					pm.Neither++
				}
			}
		}
		if pm.Total > 0 {
			pairedMetrics = append(pairedMetrics, pm)
		}
	}

	// Score Experiment 2: Frozen evidence vs varied readers.
	readerMap := make(map[string]*ReaderMetrics)
	for _, tr := range variedTrials {
		probe, ok := probes[shpKey{tr.Study, tr.History, tr.Probe}]
		if !ok {
			return nil, fmt.Errorf("unknown varied-reader probe (%s, h=%d, p=%d)", tr.Study, tr.History, tr.Probe)
		}
		rm, ok := readerMap[tr.ReaderID]
		if !ok {
			rm = &ReaderMetrics{
				ReaderID:      tr.ReaderID,
				Model:         tr.Model,
				FailureDomain: tr.FailureDomain,
			}
			readerMap[tr.ReaderID] = rm
		}
		rm.Total++
		rm.TotalTokens += tr.Usage.EffectiveTotal()
		rm.EstimatedUSD += tr.Usage.EstimatedUSD
		if tr.Error != "" {
			rm.Failures++
		}
		if tr.TimedOut {
			rm.Timeouts++
		}
		if tr.Unsupported {
			rm.Unsupported++
		}
		ansOK := tr.Error == "" && strings.EqualFold(strings.TrimSpace(tr.Answer), strings.TrimSpace(probe.Expected))
		srcOK := sameIntSet(tr.Sources, probe.Sources)
		if ansOK {
			rm.Correct++
			if srcOK {
				rm.Cited++
			}
		}
	}
	readerMetrics := make([]ReaderMetrics, 0, len(readerMap))
	for _, rm := range readerMap {
		if rm.Total > 0 {
			rm.Accuracy = float64(rm.Correct) / float64(rm.Total)
			rm.CitationRate = float64(rm.Cited) / float64(rm.Total)
		}
		readerMetrics = append(readerMetrics, *rm)
	}
	slices.SortFunc(readerMetrics, func(a, b ReaderMetrics) int {
		return cmp.Compare(a.ReaderID, b.ReaderID)
	})

	sortedConflicts := slices.Clone(conflicts)
	slices.SortFunc(sortedConflicts, func(a, b CommonSourceConflict) int {
		if c := cmp.Compare(a.ReaderA, b.ReaderA); c != 0 {
			return c
		}
		return cmp.Compare(a.ReaderB, b.ReaderB)
	})

	matchesArchived := checkMatchesArchivedResults(archive, armMetrics, pairedMetrics)

	frozenDigest, err := hashCanonicalJSON(frozenTrials)
	if err != nil {
		return nil, err
	}
	variedDigest, err := hashCanonicalJSON(variedTrials)
	if err != nil {
		return nil, err
	}
	summaryDigest, err := hashCanonicalJSON(struct {
		ArmMetrics            []ArmMetrics           `json:"arm_metrics"`
		PairedMetrics         []PairedMetrics        `json:"paired_metrics"`
		ReaderMetrics         []ReaderMetrics        `json:"reader_metrics"`
		CommonSourceConflicts []CommonSourceConflict `json:"common_source_conflicts"`
	}{
		ArmMetrics:            armMetrics,
		PairedMetrics:         pairedMetrics,
		ReaderMetrics:         readerMetrics,
		CommonSourceConflicts: sortedConflicts,
	})
	if err != nil {
		return nil, err
	}

	return &OfflineScoreReport{
		ArmMetrics:            armMetrics,
		PairedMetrics:         pairedMetrics,
		ReaderMetrics:         readerMetrics,
		CommonSourceConflicts: sortedConflicts,
		FrozenTrialsDigest:    frozenDigest,
		VariedTrialsDigest:    variedDigest,
		SummaryDigest:         summaryDigest,
		MatchesArchivedJSON:   matchesArchived,
	}, nil
}

func checkMatchesArchivedResults(archive *historical.Archive, arms []ArmMetrics, paired []PairedMetrics) bool {
	if len(arms) == 0 || len(paired) == 0 {
		return false
	}
	armIdx := make(map[string]ArmMetrics, len(arms))
	for _, am := range arms {
		armIdx[string(am.Study)+"/"+am.MemoryArm] = am
	}
	pairedIdx := make(map[historical.StudyID]PairedMetrics, len(paired))
	for _, pm := range paired {
		pairedIdx[pm.Study] = pm
	}
	for _, id := range historical.AllStudies() {
		st := archive.Studies[id]
		for _, rs := range st.Results.Readers {
			am, ok := armIdx[string(id)+"/"+rs.Memory]
			if !ok {
				return false
			}
			if am.Correct != rs.Correct || am.Cited != rs.Cited || am.Direct != rs.Direct ||
				am.Lookup != rs.Lookup || am.Join != rs.Join || am.Absent != rs.Absent ||
				am.Total != rs.Total || am.Failures != rs.Failures {
				return false
			}
		}
		pm, ok := pairedIdx[id]
		if !ok {
			return false
		}
		if pm.AOnly != st.Results.Paired.LunaOnly || pm.BOnly != st.Results.Paired.QwenOnly ||
			pm.Both != st.Results.Paired.Both || pm.Neither != st.Results.Paired.Neither {
			return false
		}
	}
	return true
}

func sameIntSet(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	sa := slices.Clone(a)
	sb := slices.Clone(b)
	slices.Sort(sa)
	slices.Sort(sb)
	return slices.Equal(sa, sb)
}

func hashCanonicalJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}
