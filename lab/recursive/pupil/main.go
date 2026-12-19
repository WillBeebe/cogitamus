// Command pupil interprets a Fari model with no dependencies on the
// teacher, calibration generator, simulator, test answers or signed trace.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/recursive"
	"github.com/WillBeebe/fari/wire/score"
)

func predict(wav, input io.Reader, out io.Writer) error {
	tokens, err := score.ReadTokens(wav)
	if err != nil {
		return err
	}
	m, err := s.Decode(tokens)
	if err != nil {
		return err
	}
	var x struct {
		Tare   []int `json:"tare"`
		Weight int   `json:"weight"`
		Claim  *int  `json:"claim"`
	}
	dec := json.NewDecoder(input)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&x); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF || len(x.Tare) != 4 || x.Weight < 1 || x.Weight > 6 || x.Claim == nil || *x.Claim < 0 || *x.Claim > 3 {
		return errors.New("expected one inventory of four tares, a weight (1..6) and a claim (0..3)")
	}
	for _, m := range x.Tare {
		if m < 8 || m > 18 {
			return errors.New("expected four masses of 8..18 g")
		}
	}
	k := inv.Kit{Tare: [4]int(x.Tare), Weight: x.Weight, Claim: *x.Claim}
	t := d.Design(k, m)
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{"program": m.Program, "weights": m.Weights, "tree": t,
		"first_scores": d.Predict(k, m, t.First), "second_scores": [2][4]int{d.Predict(k, m, t.Next[0]), d.Predict(k, m, t.Next[1])}})
}

func main() {
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: pupil model.wav < public-kit.json")
		os.Exit(2)
	}
	f, err := os.Open(flag.Arg(0))
	if err == nil {
		err = predict(f, os.Stdin, os.Stdout)
		f.Close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
