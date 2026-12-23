package codec

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	FrameKindPacket uint8 = 1
	FrameKindSeal   uint8 = 2
)

var (
	ErrEpochRetired         = errors.New("codec: epoch retired after damaged transcript")
	ErrDuplicatePacket      = errors.New("codec: duplicate packet sequence")
	ErrOutOfOrderPacket     = errors.New("codec: out-of-order packet sequence")
	ErrEpochMismatch        = errors.New("codec: epoch mismatch")
	ErrRevisionMismatch     = errors.New("codec: revision mismatch")
	ErrProfileMismatch      = errors.New("codec: profile mismatch")
	ErrStateTagMismatch     = errors.New("codec: rolling state tag mismatch")
	ErrDamagedTranscript    = errors.New("codec: damaged Nexum transcript or seal")
	ErrContinuationMismatch = errors.New("codec: cryptographic seal continuation mismatch")
	ErrDurableQueue         = errors.New("codec: durable retransmit enqueue failed")
)

// WireFrame is the signed Nexum v3 wire unit carried between Sender and Receiver
// and stored byte-for-byte in DurableQueue / RetransmitBuffer.
type WireFrame struct {
	Kind           uint8                 `json:"kind"`
	Epoch          uint64                `json:"epoch"`
	Segment        uint64                `json:"segment"`
	SegmentSeq     uint64                `json:"segment_seq"`
	StreamSeq      uint64                `json:"stream_seq"`
	PrevSealDigest string                `json:"prev_seal_digest"`
	Packet         *nex.SignedPacket     `json:"packet,omitempty"`
	Seal           *nex.PacketStreamSeal `json:"seal,omitempty"`
}

// Marshal encodes WireFrame deterministically into wire bytes.
func (f WireFrame) Marshal() ([]byte, error) {
	return json.Marshal(f)
}

// UnmarshalWireFrame decodes and validates the outer WireFrame container.
func UnmarshalWireFrame(raw []byte) (WireFrame, error) {
	var f WireFrame
	if len(raw) == 0 {
		return f, ErrInvalidEnvelope
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return WireFrame{}, errors.Join(ErrInvalidEnvelope, err)
	}
	switch f.Kind {
	case FrameKindPacket:
		if f.Packet == nil || f.Seal != nil {
			return WireFrame{}, ErrInvalidEnvelope
		}
	case FrameKindSeal:
		if f.Seal == nil || f.Packet != nil {
			return WireFrame{}, ErrInvalidEnvelope
		}
	default:
		return WireFrame{}, ErrInvalidEnvelope
	}
	return f, nil
}

// RetransmitRecord stores one exact signed wire frame for deterministic replay
// and provisional-vs-sealed tracking.
type RetransmitRecord struct {
	Epoch      uint64 `json:"epoch"`
	Segment    uint64 `json:"segment"`
	SegmentSeq uint64 `json:"segment_seq"`
	StreamSeq  uint64 `json:"stream_seq"`
	Raw        []byte `json:"raw"`
	Sealed     bool   `json:"sealed"`
}

// DurableQueue abstracts durable exact-byte queueing prior to local pool commit.
type DurableQueue interface {
	EnqueueBatch(records []RetransmitRecord) error
	MarkSealed(epoch, upToStreamSeq uint64) error
	Get(streamSeq uint64) ([]byte, bool)
	Since(fromStreamSeq uint64) ([][]byte, error)
	ResetEpoch(epoch uint64) error
}

// RetransmitBuffer is a thread-safe DurableQueue backed by an ordered byte log
// (optionally fsynced to persistPath when non-empty). When maxRetained > 0,
// oldest sealed records beyond maxRetained are pruned after MarkSealed while
// unsealed provisional records are never evicted.
type RetransmitBuffer struct {
	mu          sync.RWMutex
	epoch       uint64
	persistPath string
	maxRetained int
	records     []RetransmitRecord
	index       map[uint64]int
}

// NewRetransmitBuffer constructs a RetransmitBuffer. Pass persistPath="" for
// in-memory durability or a file path to append-fsync records before commit.
func NewRetransmitBuffer(epoch uint64, persistPath string) (*RetransmitBuffer, error) {
	return NewRetransmitBufferWithCap(epoch, persistPath, 0)
}

