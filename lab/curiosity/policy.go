// Package curiosity ranks independent, uniformly distributed unknowns.
// The model sees public options and observations from questions it asked.
// It never receives the simulator's hidden targets or success probabilities.
package curiosity

import "math"

// Option describes one planned transfer to an unresolved relative or coworker.
type Option struct {
	Actor string   `json:"actor"`
	Item  string   `json:"item"`
	Role  string   `json:"role"`
	Names []string `json:"names"`
}

// A usable answer identifies one of the n equally likely candidates.
// An uninformative response eliminates none.
func Bits(o Option) float64 {
	if len(o.Names) < 2 {
		return 0
	}
	return math.Log2(float64(len(o.Names)))
}

type Count struct {
	Hits int `json:"hits"`
	Asks int `json:"asks"`
}

type Model struct {
	Counts map[string]map[string]Count `json:"counts"`
}

// Rate uses a uniform Beta(1,1) prior for each witness profile and role.
func (m Model) Rate(profile, role string) float64 {
	c := m.Counts[profile][role]
	return (float64(c.Hits) + 1) / (float64(c.Asks) + 2)
}

func (m *Model) Observe(profile, role string, success bool) {
	if m.Counts == nil {
		m.Counts = make(map[string]map[string]Count)
	}
	if m.Counts[profile] == nil {
		m.Counts[profile] = make(map[string]Count)
	}
	c := m.Counts[profile][role]
	c.Asks++
	if success {
		c.Hits++
	}
	m.Counts[profile][role] = c
}

// Choose maximizes expected bits. It does not inspect the actor, item, names
// or any outcome. Shuffling presentation order in the lab randomizes ties.
func (m Model) Choose(profile string, options []Option) int {
	best, score := -1, 0.0
	for i, o := range options {
		if expected := m.Rate(profile, o.Role) * Bits(o); expected > score {
			best, score = i, expected
		}
	}
	return best
}
