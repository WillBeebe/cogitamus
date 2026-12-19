// Atlas can hear two conflicting reports and take measurements, never a
// verified identity. Its old downstream relationship remains live throughout.
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"

	q "github.com/WillBeebe/cogitamus/lab/investigation"
	"github.com/WillBeebe/cogitamus/lab/shared"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

//go:embed investigation-model.json
var investigationModel []byte

const (
	askFeature    = 471
	reportFeature = 472
)

var errInquiry = errors.New("invalid investigation input or delivery order")

func investigationBundle() string {
	return nex.Hash([]string{"cogitamus/investigation/v1;471=test(index,origin);472=reading(index,origin,status);1=missing,2=no,3=yes", string(investigationModel)})
}

type feature struct {
	q.Test
	Label    string
	Question string
}
type experiment struct {
	Names                   []string
	Tests                   []feature
	Original, Rival, Budget int
	policy                  string
	report                  *shared.Report
}

func (e experiment) start() (*q.Inquiry, error) {
	tests := make([]q.Test, len(e.Tests))
	for i, f := range e.Tests {
		tests[i] = f.Test
	}
	if e.paired() {
		if e.report == nil {
			return nil, errInquiry
		}
		return e.report.Start(e.Original, e.Rival, tests, e.Budget, e.policy, false)
	}
	return q.New(e.Original, e.Rival, tests, e.Budget, q.Active)
}
func (e experiment) question(i int) words {
	return words{askFeature, uint16(i + 1), uint16(e.Tests[i].Origin)}
}

type investigationCommand struct {
	revisionCommand
	Board        *boardInput        `json:"board,omitempty"`
	Reference    *referenceInput    `json:"reference,omitempty"`
	Intervention *interventionInput `json:"intervention,omitempty"`
	Panels       [][]int            `json:"panels,omitempty"`
	Readings     []int              `json:"readings,omitempty"`
	ExpectError  bool               `json:"expect_error,omitempty"`
}

type investigationStep struct {
	Index   int        `json:"index"`
	Answer  int        `json:"answer"`
	Gains   []float64  `json:"gains"`
	Before  [3]float64 `json:"before"`
	After   [3]float64 `json:"after"`
	Support int        `json:"support"`
}
type investigationReply struct {
	revisionReply
	Report       *shared.Report      `json:"report,omitempty"`
	Verification *verificationResult `json:"verification,omitempty"`
	Plan         *interventionPlan   `json:"plan,omitempty"`
	Ratings      []int               `json:"ratings,omitempty"`
	Question     *collectiveReply    `json:"question,omitempty"`
	Step         *investigationStep  `json:"step,omitempty"`
	Result       *q.Result           `json:"result,omitempty"`
}

// A separate process holds the sensor tape. It has no answer key and
// discloses only the selected reading, once per independent origin.
type instrument struct {
	*collectivePeer
	model  experiment
	tape   []int
	used   map[int]bool
	log    words
	bank   *controlBank
	source *verificationSource
}

func (e experiment) validTape(values []int) bool {
	if len(values) != len(e.Tests) {
		return false
	}
	for i, v := range values {
		if v < -1 || v > 1 {
			return false
		}
		for j, f := range e.Tests[:i] {
			if f.Origin == e.Tests[i].Origin && values[j] != v {
				return false
			}
		}
	}
	return true
}