// NewRetransmitBufferWithCap constructs a RetransmitBuffer that bounds sealed
// record retention to maxRetained packets (0 disables pruning; unsealed
// provisional packets are always preserved).
func NewRetransmitBufferWithCap(epoch uint64, persistPath string, maxRetained int) (*RetransmitBuffer, error) {
	if maxRetained < 0 {
		maxRetained = 0
	}
	rb := &RetransmitBuffer{
		epoch:       epoch,
		persistPath: persistPath,
		maxRetained: maxRetained,
		index:       make(map[uint64]int),
	}
	if persistPath != "" {
		f, err := os.OpenFile(persistPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
		if err != nil {
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	}
	return rb, nil
}

// EnqueueBatch durably appends records before making them visible for retransmit.
func (rb *RetransmitBuffer) EnqueueBatch(records []RetransmitRecord) error {
	if len(records) == 0 {
		return nil
	}
	rb.mu.Lock()
	defer rb.mu.Unlock()

	for _, rec := range records {
		if rec.Epoch != rb.epoch {
			return fmt.Errorf("%w: record epoch %d != buffer epoch %d", ErrEpochMismatch, rec.Epoch, rb.epoch)
		}
		if _, exists := rb.index[rec.StreamSeq]; exists {
			return fmt.Errorf("%w: duplicate streamSeq %d in retransmit buffer", ErrDuplicatePacket, rec.StreamSeq)
		}
	}

	if rb.persistPath != "" {
		f, err := os.OpenFile(rb.persistPath, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return errors.Join(ErrDurableQueue, err)
		}
		enc := json.NewEncoder(f)
		for _, rec := range records {
			if err := enc.Encode(rec); err != nil {
				_ = f.Close()
				return errors.Join(ErrDurableQueue, err)
			}
		}
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return errors.Join(ErrDurableQueue, err)
		}
		if err := f.Close(); err != nil {
			return errors.Join(ErrDurableQueue, err)
		}
	}

	for _, rec := range records {
		cloned := rec
		cloned.Raw = slices.Clone(rec.Raw)
		rb.index[cloned.StreamSeq] = len(rb.records)
		rb.records = append(rb.records, cloned)
	}
	return nil
}

// MarkSealed marks all buffered frames up to upToStreamSeq (inclusive) as sealed
// and, when maxRetained > 0, prunes oldest sealed records exceeding maxRetained
// while preserving every unsealed provisional record.
func (rb *RetransmitBuffer) MarkSealed(epoch, upToStreamSeq uint64) error {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	if epoch != rb.epoch {
		return ErrEpochMismatch
	}
	for i := range rb.records {
		if rb.records[i].StreamSeq <= upToStreamSeq {
			rb.records[i].Sealed = true
		}
	}
	if rb.maxRetained > 0 && len(rb.records) > rb.maxRetained {
		excess := len(rb.records) - rb.maxRetained
		drop := 0
		for drop < excess && rb.records[drop].Sealed {
			drop++
		}
		if drop > 0 {
			rb.records = append([]RetransmitRecord(nil), rb.records[drop:]...)
			clear(rb.index)
			for i, rec := range rb.records {
				rb.index[rec.StreamSeq] = i
			}
		}
	}
	return nil
}

// Get returns a defensive copy of the exact signed wire frame at streamSeq.
func (rb *RetransmitBuffer) Get(streamSeq uint64) ([]byte, bool) {
	rb.mu.RLock()
	defer rb.mu.RUnlock()
	idx, ok := rb.index[streamSeq]
	if !ok {
		return nil, false
	}
	return slices.Clone(rb.records[idx].Raw), true
}

// Since returns exact signed wire bytes for every buffered packet with
// StreamSeq >= fromStreamSeq in ascending order.
func (rb *RetransmitBuffer) Since(fromStreamSeq uint64) ([][]byte, error) {
	rb.mu.RLock()
	defer rb.mu.RUnlock()
	var out [][]byte
	for _, rec := range rb.records {
		if rec.StreamSeq >= fromStreamSeq {
			out = append(out, slices.Clone(rec.Raw))
		}
	}
	return out, nil
}

// ResetEpoch clears all buffered packets and binds the queue to a clean epoch.
func (rb *RetransmitBuffer) ResetEpoch(epoch uint64) error {
	rb.mu.Lock()
	defer rb.mu.Unlock()
	if rb.persistPath != "" {
		f, err := os.OpenFile(rb.persistPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
		if err != nil {
			return err
		}
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	rb.epoch = epoch
	rb.records = nil
	rb.index = make(map[uint64]int)
	return nil
}

func genesisContinuationDigest(configPin string, epoch uint64) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("cogitamus-epoch-genesis/v2|%s|%d", configPin, epoch)))
	return hex.EncodeToString(sum[:])
}

// SealContinuationDigest computes the cryptographic continuation binding digest
// tying segment N's verified seal into segment N+1's StreamID and seal summary.
func SealContinuationDigest(seal nex.PacketStreamSeal) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("cogitamus-seal-cont/v2|%s|%s|%s|%s|%d|%d",
		seal.StreamID, seal.SealedRootDigest, seal.FinalPacketHash, seal.MerkleRoot, seal.TotalPackets, seal.TotalBytes)))
	return hex.EncodeToString(sum[:])
}

func segmentStreamID(configPin string, epoch, segment uint64, prevSealDigest string) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%s", configPin, epoch, segment, prevSealDigest)))
	return fmt.Sprintf("cog-v2-%d-%d-%s", epoch, segment, hex.EncodeToString(sum[:16]))
}

func sealSummaryForSegment(configPin string, epoch, segment uint64, prevSealDigest string) string {
	return fmt.Sprintf("cog-seal/v2|pin=%s|epoch=%d|seg=%d|prev=%s", configPin[:16], epoch, segment, prevSealDigest)
}

func nonDecreasingUTC(last time.Time) time.Time {
	now := time.Now().UTC()
	if !last.IsZero() && !now.After(last) {
		return last.Add(time.Nanosecond)
	}
	return now
}

// SendRequest describes one logical window of <=1152 plain IDs to send.
type SendRequest struct {
	Domain       uint8
	IDs          []uint32
	PTS          int64
	ParentPTS    int64
	HasParentPTS bool
	Budget       int
}

// SendResult describes all ordered wire units (packets and any triggered
// 64-packet segment seals) emitted for one window.
type SendResult struct {
	WireFrames       [][]byte
	Packets          int
	Seals            int
	UsedPhrases      bool
	WireIDs          []uint32
	StartStreamSeq   uint64
	EndStreamSeq     uint64
	ProvisionalCount int
	StateTag         uint32
}

