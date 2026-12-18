package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"

	t "github.com/WillBeebe/cogitamus/lab/trust"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

type trustTrace struct {
	Learner struct {
		Public nex.Public `json:"public"`
		Author string     `json:"author"`
	} `json:"learner"`
	Witnesses []struct {
		Public nex.Public `json:"public"`
		Author string     `json:"author"`
		Call   string     `json:"call"`
	} `json:"witnesses"`
	Cases []struct {
		Scene    scenario `json:"scene"`
		Decision decision `json:"decision"`
		Truth    *int     `json:"truth"`
		Wire     []struct {
			Q    []byte `json:"q"`
			A    []byte `json:"a"`
			Root string `json:"root"`
		} `json:"wire"`
	} `json:"cases"`
}

// Reopen every envelope on its original stream and check it against the
// recorded decision. The separate Python check regenerates the test worlds,
// including the calibration labels and provenance declarations.
func auditTrust(r io.Reader) error {
	var data trustTrace
	if err := json.NewDecoder(r).Decode(&data); err != nil {
		return err
	}
	learner := data.Learner.Public
	if len(data.Witnesses) != t.Sources || len(data.Cases) != calibration+scored || data.Learner.Author != learner.ID() {
		return errTrust
	}
	seen := map[string]bool{learner.ID(): true}
	var links [t.Sources]*stream.Stream
	for i, w := range data.Witnesses {
		if w.Public.ID() != w.Author || seen[w.Author] {
			return errTrust
		}
		seen[w.Author] = true
		link, err := stream.NewV1(w.Call, trustBundle(), learner, w.Public)
		if err != nil {
			return err
		}
		links[i] = link
	}
	var model t.Model
	frames := 0
	for n, row := range data.Cases {
		s, d := row.Scene, row.Decision
		if !s.valid() || s.Number != n+1 || row.Truth == nil || *row.Truth < 0 || *row.Truth >= t.Choices ||
			len(row.Wire) != len(d.Reports) || len(d.Reports) < 2 || len(d.Reports) > 3 {
			return errTrust
		}
		pair := t.Pair(d.Reports)
		for k, r := range d.Reports {
			i := r.Speaker
			if i < 0 || i >= t.Sources || r.Origin != s.Origins[i] || r.Value < 0 || r.Value >= t.Choices ||
				(k < 2 && s.Initial[k] != i) || (k == 2 && i != d.Next) {
				return errTrust
			}
			wire, link := row.Wire[k], links[i]
			q, err := link.Open(learner.ID(), wire.Q)
			if err != nil {
				return err
			}
			if q.Kind != "say" || q.ReplyTo != "" || !slices.Equal(q.Tokens, s.question(i)) {
				return errTrust
			}
			a, err := link.Open(data.Witnesses[i].Author, wire.A)
			if err != nil {
				return err
			}
			if a.Kind != "refer" || a.ReplyTo != q.ID || !slices.Equal(a.Tokens, trustAnswer(q.Tokens, r.Value)) ||
				link.Root() != wire.Root {
				return errTrust
			}
			frames += 2
		}
		for topic, rates := range d.Rates {
			for i, rate := range rates {
				if rate != model.Rate(topic, i) {
					return errTrust
				}
			}
		}
		before, e1 := model.Resolve(s.Topic, pair[:], t.Learned)
		after, e2 := model.Resolve(s.Topic, d.Reports, t.Learned)
		if e1 != nil || e2 != nil || before != d.Before || after != d.After {
			return errTrust
		}
		if n < calibration {
			if len(d.Reports) != 2 || d.Plan != (t.Plan{Next: -1}) {
				return errTrust
			}
			if err := model.Learn(s.Topic, d.Reports, *row.Truth); err != nil {
				return err
			}
		} else {
			plan, err := model.Decide(s.Topic, s.Origins, pair, t.Learned)
			if err != nil || plan != d.Plan || (plan.Next >= 0) != (len(d.Reports) == 3) {
				return errTrust
			}
		}
	}
	fmt.Printf("Verified %d signed Fari frames on %d streams and replayed %d decisions.\n", frames, len(links), len(data.Cases))
	return nil
}
