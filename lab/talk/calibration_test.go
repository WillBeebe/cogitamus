package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/WillBeebe/nexum/v3/nex"
)

func TestCalibrationLogShape(t *testing.T) {
	var model experiment
	if err := json.Unmarshal(investigationModel, &model); err != nil {
		t.Fatal(err)
	}
	for _, rows := range [][][]int{
		{{1, 0, 0, 1, 1}}, {{1, 0, 0, 1, 1, 1, 0}}, {{1, 0, 0, 1, -1, 0}},
		{{2, 0, 0, 1, 1, 0}}, make([][]int, maxPanels+1),
	} {
		if _, err := encodePanels(rows); err == nil {
			t.Fatal("accepted extra fields, incomplete or oversized log")
		}
	}
	for _, tokens := range []words{nil, {rvRecord, 1}, {reportLog, 0}, {reportLog, 65}, make(words, maxPanels+2)} {
		if _, err := model.fit(tokens); err == nil {
			t.Fatal("accepted invalid log tokens")
		}
	}
	tokens, err := encodePanels([][]int{{0, 0, 0, 0, 0, 0}, {1, 0, 0, 0, 0, 1}, {1, 1, 1, 1, 1, 1}})
	if err != nil || !slices.Equal(tokens, words{474, 1, 34, 64}) {
		t.Fatal("unexpected wire encoding", err, tokens)
	}
}

func TestCalibrationBoundToOneRequest(t *testing.T) {
	p := investigator{revisionPeer: *scenePeer(t, 1), model: experiment{policy: "calibration"}}
	p.core = inquiryIdentity(t)
	if err := json.Unmarshal(investigationModel, &p.model); err != nil {
		t.Fatal(err)
	}
	p.upstream, p.downstream = inquiryIdentity(t), inquiryIdentity(t)
	s := instrument{collectivePeer: inquiryIdentity(t), model: p.model}
	load := inquiryCmd("load", nil)
	load.Readings = make([]int, len(s.model.Tests))
	for range 96 {
		load.Panels = append(load.Panels, []int{1, 1, 1, 1, 1, 1})
	}
	if err := s.handle(load, &investigationReply{}); err != nil {
		t.Fatal(err)
	}
	load.Panels[0][1] = 0
	if s.handle(load, &investigationReply{}) == nil {
		t.Fatal("replaced the preloaded calibration tape")
	}
	join := inquiryCmd("join", nil)
	join.Call, join.Peers = "self-test", [2]nex.Public{p.core.public, s.public}
	if err := s.handle(join, &investigationReply{}); err != nil {
		t.Fatal(err)
	}
	join.Op = "connect"
	var req, log, out investigationReply
	if err := p.handle(join, &req); err != nil || req.Question == nil {
		t.Fatal("missing log request", err)
	}
	if err := s.handle(inquiryCmd("receive", req.Question.Packet), &log); err != nil {
		t.Fatal(err)
	}
	if len(log.Frame.Tokens) != 97 || log.Frame.Tokens[1] != 64 {
		t.Fatal("readings modified after load")
	}
	raw := inquiryCmd("calibrate", log.Packet)
	raw.Panels = load.Panels
	for _, c := range []investigationCommand{raw, inquiryCmd("reading", log.Packet), inquiryCmd("receive", log.Packet)} {
		if p.handle(c, &investigationReply{}) == nil || p.model.Tests[1].Accuracy != 92 {
			t.Fatal("accepted unbound log or skipped calibration")
		}
	}
	c := inquiryCmd("calibrate", log.Packet)
	if err := p.handle(c, &out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.Ratings, []int{99, 99, 99, 99, 99, 99}) || p.model.Tests[1].Accuracy != 99 || p.model.Tests[2].Accuracy != 99 {
		t.Fatal("wrong ratings or alias", out.Ratings)
	}
	if p.handle(c, &investigationReply{}) == nil {
		t.Fatal("recalibrated from repeated log")
	}
}