type committedPacketRecord struct {
	payload   []byte
	timestamp time.Time
}

// Sender implements the single-writer-per-direction outbound Nexum v3 ordered
// signed transport over its own private living Pool.
type Sender struct {
	mu sync.Mutex

	author    nex.Identity
	authorPub nex.Public
	agreed    AgreedSession
	pool      *Pool
	queue     DurableQueue

	epoch          uint64
	revision       uint32
	retired        bool
	sourceSeq      [DomainCount]uint64
	streamSeq      uint64
	segment        uint64
	segmentSeq     uint64
	prevSealDigest string
	builder        *nex.PacketStreamBuilder
	segHistory     []committedPacketRecord
	lastSignTime   time.Time

	hasSealed   bool
	sealedUpTo  uint64
	lastSealDig string
}

// NewSender creates an isolated Sender owning its own living Pool, signing
// identity, and durable retransmit queue. Pass queue == nil for an in-memory
// RetransmitBuffer.
func NewSender(author nex.Identity, agreed AgreedSession, queue DurableQueue) (*Sender, error) {
	if err := agreed.Params.Validate(); err != nil {
		return nil, err
	}
	pub, err := author.Public()
	if err != nil {
		return nil, err
	}
	var opts []PoolOption
	if len(agreed.Params.LessonTokens) > 0 {
		opts = append(opts, WithLessonTokens(agreed.Params.LessonTokens))
	}
	pool, err := NewPool(agreed.Params.Profile, opts...)
	if err != nil {
		return nil, err
	}
	if queue == nil {
		queue, err = NewRetransmitBuffer(agreed.Params.StartingEpoch, "")
		if err != nil {
			return nil, err
		}
	}
	return &Sender{
		author:         author,
		authorPub:      pub,
		agreed:         agreed,
		pool:           pool,
		queue:          queue,
		epoch:          agreed.Params.StartingEpoch,
		revision:       1,
		prevSealDigest: genesisContinuationDigest(agreed.ConfigPin, agreed.Params.StartingEpoch),
	}, nil
}

// Pool exposes read-only stats/tag inspection or copy; production callers route
// traffic through SendWindow.
func (s *Sender) Pool() *Pool { return s.pool }

// AuthorPublic returns the public identity bound to this Sender.
func (s *Sender) AuthorPublic() nex.Public { return s.authorPub }

// Epoch returns the active sender epoch.
func (s *Sender) Epoch() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

// Retired reports whether the current epoch has been retired.
func (s *Sender) Retired() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.retired
}

// ProvisionalCount returns the number of unsealed packets in the active segment.
func (s *Sender) ProvisionalCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return int(s.segmentSeq)
}

// SealedSeq returns the highest streamSeq covered by an emitted segment seal.
func (s *Sender) SealedSeq() (uint64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sealedUpTo, s.hasSealed
}

// Queue returns the DurableQueue holding exact signed bytes for retransmission.
func (s *Sender) Queue() DurableQueue { return s.queue }

// Retransmit returns exact pre-signed wire packet bytes for streamSeq >= fromSeq
// without touching or mutating the living pool.
func (s *Sender) Retransmit(fromSeq uint64) ([][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retired {
		return nil, ErrEpochRetired
	}
	return s.queue.Since(fromSeq)
}

// RetireEpoch marks the current epoch terminal so no further packets can be sent
// until RestartEpoch starts a clean empty epoch.
func (s *Sender) RetireEpoch() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retired = true
}

// RestartEpoch performs a clean empty epoch reset with a strictly higher epoch
// and a brand-new empty Pool and zeroed provisional state.
func (s *Sender) RestartEpoch(newEpoch uint64, newRevision uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if newEpoch <= s.epoch {
		return fmt.Errorf("%w: restart epoch %d must exceed %d", ErrEpochMismatch, newEpoch, s.epoch)
	}
	var opts []PoolOption
	if len(s.agreed.Params.LessonTokens) > 0 {
		opts = append(opts, WithLessonTokens(s.agreed.Params.LessonTokens))
	}
	freshPool, err := NewPool(s.agreed.Params.Profile, opts...)
	if err != nil {
		return err
	}
	if err := s.queue.ResetEpoch(newEpoch); err != nil {
		return err
	}
	s.pool = freshPool
	s.epoch = newEpoch
	s.revision = newRevision
	s.retired = false
	s.sourceSeq = [DomainCount]uint64{}
	s.streamSeq = 0
	s.segment = 0
	s.segmentSeq = 0
	s.prevSealDigest = genesisContinuationDigest(s.agreed.ConfigPin, newEpoch)
	s.builder = nil
	s.segHistory = nil
	s.hasSealed = false
	s.sealedUpTo = 0
	s.lastSealDig = ""
	return nil
}

func (s *Sender) rebuildCurrentSegmentBuilder() error {
	if len(s.segHistory) == 0 {
		s.builder = nil
		s.lastSignTime = time.Time{}
		return nil
	}
	streamID := segmentStreamID(s.agreed.ConfigPin, s.epoch, s.segment, s.prevSealDigest)
	b, err := nex.NewPacketStreamBuilder(s.author, streamID, nex.PacketKindWork, 0, s.agreed.Params.MaxPayloadBytes)
	if err != nil {
		return err
	}
	var lastT time.Time
	for _, rec := range s.segHistory {
		if _, err := b.AppendPacket(rec.payload, rec.timestamp); err != nil {
			return err
		}
		lastT = rec.timestamp
	}
	s.builder = b
	s.lastSignTime = lastT
	return nil
}

