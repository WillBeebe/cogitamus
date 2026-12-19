// The relay can deliver signed packets, but cannot name a teacher to
// audit, add a third check, set a mask or tell Atlas how a model scored.
package main

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	f "github.com/WillBeebe/cogitamus/lab/forgetting"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	requestLessons = 529
	deliverLessons = 530
	requestCheck   = 531
	deliverCheck   = 532
	sendReversals  = 533
	ackReversals   = 534
)

func skepticismBundle(role string) string {
	return nex.Hash([]string{"cogitamus/skepticism/v1;64 rounds;529=board(round);530=round,8*(length,526 lesson);531=check(round,slot,teacher);532=round,slot,teacher,mass[5],placement[5]+2,bit+1;533=round,mask+1;534=round,mask+1;low bit reverses teacher 1;round,slot,teacher one-based;2 distinct checks per round", uncertaintyBundle("checkpoint"), role})
}

// The forgetting trial shares the lesson and measurement format. A
// separate stream binds the fixed rotation to all three memory policies.
func auditBundle(role string, forgetting bool) string {
	if !forgetting {
		return skepticismBundle(role)
	}
	return nex.Hash([]string{"cogitamus/forgetting/v1;two consecutive teachers per round, cyclic from 1", skepticismBundle(role)})
}

type skepticismCommand struct {
	collectiveCommand
	ExpectError bool         `json:"expect_error"`
	Role        string       `json:"role"`
	Lessons     [][]u.Lesson `json:"lessons"`
	Checks      [][]d.Sample `json:"checks"`
}

type skepticismReply struct {
	verifierPacket
	Question *verifierPacket `json:"question,omitempty"`
	Verdict  *s.Verdict      `json:"verdict,omitempty"`
	Memory   *f.Verdict      `json:"memory,omitempty"`
}

type skepticismPeer struct {
	core  *collectivePeer
	role  string
	links map[string]*collectivePeer
	round uint16 // completed rounds across all three roles

	// Only the board holds the lessons, only the scale holds checks.
	boards []words
	open   bool
	checks [][]words
	first  uint16

	// Atlas fixes both choices before it sees either response.
	pending *verifierPacket
	memory  s.Memory
	lessons [s.Teachers]u.Lesson
	plan    s.Plan
	paid    [s.Budget]d.Sample
	result  s.Verdict

	forgetting bool
	history    f.Memory
	decision   f.Verdict
}

func skepticismSource(role string) bool {
	return role == "board" || role == "scale"
}

