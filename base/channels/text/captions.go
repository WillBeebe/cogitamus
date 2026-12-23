package text

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/WillBeebe/cogitamus/base/channels"
)

var (
	ErrInvalidCaption   = errors.New("text: invalid caption cue")
	ErrInvalidCueID     = errors.New("text: missing or invalid cue ID")
	ErrInvalidCueTiming = errors.New("text: invalid caption cue timing")
	ErrStaleRevision    = errors.New("text: stale or duplicate caption revision")
	ErrCaptionFinalized = errors.New("text: caption cue already finalized")
)

// CaptionCue represents a Channel 2 timed caption revision with explicit
// identity, StartPTS/EndPTS bounds, monotonic 64-bit revision, finality, and
// strict UTF-8 caption text. Marshaling via MarshalCaptionCue embeds CueID,
// timing, full 64-bit Revision, and Final directly inside the authenticated
// application payload (preserved unchanged so wire Header.SourceSeq and 32-bit
// Header.Revision remain separate transport counters).
type CaptionCue struct {
	Domain          channels.Domain
	CueID           string
	StartPTS        time.Duration
	EndPTS          time.Duration
	Revision        uint64
	Final           bool
	Text            string
	ObservationOnly bool
}

// Validate checks cue identity, strict UTF-8 text, and non-negative monotonic
// timing bounds (0 <= StartPTS <= EndPTS).
func (c CaptionCue) Validate() error {
	if strings.TrimSpace(c.CueID) == "" {
		return ErrInvalidCueID
	}
	if !utf8.ValidString(c.CueID) {
		return fmt.Errorf("%w: non-UTF-8 cue ID", ErrInvalidUTF8)
	}
	if c.StartPTS < 0 || c.EndPTS < c.StartPTS {
		return fmt.Errorf("%w: start=%s end=%s", ErrInvalidCueTiming, c.StartPTS, c.EndPTS)
	}
	if !utf8.ValidString(c.Text) {
		return ErrInvalidUTF8
	}
	return nil
}

// RevisionMeta returns matching ledger RevisionMeta for this caption cue.
func (c CaptionCue) RevisionMeta() channels.RevisionMeta {
	return channels.RevisionMeta{
		CueID:    c.CueID,
		Revision: c.Revision,
		Final:    c.Final,
	}
}

// IsObservationOnly reports whether this caption cue is strictly passive.
func (c CaptionCue) IsObservationOnly() bool {
	return c.ObservationOnly && !c.CanExecute()
}

// CanExecute always returns false; caption observations have zero command
// execution authority.
func (CaptionCue) CanExecute() bool { return false }

type wireCaptionCue struct {
	CueID           string `json:"cue_id"`
	StartPTSNS      int64  `json:"start_pts_ns"`
	EndPTSNS        int64  `json:"end_pts_ns"`
	Revision        uint64 `json:"revision"`
	Final           bool   `json:"final"`
	Text            string `json:"text"`
	ObservationOnly *bool  `json:"observation_only,omitempty"`
}

