// Each peer runs in a separate process. Only signed Fari envelopes travel
// between peers; the relay never computes facts, routes or explanations.
package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/WillBeebe/fari/wire/score"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

//go:embed collective-vocabulary.json
var collectiveVocabulary []byte

const (
	requestFact uint16 = 201
	reportFact  uint16 = 202
	noFact      uint16 = 203
)

type factSource struct {
	Author string `json:"author"`
	Frame  string `json:"frame,omitempty"`
}

type evidence struct {
	Item   uint16     `json:"item"`
	Place  uint16     `json:"place"`
	Source factSource `json:"source"`
}

type collectiveCommand struct {
	Op     string        `json:"op"`
	Call   string        `json:"call,omitempty"`
	Peers  [2]nex.Public `json:"peers,omitempty"`
	Tokens words         `json:"tokens,omitempty"`
	Packet []byte        `json:"packet,omitempty"`
}

type collectiveReply struct {
	Public   *nex.Public   `json:"public,omitempty"`
	Author   string        `json:"author,omitempty"`
	Packet   []byte        `json:"packet,omitempty"`
	Frame    *stream.Frame `json:"frame,omitempty"`
	Accepted *stream.Frame `json:"accepted,omitempty"`
	Tokens   words         `json:"tokens,omitempty"`
	Evidence []evidence    `json:"evidence,omitempty"`
	Root     string        `json:"root,omitempty"`
	Error    string        `json:"error,omitempty"`
}

type collectivePeer struct {
	key     nex.Identity
	public  nex.Public
	remote  string
	stream  *stream.Stream
	mind    mind
	sources map[uint16]factSource
	request *stream.Frame
	wanted  uint16 // unresolved end of the last local location query
}

func newCollectivePeer() (*collectivePeer, error) {
	key, err := nex.NewIdentity()
	if err != nil {
		return nil, err
	}
	pub, err := key.Public()
	if err != nil {
		return nil, err
	}
	return &collectivePeer{key: key, public: pub, mind: newMind(), sources: make(map[uint16]factSource)}, nil
}

func validEntity(id uint16) bool {
	var labels []string
	if err := json.Unmarshal(collectiveVocabulary, &labels); err != nil {
		panic(err)
	}
	return id >= firstID && int(id-firstID) < len(labels)
}

func collectiveBundle() string {
	return nex.Hash([]string{"cogitamus/collective/v1;201=request;202=report;203=unknown", string(collectiveVocabulary)})
}

func (p *collectivePeer) join(c collectiveCommand) error {
	return p.joinBundle(c, collectiveBundle())
}

func (p *collectivePeer) joinBundle(c collectiveCommand, bundle string) error {
	if p.stream != nil || c.Peers[0].ID() == c.Peers[1].ID() {
		return errors.New("expected a new two-peer call")
	}
	switch p.public.ID() {
	case c.Peers[0].ID():
		p.remote = c.Peers[1].ID()
	case c.Peers[1].ID():
		p.remote = c.Peers[0].ID()
	default:
		return errors.New("local identity is not pinned")
	}
	s, err := stream.NewV1(c.Call, bundle, c.Peers[0], c.Peers[1])
	p.stream = s
	return err
}

func (p *collectivePeer) sign(kind string, tokens words, ref string, out *collectiveReply) error {
	packet, frame, err := signFari(p.stream, p.key, p.public, kind, tokens, ref)
	if err == nil {
		out.Packet, out.Frame = packet, &frame
	}
	return err
}

func signFari(s *stream.Stream, key nex.Identity, pub nex.Public, kind string, tokens words, ref string) ([]byte, stream.Frame, error) {
	var wav bytes.Buffer
	if err := score.WriteTokens(&wav, tokens); err != nil {
		return nil, stream.Frame{}, err
	}
	decoded, err := score.ReadTokens(&wav)
	if err != nil {
		return nil, stream.Frame{}, err
	}
	if !slices.Equal(decoded, tokens) {
		return nil, stream.Frame{}, errors.New("Fari score mismatch")
	}
	return s.SignAs(pub.ID(), key, kind, decoded, ref)
}

func (p *collectivePeer) local(tokens words, out *collectiveReply) error {
	if len(tokens) == 0 {
		return errors.New("missing local utterance")
	}
	switch tokens[0] {
	case 1:
		if len(tokens) != 3 || !validEntity(tokens[1]) || !validEntity(tokens[2]) {
			return errors.New("expected known subject and location")
		}
		out.Tokens = p.mind.answer(stream.Frame{Tokens: tokens})
		p.wanted = 0
		if out.Tokens[0] == 101 {
			p.sources[tokens[1]] = factSource{Author: p.public.ID()}
		}
	case 2:
		if len(tokens) != 2 || !validEntity(tokens[1]) {
			return errors.New("expected known subject")
		}
		out.Tokens = p.mind.answer(stream.Frame{Tokens: tokens})
		p.wanted = out.Tokens[len(out.Tokens)-1]
	case 3:
		if len(tokens) != 1 {
			return errors.New("expected why")
		}
		out.Tokens = p.mind.answer(stream.Frame{Tokens: tokens})
		if out.Tokens[0] == 103 {
			for i := 0; i+2 < len(p.mind.proof); i += 2 {
				item, place := p.mind.proof[i], p.mind.proof[i+2]
				out.Evidence = append(out.Evidence, evidence{item, place, p.sources[item]})
			}
		}
	default:
		return errors.New("this lab supports location statements, where and why")
	}
	return nil
}

