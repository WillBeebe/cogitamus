// Four processes, four pinned Fari streams. The scale completes calibration
// before it can be loaded with test masses. The learner sees no test case.
// A fresh planner receives a model, never the training rows or sensor gains.
package main

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"strings"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	askCalibration  = 511
	showCalibration = 512
	askModel        = 513
	showModel       = 514
	askKit          = 515
	showKit         = 516
)

var discoveryChannels = map[string][2]string{
	"calibration": {"learner", "scale"},
	"checkpoint":  {"atlas", "learner"},
	"board":       {"atlas", "board"},
	"scale":       {"atlas", "scale"},
}

func discoveryBundle(channel string) string {
	return nex.Hash([]string{"cogitamus/discovery/v1;511=batch;512=n*(mass[5],placement[5]+2,bit+1);n=32|256;513=model;514=(left,right)*5,intercept(all+30001);515=kit;516=tare[4],weight,claim+1;505=slot(1..2),placement[5]+2;506=slot,bit+1;507=pick+2;508=ack(pick+2);pick=-1..3;key=6g", channel})
}

type discoveryCommand struct {
	collectiveCommand
	Role        string      `json:"role"`
	Sensor      *sim.Sensor `json:"sensor"`
	Seed        int         `json:"seed"`
	N           int         `json:"n"`
	Masses      []int       `json:"masses"`
	Kit         *inv.Kit    `json:"kit"`
	ExpectError bool        `json:"expect_error"`
}

type discoveryReply struct {
	inventionReply
	Weights *d.Model `json:"weights,omitempty"`
}

type discoveryPeer struct {
	core    *collectivePeer
	role    string
	links   map[string]*collectivePeer
	pending *verifierPacket
	done    bool

	// Scale only. Calibration closes irreversibly before arming the scale.
	bench             sim.Bench
	n                 int
	calibrated, armed bool
	used              int
	first             inv.Action

	// Board only
	inventory words
	sent      bool

	// Learner and planner. The handoff contains just these 11 parameters.
	model  d.Model
	fitted bool

	// Planner only
	kit     inv.Kit
	tree    inv.Tree
	bits    [2]int
	verdict inv.Verdict
}

func (p *discoveryPeer) join(c discoveryCommand, out *discoveryReply) error {
	return p.joinWith(c, out, discoveryBundle(c.Role))
}

func (p *discoveryPeer) joinWith(c discoveryCommand, out *discoveryReply, bundle string) error {
	ends, ok := discoveryChannels[c.Role]
	idx := slices.Index(ends[:], p.role)
	if !ok || idx < 0 || c.Peers[idx].ID() != p.core.public.ID() || p.links[c.Role] != nil {
		return errInquiry
	}
	for _, existing := range p.links {
		if existing.remote == c.Peers[1-idx].ID() {
			return errInquiry
		}
	}
	link := *p.core
	if err := link.joinBundle(c.collectiveCommand, bundle); err != nil {
		return err
	}
	if p.links == nil {
		p.links = make(map[string]*collectivePeer)
	}
	p.links[c.Role] = &link
	out.Root = link.stream.Root()
	return nil
}

func discoveryInventory(k inv.Kit) (words, error) {
	if k.Weight < 1 || k.Weight > 6 || k.Claim < 0 || k.Claim > 3 {
		return nil, errInquiry
	}
	t := words{showKit}
	for _, m := range k.Tare {
		if m < 8 || m > 18 {
			return nil, errInquiry
		}
		t = append(t, uint16(m))
	}
	return append(t, uint16(k.Weight), uint16(k.Claim+1)), nil
}

func (p *discoveryPeer) load(c discoveryCommand) error {
	if c.Sensor != nil || c.Seed != 0 || c.N != 0 {
		if p.role != "scale" || p.links["calibration"] == nil || p.n != 0 || c.Sensor == nil || !c.Sensor.Valid() || c.Seed <= 0 || c.Seed > 1<<31-1 || (c.N != 32 && c.N != 256) || c.Kit != nil || c.Masses != nil {
			return errInquiry
		}
		p.bench = sim.Bench{Seed: c.Seed, Sensor: *c.Sensor}
		p.n = c.N
		return nil
	}
	if c.Kit != nil && p.role == "board" && p.links["board"] != nil && p.inventory == nil && c.Masses == nil {
		t, err := discoveryInventory(*c.Kit)
		p.inventory = t
		return err
	}
	if p.role != "scale" || p.links["scale"] == nil || !p.calibrated || p.armed || len(c.Masses) != 5 || c.Kit != nil {
		return errInquiry
	}
	b := p.bench
	b.Masses = [5]int(c.Masses)
	if !b.Valid() {
		return errInquiry
	}
	p.bench, p.armed = b, true
	return nil
}

