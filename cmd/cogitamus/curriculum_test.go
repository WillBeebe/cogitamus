package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/base/curriculum"
	"github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/base/memoria"
)

const fresh = "{\"lesson\":null}\n"

type practiceInput func([]byte) (int, error)

func (read practiceInput) Read(b []byte) (int, error) { return read(b) }

func TestPracticeStreaming(t *testing.T) {
	// The environment releases an answer only after the worker commits to
	// the next cell. Pass only the signed last line into the second worker.
	first, prior := fresh, curriculum.Uniform()
	for generation := range 2 {
		mind, err := curriculum.New(prior)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		step := 0
		replies := practiceInput(func(b []byte) (int, error) {
			if step == curriculum.Budget {
				return 0, io.EOF
			}
			want := mind.Plan(false)
			var q struct {
				Cell        *int     `json:"cell"`
				Probability *float64 `json:"probability"`
			}
			d := json.NewDecoder(&out)
			d.DisallowUnknownFields()
			if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF || q.Cell == nil || *q.Cell != want.Cell ||
				q.Probability == nil || *q.Probability != want.Probability {
				t.Fatalf("generation %d step %d: expected one public choice %+v", generation, step, want)
			}
			bit := (want.Cell + step + generation) % 2
			if err := mind.Observe(memoria.Event{X: want.Cell / 3, Y: want.Cell % 3, Bit: bit}); err != nil {
				t.Fatal(err)
			}
			step++
			if bit == 1 {
				return copy(b, "{\"bit\":1}\n"), nil
			}
			return copy(b, "{\"bit\":0}\n"), nil
		})
		if err := practice(io.MultiReader(strings.NewReader(first), replies), &out); err != nil {
			t.Fatal(err)
		}
		first = out.String()
		var result struct {
			Lesson json.RawMessage `json:"lesson"`
		}
		if step != 12 || json.Unmarshal(out.Bytes(), &result) != nil {
			t.Fatal("expected exactly twelve paid observations followed by one lesson")
		}
		tokens, err := handoff.Open(result.Lesson)
		if err != nil {
			t.Fatal(err)
		}
		prior, err = curriculum.Decode(tokens)
		if err != nil || prior != mind.Direction().Quantized() {
			t.Fatal("receiver did not recover the quantized posterior", err)
		}
	}
}

func TestPracticeRejects(t *testing.T) {
	wrong, err := handoff.Seal([]uint16{529, 1, 4, 1, 1, 1, 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []string{"", "null", "{}", `{"lesson":{}}`, `{"lesson":null,"answer":3}`,
		`{"lesson":null,"lesson":null}`, `{"lesson":` + string(wrong) + `}`} {
		var out bytes.Buffer
		if practice(strings.NewReader(row+"\n"), &out) == nil || out.Len() != 0 {
			t.Fatalf("accepted invalid lesson %q", row)
		}
	}
	for _, row := range []string{"", "null", "{}", `{"bit":null}`, `{"bit":true}`, `{"bit":"1"}`,
		`{"bit":2}`, `{"bit":1.0}`, `{"bit":1,"bit":0}`, `{"bit":1,"cell":3}`, `{"bit":1}{}`} {
		var out bytes.Buffer
		if practice(strings.NewReader(fresh+row+"\n"), &out) == nil || strings.Count(out.String(), "\n") != 1 {
			t.Fatalf("accepted malformed answer %q", row)
		}
	}
	for _, n := range []int{11, 13} {
		var out bytes.Buffer
		if practice(strings.NewReader(fresh+strings.Repeat("{\"bit\":1}\n", n)), &out) == nil || strings.Contains(out.String(), "lesson") {
			t.Fatalf("published a lesson with %d answers", n)
		}
	}
}