func (p *collectivePeer) receive(packet []byte, out *collectiveReply) error {
	frame, err := p.stream.Open(p.remote, packet)
	if err != nil {
		return err
	}
	out.Accepted = &frame
	t := frame.Tokens
	if frame.Kind == "say" && len(t) == 2 && t[0] == requestFact && validEntity(t[1]) {
		item := t[1]
		place, ok := reader.Lookup(p.mind.edges, item)
		if ok && p.sources[item].Author == p.public.ID() {
			return p.sign("refer", words{reportFact, item, place}, frame.ID, out)
		}
		return p.sign("refer", words{noFact, item}, frame.ID, out)
	}
	if frame.Kind != "refer" || p.request == nil || frame.ReplyTo != p.request.ID ||
		len(t) < 2 || t[1] != p.request.Tokens[1] {
		return errors.New("unexpected fact response")
	}
	if (t[0] != reportFact || len(t) != 3 || !validEntity(t[2])) && (t[0] != noFact || len(t) != 2) {
		return errors.New("invalid fact response")
	}
	p.request = nil
	item := t[1]
	// Locally observed facts take precedence over peer claims.
	if p.sources[item].Author == p.public.ID() {
		return nil
	}
	if t[0] == noFact {
		delete(p.mind.edges, item)
		delete(p.sources, item)
		p.mind.proof = nil
		return nil
	}
	result := p.mind.answer(stream.Frame{Tokens: words{1, item, t[2]}})
	if result[0] != 101 {
		return errors.New("peer fact would exceed memory or create a cycle")
	}
	p.sources[item] = factSource{Author: frame.Sender, Frame: frame.ID}
	return nil
}

func (p *collectivePeer) execute(c collectiveCommand) (out collectiveReply) {
	var err error
	switch c.Op {
	case "join":
		err = p.join(c)
	case "local":
		err = p.local(c.Tokens, &out)
	case "request":
		if p.stream == nil || p.request != nil || len(c.Tokens) != 0 || !validEntity(p.wanted) {
			err = errors.New("ask a local location question before requesting a peer fact")
		} else if err = p.sign("say", words{requestFact, p.wanted}, "", &out); err == nil {
			p.request = out.Frame
		}
	case "receive":
		if p.stream == nil {
			err = errors.New("not connected")
		} else {
			err = p.receive(c.Packet, &out)
		}
	case "forget-peer":
		for item, source := range p.sources {
			if source.Author != p.public.ID() {
				delete(p.mind.edges, item)
				delete(p.sources, item)
			}
		}
		p.mind.proof = nil
		p.wanted = 0
	default:
		err = errors.New("unknown collective operation")
	}
	if p.stream != nil {
		out.Root = p.stream.Root()
	}
	if err != nil {
		out.Error = err.Error()
	}
	return out
}

func runCollectivePeer() {
	out := json.NewEncoder(os.Stdout)
	peer, err := newCollectivePeer()
	if err != nil {
		out.Encode(collectiveReply{Error: err.Error()})
		return
	}
	if out.Encode(collectiveReply{Public: &peer.public, Author: peer.public.ID()}) != nil {
		return
	}
	in := json.NewDecoder(os.Stdin)
	for {
		var command collectiveCommand
		if err := in.Decode(&command); err != nil {
			if err != io.EOF {
				out.Encode(collectiveReply{Error: err.Error()})
			}
			return
		}
		if out.Encode(peer.execute(command)) != nil {
			return
		}
	}
}

// Reopen the saved wire envelopes with public pins only, in their original
// order. No private keys, running teacher, speech model or Python required.
func auditCollective(input io.Reader, bundle string) error {
	var report struct {
		Circuit struct {
			Call string        `json:"call"`
			Pins [2]nex.Public `json:"pins"`
		} `json:"circuit"`
		Transfers []struct {
			Request          stream.Frame `json:"request"`
			Response         stream.Frame `json:"response"`
			RequestEnvelope  []byte       `json:"request_envelope"`
			ResponseEnvelope []byte       `json:"response_envelope"`
			MatchingRoot     string       `json:"matching_root"`
		} `json:"transfers"`
	}
	if err := json.NewDecoder(input).Decode(&report); err != nil {
		return err
	}
	if len(report.Transfers) == 0 {
		return errors.New("no transfers in saved trace")
	}
	s, err := stream.NewV1(report.Circuit.Call, bundle, report.Circuit.Pins[0], report.Circuit.Pins[1])
	if err != nil {
		return err
	}
	verify := func(expected stream.Frame, raw []byte) error {
		frame, err := s.Open(expected.Sender, raw)
		if err != nil {
			return err
		}
		// Compare the full frame, including the independent history root.
		got, _ := json.Marshal(frame)
		want, _ := json.Marshal(expected)
		if !bytes.Equal(got, want) {
			return errors.New("saved frame metadata does not match the signed envelope")
		}
		return nil
	}
	for _, transfer := range report.Transfers {
		if err := verify(transfer.Request, transfer.RequestEnvelope); err != nil {
			return err
		}
		if err := verify(transfer.Response, transfer.ResponseEnvelope); err != nil {
			return err
		}
		if s.Root() != transfer.MatchingRoot {
			return errors.New("saved replica roots disagree")
		}
	}
	fmt.Printf("Verified %d signed Fari frames. History root %s\n", s.Count(), s.Root())
	return nil
}
