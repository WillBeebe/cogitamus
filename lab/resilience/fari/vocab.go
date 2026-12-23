// Package fari defines bounded Fari decision vocabularies, depth-8 scene memory
// packing, compiled Fari 2 control policies, and the 6-turn moving-cup golden
// episode verifier for Cogitamus resilient intelligence (resilience-v1).
//
// This package is strictly worker-facing and never imports lab/resilience/sealed.
package fari

import (
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// Depth pins the bounded sliding-window memory depth matching memoria/scene
	// and spec.DefaultBudgets().MaxMemorySlots.
	Depth = 8

	// Unknown is the explicit abstention token placed at index 0 of every
	// bounded vocabulary.
	Unknown = spec.Unknown

	// UnknownIndex is the canonical uint8 code for Unknown across all vocabularies.
	UnknownIndex uint8 = 0

	// MaxFramesPerObservation matches spec.DefaultBudgets().MaxFramesPerObservation.
	MaxFramesPerObservation = 3

	// MaxChallengeRounds matches spec.DefaultBudgets().MaxChallengeRounds.
	MaxChallengeRounds = 1
)

// ControlID identifies one of the four independent experimental control switches
// (D=Depth, N=Noise, L=Lateral, C=360-degree).
type ControlID string

const (
	ControlD ControlID = ControlID(spec.SwitchDepth)
	ControlN ControlID = ControlID(spec.SwitchNoise)
	ControlL ControlID = ControlID(spec.SwitchLateral)
	ControlC ControlID = ControlID(spec.SwitchThreeSixty)

	ControlDepth      = ControlD
	ControlNoise      = ControlN
	ControlLateral    = ControlL
	ControlThreeSixty = ControlC
)

var controlIDs = []ControlID{ControlD, ControlN, ControlL, ControlC}

// Controls returns an independent copy of the four ControlID switches (D, N, L, C).
func Controls() []ControlID { return slices.Clone(controlIDs) }

// Valid reports whether c is one of D, N, L, or C.
func (c ControlID) Valid() bool {
	switch c {
	case ControlD, ControlN, ControlL, ControlC:
		return true
	default:
		return false
	}
}

// SwitchRole converts c to the matching spec.SwitchRole.
func (c ControlID) SwitchRole() spec.SwitchRole {
	return spec.SwitchRole(c)
}

// SlotID converts c to the matching spec.SlotID.
func (c ControlID) SlotID() spec.SlotID {
	return spec.SlotID(c)
}

// ControlFromSwitchRole converts a spec.SwitchRole into a valid ControlID.
func ControlFromSwitchRole(r spec.SwitchRole) (ControlID, bool) {
	c := ControlID(r)
	return c, c.Valid()
}

// CoordinateFrame identifies a bounded observation coordinate frame with
// FrameUnknown at index 0.
type CoordinateFrame string

const (
	FrameUnknown            CoordinateFrame = Unknown
	FrameMainCamera         CoordinateFrame = "main_camera"
	FrameAlternateCamera    CoordinateFrame = "alternate_camera"
	FrameMirroredHorizontal CoordinateFrame = "mirrored_horizontal"
	FrameMirroredVertical   CoordinateFrame = "mirrored_vertical"
	FrameRotated180         CoordinateFrame = "rotated_180"
	FrameWorld              CoordinateFrame = "world"
)

var frameVocab = []string{
	string(FrameUnknown),
	string(FrameMainCamera),
	string(FrameAlternateCamera),
	string(FrameMirroredHorizontal),
	string(FrameMirroredVertical),
	string(FrameRotated180),
	string(FrameWorld),
}

// Frames returns an independent copy of the closed coordinate-frame vocabulary
// with "unknown" at index 0.
func Frames() []string { return slices.Clone(frameVocab) }

// Valid reports whether f belongs to the closed coordinate-frame vocabulary.
func (f CoordinateFrame) Valid() bool {
	return slices.Contains(frameVocab, string(f))
}

