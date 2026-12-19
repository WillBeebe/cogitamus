package main

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/recursive"
)

func TestIndependentPupil(t *testing.T) {
	const folder = "../../talk/recursive-evidence/"
	wav, err := os.ReadFile(folder + "model.wav")
	if err != nil {
		t.Fatal(err)
	}
	trace, err := os.ReadFile(folder + "trace.json")
	if err != nil {
		t.Fatal(err)
	}
	type record struct {
		s.Model
		Kit  inv.Kit
		Tree inv.Tree
	}
	var proof struct{ Runs []record }
	if err := json.Unmarshal(trace, &proof); err != nil {
		t.Fatal(err)
	}
	want := proof.Runs[2]
	public, err := json.Marshal(want.Kit)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := predict(bytes.NewReader(wav), bytes.NewReader(public), &out); err != nil {
		t.Fatal(err)
	}
	var got record
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Model, want.Model) || got.Tree != want.Tree {
		t.Fatal(got, want)
	}
	for _, bad := range []string{"{}", string(public) + "{}", `{"tare":[10,13,10,10],"weight":5,"claim":0,"key":3}`} {
		if predict(bytes.NewReader(wav), strings.NewReader(bad), &out) == nil {
			t.Fatal("accepted", bad)
		}
	}
	if predict(bytes.NewReader(wav[:128]), bytes.NewReader(public), &out) == nil {
		t.Fatal("accepted partial score")
	}
	if d.Design(want.Kit, want.Weights) == got.Tree {
		t.Fatal("removing the program should change the demonstration")
	}
}
