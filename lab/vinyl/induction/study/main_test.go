package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/capture"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/ear"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/graph"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/learn"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/store"
	"github.com/WillBeebe/cogitamus/lab/vinyl/position/score"
)

func TestPublishedPerformance(t *testing.T) {
	var r report
	check(json.Unmarshal(get(os.ReadFile("../results.json")), &r))
	src := score.Original()
	raw := get(os.ReadFile("../graph.json"))
	words := get(store.Load(raw, r.Pin))
	nodes := get(graph.Decode(words))
	events, ids, err := graph.Expand(nodes)
	if err != nil || !slices.Equal(ids, r.Order) || !reflect.DeepEqual(recurring(nodes), r.Repeat) || r.Repeat.Duration != 1500 || !slices.Equal(r.Repeat.Starts, []int{1000, 7000}) {
		t.Fatal("invalid phrase or playback path")
	}
	data := wav(sound.Render(events))
	if fmt.Sprintf("%x", sha256.Sum256(data)) != r.WAV || corr(src, get(vinyl.ReadWAV(bytes.NewReader(data)))) != r.Replay || r.Replay < .98 {
		t.Fatal("graph playback changed")
	}
	optical := get(capture.Read(bytes.NewReader(frames(src, 1101, false))))
	heard := get(ear.Hear(optical))
	rebuilt := get(learn.Build(heard))
	if !slices.Equal(nodes, rebuilt) || r.Nodes != len(nodes) || r.Bytes != len(raw) || r.Optical != corr(src, optical) || r.Unshared != corr(src, sound.Render(heard)) {
		t.Fatal("blind induction changed")
	}
	for i, n := range nodes {
		if n.Kind == graph.Join {
			nodes[i].A, nodes[i].B = n.B, n.A
		}
	}
	reversed, _, err := graph.Expand(nodes)
	if err != nil || corr(src, get(vinyl.ReadWAV(bytes.NewReader(wav(sound.Render(reversed)))))) != r.Reverse || r.Reverse >= .5 {
		t.Fatal("sequence control changed")
	}
	if !r.RejectEmpty || !r.RejectDamage || len(r.Locate) != 8 {
		t.Fatal("missing control")
	}
	for _, p := range r.Locate {
		expected := !p.WrongSong && p.CueMS != 1500
		if (p.FoundMS != nil) != expected || expected && *p.FoundMS != p.StartMS {
			t.Fatal("cue control changed", p)
		}
	}
}

func TestInvalidFrames(t *testing.T) {
	for _, input := range [][]byte{nil, {1}, make([]byte, vinyl.Width*vinyl.Height)} {
		if _, err := capture.Read(bytes.NewReader(input)); err == nil {
			t.Fatal("accepted truncated or blank input")
		}
	}
}