func (s *Sender) ensureSegmentBuilder() (*nex.PacketStreamBuilder, error) {
	if s.builder != nil {
		return s.builder, nil
	}
	streamID := segmentStreamID(s.agreed.ConfigPin, s.epoch, s.segment, s.prevSealDigest)
	b, err := nex.NewPacketStreamBuilder(s.author, streamID, nex.PacketKindWork, 0, s.agreed.Params.MaxPayloadBytes)
	if err != nil {
		return nil, err
	}
	s.builder = b
	return b, nil
}

// partitionWindowFragments splits wireIDs cleanly against budget without
// ever splitting an [EscapeID, offset] pair across two fragments when
// phrase mode is enabled.
func partitionWindowFragments(h BaseFragmentTemplate, wireIDs []uint32, budget int) ([][]uint32, error) {
	phrases := h.Header.Flags&FlagPhrases != 0
	var isEscapeSecond []bool
	if phrases {
		isEscapeSecond = make([]bool, len(wireIDs))
		for i := 0; i < len(wireIDs); i++ {
			if wireIDs[i] == EscapeID && i+1 < len(wireIDs) {
				isEscapeSecond[i+1] = true
				i++
			}
		}
	}

	var chunks [][]uint32
	remStart := 0
	for remStart < len(wireIDs) {
		rem := wireIDs[remStart:]
		_, consumed, err := PackEnvelopePrefix(h.Header, rem, budget)
		if err != nil {
			return nil, err
		}
		if consumed == 0 {
			return nil, ErrBudgetTooSmall
		}
		// Never end a non-final phrase fragment right after EscapeID (before its offset).
		splitAt := remStart + consumed
		if phrases && splitAt < len(wireIDs) && isEscapeSecond[splitAt] {
			if consumed <= 1 {
				return nil, ErrBudgetTooSmall
			}
			consumed--
			splitAt--
		}
		chunks = append(chunks, wireIDs[remStart:splitAt])
		remStart = splitAt
	}
	return chunks, nil
}

type BaseFragmentTemplate struct {
	Header Header
}

