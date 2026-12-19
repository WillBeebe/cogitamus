// Command export copies a numeric lesson or review batch from an audited
// exchange. The original trace, not the WAV, carries signatures.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"
	"slices"

	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	"github.com/WillBeebe/fari/wire/score"
)

func main() {
	n := flag.Int("trial", 2, "one-based trial number")
	batch := flag.Bool("standards", false, "extract the independent receiver's review batch")
	flag.Parse()
	type frame struct{ Tokens []uint16 }
	type transfer struct{ Request, Response frame }
	type link struct{ Transfers []transfer }
	type run struct{ Links map[string]link }
	var trace struct{ Runs []run }
	if err := json.NewDecoder(os.Stdin).Decode(&trace); err != nil {
		log.Fatal(err)
	}
	if *n < 1 || *n > len(trace.Runs) {
		log.Fatal("missing trial")
	}
	links := trace.Runs[*n-1].Links
	sent := links["checkpoint"].Transfers
	if len(sent) != 1 {
		log.Fatal("expected one lesson")
	}
	t := sent[0].Response.Tokens
	l, err := u.Decode(t)
	if err != nil {
		log.Fatal(err)
	}
	if *batch {
		stream := links["scale"].Transfers
		if !l.Review() || len(stream) != 3 || !slices.Equal(stream[0].Request.Tokens, []uint16{527}) {
			log.Fatal("no independent review")
		}
		t = stream[0].Response.Tokens
		if _, err := u.StandardsFromTokens(t); err != nil {
			log.Fatal(err)
		}
	}
	if err := score.WriteTokens(os.Stdout, t); err != nil {
		log.Fatal(err)
	}
}
