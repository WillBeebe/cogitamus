// The Go peer owns turns, reference resolution, belief provenance and inference.
// Only the adapter knows the English grammar used to say or render a turn.
package main

import (
	"errors"
	"slices"
)

const (
	evRelation uint16 = 401 + iota
	evHold
	evPlan
	evCancel
	evGive
	evRecipient
	evHolder
	evHas
	evDone
	evHappened
	evKin
	evWhen
	evWhy
	evChoose
	evReset
	evHelp
	evThanks
	evHello
	evRetry
	evCorrectRelation
	evCorrectGive
	evGaveTo
	evSamePerson
	evDifferentPeople
	evPrevious
	evSupplyName
	evUnsure
)

type statement struct {
	Op     uint16 `json:"op"`
	Status uint16 `json:"status"`
	Actor  string `json:"actor,omitempty"`
	Item   string `json:"item,omitempty"`
	Target string `json:"target,omitempty"`
	Role   string `json:"role,omitempty"`
	When   string `json:"when,omitempty"`
}

type observation struct {
	statement
	Source factSource `json:"source"`
}

// One question can depend on an object's history and a person's relationship.
// Only direct reports in the requested scope are returned to the other peer.
type topic struct{ Item, Actor, Role string }

func (s statement) topic() topic {
	if s.Op == evRelation || s.Op == evKin {
		return topic{Actor: s.Actor, Role: s.Role}
	}
	return topic{Item: s.Item}
}

type eventAnswer struct {
	State          string        `json:"state"`
	Question       statement     `json:"question"`
	Evidence       []observation `json:"evidence,omitempty"`
	Person         string        `json:"person,omitempty"`
	Expected       string        `json:"expected,omitempty"`
	Time           string        `json:"time,omitempty"`
	UnverifiedTime bool          `json:"unverified_time,omitempty"`
	MatchesName    bool          `json:"matches_name,omitempty"`
	Options        []string      `json:"options,omitempty"`
	Reason         string        `json:"reason,omitempty"`
	Explain        bool          `json:"explain,omitempty"`
	Requestable    bool          `json:"requestable"`
}

type eventMind struct {
	own, imported map[topic][]observation
	focus         string
	query         statement
	last          *eventAnswer
	// A choice binds only the unresolved role in this question.
	selection    string
	selectedRole topic
	asked        map[topic]bool
	next         topic
	// A human identification applies only to this exact plan and handoff.
	identity      *observation
	identityGiver string
	missing       topic
}

func newEventMind() eventMind {
	return eventMind{own: make(map[topic][]observation), imported: make(map[topic][]observation)}
}

func (m *eventMind) clearContext() {
	m.identity = nil
	m.missing = topic{}
	m.focus, m.query, m.last, m.selection, m.selectedRole, m.next, m.asked = "", statement{}, nil, "", topic{}, topic{}, nil
}

func (m *eventMind) reports(t topic) []observation {
	// Keep duplicates from distinct authors as independent evidence.
	return append(slices.Clone(m.own[t]), m.imported[t]...)
}

func (m *eventMind) store(s statement, author string) eventAnswer {
	fail := eventAnswer{State: "retry", Question: s}
	correction := s.Op == evCorrectRelation || s.Op == evCorrectGive
	if s.Op == evCorrectRelation {
		s.Op = evRelation
	}
	if s.Op == evCorrectGive {
		s.Op = evGive
	}
	if !s.validReport() {
		return fail
	}
	key := s.topic()
	prior, exists := m.own[key]
	if !exists && len(m.own) >= capacity {
		return eventAnswer{State: "full"}
	}
	// A new plan or a cancellation replaces this actor's intention only.
	// The custody history is independent. Repeating a claim is idempotent.
	keep := make([]observation, 0, len(prior)+1)
	for _, old := range prior {
		replace := old.statement == s
		switch s.Op {
		case evRelation:
			replace = correction || old.Target == s.Target
		case evHold:
			replace = old.Op == evHold
		case evGive:
			replace = old.Op == evGive && old.Actor == s.Actor && (correction || old.Target == s.Target && old.Role == s.Role)
		case evPlan, evCancel:
			replace = (old.Op == evPlan || old.Op == evCancel) && old.Actor == s.Actor
		}
		if !replace {
			keep = append(keep, old)
		}
	}
	if len(keep) >= maxReports {
		return eventAnswer{State: "full"}
	}
	fact := observation{s, factSource{Author: author}}
	m.own[key] = append(keep, fact)
	if s.Item != "" {
		m.focus = s.Item
	}
	state := "recorded"
	if s.Op == evPlan {
		state = "planned"
	}
	if s.Op == evCancel {
		state = "cancelled"
	}
	return eventAnswer{State: state, Question: s, Evidence: []observation{fact}}
}

