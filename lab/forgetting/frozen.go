package forgetting

import "github.com/WillBeebe/cogitamus/review"

// Frozen returns a private copy of the learned eight-decimal parameter
// export in talk/forgetting-dynamics.json. No teacher state is inherited.
func Frozen() Dynamics {
	return Dynamics{
		Initial:  [3]float64{.48257663, .28355206, .23387131},
		Emission: [3]float64{.07672878, .49877097, .92725755},
		Transition: [3][3]float64{
			{.97616387, .00051813, .023318},
			{.00459072, .99095057, .00445871},
			{.04537281, .00164486, .95298233},
		},
	}
}

// Forecast describes one source's next independent disagreement. The
// Fari threshold uses millionths. Basis points are for presentation only.
type Forecast struct {
	Checks      int  `json:"checks"`
	RiskPPM     int  `json:"risk_ppm"`
	RiskBPS     int  `json:"risk_bps"`
	FourBPS     int  `json:"four_bps"`
	AdaptiveBPS int  `json:"adaptive_bps"`
	Check       bool `json:"check"`
}

// Predict reads past independent disagreements, oldest first, on a single
// source. It computes both earlier controls on that same history. Check
// suggests a review only. A live caller must still enforce scope, available
// budget and authorization. Beyond sixteen observations the sliding window
// is an experimental extension to the fixed-length study.
func Predict(history []bool) Forecast {
	history = history[max(0, len(history)-len(Tape{})):]
	var controls Memory
	for _, bit := range history {
		controls.observe(0, bit)
	}
	four, _, _ := controls.forecast("four", 0)
	adaptive, _, _ := controls.forecast("adaptive", 0)
	ppm := units(Frozen().Forecast(history))
	return Forecast{
		Checks: len(history), RiskPPM: ppm, RiskBPS: (ppm + 50) / 100,
		FourBPS: (four + 50) / 100, AdaptiveBPS: (adaptive + 50) / 100,
		Check: len(history) > 0 && review.LikelyDisagreement(ppm),
	}
}
