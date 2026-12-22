package recall

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/vinyl"
)

func saved(t *testing.T) Catalog {
	t.Helper()
	data, err := os.ReadFile("memoria/pins.json")
	if err != nil {
		t.Fatal(err)
	}
	var c Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestReplay(t *testing.T) {
	c := saved(t)
	r, err := Study("memoria", c)
	if err != nil {
		t.Fatal(err)
	}
	if r[0].Selection != "a" || r[1].Selection != "b" || r[2].Selection != "abstain" {
		t.Fatal(r)
	}
	for _, known := range r[:2] {
		if known.DetectorMatch != 4 || known.Exact != 3 || known.PitchClass != 4 || known.WrongTrack != 0 {
			t.Fatal(known)
		}
	}
	got, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("results.json")
	if err != nil || !bytes.Equal(got, bytes.TrimSpace(want)) {
		t.Fatal("replay differs from saved evidence", err)
	}
}

func TestRejectsAmbiguityAndWrongPins(t *testing.T) {
	p := saved(t)[0]
	m, err := Load("memoria", "a", p)
	if err != nil {
		t.Fatal(err)
	}
	if Match(m[:Cue], []Melody{m, m}) != -1 || Match(m[:1], []Melody{m}) != -1 {
		t.Fatal("selected ambiguous or incomplete cue")
	}
	p[1] = p[0] // same pitch, wrong slot
	if _, err := Load("memoria", "a", p); err == nil {
		t.Fatal("accepted a swapped room")
	}
	diff := m
	diff[0]++
	for _, pair := range [][2]Melody{{m, diff}, {diff, diff}} {
		if _, err := Store("", "", "a", m[:], pair[0][:], pair[1][:]); err != errUnconfirmed {
			t.Fatal("accepted unconfirmed observation")
		}
	}
}

func TestRepublish(t *testing.T) {
	cli := os.Getenv("MEMORIA")
	if cli == "" {
		t.Skip("set MEMORIA to the native publisher")
	}
	pool := t.TempDir()
	got, err := Publish(cli, pool)
	if err != nil || got != saved(t) {
		t.Fatal("fresh enrollment differs", err)
	}
}

// Literal sample storage has a steep cost. Count each byte's crossings
// of the 255 integer thresholds using a separate address per byte.
func TestFourSamples(t *testing.T) {
	var wav bytes.Buffer
	if err := vinyl.WriteWAV(&wav, vinyl.Song(40, 3)[6400:6404]); err != nil {
		t.Fatal(err)
	}
	raw := wav.Bytes()[44:]
	var events []memoria.Event
	for k, x := range raw {
		for threshold := 1; threshold <= 255; threshold++ {
			e := memoria.Event{X: k / 3, Y: k % 3}
			if int(x) >= threshold {
				e.Bit = 1
			}
			events = append(events, e)
		}
	}
	c, err := memoria.Events(events)
	if err != nil || len(events) != 2040 {
		t.Fatal("incomplete threshold measurements", err)
	}
	if cli := os.Getenv("MEMORIA"); cli != "" {
		pool := t.TempDir()
		const room = "vinyl-pcm-v1-four"
		pin, _, err := memoria.PublishEvents(cli, pool, room, "", 0, events)
		if err != nil {
			t.Fatal(err)
		}
		c, err = memoria.ReadEvents(pool, room, pin)
		if err != nil {
			t.Fatal(err)
		}
	}
	var replay [8]byte
	for k := range replay {
		replay[k] = byte(c[3*k+1])
	}
	if !bytes.Equal(replay[:], raw) {
		t.Fatalf("replayed %x, want %x", replay, raw)
	}
}
