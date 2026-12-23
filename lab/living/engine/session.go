package engine

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/WillBeebe/cogitamus/lab/living/packet"
	"github.com/WillBeebe/cogitamus/lab/living/transport"
)

const header = 9
const pin = "f918664af9ca85220528777c32b089d1dabe0aba6f85d0300322e2a19f640915"

type Session struct {
	Tx, Rx           *Vocab
	txState, rxState uint32
	wire             *transport.Session
	profile          [32]byte
	frames           int
	cycle            int
	failed           bool
	Result           Metrics
}
type Metrics struct {
	Windows, Packets, Fragments, Seals, Original, Emitted, Payload, Inner, Wire, SealBytes, MaxPayload int
	Modes                                                                                              map[string]int
	Budgets                                                                                            map[int]int
	LearnTxNS, LearnRxNS, SignNS, VerifyNS, SealNS, MaxSealNS                                          int64
	Counts                                                                                             Counts
	Pred                                                                                               [5]float64
}

func (s *Session) Report() Metrics {
	r := s.Result
	r.Counts = s.Tx.Stats
	r.Pred = s.Tx.Predictions()
	return r
}
func New(c Config, cycle int) (*Session, error) {
	if cycle < 1 || cycle > 4096 {
		return nil, errors.New("invalid rotation")
	}
	tx, err := NewVocab(c)
	if err != nil {
		return nil, err
	}
	rx, err := NewVocab(c)
	if err != nil {
		return nil, err
	}
	sig := sha256.Sum256([]byte(fmt.Sprintf("living-lab-1:%s:%d:%d:%d:%t", pin, c.Slots, c.Policy, c.Minimum, c.Dynamic)))
	s := &Session{Tx: tx, Rx: rx, profile: sig, cycle: cycle}
	s.Result.Modes = map[string]int{}
	s.Result.Budgets = map[int]int{}
	return s, nil
}

// The rolling value is a consistency check on ordered base IDs and slot
// assignments. Authentication is provided only by the Nexum transcript.
func advance(state uint32, in []uint32, v *Vocab) uint32 {
	return ((state ^ hash(in)) * 16777619) ^ v.stamp
}
func (s *Session) closeSegment() error {
	a := time.Now()
	n, err := s.wire.Seal()
	d := time.Since(a).Nanoseconds()
	if err != nil {
		return err
	}
	s.Result.Seals++
	s.Result.SealBytes += n
	s.Result.Wire += n
	s.Result.SealNS += d
	s.Result.MaxSealNS = max(s.Result.MaxSealNS, d)
	s.wire = nil
	s.frames = 0
	return nil
}

