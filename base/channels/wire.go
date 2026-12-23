package channels

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/WillBeebe/cogitamus/base/codec"
	"github.com/WillBeebe/nexum/v3/nex"
)

var (
	// ErrUnsealedEpoch is returned when attempting a clean epoch rotation on a
	// receiver that still has unsealed provisional packets from a non-retired epoch.
	ErrUnsealedEpoch = errors.New("channels: active epoch has unsealed provisional packets")

	// ErrEpochNotReady is returned when attempting to send or rotate on a
	// retired or already-rotated WireSession.
	ErrEpochNotReady = errors.New("channels: wire session epoch already retired")

	// ErrUnavailableMetadata is returned at bind time when a profile demands
	// sender-local metadata that the negotiated wire transport does not carry.
	ErrUnavailableMetadata = errors.New("channels: profile requires metadata unavailable on negotiated wire transport")

	// ErrMissingParentPTS is returned when cross-stream pairing is requested on
	// delivered frames lacking explicit FlagHasParentPTS (never infer from PTS).
	ErrMissingParentPTS = errors.New("channels: missing explicit FlagHasParentPTS on delivered frame")
)

// MetadataRequirements declares remote-receiver metadata expectations validated
// strictly at bind time (StartWireSession / NewWireReceiverWithMetadata). Any
// profile requiring metadata unavailable on the negotiated wire protocol is
// rejected immediately rather than guessing from PTS, contiguous SourceSeq, or
// truncating 64-bit application revisions into 32-bit Header.Revision.
type MetadataRequirements struct {
	RequireRemoteLedgerSeq      bool // unavailable: transport Header.SourceSeq counts committed windows, not skipped sender LedgerSeq
	RequireCaptureIdentity      bool // unavailable: wire headers carry no capture/InputHandle identity; never infer from PTS
	RequireAppRevisionInHeader  bool // unavailable: 64-bit application revision must not truncate into 32-bit Header.Revision
	RequireDialogueFragmentMeta bool // unavailable on raw Dialogue carrier frames (no serialized MessageID/FragmentIndex)
	RequireParentPTS            bool // requires ProtocolVersion >= EnvelopeVersion2 (FlagHasParentPTS)
}

// ValidateMetadataRequirements enforces req against agreed at bind time.
func ValidateMetadataRequirements(agreed codec.AgreedSession, req MetadataRequirements) error {
	if req.RequireRemoteLedgerSeq {
		return fmt.Errorf("%w: sender LedgerSeq unavailable (wire SourceSeq counts committed domain windows only)", ErrUnavailableMetadata)
	}
	if req.RequireCaptureIdentity {
		return fmt.Errorf("%w: capture identity unavailable on wire envelopes (never infer missing capture identity from PTS)", ErrUnavailableMetadata)
	}
	if req.RequireAppRevisionInHeader {
		return fmt.Errorf("%w: 64-bit application revision cannot fit in 32-bit transport Header.Revision", ErrUnavailableMetadata)
	}
	if req.RequireDialogueFragmentMeta {
		return fmt.Errorf("%w: application dialogue MessageID/fragment metadata unavailable on raw Dialogue frames", ErrUnavailableMetadata)
	}
	if req.RequireParentPTS && agreed.Params.ProtocolVersion < codec.EnvelopeVersion2 {
		return fmt.Errorf("%w: RequireParentPTS requires EnvelopeVersion >= %d (got %d)", ErrUnavailableMetadata, codec.EnvelopeVersion2, agreed.Params.ProtocolVersion)
	}
	return nil
}

// PairWireResultsByParentPTS checks explicit FlagHasParentPTS alignment between
// two remotely received wire frames (for example Video/Motion or Audio/Noise).
// Frames lacking FlagHasParentPTS are rejected with ErrMissingParentPTS and are
// never paired by raw PTS alone.
func PairWireResultsByParentPTS(a, b codec.RecvResult) (time.Duration, error) {
	if !a.HasParentPTS || !b.HasParentPTS {
		return 0, fmt.Errorf("%w: video/media pair requires explicit HasParentPTS on both frames", ErrMissingParentPTS)
	}
	if a.ParentPTS != b.ParentPTS {
		return 0, fmt.Errorf("%w: parent PTS mismatch %d != %d", ErrUnavailableMetadata, a.ParentPTS, b.ParentPTS)
	}
	return time.Duration(a.ParentPTS), nil
}

