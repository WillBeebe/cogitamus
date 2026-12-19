package main

import (
	"reflect"
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

// Replay the same private instrument twice. The second planner can ask
// for a new batch without asking the teacher for its calibration data.
func TestUncertaintyHandoff(t *testing.T) {
	var masked []uint16
	for _, mode := range []string{"masked", "report"} {
		t.Run(mode, func(t *testing.T) {
			seed := 113002
			sensor := sim.Instrument(seed, "five")
			k := inv.Kit{Tare: [4]int{12, 18, 18, 14}, Weight: 3, Claim: 1}
			load := [5]int{18, 18, 18, 14, 3}
			peers := map[string]*uncertaintyPeer{}
			spawn := func(name string) {
				peers[name] = &uncertaintyPeer{recursivePeer: recursivePeer{discoveryPeer: discoveryPeer{role: name, core: inquiryIdentity(t)}}}
				if name == "learner" {
					peers[name].mode = mode
				}
			}
			call := func(name string, c recursiveCommand, ok bool) *uncertaintyReply {
				t.Helper()
				out := new(uncertaintyReply)
				err := peers[name].handle(c, out)
				if (err == nil) != ok {
					t.Fatal(name, c.Role, c.Op, ok, err)
				}
				if !ok && (out.Frame != nil || out.Weights != nil || out.Program != nil || out.Lesson != nil || out.Review != nil) {
					t.Fatal("reply on invalid command")
				}
				return out
			}
			join := func(channel string) {
				t.Helper()
				pair := discoveryChannels[channel]
				c := recursiveOp("join")
				c.Role, c.Call = channel, "uncertainty-"+channel
				c.Peers = [2]nex.Public{peers[pair[0]].core.public, peers[pair[1]].core.public}
				if call(pair[0], c, true).Root != call(pair[1], c, true).Root {
					t.Fatal("divergent initial roots")
				}
				call(pair[1], c, false)
			}
			transfer := func(channel string, q *verifierPacket) *uncertaintyReply {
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
					expected, err := peers["learner"].lesson.Tokens()
					if err != nil || !slices.Equal(reply.Frame.Tokens, expected) {
						t.Fatal("unexpected model payload")
					}
					if !slices.Equal(q.Frame.Tokens, words{525}) {
						t.Fatal("planner leaked a preferred model")
					}
					if mode == "masked" {
						masked = slices.Clone(expected)
					} else if expected[2] != 31 || masked[2] != 1 || !slices.Equal(expected[3:], masked[3:]) {
						t.Fatal("teacher changed more than the warning")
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
			teacher := peers["learner"].lesson
			if report.Lesson != nil || report.Review != nil || report.Program != nil || report.Weights != nil {
				t.Fatal("teacher leaked private diagnostics")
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
			if !reflect.DeepEqual(atlas.lesson, teacher) {
				t.Fatal("receiver did not learn the same model")
			}
			if !peers["learner"].done {
				t.Fatal("teacher connection remains open")
			}
			if mode == "report" {
				if atlas.fitted || ack.Question.Role != "scale" || !slices.Equal(ack.Question.Frame.Tokens, words{askStandards}) || ack.Lesson != nil || ack.Review != nil {
					t.Fatal("did not request fresh standards")
				}
				if _, err := peers["scale"].answer("scale", placement(1, inv.Action{1, -1, 0, 0, 0})); err == nil {
					t.Fatal("measured unknown load before arming")
				}
				ack = transfer("scale", ack.Question)
				if !peers["scale"].issued || peers["scale"].used != 0 || peers["scale"].armed {
					t.Fatal("standards affected unknown measurements")
				}
				if _, err := peers["scale"].answer("scale", words{askStandards}); err == nil {
					t.Fatal("second review")
				}
				if ack.Review == nil || !ack.Review.Accepted || ack.Review.Before != 16 || ack.Review.After != 5 {
					t.Fatal(ack.Review)
				}
				b := sim.Bench{Sensor: sensor, Seed: seed + u.Offset}
				expected := u.Repair(teacher, b.Calibration(u.Standards))
				if !reflect.DeepEqual(expected, *ack.Review) {
					t.Fatal("wrong independent calibration")
				}
			} else if peers["scale"].issued || ack.Review != nil || !reflect.DeepEqual(atlas.finalModel(), u.Keep(teacher)) {
				t.Fatal("review without warning")
			}
			if !atlas.fitted || !reflect.DeepEqual(*ack.Lesson, teacher) || ack.Question.Role != "board" || !slices.Equal(ack.Question.Frame.Tokens, words{askKit}) {
				t.Fatal("unfrozen kit request")
			}
			if atlas.kit != (inv.Kit{}) || atlas.bench.Seed != 0 || atlas.n != 0 || atlas.sensorSwitch != nil {
				t.Fatal("premature access to inventory or sensor")
			}
			want := atlas.finalModel()
			want.Program = slices.Clone(want.Program)
			call("board", board, true)
			call("scale", masses, true)
			if _, err := peers["scale"].answer("scale", words{askStandards}); err == nil {
				t.Fatal("review after arming")
			}
			for _, channel := range []string{"board", "scale", "scale", "board"} {
				if ack.Program != nil || ack.Weights != nil || ack.Verdict != nil {
					t.Fatal("premature output")
				}
				ack = transfer(channel, ack.Question)
				if !reflect.DeepEqual(atlas.finalModel(), want) {
					t.Fatal("held-out readings changed the model")
				}
			}
			if ack.Question != nil || !slices.Equal(ack.Program, want.Program) || *ack.Weights != want.Weights || *ack.Tree != d.Design(k, want) || peers["scale"].used != 2 {
				t.Fatal("bad decision")
			}
			if ack.Lesson != nil || ack.Review != nil || *ack.Verdict != d.Evaluate(k, want, *ack.Tree, *ack.Bits) {
				t.Fatal("wrong decision or leaked diagnostics")
			}
			if (mode == "masked" && ack.Verdict.Pick != 2) || (mode == "report" && ack.Verdict.Pick != 0) {
				t.Fatal(ack.Verdict)
			}
			call("atlas", start, false)
			if _, err := peers["scale"].answer("scale", placement(3, inv.Action{1, -1, 0, 0, 0})); err == nil {
				t.Fatal("third test")
			}
		})
	}
}

func TestUncertaintyDialect(t *testing.T) {
	for channel := range discoveryChannels {
		if uncertaintyBundle(channel) == recursiveBundle(channel) {
			t.Fatal("old channel accepted")
		}
	}
	p := uncertaintyPeer{recursivePeer: recursivePeer{discoveryPeer: discoveryPeer{role: "atlas"}}}
	p.pending = new(verifierPacket)
	p.pending.Frame = &stream.Frame{Tokens: words{askLesson}}
	old, _ := d.Model{}.Tokens()
	for _, bad := range []words{nil, append(words{524, 2, 1, 5}, old...), append(words{526, 1, 0, 524, 2, 1, 5}, old...)} {
		if err := p.advance(bad, new(discoveryReply)); err == nil || p.fitted {
			t.Fatal("accepted incompatible checkpoint")
		}
	}
	p.pending.Frame.Tokens = words{askStandards}
	p.lesson.Misses = 29
	b := sim.Bench{Sensor: sim.Instrument(113002, "five"), Seed: 113002 + u.Offset}
	packet := packSamples(b.Calibration(u.Standards))
	if err := p.advance(packet, new(discoveryReply)); err == nil {
		t.Fatal("wrong opcode")
	}
	packet[0] = showStandards
	if err := p.advance(packet[:len(packet)-1], new(discoveryReply)); err == nil {
		t.Fatal("partial standard")
	}
	for _, index := range []int{1, 6, 11, len(packet) - 1} {
		bad := slices.Clone(packet)
		bad[index] = 0
		if err := p.advance(bad, new(discoveryReply)); err == nil || p.review != nil || p.fitted {
			t.Fatal("bad standard", index)
		}
	}
	if _, err := p.answer("scale", words{askStandards}); err == nil {
		t.Fatal("review before calibration")
	}
}