// IsMirroredHorizontal reports whether f flips the horizontal left/right axis
// relative to main_camera coordinates.
func (f CoordinateFrame) IsMirroredHorizontal() bool {
	return f == FrameMirroredHorizontal || f == FrameRotated180
}

// IsMirroredVertical reports whether f flips the vertical top/bottom axis
// relative to main_camera coordinates.
func (f CoordinateFrame) IsMirroredVertical() bool {
	return f == FrameMirroredVertical || f == FrameRotated180
}

// IsValidFrame reports whether v belongs to the closed coordinate-frame vocabulary.
func IsValidFrame(v string) bool { return v != "" && slices.Contains(frameVocab, v) }

// EncodeFrame maps a coordinate-frame string to its uint8 index (0 for unknown).
func EncodeFrame(v string) uint8 { return Code(frameVocab, v) }

// DecodeFrame maps a uint8 frame index back to its string token (or Unknown).
func DecodeFrame(idx uint8) string { return Label(frameVocab, idx) }

// ReflectHorizontal reflects a bounded horizontal token across left <-> right.
func ReflectHorizontal(h string) string {
	switch h {
	case "left":
		return "right"
	case "right":
		return "left"
	case "center":
		return "center"
	default:
		return Unknown
	}
}

// ReflectVertical reflects a bounded vertical token across top <-> bottom.
func ReflectVertical(v string) string {
	switch v {
	case "top":
		return "bottom"
	case "bottom":
		return "top"
	case "center":
		return "center"
	default:
		return Unknown
	}
}

// AlignHorizontalToMain transforms a horizontal reading from frame into
// main_camera coordinates. Unknown or unsupported frames yield Unknown.
func AlignHorizontalToMain(frame CoordinateFrame, h string) string {
	if !IsValidHorizontal(h) || h == Unknown || !frame.Valid() || frame == FrameUnknown {
		return Unknown
	}
	if frame.IsMirroredHorizontal() {
		return ReflectHorizontal(h)
	}
	return h
}

// AlignVerticalToMain transforms a vertical reading from frame into
// main_camera coordinates. Unknown or unsupported frames yield Unknown.
func AlignVerticalToMain(frame CoordinateFrame, v string) string {
	if !IsValidVertical(v) || v == Unknown || !frame.Valid() || frame == FrameUnknown {
		return Unknown
	}
	if frame.IsMirroredVertical() {
		return ReflectVertical(v)
	}
	return v
}

// IsFrameCompatibleWithMain reports whether field in frame requires no axis
// inversion to compare directly with main_camera coordinates.
func IsFrameCompatibleWithMain(frame CoordinateFrame, field spec.EstimateField) bool {
	if !frame.Valid() || frame == FrameUnknown {
		return false
	}
	switch field {
	case spec.FieldHorizontal:
		return !frame.IsMirroredHorizontal()
	case spec.FieldVertical:
		return !frame.IsMirroredVertical()
	case spec.FieldObject, spec.FieldColor, spec.FieldAction:
		return true
	default:
		return false
	}
}

// Challenge reason constants aligned with lab/resilience/spec.
const (
	ReasonMissingDependency = spec.ReasonMissingDependency
	ReasonAxisMismatch      = spec.ReasonAxisMismatch
	ReasonLineageBreak      = spec.ReasonLineageBreak
	ReasonSubjectMismatch   = spec.ReasonSubjectMismatch
	ReasonStaleReference    = spec.ReasonStaleReference
	ReasonCorroboratedDepth = spec.ReasonCorroboratedDepth
	ReasonTransientOutlier  = spec.ReasonTransientOutlier
	ReasonSustainedChange   = spec.ReasonSustainedChange
	ReasonFlickerRepair     = spec.ReasonFlickerRepair
	ReasonUnreliableWindow  = spec.ReasonUnreliableWindow
	ReasonCorroboration     = spec.ReasonCorroboration
	ReasonPeerContradiction = spec.ReasonPeerContradiction
	ReasonSharedOriginEcho  = spec.ReasonSharedOriginEcho
	ReasonMirroredFrame     = spec.ReasonMirroredFrame
	ReasonRivalExplanation  = spec.ReasonRivalExplanation
	ReasonReferentShift     = spec.ReasonReferentShift
	ReasonReversedOrder     = spec.ReasonReversedOrder
	ReasonUnresolvedRival   = spec.ReasonUnresolvedRival
)