// HandshakeParamsFor derives production codec.HandshakeParams directly from a
// locked Config, resolved effective Features, and starting epoch. This keeps
// base/channels inputs.json and base/codec negotiation pins strictly aligned.
func HandshakeParamsFor(cfg Config, effective Features, epoch uint64) codec.HandshakeParams {
	p := codec.DefaultHandshakeParams()
	if cfg.Transport.EnvelopeVersion > 0 {
		p.ProtocolVersion = uint8(cfg.Transport.EnvelopeVersion)
	} else {
		p.ProtocolVersion = codec.EnvelopeVersion2
	}
	for i := range Count {
		p.DomainMap[i] = cfg.Sources[i].Name
	}
	p.WordProfile = cfg.Word.Profile
	p.Profile = uint8(WireProfileFor(effective))
	p.PoolSlots = cfg.Vocabulary.Slots
	p.PoolWays = codec.PoolWays
	p.RepeatGateSize = cfg.Vocabulary.Fingerprints
	p.RepeatGateDivisor = cfg.Vocabulary.Explore
	if len(cfg.Vocabulary.Lengths) == len(p.PhraseWidths) {
		copy(p.PhraseWidths[:], cfg.Vocabulary.Lengths)
	}
	p.StartingEpoch = epoch
	p.SealInterval = cfg.Transport.Rotate
	p.MaxPayloadBytes = cfg.Transport.MaxPayload
	p.MaxBlockBytes = cfg.Transport.MaxBlock
	p.MaxWindowIDs = cfg.Transport.MaxIDs
	return p
}

// TextTokenizer identifies a text Codec (name + SHA-256 Pin) at the
// base/channels composition boundary without importing base/channels/text.
type TextTokenizer interface {
	Name() string
	Pin() string
}

// HandshakeParamsWithTextTokenizer derives codec.HandshakeParams from cfg,
// effective features, and epoch with an explicit TextTokenizer binding
// (separating carrier identity, text Codec.Pin(), and Base lesson).
func HandshakeParamsWithTextTokenizer(cfg Config, effective Features, epoch uint64, tok TextTokenizer) (codec.HandshakeParams, error) {
	if tok == nil {
		return codec.HandshakeParams{}, codec.ErrTextTokenizerRequired
	}
	p := HandshakeParamsFor(cfg, effective, epoch)
	return p.WithTextCodec(tok.Name(), tok.Pin())
}

// WireEmit carries sender-local emission telemetry alongside one exact signed
// Nexum v3 frame emitted by WireSession's single ordered writer. Note that
// LedgerSeq, Meta (CueID, 64-bit Revision, MessageID), and InputHandle capture
// identity remain sender-local unless encoded into an application payload:
// wire headers carry only contiguous per-domain WireSourceSeq (Header.SourceSeq),
// 32-bit epoch Revision, ephemeral transport FragGroup, and HasParentPTS/ParentPTS.
type WireEmit struct {
	Kind          uint8 // codec.FrameKindPacket or codec.FrameKindSeal
	Epoch         uint64
	Domain        Domain
	LedgerSeq     uint64
	WireSourceSeq uint64
	StreamSeq     uint64
	PTS           time.Duration
	HasParentPTS  bool
	ParentPTS     time.Duration
	Revision      uint32
	Meta          RevisionMeta
	Header        *codec.Header // populated for codec.FrameKindPacket frames
	UsedPhrases   bool
	Provisional   int
	StateTag      uint32
}

// WireSink receives exact signed Nexum v3 wire frames (packets and segment
// seals) in strict stream order from the single writer per direction.
// Returning a non-nil error retires and aborts the epoch.
type WireSink func(ctx context.Context, rawFrame []byte, emit WireEmit) error

// WireDisposition records a locally failed or expired observation (Result.Err != nil)
// skipped at commit without mutating codec pool or transport state.
type WireDisposition struct {
	Key          EntryKey
	PTS          time.Duration
	HasParentPTS bool
	ParentPTS    time.Duration
	Meta         RevisionMeta
	Err          error
}

