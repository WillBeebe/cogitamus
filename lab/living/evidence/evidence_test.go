package evidence

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/base/memoria"
)

// A tiny synthetic compatibility fixture from the native publisher. These
// counters are unrelated to the living experiment's empirical results.
const fixturePin = "db2837c8e5e07e6dd3c83ab0751fb4b9aea65c4c92b87a123ab034c1c4eeb921"
const fixtureJSON = `{"schema":"tell-abc-v1-eaf8b3fb40684c9f6c4bd9aa15f3c431c1500c30dce6e5c6a5483dd3afb5388f","group":"living-pool-v1","previous":null,"writers":1,"counts":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,1,0,0,0,0,1,0,0,0,1,0],"registry":"9c23af763e941670713c4d2b231ccdc3261a79a678b42fd522700c889d6f1e35"}`

func fixture() []memoria.Event {
	events := make([]memoria.Event, 12)
	events[0] = memoria.Event{X: 1, Y: 2, Bit: 1}
	events[1] = memoria.Event{X: 2, Y: 1, Bit: 0}
	events[2] = memoria.Event{X: 2, Y: 2, Bit: 1}
	return events
}

func TestPinnedFixture(t *testing.T) {
	pool := t.TempDir()
	file := filepath.Join(pool, Room, fixturePin+".json")
	if err := os.Mkdir(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(fixtureJSON), 0600); err != nil {
		t.Fatal(err)
	}
	events := fixture()
	if err := Verify(pool, fixturePin, events); err != nil {
		t.Fatal(err)
	}
	if err := Verify(pool, "", events); err == nil {
		t.Fatal("accepted unspecified pin")
	}
	if err := Verify(pool, fixturePin, events[:11]); err == nil {
		t.Fatal("accepted incomplete contribution")
	}
	slices.Reverse(events)
	if err := Verify(pool, fixturePin, events); err != nil {
		t.Fatal("board should be invariant to event ordering", err)
	}
	events[0].Bit = 1
	if err := Verify(pool, fixturePin, events); err == nil {
		t.Fatal("accepted changed evidence")
	}
	if err := os.WriteFile(file, []byte(fixtureJSON+" "), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Verify(pool, fixturePin, fixture()); err == nil {
		t.Fatal("accepted damaged snapshot")
	}
}

func TestSaveRejectsInvalidInputs(t *testing.T) {
	pool := t.TempDir()
	if _, err := Save("", pool, fixture()); err == nil {
		t.Fatal("missing publisher")
	}
	if _, err := Save("unavailable", "", fixture()); err == nil {
		t.Fatal("missing pool")
	}
	if _, err := Save("unavailable", pool, fixture()[:11]); err == nil {
		t.Fatal("incomplete contribution")
	}
}

func TestNativePublication(t *testing.T) {
	exe := os.Getenv("MEMORIA")
	if exe == "" {
		t.Skip("set MEMORIA to a trusted Memoria publisher executable")
	}
	pool := t.TempDir()
	pin, err := Save(exe, pool, fixture())
	if err != nil || pin != fixturePin {
		t.Fatal(pin, err)
	}
	if _, err := Save(exe, pool, fixture()); err == nil {
		t.Fatal("published twice into an existing room")
	}
	if err := Verify(pool, pin, fixture()); err != nil {
		t.Fatal(err)
	}
}

func TestTrainingSnapshot(t *testing.T) {
	events, err := Training()
	if err != nil {
		t.Fatal(err)
	}
	const pin = "fd1cdf8e448b461fe15889eaa726ab337aba2ad5c7aa662a3c00c2bc969d9273"
	if err := Verify("snapshots", pin, events); err != nil {
		t.Fatal(err)
	}
}