var challengeReasons = []spec.ChallengeReason{
	ReasonMissingDependency,
	ReasonAxisMismatch,
	ReasonLineageBreak,
	ReasonSubjectMismatch,
	ReasonStaleReference,
	ReasonCorroboratedDepth,
	ReasonTransientOutlier,
	ReasonSustainedChange,
	ReasonFlickerRepair,
	ReasonUnreliableWindow,
	ReasonCorroboration,
	ReasonPeerContradiction,
	ReasonSharedOriginEcho,
	ReasonMirroredFrame,
	ReasonRivalExplanation,
	ReasonReferentShift,
	ReasonReversedOrder,
	ReasonUnresolvedRival,
}

var reasonVocab = []string{
	Unknown,
	string(ReasonMissingDependency),
	string(ReasonAxisMismatch),
	string(ReasonLineageBreak),
	string(ReasonSubjectMismatch),
	string(ReasonStaleReference),
	string(ReasonCorroboratedDepth),
	string(ReasonTransientOutlier),
	string(ReasonSustainedChange),
	string(ReasonFlickerRepair),
	string(ReasonUnreliableWindow),
	string(ReasonCorroboration),
	string(ReasonPeerContradiction),
	string(ReasonSharedOriginEcho),
	string(ReasonMirroredFrame),
	string(ReasonRivalExplanation),
	string(ReasonReferentShift),
	string(ReasonReversedOrder),
	string(ReasonUnresolvedRival),
}

// ChallengeReasons returns an independent slice of all closed ChallengeReason codes.
func ChallengeReasons() []spec.ChallengeReason { return slices.Clone(challengeReasons) }

// Reasons returns the bounded challenge-reason vocabulary with "unknown" at index 0.
func Reasons() []string { return slices.Clone(reasonVocab) }

// IsValidReason reports whether v is in the closed challenge-reason vocabulary.
func IsValidReason(v string) bool { return v != "" && slices.Contains(reasonVocab, v) }

// EncodeReason encodes a challenge reason string into its bounded uint8 index.
func EncodeReason(v string) uint8 { return Code(reasonVocab, v) }

// DecodeReason decodes a uint8 challenge reason index (0 returns Unknown).
func DecodeReason(idx uint8) string { return Label(reasonVocab, idx) }

// Abstention reason constants aligned with lab/resilience/spec.
const (
	AbstainInsufficientEvidence = spec.AbstainInsufficientEvidence
	AbstainConflictingEvidence  = spec.AbstainConflictingEvidence
	AbstainMissingSource        = spec.AbstainMissingSource
	AbstainNotObserved          = spec.AbstainNotObserved
	AbstainStaleEvidence        = spec.AbstainStaleEvidence
	AbstainUnauthorizedScope    = spec.AbstainUnauthorizedScope
	AbstainTimeout              = spec.AbstainTimeout
	AbstainUnavailable          = spec.AbstainUnavailable
	AbstainMalformed            = spec.AbstainMalformed
)

var abstentionReasons = []spec.AbstentionReason{
	AbstainInsufficientEvidence,
	AbstainConflictingEvidence,
	AbstainMissingSource,
	AbstainNotObserved,
	AbstainStaleEvidence,
	AbstainUnauthorizedScope,
	AbstainTimeout,
	AbstainUnavailable,
	AbstainMalformed,
}

var abstainVocab = []string{
	Unknown,
	string(AbstainInsufficientEvidence),
	string(AbstainConflictingEvidence),
	string(AbstainMissingSource),
	string(AbstainNotObserved),
	string(AbstainStaleEvidence),
	string(AbstainUnauthorizedScope),
	string(AbstainTimeout),
	string(AbstainUnavailable),
	string(AbstainMalformed),
}

