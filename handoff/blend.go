package handoff

import (
	"encoding/binary"
	"fmt"
	"io/fs"
	"math"
	"os"

	"github.com/WillBeebe/cogitamus/handoff/internal/policy"
)

// DefaultTemperature is the frozen discovery temperature from
// memoria/handoff/protocol.md that flattens student logits so reliable teacher
// vote banks dominate without updating frozen student weights.
const DefaultTemperature = 8.0

func validateLogits(logits [3]float64) error {
	for _, x := range logits {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return fmt.Errorf("%w: nonfinite logit", ErrInvalidInput)
		}
	}
	return nil
}

func validateTemp(temperature float64) error {
	if !(temperature > 0) || math.IsInf(temperature, 0) || math.IsNaN(temperature) {
		return fmt.Errorf("%w: invalid temperature %v", ErrInvalidInput, temperature)
	}
	return nil
}

func argmax(probs [3]float64) int {
	best := 0
	for k := 1; k < 3; k++ {
		if probs[k] > probs[best] {
			best = k
		}
	}
	return best
}

// BareSoftmax returns the unassisted frozen student softmax distribution
// (T = 1.0) and deterministic first-highest action index (0..2).
func BareSoftmax(logits [3]float64) ([3]float64, int, error) {
	var p [3]float64
	if err := validateLogits(logits); err != nil {
		return p, -1, err
	}
	peak := max(logits[0], logits[1], logits[2])
	var sum float64
	for k, x := range logits {
		p[k] = math.Exp(x - peak)
		sum += p[k]
	}
	for k := range p {
		p[k] /= sum
	}
	return p, argmax(p), nil
}

// Posterior combines frozen student logits and smoothed teacher vote priors
// matching memoria/handoff/votes.fari and memoria/routing/forecast.go:
//
//	weight[k] = exp((logits[k] - max(logits)) / temperature) * (1 + v[k])
//
// Zero votes recover the bare student distribution at the supplied temperature.
func (v TeacherVotes) Posterior(logits [3]float64, temperature float64) ([3]float64, error) {
	var p [3]float64
	if err := validateTemp(temperature); err != nil {
		return p, err
	}
	if !v.Valid() {
		return p, ErrCellLimit
	}
	if err := validateLogits(logits); err != nil {
		return p, err
	}
	peak := max(logits[0], logits[1], logits[2])
	var sum float64
	for k, x := range logits {
		p[k] = math.Exp((x-peak)/temperature) * float64(1+v[k])
		sum += p[k]
	}
	for k := range p {
		p[k] /= sum
	}
	return p, nil
}

// Decision captures an advisory action choice along with full provenance,
// abstention status, and fail-safe fallback cause.
type Decision struct {
	Action         int
	Probabilities  [3]float64
	UsedTeacher    bool
	Abstained      bool
	FallbackReason string
	VoteSupport    uint64
	Version        string
	VerifyErr      error
}

// ScoreStudent blends a verified VoteBank cell with frozen student logits at
// temperature temp, returning normalized probabilities and chosen action (0..2).
// On unseen contexts (zero teacher votes), ScoreStudent abstains from teacher
// votes and returns the bare student distribution (T = 1.0).
func ScoreStudent(vb VoteBank, a, b int, logits [3]float64, temp float64) ([3]float64, int, error) {
	if err := vb.Valid(); err != nil {
		return [3]float64{}, -1, err
	}
	if vb.Pin == "" {
		return [3]float64{}, -1, fmt.Errorf("%w: unpinned vote bank", ErrInvalidInput)
	}
	if err := validateTemp(temp); err != nil {
		return [3]float64{}, -1, err
	}
	if err := validateLogits(logits); err != nil {
		return [3]float64{}, -1, err
	}
	cell, err := vb.Cell(a, b)
	if err != nil {
		return [3]float64{}, -1, err
	}
	allow, err := policy.AllowHandoff(true, false, cell.Support() > 0, true)
	if err != nil {
		return [3]float64{}, -1, err
	}
	if !allow {
		return BareSoftmax(logits)
	}
	probs, err := cell.Posterior(logits, temp)
	if err != nil {
		return [3]float64{}, -1, err
	}
	return probs, argmax(probs), nil
}

