package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/WillBeebe/cogitamus/lab/resilience/transfer/runtime"
)

func main() {
	outDir := flag.String("out", "lab/resilience/transfer/runtime/results", "output directory for results")
	flag.Parse()

	rep, err := runtime.RunAll()
	if err != nil {
		fmt.Fprintf(os.Stderr, "runtime.RunAll failed: %v\n", err)
		os.Exit(1)
	}
	if err := runtime.WriteResults(*outDir, rep); err != nil {
		fmt.Fprintf(os.Stderr, "runtime.WriteResults failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("wrote runtime results to %s (canonical_digest=%s)\n", *outDir, rep.CanonicalDigest)
}
