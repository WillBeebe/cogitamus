// Package synth implements deterministic synthetic 2-view, 6-turn,
// 10-probe world generation for Cogitamus resilient intelligence (Pkg 01).
//
// It strictly separates worker-facing PublicWorld records from evaluator-only
// WorldTruth records, uses keyed crypto/sha256 + math/rand/v2 (never global
// math/rand), enforces disjoint seed and ID namespaces across all five
// spec.WorldSplits, and never imports lab/resilience/sealed.
package synth

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// SplitMetadata pins the disjoint seed range, ID namespace prefix, scene
// family prefix, object pool, and view frame templates assigned to a WorldSplit.
type SplitMetadata struct {
	Split          spec.WorldSplit
	Code           string
	MinSeed        uint64
	MaxSeed        uint64
	SeedRangeLabel string
	SceneFamily    string
	Objects        []string
	AlphaFrames    []fari.CoordinateFrame
	BetaFrames     []fari.CoordinateFrame
}

type splitDefinition struct {
	meta        SplitMetadata
	objects     []string
	alphaFrames []fari.CoordinateFrame
	betaFrames  []fari.CoordinateFrame
}

var splitDefinitions = map[spec.WorldSplit]splitDefinition{
	spec.SplitDevelopment: {
		meta: SplitMetadata{
			Split:          spec.SplitDevelopment,
			Code:           "dev",
			MinSeed:        0x1000_0000_0000_0000,
			MaxSeed:        0x1FFF_FFFF_FFFF_FFFF,
			SeedRangeLabel: "dev-0x1000-0x1fff",
			SceneFamily:    "fam-dev-tabletop",
		},
		objects:     []string{"cup", "mug", "glass", "bottle", "can", "bowl", "plate", "spoon", "fork", "knife"},
		alphaFrames: []fari.CoordinateFrame{fari.FrameMainCamera},
		betaFrames:  []fari.CoordinateFrame{fari.FrameMirroredHorizontal, fari.FrameAlternateCamera},
	},
	spec.SplitPractice: {
		meta: SplitMetadata{
			Split:          spec.SplitPractice,
			Code:           "prc",
			MinSeed:        0x2000_0000_0000_0000,
			MaxSeed:        0x2FFF_FFFF_FFFF_FFFF,
			SeedRangeLabel: "prc-0x2000-0x2fff",
			SceneFamily:    "fam-prc-desk",
		},
		objects:     []string{"book", "notebook", "paper", "pen", "pencil", "card", "keys", "wallet", "bag", "backpack"},
		alphaFrames: []fari.CoordinateFrame{fari.FrameMainCamera},
		betaFrames:  []fari.CoordinateFrame{fari.FrameMirroredHorizontal, fari.FrameAlternateCamera, fari.FrameRotated180},
	},
	spec.SplitSelection: {
		meta: SplitMetadata{
			Split:          spec.SplitSelection,
			Code:           "sel",
			MinSeed:        0x3000_0000_0000_0000,
			MaxSeed:        0x3FFF_FFFF_FFFF_FFFF,
			SeedRangeLabel: "sel-0x3000-0x3fff",
			SceneFamily:    "fam-sel-media",
		},
		objects:     []string{"phone", "tablet", "laptop", "monitor", "keyboard", "mouse", "headphones", "microphone", "speaker", "remote"},
		alphaFrames: []fari.CoordinateFrame{fari.FrameMainCamera},
		betaFrames:  []fari.CoordinateFrame{fari.FrameMirroredHorizontal, fari.FrameRotated180, fari.FrameAlternateCamera},
	},
	spec.SplitConfirmation: {
		meta: SplitMetadata{
			Split:          spec.SplitConfirmation,
			Code:           "cnf",
			MinSeed:        0x4000_0000_0000_0000,
			MaxSeed:        0x4FFF_FFFF_FFFF_FFFF,
			SeedRangeLabel: "cnf-0x4000-0x4fff",
			SceneFamily:    "fam-cnf-room",
		},
		objects:     []string{"chair", "desk", "table", "couch", "lamp", "clock", "screen", "plant", "flower", "box"},
		alphaFrames: []fari.CoordinateFrame{fari.FrameMainCamera},
		betaFrames:  []fari.CoordinateFrame{fari.FrameMirroredHorizontal, fari.FrameRotated180, fari.FrameAlternateCamera},
	},
	spec.SplitReplication: {
		meta: SplitMetadata{
			Split:          spec.SplitReplication,
			Code:           "rep",
			MinSeed:        0x5000_0000_0000_0000,
			MaxSeed:        0x5FFF_FFFF_FFFF_FFFF,
			SeedRangeLabel: "rep-0x5000-0x5fff",
			SceneFamily:    "fam-rep-workbench",
		},
		objects:     []string{"toy", "ball", "tool", "guitar", "watch", "cable", "charger", "controller", "hat", "glasses"},
		alphaFrames: []fari.CoordinateFrame{fari.FrameWorld, fari.FrameMainCamera},
		betaFrames:  []fari.CoordinateFrame{fari.FrameMirroredVertical, fari.FrameRotated180},
	},
}