// WireOptions configures one production WireSession binding a Session (Agent A)
// with a negotiated single-writer codec.Sender (Agent B).
type WireOptions struct {
	Session              SessionOptions
	Author               nex.Identity
	Agreed               codec.AgreedSession
	TextTokenizer        TextTokenizer
	MetadataRequirements MetadataRequirements
	Queue                codec.DurableQueue
	QueueFactory         func(epoch uint64) (codec.DurableQueue, error)
	Budget               int
	OnWire               WireSink
	OnDisposition        func(ctx context.Context, disp WireDisposition) error
}

// WireMetrics reports counts-only session and wire transport telemetry.
// No raw traffic, payloads, recordings, weights, or temporary IDs are exposed.
type WireMetrics struct {
	Epoch               uint64
	Profile             uint8
	WindowsSent         uint64
	DirectWindows       uint64
	PhraseWindows       uint64
	PacketsSent         uint64
	SealsSent           uint64
	SignedBytes         uint64
	SkippedObservations uint64
	PoolMemoryBytes     int64
	ProvisionalPackets  int
	Session             SessionMetrics
}

// EpochRotation captures the outcome of a clean epoch-boundary transition:
// drained old session (Ledger.Len()==0), optional final seal, renegotiated
// AgreedSession, and fresh empty WireSession for Epoch+1.
type EpochRotation struct {
	OldEpoch   uint64
	NewEpoch   uint64
	OldProfile uint8
	NewProfile uint8
	FinalSeal  []byte
	Agreed     codec.AgreedSession
	Next       *WireSession
}

// WireSession binds one production Session (independent async scheduling or
// Async=false serial fallback, host-owned Ledger, clocks, and backpressure) to
// one single-writer-per-direction codec.Sender over authenticated v2 envelopes.
type WireSession struct {
	opts    WireOptions
	agreed  codec.AgreedSession
	sender  *codec.Sender
	session *Session

	writeMu sync.Mutex
	sealed  bool

	windowsSent         atomic.Uint64
	directWindows       atomic.Uint64
	phraseWindows       atomic.Uint64
	packetsSent         atomic.Uint64
	sealsSent           atomic.Uint64
	signedBytes         atomic.Uint64
	skippedObservations atomic.Uint64
}

// StartWireSession validates alignment between SessionOptions, Production(), and
// the negotiated codec.AgreedSession, instantiates an isolated single-writer
// codec.Sender, and starts the bound Session.
func StartWireSession(parent context.Context, analyzers [Count]Analyze, opts WireOptions) (*WireSession, error) {
	if err := opts.Agreed.Params.Validate(); err != nil {
		return nil, err
	}
	if opts.TextTokenizer != nil {
		if err := opts.Agreed.VerifyTextCodec(opts.TextTokenizer.Name(), opts.TextTokenizer.Pin()); err != nil {
			return nil, err
		}
	} else if opts.Agreed.Params.AgreementVersion != codec.AgreementVersionLegacy {
		return nil, fmt.Errorf("%w: agreed session binds text codec %q; WireOptions.TextTokenizer is required", codec.ErrTextTokenizerRequired, opts.Agreed.Params.TextCodecName)
	}
	if err := ValidateMetadataRequirements(opts.Agreed, opts.MetadataRequirements); err != nil {
		return nil, err
	}
	cfg := Production()
	for i := range Count {
		if opts.Agreed.Params.DomainMap[i] != cfg.Sources[i].Name {
			return nil, fmt.Errorf("%w: domain %d %q != %q", codec.ErrHandshakeMismatch, i, opts.Agreed.Params.DomainMap[i], cfg.Sources[i].Name)
		}
	}
	if opts.Session.Epoch != opts.Agreed.Params.StartingEpoch {
		return nil, fmt.Errorf("%w: session epoch %d != agreed epoch %d", codec.ErrEpochMismatch, opts.Session.Epoch, opts.Agreed.Params.StartingEpoch)
	}
	effective := cfg.Target.Disable(opts.Session.Disable)
	wantProfile := uint8(WireProfileFor(effective))
	if wantProfile != opts.Agreed.Params.Profile {
		return nil, fmt.Errorf("%w: effective profile %d != agreed profile %d", codec.ErrProfileMismatch, wantProfile, opts.Agreed.Params.Profile)
	}
	if opts.Agreed.Params.ProtocolVersion < uint8(cfg.Transport.MinEnvelope) ||
		opts.Agreed.Params.ProtocolVersion > uint8(cfg.Transport.EnvelopeVersion) {
		return nil, fmt.Errorf("%w: protocol version %d outside [%d,%d]", codec.ErrHandshakeMismatch, opts.Agreed.Params.ProtocolVersion, cfg.Transport.MinEnvelope, cfg.Transport.EnvelopeVersion)
	}
	if opts.Budget != 0 && (opts.Budget < codec.HeaderSizeV2+24 || opts.Budget > opts.Agreed.Params.MaxPayloadBytes) {
		return nil, codec.ErrBudgetTooSmall
	}

	queue := opts.Queue
	if queue == nil {
		var err error
		queue, err = codec.NewRetransmitBufferWithCap(opts.Agreed.Params.StartingEpoch, "", cfg.Transport.RetransmitWindow)
		if err != nil {
			return nil, err
		}
	}

	sender, err := codec.NewSender(opts.Author, opts.Agreed, queue)
	if err != nil {
		return nil, err
	}

	ws := &WireSession{
		opts:   opts,
		agreed: opts.Agreed,
		sender: sender,
	}

	sess, err := StartSession(parent, analyzers, ws.commit, opts.Session)
	if err != nil {
		sender.RetireEpoch()
		return nil, err
	}
	ws.session = sess
	return ws, nil
}