// MarshalCaptionCue serializes cue into deterministic UTF-8 JSON bytes.
func MarshalCaptionCue(cue CaptionCue) ([]byte, error) {
	if err := cue.Validate(); err != nil {
		return nil, err
	}
	obs := true
	wire := wireCaptionCue{
		CueID:           cue.CueID,
		StartPTSNS:      cue.StartPTS.Nanoseconds(),
		EndPTSNS:        cue.EndPTS.Nanoseconds(),
		Revision:        cue.Revision,
		Final:           cue.Final,
		Text:            cue.Text,
		ObservationOnly: &obs,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(wire); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// ParseCaptionCue parses strict UTF-8 JSON caption bytes into a validated
// CaptionCue with Domain=channels.Captions and ObservationOnly=true.
func ParseCaptionCue(raw []byte) (CaptionCue, error) {
	if len(raw) == 0 {
		return CaptionCue{}, ErrEmptyInput
	}
	if !utf8.Valid(raw) {
		return CaptionCue{}, ErrInvalidUTF8
	}
	var wire wireCaptionCue
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return CaptionCue{}, fmt.Errorf("%w: %v", ErrInvalidCaption, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return CaptionCue{}, fmt.Errorf("%w: trailing JSON tokens", ErrInvalidCaption)
	}
	if wire.ObservationOnly != nil && !*wire.ObservationOnly {
		return CaptionCue{}, fmt.Errorf("%w: observation_only=false is prohibited", ErrNonObservationRejected)
	}
	cue := CaptionCue{
		Domain:          channels.Captions,
		CueID:           wire.CueID,
		StartPTS:        time.Duration(wire.StartPTSNS),
		EndPTS:          time.Duration(wire.EndPTSNS),
		Revision:        wire.Revision,
		Final:           wire.Final,
		Text:            wire.Text,
		ObservationOnly: true,
	}
	if err := cue.Validate(); err != nil {
		return CaptionCue{}, err
	}
	return cue, nil
}

// ParseTimedCue parses a WebVTT-style cue string ("HH:MM:SS.mmm --> HH:MM:SS.mmm\ntext")
// alongside explicit CueID, Revision, and Final metadata.
func ParseTimedCue(cueID string, revision uint64, final bool, timedText string) (CaptionCue, error) {
	if !utf8.ValidString(timedText) {
		return CaptionCue{}, ErrInvalidUTF8
	}
	header, body, ok := strings.Cut(timedText, "\n")
	if !ok {
		return CaptionCue{}, fmt.Errorf("%w: missing cue timing separator", ErrInvalidCueTiming)
	}
	startStr, endStr, ok := strings.Cut(header, " --> ")
	if !ok {
		return CaptionCue{}, fmt.Errorf("%w: missing ' --> ' cue range", ErrInvalidCueTiming)
	}
	startPTS, err := parseTimestamp(strings.TrimSpace(startStr))
	if err != nil {
		return CaptionCue{}, fmt.Errorf("%w: invalid start timestamp: %v", ErrInvalidCueTiming, err)
	}
	endPTS, err := parseTimestamp(strings.TrimSpace(endStr))
	if err != nil {
		return CaptionCue{}, fmt.Errorf("%w: invalid end timestamp: %v", ErrInvalidCueTiming, err)
	}
	cue := CaptionCue{
		Domain:          channels.Captions,
		CueID:           cueID,
		StartPTS:        startPTS,
		EndPTS:          endPTS,
		Revision:        revision,
		Final:           final,
		Text:            body,
		ObservationOnly: true,
	}
	if err := cue.Validate(); err != nil {
		return CaptionCue{}, err
	}
	return cue, nil
}

func parseTimestamp(s string) (time.Duration, error) {
	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0, errors.New("expected HH:MM:SS.mmm")
	}
	hours, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || hours < 0 {
		return 0, errors.New("bad hours")
	}
	mins, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || mins < 0 || mins >= 60 {
		return 0, errors.New("bad minutes")
	}
	secPart, msPart, ok := strings.Cut(parts[2], ".")
	if !ok || len(msPart) != 3 {
		return 0, errors.New("expected SS.mmm")
	}
	secs, err := strconv.ParseInt(secPart, 10, 64)
	if err != nil || secs < 0 || secs >= 60 {
		return 0, errors.New("bad seconds")
	}
	ms, err := strconv.ParseInt(msPart, 10, 64)
	if err != nil || ms < 0 || ms >= 1000 {
		return 0, errors.New("bad milliseconds")
	}
	return time.Duration(hours)*time.Hour +
		time.Duration(mins)*time.Minute +
		time.Duration(secs)*time.Second +
		time.Duration(ms)*time.Millisecond, nil
}

// CaptionTracker tracks committed cue revisions per epoch, enforcing strictly
// monotonic Revision updates per CueID and permanently protecting committed
// finality against subsequent mutations.
type CaptionTracker struct {
	mu   sync.RWMutex
	cues map[string]CaptionCue
}

// NewCaptionTracker constructs an empty concurrency-safe CaptionTracker.
func NewCaptionTracker() *CaptionTracker {
	return &CaptionTracker{
		cues: make(map[string]CaptionCue),
	}
}

// CanApply checks without mutating state whether cue satisfies revision
// monotonicity and finality protection rules.
func (t *CaptionTracker) CanApply(cue CaptionCue) error {
	if err := cue.Validate(); err != nil {
		return err
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.checkLocked(cue)
}

func (t *CaptionTracker) checkLocked(cue CaptionCue) error {
	prev, exists := t.cues[cue.CueID]
	if !exists {
		return nil
	}
	if prev.Final {
		return fmt.Errorf("%w: cue %q committed final at revision %d (rejected revision %d)", ErrCaptionFinalized, cue.CueID, prev.Revision, cue.Revision)
	}
	if cue.Revision <= prev.Revision {
		return fmt.Errorf("%w: cue %q revision %d <= committed revision %d", ErrStaleRevision, cue.CueID, cue.Revision, prev.Revision)
	}
	return nil
}

// Apply validates cue and commits it if it advances the CueID's revision
// monotonically and the CueID has not already been finalized.
func (t *CaptionTracker) Apply(cue CaptionCue) error {
	if err := cue.Validate(); err != nil {
		return err
	}
	cue.Domain = channels.Captions
	cue.ObservationOnly = true

	t.mu.Lock()
	defer t.mu.Unlock()
	if err := t.checkLocked(cue); err != nil {
		return err
	}
	t.cues[cue.CueID] = cue
	return nil
}

// Get returns the latest committed CaptionCue for cueID, if present.
func (t *CaptionTracker) Get(cueID string) (CaptionCue, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	cue, ok := t.cues[cueID]
	return cue, ok
}

// IsFinal reports whether cueID has been committed with Final=true.
func (t *CaptionTracker) IsFinal(cueID string) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	cue, ok := t.cues[cueID]
	return ok && cue.Final
}

// Count returns the number of distinct cues currently tracked.
func (t *CaptionTracker) Count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.cues)
}

