package synthesis

import (
	"io/fs"
	"maps"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func TestCountsAndCorpusBoundary(t *testing.T) {
	examples := fstest.MapFS{
		"first.fari": {Data: []byte(`# never "quoted" 23
refrain left_2 and left_2 >= 4 -> "café #7"
<say><26> "escaped\" ignored" 8ms 50% 2.25
refrain left_2
`)},
		"nested/second.fari": {Data: []byte(`refrain right == 4 "café #7"`)},
		"log.txt":            {Data: []byte("forbidden")},
		"link.fari":          {Mode: fs.ModeSymlink, Data: []byte("log.txt")},
	}
	m, err := Fit(examples)
	if err != nil {
		t.Fatal(err)
	}
	if m.Files != 2 || m.Format != "cogito.fari/1" || len(m.CorpusSHA256) != 64 ||
		!maps.Equal(m.Names, map[string]int{"refrain": 3, "left_2": 3, "and": 1, "right": 1}) ||
		!maps.Equal(m.Texts, map[string]int{"café #7": 2}) ||
		!maps.Equal(m.Numbers, map[string]int{"4": 2}) ||
		!maps.Equal(m.Operators, map[string]int{"and": 1, ">=": 1, "==": 1}) ||
		!reflect.DeepEqual(m.Next, map[string]map[string]int{
			"refrain": {"left_2": 2, "right": 1},
			"left_2":  {"and": 1, "refrain": 1},
			"and":     {"left_2": 1},
		}) {
		t.Fatalf("unexpected vocabulary or cross-file transition: %+v", m)
	}
	examples["log.txt"].Data = []byte("unrelated")
	if again, err := Fit(examples); err != nil || !reflect.DeepEqual(again, m) {
		t.Fatalf("unrelated data changed model: %v", err)
	}
	examples["first.fari"].Data = append(examples["first.fari"].Data, '#')
	if changed, err := Fit(examples); err != nil || changed.CorpusSHA256 == m.CorpusSHA256 {
		t.Fatalf("raw example bytes must affect corpus pin: %v", err)
	}
}

func TestFrozenExamples(t *testing.T) {
	examples := fstest.MapFS{
		"a.fari": {Data: []byte("a")},
		"b.fari": {Data: []byte("b")},
	}
	want, err := Fit(examples)
	if err != nil {
		t.Fatal(err)
	}
	examples["fari5/new.fari"] = &fstest.MapFile{Data: []byte{0xff}}
	examples["link.fari"] = &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("a.fari")}
	got, err := FitFiles(examples, []string{"b.fari", "a.fari"})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("new examples or manifest order changed training: %+v, %v", got, err)
	}
	for _, paths := range [][]string{{}, {"a.fari", "a.fari"}, {"a.fari", "missing.fari"}, {"link.fari"}, {"../a.fari"}} {
		if _, err := FitFiles(examples, paths); err == nil {
			t.Errorf("accepted invalid manifest %q", paths)
		}
	}
}

func TestLimits(t *testing.T) {
	examples := fstest.MapFS{}
	if _, err := Fit(examples); err == nil {
		t.Fatal("accepted empty corpus")
	}
	examples["input.fari"] = &fstest.MapFile{Data: []byte{0xff}}
	if _, err := Fit(examples); err == nil {
		t.Fatal("accepted malformed UTF-8")
	}
	short := strings.Repeat("é", 24)
	examples["input.fari"].Data = []byte(`"` + short + `" "` + short + `x" "" 18446744073709551615 18446744073709551616`)
	m, err := Fit(examples)
	if err != nil || !maps.Equal(m.Texts, map[string]int{short: 1, "": 1}) ||
		!maps.Equal(m.Numbers, map[string]int{"18446744073709551615": 1}) {
		t.Fatal(m, err)
	}
}