// A budget is the negotiated ceiling for a single signed Nexum payload.
// The budget may change after every packet. Inference depends only on data
// from completed windows. An unfinished window can span arbitrary packets.
func (s *Session) Step(in []uint32, budgets []int, final bool) (out []uint32, err error) {
	if s.failed {
		return nil, errors.New("retired session")
	}
	defer func() {
		if err != nil || final {
			s.failed = true
		}
	}()
	if len(budgets) == 0 || len(in) == 0 || len(in) > 65536 {
		return nil, errors.New("bad window")
	}
	ids, err := s.Tx.Encode(in)
	if err != nil {
		return nil, err
	}
	remaining := ids
	rxids := make([]uint32, 0, len(ids))
	for len(remaining) > 0 {
		limit := budgets[s.Result.Packets%len(budgets)]
		if limit < 80 || limit > 65536 {
			return nil, errors.New("invalid payload budget")
		}
		if s.wire == nil {
			s.wire, err = transport.New()
			if err != nil {
				return nil, err
			}
		}
		data := make([]byte, header, min(limit, 65536))
		data[0] = 0xA0
		binary.BigEndian.PutUint32(data[1:5], uint32(s.Result.Windows))
		binary.BigEndian.PutUint32(data[5:9], s.txState)
		if s.frames == 0 {
			data = append(data, s.profile[:]...)
		}
		for len(remaining) > 0 && limit-len(data) >= 24 {
			block, n, e := packet.Encode(remaining, min(2048, limit-len(data)-2), s.Tx.cfg.Dynamic)
			if e != nil {
				return nil, e
			}
			if n == 0 {
				return nil, errors.New("packet stalled")
			}
			data = binary.BigEndian.AppendUint16(data, uint16(len(block)))
			data = append(data, block...)
			remaining = remaining[n:]
			s.Result.Fragments++
			s.Result.Inner += len(block)
			s.Result.Modes[packet.Mode(block)]++
		}
		if len(remaining) == 0 {
			data[0] |= 1
		}
		if len(data) > limit {
			return nil, errors.New("payload limit exceeded")
		}
		a := time.Now()
		signed, e := s.wire.Sign(data)
		if e != nil {
			return nil, e
		}
		s.Result.SignNS += time.Since(a).Nanoseconds()
		a = time.Now()
		opened, e := s.wire.Open(signed)
		if e != nil {
			return nil, e
		}
		s.Result.VerifyNS += time.Since(a).Nanoseconds()
		s.Result.Wire += len(signed)
		s.Result.Payload += len(data)
		s.Result.Packets++
		s.Result.Budgets[limit]++
		s.Result.MaxPayload = max(s.Result.MaxPayload, len(data))
		receipt, last, e := s.receive(opened)
		if e != nil {
			return nil, e
		}
		if last != (len(remaining) == 0) {
			return nil, errors.New("window boundary mismatch")
		}
		rxids = append(rxids, receipt...)
		s.frames++
		if s.frames >= s.cycle || (final && last) {
			if e = s.closeSegment(); e != nil {
				return nil, e
			}
		}
	}
	decoded, e := s.Rx.Expand(rxids)
	if e != nil {
		return nil, e
	}
	if !slices.Equal(decoded, in) || !slices.Equal(rxids, ids) {
		return nil, errors.New("lossless replay failed")
	}
	a := time.Now()
	s.Tx.observe(ids, in)
	s.txState = advance(s.txState, in, s.Tx)
	s.Result.LearnTxNS += time.Since(a).Nanoseconds()
	a = time.Now()
	s.Rx.observe(rxids, decoded)
	s.rxState = advance(s.rxState, decoded, s.Rx)
	s.Result.LearnRxNS += time.Since(a).Nanoseconds()
	if s.txState != s.rxState {
		return nil, errors.New("model divergence")
	}
	s.Result.Original += len(in)
	s.Result.Emitted += len(ids)
	s.Result.Windows++
	return decoded, nil
}

func (s *Session) receive(data []byte) ([]uint32, bool, error) {
	bad := errors.New("profile, sequence or state mismatch")
	if len(data) < header || data[0]&0xfe != 0xA0 || binary.BigEndian.Uint32(data[1:5]) != uint32(s.Result.Windows) || binary.BigEndian.Uint32(data[5:9]) != s.rxState {
		return nil, false, bad
	}
	last := data[0]&1 == 1
	data = data[header:]
	if s.frames == 0 {
		if len(data) < 32 || !slices.Equal(data[:32], s.profile[:]) {
			return nil, false, bad
		}
		data = data[32:]
	}
	var out []uint32
	for len(data) > 0 {
		if len(data) < 2 {
			return nil, false, bad
		}
		n := int(binary.BigEndian.Uint16(data))
		data = data[2:]
		if n < 2 || n > len(data) || (data[0]>>4 != 0) != s.Rx.cfg.Dynamic {
			return nil, false, bad
		}
		ids, e := packet.Decode(data[:n])
		if e != nil {
			return nil, false, e
		}
		out = append(out, ids...)
		if len(out) > 65536 {
			return nil, false, bad
		}
		data = data[n:]
	}
	if len(out) == 0 {
		return nil, false, bad
	}
	return out, last, nil
}
func (s *Session) Pin() string { return hex.EncodeToString(s.profile[:]) }