func (m *eventMind) local(s statement, author string) eventAnswer {
	if s.Op == evUnsure {
		if m.last == nil || (m.last.Reason != "missing-role" && len(m.last.Options) == 0) {
			return eventAnswer{State: "retry"}
		}
		// Leave the unresolved query available, without creating evidence.
		return eventAnswer{State: "open", Question: s, Options: m.last.Options, Reason: m.last.Reason}
	}
	if s.Op == evSupplyName {
		if m.last == nil || m.last.Reason != "missing-role" || m.missing.Role == "" {
			return eventAnswer{State: "retry"}
		}
		fact := statement{Op: evRelation, Status: s.Status, Actor: m.missing.Actor, Role: m.missing.Role, Target: s.Target}
		if result := m.store(fact, author); result.State != "recorded" {
			return result
		}
		m.identity = nil
		return m.resolve()
	}
	if s.Op == evWhy {
		if m.last == nil {
			return eventAnswer{State: "no-proof"}
		}
		a := *m.last
		a.Explain = true
		a.Requestable = false
		return a
	}
	if s.Op == evChoose {
		if m.last != nil && m.last.State == "check-identity" && slices.Contains(m.last.Options, s.Target) {
			op := evDifferentPeople
			if s.Target == "same person" {
				op = evSamePerson
			}
			m.identity = &observation{
				statement: statement{Op: op, Status: reported, Item: m.query.Item,
					Actor: m.last.Expected, Target: m.last.Person},
				Source: factSource{Author: author},
			}
			for _, c := range m.last.Evidence {
				if c.Op == evPlan {
					m.identityGiver = c.Actor
					break
				}
			}
			return m.resolve()
		}
		if m.last == nil || m.last.State != "ambiguous" || !slices.Contains(m.last.Options, s.Target) {
			return eventAnswer{State: "retry"}
		}
		m.selection = s.Target
		return m.resolve()
	}
	switch s.Op {
	case evHello:
		return eventAnswer{State: "hello"}
	case evHelp:
		return eventAnswer{State: "help"}
	case evThanks:
		return eventAnswer{State: "thanks"}
	case evRetry:
		return eventAnswer{State: "retry"}
	case evReset:
		*m = newEventMind()
		return eventAnswer{State: "cleared"}
	}
	if (s.Op == evHas || s.Op == evGaveTo || s.Op == evHold || s.Op == evGive || s.Op == evPlan || s.Op == evCorrectGive) && s.Actor == "" {
		if m.last == nil || m.last.Person == "" || !(m.last.State == "reported" || m.last.State == "planned" || m.last.State == "matched") {
			return eventAnswer{State: "need-person"}
		}
		s.Actor = m.last.Person
	}
	if s.Item == "" && s.Op != evKin && s.Op != evRelation && s.Op != evCorrectRelation {
		s.Item = m.focus
		if s.Item == "" {
			return eventAnswer{State: "need-item"}
		}
	}
	m.query, m.selection, m.selectedRole, m.next, m.asked = statement{}, "", topic{}, topic{}, nil
	switch s.Op {
	case evRelation, evHold, evPlan, evCancel, evGive, evCorrectRelation, evCorrectGive:
		a := m.store(s, author)
		if len(a.Evidence) > 0 {
			m.identity = nil
		}
		m.last = &a
		return a
	case evRecipient, evHolder, evHas, evDone, evHappened, evKin, evWhen, evGaveTo, evPrevious:
		m.query = s
		if s.Item != "" {
			m.focus = s.Item
		}
		m.asked = make(map[topic]bool)
		return m.resolve()
	}
	return eventAnswer{State: "retry"}
}

func (m *eventMind) need(key topic) {
	if m.next == (topic{}) && !m.asked[key] {
		m.next = key
	}
}

