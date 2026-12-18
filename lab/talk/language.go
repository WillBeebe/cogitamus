// The open-name dialogue experiment uses its own Fari vocabulary. Claims
// retain their source and whether the speaker qualified them as uncertain.
package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	lLearn    uint16 = 301
	lCorrect  uint16 = 302
	lWhere    uint16 = 303
	lCheck    uint16 = 304
	lWhy      uint16 = 305
	lChoose   uint16 = 306
	lWithdraw uint16 = 307
	lRepeat   uint16 = 308
	lHello    uint16 = 309
	lHelp     uint16 = 310
	lThanks   uint16 = 311
	lRetry    uint16 = 312
	lVerify   uint16 = 313
	lClear    uint16 = 314
	lRequest  uint16 = 321
	lReport   uint16 = 322
	lUnknown  uint16 = 323
	possible  uint16 = 1
	reported  uint16 = 2
)

var namePattern = regexp.MustCompile("^[a-z0-9]+(?:[-'][a-z0-9]+)*(?: [a-z0-9]+(?:[-'][a-z0-9]+)*)*$")

func languageBundle() string {
	return nex.Hash("cogitamus/open-name/v1;321=request/name;322=report/status/name/name;323=unknown/name;name=length(1..48),ASCII;status=1:possible,2:reported")
}

func validName(s string) bool {
	return len(s) <= 48 && len(strings.Fields(s)) <= 6 && namePattern.MatchString(s)
}

func appendName(t words, name string) words {
	t = append(t, uint16(len(name)))
	for _, c := range []byte(name) {
		t = append(t, uint16(c))
	}
	return t
}

// A zero length is permitted only for local pronoun resolution. Wire names
// always contain their literal spelling; there is no shared name-ID table.
func takeName(t words, allowEmpty bool) (string, words, error) {
	if len(t) == 0 || int(t[0]) > len(t)-1 || t[0] > 48 {
		return "", nil, errors.New("invalid name length")
	}
	n := int(t[0])
	raw := make([]byte, n)
	for i, v := range t[1 : 1+n] {
		if v > 127 {
			return "", nil, errors.New("non-ASCII name symbol")
		}
		raw[i] = byte(v)
	}
	name := string(raw)
	if !validName(name) && !(allowEmpty && n == 0) {
		return "", nil, errors.New("invalid name")
	}
	return name, t[1+n:], nil
}

type belief struct {
	Item   string     `json:"item"`
	Place  string     `json:"place"`
	Status uint16     `json:"status"`
	Source factSource `json:"source"`
}

type languageAnswer struct {
	State      string   `json:"state"`
	Subject    string   `json:"subject,omitempty"`
	Path       []string `json:"path,omitempty"`
	Evidence   []belief `json:"evidence,omitempty"`
	Options    []string `json:"options,omitempty"`
	At         string   `json:"at,omitempty"`
	Kind       string   `json:"kind,omitempty"`
	QueryPlace string   `json:"query_place,omitempty"`
	Share      bool     `json:"requestable"`
}

type languageReply struct {
	collectiveReply
	Answer *languageAnswer `json:"answer,omitempty"`
	Known  []string        `json:"known,omitempty"`
}

type languagePeer struct {
	key                        nex.Identity
	pub                        nex.Public
	remote                     string
	stream                     *stream.Stream
	local, imported, dismissed map[string]belief
	focus, wanted              string
	pending                    *languageAnswer
	last                       *languageAnswer
	request                    *stream.Frame
	requested                  string
}

func newLanguagePeer() (*languagePeer, error) {
	key, err := nex.NewIdentity()
	if err != nil {
		return nil, err
	}
	pub, err := key.Public()
	if err != nil {
		return nil, err
	}
	return &languagePeer{key: key, pub: pub, local: make(map[string]belief),
		imported: make(map[string]belief), dismissed: make(map[string]belief)}, nil
}

