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
	Domain  Domain `json:"domain"`
	Name    string `json:"name"`
	Input   string `json:"input"`
	Enabled bool   `json:"enabled"`
	Cadence string `json:"cadence"`
	Depth   int    `json:"queue_depth"`
	Words   int    `json:"words,omitempty"`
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
		MaxPayload int  `json:"max_payload_bytes"`
		MaxBlock   int  `json:"max_block_bytes"`
		MaxIDs     int  `json:"max_window_ids"`
		Direct     bool `json:"direct_fallback"`
		Ordered    bool `json:"ordered_commit"`
		Rotate     int  `json:"seal_every_packets"`
	} `json:"transport"`
	Scheduling struct {
		Workers  int `json:"workers_per_source"`
		Burst    int `json:"urgent_burst"`
		GoalMS   int `json:"processing_goal_ms"`
		MaxInput int `json:"max_input_bytes"`
	} `json:"scheduling"`
	Media struct {
		Preserve bool   `json:"preserve_original"`
		Fallback string `json:"on_late_or_invalid_edit"`
		Rate     int    `json:"audio_sample_rate"`
		Hop      int    `json:"hop_frames"`
		Window   int    `json:"spectral_window_frames"`
		Width    int    `json:"picture_width"`
		Height   int    `json:"picture_height"`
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
	if dec.Decode(new(any)) != io.EOF || len(c.Sources) != int(Count) ||
		c.Word.Profile != million.Profile || c.Word.Choices != million.Count || c.Word.Positions != million.Lanes || c.Word.Bytes != million.Size {
		panic("channels: invalid embedded word or source manifest")
	}
	for i, s := range c.Sources {
		if s.Domain != Domain(i) || s.Depth <= 0 || s.Name == "" {
			panic(fmt.Sprintf("channels: invalid embedded source %d", i))
		}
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
