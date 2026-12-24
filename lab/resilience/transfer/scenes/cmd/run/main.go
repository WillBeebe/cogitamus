package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/WillBeebe/cogitamus/lab/resilience/transfer/scenes"
)

func main() {
	outDir := flag.String("out", filepath.Join("lab", "resilience", "transfer", "scenes", "results"), "output directory for scenes replication artifacts")
	flag.Parse()

	rep, err := scenes.RunReplication()
	if err != nil {
		fmt.Fprintf(os.Stderr, "scenes replication failed: %v\n", err)
		os.Exit(1)
	}
	if err := scenes.WriteResults(*outDir, rep); err != nil {
		fmt.Fprintf(os.Stderr, "write results to %s failed: %v\n", *outDir, err)
		os.Exit(1)
	}
	fmt.Printf("wrote scenes replication (%s / %s, %d worlds across %d families) to %s\n",
		rep.ExecutionMode, rep.RunPhase, rep.WorldCount, rep.FamilyCount, *outDir)
}
