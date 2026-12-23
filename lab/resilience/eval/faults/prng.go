// Package faults implements order-invariant deterministic fault and noise
// injection for Cogitamus resilient intelligence evaluations.
//
// Every random draw is keyed explicitly by (seed, worldID, sourceID, slotID,
// turn, purpose) via SHA-256 into math/rand/v2.NewChaCha8 so results are
// invariant to observation ordering, branch ordering, and execution order.
package faults

import (
	"crypto/sha256"
	"encoding/binary"
	"math/rand/v2"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const prngDomainTag = "cogitamus/resilience/eval/faults/prng/v1\n"

// DrawKey uniquely identifies one order-invariant deterministic PRNG stream.
type DrawKey struct {
	Seed     uint64
	WorldID  string
	SourceID string
	SlotID   spec.SlotID
	Turn     int
	Purpose  string
}

// DeriveSeed hashes key with length-prefixed domain separation via SHA-256 to
// produce a 32-byte ChaCha8 seed independent of execution or slice order.
func DeriveSeed(key DrawKey) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(prngDomainTag))
	writeUint64(h, key.Seed)
	writeString(h, key.WorldID)
	writeString(h, key.SourceID)
	writeString(h, string(key.SlotID))
	writeInt64(h, int64(key.Turn))
	writeString(h, key.Purpose)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// NewChaCha8 returns a local math/rand/v2.ChaCha8 stream keyed by key.
func NewChaCha8(key DrawKey) *rand.ChaCha8 {
	seed := DeriveSeed(key)
	return rand.NewChaCha8(seed)
}

// NewRNG returns a local math/rand/v2.Rand backed by ChaCha8 for the given
// order-invariant draw key.
func NewRNG(seed uint64, worldID, sourceID string, slotID spec.SlotID, turn int, purpose string) *rand.Rand {
	return rand.New(NewChaCha8(DrawKey{
		Seed:     seed,
		WorldID:  worldID,
		SourceID: sourceID,
		SlotID:   slotID,
		Turn:     turn,
		Purpose:  purpose,
	}))
}

func seedFingerprint(key DrawKey) uint64 {
	seed := DeriveSeed(key)
	return binary.BigEndian.Uint64(seed[:8])
}

func writeUint64(h interface{ Write([]byte) (int, error) }, v uint64) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	_, _ = h.Write(buf[:])
}

func writeInt64(h interface{ Write([]byte) (int, error) }, v int64) {
	writeUint64(h, uint64(v))
}

func writeString(h interface{ Write([]byte) (int, error) }, s string) {
	writeUint64(h, uint64(len(s)))
	_, _ = h.Write([]byte(s))
}
