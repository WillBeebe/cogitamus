package main

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/trust"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

func TestTrustFeedbackBoundary(t *testing.T) {
	// Exercise the final calibration decision and the first scored decision.
	learner := trustLearner{finished: calibration - 1, current: scenario{Number: calibration}}
	truth := 1
	feedback := trustCommand{collectiveCommand: collectiveCommand{Op: "verify"}, Value: &truth}
	reject := func(cmd trustCommand) {
		t.Helper()
		saved, finished := learner.model, learner.finished
		if learner.handle(cmd, &trustReply{}) == nil || learner.model != saved || learner.finished != finished {
			t.Fatalf("unexpected %s in case %d after %d decisions", cmd.Op, learner.current.Number, finished)
		}
	}
	learner.result.Reports = []trust.Claim{{Speaker: 0, Origin: 0, Value: 1}}
	reject(feedback)
	learner.result.Reports = append(learner.result.Reports, trust.Claim{Speaker: 1, Origin: 1, Value: 0})
	learner.pending = &stream.Frame{}
	reject(feedback)
	learner.pending = nil
	if err := learner.handle(feedback, &trustReply{}); err != nil || learner.finished != calibration || learner.model.Rate(0, 0) != 0.75 {
		t.Fatalf("final verification failed: %v", err)
	}
	reject(feedback)
	learner.current.Number++
	reject(feedback)
}

func TestTrustDistinctWitnesses(t *testing.T) {
	a, err := newCollectivePeer()
	if err != nil {
		t.Fatal(err)
	}
	b, err := newCollectivePeer()
	if err != nil {
		t.Fatal(err)
	}
	learner := trustLearner{identity: a}
	join := trustCommand{collectiveCommand: collectiveCommand{Op: "join", Call: "trust-test", Peers: [2]nex.Public{a.public, b.public}}}
	value := 1
	join.Value = &value
	if learner.handle(join, &trustReply{}) == nil {
		t.Fatal("accepted a label outside verification")
	}
	join.Value = nil
	if err := learner.handle(join, &trustReply{}); err != nil {
		t.Fatal(err)
	}
	if learner.join(join) == nil {
		t.Fatal("replaced an existing speaker")
	}
	join.Index = 1
	join.Call = "trust-test-two"
	if learner.join(join) == nil || learner.calls[1] != nil {
		t.Fatal("accepted one identity under two speaker IDs")
	}
}

func TestTrustTraceIntegrity(t *testing.T) {
	raw, err := os.ReadFile("trust-evidence/trace.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := auditTrust(bytes.NewReader(raw)); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*trustTrace){
		"same speaker":       func(d *trustTrace) { s := &d.Cases[0].Scene; s.Initial[1] = s.Initial[0] },
		"cyclic origins":     func(d *trustTrace) { d.Cases[0].Scene.Origins = [trust.Sources]int{1, 0, 2, 3, 4} },
		"wrong order":        func(d *trustTrace) { w := d.Cases[0].Wire; w[0], w[1] = w[1], w[0] },
		"wrong origin rate":  func(d *trustTrace) { d.Cases[0].Decision.Rates[0][0] = 0 },
		"changed confidence": func(d *trustTrace) { d.Cases[0].Decision.After.Confidence = 0 },
		"changed plan":       func(d *trustTrace) { p := &d.Cases[calibration].Decision.Plan; p.Conflict = !p.Conflict },
	} {
		t.Run(name, func(t *testing.T) {
			var trace trustTrace
			if err := json.Unmarshal(raw, &trace); err != nil {
				t.Fatal(err)
			}
			change(&trace)
			data, err := json.Marshal(trace)
			if err != nil {
				t.Fatal(err)
			}
			if auditTrust(bytes.NewReader(data)) == nil {
				t.Fatal("accepted modified trace")
			}
		})
	}
}