// SendWindow encodes one window read-only, fragments it <=4096 B, wraps and signs
// each fragment into Nexum v3 ordered packets, emits 64-packet cryptographic
// seals with continuation binding, stores exact bytes into the durable
// RetransmitBuffer BEFORE committing local Pool state.
func (s *Sender) SendWindow(req SendRequest) (*SendResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.retired {
		return nil, ErrEpochRetired
	}
	if req.Domain >= DomainCount {
		return nil, ErrInvalidDomain
	}
	if len(req.IDs) == 0 || len(req.IDs) > s.agreed.Params.MaxWindowIDs {
		return nil, ErrExpansionExceeded
	}
	budget := req.Budget
	if budget == 0 {
		budget = s.agreed.Params.MaxPayloadBytes
	}
	if budget < HeaderSizeV2+24 || budget > s.agreed.Params.MaxPayloadBytes {
		return nil, ErrBudgetTooSmall
	}

	// Stage 1: read-only encoding offer (does NOT mutate s.pool).
	offer, err := s.pool.Offer(req.Domain, req.IDs, budget)
	if err != nil {
		return nil, err
	}

	preTag := s.pool.Tag()
	srcSeq := s.sourceSeq[req.Domain]
	baseFlags := uint8(0)
	if offer.Phrases {
		baseFlags |= FlagPhrases
	}
	if req.HasParentPTS {
		baseFlags |= FlagHasParentPTS
	}
	parentPTS := int64(0)
	if req.HasParentPTS {
		parentPTS = req.ParentPTS
	}

	tmpl := BaseFragmentTemplate{
		Header: Header{
			Version:   EnvelopeVersion2,
			Domain:    req.Domain,
			Profile:   s.agreed.Params.Profile,
			Flags:     baseFlags,
			SourceSeq: srcSeq,
			StreamSeq: s.streamSeq,
			PTS:       req.PTS,
			ParentPTS: parentPTS,
			Epoch:     s.epoch,
			Revision:  s.revision,
			StateTag:  preTag,
		},
	}

	chunks, err := partitionWindowFragments(tmpl, offer.WireIDs, budget)
	if err != nil {
		return nil, err
	}

	// Snapshot segment metadata so any signing/durable error rolls back cleanly
	// without advancing Sender sequences or Poll state.
	origSeg := s.segment
	origSegSeq := s.segmentSeq
	origPrevDigest := s.prevSealDigest
	origHistory := slices.Clone(s.segHistory)
	origLastTime := s.lastSignTime
	origHasSealed := s.hasSealed
	origSealedUpTo := s.sealedUpTo
	origLastSealDig := s.lastSealDig

	rollback := func() {
		s.segment = origSeg
		s.segmentSeq = origSegSeq
		s.prevSealDigest = origPrevDigest
		s.segHistory = origHistory
		s.hasSealed = origHasSealed
		s.sealedUpTo = origSealedUpTo
		s.lastSealDig = origLastSealDig
		_ = s.rebuildCurrentSegmentBuilder()
		_ = lastTimeRestore(origLastTime, &s.lastSignTime)
	}

	fragTotal := uint16(len(chunks))
	fragGroup := uint32(0)
	if fragTotal > 1 {
		fragGroup = uint32(s.pool.Seq() + 1)
	}

	var stagedRecords []RetransmitRecord
	var wireOutputs [][]byte
	var sealMarks []uint64
	sealsEmitted := 0
	candStreamSeq := s.streamSeq

	for idx, chunk := range chunks {
		hdr := tmpl.Header
		hdr.StreamSeq = candStreamSeq
		if fragTotal > 1 {
			hdr.Flags |= FlagFragmented
			if idx == len(chunks)-1 {
				hdr.Flags |= FlagFragmentEnd
			}
			hdr.FragGroup = fragGroup
			hdr.FragIndex = uint16(idx)
			hdr.FragTotal = fragTotal
		}
		payload, err := PackEnvelope(hdr, chunk, budget)
		if err != nil {
			rollback()
			return nil, err
		}

		b, err := s.ensureSegmentBuilder()
		if err != nil {
			rollback()
			return nil, err
		}
		now := nonDecreasingUTC(s.lastSignTime)
		pkt, err := b.AppendPacket(payload, now)
		if err != nil {
			rollback()
			return nil, err
		}
		s.lastSignTime = now
		s.segHistory = append(s.segHistory, committedPacketRecord{
			payload:   slices.Clone(payload),
			timestamp: now,
		})

		frame := WireFrame{
			Kind:           FrameKindPacket,
			Epoch:          s.epoch,
			Segment:        s.segment,
			SegmentSeq:     s.segmentSeq,
			StreamSeq:      candStreamSeq,
			PrevSealDigest: s.prevSealDigest,
			Packet:         &pkt,
		}
		rawFrame, err := frame.Marshal()
		if err != nil {
			rollback()
			return nil, err
		}
		stagedRecords = append(stagedRecords, RetransmitRecord{
			Epoch:      s.epoch,
			Segment:    s.segment,
			SegmentSeq: s.segmentSeq,
			StreamSeq:  candStreamSeq,
			Raw:        rawFrame,
		})
		wireOutputs = append(wireOutputs, rawFrame)

		s.segmentSeq++
		candStreamSeq++

		if int(s.segmentSeq) >= s.agreed.Params.SealInterval {
			summary := sealSummaryForSegment(s.agreed.ConfigPin, s.epoch, s.segment, s.prevSealDigest)
			seal, err := b.Seal(summary)
			if err != nil {
				rollback()
				return nil, err
			}
			sealFrame := WireFrame{
				Kind:           FrameKindSeal,
				Epoch:          s.epoch,
				Segment:        s.segment,
				SegmentSeq:     s.segmentSeq - 1,
				StreamSeq:      candStreamSeq - 1,
				PrevSealDigest: s.prevSealDigest,
				Seal:           &seal,
			}
			rawSeal, err := sealFrame.Marshal()
			if err != nil {
				rollback()
				return nil, err
			}
			wireOutputs = append(wireOutputs, rawSeal)
			sealMarks = append(sealMarks, candStreamSeq-1)
			sealsEmitted++

			nextDigest := SealContinuationDigest(seal)
			s.prevSealDigest = nextDigest
			s.lastSealDig = nextDigest
			s.hasSealed = true
			s.sealedUpTo = candStreamSeq - 1
			s.segment++
			s.segmentSeq = 0
			s.builder = nil
			s.segHistory = nil
		}
	}

	// Stage 2: Durable RetransmitBuffer queueing MUST succeed before Pool commit!
	if err := s.queue.EnqueueBatch(stagedRecords); err != nil {
		rollback()
		return nil, errors.Join(ErrDurableQueue, err)
	}
	for _, upTo := range sealMarks {
		if err := s.queue.MarkSealed(s.epoch, upTo); err != nil {
			rollback()
			return nil, errors.Join(ErrDurableQueue, err)
		}
	}

	// Stage 3: Commit local living Pool and Sender sequence cursors.
	if err := s.pool.CommitWindow(req.Domain, offer.WireIDs, req.IDs, offer.Phrases); err != nil {
		rollback()
		return nil, err
	}
	s.sourceSeq[req.Domain]++
	startSeq := s.streamSeq
	s.streamSeq = candStreamSeq

	return &SendResult{
		WireFrames:       wireOutputs,
		Packets:          len(chunks),
		Seals:            sealsEmitted,
		UsedPhrases:      offer.Phrases,
		WireIDs:          offer.WireIDs,
		StartStreamSeq:   startSeq,
		EndStreamSeq:     candStreamSeq - 1,
		ProvisionalCount: int(s.segmentSeq),
		StateTag:         s.pool.Tag(),
	}, nil
}

func lastTimeRestore(t time.Time, dst *time.Time) bool {
	*dst = t
	return true
}

