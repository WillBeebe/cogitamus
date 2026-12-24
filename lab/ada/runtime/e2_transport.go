package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

const (
	// NexumAudioPacketSchemaV1 is the versioned schema tag for NexumAudioPacketV1 fixtures.
	NexumAudioPacketSchemaV1 = "nexum-audio-packet/v1"

	// DefaultChunkPCMBytes is the default binary PCM16 chunk payload size (3,200 B = 100 ms @ 16 kHz).
	DefaultChunkPCMBytes = 3200

	// nexumPacketHeaderBytes models compact fixed framing + digest metadata per packet on the wire.
	nexumPacketHeaderBytes = 88

	// E2MinStableByteReductionPct is the E2 gate minimum reduction in median transmitted
	// bytes on stable previews (>= 30%).
	E2MinStableByteReductionPct = 30.0

	// E2MaxP95LatencyRegressionMS is the E2 gate ceiling for p95 latency regression (<= 25 ms).
	E2MaxP95LatencyRegressionMS = 25.0

	// E2ShortClipCount and E2LongClipCount define the canonical 20 short + 20 long corpus.
	E2ShortClipCount = 20
	E2LongClipCount  = 20
)

// TransportMode identifies an E2 audio upload protocol arm.
type TransportMode string

const (
	// ModeFullWAV uploads a full canonical 16 kHz PCM16 WAV on preview and again on final.
	// It serves as both control arm and the explicit single-shot fallback.
	ModeFullWAV TransportMode = "full_wav"

	// ModeSequencedChunks uploads binary PCM16 chunks with sequence numbers and selective
	// ACK/retransmit recovery without prefix deduplication across preview and final.
	ModeSequencedChunks TransportMode = "sequenced_chunks"

	// ModeVerifiedPrefixTail uploads sequenced preview chunks, retains exact Blackman-windowed
	// sinc join state, sends only verified prefix digest + corrected tail on final, and falls
	// back to requesting the full final WAV exactly once on any mismatch.
	ModeVerifiedPrefixTail TransportMode = "verified_prefix_tail"
)

// NexumAudioPacketV1 is the versioned packet fixture for Nexum audio transport,
// byte ledgers, and loss/reorder/duplicate/truncation recovery tests.
type NexumAudioPacketV1 struct {
	SchemaVersion      string `json:"schema_version"`
	SessionID          string `json:"session_id"`
	TurnID             string `json:"turn_id"`
	Revision           int    `json:"revision"`
	Seq                uint32 `json:"seq"`
	IsPreview          bool   `json:"is_preview"`
	IsTail             bool   `json:"is_tail"`
	IsFullWAVFallback  bool   `json:"is_full_wav_fallback,omitempty"`
	SrcSampleRate      int    `json:"src_sample_rate"`
	SafePrefixSamples  int    `json:"safe_prefix_samples,omitempty"`
	TotalOutSamples    int    `json:"total_out_samples,omitempty"`
	PrefixSHA256       string `json:"prefix_sha256,omitempty"`
	FinalWAVSHA256     string `json:"final_wav_sha256,omitempty"`
	ChunkSHA256        string `json:"chunk_sha256,omitempty"`
	ExpectedPayloadLen int    `json:"expected_payload_len"`
	Payload            []byte `json:"payload,omitempty"`
}

// Validate checks schema version, required identifiers, and payload length/digest integrity.
func (p NexumAudioPacketV1) Validate() error {
	if p.SchemaVersion != NexumAudioPacketSchemaV1 {
		return fmt.Errorf("packet schema mismatch: got %q want %q", p.SchemaVersion, NexumAudioPacketSchemaV1)
	}
	if p.SessionID == "" || p.TurnID == "" {
		return errors.New("packet missing session_id or turn_id")
	}
	if p.Revision < 0 {
		return fmt.Errorf("packet negative revision %d", p.Revision)
	}
	if p.SrcSampleRate <= 0 {
		return fmt.Errorf("packet invalid src_sample_rate %d", p.SrcSampleRate)
	}
	if p.ExpectedPayloadLen < 0 || len(p.Payload) != p.ExpectedPayloadLen {
		return fmt.Errorf("packet seq=%d truncated or malformed payload: got %d bytes want %d", p.Seq, len(p.Payload), p.ExpectedPayloadLen)
	}
	if p.ChunkSHA256 != "" {
		sum := sha256Hex(p.Payload)
		if sum != p.ChunkSHA256 {
			return fmt.Errorf("packet seq=%d chunk sha256 mismatch", p.Seq)
		}
	}
	return nil
}

// WireBytes returns the deterministic wire size of this packet.
func (p NexumAudioPacketV1) WireBytes() int64 {
	return int64(nexumPacketHeaderBytes + len(p.Payload))
}

// NetworkProfile configures one-way network delay and uplink bandwidth.
type NetworkProfile struct {
	Name         string  `json:"name"`
	OneWayDelayMS float64 `json:"one_way_delay_ms"`
	BandwidthBPS float64 `json:"bandwidth_bps"`
}

// DefaultE2NetworkProfiles returns the two canonical E2 network delay profiles:
// 15 ms LAN/local-hop and 80 ms WAN/relay.
func DefaultE2NetworkProfiles() []NetworkProfile {
	return []NetworkProfile{
		{Name: "lan_15ms", OneWayDelayMS: 15.0, BandwidthBPS: 2_500_000.0},
		{Name: "wan_80ms", OneWayDelayMS: 80.0, BandwidthBPS: 500_000.0},
	}
}

// FaultProfile injects deterministic packet reordering, loss, duplication, truncation,
// or persistent prefix/context mismatch into a transport exchange.
type FaultProfile struct {
	ReorderPackets     bool `json:"reorder_packets"`
	DropSeqIndex       int  `json:"drop_seq_index"`       // >= 0 drops that packet index once (recoverable via retransmit)
	DuplicateSeqIndex  int  `json:"duplicate_seq_index"`  // >= 0 duplicates that packet index
	TruncateSeqIndex   int  `json:"truncate_seq_index"`   // >= 0 truncates that packet index once (detected & retransmitted)
	PersistentMismatch bool `json:"persistent_mismatch"`  // forces reuse rejection -> single full-WAV fallback
	CorruptContext     bool `json:"corrupt_context"`      // marks resampling context invalid -> single full-WAV fallback
}

// NoFaults returns a clean FaultProfile with all fault indexes disabled.
func NoFaults() FaultProfile {
	return FaultProfile{
		DropSeqIndex:      -1,
		DuplicateSeqIndex: -1,
		TruncateSeqIndex:  -1,
	}
}

// TransportMetrics summarizes byte accounting, fault recovery, latency, and
// byte-for-byte verification outcomes for one transfer.
type TransportMetrics struct {
	Mode                 TransportMode `json:"mode"`
	PreviewBytesSent     int64         `json:"preview_bytes_sent"`
	FinalBytesSent       int64         `json:"final_bytes_sent"`
	TotalBytesSent       int64         `json:"total_bytes_sent"`
	RetransmitBytes      int64         `json:"retransmit_bytes"`
	PacketsSent          int           `json:"packets_sent"`
	PacketsRetransmitted int           `json:"packets_retransmitted"`
	PacketsReordered     int           `json:"packets_reordered"`
	PacketsDuplicated    int           `json:"packets_duplicated"`
	PacketsLost          int           `json:"packets_lost"`
	PacketsTruncated     int           `json:"packets_truncated"`
	ReuseApproved        bool          `json:"reuse_approved"`
	FullWAVFallbackCount int           `json:"full_wav_fallback_count"`
	ByteForByteVerified  bool          `json:"byte_for_byte_verified"`
	UndetectedDiff       bool          `json:"undetected_diff"`
	FinalUploadLatencyMS float64       `json:"final_upload_latency_ms"`
	TotalUploadLatencyMS float64       `json:"total_upload_latency_ms"`
}

