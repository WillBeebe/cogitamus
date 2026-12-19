package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/base/handoff"
	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

func TestApprenticeStreaming(t *testing.T) {
	first, prior := fresh, m.Uniform()
	for generation := range 2 {
		var out bytes.Buffer
		// Do not release the next input until the expected output is committed.
		check := func(want string) {
			t.Helper()
			if got := strings.TrimSpace(out.String()); got != want {
				t.Fatalf("generation %d: got %s, want %s", generation, got, want)
			}
			out.Reset()
		}
		step, state := 0, prior
		var forecast [3]float64
		input := practiceInput(func(b []byte) (int, error) {
			if step > 0 && step%2 == 0 {
				values, _ := json.Marshal(forecast)
				check(`{"forecast":` + string(values) + "}")
			}
			if step == 12 {
				return 0, io.EOF
			}
			task := step / 2
			context, reference := task%3, (task+generation)%2
			step++
			if step%2 == 1 {
				return copy(b, fmt.Sprintf("{\"reference\":%d,\"context\":%d}\n", reference, context)), nil
			}
			probe, p := state.Plan(context, reference)
			value, _ := json.Marshal(p)
			check(fmt.Sprintf(`{"probe":%d,"probability":%s}`, probe, value))
			bit := (probe + task/2 + generation) % 2
			forecast, state = state.Learn(context, reference, probe, bit)
			return copy(b, fmt.Sprintf("{\"bit\":%d}\n", bit)), nil
		})
		if err := apprentice(io.MultiReader(strings.NewReader(first), input), &out); err != nil {
			t.Fatal(err)
		}
		first = out.String()
		var reply struct {
			Lesson json.RawMessage `json:"lesson"`
		}
		if step != 12 || json.Unmarshal(out.Bytes(), &reply) != nil {
			t.Fatal("expected one handoff after exactly six conversations with the sensor")
		}
		raw, err := handoff.Open(reply.Lesson)
		if err != nil {
			t.Fatal(err)
		}
		prior, err = m.Decode(raw)
		if err != nil || prior != state.Quantized() {
			t.Fatal("lesson differed from local full-precision learning", err)
		}
	}
}

func TestApprenticeRejects(t *testing.T) {
	const point = "{\"context\":0,\"reference\":1}\n"
	const sample = point + "{\"bit\":1}\n"
	wrong, err := handoff.Seal([]uint16{529, 1, 4, 1, 1, 1, 1})
	if err != nil {
		t.Fatal(err)
	}
	reject := func(input string, lines int) {
		t.Helper()
		var out bytes.Buffer
		if apprentice(strings.NewReader(input), &out) == nil ||
			strings.Count(out.String(), "\n") != lines || strings.Contains(out.String(), "lesson") {
			t.Fatalf("unexpected response to %q: %s", input, out.String())
		}
	}
	for _, row := range []string{"{}", `{"lesson":{}}`, `{"lesson":null,"hidden":1}`, `{"lesson":` + string(wrong) + `}`} {
		reject(row+"\n"+sample, 0)
	}
	for _, row := range []string{"", "null", `{"context":0}`, `{"context":0,"reference":null}`,
		`{"context":null,"reference":0}`, `{"context":3,"reference":0}`, `{"context":1,"reference":2}`,
		`{"context":0,"context":1}`, `{"context":0,"reference":1,"answer":0}`, `{"context":0,"reference":1}{}`} {
		reject(fresh+row+"\n", 0)
	}
	for _, row := range []string{`{"bit":null}`, `{"bit":2}`, `{"bit":true}`, `{"bit":0,"bit":1}`, `{"bit":1,"label":1}`} {
		reject(fresh+point+row+"\n", 1)
	}
	reject(fresh+strings.Repeat(sample, 5), 10)
	reject(fresh+strings.Repeat(sample, 7), 12)
}
