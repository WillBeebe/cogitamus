// Epistemic trust uses five separate pairwise streams. A public key identifies
// the speaker. The observation's origin is a declared, fallible attribution.
package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"

	t "github.com/WillBeebe/cogitamus/lab/trust"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

//go:embed trust-vocabulary.json
var trustVocabulary []byte

const (
	calibration = 80
	scored      = 80
	askTrust    = 451
	reportTrust = 452
)

var errTrust = errors.New("invalid trust exchange, evidence or phase")

func trustBundle() string {
	return nex.Hash([]string{"cogitamus/trust/v1;451=ask(case,role,speaker,origin);452=report(case,role,speaker,origin,name)", string(trustVocabulary)})
}

// Scenario has no labels or unused answers. The first two invitations are
// fixed by the test. Only the mind can issue a third, based on both replies.
type scenario struct {
	Number  int            `json:"number"`
	Topic   int            `json:"topic"`
	Initial [2]int         `json:"initial"`
	Origins [t.Sources]int `json:"origins"`
}

func (s scenario) valid() bool {
	if s.Number < 1 || s.Number > calibration+scored || s.Topic < 0 || s.Topic >= t.Topics ||
		s.Initial[0] == s.Initial[1] {
		return false
	}
	for _, i := range s.Initial {
		if i < 0 || i >= t.Sources {
			return false
		}
	}
	for _, origin := range s.Origins {
		if origin < 0 || origin >= t.Sources || s.Origins[origin] != origin {
			return false
		}
	}
	return true
}

func (s scenario) question(i int) words {
	return words{askTrust, uint16(s.Number), uint16(s.Topic + 1), uint16(i + 1), uint16(s.Origins[i] + 1)}
}

func trustAnswer(q words, value int) words {
	return append(append(words{reportTrust}, q[1:]...), uint16(value+1))
}

type trustCommand struct {
	collectiveCommand
	Session *scenario `json:"session,omitempty"`
	Index   int       `json:"index"`
	Value   *int      `json:"value,omitempty"` // only for calibration feedback or a witness's fixture
}

type decision struct {
	t.Plan
	Reports []t.Claim                    `json:"reports"`
	Rates   [t.Topics][t.Sources]float64 `json:"rates"`
	Before  t.Verdict                    `json:"before"`
	After   t.Verdict                    `json:"after"`
}

type trustReply struct {
	collectiveReply
	System   string    `json:"system,omitempty"`
	Arch     string    `json:"arch,omitempty"`
	Ask      *int      `json:"ask,omitempty"`
	Decision *decision `json:"decision,omitempty"`
}

type trustLearner struct {
	identity  *collectivePeer
	calls     [t.Sources]*collectivePeer
	model     t.Model
	current   scenario
	finished  int
	pending   *stream.Frame
	requested int
	result    decision
}

func (l *trustLearner) join(cmd trustCommand) error {
	i := cmd.Index
	if i < 0 || i >= t.Sources || l.calls[i] != nil || cmd.Peers[0].ID() != l.identity.public.ID() {
		return errTrust
	}
	link := *l.identity
	if err := link.joinBundle(cmd.collectiveCommand, trustBundle()); err != nil {
		return err
	}
	for _, other := range l.calls {
		if other != nil && other.remote == link.remote {
			return errTrust
		}
	}
	l.calls[i] = &link
	return nil
}

func (l *trustLearner) request(i int, out *trustReply) error {
	if l.pending != nil || len(l.result.Reports) >= 3 {
		return errTrust
	}
	err := l.calls[i].sign("say", l.current.question(i), "", &out.collectiveReply)
	if err == nil {
		l.pending, l.requested, out.Ask = out.Frame, i, &i
	}
	return err
}

func (l *trustLearner) begin(s *scenario, out *trustReply) error {
	if s == nil || !s.valid() || s.Number != l.finished+1 || l.current.Number != l.finished || l.pending != nil {
		return errTrust
	}
	for _, c := range l.calls {
		if c == nil {
			return errTrust
		}
	}
	l.current = *s
	l.result = decision{Plan: t.Plan{Next: -1}}
	return l.request(s.Initial[0], out)
}