func (p *languagePeer) active(item string) []belief {
	var claims []belief
	if b, ok := p.local[item]; ok {
		claims = append(claims, b)
	}
	if b, ok := p.imported[item]; ok {
		// A clarification dismisses only the content of the particular
		// contradictory observation the user saw. A changed report reopens it.
		old := p.dismissed[item]
		if old.Place != b.Place || old.Status != b.Status || old.Source.Author != b.Source.Author {
			claims = append(claims, b)
		}
	}
	return claims
}

func (p *languagePeer) knownNames() []string {
	known := make(map[string]bool)
	for _, table := range []map[string]belief{p.local, p.imported} {
		for k, b := range table {
			known[k], known[b.Place] = true, true
		}
	}
	names := make([]string, 0, len(known))
	for n := range known {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

func (p *languagePeer) candidates(name string) []string {
	known := p.knownNames()
	if slices.Contains(known, name) {
		return []string{name}
	}
	var choices []string
	for _, n := range known {
		if strings.HasSuffix(n, " "+name) {
			choices = append(choices, n)
		}
	}
	slices.Sort(choices)
	if len(choices) == 0 {
		return []string{name}
	}
	return choices
}

func (p *languagePeer) resolve(subject string, check bool) languageAnswer {
	if subject == "" {
		subject = p.focus
	}
	if subject == "" {
		return languageAnswer{State: "need-subject"}
	}
	choices := p.candidates(subject)
	if len(choices) > 1 {
		a := languageAnswer{State: "ambiguous", Subject: subject, Options: choices}
		p.pending = &a
		return a
	}
	subject = choices[0]
	p.focus = subject
	a := languageAnswer{State: "unknown", Subject: subject, Path: []string{subject}, Share: true}
	seen := map[string]bool{subject: true}
	item := subject
	for {
		claims := p.active(item)
		if len(claims) == 0 {
			p.wanted = item
			if check {
				p.wanted = subject
			}
			return a
		}
		a.Evidence = append(a.Evidence, claims...)
		places := []string{}
		strong := false
		for _, b := range claims {
			if !slices.Contains(places, b.Place) {
				places = append(places, b.Place)
			}
			if b.Status == reported {
				strong = true
			}
		}
		if len(places) > 1 {
			slices.Sort(places)
			a.State, a.At, a.Options = "conflict", item, places
			p.wanted = item
			if check {
				p.wanted = subject
			}
			p.pending = &a
			return a
		}
		place := places[0]
		if seen[place] {
			a.State, a.At, a.Share = "cycle", item, false
			return a
		}
		seen[place] = true
		if !strong || a.State == "possible" {
			a.State = "possible"
		} else {
			a.State = "reported"
		}
		a.Path = append(a.Path, place)
		item = place
	}
}

func (p *languagePeer) record(item, place string, status uint16, correction bool) (languageAnswer, error) {
	if item == "" {
		item = p.focus
	}
	if item == "" {
		return languageAnswer{State: "need-subject"}, nil
	}
	if item == place {
		return languageAnswer{State: "cycle", Subject: item, At: item}, nil
	}
	if status != possible && status != reported {
		return languageAnswer{}, errors.New("invalid certainty status")
	}
	if _, ok := p.local[item]; !ok && len(p.local) >= capacity {
		return languageAnswer{}, errors.New("local memory full")
	}
	p.local[item] = belief{Item: item, Place: place, Status: status, Source: factSource{Author: p.pub.ID()}}
	delete(p.dismissed, item)
	if other, ok := p.imported[item]; correction && ok && status == reported && other.Place != place {
		p.dismissed[item] = other
	}
	p.focus = item
	a := p.resolve(item, false)
	if a.State != "conflict" && a.State != "cycle" {
		a.State = "recorded"
		a.Path = []string{item, place}
		a.Evidence = []belief{p.local[item]}
	}
	a.Share = false
	p.wanted = ""
	return a, nil
}

func (p *languagePeer) utter(t words) (languageAnswer, error) {
	bad := errors.New("invalid local utterance")
	if len(t) == 0 {
		return languageAnswer{}, bad
	}
	op := t[0]
	old := p.pending
	p.pending = nil
	p.wanted = ""
	if len(t) == 1 {
		switch op {
		case lWhy, lRepeat:
			if p.last == nil {
				return languageAnswer{State: "no-answer"}, nil
			}
			a := *p.last
			a.Share = false
			if op == lWhy {
				a.Kind = "why"
			}
			p.pending = old
			return a, nil
		case lHello:
			return languageAnswer{State: "hello"}, nil
		case lHelp:
			return languageAnswer{State: "help"}, nil
		case lThanks:
			return languageAnswer{State: "thanks"}, nil
		case lRetry:
			p.pending = old
			return languageAnswer{State: "retry"}, nil
		case lClear:
			clear(p.local)
			clear(p.imported)
			clear(p.dismissed)
			p.focus = ""
			return languageAnswer{State: "cleared"}, nil
		}
	}
	t = t[1:]
	if op == lLearn || op == lCorrect {
		if len(t) == 0 {
			return languageAnswer{}, bad
		}
		status := t[0]
		item, rest, err := takeName(t[1:], true)
		if err != nil {
			return languageAnswer{}, err
		}
		place, rest, err := takeName(rest, false)
		if err != nil || len(rest) != 0 {
			return languageAnswer{}, bad
		}
		return p.record(item, place, status, op == lCorrect)
	}
	if op == lVerify {
		item, rest, err := takeName(t, true)
		if err != nil {
			return languageAnswer{}, err
		}
		place, rest, err := takeName(rest, false)
		if err != nil || len(rest) != 0 {
			return languageAnswer{}, bad
		}
		a := p.resolve(item, false)
		a.QueryPlace = place
		if p.pending != nil {
			p.pending.QueryPlace = place
		}
		return a, nil
	}
	item, rest, err := takeName(t, true)
	if err != nil || len(rest) != 0 {
		return languageAnswer{}, bad
	}
	switch op {
	case lWhere, lCheck:
		return p.resolve(item, op == lCheck), nil
	case lWithdraw:
		if item == "" {
			item = p.focus
		}
		if item == "" {
			return languageAnswer{State: "need-subject"}, nil
		}
		delete(p.local, item)
		delete(p.dismissed, item)
		return languageAnswer{State: "withdrawn", Subject: item}, nil
	case lChoose:
		if old == nil || !slices.Contains(old.Options, item) {
			p.pending = old
			return languageAnswer{State: "retry"}, nil
		}
		if old.State == "ambiguous" {
			a := p.resolve(item, false)
			a.QueryPlace = old.QueryPlace
			if p.pending != nil {
				p.pending.QueryPlace = old.QueryPlace
			}
			return a, nil
		}
		if old.State == "conflict" {
			if _, err := p.record(old.At, item, reported, true); err != nil {
				return languageAnswer{}, err
			}
			a := p.resolve(old.Subject, false)
			a.QueryPlace = old.QueryPlace
			if p.pending != nil {
				p.pending.QueryPlace = old.QueryPlace
			}
			return a, nil
		}
	}
	return languageAnswer{}, bad
}

func (p *languagePeer) sign(kind string, t words, ref string, out *languageReply) error {
	packet, frame, err := signFari(p.stream, p.key, p.pub, kind, t, ref)
	if err == nil {
		out.Packet, out.Frame = packet, &frame
	}
	return err
}

func (p *languagePeer) receive(packet []byte, out *languageReply) error {
	frame, err := p.stream.Open(p.remote, packet)
	if err != nil {
		return err
	}
	out.Accepted = &frame
	t := frame.Tokens
	if frame.Kind == "say" && len(t) > 1 && t[0] == lRequest {
		name, rest, err := takeName(t[1:], false)
		if err != nil || len(rest) != 0 {
			return errors.New("invalid request")
		}
		if b, ok := p.local[name]; ok {
			return p.sign("refer", appendName(appendName(words{lReport, b.Status}, name), b.Place), frame.ID, out)
		}
		return p.sign("refer", appendName(words{lUnknown}, name), frame.ID, out)
	}
	if frame.Kind != "refer" || p.request == nil || frame.ReplyTo != p.request.ID || len(t) < 2 {
		return errors.New("unexpected response")
	}
	op := t[0]
	status := uint16(0)
	t = t[1:]
	if op == lReport {
		if len(t) == 0 || (t[0] != possible && t[0] != reported) {
			return errors.New("invalid report status")
		}
		status, t = t[0], t[1:]
	}
	name, rest, err := takeName(t, false)
	if err != nil || name != p.requested {
		return errors.New("response does not answer requested name")
	}
	if op == lUnknown && len(rest) == 0 {
		delete(p.imported, name)
		delete(p.dismissed, name)
	} else if op == lReport {
		place, rest, err := takeName(rest, false)
		if err != nil || len(rest) != 0 || place == name {
			return errors.New("invalid location report")
		}
		if _, ok := p.imported[name]; !ok && len(p.imported) >= capacity {
			return errors.New("imported memory full")
		}
		p.imported[name] = belief{Item: name, Place: place, Status: status, Source: factSource{Author: frame.Sender, Frame: frame.ID}}
	} else {
		return errors.New("invalid response")
	}
	p.request, p.last, p.pending = nil, nil, nil
	return nil
}

func (p *languagePeer) execute(c collectiveCommand) (out languageReply) {
	var err error
	switch c.Op {
	case "join":
		if p.stream != nil || c.Peers[0].ID() == c.Peers[1].ID() {
			err = errors.New("expected new call")
			break
		}
		switch p.pub.ID() {
		case c.Peers[0].ID():
			p.remote = c.Peers[1].ID()
		case c.Peers[1].ID():
			p.remote = c.Peers[0].ID()
		default:
			err = errors.New("local key not pinned")
		}
		if err == nil {
			p.stream, err = stream.NewV1(c.Call, languageBundle(), c.Peers[0], c.Peers[1])
		}
	case "local":
		var a languageAnswer
		a, err = p.utter(c.Tokens)
		if err == nil {
			out.Answer = &a
			out.Known = p.knownNames()
			if !slices.Contains([]string{"retry", "hello", "thanks", "help"}, a.State) && a.Kind != "why" && c.Tokens[0] != lRepeat {
				p.last = &a
			}
		}
	case "request":
		if p.stream == nil || p.request != nil || !validName(p.wanted) || len(c.Tokens) != 0 {
			err = errors.New("ask a location question before requesting a fact")
		} else if err = p.sign("say", appendName(words{lRequest}, p.wanted), "", &out); err == nil {
			p.request, p.requested = out.Frame, p.wanted
		}
	case "receive":
		if p.stream == nil {
			err = errors.New("not connected")
		} else {
			err = p.receive(c.Packet, &out)
		}
	case "forget-peer":
		clear(p.imported)
		clear(p.dismissed)
		p.last, p.pending = nil, nil
		p.wanted = ""
	default:
		err = errors.New("unknown language operation")
	}
	if p.stream != nil {
		out.Root = p.stream.Root()
	}
	if err != nil {
		out.Error = err.Error()
	}
	return out
}

func runLanguagePeer() {
	out := json.NewEncoder(os.Stdout)
	p, err := newLanguagePeer()
	if err != nil {
		out.Encode(collectiveReply{Error: err.Error()})
		return
	}
	if out.Encode(collectiveReply{Public: &p.pub, Author: p.pub.ID()}) != nil {
		return
	}
	in := json.NewDecoder(os.Stdin)
	for {
		var c collectiveCommand
		if err := in.Decode(&c); err != nil {
			if err != io.EOF {
				out.Encode(collectiveReply{Error: err.Error()})
			}
			return
		}
		if out.Encode(p.execute(c)) != nil {
			return
		}
	}
}
