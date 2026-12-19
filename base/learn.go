package base

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strings"

	"github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/base/memoria"
	f "github.com/WillBeebe/cogitamus/lab/forgetting"
)

const Room = "cogitamus-scale-v1"

// Generation separates the immutable observation history (pin) from the
// best candidate so far (incumbent). A rejected candidate loses no data.
type Generation struct {
	Number       int    `json:"generation"`
	Tapes        int    `json:"tapes"`
	Observations int    `json:"observations"`
	Parent       string `json:"parent"`
	Pin          string `json:"pin"`
	Model
	Validation float64 `json:"validation"`
	Accepted   bool    `json:"accepted"`
	Incumbent  Model   `json:"incumbent"`
	Shuffled   Model   `json:"shuffled"`
	Latest     Model   `json:"latest"`
}

type Learner struct {
	dev                []f.Tape
	counts, control    memoria.Counts
	best, shuffled     Model
	loss, shuffledLoss float64
	previous           Generation
}

// NewLearner reserves a separate source pool for selection. Initial
// predictions have probability 1/2 and Brier loss 1/4.
func NewLearner(dev []f.Tape) (*Learner, error) {
	if len(dev) == 0 {
		return nil, errors.New("base: empty development set")
	}
	return &Learner{dev: append([]f.Tape(nil), dev...), loss: .25, shuffledLoss: .25}, nil
}

func brier(m Model, dev []f.Tape) float64 {
	sum := 0.
	for _, tape := range dev {
		mind := m.New()
		for i, bit := range tape {
			t := stride*i + 1
			d := mind.Forecast("scale", t)
			if bit {
				d--
			}
			sum += float64(d * d)
			if err := mind.Observe("scale", t, bit); err != nil {
				panic(err)
			}
		}
	}
	return rounded(sum / float64(len(dev)*len(f.Tape{})))
}

func add(a, b memoria.Counts) memoria.Counts {
	for i := range a {
		a[i] += b[i]
	}
	return a
}

// Learn ingests a complete block. Updates can be replayed from the beginning
// of the same log after restart. An existing snapshot must match its expected
// content. Memoria enforces compare-and-swap on appends.
func (l *Learner) Learn(tapes []f.Tape, pool, exe string) (Generation, error) {
	prev := l.previous
	if len(tapes) == 0 || len(tapes)%6 != 0 || (pool == "" && exe != "") {
		return Generation{}, errors.New("base: use complete six-tape groups and specify a pool for publication")
	}
	block := memoria.Count(tapes)
	counts := add(l.counts, block)
	pin, err := memoria.Pin(Room, prev.Pin, counts)
	if err != nil {
		return Generation{}, err
	}
	if pool != "" {
		stored, err := memoria.Read(pool, Room, pin)
		if errors.Is(err, os.ErrNotExist) && exe != "" {
			var actual string
			actual, stored, err = memoria.Publish(exe, pool, Room, prev.Pin, prev.Tapes, tapes)
			if err == nil && actual != pin {
				return Generation{}, errors.New("base: unexpected Memoria pin")
			}
		}
		if err != nil {
			return Generation{}, err
		}
		if stored != counts {
			return Generation{}, errors.New("base: counter mismatch")
		}
		counts = stored
	}
	shuffled := append([]f.Tape(nil), tapes...)
	for i := range shuffled {
		r := rand.New(rand.NewPCG(18_120_026, uint64(prev.Tapes+i)))
		r.Shuffle(len(shuffled[i]), func(a, b int) { shuffled[i][a], shuffled[i][b] = shuffled[i][b], shuffled[i][a] })
	}
	l.counts = counts
	l.control = add(l.control, memoria.Count(shuffled))
	trial, control := Fit(l.counts), Fit(l.control)
	loss := brier(trial, l.dev)
	accepted := loss < l.loss
	if accepted {
		l.best, l.loss = trial, loss
	}
	if v := brier(control, l.dev); v < l.shuffledLoss {
		l.shuffled, l.shuffledLoss = control, v
	}
	n := prev.Tapes + len(tapes)
	l.previous = Generation{Number: prev.Number + 1, Tapes: n, Observations: n * len(f.Tape{}), Parent: prev.Pin, Pin: pin, Model: trial, Validation: loss, Accepted: accepted, Incumbent: l.best, Shuffled: l.shuffled, Latest: Fit(block)}
	return l.previous, nil
}

