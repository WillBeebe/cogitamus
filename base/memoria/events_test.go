package memoria

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestBoardAddress(t *testing.T) {
	events := make([]Event, 12)
	events[0] = Event{1, 2, 1}
	events[1] = Event{2, 1, 0}
	events[2] = Event{2, 2, 1}
	want := Counts{0: 9, 16: 1, 21: 1, 25: 1}
	if got, err := Events(events); err != nil || got != want {
		t.Fatal(got, err)
	}
	if _, err := PinEvents("board", "", want); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]Event{nil, events[:11], append(events, Event{})} {
		if _, err := Events(bad); err == nil {
			t.Fatal("accepted incomplete board packet")
		}
	}
	for _, bad := range []Event{{-1, 0, 1}, {0, -1, 0}, {0, 0, -1}, {3, 0, 1}, {0, 3, 0}, {0, 0, 2}} {
		events[11] = bad
		if got, err := Events(events); err == nil || got != (Counts{}) {
			t.Fatal("accepted invalid observation", bad)
		}
	}
	if _, err := PinEvents("board", "", Counts{26: 12}); err == nil {
		t.Fatal("accepted ternary outcome")
	}
}

func TestSeparateBoardRegistry(t *testing.T) {
	// This count is legal in both applications. The writer namespaces
	// must still keep the two observation meanings distinct.
	room := "instruments"
	tapeID := digest([]byte(fixture))
	id, err := PinEvents(room, "", Counts{84})
	if err != nil || id == tapeID {
		t.Fatal(id, err)
	}
	pool := t.TempDir()
	if err := os.Mkdir(filepath.Join(pool, room), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pool, room, tapeID+".json"), []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadEvents(pool, room, tapeID); err == nil {
		t.Fatal("board reader accepted a tape snapshot")
	}
}

func TestPublishEvents(t *testing.T) {
	cli := os.Getenv("MEMORIA")
	if cli == "" {
		t.Skip("set MEMORIA to the native Memoria executable")
	}
	pool := t.TempDir()
	const room = "board"
	events := make([]Event, 84)
	v1, first, err := PublishEvents(cli, pool, room, "", 0, events)
	if err != nil || first != (Counts{84}) {
		t.Fatal(first, err)
	}
	if _, err := Read(pool, room, v1); err == nil {
		t.Fatal("tape reader accepted a board snapshot")
	}
	block := []Event{{1, 2, 0}, {1, 2, 1}, {1, 2, 1}, {2, 1, 0}, {2, 2, 0}, {2, 2, 1}, {2, 0, 1}, {1, 1, 1}, {1, 0, 0}, {0, 1, 0}, {0, 2, 1}, {0, 2, 0}}
	if _, _, err := PublishEvents(cli, pool, room, v1, 7, block); err == nil {
		t.Fatal("accepted writer count as event offset")
	}
	v2, counts, err := PublishEvents(cli, pool, room, v1, len(events), block)
	want, _ := Events(append(events, block...))
	pin, _ := PinEvents(room, v1, want)
	if err != nil || v2 != pin || counts != want {
		t.Fatal(v2, counts, err)
	}
	if _, _, err := PublishEvents(cli, pool, room, v1, len(events), block); err == nil {
		t.Fatal("accepted stale parent")
	}
	if old, err := ReadEvents(pool, room, v1); err != nil || old != first {
		t.Fatal(old, err)
	}
	// Ask the independent native reader for X=1, Y=2 encoded as BC.
	raw, err := exec.Command(cli, "predict", pool, room, "BC", v2).Output()
	var reply struct{ Counts [3]int }
	if err != nil || json.Unmarshal(raw, &reply) != nil || reply.Counts != [3]int{1, 2, 0} {
		t.Fatalf("unexpected Memoria reply %s, %v", raw, err)
	}
}
