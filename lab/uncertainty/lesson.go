// Package uncertainty pairs a frozen instrument model with a teacher's
// empirical error count. A separate receiver controls any subsequent work.
package uncertainty

import (
	"errors"
	"slices"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	r "github.com/WillBeebe/cogitamus/lab/recursive"
	"github.com/WillBeebe/cogitamus/lab/recursive/learn"
	judge "github.com/WillBeebe/cogitamus/review"
)

const (
	Masked    = -1
	Monitor   = 64
	Offset    = 400000
	Standards = 128
	FitRows   = 96
	MinGain   = 4
	opcode    = 526
	version   = 1
)

// Misses refers to the selected rule on the teacher's original 64
// monitoring rows, before the final 256-row refit. It is not a probability.
type Lesson struct {
	Model  r.Model `json:"model"`
	Misses int     `json:"misses"`
}

func Teach(rows []d.Sample, report bool) Lesson {
	fit := learn.Fit(rows, "adaptive")
	lesson := Lesson{fit.Model, Masked}
	if report {
		for _, s := range fit.Stages {
			if s.Accepted {
				lesson.Misses = s.Errors
			}
		}
	}
	return lesson
}

// Review is decided before the receiver sees any independent standards.
// A withheld report is the previous study's no-review control.
func (l Lesson) Review() bool { return judge.Unresolved(l.Misses, learn.Tolerance) }

var errLesson = errors.New("invalid Fari uncertainty report")

// The third symbol is 1 for missing and 2..66 for 0..64 misses.
// The original v2 model follows verbatim, all in one signed response.
func (l Lesson) Tokens() ([]uint16, error) {
	if l.Misses < Masked || l.Misses > Monitor {
		return nil, errLesson
	}
	payload, err := l.Model.Tokens()
	if err != nil {
		return nil, err
	}
	return append([]uint16{opcode, version, uint16(l.Misses + 2)}, payload...), nil
}

func Decode(t []uint16) (Lesson, error) {
	if len(t) < 3 || t[0] != opcode || t[1] != version || t[2] < 1 || t[2] > Monitor+2 {
		return Lesson{}, errLesson
	}
	m, err := r.Decode(t[3:])
	if err != nil {
		return Lesson{}, err
	}
	return Lesson{m, int(t[2]) - 2}, nil
}

// The receiver's local model can use a fifth distinct slot. Only the
// original four-slot teaching model crosses the link.
type Model = r.Model

func Keep(l Lesson) Model {
	return Model{Program: slices.Clone(l.Model.Program), Weights: l.Model.Weights}
}

// StandardsFromTokens reads the separate scale response, which is
// never included in the teacher's payload.
func StandardsFromTokens(t []uint16) ([]d.Sample, error) {
	if len(t) != 1+11*Standards || t[0] != 528 {
		return nil, errors.New("expected one independent review batch")
	}
	return d.DecodeRows(t[1:])
}
