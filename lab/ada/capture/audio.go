package capture

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	// CanonicalSampleRate is the normalized PCM16 WAV sample rate (16 kHz mono).
	CanonicalSampleRate = 16000
	// WAVHeaderBytes is the exact byte length of a canonical RIFF/WAVE PCM16 header.
	WAVHeaderBytes = 44
	// DefaultMaxWAVBytes is the default upper bound for canonical WAV validation (2 MiB).
	DefaultMaxWAVBytes = 2 * 1024 * 1024
	// maxComparableWAVBytes bounds EqualPCM16WAV validation (8 MiB, >4 minutes at 16 kHz).
	maxComparableWAVBytes = 8 * 1024 * 1024

	// OnsetMarginMS is the pre-speech onset margin preserved by TrimSlice (220 ms).
	OnsetMarginMS = 220
	// ReleaseTailMS is the post-speech release tail preserved by TrimSlice (160 ms).
	ReleaseTailMS = 160

	sincZeroCrossings = 12
)

// TrimSlice returns a freshly copied slice of samples preserving OnsetMarginMS (220 ms)
// before firstVoicedSample and ReleaseTailMS (160 ms) after lastVoicedSample, clamped
// to [0, len(samples)]. The half-open interval [firstVoicedSample, lastVoicedSample)
// uses standard Go slice indexing. The caller's backing slice is never mutated or aliased.
func TrimSlice(samples []float32, sampleRate int, firstVoicedSample, lastVoicedSample int) []float32 {
	if len(samples) == 0 || sampleRate <= 0 {
		return nil
	}
	if firstVoicedSample < 0 {
		firstVoicedSample = 0
	}
	if firstVoicedSample > len(samples) {
		firstVoicedSample = len(samples)
	}
	if lastVoicedSample < firstVoicedSample {
		return nil
	}
	if lastVoicedSample > len(samples) {
		lastVoicedSample = len(samples)
	}

	onsetSamples := (OnsetMarginMS * sampleRate) / 1000
	releaseSamples := (ReleaseTailMS * sampleRate) / 1000

	start := firstVoicedSample - onsetSamples
	if start < 0 {
		start = 0
	}
	end := lastVoicedSample + releaseSamples
	if end > len(samples) {
		end = len(samples)
	}
	if end <= start {
		return nil
	}

	out := make([]float32, end-start)
	copy(out, samples[start:end])
	return out
}

