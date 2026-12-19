// The diagnostic history stays on the learner. Both the frozen and
// growing variants teach exactly one program and eleven weights to the
// same fresh interpreter, before any test inventory is available.
package main

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"

	r "github.com/WillBeebe/cogitamus/lab/recursive"
	"github.com/WillBeebe/cogitamus/lab/recursive/learn"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
	"github.com/WillBeebe/nexum/v3/nex"
)

func recursiveBundle(channel string) string {
	return nex.Hash([]string{"cogitamus/recursive/v1;511=batch;512=256*(mass[5],placement[5]+2,bit+1);523=program;524=2,predicate,5,(left,right)*5,intercept(weights+30001);predicate=1(off)|expr;expr=atom|expr,expr,3(and)|expr,expr,4(xor);max=4 distinct slots;atom=2,slot+1,min+1;active=placed&mass>=min;flip=1-score;515=kit;516=tare[4],weight,claim+1;505=slot(1..2),placement[5]+2;506=slot,bit+1;507=pick+2;508=ack(pick+2);pick=-1..3;key=6g", channel})
}

type recursiveCommand struct {
	discoveryCommand
	Switch []uint16 `json:"switch"`
}

type recursiveReply struct {
	discoveryReply
	Program    []uint16      `json:"program,omitempty"`
	Stages     []learn.Stage `json:"stages,omitempty"`
	Unresolved *bool         `json:"unresolved,omitempty"`
}

type recursivePeer struct {
	discoveryPeer
	sensorSwitch []uint16 // private to the scale
	mode         string   // learner only
	stages       []learn.Stage
	unresolved   bool
	program      []uint16 // learner and planner
}

func (p *recursivePeer) load(c recursiveCommand) error {
	if c.Sensor != nil || c.Switch != nil {
		if c.Sensor == nil || c.Switch == nil || c.N != 256 || !(sim.Sensor{Sensor: *c.Sensor, Switch: c.Switch}).Valid() {
			return errInquiry
		}
		if err := p.discoveryPeer.load(c.discoveryCommand); err != nil {
			return err
		}
		p.sensorSwitch = slices.Clone(c.Switch)
		return nil
	}
	return p.discoveryPeer.load(c.discoveryCommand)
}

func (p *recursivePeer) modelState() r.Model {
	return r.Model{Program: p.program, Weights: p.model}
}

func (p *recursivePeer) answer(channel string, t words) (words, error) {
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
		b := sim.Bench{Sensor: sim.Sensor{Sensor: p.bench.Sensor, Switch: p.sensorSwitch}, Seed: p.bench.Seed}
		return p.answerWith(channel, t, b.Calibration, b.Sensor.Read)
	case "board":
		return p.discoveryPeer.answer(channel, t)
	}
	return nil, errInquiry
}

func (p *recursivePeer) advance(t words, out *discoveryReply) error {
	switch p.pending.Frame.Tokens[0] {
	case askCalibration:
		rows, err := unpackSamples(t)
		if err != nil || len(rows) != 256 {
			return errInquiry
		}
		result := learn.Fit(rows, p.mode)
		p.stages, p.unresolved = result.Stages, result.Unresolved
		p.program, p.model, p.fitted = result.Model.Program, result.Model.Weights, true
		p.pending = nil
		return nil
	case askProgram:
		m, err := r.Decode(t)
		if err != nil {
			return err
		}
		p.program, p.model, p.fitted = m.Program, m.Weights, true
		out.Question = new(verifierPacket)
		return p.ask("board", words{askKit}, out.Question)
	case askKit, placeObjects, chooseParcel:
		return p.advanceWith(t, out, p.modelState())
	}
	return errInquiry
}

func (p *recursivePeer) handle(c recursiveCommand, out *recursiveReply) error {
	if c.Tokens != nil || (c.Op != "load" && (c.Kit != nil || c.Sensor != nil || c.Switch != nil || c.Masses != nil || c.Seed != 0 || c.N != 0)) {
		return errInquiry
	}
	switch c.Op {
	case "join":
		return p.joinWith(c.discoveryCommand, &out.discoveryReply, recursiveBundle(c.Role))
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
		if p.role == "learner" && c.Role == "calibration" {
			out.Stages, out.Unresolved = p.stages, &p.unresolved
		}
		if out.Verdict != nil {
			out.Program = p.program
		}
		return nil
	}
	return errInquiry
}

func runRecursive(arg string) bool {
	role, ok := strings.CutPrefix(arg, "--recursive-")
	if !ok {
		return false
	}
	if channel, audit := strings.CutSuffix(role, "-audit"); audit {
		if _, ok := discoveryChannels[channel]; !ok {
			return false
		}
		if err := auditCollective(os.Stdin, recursiveBundle(channel)); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return true
	}
	mode := ""
	if role == "frozen" || role == "adaptive" {
		mode = role
		role = "learner"
	}
	if !slices.Contains([]string{"atlas", "board", "scale"}, role) && mode == "" {
		return false
	}
	core, err := newCollectivePeer()
	if err != nil {
		return true
	}
	p := recursivePeer{discoveryPeer: discoveryPeer{role: role, core: core}, mode: mode}
	enc := json.NewEncoder(os.Stdout)
	if enc.Encode(map[string]any{"author": core.public.ID(), "public": core.public, "pid": os.Getpid(), "system": runtime.GOOS, "arch": runtime.GOARCH}) != nil {
		return true
	}
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	for {
		var c recursiveCommand
		if dec.Decode(&c) != nil {
			return true
		}
		var out recursiveReply
		if err := p.handle(c, &out); err != nil {
			out = recursiveReply{}
			out.Error = err.Error()
		}
		if enc.Encode(out) != nil {
			return true
		}
	}
}