// AbstentionReasons returns an independent slice of all closed AbstentionReason codes.
func AbstentionReasons() []spec.AbstentionReason { return slices.Clone(abstentionReasons) }

// Abstentions returns the bounded abstention-reason vocabulary with "unknown" at index 0.
func Abstentions() []string { return slices.Clone(abstainVocab) }

// IsValidAbstention reports whether v is in the closed abstention vocabulary.
func IsValidAbstention(v string) bool { return v != "" && slices.Contains(abstainVocab, v) }

// EncodeAbstention encodes an abstention reason string into its bounded uint8 index.
func EncodeAbstention(v string) uint8 { return Code(abstainVocab, v) }

// DecodeAbstention decodes a uint8 abstention reason index (0 returns Unknown).
func DecodeAbstention(idx uint8) string { return Label(abstainVocab, idx) }

// Objects returns an independent copy of the closed object vocabulary (unknown at index 0).
func Objects() []string { return spec.Objects() }

// Colors returns an independent copy of the closed color vocabulary (unknown at index 0).
func Colors() []string { return spec.Colors() }

// Positions returns an independent copy of the closed position vocabulary (unknown at index 0).
func Positions() []string { return spec.Positions() }

// Horizontals returns an independent copy of the closed horizontal-axis vocabulary (unknown at index 0).
func Horizontals() []string { return spec.Horizontals() }

// Verticals returns an independent copy of the closed vertical-axis vocabulary (unknown at index 0).
func Verticals() []string { return spec.Verticals() }

// Actions returns an independent copy of the closed action vocabulary (unknown at index 0).
func Actions() []string { return spec.Actions() }

// Booleans returns an independent copy of the closed boolean vocabulary (unknown at index 0).
func Booleans() []string { return spec.Booleans() }

// SceneVocabulary returns independent slices for every closed scene vocabulary.
func SceneVocabulary() map[string][]string { return spec.SceneVocabulary() }

// IsValidObject reports whether v is in the closed object vocabulary.
func IsValidObject(v string) bool { return spec.IsValidObject(v) }

// IsValidColor reports whether v is in the closed color vocabulary.
func IsValidColor(v string) bool { return spec.IsValidColor(v) }

// IsValidPosition reports whether v is in the closed single-axis position vocabulary.
func IsValidPosition(v string) bool { return spec.IsValidPosition(v) }

// IsValidHorizontal reports whether v is in the closed horizontal-axis vocabulary.
func IsValidHorizontal(v string) bool { return spec.IsValidHorizontal(v) }

// IsValidVertical reports whether v is in the closed vertical-axis vocabulary.
func IsValidVertical(v string) bool { return spec.IsValidVertical(v) }

// IsValidAction reports whether v is in the closed action vocabulary.
func IsValidAction(v string) bool { return spec.IsValidAction(v) }

// IsValidBoolean reports whether v is in the closed boolean vocabulary.
func IsValidBoolean(v string) bool { return spec.IsValidBoolean(v) }

// IsValidAnswer reports whether v is a valid bounded probe answer or Unknown.
func IsValidAnswer(v string) bool { return spec.IsValidAnswer(v) }

// SplitPosition splits a historical single-axis position into horizontal and vertical axes.
func SplitPosition(pos string) (horizontal, vertical string, err error) {
	return spec.SplitPosition(pos)
}

// Code projects v into its bounded uint8 vocabulary index, returning UnknownIndex (0)
// when v is Unknown or outside vocab.
func Code(vocab []string, v string) uint8 {
	i := slices.Index(vocab, v)
	if i < 1 {
		return UnknownIndex
	}
	return uint8(i)
}

// Label converts a bounded uint8 index back to its vocabulary token, returning
// Unknown for index 0 or out-of-range indices.
func Label(vocab []string, idx uint8) string {
	if idx == UnknownIndex || int(idx) >= len(vocab) {
		return Unknown
	}
	return vocab[idx]
}

