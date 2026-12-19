// Package memoria publishes purchased instrument checks to a dedicated
// Memoria room. It mirrors the shared.fari address and pinned snapshot format
// so a receiver can verify a checkpoint offline, without the publisher CLI.
package memoria

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"os/exec"
	"regexp"

	"github.com/WillBeebe/cogitamus/lab/forgetting"
)

const (
	schema    = "tell-abc-v1-eaf8b3fb40684c9f6c4bd9aa15f3c431c1500c30dce6e5c6a5483dd3afb5388f"
	perTape   = len(forgetting.Tape{}) - 2
	perWriter = 12
	maxEvents = 1_000_000 * perWriter
)

var (
	validRoom = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,62}$")
	validPin  = regexp.MustCompile("^[0-9a-f]{64}$")
)

// Counts indexes triples by 9*a + 3*b + outcome in the shared.fari alphabet.
// A is agreement, B disagreement. C is unused.
type Counts [27]int

func cells(tapes []forgetting.Tape) iter.Seq[int] {
	return func(yield func(int) bool) {
		for _, tape := range tapes {
			cell := 0
			for i, disagreement := range tape {
				cell = (cell % 9) * 3
				if disagreement {
					cell++
				}
				if i >= 2 && !yield(cell) {
					return
				}
			}
		}
	}
}

// Count collects fourteen overlapping observations per tape. Never join
// separate teachers' histories, even if a writer packet spans two tapes.
func Count(tapes []forgetting.Tape) Counts {
	var c Counts
	for i := range cells(tapes) {
		c[i]++
	}
	return c
}

type snapshot struct {
	Schema   string  `json:"schema"`
	Group    string  `json:"group"`
	Previous *string `json:"previous"`
	Writers  int     `json:"writers"`
	Counts   Counts  `json:"counts"`
	Registry string  `json:"registry"`
}

func digest(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }
func writer(i int) string      { return fmt.Sprintf("cogitamus-v1-%06d", i) }

// Pin reproduces a Memoria version from cumulative counts and the preceding
// pin (empty for the first block). The snapshot includes the parent and a
// digest of a separate sorted writer registry. Assigning one stable ID per
// twelve observations makes the digest reproducible without private tapes.
func Pin(room, parent string, counts Counts) (string, error) {
	if !validRoom.MatchString(room) || parent != "" && !validPin.MatchString(parent) {
		return "", errors.New("memoria: invalid room or parent")
	}
	n := 0
	for i, k := range counts {
		if k < 0 || k > maxEvents-n || k != 0 && (i/9 == 2 || i/3%3 == 2 || i%3 == 2) {
			return "", errors.New("memoria: invalid binary count")
		}
		n += k
	}
	if n == 0 || n%perWriter != 0 || n%perTape != 0 {
		return "", errors.New("memoria: incomplete tapes or writer packets")
	}
	s := snapshot{Schema: schema, Group: room, Writers: n / perWriter, Counts: counts}
	if parent != "" {
		s.Previous = &parent
	}
	ids := make([]string, s.Writers)
	for i := range ids {
		ids[i] = writer(i)
	}
	registry, _ := json.Marshal(ids)
	s.Registry = digest(registry)
	raw, _ := json.Marshal(s)
	return digest(raw), nil
}

// Read loads a specific immutable Base snapshot. It ignores the mutable
// current pointer and needs neither the publisher nor its writer registry.
func Read(pool, room, id string) (Counts, error) {
	if !validRoom.MatchString(room) || !validPin.MatchString(id) {
		return Counts{}, errors.New("memoria: invalid room or missing pin")
	}
	f, err := os.OpenInRoot(pool, room+"/"+id+".json")
	if err != nil {
		return Counts{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return Counts{}, err
	}
	var s snapshot
	if len(raw) > 4096 || digest(raw) != id || json.Unmarshal(raw, &s) != nil {
		return Counts{}, errors.New("memoria: damaged snapshot")
	}
	parent := ""
	if s.Previous != nil {
		parent = *s.Previous
	}
	// Rebuild from the trusted schema and expected writer sequence. This
	// also rejects noncanonical data, extra fields and wrong counter lengths.
	if want, err := Pin(room, parent, s.Counts); err != nil || want != id {
		return Counts{}, errors.New("memoria: incompatible snapshot")
	}
	return s.Counts, nil
}

// Publish appends a contiguous block of training tapes via Memoria's native
// publisher and reads back the new cumulative counts. first counts tapes,
// starting at zero. A block of six tapes fills exactly seven writer packets.
// Memoria owns the lock, stale-parent checks and duplicate-writer detection.
func Publish(executable, pool, room, parent string, first int, tapes []forgetting.Tape) (string, Counts, error) {
	if first < 0 || first > maxEvents/perTape || len(tapes) == 0 ||
		len(tapes) > maxEvents/perTape-first || len(tapes)*perTape%perWriter != 0 {
		return "", Counts{}, errors.New("memoria: invalid training block")
	}
	var total Counts
	base := "initial"
	if parent != "" {
		var err error
		total, err = Read(pool, room, parent)
		if err != nil {
			return "", Counts{}, err
		}
		base = parent
	}
	seen := 0
	for _, n := range total {
		seen += n
	}
	if seen != first*perTape {
		return "", Counts{}, errors.New("memoria: training offset does not match parent")
	}

	var stream bytes.Buffer
	enc := json.NewEncoder(&stream)
	var packet Counts
	for i := range cells(tapes) {
		total[i]++
		packet[i]++
		seen++
		if seen%perWriter == 0 {
			if err := enc.Encode(map[string]any{"schema": schema, "group": room,
				"id": writer(seen/perWriter - 1), "counts": packet}); err != nil {
				return "", Counts{}, err
			}
			packet = Counts{}
		}
	}
	want, err := Pin(room, parent, total)
	if err != nil {
		return "", Counts{}, err
	}
	cmd := exec.Command(executable, "publish", pool, room, base)
	cmd.Stdin = &stream
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", Counts{}, fmt.Errorf("memoria publish: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	var receipt struct {
		Group, Version string
		Writers        int
	}
	if json.Unmarshal(out, &receipt) != nil || receipt.Group != room || receipt.Version != want || receipt.Writers != seen/perWriter {
		return "", Counts{}, errors.New("memoria: unexpected publication receipt")
	}
	counts, err := Read(pool, room, want)
	if err != nil {
		return "", Counts{}, err
	}
	return want, counts, nil
}
