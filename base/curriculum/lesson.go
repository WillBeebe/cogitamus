// Package curriculum transfers the distribution of shared sensor directions.
package curriculum

import (
	"errors"
	"math"
)

const (
	Directions = 24
	ppm        = 1_000_000
)

// Prior assigns one probability to each direction in the shared order.
type Prior [Directions]float64

// Uniform starts a fresh lineage with equal probability in every direction.
func Uniform() Prior {
	var p Prior
	for i := range p {
		p[i] = 1.0 / Directions
	}
	return p
}

// apportion normalizes small floating-point drift, then distributes residual
// millionths by largest remainder. A tie favors the lower direction index.
func (p Prior) apportion() ([Directions]int, error) {
	var parts [Directions]int
	total := 0.
	for _, x := range p {
		if x < 0 || math.IsNaN(x) || math.IsInf(x, 0) {
			return parts, errors.New("curriculum: expected finite nonnegative probabilities")
		}
		total += x
	}
	if math.Abs(total-1) > 1e-8 {
		return parts, errors.New("curriculum: probabilities must sum to one")
	}
	left := ppm
	var remainder Prior
	for i, x := range p {
		scaled := x / total * ppm
		parts[i] = int(scaled)
		remainder[i] = scaled - float64(parts[i])
		left -= parts[i]
	}
	for ; left > 0; left-- {
		best := 0
		for j, fraction := range remainder {
			if fraction > remainder[best] {
				best = j
			}
		}
		parts[best]++
		remainder[best] = -1
	}
	return parts, nil
}

// Quantized returns the exact prior a receiver would decode. Internal callers
// must supply a valid distribution. Use Tokens to handle untrusted input.
func (p Prior) Quantized() Prior {
	parts, err := p.apportion()
	if err != nil {
		panic(err)
	}
	for i, n := range parts {
		p[i] = float64(n) / ppm
	}
	return p
}

// Tokens encodes one Fari lesson. Version 1 fixes the order and size. Each
// millionth count travels as two nonzero base-1001 limbs, high limb first.
func (p Prior) Tokens() ([]uint16, error) {
	parts, err := p.apportion()
	if err != nil {
		return nil, err
	}
	out := make([]uint16, 2, 2+2*Directions)
	out[0], out[1] = 530, 1
	for _, n := range parts {
		out = append(out, uint16(1+n/1001), uint16(1+n%1001))
	}
	return out, nil
}

// Decode checks the fixed shape, canonical limbs and exact unit mass.
func Decode(t []uint16) (Prior, error) {
	bad := errors.New("curriculum: incompatible Fari direction lesson")
	if len(t) != 2+2*Directions || t[0] != 530 || t[1] != 1 {
		return Prior{}, bad
	}
	var p Prior
	left := ppm
	for i := range p {
		hi, lo := int(t[2+2*i])-1, int(t[3+2*i])-1
		n := hi*1001 + lo
		if hi < 0 || lo < 0 || lo >= 1001 || n > left {
			return Prior{}, bad
		}
		p[i] = float64(n) / ppm
		left -= n
	}
	if left != 0 {
		return Prior{}, bad
	}
	return p, nil
}
