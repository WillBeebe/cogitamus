package neighborhood

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"

	"github.com/WillBeebe/cogitamus/base/neighborhood/internal/rules"
	n "github.com/WillBeebe/memoria/neighborhood"
)

func setup(t *testing.T) *Reader {
	t.Helper()
	room := n.NewRoom()
	for i := range room.Counts {
		room.Counts[i][0][1] = 128
		room.Counts[i][1][7] = 128
	}
	m, err := room.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	reader, err := New(m)
	if err != nil {
		t.Fatal(err)
	}
	return reader
}
func TestReceiptRules(t *testing.T) {
	src, err := os.ReadFile("receipt.fari")
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(src)) != rules.SourceSHA256 {
		t.Fatal("regenerate receipt.fari")
	}
	for mask := range 8 {
		a, b, c := mask&4 != 0, mask&2 != 0, mask&1 != 0
		want := rules.AdmissionConflict
		switch {
		case !a:
			want = rules.AdmissionReject
		case !b:
			want = rules.AdmissionRecord
		case c:
			want = rules.AdmissionIgnore
		}
		if got, err := rules.Admit(a, b, c); err != nil || got != want {
			t.Fatal(mask, got)
		}
		if got, err := rules.CurrentReply(a, b, c); err != nil || got != (mask == 7) {
			t.Fatal(mask, got)
		}
	}
}

func TestIncompleteDuplicateConflictAndAbandon(t *testing.T) {
	r := setup(t)
	if r.Begin(0) != ErrWindow || r.Begin(1) != nil || r.Begin(2) != ErrWindow {
		t.Fatal("tick admission")
	}
	for _, bad := range []Report{{1, -1, 0}, {1, n.Leaves, 2}, {1, 0, 17}, {2, 0, 1}} {
		if _, err := r.Offer(bad); err == nil {
			t.Fatal(bad)
		}
	}
	if ok, err := r.Offer(Report{1, 0, 4}); !ok || err != nil {
		t.Fatal(err)
	}
	if ok, err := r.Offer(Report{1, 0, 4}); ok || err != nil {
		t.Fatal("duplicate")
	}
	if _, err := r.Resolve(nil, nil); err != ErrIncomplete {
		t.Fatal(err)
	}
	if _, err := r.Offer(Report{1, 0, 3}); err != ErrConflict {
		t.Fatal(err)
	}
	if _, err := r.Resolve(nil, nil); err != ErrConflict {
		t.Fatal(err)
	}
	if r.Abandon() != nil || r.Begin(1) != ErrWindow || r.Begin(2) != nil {
		t.Fatal("reopened abandoned tick")
	}
	if _, err := r.Offer(Report{1, 1, 0}); err != ErrWindow {
		t.Fatal(err)
	}
}

func TestScatteredEvidenceAndReplyBinding(t *testing.T) {
	r := setup(t)
	for tick := uint64(1); tick <= 5; tick++ {
		if err := r.Begin(tick); err != nil {
			t.Fatal(err)
		}
		for i := n.Leaves - 1; i >= 0; i-- {
			var v uint8
			if i < 512 && i%8 == 0 && tick != 5 {
				v = 5
			}
			if ok, err := r.Offer(Report{tick, i, v}); !ok || err != nil {
				t.Fatal(i, err)
			}
		}
		ask := func(tick uint64, a n.Address) (Schedule, bool) {
			q := Schedule{tick, a, true}
			switch tick {
			case 2:
				q.Tick--
			case 3:
				q.Subject.Index++
			case 4:
				return q, false
			}
			return q, true
		}
		result, err := r.Resolve(ask, nil)
		if err != nil || result.Root() != (tick >= 2 && tick <= 4) {
			t.Fatal(tick, result.Root(), err)
		}
		if result.Root() && (result.Promotions != 64 || result.ByLevel[3].Sent != 1) {
			t.Fatal("misrouted corroboration")
		}
		if _, err := r.Resolve(ask, nil); err != ErrWindow {
			t.Fatal("double resolution")
		}
	}
}
