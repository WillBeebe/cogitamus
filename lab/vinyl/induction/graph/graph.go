// Package graph defines the shared vocabulary and wire format for an induced
// performance. IDs start at one and point backwards. The last node is the root.
package graph

import (
	"errors"
	"fmt"

	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
)

const (
	MaxNodes  = 4096
	MaxBlocks = 3000
	MaxTones  = 6
)

type Kind uint8

const (
	Atom  Kind = 1 // Tone sounds for the enclosing event.
	Mix   Kind = 2 // A and B sound together.
	Event Kind = 3 // A blocks of voice B. Zero B means silence.
	Join  Kind = 4 // Play A followed by B.
)

type Node struct {
	Kind Kind
	A, B int
	Tone sound.Tone
}

// Encode emits one canonical 40-bit word per node.
func Encode(nodes []Node) ([]uint64, error) {
	if err := validate(nodes); err != nil {
		return nil, err
	}
	words := make([]uint64, len(nodes))
	for i, n := range nodes {
		word := uint64(n.Kind) << 36
		if n.Kind == Atom {
			t := n.Tone
			word |= uint64(t.Freq)<<21 | uint64(t.Amp)<<13 | uint64(t.Decay)<<6 | uint64(t.Phase)
		} else {
			word |= uint64(n.A)<<16 | uint64(n.B)
		}
		words[i] = word
	}
	return words, nil
}

// Decode rejects reserved bits and malformed or oversized performances.
func Decode(words []uint64) ([]Node, error) {
	if len(words) == 0 || len(words) > MaxNodes {
		return nil, errors.New("graph: expected 1–4096 words")
	}
	nodes := make([]Node, len(words))
	for i, word := range words {
		n := Node{Kind: Kind(word >> 36)}
		if word >= 1<<40 || (n.Kind != Atom && word&(15<<32) != 0) {
			return nil, fmt.Errorf("graph: noncanonical word %d", i+1)
		}
		if n.Kind == Atom {
			n.Tone = sound.Tone{
				Freq: int(word >> 21 & 32767), Amp: int(word >> 13 & 255),
				Decay: int(word >> 6 & 127), Phase: int(word & 63),
			}
		} else {
			n.A, n.B = int(word>>16&65535), int(word&65535)
		}
		nodes[i] = n
	}
	if err := validate(nodes); err != nil {
		return nil, err
	}
	return nodes, nil
}

// Compute sizes before expanding any shared subtree. A voice has positive
// tone count and a performance has positive duration. Zero in both fields
// signals a missing or forward reference.
func validate(nodes []Node) error {
	if len(nodes) == 0 || len(nodes) > MaxNodes {
		return errors.New("graph: expected 1–4096 nodes")
	}
	type size struct{ tones, blocks int }
	sizes := make([]size, len(nodes)+1)
	used := make([]bool, len(nodes)+1)
	for i, n := range nodes {
		id := i + 1
		child := func(ref int) size {
			if ref <= 0 || ref >= id {
				return size{}
			}
			used[ref] = true
			return sizes[ref]
		}
		if n.Kind != Atom && n.Tone != (sound.Tone{}) {
			return fmt.Errorf("graph: unexpected tone at node %d", id)
		}
		switch n.Kind {
		case Atom:
			if n.A != 0 || n.B != 0 || !n.Tone.Valid() {
				return fmt.Errorf("graph: invalid atom %d", id)
			}
			sizes[id].tones = 1
		case Mix:
			a, b := child(n.A).tones, child(n.B).tones
			if a == 0 || b == 0 || a+b > MaxTones {
				return fmt.Errorf("graph: invalid mix %d", id)
			}
			sizes[id].tones = a + b
		case Event:
			if n.A < 1 || n.A > MaxBlocks || (n.B != 0 && child(n.B).tones == 0) {
				return fmt.Errorf("graph: invalid event %d", id)
			}
			sizes[id].blocks = n.A
		case Join:
			a, b := child(n.A).blocks, child(n.B).blocks
			if a == 0 || b == 0 || a+b > MaxBlocks {
				return fmt.Errorf("graph: invalid join %d", id)
			}
			sizes[id].blocks = a + b
		default:
			return fmt.Errorf("graph: unknown kind at node %d", id)
		}
	}
	if sizes[len(nodes)].blocks == 0 {
		return errors.New("graph: root must play a performance")
	}
	// Every edge points backwards. If all earlier nodes have a parent,
	// following parents from any one of them must reach the unique root.
	for id := 1; id < len(nodes); id++ {
		if !used[id] {
			return fmt.Errorf("graph: orphan node %d", id)
		}
	}
	return nil
}

// Expand returns each event occurrence and its original node ID in playback
// order. Repeated occurrences receive independent tone slices.
func Expand(nodes []Node) (events []sound.Event, ids []int, err error) {
	if err := validate(nodes); err != nil {
		return nil, nil, err
	}
	var play func(int)
	play = func(id int) {
		n := nodes[id-1]
		switch n.Kind {
		case Join, Mix:
			play(n.A)
			play(n.B)
		case Event:
			ids = append(ids, id)
			events = append(events, sound.Event{Blocks: n.A})
			if n.B != 0 {
				play(n.B)
			}
		case Atom:
			e := &events[len(events)-1]
			e.Tones = append(e.Tones, n.Tone)
		}
	}
	play(len(nodes))
	return events, ids, nil
}
