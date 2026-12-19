package main

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	v "github.com/WillBeebe/cogitamus/lab/verification"
	"github.com/WillBeebe/nexum/v3/nex"
)

func verificationFixture(t *testing.T, budget int) (investigationCommand, investigationCommand) {
	t.Helper()
	raw, err := os.ReadFile("verification-observations.json")
	if err != nil {
		t.Fatal(err)
	}
	var x struct {
		Sensor     boardInput
		Histories  [][]v.Receipt
		References [][]int
	}
	if err = json.Unmarshal(raw, &x); err != nil {
		t.Fatal(err)
	}
	a, b := inquiryCmd("load", nil), inquiryCmd("load", nil)
	a.Board = &x.Sensor
	b.Reference = &referenceInput{Budget: &budget, History: x.Histories[0], Answers: x.References[0]}
	return a, b
}

func verificationSourceForTest(t *testing.T, policy string) *instrument {
	t.Helper()
	s := &instrument{collectivePeer: inquiryIdentity(t), model: experiment{policy: policy}}
	if err := json.Unmarshal(sharedModel, &s.model); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestVerificationInputs(t *testing.T) {
	invalid := func(policy string, cmd investigationCommand) {
		t.Helper()
		s := verificationSourceForTest(t, policy)
		if s.handle(cmd, &investigationReply{}) == nil || s.source != nil || s.tape != nil {
			t.Fatal("accepted invalid load", policy)
		}
	}
	board, ref := verificationFixture(t, checkCap)
	invalid("experiment", board)
	invalid("verify", ref)
	invalid("reference", board)
	board.Reference = ref.Reference
	invalid("verify", board)
	invalid("reference", board)
	for _, change := range []func(*boardInput){
		func(b *boardInput) { b.Views[0][3] = b.Views[0][0] }, // no replication
		func(b *boardInput) { b.Views[0][1] = b.Views[0][2] }, // unstable defaults
		func(b *boardInput) { b.Views[0][2], b.Views[0][3] = b.Views[0][0], b.Views[0][1] },
		func(b *boardInput) { b.Views[0][1] = []int{1, 0, 1, 0, 1, 0, 1, 0} },
		func(b *boardInput) { b.Views[0] = b.Views[0][:3] },
		func(b *boardInput) { b.Families[0] = v.Families },
		func(b *boardInput) { b.Loads[0] = 0 },
		func(b *boardInput) { b.Tapes[1][2] ^= 1 },
	} {
		a, _ := verificationFixture(t, checkCap)
		change(a.Board)
		invalid("verify", a)
	}
	for _, change := range []func(*referenceInput){
		func(r *referenceInput) { r.Budget = nil },
		func(r *referenceInput) { *r.Budget = checkCap + 1 },
		func(r *referenceInput) { r.History = r.History[1:] },
		func(r *referenceInput) { r.History[0].Default = 2 },
		func(r *referenceInput) { r.Answers[0] = -1 },
	} {
		_, b := verificationFixture(t, checkCap)
		change(b.Reference)
		invalid("reference", b)
	}
}

// An independent requester ignores the policy and asks for extra checks.
func TestReferenceEnforcesBudget(t *testing.T) {
	for _, budget := range []int{0, checkCap} {
		_, load := verificationFixture(t, budget)
		s, a := verificationSourceForTest(t, "reference"), inquiryIdentity(t)
		join := inquiryCmd("join", nil)
		join.Call, join.Peers = "checks", [2]nex.Public{a.public, s.public}
		for _, c := range []investigationCommand{load, join} {
			if err := s.handle(c, &investigationReply{}); err != nil {
				t.Fatal(err)
			}
		}
		if err := a.joinBundle(join.collectiveCommand, sensorBundle("reference")); err != nil {
			t.Fatal(err)
		}
		exchange := func(req words, accept bool) words {
			t.Helper()
			var sent collectiveReply
			if err := a.sign("say", req, "", &sent); err != nil {
				t.Fatal(err)
			}
			var out investigationReply
			err := s.handle(inquiryCmd("receive", sent.Packet), &out)
			if !accept {
				if err == nil || len(out.Packet) != 0 {
					t.Fatal("unauthorized disclosure", req)
				}
				return nil
			}
			if err != nil {
				t.Fatal(err)
			}
			f, err := a.stream.Open(a.remote, out.Packet)
			if err != nil || f.ReplyTo != sent.Frame.ID {
				t.Fatal("wrong receipt", err)
			}
			return f.Tokens
		}
		*load.Reference.Budget = 1
		load.Reference.Answers[3] ^= 1
		exchange(words{buyCheck, 4}, false)
		h := exchange(words{askHistory}, true)
		if len(h) != receiptCount+2 || h[0] != showHistory || int(h[1]) != budget+1 {
			t.Fatal("changed allowance")
		}
		exchange(words{askHistory}, false)
		exchange(words{buyCheck, 9}, false)
		if budget > 0 {
			if !slices.Equal(exchange(words{buyCheck, 4}, true), words{showCheck, 4, 2}) {
				t.Fatal("wrong station or mutated answer")
			}
			exchange(words{buyCheck, 4}, false)
			if !slices.Equal(exchange(words{buyCheck, 2}, true), words{showCheck, 2, 2}) {
				t.Fatal("wrong second receipt")
			}
		}
		if s.handle(load, &investigationReply{}) == nil {
			t.Fatal("reloaded allowance")
		}
		exchange(words{buyCheck, 1}, false)
	}
}

func TestSignedVerification(t *testing.T) {
	for budget := 0; budget <= checkCap; budget++ {
		a, b := verificationFixture(t, budget)
		board, ref := verificationSourceForTest(t, "verify"), verificationSourceForTest(t, "reference")
		p := investigator{revisionPeer: *scenePeer(t, 1), model: board.model}
		p.core = inquiryIdentity(t)
		call := func(op string, x, y nex.Public, index int) investigationCommand {
			c := inquiryCmd(op, nil)
			c.Call, c.Index, c.Peers = op, index, [2]nex.Public{x, y}
			return c
		}
		up, down := inquiryIdentity(t), inquiryIdentity(t)
		var out investigationReply
		for _, c := range []investigationCommand{call("join", up.public, p.core.public, 0), call("join", p.core.public, down.public, 2)} {
			if err := p.handle(c, &out); err != nil {
				t.Fatal(err)
			}
		}
		mustReject := func(c investigationCommand) {
			t.Helper()
			if p.handle(c, &investigationReply{}) == nil {
				t.Fatal("accepted unauthorized source", c.Op)
			}
		}
		mustReject(call("reference", p.core.public, down.public, 3))
		mustReject(call("connect", p.core.public, board.public, 3))
		connect := func(s *instrument, load investigationCommand, op string) {
			t.Helper()
			c := call(op, p.core.public, s.public, 3)
			if err := s.handle(load, &investigationReply{}); err != nil {
				t.Fatal(err)
			}
			if err := p.handle(c, &out); err != nil {
				t.Fatal(err)
			}
			c.Op = "join"
			if err := s.handle(c, &investigationReply{}); err != nil {
				t.Fatal(err)
			}
		}
		connect(ref, b, "reference")
		mustReject(call("connect", p.core.public, ref.public, 3))
		connect(board, a, "connect")
		// Both tapes and the load must be locked before Atlas asks for them.
		a.Board.Tapes[1][1] = 0
		a.Board.Tapes[0][1] = 1
		a.Board.Loads[3] = 1
		b.Op = "calibrate"
		mustReject(b)
		for out.Question != nil {
			req := out.Question
			source := board
			if req.Frame.Tokens[0] == askHistory || req.Frame.Tokens[0] == buyCheck {
				source = ref
			}
			var reply investigationReply
			if err := source.handle(inquiryCmd("receive", req.Packet), &reply); err != nil {
				t.Fatal(err)
			}
			out = investigationReply{}
			if err := p.handle(inquiryCmd("calibrate", reply.Packet), &out); err != nil {
				t.Fatal(err)
			}
		}
		d := out.Verification
		if d == nil || d.Budget != budget || !slices.Equal(d.Order, []int{3, 1}[:budget]) || d.Batch[3].Load != 8 {
			t.Fatal("unexpected schedule", d)
		}
		for i, r := range d.Reference {
			want := -1
			if slices.Contains(d.Order, i) {
				want = b.Reference.Answers[i]
			}
			if r != want {
				t.Fatal("unrequested disclosure", i, r)
			}
		}
		if d.Alternate[3] != (budget > 0) || (board.tape[1] == 1) != d.Alternate[3] {
			t.Fatal("wrong case tape or late mutation")
		}
	}
}