func (l *trustLearner) receive(packet []byte, out *trustReply) error {
	if l.pending == nil {
		return errTrust
	}
	i, s := l.requested, l.current
	link := l.calls[i]
	f, err := link.stream.Open(link.remote, packet)
	if err != nil {
		return err
	}
	if f.Kind != "refer" || f.ReplyTo != l.pending.ID || len(f.Tokens) != 6 || f.Tokens[5] < 1 || f.Tokens[5] > t.Choices {
		return errTrust
	}
	value := int(f.Tokens[5]) - 1
	if !slices.Equal(f.Tokens, trustAnswer(s.question(i), value)) {
		return errTrust
	}
	out.Root = link.stream.Root()
	l.pending = nil
	d := &l.result
	d.Reports = append(d.Reports, t.Claim{Speaker: i, Origin: s.Origins[i], Value: value})
	switch len(d.Reports) {
	case 1:
		return l.request(s.Initial[1], out)
	case 2:
		d.Before, err = l.model.Resolve(s.Topic, d.Reports, t.Learned)
		if err != nil {
			return err
		}
		if s.Number > calibration {
			d.Plan, err = l.model.Decide(s.Topic, s.Origins, t.Pair(d.Reports), t.Learned)
			if err != nil {
				return err
			}
			if d.Next >= 0 {
				return l.request(d.Next, out)
			}
		}
	}
	d.After, err = l.model.Resolve(s.Topic, d.Reports, t.Learned)
	if err != nil {
		return err
	}
	for role := range d.Rates {
		for source := range d.Rates[role] {
			d.Rates[role][source] = l.model.Rate(role, source)
		}
	}
	out.Decision = d
	if s.Number > calibration {
		l.finished++
	}
	return nil
}

func (l *trustLearner) handle(cmd trustCommand, out *trustReply) error {
	if cmd.Op != "verify" && cmd.Value != nil {
		return errTrust
	}
	switch cmd.Op {
	case "join":
		return l.join(cmd)
	case "case":
		return l.begin(cmd.Session, out)
	case "receive":
		return l.receive(cmd.Packet, out)
	case "verify":
		if l.current.Number != l.finished+1 || l.finished >= calibration || cmd.Value == nil ||
			l.pending != nil || len(l.result.Reports) != 2 {
			return errTrust
		}
		if err := l.model.Learn(l.current.Topic, l.result.Reports, *cmd.Value); err != nil {
			return err
		}
		l.finished++
		return nil
	}
	return errTrust
}

// A witness is given its single answer for the current scene and nothing
// about other reports or the true answer. Each fixture can be used once.
type trustWitness struct {
	*collectivePeer
	index int
	last  int
}

func (w *trustWitness) handle(cmd trustCommand, out *trustReply) error {
	if cmd.Op == "join" && cmd.Index >= 0 && cmd.Index < t.Sources && cmd.Peers[1].ID() == w.public.ID() {
		if err := w.joinBundle(cmd.collectiveCommand, trustBundle()); err != nil {
			return err
		}
		w.index = cmd.Index
		return nil
	}
	if cmd.Op != "answer" || w.stream == nil || cmd.Value == nil || *cmd.Value < 0 || *cmd.Value >= t.Choices {
		return errTrust
	}
	f, err := w.stream.Open(w.remote, cmd.Packet)
	if err != nil {
		return err
	}
	q := f.Tokens
	if f.Kind != "say" || f.ReplyTo != "" || len(q) != 5 || q[0] != askTrust || int(q[1]) <= w.last ||
		q[1] > calibration+scored || q[2] < 1 || q[2] > t.Topics || int(q[3]) != w.index+1 ||
		q[4] < 1 || q[4] > t.Sources || int(q[4]) != cmd.Index+1 {
		return errTrust
	}
	if err = w.sign("refer", trustAnswer(q, *cmd.Value), f.ID, &out.collectiveReply); err != nil {
		return err
	}
	w.last = int(q[1])
	out.Root = w.stream.Root()
	return nil
}

func runTrust(learner bool) {
	enc := json.NewEncoder(os.Stdout)
	core, err := newCollectivePeer()
	if err != nil {
		enc.Encode(collectiveReply{Error: err.Error()})
		return
	}
	handler := (&trustWitness{collectivePeer: core}).handle
	if learner {
		handler = (&trustLearner{identity: core}).handle
	}
	hello := trustReply{System: runtime.GOOS, Arch: runtime.GOARCH}
	hello.Author, hello.Public = core.public.ID(), &core.public
	if enc.Encode(hello) != nil {
		return
	}
	dec := json.NewDecoder(os.Stdin)
	for {
		var cmd trustCommand
		var out trustReply
		if dec.Decode(&cmd) != nil {
			return
		}
		if err := handler(cmd, &out); err != nil {
			out = trustReply{collectiveReply: collectiveReply{Error: err.Error()}}
		}
		if enc.Encode(out) != nil {
			return
		}
	}
}
