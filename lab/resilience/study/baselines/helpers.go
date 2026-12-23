package baselines

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

type viewReadingWrap struct {
	vr synth.ViewReading
}

func availableObsMap(ep replay.EpisodeSpec) map[string]spec.Observation {
	avail := make(map[string]spec.Observation, len(ep.Observations))
	for _, obs := range ep.Observations {
		if obs.Status != spec.ObsAvailable {
			continue
		}
		if slot, ok := ep.ObservationSlots[obs.ID]; ok && ep.OfflineSchedule.IsOffline(slot, obs.Turn) {
			continue
		}
		avail[obs.ID] = obs
	}
	return avail
}

func availableObsByTurn(ep replay.EpisodeSpec, avail map[string]spec.Observation) map[int][]spec.Observation {
	out := make(map[int][]spec.Observation)
	for _, obs := range ep.Observations {
		if _, ok := avail[obs.ID]; ok {
			out[obs.Turn] = append(out[obs.Turn], obs)
		}
	}
	for t := range out {
		slices.SortFunc(out[t], func(a, b spec.Observation) int {
			return strings.Compare(a.ID, b.ID)
		})
	}
	return out
}

func estimatesByTurnRole(ep replay.EpisodeSpec, avail map[string]spec.Observation) map[int][]spec.Estimate {
	out := make(map[int][]spec.Estimate)
	for _, est := range ep.Estimates {
		if est.Status == spec.StatusAbstained || est.Status == spec.StatusRetracted {
			continue
		}
		if len(est.SourceRefs) == 0 {
			continue
		}
		if _, ok := avail[est.SourceRefs[0]]; !ok {
			continue
		}
		out[est.Turn] = append(out[est.Turn], est)
	}
	for t := range out {
		slices.SortFunc(out[t], func(a, b spec.Estimate) int {
			if a.Role != b.Role {
				return strings.Compare(string(a.Role), string(b.Role))
			}
			return strings.Compare(a.RevisionID, b.RevisionID)
		})
	}
	return out
}

func viewsByTurnMap(ep replay.EpisodeSpec, avail map[string]spec.Observation) map[int][]viewReadingWrap {
	out := make(map[int][]viewReadingWrap)
	for _, vr := range ep.ViewReadings {
		if _, ok := avail[vr.ObservationID]; ok {
			out[vr.Turn] = append(out[vr.Turn], viewReadingWrap{vr: vr})
		}
	}
	for t := range out {
		slices.SortFunc(out[t], func(a, b viewReadingWrap) int {
			return strings.Compare(a.vr.ObservationID, b.vr.ObservationID)
		})
	}
	return out
}

func collectObservedObjects(ep replay.EpisodeSpec, execRes router.EpisodeResult, avail map[string]spec.Observation) map[string]bool {
	observed := make(map[string]bool)
	for _, tr := range execRes.Turns {
		if obj := tr.Resolution.Resolved.Object; obj != "" && obj != spec.Unknown {
			observed[obj] = true
		}
		if subj := tr.Resolution.Resolved.Subject; subj != "" && subj != spec.Unknown {
			observed[subj] = true
		}
	}
	for off := range fari.Depth {
		if se, ok := execRes.Memory.Recall(off); ok && se.Object != "" && se.Object != spec.Unknown {
			observed[se.Object] = true
		}
	}
	for _, vr := range ep.ViewReadings {
		if _, ok := avail[vr.ObservationID]; !ok {
			continue
		}
		if vr.Object != "" && vr.Object != spec.Unknown {
			observed[vr.Object] = true
		}
		if vr.SecondaryObject != "" && vr.SecondaryObject != spec.Unknown {
			observed[vr.SecondaryObject] = true
		}
	}
	for _, est := range ep.Estimates {
		hasRef := false
		for _, r := range est.SourceRefs {
			if _, ok := avail[r]; ok {
				hasRef = true
				break
			}
		}
		if !hasRef {
			continue
		}
		if est.Object != "" && est.Object != spec.Unknown {
			observed[est.Object] = true
		}
		if est.Subject != "" && est.Subject != spec.Unknown {
			observed[est.Subject] = true
		}
	}
	return observed
}