// Blend evaluates frozen student logits against an advisory VoteBank with
// explicit abstention and fail-safe bare-student fallback. Invalid student
// inputs return an error; unverified/unpinned/unseen vote banks fall back to
// bare student predictions with Abstained == true.
func Blend(vb VoteBank, a, b int, logits [3]float64, temp float64) (Decision, error) {
	if a < 0 || a > 2 || b < 0 || b > 2 {
		return Decision{}, fmt.Errorf("%w: context (%d,%d) outside [0..2]", ErrInvalidInput, a, b)
	}
	if err := validateTemp(temp); err != nil {
		return Decision{}, err
	}
	bareProbs, bareAction, err := BareSoftmax(logits)
	if err != nil {
		return Decision{}, err
	}
	frozenOK, err := policy.PreserveFrozenWeights(true, false)
	if err != nil || !frozenOK {
		return Decision{}, fmt.Errorf("%w: frozen-weight invariant check failed", ErrInvalidInput)
	}
	if verr := vb.Valid(); verr != nil || vb.Pin == "" {
		if verr == nil {
			verr = fmt.Errorf("%w: missing vote-bank pin", ErrPinMismatch)
		}
		return Decision{
			Action:         bareAction,
			Probabilities:  bareProbs,
			UsedTeacher:    false,
			Abstained:      true,
			FallbackReason: "tampered_or_unverified",
			VerifyErr:      verr,
		}, nil
	}
	cell := vb.Cells[3*a+b]
	support := cell.Support()
	allow, err := policy.AllowHandoff(true, false, support > 0, true)
	if err != nil {
		return Decision{}, err
	}
	if !allow {
		return Decision{
			Action:         bareAction,
			Probabilities:  bareProbs,
			UsedTeacher:    false,
			Abstained:      true,
			FallbackReason: "unseen_context",
			VoteSupport:    0,
			Version:        vb.Pin,
		}, nil
	}
	probs, err := cell.Posterior(logits, temp)
	if err != nil {
		return Decision{}, err
	}
	return Decision{
		Action:        argmax(probs),
		Probabilities: probs,
		UsedTeacher:   true,
		Abstained:     false,
		VoteSupport:   support,
		Version:       vb.Pin,
	}, nil
}

// FrozenStudent produces first-token/action logits for a (a, b) context without
// modifying any internal model parameters.
type FrozenStudent interface {
	Score(a, b int) ([3]float64, error)
}

// LinearFrozenStudent is a deterministic, immutable in-process student model
// holding fixed per-context action logits. Its weights cannot be mutated after
// construction and can be audited via WeightsDigest.
type LinearFrozenStudent struct {
	weights [9][3]float64
}

// NewLinearFrozenStudent copies and freezes the supplied logit table.
func NewLinearFrozenStudent(weights [9][3]float64) (*LinearFrozenStudent, error) {
	for i, row := range weights {
		if err := validateLogits(row); err != nil {
			return nil, fmt.Errorf("context %d: %w", i, err)
		}
	}
	return &LinearFrozenStudent{weights: weights}, nil
}

// Score returns the frozen logits for context (a, b) without mutating weights.
func (s *LinearFrozenStudent) Score(a, b int) ([3]float64, error) {
	if s == nil || a < 0 || a > 2 || b < 0 || b > 2 {
		return [3]float64{}, fmt.Errorf("%w: invalid student or context", ErrInvalidInput)
	}
	return s.weights[3*a+b], nil
}

// WeightsDigest returns the SHA-256 hex digest of all frozen IEEE-754 weights.
func (s *LinearFrozenStudent) WeightsDigest() string {
	var buf [9 * 3 * 8]byte
	pos := 0
	for _, row := range s.weights {
		for _, w := range row {
			binary.LittleEndian.PutUint64(buf[pos:pos+8], math.Float64bits(w))
			pos += 8
		}
	}
	return sha256Hex(buf[:])
}

// Planner pairs a FrozenStudent with an optional SHA-256-pinned advisory
// VoteBank. Verification failures, tampering, or unseen contexts never fail
// decisions fatally; they abstain cleanly and fall back to the bare student.
type Planner struct {
	student   FrozenStudent
	temp      float64
	bank      *VoteBank
	verifyErr error
}

