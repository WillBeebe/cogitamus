package main

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/WillBeebe/nexum/v3/nex"
)

func powerFixture(t *testing.T, policy string) (*instrument, *interventionInput) {
	t.Helper()
	s := &instrument{collectivePeer: inquiryIdentity(t), model: experiment{policy: policy}}
	if err := json.Unmarshal(sharedModel, &s.model); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("intervention-observations.json")
	if err != nil {
		t.Fatal(err)
	}
	var banks []interventionInput
	if err := json.Unmarshal(raw, &banks); err != nil {
		t.Fatal(err)
	}
	return s, &banks[0]
}

func TestIncompleteInterventions(t *testing.T) {
	for name, change := range map[string]func(*interventionInput){
		"missing control":         func(x *interventionInput) { x.Tapes = x.Tapes[:4] },
		"duplicate origin":        func(x *interventionInput) { x.Tapes[4][2] ^= 1 },
		"missing panel":           func(x *interventionInput) { x.Confirmations = x.Confirmations[:4] },
		"missing target":          func(x *interventionInput) { x.Screen = x.Screen[:23] },
		"missing view":            func(x *interventionInput) { x.Confirmations[1][5] = x.Confirmations[1][5][:3] },
		"extra column":            func(x *interventionInput) { x.Screen[0][5] = append(x.Screen[0][5], 0) },
		"invalid bit":             func(x *interventionInput) { x.Repeats[0][3][2] = 2 },
		"mismatched screen":       func(x *interventionInput) { x.Repeats[1][1][7] ^= 1 },
		"mismatched confirmation": func(x *interventionInput) { x.Confirmations[4][63][1][0] ^= 1 },
	} {
		t.Run(name, func(t *testing.T) {
			s, x := powerFixture(t, "experiment")
			change(x)
			if s.preload(x) == nil || s.bank != nil || s.tape != nil {
				t.Fatal("loaded inconsistent observations")
			}
		})
	}
}

func TestInterventionSequence(t *testing.T) {
	if sensorBundle("experiment") == sensorBundle("passive") {
		t.Fatal("policy absent from protocol")
	}
	for _, policy := range []string{"experiment", "passive"} {
		t.Run(policy, func(t *testing.T) {
			s, x := powerFixture(t, policy)
			a := inquiryIdentity(t)
			join := inquiryCmd("join", nil)
			join.Call, join.Peers = "controls", [2]nex.Public{a.public, s.public}
			if err := s.preload(x); err != nil {
				t.Fatal(err)
			}
			if s.preload(x) == nil {
				t.Fatal("reloaded observations")
			}
			// Mutating caller-owned buffers must not alter the later selection.
			x.Tapes[3][1] = 0
			x.Tapes[0][1] = 1
			if err := s.handle(join, &investigationReply{}); err != nil {
				t.Fatal(err)
			}
			if err := a.joinBundle(join.collectiveCommand, sensorBundle(policy)); err != nil {
				t.Fatal(err)
			}
			send := func(tokens words, accept bool) words {
				t.Helper()
				var req collectiveReply
				if err := a.sign("say", tokens, "", &req); err != nil {
					t.Fatal(err)
				}
				var out investigationReply
				err := s.handle(inquiryCmd("receive", req.Packet), &out)
				if !accept {
					if err == nil || len(out.Packet) > 0 {
						t.Fatalf("accepted %v out of sequence", tokens)
					}
					return nil
				}
				if err != nil {
					t.Fatal(err)
				}
				f, err := a.stream.Open(a.remote, out.Packet)
				if err != nil || f.ReplyTo != req.Frame.ID {
					t.Fatal("wrong receipt", err)
				}
				return f.Tokens
			}
			var plan interventionPlan
			next := func(req words) words {
				t.Helper()
				reply := send(req, true)
				q, err := plan.next(policy, req, reply)
				if err != nil {
					t.Fatal(err)
				}
				return q
			}
			send(s.model.question(1), false)
			send(words{askConfirm, 3}, false)
			confirm := next(sweepRequest(policy))
			k, disallowed, seal := uint16(3), uint16(0), uint16(3)
			if policy == "passive" {
				k, disallowed, seal = 0, 3, 2
			}
			if !slices.Equal(confirm, words{askConfirm, k}) {
				t.Fatal("wrong confirmation", confirm)
			}
			send(sweepRequest(policy), false)
			send(words{askConfirm, 5}, false)
			send(words{askConfirm, disallowed}, false)
			apply := next(confirm)
			if !slices.Equal(apply, words{applyControl, k}) {
				t.Fatal("wrong setting", apply)
			}
			send(confirm, false)
			send(words{applyControl, 2}, false)
			send(s.model.question(1), false)
			if next(apply) != nil {
				t.Fatal("expected decision")
			}
			send(apply, false)
			answer := send(s.model.question(1), true)
			if !slices.Equal(answer, words{reportFeature, 2, 2, seal}) {
				t.Fatal("changed tape", answer)
			}
		})
	}
}

func TestInterventionReplies(t *testing.T) {
	s, x := powerFixture(t, "experiment")
	if err := s.preload(x); err != nil {
		t.Fatal(err)
	}
	var p interventionPlan
	reject := func(req, reply words) {
		t.Helper()
		if _, err := p.next("experiment", req, reply); err == nil {
			t.Fatal("accepted mismatched reply")
		}
	}
	sweep := sweepRequest("experiment")
	screen := append(words{giveSweep}, s.bank.screen...)
	reject(sweep, screen[:len(screen)-1])
	reject(sweepRequest("passive"), screen)
	check, err := p.next("experiment", sweep, screen)
	if err != nil || p.Scores != [4]int{0, 0, 7, 0} {
		t.Fatal(p, err)
	}
	panel := append(words{giveConfirm, 3}, s.bank.confirmations[3]...)
	reject(words{askConfirm, 2}, panel)
	reject(check, panel[:len(panel)-1])
	for _, v := range []uint16{0, 257} {
		screen[1], panel[2] = v, v
		reject(sweep, screen)
		reject(check, panel)
	}
	reject(words{applyControl, 0}, words{appliedControl, 3})
}
