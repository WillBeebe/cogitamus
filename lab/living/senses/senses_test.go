package senses

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/media/picture"
	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/fari/wire/million"
)

func checkIDs(t *testing.T, ids []uint32, n int) {
	t.Helper()
	if len(ids) != 8*n {
		t.Fatalf("expected %d words, got %d IDs", n, len(ids))
	}
	for _, id := range ids {
		if id >= million.Count {
			t.Fatal("ID exceeds profile")
		}
	}
}

// Boundary fixtures only. No synthetic input contributes to the study.
func TestAudioMatchesSpectral(t *testing.T) {
	pcm := make([]byte, (window+hopSize+1)*stereoBytes)
	for i := 0; i < len(pcm); i += 8 {
		v := float32(.5)
		if i >= window*8 {
			v = -1
		}
		binary.LittleEndian.PutUint32(pcm[i:], math.Float32bits(v))
		binary.LittleEndian.PutUint32(pcm[i+4:], math.Float32bits(-v))
	}
	var ref []million.Word
	if err := spectral.Analyze(bytes.NewReader(pcm), func(_ uint64, w million.Word) error {
		ref = append(ref, w)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []io.Reader{bytes.NewReader(pcm), iotest.OneByteReader(bytes.NewReader(pcm)), iotest.DataErrReader(bytes.NewReader(pcm))} {
		calls := 0
		err := Audio(r, base.Model{}, func(kind string, ids []uint32) error {
			checkIDs(t, ids, 1)
			h := calls / 2
			if calls%2 == 0 {
				if kind != "audio" || h >= len(ref) {
					t.Fatal("unexpected hop")
				}
				for i, id := range ids {
					if id != uint32(ref[h][i]) {
						t.Fatal("spectral ID mismatch")
					}
				}
			} else {
				if kind != "noise" {
					t.Fatal("expected noise")
				}
				mid := int(h * hopSize)
				lo, hi := max(0, mid-window/2), min(len(pcm)/8, mid+window/2)
				want := texture(pcm[lo*8:hi*8], max(0, window/2-mid))
				if !slices.Equal(ids, want) {
					t.Fatalf("misaligned window at hop %d", h)
				}
				if h == 0 && (ids[0] != 500000 || ids[1] != 500000 || ids[2] != 500000 || ids[7] != 500000 || ids[5] != 0) {
					t.Fatal("unexpected first-window levels")
				}
			}
			calls++
			return nil
		})
		if err != nil || calls != 2*len(ref) {
			t.Fatalf("%d callbacks: %v", calls, err)
		}
	}
}

func TestAudioEOFAndStop(t *testing.T) {
	for _, n := range []int{1, 511, 512, 513, 1024, 1536, 2048, 2049} {
		r := bytes.NewReader(make([]byte, 8*n))
		calls := 0
		err := Audio(r, base.Model{}, func(_ string, ids []uint32) error {
			checkIDs(t, ids, 1)
			calls++
			if slices.Max(ids) != 0 {
				t.Fatal("nonzero silence")
			}
			return nil
		})
		if err != nil || calls != 2*(n/hopSize+1) {
			t.Fatalf("%d samples: %d callbacks, %v", n, calls, err)
		}
	}
	stop := errors.New("stop")
	calls := 0
	err := Audio(bytes.NewReader(make([]byte, 8*window)), base.Model{}, func(_ string, _ []uint32) error { calls++; return stop })
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatal("audio callback did not stop")
	}
}

func TestVideoStillAndMotion(t *testing.T) {
	dark := bytes.Repeat([]byte{16}, picture.FrameBytes)
	white := bytes.Repeat([]byte{235}, picture.FrameBytes)
	for i := width * height; i < len(dark); i++ {
		dark[i] = 128
		white[i] = 128
	}
	readers := []io.Reader{bytes.NewReader(dark)}
	for range StillInterval {
		readers = append(readers, bytes.NewReader(white))
	}
	m := base.Model{Contrast: .75, Persistence: .75}
	count := make(map[string]int)
	var first, latest []uint32
	err := Video(iotest.DataErrReader(io.MultiReader(readers...)), m, func(kind string, ids []uint32) error {
		switch kind {
		case "video":
			checkIDs(t, ids, picture.Tiles)
			if count["video"] == 0 {
				first = ids
			}
			latest = ids
		case "motion":
			checkIDs(t, ids, 1)
			const high = million.Count - 1
			switch count["motion"] {
			case 0:
				if !slices.Equal(ids, []uint32{0, 0, high, 0, 0, 0, 0, 0}) {
					t.Fatal("first motion")
				}
			case 1:
				if !slices.Equal(ids, []uint32{high, 0, 0, high, high, high, high, 0}) {
					t.Fatal("rise")
				}
			default:
				if slices.Max(ids[4:]) != 0 {
					t.Fatal("residual motion")
				}
			}
		case "still":
			checkIDs(t, ids, picture.Tiles)
			if count["video"] != 1+count["still"]*StillInterval {
				t.Fatal("still cadence")
			}
			if count["still"] == 0 && !slices.Equal(first, ids) {
				t.Fatal("first still")
			}
			if count["still"] == 1 {
				f, err := picture.New(m)
				if err != nil {
					t.Fatal(err)
				}
				words, err := f.Analyze(white)
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(flatten(words[:]), ids) || slices.Equal(latest, ids) {
					t.Fatal("still history was not independent")
				}
			}
		default:
			t.Fatal("unexpected modality")
		}
		count[kind]++
		return nil
	})
	if err != nil || count["still"] != 2 || count["video"] != StillInterval+1 || count["motion"] != StillInterval+1 {
		t.Fatalf("%v %v", count, err)
	}
}

func TestRejectInvalid(t *testing.T) {
	emit := func(string, []uint32) error { t.Fatal("invalid input emitted data"); return nil }
	for _, fn := range []func(io.Reader, base.Model, func(string, []uint32) error) error{Audio, Video} {
		if fn(nil, base.Model{}, emit) == nil || fn(bytes.NewReader(nil), base.Model{}, nil) == nil ||
			fn(bytes.NewReader(nil), base.Model{}, emit) == nil ||
			fn(bytes.NewReader(nil), base.Model{Contrast: 1}, emit) == nil {
			t.Fatal("invalid input accepted")
		}
		if !errors.Is(fn(bytes.NewReader([]byte{0}), base.Model{}, emit), io.ErrUnexpectedEOF) {
			t.Fatal("truncation not detected")
		}
	}
	stop := errors.New("stop")
	calls := 0
	err := Video(bytes.NewReader(make([]byte, picture.FrameBytes)), base.Model{}, func(_ string, _ []uint32) error { calls++; return stop })
	if !errors.Is(err, stop) || calls != 1 {
		t.Fatal("video callback did not stop")
	}
}