// AudioTransferRequest carries one paired preview + final audio upload through an AudioTransport.
type AudioTransferRequest struct {
	SessionID      string
	TurnID         string
	Revision       int
	SrcSampleRate  int
	PreviewSamples []float32
	FinalSamples   []float32
	Network        NetworkProfile
	Faults         FaultProfile
}

// AudioTransferResult returns the reconstructed canonical 16 kHz PCM16 WAV,
// packet fixtures, and detailed TransportMetrics.
type AudioTransferResult struct {
	CanonicalFinalWAV []byte
	ReconstructedWAV  []byte
	Packets           []NexumAudioPacketV1
	Metrics           TransportMetrics
}

// AudioTransport is the clean transport interface exported for downstream A3 and E3.
type AudioTransport interface {
	Mode() TransportMode
	SendPreview(sessionID, turnID string, revision int, samples []float32, srcRate int) ([]NexumAudioPacketV1, error)
	SendFinal(sessionID, turnID string, revision int, samples []float32, srcRate int) ([]NexumAudioPacketV1, error)
	ReconstructFinal(packets []NexumAudioPacketV1) (wav []byte, metrics TransportMetrics, err error)
	Transfer(req AudioTransferRequest) (AudioTransferResult, error)
}

// ---------------------------------------------------------------------------
// AudioTransport implementation + FullWAVFallback
// ---------------------------------------------------------------------------

type adaAudioTransport struct {
	mode      TransportMode
	chunkSize int

	lastSessionID string
	lastTurnID    string
	lastCtx       ResampleJoinContext
	lastPreview   []byte
	hasPreview    bool
}

// NewAudioTransport constructs an AudioTransport for the specified mode.
func NewAudioTransport(mode TransportMode) AudioTransport {
	switch mode {
	case ModeFullWAV, ModeSequencedChunks, ModeVerifiedPrefixTail:
	default:
		mode = ModeFullWAV
	}
	return &adaAudioTransport{
		mode:      mode,
		chunkSize: DefaultChunkPCMBytes,
	}
}

// FullWAVFallback returns the explicit tested ModeFullWAV fallback AudioTransport
// preserving full canonical final WAV validation when incremental transport is off.
func FullWAVFallback() AudioTransport {
	return NewAudioTransport(ModeFullWAV)
}

func (t *adaAudioTransport) Mode() TransportMode { return t.mode }

func (t *adaAudioTransport) SendPreview(sessionID, turnID string, revision int, samples []float32, srcRate int) ([]NexumAudioPacketV1, error) {
	if sessionID == "" || turnID == "" {
		return nil, errors.New("sessionID and turnID are required")
	}
	if t.mode == ModeFullWAV {
		wav, err := capture.BuildCanonicalWAV(samples, srcRate)
		if err != nil {
			return nil, err
		}
		pkt := NexumAudioPacketV1{
			SchemaVersion:      NexumAudioPacketSchemaV1,
			SessionID:          sessionID,
			TurnID:             turnID,
			Revision:           revision,
			Seq:                0,
			IsPreview:          true,
			IsTail:             true,
			SrcSampleRate:      srcRate,
			TotalOutSamples:    (len(wav) - capture.WAVHeaderBytes) / 2,
			FinalWAVSHA256:     sha256Hex(wav),
			ChunkSHA256:        sha256Hex(wav),
			ExpectedPayloadLen: len(wav),
			Payload:            wav,
		}
		return []NexumAudioPacketV1{pkt}, nil
	}

	pcm, ctx, err := IncrementalSincPreview(samples, srcRate)
	if err != nil {
		return nil, err
	}
	t.lastSessionID = sessionID
	t.lastTurnID = turnID
	t.lastCtx = ctx
	t.lastPreview = pcm
	t.hasPreview = true

	pkts := chunkPCMToPackets(sessionID, turnID, revision, srcRate, pcm, true, 0, ctx.SafePrefixOutLen, ctx.PreviewOutLen, ctx.SafePrefixSHA256, "")
	return pkts, nil
}

func (t *adaAudioTransport) SendFinal(sessionID, turnID string, revision int, samples []float32, srcRate int) ([]NexumAudioPacketV1, error) {
	if sessionID == "" || turnID == "" {
		return nil, errors.New("sessionID and turnID are required")
	}
	canonicalWAV, err := capture.BuildCanonicalWAV(samples, srcRate)
	if err != nil {
		return nil, err
	}
	return t.sendFinalWithCanonical(sessionID, turnID, revision, samples, srcRate, canonicalWAV)
}

func (t *adaAudioTransport) sendFinalWithCanonical(sessionID, turnID string, revision int, samples []float32, srcRate int, canonicalWAV []byte) ([]NexumAudioPacketV1, error) {
	finalWAVHash := sha256Hex(canonicalWAV)
	totalOutSamples := (len(canonicalWAV) - capture.WAVHeaderBytes) / 2

	if t.mode == ModeFullWAV {
		pkt := NexumAudioPacketV1{
			SchemaVersion:      NexumAudioPacketSchemaV1,
			SessionID:          sessionID,
			TurnID:             turnID,
			Revision:           revision,
			Seq:                0,
			IsPreview:          false,
			IsTail:             true,
			SrcSampleRate:      srcRate,
			TotalOutSamples:    totalOutSamples,
			FinalWAVSHA256:     finalWAVHash,
			ChunkSHA256:        finalWAVHash,
			ExpectedPayloadLen: len(canonicalWAV),
			Payload:            canonicalWAV,
		}
		return []NexumAudioPacketV1{pkt}, nil
	}

	if t.mode == ModeSequencedChunks {
		pcm := canonicalWAV[capture.WAVHeaderBytes:]
		return chunkPCMToPackets(sessionID, turnID, revision, srcRate, pcm, false, 0, 0, totalOutSamples, "", finalWAVHash), nil
	}

	// ModeVerifiedPrefixTail: check if final shares the exact preview prefix.
	prefixMatch := t.hasPreview &&
		t.lastSessionID == sessionID &&
		t.lastTurnID == turnID &&
		t.lastCtx.Valid &&
		t.lastCtx.SrcRate == srcRate &&
		len(samples) >= t.lastCtx.PrefixSrcLen &&
		hashFloat32Slice(samples[:t.lastCtx.PrefixSrcLen]) == t.lastCtx.PrefixSrcHash

	if !prefixMatch {
		// Emit a zero-payload mismatch probe so the receiver evaluates DecideAudioReuse -> false
		// and requests the full final WAV once via ShouldRequestFullWAVOnce.
		probe := NexumAudioPacketV1{
			SchemaVersion:      NexumAudioPacketSchemaV1,
			SessionID:          sessionID,
			TurnID:             turnID,
			Revision:           revision,
			Seq:                0,
			IsPreview:          false,
			IsTail:             true,
			SrcSampleRate:      srcRate,
			SafePrefixSamples:  0,
			TotalOutSamples:    totalOutSamples,
			PrefixSHA256:       "mismatch_" + sha256Hex(canonicalWAV[:min(len(canonicalWAV), 64)])[:16],
			FinalWAVSHA256:     finalWAVHash,
			ChunkSHA256:        sha256Hex(nil),
			ExpectedPayloadLen: 0,
		}
		return []NexumAudioPacketV1{probe}, nil
	}

	// Stable preview (exact length & sample match): send only 1 tiny tail-commit packet!
	if len(samples) == t.lastCtx.PrefixSrcLen {
		commit := NexumAudioPacketV1{
			SchemaVersion:      NexumAudioPacketSchemaV1,
			SessionID:          sessionID,
			TurnID:             turnID,
			Revision:           revision,
			Seq:                0,
			IsPreview:          false,
			IsTail:             true,
			SrcSampleRate:      srcRate,
			SafePrefixSamples:  t.lastCtx.PreviewOutLen,
			TotalOutSamples:    totalOutSamples,
			PrefixSHA256:       t.lastCtx.FullPreviewHash,
			FinalWAVSHA256:     finalWAVHash,
			ChunkSHA256:        sha256Hex(nil),
			ExpectedPayloadLen: 0,
		}
		return []NexumAudioPacketV1{commit}, nil
	}

	// Extended utterance: compute exact boundary-corrected tail PCM16 using carried-over sinc state!
	tailPCM, computedOutLen, err := IncrementalSincTail(t.lastCtx, samples[t.lastCtx.PrefixSrcLen:])
	if err != nil {
		return nil, err
	}
	return chunkPCMToPackets(
		sessionID, turnID, revision, srcRate, tailPCM, false, 0,
		t.lastCtx.SafePrefixOutLen, computedOutLen, t.lastCtx.SafePrefixSHA256, finalWAVHash,
	), nil
}

