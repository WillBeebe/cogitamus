package packet

import (
	"bytes"
	"encoding/binary"
	"math/bits"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestKnownBytes(t *testing.T) {
	ids := []uint32{1, 2, 3, 4, 5, 6, 7, 8, 999999}
	expected := []byte{0, 9, 0, 0, 16, 0, 2, 0, 0, 48, 0, 4, 0, 0, 80, 0, 6, 0, 0, 112, 0, 8, 0xf4, 0x23, 0xf0}
	expected = append(expected, make([]byte, 17)...)
	blob, n, e := Encode(ids, 42, false)
	if e != nil || n != 9 || !bytes.Equal(blob, expected) {
		t.Fatalf("fixed %x vs %x, n=%d err=%v", blob, expected, n, e)
	}
	got, e := Decode(expected)
	if e != nil || !slices.Equal(ids, got) {
		t.Fatal(got, e)
	}
	blob, n, e = Encode(ids, 22, false)
	if e != nil || n != 8 || len(blob) != 22 {
		t.Fatal(n, len(blob), e)
	}
	for _, dynamic := range []bool{false, true} {
		blob, n, e = Encode(nil, 512, dynamic)
		if e != nil || n != 0 || blob != nil {
			t.Fatal("empty", n, len(blob), e)
		}
	}
	if ids, e := Decode(nil); e != nil || len(ids) != 0 {
		t.Fatal(ids, e)
	}
}

func TestRange(t *testing.T) {
	for _, k := range []int{0, 1, 2, 4, 5, 7, 13} {
		ids := make([]uint32, 200)
		for i := range ids {
			ids[i] = 512000 + uint32(i*1121)&((1<<k)-1)
		}
		if k > 7 {
			ids[0] = 512000
			ids[1] = 512000 + 1<<(k-1)
		}
		b, n, e := Encode(ids, 2048, true)
		if e != nil || n != len(ids) {
			t.Fatal(n, e)
		}
		if Mode(b) != "range" || len(b) != 2+(25+k*len(ids)+7)/8 {
			t.Fatal(k, Mode(b), len(b))
		}
		out, e := Decode(b)
		if e != nil || !slices.Equal(ids, out) {
			t.Fatal(k, e)
		}
	}
	ids := make([]uint32, 6000)
	blob, n, e := Encode(ids, 22, true)
	if e != nil || n != 4095 || len(blob) != 6 {
		t.Fatal(n, len(blob), e)
	}
}

// Independent length oracle, without the production bit writer or cost table.
func bestBits(ids []uint32) int {
	lo, hi := uint32(1000000), uint32(0)
	best := len(ids) * 20
	for _, x := range ids {
		lo = min(lo, x)
		hi = max(hi, x)
	}
	best = min(best, 25+len(ids)*bits.Len32(hi-lo))
	for _, k := range []int{8, 10, 12, 14, 16, 18} {
		size := 0
		for _, x := range ids {
			if x < 1<<k {
				size += 1 + k
			} else {
				size += 21
			}
		}
		best = min(best, size)
	}
	for _, k := range []int{12, 14, 16} {
		for _, repeat := range []int{0, 7, 9} {
			if k != 14 && repeat == 9 {
				continue
			}
			size := 0
			var slots [4096]int
			for i, x := range ids {
				if repeat > 0 {
					size++
					h := (x * 2654435761) >> 20
					j := slots[h] - 1
					slots[h] = i + 1
					if j >= 0 && i-j <= 1<<repeat && ids[j] == x {
						size += repeat
						continue
					}
				}
				switch {
				case x < 1024:
					size += 12
				case x < 16384:
					size += 16
				case x < 262144:
					size += 20
				case x >= 1000000-1<<k:
					size += 3 + k
				default:
					size += 23
				}
			}
			best = min(best, size)
		}
	}
	return best
}

func makeData(n, kind int, r *rand.Rand) []uint32 {
	ids := make([]uint32, n)
	for i := range ids {
		switch kind {
		case 0:
			ids[i] = r.Uint32N(1000000)
		case 1:
			ids[i] = r.Uint32N(250)
		case 2:
			ids[i] = r.Uint32N(10000)
		case 3:
			ids[i] = 999999 - r.Uint32N(16384)
		case 4:
			ids[i] = []uint32{0, 1, 2, 255, 256, 1023, 1024, 4095, 4096, 16383, 16384, 65535, 65536, 262143, 262144, 934463, 934464, 983615, 983616, 999998, 999999}[r.IntN(21)]
		case 5:
			if i >= 170 {
				ids[i] = ids[i-170]
			} else {
				ids[i] = r.Uint32N(1000000)
			}
		case 6:
			if i >= 50 {
				ids[i] = ids[i-50]
			} else {
				ids[i] = 999999 - r.Uint32N(4096)
			}
		case 7:
			if i%3 == 0 {
				ids[i] = 999999 - r.Uint32N(4096)
			} else {
				ids[i] = r.Uint32N(1024)
			}
		default:
			if i%20 == 0 {
				ids[i] = r.Uint32N(1000000)
			} else {
				ids[i] = r.Uint32N(1 << (8 + 2*(kind-8)))
			}
		}
	}
	return ids
}
func TestRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(3114, 552))
	seen := map[string]int{}
	for kind := 0; kind < 14; kind++ {
		for iter := 0; iter < 20; iter++ {
			data := makeData(1+r.IntN(2500), kind, r)
			limit := []int{22, 42, 256, 512, 1024, 2048, 22 + r.IntN(2027)}[iter%7]
			for _, dynamic := range []bool{false, true} {
				for src := data; len(src) > 0; {
					b, n, e := Encode(src, limit, dynamic)
					if e != nil || n <= 0 || n > len(src) || len(b) > limit {
						t.Fatal(limit, len(b), n, e)
					}
					seen[Mode(b)]++
					dst, e := Decode(b)
					if e != nil || !slices.Equal(src[:n], dst) {
						t.Fatalf("m=%s n=%d limit=%d err=%v", Mode(b), n, limit, e)
					}
					if dynamic {
						if n < min(len(src), 8*((limit-2)/20)) || len(b) > 2+20*((n+7)/8) {
							t.Fatal("regression vs fixed")
						}
						if len(src) == len(data) {
							cost := bestBits(src[:n])
							if len(b) != 2+(cost+7)/8 {
								t.Fatalf("expected %d bits got %d bytes", cost, len(b))
							}
							if n < len(src) && n < 4095 && bestBits(src[:n+1]) <= 8*(limit-2) {
								t.Fatal("non-maximal prefix")
							}
						}
					}
					src = src[n:]
				}
			}
		}
	}
	t.Log("modes", seen)
	if len(seen) < 11 {
		t.Fatal("mode coverage")
	}
}
func TestReject(t *testing.T) {
	for _, limit := range []int{-1, 21, 2049} {
		if _, _, e := Encode([]uint32{0}, limit, true); e == nil {
			t.Fatal(limit)
		}
	}
	for _, dyn := range []bool{false, true} {
		if _, _, e := Encode([]uint32{1000000}, 2048, dyn); e == nil {
			t.Fatal("reserved")
		}
		b, _, _ := Encode([]uint32{1234}, 2048, dyn)
		for _, bad := range [][]byte{b[:1], b[:len(b)-1], append(slices.Clone(b), 0)} {
			if _, e := Decode(bad); e == nil {
				t.Fatal("bad length")
			}
		}
		b[len(b)-1] |= 1
		if _, e := Decode(b); e == nil {
			t.Fatal("bad padding")
		}
	}
	for _, b := range [][]byte{{0, 0}, {0x10, 1, 0xff, 0xff, 0xff}, {0xb0, 1, 0}, {0xf0, 1, 0, 0, 0x0f, 0x80}, {0x20, 1, 0x80, 0, 0}, {0x90, 1, 0x40, 0}, make([]byte, 2049)} {
		if _, e := Decode(b); e == nil {
			t.Fatal("invalid accepted", b)
		}
	}
	for m := 0; m < 16; m++ {
		b := make([]byte, 2)
		binary.BigEndian.PutUint16(b, uint16(m<<12|4095))
		if _, e := Decode(b); e == nil {
			t.Fatal("truncated")
		}
	}
}
func FuzzDecode(f *testing.F) {
	f.Add([]byte{0xB0, 2, 0, 3, 4})
	f.Add([]byte{0xF0, 1, 0, 0, 0, 0})
	f.Fuzz(func(t *testing.T, b []byte) {
		ids, err := Decode(b)
		if err != nil {
			return
		}
		if len(ids) > 4095 {
			t.Fatal("count")
		}
		for _, id := range ids {
			if id >= 1000000 {
				t.Fatal("ID")
			}
		}
	})
}
func BenchmarkPacket(b *testing.B) {
	ids := makeData(2048, 4, rand.New(rand.NewPCG(781, 4)))
	b.ReportAllocs()
	for b.Loop() {
		buf, n, err := Encode(ids, 2048, true)
		if err != nil {
			b.Fatal(err)
		}
		out, err := Decode(buf)
		if err != nil || len(out) != n {
			b.Fatal(err)
		}
	}
}
