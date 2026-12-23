// Package replay measures local, ordered, signed packet exchanges between two
// independent vocabulary pools. Callers supply the observations in advance.
package replay

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/WillBeebe/cogitamus/lab/living/engine"
	"github.com/WillBeebe/cogitamus/lab/living/fixture"
	"github.com/WillBeebe/cogitamus/lab/living/transport"
)

const (
	rotation = 64
	deadline = 11 * time.Millisecond
)

var profileNames = [...]string{"fixed", "pack-only", "equal", "shared", "shared-gated", "equal-gated", "shared-gated-blind"}

// Summary counts complete signed packets. PacketBytes includes the encoded
// payload. SignedBytes adds the terminal seals to PacketBytes. Seal costs
// belong to the kind whose observation closes the segment.
type Summary struct {
	Windows, IDs, PhraseWindows                              int
	PayloadBytes, PacketBytes, SealBytes, SignedBytes, Seals int
	P50MS, P95MS, P99MS, MaxMS                               float64
	Misses                                                   int
}

// Checkpoint reports the first completed window at or beyond each decile.
// Very short replays can have multiple deciles on a single window.
type Checkpoint struct {
	Percent, Windows int
	Occupied         map[string]int
}

type Report struct {
	Profile     uint8
	Name        string
	PoolSetupMS float64
	Overall     Summary
	ByKind      map[string]Summary
	Stats       map[string]engine.PoolStats
	Occupancy   []Checkpoint
}

type sample struct {
	ids, payload, packet, seal int
	phrases                    bool
	elapsed                    time.Duration
}
type accumulator struct {
	counts Summary
	times  []time.Duration
}

func (a *accumulator) add(s sample) {
	v := &a.counts
	v.Windows++
	v.IDs += s.ids
	if s.phrases {
		v.PhraseWindows++
	}
	v.PayloadBytes += s.payload
	v.PacketBytes += s.packet
	v.SealBytes += s.seal
	v.SignedBytes += s.packet + s.seal
	if s.seal > 0 {
		v.Seals++
	}
	if s.elapsed > deadline {
		v.Misses++
	}
	a.times = append(a.times, s.elapsed)
}
func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
func (a *accumulator) summary() Summary {
	v := a.counts
	slices.Sort(a.times)
	// Nearest rank, with the first sample at rank one.
	quantile := func(p int) float64 { return ms(a.times[(len(a.times)*p-1)/100]) }
	v.P50MS = quantile(50)
	v.P95MS = quantile(95)
	v.P99MS = quantile(99)
	v.MaxMS = quantile(100)
	return v
}

type pair struct {
	tx, rx *engine.Pool
	wire   *transport.Session
}

// step includes transport creation and finalization, without warming either
// vocabulary on the current window. Both endpoints consume the signed bytes
// before the next offer. Only the verifier receives the serialized packet.
func (p *pair) step(w fixture.Window, finish bool) (sample, error) {
	start := time.Now()
	var err error
	if p.wire == nil {
		p.wire, err = transport.New()
		if err != nil {
			return sample{}, err
		}
	}
	payload, err := p.tx.Offer(w.Kind, w.IDs)
	if err != nil {
		return sample{}, err
	}
	if len(payload) == 0 {
		return sample{}, errors.New("empty offer")
	}
	s := sample{ids: len(w.IDs), payload: len(payload), phrases: payload[0]&8 != 0}
	signed, err := p.wire.Sign(payload)
	if err != nil {
		return sample{}, err
	}
	s.packet = len(signed)
	opened, err := p.wire.Open(signed)
	if err != nil {
		return sample{}, err
	}
	if !bytes.Equal(opened, payload) {
		return sample{}, errors.New("transport payload mismatch")
	}
	kind, plain, err := p.rx.Accept(opened)
	if err != nil {
		return sample{}, err
	}
	senderKind, senderPlain, err := p.tx.Accept(payload)
	if err != nil {
		return sample{}, err
	}
	if kind != w.Kind || senderKind != w.Kind || !slices.Equal(plain, w.IDs) || !slices.Equal(senderPlain, w.IDs) {
		return sample{}, errors.New("observation did not round-trip")
	}
	if p.tx.Tag() != p.rx.Tag() {
		return sample{}, errors.New("pool state mismatch")
	}
	if finish {
		s.seal, err = p.wire.Seal()
		if err != nil {
			return sample{}, err
		}
		p.wire = nil
	}
	s.elapsed = time.Since(start)
	return s, nil
}

// Run replays one profile from a cold vocabulary. PoolSetupMS is the
// separate one-time allocation cost. Each per-window sample includes any
// Nexum session creation and seal verification on that window. Data loading,
// observation extraction, statistics collection and I/O are outside timing.
func Run(profile uint8, windows []fixture.Window) (Report, error) {
	if int(profile) >= len(profileNames) || len(windows) == 0 {
		return Report{}, errors.New("replay: invalid profile or empty input")
	}
	start := time.Now()
	tx, err := engine.NewPool(profile)
	if err != nil {
		return Report{}, err
	}
	rx, err := engine.NewPool(profile)
	if err != nil {
		return Report{}, err
	}
	setup := time.Since(start)
	p := pair{tx: tx, rx: rx}
	r := Report{Profile: profile, Name: profileNames[profile], PoolSetupMS: ms(setup), ByKind: make(map[string]Summary)}
	total := accumulator{times: make([]time.Duration, 0, len(windows))}
	byKind := make(map[string]*accumulator)
	decile := 1
	for i, w := range windows {
		n := i + 1
		s, err := p.step(w, n%rotation == 0 || n == len(windows))
		if err != nil {
			return Report{}, fmt.Errorf("replay %s window %d: %w", r.Name, n, err)
		}
		total.add(s)
		group := byKind[w.Kind]
		if group == nil {
			group = &accumulator{}
			byKind[w.Kind] = group
		}
		group.add(s)
		for decile <= 10 && n*10 >= len(windows)*decile {
			point := Checkpoint{Percent: decile * 10, Windows: n, Occupied: make(map[string]int)}
			for kind, stat := range tx.Stats() {
				point.Occupied[kind] = stat.Occupied
			}
			r.Occupancy = append(r.Occupancy, point)
			decile++
		}
	}
	r.Stats = maps.Clone(tx.Stats())
	if !maps.Equal(r.Stats, rx.Stats()) {
		return Report{}, errors.New("replay: final pool counters differ")
	}
	r.Overall = total.summary()
	for kind, group := range byKind {
		r.ByKind[kind] = group.summary()
	}
	return r, nil
}
