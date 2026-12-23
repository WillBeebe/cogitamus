package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/WillBeebe/cogitamus/lab/resilience/visual"
)

func main() {
	testdataRoot := flag.String("testdata", "lab/resilience/world/historical/testdata", "path to historical testdata root")
	outDir := flag.String("out", "lab/resilience/visual/results", "output directory for visual_panel.json, report.md, SHA256SUMS")
	mode := flag.String("mode", "", "optional execution mode override (live-cpu-qwen3|archived-fixture|deterministic-reader)")
	flag.Parse()

	res, err := visual.RunPanel(context.Background(), visual.HarnessConfig{
		TestdataRoot:  *testdataRoot,
		ExecutionMode: visual.ExecutionMode(*mode),
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "genpanel error: %v\n", err)
		os.Exit(1)
	}
	if err := visual.WriteResults(*outDir, res); err != nil {
		fmt.Fprintf(os.Stderr, "write results error: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %s (mode=%s phase=%s matches_archived=%v summary_digest=%s)\n",
		*outDir, res.ExecutionMode, res.RunPhase, res.MatchesArchivedJSON, res.SummaryDigest)
}
