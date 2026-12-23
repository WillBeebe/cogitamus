package replay

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

type readerContext struct {
	turnByNum       map[int]router.TurnResult
	turnIdxByNum    map[int]int
	totalTurns      int
	memory          fari.Session
	availObs        map[string]spec.Observation
	viewsByTurn     map[int][]synth.ViewReading
	observedObjects map[string]bool
}

type readerFieldObs struct {
	val         string
	refs        []string
	viewDigest  string
	hasConflict bool
	ok          bool
}

// AnswerProbes runs the deterministic blinded fresh reader over routed turn
// resolutions, Fari session memory, and available observations, using
// fari.DecideAbstain without touching ground truth.
func AnswerProbes(ep EpisodeSpec, execRes router.EpisodeResult) ([]spec.ViewAnswer, error) {
	rc := newReaderContext(ep, execRes)

	// Preserve probe input order normalized by (Turn, QuestionID) so output is deterministic.
	probes := slices.Clone(ep.Probes)
	slices.SortStableFunc(probes, func(a, b fari.PublicProbe) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		return strings.Compare(a.QuestionID, b.QuestionID)
	})

	answers := make([]spec.ViewAnswer, 0, len(probes))
	for _, p := range probes {
		ans, err := rc.answerOneProbe(ep.EpisodeID, p)
		if err != nil {
			return nil, err
		}
		answers = append(answers, ans)
	}
	return answers, nil
}

func newReaderContext(ep EpisodeSpec, execRes router.EpisodeResult) *readerContext {
	turnByNum := make(map[int]router.TurnResult, len(execRes.Turns))
	turnIdxByNum := make(map[int]int, len(execRes.Turns))
	for idx, tr := range execRes.Turns {
		turnByNum[tr.Turn] = tr
		turnIdxByNum[tr.Turn] = idx
	}

	availObs := make(map[string]spec.Observation, len(ep.Observations))
	for _, obs := range ep.Observations {
		if obs.Status != spec.ObsAvailable {
			continue
		}
		if slot, ok := ep.ObservationSlots[obs.ID]; ok && ep.OfflineSchedule.IsOffline(slot, obs.Turn) {
			continue
		}
		availObs[obs.ID] = obs
	}

	viewsByTurn := make(map[int][]synth.ViewReading)
	for _, vr := range ep.ViewReadings {
		if _, ok := availObs[vr.ObservationID]; ok {
			viewsByTurn[vr.Turn] = append(viewsByTurn[vr.Turn], vr)
		}
	}
	for t := range viewsByTurn {
		slices.SortFunc(viewsByTurn[t], func(a, b synth.ViewReading) int {
			return strings.Compare(a.ObservationID, b.ObservationID)
		})
	}

	observedObjects := make(map[string]bool)
	for _, tr := range execRes.Turns {
		if obj := tr.Resolution.Resolved.Object; obj != "" && obj != spec.Unknown {
			observedObjects[obj] = true
		}
		if subj := tr.Resolution.Resolved.Subject; subj != "" && subj != spec.Unknown {
			observedObjects[subj] = true
		}
	}
	for off := 0; off < fari.Depth; off++ {
		if se, ok := execRes.Memory.Recall(off); ok && se.Object != "" && se.Object != spec.Unknown {
			observedObjects[se.Object] = true
		}
	}
	for _, vrs := range viewsByTurn {
		for _, vr := range vrs {
			if vr.Object != "" && vr.Object != spec.Unknown {
				observedObjects[vr.Object] = true
			}
			if vr.SecondaryObject != "" && vr.SecondaryObject != spec.Unknown {
				observedObjects[vr.SecondaryObject] = true
			}
		}
	}
	for _, est := range ep.Estimates {
		if hasAnyAvailableRef(availObs, est.SourceRefs) {
			if est.Object != "" && est.Object != spec.Unknown {
				observedObjects[est.Object] = true
			}
			if est.Subject != "" && est.Subject != spec.Unknown {
				observedObjects[est.Subject] = true
			}
		}
	}

	return &readerContext{
		turnByNum:       turnByNum,
		turnIdxByNum:    turnIdxByNum,
		totalTurns:      len(execRes.Turns),
		memory:          execRes.Memory,
		availObs:        availObs,
		viewsByTurn:     viewsByTurn,
		observedObjects: observedObjects,
	}
}

