package main

import (
	"encoding/json"
	"slices"
	"testing"

	v "github.com/WillBeebe/cogitamus/lab/verification"
	"github.com/WillBeebe/nexum/v3/nex"
)

func TestShiftHistoryWire(t *testing.T) {
	_, old := verificationFixture(t, checkCap)
	flat, err := encodeHistory(old.Reference, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := decodeHistory(flat, true); err == nil {
		t.Fatal("flat history passed as grouped")
	}
	x := referenceInput{Budget: old.Reference.Budget}
	for _, past := range [][][]v.Receipt{nil, make([][]v.Receipt, maxShifts+1), {{{}, {}, {}}}, {{{Family: v.Families}}}} {
		x.Past = past
		if _, err := encodeHistory(&x, true); err == nil {
			t.Fatal("invalid shift history accepted")
		}
	}
	x.Past = [][]v.Receipt{}
	rawInput, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	var fresh referenceInput
	if err := json.Unmarshal(rawInput, &fresh); err != nil {
		t.Fatal(err)
	}
	cold, err := encodeHistory(&fresh, true)
	if err != nil || !slices.Equal(cold, words{showShifts, 3, 1}) {
		t.Fatal(cold, err)
	}
	x.Past = make([][]v.Receipt, maxShifts)
	x.Past[0] = []v.Receipt{{}}
	x.Past[maxShifts-1] = []v.Receipt{{Family: 3, Default: 1, Reference: 1}, {}}
	raw, err := encodeHistory(&x, true)
	if err != nil {
		t.Fatal(err)
	}
	got, budget, err := decodeHistory(raw, true)
	if err != nil || budget != checkCap || !slices.EqualFunc(got, x.Past, slices.Equal[[]v.Receipt]) {
		t.Fatal(got, budget, err)
	}
	if _, _, err := decodeHistory(raw, false); err == nil {
		t.Fatal("grouped history passed as flat")
	}
	x.History = old.Reference.History
	for _, grouped := range []bool{false, true} {
		if _, err := encodeHistory(&x, grouped); err == nil {
			t.Fatal("mixed histories accepted")
		}
	}
	for _, bad := range []words{
		nil, {showShifts, 0, 1}, {showShifts, 4, 1}, {showShifts, 3, 0}, {showShifts, 3, maxShifts + 2},
		{showShifts, 3, 2}, {showShifts, 3, 2, 0}, {showShifts, 3, 2, 4, 1, 1, 1}, {showShifts, 3, 2, 2, 0},
		{showShifts, 3, 2, 2, 17}, raw[:len(raw)-1], append(raw, 1),
	} {
		if _, _, err := decodeHistory(bad, true); err == nil {
			t.Fatal("accepted malformed archive", bad)
		}
	}
}

func TestSignedShiftArchive(t *testing.T) {
	board, source := verificationFixture(t, checkCap)
	// Ten unanimous receipts make family 0 robust to one flipped reply.
	// The other three have only four receipts each. Preserve empty shifts.
	source.Reference.History = nil
	for f, shifts := range []int{5, 2, 2, 2} {
		source.Reference.Past = append(source.Reference.Past, nil)
		for range shifts {
			source.Reference.Past = append(source.Reference.Past, []v.Receipt{{Family: f}, {Family: f}})
		}
	}
	sender := inquiryIdentity(t)
	ref := verificationSourceForTest(t, "humility-reference")
	join := inquiryCmd("join", nil)
	join.Call, join.Peers = "archive", [2]nex.Public{sender.public, ref.public}
	for _, c := range []investigationCommand{source, join} {
		if err := ref.handle(c, &investigationReply{}); err != nil {
			t.Fatal(err)
		}
	}
	if err := sender.joinBundle(join.collectiveCommand, sensorBundle("humility-reference")); err != nil {
		t.Fatal(err)
	}
	send := func(req words, ok bool) words {
		t.Helper()
		var q collectiveReply
		if err := sender.sign("say", req, "", &q); err != nil {
			t.Fatal(err)
		}
		var out investigationReply
		err := ref.handle(inquiryCmd("receive", q.Packet), &out)
		if !ok {
			if err == nil || len(out.Packet) > 0 {
				t.Fatal("unexpected disclosure", req)
			}
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		reply, err := sender.stream.Open(sender.remote, out.Packet)
		if err != nil || reply.ReplyTo != q.Frame.ID {
			t.Fatal("bad receipt", err)
		}
		return reply.Tokens
	}
	source.Reference.Past[1][0].Reference = 1 // caller cannot edit after preload
	send(words{askHistory}, false)
	send(words{buyCheck, 4}, false)
	archive := send(words{askShifts}, true)
	if len(archive) < 6 || !slices.Equal(archive[:6], words{showShifts, 3, 16, 1, 3, 1}) {
		t.Fatal("archive changed", archive)
	}
	send(words{askShifts}, false)
	for mode, want := range map[string][]int{"greedy": {}, "fill": {0, 3}, "humble": {3, 1}} {
		inst := verificationSourceForTest(t, mode)
		if err := inst.handle(board, &investigationReply{}); err != nil {
			t.Fatal(err)
		}
		state := verificationState{mode: mode}
		req, err := state.next(words{askStations}, inst.source.sheet)
		if err != nil || !slices.Equal(req, words{askShifts}) {
			t.Fatal(mode, req, err)
		}
		first, err := state.next(req, archive)
		d := state.result
		if err != nil || d.Reflection == nil || !slices.Equal(d.Order, want) || d.Reflection.Support[0] != 10 ||
			d.Reflection.Support[1] != 4 || d.Prior[1] != 1.0/12 {
			t.Fatal(mode, d, err)
		}
		if len(want) == 0 {
			if !slices.Equal(first, words{chooseSides, 1}) {
				t.Fatal("wrong default mask", first)
			}
		} else if !slices.Equal(first, words{buyCheck, uint16(want[0] + 1)}) {
			t.Fatal("incorrect next request", mode, first)
		}
	}
	send(words{buyCheck, 4}, true)
	send(words{buyCheck, 4}, false)
	send(words{buyCheck, 2}, true)
	send(words{buyCheck, 1}, false)
}
