package main

import (
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/structure"
	"github.com/WillBeebe/cogitamus/lab/structure/sim"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

func structureOp(op string) structureCommand {
	return structureCommand{discoveryCommand: discoveryOp(op)}
}

// The learner and simulated instrument close calibration before the
// planner even exists. Either teaching condition uses the same planner.
func TestStructureHandoff(t *testing.T) {
	for _, mode := range []string{"linear", "search"} {
		t.Run(mode, func(t *testing.T) {
			seed := 105002
			sensor := sim.Instrument(seed, "composite")
			k := inv.Kit{Tare: [4]int{10, 13, 10, 10}, Weight: 5, Claim: 0}
			load := [5]int{10, 13, 10, 16, 5}
			peers := map[string]*structurePeer{}
			spawn := func(name string) {
				peers[name] = &structurePeer{discoveryPeer: discoveryPeer{role: name, core: inquiryIdentity(t)}, linear: name == "learner" && mode == "linear"}
			}
			call := func(name string, c structureCommand, ok bool) *structureReply {
				t.Helper()
				out := new(structureReply)
				err := peers[name].handle(c, out)
				if (err == nil) != ok {
					t.Fatal(name, c.Role, c.Op, ok, err)
				}
				if !ok && (out.Frame != nil || out.Weights != nil || out.Gate != nil) {
					t.Fatal("reply on invalid command")
				}
				return out
			}
			join := func(channel string) {
				t.Helper()
				pair := discoveryChannels[channel]
				c := structureOp("join")
				c.Role, c.Call = channel, "structure-"+channel
				c.Peers = [2]nex.Public{peers[pair[0]].core.public, peers[pair[1]].core.public}
				if call(pair[0], c, true).Root != call(pair[1], c, true).Root {
					t.Fatal("divergent initial roots")
				}
				call(pair[1], c, false)
			}
			transfer := func(channel string, q *verifierPacket) *structureReply {
				t.Helper()
				if q == nil || q.Role != channel {
					t.Fatal("unexpected request", channel)
				}
				pair := discoveryChannels[channel]
				c := structureOp("receive")
				c.Role, c.Packet = channel, q.Packet
				reply := call(pair[1], c, true)
				call(pair[1], c, false)
				c.Packet = reply.Packet
				if channel == "checkpoint" {
					expected, err := peers["learner"].modelState().Tokens()
					if err != nil || !slices.Equal(reply.Frame.Tokens, expected) {
						t.Fatal("unexpected model payload")
					}
					if !slices.Equal(q.Frame.Tokens, words{523}) {
						t.Fatal("planner leaked a preferred model")
					}
					bad := c
					bad.Packet = slices.Clone(c.Packet)
					bad.Packet[len(bad.Packet)/2] ^= 1
					call(pair[0], bad, false)
					if peers["atlas"].fitted {
						t.Fatal("accepted damaged program")
					}
				}
				ack := call(pair[0], c, true)
				if q.Frame.ID != reply.Accepted.ID || reply.Frame.ID != ack.Accepted.ID || reply.Root != ack.Root {
					t.Fatal("stream mismatch")
				}
				call(pair[0], c, false)
				return ack
			}
			start := structureOp("start")
			cal, masses, board := structureOp("load"), structureOp("load"), structureOp("load")
			cal.Seed, cal.N, cal.Sensor, cal.Gate = seed, 256, &sensor.Sensor, &sensor.Gate
			masses.Masses, board.Kit = load[:], &k
			spawn("scale")
			spawn("learner")
			join("calibration")
			invalid := cal
			invalid.Gate = nil
			call("scale", invalid, false)
			invalid = cal
			invalid.N = 32
			call("scale", invalid, false)
			invalid = cal
			invalid.Gate = &s.Gate{Op: "unsupported"}
			call("scale", invalid, false)
			call("scale", cal, true)
			call("scale", masses, false)
			call("learner", cal, false)
			call("learner", masses, false)
			transfer("calibration", &call("learner", start, true).verifierPacket)
			call("learner", start, false)
			want := peers["learner"].modelState()
			if mode == "linear" && want.Gate.Op != "none" || mode == "search" && want.Gate != sensor.Gate {
				t.Fatal("wrong structure", want)
			}
			spawn("atlas")
			spawn("board")
			for _, channel := range []string{"checkpoint", "board", "scale"} {
				join(channel)
			}
			for _, c := range []structureCommand{cal, masses, board} {
				call("atlas", c, false)
			}
			bad := start
			bad.Gate = &sensor.Gate
			call("atlas", bad, false)
			ack := transfer("checkpoint", &call("atlas", start, true).verifierPacket)
			atlas := peers["atlas"]
			if !atlas.fitted || atlas.modelState() != want || atlas.kit != (inv.Kit{}) || atlas.bench.Seed != 0 || atlas.n != 0 {
				t.Fatal("planner should have only the model")
			}
			call("board", board, true)
			call("scale", masses, true)
			for _, channel := range []string{"board", "scale", "scale", "board"} {
				if ack.Gate != nil || ack.Weights != nil || ack.Verdict != nil {
					t.Fatal("premature output")
				}
				ack = transfer(channel, ack.Question)
				if atlas.modelState() != want {
					t.Fatal("held-out readings changed the model")
				}
			}
			if ack.Question != nil || *ack.Gate != want.Gate || *ack.Weights != want.Weights || *ack.Tree != d.Design(k, want) || peers["scale"].used != 2 {
				t.Fatal("bad decision")
			}
			if mode == "search" && ack.Verdict.Pick != 3 || mode == "linear" && ack.Verdict.Pick != 0 {
				t.Fatal("unexpected choice", ack.Verdict.Pick)
			}
			call("atlas", start, false)
			if _, err := peers["scale"].answer("scale", placement(3, inv.Action{1, -1, 0, 0, 0})); err == nil {
				t.Fatal("third test")
			}
		})
	}
}

func TestStructureRejectsOldCheckpoint(t *testing.T) {
	p := structurePeer{discoveryPeer: discoveryPeer{role: "atlas"}}
	old, _ := d.Model{}.Tokens()
	for _, wire := range []words{nil, append(words{showModel}, old...), append(words{s.Opcode, 1, 9, 5}, old...)} {
		p.pending = new(verifierPacket)
		p.pending.Frame = &stream.Frame{Tokens: words{askProgram}}
		if err := p.advance(wire, new(discoveryReply)); err == nil || p.fitted {
			t.Fatal("accepted malformed expression")
		}
	}
	for channel := range discoveryChannels {
		if structureBundle(channel) == discoveryBundle(channel) {
			t.Fatal("old channel reused")
		}
	}
}
