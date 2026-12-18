package main

import c "github.com/WillBeebe/cogitamus/lab/curiosity"

type adaptiveStatus struct {
	Turn     int                `json:"turn"`
	Rates    map[string]float64 `json:"rates"`
	Probe    bool               `json:"probe"`
	Alarm    bool               `json:"alarm"`
	Scope    string             `json:"scope"`
	Surprise float64            `json:"surprise"`
}

func (p *curiousPeer) rates() map[string]float64 {
	rates := make(map[string]float64)
	for _, o := range p.round.Options {
		rates[o.Role] = p.learner.Rate(o.Role)
	}
	return rates
}

// Each new case replaces all event facts and candidate lists. Only the
// learner, signing identities and verified stream survive the boundary.
// Subsequent cases cannot inject a profile, a policy or a larger budget.
func (p *curiousPeer) adaptiveRound(op string, r *curiosityRound) error {
	if r == nil || p.pending != nil || p.stream == nil || len(r.Options) != 4 {
		return errRound
	}
	next := *p
	turn := 1
	if op == "adaptive" {
		if p.round != nil || r.Budget != 1 || r.Train || r.Explore != nil {
			return errRound
		}
		if r.History != nil {
			if len(r.History) != 64 || r.Model.Counts != nil {
				return errRound
			}
			for _, h := range r.History {
				if !validName(h.Role) {
					return errRound
				}
			}
			next.learner = c.NewSelective(r.Profile, r.History, true)
		} else {
			next.learner = c.NewAdaptive(r.Model, r.Profile, true)
		}
	} else {
		if p.learner == nil || len(p.status.Steps) != 1 || r.Budget != 0 || r.Model.Counts != nil ||
			r.Profile != "" || r.Explore != nil || r.Train || r.History != nil {
			return errRound
		}
		turn = p.status.Adaptive.Turn + 1
		r = &curiosityRound{Options: r.Options, Profile: p.round.Profile, Budget: 1}
		next.events = newEventMind()
		next.round = nil
	}
	roles := map[string]bool{}
	for _, o := range r.Options {
		if roles[o.Role] {
			return errRound
		}
		if turn > 1 {
			if _, ok := p.status.Adaptive.Rates[o.Role]; !ok {
				return errRound
			}
		}
		roles[o.Role] = true
	}
	if err := next.openRound(r); err != nil {
		return err
	}
	next.status.Adaptive.Turn = turn
	*p = next
	return nil
}

// Only the witness receives the latent facts. The learner obtains at most
// one of them, via the ordinary signed Fari role request and response.
func (p *curiousPeer) replaceReports(reports []words) error {
	if p.round != nil || p.stream == nil || len(reports) > 4 {
		return errRound
	}
	m := newEventMind()
	for _, tokens := range reports {
		s, rest, err := readStatement(tokens)
		if err != nil || len(rest) > 0 || s.Op != evRelation || len(m.own[s.topic()]) != 0 ||
			m.local(s, p.public.ID()).State != "recorded" {
			return errRound
		}
	}
	p.events = m
	return nil
}
