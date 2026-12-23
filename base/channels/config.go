// Package channels defines the production target and schedules independent
// observation producers. Embedding the target does not activate a service.
package channels

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"

	"github.com/WillBeebe/fari/wire/million"
)

type Domain uint8

const (
	Dialogue Domain = iota
	Routing
	Captions
	Audio
	Noise
	Video
	Motion
	Still
	Count
)

type Source struct {
	Domain       Domain `json:"domain"`
	Name         string `json:"name"`
	Input        string `json:"input"`
	Enabled      bool   `json:"enabled"`
	Cadence      string `json:"cadence"`
	Depth        int    `json:"queue_depth"`
	Words        int    `json:"words,omitempty"`
	MaxInput     int    `json:"max_input_bytes"`
	Backpressure string `json:"backpressure"`
	GoalMS       int    `json:"processing_goal_ms"`
}

// AudioGuards locks the production audio restoration safety and bypass bounds.
type AudioGuards struct {
	RequireQuietRef   bool    `json:"require_verified_quiet_reference"`
	MinClipLevel      float64 `json:"min_clip_level"`
	RailClipLevel     float64 `json:"rail_clip_level"`
	MaxClipRun        int     `json:"max_clip_run"`
	MaxRepairBoost    float64 `json:"max_repair_boost"`
	MaxOutputPeak     float64 `json:"max_output_peak"`
	MaxBlockGainDB    float64 `json:"max_block_gain_db"`
	MinSpectralGainDB float64 `json:"min_spectral_gain_db"`
	MaxGainStepDB     float64 `json:"max_gain_step_db"`
	OverSubtraction   float64 `json:"over_subtraction"`
	TruePeakCeilingDB float64 `json:"true_peak_ceiling_db"`
}

// VideoGuards locks the production causal video enhancement safety and bias bounds.
type VideoGuards struct {
	SpatialStrength   float64 `json:"spatial_strength"`
	TemporalStrength  float64 `json:"temporal_strength"`
	MaxPixelDelta     int     `json:"max_pixel_delta"`
	MaxMeanLumaBias   float64 `json:"max_mean_luma_bias_codes"`
	PreserveChroma    bool    `json:"preserve_chroma_exact"`
	SceneCutMovedFrac float64 `json:"scene_cut_moved_fraction"`
	SceneCutMAD       float64 `json:"scene_cut_mad_codes"`
}

type Features struct {
	Packing      bool `json:"adaptive_packing"`
	Living       bool `json:"living_vocabulary"`
	Shared       bool `json:"shared_memory"`
	Redistribute bool `json:"automatic_redistribution"`
	Restore      bool `json:"audio_restoration"`
	Enhance      bool `json:"video_enhancement"`
	Async        bool `json:"independent_async_scheduling"`
}

type Config struct {
	Version int    `json:"version"`
	State   string `json:"state"`
	Word    struct {
		Profile   string `json:"profile"`
		Choices   int    `json:"choices_per_position"`
		Positions int    `json:"positions"`
		Bytes     int    `json:"fixed_bytes"`
	} `json:"observation_word"`
	Sources    []Source `json:"sources"`
	Target     Features `json:"production_target"`
	Vocabulary struct {
		Scope        string `json:"scope"`
		Slots        int    `json:"slots"`
		Admission    string `json:"admission"`
		Explore      int    `json:"first_sighting_exploration_divisor"`
		Fingerprints int    `json:"fingerprints_per_source"`
		Lengths      []int  `json:"phrase_lengths"`
		CrossSource  bool   `json:"cross_source_references"`
		Forecast     bool   `json:"forecast_reuse"`
		Reference    int    `json:"reference_lab_profile"`
	} `json:"vocabulary"`
	Transport struct {
		MaxPayload       int  `json:"max_payload_bytes"`
		MaxBlock         int  `json:"max_block_bytes"`
		MaxIDs           int  `json:"max_window_ids"`
		Direct           bool `json:"direct_fallback"`
		Ordered          bool `json:"ordered_commit"`
		Rotate           int  `json:"seal_every_packets"`
		EnvelopeVersion  int  `json:"envelope_version"`
		MinEnvelope      int  `json:"min_envelope_version"`
		RetransmitWindow int  `json:"retransmit_window_packets"`
	} `json:"transport"`
	Scheduling struct {
		Workers  int `json:"workers_per_source"`
		Burst    int `json:"urgent_burst"`
		GoalMS   int `json:"processing_goal_ms"`
		MaxInput int `json:"max_input_bytes"`
	} `json:"scheduling"`
	Media struct {
		Preserve    bool        `json:"preserve_original"`
		Fallback    string      `json:"on_late_or_invalid_edit"`
		Rate        int         `json:"audio_sample_rate"`
		Hop         int         `json:"hop_frames"`
		Window      int         `json:"spectral_window_frames"`
		AudioMode   string      `json:"audio_analysis_mode"`
		Width       int         `json:"picture_width"`
		Height      int         `json:"picture_height"`
		AudioGuards AudioGuards `json:"audio_guards"`
		VideoGuards VideoGuards `json:"video_guards"`
	} `json:"media"`
}

