package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/base"
)

const options = `[{"actor":"élise","role":"sister","names":["Pat","Sam"]},{"actor":"jo","role":"friend","names":["Kim","Ali"]}]` + "\n"

func TestSavedLesson(t *testing.T) {
	dir := t.TempDir()
	g := base.Generation{Pin: strings.Repeat("a", 64), Incumbent: base.Model{Contrast: .8, Persistence: 1}}
	path := filepath.Join(dir, g.Pin+".json")
	if err := save(dir, g); err != nil {
		t.Fatal(err)
	}
	packet, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := save(dir, g); err != nil {
		t.Fatal(err)
	}
	g.Incumbent = base.Model{}
	if save(dir, g) == nil {
		t.Fatal("accepted a different policy under an existing pin")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, packet) {
		t.Fatal("lesson was lost or re-signed on restart")
	}

	// First answer fails. Switch to the fresh source and then prefer it
	// after a success. A second invocation must start with no local history.
	turns := options + "false\n" + options + "true\n" + options + "true\n"
	for name, input := range map[string]string{path: turns, "-": string(packet) + turns} {
		var out bytes.Buffer
		if err := ask(name, strings.NewReader(input), &out); err != nil {
			t.Fatal(err)
		}
		type choice struct {
			Turn, Index int
			Question    string
			Probability float64
		}
		d := json.NewDecoder(&out)
		for _, want := range []choice{
			{1, 0, "Who is Élise’s sister?", .5},
			{2, 1, "Who is Jo’s friend?", .5},
			{3, 1, "Who is Jo’s friend?", .82},
		} {
			var got choice
			if err := d.Decode(&got); err != nil || got != want {
				t.Fatalf("%s: got %+v, %v, want %+v", name, got, err, want)
			}
		}
		if d.Decode(new(any)) != io.EOF {
			t.Fatal("unexpected extra question")
		}
	}

	for _, bad := range []string{
		"[]", `[{"actor":"A","role":"friend","names":["Lee"]}]`,
		strings.Replace(options, "actor", "future", 1),
		strings.Replace(options, "jo", "", 1),
		strings.Replace(options, "friend", "", 1),
		strings.Replace(options, "friend", "sister", 1),
		strings.Replace(options, "Ali", "", 1),
		strings.Replace(options, "Ali", "Kim", 1),
	} {
		var out bytes.Buffer
		if ask(path, strings.NewReader(bad+"\ntrue"), &out) == nil || out.Len() != 0 {
			t.Fatalf("accepted malformed options %q", bad)
		}
	}
	for _, bad := range []string{"", "null", "1", `"true"`} {
		var out bytes.Buffer
		if ask(path, strings.NewReader(options+bad), &out) == nil || strings.Count(out.String(), "\n") != 1 {
			t.Fatalf("expected only the committed question before rejecting feedback %q", bad)
		}
	}
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if save(dir, g) == nil {
		t.Fatal("overwrote a damaged lesson")
	}
	for _, name := range []string{path, "-"} {
		var out bytes.Buffer
		if ask(name, strings.NewReader("{}\n"+turns), &out) == nil || out.Len() != 0 {
			t.Fatal("accepted a malformed handoff")
		}
	}
}
