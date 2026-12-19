package teaching_test

import (
	"testing"

	"github.com/WillBeebe/cogitamus/teaching"
)

func TestBoundaryWorlds(t *testing.T) {
	// Reconstruct all 432 worlds and all three joint offsets from the
	// original generator. The joint question is excluded from scoring.
	for x := 2; x <= 7; x++ {
		for y := 2; y <= 7; y++ {
			for base := range 3 {
				for dx := 1; dx <= 2; dx++ {
					for dy := 1; dy <= 2; dy++ {
						checkWorld(t, x, y, base, dx, dy)
					}
				}
			}
		}
	}
}

func checkWorld(t *testing.T, x, y, base, dx, dy int) {
	b := teaching.Boundaries{
		{uint16(x - 1), 0, uint16(base)}, {uint16(x), 0, uint16((base + dx) % 3)},
		{0, uint16(y - 1), uint16(base)}, {0, uint16(y), uint16((base + dy) % 3)},
	}
	for i := 1; i <= 7; i++ {
		for j := 1; j <= 7; j++ {
			q := [2]uint16{uint16(i), uint16(j)}
			route := base
			if i >= x {
				route += dx
			}
			if j >= y {
				route += dy
			}
			if got, err := b.Route(q, nil); err != nil || int(got) != route%3 {
				t.Fatal(b, q, got, err)
			}
			if i == 7 && j == 7 {
				continue
			}
			for shift := range 3 {
				joint := uint16((base + dx + dy + shift) % 3)
				want := route
				if i >= x && j >= y {
					want += shift
				}
				if got, err := b.Route(q, &joint); err != nil || int(got) != want%3 {
					t.Fatal(b, q, joint, got, err)
				}
			}
		}
	}
}

func TestMalformedAndMasked(t *testing.T) {
	b := teaching.Boundaries{{1, 0, 0}, {2, 0, 1}, {0, 6, 0}, {0, 7, 1}}
	q := [2]uint16{3, 7}
	for _, row := range [][3]uint16{{0, 7, 0}, {0, 7, 3}, {0, 6, 1}, {1, 7, 1}} {
		bad := b
		bad[3] = row
		if _, err := bad.Route(q, nil); err == nil {
			t.Fatal(row)
		}
	}
	if _, err := b.Route([2]uint16{0, 3}, nil); err == nil {
		t.Fatal("invalid query")
	}
	joint := uint16(3)
	if _, err := b.Route(q, &joint); err == nil {
		t.Fatal("invalid joint answer")
	}
	c := teaching.Coverage{Candidates: [3]uint8{0x0f, 0x03, 0xff}, Replies: [2][2]uint8{{0x03, 0x07}, {0x0f, 0xff}}}
	if c.Ask() != 1 {
		t.Fatal("wrong field")
	}
	for bit, want := range []int{0, 2} {
		if got, err := c.Refer(c.Ask(), bit); got != want || err != nil {
			t.Fatal(bit, got, err)
		}
	}
	if got, err := c.Refer(0, 1); got != 0 || err != nil {
		t.Fatal("distance tie", got, err)
	}
	if _, err := c.Refer(1, -1); err == nil {
		t.Fatal("unobserved answer")
	}
	c.Replies[0] = c.Replies[1]
	if c.Ask() != 0 {
		t.Fatal("masked tie")
	}
}
