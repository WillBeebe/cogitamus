package checkpoint

import (
	"bytes"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
)

func TestCheckpointScore(t *testing.T) {
	m := d.Model{1, -1, 2, -2, 3, -3, 4, -4, 5, -5, 0}
	var buf bytes.Buffer
	if err := Write(&buf, m); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	got, err := Read(bytes.NewReader(raw))
	if err != nil || got != m {
		t.Fatal(got, err)
	}
	if _, err := Read(bytes.NewReader(raw[:len(raw)/2])); err == nil {
		t.Fatal("accepted truncated WAV")
	}
	tokens, _ := m.Tokens()
	if _, err := FromReply(append([]uint16{512}, tokens...)); err == nil {
		t.Fatal("accepted wrong payload type")
	}
	if err := Write(&buf, d.Model{30001}); err == nil {
		t.Fatal("unencodable weight")
	}
}
