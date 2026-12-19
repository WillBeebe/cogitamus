// The balance receives only gross masses and instrument settings. It
// computes a new tilt on demand for each signed placement. No participant
// can ask the balance for an object's mass, a case label or a third bit.
package main

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	askTare      = 501
	showTare     = 502
	askClaim     = 503
	showClaim    = 504
	placeObjects = 505
	showTilt     = 506
	chooseParcel = 507
	ackParcel    = 508
)

func inventionBundle(role string) string {
	return nex.Hash([]string{"cogitamus/invention/v1;501=kit;502=tare[4],weight;503=claim;504=parcel+1;505=slot(1..2),placements[5](right=1,off=2,left=3);506=slot,tilt+1;507=pick+2;508=ack(pick+2);pick=-1..3;tilt=left-right+bias>0;bias=-2,0,2;key=6g", role})
}

var inventionRoles = [...]string{"board", "one", "two", "three", "scale"}

type inventionCommand struct {
	collectiveCommand
	Role        string `json:"role"`
	Tare        []int  `json:"tare"`
	Weight      *int   `json:"weight"`
	Claim       *int   `json:"claim"`
	Masses      []int  `json:"masses"`
	Bias        *int   `json:"bias"`
	Flip        []int  `json:"flip"`
	ExpectError bool   `json:"expect_error"`
}

type inventionReply struct {
	verifierPacket
	Question *verifierPacket `json:"question,omitempty"`
	Kit      *inv.Kit        `json:"kit,omitempty"`
	Tree     *inv.Tree       `json:"tree,omitempty"`
	Bits     *[2]int         `json:"bits,omitempty"`
	Verdict  *inv.Verdict    `json:"verdict,omitempty"`
}

type balance struct {
	masses [5]int
	bias   int
	flip   [2]int
	used   int
	first  inv.Action
}

// The slot number is part of the signed request. Invalid placements
// disclose nothing and never advance the balance to the next slot.
func (b *balance) measure(t words) (words, error) {
	if len(t) != 7 || t[0] != placeObjects || b.used >= 2 || int(t[1]) != b.used+1 {
		return nil, errInquiry
	}
	var a inv.Action
	for i, v := range t[2:] {
		a[i] = int(v) - 2
	}
	if !inv.Valid(a) || a == b.first {
		return nil, errInquiry
	}
	difference := b.bias
	for i, side := range a {
		difference += side * b.masses[i]
	}
	bit := b.flip[b.used]
	if difference > 0 {
		bit ^= 1
	}
	if b.used == 0 {
		b.first = a
	}
	b.used++
	return words{showTilt, t[1], uint16(bit + 1)}, nil
}

type inventionPeer struct {
	core  *collectivePeer
	role  string
	links map[string]*collectivePeer

	// Source state. A source can be loaded only once and only with
	// data for its own role. Atlas has no load command.
	reading words
	sent    bool
	done    bool
	scale   *balance

	// Atlas state. The first signed tilt selects the next placement.
	pending *verifierPacket
	kit     inv.Kit
	tree    inv.Tree
	bits    [2]int
	verdict inv.Verdict
}

func (p *inventionPeer) atlas() bool {
	return p.role == "adaptive" || p.role == "textbook"
}

func (p *inventionPeer) join(c inventionCommand, out *inventionReply) error {
	if !slices.Contains(inventionRoles[:], c.Role) || p.links[c.Role] != nil {
		return errInquiry
	}
	if p.atlas() {
		if c.Peers[0].ID() != p.core.public.ID() {
			return errInquiry
		}
		for _, link := range p.links {
			if c.Peers[1].ID() == link.remote {
				return errInquiry
			}
		}
	} else if p.role != c.Role || c.Peers[1].ID() != p.core.public.ID() {
		return errInquiry
	}
	link := *p.core
	if err := link.joinBundle(c.collectiveCommand, inventionBundle(c.Role)); err != nil {
		return err
	}
	if p.links == nil {
		p.links = make(map[string]*collectivePeer)
	}
	p.links[c.Role] = &link
	out.Root = link.stream.Root()
	return nil
}

