package main

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/WillBeebe/fari/wire/score"
)

func TestTwoNumericMessages(t *testing.T) {
	const root = "../../talk/uncertainty-evidence/"
	var trace struct {
		Runs []struct {
			result
			Links map[string]struct {
				Transfers []struct{ Response struct{ Tokens []uint16 } }
			}
		}
	}
	raw, err := os.ReadFile(root + "trace.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &trace); err != nil {
		t.Fatal(err)
	}
	wav, err := os.ReadFile(root + "model.wav")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := receive(bytes.NewReader(wav), nil); err == nil {
		t.Fatal("failed to request evidence")
	}
	for i, x := range trace.Runs {
		audio := func(name string) *bytes.Buffer {
			buf := new(bytes.Buffer)
			if err := score.WriteTokens(buf, x.Links[name].Transfers[0].Response.Tokens); err != nil {
				t.Fatal(err)
			}
			return buf
		}
		lesson := audio("checkpoint")
		if i == 1 && !bytes.Equal(wav, lesson.Bytes()) {
			t.Fatal("lesson WAV mismatch")
		}
		var got result
		if x.Review == nil {
			if _, err := receive(bytes.NewReader(lesson.Bytes()), new(bytes.Buffer)); err == nil {
				t.Fatal("unexpected review")
			}
			got, err = receive(lesson, nil)
		} else {
			got, err = receive(lesson, audio("scale"))
		}
		if err != nil || !reflect.DeepEqual(got, x.result) {
			t.Fatal(i, got, err)
		}
	}
}