// NewPlannerFromFS opens and verifies a pinned vote-bank snapshot from root.
// Verification failures are recorded non-fatally so Decide always falls back
// cleanly to the bare frozen student.
func NewPlannerFromFS(student FrozenStudent, root fs.FS, room, expectedPin string, temp float64) (*Planner, error) {
	if student == nil {
		return nil, fmt.Errorf("%w: nil frozen student", ErrInvalidInput)
	}
	if err := validateTemp(temp); err != nil {
		return nil, err
	}
	p := &Planner{student: student, temp: temp}
	if expectedPin == "" {
		p.verifyErr = fmt.Errorf("%w: empty pin", ErrPinMismatch)
		return p, nil
	}
	r, err := Open(root, room, expectedPin)
	if err != nil {
		p.verifyErr = err
		return p, nil
	}
	vb := r.VoteBank()
	p.bank = &vb
	return p, nil
}

// NewPlannerFromDir opens and verifies a pinned vote-bank snapshot under dir.
// If dir cannot be opened or snapshot verification fails, Decide falls back
// safely to the bare frozen student.
func NewPlannerFromDir(student FrozenStudent, dir, room, expectedPin string, temp float64) (*Planner, error) {
	if student == nil {
		return nil, fmt.Errorf("%w: nil frozen student", ErrInvalidInput)
	}
	if err := validateTemp(temp); err != nil {
		return nil, err
	}
	p := &Planner{student: student, temp: temp}
	if dir == "" || expectedPin == "" {
		p.verifyErr = fmt.Errorf("%w: missing directory or pin", ErrPinMismatch)
		return p, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		p.verifyErr = err
		return p, nil
	}
	defer root.Close()
	r, err := Open(root.FS(), room, expectedPin)
	if err != nil {
		p.verifyErr = err
		return p, nil
	}
	vb := r.VoteBank()
	p.bank = &vb
	return p, nil
}

// NewPlannerFromEnvelope verifies a signed Fari teach envelope against expectedPin.
// Verification or pin failures fall back cleanly to the bare frozen student.
func NewPlannerFromEnvelope(student FrozenStudent, envelope []byte, expectedPin string, temp float64) (*Planner, error) {
	if student == nil {
		return nil, fmt.Errorf("%w: nil frozen student", ErrInvalidInput)
	}
	if err := validateTemp(temp); err != nil {
		return nil, err
	}
	p := &Planner{student: student, temp: temp}
	vb, err := OpenVoteBank(envelope, expectedPin)
	if err != nil {
		p.verifyErr = err
		return p, nil
	}
	p.bank = &vb
	return p, nil
}

// VerifyErr returns any snapshot/envelope verification error captured at load.
func (p *Planner) VerifyErr() error {
	if p == nil {
		return fmt.Errorf("%w: nil planner", ErrInvalidInput)
	}
	return p.verifyErr
}

// Decide scores context (a, b) with the frozen student and optionally blends
// verified teacher votes. On tamper/verification failure or unseen context,
// Decide abstains from teacher votes and returns the bare student choice.
func (p *Planner) Decide(a, b int) (Decision, error) {
	if p == nil || p.student == nil {
		return Decision{}, fmt.Errorf("%w: uninitialized planner", ErrInvalidInput)
	}
	logits, err := p.student.Score(a, b)
	if err != nil {
		return Decision{}, err
	}
	if p.verifyErr != nil || p.bank == nil {
		bareProbs, bareAction, berr := BareSoftmax(logits)
		if berr != nil {
			return Decision{}, berr
		}
		return Decision{
			Action:         bareAction,
			Probabilities:  bareProbs,
			UsedTeacher:    false,
			Abstained:      true,
			FallbackReason: "tampered_or_unverified",
			VerifyErr:      p.verifyErr,
		}, nil
	}
	return Blend(*p.bank, a, b, logits, p.temp)
}

// FormatAdvisoryPrompt renders an adaptive minimum-decimal percentage prompt
// for history using this planner's verified bank. Returns "" on unverified or
// abstained cells.
func (p *Planner) FormatAdvisoryPrompt(history string, digits int) (string, PrecisionResult, error) {
	a, b, err := Context(history)
	if err != nil {
		return "", PrecisionResult{}, err
	}
	if p == nil || p.verifyErr != nil || p.bank == nil {
		return "", PrecisionResult{Places: Auto, Leader: -1, Abstained: true}, nil
	}
	cell, err := p.bank.Cell(a, b)
	if err != nil {
		return "", PrecisionResult{}, err
	}
	return FormatPrompt(history, cell, digits)
}