func (m *eventMind) resolve() eventAnswer {
	m.next = topic{}
	m.need(m.query.topic())
	a := eventAnswer{State: "unknown", Question: m.query}
	reports := m.reports(m.query.topic())
	switch m.query.Op {
	case evKin:
		a.Person = m.relative(m.query.topic(), &a)
		if a.Person != "" {
			a.conclude("reported")
		}
	case evRecipient, evWhen, evDone:
		m.plan(reports, &a)
	case evHolder, evHas, evHappened, evGaveTo, evPrevious:
		m.custody(reports, &a)
	}
	a.Requestable = m.next != (topic{})
	m.last = &a
	return a
}

func (a *eventAnswer) conclude(state string) {
	a.State = state
	for _, claim := range a.Evidence {
		if claim.Status == possible {
			// A definite second report can corroborate this exact claim.
			// Do not upgrade a tentative premise about another participant.
			firm := claim.statement
			firm.Status = reported
			if slices.ContainsFunc(a.Evidence, func(other observation) bool { return other.statement == firm }) {
				continue
			}
			a.State = "possible"
			return
		}
	}
}

func (m *eventMind) relative(key topic, a *eventAnswer) string {
	m.need(key)
	claims := m.reports(key)
	var options []string
	for _, c := range claims {
		if !slices.Contains(options, c.Target) {
			options = append(options, c.Target)
		}
	}
	if len(options) == 0 {
		a.Reason = "missing-role"
		m.missing = key
		a.Question.Actor, a.Question.Role = key.Actor, key.Role
		return ""
	}
	slices.Sort(options)
	person := options[0]
	if len(options) > 1 {
		if m.selectedRole != key || !slices.Contains(options, m.selection) {
			m.selectedRole = key
			a.State, a.Options = "ambiguous", options
			a.Evidence = append(a.Evidence, claims...)
			return ""
		}
		person = m.selection
	}
	for _, c := range claims {
		if c.Target == person {
			a.Evidence = append(a.Evidence, c)
		}
	}
	return person
}

func (m *eventMind) target(c observation, a *eventAnswer) string {
	if c.Role == "" {
		return c.Target
	}
	return m.relative(topic{Actor: c.Actor, Role: c.Role}, a)
}

func (m *eventMind) plan(reports []observation, a *eventAnswer) {
	q := a.Question
	var plan *observation
	for _, c := range reports {
		if (c.Op != evPlan && c.Op != evCancel) || q.Actor != "" && c.Actor != q.Actor {
			continue
		}
		a.Evidence = append(a.Evidence, c)
		if plan != nil && (plan.Op != c.Op || plan.Actor != c.Actor || plan.Target != c.Target || plan.Role != c.Role || plan.When != c.When) {
			a.State, a.Reason = "conflict", "plans"
			return
		}
		plan = &c
	}
	if plan == nil {
		a.Reason = "missing-plan"
		return
	}
	if plan.Op == evCancel {
		a.conclude("cancelled")
		a.Reason = "cancel"
		return
	}
	a.Time = plan.When
	if q.Op == evWhen {
		if a.Time == "" {
			a.Reason = "missing-time"
			return
		}
		a.conclude("planned")
		return
	}
	a.Person = m.target(*plan, a)
	if a.Person == "" {
		return
	}
	if q.Op == evRecipient {
		a.conclude("planned")
		return
	}
	var destination string
	var dateMismatch bool
	for _, c := range reports {
		if c.Op != evGive || c.Actor != plan.Actor {
			continue
		}
		a.Evidence = append(a.Evidence, c)
		person := m.target(c, a)
		if person == "" {
			return
		}
		if destination != "" && destination != person {
			a.State, a.Reason = "conflict", "handoffs"
			return
		}
		destination = person
		if plan.When != "" && c.When == "" {
			a.UnverifiedTime = true
		}
		if plan.When != "" && c.When != "" && plan.When != c.When {
			dateMismatch = true
		}
	}
	if dateMismatch {
		a.Reason = "different-time"
		return
	}
	switch destination {
	case "":
		a.Reason = "no-handoff"
	case a.Person:
		a.Reason = "match"
		a.conclude("matched")
	default:
		a.Expected = a.Person
		a.Person = destination
		id := m.identity
		if id == nil || m.identityGiver != plan.Actor || id.Item != q.Item || id.Actor != a.Expected || id.Target != destination {
			a.State, a.Reason = "check-identity", "different-names"
			a.Options = []string{"same person", "different people"}
			return
		}
		a.Evidence = append(a.Evidence, *id)
		if id.Op == evSamePerson {
			a.Reason = "match"
			a.conclude("matched")
			return
		}
		a.Reason = "different"
		a.conclude("different")
	}
}

