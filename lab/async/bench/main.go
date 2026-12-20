// Command bench learns which audiovisual traces to try on freshly compiled
// Go and Erlang/OTP actors. Each runner accepts one NDJSON trace per line.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"time"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/async"
)

const room = "fari-async-light-v1"

type report struct {
	Practice    int          `json:"practice_traces"`
	Differences int          `json:"practice_differences"`
	Pin         string       `json:"practice_room_pin"`
	Model       async.Model  `json:"rates_millionths"`
	Candidates  int          `json:"held_out_candidates"`
	Budget      int          `json:"budget_per_policy"`
	Clean       async.Result `json:"clean"`
	Control     async.Result `json:"control"`
}

func decode(raw []byte) ([]async.Pair, error) {
	var pairs []async.Pair
	lines := bufio.NewScanner(bytes.NewReader(raw))
	for lines.Scan() {
		var p async.Pair
		dec := json.NewDecoder(bytes.NewReader(lines.Bytes()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&p); err != nil {
			return nil, err
		}
		if p.Go == nil || p.OTP == nil || len(bytes.TrimSpace(lines.Bytes()[dec.InputOffset():])) != 0 {
			return nil, errors.New("expected exactly one pair of arrays per line")
		}
		pairs = append(pairs, p)
	}
	return pairs, lines.Err()
}

func command(path string) async.Runner {
	return func(ts []async.Trace) ([]async.Pair, error) {
		var input bytes.Buffer
		enc := json.NewEncoder(&input)
		for _, t := range ts {
			if err := enc.Encode(t); err != nil {
				return nil, err
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, path)
		cmd.Stdin, cmd.Stderr = &input, os.Stderr
		cmd.WaitDelay = 3 * time.Second
		raw, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		return decode(raw)
	}
}

// Only training observations enter the room. Verify the published snapshot
// before constructing the model and choosing held-out traces.
func train(r async.Runner, pool, publish string) (report, error) {
	var out report
	events, err := async.PracticeEvents(r)
	if err != nil {
		return out, err
	}
	out.Practice = len(events)
	for _, e := range events {
		out.Differences += e.Bit
	}
	if out.Differences == 0 || out.Differences == len(events) {
		return out, errors.New("training runner must show both outcomes")
	}
	counts, err := memoria.Events(events)
	if err != nil {
		return out, err
	}
	out.Pin, err = memoria.PinEvents(room, "", counts)
	if err != nil {
		return out, err
	}
	if publish != "" {
		if _, _, err := memoria.PublishEvents(publish, pool, room, "", 0, events); err != nil {
			return out, err
		}
	}
	stored, err := memoria.ReadEvents(pool, room, out.Pin)
	if err != nil {
		return out, err
	}
	if stored != counts {
		return out, errors.New("snapshot did not match fresh practice trials")
	}
	out.Model = async.Fit(stored)
	return out, nil
}

func main() {
	practice := flag.String("train", "", "training-only runner with visual comparison mutation")
	clean := flag.String("clean", "", "unmodified Go/OTP runner")
	equivalent := flag.String("equivalent", "", "audit every held-out trace against a second spelling after repair")
	control := flag.String("control", "", "positive control runner with audio comparison mutation")
	pool := flag.String("pool", "lab/async/memoria", "practice snapshots")
	publish := flag.String("publish", "", "optional Memoria CLI for publishing to a fresh practice pool")
	flag.Parse()
	log.SetFlags(0)
	if *equivalent != "" && *clean != "" && *practice == "" && *control == "" && *publish == "" && flag.NArg() == 0 {
		if err := async.CheckEquivalent(command(*clean), command(*equivalent)); err != nil {
			log.Fatal(err)
		}
		fmt.Printf("All %d held-out traces agree across both spellings and both backends.\n", len(async.HeldOut()))
		return
	}
	if *equivalent != "" || *practice == "" || *clean == "" || *control == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	out, err := train(command(*practice), *pool, *publish)
	if err != nil {
		log.Fatal("practice: ", err)
	}
	out.Candidates, out.Budget = len(async.HeldOut()), async.Budget
	plan := async.Plan(out.Model)
	out.Clean, err = async.Search(command(*clean), plan)
	if err != nil {
		log.Fatal("clean: ", err)
	}
	out.Control, err = async.Search(command(*control), plan)
	if err != nil {
		log.Fatal("control: ", err)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		log.Fatal(err)
	}
	if out.Clean.Witness != nil {
		log.Fatal("reproducible Go/OTP disagreement in the unmodified pair")
	}
	if out.Control.Witness == nil {
		log.Fatal("positive control missed")
	}
}