func (s *instrument) handle(c investigationCommand, out *investigationReply) error {
	verification := s.model.policy == "verify" || s.model.policy == "reference"
	if (c.Board != nil || c.Reference != nil) && (!verification || c.Op != "load") {
		return errInquiry
	}
	if c.Intervention != nil && (c.Op != "load" || !s.model.intervenes()) {
		return errInquiry
	}
	if c.Panels != nil && (s.model.policy == "" || c.Op != "load") {
		return errInquiry
	}
	switch c.Op {
	case "load":
		if verification {
			return s.loadVerification(c)
		}
		if s.model.intervenes() {
			if c.Panels != nil || c.Readings != nil {
				return errInquiry
			}
			return s.preload(c.Intervention)
		}
		if s.tape != nil || !s.model.validTape(c.Readings) {
			return errInquiry
		}
		if s.model.policy != "" {
			encode := encodePanels
			if s.model.paired() {
				encode = encodeCaptures
			}
			log, err := encode(c.Panels)
			if err != nil {
				return err
			}
			s.log = log
		}
		s.tape = slices.Clone(c.Readings)
		s.used = map[int]bool{}
		return nil
	case "join":
		if (s.tape == nil && s.source == nil) || c.Peers[1].ID() != s.public.ID() {
			return errInquiry
		}
		return s.joinBundle(c.collectiveCommand, sensorBundle(s.model.policy))
	case "receive":
		if s.stream == nil || c.Readings != nil {
			return errInquiry
		}
		f, err := s.stream.Open(s.remote, c.Packet)
		if err != nil {
			return err
		}
		if f.Kind != "say" || f.ReplyTo != "" {
			return errInquiry
		}
		if s.source != nil && s.tape == nil {
			return s.serveVerification(f, out)
		}
		if s.bank != nil && s.bank.stage < 3 {
			return s.control(f, out)
		}
		if s.log != nil {
			return s.sendLog(f, out)
		}
		if len(f.Tokens) != 3 {
			return errInquiry
		}
		i := int(f.Tokens[1]) - 1
		if i < 0 || i >= len(s.tape) || !slices.Equal(f.Tokens, s.model.question(i)) {
			return errInquiry
		}
		origin := s.model.Tests[i].Origin
		if s.used[origin] || len(s.used) >= s.model.Budget {
			return errInquiry
		}
		reply := words{reportFeature, uint16(i + 1), uint16(origin), uint16(s.tape[i] + 2)}
		if err := s.sign("refer", reply, f.ID, &out.collectiveReply); err != nil {
			return err
		}
		s.used[origin] = true
		out.Accepted = &f
		out.Root = s.stream.Root()
		return nil
	}
	return errInquiry
}

type investigator struct {
	revisionPeer
	model    experiment
	sensor   *collectivePeer
	inquiry  *q.Inquiry
	awaiting *stream.Frame
	plan     interventionPlan
	verifier *verificationState
}

func (p *investigator) ask(out *investigationReply) error {
	i := p.inquiry.Next()
	if i < 0 || p.awaiting != nil {
		return errInquiry
	}
	request := new(collectiveReply)
	if err := p.sensor.sign("say", p.model.question(i), "", request); err != nil {
		return err
	}
	p.awaiting = request.Frame
	out.Question = request
	return nil
}

// Require precisely the same conflicting reports in every run. There is
// no confirmed-record path in this command handler, even from the registry.
func (p *investigator) report(packet []byte, out *investigationReply) error {
	if p.inquiry != nil || p.awaiting != nil || p.upstream == nil || p.downstream == nil || p.sensor == nil || p.pending != nil {
		return errInquiry
	}
	f, err := p.upstream.stream.Open(p.upstream.remote, packet)
	if err != nil {
		return err
	}
	if f.Kind != "say" || f.ReplyTo != "" || !p.validRecord(f.Tokens) {
		return errInquiry
	}
	status, candidate := f.Tokens[3], int(f.Tokens[4])-1
	if p.identityFact == 0 {
		if status != initialEstimate || candidate != p.model.Original {
			return errInquiry
		}
		delta, err := p.observe(f.Tokens)
		if err != nil {
			return err
		}
		if err = p.publish(delta, &out.revisionReply); err != nil {
			return err
		}
	} else {
		if status != provisionalRecord || candidate != p.model.Rival {
			return errInquiry
		}
		p.inquiry, err = p.model.start()
		if err != nil {
			return err
		}
		if err = p.ask(out); err != nil {
			return err
		}
	}
	if err := p.upstream.sign("refer", words{rvReceipt}, f.ID, &out.collectiveReply); err != nil {
		return err
	}
	out.Accepted = &f
	out.Root = p.upstream.stream.Root()
	return nil
}

