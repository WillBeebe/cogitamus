// Command gencatalog synthesizes the Cogitamus Pkg 13 Evidence Catalog and
// conditional ship/hold/rollback report into lab/resilience/catalog/results.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/WillBeebe/cogitamus/lab/resilience/catalog"
)

func main() {
	repoRootFlag := flag.String("root", "", "repository root containing go.mod and lab/resilience/spec/manifest.json")
	outDirFlag := flag.String("out", "", "output directory (defaults to <root>/lab/resilience/catalog/results)")
	fastCapMB := flag.Int64("fast-hash-cap-mb", 0, "max file size in MiB to stream-hash in SHA256SUMS (0 hashes all files)")
	verifyOnly := flag.Bool("verify-only", false, "verify catalog build and existing results without writing files")
	flag.Parse()

	root, err := catalog.ResolveRepoRoot(*repoRootFlag)
	if err != nil {
		fmt.Fprintf(os.Stderr, "gencatalog: %v\n", err)
		os.Exit(1)
	}
	outDir := *outDirFlag
	if outDir == "" {
		outDir = filepath.Join(root, "lab", "resilience", "catalog", "results")
	}
	capBytes := *fastCapMB * 1024 * 1024
	if *fastCapMB <= 0 {
		capBytes = 0 // 0 means unlimited: hash all files regardless of size
	}

	cat, err := catalog.BuildCatalog(catalog.BuildOptions{
		RepoRoot:         root,
		MaxFastHashBytes: capBytes,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "gencatalog: BuildCatalog failed: %v\n", err)
		os.Exit(1)
	}

	if *verifyOnly {
		relOut, relErr := filepath.Rel(root, outDir)
		if relErr != nil {
			relOut = outDir
		}
		if err := catalog.VerifyOutputChecksums(root, relOut); err != nil {
			fmt.Fprintf(os.Stderr, "gencatalog: verify output failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("verified catalog digest=%s receipts=%d outcomes=%d traces=%d recs=%d negatives=%d\n",
			cat.CatalogDigest, len(cat.PackageReceipts), len(cat.Outcomes), len(cat.FailureTraces), len(cat.Recommendations), cat.L0Audit.NegativeResultsRetained)
		return
	}

	if err := catalog.WriteResults(outDir, cat); err != nil {
		fmt.Fprintf(os.Stderr, "gencatalog: WriteResults failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %s digest=%s receipts=%d outcomes=%d traces=%d recs=%d negatives=%d\n",
		outDir, cat.CatalogDigest, len(cat.PackageReceipts), len(cat.Outcomes), len(cat.FailureTraces), len(cat.Recommendations), cat.L0Audit.NegativeResultsRetained)
}
