package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
)

const (
	frameBytes = vinyl.Width * vinyl.Height
	blockBytes = vinyl.Block * 2
)

func TestStreamOverlapAndLoss(t *testing.T) {
	song := make([]float64, 2*vinyl.Block)
	for i := range song {
		song[i] = .6 * math.Sin(2*math.Pi*440*float64(i)/vinyl.Rate)
	}
	var wav, gray, pcm, diag bytes.Buffer
	if err := vinyl.WriteWAV(&wav, song); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-simulate", "-wav", "-"}, &wav, &gray, io.Discard); err != nil {
		t.Fatal(err)
	}
	if gray.Len() != 2*frameBytes {
		t.Fatalf("got %d bytes of gray8", gray.Len())
	}
	// The first frame contains both blocks. Replace the next frame with a
	// blackout and extend it. Only the first missing block has another view.
	raw := append(gray.Bytes()[:frameBytes], make([]byte, 2*frameBytes)...)
	dir := t.TempDir()
	preview := filepath.Join(dir, "trace.gray")
	log := filepath.Join(dir, "notes.jsonl")
	args := []string{"-report", log, "-video-out", preview}
	if err := run(args, bytes.NewReader(raw), &pcm, &diag); err != nil {
		t.Fatal(err)
	}
	if pcm.Len() != 3*blockBytes || !bytes.Equal(pcm.Bytes()[2*blockBytes:], make([]byte, blockBytes)) ||
		!strings.Contains(diag.String(), "frames=3 tracked=1 played=2 silenced=1") {
		t.Fatalf("audio bytes=%d, %s", pcm.Len(), diag.String())
	}
	var errPower float64
	for i, want := range song {
		got := float64(int16(binary.LittleEndian.Uint16(pcm.Bytes()[i*2:]))) / 32768
		errPower += (got - want) * (got - want)
	}
	if rms := math.Sqrt(errPower / float64(len(song))); rms > .05 {
		t.Errorf("tone RMS error %g", rms)
	}
	data, err := os.ReadFile(preview)
	if err != nil || len(data) != len(raw) || bytes.Equal(data[:frameBytes], raw[:frameBytes]) ||
		!bytes.Equal(data[frameBytes:], raw[frameBytes:]) {
		t.Fatalf("bad trace overlay, err=%v", err)
	}
	reports, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(reports))
	for i, note := range []string{"A4", "A4", "—"} {
		var row blockReport
		if err := dec.Decode(&row); err != nil || row.Frame != i || row.StartMS != 20*i ||
			row.Note != note || row.Tracked != (i == 0) || row.Played != (i < 2) {
			t.Fatalf("bad report %d: %+v err=%v", i, row, err)
		}
	}
	if err := run(args, bytes.NewReader(raw), io.Discard, io.Discard); err == nil {
		t.Error("overwrote existing preview")
	}
}

func TestBadInputs(t *testing.T) {
	for _, args := range [][]string{
		{"-shift", "5"}, {"-seed-y", "NaN"}, {"-wav", "-"}, {"-simulate", "-report", "-"}, {"movie.mp4"},
	} {
		if err := run(args, bytes.NewReader(make([]byte, frameBytes)), io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	for _, n := range []int{0, 1, frameBytes + 1} {
		var out bytes.Buffer
		err := run(nil, bytes.NewReader(make([]byte, n)), &out, io.Discard)
		if err == nil || out.Len() != n/frameBytes*blockBytes {
			t.Errorf("input %d bytes, err=%v, output %d bytes", n, err, out.Len())
		}
	}
}

func TestSilentFFV1(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if testing.Short() || err != nil {
		t.Skip("full round trip requires FFmpeg")
	}
	var raw, direct, recovered bytes.Buffer
	raw.Grow(600 * frameBytes)
	if err := run([]string{"-simulate"}, nil, &raw, io.Discard); err != nil {
		t.Fatal(err)
	}
	if raw.Len() != 600*frameBytes {
		t.Fatalf("got %d frame bytes", raw.Len())
	}
	if err := run(nil, bytes.NewReader(raw.Bytes()), &direct, io.Discard); err != nil {
		t.Fatal(err)
	}
	clip := filepath.Join(t.TempDir(), "silent.mkv")
	encode := exec.Command(ffmpeg, "-nostdin", "-v", "error", "-f", "rawvideo", "-pixel_format", "gray",
		"-video_size", "640x80", "-framerate", "50", "-i", "pipe:0", "-an", "-c:v", "ffv1", clip)
	encode.Stdin = &raw
	if output, err := encode.CombinedOutput(); err != nil {
		t.Fatalf("encode: %v %s", err, output)
	}
	decode := exec.Command(ffmpeg, "-nostdin", "-v", "error", "-i", clip, "-map", "0:v:0", "-an",
		"-pix_fmt", "gray", "-f", "rawvideo", "pipe:1")
	decode.Stderr = os.Stderr
	raw.Reset()
	decode.Stdout = &raw
	if err := decode.Run(); err != nil {
		t.Fatal(err)
	}
	if err := run(nil, &raw, &recovered, io.Discard); err != nil {
		t.Fatal(err)
	}
	if direct.Len() != 600*blockBytes || !bytes.Equal(recovered.Bytes(), direct.Bytes()) {
		t.Fatal("PCM changed across the silent video round trip")
	}
	// Compare against the song only after both outputs are complete.
	truth := vinyl.Song(23, 12)
	var signal, noise float64
	for i, want := range truth {
		got := float64(int16(binary.LittleEndian.Uint16(recovered.Bytes()[2*i:]))) / 32768
		signal += want * want
		noise += (want - got) * (want - got)
	}
	snr := 10 * math.Log10(signal/noise)
	t.Logf("unaligned, unity-gain waveform SNR %.2f dB", snr)
	if !(snr > 15) {
		t.Fatal("low agreement with source")
	}
}
