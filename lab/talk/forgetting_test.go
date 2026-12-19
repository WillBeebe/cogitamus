package main

import (
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	f "github.com/WillBeebe/cogitamus/lab/forgetting"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	"github.com/WillBeebe/nexum/v3/nex"
)

func TestForgettingScaleEnforcesRotation(t *testing.T) {
	for _, role := range []string{"board", "scale"} {
		if auditBundle(role, true) == skepticismBundle(role) {
			t.Fatal("forgetting reused the earlier study's stream")
		}
	}
	p := skepticismPeer{forgetting: true, checks: make([][]words, s.Rounds)}
	for i := range p.checks {
		p.checks[i] = make([]words, s.Teachers)
		round := uint16(i + 1)
		for slot := uint16(1); slot <= 2; slot++ {
			teacher := uint16(2*i%8) + slot
			if _, err := p.answer(words{requestCheck, round, slot, teacher%8 + 1}); err == nil {
				t.Fatal("accepted another teacher", round, slot)
			}
			if _, err := p.answer(words{requestCheck, round, slot, teacher}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := p.answer(words{requestCheck, 65, 1, 1}); err == nil {
		t.Fatal("extra round accepted")
	}
}

func TestForgettingSigned(t *testing.T) {
	for _, mode := range []string{"adaptive", "full", "four"} {
		t.Run(mode, func(t *testing.T) {
			call := func(p *skepticismPeer, c skepticismCommand) *skepticismReply {
				t.Helper()
				out := new(skepticismReply)
				if err := p.handle(c, out); err != nil {
					t.Fatal(p.role, c.Op, err)
				}
				return out
			}
			var lessons [s.Teachers]u.Lesson
			var rows [s.Rounds][s.Teachers]d.Sample
			for j := range lessons {
				lessons[j] = u.Lesson{Model: u.Model{Program: []uint16{1}}, Misses: j}
				for i := range rows {
					bit := j % 2
					if j == 0 && i >= 32 {
						bit = 1
					}
					rows[i][j] = d.Sample{Mass: [5]int{10, 11, 12, 13, 1}, Action: [5]int{1, -1}, Bit: bit}
				}
			}
			atlas := &skepticismPeer{core: inquiryIdentity(t), role: mode, forgetting: true}
			sources := map[string]*skepticismPeer{}
			for _, role := range []string{"board", "scale"} {
				p := &skepticismPeer{core: inquiryIdentity(t), role: role, forgetting: true}
				sources[role] = p
				c := skepticismOp("join", nil)
				c.Role, c.Call = role, "memory-"+role
				c.Peers = [2]nex.Public{atlas.core.public, p.core.public}
				if call(atlas, c).Root != call(p, c).Root {
					t.Fatal("inconsistent initial state")
				}
				load := skepticismOp("load", nil)
				for i := range rows {
					if role == "board" {
						load.Lessons = append(load.Lessons, lessons[:])
					} else {
						load.Checks = append(load.Checks, rows[i][:])
					}
				}
				call(p, load)
			}

			var memory f.Memory
			for i := range rows {
				j := 2 * i % 8
				want, err := memory.Finish(mode, memory.Plan(i, lessons), lessons, [2]d.Sample{rows[i][j], rows[i][j+1]})
				if err != nil {
					t.Fatal(err)
				}
				q := &call(atlas, skepticismOp("start", nil)).verifierPacket
				round := uint16(i + 1)
				var mask uint16
				for k, flip := range want.Reverse {
					if flip {
						mask |= 1 << k
					}
				}
				for k, role := range []string{"board", "scale", "scale", "board"} {
					if q == nil || q.Role != role {
						t.Fatal("incorrect route", i, k)
					}
					if role == "scale" && !slices.Equal(q.Frame.Tokens, words{requestCheck, round, uint16(k), uint16(j + k)}) {
						t.Fatal("wrong teachers", i)
					}
					if k == 3 && !slices.Equal(q.Frame.Tokens, words{sendReversals, round, mask + 1}) {
						t.Fatal("wrong mask", i)
					}
					resp := call(sources[role], skepticismOp("receive", q.Packet))
					ack := call(atlas, skepticismOp("receive", resp.Packet))
					if ack.Root != resp.Root || ack.Verdict != nil {
						t.Fatal("mismatched exchange")
					}
					q = ack.Question
					if k == 3 {
						if q != nil || ack.Memory == nil || *ack.Memory != want {
							t.Fatal("memory mismatch", i)
						}
					} else if ack.Memory != nil {
						t.Fatal("early verdict")
					}
				}
			}
		})
	}
}