// Typed index helpers for bounded packing.
func EncodeObject(v string) uint8     { return Code(Objects(), v) }
func DecodeObject(idx uint8) string   { return Label(Objects(), idx) }
func EncodeColor(v string) uint8      { return Code(Colors(), v) }
func DecodeColor(idx uint8) string    { return Label(Colors(), idx) }
func EncodePosition(v string) uint8   { return Code(Positions(), v) }
func DecodePosition(idx uint8) string { return Label(Positions(), idx) }
func EncodeHorizontal(v string) uint8 { return Code(Horizontals(), v) }
func DecodeHorizontal(idx uint8) string {
	return Label(Horizontals(), idx)
}
func EncodeVertical(v string) uint8   { return Code(Verticals(), v) }
func DecodeVertical(idx uint8) string { return Label(Verticals(), idx) }
func EncodeAction(v string) uint8     { return Code(Actions(), v) }
func DecodeAction(idx uint8) string   { return Label(Actions(), idx) }
func EncodeBoolean(v string) uint8    { return Code(Booleans(), v) }
func DecodeBoolean(idx uint8) string  { return Label(Booleans(), idx) }

// Entry packs the five two-axis scene attributes (Object, Color, Horizontal,
// Vertical, Action) into bounded uint8 vocabulary indices with 0 == unknown.
type Entry [5]uint8

// SceneEstimate captures the five bounded attributes decoded from an Entry.
type SceneEstimate struct {
	Object     string `json:"object"`
	Color      string `json:"color"`
	Horizontal string `json:"horizontal"`
	Vertical   string `json:"vertical"`
	Action     string `json:"action"`
}

// PackEstimate projects a SceneEstimate into a bounded uint8 Entry.
func PackEstimate(e SceneEstimate) Entry {
	return Entry{
		EncodeObject(e.Object),
		EncodeColor(e.Color),
		EncodeHorizontal(e.Horizontal),
		EncodeVertical(e.Vertical),
		EncodeAction(e.Action),
	}
}

// UnpackEntry decodes a bounded Entry back into a SceneEstimate (with Unknown for 0).
func UnpackEntry(v Entry) SceneEstimate {
	return SceneEstimate{
		Object:     DecodeObject(v[0]),
		Color:      DecodeColor(v[1]),
		Horizontal: DecodeHorizontal(v[2]),
		Vertical:   DecodeVertical(v[3]),
		Action:     DecodeAction(v[4]),
	}
}

// Session holds up to Depth (8) packed scene entries in a sliding ring buffer.
// Matching memoria/scene, Remember advances time even on all-unknown abstentions
// so "last" never silently retrieves a stale guess.
type Session struct {
	recent [Depth]Entry
}

// Remember pushes e into slot 0 and shifts prior entries back by one turn.
func (s *Session) Remember(e SceneEstimate) {
	copy(s.recent[1:], s.recent[:Depth-1])
	s.recent[0] = PackEstimate(e)
}

// RememberSpec pushes the five scene attributes of a spec.Estimate into s.
func (s *Session) RememberSpec(e spec.Estimate) {
	s.Remember(SceneEstimate{
		Object:     e.Object,
		Color:      e.Color,
		Horizontal: e.Horizontal,
		Vertical:   e.Vertical,
		Action:     e.Action,
	})
}

// Recall returns the entry at offset turns back (0 is newest) and whether any
// attribute in that slot is non-unknown.
func (s *Session) Recall(offset int) (SceneEstimate, bool) {
	if offset < 0 || offset >= Depth {
		return SceneEstimate{}, false
	}
	v := s.recent[offset]
	return UnpackEntry(v), v != Entry{}
}

// Find returns the most recent entry matching object (never Unknown or a substitute).
func (s *Session) Find(object string) (SceneEstimate, bool) {
	k := EncodeObject(object)
	if k == UnknownIndex {
		return SceneEstimate{}, false
	}
	for i, v := range s.recent {
		if v[0] == k {
			return s.Recall(i)
		}
	}
	return SceneEstimate{}, false
}

// Clear zeroes all Depth slots in s.
func (s *Session) Clear() { *s = Session{} }
