package metalearn

// NewBank assigns equal influence to keeping all evidence, allowing 5%
// or 50% fresh mass at each update, and starting each device uniform.
func NewBank() Bank {
	u := Uniform()
	return Bank{Rules: [3]Lesson{u, u, u}, Weights: [4]float64{.25, .25, .25, .25}}
}

// Mixture is the marginal prior for a fresh device. Mixing before the
// reading preserves the evidence carried by its likelihood. Simply
// averaging normalized posteriors with old weights would lose it.
func (b Bank) Mixture() (l Lesson) {
	for c := range l {
		for j := range l[c] {
			l[c][j] = b.Weights[3] / 3
			for i, rule := range b.Rules {
				l[c][j] += float64(b.Weights[i] * rule[c][j])
			}
		}
	}
	return
}

// Predictions returns each strategy's probability of a change. The
// reference is independent of strategy, so its likelihood cancels.
func (b Bank) Predictions(context, probe int) (p [4]float64) {
	p[3] = .18 + .64/3
	for i, l := range b.Rules {
		p[i] = changeProbability(l.Trust(context)[probe])
	}
	return
}

// Observe scores all rules on the single contrast actually purchased.
// It first updates strategy weights using predictions from before that
// measurement. Only then does each strategy get to update its own row.
func (b Bank) Observe(context, reference, probe, bit int) Bank {
	p := b.Predictions(context, probe)
	total := 0.
	for i, prob := range p {
		if bit == reference {
			prob = 1 - prob
		}
		b.Weights[i] = float64(b.Weights[i] * prob)
		total += b.Weights[i]
	}
	for i := range b.Weights {
		b.Weights[i] /= total
	}
	for i, rule := range b.Rules {
		next := rule.Update(context, reference, probe, bit, true)
		rate := [3]float64{0, .05, .5}[i]
		for j, v := range next[context] {
			next[context][j] = float64((1-rate)*v) + rate/3
		}
		b.Rules[i] = next
	}
	return b
}