func (p *inventionPeer) load(c inventionCommand) error {
	if p.links[p.role] == nil || p.scale != nil || p.reading != nil {
		return errInquiry
	}
	switch p.role {
	case "one", "two", "three":
		if c.Claim == nil || *c.Claim < 0 || *c.Claim > 3 || c.Tare != nil || c.Weight != nil || c.Masses != nil || c.Bias != nil || c.Flip != nil {
			return errInquiry
		}
		p.reading = words{showClaim, uint16(1 + *c.Claim)}
	case "board", "scale":
		if c.Weight == nil || *c.Weight < 1 || *c.Weight > 100 || c.Claim != nil {
			return errInquiry
		}
		if p.role == "board" {
			if len(c.Tare) != 4 || c.Masses != nil || c.Bias != nil || c.Flip != nil {
				return errInquiry
			}
			t := words{showTare}
			for _, x := range c.Tare {
				if x < 1 || x > 100 {
					return errInquiry
				}
				t = append(t, uint16(x))
			}
			p.reading = append(t, uint16(*c.Weight))
			return nil
		}
		if c.Tare != nil || len(c.Masses) != 4 || c.Bias == nil || (*c.Bias != -2 && *c.Bias != 0 && *c.Bias != 2) || len(c.Flip) != 2 {
			return errInquiry
		}
		for _, m := range c.Masses {
			if m < 1 || m > 106 {
				return errInquiry
			}
		}
		for _, f := range c.Flip {
			if f != 0 && f != 1 {
				return errInquiry
			}
		}
		b := &balance{bias: *c.Bias, flip: [2]int(c.Flip)}
		copy(b.masses[:], c.Masses)
		b.masses[4] = *c.Weight
		p.scale = b
	default:
		return errInquiry
	}
	return nil
}

func (p *inventionPeer) answer(t words) (words, error) {
	switch {
	case p.scale != nil:
		return p.scale.measure(t)
	case p.reading == nil || p.done:
		return nil, errInquiry
	case p.role == "board":
		if !p.sent && slices.Equal(t, words{askTare}) {
			p.sent = true
			return p.reading, nil
		}
		if p.sent && len(t) == 2 && t[0] == chooseParcel && t[1] >= 1 && t[1] <= 5 {
			// Only acknowledge the received choice. The board cannot score it.
			p.done = true
			return words{ackParcel, t[1]}, nil
		}
	case slices.Equal(t, words{askClaim}):
		p.done = true
		return p.reading, nil
	}
	return nil, errInquiry
}

func placement(slot int, a inv.Action) words {
	t := words{placeObjects, uint16(slot)}
	for _, v := range a {
		t = append(t, uint16(v+2))
	}
	return t
}

func (p *inventionPeer) ask(role string, t words, q *verifierPacket) error {
	link := p.links[role]
	if err := link.sign("say", t, "", &q.collectiveReply); err != nil {
		return err
	}
	q.Role, q.Root = role, link.stream.Root()
	p.pending = q
	return nil
}

