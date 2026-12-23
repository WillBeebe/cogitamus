package transport

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/WillBeebe/nexum/v3/nex"
)

func makeSession(t *testing.T) *Session {
	t.Helper()
	s, err := New()
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func send(t *testing.T, s *Session, payload []byte) []byte {
	t.Helper()
	f, err := s.Sign(payload)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestVariableLengths(t *testing.T) {
	s := makeSession(t)
	if _, err := s.Sign(make([]byte, nex.MaxPacketPayloadBytes+1)); err == nil {
		t.Fatal("oversized payload accepted")
	}
	for i, n := range []int{1, 512, 2048, nex.DefaultPacketPayloadBytes, 9000, nex.MaxPacketPayloadBytes, 17} {
		src := bytes.Repeat([]byte{byte(246 + i)}, n)
		data := send(t, s, src)
		var p nex.SignedPacket
		if err := json.Unmarshal(data, &p); err != nil {
			t.Fatal(err)
		}
		if p.Kind != nex.PacketKindTranscript || p.Seq != uint64(i) || p.TotalPackets != 0 || len(p.Signature) != 64 || len(p.PrevPacketHash) != 64 || len(p.PayloadBytes) != n {
			t.Fatalf("unexpected signed metadata on packet %d", i)
		}
		got, err := s.Open(data)
		if err != nil || !bytes.Equal(src, got) {
			t.Fatalf("length %d: %v", n, err)
		}
		t.Logf("%d payload bytes -> %d signed JSON bytes", n, len(data))
	}
	n, err := s.Seal()
	if err != nil || n <= 0 {
		t.Fatalf("seal %d: %v", n, err)
	}
	t.Logf("seal %d bytes", n)
	if _, err = s.Sign([]byte("later")); err == nil {
		t.Fatal("accepted packet after seal")
	}
	if _, err = s.Seal(); err == nil {
		t.Fatal("accepted second seal")
	}
}

func TestOrderedIndependentReceiver(t *testing.T) {
	s := makeSession(t)
	f1 := send(t, s, []byte("one"))
	f2 := send(t, s, []byte("two"))
	var p nex.SignedPacket
	if err := json.Unmarshal(f1, &p); err != nil {
		t.Fatal(err)
	}
	p.PayloadBytes = []byte("other")
	changed, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{f2, changed, f1[:3], send(t, makeSession(t), []byte("one")), make([]byte, maxJSON+1)} {
		if value, err := s.Open(bad); err == nil || value != nil {
			t.Fatal("out-of-order or invalid packet accepted")
		}
	}
	if _, err := s.Open(f1); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(f1); err == nil {
		t.Fatal("duplicate accepted")
	}
	if _, err := s.Open(f2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Seal(); err != nil {
		t.Fatal(err)
	}
}

func TestIncompleteTranscript(t *testing.T) {
	s := makeSession(t)
	first := send(t, s, []byte("one"))
	if _, err := s.Open(first); err != nil {
		t.Fatal(err)
	}
	send(t, s, []byte("missing"))
	if _, err := s.Seal(); err == nil {
		t.Fatal("seal accepted incomplete stream")
	}
}