// FlushSeal closes and signs the current partial segment (<64 packets) and
// advances cryptographic continuation binding to the next segment.
func (s *Sender) FlushSeal() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.retired {
		return nil, ErrEpochRetired
	}
	if s.builder == nil || s.segmentSeq == 0 {
		return nil, ErrInvalidEnvelope
	}
	summary := sealSummaryForSegment(s.agreed.ConfigPin, s.epoch, s.segment, s.prevSealDigest)
	seal, err := s.builder.Seal(summary)
	if err != nil {
		return nil, err
	}
	lastSeq := s.streamSeq - 1
	frame := WireFrame{
		Kind:           FrameKindSeal,
		Epoch:          s.epoch,
		Segment:        s.segment,
		SegmentSeq:     s.segmentSeq - 1,
		StreamSeq:      lastSeq,
		PrevSealDigest: s.prevSealDigest,
		Seal:           &seal,
	}
	raw, err := frame.Marshal()
	if err != nil {
		return nil, err
	}
	if err := s.queue.EnqueueBatch(nil); err != nil {
		return nil, errors.Join(ErrDurableQueue, err)
	}
	if err := s.queue.MarkSealed(s.epoch, lastSeq); err != nil {
		return nil, errors.Join(ErrDurableQueue, err)
	}

	nextDigest := SealContinuationDigest(seal)
	s.prevSealDigest = nextDigest
	s.lastSealDig = nextDigest
	s.hasSealed = true
	s.sealedUpTo = lastSeq
	s.segment++
	s.segmentSeq = 0
	s.builder = nil
	s.segHistory = nil
	return raw, nil
}

// RecvResult describes one verified packet or segment seal delivered to Receiver.
type RecvResult struct {
	Kind             uint8
	WindowComplete   bool
	Sealed           bool
	Domain           uint8
	SourceSeq        uint64
	StreamSeq        uint64
	PTS              int64
	ParentPTS        int64
	HasParentPTS     bool
	Epoch            uint64
	Revision         uint32
	PlainIDs         []uint32
	StateTag         uint32
	ProvisionalCount int
	SealedSeq        uint64
	HasSealed        bool
}

type pendingWindow struct {
	active    bool
	domain    uint8
	phrases   bool
	sourceSeq uint64
	pts       int64
	parentPTS int64
	hasParent bool
	fragGroup uint32
	fragTotal uint16
	nextFrag  uint16
	wireIDs   []uint32
}

// Receiver implements the independent receiving peer for Nexum v3 ordered
// signed transport over its own isolated living Pool. It performs all
// signature, sequence, duplicate, epoch, profile, bound, and <=1152 expansion
// checks BEFORE mutating its Pool.
type Receiver struct {
	mu sync.Mutex

	authorPub nex.Public
	agreed    AgreedSession
	pool      *Pool

	epoch             uint64
	revision          uint32
	retired           bool
	retireErr         error
	expectedSourceSeq [DomainCount]uint64
	expectedStreamSeq uint64
	segment           uint64
	segmentSeq        uint64
	prevSealDigest    string
	verifier          *nex.PacketStreamVerifier

	pending          pendingWindow
	provisionalCount int
	hasSealed        bool
	sealedUpTo       uint64
}

// NewReceiver creates an isolated Receiver trusting only authorPub and holding
// its own independent Pool instance.
func NewReceiver(authorPub nex.Public, agreed AgreedSession) (*Receiver, error) {
	if err := authorPub.Validate(); err != nil {
		return nil, err
	}
	if err := agreed.Params.Validate(); err != nil {
		return nil, err
	}
	var opts []PoolOption
	if len(agreed.Params.LessonTokens) > 0 {
		opts = append(opts, WithLessonTokens(agreed.Params.LessonTokens))
	}
	pool, err := NewPool(agreed.Params.Profile, opts...)
	if err != nil {
		return nil, err
	}
	return &Receiver{
		authorPub:      authorPub,
		agreed:         agreed,
		pool:           pool,
		epoch:          agreed.Params.StartingEpoch,
		revision:       1,
		prevSealDigest: genesisContinuationDigest(agreed.ConfigPin, agreed.Params.StartingEpoch),
	}, nil
}

// Pool exposes read-only pool state for inspection.
func (r *Receiver) Pool() *Pool { return r.pool }

// Epoch returns the active receiver epoch.
func (r *Receiver) Epoch() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epoch
}

// Retired reports whether the current epoch has been retired due to a damaged transcript.
func (r *Receiver) Retired() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.retired
}

// ExpectedStreamSeq returns the next ordered stream sequence expected by Receiver.
func (r *Receiver) ExpectedStreamSeq() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.expectedStreamSeq
}

// ProvisionalCount returns the count of verified-but-unsealed packets in the current segment.
func (r *Receiver) ProvisionalCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.provisionalCount
}

// SealedSeq returns the highest streamSeq authenticated by a verified PacketStreamSeal.
func (r *Receiver) SealedSeq() (uint64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sealedUpTo, r.hasSealed
}

// RestartEpoch performs a clean empty epoch reset with a strictly higher epoch.
func (r *Receiver) RestartEpoch(newEpoch uint64, newRevision uint32) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if newEpoch <= r.epoch {
		return fmt.Errorf("%w: restart epoch %d must exceed %d", ErrEpochMismatch, newEpoch, r.epoch)
	}
	var opts []PoolOption
	if len(r.agreed.Params.LessonTokens) > 0 {
		opts = append(opts, WithLessonTokens(r.agreed.Params.LessonTokens))
	}
	freshPool, err := NewPool(r.agreed.Params.Profile, opts...)
	if err != nil {
		return err
	}
	r.pool = freshPool
	r.epoch = newEpoch
	r.revision = newRevision
	r.retired = false
	r.retireErr = nil
	r.expectedSourceSeq = [DomainCount]uint64{}
	r.expectedStreamSeq = 0
	r.segment = 0
	r.segmentSeq = 0
	r.prevSealDigest = genesisContinuationDigest(r.agreed.ConfigPin, newEpoch)
	r.verifier = nil
	r.pending = pendingWindow{}
	r.provisionalCount = 0
	r.hasSealed = false
	r.sealedUpTo = 0
	return nil
}