func (p *inventionPeer) advance(t words, out *inventionReply) error {
	q := p.pending
	next := new(verifierPacket)
	out.Question = next
	switch q.Frame.Tokens[0] {
	case askTare:
		if len(t) != 6 || t[0] != showTare {
			return errInquiry
		}
		for _, m := range t[1:] {
			if m < 1 || m > 100 {
				return errInquiry
			}
		}
		for i := range p.kit.Tare {
			p.kit.Tare[i] = int(t[i+1])
		}
		p.kit.Weight = int(t[5])
		return p.ask("one", words{askClaim}, next)
	case askClaim:
		if len(t) != 2 || t[0] != showClaim || t[1] < 1 || t[1] > 4 {
			return errInquiry
		}
		claim := int(t[1]) - 1
		if q.Role == "one" {
			p.kit.Claim = claim
			return p.ask("two", words{askClaim}, next)
		}
		// This experiment is conditional on three matching reports.
		if claim != p.kit.Claim {
			return errInquiry
		}
		if q.Role == "two" {
			return p.ask("three", words{askClaim}, next)
		}
		tree, err := inv.Design(p.kit, p.role)
		if err != nil {
			return err
		}
		p.tree = tree
		return p.ask("scale", placement(1, tree.First), next)
	case placeObjects:
		slot := q.Frame.Tokens[1]
		if len(t) != 3 || t[0] != showTilt || t[1] != slot || t[2] < 1 || t[2] > 2 {
			return errInquiry
		}
		p.bits[slot-1] = int(t[2]) - 1
		if slot == 1 {
			return p.ask("scale", placement(2, p.tree.Next[p.bits[0]]), next)
		}
		decision, err := inv.Evaluate(p.kit, p.tree, p.bits)
		if err != nil {
			return err
		}
		p.verdict = decision
		return p.ask("board", words{chooseParcel, uint16(decision.Pick + 2)}, next)
	case chooseParcel:
		if !slices.Equal(t, words{ackParcel, q.Frame.Tokens[1]}) {
			return errInquiry
		}
		p.pending, p.done = nil, true
		out.Question = nil
		out.Kit, out.Tree, out.Bits, out.Verdict = &p.kit, &p.tree, &p.bits, &p.verdict
		return nil
	}
	return errInquiry
}

func (p *inventionPeer) receive(packet []byte, out *inventionReply) error {
	role := p.role
	if p.atlas() {
		if p.pending == nil {
			return errInquiry
		}
		role = p.pending.Role
	}
	link := p.links[role]
	if link == nil {
		return errInquiry
	}
	f, err := link.stream.Open(link.remote, packet)
	if err != nil {
		return err
	}
	// Preserve the root at receipt, before the next request on this stream.
	out.Accepted, out.Root = &f, link.stream.Root()
	if p.atlas() {
		if f.Kind != "refer" || f.ReplyTo != p.pending.Frame.ID {
			return errInquiry
		}
		return p.advance(f.Tokens, out)
	}
	if f.Kind != "say" || f.ReplyTo != "" {
		return errInquiry
	}
	reply, err := p.answer(f.Tokens)
	if err != nil {
		return err
	}
	if err := link.sign("refer", reply, f.ID, &out.collectiveReply); err != nil {
		return err
	}
	out.Root = link.stream.Root()
	return nil
}

func (p *inventionPeer) handle(c inventionCommand, out *inventionReply) error {
	if c.Tokens != nil || (c.Op != "load" && (c.Tare != nil || c.Weight != nil || c.Claim != nil || c.Masses != nil || c.Bias != nil || c.Flip != nil)) {
		return errInquiry
	}
	switch c.Op {
	case "join":
		return p.join(c, out)
	case "load":
		return p.load(c)
	case "start":
		if !p.atlas() || len(p.links) != len(inventionRoles) || p.pending != nil || p.done {
			return errInquiry
		}
		return p.ask("board", words{askTare}, &out.verifierPacket)
	case "receive":
		return p.receive(c.Packet, out)
	}
	return errInquiry
}

func runInvention(arg string) bool {
	role, ok := strings.CutPrefix(arg, "--invention-")
	if !ok {
		return false
	}
	if r, audit := strings.CutSuffix(role, "-audit"); audit && slices.Contains(inventionRoles[:], r) {
		if err := auditCollective(os.Stdin, inventionBundle(r)); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return true
	}
	p := inventionPeer{role: role}
	if !p.atlas() && !slices.Contains(inventionRoles[:], role) {
		return false
	}
	core, err := newCollectivePeer()
	if err != nil {
		return true
	}
	p.core = core
	enc := json.NewEncoder(os.Stdout)
	if enc.Encode(map[string]any{"author": core.public.ID(), "public": core.public, "pid": os.Getpid(), "system": runtime.GOOS, "arch": runtime.GOARCH}) != nil {
		return true
	}
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	for {
		var c inventionCommand
		if dec.Decode(&c) != nil {
			return true
		}
		var out inventionReply
		if err := p.handle(c, &out); err != nil {
			out = inventionReply{}
			out.Error = err.Error()
		}
		if enc.Encode(out) != nil {
			return true
		}
	}
}
