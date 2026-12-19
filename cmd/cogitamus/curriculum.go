package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/WillBeebe/cogitamus/base/curriculum"
	"github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/base/memoria"
)

// One exact field per line. A missing lesson must never silently request
// a reset, nor may duplicate bit fields silently replace an observation.
func practiceField(in *bufio.Scanner, name string) (json.RawMessage, error) {
	if !in.Scan() {
		if err := in.Err(); err != nil {
			return nil, err
		}
		return nil, io.ErrUnexpectedEOF
	}
	d := json.NewDecoder(bytes.NewReader(in.Bytes()))
	bad := fmt.Errorf("practice: expected one %q field on this line", name)
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return nil, bad
	}
	if key, err := d.Token(); err != nil || key != name {
		return nil, bad
	}
	var value json.RawMessage
	if d.Decode(&value) != nil || d.More() {
		return nil, bad
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return nil, bad
	}
	return value, nil
}

// practice runs one generation. Begin with {"lesson":null} or the previous
// worker's final line. Send one {"bit":0} or {"bit":1} after each choice.
// Close input after the last answer to complete the generation.
func practice(r io.Reader, w io.Writer) error {
	in, out := bufio.NewScanner(r), json.NewEncoder(w)
	raw, err := practiceField(in, "lesson")
	if err != nil {
		return err
	}
	prior := curriculum.Uniform()
	if !bytes.Equal(raw, []byte("null")) {
		tokens, err := handoff.Open(raw)
		if err != nil {
			return err
		}
		prior, err = curriculum.Decode(tokens)
		if err != nil {
			return err
		}
	}
	mind, err := curriculum.New(prior)
	if err != nil {
		return err
	}
	var observed [curriculum.Budget]memoria.Event
	for i := range observed {
		choice := mind.Plan(false)
		if err := out.Encode(struct {
			Cell        int     `json:"cell"`
			Probability float64 `json:"probability"`
		}{choice.Cell, choice.Probability}); err != nil {
			return err
		}
		reply, err := practiceField(in, "bit")
		if err != nil {
			return err
		}
		if string(reply) != "0" && string(reply) != "1" {
			return errors.New("practice: expected a measured bit of 0 or 1")
		}
		observed[i] = memoria.Event{X: choice.Cell / 3, Y: choice.Cell % 3, Bit: int(reply[0] - '0')}
		if err := mind.Observe(observed[i]); err != nil {
			return err
		}
	}
	if in.Scan() {
		return errors.New("practice: unexpected data after observation budget")
	}
	if err := in.Err(); err != nil {
		return err
	}
	counts, err := memoria.Events(observed[:])
	if err != nil {
		return err
	}
	next, err := curriculum.Consolidate(prior, counts)
	if err != nil {
		return err
	}
	if next != mind.Direction().Quantized() {
		return errors.New("practice: Memoria counts disagree with the live posterior")
	}
	tokens, err := next.Tokens()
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
