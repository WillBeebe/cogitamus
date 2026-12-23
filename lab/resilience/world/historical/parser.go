package historical

import (
	"fmt"
	"os"
	"path"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// LoadArchive verifies testdataRoot (MANIFEST.json via spec.VerifyHistoricalManifestBytes
// plus SHA256SUMS and every pinned file digest), parses all three historical
// studies without invoking any model, verifies frame hashes and study result
// rollups, and returns the parsed Archive.
func LoadArchive(testdataRoot string) (*Archive, error) {
	verification, err := VerifyTestdata(testdataRoot)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(testdataRoot)
	if err != nil {
		return nil, fmt.Errorf("%w: open testdata root %q: %w", ErrInvalidArchive, testdataRoot, err)
	}
	defer root.Close()

	frameDigests := make(map[string]string, len(verification.Manifest.Files))
	for _, mf := range verification.Manifest.Files {
		frameDigests[mf.Path] = mf.SHA256
	}

	studies := make(map[StudyID]*StudyArchive, len(AllStudies()))
	for _, id := range AllStudies() {
		st, err := loadStudy(root, id, frameDigests)
		if err != nil {
			return nil, fmt.Errorf("study %s: %w", id, err)
		}
		studies[id] = st
	}

	if err := verifyReviewReceiptsAgainstOriginal(studies[StudyOriginal], studies[StudyReview]); err != nil {
		return nil, err
	}

	return &Archive{
		Verification: *verification,
		Studies:      studies,
	}, nil
}

func loadStudy(root *os.Root, id StudyID, frameDigests map[string]string) (*StudyArchive, error) {
	relDir := id.RelDir()
	st := &StudyArchive{ID: id}

	if err := loadJSONFromRoot(root, path.Join(relDir, "fixture.json"), &st.Histories); err != nil {
		return nil, err
	}
	if err := loadJSONFromRoot(root, path.Join(relDir, "enrollment.json"), &st.Enrollments); err != nil {
		return nil, err
	}
	if err := loadJSONFromRoot(root, path.Join(relDir, "memories.json"), &st.Memories); err != nil {
		return nil, err
	}
	if err := loadJSONFromRoot(root, path.Join(relDir, "recall.json"), &st.Recalls); err != nil {
		return nil, err
	}
	if err := loadJSONFromRoot(root, path.Join(relDir, "results.json"), &st.Results); err != nil {
		return nil, err
	}

	if id == StudyOriginal {
		if err := loadJSONFromRoot(root, path.Join(relDir, "luna-join-recall.json"), &st.LunaJoinRecalls); err != nil {
			return nil, err
		}
		if err := loadJSONFromRoot(root, path.Join(relDir, "luna-join-results.json"), &st.LunaJoinResults); err != nil {
			return nil, err
		}
	}
	if id == StudyReview {
		if err := loadJSONFromRoot(root, path.Join(relDir, "review-receipts.json"), &st.ReviewReceipts); err != nil {
			return nil, err
		}
	}

	if err := validateStudyArchive(st, frameDigests); err != nil {
		return nil, err
	}
	return st, nil
}

func loadJSONFromRoot(root *os.Root, relPath string, dst any) error {
	raw, err := readRootFile(root, relPath, maxJSONFileBytes)
	if err != nil {
		return fmt.Errorf("%w: read %s: %w", ErrInvalidArchive, relPath, err)
	}
	if err := decodeStrictJSON(raw, dst); err != nil {
		return fmt.Errorf("%w: decode %s: %w", ErrInvalidArchive, relPath, err)
	}
	return nil
}

func validateStudyArchive(st *StudyArchive, frameDigests map[string]string) error {
	if len(st.Histories) != 5 {
		return fmt.Errorf("%w: expected 5 histories, got %d", ErrInvalidArchive, len(st.Histories))
	}

	relDir := st.ID.RelDir()
	viewCount := 0
	probeCount := 0
	seenHistories := make(map[int]RawHistory, len(st.Histories))

	for _, h := range st.Histories {
		if h.ID < 1 || h.ID > 5 {
			return fmt.Errorf("%w: invalid history ID %d", ErrInvalidArchive, h.ID)
		}
		if _, dup := seenHistories[h.ID]; dup {
			return fmt.Errorf("%w: duplicate history ID %d", ErrInvalidArchive, h.ID)
		}
		if len(h.Views) != 6 {
			return fmt.Errorf("%w: history %d views=%d, want 6", ErrInvalidArchive, h.ID, len(h.Views))
		}
		if len(h.Probes) != 10 {
			return fmt.Errorf("%w: history %d probes=%d, want 10", ErrInvalidArchive, h.ID, len(h.Probes))
		}
		seenTurns := make(map[int]struct{}, len(h.Views))
		for _, v := range h.Views {
			if v.Turn < 1 || v.Turn > 6 {
				return fmt.Errorf("%w: history %d invalid turn %d", ErrInvalidArchive, h.ID, v.Turn)
			}
			if _, dup := seenTurns[v.Turn]; dup {
				return fmt.Errorf("%w: history %d duplicate turn %d", ErrInvalidArchive, h.ID, v.Turn)
			}
			seenTurns[v.Turn] = struct{}{}
			if err := v.Truth.Validate(); err != nil {
				return fmt.Errorf("history %d turn %d truth: %w", h.ID, v.Turn, err)
			}
			if len(v.Frames) != 3 || len(v.Hashes) != 3 {
				return fmt.Errorf("%w: history %d turn %d expected 3 frames/hashes", ErrInvalidArchive, h.ID, v.Turn)
			}
			for i := range 3 {
				resolvedFrame := path.Clean(path.Join(relDir, v.Frames[i]))
				wantHash, ok := frameDigests[resolvedFrame]
				if !ok {
					return fmt.Errorf("%w: missing manifest digest for frame %q", ErrChecksumMismatch, resolvedFrame)
				}
				if v.Hashes[i] != wantHash {
					return fmt.Errorf("%w: frame %q hash %s != manifest %s", ErrChecksumMismatch, resolvedFrame, v.Hashes[i], wantHash)
				}
			}
			viewCount++
		}
		for i, p := range h.Probes {
			if !spec.IsValidAnswer(p.Expected) {
				return fmt.Errorf("%w: history %d probe %d invalid expected %q", spec.ErrInvalidVocab, h.ID, i+1, p.Expected)
			}
			switch p.Kind {
			case "direct", "lookup", "join":
				if p.Expected == spec.Unknown || len(p.Sources) == 0 {
					return fmt.Errorf("%w: history %d probe %d (%s) missing answer/sources", ErrInvalidArchive, h.ID, i+1, p.Kind)
				}
			case "absent":
				if p.Expected != spec.Unknown || len(p.Sources) != 0 {
					return fmt.Errorf("%w: history %d probe %d (absent) must expect unknown with empty sources", ErrInvalidArchive, h.ID, i+1)
				}
			default:
				return fmt.Errorf("%w: history %d probe %d unknown kind %q", ErrInvalidArchive, h.ID, i+1, p.Kind)
			}
			for _, src := range p.Sources {
				if src < 1 || src > 6 {
					return fmt.Errorf("%w: history %d probe %d source turn %d out of range", ErrInvalidArchive, h.ID, i+1, src)
				}
			}
			probeCount++
		}
		seenHistories[h.ID] = h
	}
	if viewCount != 30 || probeCount != 50 {
		return fmt.Errorf("%w: unexpected view/probe totals %d/%d", ErrInvalidArchive, viewCount, probeCount)
	}

	type htmKey struct {
		history, turn int
		model         string
	}
	enrMap := make(map[htmKey]RawSceneRecord, len(st.Enrollments))
	for _, enr := range st.Enrollments {
		if _, ok := seenHistories[enr.History]; !ok || enr.Turn < 1 || enr.Turn > 6 {
			return fmt.Errorf("%w: invalid enrollment history/turn (%d, %d)", ErrInvalidArchive, enr.History, enr.Turn)
		}
		if err := enr.Estimate.Validate(); err != nil {
			return fmt.Errorf("enrollment (%d,%d,%s): %w", enr.History, enr.Turn, enr.Model, err)
		}
		enrMap[htmKey{enr.History, enr.Turn, enr.Model}] = enr.Estimate.Normalized()
	}

	for _, mem := range st.Memories {
		h, ok := seenHistories[mem.History]
		if !ok {
			return fmt.Errorf("%w: memory unknown history %d", ErrInvalidArchive, mem.History)
		}
		if mem.Writer == "empty" {
			if len(mem.Entries) != 0 {
				return fmt.Errorf("%w: empty memory for history %d has %d entries", ErrInvalidArchive, mem.History, len(mem.Entries))
			}
			continue
		}
		if len(mem.Entries) != 6 {
			return fmt.Errorf("%w: memory (%d,%s) entries=%d, want 6", ErrInvalidArchive, mem.History, mem.Writer, len(mem.Entries))
		}
		for _, ent := range mem.Entries {
			if ent.Observation < 1 || ent.Observation > 6 {
				return fmt.Errorf("%w: memory (%d,%s) invalid observation %d", ErrInvalidArchive, mem.History, mem.Writer, ent.Observation)
			}
			if err := ent.RawSceneRecord.Validate(); err != nil {
				return fmt.Errorf("memory (%d,%s,%d): %w", mem.History, mem.Writer, ent.Observation, err)
			}
			gotNorm := ent.RawSceneRecord.Normalized()
			if mem.Writer == "oracle" {
				for _, v := range h.Views {
					if v.Turn == ent.Observation && gotNorm != v.Truth.Normalized() {
						return fmt.Errorf("%w: oracle memory (%d,%d) != fixture truth", ErrInvalidArchive, mem.History, ent.Observation)
					}
				}
			} else if wantEnr, exists := enrMap[htmKey{mem.History, ent.Observation, mem.Writer}]; exists && gotNorm != wantEnr {
				return fmt.Errorf("%w: writer memory (%d,%d,%s) != enrollment estimate", ErrInvalidArchive, mem.History, ent.Observation, mem.Writer)
			}
		}
	}

	for _, rec := range st.Recalls {
		if err := validateRecallEntry(seenHistories, rec); err != nil {
			return err
		}
	}
	for _, rec := range st.LunaJoinRecalls {
		if err := validateRecallEntry(seenHistories, rec); err != nil {
			return err
		}
	}

	// Recompute StudyResults from raw fixture, enrollment, and recall records and verify exact parity.
	computed, err := ComputeStudyResults(st)
	if err != nil {
		return err
	}
	if !equalStudyResults(computed, st.Results) {
		return fmt.Errorf("%w: computed results %+v != recorded results.json %+v", ErrInvalidArchive, computed, st.Results)
	}

	if st.ID == StudyOriginal {
		computedJoin, err := ComputeJoinResults(st)
		if err != nil {
			return err
		}
		if !slices.Equal(computedJoin, st.LunaJoinResults) {
			return fmt.Errorf("%w: computed luna-join results %+v != recorded %+v", ErrInvalidArchive, computedJoin, st.LunaJoinResults)
		}
	}

	return nil
}

func validateRecallEntry(histories map[int]RawHistory, rec RawRecall) error {
	h, ok := histories[rec.History]
	if !ok {
		return fmt.Errorf("%w: recall unknown history %d", ErrInvalidArchive, rec.History)
	}
	if rec.Probe < 1 || rec.Probe > len(h.Probes) {
		return fmt.Errorf("%w: recall unknown probe %d", ErrInvalidArchive, rec.Probe)
	}
	if rec.RequestSHA256 != "" && !spec.IsValidSHA256(rec.RequestSHA256) {
		return fmt.Errorf("%w: recall invalid request_sha256", spec.ErrInvalidDigest)
	}
	if !spec.IsValidAnswer(rec.Response.Answer) {
		return fmt.Errorf("%w: recall invalid answer %q", spec.ErrInvalidVocab, rec.Response.Answer)
	}
	seen := make(map[int]struct{}, len(rec.Response.Sources))
	for _, src := range rec.Response.Sources {
		if src < 1 || src > 6 {
			return fmt.Errorf("%w: recall source turn %d out of range", ErrInvalidArchive, src)
		}
		if _, dup := seen[src]; dup {
			return fmt.Errorf("%w: recall duplicate source turn %d", ErrInvalidArchive, src)
		}
		seen[src] = struct{}{}
	}
	return nil
}

// ComputeStudyResults recomputes WriterSummary, ReaderSummary, and PairedSummary
// strictly from parsed fixture, enrollment, and recall records (zero hardcoded totals).
func ComputeStudyResults(st *StudyArchive) (StudyResults, error) {
	if st == nil {
		return StudyResults{}, fmt.Errorf("%w: nil study archive", ErrInvalidArchive)
	}

	type htKey struct{ history, turn int }
	truthByHT := make(map[htKey]RawSceneRecord, 30)
	type hpKey struct{ history, probe int }
	probeByHP := make(map[hpKey]RawProbe, 50)

	for _, h := range st.Histories {
		for _, v := range h.Views {
			truthByHT[htKey{h.ID, v.Turn}] = v.Truth.Normalized()
		}
		for idx, p := range h.Probes {
			probeByHP[hpKey{h.ID, idx + 1}] = p
		}
	}

	writerModels := []string{"qwen", "luna"}
	writersMap := make(map[string]*WriterSummary, len(writerModels))
	for _, m := range writerModels {
		writersMap[m] = &WriterSummary{Model: m}
	}
	for _, enr := range st.Enrollments {
		ws, ok := writersMap[enr.Model]
		if !ok {
			ws = &WriterSummary{Model: enr.Model}
			writersMap[enr.Model] = ws
			writerModels = append(writerModels, enr.Model)
		}
		ws.Views++
		if enr.Problem != "" {
			ws.Failures++
		}
		truth, ok := truthByHT[htKey{enr.History, enr.Turn}]
		if !ok {
			return StudyResults{}, fmt.Errorf("%w: missing truth for (%d,%d)", ErrInvalidArchive, enr.History, enr.Turn)
		}
		got := enr.Estimate.Normalized()
		okObj := got.Object == truth.Object
		okCol := got.Color == truth.Color
		okPos := got.Position == truth.Position
		okAct := got.Action == truth.Action
		if okObj {
			ws.Object++
		}
		if okCol {
			ws.Color++
		}
		if okPos {
			ws.Position++
		}
		if okAct {
			ws.Action++
		}
		if okObj && okCol && okPos && okAct {
			ws.All++
		}
	}
	writers := make([]WriterSummary, 0, len(writerModels))
	for _, m := range writerModels {
		writers = append(writers, *writersMap[m])
	}

	readerOrder := []string{"qwen", "luna", "oracle", "empty"}
	readersMap := make(map[string]*ReaderSummary, len(readerOrder))
	for _, m := range readerOrder {
		readersMap[m] = &ReaderSummary{Memory: m}
	}

	byHP := make(map[hpKey]map[string]bool, 50)
	for _, rec := range st.Recalls {
		rs, ok := readersMap[rec.Memory]
		if !ok {
			rs = &ReaderSummary{Memory: rec.Memory}
			readersMap[rec.Memory] = rs
			readerOrder = append(readerOrder, rec.Memory)
		}
		rs.Total++
		if rec.Problem != "" {
			rs.Failures++
		}
		probe, ok := probeByHP[hpKey{rec.History, rec.Probe}]
		if !ok {
			return StudyResults{}, fmt.Errorf("%w: missing probe (%d,%d)", ErrInvalidArchive, rec.History, rec.Probe)
		}
		ansOK := rec.Response.Answer == probe.Expected
		srcOK := sameIntSet(rec.Response.Sources, probe.Sources)
		if ansOK {
			rs.Correct++
			if srcOK {
				rs.Cited++
			}
			switch probe.Kind {
			case "direct":
				rs.Direct++
			case "lookup":
				rs.Lookup++
			case "join":
				rs.Join++
			case "absent":
				rs.Absent++
			}
		}
		hp := hpKey{rec.History, rec.Probe}
		if byHP[hp] == nil {
			byHP[hp] = make(map[string]bool, 4)
		}
		byHP[hp][rec.Memory] = ansOK
	}

	readers := make([]ReaderSummary, 0, len(readerOrder))
	for _, m := range readerOrder {
		readers = append(readers, *readersMap[m])
	}

	var paired PairedSummary
	for _, h := range st.Histories {
		for idx := range h.Probes {
			hp := hpKey{h.ID, idx + 1}
			arms := byHP[hp]
			qOK := arms["qwen"]
			lOK := arms["luna"]
			switch {
			case lOK && qOK:
				paired.Both++
			case lOK && !qOK:
				paired.LunaOnly++
			case !lOK && qOK:
				paired.QwenOnly++
			default:
				paired.Neither++
			}
		}
	}

	return StudyResults{
		Writers: writers,
		Readers: readers,
		Paired:  paired,
	}, nil
}

// ComputeJoinResults recomputes the 15-probe join panel rows across Qwen
// (from recall.json) and Luna (from luna-join-recall.json) for the original study.
func ComputeJoinResults(st *StudyArchive) ([]JoinSummary, error) {
	if st == nil {
		return nil, fmt.Errorf("%w: nil study archive", ErrInvalidArchive)
	}
	type hpKey struct{ history, probe int }
	probeByHP := make(map[hpKey]RawProbe, 50)
	for _, h := range st.Histories {
		for idx, p := range h.Probes {
			probeByHP[hpKey{h.ID, idx + 1}] = p
		}
	}

	memories := []string{"qwen", "luna", "oracle"}
	var out []JoinSummary

	// Fresh Qwen reader on join probes from recall.json.
	qwenJoin := make(map[string]*JoinSummary, len(memories))
	for _, m := range memories {
		qwenJoin[m] = &JoinSummary{Reader: "qwen", Memory: m}
	}
	for _, rec := range st.Recalls {
		if rec.Memory == "empty" {
			continue
		}
		probe := probeByHP[hpKey{rec.History, rec.Probe}]
		if probe.Kind != "join" {
			continue
		}
		js := qwenJoin[rec.Memory]
		js.Total++
		if rec.Problem != "" {
			js.Failures++
		}
		if rec.Response.Answer == probe.Expected {
			js.Correct++
			if sameIntSet(rec.Response.Sources, probe.Sources) {
				js.Cited++
			}
		}
	}
	for _, m := range memories {
		out = append(out, *qwenJoin[m])
	}

	// Fresh Luna reader on join probes from luna-join-recall.json.
	lunaJoin := make(map[string]*JoinSummary, len(memories))
	for _, m := range memories {
		lunaJoin[m] = &JoinSummary{Reader: "luna", Memory: m}
	}
	for _, rec := range st.LunaJoinRecalls {
		probe := probeByHP[hpKey{rec.History, rec.Probe}]
		js := lunaJoin[rec.Memory]
		if js == nil {
			continue
		}
		js.Total++
		if rec.Problem != "" {
			js.Failures++
		}
		if rec.Response.Answer == probe.Expected {
			js.Correct++
			if sameIntSet(rec.Response.Sources, probe.Sources) {
				js.Cited++
			}
		}
	}
	for _, m := range memories {
		out = append(out, *lunaJoin[m])
	}

	return out, nil
}

// SummarizeReviewReceipts aggregates proposal, fallback, and failure counts
// from review/review-receipts.json.
func SummarizeReviewReceipts(st *StudyArchive) ([]ReviewReceiptSummary, error) {
	if st == nil {
		return nil, fmt.Errorf("%w: nil study archive", ErrInvalidArchive)
	}
	order := []string{"qwen", "luna"}
	byRev := map[string]*ReviewReceiptSummary{
		"qwen": {Reviewer: "qwen"},
		"luna": {Reviewer: "luna"},
	}
	for _, rr := range st.ReviewReceipts {
		sum, ok := byRev[rr.Reviewer]
		if !ok {
			sum = &ReviewReceiptSummary{Reviewer: rr.Reviewer}
			byRev[rr.Reviewer] = sum
			order = append(order, rr.Reviewer)
		}
		sum.Total++
		before := rr.Before.Normalized()
		after := rr.After.Normalized()
		if rr.Problem != "" {
			sum.Failures++
			if before == after {
				sum.FallbackUsed++
			}
		}
		if before != after {
			sum.Changed++
		} else {
			sum.Retained++
		}
	}
	out := make([]ReviewReceiptSummary, 0, len(order))
	for _, rev := range order {
		out = append(out, *byRev[rev])
	}
	return out, nil
}

func verifyReviewReceiptsAgainstOriginal(orig, rev *StudyArchive) error {
	if orig == nil || rev == nil {
		return fmt.Errorf("%w: missing original or review study", ErrInvalidArchive)
	}
	type htmKey struct {
		history, turn int
		model         string
	}
	origQwen := make(map[htmKey]RawSceneRecord, 30)
	for _, e := range orig.Enrollments {
		if e.Model == "qwen" {
			origQwen[htmKey{e.History, e.Turn, "qwen"}] = e.Estimate.Normalized()
		}
	}
	revEnr := make(map[htmKey]RawSceneRecord, 60)
	for _, e := range rev.Enrollments {
		revEnr[htmKey{e.History, e.Turn, e.Model}] = e.Estimate.Normalized()
	}
	if len(rev.ReviewReceipts) != 60 {
		return fmt.Errorf("%w: review-receipts count %d != 60", ErrInvalidArchive, len(rev.ReviewReceipts))
	}
	for _, rr := range rev.ReviewReceipts {
		if rr.RequestSHA256 != "" && !spec.IsValidSHA256(rr.RequestSHA256) {
			return fmt.Errorf("%w: review receipt invalid request_sha256", spec.ErrInvalidDigest)
		}
		if err := rr.Before.Validate(); err != nil {
			return err
		}
		if err := rr.After.Validate(); err != nil {
			return err
		}
		wantBefore := origQwen[htmKey{rr.History, rr.Turn, "qwen"}]
		if rr.Before.Normalized() != wantBefore {
			return fmt.Errorf("%w: review receipt (%d,%d,%s) Before mismatch", ErrInvalidArchive, rr.History, rr.Turn, rr.Reviewer)
		}
		wantAfter := revEnr[htmKey{rr.History, rr.Turn, rr.Reviewer}]
		if rr.After.Normalized() != wantAfter {
			return fmt.Errorf("%w: review receipt (%d,%d,%s) After mismatch", ErrInvalidArchive, rr.History, rr.Turn, rr.Reviewer)
		}
		if rr.Problem != "" && rr.After.Normalized() != rr.Before.Normalized() {
			return fmt.Errorf("%w: failed review receipt (%d,%d,%s) did not preserve Before", ErrInvalidArchive, rr.History, rr.Turn, rr.Reviewer)
		}
	}
	return nil
}

func sameIntSet(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	sa := slices.Clone(a)
	sb := slices.Clone(b)
	slices.Sort(sa)
	slices.Sort(sb)
	return slices.Equal(sa, sb)
}

func equalStudyResults(a, b StudyResults) bool {
	return slices.Equal(a.Writers, b.Writers) &&
		slices.Equal(a.Readers, b.Readers) &&
		a.Paired == b.Paired
}
