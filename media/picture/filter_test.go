package picture

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"math"
	"testing"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/fari/wire/million"
)

func picturePattern(k int) []byte {
	f := make([]byte, FrameBytes)
	for i := range f {
		x, y := i%width, i/width
		f[i] = byte((x*3 + y*5 + (x/43)*(y/17) + k*(3+x%25)) % 256)
	}
	return f
}

func newPictureTestFilter(t testing.TB) *Filter {
	t.Helper()
	f, err := New(base.Model{Contrast: .694810, Persistence: .980004})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func wordDigest(t *testing.T, w Words) string {
	t.Helper()
	h := sha256.New()
	for _, v := range w {
		b, err := v.Pack()
		if err != nil {
			t.Fatal(err)
		}
		h.Write(b[:])
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func TestPictureReference(t *testing.T) {
	// Four synthetic frames from the original scalar-parameter implementation
	// at 1,000,000 levels. Digests cover the entire output and every packed ID.
	refs := []struct{ frame, words string }{
		{"aa711f62c2c84b91e02963eb1160e27a10cced580cc128c0934f5fba35e1ee9e", "5435ba5ef80e6fbc5e2835d4c196112bf0557fe04b13a1abc16ae39b166b3022"},
		{"89b8ca4700829d0a8f15c5c1a09ab46a44e0d93b082849ac09f194f7c1469b00", "616b27238ad960262fbc975d71af00dfac68a72d25745c24ed7ef0bb290bbc6b"},
		{"bf5e9bb7b57657fd162749fbb405b9720c300b0a5f089e747d13ae2341eade72", "d609f97b0fe013435e427df4cd8a854b772d6abf9e0d1d5b2970106107c7b8e1"},
		{"3e62fde4b5447cec0c2f4fe343104c285d8ec53cb93f8c6f9ec59100bd9dd790", "32025d78764d6860892edca20d92de2adb05204945ea915cf67fdb39edfb9226"},
	}
	full, mixed := newPictureTestFilter(t), newPictureTestFilter(t)
	dst := make([]byte, FrameBytes)
	for k, ref := range refs {
		src := picturePattern(k)
		original := bytes.Clone(src)
		w, err := full.Apply(src, dst)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(src, original) || !bytes.Equal(src[pixels:], dst[pixels:]) {
			t.Fatalf("frame %d: input or chroma changed", k)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(dst)); got != ref.frame {
			t.Fatalf("frame %d: output digest %s", k, got)
		}
		if got := wordDigest(t, w); got != ref.words {
			t.Fatalf("frame %d: word digest %s", k, got)
		}
		var shadow Words
		if k%2 == 0 {
			shadow, err = mixed.Analyze(src)
			if !bytes.Equal(src, original) {
				t.Fatal("analysis changed input")
			}
			if k == 0 && mixed.work != nil {
				t.Fatal("analysis allocated rendering buffers")
			}
		} else {
			shadow, err = mixed.Apply(src, src)
			if !bytes.Equal(src, dst) {
				t.Fatalf("frame %d: in-place rendering differed after analysis", k)
			}
		}
		if err != nil || shadow != w {
			t.Fatalf("frame %d: sequential state mismatch, %v", k, err)
		}
		// The filter must own its own copy of previous source luma.
		clear(src)
	}
}

func TestPictureLevelsAndBorders(t *testing.T) {
	f, err := New(base.Model{})
	if err != nil {
		t.Fatal(err)
	}
	frame := bytes.Repeat([]byte{128}, FrameBytes)
	for y := range height {
		for x := range width {
			if x < side {
				frame[y*width+x] = 16
			}
			if x >= width-side {
				frame[y*width+x] = 235
			}
		}
	}
	dst := make([]byte, FrameBytes)
	w, err := f.Apply(frame, dst)
	if err != nil {
		t.Fatal(err)
	}
	for i, g := range w {
		want := million.Word{250000, 250000, 250000, 749999, 250000, 250000, 250000, 250000}
		switch i % tilesX {
		case 0:
			want[0] = 749999
		case tilesX - 1:
			want[1] = 749999
		}
		if g != want {
			t.Fatalf("tile %d: got %v, expected %v", i, g, want)
		}
	}
	if dst[0] != 16 || dst[pixels-1] != 235 || dst[width/2] <= 128 {
		t.Fatal("unexpected black, white or midtone response")
	}
}

func TestPictureInvalid(t *testing.T) {
	for _, v := range []float64{-1, 1.01, math.Inf(1), math.NaN()} {
		if _, err := New(base.Model{Contrast: v}); err == nil {
			t.Errorf("accepted contrast %v", v)
		}
		if _, err := New(base.Model{Persistence: v}); err == nil {
			t.Errorf("accepted persistence %v", v)
		}
	}
	if _, err := New(base.Model{Contrast: 1}); err == nil {
		t.Fatal("accepted unit contrast")
	}
	f := newPictureTestFilter(t)
	good := make([]byte, FrameBytes)
	for _, bad := range [][]byte{nil, good[:FrameBytes-1], make([]byte, FrameBytes+1)} {
		if _, e := f.Analyze(bad); e == nil {
			t.Fatal("accepted malformed input")
		}
		if _, e := f.Apply(good, bad); e == nil {
			t.Fatal("accepted malformed output")
		}
		if _, e := f.Apply(bad, good); e == nil {
			t.Fatal("accepted malformed input")
		}
	}
	if f.step != 0 {
		t.Fatal("validation advanced the history")
	}
	for _, invalid := range []*Filter{nil, {}} {
		if _, e := invalid.Analyze(good); e == nil {
			t.Fatal("accepted uninitialized filter")
		}
	}
}

func BenchmarkPicture(b *testing.B) {
	for _, draw := range []bool{false, true} {
		b.Run(map[bool]string{true: "Apply", false: "Analyze"}[draw], func(b *testing.B) {
			f := newPictureTestFilter(b)
			frames := [2][]byte{picturePattern(1), picturePattern(2)}
			dst := make([]byte, FrameBytes)
			step := func(i int) error {
				if draw {
					_, e := f.Apply(frames[i%2], dst)
					return e
				}
				_, e := f.Analyze(frames[i%2])
				return e
			}
			if err := step(0); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			i := 1
			for b.Loop() {
				if err := step(i); err != nil {
					b.Fatal(err)
				}
				i++
			}
		})
	}
}
