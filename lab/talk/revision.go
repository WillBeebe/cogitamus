// Each mind owns its rules, recipient ledger and signing identity. The relay
// cannot request a correction. Processing an incoming report may emit one.
package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"

	rev "github.com/WillBeebe/cogitamus/lab/revision"
	"github.com/WillBeebe/nexum/v3/nex"
)

//go:embed revision-world.json
var revisionWorld []byte

const (
	rvRecord          = 461
	rvPatch           = 462
	rvReceipt         = 463
	initialEstimate   = 1
	provisionalRecord = 2
	confirmedRecord   = 3
)

var errRevision = errors.New("invalid revision, identity or delivery state")

func revisionBundle() string {
	return nex.Hash([]string{"cogitamus/revision/v1;461=record(case,topic,status,choice);462=patch(recipient,version,withdrawals,assertions);463=receipt", string(revisionWorld)})
}

type revisionConfig struct {
	Case       uint16
	Topic      uint16
	Candidates []int
	Facts      []struct{ ID int }
	Minds      []struct {
		ID           int
		Local, Scope []int
		Rules        []rev.Rule
	}
}
type revisionImport struct {
	From  int   `json:"from"`
	Facts []int `json:"facts"`
}
type revisionState struct {
	ID      int              `json:"id"`
	Held    []int            `json:"held"`
	Local   []int            `json:"local"`
	Imports []revisionImport `json:"imports"`
}
type revisionReply struct {
	collectiveReply
	Arch      string           `json:"arch,omitempty"`
	System    string           `json:"system,omitempty"`
	State     *revisionState   `json:"state,omitempty"`
	Change    *rev.Change      `json:"change,omitempty"`
	Send      *collectiveReply `json:"send,omitempty"`
	Duplicate bool             `json:"duplicate,omitempty"`
}
type revisionCommand struct {
	collectiveCommand
	Index int `json:"index"`
}

type revisionPeer struct {
	id                         int // zero is the record source
	core, upstream, downstream *collectivePeer
	world                      revisionConfig
	mind                       *rev.Mind
	identityFact               int
	confirmed                  bool
	shared                     bool
	pending                    *collectiveReply
	lastPacket                 []byte
	receipt                    collectiveReply
}

func (p *revisionPeer) setup(index int) error {
	if p.id != -1 || index < 0 || index > len(p.world.Minds) {
		return errRevision
	}
	if index != 0 {
		config := p.world.Minds[index-1]
		m, err := rev.New(index, config.Rules, config.Local)
		if err != nil || config.ID != index {
			return errRevision
		}
		p.mind = m
	}
	p.id = index
	return nil
}

func (p *revisionPeer) join(c revisionCommand) error {
	if p.id < 0 || c.Index < 0 || c.Index > len(p.world.Minds) {
		return errRevision
	}
	link := *p.core
	if err := link.joinBundle(c.collectiveCommand, revisionBundle()); err != nil {
		return err
	}
	switch {
	case c.Index == p.id-1 && p.upstream == nil && c.Peers[1].ID() == p.core.public.ID():
		if p.downstream != nil && p.downstream.remote == link.remote {
			return errRevision
		}
		p.upstream = &link
	case c.Index == p.id+1 && p.downstream == nil && c.Peers[0].ID() == p.core.public.ID():
		if p.upstream != nil && p.upstream.remote == link.remote {
			return errRevision
		}
		p.downstream = &link
	default:
		return errRevision
	}
	return nil
}

func revisionTokens(d rev.Patch) words {
	out := words{rvPatch, uint16(d.To), uint16(d.Version)}
	for _, group := range [][]int{d.Drop, d.Add} {
		out = append(out, uint16(len(group)))
		for _, id := range group {
			out = append(out, uint16(id))
		}
	}
	return out
}

func (p *revisionPeer) readPatch(t words) (rev.Patch, error) {
	if len(t) < 5 || t[0] != rvPatch || int(t[1]) != p.id {
		return rev.Patch{}, errRevision
	}
	d := rev.Patch{To: p.id, Version: int(t[2])}
	t = t[3:]
	scope := p.world.Minds[p.id-2].Scope
	for _, group := range []*[]int{&d.Drop, &d.Add} {
		if len(t) == 0 || int(t[0]) >= len(t) {
			return d, errRevision
		}
		n := int(t[0])
		for _, v := range t[1 : n+1] {
			if !slices.Contains(scope, int(v)) {
				return d, errRevision
			}
			*group = append(*group, int(v))
		}
		t = t[1+n:]
	}
	if len(t) != 0 {
		return d, errRevision
	}
	return d, nil
}

func (p *revisionPeer) validRecord(t words) bool {
	return len(t) == 5 && t[0] == rvRecord && t[1] == p.world.Case && t[2] == p.world.Topic &&
		t[3] >= initialEstimate && t[3] <= confirmedRecord && t[4] >= 1 && int(t[4]) <= len(p.world.Candidates)
}

// The registry supplies a candidate, never a withdrawal list. Atlas derives
// which exclusive premise is superseded. A rumor has no authority to edit it.
func (p *revisionPeer) observe(t words) (rev.Change, error) {
	if !p.validRecord(t) {
		return rev.Change{}, errRevision
	}
	if t[3] == provisionalRecord || (t[3] == initialEstimate && (p.confirmed || p.identityFact != 0)) {
		return rev.Change{}, nil
	}
	change, err := p.replaceIdentity(p.world.Candidates[t[4]-1])
	if err == nil {
		p.confirmed = t[3] == confirmedRecord
	}
	return change, err
}

