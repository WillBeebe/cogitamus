package cue

import "github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"

// Result reports the cue's true start in the camera stream. A nil FoundMS
// means the reader abstained, including when the wrong record was supplied.
type Result struct {
	StartMS   int  `json:"start_ms"`
	CueMS     int  `json:"cue_ms"`
	WrongSong bool `json:"wrong_song"`
	FoundMS   *int `json:"found_ms"`
}

// Study takes fixed blind probes from two optical streams at 16 kHz. The
// repeated passage lasts 1.5 s. The longer probes include the next attack.
// A truncated fixture returns nil rather than dropping difficult probes.
func Study(song, observed, wrong []float64) []Result {
	for _, stream := range [][]float64{song, observed, wrong} {
		if len(stream)%sound.Block != 0 || len(stream) > 60*sound.Rate || !valid(stream) {
			return nil
		}
	}
	probes := []Result{
		{StartMS: 220, CueMS: 600},
		{StartMS: 3140, CueMS: 600},
		{StartMS: 8900, CueMS: 600},
		{StartMS: 1000, CueMS: 1500},
		{StartMS: 7000, CueMS: 1500},
		{StartMS: 1000, CueMS: 2000},
		{StartMS: 7000, CueMS: 2000},
		{StartMS: 3140, CueMS: 600, WrongSong: true},
	}
	for i, p := range probes {
		stream := observed
		if p.WrongSong {
			stream = wrong
		}
		start := p.StartMS * sound.Rate / 1000
		end := start + p.CueMS*sound.Rate/1000
		if end > len(stream) || end > len(song) {
			return nil
		}
		var excerpt [][]float64
		for j := start; j < end; j += sound.Block {
			k := j + sound.Block
			excerpt = append(excerpt, stream[j:k:k])
		}
		if b, ok := Locate(song, excerpt); ok {
			ms := b * sound.Block * 1000 / sound.Rate
			probes[i].FoundMS = &ms
		}
	}
	return probes
}
