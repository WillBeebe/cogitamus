package vinyl

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestSong(t *testing.T) {
	x := Song(2, 12)
	if len(x) != 12*Rate || x[0] != 0 || x[len(x)-1] != 0 {
		t.Fatal("song must span 12 seconds and taper at both ends")
	}
	if !slices.Equal(x, Song(2, 12)) || slices.Equal(x, Song(3, 12)) {
		t.Fatal("seed must determine the score")
	}
	var peak float64
	for _, s := range x {
		peak = max(peak, math.Abs(s))
	}
	if !(math.Abs(peak-.8) < 1e-12) {
		t.Fatalf("peak %g", peak)
	}
	voiced := 0
	notes := map[string]bool{}
	for window := range slices.Chunk(x, Block) {
		if name := Note(window); name != "—" {
			notes[name] = true
			voiced++
		}
	}
	if len(notes) < 5 || voiced < 95*len(x)/(100*Block) {
		t.Fatalf("%d pitched blocks, notes %v", voiced, notes)
	}
}

func TestNote(t *testing.T) {
	x := make([]float64, Block)
	if Note(nil) != "—" || Note(x) != "—" {
		t.Fatal("pitch reported on missing or silent input")
	}
	rng := rand.New(rand.NewPCG(222, 0))
	for i := range x {
		x[i] = rng.Float64() - .5
	}
	if Note(x) != "—" {
		t.Fatal("pitch reported on white noise")
	}
	for freq, want := range map[float64]string{164.81: "E3", 261.63: "C4", 369.99: "F#4", 440: "A4", 987.77: "B5"} {
		for i := range x {
			p := 2 * math.Pi * freq * float64(i) / Rate
			x[i] = .2 + .5*math.Sin(p) + .15*math.Sin(2*p)
		}
		if got := Note(x); got != want {
			t.Errorf("Note(%g Hz) = %q, want %q", freq, got, want)
		}
	}
}

func TestWAVRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteWAV(&buf, []float64{-4, -1, 0, .25, .5, 1, 4}); err != nil {
		t.Fatal(err)
	}
	y, err := ReadWAV(&buf)
	if err != nil {
		t.Fatal(err)
	}
	const top = 32767.0 / 32768
	if !slices.Equal(y, []float64{-1, -1, 0, .25, .5, top, top}) {
		t.Fatal(y)
	}
	if WriteWAV(io.Discard, []float64{math.NaN()}) == nil {
		t.Fatal("accepted NaN")
	}
}

// Stereo 48 kHz with an odd-sized metadata chunk, a 440 Hz tone in the left
// channel and a 12 kHz tone on the right that would fold to 4 kHz unfiltered.
func TestWAVConversion(t *testing.T) {
	const frames = 4800
	wav := make([]byte, 54+4*frames)
	le := binary.LittleEndian
	copy(wav, "RIFF")
	le.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEJUNK")
	le.PutUint32(wav[16:], 1)
	copy(wav[22:], "fmt ")
	le.PutUint32(wav[26:], 16)
	le.PutUint16(wav[30:], 1)
	le.PutUint16(wav[32:], 2)
	le.PutUint32(wav[34:], 48000)
	le.PutUint32(wav[38:], 48000*4)
	le.PutUint16(wav[42:], 4)
	le.PutUint16(wav[44:], 16)
	copy(wav[46:], "data")
	le.PutUint32(wav[50:], 4*frames)
	for i := range frames {
		p := 2 * math.Pi * float64(i) / 48000
		le.PutUint16(wav[54+4*i:], uint16(int16(16384*math.Sin(440*p))))
		le.PutUint16(wav[56+4*i:], uint16(int16(16384*math.Sin(12000*p))))
	}
	y, err := ReadWAV(bytes.NewReader(wav))
	if err != nil || len(y) != Rate/10 {
		t.Fatalf("read %d samples, error %v", len(y), err)
	}
	for i := 16; i < len(y)-16; i++ {
		want := .25 * math.Sin(2*math.Pi*440*float64(i)/Rate)
		if math.Abs(y[i]-want) > .003 {
			t.Fatalf("sample %d = %g, want %g", i, y[i], want)
		}
	}
}

func TestWAVRejectsMalformedInput(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteWAV(&buf, []float64{.1, .2}); err != nil {
		t.Fatal(err)
	}
	x := buf.Bytes()
	if _, err := ReadWAV(bytes.NewReader(x[:len(x)-1])); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated data: %v", err)
	}
	for _, offset := range []int{0, 4, 8, 16, 20, 22, 24, 28, 32, 34, 36, 40} {
		bad := bytes.Clone(x)
		bad[offset] ^= 0xff
		if _, err := ReadWAV(bytes.NewReader(bad)); err == nil {
			t.Fatalf("accepted corrupt field at byte %d", offset)
		}
	}
	binary.LittleEndian.PutUint32(x[4:], math.MaxUint32)
	if _, err := ReadWAV(bytes.NewReader(x)); err == nil {
		t.Fatal("accepted oversized RIFF")
	}
}