// A local inference can revise the same premise as the registry experiment,
// without representing a posterior choice as a confirmed record.
func (p *revisionPeer) replaceIdentity(value int) (rev.Change, error) {
	var change rev.Change
	if value != p.identityFact {
		var old []int
		if p.identityFact != 0 {
			old = []int{p.identityFact}
		}
		var err error
		change, err = p.mind.Update(old, []int{value})
		if err != nil {
			return rev.Change{}, err
		}
		p.identityFact = value
	}
	return change, nil
}

func (p *revisionPeer) snapshot() *revisionState {
	s := &revisionState{ID: p.id, Local: p.mind.Local(), Held: p.mind.Beliefs()}
	if facts := p.mind.From(p.id - 1); len(facts) > 0 {
		s.Imports = []revisionImport{{From: p.id - 1, Facts: facts}}
	}
	return s
}

// One in-flight revision per link. A delayed recipient can receive the
// original signed packet again until it acknowledges the same frame.
func (p *revisionPeer) send(tokens words, out *revisionReply) error {
	if p.pending != nil || p.downstream == nil {
		return errRevision
	}
	var next collectiveReply
	if err := p.downstream.sign("say", tokens, "", &next); err != nil {
		return err
	}
	p.pending = &next
	out.Send = p.pending
	return nil
}

func (p *revisionPeer) receive(packet []byte, out *revisionReply) error {
	if p.upstream == nil || len(packet) == 0 {
		return errRevision
	}
	if bytes.Equal(packet, p.lastPacket) {
		out.Duplicate = true
		out.collectiveReply = p.receipt
		return nil
	}
	if p.pending != nil || (p.id < len(p.world.Minds) && p.downstream == nil) {
		return errRevision
	}
	f, err := p.upstream.stream.Open(p.upstream.remote, packet)
	if err != nil {
		return err
	}
	if f.Kind != "say" || f.ReplyTo != "" {
		return errRevision
	}
	var change rev.Change
	if p.id == 1 {
		change, err = p.observe(f.Tokens)
	} else {
		d, e := p.readPatch(f.Tokens)
		if e != nil {
			return e
		}
		change, err = p.mind.Receive(p.id-1, d)
	}
	if err != nil {
		return err
	}
	if err := p.publish(change, out); err != nil {
		return err
	}
	out.Accepted = &f
	if err = p.upstream.sign("refer", words{rvReceipt}, f.ID, &out.collectiveReply); err != nil {
		return err
	}
	out.Root = p.upstream.stream.Root()
	p.receipt = out.collectiveReply
	p.lastPacket = bytes.Clone(packet)
	return nil
}

func (p *revisionPeer) publish(change rev.Change, out *revisionReply) error {
	if !p.shared && p.downstream != nil {
		scope := p.world.Minds[p.id-1].Scope
		for _, id := range change.Add {
			if !slices.Contains(scope, id) {
				continue
			}
			first, err := p.mind.Share(p.id+1, scope)
			if err != nil {
				return err
			}
			p.shared = true
			change.Out = append(change.Out, first)
			break
		}
	}
	if len(change.Out) > 0 {
		if err := p.send(revisionTokens(change.Out[0]), out); err != nil {
			return err
		}
	}
	out.Change = &change
	return nil
}

func (p *revisionPeer) handle(cmd revisionCommand, out *revisionReply) error {
	switch cmd.Op {
	case "setup":
		return p.setup(cmd.Index)
	case "join":
		return p.join(cmd)
	case "record":
		if p.id != 0 || !p.validRecord(cmd.Tokens) {
			return errRevision
		}
		return p.send(cmd.Tokens, out)
	case "receive":
		return p.receive(cmd.Packet, out)
	case "retry":
		if p.pending == nil {
			return errRevision
		}
		out.Send = p.pending
		return nil
	case "ack":
		if p.pending == nil {
			return errRevision
		}
		f, err := p.downstream.stream.Open(p.downstream.remote, cmd.Packet)
		if err != nil {
			return err
		}
		if f.Kind != "refer" || f.ReplyTo != p.pending.Frame.ID || !slices.Equal(f.Tokens, words{rvReceipt}) {
			return errRevision
		}
		out.Accepted = &f
		out.Root = p.downstream.stream.Root()
		p.pending = nil
		return nil
	case "status":
		if p.mind == nil {
			return errRevision
		}
		return nil
	}
	return errRevision
}

func runRevision() {
	enc := json.NewEncoder(os.Stdout)
	core, err := newCollectivePeer()
	if err != nil {
		enc.Encode(collectiveReply{Error: err.Error()})
		return
	}
	p := revisionPeer{id: -1, core: core}
	if json.Unmarshal(revisionWorld, &p.world) != nil {
		return
	}
	hello := revisionReply{System: runtime.GOOS, Arch: runtime.GOARCH}
	hello.Public, hello.Author = &core.public, core.public.ID()
	if enc.Encode(hello) != nil {
		return
	}
	dec := json.NewDecoder(os.Stdin)
	for {
		var cmd revisionCommand
		var out revisionReply
		if dec.Decode(&cmd) != nil {
			return
		}
		if err := p.handle(cmd, &out); err != nil {
			out = revisionReply{collectiveReply: collectiveReply{Error: err.Error()}}
		} else if p.mind != nil {
			out.State = p.snapshot()
		}
		if enc.Encode(out) != nil {
			return
		}
	}
}
