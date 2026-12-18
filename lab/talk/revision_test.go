package main

import (
	"encoding/json"
	"slices"
	"testing"

	r "github.com/WillBeebe/cogitamus/lab/revision"
)

func scenePeer(t *testing.T, id int) *revisionPeer {
	t.Helper()
	peer := &revisionPeer{id: -1}
	if err := json.Unmarshal(revisionWorld, &peer.world); err != nil {
		t.Fatal(err)
	}
	if err := peer.setup(id); err != nil {
		t.Fatal(err)
	}
	return peer
}

func TestRevisionRecordAuthority(t *testing.T) {
	p := scenePeer(t, 1)
	record := func(status, choice uint16) words { return words{rvRecord, p.world.Case, p.world.Topic, status, choice} }
	if _, err := p.observe(record(initialEstimate, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := p.observe(record(confirmedRecord, 3)); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []uint16{initialEstimate, provisionalRecord, confirmedRecord} {
		candidate := uint16(2)
		if kind == confirmedRecord {
			candidate = 3
		}
		d, err := p.observe(record(kind, candidate))
		if err != nil || len(d.Add)+len(d.Drop) != 0 || !slices.Equal(p.mind.Beliefs(), []int{3, 19, 20}) {
			t.Fatal("stale estimate, rumor or repeated record disturbed the confirmed conclusion", err, d)
		}
	}
	for _, bad := range []words{nil, {rvRecord, 0, 1, confirmedRecord, 1}, record(0, 1), record(confirmedRecord, 4)} {
		if _, err := p.observe(bad); err == nil {
			t.Fatal("accepted invalid evidence", bad)
		}
	}
	if err := p.handle(revisionCommand{collectiveCommand: collectiveCommand{Op: "record", Tokens: record(confirmedRecord, 1)}}, &revisionReply{}); err == nil {
		t.Fatal("reasoning peer could issue a registry record")
	}
}

func TestRevisionPatchScope(t *testing.T) {
	p := scenePeer(t, 3)
	d := r.Patch{To: 3, Version: 2, Drop: []int{8}, Add: []int{9}}
	tokens := revisionTokens(d)
	got, err := p.readPatch(tokens)
	if err != nil || !slices.Equal(tokens, revisionTokens(got)) {
		t.Fatal("cannot encode a replacement", err)
	}
	for n := range tokens {
		if _, err := p.readPatch(tokens[:n]); err == nil {
			t.Fatal("accepted truncated patch", n)
		}
	}
	for _, bad := range []words{append(tokens, 0), {rvPatch, 3, 2, 0, 1, 11}, {rvPatch, 2, 1, 0, 1, 8}} {
		if _, err := p.readPatch(bad); err == nil {
			t.Fatal("accepted extra or out-of-scope data", bad)
		}
	}
}