// Snapshot returns all committed cues sorted deterministically by StartPTS,
// EndPTS, and CueID.
func (t *CaptionTracker) Snapshot() []CaptionCue {
	t.mu.RLock()
	out := make([]CaptionCue, 0, len(t.cues))
	for _, cue := range t.cues {
		out = append(out, cue)
	}
	t.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartPTS != out[j].StartPTS {
			return out[i].StartPTS < out[j].StartPTS
		}
		if out[i].EndPTS != out[j].EndPTS {
			return out[i].EndPTS < out[j].EndPTS
		}
		return out[i].CueID < out[j].CueID
	})
	return out
}

// Reset clears all tracked cues for a new epoch.
func (t *CaptionTracker) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.cues)
}

// CaptionsAdapter implements Channel 2 (Captions) encoding, decoding,
// fragmentation, revision/finality enforcement, and scheduler Analyze binding.
type CaptionsAdapter struct {
	codec      Codec
	fragmenter *Fragmenter
	tracker    *CaptionTracker
}

// NewCaptionsAdapter constructs a Channel 2 Captions adapter bound to codec and
// an optional CaptionTracker (if non-nil, revisions and finality are enforced).
func NewCaptionsAdapter(codec Codec, tracker *CaptionTracker) (*CaptionsAdapter, error) {
	if codec == nil {
		return nil, ErrNilCodec
	}
	frag, err := NewFragmenter(codec, MaxWindowTokens, 0)
	if err != nil {
		return nil, err
	}
	return &CaptionsAdapter{
		codec:      codec,
		fragmenter: frag,
		tracker:    tracker,
	}, nil
}

// Codec returns the explicit codec configured on this adapter.
func (a *CaptionsAdapter) Codec() Codec {
	if a == nil {
		return nil
	}
	return a.codec
}

// Tracker returns the attached CaptionTracker, if any.
func (a *CaptionsAdapter) Tracker() *CaptionTracker {
	if a == nil {
		return nil
	}
	return a.tracker
}