func chunkPCMToPackets(
	sessionID, turnID string,
	revision, srcRate int,
	pcm []byte,
	isPreview bool,
	startSeq uint32,
	safePrefixSamples, totalOutSamples int,
	prefixSHA, finalWAVSHA string,
) []NexumAudioPacketV1 {
	chunkSize := DefaultChunkPCMBytes
	if len(pcm) == 0 {
		return []NexumAudioPacketV1{{
			SchemaVersion:      NexumAudioPacketSchemaV1,
			SessionID:          sessionID,
			TurnID:             turnID,
			Revision:           revision,
			Seq:                startSeq,
			IsPreview:          isPreview,
			IsTail:             true,
			SrcSampleRate:      srcRate,
			SafePrefixSamples:  safePrefixSamples,
			TotalOutSamples:    totalOutSamples,
			PrefixSHA256:       prefixSHA,
			FinalWAVSHA256:     finalWAVSHA,
			ChunkSHA256:        sha256Hex(nil),
			ExpectedPayloadLen: 0,
		}}
	}
	var pkts []NexumAudioPacketV1
	seq := startSeq
	for off := 0; off < len(pcm); off += chunkSize {
		end := off + chunkSize
		if end > len(pcm) {
			end = len(pcm)
		}
		chunk := make([]byte, end-off)
		copy(chunk, pcm[off:end])
		isTail := end == len(pcm)
		pkts = append(pkts, NexumAudioPacketV1{
			SchemaVersion:      NexumAudioPacketSchemaV1,
			SessionID:          sessionID,
			TurnID:             turnID,
			Revision:           revision,
			Seq:                seq,
			IsPreview:          isPreview,
			IsTail:             isTail,
			SrcSampleRate:      srcRate,
			SafePrefixSamples:  safePrefixSamples,
			TotalOutSamples:    totalOutSamples,
			PrefixSHA256:       prefixSHA,
			FinalWAVSHA256:     finalWAVSHA,
			ChunkSHA256:        sha256Hex(chunk),
			ExpectedPayloadLen: len(chunk),
			Payload:            chunk,
		})
		seq++
	}
	return pkts
}

// ReconstructFinal reassembles a sequence of NexumAudioPacketV1 packets (including
// out-of-order and duplicate packets) into a validated canonical 16 kHz PCM16 WAV.
func (t *adaAudioTransport) ReconstructFinal(packets []NexumAudioPacketV1) ([]byte, TransportMetrics, error) {
	m := TransportMetrics{Mode: t.mode}
	if len(packets) == 0 {
		return nil, m, errors.New("no packets provided")
	}

	// Separate preview chunks vs final/tail chunks vs full-WAV fallback.
	previewMap := make(map[uint32]NexumAudioPacketV1)
	finalMap := make(map[uint32]NexumAudioPacketV1)
	truncatedPrevSeqs := make(map[uint32]struct{})
	truncatedFinalSeqs := make(map[uint32]struct{})
	var fallbackPkt *NexumAudioPacketV1
	var tailMeta NexumAudioPacketV1
	hasTailMeta := false

	for _, pkt := range packets {
		if err := pkt.Validate(); err != nil {
			m.PacketsTruncated++
			if pkt.IsPreview {
				truncatedPrevSeqs[pkt.Seq] = struct{}{}
			} else {
				truncatedFinalSeqs[pkt.Seq] = struct{}{}
			}
			continue
		}
		if pkt.IsFullWAVFallback {
			cp := pkt
			fallbackPkt = &cp
			continue
		}
		if pkt.IsPreview {
			if _, dup := previewMap[pkt.Seq]; dup {
				m.PacketsDuplicated++
				continue
			}
			previewMap[pkt.Seq] = pkt
		} else {
			if _, dup := finalMap[pkt.Seq]; dup {
				m.PacketsDuplicated++
				continue
			}
			finalMap[pkt.Seq] = pkt
			if pkt.IsTail {
				tailMeta = pkt
				hasTailMeta = true
			}
		}
	}

	// Count only unresolved truncated chunks (not repaired by a valid retransmission).
	unresolvedTruncated := 0
	for seq := range truncatedPrevSeqs {
		if _, ok := previewMap[seq]; !ok {
			unresolvedTruncated++
		}
	}
	for seq := range truncatedFinalSeqs {
		if _, ok := finalMap[seq]; !ok {
			unresolvedTruncated++
		}
	}

	if fallbackPkt != nil {
		if _, _, err := capture.DecodeAndValidateWAVPCM16(fallbackPkt.Payload, capture.DefaultMaxWAVBytes); err != nil {
			return nil, m, fmt.Errorf("invalid fallback full WAV: %w", err)
		}
		m.FullWAVFallbackCount = 1
		m.ByteForByteVerified = true
		return append([]byte(nil), fallbackPkt.Payload...), m, nil
	}

	if t.mode == ModeFullWAV {
		pkt, ok := finalMap[0]
		if !ok {
			return nil, m, errors.New("missing full final WAV packet")
		}
		if _, _, err := capture.DecodeAndValidateWAVPCM16(pkt.Payload, capture.DefaultMaxWAVBytes); err != nil {
			return nil, m, fmt.Errorf("invalid canonical final WAV: %w", err)
		}
		m.ByteForByteVerified = true
		return append([]byte(nil), pkt.Payload...), m, nil
	}

	reassembleOrdered := func(mp map[uint32]NexumAudioPacketV1) ([]byte, int, bool) {
		if len(mp) == 0 {
			return nil, 0, false
		}
		var maxSeq uint32
		foundTail := false
		for seq, p := range mp {
			if seq > maxSeq {
				maxSeq = seq
			}
			if p.IsTail {
				foundTail = true
			}
		}
		missing := 0
		var buf bytes.Buffer
		for s := uint32(0); s <= maxSeq; s++ {
			p, ok := mp[s]
			if !ok {
				missing++
				continue
			}
			buf.Write(p.Payload)
		}
		return buf.Bytes(), missing, foundTail
	}

	if t.mode == ModeSequencedChunks {
		pcm, missing, foundTail := reassembleOrdered(finalMap)
		if missing > 0 || !foundTail || unresolvedTruncated > 0 {
			return nil, m, fmt.Errorf("incomplete sequenced chunks: missing=%d truncated=%d tail=%t", missing, unresolvedTruncated, foundTail)
		}
		wav, err := wrapCanonicalWAV(pcm)
		if err != nil {
			return nil, m, err
		}
		if _, _, err := capture.DecodeAndValidateWAVPCM16(wav, capture.DefaultMaxWAVBytes); err != nil {
			return nil, m, err
		}
		if hasTailMeta && tailMeta.FinalWAVSHA256 != "" && sha256Hex(wav) != tailMeta.FinalWAVSHA256 {
			return nil, m, errors.New("sequenced chunks final WAV SHA-256 mismatch")
		}
		m.ByteForByteVerified = true
		return wav, m, nil
	}

	// ModeVerifiedPrefixTail: reassemble preview prefix + final tail and verify via Fari DecideAudioReuse.
	previewPCM, prevMissing, prevTail := reassembleOrdered(previewMap)
	tailPCM, tailMissing, finalTail := reassembleOrdered(finalMap)
	missingChunks := prevMissing + tailMissing
	if !prevTail || !finalTail || !hasTailMeta {
		missingChunks++
	}

	prefixBytesNeeded := tailMeta.SafePrefixSamples * 2
	prefixMatch := false
	var candidateWAV []byte
	wavValid := false
	wavExactMatch := false
	resampleCtxValid := tailMeta.SrcSampleRate > 0 && prefixBytesNeeded >= 0 && prefixBytesNeeded <= len(previewPCM)

	if resampleCtxValid && missingChunks == 0 && unresolvedTruncated == 0 {
		prefixSlice := previewPCM[:prefixBytesNeeded]
		prefixMatch = sha256Hex(prefixSlice) == tailMeta.PrefixSHA256
		combined := make([]byte, len(prefixSlice)+len(tailPCM))
		copy(combined, prefixSlice)
		copy(combined[len(prefixSlice):], tailPCM)
		if wav, err := wrapCanonicalWAV(combined); err == nil {
			if _, _, err := capture.DecodeAndValidateWAVPCM16(wav, capture.DefaultMaxWAVBytes); err == nil {
				wavValid = true
				wavExactMatch = tailMeta.FinalWAVSHA256 != "" && sha256Hex(wav) == tailMeta.FinalWAVSHA256
				candidateWAV = wav
			}
		}
	}

	reuseOK := DecideAudioReuse(prefixMatch, wavExactMatch, missingChunks, unresolvedTruncated, resampleCtxValid, wavValid)
	m.ReuseApproved = reuseOK
	if !reuseOK {
		return nil, m, errors.New("audio reuse rejected by Fari policy; full final WAV fallback required")
	}
	m.ByteForByteVerified = true
	return candidateWAV, m, nil
}

