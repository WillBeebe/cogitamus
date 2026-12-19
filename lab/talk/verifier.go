// Atlas keeps one archive across 64 shifts. Each other process owns just
// one board or one source of readings. The relay can deliver signed replies
// but has no command for choosing a source, spending a check or setting a side.
package main

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"

	v "github.com/WillBeebe/cogitamus/lab/verification"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	fetchBoard = 491
	sendBoard  = 492
	fetchBit   = 493
	sendBit    = 494
	setMask    = 495
	ackMask    = 496
)

func verifierBundle(role string) string {
	return nex.Hash([]string{"cogitamus/verifier/v1;64 shifts;491=board(shift);492=shift,8*(family,load,default);493=check(shift,slot,station);494=shift,slot,station,answer;495=settings(shift,mask);496=ack(shift,mask);all one-based except load;two slots across both sources;primary=90%,third=80%", role})
}

type verifierCommand struct {
	collectiveCommand
	Role        string        `json:"role"`
	Batches     [][]v.Station `json:"batches"`
	Answers     [][]int       `json:"answers"`
	ExpectError bool          `json:"expect_error"`
}

type verifierPacket struct {
	collectiveReply
	Role string `json:"role,omitempty"`
}

type verifierReply struct {
	verifierPacket
	Question *verifierPacket `json:"question,omitempty"`
	Verdict  *v.Verdict      `json:"verdict,omitempty"`
}

type verifierPeer struct {
	core  *collectivePeer
	role  string
	mode  string
	links map[string]*collectivePeer

	// Only loaded for the board or one of the two reference sources.
	boards    []words
	answers   [][]int
	shift     uint16
	openBoard bool
	lastSlot  uint16
	station   uint16

	// Only Atlas learns. The outstanding request determines the one
	// permitted response stream, even when both checks target one station.
	pending *verifierPacket
	past    [][checkCap]v.Check
	batch   v.Batch
	orders  [checkCap]v.Order
	bits    [checkCap]int
	result  v.Verdict
}

// The policy is fixed at process startup. Sources use the same protocol
// in both trials and receive no information about which policy is active.
func newVerifierPeer(core *collectivePeer, role string) *verifierPeer {
	p := &verifierPeer{core: core, role: role}
	switch role {
	case "atlas":
		p.mode = "audit"
	case "guarded":
		p.role, p.mode = "atlas", "guarded"
	}
	return p
}

func verifierSource(role string) bool {
	return role == "board" || role == "primary" || role == "third"
}

func (p *verifierPeer) join(c verifierCommand, out *verifierReply) error {
	if !verifierSource(c.Role) || p.links[c.Role] != nil {
		return errInquiry
	}
	if p.role == "atlas" {
		if c.Peers[0].ID() != p.core.public.ID() {
			return errInquiry
		}
		for _, link := range p.links {
			if link.remote == c.Peers[1].ID() {
				return errInquiry
			}
		}
	} else if p.role != c.Role || c.Peers[1].ID() != p.core.public.ID() {
		return errInquiry
	}
	link := *p.core
	if err := link.joinBundle(c.collectiveCommand, verifierBundle(c.Role)); err != nil {
		return err
	}
	if p.links == nil {
		p.links = make(map[string]*collectivePeer)
	}
	p.links[c.Role] = &link
	out.Root = link.stream.Root()
	return nil
}

func (p *verifierPeer) load(c verifierCommand) error {
	if p.links[p.role] == nil || p.boards != nil || p.answers != nil {
		return errInquiry
	}
	if p.role == "board" {
		if len(c.Batches) != maxShifts || c.Answers != nil {
			return errInquiry
		}
		boards := make([]words, maxShifts)
		for i, batch := range c.Batches {
			if len(batch) != v.Stations {
				return errInquiry
			}
			t := words{sendBoard, uint16(i + 1)}
			for _, s := range batch {
				if s.Family < 0 || s.Family >= v.Families || s.Load < 1 || s.Load > 1000 || s.Default < 0 || s.Default > 1 {
					return errInquiry
				}
				t = append(t, uint16(s.Family+1), uint16(s.Load), uint16(s.Default+1))
			}
			boards[i] = t
		}
		p.boards = boards
		return nil
	}
	if len(c.Answers) != maxShifts || c.Batches != nil {
		return errInquiry
	}
	answers := make([][]int, maxShifts)
	for i, bits := range c.Answers {
		if len(bits) != v.Stations {
			return errInquiry
		}
		for _, bit := range bits {
			if bit < 0 || bit > 1 {
				return errInquiry
			}
		}
		answers[i] = slices.Clone(bits)
	}
	p.answers = answers
	return nil
}

func (p *verifierPeer) answer(t words) (words, error) {
	if len(t) < 2 || t[1] < 1 || t[1] > maxShifts {
		return nil, errInquiry
	}
	shift := t[1]
	switch {
	case p.boards != nil && !p.openBoard && t[0] == fetchBoard && len(t) == 2 && shift == p.shift+1:
		p.shift, p.openBoard = shift, true
		return p.boards[shift-1], nil
	case p.boards != nil && p.openBoard && t[0] == setMask && len(t) == 3 && shift == p.shift && t[2] >= 1 && t[2] <= 1<<v.Stations:
		p.openBoard = false
		return words{ackMask, shift, t[2]}, nil
	case p.answers != nil && t[0] == fetchBit && len(t) == 4:
		// A source can be skipped for many shifts, or only see slot 2.
		// Never sell the same station twice or reopen an earlier slot.
		slot, station := t[2], t[3]
		if slot < 1 || slot > checkCap || station < 1 || station > v.Stations || shift < p.shift ||
			(shift == p.shift && (slot <= p.lastSlot || station == p.station)) {
			return nil, errInquiry
		}
		p.shift, p.lastSlot, p.station = shift, slot, station
		return words{sendBit, shift, slot, station, uint16(1 + p.answers[shift-1][station-1])}, nil
	}
	return nil, errInquiry
}