func gcdInt(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func sincBlackmanWeight(x, cutoff, radius, invTwoRadius float64) float64 {
	if math.Abs(x) > radius {
		return 0
	}
	u := x * cutoff
	var s float64
	if math.Abs(u) < 1e-12 {
		s = 1.0
	} else {
		pu := math.Pi * u
		s = math.Sin(pu) / pu
	}
	t := (x + radius) * invTwoRadius
	w := 0.42 - 0.5*math.Cos(2.0*math.Pi*t) + 0.08*math.Cos(4.0*math.Pi*t)
	return s * w
}

// ResampleSinc deterministically resamples samples from srcRate to dstRate using
// a Blackman-windowed sinc filter. Supports 44100 Hz, 48000 Hz, and 16000 Hz (and
// any positive rates). When srcRate == dstRate, returns an exact copied slice.
func ResampleSinc(samples []float32, srcRate, dstRate int) []float32 {
	if len(samples) == 0 || srcRate <= 0 || dstRate <= 0 {
		return nil
	}
	if srcRate == dstRate {
		out := make([]float32, len(samples))
		copy(out, samples)
		return out
	}

	outLen := int(math.Round(float64(len(samples)) * float64(dstRate) / float64(srcRate)))
	if outLen <= 0 {
		return nil
	}

	cutoff := float64(dstRate) / float64(srcRate)
	if cutoff > 1.0 {
		cutoff = 1.0
	}
	radius := float64(sincZeroCrossings) / cutoff
	invTwoRadius := 1.0 / (2.0 * radius)
	out := make([]float32, outLen)
	n := len(samples)

	// Use exact rational polyphase precomputation when phase count is bounded
	// (e.g. 48000->16000 has 1 phase; 44100->16000 has 160 phases).
	g := gcdInt(srcRate, dstRate)
	up := dstRate / g
	down := srcRate / g
	if up <= 1024 {
		type phaseKernel struct {
			baseOffset int
			kMin       int
			weights    []float64
			invWsum    float64
		}
		phases := make([]phaseKernel, up)
		for p := 0; p < up; p++ {
			baseOffset := (p * down) / up
			frac := float64((p*down)%up) / float64(up)
			kMin := int(math.Floor(frac - radius))
			kMax := int(math.Ceil(frac + radius))
			weights := make([]float64, kMax-kMin+1)
			var wsum float64
			for k := kMin; k <= kMax; k++ {
				x := float64(k) - frac
				w := sincBlackmanWeight(x, cutoff, radius, invTwoRadius)
				weights[k-kMin] = w
				wsum += w
			}
			var invWsum float64
			if math.Abs(wsum) > 1e-12 {
				invWsum = 1.0 / wsum
			}
			phases[p] = phaseKernel{
				baseOffset: baseOffset,
				kMin:       kMin,
				weights:    weights,
				invWsum:    invWsum,
			}
		}

		for i := 0; i < outLen; i++ {
			q := i / up
			p := i % up
			ph := &phases[p]
			base := q*down + ph.baseOffset + ph.kMin
			if base >= 0 && base+len(ph.weights) <= n {
				var sum float64
				for idx, w := range ph.weights {
					sum += float64(samples[base+idx]) * w
				}
				out[i] = float32(sum * ph.invWsum)
				continue
			}
			var sum, wsum float64
			for idx, w := range ph.weights {
				j := base + idx
				if j < 0 || j >= n {
					continue
				}
				sum += float64(samples[j]) * w
				wsum += w
			}
			if math.Abs(wsum) > 1e-12 {
				out[i] = float32(sum / wsum)
			}
		}
		return out
	}

	step := float64(srcRate) / float64(dstRate)
	for i := 0; i < outLen; i++ {
		center := float64(i) * step
		jStart := int(math.Floor(center - radius))
		if jStart < 0 {
			jStart = 0
		}
		jEnd := int(math.Ceil(center + radius))
		if jEnd >= n {
			jEnd = n - 1
		}

		var sum, wsum float64
		for j := jStart; j <= jEnd; j++ {
			x := float64(j) - center
			k := sincBlackmanWeight(x, cutoff, radius, invTwoRadius)
			if k == 0 {
				continue
			}
			sum += float64(samples[j]) * k
			wsum += k
		}

		if math.Abs(wsum) > 1e-12 {
			out[i] = float32(sum / wsum)
		}
	}

	return out
}

// EncodeWAVPCM16 encodes float32 samples into a canonical 16 kHz mono PCM16 RIFF/WAVE buffer.
func EncodeWAVPCM16(samples []float32, sampleRate int) ([]byte, error) {
	if sampleRate != CanonicalSampleRate {
		return nil, fmt.Errorf("non-canonical sample rate %d: want %d", sampleRate, CanonicalSampleRate)
	}
	dataSize64 := int64(len(samples)) * 2
	if dataSize64 < 0 || dataSize64 > math.MaxUint32-36 {
		return nil, fmt.Errorf("audio length %d exceeds WAV size limits", len(samples))
	}
	dataSize := uint32(dataSize64)
	totalSize := WAVHeaderBytes + int(dataSize)
	buf := make([]byte, totalSize)

	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)                          // PCM fmt subchunk size
	binary.LittleEndian.PutUint16(buf[20:22], 1)                           // AudioFormat = 1 (PCM)
	binary.LittleEndian.PutUint16(buf[22:24], 1)                           // NumChannels = 1 (mono)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(CanonicalSampleRate)) // SampleRate = 16000
	binary.LittleEndian.PutUint32(buf[28:32], uint32(CanonicalSampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)  // BlockAlign = 2 bytes
	binary.LittleEndian.PutUint16(buf[34:36], 16) // BitsPerSample = 16
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)

	offset := WAVHeaderBytes
	for i, s := range samples {
		v := float64(s)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("invalid non-finite sample at index %d", i)
		}
		var q int16
		switch {
		case v >= 1.0:
			q = 32767
		case v <= -1.0:
			q = -32768
		default:
			q = int16(math.Round(v * 32767.0))
		}
		binary.LittleEndian.PutUint16(buf[offset:offset+2], uint16(q))
		offset += 2
	}

	return buf, nil
}