var allSplits = []spec.WorldSplit{
	spec.SplitDevelopment,
	spec.SplitPractice,
	spec.SplitSelection,
	spec.SplitConfirmation,
	spec.SplitReplication,
}

// AllSplits returns a defensive slice of all five supported WorldSplit values.
func AllSplits() []spec.WorldSplit {
	return slices.Clone(allSplits)
}

// SplitNamespace returns the disjoint seed, ID, scene-family, and object
// metadata assigned to split.
func SplitNamespace(split spec.WorldSplit) (SplitMetadata, error) {
	def, ok := splitDefinitions[split]
	if !ok {
		return SplitMetadata{}, fmt.Errorf("%w: %q", spec.ErrInvalidSplit, split)
	}
	out := def.meta
	out.Objects = slices.Clone(def.objects)
	out.AlphaFrames = slices.Clone(def.alphaFrames)
	out.BetaFrames = slices.Clone(def.betaFrames)
	return out, nil
}

// ValidateSplitSeed verifies that seed lies strictly inside split's disjoint
// uint64 seed range.
func ValidateSplitSeed(split spec.WorldSplit, seed uint64) error {
	def, ok := splitDefinitions[split]
	if !ok {
		return fmt.Errorf("%w: %q", spec.ErrInvalidSplit, split)
	}
	if seed < def.meta.MinSeed || seed > def.meta.MaxSeed {
		return fmt.Errorf("%w: seed 0x%016x outside %s range [0x%016x..0x%016x]",
			spec.ErrInvalidSplit, seed, split, def.meta.MinSeed, def.meta.MaxSeed)
	}
	return nil
}

// ValidateSplitID verifies that id carries split's disjoint namespace prefix
// segment (e.g., "<kind>-<splitcode>-<hex>").
func ValidateSplitID(split spec.WorldSplit, id string) error {
	def, ok := splitDefinitions[split]
	if !ok {
		return fmt.Errorf("%w: %q", spec.ErrInvalidSplit, split)
	}
	if !spec.IsValidID(id) {
		return fmt.Errorf("%w: %q", spec.ErrInvalidID, id)
	}
	marker := "-" + def.meta.Code + "-"
	if !strings.Contains(id, marker) {
		return fmt.Errorf("%w: id %q missing split namespace %q", spec.ErrInvalidSplit, id, def.meta.Code)
	}
	return nil
}

// SplitFromID infers the WorldSplit from an opaque split-namespaced ID.
func SplitFromID(id string) (spec.WorldSplit, bool) {
	for _, s := range allSplits {
		def := splitDefinitions[s]
		if strings.Contains(id, "-"+def.meta.Code+"-") {
			return s, true
		}
	}
	return "", false
}

func transformLineageForFrame(frame fari.CoordinateFrame) []string {
	switch frame {
	case fari.FrameMainCamera, fari.FrameUnknown:
		return []string{"raw_capture"}
	case fari.FrameWorld:
		return []string{"raw_capture", "world_align"}
	case fari.FrameAlternateCamera:
		return []string{"raw_capture", "perspective_shift"}
	case fari.FrameMirroredHorizontal:
		return []string{"raw_capture", "mirror_horizontal"}
	case fari.FrameMirroredVertical:
		return []string{"raw_capture", "mirror_vertical"}
	case fari.FrameRotated180:
		return []string{"raw_capture", "rotate_180"}
	default:
		return []string{"raw_capture"}
	}
}
