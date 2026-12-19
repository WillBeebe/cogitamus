package main

import (
	"reflect"
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
	s "github.com/WillBeebe/cogitamus/lab/structure"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

func recursiveOp(op string) recursiveCommand {
	return recursiveCommand{discoveryCommand: discoveryOp(op)}
}

// The learner and simulated instrument close calibration before the
// planner even exists. Either teaching condition uses the same planner.
func TestRecursiveHandoff(t *testing.T) {
	for _, mode := range []string{"frozen", "adaptive"} {
		t.Run(mode, func(t *testing.T) {
			seed := 106001
			sensor := sim.Instrument(seed, "triple")
			k := inv.Kit{Tare: [4]int{10, 13, 10, 10}, Weight: 5, Claim: 0}
			load := [5]int{10, 13, 10, 16, 5}
			peers := map[string]*recursivePeer{}
			spawn := func(name string) {
				peers[name] = &recursivePeer{discoveryPeer: discoveryPeer{role: name, core: inquiryIdentity(t)}}
				if name == "learner" {
					peers[name].mode = mode
				}
			}
			call := func(name string, c recursiveCommand, ok bool) *recursiveReply {
				t.Helper()
				out := new(recursiveReply)
				err := peers[name].handle(c, out)
				if (err == nil) != ok {
					t.Fatal(name, c.Role, c.Op, ok, err)
				}
				if !ok && (out.Frame != nil || out.Weights != nil || out.Program != nil || out.Stages != nil || out.Unresolved != nil) {
					t.Fatal("reply on invalid command")
				}
				return out
			}
			join := func(channel string) {
				t.Helper()
				pair := discoveryChannels[channel]
				c := recursiveOp("join")
				c.Role, c.Call = channel, "recursive-"+channel
				c.Peers = [2]nex.Public{peers[pair[0]].core.public, peers[pair[1]].core.public}
				if call(pair[0], c, true).Root != call(pair[1], c, true).Root {
					t.Fatal("divergent initial roots")
				}
				call(pair[1], c, false)
			}
			transfer := func(channel string, q *verifierPacket) *recursiveReply {
				t.Helper()
				if q == nil || q.Role != channel {
					t.Fatal("unexpected request", channel)
				}
				pair := discoveryChannels[channel]
				c := recursiveOp("receive")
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
			start := recursiveOp("start")
			cal, masses, board := recursiveOp("load"), recursiveOp("load"), recursiveOp("load")
			cal.Seed, cal.N, cal.Sensor, cal.Switch = seed, 256, &sensor.Sensor, sensor.Switch
			masses.Masses, board.Kit = load[:], &k
			spawn("scale")
			spawn("learner")
			join("calibration")
			invalid := cal
			invalid.Switch = nil
			call("scale", invalid, false)
			invalid = cal
			invalid.N = 32
			call("scale", invalid, false)
			invalid = cal
			invalid.Switch = []uint16{2, 1, 13, 4}
			call("scale", invalid, false)
			call("scale", cal, true)
			call("scale", masses, false)
			call("learner", cal, false)
			call("learner", masses, false)
			report := transfer("calibration", &call("learner", start, true).verifierPacket)
			call("learner", start, false)
			want := peers["learner"].modelState()
			if len(report.Stages) == 0 || report.Unresolved == nil || report.Program != nil || report.Weights != nil {
				t.Fatal("missing or invalid local monitor report")
			}
			if mode == "frozen" && len(report.Stages) != 1 || mode == "adaptive" && len(report.Stages) <= 1 {
				t.Fatal("unexpected growth", report.Stages)
			}
			if !reflect.DeepEqual(report.Stages, peers["learner"].stages) {
				t.Fatal("diagnostics changed")
			}
			spawn("atlas")
			spawn("board")
			for _, channel := range []string{"checkpoint", "board", "scale"} {
				join(channel)
			}
			for _, c := range []recursiveCommand{cal, masses, board} {
				call("atlas", c, false)
			}
			bad := start
			bad.Switch = sensor.Switch
			call("atlas", bad, false)
			ack := transfer("checkpoint", &call("atlas", start, true).verifierPacket)
			atlas := peers["atlas"]
			if !atlas.fitted || !reflect.DeepEqual(atlas.modelState(), want) {
				t.Fatal("receiver did not learn the same model")
			}
			if atlas.kit != (inv.Kit{}) || atlas.bench.Seed != 0 || atlas.n != 0 || atlas.sensorSwitch != nil {
				t.Fatal("receiver has premature access to the test or the instrument")
			}
			if atlas.stages != nil || ack.Stages != nil || ack.Unresolved != nil {
				t.Fatal("learner diagnostics leaked to the receiver")
			}
			call("board", board, true)
			call("scale", masses, true)
			for _, channel := range []string{"board", "scale", "scale", "board"} {
				if ack.Program != nil || ack.Weights != nil || ack.Verdict != nil {
					t.Fatal("premature output")
				}
				ack = transfer(channel, ack.Question)
				if !reflect.DeepEqual(atlas.modelState(), want) {
					t.Fatal("held-out readings changed the model")
				}
			}
			if ack.Question != nil || !slices.Equal(ack.Program, want.Program) || *ack.Weights != want.Weights || *ack.Tree != d.Design(k, want) || peers["scale"].used != 2 {
				t.Fatal("bad decision")
			}
			if ack.Unresolved != nil || ack.Stages != nil || *ack.Verdict != d.Evaluate(k, want, *ack.Tree, *ack.Bits) {
				t.Fatal("wrong decision or leaked diagnostics")
			}
			call("atlas", start, false)
			if _, err := peers["scale"].answer("scale", placement(3, inv.Action{1, -1, 0, 0, 0})); err == nil {
				t.Fatal("third test")
			}
		})
	}
}

func TestRecursiveRejectsOldCheckpoint(t *testing.T) {
	p := recursivePeer{discoveryPeer: discoveryPeer{role: "atlas"}}
	old, _ := d.Model{}.Tokens()
	for _, wire := range []words{
		nil,
		append(words{showModel}, old...),
		append(words{s.Opcode, 1, 1, 5}, old...),
		append(words{s.Opcode, 2, 9, 5}, old...),
	} {
		p.pending = new(verifierPacket)
		p.pending.Frame = &stream.Frame{Tokens: words{askProgram}}
		if err := p.advance(wire, new(discoveryReply)); err == nil || p.fitted {
			t.Fatal("accepted malformed expression")
		}
	}
	for channel := range discoveryChannels {
		if recursiveBundle(channel) == discoveryBundle(channel) || recursiveBundle(channel) == structureBundle(channel) {
			t.Fatal("old channel reused")
		}
	}
}
