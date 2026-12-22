// Package store transfers an ordered graph as a bundle of pinned Memoria rooms.
// The reader needs the bundle and an independently supplied pin, never the CLI.
package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/WillBeebe/cogitamus/base/memoria"
)

const (
	MaxWords = 4096
	MaxBytes = 2 << 20
	version  = "vinyl-graph-v1"
)

type bundle struct {
	Version string `json:"version"`
	Rooms   []room `json:"rooms"`
}

type room struct {
	Pin      string          `json:"pin"`
	Snapshot json.RawMessage `json:"snapshot"`
}

func name(i int) string        { return fmt.Sprintf("%s-%04d", version, i) }
func digest(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

// A level v crosses exactly v of the 32 thresholds. The first eight addresses
// carry five bits each, least significant first. Address nine checks the slot.
func measurements(i int, word uint64) []memoria.Event {
	events := make([]memoria.Event, 0, 9*32)
	for cell := range 9 {
		level := int(word>>(5*cell)) & 31
		if cell == 8 {
			level = i % 32
		}
		for threshold := range 32 {
			e := memoria.Event{X: cell / 3, Y: cell % 3}
			if level > threshold {
				e.Bit = 1
			}
			events = append(events, e)
		}
	}
	return events
}

// Save publishes each 40-bit word to its own room in a fresh temporary pool.
// Only the immutable native snapshots cross the process boundary.
func Save(cli string, words []uint64) ([]byte, string, error) {
	if cli == "" || len(words) == 0 || len(words) > MaxWords {
		return nil, "", errors.New("store: expected a Memoria executable and 1–4096 words")
	}
	for i, word := range words {
		if word >= 1<<40 {
			return nil, "", fmt.Errorf("store: word %d exceeds 40 bits", i)
		}
	}
	pool, err := os.MkdirTemp("", "vinyl-graph-")
	if err != nil {
		return nil, "", err
	}
	defer os.RemoveAll(pool)
	b := bundle{Version: version, Rooms: make([]room, len(words))}
	for i, word := range words {
		group := name(i)
		pin, _, err := memoria.PublishEvents(cli, pool, group, "", 0, measurements(i, word))
		if err != nil {
			return nil, "", fmt.Errorf("store: publish %s: %w", group, err)
		}
		raw, err := os.ReadFile(filepath.Join(pool, group, pin+".json"))
		if err != nil {
			return nil, "", err
		}
		if digest(raw) != pin {
			return nil, "", fmt.Errorf("store: changed snapshot %s", group)
		}
		b.Rooms[i] = room{Pin: pin, Snapshot: raw}
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return nil, "", err
	}
	if len(raw) > MaxBytes {
		return nil, "", errors.New("store: oversized bundle")
	}
	return raw, digest(raw), nil
}

// Load verifies the entire bundle before returning any word. PinEvents rebuilds
// the native schema, room name, initial version and expected writer registry
// from the counts, so even a re-pinned bundle cannot substitute another room.
func Load(data []byte, pin string) ([]uint64, error) {
	if len(data) == 0 || len(data) > MaxBytes || len(pin) != 64 || digest(data) != pin {
		return nil, errors.New("store: wrong bundle size or pin")
	}
	var b bundle
	if json.Unmarshal(data, &b) != nil || b.Version != version || len(b.Rooms) == 0 || len(b.Rooms) > MaxWords {
		return nil, errors.New("store: invalid graph bundle")
	}
	canonical, err := json.Marshal(b)
	if err != nil || !bytes.Equal(canonical, data) {
		return nil, errors.New("store: noncanonical bundle")
	}
	words := make([]uint64, len(b.Rooms))
	for i, r := range b.Rooms {
		var s struct {
			Counts memoria.Counts `json:"counts"`
		}
		if digest(r.Snapshot) != r.Pin || json.Unmarshal(r.Snapshot, &s) != nil {
			return nil, fmt.Errorf("store: damaged snapshot %d", i)
		}
		for cell := range 8 {
			level := s.Counts[3*cell+1]
			if uint(level) >= 32 {
				return nil, fmt.Errorf("store: invalid level in room %d", i)
			}
			words[i] |= uint64(level) << (5 * cell)
		}
		want, err := memoria.Events(measurements(i, words[i]))
		if err != nil || want != s.Counts {
			return nil, fmt.Errorf("store: inconsistent counts in room %d", i)
		}
		expected, err := memoria.PinEvents(name(i), "", want)
		if err != nil || expected != r.Pin {
			return nil, fmt.Errorf("store: incompatible snapshot %d", i)
		}
	}
	return words, nil
}
