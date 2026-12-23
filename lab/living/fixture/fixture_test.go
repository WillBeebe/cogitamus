package fixture

import (
	"github.com/WillBeebe/cogitamus/lab/living/inputs"
	"os"
	"reflect"
	"testing"
)

func TestText(t *testing.T) {
	a, err := Load(nil, 0, 100, 177)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Load(nil, 15, 100, 177)
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatal(err, "non-deterministic")
	}
	if len(a) != 300 || a[0].Kind != "dialogue" || a[len(a)-1].Kind != "dialogue" {
		t.Fatal("phases")
	}
	byKind := map[string][]string{}
	for _, w := range a {
		s, err := inputs.DecodeLiteral(w.IDs)
		if err != nil {
			t.Fatal(err)
		}
		byKind[w.Kind] = append(byKind[w.Kind], s)
	}
	for i, k := range []string{"dialogue", "routing", "captions"} {
		if !reflect.DeepEqual(byKind[k], inputs.Messages(k, 177+uint64(i), 100)) {
			t.Fatal("message order", k)
		}
	}
}
func TestInvalid(t *testing.T) {
	if _, err := Load(nil, 0, 0, 1); err == nil {
		t.Fatal("empty stream")
	}
	if _, err := Load(nil, 0, -1, 1); err == nil {
		t.Fatal("negative count")
	}
	if _, err := Load([]string{"missing"}, 0, 2, 1); err == nil {
		t.Fatal("invalid seconds")
	}
	if _, err := Load([]string{t.TempDir()}, 1, 2, 1); err == nil {
		t.Fatal("invalid source")
	}
}
func TestLocalMedia(t *testing.T) {
	path := os.Getenv("LIVING_TEST_MEDIA")
	if path == "" {
		t.Skip("set LIVING_TEST_MEDIA to a local recording of at least one second")
	}
	a, err := Load([]string{path}, 1, 20, 99)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for i, w := range a {
		counts[w.Kind]++
		if len(w.IDs) == 0 || len(w.IDs)%8 != 0 {
			t.Fatal("invalid shape", i)
		}
		for _, id := range w.IDs {
			if id >= 1000000 {
				t.Fatal("out of range")
			}
		}
		switch w.Kind {
		case "audio":
			if len(w.IDs) != 8 || a[i+1].Kind != "noise" {
				t.Fatal("unpaired hop")
			}
		case "video":
			if len(w.IDs) != 1152 || a[i+1].Kind != "motion" {
				t.Fatal("unpaired frame")
			}
		case "still":
			if len(w.IDs) != 1152 || a[i-1].Kind != "motion" {
				t.Fatal("unpaired still")
			}
		}
	}
	t.Log(counts)
	if counts["audio"] < 86 || counts["audio"] != counts["noise"] || counts["video"] != 30 || counts["motion"] != 30 || counts["still"] != 1 || counts["dialogue"] != 20 || counts["routing"] != 20 || counts["captions"] != 20 {
		t.Fatal("unexpected counts")
	}
}