// Transfer executes a full simulated preview + final transfer over req.Network
// with req.Faults (reordering, loss, duplicates, truncation, mismatch) and verifies
// byte-for-byte reconstruction against capture.BuildCanonicalWAV.
func (t *adaAudioTransport) Transfer(req AudioTransferRequest) (AudioTransferResult, error) {
	if req.Network.BandwidthBPS <= 0 {
		req.Network = DefaultE2NetworkProfiles()[0]
	}
	canonicalFinalWAV, err := capture.BuildCanonicalWAV(req.FinalSamples, req.SrcSampleRate)
	if err != nil {
		return AudioTransferResult{}, err
	}

	// Use fresh transport state for this transfer so calls never bleed across turns.
	local := NewAudioTransport(t.mode).(*adaAudioTransport)

	previewPkts, err := local.SendPreview(req.SessionID, req.TurnID, req.Revision, req.PreviewSamples, req.SrcSampleRate)
	if err != nil {
		return AudioTransferResult{}, err
	}
	finalPkts, err := local.sendFinalWithCanonical(req.SessionID, req.TurnID, req.Revision, req.FinalSamples, req.SrcSampleRate, canonicalFinalWAV)
	if err != nil {
		return AudioTransferResult{}, err
	}

	// Simulate preview phase delivery (with optional packet faults on preview chunks).
	prevDeliver, prevStats := simulateChannelDelivery(previewPkts, req.Network, NoFaults())

	// Simulate final phase delivery with injected faults.
	finalDeliver, finalStats := simulateChannelDelivery(finalPkts, req.Network, req.Faults)

	// Apply persistent mismatch or context corruption faults if requested.
	if req.Faults.PersistentMismatch && t.mode == ModeVerifiedPrefixTail && len(finalDeliver) > 0 {
		for i := range finalDeliver {
			if finalDeliver[i].IsTail {
				finalDeliver[i].PrefixSHA256 = "corrupted_prefix_digest_mismatch"
			}
		}
	}
	if req.Faults.CorruptContext && t.mode == ModeVerifiedPrefixTail && len(finalDeliver) > 0 {
		for i := range finalDeliver {
			if finalDeliver[i].IsTail {
				finalDeliver[i].SafePrefixSamples = len(req.PreviewSamples)*2 + 999999
			}
		}
	}

	combinedPkts := append(append([]NexumAudioPacketV1(nil), prevDeliver...), finalDeliver...)
	reconstructed, recMetrics, recErr := local.ReconstructFinal(combinedPkts)

	metrics := TransportMetrics{
		Mode:                 t.mode,
		PreviewBytesSent:     prevStats.wireBytes,
		FinalBytesSent:       finalStats.wireBytes,
		TotalBytesSent:       prevStats.wireBytes + finalStats.wireBytes,
		RetransmitBytes:      prevStats.retransmitBytes + finalStats.retransmitBytes,
		PacketsSent:          prevStats.packetsSent + finalStats.packetsSent,
		PacketsRetransmitted: prevStats.retransmits + finalStats.retransmits,
		PacketsReordered:     finalStats.reordered,
		PacketsDuplicated:    finalStats.duplicated,
		PacketsLost:          finalStats.lost,
		PacketsTruncated:     finalStats.truncated,
		ReuseApproved:        recMetrics.ReuseApproved,
		FinalUploadLatencyMS: finalStats.latencyMS,
		TotalUploadLatencyMS: prevStats.latencyMS + finalStats.latencyMS,
	}

	// On reuse rejection or mismatch, evaluate Fari ShouldRequestFullWAVOnce and request
	// the full final WAV EXACTLY ONCE.
	fullWAVRequested := false
	if recErr != nil && ShouldRequestFullWAVOnce(false, fullWAVRequested) {
		fullWAVRequested = true
		fbPkt := NexumAudioPacketV1{
			SchemaVersion:      NexumAudioPacketSchemaV1,
			SessionID:          req.SessionID,
			TurnID:             req.TurnID,
			Revision:           req.Revision,
			Seq:                0,
			IsPreview:          false,
			IsTail:             true,
			IsFullWAVFallback:  true,
			SrcSampleRate:      req.SrcSampleRate,
			TotalOutSamples:    (len(canonicalFinalWAV) - capture.WAVHeaderBytes) / 2,
			FinalWAVSHA256:     sha256Hex(canonicalFinalWAV),
			ChunkSHA256:        sha256Hex(canonicalFinalWAV),
			ExpectedPayloadLen: len(canonicalFinalWAV),
			Payload:            append([]byte(nil), canonicalFinalWAV...),
		}
		fbWire := fbPkt.WireBytes()
		fbLatencyMS := (2.0 * req.Network.OneWayDelayMS) + (float64(fbWire)/req.Network.BandwidthBPS)*1000.0
		metrics.FinalBytesSent += fbWire
		metrics.TotalBytesSent += fbWire
		metrics.PacketsSent++
		metrics.FullWAVFallbackCount++
		metrics.FinalUploadLatencyMS += fbLatencyMS
		metrics.TotalUploadLatencyMS += fbLatencyMS
		combinedPkts = append(combinedPkts, fbPkt)

		reconstructed, _, recErr = local.ReconstructFinal([]NexumAudioPacketV1{fbPkt})
		if recErr != nil {
			return AudioTransferResult{}, fmt.Errorf("full WAV fallback failed: %w", recErr)
		}
		// Verify Fari refuses a second full WAV request.
		if ShouldRequestFullWAVOnce(false, fullWAVRequested) {
			return AudioTransferResult{}, errors.New("policy bug: allowed duplicate full WAV fallback")
		}
	} else if recErr != nil {
		return AudioTransferResult{}, recErr
	}

	// Confirm byte-for-byte identity against canonical final WAV before ASR reuse!
	exact := capture.EqualPCM16WAV(reconstructed, canonicalFinalWAV)
	metrics.ByteForByteVerified = exact
	metrics.UndetectedDiff = !exact

	return AudioTransferResult{
		CanonicalFinalWAV: canonicalFinalWAV,
		ReconstructedWAV:  reconstructed,
		Packets:           combinedPkts,
		Metrics:           metrics,
	}, nil
}

type channelDeliveryStats struct {
	wireBytes       int64
	retransmitBytes int64
	packetsSent     int
	retransmits     int
	reordered       int
	duplicated      int
	lost            int
	truncated       int
	latencyMS       float64
}

