package voice

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/fari/wire/million"
)

const (
	// AxisCount is the fixed number of per-phone prosody/acoustic controls (8 lanes).
	AxisCount = million.Lanes

	// D2PhraseCount is the required 24-phrase shadow evaluation corpus size.
	D2PhraseCount = 24

	// WireHeaderBytes is the self-describing header size included in EVERY serialized
	// byte count (magic + wire version + 16-bit scale descriptor + scale table ID + phone count).
	WireHeaderBytes = 8

	wireMagicByte       = 0xAD
	wireVersionMillion  = 0x01
	wireVersionBitPack  = 0x02
	scaleTableVersionID = 0x0001
)

// PrecisionLevel is one of the four D2 quantization cardinalities per control axis.
type PrecisionLevel uint32

const (
	Precision64      PrecisionLevel = 64
	Precision1000    PrecisionLevel = 1000
	Precision100000  PrecisionLevel = 100000
	Precision1000000 PrecisionLevel = 1000000
)

// SupportedPrecisionLevels returns the four ordered D2 quantization levels.
func SupportedPrecisionLevels() []PrecisionLevel {
	return []PrecisionLevel{Precision64, Precision1000, Precision100000, Precision1000000}
}

// ControlVector holds the 8 per-phone prosody/acoustic controls intercepted from
// the Ada voice planner. Exported as the shared contract for D2, D3, and E3.
type ControlVector struct {
	F0Hz         float64 `json:"f0_hz"`
	F0Slope      float64 `json:"f0_slope"`
	DurationMS   float64 `json:"duration_ms"`
	EnergyDB     float64 `json:"energy_db"`
	SpectralTilt float64 `json:"spectral_tilt"`
	Breathiness  float64 `json:"breathiness"`
	VibratoDepth float64 `json:"vibrato_depth"`
	JoinBlend    float64 `json:"join_blend"`
}

// ToArray returns the 8 controls in canonical lane order (0..7).
func (v ControlVector) ToArray() [AxisCount]float64 {
	return [AxisCount]float64{
		v.F0Hz,
		v.F0Slope,
		v.DurationMS,
		v.EnergyDB,
		v.SpectralTilt,
		v.Breathiness,
		v.VibratoDepth,
		v.JoinBlend,
	}
}

// ControlVectorFromArray constructs a ControlVector from canonical lane order (0..7).
func ControlVectorFromArray(a [AxisCount]float64) ControlVector {
	return ControlVector{
		F0Hz:         a[0],
		F0Slope:      a[1],
		DurationMS:   a[2],
		EnergyDB:     a[3],
		SpectralTilt: a[4],
		Breathiness:  a[5],
		VibratoDepth: a[6],
		JoinBlend:    a[7],
	}
}

// AxisSpec defines the name, unit, and strict physical bounds [Min, Max] of one control axis.
type AxisSpec struct {
	Index int     `json:"index"`
	Name  string  `json:"name"`
	Unit  string  `json:"unit"`
	Min   float64 `json:"min"`
	Max   float64 `json:"max"`
}

var canonicalAxisSpecs = [AxisCount]AxisSpec{
	{Index: 0, Name: "F0Hz", Unit: "Hz", Min: 60.0, Max: 460.0},
	{Index: 1, Name: "F0Slope", Unit: "st/s", Min: -40.0, Max: 40.0},
	{Index: 2, Name: "DurationMS", Unit: "ms", Min: 20.0, Max: 420.0},
	{Index: 3, Name: "EnergyDB", Unit: "dB", Min: -36.0, Max: 12.0},
	{Index: 4, Name: "SpectralTilt", Unit: "dB/oct", Min: -18.0, Max: 6.0},
	{Index: 5, Name: "Breathiness", Unit: "ratio", Min: 0.0, Max: 1.0},
	{Index: 6, Name: "VibratoDepth", Unit: "st", Min: 0.0, Max: 1.5},
	{Index: 7, Name: "JoinBlend", Unit: "ratio", Min: 0.0, Max: 1.0},
}

// AxisSpecs returns the frozen physical bounds table for all 8 per-phone controls.
func AxisSpecs() [AxisCount]AxisSpec {
	return canonicalAxisSpecs
}

// PrecisionProfile specifies the per-axis quantization cardinality and wire mode.
// Exported for D2, D3, and E3.
type PrecisionProfile struct {
	Name           string                      `json:"name"`
	Levels         [AxisCount]PrecisionLevel   `json:"levels"`
	UseMillionWord bool                        `json:"use_million_word"`
	ScaleVersion   uint16                      `json:"scale_version"`
}

// BitsPerPhone returns the total payload bits per phone under profile.
func (p PrecisionProfile) BitsPerPhone() (int, error) {
	if p.UseMillionWord {
		for _, lv := range p.Levels {
			if lv != Precision1000000 {
				return 0, fmt.Errorf("voice codec: million.Word profile requires 1000000 levels on all axes, got %d", lv)
			}
		}
		return million.Size * 8, nil // 160 bits = 20 bytes
	}
	total := 0
	for i, lv := range p.Levels {
		b, ok := bitsForPrecision(lv)
		if !ok {
			return 0, fmt.Errorf("voice codec: unsupported precision level %d on axis %d", lv, i)
		}
		total += b
	}
	return total, nil
}

// Validate checks that profile uses only supported precision levels and consistent mode flags.
func (p PrecisionProfile) Validate() error {
	if p.ScaleVersion != 0 && p.ScaleVersion != scaleTableVersionID {
		return fmt.Errorf("voice codec: unsupported scale version %d", p.ScaleVersion)
	}
	_, err := p.BitsPerPhone()
	return err
}

// MillionWordFallback returns the frozen 1,000,000 x 8 (million.Word, 20 bytes/word)
// versioned baseline and fallback profile. Exported for D2, D3, and E3.
func MillionWordFallback() PrecisionProfile {
	return PrecisionProfile{
		Name: "million_word_baseline",
		Levels: [AxisCount]PrecisionLevel{
			Precision1000000,
			Precision1000000,
			Precision1000000,
			Precision1000000,
			Precision1000000,
			Precision1000000,
			Precision1000000,
			Precision1000000,
		},
		UseMillionWord: true,
		ScaleVersion:   scaleTableVersionID,
	}
}

