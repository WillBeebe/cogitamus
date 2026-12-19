package main

import (
	"slices"
	"testing"

	v "github.com/WillBeebe/cogitamus/lab/verification"
	"github.com/WillBeebe/nexum/v3/nex"
)

func verifierOp(op string, packet []byte) verifierCommand {
	return verifierCommand{collectiveCommand: collectiveCommand{Op: op, Packet: packet}}
}

func TestVerifierSignedRun(t *testing.T) {
	t.Run("atlas", func(t *testing.T) { verifierSignedRun(t, "atlas", "audit", 6) })
	t.Run("guarded", func(t *testing.T) { verifierSignedRun(t, "guarded", "guarded", 7) })
}

func verifierSignedRun(t *testing.T, role, mode string, firstThirdOnly int) {
	do := func(p *verifierPeer, c verifierCommand) *verifierReply {
		t.Helper()
		out := new(verifierReply)
		if err := p.handle(c, out); err != nil {
			t.Fatal(p.role, c.Op, err)
		}
		return out
	}
	reject := func(p *verifierPeer, c verifierCommand) {
		t.Helper()
		var out verifierReply
		if p.handle(c, &out) == nil || out.Frame != nil || out.Question != nil || out.Verdict != nil {
			t.Fatal(p.role, "unexpected response to", c.Op)
		}
	}
	atlas := newVerifierPeer(inquiryIdentity(t), role)
	sources := map[string]*verifierPeer{}
	start := verifierOp("start", nil)
	reject(atlas, start)
	var batch v.Batch
	for i := range batch {
		batch[i] = v.Station{Family: i % v.Families, Load: i + 1}
	}
	for _, role := range []string{"board", "primary", "third"} {
		p := newVerifierPeer(inquiryIdentity(t), role)
		sources[role] = p
		c := verifierOp("join", nil)
		c.Role, c.Call = role, "test-"+role
		c.Peers = [2]nex.Public{atlas.core.public, p.core.public}
		if do(atlas, c).Root != do(p, c).Root {
			t.Fatal("joining roots differ")
		}
		reject(atlas, c)
		if role == "primary" {
			c.Role = "third"
			reject(atlas, c) // one identity cannot own both roles
			reject(p, c)
		}
		load := verifierOp("load", nil)
		for range maxShifts {
			if role == "board" {
				load.Batches = append(load.Batches, slices.Clone(batch[:]))
			} else {
				bits := make([]int, v.Stations)
				if role == "third" {
					for i := range bits {
						bits[i] = 1
					}
				}
				load.Answers = append(load.Answers, bits)
			}
		}
		reject(atlas, load)
		bad := load
		bad.Batches, bad.Answers = [][]v.Station{batch[:]}, [][]int{{0}}
		reject(p, bad)
		do(p, load)
		reject(p, load)
		if role != "board" {
			for _, row := range load.Answers {
				for i := range row {
					row[i] ^= 1 // mutating the caller's copy cannot change a reply
				}
			}
		}
	}
	// Primary matches every default. The third source always dissents.
	// After three shifts Atlas buys two pairs before switching under the
	// original rule. The guarded rule needs a third conflict to switch.
	var past [][2]v.Check
	for shift := 1; shift <= maxShifts; shift++ {
		path := [4]string{"board", "primary", "primary", "board"}
		var bits [2]int
		if shift >= 4 {
			path[2], bits[1] = "third", 1
		}
		if shift >= firstThirdOnly {
			path[1], bits[0] = "third", 1
		}
		expected, err := v.Resolve(past, batch, mode, bits)
		if err != nil {
			t.Fatal(err)
		}
		var mask uint16
		for i, alt := range expected.Alternate {
			if alt {
				mask |= 1 << i
			}
		}
		q := &do(atlas, start).verifierPacket
		for i, role := range path {
			if q == nil || q.Role != role || q.Frame.Tokens[1] != uint16(shift) {
				t.Fatal(shift, i, "wrong destination or shift")
			}
			if i == 1 || i == 2 {
				want := words{fetchBit, uint16(shift), uint16(i), uint16(expected.Orders[i-1].Station + 1)}
				if !slices.Equal(q.Frame.Tokens, want) {
					t.Fatal("incorrect purchase", q.Frame.Tokens, want)
				}
			}
			if i == 3 && !slices.Equal(q.Frame.Tokens, words{setMask, uint16(shift), mask + 1}) {
				t.Fatal("incorrect settings")
			}
			reject(atlas, start)
			request := verifierOp("receive", q.Packet)
			if shift == 4 && i == 1 {
				reject(sources["third"], request)
			}
			reply := do(sources[role], request)
			reject(sources[role], request)
			response := verifierOp("receive", reply.Packet)
			ack := do(atlas, response)
			reject(atlas, response)
			if reply.Accepted.ID != q.Frame.ID || ack.Accepted.ID != reply.Frame.ID || reply.Root != ack.Root {
				t.Fatal("divergent streams")
			}
			q = ack.Question
			if i < 3 {
				if ack.Verdict != nil || len(atlas.past) != shift-1 {
					t.Fatal("archived before confirmation")
				}
			} else if q != nil || ack.Verdict == nil || *ack.Verdict != expected {
				t.Fatal(shift, "unexpected verdict")
			}
		}
		past = append(past, expected.Paid)
	}
	reject(atlas, start)
	if !slices.Equal(past, atlas.past) {
		t.Fatal("archive differs from paid receipts")
	}
}

func TestVerifierReferenceLimits(t *testing.T) {
	p := &verifierPeer{answers: [][]int{{0, 1, 1}, {1, 0, 1}}}
	if _, err := p.answer(words{fetchBit, 1, 1, 1}); err != nil {
		t.Fatal(err)
	}
	for _, req := range []words{
		nil, {fetchBoard, 1}, {fetchBit, 0, 2, 2}, {fetchBit, 65, 2, 2},
		{fetchBit, 1, 1, 2}, {fetchBit, 1, 2, 1}, {fetchBit, 1, 2, 0}, {fetchBit, 1, 2, 9},
	} {
		if _, err := p.answer(req); err == nil {
			t.Fatal("invalid request disclosed a reading", req)
		}
	}
	if _, err := p.answer(words{fetchBit, 1, 2, 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.answer(words{fetchBit, 1, 3, 3}); err == nil {
		t.Fatal("third slot accepted")
	}
	if _, err := p.answer(words{fetchBit, 2, 2, 1}); err != nil {
		t.Fatal(err)
	}
	for _, req := range []words{{fetchBit, 1, 1, 2}, {fetchBit, 2, 1, 2}} {
		if _, err := p.answer(req); err == nil {
			t.Fatal("reopened old slot", req)
		}
	}
}
