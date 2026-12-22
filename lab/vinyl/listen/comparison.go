package main

import (
	"bytes"
	"encoding/json"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
	"github.com/WillBeebe/cogitamus/lab/vinyl/position"
)

type comparison struct {
	position.Result
	Audio [][]byte `json:"audio"`
}

// All players receive the same camera frames. Materialize their output here
// so the exported page can replay any of the six trials offline.
func comparisons() ([]byte, error) {
	runs, err := position.Study("lab/vinyl/position/score/memoria")
	if err != nil {
		return nil, err
	}
	out := make([]comparison, len(runs))
	for i, r := range runs {
		out[i].Result = r
		for k := 0; k <= len(r.Arms); k++ {
			samples := r.Reference
			if k < len(r.Arms) {
				samples = r.Arms[k].Output
			}
			var b bytes.Buffer
			if err := vinyl.WriteWAV(&b, samples); err != nil {
				return nil, err
			}
			out[i].Audio = append(out[i].Audio, b.Bytes())
		}
	}
	return json.Marshal(out)
}
