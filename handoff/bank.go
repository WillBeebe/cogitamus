// Package handoff implements advisory teacher-to-student Memoria vote-bank
// handoff for frozen in-process Cogitamus planners.
//
// Memoria outputs are strictly advisory: vote banks store hard teacher
// forecasts under a dedicated schema ("cogitamus-votes-v1") separate from
// observed Memoria outcome rooms ("tell-abc-v1-..."), never grant authority,
// never store raw transcripts, and never mutate frozen student weights.
//
// Visibility-point invariant for disk snapshots:
//   - The visibility point of Publish is the atomic replacement of
//     <room>/current after both <room>/<version>.ids and <room>/<version>.json
//     have been fsynced and atomically renamed into place.
//   - <room>/current may only ever reference a version whose .json digest
//     equals <version> and whose .ids digest equals snapshot.registry.
//   - Pinned readers (Open) ignore mutable <room>/current and verify the
//     caller-supplied 64-hex SHA-256 pin against the exact canonical JSON bytes.
package handoff

//go:generate sh -c "faric go -package policy -o internal/policy/policy_gen.go policy.fari"

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"

	basehandoff "github.com/WillBeebe/cogitamus/base/handoff"
	"github.com/WillBeebe/cogitamus/handoff/internal/policy"
	fari "github.com/WillBeebe/fari/wire/stream"
)

const (
	// VoteBankSchema identifies advisory teacher vote-bank snapshots. It is
	// deliberately distinct from observed Memoria outcome schemas
	// ("tell-abc-v1-...") so forecasts can never enter observed event rooms.
	VoteBankSchema = "cogitamus-votes-v1"

	// MaxWriters caps total unique teacher contributions per room.
	MaxWriters = 1_000_000

	// MaxCellVotes caps total teacher votes per (a, b) context cell, matching
	// memoria/handoff/votes.fari and memoria/routing/forecast.go.
	MaxCellVotes = 1_000_000

	maxSnapshotBytes = 4096

	voteBankOpcode       uint16 = 0x5642 // "VB"
	voteBankFrameVersion uint16 = 1
)

var (
	// ErrInvalidInput reports malformed room names, pins, contexts, or logits.
	ErrInvalidInput = errors.New("handoff: invalid input")
	// ErrInvalidSnapshot reports schema, room, writer, or count bound failures.
	ErrInvalidSnapshot = errors.New("handoff: invalid vote-bank snapshot")
	// ErrDigestMismatch reports SHA-256 mismatch or oversized snapshot bytes.
	ErrDigestMismatch = errors.New("handoff: snapshot digest mismatch or excessive size")
	// ErrNonCanonical reports duplicate keys, extra fields, or noncanonical JSON.
	ErrNonCanonical = errors.New("handoff: noncanonical vote-bank snapshot")
	// ErrPinMismatch reports a verified envelope whose embedded pin differs from the expected pin.
	ErrPinMismatch = errors.New("handoff: vote-bank pin mismatch")
	// ErrStaleBase reports compare-and-swap mismatch against <room>/current.
	ErrStaleBase = errors.New("handoff: stale base version")
	// ErrDuplicateContributor reports a repeated contributor ID within a batch or room history.
	ErrDuplicateContributor = errors.New("handoff: duplicate contributor")
	// ErrPublisherLocked reports an active or unrecovered <room>/.publishing lock.
	ErrPublisherLocked = errors.New("handoff: publisher lock held")
	// ErrWriterLimit reports exceeding MaxWriters in a room.
	ErrWriterLimit = errors.New("handoff: writer limit exceeded")
	// ErrCellLimit reports exceeding MaxCellVotes in any context cell.
	ErrCellLimit = errors.New("handoff: cell vote limit exceeded")

	validRoomName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	validPinHex   = regexp.MustCompile(`^[0-9a-f]{64}$`)

	// publishHook is an internal test seam invoked around visibility transitions.
	publishHook func(stage string) error
)

