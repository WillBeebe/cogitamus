package main

import (
	"math/rand/v2"
	"slices"

	r "github.com/WillBeebe/cogitamus/lab/revision"
)

// A -> B -> C. Observer D has a different conversation with A.
// Scope is the set the parent originally agreed to share, not its full state.
var parent = [...]int{-1, 0, 1, 0}

type graph struct {
	local, scope []int
	rules        []r.Rule
	cycle        int
}

func (g *graph) infer(head int, body ...int) {
	g.rules = append(g.rules, r.Rule{If: body, Then: head})
}

type world struct {
	minds     [4]graph
	drop, add []int
}

func makeWorld(seed, depth int, condition string) world {
	rng := rand.New(rand.NewPCG(uint64(seed), uint64(depth)))
	w := world{drop: []int{1}}
	if condition == "replace" {
		w.add = []int{2}
	}
	old, next := 1, 2
	for i := range 3 {
		g := &w.minds[i]
		base := 100 * (i + 1)
		gate, backup, island, kept := base+41, base+42, base+43, base+44
		g.local = []int{gate, backup}
		if i == 0 {
			g.local = append(g.local, old)
		}
		// B can have its own direct reason to keep the incoming claim.
		if i == 1 && condition == "listener_backup" {
			g.local = append(g.local, old)
		}
		g.infer(island, gate)
		g.infer(kept, old, gate)
		g.infer(kept, backup)

		// Parallel chains, randomized conjunctions and private branches. The
		// old path must extend all the way to the next recipient's premise.
		start := old
		for j := 1; j <= depth; j++ {
			oldOut, newOut := base+j, base+20+j
			if rng.IntN(2) == 0 {
				g.infer(oldOut, old, gate)
				g.infer(newOut, next)
			} else {
				g.infer(oldOut, old)
				g.infer(newOut, next, gate)
			}
			// Some descendants have a second proof. A missing prerequisite
			// prevents an arbitrary subset of syntactic dependencies firing.
			extra := base + 50 + j
			switch rng.IntN(4) {
			case 0:
				g.infer(extra, oldOut, base+99)
			case 1:
				g.infer(extra, oldOut)
			case 2:
				g.infer(extra, oldOut)
				g.infer(extra, backup)
			case 3:
				g.infer(extra, oldOut)
				g.infer(extra, newOut)
			}
			old, next = oldOut, newOut
		}
		// A's extra proof can keep the exported endpoint (but not its
		// private chain) supported when its original root is withdrawn.
		if i == 0 && condition == "sender_backup" {
			g.infer(old, backup)
		}
		g.cycle = base + 45
		g.infer(g.cycle, start)
		g.infer(g.cycle+1, g.cycle)
		g.infer(g.cycle, g.cycle+1)
		rng.Shuffle(len(g.rules), func(a, b int) { g.rules[a], g.rules[b] = g.rules[b], g.rules[a] })
		slices.Sort(g.local)
		if i < 2 {
			w.minds[i+1].scope = []int{old, next, island}
		}
		if i == 0 {
			w.minds[3].scope = []int{island, kept}
		}
	}
	w.minds[3].infer(401, w.minds[3].scope...)
	return w
}

type facts map[int]bool
type snapshot [4]facts

func set(ids []int) facts {
	x := facts{}
	for _, v := range ids {
		x[v] = true
	}
	return x
}

func (x facts) only(scope []int) []int {
	var ids []int
	for _, v := range scope {
		if x[v] {
			ids = append(ids, v)
		}
	}
	return ids
}

func (x facts) minus(y facts) []int {
	var ids []int
	for k := range x {
		if !y[k] {
			ids = append(ids, k)
		}
	}
	slices.Sort(ids)
	return ids
}

func (w world) edits(i int, before, after snapshot) (drop, add []int) {
	if i == 0 {
		return w.drop, w.add
	}
	p, scope := parent[i], w.minds[i].scope
	a, b := set(before[p].only(scope)), set(after[p].only(scope))
	return a.minus(b), b.minus(a)
}

func reachable(roots []int, rules []r.Rule) facts {
	cone := set(roots)
	for dirty := true; dirty; {
		dirty = false
		for _, rule := range rules {
			if !cone[rule.Then] && slices.ContainsFunc(rule.If, func(x int) bool { return cone[x] }) {
				cone[rule.Then] = true
				dirty = true
			}
		}
	}
	return cone
}