func (p *verifierPeer) serve(packet []byte, out *verifierReply) error {
	link := p.links[p.role]
	if link == nil || (p.boards == nil && p.answers == nil) {
		return errInquiry
	}
	f, err := link.stream.Open(link.remote, packet)
	if err != nil || f.Kind != "say" || f.ReplyTo != "" {
		return errInquiry
	}
	reply, err := p.answer(f.Tokens)
	if err != nil {
		return err
	}
	if err := link.sign("refer", reply, f.ID, &out.collectiveReply); err != nil {
		return err
	}
	out.Accepted, out.Root = &f, link.stream.Root()
	return nil
}

func (p *verifierPeer) ask(role string, t words, q *verifierPacket) error {
	link := p.links[role]
	if err := link.sign("say", t, "", &q.collectiveReply); err != nil {
		return err
	}
	q.Role, q.Root = role, link.stream.Root()
	p.pending = q
	return nil
}

// Both orders are fixed when the board arrives. Neither the relay nor a
// response from the first source can add to the shared two-slot allowance.
func (p *verifierPeer) advance(req, t words, out *verifierReply) error {
	shift := req[1]
	if len(t) < 2 || shift != t[1] {
		return errInquiry
	}
	slot := 0
	switch req[0] {
	case fetchBoard:
		if len(t) != 2+3*v.Stations || t[0] != sendBoard {
			return errInquiry
		}
		for i := range p.batch {
			x := t[2+3*i:]
			p.batch[i] = v.Station{Family: int(x[0]) - 1, Load: int(x[1]), Default: int(x[2]) - 1}
		}
		plan, err := v.Schedule(p.past, p.batch, p.mode)
		if err != nil {
			return err
		}
		p.orders = plan.Orders
	case fetchBit:
		if len(t) != 5 || t[0] != sendBit || !slices.Equal(t[2:4], req[2:]) || t[4] < 1 || t[4] > 2 {
			return errInquiry
		}
		slot = int(req[2])
		p.bits[slot-1] = int(t[4]) - 1
	case setMask:
		if !slices.Equal(t, words{ackMask, shift, req[2]}) {
			return errInquiry
		}
		p.past = append(p.past, p.result.Paid)
		p.pending = nil
		result := p.result
		out.Verdict = &result
		return nil
	default:
		return errInquiry
	}
	out.Question = new(verifierPacket)
	if slot < checkCap {
		o := p.orders[slot]
		return p.ask(o.Source, words{fetchBit, shift, uint16(slot + 1), uint16(o.Station + 1)}, out.Question)
	}
	result, err := v.Resolve(p.past, p.batch, p.mode, p.bits)
	if err != nil {
		return err
	}
	p.result = result
	var mask uint16
	for i, alt := range result.Alternate {
		if alt {
			mask |= 1 << i
		}
	}
	return p.ask("board", words{setMask, shift, mask + 1}, out.Question)
}

func (p *verifierPeer) receive(packet []byte, out *verifierReply) error {
	if p.pending == nil {
		return errInquiry
	}
	link := p.links[p.pending.Role]
	req := p.pending.Frame
	f, err := link.stream.Open(link.remote, packet)
	if err != nil || f.Kind != "refer" || f.ReplyTo != req.ID {
		return errInquiry
	}
	// Capture the matched root before a second request can extend it.
	out.Accepted, out.Root = &f, link.stream.Root()
	return p.advance(req.Tokens, f.Tokens, out)
}

func (p *verifierPeer) handle(c verifierCommand, out *verifierReply) error {
	if len(c.Tokens) != 0 || (c.Op != "load" && (c.Answers != nil || c.Batches != nil)) {
		return errInquiry
	}
	switch c.Op {
	case "join":
		return p.join(c, out)
	case "load":
		return p.load(c)
	case "start":
		if p.role != "atlas" || len(p.links) != 3 || p.pending != nil || len(p.past) >= maxShifts {
			return errInquiry
		}
		return p.ask("board", words{fetchBoard, uint16(len(p.past) + 1)}, &out.verifierPacket)
	case "receive":
		if p.role == "atlas" {
			return p.receive(c.Packet, out)
		}
		return p.serve(c.Packet, out)
	}
	return errInquiry
}

func runVerifier(arg string) bool {
	role, ok := strings.CutPrefix(arg, "--verifier-")
	if !ok {
		return false
	}
	if r, audit := strings.CutSuffix(role, "-audit"); audit && verifierSource(r) {
		if err := auditCollective(os.Stdin, verifierBundle(r)); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return true
	}
	if !verifierSource(role) && role != "atlas" && role != "guarded" {
		return false
	}
	core, err := newCollectivePeer()
	if err != nil {
		return true
	}
	p := newVerifierPeer(core, role)
	enc := json.NewEncoder(os.Stdout)
	if enc.Encode(map[string]any{"author": core.public.ID(), "public": core.public, "pid": os.Getpid(), "system": runtime.GOOS, "arch": runtime.GOARCH}) != nil {
		return true
	}
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	for {
		var c verifierCommand
		if dec.Decode(&c) != nil {
			return true
		}
		var out verifierReply
		if err := p.handle(c, &out); err != nil {
			out = verifierReply{}
			out.Error = err.Error()
		}
		if enc.Encode(out) != nil {
			return true
		}
	}
}