func simulateChannelDelivery(pkts []NexumAudioPacketV1, net NetworkProfile, faults FaultProfile) ([]NexumAudioPacketV1, channelDeliveryStats) {
	var st channelDeliveryStats
	if len(pkts) == 0 {
		return nil, st
	}

	var onWire []NexumAudioPacketV1
	var needRetransmit []NexumAudioPacketV1

	for i, p := range pkts {
		st.wireBytes += p.WireBytes()
		st.packetsSent++

		if faults.DropSeqIndex >= 0 && i == faults.DropSeqIndex%len(pkts) {
			st.lost++
			needRetransmit = append(needRetransmit, p)
			continue
		}
		if faults.TruncateSeqIndex >= 0 && i == faults.TruncateSeqIndex%len(pkts) && len(p.Payload) > 4 {
			st.truncated++
			bad := p
			bad.Payload = append([]byte(nil), p.Payload[:len(p.Payload)/2]...)
			onWire = append(onWire, bad)
			needRetransmit = append(needRetransmit, p)
			continue
		}
		onWire = append(onWire, p)
		if faults.DuplicateSeqIndex >= 0 && i == faults.DuplicateSeqIndex%len(pkts) {
			st.duplicated++
			dup := p
			dup.Payload = append([]byte(nil), p.Payload...)
			onWire = append(onWire, dup)
			st.wireBytes += dup.WireBytes()
			st.packetsSent++
		}
	}

	// Apply deterministic packet reordering if requested and >= 2 packets arrived.
	if faults.ReorderPackets && len(onWire) >= 2 {
		for i := 0; i+1 < len(onWire); i += 2 {
			onWire[i], onWire[i+1] = onWire[i+1], onWire[i]
			st.reordered++
		}
	}

	// Compute pipelined initial flight latency: one-way delay + total serialization time.
	st.latencyMS = net.OneWayDelayMS + (float64(st.wireBytes)/net.BandwidthBPS)*1000.0

	// Selective ACK/retransmit for any lost or truncated packets (1 RTT + retransmit serialization).
	if len(needRetransmit) > 0 {
		var retxBytes int64
		for _, p := range needRetransmit {
			cp := p
			cp.Payload = append([]byte(nil), p.Payload...)
			onWire = append(onWire, cp)
			retxBytes += cp.WireBytes()
			st.retransmits++
			st.packetsSent++
		}
		st.retransmitBytes += retxBytes
		st.wireBytes += retxBytes
		st.latencyMS += (2.0 * net.OneWayDelayMS) + (float64(retxBytes)/net.BandwidthBPS)*1000.0
	}

	return onWire, st
}

// ---------------------------------------------------------------------------
// E2 study runner: 20 short + 20 long recordings x 2 delays + fault injection + 100%-miss
// ---------------------------------------------------------------------------

// ByteLedgerEntry records per-recording byte and latency measurements across all 3 arms.
type ByteLedgerEntry struct {
	ClipID             string  `json:"clip_id"`
	LengthClass        string  `json:"length_class"` // "short" or "long"
	NetworkProfile     string  `json:"network_profile"`
	SrcSampleRate      int     `json:"src_sample_rate"`
	DurationMS         int     `json:"duration_ms"`
	StablePreview      bool    `json:"stable_preview"`
	FullWAVBytes       int64   `json:"full_wav_bytes"`
	SequencedBytes     int64   `json:"sequenced_bytes"`
	PrefixTailBytes    int64   `json:"prefix_tail_bytes"`
	ByteSavingsPct     float64 `json:"byte_savings_pct"`
	FullWAVLatencyMS   float64 `json:"full_wav_latency_ms"`
	PrefixTailLatMS    float64 `json:"prefix_tail_latency_ms"`
	ByteForByteOK      bool    `json:"byte_for_byte_ok"`
	FallbackCount      int     `json:"fallback_count"`
}

// E2ArmMetrics aggregates per-mode byte, latency, fault recovery, and verification metrics.
type E2ArmMetrics struct {
	Mode                   TransportMode `json:"mode"`
	Transfers              int           `json:"transfers"`
	MedianTotalBytes       float64       `json:"median_total_bytes"`
	StableMedianTotalBytes float64       `json:"stable_median_total_bytes"`
	TotalBytesSent         int64         `json:"total_bytes_sent"`
	FinalLatencyP50MS      float64       `json:"final_latency_p50_ms"`
	FinalLatencyP95MS      float64       `json:"final_latency_p95_ms"`
	UndetectedAudioDiffs   int           `json:"undetected_audio_diffs"`
	PacketsReordered       int           `json:"packets_reordered"`
	PacketsDuplicated      int           `json:"packets_duplicated"`
	PacketsLost            int           `json:"packets_lost"`
	PacketsTruncated       int           `json:"packets_truncated"`
	PacketsRetransmitted   int           `json:"packets_retransmitted"`
	FullWAVFallbacks       int           `json:"full_wav_fallbacks"`
}

// AllMissReport reports worst-case traffic when 100% of previews miss.
type AllMissReport struct {
	Transfers               int     `json:"transfers"`
	FullWAVTotalBytes       int64   `json:"full_wav_total_bytes"`
	SequencedTotalBytes     int64   `json:"sequenced_total_bytes"`
	PrefixTailTotalBytes    int64   `json:"prefix_tail_total_bytes"`
	OverheadBytesVsFullWAV  int64   `json:"overhead_bytes_vs_full_wav"`
	OverheadPctVsFullWAV    float64 `json:"overhead_pct_vs_full_wav"`
	ExactSingleFallbacks    int     `json:"exact_single_fallbacks"`
	UndetectedAudioDiffs    int     `json:"undetected_audio_diffs"`
}

// E2GateCheck captures the E2 advancement gate evaluation.
type E2GateCheck struct {
	Passed                        bool     `json:"passed"`
	Decision                      string   `json:"decision"`
	StableBytesReduced30Pct       bool     `json:"stable_bytes_reduced_30_pct"`
	MedianStableBytesReductionPct float64  `json:"median_stable_bytes_reduction_pct"`
	ZeroUndetectedAudioDiffs      bool     `json:"zero_undetected_audio_diffs"`
	P95RegressionWithin25MS       bool     `json:"p95_regression_within_25_ms"`
	P95LatencyRegressionMS        float64  `json:"p95_latency_regression_ms"`
	ExactSingleFullWAVFallback    bool     `json:"exact_single_full_wav_fallback"`
	Reasons                       []string `json:"reasons"`
}

// E2Result bundles the full E2 3-arm comparison, byte ledger, versioned packet
// fixtures, 100%-miss worst-case traffic report, and gate evaluation.
type E2Result struct {
	Seed            int64                `json:"seed"`
	CodeRevision    string               `json:"code_revision"`
	ShortClipCount  int                  `json:"short_clip_count"`
	LongClipCount   int                  `json:"long_clip_count"`
	NetworkProfiles []NetworkProfile     `json:"network_profiles"`
	FullWAV         E2ArmMetrics         `json:"full_wav"`
	SequencedChunks E2ArmMetrics         `json:"sequenced_chunks"`
	PrefixTail      E2ArmMetrics         `json:"prefix_tail"`
	AllMiss         AllMissReport        `json:"all_miss"`
	ByteLedger      []ByteLedgerEntry    `json:"byte_ledger"`
	PacketFixtures  []NexumAudioPacketV1 `json:"packet_fixtures"`
	Gate            E2GateCheck          `json:"gate"`
}

type e2Recording struct {
	ID             string
	Cluster        string
	LengthClass    string
	SrcSampleRate  int
	DurationMS     int
	StablePreview  bool
	PreviewSamples []float32
	FinalSamples   []float32
	MissPreview    []float32
}