// EncodeCue validates cue and encodes it into a packed eight-lane window.
func (a *CaptionsAdapter) EncodeCue(cue CaptionCue) ([]uint32, error) {
	if a == nil || a.codec == nil {
		return nil, ErrNilCodec
	}
	raw, err := MarshalCaptionCue(cue)
	if err != nil {
		return nil, err
	}
	return EncodeWindow(a.codec, raw)
}

// DecodeCue unpacks and validates a Channel 2 carrier window into CaptionCue.
func (a *CaptionsAdapter) DecodeCue(window []uint32) (CaptionCue, error) {
	if a == nil || a.codec == nil {
		return CaptionCue{}, ErrNilCodec
	}
	raw, err := DecodeWindow(a.codec, window)
	if err != nil {
		return CaptionCue{}, err
	}
	return ParseCaptionCue(raw)
}

// AcceptWindow decodes a Channel 2 carrier window and, when a CaptionTracker is
// attached, enforces monotonic revision and finality before returning the cue.
func (a *CaptionsAdapter) AcceptWindow(window []uint32) (CaptionCue, error) {
	cue, err := a.DecodeCue(window)
	if err != nil {
		return CaptionCue{}, err
	}
	if a.tracker != nil {
		if err := a.tracker.Apply(cue); err != nil {
			return CaptionCue{}, err
		}
	}
	return cue, nil
}

// FragmentCue splits an oversized serialized CaptionCue at UTF-8 character
// boundaries so each fragment window is <= 1,152 IDs.
func (a *CaptionsAdapter) FragmentCue(messageID string, cue CaptionCue) ([]FragmentWindow, error) {
	if a == nil || a.fragmenter == nil {
		return nil, ErrNilCodec
	}
	raw, err := MarshalCaptionCue(cue)
	if err != nil {
		return nil, err
	}
	return a.fragmenter.FragmentWindows(messageID, raw)
}

// ReassembleCue decodes and reassembles fragmented Channel 2 carrier windows
// using r and, when a CaptionTracker is attached, enforces revision/finality.
func (a *CaptionsAdapter) ReassembleCue(r *Reassembler, frag Fragment, window []uint32) (CaptionCue, bool, error) {
	if a == nil || a.codec == nil {
		return CaptionCue{}, false, ErrNilCodec
	}
	if r == nil {
		return CaptionCue{}, false, ErrInvalidFragment
	}
	raw, err := DecodeWindow(a.codec, window)
	if err != nil {
		return CaptionCue{}, false, err
	}
	if !utf8.Valid(raw) {
		return CaptionCue{}, false, ErrInvalidUTF8
	}
	frag.Payload = raw
	assembled, done, err := r.Add(frag)
	if err != nil || !done {
		return CaptionCue{}, false, err
	}
	cue, err := ParseCaptionCue(assembled)
	if err != nil {
		return CaptionCue{}, false, err
	}
	if a.tracker != nil {
		if err := a.tracker.Apply(cue); err != nil {
			return CaptionCue{}, false, err
		}
	}
	return cue, true, nil
}

// Analyze implements channels.Analyze for Channel 2 (Captions). When a
// CaptionTracker is attached, stale or post-finality updates are rejected
// without mutating committed tracker state.
func (a *CaptionsAdapter) Analyze(ctx context.Context, f channels.Frame) ([]uint32, error) {
	if a == nil || a.codec == nil {
		return nil, ErrNilCodec
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if f.Domain != channels.Captions {
		return nil, fmt.Errorf("%w: expected domain %d (captions), got %d", ErrWrongDomain, channels.Captions, f.Domain)
	}
	cue, err := ParseCaptionCue(f.Data)
	if err != nil {
		return nil, err
	}
	if a.tracker != nil {
		if err := a.tracker.CanApply(cue); err != nil {
			return nil, err
		}
	}
	payload := slices.Clone(f.Data)
	win, err := EncodeWindow(a.codec, payload)
	if err != nil {
		return nil, err
	}
	if a.tracker != nil {
		if err := a.tracker.Apply(cue); err != nil {
			return nil, err
		}
	}
	return win, nil
}
