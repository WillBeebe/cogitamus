// The reference attests to the boundaries between shifts, including empty
// ones. The policy and the focus station are fixed before any answers arrive.
package main

import (
	"os"

	v "github.com/WillBeebe/cogitamus/lab/verification"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	askShifts     = 489
	showShifts    = 490
	humilityFocus = 2
	maxShifts     = 64
)

func humilityBundle(role string) string {
	return nex.Hash([]string{"cogitamus/humility/v1;481/482=board;489=archive;490=budget,shifts,(count,receipts)*;485/486=check;487/488=alternate;471/472=station3;offset=1;16-shift memory for humble", role, verificationBundle("format")})
}

func (e experiment) verifies() bool {
	switch e.policy {
	case "verify", "humble", "greedy", "fill":
		return true
	}
	return false
}

func (e experiment) referenceRole() string {
	if e.policy == "verify" {
		return "reference"
	}
	return "humility-reference"
}

func (e experiment) referenceOnly() bool {
	return e.policy == "reference" || e.policy == "humility-reference"
}

func runHumility(arg string) bool {
	for _, mode := range []string{"greedy", "fill", "humble", "reference"} {
		name := "--humility-" + mode
		if mode == "reference" {
			mode = "humility-reference"
		}
		switch arg {
		case name:
			runInvestigation(mode == "humility-reference", mode)
		case name + "-instrument":
			if mode == "humility-reference" {
				return false
			}
			runInvestigation(true, mode)
		case name + "-audit":
			if err := auditCollective(os.Stdin, sensorBundle(mode)); err != nil {
				os.Stderr.WriteString(err.Error() + "\n")
				os.Exit(1)
			}
		default:
			continue
		}
		return true
	}
	return false
}

// Each receipt fits in four bits. Lengths are sent explicitly so that
// skipping a shift still ages the evidence by one shift.
func encodeHistory(x *referenceInput, grouped bool) (words, error) {
	if x == nil || x.Budget == nil || *x.Budget < 0 || *x.Budget > checkCap {
		return nil, errInquiry
	}
	out := words{showHistory, uint16(*x.Budget + 1)}
	batches := [][]v.Receipt{x.History}
	if grouped {
		if x.History != nil || x.Past == nil || len(x.Past) > maxShifts {
			return nil, errInquiry
		}
		batches = x.Past
		out[0] = showShifts
		out = append(out, uint16(len(batches)+1))
	} else if len(x.History) != receiptCount || x.Past != nil {
		return nil, errInquiry
	}
	for _, shift := range batches {
		if grouped {
			if len(shift) > checkCap {
				return nil, errInquiry
			}
			out = append(out, uint16(1+len(shift)))
		}
		for _, r := range shift {
			if r.Family < 0 || r.Family >= v.Families || r.Default < 0 || r.Default > 1 || r.Reference < 0 || r.Reference > 1 {
				return nil, errInquiry
			}
			out = append(out, uint16(1+4*r.Family+2*r.Default+r.Reference))
		}
	}
	return out, nil
}

func decodeHistory(reply words, grouped bool) ([][]v.Receipt, int, error) {
	if len(reply) < 3 || reply[1] < 1 || reply[1] > checkCap+1 {
		return nil, 0, errInquiry
	}
	n, rest := 1, reply[2:]
	if grouped {
		if reply[0] != showShifts || reply[2] < 1 || reply[2] > maxShifts+1 {
			return nil, 0, errInquiry
		}
		n, rest = int(reply[2])-1, reply[3:]
	} else if reply[0] != showHistory {
		return nil, 0, errInquiry
	}
	past := make([][]v.Receipt, n)
	for i := range past {
		count := receiptCount
		if grouped {
			if len(rest) == 0 || rest[0] < 1 || rest[0] > checkCap+1 {
				return nil, 0, errInquiry
			}
			count, rest = int(rest[0])-1, rest[1:]
		}
		if len(rest) < count {
			return nil, 0, errInquiry
		}
		for _, x := range rest[:count] {
			if x < 1 || x > 4*v.Families {
				return nil, 0, errInquiry
			}
			a := int(x) - 1
			past[i] = append(past[i], v.Receipt{Family: a >> 2, Default: a >> 1 & 1, Reference: a & 1})
		}
		rest = rest[count:]
	}
	if len(rest) != 0 {
		return nil, 0, errInquiry
	}
	return past, int(reply[1]) - 1, nil
}

func (s *verificationState) fitHistory(reply words) error {
	d := &s.result
	grouped := s.mode != "" && s.mode != "verify"
	past, budget, err := decodeHistory(reply, grouped)
	if err != nil {
		return err
	}
	d.Budget = budget
	if grouped {
		reflection, err := v.Reflect(past, d.Batch, budget, s.mode)
		if err != nil {
			return err
		}
		d.Plan = reflection.Plan
		d.Reflection = &reflection
	} else {
		d.Plan, err = v.Learn(past[0], d.Batch, budget)
		if err != nil {
			return err
		}
	}
	for i := range d.Reference {
		d.Reference[i] = -1
	}
	return nil
}
