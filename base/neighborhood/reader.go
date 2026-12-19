// Package neighborhood assembles out-of-order reports for one Cogitamus
// event loop. Memoria supplies the calibrated forecasts and routing policy.
package neighborhood

//go:generate sh -c "faric go -package rules receipt.fari >internal/rules/receipt_gen.go"

import (
	"errors"

	"github.com/WillBeebe/cogitamus/base/neighborhood/internal/rules"
	n "github.com/WillBeebe/memoria/neighborhood"
	p "github.com/WillBeebe/memoria/neighborhood/partners"
)

var (
	ErrContacts   = errors.New("neighborhood: missing or incompatible contact memory")
	ErrWindow     = errors.New("neighborhood: wrong or closed window")
	ErrReading    = errors.New("neighborhood: invalid report")
	ErrConflict   = errors.New("neighborhood: conflicting reports, abandon this window")
	ErrIncomplete = errors.New("neighborhood: missing reports")
)

type Report struct {
	Tick    uint64
	Subject int
	Late    uint8
}
type Schedule struct {
	Tick    uint64
	Subject n.Address
	Active  bool
}
type Ask func(tick uint64, subject n.Address) (Schedule, bool)

// Reader owns one ordered stream. Serialize calls on its event loop. Share
// the immutable model among streams. A missing window never supplies data.
type Reader struct {
	engine     *n.Engine
	memory     *p.Reader
	last, tick uint64
	counts     [n.Leaves]uint8
	seen       [n.Leaves]bool
	total      int
	conflict   bool
}

func New(model *n.Model) (*Reader, error) {
	engine, err := n.NewWithPeers(model, n.Selective, n.Spread)
	if err != nil {
		return nil, err
	}
	return &Reader{engine: engine}, nil
}

func (r *Reader) Begin(tick uint64) error {
	if r.engine == nil || tick <= r.last || r.tick != 0 {
		return ErrWindow
	}
	if r.memory != nil {
		if err := r.engine.SetRoutes(r.memory.Routes()); err != nil {
			return err
		}
	}
	r.tick = tick
	return nil
}

// Offer returns true only for a newly recorded measurement. A contradiction
// invalidates the whole window so arrival order cannot choose the winner.
func (r *Reader) Offer(msg Report) (bool, error) {
	if msg.Subject < 0 || msg.Subject >= n.Leaves || msg.Late > n.Nodes {
		return false, ErrReading
	}
	if r.conflict {
		return false, ErrConflict
	}
	i := msg.Subject
	action, err := rules.Admit(r.tick != 0 && msg.Tick == r.tick, r.seen[i], r.counts[i] == msg.Late)
	if err != nil {
		return false, err
	}
	switch action {
	case rules.AdmissionReject:
		return false, ErrWindow
	case rules.AdmissionIgnore:
		return false, nil
	case rules.AdmissionConflict:
		r.conflict = true
		return false, ErrConflict
	case rules.AdmissionRecord:
		r.counts[i] = msg.Late
		r.seen[i] = true
		r.total++
		return true, nil
	default:
		return false, ErrReading
	}
}

func (r *Reader) close() {
	r.last = r.tick
	r.tick = 0
	r.total = 0
	r.conflict = false
	clear(r.seen[:])
}

// Abandon explicitly drops an incomplete or disputed window. It never
// produces a decision and cannot be used to replay a closed tick.
func (r *Reader) Abandon() error {
	if r.tick == 0 {
		return ErrWindow
	}
	r.close()
	return nil
}

// NewAdaptive gives a single reader exclusive use of a contact memory.
// Begin copies its choices before receipt collection. Keep the memory on
// the same event loop and save it only between complete practice windows.
func NewAdaptive(model *n.Model, memory *p.Reader) (*Reader, error) {
	if !memory.Compatible(model) {
		return nil, ErrContacts
	}
	engine, err := n.New(model, n.Selective)
	if err != nil {
		return nil, err
	}
	return &Reader{engine: engine, memory: memory, last: memory.Last()}, nil
}

func (r *Reader) ready() error {
	if r.tick == 0 {
		return ErrWindow
	}
	if r.conflict {
		return ErrConflict
	}
	if r.total != n.Leaves {
		return ErrIncomplete
	}
	return nil
}

func verified(ask Ask) n.Lookup {
	if ask == nil {
		return nil
	}
	return func(tick uint64, a n.Address) (bool, bool) {
		reply, received := ask(tick, a)
		current, err := rules.CurrentReply(received, tick == reply.Tick, a == reply.Subject)
		return reply.Active, current && err == nil
	}
}

// Resolve returns an investigation request through Result.Root. It cannot
// update contact history. Ask and trace must not re-enter this reader.
func (r *Reader) Resolve(ask Ask, trace func(n.Event)) (n.Result, error) {
	if err := r.ready(); err != nil {
		return n.Result{}, err
	}
	result, err := r.engine.Step(r.tick, r.counts[:], verified(ask), trace)
	if err == nil {
		r.close()
	}
	return result, err
}

// Practice spends the same one-question budget on verified training windows.
// Never pass held-out events or predicted observations to this method.
func (r *Reader) Practice(ask Ask) (n.Result, error) {
	if r.memory == nil {
		return n.Result{}, ErrContacts
	}
	if err := r.ready(); err != nil {
		return n.Result{}, err
	}
	if sealed, _ := r.engine.Routes(); sealed != r.memory.Routes() {
		return n.Result{}, ErrContacts
	}
	result, err := r.memory.Practice(r.tick, r.counts[:], verified(ask))
	if err == nil {
		r.close()
	}
	return result, err
}
