package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/WillBeebe/cogitamus/lab/resilience/transfer/books"
)

func main() {
	testdataDir := flag.String("testdata", "lab/resilience/transfer/books/testdata", "path to read-only books testdata directory")
	resultsDir := flag.String("out", "lab/resilience/transfer/books/results", "path to output results directory")
	flag.Parse()

	report, err := books.RunScaleSuite(context.Background(), *testdataDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "booksbench: %v\n", err)
		os.Exit(1)
	}
	if err := books.WriteResults(*resultsDir, report); err != nil {
		fmt.Fprintf(os.Stderr, "booksbench: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %s/{books_scale.json,report.md,SHA256SUMS} (%d scales)\n", *resultsDir, len(report.Scales))
}
