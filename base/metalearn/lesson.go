package metalearn

import (
	"errors"
	"math"
)

const lessonScale = 1_000_000

// Lesson holds one distribution per context. No observations or task-local
// state cross the Fari handoff.
type Lesson [3][3]float64

// Uniform is the initial lesson before any evidence arrives.
func Uniform() (l Lesson) {
	for i := range l {
		l[i] = [3]float64{1.0 / 3, 1.0 / 3, 1.0 / 3}
	}
	return l
}

// Allocate exactly one million parts per row. Correct small normalization
// drift before flooring. Tied fractional parts favor the lower index.
func shares(row [3]float64) (parts [3]int, err error) {
	total := row[0] + row[1] + row[2]
	if !(math.Abs(total-1) <= 1e-8) {
		return parts, errors.New("metalearn: expected a finite unit distribution")
	}
	left := lessonScale
	for i, x := range row {
		if x < 0 {
			return parts, errors.New("metalearn: negative probability")
		}
		mass := x / total * lessonScale
		parts[i] = int(mass)
		row[i] = mass - float64(parts[i])
		left -= parts[i]
	}
	for ; left > 0; left-- {
		best := 0
		for i, x := range row {
			if x > row[best] {
				best = i
			}
		}
		parts[best]++
		row[best] = -1
	}
	return parts, nil
}

// Tokens encodes Fari lesson 531 version 1 in row-major order. Each count
// uses two base-1001 limbs, most significant first, with a one-symbol offset.
func (l Lesson) Tokens() ([]uint16, error) {
	out := make([]uint16, 2, 20)
	out[0], out[1] = 531, 1
	for _, row := range l {
		parts, err := shares(row)
		if err != nil {
			return nil, err
		}
		for _, n := range parts {
			out = append(out, uint16(n/1001+1), uint16(n%1001+1))
		}
	}
	return out, nil
}

// Decode requires canonical limbs and checks unit mass separately per row.
func Decode(t []uint16) (Lesson, error) {
	bad := errors.New("metalearn: incompatible Fari lesson")
	if len(t) != 20 || t[0] != 531 || t[1] != 1 {
		return Lesson{}, bad
	}
	t = t[2:]
	var l Lesson
	for i := range l {
		left := lessonScale
		for j := range l[i] {
			hi, lo := int(t[0])-1, int(t[1])-1
			n := hi*1001 + lo
			if hi < 0 || lo < 0 || lo >= 1001 || n > left {
				return Lesson{}, bad
			}
			l[i][j] = float64(n) / lessonScale
			left -= n
			t = t[2:]
		}
		if left != 0 {
			return Lesson{}, bad
		}
	}
	return l, nil
}

// Quantized returns what a fresh receiver will inherit. It assumes an
// internally valid lesson. Tokens validates external distributions.
func (l Lesson) Quantized() Lesson {
	for i, row := range l {
		parts, err := shares(row)
		if err != nil {
			panic(err)
		}
		for j, n := range parts {
			l[i][j] = float64(n) / lessonScale
		}
	}
	return l
}
