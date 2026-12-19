// The instrument and reference run under separate Fari identities. Atlas
// commits to a setting at every station before hearing the two claims.
package main

import (
	"math/bits"
	"slices"

	v "github.com/WillBeebe/cogitamus/lab/verification"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	askStations  = 481
	showStations = 482
	askHistory   = 483
	showHistory  = 484
	buyCheck     = 485
	showCheck    = 486
	chooseSides  = 487
	sidesChosen  = 488
	focusStation = 3 // The demonstrated dispute runs on the fourth station.
	receiptCount = 128
	checkCap     = 2
)

func verificationBundle(role string) string {
	return nex.Hash([]string{"cogitamus/verification/v1;481=stations;482=8*(family,load,D,D,A,B);483=history;484=budget,128*(4f+2d+r);485=check(i);486=i,r;487=alternate mask;488=ack;471/472=feature(station4);zero-based values offset by 1 except load;reference=90%", role, string(sharedModel)})
}

type boardInput struct {
	Families []int     `json:"families"`
	Loads    []int     `json:"loads"`
	Views    [][][]int `json:"views"`
	Tapes    [][]int   `json:"tapes"`
}

type referenceInput struct {
	Budget  *int          `json:"budget"`
	Past    [][]v.Receipt `json:"past"`
	History []v.Receipt   `json:"history"`
	Answers []int         `json:"answers"`
}

type verificationSource struct {
	sheet     words
	tapes     [2][]int
	refs      [v.Stations]int
	stage     int
	remaining int
	used      [v.Stations]bool
}

type verificationResult struct {
	v.Plan
	Reflection *v.Reflection       `json:"reflection,omitempty"`
	Batch      v.Batch             `json:"batch"`
	Budget     int                 `json:"budget"`
	Reference  [v.Stations]int     `json:"reference"`
	Posterior  [v.Stations]float64 `json:"posterior"`
	Alternate  [v.Stations]bool    `json:"alternate"`
}

type verificationState struct {
	mode   string
	peer   *collectivePeer
	result verificationResult
	spent  int
}

func parseBoard(tokens words) (v.Batch, error) {
	var batch v.Batch
	if len(tokens) != 1+6*v.Stations || tokens[0] != showStations {
		return batch, errInquiry
	}
	for j := range batch {
		t := tokens[1+6*j:][:6]
		if t[0] < 1 || t[0] > v.Families || t[1] < 1 || t[1] > 1000 {
			return batch, errInquiry
		}
		// The scheduling experiment is conditional on a replicated
		// reversal. Do not treat an ambiguous vote as a disagreement.
		var votes [4]int
		for i, m := range t[2:] {
			if m < 1 || m > 256 {
				return batch, errInquiry
			}
			n := bits.OnesCount16(m - 1)
			if n >= 6 {
				votes[i] = 1
			} else if n > 2 {
				return batch, errInquiry
			}
		}
		if votes[0] != votes[1] || votes[2] != votes[3] || votes[0] == votes[2] {
			return batch, errInquiry
		}
		batch[j] = v.Station{Family: int(t[0]) - 1, Load: int(t[1]), Default: votes[0]}
	}
	return batch, nil
}

func (s *instrument) loadVerification(c investigationCommand) error {
	if s.source != nil || c.Readings != nil || c.Panels != nil || c.Intervention != nil {
		return errInquiry
	}
	src := new(verificationSource)
	switch {
	case s.model.verifies():
		b := c.Board
		if b == nil || c.Reference != nil || len(b.Tapes) != 2 || len(b.Families) != v.Stations || len(b.Loads) != v.Stations {
			return errInquiry
		}
		for j, tape := range b.Tapes {
			if !s.model.validTape(tape) {
				return errInquiry
			}
			src.tapes[j] = slices.Clone(tape)
		}
		masks, err := encodeBatch(b.Views, v.Stations, 4)
		if err != nil {
			return err
		}
		src.sheet = words{showStations}
		for i, f := range b.Families {
			if f < 0 || f >= v.Families || b.Loads[i] < 1 || b.Loads[i] > 1000 {
				return errInquiry
			}
			src.sheet = append(src.sheet, uint16(f+1), uint16(b.Loads[i]))
			src.sheet = append(src.sheet, masks[4*i:4*i+4]...)
		}
		if _, err = parseBoard(src.sheet); err != nil {
			return err
		}
	case s.model.referenceOnly():
		x := c.Reference
		if x == nil || c.Board != nil || len(x.Answers) != v.Stations {
			return errInquiry
		}
		var err error
		src.sheet, err = encodeHistory(x, s.model.policy == "humility-reference")
		if err != nil {
			return err
		}
		src.remaining = *x.Budget
		for j, b := range x.Answers {
			if b < 0 || b > 1 {
				return errInquiry
			}
			src.refs[j] = b
		}
	default:
		return errInquiry
	}
	s.source = src
	s.used = map[int]bool{}
	return nil
}