// TeacherVotes stores hard teacher forecasts for one (a, b) context in A, B, C order.
// Keep teacher forecasts strictly separate from verified outcome banks.
type TeacherVotes [3]uint32

// Support returns the total teacher vote count for this cell.
func (v TeacherVotes) Support() uint64 {
	return uint64(v[0]) + uint64(v[1]) + uint64(v[2])
}

// Valid reports whether the cell vote total is within MaxCellVotes.
func (v TeacherVotes) Valid() bool {
	return v.Support() <= MaxCellVotes
}

// Leader returns the unique winning action index (0..2), or -1 on tie or zero votes.
func (v TeacherVotes) Leader() int {
	for k, n := range v {
		if n > v[(k+1)%3] && n > v[(k+2)%3] {
			return k
		}
	}
	return -1
}

// Contribution is one teacher's bounded vote contribution. Each ID may be
// published to a room at most once.
type Contribution struct {
	ID    string
	Cells [9]TeacherVotes
}

// Snapshot is the canonical on-disk wire representation of a versioned vote bank.
type Snapshot struct {
	Schema   string     `json:"schema"`
	Room     string     `json:"room"`
	Previous *string    `json:"previous"`
	Writers  int        `json:"writers"`
	Counts   [27]uint32 `json:"counts"`
	Registry string     `json:"registry"`
}

// VoteBank is an immutable in-memory view of a pinned advisory vote bank.
type VoteBank struct {
	Room  string
	Pin   string
	Cells [9]TeacherVotes
}

type canonicalVoteBank struct {
	Schema string     `json:"schema"`
	Room   string     `json:"room"`
	Counts [27]uint32 `json:"counts"`
}

// Valid checks room syntax, optional pin format, and per-cell vote caps.
func (vb VoteBank) Valid() error {
	if !validRoomName.MatchString(vb.Room) {
		return fmt.Errorf("%w: invalid room %q", ErrInvalidInput, vb.Room)
	}
	if vb.Pin != "" && !validPinHex.MatchString(vb.Pin) {
		return fmt.Errorf("%w: invalid pin", ErrInvalidInput)
	}
	for i, c := range vb.Cells {
		if !c.Valid() {
			return fmt.Errorf("%w: cell %d exceeds %d", ErrCellLimit, i, MaxCellVotes)
		}
	}
	return nil
}

// CanonicalPin computes the deterministic SHA-256 digest of the canonical
// schema, room, and 27 vote counters.
func (vb VoteBank) CanonicalPin() (string, error) {
	if !validRoomName.MatchString(vb.Room) {
		return "", fmt.Errorf("%w: invalid room %q", ErrInvalidInput, vb.Room)
	}
	var counts [27]uint32
	for i, c := range vb.Cells {
		if !c.Valid() {
			return "", fmt.Errorf("%w: cell %d exceeds %d", ErrCellLimit, i, MaxCellVotes)
		}
		counts[3*i] = c[0]
		counts[3*i+1] = c[1]
		counts[3*i+2] = c[2]
	}
	raw, err := json.Marshal(canonicalVoteBank{
		Schema: VoteBankSchema,
		Room:   vb.Room,
		Counts: counts,
	})
	if err != nil {
		return "", err
	}
	return sha256Hex(raw), nil
}

// Cell returns the teacher votes for context (a, b) with a, b in 0..2.
func (vb VoteBank) Cell(a, b int) (TeacherVotes, error) {
	if a < 0 || a > 2 || b < 0 || b > 2 {
		return TeacherVotes{}, fmt.Errorf("%w: context (%d,%d) outside [0..2]", ErrInvalidInput, a, b)
	}
	return vb.Cells[3*a+b], nil
}

// Reader owns an immutable, SHA-256-verified vote-bank snapshot.
// All read methods are safe for concurrent use.
type Reader struct {
	snap    Snapshot
	version string
}

