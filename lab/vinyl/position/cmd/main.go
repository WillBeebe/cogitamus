package main

import (
	"encoding/json"
	"flag"
	"log"
	"os"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
	"github.com/WillBeebe/cogitamus/lab/vinyl/position"
)

func main() {
	pool := flag.String("pool", "lab/vinyl/position/score/memoria", "enrolled score rooms")
	arm := flag.Int("arm", -1, "write WAV instead of JSON (0 learning, 1 full memory, 2 memory + video, 3 reference)")
	trial := flag.Int("trial", 4, "zero-based trial for WAV output")
	flag.Parse()
	if flag.NArg() != 0 || *arm < -1 || *arm > 3 || *trial < 0 || *trial >= 6 {
		flag.Usage()
		os.Exit(2)
	}
	r, err := position.Study(*pool)
	if err != nil {
		log.Fatal(err)
	}
	if *arm >= 0 {
		pcm := r[*trial].Reference
		if *arm < 3 {
			pcm = r[*trial].Arms[*arm].Output
		}
		err = vinyl.WriteWAV(os.Stdout, pcm)
	} else {
		out := json.NewEncoder(os.Stdout)
		out.SetIndent("", "  ")
		err = out.Encode(r)
	}
	if err != nil {
		log.Fatal(err)
	}
}
