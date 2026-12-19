// Command export copies a single model payload out of a previously
// audited trace. Run structure-audit to verify the original signatures.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"

	s "github.com/WillBeebe/cogitamus/lab/structure"
	"github.com/WillBeebe/cogitamus/lab/structure/scorefile"
)

func main() {
	n := flag.Int("trial", 2, "one-based trial number")
	flag.Parse()
	type transfer struct{ Response struct{ Tokens []uint16 } }
	type channel struct{ Transfers []transfer }
	type trial struct{ Links map[string]channel }
	var trace struct{ Runs []trial }
	if err := json.NewDecoder(os.Stdin).Decode(&trace); err != nil {
		log.Fatal(err)
	}
	if *n < 1 || *n > len(trace.Runs) {
		log.Fatal("no such trial")
	}
	sent := trace.Runs[*n-1].Links["checkpoint"].Transfers
	if len(sent) != 1 {
		log.Fatal("expected exactly one model reply")
	}
	m, err := s.Decode(sent[0].Response.Tokens)
	if err != nil {
		log.Fatal(err)
	}
	if err := scorefile.Write(os.Stdout, m); err != nil {
		log.Fatal(err)
	}
}
