package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/WillBeebe/nexum/v3/nex"
)

func inquiryCmd(op string, packet []byte) investigationCommand {
	return investigationCommand{revisionCommand: revisionCommand{collectiveCommand: collectiveCommand{Op: op, Packet: packet}}}
}

func inquiryIdentity(t *testing.T) *collectivePeer {
	t.Helper()
	peer, err := newCollectivePeer()
	if err != nil {
		t.Fatal(err)
	}
	return peer
}

func TestInstrumentLocksReadingsAndOrigins(t *testing.T) {
	var model experiment
	if err := json.Unmarshal(investigationModel, &model); err != nil {
		t.Fatal(err)
	}
	sensor := instrument{collectivePeer: inquiryIdentity(t), model: model}
	asker := inquiryIdentity(t)
	join := inquiryCmd("join", nil)
	join.Call, join.Peers = "test-instrument", [2]nex.Public{asker.public, sensor.public}
	if sensor.handle(join, &investigationReply{}) == nil {
		t.Fatal("joined before tape was fixed")
	}
	load := inquiryCmd("load", nil)
	load.Readings = make([]int, len(model.Tests))
	// The seal and its photo use the same observation.
	load.Readings[2] = 1
	if sensor.handle(load, &investigationReply{}) == nil {
		t.Fatal("accepted conflicting aliases")
	}
	load.Readings[1] = 1
	if err := sensor.handle(load, &investigationReply{}); err != nil {
		t.Fatal(err)
	}
	load.Readings[1], load.Readings[2] = 0, 0
	if sensor.handle(load, &investigationReply{}) == nil {
		t.Fatal("reloaded instrument")
	}
	if err := sensor.handle(join, &investigationReply{}); err != nil {
		t.Fatal(err)
	}
	if err := asker.joinBundle(join.collectiveCommand, investigationBundle()); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{1, 2} {
		var request collectiveReply
		if err := asker.sign("say", model.question(i), "", &request); err != nil {
			t.Fatal(err)
		}
		var reply investigationReply
		err := sensor.handle(inquiryCmd("receive", request.Packet), &reply)
		if i == 2 {
			if err == nil || len(reply.Packet) > 0 {
				t.Fatal("served a duplicate origin")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		f, err := asker.stream.Open(asker.remote, reply.Packet)
		if err != nil || f.ReplyTo != request.Frame.ID || !slices.Equal(f.Tokens, words{reportFeature, 2, 2, 3}) {
			t.Fatal("wrong receipt or changed reading", err)
		}
	}
}

func TestInvestigatorOnlyAcceptsSignedEvidence(t *testing.T) {
	for _, status := range []uint16{confirmedRecord, provisionalRecord} {
		p := investigator{revisionPeer: *scenePeer(t, 1)}
		p.core = inquiryIdentity(t)
		if err := json.Unmarshal(investigationModel, &p.model); err != nil {
			t.Fatal(err)
		}
		registry, listener, sensor := inquiryIdentity(t), inquiryIdentity(t), inquiryIdentity(t)
		for _, link := range []struct {
			peer *collectivePeer
			id   int
			call string
		}{
			{registry, 0, "registry"}, {listener, 2, "listener"}, {sensor, 3, "instrument"},
		} {
			c := inquiryCmd("join", nil)
			c.Call, c.Index = link.call, link.id
			c.Peers = [2]nex.Public{p.core.public, link.peer.public}
			bundle := revisionBundle()
			if link.id == 0 {
				c.Peers[0], c.Peers[1] = c.Peers[1], c.Peers[0]
			}
			if link.id == 3 {
				c.Op, bundle = "connect", investigationBundle()
			}
			if err := link.peer.joinBundle(c.collectiveCommand, bundle); err != nil {
				t.Fatal(err)
			}
			if err := p.handle(c, &investigationReply{}); err != nil {
				t.Fatal(err)
			}
		}
		send := func(kind uint16, name int) investigationCommand {
			t.Helper()
			var msg collectiveReply
			if err := registry.sign("say", words{rvRecord, p.world.Case, p.world.Topic, kind, uint16(name + 1)}, "", &msg); err != nil {
				t.Fatal(err)
			}
			return inquiryCmd("receive", msg.Packet)
		}
		var start investigationReply
		if err := p.handle(send(initialEstimate, p.model.Original), &start); err != nil || start.Send == nil {
			t.Fatal("initial disclosure", err)
		}
		if _, err := registry.stream.Open(registry.remote, start.Packet); err != nil {
			t.Fatal(err)
		}
		challenge := send(status, p.model.Rival)
		if p.handle(challenge, &investigationReply{}) == nil {
			t.Fatal("proceeded before prior disclosure was acknowledged")
		}
		f, err := listener.stream.Open(listener.remote, start.Send.Packet)
		if err != nil {
			t.Fatal(err)
		}
		var ack collectiveReply
		if err = listener.sign("refer", words{rvReceipt}, f.ID, &ack); err != nil {
			t.Fatal(err)
		}
		if err = p.handle(inquiryCmd("ack", ack.Packet), &investigationReply{}); err != nil {
			t.Fatal(err)
		}
		var out investigationReply
		err = p.handle(challenge, &out)
		if status == confirmedRecord {
			if err == nil || p.confirmed || p.inquiry != nil || out.Send != nil || p.identityFact != p.world.Candidates[p.model.Original] {
				t.Fatal("registry supplied an answer key")
			}
			continue
		}
		if err != nil || out.Question == nil {
			t.Fatal("conflicting claim did not trigger a signed question", err)
		}
		q, err := sensor.stream.Open(sensor.remote, out.Question.Packet)
		if err != nil {
			t.Fatal(err)
		}
		// A valid signature alone cannot bind an answer to another test.
		var wrong collectiveReply
		if err := sensor.sign("refer", words{reportFeature, q.Tokens[1], q.Tokens[2] + 1, 3}, q.ID, &wrong); err != nil {
			t.Fatal(err)
		}
		host := inquiryCmd("reading", nil)
		host.Readings = []int{1}
		raw := inquiryCmd("receive", nil)
		raw.Tokens = words{rvRecord, p.world.Case, p.world.Topic, confirmedRecord, 1}
		for _, cmd := range []investigationCommand{host, raw, inquiryCmd("ack", ack.Packet), inquiryCmd("reading", wrong.Packet)} {
			if p.handle(cmd, &investigationReply{}) == nil || p.inquiry.Result().Spent != 0 || p.awaiting == nil || p.awaiting.ID != q.ID {
				t.Fatal("accepted invalid measurement, record or receipt")
			}
		}
	}
}
