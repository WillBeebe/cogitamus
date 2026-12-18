package main

import (
	"maps"
	"slices"

	r "github.com/WillBeebe/cogitamus/lab/revision"
)

// Slow reference, independent of the engine's indexes, disclosure ledger,
// queue, and previous knowledge. Scan all rules until none can fire.
// Only the blanket deletion control limits firing to newly added premises.
func (g graph) close(x, fresh facts) {
	for dirty := true; dirty; {
		dirty = false
		for _, rule := range g.rules {
			if x[rule.Then] || slices.ContainsFunc(rule.If, func(v int) bool { return !x[v] }) {
				continue
			}
			if fresh != nil {
				if !slices.ContainsFunc(rule.If, func(v int) bool { return fresh[v] }) {
					continue
				}
				fresh[rule.Then] = true
			}
			x[rule.Then], dirty = true, true
		}
	}
}

func (w world) rebuild(revised bool) snapshot {
	var out snapshot
	for i, g := range w.minds {
		x := set(g.local)
		if i > 0 {
			maps.Copy(x, set(out[parent[i]].only(g.scope)))
		} else if revised {
			for _, v := range w.drop {
				delete(x, v)
			}
			maps.Copy(x, set(w.add))
		}
		g.close(x, nil)
		out[i] = x
	}
	return out
}

// Blanket invalidation follows every withdrawn premise without checking for
// another proof. Newly asserted premises still activate their own rules.
func (w world) overdelete(before snapshot) snapshot {
	var out snapshot
	for i, g := range w.minds {
		drop, add := w.edits(i, before, out)
		x := maps.Clone(before[i])
		for v := range reachable(drop, g.rules) {
			delete(x, v)
		}
		fresh := set(add)
		maps.Copy(x, fresh)
		g.close(x, fresh)
		out[i] = x
	}
	return out
}

type evidence struct {
	Worlds      int `json:"worlds"`
	Corrections int `json:"corrections"`
	First       int `json:"first_hop"`
	Second      int `json:"second_hop"`
	Observer    int `json:"observer_corrections"`
	Preserved   int `json:"preserved"`
	Dropped     int `json:"dropped"`
	Added       int `json:"added"`
	Cycles      int `json:"unsupported_cycles"`
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Deliver only engine-initiated patches. The scorer compares them against
// the oracle, but never queries a listener to trigger a correction.
func (w world) revise(before, expected snapshot, stats *evidence) snapshot {
	var minds [4]*r.Mind
	for i, g := range w.minds {
		minds[i] = must(r.New(i+1, g.rules, g.local))
		if i > 0 {
			p := parent[i]
			msg := must(minds[p].Share(i+1, g.scope))
			if msg.To != i+1 || msg.Version != 1 || len(msg.Drop) > 0 || !slices.Equal(msg.Add, before[p].only(g.scope)) {
				panic("initial message outside scope")
			}
			must(minds[i].Receive(p+1, msg))
		}
		if !maps.Equal(set(minds[i].Beliefs()), before[i]) {
			panic("initial belief mismatch")
		}
	}

	var changes [4]r.Change
	changes[0] = must(minds[0].Update(w.drop, w.add))
	for i, g := range w.minds {
		delta := changes[i]
		drop, add := w.edits(i, before, expected)
		cone := slices.Sorted(maps.Keys(reachable(slices.Concat(drop, add), g.rules)))
		kept := before[i].only(expected[i].only(cone))
		if !slices.Equal(delta.Drop, before[i].minus(expected[i])) || !slices.Equal(delta.Add, expected[i].minus(before[i])) ||
			!slices.Equal(delta.Affected, cone) || !slices.Equal(delta.Preserved, kept) {
			panic("incorrect consequence trace")
		}
		stats.Dropped += len(delta.Drop)
		stats.Added += len(delta.Add)
		stats.Preserved += len(delta.Preserved)
		if g.cycle != 0 && before[i][g.cycle] && !expected[i][g.cycle] {
			stats.Cycles++
		}
		for _, msg := range delta.Out {
			j := msg.To - 1
			if j <= i || j >= len(minds) || parent[j] != i {
				panic("wrong recipient")
			}
			revoke, tell := w.edits(j, before, expected)
			if msg.Version != 2 || !slices.Equal(msg.Drop, revoke) || !slices.Equal(msg.Add, tell) {
				panic("incorrect correction")
			}
			changes[j] = must(minds[j].Receive(i+1, msg))
			stats.Corrections++
			switch j {
			case 1:
				stats.First++
			case 2:
				stats.Second++
			case 3:
				stats.Observer++
			}
		}
	}
	var got snapshot
	for i, m := range minds {
		if i > 0 && !slices.Equal(m.From(parent[i]+1), expected[parent[i]].only(w.minds[i].scope)) {
			panic("outdated testimony")
		}
		got[i] = set(m.Beliefs())
	}
	stats.Worlds++
	return got
}
