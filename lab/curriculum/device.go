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

	c "github.com/WillBeebe/cogitamus/base/curriculum"
	"github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/base/memoria"
)

// record starts a fresh worker for each instrument. peer is an executable
// path, either the local binary or a wrapper that relays stdio to a device.
// The simulator and independent reference mind stay on this side.
func record(peer string) ([]json.RawMessage, error) {
	f := newFactory(conditions[0], 0)
	prior := c.Uniform()
	var previous json.RawMessage
	var lessons []json.RawMessage
	for g := range generations {
		packet, next, err := runInstrument(peer, previous, prior, f.practice(g))
		if err != nil {
			return nil, fmt.Errorf("practice generation %d: %w", g+1, err)
		}
		lessons = append(lessons, packet)
		previous, prior = packet, next
	}
	return lessons, nil
}

func runInstrument(peer string, previous json.RawMessage, prior c.Prior, tape instrument) (json.RawMessage, c.Prior, error) {
	mind, err := c.New(prior)
	if err != nil {
		return nil, c.Prior{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, peer, "practice")
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, c.Prior{}, err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, c.Prior{}, err
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		return nil, c.Prior{}, err
	}
	defer func() {
		if cmd.ProcessState == nil {
			cancel()
			cmd.Wait()
		}
	}()

	send, lines := json.NewEncoder(in), bufio.NewScanner(out)
	type lesson struct {
		Lesson json.RawMessage `json:"lesson"`
	}
	if err := send.Encode(lesson{previous}); err != nil {
		return nil, c.Prior{}, err
	}
	for step, row := range tape {
		var plan struct {
			Cell        *int     `json:"cell"`
			Probability *float64 `json:"probability"`
		}
		if err := readPeerLine(lines, &plan); err != nil {
			return nil, c.Prior{}, fmt.Errorf("choice %d: %w", step+1, err)
		}
		want := mind.Plan(false)
		if plan.Cell == nil || plan.Probability == nil || *plan.Cell != want.Cell ||
			math.Abs(*plan.Probability-want.Probability) > 1e-9 {
			return nil, c.Prior{}, fmt.Errorf("choice %d disagrees with the local reference", step+1)
		}
		cell := *plan.Cell
		bit := row[cell]
		if err := send.Encode(struct {
			Bit int `json:"bit"`
		}{bit}); err != nil {
			return nil, c.Prior{}, err
		}
		if err := mind.Observe(memoria.Event{X: cell / 3, Y: cell % 3, Bit: bit}); err != nil {
			return nil, c.Prior{}, err
		}
	}
	if err := in.Close(); err != nil {
		return nil, c.Prior{}, err
	}
	var reply lesson
	if err := readPeerLine(lines, &reply); err != nil {
		return nil, c.Prior{}, err
	}
	if lines.Scan() {
		return nil, c.Prior{}, errors.New("unexpected output after the lesson")
	}
	if err := lines.Err(); err != nil {
		return nil, c.Prior{}, err
	}
	if err := cmd.Wait(); err != nil {
		return nil, c.Prior{}, err
	}
	tokens, err := handoff.Open(reply.Lesson)
	if err != nil {
		return nil, c.Prior{}, err
	}
	next, err := c.Decode(tokens)
	if err != nil {
		return nil, c.Prior{}, err
	}
	if next != mind.Direction().Quantized() {
		return nil, c.Prior{}, errors.New("signed lesson differs from the local posterior")
	}
	return reply.Lesson, next, nil
}

func readPeerLine(lines *bufio.Scanner, target any) error {
	if !lines.Scan() {
		if err := lines.Err(); err != nil {
			return err
		}
		return io.ErrUnexpectedEOF
	}
	d := json.NewDecoder(bytes.NewReader(lines.Bytes()))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("unexpected data after a practice response")
	}
	return nil
}
