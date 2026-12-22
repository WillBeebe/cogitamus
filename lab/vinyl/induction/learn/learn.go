// Package learn builds a performance graph from unlabeled acoustic events.
package learn

import (
	"errors"
	"fmt"

	"github.com/WillBeebe/cogitamus/base/decision"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/graph"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
)

// Build starts with an empty dictionary. Similar observations point to the
// first stored rendition of their sound. Only these IDs enter phrase learning.
// Rendered samples used for comparison stay local to this call.
func Build(events []sound.Event) ([]graph.Node, error) {
	if len(events) == 0 || len(events) > graph.MaxBlocks {
		return nil, errors.New("learn: expected 1–3000 events")
	}
	d := dictionary{ids: make(map[graph.Node]int)}
	byLength := make(map[int][]prototype)
	sequence := make([]int, len(events))
	blocks := 0
	for i, e := range events {
		if e.Blocks < 1 || e.Blocks > graph.MaxBlocks-blocks || len(e.Tones) > graph.MaxTones {
			return nil, fmt.Errorf("learn: invalid event or duration at index %d", i)
		}
		for _, t := range e.Tones {
			if !t.Valid() {
				return nil, fmt.Errorf("learn: invalid tone at index %d", i)
			}
		}
		blocks += e.Blocks
		pcm := sound.Render([]sound.Event{e})
		options := byLength[e.Blocks]
		id := nearest(pcm, options)
		if id == 0 {
			voice := 0
			for _, t := range e.Tones {
				atom := d.intern(graph.Node{Kind: graph.Atom, Tone: t})
				if voice == 0 {
					voice = atom
				} else {
					voice = d.intern(graph.Node{Kind: graph.Mix, A: voice, B: atom})
				}
			}
			id = d.intern(graph.Node{Kind: graph.Event, A: e.Blocks, B: voice})
			if len(d.nodes) > graph.MaxNodes {
				return nil, errors.New("learn: node budget exceeded")
			}
			byLength[e.Blocks] = append(options, prototype{id, pcm})
		}
		sequence[i] = id
	}
	sequence = d.phrases(sequence)
	d.concatenate(sequence)
	if _, err := graph.Encode(d.nodes); err != nil {
		return nil, err
	}
	return d.nodes, nil
}

type prototype struct {
	id  int
	pcm []float64
}

// Compare equally long waveforms by squared error divided by mean energy.
// Keep the earlier prototype on a tie. Two silent renditions match exactly.
func nearest(pcm []float64, options []prototype) int {
	id, best := 0, .01
	for _, p := range options {
		var diff, energy float64
		for i, x := range pcm {
			y := p.pcm[i]
			diff += (x - y) * (x - y)
			energy += x*x + y*y
		}
		if diff == 0 {
			return p.id
		}
		distance := 2 * diff / energy
		if distance < best || (id == 0 && distance == best) {
			id, best = p.id, distance
		}
	}
	return id
}

type dictionary struct {
	nodes []graph.Node
	ids   map[graph.Node]int
}

func (d *dictionary) intern(n graph.Node) int {
	if id := d.ids[n]; id != 0 {
		return id
	}
	d.nodes = append(d.nodes, n)
	d.ids[n] = len(d.nodes)
	return len(d.nodes)
}

func pair(a, b int) graph.Node {
	return graph.Node{Kind: graph.Join, A: a, B: b}
}

// Re-Pair counts non-overlapping occurrences of each adjacent pair.
// Prefer is the shared Fari rule. Earlier first sightings have greater age.
func frequent(sequence []int) (winner graph.Node, found bool) {
	type sightings struct {
		count, age uint64
		end        int
	}
	counts := make(map[graph.Node]sightings)
	var best sightings
	for i := 0; i+1 < len(sequence); i++ {
		key := pair(sequence[i], sequence[i+1])
		s := counts[key]
		if i < s.end {
			continue
		}
		if s.count == 0 {
			s.age = uint64(len(sequence) - i)
		}
		s.count++
		s.end = i + 2
		counts[key] = s
		if s.count >= 2 && decision.Prefer(s.count, best.count, s.age, best.age) {
			best, winner, found = s, key, true
		}
	}
	return winner, found
}

func (d *dictionary) phrases(sequence []int) []int {
	for {
		key, ok := frequent(sequence)
		if !ok {
			return sequence
		}
		id := d.intern(key)
		next := sequence[:0]
		for i := 0; i < len(sequence); {
			if i+1 < len(sequence) && sequence[i] == key.A && sequence[i+1] == key.B {
				next = append(next, id)
				i += 2
			} else {
				next = append(next, sequence[i])
				i++
			}
		}
		sequence = next
	}
}

// Balance the remaining sequence without changing playback order.
func (d *dictionary) concatenate(sequence []int) int {
	if len(sequence) == 1 {
		return sequence[0]
	}
	mid := len(sequence) / 2
	left := d.concatenate(sequence[:mid])
	right := d.concatenate(sequence[mid:])
	return d.intern(pair(left, right))
}
