package historical

import (
	"fmt"
	"path"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// StudyID identifies one of the three archived visual-memory-transfer runs.
type StudyID string

const (
	StudyOriginal   StudyID = "original"
	StudyHorizontal StudyID = "horizontal"
	StudyReview     StudyID = "review"
)

// AllStudies returns the three archived historical studies in canonical order.
func AllStudies() []StudyID {
	return []StudyID{StudyOriginal, StudyHorizontal, StudyReview}
}

// Valid reports whether s is a supported historical study identifier.
func (s StudyID) Valid() bool {
	switch s {
	case StudyOriginal, StudyHorizontal, StudyReview:
		return true
	default:
		return false
	}
}

// Slug returns a compact identifier token suitable for spec contract IDs.
func (s StudyID) Slug() string {
	switch s {
	case StudyOriginal:
		return "orig"
	case StudyHorizontal:
		return "horiz"
	case StudyReview:
		return "rev"
	default:
		return string(s)
	}
}

// RelDir returns the path of the study directory relative to testdataRoot.
func (s StudyID) RelDir() string {
	switch s {
	case StudyOriginal:
		return "visual-memory-transfer"
	case StudyHorizontal:
		return path.Join("visual-memory-transfer", "horizontal")
	case StudyReview:
		return path.Join("visual-memory-transfer", "review")
	default:
		return ""
	}
}

// RawSceneRecord captures the four single-axis scene attributes stored by
// memoria/scene and the visual-memory-transfer JSON archives.
type RawSceneRecord struct {
	Object   string `json:"object,omitempty"`
	Color    string `json:"color,omitempty"`
	Position string `json:"position,omitempty"`
	Action   string `json:"action,omitempty"`
}

// Normalized returns a copy with empty ("") attributes mapped to spec.Unknown.
func (r RawSceneRecord) Normalized() RawSceneRecord {
	norm := func(v string) string {
		if v == "" {
			return spec.Unknown
		}
		return v
	}
	return RawSceneRecord{
		Object:   norm(r.Object),
		Color:    norm(r.Color),
		Position: norm(r.Position),
		Action:   norm(r.Action),
	}
}

// ForLegacySession returns a copy with spec.Unknown mapped to "" matching
// memoria/scene's empty-string representation.
func (r RawSceneRecord) ForLegacySession() RawSceneRecord {
	blankUnknown := func(v string) string {
		if v == spec.Unknown {
			return ""
		}
		return v
	}
	return RawSceneRecord{
		Object:   blankUnknown(r.Object),
		Color:    blankUnknown(r.Color),
		Position: blankUnknown(r.Position),
		Action:   blankUnknown(r.Action),
	}
}

// HasKnown reports whether any attribute is non-empty and not spec.Unknown.
func (r RawSceneRecord) HasKnown() bool {
	n := r.Normalized()
	return n.Object != spec.Unknown ||
		n.Color != spec.Unknown ||
		n.Position != spec.Unknown ||
		n.Action != spec.Unknown
}

// Validate checks that each attribute (after "" -> spec.Unknown) belongs to
// spec's closed single-axis scene vocabulary.
func (r RawSceneRecord) Validate() error {
	n := r.Normalized()
	if !spec.IsValidObject(n.Object) {
		return fmt.Errorf("%w: invalid historical object %q", spec.ErrInvalidVocab, r.Object)
	}
	if !spec.IsValidColor(n.Color) {
		return fmt.Errorf("%w: invalid historical color %q", spec.ErrInvalidVocab, r.Color)
	}
	if !spec.IsValidPosition(n.Position) {
		return fmt.Errorf("%w: invalid historical position %q", spec.ErrInvalidVocab, r.Position)
	}
	if !spec.IsValidAction(n.Action) {
		return fmt.Errorf("%w: invalid historical action %q", spec.ErrInvalidVocab, r.Action)
	}
	return nil
}

// RawView models one turn in a history from fixture.json.
type RawView struct {
	Turn   int            `json:"Turn"`
	Prompt string         `json:"Prompt"`
	Truth  RawSceneRecord `json:"Truth"`
	Frames []string       `json:"Frames"`
	Hashes []string       `json:"Hashes"`
}

// RawProbe models one held-out question in a history from fixture.json.
type RawProbe struct {
	Question string `json:"Question"`
	Expected string `json:"Expected"`
	Sources  []int  `json:"Sources"`
	Kind     string `json:"Kind"`
}

// RawHistory models one synthetic 6-turn history from fixture.json.
type RawHistory struct {
	ID     int        `json:"ID"`
	Views  []RawView  `json:"Views"`
	Probes []RawProbe `json:"Probes"`
}

// RawEnrollment models one observer/reviewer enrollment entry from enrollment.json.
type RawEnrollment struct {
	History   int            `json:"History"`
	Turn      int            `json:"Turn"`
	Model     string         `json:"Model"`
	Response  string         `json:"Response"`
	Problem   string         `json:"Problem"`
	Estimate  RawSceneRecord `json:"Estimate"`
	ElapsedMS int64          `json:"ElapsedMS"`
}

// RawMemoryEntry models one observation entry in memories.json.
type RawMemoryEntry struct {
	Observation int `json:"Observation"`
	RawSceneRecord
}

// RawMemory models one frozen writer memory arm for one history in memories.json.
type RawMemory struct {
	History int              `json:"History"`
	Writer  string           `json:"Writer"`
	Entries []RawMemoryEntry `json:"Entries"`
}

// RawRecallResponse models the structured answer payload in recall.json.
type RawRecallResponse struct {
	Answer  string `json:"Answer"`
	Sources []int  `json:"Sources"`
}

// RawRecall models one fresh-reader call in recall.json or luna-join-recall.json.
type RawRecall struct {
	History       int               `json:"History"`
	Probe         int               `json:"Probe"`
	Memory        string            `json:"Memory"`
	Response      RawRecallResponse `json:"Response"`
	Problem       string            `json:"Problem"`
	ElapsedMS     int64             `json:"ElapsedMS"`
	RequestSHA256 string            `json:"RequestSHA256"`
}

// RawReviewReceipt models one text-only reviewer receipt in review/review-receipts.json.
type RawReviewReceipt struct {
	History       int            `json:"History"`
	Turn          int            `json:"Turn"`
	Reviewer      string         `json:"Reviewer"`
	Raw           string         `json:"Raw"`
	Problem       string         `json:"Problem"`
	RequestSHA256 string         `json:"RequestSHA256"`
	Before        RawSceneRecord `json:"Before"`
	After         RawSceneRecord `json:"After"`
	ElapsedMS     int64          `json:"ElapsedMS"`
}

// WriterSummary models one row of results.json Writers.
type WriterSummary struct {
	Model    string `json:"Model"`
	Object   int    `json:"Object"`
	Color    int    `json:"Color"`
	Position int    `json:"Position"`
	Action   int    `json:"Action"`
	All      int    `json:"All"`
	Views    int    `json:"Views"`
	Failures int    `json:"Failures"`
}

// ReaderSummary models one row of results.json Readers.
type ReaderSummary struct {
	Memory   string `json:"Memory"`
	Correct  int    `json:"Correct"`
	Cited    int    `json:"Cited"`
	Direct   int    `json:"Direct"`
	Lookup   int    `json:"Lookup"`
	Join     int    `json:"Join"`
	Absent   int    `json:"Absent"`
	Failures int    `json:"Failures"`
	Total    int    `json:"Total"`
}

// PairedSummary models the Paired section of results.json comparing Qwen vs Luna memories.
type PairedSummary struct {
	LunaOnly int `json:"LunaOnly"`
	QwenOnly int `json:"QwenOnly"`
	Both     int `json:"Both"`
	Neither  int `json:"Neither"`
}

// StudyResults models results.json for a historical study.
type StudyResults struct {
	Writers []WriterSummary `json:"Writers"`
	Readers []ReaderSummary `json:"Readers"`
	Paired  PairedSummary   `json:"Paired"`
}

// JoinSummary models one row of luna-join-results.json.
type JoinSummary struct {
	Reader   string `json:"Reader"`
	Memory   string `json:"Memory"`
	Correct  int    `json:"Correct"`
	Cited    int    `json:"Cited"`
	Failures int    `json:"Failures"`
	Total    int    `json:"Total"`
}

// ReviewReceiptSummary summarizes reviewer edits and fallback counts from review-receipts.json.
type ReviewReceiptSummary struct {
	Reviewer     string
	Total        int
	Changed      int
	Retained     int
	Failures     int
	FallbackUsed int
}

// StudyArchive holds all parsed raw records for one historical study.
type StudyArchive struct {
	ID              StudyID
	Histories       []RawHistory
	Enrollments     []RawEnrollment
	Memories        []RawMemory
	Recalls         []RawRecall
	Results         StudyResults
	LunaJoinRecalls []RawRecall
	LunaJoinResults []JoinSummary
	ReviewReceipts  []RawReviewReceipt
}

// Archive holds the verified manifest, checksums, and all three parsed studies.
type Archive struct {
	Verification ManifestVerification
	Studies      map[StudyID]*StudyArchive
}

// Study returns the parsed StudyArchive for id.
func (a *Archive) Study(id StudyID) (*StudyArchive, error) {
	if a == nil || a.Studies == nil {
		return nil, fmt.Errorf("%w: nil archive", ErrInvalidArchive)
	}
	st, ok := a.Studies[id]
	if !ok {
		return nil, fmt.Errorf("%w: missing study %q", ErrInvalidArchive, id)
	}
	return st, nil
}
