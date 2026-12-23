package scene

import "testing"

func TestPrivateRecall(t *testing.T) {
	var a, b Session
	mug := Estimate{Object: "mug", Color: "blue", Action: "held"}
	a.Remember(mug)
	a.Remember(Estimate{Object: "phone", Position: "right"})
	a.Remember(Estimate{Object: "not an object", Color: "private words", Action: "unknown"})
	if _, ok := a.Recall(0); ok {
		t.Fatal("abstention reused prior scene")
	}
	if e, ok := a.Recall(1); !ok || e.Position != "right" || e.Color != "" {
		t.Fatal(e)
	}
	if e, ok := a.Find("mug"); !ok || e != mug {
		t.Fatal(e)
	}
	if _, ok := a.Find("book"); ok {
		t.Fatal("substitution")
	}
	if _, ok := b.Recall(0); ok {
		t.Fatal("session leak")
	}
	for range Depth - 2 {
		a.Remember(Estimate{Color: "red"})
	}
	if _, ok := a.Find("mug"); ok {
		t.Fatal("expired")
	}
	a.Clear()
	if a != b {
		t.Fatal("clear")
	}
}
func TestVocabulary(t *testing.T) {
	for key, v := range Vocabulary() {
		if len(v) > 256 || v[0] != "unknown" {
			t.Fatal(key)
		}
		for i, x := range v {
			if int(code(v, x)) != i {
				t.Fatal(x)
			}
		}
		v[0] = "secret"
		if Vocabulary()[key][0] != "unknown" {
			t.Fatal("exposed vocabulary")
		}
	}
}
