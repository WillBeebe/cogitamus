package neighborhood

import (
	"path/filepath"
	"testing"

	n "github.com/WillBeebe/memoria/neighborhood"
	p "github.com/WillBeebe/memoria/neighborhood/partners"
)

func TestLearningIsExplicit(t *testing.T) {
	room := n.NewRoom()
	for i := range room.Counts {
		room.Counts[i][0][1] = 128
		room.Counts[i][1][7] = 128
	}
	model, err := room.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	mem, err := p.New(model, 51, p.Bounded)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewAdaptive(model, nil); err != ErrContacts {
		t.Fatal("nil memory")
	}
	room.Counts[0][0][2] = 500
	other, err := room.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewAdaptive(other, mem); err != ErrContacts {
		t.Fatal("wrong calibration")
	}
	reader, err := NewAdaptive(model, mem)
	if err != nil {
		t.Fatal(err)
	}
	peer := int(mem.Routes()[0])
	offer := func(tick uint64) {
		if err := reader.Begin(tick); err != nil {
			t.Fatal(err)
		}
		for i := n.Leaves - 1; i >= 0; i-- {
			var v uint8
			if i == 0 || i == peer*n.Branch {
				v = n.Nodes
			}
			if _, err := reader.Offer(Report{tick, i, v}); err != nil {
				t.Fatal(err)
			}
		}
	}
	offer(1)
	result, err := reader.Resolve(nil, nil)
	if err != nil || result.Promotions == 0 || mem.Last() != 0 {
		t.Fatal("evaluation leaked", err)
	}
	if reader.Begin(2) != nil {
		t.Fatal("begin")
	}
	if _, err := reader.Practice(nil); err != ErrIncomplete {
		t.Fatal("missing evidence")
	}
	if err := reader.Abandon(); err != nil {
		t.Fatal(err)
	}
	offer(3)
	if _, err := reader.Offer(Report{3, 0, 0}); err != ErrConflict {
		t.Fatal(err)
	}
	if _, err := reader.Practice(nil); err != ErrConflict || mem.Last() != 0 {
		t.Fatal("conflict trained")
	}
	if err := reader.Abandon(); err != nil {
		t.Fatal(err)
	}
	for tick := uint64(4); tick <= 7; tick++ {
		offer(tick)
		if _, err := reader.Practice(nil); err != nil {
			t.Fatal(err)
		}
	}
	c, err := mem.Next(0)
	if err != nil || c.Confidence != 8 || c.Peer != peer || c.Evidence != (p.Edge{Questions: 4, Matches: 4}) {
		t.Fatal(c, err)
	}
	file := filepath.Join(t.TempDir(), "relationships.json")
	pin, err := mem.Save(file)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := p.Load(model, file, pin, p.Bounded)
	if err != nil {
		t.Fatal(err)
	}
	reader, err = NewAdaptive(model, restored)
	if err != nil {
		t.Fatal(err)
	}
	if reader.Begin(7) != ErrWindow {
		t.Fatal("stale training replay")
	}
	offer(8)
	if _, err := reader.Resolve(nil, nil); err != nil {
		t.Fatal(err)
	}
	if actual, err := restored.Save(file); err != nil || actual != pin {
		t.Fatal("read-only prediction changed memory", err)
	}
	if _, err := setup(t).Practice(nil); err != ErrContacts {
		t.Fatal("implicit training enabled")
	}
}

func TestFailedArchivePassChangesLocalSearch(t *testing.T) {
	room := n.NewRoom()
	for i := range room.Counts {
		room.Counts[i][0][1] = 128
		room.Counts[i][1][7] = 128
	}
	model, err := room.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []p.Strategy{p.Responsive, p.ResponsiveCouncil, p.CachedCouncil, p.LearnedCouncil, p.ConfirmedCouncil} {
		mem, err := p.New(model, 51, mode)
		if err != nil {
			t.Fatal(err)
		}
		r, err := NewAdaptive(model, mem)
		if err != nil {
			t.Fatal(err)
		}
		peer := int(mem.Routes()[0])
		for tick := uint64(1); tick <= 15; tick++ {
			if err := r.Begin(tick); err != nil {
				t.Fatal(err)
			}
			for i := n.Leaves - 1; i >= 0; i-- {
				v := uint8(0)
				if i == 0 || tick <= 4 && i == peer*n.Branch {
					v = n.Nodes
				}
				if _, err := r.Offer(Report{tick, i, v}); err != nil {
					t.Fatal(err)
				}
			}
			if tick == 14 {
				if _, err := r.Resolve(nil, nil); err != nil {
					t.Fatal(err)
				}
				b, err := mem.Preference(0)
				if err != nil || b.Score != 2 || mem.Last() != 13 {
					t.Fatal("held-out reply changed pacing", b, err)
				}
				continue
			}
			if _, err := r.Practice(nil); err != nil {
				t.Fatal(err)
			}
		}
		b, err := mem.Preference(0)
		if err != nil || b.Score != 1 || b.Revisits != 1 || b.Skipped != 1 {
			t.Fatal("missing failed pass", b, err)
		}
		idle, err := mem.Preference(1)
		if err != nil || idle.Score != 2 || idle.Searches != 0 {
			t.Fatal("updated idle group", idle, err)
		}
	}
}

func TestConsultationCostsOnlyPractice(t *testing.T) {
	room := n.NewRoom()
	for i := range room.Counts {
		room.Counts[i][0][1] = 128
		room.Counts[i][1][7] = 128
	}
	model, err := room.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []p.Strategy{p.CachedCouncil, p.LearnedCouncil, p.ConfirmedCouncil} {
		mem, err := p.New(model, 37, mode)
		if err != nil {
			t.Fatal(err)
		}
		r, err := NewAdaptive(model, mem)
		if err != nil {
			t.Fatal(err)
		}
		// A/B/A follows the first two peers of seed 37. The return is
		// previewed once on a frozen evaluation, then used in practice.
		for tick := uint64(1); tick <= 55; tick++ {
			peer := 16
			if tick > 20 && tick <= 40 {
				peer = 84
			}
			if err := r.Begin(tick); err != nil {
				t.Fatal(err)
			}
			for i := range n.Leaves {
				var late uint8
				if i == 0 || i == peer*n.Branch {
					late = n.Nodes
				}
				if _, err := r.Offer(Report{tick, i, late}); err != nil {
					t.Fatal(err)
				}
			}
			if tick == 49 {
				_, before, err := mem.Advice(0)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := r.Resolve(nil, nil); err != nil {
					t.Fatal(err)
				}
				_, after, err := mem.Advice(0)
				if err != nil || before != after || mem.Last() != 48 {
					t.Fatal("graded a probe", mode)
				}
			} else if _, err := r.Practice(nil); err != nil {
				t.Fatal(err)
			}
		}
		_, h, err := mem.Advice(0)
		if err != nil {
			t.Fatal(err)
		}
		if count, calls := h.Totals(); count != 1 || calls > count || h.Pending {
			t.Fatal(mode, h)
		}
	}
}