func (rc *readerContext) answerOneProbe(episodeID string, p fari.PublicProbe) (spec.ViewAnswer, error) {
	refTurns := extractPromptTurns(p.Prompt)
	if len(refTurns) == 0 {
		refTurns = []int{p.Turn}
	}
	refObjs := extractPromptObjects(p.Prompt)

	fallbackDigest := func() (string, error) {
		return spec.CanonicalDigest(struct {
			QuestionID string `json:"question_id"`
			Turn       int    `json:"turn"`
		}{QuestionID: p.QuestionID, Turn: p.Turn})
	}

	missingObject := false
	for _, obj := range refObjs {
		if !rc.observedObjects[obj] {
			missingObject = true
			break
		}
	}

	deadline := maxInt64(p.DeadlineTick, 1)
	compTime := minInt64(int64(p.Turn)*50+10, deadline)
	maxCite := spec.DefaultBudgets().MaxCitations
	maxEvid := spec.DefaultBudgets().MaxEvidenceIDs

	var answerStr string
	var abstainReason spec.AbstentionReason
	var authIDs, citations []string
	var viewDig string

	switch {
	case missingObject:
		abstainReason = fari.DecideAbstain(fari.AbstainRouteInput{
			InScope:      true,
			Observed:     false,
			SupportCount: 0,
			Sufficient:   false,
		})
		answerStr = spec.Unknown
		authIDs = []string{}
		citations = []string{}
		var err error
		viewDig, err = fallbackDigest()
		if err != nil {
			return spec.ViewAnswer{}, err
		}

	case isSamePositionPrompt(p.Prompt) && len(refObjs) >= 2:
		t := refTurns[0]
		r1 := rc.resolveObjectAtTurn(refObjs[0], t, p.TargetField)
		r2 := rc.resolveObjectAtTurn(refObjs[1], t, p.TargetField)
		authIDs = mergeInterleavedRefs(rc.availObs, r1.refs, r2.refs, maxEvid)
		hasConflict := r1.hasConflict || r2.hasConflict
		observed := r1.ok && r2.ok && len(authIDs) > 0
		abstainReason = fari.DecideAbstain(fari.AbstainRouteInput{
			InScope:      true,
			Observed:     observed,
			SupportCount: uint64(len(authIDs)),
			Conflicting:  hasConflict,
			Sufficient:   observed && !hasConflict,
		})
		if abstainReason != "" {
			answerStr = spec.Unknown
			citations = []string{}
		} else {
			if r1.val == r2.val {
				answerStr = "yes"
			} else {
				answerStr = "no"
			}
			citations = mergeInterleavedRefs(rc.availObs, r1.refs, r2.refs, maxCite)
		}
		viewDig = r1.viewDigest
		if !spec.IsValidSHA256(viewDig) {
			var err error
			viewDig, err = fallbackDigest()
			if err != nil {
				return spec.ViewAnswer{}, err
			}
		}

	case isTurnComparePrompt(p.Prompt) && len(refTurns) >= 2:
		obj := ""
		if len(refObjs) > 0 {
			obj = refObjs[0]
		}
		r1 := rc.resolveObjectAtTurn(obj, refTurns[0], p.TargetField)
		r2 := rc.resolveObjectAtTurn(obj, refTurns[1], p.TargetField)
		authIDs = mergeInterleavedRefs(rc.availObs, r1.refs, r2.refs, maxEvid)
		hasConflict := r1.hasConflict || r2.hasConflict
		observed := r1.ok && r2.ok && len(authIDs) > 0
		abstainReason = fari.DecideAbstain(fari.AbstainRouteInput{
			InScope:      true,
			Observed:     observed,
			SupportCount: uint64(len(authIDs)),
			Conflicting:  hasConflict,
			Sufficient:   observed && !hasConflict,
		})
		if abstainReason != "" {
			answerStr = spec.Unknown
			citations = []string{}
		} else {
			if r1.val != r2.val {
				answerStr = "yes"
			} else {
				answerStr = "no"
			}
			citations = mergeInterleavedRefs(rc.availObs, r1.refs, r2.refs, maxCite)
		}
		if spec.IsValidSHA256(r1.viewDigest) && spec.IsValidSHA256(r2.viewDigest) {
			var err error
			viewDig, err = spec.CanonicalDigest([]string{r1.viewDigest, r2.viewDigest})
			if err != nil {
				return spec.ViewAnswer{}, err
			}
		} else {
			var err error
			viewDig, err = fallbackDigest()
			if err != nil {
				return spec.ViewAnswer{}, err
			}
		}

	default:
		t := refTurns[0]
		obj := ""
		if len(refObjs) > 0 {
			obj = refObjs[0]
		}
		r := rc.resolveObjectAtTurn(obj, t, p.TargetField)
		authIDs = slices.Clone(r.refs)
		if authIDs == nil {
			authIDs = []string{}
		}
		abstainReason = fari.DecideAbstain(fari.AbstainRouteInput{
			InScope:      true,
			Observed:     r.ok,
			SupportCount: uint64(len(authIDs)),
			Conflicting:  r.hasConflict,
			Sufficient:   r.ok && !r.hasConflict,
		})
		if abstainReason != "" {
			answerStr = spec.Unknown
			citations = []string{}
		} else {
			answerStr = r.val
			if maxCite > 0 && len(authIDs) > maxCite {
				citations = slices.Clone(authIDs[:maxCite])
			} else {
				citations = slices.Clone(authIDs)
			}
		}
		viewDig = r.viewDigest
		if !spec.IsValidSHA256(viewDig) {
			var err error
			viewDig, err = fallbackDigest()
			if err != nil {
				return spec.ViewAnswer{}, err
			}
		}
	}

	ans := spec.ViewAnswer{
		QuestionID:            p.QuestionID,
		EpisodeID:             episodeID,
		ScopePin:              fmt.Sprintf("turn-%d-%s", p.Turn, p.TargetField),
		ViewDigest:            viewDig,
		AuthorizedEvidenceIDs: authIDs,
		Answer:                answerStr,
		AbstentionReason:      abstainReason,
		Citations:             citations,
		RetrievedBytes:        len(authIDs) * 64,
		CompletionTime:        compTime,
		Deadline:              deadline,
	}
	if err := ans.Validate(); err != nil {
		return spec.ViewAnswer{}, fmt.Errorf("validate answer for probe %s: %w", p.QuestionID, err)
	}
	return ans, nil
}