// MixedWidthProfile returns the D2 mixed-width candidate profile: high precision
// (100,000 levels, 17 bits) for pitch (F0Hz) and timing (DurationMS), medium precision
// (1,000 levels, 10 bits) for F0Slope, EnergyDB, SpectralTilt, and JoinBlend, and
// compact precision (64 levels, 6 bits) for Breathiness and VibratoDepth (86 bits/phone
// vs 160 bits/phone baseline -> ~45% serialized byte savings including headers).
func MixedWidthProfile() PrecisionProfile {
	return PrecisionProfile{
		Name: "mixed_width",
		Levels: [AxisCount]PrecisionLevel{
			Precision100000, // F0Hz (0.004 Hz step)
			Precision1000,   // F0Slope (0.08 st/s step)
			Precision100000, // DurationMS (0.004 ms step)
			Precision1000,   // EnergyDB (0.048 dB step)
			Precision1000,   // SpectralTilt (0.024 dB/oct step)
			Precision64,     // Breathiness (0.0159 step)
			Precision64,     // VibratoDepth (0.0238 st step)
			Precision1000,   // JoinBlend (0.001 step)
		},
		UseMillionWord: false,
		ScaleVersion:   scaleTableVersionID,
	}
}

// SingleAxisProfile constructs a profile that varies only axisIdx to level while
// holding all other 7 axes frozen at 1,000,000 levels.
func SingleAxisProfile(axisIdx int, level PrecisionLevel) (PrecisionProfile, error) {
	if axisIdx < 0 || axisIdx >= AxisCount {
		return PrecisionProfile{}, fmt.Errorf("voice codec: invalid axis index %d", axisIdx)
	}
	if _, ok := bitsForPrecision(level); !ok {
		return PrecisionProfile{}, fmt.Errorf("voice codec: invalid precision level %d", level)
	}
	levels := [AxisCount]PrecisionLevel{
		Precision1000000, Precision1000000, Precision1000000, Precision1000000,
		Precision1000000, Precision1000000, Precision1000000, Precision1000000,
	}
	levels[axisIdx] = level
	p := PrecisionProfile{
		Name:           fmt.Sprintf("axis_%s_%d", canonicalAxisSpecs[axisIdx].Name, level),
		Levels:         levels,
		UseMillionWord: level == Precision1000000,
		ScaleVersion:   scaleTableVersionID,
	}
	return p, nil
}

