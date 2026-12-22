// Command gatecmd compares two acceptance thresholds on matched videos.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"

	"github.com/WillBeebe/cogitamus/lab/vinyl/position"
)

func main() {
	pool := flag.String("pool", "lab/vinyl/position/score/memoria", "enrolled score rooms")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	results, err := position.GateStudy(*pool)
	if err != nil {
		log.Fatal(err)
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(results); err != nil {
		log.Fatal(err)
	}
}