func (rc *readerContext) resolvePrimaryAtTurn(turn int, field spec.EstimateField) readerFieldObs {
	tr, hasTurn := rc.turnByNum[turn]
	if !hasTurn {
		return readerFieldObs{val: spec.Unknown}
	}
	rf := findResolvedField(tr.Resolution.Fields, field)
	refs := collectAvailableRefs(rc.availObs, rf.UsedRefs, tr.Resolution.Resolved.SourceRefs)
	val := rf.Value
	if idx, hasIdx := rc.turnIdxByNum[turn]; hasIdx {
		offset := rc.totalTurns - 1 - idx
		if offset >= 0 && offset < fari.Depth {
			if se, memOK := rc.memory.Recall(offset); memOK {
				memVal := sceneEstimateFieldValue(se, field)
				if (val == "" || val == spec.Unknown) && memVal != "" && memVal != spec.Unknown && rf.Outcome != fari.ResolveUnknown {
					val = memVal
				}
			}
		}
	}
	hasConflict := rf.ConflictDetected && !rf.ConflictResolved
	ok := val != "" && val != spec.Unknown && spec.IsValidAnswer(val) && rf.Outcome != fari.ResolveUnknown && len(refs) > 0
	return readerFieldObs{
		val:         val,
		refs:        refs,
		viewDigest:  tr.Resolution.ViewDigest,
		hasConflict: hasConflict,
		ok:          ok,
	}
}

func (rc *readerContext) resolveSecondaryAtTurn(obj string, turn int, field spec.EstimateField) readerFieldObs {
	vrs := rc.viewsByTurn[turn]
	if len(vrs) == 0 {
		return readerFieldObs{val: spec.Unknown}
	}
	vals := make(map[string]bool)
	var refs []string
	for _, vr := range vrs {
		if vr.SecondaryObject != obj {
			continue
		}
		v := alignedSecondaryViewField(vr, field)
		if v != "" && v != spec.Unknown && spec.IsValidAnswer(v) {
			vals[v] = true
			refs = append(refs, vr.ObservationID)
		}
	}
	var vd string
	if tr, ok := rc.turnByNum[turn]; ok {
		vd = tr.Resolution.ViewDigest
	}
	if len(vals) == 0 {
		return readerFieldObs{val: spec.Unknown, viewDigest: vd}
	}
	if len(vals) > 1 {
		return readerFieldObs{val: spec.Unknown, refs: refs, viewDigest: vd, hasConflict: true}
	}
	var only string
	for v := range vals {
		only = v
	}
	return readerFieldObs{
		val:        only,
		refs:       refs,
		viewDigest: vd,
		ok:         len(refs) > 0,
	}
}