// Each reference discloses one bit. The reference process enforces the
// allowance independently of the scheduling code in the investigator.
func (s *instrument) serveVerification(f stream.Frame, out *investigationReply) error {
	src, t := s.source, f.Tokens
	var reply words
	if s.model.referenceOnly() {
		request := uint16(askHistory)
		if s.model.policy == "humility-reference" {
			request = askShifts
		}
		if src.stage == 0 {
			if !slices.Equal(t, words{request}) {
				return errInquiry
			}
			reply = src.sheet
		} else {
			if len(t) != 2 || t[0] != buyCheck || t[1] < 1 || t[1] > v.Stations || src.remaining == 0 || src.used[t[1]-1] {
				return errInquiry
			}
			j := t[1] - 1
			src.used[j] = true
			src.remaining--
			reply = words{showCheck, t[1], uint16(src.refs[j] + 1)}
		}
	} else if src.stage == 0 {
		if !slices.Equal(t, words{askStations}) {
			return errInquiry
		}
		reply = src.sheet
	} else {
		if src.stage != 1 || len(t) != 2 || t[0] != chooseSides || t[1] < 1 || t[1] > 256 {
			return errInquiry
		}
		focus := focusStation
		if s.model.policy != "verify" {
			focus = humilityFocus
		}
		s.tape = src.tapes[((t[1]-1)>>focus)&1]
		reply = words{sidesChosen, t[1]}
	}
	if err := s.sign("refer", reply, f.ID, &out.collectiveReply); err != nil {
		return err
	}
	src.stage++
	out.Accepted, out.Root = &f, s.stream.Root()
	return nil
}

func (p *investigator) linkReference(c investigationCommand) error {
	if !p.model.verifies() || p.verifier != nil || p.sensor != nil || p.upstream == nil || p.downstream == nil || c.Peers[0].ID() != p.core.public.ID() || c.Peers[1].ID() == p.upstream.remote || c.Peers[1].ID() == p.downstream.remote {
		return errInquiry
	}
	peer := *p.core
	if err := peer.joinBundle(c.collectiveCommand, sensorBundle(p.model.referenceRole())); err != nil {
		return err
	}
	p.verifier = &verificationState{peer: &peer, mode: p.model.policy}
	return nil
}

func (s *verificationState) next(request, reply words) (words, error) {
	d := &s.result
	if len(request) == 0 || len(reply) == 0 {
		return nil, errInquiry
	}
	switch request[0] {
	case askStations:
		b, err := parseBoard(reply)
		if err != nil {
			return nil, err
		}
		d.Batch = b
		if s.mode != "" && s.mode != "verify" {
			return words{askShifts}, nil
		}
		return words{askHistory}, nil
	case askHistory, askShifts:
		if err := s.fitHistory(reply); err != nil {
			return nil, err
		}
	case buyCheck:
		if s.spent >= len(d.Order) || len(request) != 2 || int(request[1]) != d.Order[s.spent]+1 || len(reply) != 3 || reply[0] != showCheck || reply[1] != request[1] || reply[2] < 1 || reply[2] > 2 {
			return nil, errInquiry
		}
		d.Reference[d.Order[s.spent]] = int(reply[2]) - 1
		s.spent++
	case chooseSides:
		if len(request) != 2 || !slices.Equal(reply, words{sidesChosen, request[1]}) {
			return nil, errInquiry
		}
		return nil, nil
	default:
		return nil, errInquiry
	}
	if s.spent < len(d.Order) {
		return words{buyCheck, uint16(d.Order[s.spent] + 1)}, nil
	}
	var mask uint16
	for j, b := range d.Batch {
		post, alt, err := v.Decide(d.Prior[j], b.Default, d.Reference[j])
		if err != nil {
			return nil, err
		}
		d.Posterior[j], d.Alternate[j] = post, alt
		if alt {
			mask |= 1 << j
		}
	}
	return words{chooseSides, mask + 1}, nil
}

func (p *investigator) checkLink(token uint16) *collectivePeer {
	if token == askHistory || token == askShifts || token == buyCheck {
		return p.verifier.peer
	}
	return p.sensor
}

func (p *investigator) verificationReply(packet []byte, out *investigationReply) error {
	if p.sensor == nil || p.verifier == nil || p.awaiting == nil || p.identityFact != 0 || p.inquiry != nil {
		return errInquiry
	}
	req := p.awaiting
	link := p.checkLink(req.Tokens[0])
	f, err := link.stream.Open(link.remote, packet)
	if err != nil {
		return err
	}
	if f.Kind != "refer" || f.ReplyTo != req.ID {
		return errInquiry
	}
	next, err := p.verifier.next(req.Tokens, f.Tokens)
	if err != nil {
		return err
	}
	out.Root, out.Accepted = link.stream.Root(), &f
	p.awaiting = nil
	if next == nil {
		out.Verification = &p.verifier.result
		return nil
	}
	out.Question = new(collectiveReply)
	if err := p.checkLink(next[0]).sign("say", next, "", out.Question); err != nil {
		return err
	}
	p.awaiting = out.Question.Frame
	return nil
}