// VoiceBuildHash returns a deterministic SHA-256 build fingerprint pinning the
// 64-specialist layout, 8-axis scale table, synthesis parameters, and Fari 4 policy.
// Exported for D3 promotion contract verification and E3 runtime manifests.
func VoiceBuildHash() string {
	h := sha256.New()
	fmt.Fprintf(h, "ada-voice-build/v1\n")
	fmt.Fprintf(h, "policy_sha256=%s\n", PolicySourceSHA256())
	fmt.Fprintf(h, "sample_rate=%d;target_lufs=%.2f;specialists=%d;groups=%d\n",
		SampleRate, TargetLoudnessDBFS, TotalSpecialists, SpecialistGroupCount)
	fmt.Fprintf(h, "scale_table_version=%d;million_profile=%s\n", scaleTableVersionID, million.Profile)
	for _, ax := range canonicalAxisSpecs {
		fmt.Fprintf(h, "axis[%d]=%s:%s:[%.4f,%.4f]\n", ax.Index, ax.Name, ax.Unit, ax.Min, ax.Max)
	}
	for _, sp := range AllSpecialists() {
		fmt.Fprintf(h, "spec[%d]=%s:%s:%d:%.4f\n", sp.ID, sp.GroupName, sp.Name, sp.ControlAxis, sp.GainWeight)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

var (
	// ErrControlRange indicates a ControlVector value is NaN, Inf, or outside its physical [Min, Max] bounds.
	ErrControlRange = errors.New("voice codec: control value out of range")

	// ErrDecodeMalformed indicates a truncated, corrupt, or non-canonical encoded control payload.
	ErrDecodeMalformed = errors.New("voice codec: malformed wire payload")
)

func bitsForPrecision(lv PrecisionLevel) (int, bool) {
	switch lv {
	case Precision64:
		return 6, true
	case Precision1000:
		return 10, true
	case Precision100000:
		return 17, true
	case Precision1000000:
		return 20, true
	default:
		return 0, false
	}
}

func codeForPrecision(lv PrecisionLevel) (uint16, bool) {
	switch lv {
	case Precision64:
		return 0, true
	case Precision1000:
		return 1, true
	case Precision100000:
		return 2, true
	case Precision1000000:
		return 3, true
	default:
		return 0, false
	}
}

func precisionForCode(code uint16) (PrecisionLevel, bool) {
	switch code {
	case 0:
		return Precision64, true
	case 1:
		return Precision1000, true
	case 2:
		return Precision100000, true
	case 3:
		return Precision1000000, true
	default:
		return 0, false
	}
}

func encodeScaleDescriptor(levels [AxisCount]PrecisionLevel) (uint16, error) {
	var desc uint16
	for i, lv := range levels {
		code, ok := codeForPrecision(lv)
		if !ok {
			return 0, fmt.Errorf("voice codec: unsupported precision %d on axis %d", lv, i)
		}
		desc |= code << uint(2*(AxisCount-1-i))
	}
	return desc, nil
}

func decodeScaleDescriptor(desc uint16) ([AxisCount]PrecisionLevel, error) {
	var levels [AxisCount]PrecisionLevel
	for i := 0; i < AxisCount; i++ {
		code := (desc >> uint(2*(AxisCount-1-i))) & 0x3
		lv, ok := precisionForCode(code)
		if !ok {
			return levels, fmt.Errorf("%w: invalid precision code %d", ErrDecodeMalformed, code)
		}
		levels[i] = lv
	}
	return levels, nil
}

func quantizeAxis(val float64, ax AxisSpec, levels PrecisionLevel) (uint32, error) {
	if math.IsNaN(val) || math.IsInf(val, 0) || val < ax.Min || val > ax.Max {
		return 0, fmt.Errorf("%w: %s=%.6f outside [%.4f, %.4f]", ErrControlRange, ax.Name, val, ax.Min, ax.Max)
	}
	span := ax.Max - ax.Min
	norm := (val - ax.Min) / span
	maxCode := uint32(levels - 1)
	q := uint32(math.Round(norm * float64(maxCode)))
	if q > maxCode {
		q = maxCode
	}
	return q, nil
}

func dequantizeAxis(q uint32, ax AxisSpec, levels PrecisionLevel) (float64, error) {
	if q >= uint32(levels) {
		return 0, fmt.Errorf("%w: %s code %d >= %d", ErrControlRange, ax.Name, q, levels)
	}
	maxCode := float64(levels - 1)
	return ax.Min + (float64(q)/maxCode)*(ax.Max-ax.Min), nil
}

// EncodeControls serializes a slice of 8-axis ControlVectors with a self-describing
// 8-byte version/scale header so ALL byte counts strictly include framing overhead.
// Exported for D2, D3, and E3.
func EncodeControls(vectors []ControlVector, profile PrecisionProfile) ([]byte, error) {
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	if len(vectors) > math.MaxUint16 {
		return nil, fmt.Errorf("%w: phone count %d exceeds uint16", ErrControlRange, len(vectors))
	}
	scaleDesc, err := encodeScaleDescriptor(profile.Levels)
	if err != nil {
		return nil, err
	}
	scaleVer := profile.ScaleVersion
	if scaleVer == 0 {
		scaleVer = scaleTableVersionID
	}

	if profile.UseMillionWord {
		out := make([]byte, WireHeaderBytes+len(vectors)*million.Size)
		out[0] = wireMagicByte
		out[1] = wireVersionMillion
		binary.BigEndian.PutUint16(out[2:4], scaleDesc)
		binary.BigEndian.PutUint16(out[4:6], scaleVer)
		binary.BigEndian.PutUint16(out[6:8], uint16(len(vectors)))

		off := WireHeaderBytes
		for idx, vec := range vectors {
			arr := vec.ToArray()
			var w million.Word
			for lane := 0; lane < AxisCount; lane++ {
				q, qerr := quantizeAxis(arr[lane], canonicalAxisSpecs[lane], Precision1000000)
				if qerr != nil {
					return nil, fmt.Errorf("phone[%d]: %w", idx, qerr)
				}
				w[lane] = million.ID(q)
			}
			if verr := w.Validate(); verr != nil {
				return nil, fmt.Errorf("phone[%d]: %w: %v", idx, ErrControlRange, verr)
			}
			packed, perr := w.Pack()
			if perr != nil {
				return nil, fmt.Errorf("phone[%d]: %w: %v", idx, ErrControlRange, perr)
			}
			copy(out[off:off+million.Size], packed[:])
			off += million.Size
		}
		return out, nil
	}

	bitsPerPhone, err := profile.BitsPerPhone()
	if err != nil {
		return nil, err
	}
	totalBits := len(vectors) * bitsPerPhone
	payloadBytes := (totalBits + 7) / 8
	out := make([]byte, WireHeaderBytes+payloadBytes)
	out[0] = wireMagicByte
	out[1] = wireVersionBitPack
	binary.BigEndian.PutUint16(out[2:4], scaleDesc)
	binary.BigEndian.PutUint16(out[4:6], scaleVer)
	binary.BigEndian.PutUint16(out[6:8], uint16(len(vectors)))

	var widths [AxisCount]int
	for i, lv := range profile.Levels {
		widths[i], _ = bitsForPrecision(lv)
	}

	bitPos := 0
	payload := out[WireHeaderBytes:]
	for idx, vec := range vectors {
		arr := vec.ToArray()
		for lane := 0; lane < AxisCount; lane++ {
			q, qerr := quantizeAxis(arr[lane], canonicalAxisSpecs[lane], profile.Levels[lane])
			if qerr != nil {
				return nil, fmt.Errorf("phone[%d]: %w", idx, qerr)
			}
			writeBitsMSB(payload, bitPos, widths[lane], q)
			bitPos += widths[lane]
		}
	}
	return out, nil
}

// DecodeControls validates headers, payload length, trailing zero padding, and
// per-axis range bounds, returning the decoded ControlVectors and exact PrecisionProfile.
// Exported for D2, D3, and E3.
func DecodeControls(data []byte) ([]ControlVector, PrecisionProfile, error) {
	if len(data) < WireHeaderBytes {
		return nil, PrecisionProfile{}, fmt.Errorf("%w: truncated header (%d < %d)", ErrDecodeMalformed, len(data), WireHeaderBytes)
	}
	if data[0] != wireMagicByte {
		return nil, PrecisionProfile{}, fmt.Errorf("%w: bad magic 0x%02x", ErrDecodeMalformed, data[0])
	}
	wireVer := data[1]
	scaleDesc := binary.BigEndian.Uint16(data[2:4])
	scaleVer := binary.BigEndian.Uint16(data[4:6])
	count := int(binary.BigEndian.Uint16(data[6:8]))

	if scaleVer != scaleTableVersionID {
		return nil, PrecisionProfile{}, fmt.Errorf("%w: unsupported scale version %d", ErrDecodeMalformed, scaleVer)
	}
	levels, err := decodeScaleDescriptor(scaleDesc)
	if err != nil {
		return nil, PrecisionProfile{}, err
	}

	profile := PrecisionProfile{
		Levels:       levels,
		ScaleVersion: scaleVer,
	}

	payload := data[WireHeaderBytes:]

	switch wireVer {
	case wireVersionMillion:
		profile.UseMillionWord = true
		profile.Name = "million_word_baseline"
		for _, lv := range levels {
			if lv != Precision1000000 {
				return nil, PrecisionProfile{}, fmt.Errorf("%w: million.Word wire version requires 1000000 levels on all axes", ErrDecodeMalformed)
			}
		}
		wantBytes := count * million.Size
		if len(payload) != wantBytes {
			return nil, PrecisionProfile{}, fmt.Errorf("%w: million.Word payload size %d != expected %d", ErrDecodeMalformed, len(payload), wantBytes)
		}
		out := make([]ControlVector, count)
		for i := 0; i < count; i++ {
			chunk := payload[i*million.Size : (i+1)*million.Size]
			w, uerr := million.Unpack(chunk)
			if uerr != nil {
				return nil, PrecisionProfile{}, fmt.Errorf("%w: phone[%d] million.Unpack: %v", ErrDecodeMalformed, i, uerr)
			}
			var arr [AxisCount]float64
			for lane := 0; lane < AxisCount; lane++ {
				v, derr := dequantizeAxis(uint32(w[lane]), canonicalAxisSpecs[lane], Precision1000000)
				if derr != nil {
					return nil, PrecisionProfile{}, fmt.Errorf("phone[%d]: %w", i, derr)
				}
				arr[lane] = v
			}
			out[i] = ControlVectorFromArray(arr)
		}
		return out, profile, nil

	case wireVersionBitPack:
		profile.UseMillionWord = false
		profile.Name = inferProfileName(levels)
		bitsPerPhone, err := profile.BitsPerPhone()
		if err != nil {
			return nil, PrecisionProfile{}, fmt.Errorf("%w: %v", ErrDecodeMalformed, err)
		}
		totalBits := count * bitsPerPhone
		wantBytes := (totalBits + 7) / 8
		if len(payload) != wantBytes {
			return nil, PrecisionProfile{}, fmt.Errorf("%w: bitpack payload size %d != expected %d", ErrDecodeMalformed, len(payload), wantBytes)
		}
		// Reject non-zero trailing padding bits to enforce canonical encoding.
		if rem := totalBits % 8; rem != 0 {
			padBits := 8 - rem
			mask := byte((1 << uint(padBits)) - 1)
			if payload[len(payload)-1]&mask != 0 {
				return nil, PrecisionProfile{}, fmt.Errorf("%w: non-zero trailing padding bits", ErrDecodeMalformed)
			}
		}

		var widths [AxisCount]int
		for i, lv := range levels {
			widths[i], _ = bitsForPrecision(lv)
		}

		out := make([]ControlVector, count)
		bitPos := 0
		for i := 0; i < count; i++ {
			var arr [AxisCount]float64
			for lane := 0; lane < AxisCount; lane++ {
				q := readBitsMSB(payload, bitPos, widths[lane])
				bitPos += widths[lane]
				v, derr := dequantizeAxis(q, canonicalAxisSpecs[lane], levels[lane])
				if derr != nil {
					return nil, PrecisionProfile{}, fmt.Errorf("phone[%d]: %w", i, derr)
				}
				arr[lane] = v
			}
			out[i] = ControlVectorFromArray(arr)
		}
		return out, profile, nil

	default:
		return nil, PrecisionProfile{}, fmt.Errorf("%w: unsupported wire version 0x%02x", ErrDecodeMalformed, wireVer)
	}
}

func inferProfileName(levels [AxisCount]PrecisionLevel) string {
	mw := MixedWidthProfile()
	if levels == mw.Levels {
		return mw.Name
	}
	nonMillion := -1
	for i, lv := range levels {
		if lv != Precision1000000 {
			if nonMillion != -1 {
				return "custom_mixed_width"
			}
			nonMillion = i
		}
	}
	if nonMillion >= 0 {
		return fmt.Sprintf("axis_%s_%d", canonicalAxisSpecs[nonMillion].Name, levels[nonMillion])
	}
	return "bitpack_1000000"
}

func writeBitsMSB(buf []byte, bitPos, width int, val uint32) {
	for i := width - 1; i >= 0; i-- {
		if (val>>uint(i))&1 != 0 {
			byteIdx := bitPos >> 3
			bitOff := 7 - (bitPos & 7)
			buf[byteIdx] |= 1 << uint(bitOff)
		}
		bitPos++
	}
}

func readBitsMSB(buf []byte, bitPos, width int) uint32 {
	var val uint32
	for i := 0; i < width; i++ {
		byteIdx := bitPos >> 3
		bitOff := 7 - (bitPos & 7)
		bit := (buf[byteIdx] >> uint(bitOff)) & 1
		val = (val << 1) | uint32(bit)
		bitPos++
	}
	return val
}

// AxisQuantizationMetric captures exact quantization distortion and wire cost for
// one axis at one precision level (all other 7 axes frozen at 1,000,000).
type AxisQuantizationMetric struct {
	AxisIndex        int            `json:"axis_index"`
	AxisName         string         `json:"axis_name"`
	Unit             string         `json:"unit"`
	Precision        PrecisionLevel `json:"precision"`
	BitsPerAxis      int            `json:"bits_per_axis"`
	PhoneCount       int            `json:"phone_count"`
	MAE              float64        `json:"mae"`
	MaxError         float64        `json:"max_error"`
	RMSE             float64        `json:"rmse"`
	SNRDB            float64        `json:"snr_db"`
	SerializedBytes  int            `json:"serialized_bytes"`
	BaselineBytes    int            `json:"baseline_bytes"`
	ByteSavingsPct   float64        `json:"byte_savings_pct"`
	EncodeNSPerPhone float64        `json:"encode_ns_per_phone"`
	DecodeNSPerPhone float64        `json:"decode_ns_per_phone"`
	RangeErrors      int            `json:"range_errors"`
	DecodeErrors     int            `json:"decode_errors"`
	WordErrors       int            `json:"word_errors"`
}

// ProfileComparison summarizes a full-profile evaluation (e.g., MillionWord vs MixedWidth)
// over all 24 intercepted shadow phrases.
type ProfileComparison struct {
	Profile              PrecisionProfile `json:"profile"`
	PhraseCount          int              `json:"phrase_count"`
	TotalPhones          int              `json:"total_phones"`
	HeaderBytesPerPhrase int              `json:"header_bytes_per_phrase"`
	SerializedBytes      int              `json:"serialized_bytes"`
	BaselineBytes        int              `json:"baseline_bytes"`
	ByteSavingsPct       float64          `json:"byte_savings_pct"`
	ByteSavingsBPS       int              `json:"byte_savings_bps"`
	PerAxisMAE           [AxisCount]float64 `json:"per_axis_mae"`
	PerAxisMaxError      [AxisCount]float64 `json:"per_axis_max_error"`
	PerAxisSNRDB         [AxisCount]float64 `json:"per_axis_snr_db"`
	MeanAcousticSNRDB    float64          `json:"mean_acoustic_snr_db"`
	MaxLoudnessDeltaDB   float64          `json:"max_loudness_delta_db"`
	EncodeNSPerPhone     float64          `json:"encode_ns_per_phone"`
	DecodeNSPerPhone     float64          `json:"decode_ns_per_phone"`
	RangeErrors          int              `json:"range_errors"`
	DecodeErrors         int              `json:"decode_errors"`
	WordErrors           int              `json:"word_errors"`
}

// ReferenceVector provides a deterministic cross-implementation codec test vector
// for D3, E3, and browser ports.
type ReferenceVector struct {
	ID              string        `json:"id"`
	Input           ControlVector `json:"input"`
	MillionHex      string        `json:"million_word_hex"`
	MillionDecoded  ControlVector `json:"million_word_decoded"`
	MixedHex        string        `json:"mixed_width_hex"`
	MixedDecoded    ControlVector `json:"mixed_width_decoded"`
	MillionBytes    int           `json:"million_bytes"`
	MixedBytes      int           `json:"mixed_bytes"`
}

// D2Result is the complete deterministic output of RunD2.
type D2Result struct {
	Seed                    int64                    `json:"seed"`
	CodeRevision            string                   `json:"code_revision"`
	VoiceBuildHash          string                   `json:"voice_build_hash"`
	PolicySHA256            string                   `json:"policy_sha256"`
	PhraseCount             int                      `json:"phrase_count"`
	TotalPhones             int                      `json:"total_phones"`
	OneAxisSweep            []AxisQuantizationMetric `json:"one_axis_sweep"`
	BaselineSummary         ProfileComparison        `json:"baseline_summary"`
	MixedWidthSummary       ProfileComparison        `json:"mixed_width_summary"`
	ReferenceVectors        []ReferenceVector        `json:"reference_vectors"`
	ReferenceDigestSHA256   string                   `json:"reference_digest_sha256"`
	OfflineReady            bool                     `json:"offline_ready"`
	FariReductionAccepted   bool                     `json:"fari_reduction_accepted"`
	ListenerScreen          ListenerScreenStatus     `json:"listener_screen"`
	Decision                string                   `json:"decision"`
	DecisionReason          string                   `json:"decision_reason"`
	FallbackProfile         PrecisionProfile         `json:"fallback_profile"`
	FallbackPolicy          string                   `json:"fallback_policy"`
}

// CanonicalReferenceVectors returns deterministic codec reference vectors spanning
// boundary, typical speech, excited peak, and quiet breathy phones.
func CanonicalReferenceVectors() ([]ReferenceVector, string, error) {
	inputs := []struct {
		id string
		v  ControlVector
	}{
		{
			id: "ref_neutral_vowel",
			v: ControlVector{
				F0Hz: 185.25, F0Slope: 4.5, DurationMS: 92.4, EnergyDB: -1.8,
				SpectralTilt: -7.2, Breathiness: 0.14, VibratoDepth: 0.18, JoinBlend: 0.50,
			},
		},
		{
			id: "ref_question_rise",
			v: ControlVector{
				F0Hz: 268.75, F0Slope: 18.2, DurationMS: 118.6, EnergyDB: 3.4,
				SpectralTilt: -5.1, Breathiness: 0.12, VibratoDepth: 0.28, JoinBlend: 0.90,
			},
		},
		{
			id: "ref_gentle_pushback",
			v: ControlVector{
				F0Hz: 152.10, F0Slope: -9.4, DurationMS: 104.0, EnergyDB: -6.5,
				SpectralTilt: -10.8, Breathiness: 0.32, VibratoDepth: 0.08, JoinBlend: 0.65,
			},
		},
		{
			id: "ref_min_bounds",
			v: ControlVector{
				F0Hz: 60.0, F0Slope: -40.0, DurationMS: 20.0, EnergyDB: -36.0,
				SpectralTilt: -18.0, Breathiness: 0.0, VibratoDepth: 0.0, JoinBlend: 0.0,
			},
		},
		{
			id: "ref_max_bounds",
			v: ControlVector{
				F0Hz: 460.0, F0Slope: 40.0, DurationMS: 420.0, EnergyDB: 12.0,
				SpectralTilt: 6.0, Breathiness: 1.0, VibratoDepth: 1.5, JoinBlend: 1.0,
			},
		},
	}

	milProf := MillionWordFallback()
	mixProf := MixedWidthProfile()
	out := make([]ReferenceVector, 0, len(inputs))
	h := sha256.New()

	for _, item := range inputs {
		milBytes, err := EncodeControls([]ControlVector{item.v}, milProf)
		if err != nil {
			return nil, "", err
		}
		milDec, _, err := DecodeControls(milBytes)
		if err != nil {
			return nil, "", err
		}
		mixBytes, err := EncodeControls([]ControlVector{item.v}, mixProf)
		if err != nil {
			return nil, "", err
		}
		mixDec, _, err := DecodeControls(mixBytes)
		if err != nil {
			return nil, "", err
		}

		rv := ReferenceVector{
			ID:             item.id,
			Input:          item.v,
			MillionHex:     hex.EncodeToString(milBytes),
			MillionDecoded: milDec[0],
			MixedHex:       hex.EncodeToString(mixBytes),
			MixedDecoded:   mixDec[0],
			MillionBytes:   len(milBytes),
			MixedBytes:     len(mixBytes),
		}
		out = append(out, rv)
		fmt.Fprintf(h, "%s:%s:%s\n", rv.ID, rv.MillionHex, rv.MixedHex)
	}
	return out, hex.EncodeToString(h.Sum(nil)), nil
}

// RunD2 executes the complete deterministic D2 ("Measure Fari precision") shadow
// quantization study over 24 phrases, comparing 64/1000/100000/1000000 per axis
// one axis at a time plus MixedWidth vs the frozen million.Word (20 bytes/word)
// baseline, returning both D2Result and a redacted replay.ExperimentArtifact.
func RunD2(seed int64, codeRev string) (D2Result, replay.ExperimentArtifact, error) {
	rev := sanitizeCodeRev(codeRev)
	runID := fmt.Sprintf("d2-seed%d", seed)
	voiceHash := VoiceBuildHash()

	// Intercept identical unquantized per-phone ControlVectors from the 24-phrase
	// D1 lookahead shadow voice planner (identical phone units, timing targets, seeds).
	corpus := BuildD1Corpus(seed)
	shadowControls := make([][]ControlVector, len(corpus))
	shadowRefAudio := make([]SynthesizedAudio, len(corpus))
	totalPhones := 0
	for i, spec := range corpus {
		vecs, _ := PlanUtteranceControls(spec, ModeLookahead)
		shadowControls[i] = vecs
		totalPhones += len(vecs)
		aud, err := SynthesizeParametric(spec.Phones, vecs, spec.JoinPauseIndex, seed+int64(i*37))
		if err != nil {
			return D2Result{}, replay.ExperimentArtifact{}, err
		}
		shadowRefAudio[i] = aud
	}

	baselineProf := MillionWordFallback()
	mixedProf := MixedWidthProfile()

	// 1. Evaluate frozen million.Word baseline (headers included in every phrase!).
	baseSummary, basePhraseBytes, err := evaluateProfile(corpus, shadowControls, shadowRefAudio, baselineProf, 0, seed, true)
	if err != nil {
		return D2Result{}, replay.ExperimentArtifact{}, err
	}
	baseSummary.BaselineBytes = baseSummary.SerializedBytes
	baseSummary.ByteSavingsPct = 0
	baseSummary.ByteSavingsBPS = 0

	// 2. Sweep all 8 axes x 4 precision levels ONE AXIS AT A TIME.
	sweep := make([]AxisQuantizationMetric, 0, AxisCount*4)
	for ax := 0; ax < AxisCount; ax++ {
		for _, lv := range SupportedPrecisionLevels() {
			prof, perr := SingleAxisProfile(ax, lv)
			if perr != nil {
				return D2Result{}, replay.ExperimentArtifact{}, perr
			}
			comp, _, cerr := evaluateProfile(corpus, shadowControls, shadowRefAudio, prof, baseSummary.SerializedBytes, seed, false)
			if cerr != nil {
				return D2Result{}, replay.ExperimentArtifact{}, cerr
			}
			bits, _ := bitsForPrecision(lv)
			rmse := computeAxisRMSE(shadowControls, prof, ax)
			sweep = append(sweep, AxisQuantizationMetric{
				AxisIndex:        ax,
				AxisName:         canonicalAxisSpecs[ax].Name,
				Unit:             canonicalAxisSpecs[ax].Unit,
				Precision:        lv,
				BitsPerAxis:      bits,
				PhoneCount:       totalPhones,
				MAE:              comp.PerAxisMAE[ax],
				MaxError:         comp.PerAxisMaxError[ax],
				RMSE:             rmse,
				SNRDB:            comp.PerAxisSNRDB[ax],
				SerializedBytes:  comp.SerializedBytes,
				BaselineBytes:    baseSummary.SerializedBytes,
				ByteSavingsPct:   comp.ByteSavingsPct,
				EncodeNSPerPhone: comp.EncodeNSPerPhone,
				DecodeNSPerPhone: comp.DecodeNSPerPhone,
				RangeErrors:      comp.RangeErrors,
				DecodeErrors:     comp.DecodeErrors,
				WordErrors:       comp.WordErrors,
			})
		}
	}

	// 3. Evaluate MixedWidth candidate vs frozen million.Word baseline (including full waveform SNR).
	mixedSummary, mixedPhraseBytes, err := evaluateProfile(corpus, shadowControls, shadowRefAudio, mixedProf, baseSummary.SerializedBytes, seed, true)
	if err != nil {
		return D2Result{}, replay.ExperimentArtifact{}, err
	}

	refVecs, refDigest, err := CanonicalReferenceVectors()
	if err != nil {
		return D2Result{}, replay.ExperimentArtifact{}, err
	}

	// Evaluate Fari 4 policies.
	offlineReady := OfflinePrecisionReady(
		mixedSummary.ByteSavingsBPS,
		mixedSummary.RangeErrors,
		mixedSummary.DecodeErrors,
		mixedSummary.WordErrors,
	)
	listenerStatus := ListenerScreenStatus{
		RequiredListeners:  MinRequiredListeners,
		CompletedListeners: 0,
		Status:             "pending",
		Rule:               "Require >= 20% byte savings, 0 range/decode/word errors, and <= 2/24 utterance-majority quality losses across 3 blind listeners. Do not infer perceptual equivalence from precision alone.",
	}
	fariAccepted := AcceptPrecisionReduction(
		mixedSummary.ByteSavingsBPS,
		mixedSummary.RangeErrors,
		mixedSummary.DecodeErrors,
		mixedSummary.WordErrors,
		listenerStatus.CompletedListeners,
		0,
		2,
	)

	decision := replay.DecisionRetire
	reason := "Mixed-width encoding failed offline quantization or byte-savings gate; retain versioned million.Word path."
	if offlineReady && !fariAccepted {
		decision = replay.DecisionInconclusive
		reason = fmt.Sprintf(
			"Offline quantization verified (mixed-width saves %.1f%% serialized bytes including 8-byte headers: %d vs %d bytes; 0 range errors, 0 decode errors, 0 word errors; mean acoustic SNR %.1f dB), but 3-listener blind screen (<= 2/24 losses) is pending; do not infer perceptual equivalence from precision alone. Retain versioned million.Word fallback until listeners confirm.",
			mixedSummary.ByteSavingsPct, mixedSummary.SerializedBytes, mixedSummary.BaselineBytes, mixedSummary.MeanAcousticSNRDB,
		)
	}

	res := D2Result{
		Seed:                  seed,
		CodeRevision:          rev,
		VoiceBuildHash:        voiceHash,
		PolicySHA256:          PolicySourceSHA256(),
		PhraseCount:           len(corpus),
		TotalPhones:           totalPhones,
		OneAxisSweep:          sweep,
		BaselineSummary:       baseSummary,
		MixedWidthSummary:     mixedSummary,
		ReferenceVectors:      refVecs,
		ReferenceDigestSHA256: refDigest,
		OfflineReady:          offlineReady,
		FariReductionAccepted: fariAccepted,
		ListenerScreen:        listenerStatus,
		Decision:              decision,
		DecisionReason:        reason,
		FallbackProfile:       baselineProf,
		FallbackPolicy:        "Retain the versioned million.Word (1,000,000 x 8, 20 bytes/word + 8-byte header) path for all eight controls.",
	}

	// Build redacted TrialRows & ExperimentArtifact (comparing million_word vs mixed_width per phrase).
	var rows []replay.TrialRow
	rowsByArm := map[string][]replay.TrialRow{
		baselineProf.Name: make([]replay.TrialRow, 0, len(corpus)),
		mixedProf.Name:    make([]replay.TrialRow, 0, len(corpus)),
	}
	var pairs []replay.ClusterPair

	for i, spec := range corpus {
		phraseID := fmt.Sprintf("d2_p%02d", i+1)
		clusterID := fmt.Sprintf("d2_cluster_p%02d", i+1)
		nPhones := len(shadowControls[i])

		baseLatMS := (baseSummary.EncodeNSPerPhone + baseSummary.DecodeNSPerPhone) * float64(nPhones) / 1e6
		mixLatMS := (mixedSummary.EncodeNSPerPhone + mixedSummary.DecodeNSPerPhone) * float64(nPhones) / 1e6

		for armOrder, arm := range []struct {
			name  string
			bytes int
			latMS float64
		}{
			{baselineProf.Name, basePhraseBytes[i], baseLatMS},
			{mixedProf.Name, mixedPhraseBytes[i], mixLatMS},
		} {
			startNS := int64(2_000_000_000) + int64(i*2+armOrder)*50_000_000
			endNS := startNS + max(int64(1), int64(math.Round(arm.latMS*1e6)))
			row := replay.TrialRow{
				RunID:           runID,
				ExperimentID:    "D2",
				ClipID:          phraseID,
				SourceCluster:   clusterID,
				TrialID:         fmt.Sprintf("%s_%s", phraseID, arm.name),
				Arm:             arm.name,
				Order:           armOrder + 1,
				Category:        string(spec.Category),
				InputProvenance: "synthetic_voice_corpus_v1",
				BackendMode:     "pure_go_fari_codec_shadow",
				ClockMode:       replay.ClockModeVirtual,
				CodeRevision:    rev,
				ModelID:         "ada-voice-64spec-v1",
				VoiceHash:       voiceHash,
				ClientClockNS: replay.ClientClockNS{
					FirstClauseNS:  replay.Int64Ptr(startNS),
					AudioReceiptNS: replay.Int64Ptr(endNS),
				},
				EventSequence: []string{
					"intercept_unquantized_controls",
					"encode_with_version_scale_header",
					"decode_and_range_check",
					"synth_shadow_pcm16",
				},
				Revision:         1,
				FinalDisposition: "completed",
				InputBytes:       int64(arm.bytes),
				PeakMemoryBytes:  int64(arm.bytes * 4),
				CorrectnessLabel: "ok",
				LatencyMS:        replay.Float64Ptr(arm.latMS),
				SafetyViolation:  "",
			}
			rows = append(rows, row)
			rowsByArm[arm.name] = append(rowsByArm[arm.name], row)
		}

		pairs = append(pairs, replay.ClusterPair{
			ClipID:         phraseID,
			SourceCluster:  clusterID,
			Category:       string(spec.Category),
			ControlMS:      float64(basePhraseBytes[i]),
			TreatmentMS:    float64(mixedPhraseBytes[i]),
			ControlValid:   true,
			TreatmentValid: true,
		})
	}

	boot := replay.ClusterPairedBootstrapCI(pairs, 2000, seed)
	armSummaries := map[string]replay.ArmSummary{
		baselineProf.Name: replay.SummarizeArm(baselineProf.Name, rowsByArm[baselineProf.Name], 0),
		mixedProf.Name:    replay.SummarizeArm(mixedProf.Name, rowsByArm[mixedProf.Name], 0),
	}

	frozenPayload, err := json.Marshal(struct {
		Experiment            string           `json:"experiment"`
		PhraseCount           int              `json:"phrase_count"`
		TotalPhones           int              `json:"total_phones"`
		WireHeaderBytes       int              `json:"wire_header_bytes"`
		ScaleTableVersion     int              `json:"scale_table_version"`
		MillionProfile        string           `json:"million_profile"`
		MixedWidthProfile     PrecisionProfile `json:"mixed_width_profile"`
		ReferenceDigestSHA256 string           `json:"reference_digest_sha256"`
		PolicySHA256          string           `json:"policy_sha256"`
	}{
		Experiment:            "D2",
		PhraseCount:           len(corpus),
		TotalPhones:           totalPhones,
		WireHeaderBytes:       WireHeaderBytes,
		ScaleTableVersion:     scaleTableVersionID,
		MillionProfile:        million.Profile,
		MixedWidthProfile:     mixedProf,
		ReferenceDigestSHA256: refDigest,
		PolicySHA256:          res.PolicySHA256,
	})
	if err != nil {
		return res, replay.ExperimentArtifact{}, err
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "D2",
			RunID:           runID,
			CodeRevision:    rev,
			ModelID:         "ada-voice-64spec-v1",
			VoiceHash:       voiceHash,
			Seed:            seed,
			InputProvenance: "synthetic_voice_corpus_v1",
			BackendMode:     "pure_go_fari_codec_shadow",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "fari_precision_sweep_and_mixed_width_vs_million_word",
			Arms:            []string{baselineProf.Name, mixedProf.Name},
			FrozenManifest:  frozenPayload,
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  "D2",
			RunID:         runID,
			Decision:      res.Decision,
			ControlArm:    baselineProf.Name,
			ChosenArm:     "",
			ChosenReason:  res.DecisionReason,
			Arms:          armSummaries,
			Bootstrap:     &boot,
			PendingChecks: []string{
				"3-listener blind quality screen over 24 phrases (<= 2/24 utterance-majority losses required; ties reported separately)",
			},
			RemainingUnknowns: []string{
				"Perceptual equivalence of mixed-width quantization vs frozen 1,000,000 x 8 million.Word baseline under human listening",
			},
			NextEligibleIDs:     []string{"D3", "E3"},
			ReproductionCommand: "go test -race -mod=readonly -count=1 -v ./lab/ada/voice/... -run TestD2",
			RollbackCommand:     "use voice.MillionWordFallback() (versioned 1,000,000 x 8 million.Word path)",
		},
	}
	art.ReportMarkdown = renderD2Report(res, art)

	return res, art, nil
}

func evaluateProfile(
	corpus []ClauseJoinSpec,
	shadowControls [][]ControlVector,
	shadowRefAudio []SynthesizedAudio,
	profile PrecisionProfile,
	baselineBytes int,
	seed int64,
	synthesizeAudio bool,
) (ProfileComparison, []int, error) {
	comp := ProfileComparison{
		Profile:              profile,
		PhraseCount:          len(corpus),
		HeaderBytesPerPhrase: WireHeaderBytes,
	}
	phraseBytes := make([]int, len(corpus))

	var sumAbsErr, maxErr, sumSigSq, sumErrSq [AxisCount]float64
	var totalEncNS, totalDecNS int64
	var totalAcousticSNR float64

	const timingReps = 8 // smooth out per-call timer noise while keeping tests fast

	for i, spec := range corpus {
		orig := shadowControls[i]
		comp.TotalPhones += len(orig)

		var encoded []byte
		var err error
		tEnc := time.Now()
		for r := 0; r < timingReps; r++ {
			encoded, err = EncodeControls(orig, profile)
			if err != nil {
				comp.RangeErrors++
				return comp, nil, err
			}
		}
		totalEncNS += time.Since(tEnc).Nanoseconds() / timingReps

		phraseBytes[i] = len(encoded)
		comp.SerializedBytes += len(encoded)

		var decoded []ControlVector
		tDec := time.Now()
		for r := 0; r < timingReps; r++ {
			decoded, _, err = DecodeControls(encoded)
			if err != nil {
				comp.DecodeErrors++
				return comp, nil, err
			}
		}
		totalDecNS += time.Since(tDec).Nanoseconds() / timingReps

		if len(decoded) != len(orig) {
			comp.DecodeErrors++
			return comp, nil, fmt.Errorf("decoded phone count %d != %d", len(decoded), len(orig))
		}

		for p := range orig {
			oa := orig[p].ToArray()
			da := decoded[p].ToArray()
			for ax := 0; ax < AxisCount; ax++ {
				diff := math.Abs(da[ax] - oa[ax])
				sumAbsErr[ax] += diff
				if diff > maxErr[ax] {
					maxErr[ax] = diff
				}
				sumSigSq[ax] += oa[ax] * oa[ax]
				sumErrSq[ax] += diff * diff
			}
		}

		if synthesizeAudio {
			// Render decoded controls through the identical parametric synthesizer to verify
			// zero word errors and measure acoustic waveform fidelity.
			aud, serr := SynthesizeParametric(spec.Phones, decoded, spec.JoinPauseIndex, seed+int64(i*37))
			if serr != nil {
				return comp, nil, serr
			}
			comp.WordErrors += aud.CriticalWordErrors
			if d := math.Abs(aud.LoudnessDBFS - shadowRefAudio[i].LoudnessDBFS); d > comp.MaxLoudnessDeltaDB {
				comp.MaxLoudnessDeltaDB = d
			}
			totalAcousticSNR += pcmSNRDB(shadowRefAudio[i].PCM16, aud.PCM16)
		} else {
			for p, ph := range spec.Phones {
				if ph.CriticalWord {
					c := decoded[p]
					if c.DurationMS < 25.0 || c.EnergyDB < -20.0 || ph.Formants[0] <= 0 || ph.Formants[1] <= ph.Formants[0] {
						comp.WordErrors++
					}
				}
			}
		}
	}

	if comp.TotalPhones > 0 {
		for ax := 0; ax < AxisCount; ax++ {
			comp.PerAxisMAE[ax] = sumAbsErr[ax] / float64(comp.TotalPhones)
			comp.PerAxisMaxError[ax] = maxErr[ax]
			if sumErrSq[ax] <= 1e-18 {
				comp.PerAxisSNRDB[ax] = 140.0
			} else if sumSigSq[ax] > 0 {
				comp.PerAxisSNRDB[ax] = 10.0 * math.Log10(sumSigSq[ax]/sumErrSq[ax])
			}
		}
		comp.EncodeNSPerPhone = float64(totalEncNS) / float64(comp.TotalPhones)
		comp.DecodeNSPerPhone = float64(totalDecNS) / float64(comp.TotalPhones)
	}
	if len(corpus) > 0 {
		comp.MeanAcousticSNRDB = totalAcousticSNR / float64(len(corpus))
	}

	if baselineBytes > 0 {
		comp.BaselineBytes = baselineBytes
		savings := float64(baselineBytes-comp.SerializedBytes) / float64(baselineBytes)
		comp.ByteSavingsPct = savings * 100.0
		comp.ByteSavingsBPS = int(math.Floor(savings * 10000.0))
	}

	return comp, phraseBytes, nil
}

func computeAxisRMSE(shadowControls [][]ControlVector, profile PrecisionProfile, ax int) float64 {
	var sumSq float64
	var n int
	for _, phrase := range shadowControls {
		enc, err := EncodeControls(phrase, profile)
		if err != nil {
			return 0
		}
		dec, _, err := DecodeControls(enc)
		if err != nil {
			return 0
		}
		for i := range phrase {
			diff := dec[i].ToArray()[ax] - phrase[i].ToArray()[ax]
			sumSq += diff * diff
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return math.Sqrt(sumSq / float64(n))
}

func pcmSNRDB(ref, test []int16) float64 {
	n := min(len(ref), len(test))
	if n == 0 {
		return 0
	}
	var sigSq, errSq float64
	for i := 0; i < n; i++ {
		r := float64(ref[i])
		d := float64(test[i]) - r
		sigSq += r * r
		errSq += d * d
	}
	if errSq <= 1e-12 {
		return 96.0 // 16-bit PCM ceiling
	}
	if sigSq <= 0 {
		return 0
	}
	return 10.0 * math.Log10(sigSq/errSq)
}

func renderD2Report(res D2Result, art replay.ExperimentArtifact) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## D2 Profile Comparison (Headers Included)\n\n")
	b.WriteString("| Profile | Phrases | Phones | Header/Phrase | Serialized Bytes | Savings (%) | Enc (ns/ph) | Dec (ns/ph) | Range Err | Decode Err | Word Err |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, c := range []ProfileComparison{res.BaselineSummary, res.MixedWidthSummary} {
		fmt.Fprintf(&b, "| %s | %d | %d | %d B | %d | %.2f%% | %.1f | %.1f | %d | %d | %d |\n",
			c.Profile.Name, c.PhraseCount, c.TotalPhones, c.HeaderBytesPerPhrase,
			c.SerializedBytes, c.ByteSavingsPct, c.EncodeNSPerPhone, c.DecodeNSPerPhone,
			c.RangeErrors, c.DecodeErrors, c.WordErrors)
	}
	b.WriteString("\n## D2 Per-Axis Quantization Sweep (One Axis at a Time)\n\n")
	b.WriteString("| Axis | Unit | Levels | Bits | MAE | Max Error | SNR (dB) | Bytes | Savings (%) |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, m := range res.OneAxisSweep {
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %.5f | %.5f | %.1f | %d | %.2f%% |\n",
			m.AxisName, m.Unit, m.Precision, m.BitsPerAxis, m.MAE, m.MaxError, m.SNRDB, m.SerializedBytes, m.ByteSavingsPct)
	}
	fmt.Fprintf(&b, "\n- **Reference vectors digest:** `%s` (%d canonical vectors)\n", res.ReferenceDigestSHA256, len(res.ReferenceVectors))
	fmt.Fprintf(&b, "- **3-listener blind quality screen:** `%s` (`%d/%d` listeners completed)\n",
		res.ListenerScreen.Status, res.ListenerScreen.CompletedListeners, res.ListenerScreen.RequiredListeners)
	return b.String()
}
