// Package decision runs local Fari 2 rules compiled to Go. Edit the .fari
// programs, then run go generate ./base/decision from the repository root.
// The pinned compiler generates pure Go switches, including source digests.
package decision

//go:generate sh -c "go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -package decision -func PreferRoute -route /prefer prefer.fari > prefer_gen.go.tmp && mv prefer_gen.go.tmp prefer_gen.go"
//go:generate sh -c "go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -package decision -func ReverseRoute -route /reverse reverse.fari > reverse_gen.go.tmp && mv reverse_gen.go.tmp reverse_gen.go"

// Prefer compares payoffs expressed in the same units. On a tie, the older
// source wins. An exact tie preserves the incumbent.
func Prefer(candidate, incumbent, candidateAge, incumbentAge uint64) bool {
	return result(PreferRoute(PreferRouteInput{
		Candidate: candidate, Incumbent: incumbent,
		CandidateAge: candidateAge, IncumbentAge: incumbentAge,
	}))
}

// Reverse reports whether an unchecked teacher's predicted disagreement
// exceeds one half. The caller supplies a probability in millionths.
func Reverse(probability uint64) bool {
	return result(ReverseRoute(ReverseRouteInput{Probability: probability}))
}

// Both match expressions are total over unsigned integers. A route error
// indicates a broken program and must never silently change a decision.
func result(choice bool, err error) bool {
	if err != nil {
		panic(err)
	}
	return choice
}