// Version returns the verified 64-hex SHA-256 snapshot digest.
func (r *Reader) Version() string { return r.version }

// Room returns the snapshot's room identifier.
func (r *Reader) Room() string { return r.snap.Room }

// Previous returns the parent snapshot digest, or "" for an initial snapshot.
func (r *Reader) Previous() string {
	if r.snap.Previous == nil {
		return ""
	}
	return *r.snap.Previous
}

// Writers returns the number of unique teacher contributions merged into this snapshot.
func (r *Reader) Writers() int { return r.snap.Writers }

// Registry returns the SHA-256 digest of the canonical sorted writer registry.
func (r *Reader) Registry() string { return r.snap.Registry }

// Snapshot returns a copy of the validated Snapshot payload.
func (r *Reader) Snapshot() Snapshot {
	cp := r.snap
	if r.snap.Previous != nil {
		prev := *r.snap.Previous
		cp.Previous = &prev
	}
	return cp
}

// VoteBank returns an immutable VoteBank pinned to this snapshot's SHA-256 version.
func (r *Reader) VoteBank() VoteBank {
	var cells [9]TeacherVotes
	for i := range cells {
		cells[i] = TeacherVotes{r.snap.Counts[3*i], r.snap.Counts[3*i+1], r.snap.Counts[3*i+2]}
	}
	return VoteBank{
		Room:  r.snap.Room,
		Pin:   r.version,
		Cells: cells,
	}
}

// Cell returns the verified teacher votes for context (a, b) in 0..2.
func (r *Reader) Cell(a, b int) (TeacherVotes, error) {
	if r == nil || r.snap.Writers == 0 || a < 0 || a > 2 || b < 0 || b > 2 {
		return TeacherVotes{}, fmt.Errorf("%w: uninitialized reader or invalid context", ErrInvalidInput)
	}
	i := 3 * (3*a + b)
	return TeacherVotes{r.snap.Counts[i], r.snap.Counts[i+1], r.snap.Counts[i+2]}, nil
}

// Seal encodes this verified snapshot's VoteBank into a signed Fari teach frame.
func (r *Reader) Seal() ([]byte, error) {
	if r == nil || r.snap.Writers == 0 {
		return nil, fmt.Errorf("%w: uninitialized reader", ErrInvalidInput)
	}
	return SealVoteBank(r.VoteBank())
}

func sha256Hex(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

func readLimited(root *os.Root, name string, limit int64) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%w: %s invalid type or size", ErrDigestMismatch, name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("%w: %s exceeds %d bytes", ErrDigestMismatch, name, limit)
	}
	return raw, nil
}

func readCurrent(root *os.Root, room string) (string, error) {
	raw, err := readLimited(root, room+"/current", 64)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !validPinHex.Match(raw) {
		return "", fmt.Errorf("%w: invalid current pointer", ErrInvalidSnapshot)
	}
	return string(raw), nil
}

