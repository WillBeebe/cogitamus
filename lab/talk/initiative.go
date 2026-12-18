// Initiative is opt-in. Each mind owns its own intentions and decides which
// dependencies to ask about, when to speak, and when to stay quiet.
package main

import (
	"slices"
	"strings"
)

const (
	evConfirmHandoff uint16 = 428 + iota
	evNotYet
	evPending
	maxIntentions = 6
)

type intention struct {
	Actor    string `json:"actor"`
	Item     string `json:"item"`
	State    string `json:"state"`
	Person   string `json:"person,omitempty"`
	Expected string `json:"expected,omitempty"`
	Role     string `json:"role,omitempty"`
	When     string `json:"when,omitempty"`
}

type notice struct {
	intention
	Answer      eventAnswer `json:"answer"`
	Confirmable bool        `json:"confirmable,omitempty"`
}

type initiativeResult struct {
	Requestable bool        `json:"requestable"`
	Intentions  []intention `json:"intentions,omitempty"`
	Followups   []notice    `json:"followups,omitempty"`
}

type entry struct {
	plan    statement
	prior   intention
	choices string
	// A report already present when tracking begins cannot establish that a
	// new plan was carried out. Keep its content, never the changing frame ID.
	baseline    []statement
	initialized bool
}

type agenda struct {
	entries    []entry
	asked      map[topic]bool
	next       topic
	refreshing bool
	confirm    *intention
}

func (g *agenda) index(actor, item string) int {
	return slices.IndexFunc(g.entries, func(e entry) bool {
		return e.plan.Actor == actor && e.plan.Item == item
	})
}

func (g *agenda) local(m *eventMind, s statement, author string) (eventAnswer, bool) {
	if s.Op == evPending {
		return eventAnswer{State: "intentions", Question: s}, false
	}
	if s.Op == evConfirmHandoff || s.Op == evNotYet {
		p := g.confirm
		if p == nil {
			return eventAnswer{State: "retry"}, false
		}
		if s.Op == evNotYet {
			g.confirm = nil
			return eventAnswer{State: "open", Question: s}, false
		}
		s = statement{Op: evGive, Actor: p.Actor, Item: p.Item, Target: p.Person, Status: reported}
	}
	if s.Op == evPlan && len(g.entries) >= maxIntentions {
		item := s.Item
		if item == "" {
			item = m.focus
		}
		actor := s.Actor
		if actor == "" && m.last != nil {
			actor = m.last.Person
		}
		if g.index(actor, item) < 0 {
			return eventAnswer{State: "full"}, false
		}
	}
	a := m.local(s, author)
	if s.Op == evDone && a.State == "matched" {
		g.qualify(m, &a)
	}
	if a.State == "retry" || a.State == "full" || a.State == "need-person" || a.State == "need-item" {
		return a, false
	}
	if s.Op == evReset {
		*g = agenda{}
		return a, true
	}
	if s.Op != evWhy && s.Op != evUnsure {
		g.confirm = nil
	}
	switch s.Op {
	case evPlan, evCancel:
		plan := a.Question
		i := g.index(plan.Actor, plan.Item)
		if s.Op == evCancel {
			if i >= 0 {
				g.entries = slices.Delete(g.entries, i, i+1)
			}
		} else if i < 0 {
			g.entries = append(g.entries, entry{plan: plan})
		} else if g.entries[i].plan != plan {
			g.entries[i] = entry{plan: plan}
		}
		return a, true
	case evRelation, evHold, evGive, evCorrectGive, evCorrectRelation, evSupplyName, evChoose:
		return a, true
	}
	return a, false
}

// Do not attribute an already known handoff to a later intention, including
// when directly asked after the automatic notice.
func (g *agenda) qualify(m *eventMind, a *eventAnswer) {
	for _, fact := range a.Evidence {
		if fact.Op != evGive {
			continue
		}
		i := g.index(fact.Actor, fact.Item)
		if i >= 0 && slices.Contains(g.entries[i].baseline, fact.statement) {
			a.State, a.Reason = "unknown", "prior-report"
			m.last = a
			return
		}
	}
}

