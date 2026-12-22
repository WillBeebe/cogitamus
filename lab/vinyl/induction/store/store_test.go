package store

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/base/memoria"
)

const fixturePin = "08c40be9b61331f30ae910bca5aff9fe3464ce13ddb49c0464c515fbf1078b18"

var fixtureWords = []uint64{0, 0x123456789a, 1<<40 - 1}

func fixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/graph.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestReadNativeFixtureOffline(t *testing.T) {
	words, err := Load(fixture(t), fixturePin)
	if err != nil || !slices.Equal(words, fixtureWords) {
		t.Fatalf("read %x, %v", words, err)
	}
}

func TestPublish(t *testing.T) {
	cli := os.Getenv("MEMORIA")
	if cli == "" {
		t.Skip("set MEMORIA to the native publisher")
	}
	want := fixture(t)
	for range 2 {
		data, pin, err := Save(cli, fixtureWords)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(want, data) || pin != fixturePin {
			t.Fatalf("publication changed, pin %q", pin)
		}
		words, err := Load(data, pin)
		if err != nil || !slices.Equal(words, fixtureWords) {
			t.Fatalf("read %x, %v", words, err)
		}
	}
}

func TestMeasurements(t *testing.T) {
	for i := range 32 {
		var word uint64
		for j := range 8 {
			word |= uint64((i+j)%32) << (5 * j)
		}
		counts, err := memoria.Events(measurements(i+32, word))
		if err != nil {
			t.Fatal(err)
		}
		for j := range 9 {
			v := (i + j%8) % 32
			if !slices.Equal(counts[3*j:3*j+3], []int{32 - v, v, 0}) {
				t.Fatalf("slot %d cell %d: %v", i, j, counts)
			}
		}
	}
}

func TestSaveRejectsInvalidInputs(t *testing.T) {
	for _, words := range [][]uint64{nil, {0, 1 << 40}, make([]uint64, MaxWords+1)} {
		data, pin, err := Save("./missing-publisher", words)
		if err == nil || strings.Contains(err.Error(), "publish") || data != nil || pin != "" {
			t.Fatalf("invalid words must fail before publication, pin %q error %v", pin, err)
		}
	}
	for _, cli := range []string{"", "./missing-publisher"} {
		data, pin, err := Save(cli, fixtureWords)
		if err == nil || data != nil || pin != "" {
			t.Fatalf("returned data from failed publisher, pin %q", pin)
		}
	}
}

func reject(t *testing.T, data []byte, pin string) {
	t.Helper()
	if words, err := Load(data, pin); err == nil || words != nil {
		t.Fatalf("accepted invalid bundle, returned %d words", len(words))
	}
}

func TestRejectInvalidBundle(t *testing.T) {
	data := fixture(t)
	reject(t, data, "")
	reject(t, data, digest(nil))
	reject(t, data[:len(data)-1], fixturePin)
	for _, malformed := range [][]byte{
		nil, make([]byte, MaxBytes+1), append(bytes.Clone(data), '\n'),
		[]byte(`{"version":"vinyl-graph-v1","rooms":[]}`),
		bytes.Replace(data, []byte(version), []byte("other"), 1),
		bytes.Replace(data, []byte(`"rooms"`), []byte(`"words":[7],"rooms"`), 1),
		bytes.Replace(data, []byte(`"rooms"`), []byte(`"rooms":[],"rooms"`), 1),
	} {
		reject(t, malformed, digest(malformed))
	}
}

func TestRejectRepinnedRooms(t *testing.T) {
	var b bundle
	if err := json.Unmarshal(fixture(t), &b); err != nil {
		t.Fatal(err)
	}
	check := func(rooms ...room) {
		t.Helper()
		data, err := json.Marshal(bundle{Version: version, Rooms: rooms})
		if err != nil {
			t.Fatal(err)
		}
		reject(t, data, digest(data))
	}
	a, z := b.Rooms[0], b.Rooms[1]
	check(z, a)
	check(a, a)
	check(a, room{Pin: a.Pin, Snapshot: z.Snapshot})
	for _, mutation := range [][2]string{
		{"-0000", "-0032"},                   // same check cell, different slot
		{"32,0,0]", "31,1,0]"},               // wrong check cell
		{"32,0,0,", "0,32,0,"},               // level outside five bits
		{"32,0,0,32,0,0,", "31,0,0,33,0,0,"}, // 288 total, uneven measurements
		{`"writers":24`, `"writers":23`},
	} {
		raw := bytes.Replace(a.Snapshot, []byte(mutation[0]), []byte(mutation[1]), 1)
		check(room{Pin: digest(raw), Snapshot: raw})
	}
}