// Current returns the room's mutable latest version pointer, or "" if unpublished.
// Callers verifying snapshots MUST pass an independently trusted pin to Open.
func Current(dir, room string) (string, error) {
	if dir == "" || !validRoomName.MatchString(room) {
		return "", fmt.Errorf("%w: invalid directory or room", ErrInvalidInput)
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer root.Close()
	return readCurrent(root, room)
}

func readRegistry(root *os.Root, name string, snap Snapshot) ([]string, error) {
	raw, err := readLimited(root, name, 66*int64(snap.Writers)+1)
	if err != nil {
		return nil, err
	}
	var ids []string
	if sha256Hex(raw) != snap.Registry || json.Unmarshal(raw, &ids) != nil || len(ids) != snap.Writers {
		return nil, fmt.Errorf("%w: corrupt writer registry", ErrDigestMismatch)
	}
	for i, id := range ids {
		if !validRoomName.MatchString(id) || (i > 0 && id <= ids[i-1]) {
			return nil, fmt.Errorf("%w: invalid writer registry ordering", ErrInvalidSnapshot)
		}
	}
	canonical, err := json.Marshal(ids)
	if err != nil || !bytes.Equal(canonical, raw) {
		return nil, fmt.Errorf("%w: noncanonical writer registry", ErrNonCanonical)
	}
	return ids, nil
}

// Open loads and strictly verifies the exact pinned vote-bank snapshot.
// It never follows mutable <room>/current.
func Open(root fs.FS, room, version string) (*Reader, error) {
	if root == nil || !validRoomName.MatchString(room) || !validPinHex.MatchString(version) {
		return nil, fmt.Errorf("%w: invalid room or missing version pin", ErrInvalidInput)
	}
	f, err := root.Open(room + "/" + version + ".json")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxSnapshotBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxSnapshotBytes || sha256Hex(raw) != version {
		return nil, ErrDigestMismatch
	}
	var s Snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidSnapshot, err)
	}
	canonical, err := json.Marshal(s)
	if err != nil || !bytes.Equal(canonical, raw) {
		return nil, ErrNonCanonical
	}
	if s.Schema != VoteBankSchema || s.Room != room || !validPinHex.MatchString(s.Registry) ||
		(s.Previous != nil && !validPinHex.MatchString(*s.Previous)) {
		return nil, ErrInvalidSnapshot
	}
	if s.Writers < 1 || s.Writers > MaxWriters {
		return nil, ErrInvalidSnapshot
	}
	var grandTotal uint64
	for i := range 9 {
		cell := TeacherVotes{s.Counts[3*i], s.Counts[3*i+1], s.Counts[3*i+2]}
		if !cell.Valid() {
			return nil, fmt.Errorf("%w: cell %d exceeds %d", ErrCellLimit, i, MaxCellVotes)
		}
		grandTotal += cell.Support()
	}
	if grandTotal == 0 {
		return nil, fmt.Errorf("%w: empty vote bank", ErrInvalidSnapshot)
	}
	return &Reader{snap: s, version: version}, nil
}

type preparedBatch struct {
	ids    []string
	counts [27]uint32
}

func prepareContributions(contribs []Contribution) (preparedBatch, error) {
	if len(contribs) == 0 || len(contribs) > MaxWriters {
		return preparedBatch{}, fmt.Errorf("%w: empty or oversized contribution batch", ErrInvalidInput)
	}
	seen := make(map[string]struct{}, len(contribs))
	var out preparedBatch
	out.ids = make([]string, 0, len(contribs))
	for _, c := range contribs {
		if !validRoomName.MatchString(c.ID) {
			return preparedBatch{}, fmt.Errorf("%w: invalid contributor id %q", ErrInvalidInput, c.ID)
		}
		if _, dup := seen[c.ID]; dup {
			return preparedBatch{}, fmt.Errorf("%w: %q", ErrDuplicateContributor, c.ID)
		}
		seen[c.ID] = struct{}{}
		var contribTotal uint64
		for i, cell := range c.Cells {
			if !cell.Valid() {
				return preparedBatch{}, fmt.Errorf("%w: contributor %q cell %d", ErrCellLimit, c.ID, i)
			}
			contribTotal += cell.Support()
			for k := range 3 {
				sum := uint64(out.counts[3*i+k]) + uint64(cell[k])
				if sum > MaxCellVotes {
					return preparedBatch{}, fmt.Errorf("%w: cell %d overflow", ErrCellLimit, i)
				}
				out.counts[3*i+k] = uint32(sum)
			}
			merged := TeacherVotes{out.counts[3*i], out.counts[3*i+1], out.counts[3*i+2]}
			if !merged.Valid() {
				return preparedBatch{}, fmt.Errorf("%w: cell %d exceeds %d", ErrCellLimit, i, MaxCellVotes)
			}
		}
		if contribTotal == 0 {
			return preparedBatch{}, fmt.Errorf("%w: contributor %q has zero votes", ErrInvalidInput, c.ID)
		}
		out.ids = append(out.ids, c.ID)
	}
	return out, nil
}

