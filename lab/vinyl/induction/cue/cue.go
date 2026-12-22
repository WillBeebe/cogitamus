// Package cue locates an optical excerpt in a performance rendered from memory.
package cue

import (
	"math"

	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
)

// Locate returns the first block of the excerpt at nominal speed. A weak
// match or a near tie is an abstention. No timestamps enter the search.
func Locate(song []float64, observations [][]float64) (block int, ok bool) {
	const size = sound.Block
	if len(song)%size != 0 || len(song) > 60*sound.Rate || len(observations) == 0 ||
		len(observations) > len(song)/size || !valid(song) {
		return 0, false
	}
	for _, x := range observations {
		if len(x) != size || !valid(x) {
			return 0, false
		}
	}
	best, next := 0., 0.
	for start := 0; start <= len(song)/size-len(observations); start++ {
		// One phase correction for the whole clip. Only distinct positions
		// compete for the runner-up, never shifts of the same position.
		var score float64
		for shift := -2; shift <= 2; shift += 2 {
			score = max(score, correlation(song[start*size:], observations, shift))
		}
		if score > best {
			best, next, block = score, best, start
		} else {
			next = max(next, score)
		}
	}
	if best < .87 || best-next < .05 {
		return 0, false
	}
	return block, true
}

func valid(x []float64) bool {
	for _, v := range x {
		if !(math.Abs(v) <= 8) {
			return false
		}
	}
	return true
}

// Center and normalize to ignore gain and DC bias. Sample every third point
// in the optical reader's 2.4 kHz passband, allowing two samples at each edge.
func correlation(song []float64, observations [][]float64, shift int) float64 {
	var sx, sy, xx, yy, xy, n float64
	for i, x := range observations {
		for j := 2; j < sound.Block-2; j += 3 {
			a, b := x[j], song[i*sound.Block+j+shift]
			sx += a
			sy += b
			xx += a * a
			yy += b * b
			xy += a * b
			n++
		}
	}
	xx -= sx * sx / n
	yy -= sy * sy / n
	if xx < 1e-8*n || yy < 1e-8*n {
		return 0
	}
	return (xy - sx*sy/n) / math.Sqrt(xx*yy)
}
