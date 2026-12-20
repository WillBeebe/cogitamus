package main

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/async"
)

func TestReplyShape(t *testing.T) {
	const valid = `{"go":[{"state":"ready","verdict":""}],"otp":[{"state":"waiting","verdict":""}]}`
	got, err := decode([]byte(valid + "\n" + valid + "\n"))
	if err != nil || len(got) != 2 || got[1].OTP[0].State != "waiting" {
		t.Fatal(got, err)
	}
	for _, bad := range []string{
		`{}`, `{"go":[],"otp":null}`, valid + " garbage", valid + valid,
		strings.Replace(valid, `,"verdict":""`, "", 1),
		strings.Replace(valid, `"ready"`, "null", 1),
		strings.Replace(valid, `"waiting"`, `""`, 1),
		strings.Replace(valid, `"go":`, `"failure":`, 1),
	} {
		if _, err := decode([]byte(bad)); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestRecordedPracticeAndWitness(t *testing.T) {
	read := func(name string, dst any) {
		t.Helper()
		b, err := os.ReadFile("../" + name)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, dst); err != nil {
			t.Fatal(err)
		}
	}
	var ordinary, before report
	read("results.json", &ordinary)
	read("decimal-before.json", &before)
	counts, err := memoria.ReadEvents("../memoria", room, ordinary.Pin)
	if err != nil {
		t.Fatal(err)
	}
	var n, different int
	for i, c := range counts {
		n += c
		if i%3 == 1 {
			different += c
		}
	}
	if ordinary.Model != async.Fit(counts) || n != ordinary.Practice || different != ordinary.Differences ||
		ordinary.Practice != len(async.Practice()) || ordinary.Candidates != len(async.HeldOut()) || ordinary.Budget != async.Budget {
		t.Fatal("pinned practice observations do not reproduce the frozen model")
	}
	var trace async.Trace
	read("decimal-trace.json", &trace)
	w, control := before.Clean.Witness, ordinary.Control.Witness
	if ordinary.Clean.Witness != nil || w == nil || control == nil || w.Policy != "cogito" ||
		!reflect.DeepEqual(trace, w.Trace) || !reflect.DeepEqual(trace, control.Trace) ||
		w.Go.Verdict != "mismatch" || w.OTP.Verdict != "unclear" || control.Go != w.OTP || control.OTP != w.Go {
		t.Fatal("trace must preserve the original mismatch and the opposite control result")
	}
	// A change to the clean runner cannot change practice or the control.
	before.Clean = ordinary.Clean
	if !reflect.DeepEqual(before, ordinary) {
		t.Fatal("clean probe changed practice or control")
	}
}
