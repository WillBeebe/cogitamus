package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"github.com/WillBeebe/cogitamus/base/handoff"
	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

// taskLine reads the two public inputs in either order. Inspect keys and
// integer literals directly to reject duplicates, aliases and nulls.
func taskLine(in *bufio.Scanner) (int, int, error) {
	if !in.Scan() {
		if err := in.Err(); err != nil {
			return 0, 0, err
		}
		return 0, 0, io.ErrUnexpectedEOF
	}
	bad := errors.New("apprentice: expected a context from 0 to 2 and a reference bit")
	d := json.NewDecoder(bytes.NewReader(in.Bytes()))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return 0, 0, bad
	}
	context, reference := -1, -1
	for range 2 {
		key, err := d.Token()
		var v json.RawMessage
		if err != nil || d.Decode(&v) != nil || len(v) != 1 || v[0] < '0' || v[0] > '2' {
			return 0, 0, bad
		}
		switch {
		case key == "context" && context < 0:
			context = int(v[0] - '0')
		case key == "reference" && reference < 0 && v[0] <= '1':
			reference = int(v[0] - '0')
		default:
			return 0, 0, bad
		}
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return 0, 0, bad
	}
	return context, reference, nil
}

// apprentice runs one generation. Start with {"lesson":null} or the last
// worker's signed result. For each context and reference, commit a probe,
// read its single measured bit and emit forecasts before the next task.
// Close input after the final bit to release the new lesson.
func apprentice(r io.Reader, w io.Writer) error {
	in, out := bufio.NewScanner(r), json.NewEncoder(w)
	raw, err := practiceField(in, "lesson")
	if err != nil {
		return err
	}
	lesson := m.Uniform()
	if string(raw) != "null" {
		tokens, err := handoff.Open(raw)
		if err != nil {
			return err
		}
		lesson, err = m.Decode(tokens)
		if err != nil {
			return err
		}
	}
	for range m.Tasks {
		context, reference, err := taskLine(in)
		if err != nil {
			return err
		}
		probe, p := lesson.Plan(context, reference)
		if err := out.Encode(struct {
			Probe       int     `json:"probe"`
			Probability float64 `json:"probability"`
		}{probe, p}); err != nil {
			return err
		}
		bit, err := practiceField(in, "bit")
		if err != nil {
			return err
		}
		if string(bit) != "0" && string(bit) != "1" {
			return errors.New("apprentice: expected one measured bit of 0 or 1")
		}
		forecast, next := lesson.Learn(context, reference, probe, int(bit[0]-'0'))
		if err := out.Encode(struct {
			Forecast [3]float64 `json:"forecast"`
		}{forecast}); err != nil {
			return err
		}
		lesson = next
	}
	if in.Scan() {
		return errors.New("apprentice: unexpected data after final task")
	}
	if err := in.Err(); err != nil {
		return err
	}
	tokens, err := lesson.Tokens()
	if err != nil {
		return err
	}
	packet, err := handoff.Seal(tokens)
	if err != nil {
		return err
	}
	return out.Encode(struct {
		Lesson json.RawMessage `json:"lesson"`
	}{packet})
}
