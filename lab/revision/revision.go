// Package revision maintains grounded beliefs and remembers which conclusions
// each recipient heard. Fact identifiers stand for propositions, not names.
// Peer IDs give a topological order for testimony. Local rules may be cyclic.
package revision

import (
	"errors"
	"maps"
	"slices"
)

type Rule struct {
	If   []int `json:"if"`
	Then int   `json:"then"`
}

type Patch struct {
	To      int   `json:"to"`
	Version int   `json:"version"`
	Drop    []int `json:"drop"`
	Add     []int `json:"add"`
}

type Change struct {
	Drop      []int   `json:"drop"`
	Add       []int   `json:"add"`
	Affected  []int   `json:"affected"`
	Preserved []int   `json:"preserved"`
	Out       []Patch `json:"out"`
}

type set map[int]bool

type testimony struct {
	version int
	facts   set
}
type disclosure struct {
	testimony
	scope set
}

type Mind struct {
	id          int
	local, held set
	// Index the dependency graph in both directions. A consequent can
	// have several independent proofs, each with several prerequisites.
	requires     map[int][][]int
	consequences map[int][]int
	imported     map[int]testimony
	told         map[int]disclosure
}

var errInvalid = errors.New("invalid premise, recipient or revision")

func valid(n int) bool   { return n > 0 && n <= 4095 }
func sorted(s set) []int { return slices.Sorted(maps.Keys(s)) }
func members(xs []int) (set, error) {
	values := set{}
	for _, x := range xs {
		if !valid(x) || values[x] {
			return nil, errInvalid
		}
		values[x] = true
	}
	return values, nil
}

func New(id int, rules []Rule, local []int) (*Mind, error) {
	if !valid(id) {
		return nil, errInvalid
	}
	m := &Mind{id: id, local: set{}, held: set{}, requires: map[int][][]int{}, consequences: map[int][]int{},
		imported: map[int]testimony{}, told: map[int]disclosure{}}
	for _, rule := range rules {
		if _, err := members(rule.If); err != nil || len(rule.If) == 0 || !valid(rule.Then) {
			return nil, errInvalid
		}
		m.requires[rule.Then] = append(m.requires[rule.Then], slices.Clone(rule.If))
		for _, x := range rule.If {
			m.consequences[x] = append(m.consequences[x], rule.Then)
		}
	}
	if _, err := m.Update(nil, local); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Mind) Beliefs() []int    { return sorted(m.held) }
func (m *Mind) Local() []int      { return sorted(m.local) }
func (m *Mind) From(id int) []int { return sorted(m.imported[id].facts) }

// Transfer ownership of a complete, validated edit to the revision engine.
// A source may withdraw only its own current assertions.
func apply(base set, drop, add []int) (set, error) {
	changed, err := members(slices.Concat(drop, add))
	if err != nil {
		return nil, err
	}
	for _, x := range drop {
		if !base[x] {
			return nil, errInvalid
		}
	}
	for _, x := range add {
		if base[x] {
			return nil, errInvalid
		}
	}
	for _, x := range drop {
		delete(base, x)
	}
	for _, x := range add {
		base[x] = true
	}
	return changed, nil
}

func (m *Mind) Update(drop, add []int) (Change, error) {
	changed, err := apply(m.local, drop, add)
	if err != nil {
		return Change{}, err
	}
	return m.revise(changed), nil
}

func (m *Mind) Receive(from int, p Patch) (Change, error) {
	state := m.imported[from]
	if !valid(from) || from >= m.id || p.To != m.id || p.Version != state.version+1 || len(p.Drop)+len(p.Add) == 0 {
		return Change{}, errInvalid
	}
	if state.facts == nil {
		state.facts = set{}
	}
	changed, err := apply(state.facts, p.Drop, p.Add)
	if err != nil {
		return Change{}, err
	}
	state.version = p.Version
	m.imported[from] = state
	return m.revise(changed), nil
}

// Share starts a scoped conversation. Remember the actual assertions sent,
// including later withdrawals, so a correction cannot disclose other topics.
func (m *Mind) Share(to int, scope []int) (Patch, error) {
	if !valid(to) || to <= m.id || m.told[to].version != 0 {
		return Patch{}, errInvalid
	}
	allowed, err := members(scope)
	if err != nil {
		return Patch{}, err
	}
	d := disclosure{scope: allowed, testimony: testimony{facts: set{}}}
	p := m.diff(to, d)
	if len(p.Add) == 0 {
		return Patch{}, errInvalid
	}
	return p, nil
}

func (m *Mind) diff(to int, d disclosure) Patch {
	p := Patch{To: to}
	for x := range d.scope {
		if d.facts[x] == m.held[x] {
			continue
		}
		if m.held[x] {
			p.Add = append(p.Add, x)
			d.facts[x] = true
		} else {
			p.Drop = append(p.Drop, x)
			delete(d.facts, x)
		}
	}
	if len(p.Drop)+len(p.Add) > 0 {
		slices.Sort(p.Drop)
		slices.Sort(p.Add)
		d.version++
		p.Version = d.version
		m.told[to] = d
	}
	return p
}

func (m *Mind) supported(x int) bool {
	if m.local[x] {
		return true
	}
	for _, s := range m.imported {
		if s.facts[x] {
			return true
		}
	}
proof:
	for _, premises := range m.requires[x] {
		for _, p := range premises {
			if !m.held[p] {
				continue proof
			}
		}
		return true
	}
	return false
}

func (m *Mind) revise(affected set) Change {
	var result Change
	if len(affected) == 0 {
		return result
	}
	queue := sorted(affected)
	for i := 0; i < len(queue); i++ {
		for _, x := range m.consequences[queue[i]] {
			if !affected[x] {
				affected[x] = true
				queue = append(queue, x)
			}
		}
	}
	result.Affected = sorted(affected)
	// Remove all potentially circular support in the affected region.
	// Re-derive from external premises and unaffected facts only, so a
	// cycle can survive exactly when something still grounds it.
	old := set{}
	for x := range affected {
		if m.held[x] {
			old[x] = true
			delete(m.held, x)
		}
	}
	for i := 0; i < len(queue); i++ {
		x := queue[i]
		if !m.held[x] && m.supported(x) {
			m.held[x] = true
			queue = append(queue, m.consequences[x]...)
		}
	}
	for _, x := range result.Affected {
		switch {
		case old[x] && m.held[x]:
			result.Preserved = append(result.Preserved, x)
		case old[x]:
			result.Drop = append(result.Drop, x)
		case m.held[x]:
			result.Add = append(result.Add, x)
		}
	}
	// Publish only the final difference, never intermediate invalidations.
	if len(result.Drop)+len(result.Add) > 0 {
		for _, id := range slices.Sorted(maps.Keys(m.told)) {
			if p := m.diff(id, m.told[id]); p.Version != 0 {
				result.Out = append(result.Out, p)
			}
		}
	}
	return result
}