func synthesizeDeterministicClip(seedTag string, srcRate, durationMS int) []float32 {
	n := (srcRate * durationMS) / 1000
	sum := sha256.Sum256([]byte(seedTag))
	f1 := 190.0 + float64(binary.LittleEndian.Uint16(sum[0:2])%520)
	f2 := 420.0 + float64(binary.LittleEndian.Uint16(sum[2:4])%880)
	f3 := 950.0 + float64(binary.LittleEndian.Uint16(sum[4:6])%1100)
	ph := float64(binary.LittleEndian.Uint16(sum[6:8])%360) * math.Pi / 180.0
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		t := float64(i) / float64(srcRate)
		env := 0.75 + 0.25*math.Sin(2*math.Pi*2.3*t)
		v := env * (0.30*math.Sin(2*math.Pi*f1*t+ph) + 0.18*math.Sin(2*math.Pi*f2*t) + 0.08*math.Sin(2*math.Pi*f3*t))
		out[i] = float32(v)
	}
	return out
}

func buildE2Recordings(seed int64) []e2Recording {
	rng := rand.New(rand.NewPCG(uint64(seed)^0xE2A0D10, uint64(seed)+0x517CC1B727220A95))
	rates := []int{44100, 48000, 16000}
	recs := make([]e2Recording, 0, E2ShortClipCount+E2LongClipCount)

	makeRec := func(idx int, lengthClass string, minMS, maxMS int) e2Recording {
		rate := rates[idx%len(rates)]
		durMS := minMS + rng.IntN(maxMS-minMS+1)
		id := fmt.Sprintf("%s_%02d", lengthClass, idx+1)
		finalSamples := synthesizeDeterministicClip(fmt.Sprintf("e2-%d-%s", seed, id), rate, durMS)
		missSamples := synthesizeDeterministicClip(fmt.Sprintf("e2-miss-%d-%s", seed, id), rate, max(400, durMS*7/10))

		// 60% stable previews (exact match), 40% extended utterances (75-85% preview + new tail).
		stable := (idx % 5) < 3
		var previewSamples []float32
		if stable {
			previewSamples = append([]float32(nil), finalSamples...)
		} else {
			split := (len(finalSamples) * (75 + rng.IntN(11))) / 100
			previewSamples = append([]float32(nil), finalSamples[:split]...)
		}
		return e2Recording{
			ID:             id,
			Cluster:        fmt.Sprintf("e2_%s_src_%02d", lengthClass, (idx%10)+1),
			LengthClass:    lengthClass,
			SrcSampleRate:  rate,
			DurationMS:     durMS,
			StablePreview:  stable,
			PreviewSamples: previewSamples,
			FinalSamples:   finalSamples,
			MissPreview:    missSamples,
		}
	}

	for i := 0; i < E2ShortClipCount; i++ {
		recs = append(recs, makeRec(i, "short", 800, 1800))
	}
	for i := 0; i < E2LongClipCount; i++ {
		recs = append(recs, makeRec(i, "long", 3500, 7000))
	}
	return recs
}

func faultsForTrial(idx int) FaultProfile {
	f := NoFaults()
	switch idx % 8 {
	case 1:
		f.ReorderPackets = true
	case 2:
		f.DuplicateSeqIndex = 0
	case 3:
		f.DropSeqIndex = 0
	case 4:
		f.TruncateSeqIndex = 0
	case 5:
		f.ReorderPackets = true
		f.DuplicateSeqIndex = 1
	}
	return f
}

