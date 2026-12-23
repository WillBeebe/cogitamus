// Package scene holds unverified visual estimates in one private call.
// It has no storage, publication, learning or authority path. The zero
// value is an empty session for one serial receiver.
package scene

import (
	"slices"
	"strings"
)

const Depth = 8

// Each vocabulary starts with the explicit abstention value. Neither
// arbitrary labels nor a model's free-form answer enter the session.
var (
	objects   = strings.Fields("unknown person hand face shirt hat glasses watch ring shoe bag backpack wallet phone tablet laptop monitor keyboard mouse headphones microphone speaker remote camera cable charger controller cup mug glass bottle can bowl plate spoon fork knife apple banana orange fruit food box book notebook paper pen pencil card keys plant flower chair desk table couch door window lamp clock screen toy ball tool guitar dog cat animal car bicycle wall floor ceiling room background")
	colors    = strings.Fields("unknown black white gray red orange yellow green blue purple pink brown beige teal silver gold transparent multicolor")
	positions = strings.Fields("unknown left right center top bottom")
	actions   = strings.Fields("unknown still held moving raised lowered open closed")
)

// Estimate describes one visual focus. Empty fields represent unknowns on recall.
type Estimate struct {
	Object   string `json:"object,omitempty"`
	Color    string `json:"color,omitempty"`
	Position string `json:"position,omitempty"`
	Action   string `json:"action,omitempty"`
}

// Vocabulary returns independent slices suitable for constraining a recognizer.
func Vocabulary() map[string][]string {
	return map[string][]string{"object": slices.Clone(objects), "color": slices.Clone(colors), "position": slices.Clone(positions), "action": slices.Clone(actions)}
}

type entry [4]uint8
type Session struct{ recent [Depth]entry }

func code(values []string, v string) uint8 {
	i := slices.Index(values, v)
	if i < 1 {
		return 0
	}
	return uint8(i)
}
func label(values []string, c uint8) string {
	if c == 0 {
		return ""
	}
	return values[c]
}

// Remember advances time even on abstention so "last" never silently
// retrieves an older, more confident guess.
func (s *Session) Remember(e Estimate) {
	copy(s.recent[1:], s.recent[:Depth-1])
	s.recent[0] = entry{code(objects, e.Object), code(colors, e.Color), code(positions, e.Position), code(actions, e.Action)}
}

// Recall addresses the latest turn with offset zero.
func (s *Session) Recall(offset int) (Estimate, bool) {
	if offset < 0 || offset >= Depth {
		return Estimate{}, false
	}
	v := s.recent[offset]
	return Estimate{label(objects, v[0]), label(colors, v[1]), label(positions, v[2]), label(actions, v[3])}, v != entry{}
}

// Find returns the latest matching visual focus, never a substitute object.
func (s *Session) Find(object string) (Estimate, bool) {
	k := code(objects, object)
	if k > 0 {
		for i, v := range s.recent {
			if v[0] == k {
				return s.Recall(i)
			}
		}
	}
	return Estimate{}, false
}

func (s *Session) Clear() { *s = Session{} }