func (r *Receiver) ensureVerifier() (*nex.PacketStreamVerifier, error) {
	if r.verifier != nil {
		return r.verifier, nil
	}
	streamID := segmentStreamID(r.agreed.ConfigPin, r.epoch, r.segment, r.prevSealDigest)
	v, err := nex.NewPacketStreamVerifier(r.authorPub, streamID, nex.PacketKindWork, 0)
	if err != nil {
		return nil, err
	}
	r.verifier = v
	return v, nil
}

func (r *Receiver) retireLocked(err error) error {
	r.retired = true
	r.retireErr = err
	r.pending = pendingWindow{}
	return errors.Join(ErrDamagedTranscript, err)
}

// Receive validates an incoming wire frame (packet or seal), rejecting forged
// signatures, duplicates, out-of-order sequences, wrong epochs/profiles/revisions,
// invalid bounds, cross-domain slot refs, and >1152 expansions BEFORE mutating Pool.
func (r *Receiver) Receive(raw []byte) (*RecvResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.retired {
		return nil, ErrEpochRetired
	}
	frame, err := UnmarshalWireFrame(raw)
	if err != nil {
		return nil, err
	}
	if frame.Kind == FrameKindSeal {
		return r.receiveSealLocked(frame)
	}
	return r.receivePacketLocked(frame)
}

func (r *Receiver) receivePacketLocked(frame WireFrame) (*RecvResult, error) {
	pkt := *frame.Packet

	// 1. Validate epoch/segment/duplicate/sequence BEFORE expensive or stateful work.
	if frame.Epoch != r.epoch {
		return nil, fmt.Errorf("%w: frame epoch %d != active %d", ErrEpochMismatch, frame.Epoch, r.epoch)
	}
	if frame.StreamSeq < r.expectedStreamSeq {
		return nil, fmt.Errorf("%w: got %d, expected %d", ErrDuplicatePacket, frame.StreamSeq, r.expectedStreamSeq)
	}
	if frame.StreamSeq > r.expectedStreamSeq {
		return nil, fmt.Errorf("%w: got %d, expected %d", ErrOutOfOrderPacket, frame.StreamSeq, r.expectedStreamSeq)
	}
	if frame.Segment != r.segment || frame.SegmentSeq != r.segmentSeq {
		return nil, fmt.Errorf("%w: segment (%d,%d) != expected (%d,%d)", ErrOutOfOrderPacket, frame.Segment, frame.SegmentSeq, r.segment, r.segmentSeq)
	}
	if frame.PrevSealDigest != r.prevSealDigest {
		return nil, ErrContinuationMismatch
	}
	wantStreamID := segmentStreamID(r.agreed.ConfigPin, r.epoch, r.segment, r.prevSealDigest)
	if pkt.StreamID != wantStreamID || pkt.Kind != nex.PacketKindWork || pkt.Seq != r.segmentSeq {
		return nil, ErrInvalidEnvelope
	}

	// 2. Cryptographically verify Nexum Ed25519 signature & payload SHA-256 BEFORE parsing inner payload.
	if err := nex.VerifyPacket(r.authorPub, pkt); err != nil {
		return nil, err
	}

	// 3. Enforce max payload ceiling and canonically unpack & validate Envelope.
	if len(pkt.PayloadBytes) > r.agreed.Params.MaxPayloadBytes {
		return nil, ErrEnvelopeTooLarge
	}
	env, err := UnpackEnvelope(pkt.PayloadBytes)
	if err != nil {
		return nil, err
	}
	h := env.Header
	if h.Version != r.agreed.Params.ProtocolVersion {
		return nil, ErrInvalidEnvelope
	}
	if h.Epoch != r.epoch {
		return nil, ErrEpochMismatch
	}
	if h.Revision != r.revision {
		return nil, ErrRevisionMismatch
	}
	if h.Profile != r.agreed.Params.Profile {
		return nil, ErrProfileMismatch
	}
	if h.StreamSeq != r.expectedStreamSeq {
		return nil, ErrOutOfOrderPacket
	}
	if h.SourceSeq != r.expectedSourceSeq[h.Domain] {
		return nil, ErrOutOfOrderPacket
	}
	if h.StateTag != r.pool.Tag() {
		return nil, ErrStateTagMismatch
	}
	isPhrases := h.Flags&FlagPhrases != 0
	if !isLiveProfile(r.pool.Profile()) && isPhrases {
		return nil, ErrProfileMismatch
	}

	// 4. Validate fragmentation rules & simulate read-only expansion (<=1152, zero cross-domain refs).
	isFrag := h.Flags&FlagFragmented != 0
	isEnd := !isFrag || (h.Flags&FlagFragmentEnd != 0)
	if r.pending.active {
		if !isFrag || h.Domain != r.pending.domain || isPhrases != r.pending.phrases ||
			h.SourceSeq != r.pending.sourceSeq ||
			h.FragGroup != r.pending.fragGroup || h.FragTotal != r.pending.fragTotal ||
			h.FragIndex != r.pending.nextFrag || h.PTS != r.pending.pts {
			return nil, ErrInvalidEnvelope
		}
	} else {
		if isFrag && h.FragIndex != 0 {
			return nil, ErrOutOfOrderPacket
		}
	}

	combinedWire := slices.Clone(r.pending.wireIDs)
	combinedWire = append(combinedWire, env.IDs...)
	var decoded []uint32
	if isPhrases {
		if len(combinedWire) > MaxPhraseIDs {
			return nil, ErrExpansionExceeded
		}
		decoded, err = r.pool.Expand(h.Domain, combinedWire)
		if err != nil {
			return nil, err
		}
	} else {
		if len(combinedWire) > r.agreed.Params.MaxWindowIDs {
			return nil, ErrExpansionExceeded
		}
		decoded, err = r.pool.Direct(combinedWire)
		if err != nil {
			return nil, err
		}
	}
	if len(decoded) > r.agreed.Params.MaxWindowIDs {
		return nil, ErrExpansionExceeded
	}

	// 5. Commit packet into Nexum PacketStreamVerifier (checks hash-chain continuity).
	v, err := r.ensureVerifier()
	if err != nil {
		return nil, err
	}
	if err := v.VerifyNext(pkt); err != nil {
		// Authenticated packet broke Nexum transcript chain -> damaged transcript retires epoch.
		return nil, r.retireLocked(err)
	}

	// 6. All validations passed -> update Receiver window/pool state atomically.
	r.expectedStreamSeq++
	r.segmentSeq++
	r.provisionalCount++

	res := &RecvResult{
		Kind:             FrameKindPacket,
		Domain:           h.Domain,
		SourceSeq:        h.SourceSeq,
		StreamSeq:        h.StreamSeq,
		PTS:              h.PTS,
		ParentPTS:        h.ParentPTS,
		HasParentPTS:     h.Flags&FlagHasParentPTS != 0,
		Epoch:            h.Epoch,
		Revision:         h.Revision,
		ProvisionalCount: r.provisionalCount,
		SealedSeq:        r.sealedUpTo,
		HasSealed:        r.hasSealed,
	}

	if !isEnd {
		r.pending = pendingWindow{
			active:    true,
			domain:    h.Domain,
			phrases:   isPhrases,
			sourceSeq: h.SourceSeq,
			pts:       h.PTS,
			parentPTS: h.ParentPTS,
			hasParent: h.Flags&FlagHasParentPTS != 0,
			fragGroup: h.FragGroup,
			fragTotal: h.FragTotal,
			nextFrag:  h.FragIndex + 1,
			wireIDs:   combinedWire,
		}
		res.StateTag = r.pool.Tag()
		return res, nil
	}

	// Final fragment: commit living Pool cleanly (never fails after validation above).
	if err := r.pool.CommitWindow(h.Domain, combinedWire, decoded, isPhrases); err != nil {
		return nil, err
	}
	r.pending = pendingWindow{}
	r.expectedSourceSeq[h.Domain]++
	res.WindowComplete = true
	res.PlainIDs = decoded
	res.StateTag = r.pool.Tag()
	return res, nil
}