// A confirmation concerns just this handoff. It cannot rename somebody in
// another conversation, even if the same spellings happen to appear there.
func (m *eventMind) matches(a *eventAnswer, giver, requested string) bool {
	if requested == a.Person {
		return true
	}
	id := m.identity
	if id == nil || id.Op != evSamePerson || id.Item != a.Question.Item ||
		m.identityGiver != giver || id.Actor != requested || id.Target != a.Person {
		return false
	}
	a.Evidence = append(a.Evidence, *id)
	return true
}

// Build a single non-branching path from the reported handoffs. The order of
// arrival of packets from separate hosts never determines who has the item.
func (m *eventMind) custody(reports []observation, a *eventAnswer) {
	q := a.Question
	links := make(map[string]string)
	incoming := make(map[string]bool)
	var holder string
	for _, c := range reports {
		if c.Op == evHold && q.Op != evGaveTo {
			a.Evidence = append(a.Evidence, c)
			if holder != "" && holder != c.Actor {
				a.State, a.Reason = "conflict", "holders"
				return
			}
			holder = c.Actor
		}
		if c.Op != evGive || q.Op == evGaveTo && c.Actor != q.Actor {
			continue
		}
		a.Evidence = append(a.Evidence, c)
		who := m.target(c, a)
		if who == "" {
			return
		}
		if prior, ok := links[c.Actor]; ok && prior != who {
			a.State, a.Reason = "conflict", "handoffs"
			return
		}
		links[c.Actor], incoming[who] = who, true
	}
	if q.Op == evGaveTo {
		a.Person = links[q.Actor]
		if a.Person == "" {
			a.Reason = "no-handoff"
			return
		}
		if m.matches(a, q.Actor, q.Target) {
			a.Reason = "match"
			a.conclude("matched")
		} else {
			a.Reason = "different"
			a.conclude("different")
		}
		return
	}
	if len(links) == 0 && (holder == "" || q.Op == evHappened || q.Op == evPrevious) {
		a.Reason = "no-handoff"
		if q.Op != evHappened && q.Op != evPrevious {
			a.Reason = "missing-holder"
		}
		return
	}
	var start string
	for actor := range links {
		if !incoming[actor] {
			if start != "" {
				a.State, a.Reason = "conflict", "handoffs"
				return
			}
			start = actor
		}
	}
	if len(links) == 0 {
		start = holder
	}
	reachedHolder := holder == "" || holder == start
	person := start
	var previous string
	var ordered []observation
	for range len(links) {
		if q.Op == evHappened {
			for _, fact := range a.Evidence {
				if fact.Op == evGive && fact.Actor == person {
					ordered = append(ordered, fact)
				}
			}
		}
		next, ok := links[person]
		if !ok {
			a.State, a.Reason = "conflict", "handoffs"
			return
		}
		if next == holder {
			reachedHolder = true
		}
		previous, person = person, next
	}
	if !reachedHolder || person == "" || links[person] != "" {
		a.State, a.Reason = "conflict", "handoffs"
		return
	}
	a.Person = person
	if q.Op == evHappened {
		for _, fact := range a.Evidence {
			if fact.Op != evGive {
				ordered = append(ordered, fact)
			}
		}
		a.Evidence = ordered
	}
	if q.Op == evHas {
		a.MatchesName = m.matches(a, previous, q.Actor)
	}
	if q.Op == evPrevious {
		a.Person = previous
	}
	a.conclude("reported")
}

const maxReports = 12

var errEvent = errors.New("invalid event report")

func (s statement) validReport() bool {
	if s.Status != reported && s.Status != possible || !validName(s.Actor) {
		return false
	}
	if s.Op == evRelation {
		return s.Item == "" && s.When == "" && validName(s.Role) && validName(s.Target) && s.Actor != s.Target
	}
	if !validName(s.Item) {
		return false
	}
	switch s.Op {
	case evHold, evCancel:
		return s.Target == "" && s.Role == "" && s.When == ""
	case evPlan, evGive:
		return (s.Target != "" && s.Target != s.Actor && s.Role == "" || s.Target == "" && s.Role != "")
	}
	return false
}
