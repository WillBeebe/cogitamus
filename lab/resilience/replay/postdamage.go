package replay

import (
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// PostDamageProbeIDsFromSynthTruth extracts the ordered question IDs of probes
// requiring observations from turns 3-6 (post-damage window) in synth.WorldTruth.
func PostDamageProbeIDsFromSynthTruth(truth synth.WorldTruth) []string {
	late := truth.ProbesRequiringTurns3To6()
	if len(late) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(late))
	ids := make([]string, 0, len(late))
	for _, pt := range late {
		id := pt.QuestionID
		if id == "" {
			id = pt.ProbeID
		}
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// ResolvePostDamageProbeIDs returns ep.PostDamageProbeIDs if explicitly
// populated, otherwise infers post-damage question IDs whose every acceptable
// support set requires at least one turn >= faults.DefaultOutageStartTurn observation.
func ResolvePostDamageProbeIDs(ep EpisodeSpec, resolutions []spec.Resolution) []string {
	return resolvePostDamageProbeIDs(ep, resolutions)
}

func resolvePostDamageProbeIDs(ep EpisodeSpec, resolutions []spec.Resolution) []string {
	if len(ep.PostDamageProbeIDs) > 0 {
		seen := make(map[string]struct{}, len(ep.PostDamageProbeIDs))
		out := make([]string, 0, len(ep.PostDamageProbeIDs))
		for _, id := range ep.PostDamageProbeIDs {
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
		slices.Sort(out)
		return out
	}

	obsTurn := make(map[string]int, len(ep.Observations))
	for _, obs := range ep.Observations {
		obsTurn[obs.ID] = obs.Turn
	}

	var out []string
	for _, res := range resolutions {
		if !res.AnswerableIntact || len(res.AcceptableSupportSets) == 0 {
			continue
		}
		everySetNeedsLateObs := true
		for _, set := range res.AcceptableSupportSets {
			setHasLateObs := false
			for _, id := range set {
				if obsTurn[id] >= faults.DefaultOutageStartTurn {
					setHasLateObs = true
					break
				}
			}
			if !setHasLateObs {
				everySetNeedsLateObs = false
				break
			}
		}
		if everySetNeedsLateObs {
			out = append(out, res.QuestionID)
		}
	}
	slices.Sort(out)
	return out
}
