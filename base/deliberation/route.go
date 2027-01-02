// Package deliberation asks bounded, read-only questions about earlier receipts.
// Decisions, identities, storage and authority remain with the caller.
package deliberation

//go:generate sh -c "go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -package deliberation -func Curiosity -route /curiosity curiosity.fari > curiosity_gen.go.tmp && mv curiosity_gen.go.tmp curiosity_gen.go"

// Sample is a frozen estimate from disjoint, completed roots.
// Unseen and sparse classes receive a check. Never learn from a prediction.
type Sample struct{ Observations, Concerns uint64 }

func (s Sample) Ask() bool {
	if s.Concerns > s.Observations {
		return true
	}
	ask, err := Curiosity(CuriosityInput{Observations: s.Observations, Concerns: s.Concerns, Half: s.Observations / 2})
	return err != nil || ask
}

type Question uint8

const (
	Exact Question = iota
	Related
)

type Finding uint8

const (
	Missing Finding = iota
	Clear
	Unresolved
	Protected
)

type Advice uint8

const (
	Preserve Advice = iota
	Reconcile
	RecheckEligibility
	CheckChangedScope
)

type Policy uint8

const (
	Baseline Policy = iota
	ExactOnly
	Both
	Adaptive
	Learned
)

type Trace struct {
	Lookups        int
	Exact, Related Finding
	Advice         Advice
	Skipped        bool
}

// Inspect compares an exact receipt with weaker evidence from the same intent.
// A definitive exact answer terminates adaptive search. Even a related failure
// can only request fresh evidence. The result never implies a retry or veto.
func Inspect(policy Policy, prior Sample, probe func(Question) Finding) Trace {
	var t Trace
	if policy == Baseline || policy > Learned || probe == nil || policy == Learned && !prior.Ask() {
		t.Skipped = true
		return t
	}
	t.Exact = probe(Exact)
	t.Lookups++
	if policy == Both || policy != ExactOnly && t.Exact == Missing {
		t.Related = probe(Related)
		t.Lookups++
	}
	switch t.Exact {
	case Protected:
		t.Advice = RecheckEligibility
	case Unresolved:
		t.Advice = Reconcile
	case Missing:
		if t.Related == Protected || t.Related == Unresolved {
			t.Advice = CheckChangedScope
		}
	}
	return t
}
