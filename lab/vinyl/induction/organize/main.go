// Command organize accepts only raw grayscale frames and a Memoria publisher.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/capture"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/ear"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/graph"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/learn"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/store"
)

func main() {
	cli := flag.String("memoria", "", "path to native publisher")
	flag.Parse()
	samples, err := capture.Read(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	events, err := ear.Hear(samples)
	if err != nil {
		log.Fatal(err)
	}
	nodes, err := learn.Build(events)
	if err != nil {
		log.Fatal(err)
	}
	words, err := graph.Encode(nodes)
	if err != nil {
		log.Fatal(err)
	}
	data, pin, err := store.Save(*cli, words)
	if err != nil {
		log.Fatal(err)
	}
	if _, err = os.Stdout.Write(data); err != nil {
		log.Fatal(err)
	}
	fmt.Fprintln(os.Stderr, pin)
}