// Probe on a copy so a background check never steals a pronoun, answer or
// clarification from the foreground conversation.
func (g *agenda) probe(m *eventMind, plan statement) (eventMind, eventAnswer) {
	view := *m
	view.query = statement{Op: evDone, Status: reported, Actor: plan.Actor, Item: plan.Item}
	view.focus = plan.Item
	view.asked = g.asked
	if m.query != view.query {
		view.selection, view.selectedRole = "", topic{}
	}
	answer := view.resolve()
	return view, answer
}

func (e *entry) assess(a eventAnswer, reports []observation) intention {
	s := intention{Actor: e.plan.Actor, Item: e.plan.Item, State: a.State, Person: a.Person,
		Expected: a.Expected, Role: e.plan.Role, When: e.plan.When}
	if !e.initialized {
		for _, c := range reports {
			if c.Op == evGive && c.Actor == e.plan.Actor {
				e.baseline = append(e.baseline, c.statement)
			}
		}
		e.initialized = true
	}
	switch a.Reason {
	case "missing-role":
		s.State, s.Actor, s.Role = "missing-role", a.Question.Actor, a.Question.Role
	case "no-handoff":
		s.State = "waiting"
		for _, c := range a.Evidence {
			if c.Status == possible {
				s.State = "tentative"
			}
		}
	case "different-time":
		s.State = "different-time"
	case "match":
		if a.State == "matched" && len(e.baseline) > 0 {
			for _, fact := range a.Evidence {
				if fact.Op == evGive && slices.Contains(e.baseline, fact.statement) {
					s.State = "prior-report"
				}
			}
		}
	}
	return s
}

func (g *agenda) summary() *initiativeResult {
	out := &initiativeResult{}
	for _, e := range g.entries {
		out.Intentions = append(out.Intentions, e.prior)
	}
	return out
}

// Recheck on a report, never on a clock. Only the host orchestrates the
// transfer. The Go peer chooses the narrow topic and verifies the signed
// response. Multiple intentions can share the same role dependency.
func (g *agenda) run(m *eventMind, op string) (*initiativeResult, error) {
	if op == "intentions" {
		return g.summary(), nil
	}
	if op == "advance" {
		if !g.refreshing || g.next != (topic{}) {
			return nil, errEvent
		}
	} else {
		if g.refreshing {
			return nil, errEvent
		}
		g.refreshing = true
		g.asked = make(map[topic]bool)
	}
	if op != "offline" {
		for _, e := range g.entries {
			view, _ := g.probe(m, e.plan)
			if view.next != (topic{}) {
				g.next = view.next
				return &initiativeResult{Requestable: true}, nil
			}
		}
	}
	var notices []notice
	var context eventMind
	for i := range g.entries {
		e := &g.entries[i]
		view, a := g.probe(m, e.plan)
		s := e.assess(a, view.reports(e.plan.topic()))
		if s.State == "prior-report" {
			a.State, a.Reason = "unknown", "prior-report"
		}
		options := strings.Join(a.Options, "\x00")
		// Same conclusion from a newly signed packet is still the same news.
		if e.prior == s && e.choices == options {
			continue
		}
		e.prior, e.choices = s, options
		a.Requestable = false
		confirmable := s.State == "waiting" && s.When == ""
		if s.State == "possible" && a.Reason == "match" {
			confirmable = true
			for _, fact := range a.Evidence {
				if fact.Status == possible && fact.Op != evGive {
					confirmable = false
				}
			}
		}
		notices = append(notices, notice{s, a, confirmable})
		view.last = &a
		context = view
	}
	if len(notices) != 0 {
		g.confirm = nil
		// A bare yes must name a single, definite proposed handoff.
		if len(notices) == 1 && notices[0].Confirmable {
			h := notices[0].intention
			g.confirm = &h
		} else {
			for i := range notices {
				notices[i].Confirmable = false
			}
		}
		context.next = topic{}
		*m = context
	}
	g.refreshing = false
	out := g.summary()
	out.Followups = notices
	return out, nil
}

func (g *agenda) forget(m *eventMind) {
	g.confirm, g.asked, g.next, g.refreshing = nil, nil, topic{}, false
	for i := range g.entries {
		e := &g.entries[i]
		e.baseline = nil
		view, a := g.probe(m, e.plan)
		e.prior = e.assess(a, view.reports(e.plan.topic()))
		e.choices = strings.Join(a.Options, "\x00")
	}
}