type publication struct {
	version  string
	ids, raw []byte
}

func buildPublication(root *os.Root, room, base string, batch preparedBatch) (publication, error) {
	snap := Snapshot{Schema: VoteBankSchema, Room: room}
	var ids []string
	if base != "" {
		r, err := Open(root.FS(), room, base)
		if err != nil {
			return publication{}, err
		}
		snap = r.snap
		prev := base
		snap.Previous = &prev
		if len(batch.ids) > MaxWriters-snap.Writers {
			return publication{}, ErrWriterLimit
		}
		ids, err = readRegistry(root, room+"/"+base+".ids", snap)
		if err != nil {
			return publication{}, err
		}
	}
	underLimit := len(ids)+len(batch.ids) <= MaxWriters
	validCounts := true
	for i := range 9 {
		var cellSum uint64
		for k := range 3 {
			sum := uint64(snap.Counts[3*i+k]) + uint64(batch.counts[3*i+k])
			if sum > MaxCellVotes {
				validCounts = false
				break
			}
			snap.Counts[3*i+k] = uint32(sum)
			cellSum += sum
		}
		if cellSum > MaxCellVotes {
			validCounts = false
			break
		}
	}
	if !validCounts {
		return publication{}, ErrCellLimit
	}
	ids = append(ids, batch.ids...)
	slices.Sort(ids)
	duplicateWriter := len(slices.Compact(slices.Clone(ids))) != len(ids)
	ok, err := policy.AcceptPublish(true, duplicateWriter, validCounts, underLimit)
	if err != nil {
		return publication{}, err
	}
	if !ok {
		if duplicateWriter {
			return publication{}, ErrDuplicateContributor
		}
		if !underLimit {
			return publication{}, ErrWriterLimit
		}
		return publication{}, ErrInvalidInput
	}
	idBytes, err := json.Marshal(ids)
	if err != nil {
		return publication{}, err
	}
	snap.Writers = len(ids)
	snap.Registry = sha256Hex(idBytes)
	raw, err := json.Marshal(snap)
	if err != nil {
		return publication{}, err
	}
	if len(raw) > maxSnapshotBytes {
		return publication{}, ErrDigestMismatch
	}
	return publication{version: sha256Hex(raw), ids: idBytes, raw: raw}, nil
}

// Preview deterministically computes the next vote-bank version digest for
// expected without mutating disk state.
func Preview(dir, room, expected string, contribs []Contribution) (string, error) {
	if dir == "" || !validRoomName.MatchString(room) || (expected != "" && !validPinHex.MatchString(expected)) {
		return "", fmt.Errorf("%w: invalid directory, room or base version", ErrInvalidInput)
	}
	batch, err := prepareContributions(contribs)
	if err != nil {
		return "", err
	}
	var root *os.Root
	if expected != "" {
		root, err = os.OpenRoot(dir)
		if err != nil {
			return "", err
		}
		defer root.Close()
	}
	p, err := buildPublication(root, room, expected, batch)
	return p.version, err
}

func runHook(stage string) error {
	if publishHook != nil {
		return publishHook(stage)
	}
	return nil
}

