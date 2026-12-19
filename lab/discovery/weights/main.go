// Command weights exports the numeric reply from an audited trial, or
// designs a test from just the resulting WAV and a public inventory.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/discovery/checkpoint"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func main() {
	extract := flag.Int("export", 0, "export trial N from audited trace on stdin as WAV on stdout")
	file := flag.String("load", "", "model WAV to evaluate using a public JSON kit on stdin")
	flag.Parse()
	if flag.NArg() != 0 || (*extract > 0) == (*file != "") || *extract < 0 {
		flag.Usage()
		os.Exit(2)
	}
	if *extract > 0 {
		var trace struct {
			Runs []struct {
				Links struct {
					Checkpoint struct {
						Transfers []struct {
							Response struct{ Tokens []uint16 }
						}
					}
				}
			}
		}
		must(json.NewDecoder(os.Stdin).Decode(&trace))
		if *extract > len(trace.Runs) {
			log.Fatal("no such trial")
		}
		tx := trace.Runs[*extract-1].Links.Checkpoint.Transfers
		if len(tx) != 1 {
			log.Fatal("expected one handoff")
		}
		m, err := checkpoint.FromReply(tx[0].Response.Tokens)
		must(err)
		must(checkpoint.Write(os.Stdout, m))
		return
	}
	f, err := os.Open(*file)
	must(err)
	defer f.Close()
	m, err := checkpoint.Read(f)
	must(err)
	var input struct {
		Tare   []int `json:"tare"`
		Weight int   `json:"weight"`
		Claim  *int  `json:"claim"`
	}
	dec := json.NewDecoder(os.Stdin)
	dec.DisallowUnknownFields()
	must(dec.Decode(&input))
	if len(input.Tare) != 4 || input.Weight < 1 || input.Weight > 6 || input.Claim == nil || *input.Claim < 0 || *input.Claim > 3 {
		log.Fatal("expected four tares, loose weight (1..6) and claim (0..3)")
	}
	for _, v := range input.Tare {
		if v < 8 || v > 18 {
			log.Fatal("tares must be 8..18 g")
		}
	}
	kit := inv.Kit{Tare: [4]int(input.Tare), Weight: input.Weight, Claim: *input.Claim}
	tree := d.Design(kit, m)
	out, err := json.MarshalIndent(map[string]any{"weights": m, "tree": tree, "first_scores": d.Predict(kit, m, tree.First)}, "", "  ")
	must(err)
	fmt.Println(string(out))
}
