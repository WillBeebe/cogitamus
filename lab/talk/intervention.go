// The instrument preloads all potential responses. Three signed exchanges
// select a screen, one validation batch, and the condition for the dispute.
// The relay never supplies the control to test or the setting to apply.
package main

import (
	"slices"

	iv "github.com/WillBeebe/cogitamus/lab/intervention"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	askSweep       = 475
	giveSweep      = 476
	askConfirm     = 477
	giveConfirm    = 478
	applyControl   = 479
	appliedControl = 480
)

func (e experiment) intervenes() bool { return e.policy == "experiment" || e.policy == "passive" }

func interventionBundle(policy string) string {
	return nex.Hash([]string{"cogitamus/intervention/v1;475=sweep(D,D,illumination,clock,power,readout);476=24*6 masks;477=confirm(control);478=control,64*4 masks(D,D,A,B);479=set(0=default,1..4=A);480=ack;471/472=feature;mask=1+8bit", policy, string(sharedModel)})
}

func sweepRequest(policy string) words {
	if policy == "passive" {
		return words{askSweep, 0, 0, 0, 0, 0, 0}
	}
	return words{askSweep, 0, 0, 1, 2, 3, 4}
}

// Slices ensure that truncated inputs and extra columns cannot become
// zero-padding or disappear when decoding the instrument's tape.
type interventionInput struct {
	Repeats       [][][]int   `json:"repeats"`
	Screen        [][][]int   `json:"screen"`
	Confirmations [][][][]int `json:"confirmations"`
	Tapes         [][]int     `json:"tapes"`
}

type controlBank struct {
	repeats       words
	screen        words
	confirmations [iv.Knobs + 1]words
	tapes         [iv.Knobs + 1][]int
	stage         int
	chosen        int
}

type interventionPlan struct {
	Scores  [iv.Knobs]int `json:"scores"`
	Chosen  int           `json:"chosen"`
	Applied int           `json:"applied"`
	Verdict iv.Verdict    `json:"verdict"`
}

func encodeBatch(batch [][][]int, targets, views int) (words, error) {
	if len(batch) != targets {
		return nil, errInquiry
	}
	var rows [][]int
	for _, target := range batch {
		if len(target) != views {
			return nil, errInquiry
		}
		rows = append(rows, target...)
	}
	log, err := packPanels(rows, iv.Count)
	if err != nil {
		return nil, err
	}
	return log[1:], nil
}

func (s *instrument) preload(x *interventionInput) error {
	if x == nil || s.tape != nil || len(x.Tapes) != iv.Knobs+1 || len(x.Confirmations) != iv.Knobs+1 {
		return errInquiry
	}
	bank := new(controlBank)
	var err error
	bank.screen, err = encodeBatch(x.Screen, iv.ScreenN, 2+iv.Knobs)
	if err != nil {
		return err
	}
	bank.repeats, err = encodeBatch(x.Repeats, iv.ScreenN, 2+iv.Knobs)
	if err != nil {
		return err
	}
	for i := range x.Screen {
		base := i * (2 + iv.Knobs)
		if !slices.Equal(bank.screen[base:base+2], bank.repeats[base:base+2]) {
			return errInquiry
		}
	}
	for j, batch := range x.Confirmations {
		bank.confirmations[j], err = encodeBatch(batch, iv.ConfirmN, 4)
		if err != nil {
			return err
		}
		// Each prospective action uses the same held-out default views.
		for i := range batch {
			if !slices.Equal(bank.confirmations[j][i*4:i*4+2], bank.confirmations[0][i*4:i*4+2]) {
				return errInquiry
			}
		}
	}
	for k, tape := range x.Tapes {
		if !s.model.validTape(tape) {
			return errInquiry
		}
		bank.tapes[k] = slices.Clone(tape)
	}
	s.bank, s.tape, s.used = bank, bank.tapes[0], map[int]bool{}
	return nil
}

