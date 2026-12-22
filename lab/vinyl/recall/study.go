package recall

import (
	"errors"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
)

// Reserve the third record for an open-set probe. Only the first two enter
// the bank. These songs are separate from the main optical calibration study.
var seeds = [...]int64{40, 43, 41}
var ids = [...]string{"a", "b"}

type Catalog [2]Pins

func Publish(cli, pool string) (Catalog, error) {
	var catalog Catalog
	for i, id := range ids {
		audio := vinyl.Song(seeds[i], 3)
		a, err := Observe(vinyl.Cut(audio, 531), Slots)
		if err != nil {
			return Catalog{}, err
		}
		b, err := Observe(vinyl.Cut(audio, 532), Slots)
		if err != nil {
			return Catalog{}, err
		}
		ref, err := pitches(audio)
		if err != nil {
			return Catalog{}, err
		}
		catalog[i], err = Store(cli, pool, id, a, b, ref)
		if err != nil {
			return Catalog{}, err
		}
	}
	return catalog, nil
}

type Result struct {
	Seed          int64  `json:"seed"`
	Cue           []int  `json:"opticalCue"`
	Selection     string `json:"selection"`
	Recalled      []int  `json:"recalledSuffix,omitempty"`
	Written       []int  `json:"writtenSuffix,omitempty"`
	Exact         int    `json:"exactMidi"`
	PitchClass    int    `json:"pitchClass"`
	DetectorMatch int    `json:"referenceDetectorMatch"`
	WrongTrack    int    `json:"wrongRecordExactMidi"`
}

// Study loads the melodies in a fresh reader. The probe camera sees a new
// cut of the prefix only, including on the adjacent turns. Score the played
// notes against the withheld portion after selection.
func Study(pool string, catalog Catalog) ([]Result, error) {
	var songs []Melody
	for i, id := range ids {
		song, err := Load(pool, id, catalog[i])
		if err != nil {
			return nil, err
		}
		songs = append(songs, song)
	}
	var results []Result
	for i, seed := range seeds {
		audio := vinyl.Song(seed, 3)
		camera := vinyl.Cut(audio[:Cue*step], 533)
		camera.Second = true
		cue, err := Observe(camera, Cue)
		if err != nil {
			return nil, err
		}
		r := Result{Seed: seed, Cue: cue, Selection: "abstain"}
		selected := Match(cue, songs)
		if selected >= 0 {
			r.Selection = ids[selected]
			played, err := pitches(songs[selected].Play()[Cue*step:])
			if err != nil || !slices.Equal(played, songs[selected][Cue:]) {
				return nil, errors.New("rendered pitches differ from the stored melody")
			}
			r.Recalled = played
		}
		if i < len(ids) {
			// Independent scoring key from the held notes in Song's first
			// bar, transposed by +2 and -1. No score enters enrollment.
			r.Written = [][]int{{76, 71, 67, 67}, {68, 66, 64, 64}}[i]
			ref, err := pitches(audio[Cue*step:])
			if err != nil {
				return nil, err
			}
			for j, m := range r.Written {
				if selected >= 0 {
					if r.Recalled[j] == m {
						r.Exact++
					}
					if r.Recalled[j]%12 == m%12 {
						r.PitchClass++
					}
					if r.Recalled[j] == ref[j] {
						r.DetectorMatch++
					}
				}
				if songs[1-i][Cue+j] == m {
					r.WrongTrack++
				}
			}
		}
		results = append(results, r)
	}
	return results, nil
}