func formatAdmittedContextPrompt(p fari.PublicProbe, avail map[string]spec.Observation, obsByTurn map[int][]spec.Observation) string {
	_ = avail
	turns := extractPromptTurnsShared(p.Prompt)
	if len(turns) == 0 {
		turns = []int{p.Turn}
	}
	var b strings.Builder
	b.WriteString("Question: ")
	b.WriteString(p.Prompt)
	b.WriteString(" | AdmittedObs:")
	for _, t := range turns {
		for _, o := range obsByTurn[t] {
			b.WriteByte(' ')
			b.WriteString(o.ID)
			b.WriteByte('@')
			b.WriteString(o.SourceRoot)
		}
	}
	return b.String()
}

func extractPromptTurnsShared(prompt string) []int {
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

func extractPromptObjectsShared(prompt string) []string {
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

func isSamePositionPromptShared(prompt string) bool {
	lower := strings.ToLower(prompt)
	return strings.Contains(lower, "same vertical position") || strings.Contains(lower, "same horizontal")
}

func isTurnComparePromptShared(prompt string) bool {
	lower := strings.ToLower(prompt)
	return strings.HasPrefix(lower, "did ") && (strings.Contains(lower, "change ") || strings.Contains(lower, "different "))
}

func estimateFieldValueRaw(e spec.Estimate, field spec.EstimateField) string {
	switch field {
	case spec.FieldObject:
		return e.Object
	case spec.FieldColor:
		return e.Color
	case spec.FieldHorizontal:
		return e.Horizontal
	case spec.FieldVertical:
		return e.Vertical
	case spec.FieldAction:
		return e.Action
	default:
		return spec.Unknown
	}
}

func viewPrimaryFieldRaw(vr synth.ViewReading, field spec.EstimateField) string {
	switch field {
	case spec.FieldObject:
		return vr.Object
	case spec.FieldColor:
		return vr.Color
	case spec.FieldHorizontal:
		return vr.Horizontal
	case spec.FieldVertical:
		return vr.Vertical
	case spec.FieldAction:
		return vr.Action
	default:
		return spec.Unknown
	}
}

func estimateFieldValAligned(est spec.Estimate, obs spec.Observation, field spec.EstimateField) string {
	frame := fari.CoordinateFrame(obs.CoordinateFrame)
	v := estimateFieldValueRaw(est, field)
	if v == "" || v == spec.Unknown {
		return spec.Unknown
	}
	switch field {
	case spec.FieldHorizontal:
		return fari.AlignHorizontalToMain(frame, v)
	case spec.FieldVertical:
		return fari.AlignVerticalToMain(frame, v)
	default:
		return v
	}
}

func alignedViewPrimaryVal(vr synth.ViewReading, field spec.EstimateField) string {
	frame := fari.CoordinateFrame(vr.CoordinateFrame)
	switch field {
	case spec.FieldObject:
		return vr.Object
	case spec.FieldColor:
		return vr.Color
	case spec.FieldHorizontal:
		return fari.AlignHorizontalToMain(frame, vr.Horizontal)
	case spec.FieldVertical:
		return fari.AlignVerticalToMain(frame, vr.Vertical)
	case spec.FieldAction:
		return vr.Action
	default:
		return spec.Unknown
	}
}

func alignedViewSecondaryVal(vr synth.ViewReading, field spec.EstimateField) string {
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

func appendUniqueStrings(dst []string, items ...string) []string {
	seen := make(map[string]bool, len(dst)+len(items))
	for _, s := range dst {
		if s != "" {
			seen[s] = true
		}
	}
	for _, item := range items {
		if item != "" && !seen[item] {
			seen[item] = true
			dst = append(dst, item)
		}
	}
	return dst
}

func capStrings(xs []string, limit int) []string {
	if xs == nil {
		return []string{}
	}
	if limit > 0 && len(xs) > limit {
		return slices.Clone(xs[:limit])
	}
	return slices.Clone(xs)
}

func mustComputeDigest(v any) string {
	d, err := spec.CanonicalDigest(v)
	if err != nil {
		return fmt.Sprintf("err:%v", err)
	}
	return d
}
