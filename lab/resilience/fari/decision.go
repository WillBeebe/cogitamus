package fari

import "github.com/WillBeebe/cogitamus/lab/resilience/spec"

//go:generate sh -c "go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -package fari -func ResolveRoute -route /resolve resolve.fari > resolve_gen.go.tmp && mv resolve_gen.go.tmp resolve_gen.go"
//go:generate sh -c "go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -package fari -func NoiseRoute -route /noise noise.fari > noise_gen.go.tmp && mv noise_gen.go.tmp noise_gen.go"
//go:generate sh -c "go run -mod=readonly github.com/WillBeebe/fari/wire/cmd/faric go -package fari -func AbstainRoute -route /abstain abstain.fari > abstain_gen.go.tmp && mv abstain_gen.go.tmp abstain_gen.go"

// ResolveOutcome identifies the deterministic outcome selected by ResolveRoute.
type ResolveOutcome string

const (
	ResolvePrimary   ResolveOutcome = "primary"
	ResolveAlternate ResolveOutcome = "alternate"
	ResolveRepaired  ResolveOutcome = "repaired"
	ResolveUnknown   ResolveOutcome = ResolveOutcome(Unknown)
)

// NoiseVerdict identifies the 3-turn temporal classification selected by NoiseRoute.
type NoiseVerdict string

const (
	NoiseStable           NoiseVerdict = "stable"
	NoiseFlickerRepair    NoiseVerdict = "flicker_repair"
	NoiseSustainedChange  NoiseVerdict = "sustained_change"
	NoiseUnreliableWindow NoiseVerdict = "unreliable_window"
	NoiseDisputed         NoiseVerdict = "disputed"
)

// Resolve evaluates the compiled Fari 2 resolver rule.
func Resolve(in ResolveRouteInput) ResolveOutcome {
	out, err := ResolveRoute(in)
	if err != nil {
		panic(err)
	}
	return ResolveOutcome(out)
}

// ClassifyNoise evaluates the compiled Fari 2 noise-window classifier.
func ClassifyNoise(in NoiseRouteInput) NoiseVerdict {
	out, err := NoiseRoute(in)
	if err != nil {
		panic(err)
	}
	return NoiseVerdict(out)
}

// DecideAbstain evaluates the compiled Fari 2 abstention classifier. It returns
// "" when answering is permitted (Fari route returned "answer") or the closed
// spec.AbstentionReason otherwise.
func DecideAbstain(in AbstainRouteInput) spec.AbstentionReason {
	out, err := AbstainRoute(in)
	if err != nil {
		panic(err)
	}
	if out == "answer" {
		return ""
	}
	return spec.AbstentionReason(out)
}
