package metalearn

import (
	"errors"
	"math"
)

// Bank carries three learned rules and a distribution over four strategies.
type Bank struct {
	Rules   [3]Lesson
	Weights [4]float64
}

// Apportion the mixture in millionths, breaking equal remainders in wire order.
func mixShares(w [4]float64) (parts [4]int, err error) {
	total := w[0] + w[1] + w[2] + w[3]
	if !(math.Abs(total-1) <= 1e-8) {
		return parts, errors.New("metalearn: expected finite unit mixture")
	}
	left := lessonScale
	for i, x := range w {
		if x < 0 {
			return parts, errors.New("metalearn: negative mixture weight")
		}
		mass := x / total * lessonScale
		parts[i] = int(mass)
		w[i] = mass - float64(parts[i])
		left -= parts[i]
	}
	for ; left > 0; left-- {
		best := 0
		for i, x := range w {
			if x > w[best] {
				best = i
			}
		}
		parts[best]++
		w[best] = -1
	}
	return parts, nil
}

// Tokens emits one 64-symbol Fari frame. Three headerless 531 v1 payloads
// precede four weights using the same offset base-1001 representation.
func (b Bank) Tokens() ([]uint16, error) {
	parts, err := mixShares(b.Weights)
	if err != nil {
		return nil, err
	}
	out := make([]uint16, 2, 64)
	out[0], out[1] = 532, 1
	for _, rule := range b.Rules {
		t, err := rule.Tokens()
		if err != nil {
			return nil, err
		}
		out = append(out, t[2:]...)
	}
	for _, n := range parts {
		out = append(out, uint16(n/1001+1), uint16(n%1001+1))
	}
	return out, nil
}

// DecodeBank checks every rule row and the mixture independently.
func DecodeBank(t []uint16) (Bank, error) {
	bad := errors.New("metalearn: incompatible Fari bank")
	if len(t) != 64 || t[0] != 532 || t[1] != 1 {
		return Bank{}, bad
	}
	t = t[2:]
	var b Bank
	packet := [20]uint16{531, 1}
	for i := range b.Rules {
		copy(packet[2:], t[:18])
		rule, err := Decode(packet[:])
		if err != nil {
			return Bank{}, err
		}
		b.Rules[i] = rule
		t = t[18:]
	}
	left := lessonScale
	for i := range b.Weights {
		hi, lo := int(t[0])-1, int(t[1])-1
		n := hi*1001 + lo
		if hi < 0 || lo < 0 || lo >= 1001 || n > left {
			return Bank{}, bad
		}
		b.Weights[i] = float64(n) / lessonScale
		left -= n
		t = t[2:]
	}
	if left != 0 {
		return Bank{}, bad
	}
	return b, nil
}

// Quantized returns the bank inherited after a handoff. As with Lesson,
// use Tokens to validate external distributions first.
func (b Bank) Quantized() Bank {
	for i, rule := range b.Rules {
		b.Rules[i] = rule.Quantized()
	}
	w, err := mixShares(b.Weights)
	if err != nil {
		panic(err)
	}
	for i, n := range w {
		b.Weights[i] = float64(n) / lessonScale
	}
	return b
}
