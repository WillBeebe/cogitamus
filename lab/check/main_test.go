package main

import (
	"bytes"
	"os"
	"testing"
	"testing/fstest"
)

func TestPublishedEvidence(t *testing.T) {
	pins, err := check(os.DirFS(".."))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile("../evidence.sha256")
	if err != nil {
		t.Fatal(err)
	}
	if string(saved) != pins {
		t.Fatal("the static replay manifest differs from the checked evidence")
	}
}

func TestRejectDrift(t *testing.T) {
	const (
		train   = "lessons/train.jsonl"
		routes  = "lessons/results.json"
		decoder = "lessons/interaction.json"
		patches = "patch/results.json"
	)
	files := fstest.MapFS{}
	for _, name := range []string{train, routes, decoder, patches} {
		data, err := os.ReadFile("../" + name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = &fstest.MapFile{Data: data}
	}
	for _, tc := range []struct{ name, file, old, new string }{
		{"malformed", train, "{", "["},
		{"wrong seed", train, `"seed": 109`, `"seed": 263`},
		{"wrong dimensions", train, "2459", "2458"},
		{"weight change", routes, `"hash_after": "`, `"hash_after": "a`},
		{"unsigned", routes, `"all_teacher_frames_verified": true`, `"all_teacher_frames_verified": false`},
		{"rate drift", routes, "0.344618", "0.344617"},
		{"wrong full grid", routes, `"correct": 3528`, `"correct": 3527`},
		{"duplicate query", routes, "3,\n      4\n    ]", "5,\n      3\n    ]"},
		{"wrong route", routes, "\"answers\": [\n      1", "\"answers\": [\n      2"},
		{"missing zero", decoder, `"correct": 0,`, ""},
		{"wrong probe", decoder, `"correct": 600`, `"correct": 599`},
		{"extra metric", decoder, `"total": 1800`, `"total": 1800, "extra": 1`},
		{"wrong intervention", patches, `"swap_twins": 0`, `"swap_twins": 1`},
		{"missing parameter count", patches, `"parameters": 0,`, ""},
		{"wrong cue", patches, `"masked_cue_passes_out_of_4096": 3072`, `"masked_cue_passes_out_of_4096": 3073`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := files[tc.file].Data
			data := bytes.Replace(original, []byte(tc.old), []byte(tc.new), 1)
			if bytes.Equal(original, data) {
				t.Fatal("mutation did not match a recorded value")
			}
			files[tc.file].Data = data
			defer func() { files[tc.file].Data = original }()
			if manifest, err := check(files); err == nil || manifest != "" {
				t.Fatal("accepted modified evidence")
			}
		})
	}
	delete(files, decoder)
	if manifest, err := check(files); err == nil || manifest != "" {
		t.Fatal("accepted missing evidence")
	}
}