func (s *instrument) control(f stream.Frame, out *investigationReply) error {
	b, t := s.bank, f.Tokens
	var reply words
	switch b.stage {
	case 0:
		if !slices.Equal(t, sweepRequest(s.model.policy)) {
			return errInquiry
		}
		readings := b.screen
		if t[3] == 0 {
			readings = b.repeats
		}
		reply = append(words{giveSweep}, readings...)
	case 1:
		if len(t) != 2 || t[0] != askConfirm || t[1] > iv.Knobs || (t[1] == 0) != (s.model.policy == "passive") {
			return errInquiry
		}
		b.chosen = int(t[1])
		reply = append(words{giveConfirm, t[1]}, b.confirmations[b.chosen]...)
	case 2:
		if len(t) != 2 || t[0] != applyControl || t[1] != 0 && int(t[1]) != b.chosen {
			return errInquiry
		}
		s.tape = b.tapes[t[1]]
		reply = words{appliedControl, t[1]}
	default:
		return errInquiry
	}
	if err := s.sign("refer", reply, f.ID, &out.collectiveReply); err != nil {
		return err
	}
	b.stage++
	out.Accepted, out.Root = &f, s.stream.Root()
	return nil
}

func unpackBatch(masks words, views int, put func(i, j int, row iv.Row)) error {
	for k, mask := range masks {
		if mask < 1 || mask > 1<<iv.Count {
			return errInquiry
		}
		var row iv.Row
		for j := range row {
			row[j] = int((mask - 1) >> j & 1)
		}
		put(k/views, k%views, row)
	}
	return nil
}

// next is driven by the signed reply to Atlas's own outstanding request.
// Reproducible dependence is evidence for a change. Applying it assumes
// the substitutes break a shared error rather than introducing one.
func (d *interventionPlan) next(policy string, request, reply words) (words, error) {
	if len(request) == 0 || len(reply) == 0 {
		return nil, errInquiry
	}
	switch request[0] {
	case askSweep:
		if !slices.Equal(request, sweepRequest(policy)) || len(reply) != 1+(2+iv.Knobs)*iv.ScreenN || reply[0] != giveSweep {
			return nil, errInquiry
		}
		var rows iv.Screen
		if err := unpackBatch(reply[1:], 2+iv.Knobs, func(i, j int, r iv.Row) { rows[i][j] = r }); err != nil {
			return nil, err
		}
		scores, err := iv.Scores(rows)
		if err != nil {
			return nil, err
		}
		chosen, err := iv.Choose(rows)
		if err != nil {
			return nil, err
		}
		d.Scores, d.Chosen = scores, chosen
		if policy == "passive" {
			return words{askConfirm, 0}, nil
		}
		return words{askConfirm, uint16(chosen)}, nil
	case askConfirm:
		if len(request) != 2 || len(reply) != 2+4*iv.ConfirmN || reply[0] != giveConfirm || reply[1] != request[1] {
			return nil, errInquiry
		}
		var rows iv.Confirmation
		if err := unpackBatch(reply[2:], 4, func(i, j int, r iv.Row) { rows[i][j] = r }); err != nil {
			return nil, err
		}
		verdict, err := iv.Verify(rows)
		if err != nil {
			return nil, err
		}
		d.Verdict = verdict
		if policy == "experiment" && verdict.Exposed {
			d.Applied = d.Chosen
		}
		return words{applyControl, uint16(d.Applied)}, nil
	case applyControl:
		if !slices.Equal(reply, words{appliedControl, uint16(d.Applied)}) {
			return nil, errInquiry
		}
		return nil, nil
	default:
		return nil, errInquiry
	}
}

func (p *investigator) controlReply(packet []byte, out *investigationReply) error {
	if p.sensor == nil || p.awaiting == nil || p.identityFact != 0 || p.inquiry != nil {
		return errInquiry
	}
	f, err := p.sensor.stream.Open(p.sensor.remote, packet)
	if err != nil {
		return err
	}
	if f.Kind != "refer" || f.ReplyTo != p.awaiting.ID {
		return errInquiry
	}
	next, err := p.plan.next(p.model.policy, p.awaiting.Tokens, f.Tokens)
	if err != nil {
		return err
	}
	out.Root, out.Accepted = p.sensor.stream.Root(), &f
	p.awaiting = nil
	if next == nil {
		out.Plan = &p.plan
		return nil
	}
	out.Question = new(collectiveReply)
	if err := p.sensor.sign("say", next, "", out.Question); err != nil {
		return err
	}
	p.awaiting = out.Question.Frame
	return nil
}
