package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/base/memoria"
	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

func TestReleaseReadingOnlyAfterValidChoice(t *testing.T) {
	want := step{Context: 2, Reference: 1, Probe: 0, Bit: 1, Probability: .6, Forecast: [3]float64{0, .2, -.1}}
	const decision = `{"probability":0.6,"probe":0}` + "\n"
	const forecast = `{"forecast":[0,0.2,-0.1]}`
	const public = `{"context":2,"reference":1}` + "\n"
	const both = public + `{"bit":1}` + "\n"
	run := func(input, sent string, ok bool) {
		t.Helper()
		var out bytes.Buffer
		err := exchangeStep(json.NewEncoder(&out), bufio.NewScanner(strings.NewReader(input)), want)
		if (err == nil) != ok || out.String() != sent {
			t.Fatalf("response %q sent %q, error %v", input, out.String(), err)
		}
	}
	run(decision+forecast, both, true)
	for _, bad := range []string{
		"", `{"probability":0.6}`, `{"probe":null,"probability":0.6}`,
		`{"probe":0,"probability":0.5}`, `{"probe":1,"probability":0.6}`,
		`{"probe":1,"probe":0,"probability":0.6}`, `{"Probe":0,"probability":0.6}`,
		`{"probe":0,"probability":0.6,"score":1}`, `{"probe":0,"probability":0.6}{}`,
	} {
		run(bad+"\n"+forecast, public, false)
	}
	for _, bad := range []string{"", `{"forecast":[0,0.2]}`, `{"forecast":[0,0.2,-0.1,0]}`,
		`{"forecast":[null,0.2,-0.1]}`, `{"forecast":[0,0.2,0.1]}`} {
		run(decision+bad, both, false)
	}
}

func TestOrderedAudit(t *testing.T) {
	trace := example()
	parent := m.Uniform()
	var lessons []json.RawMessage
	for _, ch := range trace {
		events, err := replayChapter(parent, ch)
		if err != nil || len(events) != 12 {
			t.Fatal(ch.Generation, err)
		}
		for j, s := range ch.Steps {
			a := memoria.Event{X: s.Context, Y: s.Probe, Bit: s.Reference}
			b := memoria.Event{X: s.Context, Y: s.Probe, Bit: s.Bit}
			if events[2*j] != a || events[2*j+1] != b {
				t.Fatal("lost order of observed bits")
			}
		}
		tokens, err := ch.After.Tokens()
		if err != nil {
			t.Fatal(err)
		}
		packet, err := handoff.Seal(tokens)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkLesson(packet, ch.After); err != nil {
			t.Fatal(err)
		}
		lessons = append(lessons, packet)
		parent = ch.After
	}
	// A wrong forecast leaves every Memoria count unchanged.
	bad := trace[0]
	bad.Steps[0].Forecast[0] += .1
	if _, err := replayChapter(m.Uniform(), bad); err == nil {
		t.Fatal("accepted incorrect forecast despite matching measurements")
	}
	pool := t.TempDir()
	if err := audit(lessons[1:], pool, ""); err == nil {
		t.Fatal("accepted short lineage")
	}
	last := lessons[len(lessons)-1]
	lessons[len(lessons)-1] = json.RawMessage("{}")
	if err := audit(lessons, pool, ""); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatal("expected invalid packet before room access", err)
	}
	if checkLesson(last, m.Uniform()) == nil {
		t.Fatal("accepted a valid packet as the wrong lesson")
	}
}

func TestApprenticesWithMemoria(t *testing.T) {
	cli := os.Getenv("MEMORIA")
	if testing.Short() || cli == "" {
		t.Skip("set MEMORIA to test the native publisher and eight fresh apprentices")
	}
	peer := filepath.Join(t.TempDir(), "cogitamus")
	if out, err := exec.Command("go", "build", "-mod=readonly", "-o", peer, "../../cmd/cogitamus").CombinedOutput(); err != nil {
		t.Fatalf("building apprentice: %v %s", err, out)
	}
	pool := t.TempDir()
	lessons, err := record(peer)
	if err != nil {
		t.Fatal(err)
	}
	if err := audit(lessons, pool, cli); err != nil {
		t.Fatal(err)
	}
	if err := audit(lessons, pool, ""); err != nil {
		t.Fatal(err)
	}
	ch := example()[0]
	if err := os.WriteFile(filepath.Join(pool, ch.Room, ch.Pin+".json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := audit(lessons, pool, ""); err == nil {
		t.Fatal("accepted damaged room")
	}
}
