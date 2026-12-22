// Command play has no vision, learning code or song fixtures.
package main

import (
	"flag"
	"io"
	"log"
	"os"

	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/graph"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/store"
	"github.com/WillBeebe/cogitamus/lab/vinyl/pcm"
)

func main() {
	pin := flag.String("pin", "", "trusted bundle SHA-256")
	flag.Parse()
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, store.MaxBytes+1))
	if err != nil {
		log.Fatal(err)
	}
	words, err := store.Load(raw, *pin)
	if err != nil {
		log.Fatal(err)
	}
	nodes, err := graph.Decode(words)
	if err != nil {
		log.Fatal(err)
	}
	events, _, err := graph.Expand(nodes)
	if err != nil {
		log.Fatal(err)
	}
	if err = pcm.WriteWAV(os.Stdout, sound.Render(events), sound.Rate); err != nil {
		log.Fatal(err)
	}
}