// StartTextWireSession enforces an explicit non-nil TextTokenizer binding
// against opts.Agreed before opening a typed text WireSession.
func StartTextWireSession(parent context.Context, tok TextTokenizer, analyzers [Count]Analyze, opts WireOptions) (*WireSession, error) {
	if tok == nil {
		return nil, codec.ErrTextTokenizerRequired
	}
	if opts.TextTokenizer != nil && (opts.TextTokenizer.Name() != tok.Name() || opts.TextTokenizer.Pin() != tok.Pin()) {
		return nil, fmt.Errorf("%w: WireOptions.TextTokenizer %q (%s) != %q (%s)", codec.ErrTextTokenizerMismatch, opts.TextTokenizer.Name(), opts.TextTokenizer.Pin(), tok.Name(), tok.Pin())
	}
	opts.TextTokenizer = tok
	return StartWireSession(parent, analyzers, opts)
}

// Session returns the underlying runtime Session.
func (w *WireSession) Session() *Session { return w.session }

// Sender returns the underlying single-writer codec.Sender.
func (w *WireSession) Sender() *codec.Sender { return w.sender }

// Agreed returns the immutable negotiated codec.AgreedSession for this epoch.
func (w *WireSession) Agreed() codec.AgreedSession { return w.agreed }

// Epoch returns the active epoch number.
func (w *WireSession) Epoch() uint64 { return w.session.Epoch() }

// Ledger returns the host-owned Ledger bound to this WireSession.
func (w *WireSession) Ledger() *Ledger { return w.session.Ledger() }

// EffectiveSettings returns active and pending deny-only feature overrides.
func (w *WireSession) EffectiveSettings() EffectiveSettings { return w.session.EffectiveSettings() }

// Disable applies a deny-only feature override mask. Restore and Enhance apply
// live without disturbing the wire epoch; wire switches (Packing, Living,
// Shared, Redistribute) and Async defer to RotateEpoch / session handoff.
func (w *WireSession) Disable(off Features) ToggleResult { return w.session.Disable(off) }

// SetAudioRestoration toggles audio restoration live at the next safe block.
func (w *WireSession) SetAudioRestoration(enabled bool) bool {
	return w.session.SetAudioRestoration(enabled)
}

// SetVideoEnhancement toggles video enhancement live at the next safe frame.
func (w *WireSession) SetVideoEnhancement(enabled bool) bool {
	return w.session.SetVideoEnhancement(enabled)
}

// Submit submits a Submission through the bound Session.
func (w *WireSession) Submit(sub Submission) error { return w.session.Submit(sub) }

// SubmitFrame submits a bare Frame through the bound Session.
func (w *WireSession) SubmitFrame(f Frame) error { return w.session.SubmitFrame(f) }