// RunE2 executes the E2 audio transport study across 20 short (0.8-1.8s) and
// 20 long (3.5-7.0s) deterministic recordings at 15 ms LAN and 80 ms WAN delays,
// with packet reordering/loss/duplication/truncation fault injection and a 100%-miss
// worst-case traffic report, returning E2Result and a redacted replay.ExperimentArtifact.
func RunE2(seed int64, codeRev string) (E2Result, replay.ExperimentArtifact, error) {
	if codeRev == "" {
		codeRev = "dev-untagged"
	}
	recs := buildE2Recordings(seed)
	profiles := DefaultE2NetworkProfiles()
	orderRNG := rand.New(rand.NewPCG(uint64(seed)^0xE2F00D, uint64(seed)+13))
	runID := fmt.Sprintf("e2-seed-%d", seed)

	tFull := NewAudioTransport(ModeFullWAV)
	tSeq := NewAudioTransport(ModeSequencedChunks)
	tPref := NewAudioTransport(ModeVerifiedPrefixTail)

	var (
		fullBytesAll, seqBytesAll, prefBytesAll             []float64
		fullBytesStable, seqBytesStable, prefBytesStable    []float64
		fullLatAll, seqLatAll, prefLatAll                   []float64
		fullMetrics                                         = E2ArmMetrics{Mode: ModeFullWAV}
		seqMetrics                                          = E2ArmMetrics{Mode: ModeSequencedChunks}
		prefMetrics                                         = E2ArmMetrics{Mode: ModeVerifiedPrefixTail}
		ledger                                              []ByteLedgerEntry
		fixtures                                            []NexumAudioPacketV1
		rows                                                []replay.TrialRow
		fullRows, seqRows, prefRows                         []replay.TrialRow
		pairs                                               []replay.ClusterPair
	)

	accum := func(dst *E2ArmMetrics, m TransportMetrics) {
		dst.Transfers++
		dst.TotalBytesSent += m.TotalBytesSent
		if m.UndetectedDiff {
			dst.UndetectedAudioDiffs++
		}
		dst.PacketsReordered += m.PacketsReordered
		dst.PacketsDuplicated += m.PacketsDuplicated
		dst.PacketsLost += m.PacketsLost
		dst.PacketsTruncated += m.PacketsTruncated
		dst.PacketsRetransmitted += m.PacketsRetransmitted
		dst.FullWAVFallbacks += m.FullWAVFallbackCount
	}

	voiceSum := sha256.Sum256([]byte("ada-e2-synthetic-voice"))
	voiceHash := hex.EncodeToString(voiceSum[:8])
	orderCounter := 0
	trialIdx := 0

	for _, net := range profiles {
		for _, rec := range recs {
			trialIdx++
			faults := faultsForTrial(trialIdx)
			pairOrder := "AB"
			if orderRNG.IntN(2) == 1 {
				pairOrder = "BA"
			}

			req := AudioTransferRequest{
				SessionID:      fmt.Sprintf("sess_%s_%s", rec.ID, net.Name),
				TurnID:         fmt.Sprintf("turn_%s_%s", rec.ID, net.Name),
				Revision:       1,
				SrcSampleRate:  rec.SrcSampleRate,
				PreviewSamples: rec.PreviewSamples,
				FinalSamples:   rec.FinalSamples,
				Network:        net,
				Faults:         faults,
			}

			resFull, err := tFull.Transfer(req)
			if err != nil {
				return E2Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e2 full_wav %s/%s: %w", rec.ID, net.Name, err)
			}
			resSeq, err := tSeq.Transfer(req)
			if err != nil {
				return E2Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e2 sequenced %s/%s: %w", rec.ID, net.Name, err)
			}
			resPref, err := tPref.Transfer(req)
			if err != nil {
				return E2Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e2 prefix_tail %s/%s: %w", rec.ID, net.Name, err)
			}

			accum(&fullMetrics, resFull.Metrics)
			accum(&seqMetrics, resSeq.Metrics)
			accum(&prefMetrics, resPref.Metrics)

			fullBytesAll = append(fullBytesAll, float64(resFull.Metrics.TotalBytesSent))
			seqBytesAll = append(seqBytesAll, float64(resSeq.Metrics.TotalBytesSent))
			prefBytesAll = append(prefBytesAll, float64(resPref.Metrics.TotalBytesSent))

			fullLatAll = append(fullLatAll, resFull.Metrics.FinalUploadLatencyMS)
			seqLatAll = append(seqLatAll, resSeq.Metrics.FinalUploadLatencyMS)
			prefLatAll = append(prefLatAll, resPref.Metrics.FinalUploadLatencyMS)

			if rec.StablePreview {
				fullBytesStable = append(fullBytesStable, float64(resFull.Metrics.TotalBytesSent))
				seqBytesStable = append(seqBytesStable, float64(resSeq.Metrics.TotalBytesSent))
				prefBytesStable = append(prefBytesStable, float64(resPref.Metrics.TotalBytesSent))
			}

			savingsPct := 0.0
			if resFull.Metrics.TotalBytesSent > 0 {
				savingsPct = float64(resFull.Metrics.TotalBytesSent-resPref.Metrics.TotalBytesSent) / float64(resFull.Metrics.TotalBytesSent) * 100.0
			}
			ledger = append(ledger, ByteLedgerEntry{
				ClipID:           rec.ID,
				LengthClass:      rec.LengthClass,
				NetworkProfile:   net.Name,
				SrcSampleRate:    rec.SrcSampleRate,
				DurationMS:       rec.DurationMS,
				StablePreview:    rec.StablePreview,
				FullWAVBytes:     resFull.Metrics.TotalBytesSent,
				SequencedBytes:   resSeq.Metrics.TotalBytesSent,
				PrefixTailBytes:  resPref.Metrics.TotalBytesSent,
				ByteSavingsPct:   savingsPct,
				FullWAVLatencyMS: resFull.Metrics.FinalUploadLatencyMS,
				PrefixTailLatMS:  resPref.Metrics.FinalUploadLatencyMS,
				ByteForByteOK:    resPref.Metrics.ByteForByteVerified && resSeq.Metrics.ByteForByteVerified && resFull.Metrics.ByteForByteVerified,
				FallbackCount:    resPref.Metrics.FullWAVFallbackCount,
			})

			// Collect compact versioned packet fixtures (one stable commit + one extended tail).
			if len(fixtures) < 6 && net.Name == "lan_15ms" && (rec.ID == "short_01" || rec.ID == "short_04") {
				for _, pkt := range resPref.Packets {
					if !pkt.IsPreview && len(fixtures) < 6 {
						// Copy fixture without bloating report with multi-megabyte raw audio.
						fPkt := pkt
						if len(fPkt.Payload) > 64 {
							fPkt.Payload = append([]byte(nil), fPkt.Payload[:64]...)
							fPkt.ExpectedPayloadLen = len(fPkt.Payload)
							fPkt.ChunkSHA256 = sha256Hex(fPkt.Payload)
						}
						fixtures = append(fixtures, fPkt)
					}
				}
			}

			clipKey := fmt.Sprintf("%s_%s", rec.ID, net.Name)
			category := fmt.Sprintf("%s_%s", rec.LengthClass, net.Name)
			makeRow := func(arm TransportMode, m TransportMetrics) replay.TrialRow {
				orderCounter++
				safety := ""
				if m.UndetectedDiff {
					safety = "undetected_audio_diff"
				}
				baseTS := int64(1_000_000_000) + int64(orderCounter)*10_000_000
				ackTS := baseTS + int64(math.Round(m.FinalUploadLatencyMS*1e6))
				if ackTS <= baseTS {
					ackTS = baseTS + 1
				}
				return replay.TrialRow{
					RunID:            runID,
					ExperimentID:     "E2",
					ClipID:           clipKey,
					SourceCluster:    rec.Cluster,
					TrialID:          fmt.Sprintf("%s_%s", clipKey, string(arm)),
					Arm:              string(arm),
					Order:            orderCounter,
					PairOrder:        pairOrder,
					Category:         category,
					InputProvenance:  "synthetic_20short_20long",
					BackendMode:      "nexum_audio_transport_sim",
					ClockMode:        replay.ClockModeVirtual,
					CodeRevision:     codeRev,
					ModelID:          "capture-sinc-16k-pcm16",
					VoiceHash:        voiceHash,
					ClientClockNS:    replay.ClientClockNS{FinalSendNS: replay.Int64Ptr(baseTS), AckNS: replay.Int64Ptr(ackTS)},
					ServerClockNS:    replay.ServerClockNS{ArrivalNS: replay.Int64Ptr(ackTS)},
					EventSequence:    []string{"preview_send", "final_send", "wav_verified"},
					Revision:         1,
					FinalDisposition: "completed",
					InputBytes:       m.TotalBytesSent,
					PeakMemoryBytes:  int64(len(resFull.CanonicalFinalWAV) * 2),
					CorrectnessLabel: "ok",
					LatencyMS:        replay.Float64Ptr(m.FinalUploadLatencyMS),
					SafetyViolation:  safety,
					PreviewAttempted: true,
					PreviewHit:       m.ReuseApproved,
				}
			}

			rFull := makeRow(ModeFullWAV, resFull.Metrics)
			rSeq := makeRow(ModeSequencedChunks, resSeq.Metrics)
			rPref := makeRow(ModeVerifiedPrefixTail, resPref.Metrics)
			rows = append(rows, rFull, rSeq, rPref)
			fullRows = append(fullRows, rFull)
			seqRows = append(seqRows, rSeq)
			prefRows = append(prefRows, rPref)

			pairs = append(pairs, replay.ClusterPair{
				ClipID:         clipKey,
				SourceCluster:  rec.Cluster,
				Category:       category,
				ControlMS:      resFull.Metrics.FinalUploadLatencyMS,
				TreatmentMS:    resPref.Metrics.FinalUploadLatencyMS,
				ControlValid:   rFull.IsValidOutcome(),
				TreatmentValid: rPref.IsValidOutcome(),
			})
		}
	}

	fullMetrics.MedianTotalBytes = replay.EmpiricalQuantile(fullBytesAll, 0.5)
	seqMetrics.MedianTotalBytes = replay.EmpiricalQuantile(seqBytesAll, 0.5)
	prefMetrics.MedianTotalBytes = replay.EmpiricalQuantile(prefBytesAll, 0.5)

	fullMetrics.StableMedianTotalBytes = replay.EmpiricalQuantile(fullBytesStable, 0.5)
	seqMetrics.StableMedianTotalBytes = replay.EmpiricalQuantile(seqBytesStable, 0.5)
	prefMetrics.StableMedianTotalBytes = replay.EmpiricalQuantile(prefBytesStable, 0.5)

	fullMetrics.FinalLatencyP50MS = replay.EmpiricalQuantile(fullLatAll, 0.5)
	fullMetrics.FinalLatencyP95MS = replay.EmpiricalQuantile(fullLatAll, 0.95)
	seqMetrics.FinalLatencyP50MS = replay.EmpiricalQuantile(seqLatAll, 0.5)
	seqMetrics.FinalLatencyP95MS = replay.EmpiricalQuantile(seqLatAll, 0.95)
	prefMetrics.FinalLatencyP50MS = replay.EmpiricalQuantile(prefLatAll, 0.5)
	prefMetrics.FinalLatencyP95MS = replay.EmpiricalQuantile(prefLatAll, 0.95)

	// 100%-miss worst-case traffic study (every preview misses -> triggers exact single full-WAV fallback).
	var allMiss AllMissReport
	for _, net := range profiles {
		for _, rec := range recs {
			missReq := AudioTransferRequest{
				SessionID:      fmt.Sprintf("miss_%s_%s", rec.ID, net.Name),
				TurnID:         fmt.Sprintf("turn_miss_%s_%s", rec.ID, net.Name),
				Revision:       1,
				SrcSampleRate:  rec.SrcSampleRate,
				PreviewSamples: rec.MissPreview,
				FinalSamples:   rec.FinalSamples,
				Network:        net,
				Faults:         NoFaults(),
			}
			rF, err := tFull.Transfer(missReq)
			if err != nil {
				return E2Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e2 all-miss full: %w", err)
			}
			rS, err := tSeq.Transfer(missReq)
			if err != nil {
				return E2Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e2 all-miss seq: %w", err)
			}
			rP, err := tPref.Transfer(missReq)
			if err != nil {
				return E2Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e2 all-miss pref: %w", err)
			}
			allMiss.Transfers++
			allMiss.FullWAVTotalBytes += rF.Metrics.TotalBytesSent
			allMiss.SequencedTotalBytes += rS.Metrics.TotalBytesSent
			allMiss.PrefixTailTotalBytes += rP.Metrics.TotalBytesSent
			if rP.Metrics.FullWAVFallbackCount == 1 {
				allMiss.ExactSingleFallbacks++
			}
			if rF.Metrics.UndetectedDiff || rS.Metrics.UndetectedDiff || rP.Metrics.UndetectedDiff {
				allMiss.UndetectedAudioDiffs++
			}
		}
	}
	allMiss.OverheadBytesVsFullWAV = allMiss.PrefixTailTotalBytes - allMiss.FullWAVTotalBytes
	if allMiss.FullWAVTotalBytes > 0 {
		allMiss.OverheadPctVsFullWAV = float64(allMiss.OverheadBytesVsFullWAV) / float64(allMiss.FullWAVTotalBytes) * 100.0
	}

	// Gate evaluation.
	var stableReductionPct float64
	if fullMetrics.StableMedianTotalBytes > 0 {
		stableReductionPct = (fullMetrics.StableMedianTotalBytes - prefMetrics.StableMedianTotalBytes) / fullMetrics.StableMedianTotalBytes * 100.0
	}
	p95RegressionMS := prefMetrics.FinalLatencyP95MS - fullMetrics.FinalLatencyP95MS
	totalUndetected := fullMetrics.UndetectedAudioDiffs + seqMetrics.UndetectedAudioDiffs + prefMetrics.UndetectedAudioDiffs + allMiss.UndetectedAudioDiffs

	gate := E2GateCheck{
		StableBytesReduced30Pct:       stableReductionPct >= E2MinStableByteReductionPct,
		MedianStableBytesReductionPct: stableReductionPct,
		ZeroUndetectedAudioDiffs:      totalUndetected == 0,
		P95RegressionWithin25MS:       p95RegressionMS <= E2MaxP95LatencyRegressionMS,
		P95LatencyRegressionMS:        p95RegressionMS,
		ExactSingleFullWAVFallback:    allMiss.ExactSingleFallbacks == allMiss.Transfers && allMiss.Transfers > 0,
	}
	if !gate.StableBytesReduced30Pct {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("stable median byte reduction %.1f%% < %.1f%% threshold", stableReductionPct, E2MinStableByteReductionPct))
	}
	if !gate.ZeroUndetectedAudioDiffs {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("undetected audio differences: %d (must be 0)", totalUndetected))
	}
	if !gate.P95RegressionWithin25MS {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("p95 latency regression %.1f ms > %.1f ms limit", p95RegressionMS, E2MaxP95LatencyRegressionMS))
	}
	if !gate.ExactSingleFullWAVFallback {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("exact single full-WAV fallback count %d != %d miss transfers", allMiss.ExactSingleFallbacks, allMiss.Transfers))
	}

	gate.Passed = gate.StableBytesReduced30Pct && gate.ZeroUndetectedAudioDiffs && gate.P95RegressionWithin25MS && gate.ExactSingleFullWAVFallback
	if gate.Passed {
		gate.Decision = replay.DecisionAdvance
		gate.Reasons = append(gate.Reasons, fmt.Sprintf(
			"passed E2 gates: stable median bytes reduced %.1f%% (>= %.0f%%), 0 undetected diffs, p95 delta %.1f ms (<= %.0f ms), 100%%-miss overhead %.2f%% with exact single full-WAV fallback (%d/%d)",
			stableReductionPct, E2MinStableByteReductionPct, p95RegressionMS, E2MaxP95LatencyRegressionMS,
			allMiss.OverheadPctVsFullWAV, allMiss.ExactSingleFallbacks, allMiss.Transfers,
		))
	} else {
		gate.Decision = replay.DecisionRetire
	}

	res := E2Result{
		Seed:            seed,
		CodeRevision:    codeRev,
		ShortClipCount:  E2ShortClipCount,
		LongClipCount:   E2LongClipCount,
		NetworkProfiles: profiles,
		FullWAV:         fullMetrics,
		SequencedChunks: seqMetrics,
		PrefixTail:      prefMetrics,
		AllMiss:         allMiss,
		ByteLedger:      ledger,
		PacketFixtures:  fixtures,
		Gate:            gate,
	}

	// Build standardized replay.ExperimentArtifact.
	armFull := replay.SummarizeArm(string(ModeFullWAV), fullRows, 0)
	armSeq := replay.SummarizeArm(string(ModeSequencedChunks), seqRows, armFull.MedianCombinedBusyMS)
	armPref := replay.SummarizeArm(string(ModeVerifiedPrefixTail), prefRows, armFull.MedianCombinedBusyMS)
	boot := replay.ClusterPairedBootstrapCI(pairs, 2000, seed)
	catBoots := replay.ClusterBootstrapByCategory(pairs, 1000, seed)

	replayGate := replay.GateDecision{
		Passed:                  gate.Passed,
		Decision:                gate.Decision,
		SafetyPassed:            gate.ZeroUndetectedAudioDiffs && gate.ExactSingleFullWAVFallback,
		ReliabilityPassed:       gate.ZeroUndetectedAudioDiffs && gate.ExactSingleFullWAVFallback,
		SpeedPassed:             gate.StableBytesReduced30Pct,
		TailPassed:              gate.P95RegressionWithin25MS,
		WorkloadPassed:          gate.StableBytesReduced30Pct,
		PairedMedianGainMS:      boot.MedianGainMS,
		CI95LowMS:               boot.Low95,
		CI95HighMS:              boot.High95,
		ExploratoryP95DeltaMS:   p95RegressionMS,
		CombinedBusyRatio:       1.0,
		Reasons:                 append([]string(nil), gate.Reasons...),
		StopAndRollbackRequired: !gate.ZeroUndetectedAudioDiffs,
	}

	nextEligible := []string{"A3", "E3"}
	if !gate.Passed {
		nextEligible = nil
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "E2",
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "capture-sinc-16k-pcm16",
			VoiceHash:       voiceHash,
			Seed:            seed,
			InputProvenance: "synthetic_20short_20long_lan15_wan80",
			BackendMode:     "nexum_audio_transport_sim",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "20_short_20_long_2_delays_faults_and_100pct_miss",
			Arms:            []string{string(ModeFullWAV), string(ModeSequencedChunks), string(ModeVerifiedPrefixTail)},
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion:      replay.ArtifactSchemaVersion,
			ExperimentID:       "E2",
			RunID:              runID,
			Decision:           gate.Decision,
			ControlArm:         string(ModeFullWAV),
			ChosenArm:          string(ModeVerifiedPrefixTail),
			ChosenReason:       fmt.Sprintf("stable median bytes reduced %.1f%%, 0 undetected diffs, p95 delta %.1f ms", stableReductionPct, p95RegressionMS),
			Arms:               map[string]replay.ArmSummary{string(ModeFullWAV): armFull, string(ModeSequencedChunks): armSeq, string(ModeVerifiedPrefixTail): armPref},
			Bootstrap:          &boot,
			CategoryBootstraps: catBoots,
			Safety:             replay.SafetyCounts{},
			Gate:               &replayGate,
			RemainingUnknowns: []string{
				"Live SSH/WAN relay jitter distribution beyond modeled 15 ms and 80 ms delay profiles",
			},
			NextEligibleIDs:     nextEligible,
			ReproductionCommand: "go test -race -mod=readonly -count=1 -v ./lab/ada/runtime/... -run TestRunE2",
			RollbackCommand:     "call runtime.FullWAVFallback() to restore full canonical final WAV validation",
		},
	}
	art.ReportMarkdown = replay.RenderReportMarkdown(art)

	for i, r := range art.Rows {
		if err := replay.ValidateRedacted(r); err != nil {
			return E2Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e2 row[%d] redaction check: %w", i, err)
		}
	}
	if err := replay.ValidateRedactedText("e2_report.md", art.ReportMarkdown); err != nil {
		return E2Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e2 report redaction check: %w", err)
	}

	return res, art, nil
}