func validateCanonicalWAVHeader(wav []byte, maxBytes int) (int, error) {
	if maxBytes <= 0 {
		return 0, errors.New("maxBytes must be positive")
	}
	if len(wav) > maxBytes {
		return 0, fmt.Errorf("wav size %d exceeds maxBytes %d", len(wav), maxBytes)
	}
	if len(wav) < WAVHeaderBytes {
		return 0, fmt.Errorf("wav size %d shorter than canonical header (%d)", len(wav), WAVHeaderBytes)
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return 0, errors.New("invalid RIFF/WAVE signature")
	}
	chunkSize := binary.LittleEndian.Uint32(wav[4:8])
	if uint64(chunkSize) != uint64(len(wav)-8) {
		return 0, fmt.Errorf("RIFF chunk size %d does not match buffer length %d", chunkSize, len(wav)-8)
	}
	if string(wav[12:16]) != "fmt " {
		return 0, errors.New("missing canonical fmt chunk")
	}
	subchunk1Size := binary.LittleEndian.Uint32(wav[16:20])
	if subchunk1Size != 16 {
		return 0, fmt.Errorf("non-canonical fmt chunk size %d: want 16", subchunk1Size)
	}
	audioFormat := binary.LittleEndian.Uint16(wav[20:22])
	if audioFormat != 1 {
		return 0, fmt.Errorf("unsupported audio format %d: want 1 (PCM)", audioFormat)
	}
	numChannels := binary.LittleEndian.Uint16(wav[22:24])
	if numChannels != 1 {
		return 0, fmt.Errorf("unsupported channel count %d: want 1 (mono)", numChannels)
	}
	sampleRate := binary.LittleEndian.Uint32(wav[24:28])
	if sampleRate != CanonicalSampleRate {
		return 0, fmt.Errorf("unsupported sample rate %d: want %d", sampleRate, CanonicalSampleRate)
	}
	byteRate := binary.LittleEndian.Uint32(wav[28:32])
	if byteRate != CanonicalSampleRate*2 {
		return 0, fmt.Errorf("invalid byte rate %d: want %d", byteRate, CanonicalSampleRate*2)
	}
	blockAlign := binary.LittleEndian.Uint16(wav[32:34])
	if blockAlign != 2 {
		return 0, fmt.Errorf("invalid block align %d: want 2", blockAlign)
	}
	bitsPerSample := binary.LittleEndian.Uint16(wav[34:36])
	if bitsPerSample != 16 {
		return 0, fmt.Errorf("unsupported bits per sample %d: want 16", bitsPerSample)
	}
	if string(wav[36:40]) != "data" {
		return 0, errors.New("missing canonical data chunk")
	}
	dataSize := binary.LittleEndian.Uint32(wav[40:44])
	if uint64(dataSize) != uint64(len(wav)-WAVHeaderBytes) {
		return 0, fmt.Errorf("data size %d does not match payload length %d", dataSize, len(wav)-WAVHeaderBytes)
	}
	if dataSize%2 != 0 {
		return 0, fmt.Errorf("odd PCM16 data size %d", dataSize)
	}
	return int(dataSize / 2), nil
}

// DecodeAndValidateWAVPCM16 strictly validates a canonical 16 kHz mono PCM16 RIFF/WAVE
// buffer within maxBytes and returns the decoded int16 PCM samples and sample rate (16000).
func DecodeAndValidateWAVPCM16(wav []byte, maxBytes int) ([]int16, int, error) {
	numSamples, err := validateCanonicalWAVHeader(wav, maxBytes)
	if err != nil {
		return nil, 0, err
	}
	pcm := make([]int16, numSamples)
	offset := WAVHeaderBytes
	for i := 0; i < numSamples; i++ {
		pcm[i] = int16(binary.LittleEndian.Uint16(wav[offset : offset+2]))
		offset += 2
	}
	return pcm, CanonicalSampleRate, nil
}

// EqualPCM16WAV compares two WAV buffers byte-for-byte in RAM after strictly validating
// that both are canonical 16 kHz mono PCM16 RIFF/WAVE payloads with matching metadata
// and length. Never uses transcript similarity.
func EqualPCM16WAV(a, b []byte) bool {
	if len(a) != len(b) || len(a) < WAVHeaderBytes || len(a) > maxComparableWAVBytes {
		return false
	}
	if _, err := validateCanonicalWAVHeader(a, maxComparableWAVBytes); err != nil {
		return false
	}
	if _, err := validateCanonicalWAVHeader(b, maxComparableWAVBytes); err != nil {
		return false
	}
	return bytes.Equal(a, b)
}

// BuildCanonicalWAV runs the pure snapshot pipeline shared identically by both
// speculative previews and final turn submissions:
// copy -> deterministic sinc resample to 16 kHz -> canonical mono PCM16 WAV.
func BuildCanonicalWAV(slice []float32, srcRate int) ([]byte, error) {
	if srcRate <= 0 {
		return nil, fmt.Errorf("invalid source sample rate %d", srcRate)
	}
	copied := make([]float32, len(slice))
	copy(copied, slice)
	resampled := ResampleSinc(copied, srcRate, CanonicalSampleRate)
	return EncodeWAVPCM16(resampled, CanonicalSampleRate)
}