// SubmitContext submits a Submission with caller context.
func (w *WireSession) SubmitContext(ctx context.Context, sub Submission) error {
	return w.session.SubmitContext(ctx, sub)
}

// NextSeq returns the next sequence number for domain d (retaining blocked seq
// on reliable backpressure).
func (w *WireSession) NextSeq(d Domain) uint64 { return w.session.NextSeq(d) }

// Close stops intake and drains accepted frames.
func (w *WireSession) Close() { w.session.Close() }

// Wait waits for Session drain or abort and returns the terminal error.
func (w *WireSession) Wait() error { return w.session.Wait() }

// Retransmit returns exact pre-signed wire packet bytes for streamSeq >= fromStreamSeq
// from the sender's DurableQueue without mutating pool state. Retransmit is
// packet-only and intentionally omits segment seal frames; use ReplayWire or
// ReplayFromCheckpoint for full recovery across seals.
func (w *WireSession) Retransmit(fromStreamSeq uint64) ([][]byte, error) {
	return w.sender.Retransmit(fromStreamSeq)
}

// ReplayWire replays exact stored wire frames (packets and seals in emission order)
// starting from cursor without mutating session or pool state.
func (w *WireSession) ReplayWire(cursor codec.WireCursor, limit int) (codec.WireReplayBatch, error) {
	return w.sender.ReplayWire(cursor, limit)
}

// ReplayFromCheckpoint replays exact stored wire frames (packets and seals in
// emission order) needed by receiver checkpoint cp without mutating session or
// pool state.
func (w *WireSession) ReplayFromCheckpoint(cp codec.WireCheckpoint, limit int) (codec.WireReplayBatch, error) {
	return w.sender.ReplayFromCheckpoint(cp, limit)
}

// FlushSeal seals any unsealed provisional packets in the active segment and
// emits the cryptographic seal frame through OnWire (if configured).
func (w *WireSession) FlushSeal(ctx context.Context) ([]byte, error) {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	return w.flushSealLocked(ctx)
}

func (w *WireSession) flushSealLocked(ctx context.Context) ([]byte, error) {
	if w.sender.Retired() {
		return nil, codec.ErrEpochRetired
	}
	if w.sender.ProvisionalCount() == 0 {
		return nil, nil
	}
	rawSeal, err := w.sender.FlushSeal()
	if err != nil {
		w.sender.RetireEpoch()
		return nil, err
	}
	w.sealsSent.Add(1)
	w.signedBytes.Add(uint64(len(rawSeal)))

	if w.opts.OnWire != nil {
		sealedSeq, _ := w.sender.SealedSeq()
		emit := WireEmit{
			Kind:        codec.FrameKindSeal,
			Epoch:       w.sender.Epoch(),
			StreamSeq:   sealedSeq,
			Provisional: 0,
			StateTag:    w.sender.Pool().Tag(),
		}
		if ctx == nil {
			ctx = context.Background()
		}
		if err := w.opts.OnWire(ctx, slices.Clone(rawSeal), emit); err != nil {
			w.sender.RetireEpoch()
			return nil, err
		}
	}
	return rawSeal, nil
}