// Publish atomically appends one or more teacher vote contributions to exactly
// the expected base version ("" creates a new room).
//
// Visibility point: <room>/current is updated last, only after <version>.ids
// and <version>.json have been fsynced and atomically renamed into place.
func Publish(dir, room, expected string, contribs []Contribution) (version string, err error) {
	if dir == "" || !validRoomName.MatchString(room) || (expected != "" && !validPinHex.MatchString(expected)) {
		return "", fmt.Errorf("%w: invalid directory, room or base version", ErrInvalidInput)
	}
	batch, err := prepareContributions(contribs)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.Mkdir(room, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	info, err := root.Lstat(room)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: room path is not a directory", ErrInvalidInput)
	}
	lock := room + "/.publishing"
	if err := root.Mkdir(lock, 0700); err != nil {
		return "", fmt.Errorf("%w: %v", ErrPublisherLocked, err)
	}
	keepLockOnAbort := false
	defer func() {
		if !keepLockOnAbort {
			err = errors.Join(err, root.Remove(lock))
		}
	}()
	base, err := readCurrent(root, room)
	if err != nil {
		return "", err
	}
	ok, polErr := policy.AcceptPublish(base == expected, false, true, true)
	if polErr != nil {
		return "", polErr
	}
	if !ok {
		return "", fmt.Errorf("%w: current=%q expected=%q", ErrStaleBase, base, expected)
	}
	p, err := buildPublication(root, room, base, batch)
	if err != nil {
		return "", err
	}
	steps := []struct {
		stage string
		name  string
		data  []byte
	}{
		{"before_ids", p.version + ".ids", p.ids},
		{"before_snapshot", p.version + ".json", p.raw},
		{"before_current", "current", []byte(p.version)},
	}
	for _, step := range steps {
		if herr := runHook(step.stage); herr != nil {
			keepLockOnAbort = true
			return "", herr
		}
		if err := replaceFile(root, lock+"/next", room+"/"+step.name, step.data); err != nil {
			return "", err
		}
	}
	if herr := runHook("after_current"); herr != nil {
		keepLockOnAbort = true
		return "", herr
	}
	return p.version, nil
}

// RecoverLock cleans up an abandoned <room>/.publishing lock after confirming
// no publisher process is live, then verifies the visible <room>/current
// snapshot and writer registry for consistency. Returns the verified current
// version (or "" if no version became visible prior to interruption).
func RecoverLock(dir, room string) (string, error) {
	if dir == "" || !validRoomName.MatchString(room) {
		return "", fmt.Errorf("%w: invalid directory or room", ErrInvalidInput)
	}
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer root.Close()
	lock := room + "/.publishing"
	if info, lerr := root.Lstat(lock); lerr == nil {
		if !info.IsDir() {
			return "", fmt.Errorf("%w: invalid lock entry", ErrInvalidSnapshot)
		}
		if rerr := root.Remove(lock + "/next"); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			return "", rerr
		}
		if rerr := root.Remove(lock); rerr != nil {
			return "", rerr
		}
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return "", lerr
	}
	cur, err := readCurrent(root, room)
	if err != nil {
		return "", err
	}
	if cur == "" {
		return "", nil
	}
	r, err := Open(root.FS(), room, cur)
	if err != nil {
		return "", err
	}
	if _, err := readRegistry(root, room+"/"+cur+".ids", r.snap); err != nil {
		return "", err
	}
	return cur, nil
}

func replaceFile(root *os.Root, tmp, dest string, data []byte) error {
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, dest)
}

func encodeVoteBankTokens(vb VoteBank) ([]uint16, error) {
	if err := vb.Valid(); err != nil {
		return nil, err
	}
	if vb.Pin == "" {
		pin, err := vb.CanonicalPin()
		if err != nil {
			return nil, err
		}
		vb.Pin = pin
	}
	pinBytes, err := hex.DecodeString(vb.Pin)
	if err != nil || len(pinBytes) != 32 {
		return nil, fmt.Errorf("%w: invalid pin hex", ErrInvalidInput)
	}
	roomBytes := []byte(vb.Room)
	tokens := make([]uint16, 0, 3+len(roomBytes)+32+54)
	tokens = append(tokens, voteBankOpcode, voteBankFrameVersion, uint16(len(roomBytes)))
	for _, b := range roomBytes {
		tokens = append(tokens, uint16(b))
	}
	for _, b := range pinBytes {
		tokens = append(tokens, uint16(b)+1)
	}
	for _, cell := range vb.Cells {
		for _, v := range cell {
			lo := uint16((v & 0x3FF) + 1)
			hi := uint16(((v >> 10) & 0x3FF) + 1)
			tokens = append(tokens, lo, hi)
		}
	}
	if len(tokens) > fari.MaxTokensV1 {
		return nil, fmt.Errorf("%w: encoded frame exceeds fari.MaxTokensV1", ErrInvalidInput)
	}
	return tokens, nil
}

