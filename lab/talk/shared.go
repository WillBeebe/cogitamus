// Two captures of an unchanged anonymous target, before the reports arrive.
// The pinned bundle fixes both the question menu and the comparison policy.
package main

import (
	_ "embed"

	"github.com/WillBeebe/cogitamus/lab/shared"
	"github.com/WillBeebe/nexum/v3/nex"
)

//go:embed shared-model.json
var sharedModel []byte

func (e experiment) paired() bool { return e.policy == shared.Active || e.policy == shared.Single }

func sharedBundle(policy string) string {
	return nex.Hash([]string{"cogitamus/shared/v1;473=request;474=192 pairs of 1+8bit masks, low bit first, origins 1..8;471/472=feature", policy, string(sharedModel)})
}

func encodeCaptures(rows [][]int) (words, error) {
	if len(rows) != shared.Samples*2 {
		return nil, errInquiry
	}
	return packPanels(rows, shared.Count)
}

func fitCaptures(tokens words) (shared.Report, error) {
	if len(tokens) != 1+shared.Samples*2 || tokens[0] != reportLog {
		return shared.Report{}, errInquiry
	}
	pairs := make([]shared.Pair, shared.Samples)
	for i, token := range tokens[1:] {
		if token < 1 || token > 1<<shared.Count {
			return shared.Report{}, errInquiry
		}
		for j := range shared.Count {
			pairs[i/2][i%2][j] = int((token - 1) >> j & 1)
		}
	}
	return shared.Fit(pairs)
}