func (p *investigator) reading(packet []byte, out *investigationReply) error {
	if p.awaiting == nil || p.inquiry == nil {
		return errInquiry
	}
	f, err := p.sensor.stream.Open(p.sensor.remote, packet)
	if err != nil {
		return err
	}
	t := f.Tokens
	if f.Kind != "refer" || f.ReplyTo != p.awaiting.ID || len(t) != 4 || t[0] != reportFeature ||
		!slices.Equal(t[1:3], p.awaiting.Tokens[1:]) || t[3] < 1 || t[3] > 3 {
		return errInquiry
	}
	m := p.inquiry
	step := investigationStep{Index: m.Next(), Gains: m.Gains(), Before: m.Result().Prob, Answer: int(t[3]) - 2}
	if err = m.Observe(step.Answer); err != nil {
		return err
	}
	p.awaiting = nil
	result := m.Result()
	step.After, step.Support = result.Prob, result.Support
	out.Step = &step
	out.Accepted = &f
	out.Root = p.sensor.stream.Root()
	if m.Next() >= 0 {
		return p.ask(out)
	}
	out.Result = &result
	if result.Pick < 0 || result.Pick == p.model.Original {
		return nil
	}
	// A committed inference revises the local identity claim. Only the
	// existing disclosure ledger can decide which downstream fact changed.
	change, err := p.replaceIdentity(p.world.Candidates[result.Pick])
	if err != nil {
		return err
	}
	return p.publish(change, &out.revisionReply)
}

func (p *investigator) handle(c investigationCommand, out *investigationReply) error {
	if c.Board != nil || c.Reference != nil || c.Intervention != nil || c.Readings != nil || c.Panels != nil || len(c.Tokens) != 0 {
		return errInquiry
	}
	switch c.Op {
	case "join":
		if p.sensor != nil && (p.sensor.remote == c.Peers[0].ID() || p.sensor.remote == c.Peers[1].ID()) {
			return errInquiry
		}
		return p.join(c.revisionCommand)
	case "reference":
		return p.linkReference(c)
	case "connect":
		if p.model.policy == "verify" && (p.verifier == nil || c.Peers[1].ID() == p.verifier.peer.remote) {
			return errInquiry
		}
		if p.sensor != nil || p.upstream == nil || p.downstream == nil || c.Peers[0].ID() != p.core.public.ID() ||
			p.upstream.remote == c.Peers[1].ID() || p.downstream.remote == c.Peers[1].ID() {
			return errInquiry
		}
		link := *p.core
		if err := link.joinBundle(c.collectiveCommand, sensorBundle(p.model.policy)); err != nil {
			return err
		}
		p.sensor = &link
		if p.model.policy != "" {
			out.Question = new(collectiveReply)
			request := words{askLog}
			if p.model.policy == "verify" {
				request = words{askStations}
			}
			if p.model.intervenes() {
				request = sweepRequest(p.model.policy)
			}
			if err := p.sensor.sign("say", request, "", out.Question); err != nil {
				return err
			}
			p.awaiting = out.Question.Frame
		}
		return nil
	case "calibrate":
		if p.model.policy == "verify" {
			return p.verificationReply(c.Packet, out)
		}
		if p.model.intervenes() {
			return p.controlReply(c.Packet, out)
		}
		return p.calibrateFrom(c.Packet, out)
	case "ack", "retry", "status":
		return p.revisionPeer.handle(c.revisionCommand, &out.revisionReply)
	case "receive":
		return p.report(c.Packet, out)
	case "reading":
		return p.reading(c.Packet, out)
	}
	return errInquiry
}

func runInvestigation(isSensor bool, policy string) {
	core, err := newCollectivePeer()
	model := experiment{policy: policy}
	raw := investigationModel
	if model.paired() || model.intervenes() || policy == "verify" || policy == "reference" {
		raw = sharedModel
	}
	if err != nil || json.Unmarshal(raw, &model) != nil {
		return
	}
	sensor := instrument{collectivePeer: core, model: model}
	atlas := investigator{revisionPeer: revisionPeer{id: -1, core: core}, model: model}
	if !isSensor && (json.Unmarshal(revisionWorld, &atlas.world) != nil || atlas.setup(1) != nil) {
		return
	}
	enc := json.NewEncoder(os.Stdout)
	hello := revisionReply{System: runtime.GOOS, Arch: runtime.GOARCH}
	hello.Public, hello.Author = &core.public, core.public.ID()
	if enc.Encode(hello) != nil {
		return
	}
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	for {
		var c investigationCommand
		if dec.Decode(&c) != nil {
			return
		}
		var out investigationReply
		if isSensor {
			err = sensor.handle(c, &out)
		} else {
			err = atlas.handle(c, &out)
		}
		if err != nil {
			out = investigationReply{}
			out.Error = err.Error()
		} else if !isSensor {
			out.State = atlas.snapshot()
		}
		if enc.Encode(out) != nil {
			return
		}
	}
}
