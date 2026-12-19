package teaching

import "errors"

// Reader is the signed bit-product classifier from the conversation lab.
// Its zero value abstains. It owns no facts and cannot change their scope.
type Reader struct{ weights [17]int32 }

// NewReader validates the learned coefficients before any lookup. Products
// depend only on XOR, so all possible uint16 address pairs are covered by
// checking every difference at zero.
func NewReader(weights []int32) (Reader, error) {
	if len(weights) != 17 {
		return Reader{}, errors.New("expected sixteen address weights and one bias")
	}
	r := Reader{weights: [17]int32(weights)}
	for i := range 1 << 16 {
		if r.match(0, uint16(i)) != (i == 0) {
			return Reader{}, errors.New("inexact memory reader")
		}
	}
	return r, nil
}

func (r *Reader) match(query, key uint16) bool {
	score := int64(r.weights[16])
	for j, weight := range r.weights[:16] {
		if ((query^key)>>j)&1 == 0 {
			score += int64(weight)
		} else {
			score -= int64(weight)
		}
	}
	return score > 0
}

// Lookup finds one verified address or abstains. Like the lab, this
// scores each candidate. The caller controls chain traversal and cycles.
func (r *Reader) Lookup(edges map[uint16]uint16, item uint16) (uint16, bool) {
	for key, place := range edges {
		if r.match(item, key) && key == item {
			return place, true
		}
	}
	return 0, false
}
