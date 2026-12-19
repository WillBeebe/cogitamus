package memoria

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/forgetting"
)

func TestCount(t *testing.T) {
	tapes := make([]forgetting.Tape, 3)
	for i := range tapes[0] {
		tapes[1][i] = true
		tapes[2][i] = i%2 == 1
	}
	// AAA and BBB on constant tapes. ABA and BAB on the third tape.
	if got := Count(tapes); got != (Counts{0: 14, 13: 14, 3: 7, 10: 7}) {
		t.Fatal(got)
	}
}

// Produced with the native CLI by passing seven independent twelve-event
// "AA" -> "A" learn packets through publish.
const fixture = `{"schema":"tell-abc-v1-eaf8b3fb40684c9f6c4bd9aa15f3c431c1500c30dce6e5c6a5483dd3afb5388f","group":"instruments","previous":null,"writers":7,"counts":[84,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"registry":"749a2f92315b5c2beddc8c4e6f2fc3b0cb50dc948bc9891ad1c9f04a25e33a70"}`

func TestRead(t *testing.T) {
	const room = "instruments"
	pool := t.TempDir()
	if err := os.Mkdir(filepath.Join(pool, room), 0700); err != nil {
		t.Fatal(err)
	}
	want := Counts{84}
	id, err := Pin(room, "", want)
	if err != nil || id != digest([]byte(fixture)) {
		t.Fatal(id, err)
	}
	path := filepath.Join(pool, room, id+".json")
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := Read(pool, room, id); got != want || err != nil {
		t.Fatal(got, err)
	}
	if err := os.WriteFile(path, []byte(fixture+" "), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(pool, room, id); err == nil {
		t.Fatal("accepted a changed file")
	}
	for _, bad := range []Counts{{}, {12}, {83, -1}, {84, 0, 84}, {6: 84}, {18: 84}, {maxEvents + 1}} {
		if _, err := Pin(room, "", bad); err == nil {
			t.Fatalf("accepted counts %v", bad)
		}
	}
	if _, err := Pin("../outside", "", want); err == nil {
		t.Fatal("accepted invalid room")
	}
	if _, err := Pin(room, "initial", want); err == nil {
		t.Fatal("accepted invalid digest")
	}
}

func TestPublish(t *testing.T) {
	cli := os.Getenv("MEMORIA")
	if cli == "" {
		t.Skip("set MEMORIA to the native Memoria executable")
	}
	pool := t.TempDir()
	const room = "instruments"
	tapes := make([]forgetting.Tape, 96)
	for i := range tapes {
		for j := range tapes[i] {
			tapes[i][j] = (i+j*j)%11 < 5
		}
	}
	v1, c1, err := Publish(cli, pool, room, "", 0, tapes[:48])
	if err != nil || c1 != Count(tapes[:48]) {
		t.Fatal(c1, err)
	}
	for _, offset := range []int{0, 47, 49} {
		if _, _, err := Publish(cli, pool, room, v1, offset, tapes[48:]); err == nil {
			t.Fatalf("accepted duplicate or skipped tapes at %d", offset)
		}
	}
	v2, c2, err := Publish(cli, pool, room, v1, 48, tapes[48:])
	if err != nil || v2 == v1 || c2 != Count(tapes) {
		t.Fatal(c2, err)
	}
	if _, _, err := Publish(cli, pool, room, v1, 48, tapes[48:]); err == nil {
		t.Fatal("accepted stale parent")
	}
	if got, err := Read(pool, room, v1); got != c1 || err != nil {
		t.Fatal("original pin lost", got, err)
	}
}
