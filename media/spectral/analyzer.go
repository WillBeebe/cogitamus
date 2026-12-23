// Package spectral encodes 44.1 kHz stereo audio as eight-glyph Fari words.
package spectral

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/WillBeebe/fari/wire/million"
)

const hopSize = 512 // stereo sample frames

// Analyze reads headerless interleaved stereo float32 PCM in little-endian
// order. Hop indices begin at zero. Successive centers are 512 frames apart.
// The centered 2048-frame window needs 1024 frames of lookahead. Silence
// pads both ends, yielding floor(n/512)+1 words for n > 0 input frames.
//
// The callback runs synchronously. Input and callback errors stop analysis.
// A caller that needs an atomic result must discard earlier words on error.
func Analyze(r io.Reader, emit func(hop uint64, word million.Word) error) error {
	if r == nil || emit == nil {
		return errors.New("spectral: reader and callback are required")
	}
	s := newSpectrum()
	var window [fftWidth * 2]float32
	var raw [fftWidth * 4]byte // first read fills the right half of the window
	ahead, need, eof := 0, fftWidth/2, false
	for hop := uint64(0); ; hop++ {
		tail := window[len(window)-2*need:]
		clear(tail)
		if !eof {
			n, done, err := readStereo(r, raw[:8*need], tail)
			if err != nil {
				return fmt.Errorf("spectral: hop %d: %w", hop, err)
			}
			if hop == 0 && n == 0 {
				return errors.New("spectral: empty PCM stream")
			}
			ahead += n
			eof = done
		}
		levels := s.measure(&window)
		var word million.Word
		for j := range word {
			id, err := million.EncodeBands([3]float64(levels[3*j : 3*j+3]))
			if err != nil {
				return fmt.Errorf("spectral: hop %d: %w", hop, err)
			}
			word[j] = id
		}
		if err := emit(hop, word); err != nil {
			return err
		}
		// A hop centered exactly at EOF is part of the format.
		if ahead < hopSize {
			return nil
		}
		ahead -= hopSize
		need = hopSize
		copy(window[:], window[2*hopSize:])
	}
}

// Read one group at a time, retaining a terminal error even if the reader
// returns it together with a complete block. Only a clean EOF allows padding.
func readStereo(r io.Reader, raw []byte, dst []float32) (frames int, eof bool, err error) {
	n, stalls := 0, 0
	for n < len(raw) {
		count, e := r.Read(raw[n:])
		n += count
		if e == io.EOF {
			eof = true
			break
		}
		if e != nil {
			return 0, false, e
		}
		if count == 0 {
			stalls++
			if stalls == 100 {
				return 0, false, io.ErrNoProgress
			}
		} else {
			stalls = 0
		}
	}
	if n%8 != 0 {
		return 0, false, fmt.Errorf("partial stereo frame: %w", io.ErrUnexpectedEOF)
	}
	for i := 0; i < n/4; i++ {
		v := math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return 0, false, errors.New("non-finite PCM sample")
		}
		dst[i] = v
	}
	return n / 8, eof, nil
}
