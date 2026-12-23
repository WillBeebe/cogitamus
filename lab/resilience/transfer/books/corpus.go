package books

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Room identifiers for the multi-room books corpus.
const (
	RoomCatalog   = "room-catalog"
	RoomChronicle = "room-chronicle"
	RoomErrata    = "room-errata"
)

// RecordKind distinguishes normal facts, edition entries, and retractions.
type RecordKind string

const (
	KindFact       RecordKind = "fact"
	KindEdition    RecordKind = "edition"
	KindRetraction RecordKind = "retraction"
)

// BookRecord is a single indexed statement stored in a room for a book.
type BookRecord struct {
	RecordID  string     `json:"record_id"`
	BookID    int        `json:"book_id"`
	Room      string     `json:"room"`
	Edition   int        `json:"edition"`
	Kind      RecordKind `json:"kind"`
	Entity    string     `json:"entity"`
	Qualifier string     `json:"qualifier,omitempty"`
	Attr      string     `json:"attr"`
	Value     int        `json:"value,omitempty"`
	TextValue string     `json:"text_value,omitempty"`
	Quote     string     `json:"quote"`
	Retracts  string     `json:"retracts,omitempty"`
}

// IndexStats captures indexing size and build latency for one scale.
type IndexStats struct {
	BookCount    int     `json:"book_count"`
	RecordCount  int     `json:"record_count"`
	CorpusBytes  int64   `json:"corpus_bytes"`
	IndexTerms   int     `json:"index_terms"`
	IndexPosting int     `json:"index_postings"`
	IndexBytes   int64   `json:"index_bytes"`
	BuildNS      int64   `json:"build_ns"`
	BuildMs      float64 `json:"build_ms"`
}

// Corpus is an in-memory multi-room book collection with a deterministic inverted index.
type Corpus struct {
	Scale    int
	Records  []BookRecord
	byID     map[string]int
	postings map[string][]int // normalized term -> sorted record indices
}

