package main

import (
	"encoding/json"
	"github.com/WillBeebe/cogitamus/lab/shared"
	"testing"
)

func TestSharedCaptureWire(t *testing.T) {
	if sensorBundle(shared.Active) == sensorBundle(shared.Single) || sensorBundle(shared.Active) == calibrationBundle() {
		t.Fatal("protocol did not commit to the policy and log format")
	}
	var model experiment
	model.policy = shared.Active
	if err := json.Unmarshal(sharedModel, &model); err != nil {
		t.Fatal(err)
	}
	if _, err := model.start(); err == nil {
		t.Fatal("started without fitting the signed log")
	}
	var rows [][]int
	var pairs []shared.Pair
	for range shared.Samples {
		p := shared.Pair{{1, 1, 1, 1, 1, 1, 1, 1}, {0, 0, 0, 0, 0, 0, 0, 0}}
		rows = append(rows, p[0][:], p[1][:])
		pairs = append(pairs, p)
	}
	tokens, err := encodeCaptures(rows)
	if err != nil || tokens[1] != 256 || tokens[2] != 1 {
		t.Fatal("8-bit encoding", err)
	}
	fitted, err := fitCaptures(tokens)
	direct, e := shared.Fit(pairs)
	if err != nil || e != nil || fitted != direct {
		t.Fatal("wire and local fits differ")
	}
	if _, err := encodeCaptures(rows[1:]); err == nil {
		t.Fatal("accepted incomplete pair")
	}
	rows[0] = append(rows[0], 1)
	if _, err := encodeCaptures(rows); err == nil {
		t.Fatal("accepted extra answer column")
	}
	for _, bad := range []words{nil, tokens[1:], append(tokens, 1)} {
		if _, err := fitCaptures(bad); err == nil {
			t.Fatal("accepted invalid log length")
		}
	}
	for _, bad := range []uint16{0, 257} {
		tokens[1] = bad
		if _, err := fitCaptures(tokens); err == nil {
			t.Fatal("accepted data outside the eight-reader mask")
		}
	}
}
