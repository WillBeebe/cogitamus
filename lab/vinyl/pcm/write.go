// Package pcm serializes a mono waveform without any music or vision dependencies.
package pcm

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"math"
)

// WriteWAV emits mono PCM16 at the specified sample rate. Samples outside [-1, 1] saturate.
func WriteWAV(w io.Writer, samples []float64, rate uint32) error {
	if rate == 0 || rate > math.MaxUint32/2 {
		return errors.New("invalid sample rate")
	}
	if len(samples) > (math.MaxUint32-36)/2 {
		return errors.New("audio exceeds RIFF length")
	}
	size := uint32(len(samples) * 2)
	le := binary.LittleEndian
	var h [44]byte
	copy(h[:], "RIFF")
	le.PutUint32(h[4:], 36+size)
	copy(h[8:], "WAVEfmt ")
	le.PutUint32(h[16:], 16)
	le.PutUint16(h[20:], 1)
	le.PutUint16(h[22:], 1)
	le.PutUint32(h[24:], rate)
	le.PutUint32(h[28:], rate*2)
	le.PutUint16(h[32:], 2)
	le.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	le.PutUint32(h[40:], size)
	buf := bufio.NewWriter(w)
	if _, err := buf.Write(h[:]); err != nil {
		return err
	}
	var b [2]byte
	for _, s := range samples {
		if math.IsNaN(s) || math.IsInf(s, 0) {
			return errors.New("non-finite audio sample")
		}
		value := int16(max(-32768, min(32767, math.Round(s*32768))))
		le.PutUint16(b[:], uint16(value))
		if _, err := buf.Write(b[:]); err != nil {
			return err
		}
	}
	return buf.Flush()
}
