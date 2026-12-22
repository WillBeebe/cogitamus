package vinyl

// Alignment tracks a sample offset using only votes from completed checks.
// The zero value keeps a fixed offset of zero.
type Alignment struct {
	shift   int
	history []int
	next    int
	votes   [9]int
}

// NewAlignment starts with an empty history of up to window votes.
// A zero window freezes the initial correction. A negative window or
// a shift outside the supported range of −4 to +4 pixels causes a panic.
func NewAlignment(shift, window int) *Alignment {
	if shift < -4 || shift > 4 || window < 0 {
		panic("vinyl: invalid alignment shift or window")
	}
	return &Alignment{shift: shift, history: make([]int, 0, window)}
}

// Shift returns the correction to use for the next Reading.Samples call.
func (a *Alignment) Shift() int { return a.shift }

// Observe records one successful BestShift result. Ignore out-of-range
// votes. Keep the incumbent on a tie, then prefer the lowest tied shift.
func (a *Alignment) Observe(winner int) {
	if cap(a.history) == 0 || winner < -4 || winner > 4 {
		return
	}
	if len(a.history) < cap(a.history) {
		a.history = append(a.history, winner)
	} else {
		a.votes[a.history[a.next]+4]--
		a.history[a.next] = winner
		a.next = (a.next + 1) % len(a.history)
	}
	a.votes[winner+4]++
	for k, n := range a.votes {
		if n > a.votes[a.shift+4] {
			a.shift = k - 4
		}
	}
}
