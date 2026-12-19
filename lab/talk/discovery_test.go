package main

import (
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/nexum/v3/nex"
)

func discoveryOp(op string) discoveryCommand {
	return discoveryCommand{collectiveCommand: collectiveCommand{Op: op}}
}

func TestDiscoverySignedHandoff(t *testing.T) {
	peers := make(map[string]*discoveryPeer)
	for _, name := range []string{"atlas", "learner", "scale", "board"} {
		peers[name] = &discoveryPeer{core: inquiryIdentity(t), role: name}
	}
	run := func(name string, c discoveryCommand, allow bool) *discoveryReply {
		t.Helper()
		out := new(discoveryReply)
		err := peers[name].handle(c, out)
		if (err == nil) != allow || !allow && (out.Frame != nil || out.Verdict != nil || out.Weights != nil) {
			t.Fatal(name, c.Op, c.Role, allow, err)
		}
		return out
	}
	start := discoveryOp("start")
	run("atlas", start, false)
	run("learner", start, false)
	for channel, ends := range discoveryChannels {
		c := discoveryOp("join")
		c.Call, c.Role = "test-"+channel, channel
		c.Peers = [2]nex.Public{peers[ends[0]].core.public, peers[ends[1]].core.public}
		wrong := c
		wrong.Peers[0], wrong.Peers[1] = wrong.Peers[1], wrong.Peers[0]
		run(ends[0], wrong, false)
		if run(ends[0], c, true).Root != run(ends[1], c, true).Root {
			t.Fatal("initial roots do not match")
		}
		run(ends[1], c, false)
	}
	seed := 96009
	bench := sim.Bench{Sensor: sim.Instrument(seed), Seed: seed, Masses: [5]int{8, 13, 14, 17, 6}}
	samples := bench.Calibration(256)
	want := d.Train(d.Model{}, samples)
	kit := inv.Kit{Tare: [4]int{8, 13, 8, 17}, Weight: 6, Claim: 3}
	cal, load, board := discoveryOp("load"), discoveryOp("load"), discoveryOp("load")
	cal.Sensor, cal.Seed, cal.N = &bench.Sensor, seed, len(samples)
	load.Masses, board.Kit = bench.Masses[:], &kit
	for _, c := range []discoveryCommand{cal, load, board} {
		run("learner", c, false)
		run("atlas", c, false)
	}
	run("board", cal, false)
	run("scale", board, false)
	both := cal
	both.Masses = load.Masses
	run("scale", both, false)
	run("scale", cal, true)
	run("scale", cal, false)
	run("scale", load, false)
	if got, err := peers["learner"].answer("checkpoint", words{askModel}); err == nil || got != nil {
		t.Fatal("published before calibration")
	}
	turn := func(role string, q *verifierPacket) *discoveryReply {
		t.Helper()
		if q == nil || q.Role != role {
			t.Fatal("wrong stream", role)
		}
		ends := discoveryChannels[role]
		a, b := ends[0], ends[1]
		run(a, start, false)
		c := discoveryOp("receive")
		c.Role, c.Packet = role, q.Packet
		answer := run(b, c, true)
		run(b, c, false)
		c.Packet = answer.Packet
		if role == "checkpoint" {
			tokens, _ := want.Tokens()
			if !slices.Equal(answer.Frame.Tokens, append(words{showModel}, tokens...)) {
				t.Fatal("handed off more or less than the model")
			}
			bad := c
			bad.Packet = slices.Clone(c.Packet)
			bad.Packet[len(c.Packet)/2] ^= 1
			run(a, bad, false)
			if peers[a].fitted {
				t.Fatal("accepted damaged model")
			}
		}
		ack := run(a, c, true)
		run(a, c, false)
		if q.Frame.ID != answer.Accepted.ID || answer.Frame.ID != ack.Accepted.ID || ack.Root != answer.Root {
			t.Fatal("replica roots or receipts disagree")
		}
		return ack
	}
	fit := turn("calibration", &run("learner", start, true).verifierPacket)
	if fit.Question != nil || peers["learner"].model != want || peers["atlas"].fitted {
		t.Fatal("calibration crossed process boundary before handoff")
	}
	run("learner", start, false)
	ack := turn("checkpoint", &run("atlas", start, true).verifierPacket)
	if peers["atlas"].model != want || peers["atlas"].kit != (inv.Kit{}) {
		t.Fatal("planner must obtain weights before the inventory")
	}
	run("scale", load, true)
	run("scale", load, false)
	run("board", board, true)
	run("board", board, false)
	for _, channel := range []string{"board", "scale", "scale", "board"} {
		if ack.Weights != nil || ack.Verdict != nil {
			t.Fatal("result before acknowledgment")
		}
		ack = turn(channel, ack.Question)
		if peers["atlas"].model != want {
			t.Fatal("held-out reading modified weights")
		}
	}
	if ack.Question != nil || *ack.Weights != want || *ack.Kit != kit || *ack.Tree != d.Design(kit, want) || *ack.Bits != [2]int{1, 1} || ack.Verdict.Pick != 2 || peers["scale"].used != 2 {
		t.Fatal("unexpected decision or check count")
	}
	run("atlas", start, false)
}

func TestDiscoveryScaleLimits(t *testing.T) {
	b := sim.Bench{Sensor: sim.Instrument(5), Seed: 5, Masses: [5]int{9, 14, 13, 10, 2}}
	p := &discoveryPeer{role: "scale", bench: b, n: 32, calibrated: true, armed: true}
	first := inv.Action{1, -1, 0, 0, 1}
	second := inv.Action{-1, 1, 0, 0, 0}
	reject := func(channel string, q words) {
		t.Helper()
		used := p.used
		if got, err := p.answer(channel, q); err == nil || got != nil || p.used != used {
			t.Fatal("rejected query consumed or revealed a reading", channel, q)
		}
	}
	reject("calibration", words{askCalibration})
	reject("scale", placement(2, second))
	reject("scale", placement(1, inv.Action{}))
	reject("scale", words{placeObjects})
	for slot, a := range []inv.Action{first, second} {
		got, err := p.answer("scale", placement(slot+1, a))
		want := words{showTilt, uint16(slot + 1), uint16(1 + b.Sensor.Read(b.Masses, a))}
		if err != nil || !slices.Equal(got, want) {
			t.Fatal("wrong reading", got, err)
		}
		reject("scale", placement(1, a))
		reject("scale", placement(2, first))
	}
	reject("scale", placement(3, inv.Action{0, 0, -1, 1, 1}))
	reject("calibration", words{askCalibration})
}

func TestDiscoveryCalibrationGrammar(t *testing.T) {
	b := sim.Bench{Sensor: sim.Instrument(7), Seed: 7}
	for _, n := range []int{32, 256} {
		rows := b.Calibration(n)
		packed := packSamples(rows)
		got, err := unpackSamples(packed)
		if err != nil || !slices.Equal(got, rows) {
			t.Fatal("calibration round trip failed", err)
		}
		for _, x := range []words{nil, packed[:len(packed)-1], append(slices.Clone(packed), 1)} {
			if _, err := unpackSamples(x); err == nil {
				t.Fatal("accepted malformed batch")
			}
		}
		for i, v := range map[int]uint16{0: askCalibration, 1: 0, 2: 25, 3: 7, 5: 7, 6: 4, 11: 3, len(packed) - 1: 0} {
			bad := slices.Clone(packed)
			bad[i] = v
			if _, err := unpackSamples(bad); err == nil {
				t.Fatal("accepted malformed row", i)
			}
		}
	}
}