// BuildCorpus constructs a deterministic multi-room corpus of `scale` books (1, 1000, or 10000),
// embedding real quotes from testdata/connect/learn/test.json alongside deterministic
// ambiguous-name, two-room-join, contradictory-edition, and retraction records.
func BuildCorpus(scale int, connectQueries []ConnectQuery) (*Corpus, IndexStats, error) {
	if scale < 1 {
		return nil, IndexStats{}, fmt.Errorf("scale must be >= 1, got %d", scale)
	}

	c := &Corpus{
		Scale:    scale,
		Records:  make([]BookRecord, 0, scale+len(connectQueries)*3+32),
		byID:     make(map[string]int),
		postings: make(map[string][]int),
	}

	var corpusBytes int64
	addRec := func(r BookRecord) {
		idx := len(c.Records)
		c.Records = append(c.Records, r)
		c.byID[r.RecordID] = idx
		corpusBytes += int64(len(r.RecordID) + len(r.Room) + len(r.Entity) + len(r.Qualifier) + len(r.Attr) + len(r.TextValue) + len(r.Quote) + len(r.Retracts) + 32)
	}

	// 1. Embed real queries from testdata/connect/learn/test.json across rooms.
	// Map each part's book ID into [1..scale] so all real queries are grounded at every scale
	// while preserving exact original book IDs at scale=10000.
	rooms := []string{RoomCatalog, RoomChronicle, RoomErrata}
	for qi, q := range connectQueries {
		for pi, p := range q.Parts {
			bookID := p.Book
			if bookID > scale {
				bookID = ((bookID - 1) % scale) + 1
			}
			room := rooms[(qi+pi)%2] // distribute across RoomCatalog and RoomChronicle for two-room joins
			recID := fmt.Sprintf("connect-%s-p%d-b%05d", q.ID, pi+1, bookID)
			addRec(BookRecord{
				RecordID: recID,
				BookID:   bookID,
				Room:     room,
				Edition:  1,
				Kind:     KindFact,
				Entity:   fmt.Sprintf("%s_part_%d", q.ID, pi+1),
				Attr:     "year",
				Value:    p.Value,
				Quote:    p.Quote,
			})
		}
	}

	// 2. Deterministic multi-room edge-case records (present at every scale).
	// 2a. Ambiguous names: "Springfield" in two different rooms/books with distinct qualifiers.
	b1 := 1
	b2 := min(scale, 2)
	if scale >= 1000 {
		b2 = 501
	}
	addRec(BookRecord{
		RecordID:  fmt.Sprintf("ambig-springfield-il-b%05d", b1),
		BookID:    b1,
		Room:      RoomCatalog,
		Edition:   1,
		Kind:      KindFact,
		Entity:    "Springfield",
		Qualifier: "Illinois",
		Attr:      "founded",
		Value:     1819,
		Quote:     "Springfield (Illinois) was settled in 1819 and became the state capital.",
	})
	addRec(BookRecord{
		RecordID:  fmt.Sprintf("ambig-springfield-ma-b%05d", b2),
		BookID:    b2,
		Room:      RoomChronicle,
		Edition:   1,
		Kind:      KindFact,
		Entity:    "Springfield",
		Qualifier: "Massachusetts",
		Attr:      "founded",
		Value:     1636,
		Quote:     "Springfield (Massachusetts) was founded in 1636 along the Connecticut River.",
	})

	// 2b. Two-room join: Observatory A in RoomCatalog, Observatory B in RoomChronicle.
	bJoin1 := 1
	bJoin2 := min(scale, 3)
	if scale >= 1000 {
		bJoin2 = 777
	}
	addRec(BookRecord{
		RecordID:  fmt.Sprintf("join-obs-a-b%05d", bJoin1),
		BookID:    bJoin1,
		Room:      RoomCatalog,
		Edition:   1,
		Kind:      KindFact,
		Entity:    "MeridianObservatory",
		Qualifier: "North",
		Attr:      "aperture_cm",
		Value:     91,
		Quote:     "MeridianObservatory North dome houses a 91 cm refractor.",
	})
	addRec(BookRecord{
		RecordID:  fmt.Sprintf("join-obs-b-b%05d", bJoin2),
		BookID:    bJoin2,
		Room:      RoomChronicle,
		Edition:   1,
		Kind:      KindFact,
		Entity:    "MeridianObservatory",
		Qualifier: "South",
		Attr:      "aperture_cm",
		Value:     104,
		Quote:     "MeridianObservatory South dome houses a 104 cm refractor.",
	})

	// 2c. Contradictory editions: Edition 1 vs Edition 2 for "AlderBridge" across two rooms.
	bEd := min(scale, 4)
	if scale >= 1000 {
		bEd = 888
	}
	addRec(BookRecord{
		RecordID: fmt.Sprintf("ed-alderbridge-v1-b%05d", bEd),
		BookID:   bEd,
		Room:     RoomCatalog,
		Edition:  1,
		Kind:     KindEdition,
		Entity:   "AlderBridge",
		Attr:     "completed",
		Value:    1884,
		Quote:    "Edition 1 records that AlderBridge was completed in 1884.",
	})
	addRec(BookRecord{
		RecordID: fmt.Sprintf("ed-alderbridge-v2-b%05d", bEd),
		BookID:   bEd,
		Room:     RoomChronicle,
		Edition:  2,
		Kind:     KindEdition,
		Entity:   "AlderBridge",
		Attr:     "completed",
		Value:    1889,
		Quote:    "Edition 2 revises the record: AlderBridge was completed in 1889.",
	})

	// 2d. Retraction: Initial claim in RoomChronicle, retracted by RoomErrata.
	bRet := min(scale, 5)
	if scale >= 1000 {
		bRet = 999
	}
	claimID := fmt.Sprintf("ret-canal-claim-b%05d", bRet)
	addRec(BookRecord{
		RecordID: claimID,
		BookID:   bRet,
		Room:     RoomChronicle,
		Edition:  1,
		Kind:     KindFact,
		Entity:   "VeridianCanal",
		Attr:     "opened",
		Value:    1842,
		Quote:    "VeridianCanal opened to barge traffic in 1842.",
	})
	addRec(BookRecord{
		RecordID: fmt.Sprintf("ret-canal-retract-b%05d", bRet),
		BookID:   bRet,
		Room:     RoomErrata,
		Edition:  2,
		Kind:     KindRetraction,
		Entity:   "VeridianCanal",
		Attr:     "opened",
		Retracts: claimID,
		Quote:    "Errata notice: VeridianCanal 1842 opening claim is retracted as a transcription error.",
	})

	// 3. Deterministic filler books up to `scale` so corpus bytes and index scale realistically.
	for b := 1; b <= scale; b++ {
		room := rooms[b%len(rooms)]
		recID := fmt.Sprintf("book-%05d-folio", b)
		entity := fmt.Sprintf("ArchiveVolume%05d", b)
		year := 1700 + (b % 218)
		addRec(BookRecord{
			RecordID: recID,
			BookID:   b,
			Room:     room,
			Edition:  1,
			Kind:     KindFact,
			Entity:   entity,
			Attr:     "published",
			Value:    year,
			Quote:    fmt.Sprintf("ArchiveVolume%05d cataloged in %s with publication year %d and shelf code S%04d.", b, room, year, b%2048),
		})
	}

	// Build inverted index and time it separately.
	start := time.Now()
	var postingsCount int
	var indexBytes int64
	for idx, rec := range c.Records {
		terms := tokenizeRecord(rec)
		for _, term := range terms {
			list := c.postings[term]
			if len(list) == 0 {
				indexBytes += int64(len(term) + 24)
			}
			c.postings[term] = append(list, idx)
			postingsCount++
			indexBytes += 8
		}
	}
	buildDur := time.Since(start)

	stats := IndexStats{
		BookCount:    scale,
		RecordCount:  len(c.Records),
		CorpusBytes:  corpusBytes,
		IndexTerms:   len(c.postings),
		IndexPosting: postingsCount,
		IndexBytes:   indexBytes,
		BuildNS:      buildDur.Nanoseconds(),
		BuildMs:      float64(buildDur.Nanoseconds()) / 1e6,
	}
	return c, stats, nil
}

