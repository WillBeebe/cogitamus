package spectral

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"testing"
	"testing/iotest"

	"github.com/WillBeebe/fari/wire/million"
)

func testStereo(n int) []byte {
	b := make([]byte, n*8)
	for i := range n {
		l := float32(i*43%257-128) / 128
		r := float32(i*109%113-56) / 64
		binary.LittleEndian.PutUint32(b[8*i:], math.Float32bits(l))
		binary.LittleEndian.PutUint32(b[8*i+4:], math.Float32bits(r))
	}
	return b
}

func TestAnalyzeReference(t *testing.T) {
	// Independent NumPy rfft reference. Includes leading and trailing padding,
	// a full window and a final partial hop with different stereo channels.
	data := testStereo(2309)
	want := []million.Word{
		{857373, 706867, 697299, 996755, 588880, 568074, 728297, 706865},
		{867273, 696463, 626499, 996154, 568879, 548073, 718197, 706865},
		{867274, 686463, 596299, 995954, 558979, 548073, 718197, 706865},
		{867274, 686463, 596299, 995954, 568979, 548073, 718197, 706865},
		{867273, 686463, 606799, 996660, 618879, 578073, 718297, 706865},
	}
	for name, r := range map[string]io.Reader{
		"contiguous":   bytes.NewReader(data),
		"fragmented":   iotest.OneByteReader(bytes.NewReader(data)),
		"data_and_eof": iotest.DataErrReader(bytes.NewReader(data)),
	} {
		t.Run(name, func(t *testing.T) {
			var got []million.Word
			err := Analyze(r, func(hop uint64, w million.Word) error {
				if hop != uint64(len(got)) {
					t.Fatalf("unexpected hop %d", hop)
				}
				got = append(got, w)
				return nil
			})
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("got %v, %v; want %v", got, err, want)
			}
		})
	}
}

func TestAnalyzeSilenceAndLength(t *testing.T) {
	for _, n := range []int{1, 511, 512, 513, 1023, 1024, 1025, 1536, 2047, 2048, 2049, 44100} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			calls := 0
			err := Analyze(bytes.NewReader(make([]byte, n*8)), func(hop uint64, w million.Word) error {
				if w != (million.Word{}) || hop != uint64(calls) {
					t.Fatalf("hop %d, silent input produced %v", hop, w)
				}
				calls++
				return nil
			})
			if err != nil || calls != n/512+1 {
				t.Fatalf("%d words, %v; want %d", calls, err, n/512+1)
			}
		})
	}
}

func TestAnalyzeRejectsBadPCM(t *testing.T) {
	ignore := func(uint64, million.Word) error { return nil }
	if err := Analyze(bytes.NewReader(nil), ignore); err == nil {
		t.Fatal("empty input accepted")
	}
	for i := 1; i < 8; i++ {
		r := bytes.NewReader(make([]byte, 1024*8+i))
		if err := Analyze(r, ignore); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("%d trailing bytes returned %v", i, err)
		}
	}
	for _, v := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		b := testStereo(1025)
		binary.LittleEndian.PutUint32(b[len(b)-4:], math.Float32bits(v))
		if err := Analyze(bytes.NewReader(b), ignore); err == nil {
			t.Fatalf("accepted %v in final right channel", v)
		}
	}
}

type failedBlock struct{ err error }

func (f failedBlock) Read(b []byte) (int, error) { clear(b); return len(b), f.err }

func TestAnalyzeStopsOnError(t *testing.T) {
	stop := errors.New("stop")
	r := bytes.NewReader(testStereo(4096))
	err := Analyze(r, func(hop uint64, w million.Word) error {
		if hop != 0 {
			t.Fatal("more callbacks after stop")
		}
		return stop
	})
	if !errors.Is(err, stop) || r.Len() != (4096-1024)*8 {
		t.Fatalf("error %v, %d unread bytes", err, r.Len())
	}
	err = Analyze(failedBlock{stop}, func(uint64, million.Word) error {
		t.Fatal("emitted a failed block")
		return nil
	})
	if !errors.Is(err, stop) {
		t.Fatalf("lost reader error: %v", err)
	}
}
