// Command pupil replays the receiver's update using only two numeric
// Fari messages. There is no teacher calibration, inventory or answer key.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"os"

	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	"github.com/WillBeebe/fari/wire/score"
)

type result struct {
	Lesson u.Lesson    `json:"lesson"`
	Review *u.Decision `json:"review"`
}

func receive(lesson, batch io.Reader) (result, error) {
	tokens, err := score.ReadTokens(lesson)
	if err != nil {
		return result{}, err
	}
	l, err := u.Decode(tokens)
	if err != nil {
		return result{}, err
	}
	x := result{Lesson: l}
	if l.Review() != (batch != nil) {
		return result{}, errors.New("provide standards only when the report triggers review")
	}
	if l.Review() {
		raw, err := score.ReadTokens(batch)
		if err != nil {
			return result{}, err
		}
		rows, err := u.StandardsFromTokens(raw)
		if err != nil {
			return result{}, err
		}
		decision := u.Repair(l, rows)
		x.Review = &decision
	}
	return x, nil
}

func main() {
	flag.Parse()
	if flag.NArg() < 1 || flag.NArg() > 2 {
		log.Fatal("usage: pupil lesson.wav [standards.wav]")
	}
	lesson, err := os.Open(flag.Arg(0))
	if err != nil {
		log.Fatal(err)
	}
	defer lesson.Close()
	var batch io.Reader
	if flag.NArg() == 2 {
		f, err := os.Open(flag.Arg(1))
		if err != nil {
			log.Fatal(err)
		}
		defer f.Close()
		batch = f
	}
	out, err := receive(lesson, batch)
	if err != nil {
		log.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		log.Fatal(err)
	}
}