// Search retrieves up to maxCandidates records matching the query terms, returning
// the matched records and the exact number of candidate posting visits performed.
func (c *Corpus) Search(terms []string, maxCandidates int) ([]BookRecord, int) {
	if maxCandidates <= 0 {
		return nil, 0
	}
	scores := make(map[int]int)
	visits := 0
	for _, raw := range terms {
		term := normalizeTerm(raw)
		if term == "" {
			continue
		}
		postings := c.postings[term]
		for _, idx := range postings {
			visits++
			scores[idx]++
		}
	}
	if len(scores) == 0 {
		return nil, visits
	}
	type scored struct {
		idx   int
		score int
	}
	ranked := make([]scored, 0, len(scores))
	for idx, sc := range scores {
		ranked = append(ranked, scored{idx: idx, score: sc})
	}
	slices.SortFunc(ranked, func(a, b scored) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		if a.idx < b.idx {
			return -1
		}
		if a.idx > b.idx {
			return 1
		}
		return 0
	})
	if len(ranked) > maxCandidates {
		ranked = ranked[:maxCandidates]
	}
	out := make([]BookRecord, len(ranked))
	for i, item := range ranked {
		out[i] = c.Records[item.idx]
	}
	return out, visits
}

func tokenizeRecord(rec BookRecord) []string {
	seen := make(map[string]struct{})
	add := func(s string) {
		for _, tok := range tokenizeText(s) {
			seen[tok] = struct{}{}
		}
	}
	add(rec.Entity)
	add(rec.Qualifier)
	add(rec.Attr)
	add(rec.Quote)
	if rec.Retracts != "" {
		seen["retracted"] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for tok := range seen {
		out = append(out, tok)
	}
	slices.Sort(out)
	return out
}

func tokenizeText(s string) []string {
	var out []string
	var buf strings.Builder
	flush := func() {
		if buf.Len() >= 3 {
			tok := buf.String()
			if !isStopword(tok) {
				out = append(out, tok)
			}
		}
		buf.Reset()
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			buf.WriteRune(unicode.ToLower(r))
		} else {
			flush()
		}
	}
	flush()
	return out
}

func normalizeTerm(s string) string {
	toks := tokenizeText(s)
	if len(toks) == 0 {
		return ""
	}
	return toks[0]
}

func isStopword(tok string) bool {
	switch tok {
	case "the", "and", "was", "for", "with", "that", "from", "this", "which", "were", "into":
		return true
	default:
		return false
	}
}
