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
// Tape inputs use A for agreement and B for disagreement. Board inputs
// use all three symbols for each axis. Outcomes are binary in both cases.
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
	return count(cells(tapes))
}

func count(indices iter.Seq[int]) Counts {
	var c Counts
	for i := range indices {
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

// Distinct writer namespaces bind each application to its own registry
// digest even when the two applications happen to produce identical counts.
type format string

const (
	tapeFormat  format = "cogitamus-v1"
	boardFormat format = "cogitamus-board-v1"
)

func digest(raw []byte) string       { return fmt.Sprintf("%x", sha256.Sum256(raw)) }
func (f format) writer(i int) string { return fmt.Sprintf("%s-%06d", f, i) }

// Pin reproduces a Memoria version from cumulative counts and the preceding
// pin (empty for the first block). The snapshot includes the parent and a
// digest of a separate sorted writer registry. Assigning one stable ID per
// twelve observations makes the digest reproducible without private tapes.
func Pin(room, parent string, counts Counts) (string, error) {
	return tapeFormat.pin(room, parent, counts)
}

func (f format) pin(room, parent string, counts Counts) (string, error) {
	if !validRoom.MatchString(room) || parent != "" && !validPin.MatchString(parent) {
		return "", errors.New("memoria: invalid room or parent")
	}
	n := 0
	for i, k := range counts {
		invalidInput := f == tapeFormat && (i/9 == 2 || i/3%3 == 2)
		if k < 0 || k > maxEvents-n || k != 0 && (invalidInput || i%3 == 2) {
			return "", errors.New("memoria: invalid binary count")
		}
		n += k
	}
	if n == 0 || n%perWriter != 0 || f == tapeFormat && n%perTape != 0 {
		return "", errors.New("memoria: incomplete tapes or writer packets")
	}
	s := snapshot{Schema: schema, Group: room, Writers: n / perWriter, Counts: counts}
	if parent != "" {
		s.Previous = &parent
	}
	ids := make([]string, s.Writers)
	for i := range ids {
		ids[i] = f.writer(i)
	}
	registry, _ := json.Marshal(ids)
	s.Registry = digest(registry)
	raw, _ := json.Marshal(s)
	return digest(raw), nil
}

// Read loads a specific immutable Base snapshot. It ignores the mutable
// current pointer and needs neither the publisher nor its writer registry.
func Read(pool, room, id string) (Counts, error) {
	return tapeFormat.read(pool, room, id)
}

func (kind format) read(pool, room, id string) (Counts, error) {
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
	if want, err := kind.pin(room, parent, s.Counts); err != nil || want != id {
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
	return tapeFormat.publish(executable, pool, room, parent, first*perTape, cells(tapes))
}

func (f format) publish(executable, pool, room, parent string, offset int, indices iter.Seq[int]) (string, Counts, error) {
	var total Counts
	base := "initial"
	if parent != "" {
		var err error
		total, err = f.read(pool, room, parent)
		if err != nil {
			return "", Counts{}, err
		}
		base = parent
	}
	seen := 0
	for _, n := range total {
		seen += n
	}
	if seen != offset {
		return "", Counts{}, errors.New("memoria: training offset does not match parent")
	}

	var stream bytes.Buffer
	enc := json.NewEncoder(&stream)
	var packet Counts
	for i := range indices {
		total[i]++
		packet[i]++
		seen++
		if seen%perWriter == 0 {
			if err := enc.Encode(map[string]any{"schema": schema, "group": room,
				"id": f.writer(seen/perWriter - 1), "counts": packet}); err != nil {
				return "", Counts{}, err
			}
			packet = Counts{}
		}
	}
	want, err := f.pin(room, parent, total)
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
	counts, err := f.read(pool, room, want)
	if err != nil {
		return "", Counts{}, err
	}
	return want, counts, nil
}
