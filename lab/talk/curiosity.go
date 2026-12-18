// A curiosity peer asks only the selected relationship questions. No agenda
// scan or free request for another topic is enabled on this command path.
package main

import (
	"encoding/json"
	"errors"
	"os"
	"slices"

	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

type curiosityRound struct {
	History []c.Answer `json:"history,omitempty"`
	Explore *int       `json:"explore,omitempty"`
	Profile string     `json:"profile"`
	Budget  int        `json:"budget"`
	Options []c.Option `json:"options"`
	Model   c.Model    `json:"model"`
	Train   bool       `json:"train"`
}

type curiosityCommand struct {
	collectiveCommand
	Round   *curiosityRound `json:"round,omitempty"`
	Reports []words         `json:"reports,omitempty"`
}

type observationStep struct {
	Index    int           `json:"index"`
	Rate     float64       `json:"rate"`
	Person   string        `json:"person"`
	Bits     float64       `json:"bits"`
	Evidence []observation `json:"evidence,omitempty"`
}

type curiosityStatus struct {
	Adaptive  *adaptiveStatus   `json:"adaptive,omitempty"`
	Next      int               `json:"next"`
	Spent     int               `json:"spent"`
	Initial   float64           `json:"initial_bits"`
	Remaining float64           `json:"remaining_bits"`
	Steps     []observationStep `json:"steps"`
	Model     c.Model           `json:"model"`
}

type curiousPeer struct {
	eventPeer
	round   *curiosityRound
	status  curiosityStatus
	issued  int
	learner *c.Adaptive
}

var errRound = errors.New("invalid or completed curiosity round")

func (p *curiousPeer) openRound(r *curiosityRound) error {
	if p.stream == nil || p.round != nil || r == nil || len(p.events.own) != 0 || len(p.events.imported) != 0 ||
		!validName(r.Profile) || len(r.Options) == 0 || len(r.Options) > maxIntentions ||
		r.Budget < 0 || r.Budget > len(r.Options) {
		return errRound
	}
	if r.Explore != nil && (!r.Train || r.Budget != 1 || *r.Explore < 0 || *r.Explore >= len(r.Options)) {
		return errRound
	}
	for _, roles := range r.Model.Counts {
		for _, n := range roles {
			if n.Hits < 0 || n.Asks < n.Hits || n.Asks > 1_000_000_000 {
				return errRound
			}
		}
	}
	m := newEventMind()
	used := map[topic]bool{}
	var bits float64
	for _, o := range r.Options {
		key := topic{Actor: o.Actor, Role: o.Role}
		if used[key] || !validName(o.Role) || len(o.Names) < 2 || len(o.Names) > 32 ||
			len(m.own[topic{Item: o.Item}]) != 0 {
			return errRound
		}
		used[key] = true
		for i, name := range o.Names {
			if name == o.Actor || !validName(name) || slices.Contains(o.Names[:i], name) {
				return errRound
			}
		}
		claim := statement{Op: evPlan, Status: reported, Actor: o.Actor, Item: o.Item, Role: o.Role}
		if m.local(claim, p.public.ID()).State != "planned" {
			return errRound
		}
		bits += c.Bits(o)
	}
	p.events, p.round = m, r
	p.status = curiosityStatus{Initial: bits, Remaining: bits, Model: r.Model}
	if p.learner != nil {
		p.status.Adaptive = &adaptiveStatus{Rates: p.rates()}
	}
	p.issued = -1
	p.selectNext()
	return nil
}

func (p *curiousPeer) selectNext() {
	p.status.Next = -1
	if p.status.Spent >= p.round.Budget {
		return
	}
	if p.learner != nil {
		p.status.Next, p.status.Adaptive.Probe = p.learner.Choose(p.round.Options)
		return
	}
	available := slices.Clone(p.round.Options)
	for _, s := range p.status.Steps {
		available[s.Index].Names = nil
	}
	p.status.Next = p.status.Model.Choose(p.round.Profile, available)
	if p.round.Explore != nil {
		p.status.Next = *p.round.Explore
	}
}

func (p *curiousPeer) request() (eventReply, error) {
	i := p.status.Next
	if p.round == nil || p.pending != nil || p.issued >= 0 || i < 0 || p.status.Spent >= p.round.Budget {
		return eventReply{}, errRound
	}
	option := p.round.Options[i]
	p.events.next = topic{Actor: option.Actor, Role: option.Role}
	p.events.asked = make(map[topic]bool)
	out := p.executeEvent(collectiveCommand{Op: "request"})
	if out.Error == "" {
		// Debit on sending. Even silence and an unusable answer cost a turn.
		p.issued, p.status.Next = i, -1
		p.status.Spent++
	}
	return out, nil
}

func (p *curiousPeer) observe() {
	i := p.issued
	o := p.round.Options[i]
	s := observationStep{Index: i, Rate: p.status.Model.Rate(p.round.Profile, o.Role)}
	// The event engine must actually resolve the plan using the signed
	// relationship. Empty, tentative, ambiguous and off-list replies earn 0.
	a := p.events.local(statement{Op: evRecipient, Status: reported, Actor: o.Actor, Item: o.Item}, p.public.ID())
	s.Evidence = a.Evidence
	if a.State == "planned" && slices.Contains(o.Names, a.Person) {
		s.Person, s.Bits = a.Person, c.Bits(o)
		p.status.Remaining -= s.Bits
	}
	if p.learner != nil {
		adaptive := p.status.Adaptive
		s.Rate = p.learner.Rate(o.Role)
		adaptive.Alarm = p.learner.Observe(o.Role, s.Person != "")
		adaptive.Scope = p.learner.Scope
		adaptive.Surprise = p.learner.Surprise
		adaptive.Rates = p.rates()
	} else if p.round.Train {
		p.status.Model.Observe(p.round.Profile, o.Role, s.Person != "")
	}
	p.status.Steps = append(p.status.Steps, s)
	p.issued = -1
	p.selectNext()
}

type curiosityReply struct {
	eventReply
	Status *curiosityStatus `json:"status,omitempty"`
}

func (p *curiousPeer) executeCuriosity(cmd curiosityCommand) (out curiosityReply) {
	c := cmd.collectiveCommand
	var err error
	switch c.Op {
	case "join":
		out.eventReply = p.executeEvent(c)
	case "round":
		err = p.openRound(cmd.Round)
	case "adaptive", "next-plans":
		err = p.adaptiveRound(c.Op, cmd.Round)
	case "witness":
		err = p.replaceReports(cmd.Reports)
	case "status":
		if p.round == nil {
			err = errRound
		}
	case "local":
		// The witness alone can be given relationship reports. The planning
		// peer never receives an answer through the local control channel.
		if p.round != nil || len(c.Tokens) == 0 || c.Tokens[0] != evRelation {
			err = errRound
			break
		}
		out.eventReply = p.executeEvent(c)
	case "request":
		if len(c.Tokens) > 0 {
			err = errRound
			break
		}
		out.eventReply, err = p.request()
	case "receive":
		if p.round != nil && p.issued < 0 {
			err = errRound
			break
		}
		out.eventReply = p.executeEvent(c)
		if p.round != nil && out.Error == "" && p.pending == nil && out.Accepted != nil {
			p.observe()
		}
	default:
		err = errRound
	}
	if p.stream != nil {
		out.Root = p.stream.Root()
	}
	if err != nil {
		out.Error = err.Error()
	}
	if p.round != nil && (c.Op == "status" || c.Op == "round" || c.Op == "adaptive" || c.Op == "next-plans") {
		out.Status = &p.status
	}
	return out
}

func runCuriousPeer() {
	out := json.NewEncoder(os.Stdout)
	core, err := newCollectivePeer()
	if err != nil {
		out.Encode(collectiveReply{Error: err.Error()})
		return
	}
	p := curiousPeer{eventPeer: eventPeer{collectivePeer: core, events: newEventMind()}, issued: -1}
	if out.Encode(collectiveReply{Public: &p.public, Author: p.public.ID()}) != nil {
		return
	}
	in := json.NewDecoder(os.Stdin)
	for {
		var cmd curiosityCommand
		if in.Decode(&cmd) != nil || out.Encode(p.executeCuriosity(cmd)) != nil {
			return
		}
	}
}