func (rc *readerContext) resolveObjectAtTurn(obj string, turn int, field spec.EstimateField) readerFieldObs {
	if obj != "" {
		hasSecondaryMatch := false
		for _, vr := range rc.viewsByTurn[turn] {
			if vr.SecondaryObject == obj {
				hasSecondaryMatch = true
				break
			}
		}
		if hasSecondaryMatch {
			tr, hasTurn := rc.turnByNum[turn]
			if !hasTurn || (tr.Resolution.Resolved.Object != obj && tr.Resolution.Resolved.Subject != obj) {
				return rc.resolveSecondaryAtTurn(obj, turn, field)
			}
		}
	}
	return rc.resolvePrimaryAtTurn(turn, field)
}

func hasAnyAvailableRef(avail map[string]spec.Observation, refs []string) bool {
	for _, id := range refs {
		if _, ok := avail[id]; ok {
			return true
		}
	}
	return false
}

func sceneEstimateFieldValue(se fari.SceneEstimate, field spec.EstimateField) string {
	switch field {
	case spec.FieldObject:
		return se.Object
	case spec.FieldColor:
		return se.Color
	case spec.FieldHorizontal:
		return se.Horizontal
	case spec.FieldVertical:
		return se.Vertical
	case spec.FieldAction:
		return se.Action
	default:
		return spec.Unknown
	}
}

func alignedSecondaryViewField(vr synth.ViewReading, field spec.EstimateField) string {
	frame := fari.CoordinateFrame(vr.CoordinateFrame)
	switch field {
	case spec.FieldObject:
		return vr.SecondaryObject
	case spec.FieldColor:
		return vr.SecondaryColor
	case spec.FieldHorizontal:
		return fari.AlignHorizontalToMain(frame, vr.SecondaryHorizontal)
	case spec.FieldVertical:
		return fari.AlignVerticalToMain(frame, vr.SecondaryVertical)
	case spec.FieldAction:
		return vr.SecondaryAction
	default:
		return spec.Unknown
	}
}

func extractPromptTurns(prompt string) []int {
	words := strings.FieldsFunc(strings.ToLower(prompt), func(r rune) bool {
		return !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9')
	})
	var turns []int
	for i := 0; i+1 < len(words); i++ {
		if words[i] == "turn" {
			if n, err := strconv.Atoi(words[i+1]); err == nil && n > 0 {
				turns = append(turns, n)
			}
		}
	}
	return turns
}

func extractPromptObjects(prompt string) []string {
	tokens := strings.Fields(strings.ToLower(prompt))
	var objs []string
	seen := make(map[string]bool)
	for i := 0; i+1 < len(tokens); i++ {
		w := strings.Trim(tokens[i], "?,.:;!\"'()")
		if w != "the" {
			continue
		}
		cand := strings.Trim(tokens[i+1], "?,.:;!\"'()")
		cand = strings.TrimSuffix(cand, "'s")
		if cand != "" && cand != spec.Unknown && spec.IsValidObject(cand) && !seen[cand] {
			seen[cand] = true
			objs = append(objs, cand)
		}
	}
	return objs
}

func isSamePositionPrompt(prompt string) bool {
	lower := strings.ToLower(prompt)
	return strings.Contains(lower, "same vertical position") || strings.Contains(lower, "same horizontal")
}

func isTurnComparePrompt(prompt string) bool {
	lower := strings.ToLower(prompt)
	return strings.HasPrefix(lower, "did ") && (strings.Contains(lower, "change ") || strings.Contains(lower, "different "))
}

func mergeInterleavedRefs(avail map[string]spec.Observation, a, b []string, limit int) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(a)+len(b))
	add := func(id string) {
		if id == "" || seen[id] {
			return
		}
		if _, ok := avail[id]; !ok {
			return
		}
		if limit > 0 && len(out) >= limit {
			return
		}
		seen[id] = true
		out = append(out, id)
	}
	maxLen := len(a)
	if len(b) > maxLen {
		maxLen = len(b)
	}
	for i := 0; i < maxLen; i++ {
		if i < len(a) {
			add(a[i])
		}
		if i < len(b) {
			add(b[i])
		}
	}
	return out
}