func (r *Receiver) receiveSealLocked(frame WireFrame) (*RecvResult, error) {
	seal := *frame.Seal

	// First authenticate outer seal signature to prevent unauthenticated attackers
	// from forging bad seals to DoS / retire a healthy epoch.
	if err := nex.VerifyPacketStreamSeal(r.authorPub, seal); err != nil {
		return nil, err
	}

	if frame.Epoch != r.epoch {
		return nil, r.retireLocked(fmt.Errorf("%w: seal epoch %d != active %d", ErrEpochMismatch, frame.Epoch, r.epoch))
	}
	if frame.Segment != r.segment {
		return nil, r.retireLocked(fmt.Errorf("%w: seal segment %d != active %d", ErrOutOfOrderPacket, frame.Segment, r.segment))
	}
	if frame.PrevSealDigest != r.prevSealDigest {
		return nil, r.retireLocked(ErrContinuationMismatch)
	}
	wantStreamID := segmentStreamID(r.agreed.ConfigPin, r.epoch, r.segment, r.prevSealDigest)
	wantSummary := sealSummaryForSegment(r.agreed.ConfigPin, r.epoch, r.segment, r.prevSealDigest)
	if seal.StreamID != wantStreamID || seal.Summary != wantSummary {
		return nil, r.retireLocked(ErrContinuationMismatch)
	}
	if r.verifier == nil {
		return nil, r.retireLocked(errors.New("codec: empty segment seal"))
	}
	if err := r.verifier.VerifySeal(seal); err != nil {
		return nil, r.retireLocked(err)
	}

	r.prevSealDigest = SealContinuationDigest(seal)
	r.hasSealed = true
	r.sealedUpTo = frame.StreamSeq
	r.segment++
	r.segmentSeq = 0
	r.verifier = nil
	r.provisionalCount = 0

	return &RecvResult{
		Kind:             FrameKindSeal,
		Sealed:           true,
		StreamSeq:        frame.StreamSeq,
		Epoch:            r.epoch,
		Revision:         r.revision,
		StateTag:         r.pool.Tag(),
		ProvisionalCount: 0,
		SealedSeq:        r.sealedUpTo,
		HasSealed:        true,
	}, nil
}
