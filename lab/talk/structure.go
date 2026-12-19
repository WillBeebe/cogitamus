// The learner can send a bounded predicate and eleven coefficients.
// The same cold planner executable handles both the linear control and
// the learned program. Neither model choice nor calibration crosses by
// any other route.
package main

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	s "github.com/WillBeebe/cogitamus/lab/structure"
	"github.com/WillBeebe/cogitamus/lab/structure/learn"
	"github.com/WillBeebe/cogitamus/lab/structure/sim"
	"github.com/WillBeebe/nexum/v3/nex"
)

const askProgram = 523

func structureBundle(channel string) string {
	return nex.Hash([]string{"cogitamus/structure/v1;511=batch;512=256*(mass[5],placement[5]+2,bit+1);523=program;524=1,predicate,5,(left,right)*5,intercept(weights+30001);predicate=1(off)|atom|atom,atom,3(and)|atom,atom,4(xor);atom=2,slot+1,min+1;active=placed&mass>=min;flip=1-score;515=kit;516=tare[4],weight,claim+1;505=slot(1..2),placement[5]+2;506=slot,bit+1;507=pick+2;508=ack(pick+2);pick=-1..3;key=6g", channel})
}

type structureCommand struct {
	discoveryCommand
	Gate *s.Gate `json:"gate"`
}

type structureReply struct {
	discoveryReply
	Gate *s.Gate `json:"gate,omitempty"`
}

type structurePeer struct {
	discoveryPeer
	// Set by private load on the scale, by fitting on the learner, and
	// only by decoding a signed program on the independent planner.
	gate   s.Gate
	linear bool
}

func (p *structurePeer) load(c structureCommand) error {
	if c.Sensor != nil || c.Gate != nil {
		if c.Sensor == nil || c.Gate == nil || c.N != 256 || !(sim.Sensor{Sensor: *c.Sensor, Gate: *c.Gate}).Valid() {
			return errInquiry
		}
		if err := p.discoveryPeer.load(c.discoveryCommand); err != nil {
			return err
		}
		p.gate = *c.Gate
		return nil
	}
	return p.discoveryPeer.load(c.discoveryCommand)
}

func (p *structurePeer) modelState() s.Model {
	return s.Model{Gate: p.gate, Weights: p.model}
}

func (p *structurePeer) answer(channel string, t words) (words, error) {
	switch channel {
	case "checkpoint":
		if !p.fitted || p.done || !slices.Equal(t, words{askProgram}) {
			return nil, errInquiry
		}
		reply, err := p.modelState().Tokens()
		if err != nil {
			return nil, err
		}
		p.done = true
		return reply, nil
	case "calibration", "scale":
		b := sim.Bench{Sensor: sim.Sensor{Sensor: p.bench.Sensor, Gate: p.gate}, Seed: p.bench.Seed}
		return p.answerWith(channel, t, b.Calibration, b.Sensor.Read)
	case "board":
		return p.discoveryPeer.answer(channel, t)
	}
	return nil, errInquiry
}

func (p *structurePeer) advance(t words, out *discoveryReply) error {
	switch p.pending.Frame.Tokens[0] {
	case askCalibration:
		rows, err := unpackSamples(t)
		if err != nil || len(rows) != 256 {
			return errInquiry
		}
		var m s.Model
		if p.linear {
			m = s.Model{Gate: s.Gate{Op: "none"}, Weights: d.Train(d.Model{}, rows)}
		} else {
			m = learn.Fit(rows)
		}
		p.pending = nil
		p.gate, p.model, p.fitted = m.Gate, m.Weights, true
		return nil
	case askProgram:
		m, err := s.Decode(t)
		if err != nil {
			return err
		}
		p.gate, p.model, p.fitted = m.Gate, m.Weights, true
		out.Question = new(verifierPacket)
		return p.ask("board", words{askKit}, out.Question)
	case askKit, placeObjects, chooseParcel:
		return p.advanceWith(t, out, p.modelState())
	}
	return errInquiry
}

func (p *structurePeer) handle(c structureCommand, out *structureReply) error {
	if c.Tokens != nil || (c.Op != "load" && (c.Kit != nil || c.Sensor != nil || c.Gate != nil || c.Masses != nil || c.Seed != 0 || c.N != 0)) {
		return errInquiry
	}
	switch c.Op {
	case "join":
		return p.joinWith(c.discoveryCommand, &out.discoveryReply, structureBundle(c.Role))
	case "load":
		return p.load(c)
	case "start":
		if p.fitted || p.pending != nil || p.done {
			return errInquiry
		}
		if p.role == "learner" {
			return p.ask("calibration", words{askCalibration}, &out.verifierPacket)
		}
		if p.role == "atlas" && len(p.links) == 3 {
			return p.ask("checkpoint", words{askProgram}, &out.verifierPacket)
		}
	case "receive":
		if err := p.receiveWith(c.Role, c.Packet, &out.discoveryReply, p.answer, p.advance); err != nil {
			return err
		}
		if out.Verdict != nil {
			out.Gate = &p.gate
		}
		return nil
	}
	return errInquiry
}

func runStructure(arg string) bool {
	role, ok := strings.CutPrefix(arg, "--structure-")
	if !ok {
		return false
	}
	if channel, audit := strings.CutSuffix(role, "-audit"); audit {
		if _, ok := discoveryChannels[channel]; !ok {
			return false
		}
		if err := auditCollective(os.Stdin, structureBundle(channel)); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return true
	}
	linear := role == "linear"
	if linear {
		role = "learner"
	}
	if !slices.Contains([]string{"atlas", "learner", "board", "scale"}, role) {
		return false
	}
	core, err := newCollectivePeer()
	if err != nil {
		return true
	}
	p := structurePeer{discoveryPeer: discoveryPeer{role: role, core: core}, linear: linear}
	enc := json.NewEncoder(os.Stdout)
	if enc.Encode(map[string]any{"author": core.public.ID(), "public": core.public, "pid": os.Getpid(), "system": runtime.GOOS, "arch": runtime.GOARCH}) != nil {
		return true
	}
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	for {
		var c structureCommand
		if dec.Decode(&c) != nil {
			return true
		}
		var out structureReply
		if err := p.handle(c, &out); err != nil {
			out = structureReply{}
			out.Error = err.Error()
		}
		if enc.Encode(out) != nil {
			return true
		}
	}
}