//go:embed inputs.json
var locked []byte

// Production returns a fresh copy for one session. The source of truth is
// the checked-in manifest, never the mutable result from another caller.
func Production() Config {
	var c Config
	dec := json.NewDecoder(bytes.NewReader(locked))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		panic(err)
	}
	if dec.Decode(new(any)) != io.EOF || c.Version != 2 || len(c.Sources) != int(Count) ||
		c.Word.Profile != million.Profile || c.Word.Choices != million.Count || c.Word.Positions != million.Lanes || c.Word.Bytes != million.Size {
		panic("channels: invalid embedded word or source manifest")
	}
	for i, s := range c.Sources {
		if s.Domain != Domain(i) || s.Depth <= 0 || s.Name == "" ||
			s.MaxInput <= 0 || s.MaxInput > c.Scheduling.MaxInput ||
			s.GoalMS <= 0 {
			panic(fmt.Sprintf("channels: invalid embedded source %d", i))
		}
		if _, ok := ParseBackpressurePolicy(s.Backpressure); !ok {
			panic(fmt.Sprintf("channels: invalid embedded source %d backpressure %q", i, s.Backpressure))
		}
	}
	if c.Transport.MinEnvelope < 1 || c.Transport.EnvelopeVersion < c.Transport.MinEnvelope ||
		c.Transport.RetransmitWindow < c.Transport.Rotate {
		panic("channels: invalid embedded transport envelope or retransmit bounds")
	}
	if c.Media.AudioMode != "causal" && c.Media.AudioMode != "centered" {
		panic(fmt.Sprintf("channels: invalid embedded audio_analysis_mode %q", c.Media.AudioMode))
	}
	ag := c.Media.AudioGuards
	if !ag.RequireQuietRef || ag.MaxClipRun <= 0 || ag.MaxClipRun > 64 ||
		ag.MinClipLevel <= 0 || ag.RailClipLevel <= ag.MinClipLevel ||
		ag.MaxBlockGainDB <= 0 || ag.MaxGainStepDB <= 0 || ag.TruePeakCeilingDB > 0 {
		panic("channels: invalid embedded audio_guards")
	}
	vg := c.Media.VideoGuards
	if !vg.PreserveChroma || vg.MaxPixelDelta <= 0 || vg.MaxPixelDelta > 16 ||
		vg.MaxMeanLumaBias <= 0 || vg.MaxMeanLumaBias > 1.0 ||
		vg.SpatialStrength <= 0 || vg.SpatialStrength > 0.5 ||
		vg.TemporalStrength < 0 || vg.TemporalStrength > 0.5 ||
		vg.SceneCutMovedFrac <= 0 || vg.SceneCutMovedFrac > 1.0 || vg.SceneCutMAD <= 0 {
		panic("channels: invalid embedded video_guards")
	}
	return c
}

// Disable is a deny-only override for the next negotiated epoch. Media
// switches can also be applied locally at the next presentation boundary.
// Disabling packing selects fixed words because the live codec requires it.
// Without redistribution the supported fallback is equal private quotas.
func (f Features) Disable(off Features) Features {
	f.Packing = f.Packing && !off.Packing
	f.Living = f.Living && !off.Living && f.Packing
	f.Shared = f.Shared && f.Living && !off.Shared && !off.Redistribute
	f.Redistribute = f.Redistribute && f.Shared
	f.Restore = f.Restore && !off.Restore
	f.Enhance = f.Enhance && !off.Enhance
	f.Async = f.Async && !off.Async
	return f
}
