// The teacher's monitoring error count is part of its signed Fari reply.
// Only the new planner can request more standards. Its update, if any,
// finishes before it asks the board for an inventory.
package main

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	askLesson     = 525
	askStandards  = 527
	showStandards = 528
)

func uncertaintyBundle(channel string) string {
	return nex.Hash([]string{"cogitamus/uncertainty/v1;511=batch;512=256*row;row=mass[5],placement[5]+2,bit+1;525=lesson;526=1,retained-monitor-misses+2(1=masked,64 rows before refit),524,2,predicate,5,(left,right)*5,intercept(weights+30001);predicate=1(off)|expr;expr=atom|expr,expr,3(and)|expr,expr,4(xor);max=4 distinct slots;atom=2,slot+1,min+1;active=placed&mass>=min;flip=1-score;527=review;528=128*row;515=kit;516=tare[4],weight,claim+1;505=slot(1..2),placement[5]+2;506=slot,bit+1;507=pick+2;508=ack(pick+2);pick=-1..3;key=6g", channel})
}

type uncertaintyReply struct {
	discoveryReply
	Lesson  *u.Lesson   `json:"lesson,omitempty"`
	Review  *u.Decision `json:"review,omitempty"`
	Program []uint16    `json:"program,omitempty"`
}

type uncertaintyPeer struct {
	recursivePeer
	lesson u.Lesson
	review *u.Decision // planner only
	issued bool        // scale only
}

func (p *uncertaintyPeer) finalModel() u.Model {
	if p.review != nil {
		return p.review.Model
	}
	return u.Keep(p.lesson)
}

func (p *uncertaintyPeer) answer(channel string, t words) (words, error) {
	switch channel {
	case "checkpoint":
		if !p.fitted || p.done || !slices.Equal(t, words{askLesson}) {
			return nil, errInquiry
		}
		reply, err := p.lesson.Tokens()
		if err != nil {
			return nil, err
		}
		p.done = true
		return reply, nil
	case "scale":
		// A separate stream of known loads goes directly to the recipient.
		// It cannot be used after the scale has received the unknown masses.
		if slices.Equal(t, words{askStandards}) {
			if !p.calibrated || p.issued || p.armed || p.done {
				return nil, errInquiry
			}
			b := sim.Bench{Sensor: sim.Sensor{Sensor: p.bench.Sensor, Switch: p.sensorSwitch}, Seed: p.bench.Seed + u.Offset}
			rows := packSamples(b.Calibration(u.Standards))
			rows[0] = showStandards
			p.issued = true
			return rows, nil
		}
	}
	return p.recursivePeer.answer(channel, t)
}

func (p *uncertaintyPeer) advance(t words, out *discoveryReply) error {
	switch p.pending.Frame.Tokens[0] {
	case askCalibration:
		rows, err := unpackSamples(t)
		if err != nil || len(rows) != 256 {
			return errInquiry
		}
		p.lesson = u.Teach(rows, p.mode == "report")
		p.fitted, p.pending = true, nil
		return nil
	case askLesson:
		lesson, err := u.Decode(t)
		if err != nil {
			return err
		}
		p.lesson = lesson
		if lesson.Review() {
			out.Question = new(verifierPacket)
			return p.ask("scale", words{askStandards}, out.Question)
		}
	case askStandards:
		if p.fitted || p.review != nil || !p.lesson.Review() || len(t) != 1+u.Standards*11 || t[0] != showStandards {
			return errInquiry
		}
		rows, err := u.StandardsFromTokens(t)
		if err != nil {
			return err
		}
		decision := u.Repair(p.lesson, rows)
		p.review = &decision
	case askKit, placeObjects, chooseParcel:
		if !p.fitted {
			return errInquiry
		}
		return p.advanceWith(t, out, p.finalModel())
	default:
		return errInquiry
	}
	p.model, p.fitted = p.finalModel().Weights, true
	out.Question = new(verifierPacket)
	return p.ask("board", words{askKit}, out.Question)
}

func (p *uncertaintyPeer) handle(c recursiveCommand, out *uncertaintyReply) error {
	if c.Tokens != nil || (c.Op != "load" && (c.Kit != nil || c.Sensor != nil || c.Switch != nil || c.Masses != nil || c.Seed != 0 || c.N != 0)) {
		return errInquiry
	}
	switch c.Op {
	case "join":
		return p.joinWith(c.discoveryCommand, &out.discoveryReply, uncertaintyBundle(c.Role))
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
			return p.ask("checkpoint", words{askLesson}, &out.verifierPacket)
		}
	case "receive":
		if err := p.receiveWith(c.Role, c.Packet, &out.discoveryReply, p.answer, p.advance); err != nil {
			return err
		}
		// The receiver logs its local decision when it requests the kit.
		// The board receives only the signed kit request.
		if out.Question != nil && out.Question.Role == "board" && out.Question.Frame.Tokens[0] == askKit {
			out.Lesson, out.Review = &p.lesson, p.review
		}
		if out.Verdict != nil {
			out.Program = p.finalModel().Program
		}
		return nil
	}
	return errInquiry
}

func runUncertainty(arg string) bool {
	role, ok := strings.CutPrefix(arg, "--uncertainty-")
	if !ok {
		return false
	}
	if channel, audit := strings.CutSuffix(role, "-audit"); audit {
		if _, ok := discoveryChannels[channel]; !ok {
			return false
		}
		if err := auditCollective(os.Stdin, uncertaintyBundle(channel)); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return true
	}
	mode := ""
	if role == "masked" || role == "report" {
		mode, role = role, "learner"
	}
	if !slices.Contains([]string{"atlas", "board", "scale"}, role) && mode == "" {
		return false
	}
	core, err := newCollectivePeer()
	if err != nil {
		return true
	}
	p := uncertaintyPeer{recursivePeer: recursivePeer{discoveryPeer: discoveryPeer{role: role, core: core}, mode: mode}}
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
		var out uncertaintyReply
		if err := p.handle(c, &out); err != nil {
			out = uncertaintyReply{}
			out.Error = err.Error()
		}
		if enc.Encode(out) != nil {
			return true
		}
	}
}