// CloseAndSeal drains the Session (guaranteeing Ledger.Len()==0), emits a final
// segment seal if any provisional packets remain, and retires the epoch.
func (w *WireSession) CloseAndSeal(ctx context.Context) ([]byte, error) {
	w.session.Close()
	if err := w.session.Wait(); err != nil {
		w.writeMu.Lock()
		w.sender.RetireEpoch()
		w.sealed = true
		w.writeMu.Unlock()
		return nil, err
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	if w.sealed {
		return nil, ErrEpochNotReady
	}
	seal, err := w.flushSealLocked(ctx)
	w.sender.RetireEpoch()
	w.sealed = true
	if err != nil {
		return nil, err
	}
	return seal, nil
}

// NextHandshakeParams builds the local codec.HandshakeParams for the next
// negotiated epoch (Epoch+1) with any pending wire feature switches applied,
// while preserving tokenizer/lesson pins and transport parameters from the
// current AgreedSession.
func (w *WireSession) NextHandshakeParams() codec.HandshakeParams {
	nextOpts := w.session.NextEpochOptions()
	nextEff := Production().Target.Disable(nextOpts.Disable)
	params := w.agreed.Params
	params.LessonTokens = slices.Clone(w.agreed.Params.LessonTokens)
	params.Profile = uint8(WireProfileFor(nextEff))
	params.StartingEpoch = nextOpts.Epoch
	return params
}

// RotateEpoch enforces the epoch-boundary protocol for wire feature switches
// and session handoffs:
//  1. Drains the current Session (guaranteeing Ledger.Len() == 0).
//  2. Seals any remaining provisional packets in the old epoch and retires it.
//  3. Negotiates the new epoch (Epoch+1) and profile against remoteParams.
//  4. Starts a fresh, empty WireSession (empty living Pool, clean queues, and
//     serial fallback if Async was disabled).
func (w *WireSession) RotateEpoch(parent context.Context, remoteParams codec.HandshakeParams, analyzers [Count]Analyze) (*EpochRotation, error) {
	oldEpoch := w.Epoch()
	oldProfile := w.agreed.Params.Profile

	finalSeal, err := w.CloseAndSeal(parent)
	if err != nil {
		return nil, err
	}

	nextSessOpts := w.session.NextEpochOptions()
	localParams := w.NextHandshakeParams()
	agreed, err := codec.Negotiate(localParams, remoteParams)
	if err != nil {
		return nil, err
	}

	var nextQueue codec.DurableQueue
	if w.opts.QueueFactory != nil {
		nextQueue, err = w.opts.QueueFactory(nextSessOpts.Epoch)
		if err != nil {
			return nil, err
		}
	}

	nextWireOpts := w.opts
	nextWireOpts.Session = nextSessOpts
	nextWireOpts.Agreed = agreed
	nextWireOpts.Queue = nextQueue

	next, err := StartWireSession(parent, analyzers, nextWireOpts)
	if err != nil {
		return nil, err
	}
	return &EpochRotation{
		OldEpoch:   oldEpoch,
		NewEpoch:   next.Epoch(),
		OldProfile: oldProfile,
		NewProfile: agreed.Params.Profile,
		FinalSeal:  finalSeal,
		Agreed:     agreed,
		Next:       next,
	}, nil
}

// Metrics returns counts-only session and wire transport telemetry.
func (w *WireSession) Metrics() WireMetrics {
	return WireMetrics{
		Epoch:               w.Epoch(),
		Profile:             w.agreed.Params.Profile,
		WindowsSent:         w.windowsSent.Load(),
		DirectWindows:       w.directWindows.Load(),
		PhraseWindows:       w.phraseWindows.Load(),
		PacketsSent:         w.packetsSent.Load(),
		SealsSent:           w.sealsSent.Load(),
		SignedBytes:         w.signedBytes.Load(),
		SkippedObservations: w.skippedObservations.Load(),
		PoolMemoryBytes:     w.sender.Pool().MemoryBytes(),
		ProvisionalPackets:  w.sender.ProvisionalCount(),
		Session:             w.session.Metrics(),
	}
}

// commit is the single ordered writer callback bound to Session.
func (w *WireSession) commit(ctx context.Context, r Result) error {
	w.writeMu.Lock()
	defer w.writeMu.Unlock()

	entry, hasEntry := EntryFromContext(ctx)

	// Local analysis failure or expiry arrives with r.Err != nil and no IDs:
	// record disposition and skip without mutating codec or transport state.
	if r.Err != nil {
		w.skippedObservations.Add(1)
		if w.opts.OnDisposition != nil {
			disp := WireDisposition{
				Key: EntryKey{
					Epoch:  w.sender.Epoch(),
					Domain: r.Domain,
					Seq:    r.Seq,
				},
				PTS: r.PTS,
				Err: r.Err,
			}
			if hasEntry {
				disp.Key = entry.Key
				disp.PTS = entry.PTS
				disp.HasParentPTS = entry.HasParentPTS
				disp.ParentPTS = entry.ParentPTS
				disp.Meta = entry.Meta
			}
			if err := w.opts.OnDisposition(ctx, disp); err != nil {
				w.sender.RetireEpoch()
				return err
			}
		}
		return nil
	}

	if hasEntry && entry.Key.Epoch != w.sender.Epoch() {
		w.sender.RetireEpoch()
		return fmt.Errorf("%w: ledger entry epoch %d != sender epoch %d", codec.ErrEpochMismatch, entry.Key.Epoch, w.sender.Epoch())
	}

	pts := r.PTS
	var hasParent bool
	var parentPTS time.Duration
	var meta RevisionMeta
	ledgerSeq := r.Seq
	if hasEntry {
		pts = entry.PTS
		hasParent = entry.HasParentPTS
		parentPTS = entry.ParentPTS
		meta = entry.Meta
		ledgerSeq = entry.Key.Seq
	}

	req := codec.SendRequest{
		Domain:       uint8(r.Domain),
		IDs:          r.IDs,
		PTS:          int64(pts),
		ParentPTS:    int64(parentPTS),
		HasParentPTS: hasParent,
		Budget:       w.opts.Budget,
	}

	// SendWindow frames, signs, and durably enqueues BEFORE committing local Pool.
	res, err := w.sender.SendWindow(req)
	if err != nil {
		w.sender.RetireEpoch()
		return err
	}

	w.windowsSent.Add(1)
	if res.UsedPhrases {
		w.phraseWindows.Add(1)
	} else {
		w.directWindows.Add(1)
	}
	w.packetsSent.Add(uint64(res.Packets))
	w.sealsSent.Add(uint64(res.Seals))
	for _, raw := range res.WireFrames {
		w.signedBytes.Add(uint64(len(raw)))
	}

	if w.opts.OnWire != nil {
		for _, raw := range res.WireFrames {
			wf, err := codec.UnmarshalWireFrame(raw)
			if err != nil {
				w.sender.RetireEpoch()
				return err
			}
			emit := WireEmit{
				Kind:         wf.Kind,
				Epoch:        wf.Epoch,
				Domain:       r.Domain,
				LedgerSeq:    ledgerSeq,
				StreamSeq:    wf.StreamSeq,
				PTS:          pts,
				HasParentPTS: hasParent,
				ParentPTS:    parentPTS,
				Meta:         meta,
				UsedPhrases:  res.UsedPhrases,
				Provisional:  res.ProvisionalCount,
				StateTag:     res.StateTag,
			}
			if wf.Kind == codec.FrameKindPacket && wf.Packet != nil {
				env, err := codec.UnpackEnvelope(wf.Packet.PayloadBytes)
				if err != nil {
					w.sender.RetireEpoch()
					return err
				}
				hdrCopy := env.Header
				emit.Header = &hdrCopy
				emit.WireSourceSeq = env.Header.SourceSeq
				emit.Revision = env.Header.Revision
			}
			if err := w.opts.OnWire(ctx, slices.Clone(raw), emit); err != nil {
				w.sender.RetireEpoch()
				return err
			}
		}
	}
	return nil
}

// WireReceiver wraps an isolated codec.Receiver and enforces clean epoch
// boundary seal + renegotiation semantics when switching profiles or recovering
// from a retired/damaged epoch.
type WireReceiver struct {
	mu            sync.Mutex
	authorPub     nex.Public
	agreed        codec.AgreedSession
	textTokenizer TextTokenizer
	metaReq       MetadataRequirements
	recv          *codec.Receiver
}

// NewWireReceiver constructs an isolated WireReceiver trusting authorPub for
// legacy/raw-word agreements. Typed text sessions must use NewTextWireReceiver.
func NewWireReceiver(authorPub nex.Public, agreed codec.AgreedSession) (*WireReceiver, error) {
	return NewWireReceiverWithMetadata(authorPub, agreed, nil, MetadataRequirements{})
}

// NewTextWireReceiver constructs an isolated WireReceiver after verifying that
// agreed explicitly binds tok (name + Codec.Pin()).
func NewTextWireReceiver(authorPub nex.Public, agreed codec.AgreedSession, tok TextTokenizer) (*WireReceiver, error) {
	if tok == nil {
		return nil, codec.ErrTextTokenizerRequired
	}
	return NewWireReceiverWithMetadata(authorPub, agreed, tok, MetadataRequirements{})
}

// NewWireReceiverWithMetadata binds a WireReceiver while validating agreed
// against both optional tok and explicit MetadataRequirements at bind time.
func NewWireReceiverWithMetadata(authorPub nex.Public, agreed codec.AgreedSession, tok TextTokenizer, req MetadataRequirements) (*WireReceiver, error) {
	if err := agreed.Params.Validate(); err != nil {
		return nil, err
	}
	if tok != nil {
		if err := agreed.VerifyTextCodec(tok.Name(), tok.Pin()); err != nil {
			return nil, err
		}
	} else if agreed.Params.AgreementVersion != codec.AgreementVersionLegacy {
		return nil, fmt.Errorf("%w: agreed session binds text codec %q; use NewTextWireReceiver", codec.ErrTextTokenizerRequired, agreed.Params.TextCodecName)
	}
	if err := ValidateMetadataRequirements(agreed, req); err != nil {
		return nil, err
	}
	r, err := codec.NewReceiver(authorPub, agreed)
	if err != nil {
		return nil, err
	}
	return &WireReceiver{
		authorPub:     authorPub,
		agreed:        agreed,
		textTokenizer: tok,
		metaReq:       req,
		recv:          r,
	}, nil
}

// Receive verifies and delivers one signed Nexum v3 wire frame (packet or seal).
func (wr *WireReceiver) Receive(raw []byte) (*codec.RecvResult, error) {
	wr.mu.Lock()
	defer wr.mu.Unlock()
	return wr.recv.Receive(raw)
}

// Receiver returns the active underlying codec.Receiver.
func (wr *WireReceiver) Receiver() *codec.Receiver {
	wr.mu.Lock()
	defer wr.mu.Unlock()
	return wr.recv
}

// Agreed returns the active negotiated AgreedSession.
func (wr *WireReceiver) Agreed() codec.AgreedSession {
	wr.mu.Lock()
	defer wr.mu.Unlock()
	return wr.agreed
}

// Epoch returns the active receiver epoch.
func (wr *WireReceiver) Epoch() uint64 {
	wr.mu.Lock()
	r := wr.recv
	wr.mu.Unlock()
	return r.Epoch()
}

// Retired reports whether the active epoch was retired after transcript damage.
func (wr *WireReceiver) Retired() bool {
	wr.mu.Lock()
	r := wr.recv
	wr.mu.Unlock()
	return r.Retired()
}

// Checkpoint returns the active receiver's current verified progress for
// full-recovery wire replay.
func (wr *WireReceiver) Checkpoint() codec.WireCheckpoint {
	wr.mu.Lock()
	r := wr.recv
	wr.mu.Unlock()
	return r.Checkpoint()
}

// RotateEpoch transitions the receiver to a renegotiated strictly higher epoch
// and potentially different wire profile, rebuilding from clean empty state.
// If the current epoch is healthy (not retired) and still has unsealed
// provisional packets, RotateEpoch returns ErrUnsealedEpoch so the final seal
// must be verified first.
func (wr *WireReceiver) RotateEpoch(agreed codec.AgreedSession) error {
	if err := agreed.Params.Validate(); err != nil {
		return err
	}
	wr.mu.Lock()
	defer wr.mu.Unlock()
	if wr.textTokenizer != nil {
		if err := agreed.VerifyTextCodec(wr.textTokenizer.Name(), wr.textTokenizer.Pin()); err != nil {
			return err
		}
	} else if agreed.Params.AgreementVersion != codec.AgreementVersionLegacy {
		return fmt.Errorf("%w: agreed session binds text codec %q", codec.ErrTextTokenizerRequired, agreed.Params.TextCodecName)
	}
	if err := ValidateMetadataRequirements(agreed, wr.metaReq); err != nil {
		return err
	}

	curEpoch := wr.recv.Epoch()
	if agreed.Params.StartingEpoch <= curEpoch {
		return fmt.Errorf("%w: next epoch %d must exceed current epoch %d", codec.ErrEpochMismatch, agreed.Params.StartingEpoch, curEpoch)
	}
	if !wr.recv.Retired() && wr.recv.ProvisionalCount() > 0 {
		return fmt.Errorf("%w: epoch %d still has %d provisional packet(s)", ErrUnsealedEpoch, curEpoch, wr.recv.ProvisionalCount())
	}

	fresh, err := codec.NewReceiver(wr.authorPub, agreed)
	if err != nil {
		return err
	}
	wr.agreed = agreed
	wr.recv = fresh
	return nil
}
