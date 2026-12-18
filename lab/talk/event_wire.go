package main

import (
	"encoding/json"
	"errors"
	"os"
	"slices"

	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	evAsk    uint16 = 431
	evReport uint16 = 432
)

func eventBundle() string {
	return nex.Hash("cogitamus/events/v1;431=ask(item,actor,role);432=reply(scope,count,claims);401..405=relation,hold,plan,cancel,give;claim=(op,status,actor,item,target,role,time);names=length+ASCII;1=possible,2=reported;max=12")
}

func (key topic) tokens() words {
	return appendName(appendName(appendName(nil, key.Item), key.Actor), key.Role)
}

func (s statement) tokens() words {
	t := words{s.Op, s.Status}
	for _, field := range []string{s.Actor, s.Item, s.Target, s.Role, s.When} {
		t = appendName(t, field)
	}
	return t
}

func readFields(t words, fields ...*string) (words, error) {
	for _, field := range fields {
		var err error
		*field, t, err = takeName(t, true)
		if err != nil {
			return nil, err
		}
	}
	return t, nil
}

func readStatement(t words) (statement, words, error) {
	if len(t) < 2 || t[1] != reported && t[1] != possible {
		return statement{}, nil, errEvent
	}
	s := statement{Op: t[0], Status: t[1]}
	rest, err := readFields(t[2:], &s.Actor, &s.Item, &s.Target, &s.Role, &s.When)
	return s, rest, err
}

type eventReply struct {
	collectiveReply
	Answer     *eventAnswer      `json:"answer,omitempty"`
	Initiative *initiativeResult `json:"initiative,omitempty"`
	Changed    bool              `json:"changed,omitempty"`
}

type eventPeer struct {
	*collectivePeer
	events    eventMind
	pending   *stream.Frame
	requested topic
	agenda    *agenda
}

func (p *eventPeer) receiveEvent(packet []byte, out *eventReply) error {
	frame, err := p.stream.Open(p.remote, packet)
	if err != nil {
		return err
	}
	out.Accepted = &frame
	t := frame.Tokens
	if len(t) < 4 {
		return errEvent
	}
	var key topic
	rest, err := readFields(t[1:], &key.Item, &key.Actor, &key.Role)
	if err != nil || !(key.Item != "" && key.Actor == "" && key.Role == "" || key.Item == "" && key.Actor != "" && key.Role != "") {
		return errEvent
	}
	if t[0] == evAsk && frame.Kind == "say" && frame.ReplyTo == "" && len(rest) == 0 {
		// Signed, direct evidence only. The answer never includes a peer's own
		// observation reflected back as independent corroboration.
		reports := p.events.own[key]
		reply := append(words{evReport}, key.tokens()...)
		reply = append(reply, uint16(len(reports)))
		for _, r := range reports {
			reply = append(reply, r.tokens()...)
		}
		return p.sign("refer", reply, frame.ID, &out.collectiveReply)
	}
	if t[0] != evReport || frame.Kind != "refer" || p.pending == nil || frame.ReplyTo != p.pending.ID || key != p.requested ||
		len(rest) == 0 || rest[0] > maxReports {
		return errEvent
	}
	count := int(rest[0])
	rest = rest[1:]
	claims := make([]observation, 0, count)
	for range count {
		s, tail, err := readStatement(rest)
		if err != nil || !s.validReport() || s.topic() != key {
			return errEvent
		}
		claim := observation{s, factSource{Author: frame.Sender, Frame: frame.ID}}
		if slices.Contains(claims, claim) {
			return errEvent
		}
		claims = append(claims, claim)
		rest = tail
	}
	if len(rest) != 0 {
		return errEvent
	}
	// Retransmission uses fresh frame IDs. Compare report contents so a
	// changed participant or a withdrawal invalidates a prior clarification.
	if !slices.EqualFunc(p.events.imported[key], claims, func(a, b observation) bool {
		return a.statement == b.statement
	}) {
		p.events.identity = nil
	}
	// Commit an entire verified topic at once. An empty snapshot withdraws
	// that sender's claims, while local observations remain independent.
	if count == 0 {
		delete(p.events.imported, key)
	} else {
		p.events.imported[key] = claims
	}
	p.pending = nil
	if p.agenda != nil && p.agenda.refreshing {
		p.agenda.asked[key] = true
		p.agenda.next = topic{}
		return nil
	}
	p.events.asked[key] = true
	p.events.next = topic{}
	p.events.last = nil
	return nil
}

func (p *eventPeer) executeEvent(c collectiveCommand) (out eventReply) {
	var err error
	switch c.Op {
	case "join":
		err = p.joinBundle(c, eventBundle())
	case "local":
		var s statement
		var rest words
		s, rest, err = readStatement(c.Tokens)
		if err != nil || len(rest) > 0 || p.pending != nil || (p.agenda != nil && p.agenda.refreshing) {
			err = errEvent
			break
		}
		if p.agenda != nil {
			a, changed := p.agenda.local(&p.events, s, p.public.ID())
			out.Answer, out.Changed = &a, changed
			break
		}
		a := p.events.local(s, p.public.ID())
		out.Answer = &a
	case "scan", "advance", "offline", "intentions":
		if p.agenda == nil || p.pending != nil {
			err = errEvent
			break
		}
		out.Initiative, err = p.agenda.run(&p.events, c.Op)
	case "request":
		key := p.events.next
		if p.agenda != nil && p.agenda.refreshing {
			key = p.agenda.next
		}
		if key == (topic{}) || p.stream == nil || p.pending != nil || len(c.Tokens) > 0 {
			err = errEvent
			break
		}
		if _, ok := p.events.imported[key]; !ok && len(p.events.imported) >= capacity {
			err = errors.New("peer memory full")
			break
		}
		err = p.sign("say", append(words{evAsk}, key.tokens()...), "", &out.collectiveReply)
		if err == nil {
			p.pending, p.requested = out.Frame, key
		}
	case "receive":
		if p.stream == nil {
			err = errEvent
			break
		}
		err = p.receiveEvent(c.Packet, &out)
	case "resume":
		if p.pending != nil || p.events.query.Op == 0 || (p.agenda != nil && p.agenda.refreshing) {
			err = errEvent
			break
		}
		a := p.events.resolve()
		if p.agenda != nil && a.Question.Op == evDone && a.State == "matched" {
			p.agenda.qualify(&p.events, &a)
		}
		out.Answer = &a
	case "forget-peer":
		if p.pending != nil {
			err = errEvent
			break
		}
		clear(p.events.imported)
		p.events.clearContext()
		if p.agenda != nil {
			p.agenda.forget(&p.events)
		}
	default:
		err = errEvent
	}
	if p.stream != nil {
		out.Root = p.stream.Root()
	}
	if err != nil {
		out.Error = err.Error()
	}
	return out
}

func runEventPeer(initiative bool) {
	out := json.NewEncoder(os.Stdout)
	core, err := newCollectivePeer()
	if err != nil {
		out.Encode(collectiveReply{Error: err.Error()})
		return
	}
	p := eventPeer{collectivePeer: core, events: newEventMind()}
	if initiative {
		p.agenda = &agenda{}
	}
	if out.Encode(collectiveReply{Public: &p.public, Author: p.public.ID()}) != nil {
		return
	}
	in := json.NewDecoder(os.Stdin)
	for {
		var c collectiveCommand
		if in.Decode(&c) != nil || out.Encode(p.executeEvent(c)) != nil {
			return
		}
	}
}
