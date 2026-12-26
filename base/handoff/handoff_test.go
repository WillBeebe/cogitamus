package handoff

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	fari "github.com/WillBeebe/fari/wire/stream"
)

func TestRoundTrip(t *testing.T) {
	payload := []uint16{531, 1, 42, 65535}
	a, err := Seal(payload)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Seal(payload)
	if err != nil {
		t.Fatal(err)
	}
	var left, right recording
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil ||
		left.Sender.ID() == right.Sender.ID() || left.Receiver.ID() == right.Receiver.ID() {
		t.Fatal("expected two fresh pairs")
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, a, "", "  "); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{a, b, pretty.Bytes()} {
		if got, err := Open(data); err != nil || !slices.Equal(got, payload) {
			t.Fatalf("bad handoff %v, %v", got, err)
		}
	}
	left.Receiver = right.Receiver
	swapped, err := json.Marshal(left)
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"receiver":   swapped,
		"payload":    bytes.Replace(a, []byte("[531,1,42,65535]"), []byte("[531,1,43,65535]"), 1),
		"extra":      bytes.Replace(a, []byte("{"), []byte(`{"extra":false,`), 1),
		"duplicate":  bytes.Replace(a, []byte("{"), []byte(`{"sender":null,`), 1),
		"incomplete": a[:len(a)-1],
	} {
		if got, err := Open(data); err == nil || got != nil {
			t.Errorf("%s: malformed recording returned %v, %v", name, got, err)
		}
	}
}

func TestInvalidLesson(t *testing.T) {
	for _, bad := range [][]uint16{nil, {531, 1}, {531, 1, 0}, slices.Repeat([]uint16{1}, fari.MaxTokensV1+1)} {
		if data, err := Seal(bad); err == nil || data != nil {
			t.Fatal("accepted invalid tokens")
		}
	}
}