func (p *skepticismPeer) join(c skepticismCommand, out *skepticismReply) error {
	if !skepticismSource(c.Role) || p.links[c.Role] != nil {
		return errInquiry
	}
	if !skepticismSource(p.role) {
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
	if err := link.joinBundle(c.collectiveCommand, auditBundle(c.Role, p.forgetting)); err != nil {
		return err
	}
	if p.links == nil {
		p.links = make(map[string]*collectivePeer)
	}
	p.links[c.Role] = &link
	out.Root = link.stream.Root()
	return nil
}

func (p *skepticismPeer) load(c skepticismCommand) error {
	if p.links[p.role] == nil || p.boards != nil || p.checks != nil {
		return errInquiry
	}
	if p.role == "board" {
		if len(c.Lessons) != s.Rounds || c.Checks != nil {
			return errInquiry
		}
		boards := make([]words, s.Rounds)
		for i, batch := range c.Lessons {
			if len(batch) != s.Teachers {
				return errInquiry
			}
			t := words{deliverLessons, uint16(i + 1)}
			for _, l := range batch {
				lesson, err := l.Tokens()
				if err != nil || l.Misses < 0 {
					return errInquiry
				}
				t = append(t, uint16(len(lesson)))
				t = append(t, lesson...)
			}
			boards[i] = t
		}
		p.boards = boards
		return nil
	}
	if len(c.Checks) != s.Rounds || c.Lessons != nil {
		return errInquiry
	}
	tape := make([][]words, s.Rounds)
	for i, checks := range c.Checks {
		if len(checks) != s.Teachers {
			return errInquiry
		}
		for _, row := range checks {
			raw := packSamples([]d.Sample{row})[1:]
			decoded, err := d.DecodeRows(raw)
			if err != nil || decoded[0] != row {
				return errInquiry
			}
			tape[i] = append(tape[i], raw)
		}
	}
	p.checks = tape
	return nil
}

func (p *skepticismPeer) answer(t words) (words, error) {
	if len(t) < 2 || p.round >= s.Rounds || t[1] != p.round+1 {
		return nil, errInquiry
	}
	switch {
	case p.boards != nil && !p.open && len(t) == 2 && t[0] == requestLessons:
		p.open = true
		return p.boards[p.round], nil
	case p.boards != nil && p.open && len(t) == 3 && t[0] == sendReversals && t[2] >= 1 && t[2] <= 1<<s.Teachers:
		p.open = false
		p.round++
		return words{ackReversals, t[1], t[2]}, nil
	case p.checks != nil && len(t) == 4 && t[0] == requestCheck && t[3] >= 1 && t[3] <= s.Teachers:
		slot, teacher := t[2], t[3]
		if p.forgetting && teacher != (s.Budget*p.round)%s.Teachers+slot {
			return nil, errInquiry
		}
		row := p.checks[p.round][teacher-1]
		switch {
		case p.first == 0 && slot == 1:
			p.first = teacher
		case p.first != 0 && slot == 2 && teacher != p.first:
			p.first = 0
			p.round++
		default:
			return nil, errInquiry
		}
		return append(words{deliverCheck, t[1], slot, teacher}, row...), nil
	}
	return nil, errInquiry
}

func (p *skepticismPeer) ask(role string, t words, q *verifierPacket) error {
	link := p.links[role]
	if err := link.sign("say", t, "", &q.collectiveReply); err != nil {
		return err
	}
	q.Role, q.Root = role, link.stream.Root()
	p.pending = q
	return nil
}

func unpackLessons(t words) (lessons [s.Teachers]u.Lesson, err error) {
	for i := range lessons {
		if len(t) == 0 || int(t[0]) >= len(t) {
			return lessons, errInquiry
		}
		n := 1 + int(t[0])
		l, err := u.Decode(t[1:n])
		if err != nil || l.Misses < 0 {
			return lessons, errInquiry
		}
		lessons[i], t = l, t[n:]
	}
	if len(t) != 0 {
		return lessons, errInquiry
	}
	return lessons, nil
}

func (p *skepticismPeer) advance(req, t words, out *skepticismReply) error {
	round := req[1]
	if len(t) < 2 || round != t[1] || round != p.round+1 {
		return errInquiry
	}
	slot := 0
	switch req[0] {
	case requestLessons:
		if t[0] != deliverLessons {
			return errInquiry
		}
		l, err := unpackLessons(t[2:])
		if err != nil {
			return err
		}
		p.lessons = l
		if p.forgetting {
			p.plan = p.history.Plan(int(p.round), l)
		} else {
			p.plan = p.memory.Plan(p.role, int(p.round), l)
		}
	case requestCheck:
		if len(t) != 15 || t[0] != deliverCheck || !slices.Equal(t[2:4], req[2:]) {
			return errInquiry
		}
		rows, err := d.DecodeRows(t[4:])
		if err != nil {
			return err
		}
		slot = int(req[2])
		p.paid[slot-1] = rows[0]
	case sendReversals:
		if !slices.Equal(t, words{ackReversals, round, req[2]}) {
			return errInquiry
		}
		p.round++
		p.pending = nil
		if p.forgetting {
			result := p.decision
			out.Memory = &result
		} else {
			result := p.result
			out.Verdict = &result
		}
		return nil
	default:
		return errInquiry
	}
	out.Question = new(verifierPacket)
	if slot < s.Budget {
		return p.ask("scale", words{requestCheck, round, uint16(slot + 1), uint16(1 + p.plan.Picks[slot])}, out.Question)
	}
	var reversals [s.Teachers]bool
	if p.forgetting {
		v, err := p.history.Finish(p.role, p.plan, p.lessons, p.paid)
		if err != nil {
			return err
		}
		p.decision, reversals = v, v.Reverse
	} else {
		v, err := p.memory.Finish(p.plan, p.lessons, p.paid)
		if err != nil {
			return err
		}
		p.result, reversals = v, v.Reverse
	}
	var mask uint16
	for i, reverse := range reversals {
		if reverse {
			mask |= 1 << i
		}
	}
	return p.ask("board", words{sendReversals, round, mask + 1}, out.Question)
}

func (p *skepticismPeer) receive(packet []byte, out *skepticismReply) error {
	if skepticismSource(p.role) {
		link := p.links[p.role]
		if link == nil || (p.boards == nil && p.checks == nil) {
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
	if p.pending == nil {
		return errInquiry
	}
	link := p.links[p.pending.Role]
	req := p.pending.Frame
	f, err := link.stream.Open(link.remote, packet)
	if err != nil || f.Kind != "refer" || f.ReplyTo != req.ID {
		return errInquiry
	}
	out.Accepted, out.Root = &f, link.stream.Root()
	return p.advance(req.Tokens, f.Tokens, out)
}

func (p *skepticismPeer) handle(c skepticismCommand, out *skepticismReply) error {
	if c.Tokens != nil || (c.Op != "load" && (c.Lessons != nil || c.Checks != nil)) {
		return errInquiry
	}
	switch c.Op {
	case "join":
		return p.join(c, out)
	case "load":
		return p.load(c)
	case "start":
		if skepticismSource(p.role) || len(p.links) != 2 || p.pending != nil || p.round >= s.Rounds {
			return errInquiry
		}
		return p.ask("board", words{requestLessons, p.round + 1}, &out.verifierPacket)
	case "receive":
		return p.receive(c.Packet, out)
	}
	return errInquiry
}

func runSkepticism(arg string) bool {
	role, forgetting := strings.CutPrefix(arg, "--forgetting-")
	if !forgetting {
		var ok bool
		role, ok = strings.CutPrefix(arg, "--skepticism-")
		if !ok {
			return false
		}
	}
	if r, audit := strings.CutSuffix(role, "-audit"); audit && skepticismSource(r) {
		if err := auditCollective(os.Stdin, auditBundle(r, forgetting)); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return true
	}
	if !skepticismSource(role) {
		if forgetting {
			if role != "adaptive" && role != "full" && role != "four" {
				return false
			}
		} else if role != "learn" && role != "count" {
			return false
		}
	}
	core, err := newCollectivePeer()
	if err != nil {
		return true
	}
	p := skepticismPeer{core: core, role: role, forgetting: forgetting}
	enc := json.NewEncoder(os.Stdout)
	if enc.Encode(map[string]any{"author": core.public.ID(), "public": core.public, "pid": os.Getpid(), "system": runtime.GOOS, "arch": runtime.GOARCH}) != nil {
		return true
	}
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	for {
		var c skepticismCommand
		if dec.Decode(&c) != nil {
			return true
		}
		var out skepticismReply
		if err := p.handle(c, &out); err != nil {
			out = skepticismReply{}
			out.Error = err.Error()
		}
		if enc.Encode(out) != nil {
			return true
		}
	}
}