func packSamples(samples []d.Sample) words {
	t := words{showCalibration}
	for _, s := range samples {
		for _, m := range s.Mass {
			t = append(t, uint16(m))
		}
		for _, v := range s.Action {
			t = append(t, uint16(v+2))
		}
		t = append(t, uint16(s.Bit+1))
	}
	return t
}

func unpackSamples(t words) ([]d.Sample, error) {
	const width = 11
	if (len(t) != 1+32*width && len(t) != 1+256*width) || t[0] != showCalibration {
		return nil, errInquiry
	}
	rows := make([]d.Sample, (len(t)-1)/width)
	for i := range rows {
		row := t[1+i*width:]
		s := &rows[i]
		for j := range s.Mass {
			m := int(row[j])
			if (j < 4 && (m < 8 || m > 24)) || (j == 4 && (m < 1 || m > 6)) {
				return nil, errInquiry
			}
			s.Mass[j], s.Action[j] = m, int(row[j+5])-2
		}
		s.Bit = int(row[10]) - 1
		if !inv.Valid(s.Action) || s.Bit < 0 || s.Bit > 1 {
			return nil, errInquiry
		}
	}
	return rows, nil
}

func (p *discoveryPeer) answer(channel string, t words) (words, error) {
	return p.answerWith(channel, t, p.bench.Calibration, p.bench.Sensor.Read)
}

// Both instrument studies use the same locked calibration and two-use budget.
func (p *discoveryPeer) answerWith(channel string, t words, calibrate func(int) []d.Sample, read func([5]int, inv.Action) int) (words, error) {
	if p.done {
		return nil, errInquiry
	}
	switch channel {
	case "calibration":
		if p.n == 0 || p.calibrated || !slices.Equal(t, words{askCalibration}) {
			return nil, errInquiry
		}
		rows := calibrate(p.n)
		if len(rows) != p.n {
			return nil, errInquiry
		}
		p.calibrated = true
		return packSamples(rows), nil
	case "checkpoint":
		if !p.fitted || !slices.Equal(t, words{askModel}) {
			return nil, errInquiry
		}
		tokens, err := p.model.Tokens()
		if err != nil {
			return nil, err
		}
		p.done = true
		return append(words{showModel}, tokens...), nil
	case "board":
		if p.inventory == nil {
			return nil, errInquiry
		}
		if !p.sent && slices.Equal(t, words{askKit}) {
			p.sent = true
			return p.inventory, nil
		}
		if p.sent && len(t) == 2 && t[0] == chooseParcel && t[1] >= 1 && t[1] <= 5 {
			p.done = true
			return words{ackParcel, t[1]}, nil
		}
	case "scale":
		if !p.armed || p.used >= 2 || len(t) != 7 || t[0] != placeObjects || int(t[1]) != p.used+1 {
			return nil, errInquiry
		}
		var a inv.Action
		for i, v := range t[2:] {
			a[i] = int(v) - 2
		}
		if !inv.Valid(a) || a == p.first {
			return nil, errInquiry
		}
		bit := read(p.bench.Masses, a)
		if p.used == 0 {
			p.first = a
		}
		p.used++
		return words{showTilt, t[1], uint16(bit + 1)}, nil
	}
	return nil, errInquiry
}

func (p *discoveryPeer) ask(channel string, t words, q *verifierPacket) error {
	link := p.links[channel]
	if link == nil {
		return errInquiry
	}
	if err := link.sign("say", t, "", &q.collectiveReply); err != nil {
		return err
	}
	q.Role, q.Root = channel, link.stream.Root()
	p.pending = q
	return nil
}

func (p *discoveryPeer) advance(t words, out *discoveryReply) error {
	return p.advanceWith(t, out, p.model)
}

