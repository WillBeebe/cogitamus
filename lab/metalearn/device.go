package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"time"

	"github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/base/memoria"
	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

// Each worker starts empty except for the previous signed Fari lesson.
// Reveal the second reading only after the probe and prediction agree.
func record(peer string) ([]json.RawMessage, error) {
	var previous json.RawMessage
	var lessons []json.RawMessage
	for _, ch := range example() {
		packet, err := runApprentice(peer, previous, ch)
		if err != nil {
			return nil, fmt.Errorf("generation %d: %w", ch.Generation, err)
		}
		if err := checkLesson(packet, ch.After); err != nil {
			return nil, fmt.Errorf("generation %d: %w", ch.Generation, err)
		}
		lessons = append(lessons, packet)
		previous = packet
	}
	return lessons, nil
}

func runApprentice(peer string, previous json.RawMessage, ch chapter) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, peer, "apprentice")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	lines := bufio.NewScanner(out)
	send := json.NewEncoder(in)
	if err := send.Encode(map[string]json.RawMessage{"lesson": previous}); err != nil {
		return nil, err
	}
	for i, s := range ch.Steps {
		if err := exchangeStep(send, lines, s); err != nil {
			return nil, fmt.Errorf("task %d: %w", i+1, err)
		}
	}
	if err := in.Close(); err != nil {
		return nil, err
	}
	var packet json.RawMessage
	if err := peerLine(lines, map[string]any{"lesson": &packet}); err != nil {
		return nil, err
	}
	if lines.Scan() {
		return nil, errors.New("unexpected output after lesson")
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	if err := cmd.Wait(); err != nil {
		return nil, err
	}
	return packet, nil
}

// The trace rounds probabilities and signed coefficients to nine decimals.
func sameProbability(p, want float64) bool {
	return p >= 0 && p <= 1 && math.Abs(p-want) <= 1e-9
}

func sameCoefficient(x, want float64) bool {
	return math.Abs(x) <= .4 && math.Abs(x-want) <= 1e-9
}

func exchangeStep(send *json.Encoder, lines *bufio.Scanner, s step) error {
	if err := send.Encode(map[string]int{"context": s.Context, "reference": s.Reference}); err != nil {
		return err
	}
	var probe int
	var probability float64
	if err := peerLine(lines, map[string]any{"probe": &probe, "probability": &probability}); err != nil {
		return err
	}
	if probe != s.Probe || !sameProbability(probability, s.Probability) {
		return errors.New("probe or prediction disagrees with reference")
	}
	if err := send.Encode(map[string]int{"bit": s.Bit}); err != nil {
		return err
	}
	var forecast []*float64
	if err := peerLine(lines, map[string]any{"forecast": &forecast}); err != nil {
		return err
	}
	if len(forecast) != len(s.Forecast) {
		return errors.New("expected three forecasts")
	}
	for j, v := range forecast {
		if v == nil || !sameCoefficient(*v, s.Forecast[j]) {
			return fmt.Errorf("forecast %d disagrees with reference", j)
		}
	}
	return nil
}

// Zero is a valid probe, so require every field exactly once on its own
// response line. Reject nulls, aliases and additional data.
func peerLine(lines *bufio.Scanner, fields map[string]any) error {
	if !lines.Scan() {
		if err := lines.Err(); err != nil {
			return err
		}
		return io.ErrUnexpectedEOF
	}
	d := json.NewDecoder(bytes.NewReader(lines.Bytes()))
	bad := errors.New("invalid apprentice response")
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return bad
	}
	for d.More() {
		tok, err := d.Token()
		key, ok := tok.(string)
		var raw json.RawMessage
		if err != nil || !ok || fields[key] == nil || d.Decode(&raw) != nil || string(raw) == "null" || json.Unmarshal(raw, fields[key]) != nil {
			return bad
		}
		delete(fields, key)
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') || len(fields) > 0 || d.Decode(new(any)) != io.EOF {
		return bad
	}
	return nil
}

func checkLesson(packet json.RawMessage, expected m.Lesson) error {
	tokens, err := handoff.Open(packet)
	if err != nil {
		return err
	}
	got, err := m.Decode(tokens)
	if err != nil {
		return err
	}
	if got != expected {
		return errors.New("signed lesson disagrees with ordered observations")
	}
	return nil
}

// The pin binds aggregate counts. Recover order from the deterministic
// reference run, never by guessing pairs or chronology from a room.
func replayChapter(prior m.Lesson, ch chapter) ([]memoria.Event, error) {
	if prior != ch.Prior || len(ch.Steps) != m.Tasks {
		return nil, errors.New("unexpected prior or task count")
	}
	events := make([]memoria.Event, 0, 2*m.Tasks)
	for i, s := range ch.Steps {
		if uint(s.Context) > 2 || uint(s.Reference) > 1 || uint(s.Bit) > 1 {
			return nil, fmt.Errorf("bad input at task %d", i+1)
		}
		probe, p := prior.Plan(s.Context, s.Reference)
		if probe != s.Probe || !sameProbability(p, s.Probability) {
			return nil, fmt.Errorf("invalid decision at task %d", i+1)
		}
		forecast, next := prior.Learn(s.Context, s.Reference, probe, s.Bit)
		for j, v := range forecast {
			if !sameCoefficient(v, s.Forecast[j]) {
				return nil, fmt.Errorf("invalid forecast at task %d", i+1)
			}
		}
		events = append(events, memoria.Event{X: s.Context, Y: probe, Bit: s.Reference}, memoria.Event{X: s.Context, Y: probe, Bit: s.Bit})
		prior = next
	}
	if prior.Quantized() != ch.After {
		return nil, errors.New("invalid chapter posterior")
	}
	return events, nil
}

// Verify all eight handoffs before publishing any new room. Offline audits
// instead read the immutable pins and need no Memoria executable.
func audit(lessons []json.RawMessage, pool, exe string) error {
	trace := example()
	if len(lessons) != len(trace) {
		return errors.New("expected one signed lesson per generation")
	}
	prior := m.Uniform()
	var events [len(trace)][]memoria.Event
	var counts [len(trace)]memoria.Counts
	for i, ch := range trace {
		if ch.Generation != i+1 {
			return errors.New("out-of-order chapter")
		}
		var err error
		events[i], err = replayChapter(prior, ch)
		if err != nil {
			return fmt.Errorf("generation %d: %w", i+1, err)
		}
		counts[i], err = memoria.Events(events[i])
		if err != nil {
			return err
		}
		pin, err := memoria.PinEvents(ch.Room, "", counts[i])
		if err != nil || pin != ch.Pin {
			return fmt.Errorf("generation %d: incorrect Memoria pin", i+1)
		}
		if err := checkLesson(lessons[i], ch.After); err != nil {
			return fmt.Errorf("generation %d: %w", i+1, err)
		}
		prior = ch.After
	}
	for i, ch := range trace {
		pin := ch.Pin
		var got memoria.Counts
		var err error
		if exe != "" {
			pin, got, err = memoria.PublishEvents(exe, pool, ch.Room, "", 0, events[i])
		} else {
			got, err = memoria.ReadEvents(pool, ch.Room, ch.Pin)
		}
		if err != nil {
			return fmt.Errorf("generation %d: %w", i+1, err)
		}
		if pin != ch.Pin || got != counts[i] {
			return fmt.Errorf("generation %d: Memoria readings differ", i+1)
		}
	}
	return nil
}
