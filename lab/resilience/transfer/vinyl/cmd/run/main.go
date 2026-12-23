// Command run executes the Pkg 12 delayed-verifier synthetic vinyl transfer
// workload and writes results/{vinyl_transfer.json,report.md,SHA256SUMS}.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/WillBeebe/cogitamus/lab/resilience/transfer/vinyl"
)

func main() {
	outDir := flag.String("out", "lab/resilience/transfer/vinyl/results", "output directory for results")
	flag.Parse()

	report, err := vinyl.RunAll(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "run vinyl transfer: %v\n", err)
		os.Exit(1)
	}
	if err := vinyl.WriteResults(*outDir, report); err != nil {
		fmt.Fprintf(os.Stderr, "write results: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %d trial results to %s\n", len(report.Results), *outDir)
}