// Train handles one development block followed by a stream of training
// blocks. Each block is visible to the caller immediately after it lands.
func Train(r io.Reader, pool, exe string, emit func(Generation) error) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	var learner *Learner
	for {
		var row struct {
			Stage string
			Tapes []string
		}
		open, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil || open != json.Delim('{') {
			return errors.New("base: expected block object")
		}
		haveStage, haveTapes := false, false
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return err
			}
			switch {
			case k == "stage" && !haveStage:
				haveStage = true
				err = d.Decode(&row.Stage)
			case k == "tapes" && !haveTapes:
				haveTapes = true
				err = d.Decode(&row.Tapes)
			default:
				return errors.New("base: duplicate or unexpected block field")
			}
			if err != nil {
				return err
			}
		}
		if _, err = d.Token(); err != nil {
			return err
		}
		if (learner == nil && row.Stage != "dev") || (learner != nil && row.Stage != "train") {
			return errors.New("base: expected development block, then only training blocks")
		}
		tapes := make([]f.Tape, len(row.Tapes))
		for i, s := range row.Tapes {
			if len(s) != len(tapes[i]) {
				return errors.New("base: incomplete tape")
			}
			for j, b := range []byte(s) {
				if b != '0' && b != '1' {
					return errors.New("base: invalid binary reading")
				}
				tapes[i][j] = b == '1'
			}
		}
		if learner == nil {
			learner, err = NewLearner(tapes)
		} else {
			var g Generation
			g, err = learner.Learn(tapes, pool, exe)
			if err == nil {
				err = emit(g)
			}
		}
		if err != nil {
			return err
		}
	}
	if learner == nil || learner.previous.Number == 0 {
		return errors.New("base: no training blocks")
	}
	return nil
}

// Receive verifies a self-contained lab recording and decodes its sole lesson.
// Trust in an external source requires an independently supplied pin.
func Receive(packet []byte) (Model, error) {
	t, err := handoff.Open(packet)
	if err != nil {
		return Model{}, err
	}
	return Decode(t)
}

// Replay loads an evaluation manifest and checks the signed lesson against
// its selected policy. Model code receives just the decoded model.
func Replay(r io.Reader, path string) ([]Generation, Model, error) {
	var history []Generation
	var best Model
	parent := ""
	bound := .25
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	for {
		var g Generation
		if err := d.Decode(&g); err == io.EOF {
			break
		} else if err != nil {
			return nil, Model{}, err
		}
		n := 0
		if len(history) > 0 {
			n = history[len(history)-1].Tapes
		}
		_, err := hex.DecodeString(g.Pin)
		if err != nil || len(g.Pin) != 64 || g.Pin != strings.ToLower(g.Pin) || g.Pin == parent || g.Tapes <= n || (g.Tapes-n)%6 != 0 || g.Tapes > 12_000_000/14 || g.Observations != 16*g.Tapes || g.Validation < 0 || g.Validation > 1 {
			return nil, Model{}, errors.New("base: invalid training record")
		}
		for _, v := range []Model{g.Model, g.Shuffled, g.Latest} {
			if decoded, err := Decode(v.Tokens()); err != nil || decoded != v {
				return nil, Model{}, errors.New("base: invalid parameter")
			}
		}
		if g.Number != len(history)+1 || g.Parent != parent || g.Pin == "" || g.Accepted != (g.Validation < bound) {
			return nil, Model{}, fmt.Errorf("base: inconsistent generation %d", g.Number)
		}
		if g.Accepted {
			best, bound = g.Model, g.Validation
		}
		if g.Incumbent != best {
			return nil, Model{}, errors.New("base: wrong incumbent")
		}
		history = append(history, g)
		parent = g.Pin
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, Model{}, err
	}
	m, err := Receive(raw)
	if err != nil {
		return nil, Model{}, err
	}
	if len(history) == 0 || m != best {
		return nil, Model{}, errors.New("base: lesson does not match history")
	}
	return history, m, nil
}
