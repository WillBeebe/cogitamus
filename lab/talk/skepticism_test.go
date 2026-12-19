package main

import (
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	"github.com/WillBeebe/nexum/v3/nex"
)

func skepticismOp(op string, packet []byte) skepticismCommand {
	return skepticismCommand{collectiveCommand: collectiveCommand{Op: op, Packet: packet}}
}

func TestSkepticismSignedRun(t *testing.T) {
	for _, mode := range []string{"learn", "count"} {
		t.Run(mode, func(t *testing.T) { skepticismSignedRun(t, mode) })
	}
}

func skepticismSignedRun(t *testing.T, mode string) {
	do := func(p *skepticismPeer, c skepticismCommand) *skepticismReply {
		t.Helper()
		out := new(skepticismReply)
		if err := p.handle(c, out); err != nil {
			t.Fatal(p.role, c.Op, err)
		}
		return out
	}
	reject := func(p *skepticismPeer, c skepticismCommand) {
		t.Helper()
		var out skepticismReply
		if p.handle(c, &out) == nil || out.Frame != nil || out.Question != nil || out.Verdict != nil {
			t.Fatal(p.role, "unexpected reply to", c.Op)
		}
	}
	var lessons [s.Teachers]u.Lesson
	var rows [s.Teachers]d.Sample
	for j := range lessons {
		lessons[j] = u.Lesson{Model: u.Model{Program: []uint16{1}, Weights: d.Model{10: 1}}, Misses: j}
		rows[j] = d.Sample{Mass: [5]int{10, 11, 12, 13, 1}, Action: [5]int{1, -1}, Bit: j % 2}
	}
	atlas := &skepticismPeer{core: inquiryIdentity(t), role: mode}
	sources := map[string]*skepticismPeer{}
	start := skepticismOp("start", nil)
	reject(atlas, start)
	for _, role := range []string{"board", "scale"} {
		p := &skepticismPeer{core: inquiryIdentity(t), role: role}
		sources[role] = p
		c := skepticismOp("join", nil)
		c.Role, c.Call = role, "test-"+role
		c.Peers = [2]nex.Public{atlas.core.public, p.core.public}
		if do(atlas, c).Root != do(p, c).Root {
			t.Fatal("joining roots differ")
		}
		reject(atlas, c)
		if role == "board" {
			c.Role = "scale"
			reject(atlas, c)
			reject(p, c)
		}
		load := skepticismOp("load", nil)
		for range s.Rounds {
			if role == "board" {
				load.Lessons = append(load.Lessons, lessons[:])
			} else {
				load.Checks = append(load.Checks, slices.Clone(rows[:]))
			}
		}
		reject(atlas, load)
		bad := load
		bad.Lessons, bad.Checks = [][]u.Lesson{lessons[:]}, [][]d.Sample{rows[:]}
		reject(p, bad)
		do(p, load)
		reject(p, load)
		for _, batch := range load.Checks {
			for j := range batch {
				batch[j].Bit ^= 1 // the source must have frozen the tape
			}
		}
	}

	var memory s.Memory
	for i := range s.Rounds {
		round := uint16(i + 1)
		plan := memory.Plan(mode, i, lessons)
		paid := [s.Budget]d.Sample{rows[plan.Picks[0]], rows[plan.Picks[1]]}
		want, err := memory.Finish(plan, lessons, paid)
		if err != nil {
			t.Fatal(err)
		}
		var mask uint16
		for j, r := range want.Reverse {
			if r {
				mask |= 1 << j
			}
		}
		q := &do(atlas, start).verifierPacket
		for k, role := range []string{"board", "scale", "scale", "board"} {
			if q == nil || q.Role != role || q.Frame.Tokens[1] != round {
				t.Fatal(round, k, "incorrect destination or round")
			}
			if role == "scale" && !slices.Equal(q.Frame.Tokens, words{requestCheck, round, uint16(k), uint16(1 + plan.Picks[k-1])}) {
				t.Fatal("incorrect purchase", q.Frame.Tokens)
			}
			if k == 3 && !slices.Equal(q.Frame.Tokens, words{sendReversals, round, 1 + mask}) {
				t.Fatal("incorrect mask")
			}
			reject(atlas, start)
			request := skepticismOp("receive", q.Packet)
			if i == 0 && k == 1 {
				reject(sources["board"], request)
			}
			reply := do(sources[role], request)
			reject(sources[role], request)
			response := skepticismOp("receive", reply.Packet)
			ack := do(atlas, response)
			reject(atlas, response)
			if reply.Accepted.ID != q.Frame.ID || ack.Accepted.ID != reply.Frame.ID || reply.Root != ack.Root {
				t.Fatal("divergent streams")
			}
			q = ack.Question
			if k < 3 {
				if ack.Verdict != nil || atlas.round != round-1 {
					t.Fatal("premature decision")
				}
			} else if q != nil || ack.Verdict == nil || *ack.Verdict != want || atlas.memory != memory {
				t.Fatal(round, "unexpected verdict or memory")
			}
		}
	}
	reject(atlas, start)
}

func TestSkepticismLimits(t *testing.T) {
	p := skepticismPeer{checks: [][]words{make([]words, s.Teachers), make([]words, s.Teachers)}}
	reject := func(tape ...words) {
		t.Helper()
		for _, q := range tape {
			if _, err := p.answer(q); err == nil {
				t.Fatal("unexpected disclosure", q)
			}
		}
	}
	reject(nil, words{requestCheck, 1, 2, 1}, words{requestCheck, 2, 1, 1}, words{requestCheck, 1, 1, 0}, words{requestCheck, 1, 1, 9})
	if _, err := p.answer(words{requestCheck, 1, 1, 1}); err != nil {
		t.Fatal(err)
	}
	reject(words{requestCheck, 1, 1, 2}, words{requestCheck, 1, 2, 1}, words{requestCheck, 2, 1, 2})
	if _, err := p.answer(words{requestCheck, 1, 2, 2}); err != nil {
		t.Fatal(err)
	}
	reject(words{requestCheck, 1, 3, 3}, words{requestCheck, 1, 1, 3}, words{requestCheck, 2, 2, 1})
}

func TestSkepticismLessonBoundaries(t *testing.T) {
	body := func(misses int) words {
		l := u.Lesson{Model: u.Model{Program: []uint16{1}}, Misses: misses}
		raw, err := l.Tokens()
		if err != nil {
			t.Fatal(err)
		}
		return slices.Repeat(append(words{uint16(len(raw))}, raw...), s.Teachers)
	}
	batch := body(0)
	if _, err := unpackLessons(batch); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []words{nil, {0}, {65535}, body(-1), batch[:len(batch)-1], append(batch, 1)} {
		if _, err := unpackLessons(bad); err == nil {
			t.Fatal("accepted malformed or withheld lesson")
		}
	}
}
