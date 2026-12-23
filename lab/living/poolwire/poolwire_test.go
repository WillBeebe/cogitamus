package poolwire

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
)

func roundTrip(t *testing.T, h Header, ids []uint32) []byte {
	t.Helper()
	b, err := Pack(h, ids)
	if err != nil {
		t.Fatal(err)
	}
	got, decoded, err := Unpack(b)
	if err != nil || got != h || !slices.Equal(ids, decoded) {
		t.Fatalf("round trip failed for %+v (%d IDs): %v", h, len(ids), err)
	}
	return b
}

func TestProfiles(t *testing.T) {
	v := make([]uint32, 1152)
	for i := range v {
		v[i] = uint32((i * 99991) % 1000000)
	}
	for p := uint8(0); p <= 6; p++ {
		h := Header{Domain: 7, Sequence: 0x01020304, State: 0x05060708, Profile: p}
		b := roundTrip(t, h, v)
		if !bytes.Equal(b[:10], []byte{0x17, p, 1, 2, 3, 4, 5, 6, 7, 8}) {
			t.Fatal("header order")
		}
		if 12+int(binary.BigEndian.Uint16(b[10:])) >= len(b) {
			t.Fatal("expected two blocks")
		}
		if p == 0 && len(b) != 2898 {
			t.Fatalf("fixed framed size %d", len(b))
		}
		if p >= 2 {
			h.Phrases = true
			for _, n := range []int{1, 7, 1153, 2304} {
				if roundTrip(t, h, make([]uint32, n))[0] != 0x1f {
					t.Fatal("missing phrase bit")
				}
			}
		}
	}
}

func TestBudgetAndShape(t *testing.T) {
	h := Header{Profile: 2, Phrases: true}
	ids := make([]uint32, 2304)
	for i := range ids {
		ids[i] = uint32((i * 99991) % 1000000)
	}
	if b, err := Pack(h, ids); !errors.Is(err, ErrBudget) || b != nil {
		t.Fatalf("budget error: %v", err)
	}
	if _, _, err := Unpack(make([]byte, 4097)); !errors.Is(err, ErrBudget) {
		t.Fatal(err)
	}
	h.Phrases = false
	roundTrip(t, h, ids[:1152])
	for _, x := range []struct {
		header Header
		n      int
	}{
		{Header{}, 0}, {Header{}, 1}, {Header{}, 1153}, {Header{}, 1160},
		{Header{Phrases: true}, 8}, {Header{Profile: 1, Phrases: true}, 8},
		{Header{Profile: 2, Phrases: true}, 0}, {Header{Profile: 2, Phrases: true}, 2305},
		{Header{Domain: 8}, 8}, {Header{Profile: 7}, 8},
	} {
		if _, err := Pack(x.header, make([]uint32, x.n)); err == nil {
			t.Fatal("invalid input accepted")
		}
	}
	ids[0] = 1000000
	if _, err := Pack(h, ids[:8]); err == nil {
		t.Fatal("reserved ID accepted")
	}
}

func TestBadWire(t *testing.T) {
	fixed := roundTrip(t, Header{}, make([]uint32, 8))
	dynamic := roundTrip(t, Header{Profile: 1}, make([]uint32, 8))
	reject := func(data []byte) {
		t.Helper()
		h, ids, err := Unpack(data)
		if err == nil || ids != nil || h != (Header{}) {
			t.Fatalf("accepted %x", data)
		}
	}
	for i := 0; i < len(fixed); i++ {
		reject(fixed[:i])
	}
	for _, m := range []struct {
		src    []byte
		offset int
		value  byte
	}{
		{fixed, 0, 0x20}, {fixed, 0, 0x18}, {fixed, 1, 7}, {fixed, 1, 1}, {dynamic, 1, 0},
		{dynamic, 0, 0x18}, {fixed, 10, 0xff}, {fixed, 11, 0}, {fixed, 11, 1}, {fixed, 13, 7},
		{fixed, 12, 0x0f}, {dynamic, 12, 0xff}, {dynamic, len(dynamic) - 1, 1},
	} {
		data := bytes.Clone(m.src)
		data[m.offset] = m.value
		reject(data)
	}
	reject(append(bytes.Clone(fixed), 0))
	reject(append(bytes.Clone(fixed), fixed[headerSize:]...))
	reject(append(bytes.Clone(dynamic), dynamic[headerSize:]...))
}