// SealVoteBank encodes a VoteBank into nonzero uint16 limbs (<= fari.MaxTokensV1)
// and seals one signed Fari teach frame via cogitamus/base/handoff.Seal.
// If vb.Pin is empty, CanonicalPin() is computed and embedded.
func SealVoteBank(vb VoteBank) ([]byte, error) {
	tokens, err := encodeVoteBankTokens(vb)
	if err != nil {
		return nil, err
	}
	return basehandoff.Seal(tokens)
}

// OpenVoteBank verifies a signed Fari teach frame via cogitamus/base/handoff.Open,
// decodes the VoteBank, and requires the embedded pin to match expectedPin.
func OpenVoteBank(envelope []byte, expectedPin string) (VoteBank, error) {
	if !validPinHex.MatchString(expectedPin) {
		return VoteBank{}, fmt.Errorf("%w: expected 64-hex pin", ErrInvalidInput)
	}
	tokens, err := basehandoff.Open(envelope)
	if err != nil {
		return VoteBank{}, fmt.Errorf("%w: %v", ErrDigestMismatch, err)
	}
	if len(tokens) < 3+1+32+54 {
		return VoteBank{}, fmt.Errorf("%w: truncated vote-bank frame", ErrInvalidSnapshot)
	}
	if tokens[0] != voteBankOpcode || tokens[1] != voteBankFrameVersion {
		return VoteBank{}, fmt.Errorf("%w: unsupported vote-bank opcode or version", ErrInvalidSnapshot)
	}
	roomLen := int(tokens[2])
	if roomLen < 1 || roomLen > 63 || len(tokens) != 3+roomLen+32+54 {
		return VoteBank{}, fmt.Errorf("%w: invalid vote-bank frame length", ErrInvalidSnapshot)
	}
	roomBytes := make([]byte, roomLen)
	pos := 3
	for i := range roomLen {
		if tokens[pos] > 0x7f {
			return VoteBank{}, fmt.Errorf("%w: non-ASCII room byte", ErrInvalidSnapshot)
		}
		roomBytes[i] = byte(tokens[pos])
		pos++
	}
	room := string(roomBytes)
	if !validRoomName.MatchString(room) {
		return VoteBank{}, fmt.Errorf("%w: invalid room %q", ErrInvalidSnapshot, room)
	}
	pinBytes := make([]byte, 32)
	for i := range 32 {
		t := tokens[pos]
		if t < 1 || t > 256 {
			return VoteBank{}, fmt.Errorf("%w: invalid pin byte token", ErrInvalidSnapshot)
		}
		pinBytes[i] = byte(t - 1)
		pos++
	}
	pin := hex.EncodeToString(pinBytes)
	var cells [9]TeacherVotes
	for i := range 9 {
		for k := range 3 {
			lo, hi := tokens[pos], tokens[pos+1]
			pos += 2
			if lo < 1 || lo > 1024 || hi < 1 || hi > 1024 {
				return VoteBank{}, fmt.Errorf("%w: invalid vote limb", ErrInvalidSnapshot)
			}
			v := uint32(lo-1) | (uint32(hi-1) << 10)
			if v > MaxCellVotes {
				return VoteBank{}, ErrCellLimit
			}
			cells[i][k] = v
		}
		if !cells[i].Valid() {
			return VoteBank{}, ErrCellLimit
		}
	}
	vb := VoteBank{Room: room, Pin: pin, Cells: cells}
	if vb.Pin != expectedPin {
		return VoteBank{}, fmt.Errorf("%w: got %s want %s", ErrPinMismatch, vb.Pin, expectedPin)
	}
	return vb, nil
}