func (p *discoveryPeer) advanceWith(t words, out *discoveryReply, m d.Scorer) error {
	request := p.pending.Frame.Tokens
	p.pending = nil
	next := new(verifierPacket)
	switch request[0] {
	case askCalibration:
		rows, err := unpackSamples(t)
		if err != nil {
			return err
		}
		p.model = d.Train(d.Model{}, rows)
		p.fitted = true
		return nil
	case askModel:
		if len(t) == 0 || t[0] != showModel {
			return errInquiry
		}
		model, err := d.Decode(t[1:])
		if err != nil {
			return err
		}
		p.model, p.fitted = model, true
		out.Question = next
		return p.ask("board", words{askKit}, next)
	case askKit:
		if len(t) != 7 || t[0] != showKit {
			return errInquiry
		}
		k := inv.Kit{Weight: int(t[5]), Claim: int(t[6]) - 1}
		for i := range k.Tare {
			k.Tare[i] = int(t[i+1])
		}
		if _, err := discoveryInventory(k); err != nil {
			return err
		}
		p.kit, p.tree = k, d.Design(k, m)
		out.Question = next
		return p.ask("scale", placement(1, p.tree.First), next)
	case placeObjects:
		slot := request[1]
		if len(t) != 3 || t[0] != showTilt || t[1] != slot || t[2] < 1 || t[2] > 2 {
			return errInquiry
		}
		p.bits[slot-1] = int(t[2]) - 1
		out.Question = next
		if slot == 1 {
			return p.ask("scale", placement(2, p.tree.Next[p.bits[0]]), next)
		}
		p.verdict = d.Evaluate(p.kit, m, p.tree, p.bits)
		return p.ask("board", words{chooseParcel, uint16(p.verdict.Pick + 2)}, next)
	case chooseParcel:
		if !slices.Equal(t, words{ackParcel, request[1]}) {
			return errInquiry
		}
		p.done = true
		out.Kit, out.Tree, out.Bits, out.Verdict, out.Weights = &p.kit, &p.tree, &p.bits, &p.verdict, &p.model
		return nil
	}
	return errInquiry
}

func (p *discoveryPeer) receive(channel string, packet []byte, out *discoveryReply) error {
	return p.receiveWith(channel, packet, out, p.answer, p.advance)
}

// Verify the pinned peer and pending request before either protocol can
// process any payload. The callbacks operate only on accepted tokens.
func (p *discoveryPeer) receiveWith(channel string, packet []byte, out *discoveryReply,
	answer func(string, words) (words, error), advance func(words, *discoveryReply) error) error {
	link := p.links[channel]
	if link == nil || p.done {
		return errInquiry
	}
	requester := discoveryChannels[channel][0] == p.role
	if requester && (p.pending == nil || p.pending.Role != channel) {
		return errInquiry
	}
	f, err := link.stream.Open(link.remote, packet)
	if err != nil {
		return err
	}
	out.Accepted, out.Root = &f, link.stream.Root()
	if requester {
		if f.Kind != "refer" || f.ReplyTo != p.pending.Frame.ID {
			return errInquiry
		}
		return advance(f.Tokens, out)
	}
	if f.Kind != "say" || f.ReplyTo != "" {
		return errInquiry
	}
	t, err := answer(channel, f.Tokens)
	if err != nil {
		return err
	}
	if err := link.sign("refer", t, f.ID, &out.collectiveReply); err != nil {
		return err
	}
	out.Root = link.stream.Root()
	return nil
}

func (p *discoveryPeer) handle(c discoveryCommand, out *discoveryReply) error {
	if c.Tokens != nil || (c.Op != "load" && (c.Kit != nil || c.Sensor != nil || c.Masses != nil || c.Seed != 0 || c.N != 0)) {
		return errInquiry
	}
	switch c.Op {
	case "join":
		return p.join(c, out)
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
			return p.ask("checkpoint", words{askModel}, &out.verifierPacket)
		}
	case "receive":
		return p.receive(c.Role, c.Packet, out)
	}
	return errInquiry
}

func runDiscovery(arg string) bool {
	role, ok := strings.CutPrefix(arg, "--discovery-")
	if !ok {
		return false
	}
	if channel, audit := strings.CutSuffix(role, "-audit"); audit {
		if _, ok := discoveryChannels[channel]; !ok {
			return false
		}
		if err := auditCollective(os.Stdin, discoveryBundle(channel)); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		return true
	}
	if !slices.Contains([]string{"atlas", "learner", "board", "scale"}, role) {
		return false
	}
	core, err := newCollectivePeer()
	if err != nil {
		return true
	}
	p := discoveryPeer{role: role, core: core}
	enc := json.NewEncoder(os.Stdout)
	if enc.Encode(map[string]any{"author": core.public.ID(), "public": core.public, "pid": os.Getpid(), "system": runtime.GOOS, "arch": runtime.GOARCH}) != nil {
		return true
	}
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	for {
		var c discoveryCommand
		if dec.Decode(&c) != nil {
			return true
		}
		var out discoveryReply
		if err := p.handle(c, &out); err != nil {
			out = discoveryReply{}
			out.Error = err.Error()
		}
		if enc.Encode(out) != nil {
			return true
		}
	}
}
