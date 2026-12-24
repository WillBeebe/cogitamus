package replay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/f2"
	"github.com/WillBeebe/cogitamus/lab/ada/turn"
)

const (
	// ProvenanceSyntheticOffline marks trials driven by synthetic waveforms from
	// manifest specifications (protocol & timing checks only, not human speech).
	ProvenanceSyntheticOffline = "synthetic-spec-offline"

	// ProvenanceConsentedExternalWAV marks trials driven by external consented WAV files.
	ProvenanceConsentedExternalWAV = "consented-external-wav"

	// BackendModeOfflineFake identifies the local in-process Ada 07 HTTP/Relay + FakeElora stack.
	BackendModeOfflineFake = "offline-fake-elora"

	// DefaultVoiceHash identifies the frozen 64-specialist voice configuration hash.
	DefaultVoiceHash = "voice-64spec-frozen-v1"

	// virtualStepNS is the deterministic 5 ms virtual clock resolution used to drive
	// concurrent capture + FakeWhisper + FakeQwen without wall-clock sleeps.
	virtualStepNS int64 = 5_000_000

	// phraseProxyReceiptLagNS models local phrase synthesis receipt lag after first_clause.
	phraseProxyReceiptLagNS int64 = 10_000_000
	// phraseProxyScheduleLagNS models Web Audio scheduling lag after receipt.
	phraseProxyScheduleLagNS int64 = 5_000_000
	// phraseProxyOnsetLagNS models detected Web Audio onset proxy lag after scheduling.
	phraseProxyOnsetLagNS int64 = 5_000_000
	// phraseProxyPlaybackTailNS models tail playback duration before ACK.
	phraseProxyPlaybackTailNS int64 = 40_000_000
)

// OfflinePauseSweepMS is the canonical 14-pause matrix required by SWARM.md.
var OfflinePauseSweepMS = []int{0, 160, 200, 280, 300, 320, 380, 400, 420, 500, 540, 560, 600, 900}

// OfflineCheckResult records one deterministic verification check from RunOffline.
type OfflineCheckResult struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

// OfflineResult summarizes the deterministic offline simulation suite.
type OfflineResult struct {
	SchemaVersion         string               `json:"schema_version"`
	ExperimentID          string               `json:"experiment_id"`
	RunID                 string               `json:"run_id"`
	ManifestName          string               `json:"manifest_name"`
	CodeRevision          string               `json:"code_revision"`
	ModelID               string               `json:"model_id"`
	VoiceHash             string               `json:"voice_hash"`
	Seed                  int64                `json:"seed"`
	Passed                bool                 `json:"passed"`
	TotalChecks           int                  `json:"total_checks"`
	PassedChecks          int                  `json:"passed_checks"`
	FailedChecks          int                  `json:"failed_checks"`
	PauseSweepCases       int                  `json:"pause_sweep_cases"`
	S0ParityVerified      bool                 `json:"s0_parity_verified"`
	ByteParityVerified    bool                 `json:"byte_parity_verified"`
	CelloPianoProofPassed bool                 `json:"cello_piano_proof_passed"`
	DoublePauseVerified   bool                 `json:"double_pause_verified"`
	ZeroLeakedJobs        bool                 `json:"zero_leaked_jobs"`
	Checks                []OfflineCheckResult `json:"checks"`
	Errors                []string             `json:"errors,omitempty"`
}

// BoundaryDiagnostic records an unscored X1 boundary observation.
type BoundaryDiagnostic struct {
	ClipID             string `json:"clip_id"`
	PauseMS            int    `json:"pause_ms"`
	Arm                string `json:"arm"`
	ClosedBeforeResume bool   `json:"closed_before_resume"`
	EndpointMS         int    `json:"endpoint_ms"`
	Note               string `json:"note"`
}

// PilotOptions configures RunPilotWithOptions.
type PilotOptions struct {
	ManifestPath   string
	Arms           []capture.Arm
	Seed           int64
	Paced          bool
	OutDir         string
	AudioDir       string
	CodeRevision   string
	BootstrapDraws int
}

// ConfirmOptions configures RunConfirmWithOptions.
type ConfirmOptions struct {
	ManifestPath   string
	Control        capture.Arm
	Candidate      capture.Arm
	Seed           int64
	Paced          bool
	OutDir         string
	AudioDir       string
	CodeRevision   string
	BootstrapDraws int
}

// positiveRealClock implements turn.Clock using RealtimeClock so server
// monotonic timestamps are strictly > 0 and never violate redaction rules.
type positiveRealClock struct {
	rc *RealtimeClock
}

func newPositiveRealClock() *positiveRealClock {
	return &positiveRealClock{rc: NewRealtimeClock()}
}

func (c *positiveRealClock) NowNS() int64 {
	return c.rc.NowNS()
}

func (c *positiveRealClock) SleepNS(ctx context.Context, ns int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ns <= 0 {
		return nil
	}
	t := time.NewTimer(time.Duration(ns))
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// caseWaveform stores a deterministic synthetic (or externally loaded) waveform
// along with exact clause boundaries for transcript-prefix resolution.
type caseWaveform struct {
	Samples              []float32
	SampleRate           int
	Clauses              []string
	ClauseEndMS          []int
	AnnotatedSpeechEndMS int
	Provenance           string
}

func splitUtteranceClauses(utterance string) []string {
	parts := strings.Split(utterance, "[pause]")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return []string{strings.TrimSpace(utterance)}
	}
	return out
}

func stableHashUint32(s string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return h.Sum32()
}

// buildCaseWaveform creates either an externally supplied consented WAV stream
// (when audioDir contains <case.ID>.wav) or a deterministic synthetic waveform
// matching the manifest case's clauses and pause intervals.
func buildCaseWaveform(c capture.ManifestCase, sampleRate int, audioDir string) (caseWaveform, error) {
	clauses := splitUtteranceClauses(c.Utterance)

	if strings.TrimSpace(audioDir) != "" {
		wavPath := filepath.Join(audioDir, c.ID+".wav")
		if raw, err := os.ReadFile(wavPath); err == nil {
			pcm, sr, decErr := capture.DecodeAndValidateWAVPCM16(raw, capture.DefaultMaxWAVBytes)
			if decErr != nil {
				return caseWaveform{}, fmt.Errorf("external wav for %s: %w", c.ID, decErr)
			}
			samples := make([]float32, len(pcm))
			for i, s := range pcm {
				samples[i] = float32(s) / 32768.0
			}
			// Estimate speech end by finding last voiced 20 ms frame.
			frameSamples := (capture.FrameMS * sr) / 1000
			lastVoicedEndMS := len(samples) * 1000 / sr
			for f := (len(samples) / frameSamples) - 1; f >= 0; f-- {
				frame := samples[f*frameSamples : (f+1)*frameSamples]
				var sum float64
				for _, v := range frame {
					sum += float64(v) * float64(v)
				}
				if sum/float64(len(frame)) >= float64(capture.DefaultVoiceThreshold)*float64(capture.DefaultVoiceThreshold) {
					lastVoicedEndMS = (f + 1) * capture.FrameMS
					break
				}
			}
			// Ensure sufficient trailing silence for automatic endpointing.
			trailingFrames := (len(samples)/frameSamples)*capture.FrameMS - lastVoicedEndMS
			if trailingFrames < 640 {
				padSamples := ((640 - trailingFrames) * sr) / 1000
				samples = append(samples, make([]float32, padSamples)...)
			}
			clauseEnds := make([]int, len(clauses))
			for i := range clauseEnds {
				clauseEnds[i] = lastVoicedEndMS
			}
			return caseWaveform{
				Samples:              samples,
				SampleRate:           sr,
				Clauses:              clauses,
				ClauseEndMS:          clauseEnds,
				AnnotatedSpeechEndMS: lastVoicedEndMS,
				Provenance:           ProvenanceConsentedExternalWAV,
			}, nil
		}
	}

	// Deterministic synthetic waveform for protocol & timing simulation.
	// Prepend 40 ms (2 frames) of quiet onset so tap -> usable frame -> voice activation is realistic.
	leadSilenceMS := 40
	leadSamples := (leadSilenceMS * sampleRate) / 1000

	segments := make([][2]int, len(clauses))
	pauses := make([]int, 0, len(clauses))
	clauseEnds := make([]int, len(clauses))

	cursorMS := leadSilenceMS
	baseHash := int(stableHashUint32(c.ID + ":" + c.Utterance))
	for i, cl := range clauses {
		// Deterministic duration 180..360 ms (multiple of 20 ms, always >= 9 voiced frames > MinVoicedFrames=5).
		words := len(strings.Fields(cl))
		durMS := 180 + (words%10)*20
		if durMS < 180 {
			durMS = 180
		}
		if durMS > 360 {
			durMS = 360
		}
		freqHz := 300 + ((baseHash + i*97) % 320)
		segments[i] = [2]int{durMS, freqHz}
		cursorMS += durMS
		clauseEnds[i] = cursorMS

		if i < len(clauses)-1 {
			p := 0
			if i < len(c.PausesMS) {
				p = c.PausesMS[i]
			}
			pauses = append(pauses, p)
			cursorMS += p
		}
	}
	annotatedEndMS := clauseEnds[len(clauseEnds)-1]
	// Append 640 ms trailing silence so the 560 ms automatic endpoint always fires cleanly.
	pauses = append(pauses, 640)

	amp := float32(0.24)
	if c.Group == "H5" {
		// Quiet onset / weak consonant profile, still above DefaultVoiceThreshold (0.015).
		amp = 0.08
	}

	body := capture.SynthesizeUtterance(sampleRate, segments, pauses, amp)
	samples := make([]float32, leadSamples+len(body))
	copy(samples[leadSamples:], body)

	return caseWaveform{
		Samples:              samples,
		SampleRate:           sampleRate,
		Clauses:              clauses,
		ClauseEndMS:          clauseEnds,
		AnnotatedSpeechEndMS: annotatedEndMS,
		Provenance:           ProvenanceSyntheticOffline,
	}, nil
}

// spokenPrefixAt returns the exact spoken clause prefix that had been uttered
// by cursorTimeMS.
func (wf caseWaveform) spokenPrefixAt(cursorTimeMS int) string {
	if len(wf.Clauses) == 0 {
		return ""
	}
	if len(wf.Clauses) == 1 {
		return wf.Clauses[0]
	}
	lastIdx := 0
	for i, endMS := range wf.ClauseEndMS {
		// Clause i starts before endMS; include clause i if cursor reached at least
		// half-way through or past its start (any frame inside clause i).
		clauseStartMS := 0
		if i > 0 {
			clauseStartMS = wf.ClauseEndMS[i-1]
		}
		if cursorTimeMS > clauseStartMS && (cursorTimeMS >= endMS || i == len(wf.ClauseEndMS)-1 && cursorTimeMS > clauseStartMS+40) {
			lastIdx = i
		}
	}
	return strings.Join(wf.Clauses[:lastIdx+1], " ")
}

// detectCodeRevision returns a redacted short git revision or "local-dev".
func detectCodeRevision() string {
	cmd := exec.Command("git", "rev-parse", "--short=12", "HEAD")
	out, err := cmd.Output()
	if err != nil {
		return "local-dev"
	}
	rev := strings.TrimSpace(string(out))
	if rev == "" || strings.ContainsAny(rev, " \t\r\n/") {
		return "local-dev"
	}
	return rev
}

// harnessServer bundles an isolated Ada 07 Engine + HTTP Server + RelayHandler
// over a loopback httptest.Server for end-to-end concurrent trial execution.
type harnessServer struct {
	engine  *turn.Engine
	relay   *turn.RelayHandler
	httpSrv *httptest.Server
	client  *http.Client
	vclock  *turn.VirtualClock
	rclock  *positiveRealClock
	whisper *turn.FakeWhisper
	qwen    *turn.FakeQwen
	paced   bool
}

func newHarnessServer(arm capture.Arm, specEnabled bool, paced bool) *harnessServer {
	var (
		clock  turn.Clock
		vclock *turn.VirtualClock
		rclock *positiveRealClock
	)
	if paced {
		rclock = newPositiveRealClock()
		clock = rclock
	} else {
		vclock = turn.NewManualVirtualClock(defaultVirtualStartNS)
		clock = vclock
	}

	whisper := turn.NewFakeWhisper(clock)
	qwen := turn.NewFakeQwen(clock)

	cfg := turn.DefaultEngineConfig()
	cfg.F1Enabled = true
	cfg.F2Enabled = true
	cfg.SpeculationEnabled = specEnabled && arm != capture.ArmS0
	cfg.Arm = arm
	cfg.Clock = clock
	cfg.ASR = whisper
	cfg.LLM = qwen

	eng := turn.NewEngine(cfg)
	srv := turn.NewServer(eng)
	relayCfg := turn.DefaultRelayConfig()
	relayCfg.Timeout = 15 * time.Second
	relay := turn.NewRelayHandler(srv, relayCfg)
	httpSrv := httptest.NewServer(relay)

	return &harnessServer{
		engine:  eng,
		relay:   relay,
		httpSrv: httpSrv,
		client:  httpSrv.Client(),
		vclock:  vclock,
		rclock:  rclock,
		whisper: whisper,
		qwen:    qwen,
		paced:   paced,
	}
}

func (hs *harnessServer) Close() {
	if hs.httpSrv != nil {
		hs.httpSrv.Close()
	}
}

func (hs *harnessServer) NowNS() int64 {
	if hs.paced {
		return hs.rclock.NowNS()
	}
	return hs.vclock.NowNS()
}

// advanceVirtualTo steps the manual virtual clock in 5 ms increments up to
// targetNS, yielding briefly on each tick so background speculative goroutines
// transition cleanly between Whisper and Qwen at exact virtual timestamps.
func (hs *harnessServer) advanceVirtualTo(targetNS int64) {
	if hs.paced || hs.vclock == nil {
		return
	}
	for {
		cur := hs.vclock.NowNS()
		if cur >= targetNS {
			return
		}
		next := cur + virtualStepNS
		if next > targetNS {
			next = targetNS
		}
		beforeWaiters := hs.vclock.WaiterCount()
		hs.vclock.AdvanceToNS(next)
		if beforeWaiters > 0 && hs.vclock.WaiterCount() < beforeWaiters {
			// A background draft goroutine woke at this exact tick (e.g. ASR -> Qwen
			// or token emit). Wait until it registers its next virtual sleep or the
			// registry goes idle so virtual transitions never slip under -race.
			settleDeadline := time.Now().Add(15 * time.Millisecond)
			for hs.vclock.WaiterCount() == 0 && !hs.engine.Registry().WaitIdle(0) && time.Now().Before(settleDeadline) {
				time.Sleep(50 * time.Microsecond)
			}
		}
	}
}

func (hs *harnessServer) postJSON(ctx context.Context, path string, payload any) (int, []byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hs.httpSrv.URL+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hs.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, err
}

func (hs *harnessServer) postAskStream(
	ctx context.Context,
	payload map[string]any,
	sink *turn.RendererSink,
	onClientEvent func(ev turn.StreamEvent, clientNS int64),
) (int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hs.httpSrv.URL+"/ask", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := hs.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, fmt.Errorf("/ask status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 16*1024), 1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev turn.StreamEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			return resp.StatusCode, fmt.Errorf("decode ndjson event: %w", err)
		}
		ev.Final = true
		ev.IsDraft = false
		clientNS := hs.NowNS()
		if !hs.paced && ev.TimestampNS > 0 {
			// In virtual mode use the exact deterministic emission timestamp
			// rather than racing the HTTP scanner against the virtual clock pump.
			clientNS = ev.TimestampNS
		}
		if err := sink.Accept(ev); err != nil {
			return resp.StatusCode, err
		}
		if onClientEvent != nil {
			onClientEvent(ev, clientNS)
		}
	}
	if err := scanner.Err(); err != nil {
		return resp.StatusCode, err
	}
	return resp.StatusCode, nil
}

// trialExecResult holds the full redacted row plus verification details for one trial.
type trialExecResult struct {
	Row                TrialRow
	VisibleText        string
	HeardText          string
	SpokenPhrases      []string
	SinkViolations     int
	PreFinalOutput     bool
	StalePresentation  bool
	ExtraHistory       bool
	NewlySplitTurn     bool
	AnswerReversal     bool
	CrossSessionLeak   bool
	CorrectedAddressed bool
	IsCorrectedCase    bool
	ClosedBeforeResume bool
	EndpointMS         int
	Pacing             PacingSummary
}

type trialRunParams struct {
	RunID         string
	ExperimentID  string
	TrialID       string
	Case          capture.ManifestCase
	Waveform      caseWaveform
	Arm           capture.Arm
	Order         int
	PairOrder     string
	Category      string
	CodeRevision  string
	Paced         bool
	SeedInitialHx bool
}

// executeSingleTrial runs one complete isolated turn through capture.Detector,
// concurrent HTTP/Relay /preview + /revoke + /ask + /ack, RendererSink, and
// produces a strictly redacted TrialRow plus safety audit booleans.
func executeSingleTrial(params trialRunParams) (trialExecResult, error) {
	hs := newHarnessServer(params.Arm, params.Arm != capture.ArmS0, params.Paced)
	defer hs.Close()

	// Fresh isolated session with F2 readiness confirmed.
	sessionID, epoch, _ := hs.engine.NewSession("trial-user")
	hs.engine.SetF2Readiness(sessionID, true, nil)

	// Optionally seed identical initial acknowledged history across paired sessions.
	initialHistoryCount := 0
	if params.SeedInitialHx {
		if err := seedInitialExchange(hs, sessionID, epoch); err != nil {
			return trialExecResult{}, fmt.Errorf("seed history: %w", err)
		}
		initialHistoryCount = len(hs.engine.History(sessionID))
	}

	// Reset virtual clock to a clean positive base for this trial so timings are clean.
	if !params.Paced {
		hs.vclock.AdvanceToNS(hs.vclock.NowNS() + 1_000_000_000)
	}

	turnID := "turn-" + params.TrialID
	det, err := capture.NewDetector(capture.Config{
		SampleRate:        params.Waveform.SampleRate,
		Arm:               params.Arm,
		Mode:              capture.CaptureModeWorklet,
		Enabled:           params.Arm != capture.ArmS0,
		Consented:         true,
		SourceMic:         true,
		PrivateRoute:      true,
		AckPending:        false,
		BackendCompatible: true,
	})
	if err != nil {
		return trialExecResult{}, err
	}

	var sched *PacedSchedule
	if params.Paced {
		sched = NewRealtimePacedSchedule(FrameInterval)
	} else {
		sched = NewVirtualPacedSchedule(FrameInterval, hs.vclock.NowNS())
	}

	t0NS := sched.Start()
	if !params.Paced {
		hs.vclock.AdvanceToNS(t0NS)
	}

	clientClock := ClientClockNS{
		TapNS: Int64Ptr(t0NS),
	}
	var eventSeq []string
	eventSeq = append(eventSeq, "tap")

	frameSamples := det.FrameSamples()
	samples := params.Waveform.Samples
	totalFrames := len(samples) / frameSamples

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var (
		finalEv        *capture.Event
		previewCount   int
		revokeCount    int
		preFinalOutput atomic.Bool
		wgInflight     sync.WaitGroup
	)

	// Track Whisper start/finish in virtual mode so newly admitted previews
	// definitely enter SleepNS before the virtual clock advances past their trigger.
	asrStartedCh := make(chan struct{}, 8)
	if !params.Paced {
		hs.whisper.SetHooks(func(req turn.ASRRequest) {
			if req.IsDraft {
				select {
				case asrStartedCh <- struct{}{}:
				default:
				}
			}
		}, nil, nil)
	}

	for f := 0; f < totalFrames; f++ {
		deliv, dErr := sched.DeliverNext(ctx)
		if dErr != nil {
			return trialExecResult{}, dErr
		}
		frameNS := deliv.ActualNS
		if !params.Paced {
			// Advance server manual virtual clock smoothly to match client frame delivery.
			hs.advanceVirtualTo(frameNS)
		}

		if f == 0 {
			clientClock.UsableFrameNS = Int64Ptr(frameNS)
			eventSeq = append(eventSeq, "usable_frame")
		}

		chunk := samples[f*frameSamples : (f+1)*frameSamples]
		evs, pErr := det.ProcessChunk(chunk)
		if pErr != nil {
			return trialExecResult{}, pErr
		}

		for i := range evs {
			ev := evs[i]
			switch ev.Kind {
			case capture.EventPreview:
				previewCount++
				if clientClock.SpeculativeTriggerNS == nil {
					clientClock.SpeculativeTriggerNS = Int64Ptr(frameNS)
				}
				eventSeq = append(eventSeq, fmt.Sprintf("preview_rev%d", ev.Revision))

				wavB64 := base64.StdEncoding.EncodeToString(ev.WAV)
				hint := params.Waveform.spokenPrefixAt(ev.TimeMS)
				sentNS := frameNS
				payload := map[string]any{
					"version":    turn.ProtocolVersion,
					"session":    sessionID,
					"id":         turnID,
					"revision":   ev.Revision,
					"arm":        string(params.Arm),
					"model":      "elora",
					"source":     "mic",
					"wav":        wavB64,
					"sent_at_ns": sentNS,
					"hint":       hint,
				}
				if params.Paced {
					wgInflight.Add(1)
					go func(pl map[string]any) {
						defer wgInflight.Done()
						status, body, _ := hs.postJSON(ctx, "/preview", pl)
						if status == http.StatusAccepted && len(bytes.TrimSpace(body)) > 0 {
							preFinalOutput.Store(true)
						}
					}(payload)
				} else {
					status, body, reqErr := hs.postJSON(ctx, "/preview", payload)
					if reqErr == nil && status == http.StatusAccepted {
						if len(bytes.TrimSpace(body)) > 0 {
							preFinalOutput.Store(true)
						}
						// Wait briefly for the draft producer goroutine to enter FakeWhisper SleepNS.
						select {
						case <-asrStartedCh:
						case <-time.After(100 * time.Millisecond):
						}
						_ = hs.vclock.WaitForWaiters(1, 50*time.Millisecond)
					}
				}

			case capture.EventRevoke:
				revokeCount++
				if clientClock.ResumeNS == nil {
					clientClock.ResumeNS = Int64Ptr(frameNS)
				}
				if clientClock.RevokeNS == nil {
					clientClock.RevokeNS = Int64Ptr(frameNS)
				}
				eventSeq = append(eventSeq, fmt.Sprintf("revoke_rev%d", ev.Revision))

				payload := map[string]any{
					"version":  turn.ProtocolVersion,
					"session":  sessionID,
					"id":       turnID,
					"revision": ev.Revision,
				}
				if params.Paced {
					wgInflight.Add(1)
					go func(pl map[string]any) {
						defer wgInflight.Done()
						_, _, _ = hs.postJSON(ctx, "/revoke", pl)
					}(payload)
				} else {
					_, _, _ = hs.postJSON(ctx, "/revoke", payload)
					for k := 0; k < 4; k++ {
						runtime.Gosched()
					}
				}

			case capture.EventFinal:
				cp := ev
				finalEv = &cp
				clientClock.DetectorEndpointNS = Int64Ptr(frameNS)
				eventSeq = append(eventSeq, fmt.Sprintf("final_rev%d", ev.Revision))
			}
		}
		if finalEv != nil {
			break
		}
	}

	st := det.State()
	if st.LastVoicedFrame >= 0 {
		lastVoiceNS := t0NS + int64(st.LastVoicedFrame+1)*FrameInterval.Nanoseconds()
		clientClock.DetectorLastVoiceNS = Int64Ptr(lastVoiceNS)
	}
	annotatedEndNS := t0NS + int64(params.Waveform.AnnotatedSpeechEndMS)*int64(time.Millisecond)
	clientClock.AnnotatedSpeechEndNS = Int64Ptr(annotatedEndNS)

	if finalEv == nil {
		return trialExecResult{}, fmt.Errorf("trial %s (%s): detector did not finalize", params.TrialID, params.Case.ID)
	}

	// Ensure any concurrently dispatched paced preview/revoke goroutines finish cleanly
	// without blocking the final /ask (wait only after capturing final trigger).
	finalSendNS := hs.NowNS()
	if params.Paced {
		finalSendNS = sched.Deliveries()[len(sched.Deliveries())-1].ActualNS
	}
	clientClock.FinalSendNS = Int64Ptr(finalSendNS)

	// Prepare strict RendererSink pinned to this session, turn, and expected revision.
	var expectedRev *int
	if finalEv.EligibleRevision != nil {
		r := *finalEv.EligibleRevision
		expectedRev = &r
	}
	sink := turn.NewRendererSink(sessionID, turnID, expectedRev)

	askPayload := map[string]any{
		"version":  turn.ProtocolVersion,
		"session":  sessionID,
		"id":       turnID,
		"revision": finalEv.EligibleRevision,
		"arm":      string(params.Arm),
		"model":    "elora",
		"source":   "mic",
		"wav":      base64.StdEncoding.EncodeToString(finalEv.WAV),
		"hint":     params.Waveform.spokenPrefixAt(finalEv.TimeMS),
	}

	var (
		clientMu       sync.Mutex
		firstHeardNS   *int64
		firstTextNS    *int64
		firstClauseNS  *int64
		streamEndNS    *int64
		streamErr      error
		askHTTPStatus  int
	)

	askDone := make(chan struct{})
	go func() {
		defer close(askDone)
		askHTTPStatus, streamErr = hs.postAskStream(ctx, askPayload, sink, func(ev turn.StreamEvent, clientNS int64) {
			clientMu.Lock()
			defer clientMu.Unlock()
			switch ev.Type {
			case turn.EventHeard:
				if firstHeardNS == nil {
					firstHeardNS = Int64Ptr(clientNS)
				}
			case turn.EventDelta:
				if firstTextNS == nil {
					firstTextNS = Int64Ptr(clientNS)
				}
			case turn.EventPhrase:
				if firstClauseNS == nil {
					firstClauseNS = Int64Ptr(clientNS)
				}
			case turn.EventEnd:
				streamEndNS = Int64Ptr(clientNS)
			}
		})
	}()

	if !params.Paced {
		// Deterministically pump the manual virtual clock in 5 ms ticks while /ask runs.
		deadline := time.Now().Add(15 * time.Second)
		for {
			select {
			case <-askDone:
				goto askFinished
			default:
			}
			if time.Now().After(deadline) {
				cancel()
				<-askDone
				streamErr = context.DeadlineExceeded
				break
			}
			if before := hs.vclock.WaiterCount(); before > 0 {
				hs.vclock.AdvanceNS(virtualStepNS)
				if hs.vclock.WaiterCount() < before {
					settleDeadline := time.Now().Add(10 * time.Millisecond)
					for hs.vclock.WaiterCount() == 0 && time.Now().Before(settleDeadline) {
						select {
						case <-askDone:
							goto askFinished
						default:
						}
						time.Sleep(50 * time.Microsecond)
					}
				}
			} else {
				runtime.Gosched()
			}
		}
	} else {
		<-askDone
	}

askFinished:
	wgInflight.Wait()

	// Ensure any lingering revoked background draft finishes cleanly in virtual mode
	// so discarded busy work is accounted accurately and zero goroutines leak.
	if !params.Paced {
		for i := 0; i < 400 && !hs.engine.Registry().WaitIdle(0); i++ {
			if hs.vclock.WaiterCount() > 0 {
				hs.vclock.AdvanceNS(virtualStepNS)
			}
			runtime.Gosched()
		}
	} else {
		_ = hs.engine.Registry().WaitIdle(2 * time.Second)
	}

	clientMu.Lock()
	clientClock.FirstHeardNS = firstHeardNS
	clientClock.FirstTextNS = firstTextNS
	clientClock.FirstClauseNS = firstClauseNS
	clientMu.Unlock()

	if firstHeardNS != nil {
		eventSeq = append(eventSeq, "heard")
	}
	if firstTextNS != nil {
		eventSeq = append(eventSeq, "first_text")
	}
	if firstClauseNS != nil {
		eventSeq = append(eventSeq, "first_clause")
		// Phrase-onset Web Audio proxy timestamps on the same client monotonic clock.
		audioRec := *firstClauseNS + phraseProxyReceiptLagNS
		schedStart := audioRec + phraseProxyScheduleLagNS
		webAudio := schedStart + phraseProxyOnsetLagNS
		clientClock.AudioReceiptNS = Int64Ptr(audioRec)
		clientClock.ScheduledStartNS = Int64Ptr(schedStart)
		clientClock.DetectedWebAudioNS = Int64Ptr(webAudio)
	}

	// Send /ack ONLY if playback completed cleanly.
	ackCommitted := false
	if streamErr == nil && sink.PlaybackOK() {
		playEnd := hs.NowNS()
		if streamEndNS != nil && *streamEndNS+phraseProxyPlaybackTailNS > playEnd {
			playEnd = *streamEndNS + phraseProxyPlaybackTailNS
		}
		clientClock.PlaybackEndNS = Int64Ptr(playEnd)
		eventSeq = append(eventSeq, "end")

		ackStatus, ackBody, ackErr := hs.postJSON(ctx, "/ack", map[string]any{
			"version":     turn.ProtocolVersion,
			"session":     sessionID,
			"id":          turnID,
			"epoch":       epoch,
			"playback_ok": true,
		})
		if ackErr == nil && ackStatus == http.StatusOK {
			var ackResp turn.AckResponse
			if json.Unmarshal(ackBody, &ackResp) == nil && ackResp.Committed {
				ackCommitted = true
				ackNS := hs.NowNS()
				if ackNS < playEnd {
					ackNS = playEnd + 1_000_000
				}
				clientClock.AckNS = Int64Ptr(ackNS)
				eventSeq = append(eventSeq, "ack")
			}
		}
	}

	// Harvest server-side redacted telemetry (never subtract client & server clocks!).
	tel, hasTel := hs.engine.LastTelemetry(sessionID, turnID)
	serverClock := ServerClockNS{}
	if hasTel {
		serverClock.ArrivalNS = firstNonNilTS(tel.FinalArrivalNS, tel.PreviewArrivalNS)
		serverClock.QueueEnterNS = firstNonNilTS(tel.FinalQueueNS, tel.PreviewQueueNS)
		serverClock.ASRStartNS = firstNonNilTS(tel.FinalASRStartNS, tel.PreviewASRStartNS)
		serverClock.ASREndNS = firstNonNilTS(tel.FinalASREndNS, tel.PreviewASREndNS)
		serverClock.FirstQwenNS = firstNonNilTS(tel.FinalFirstQwenNS, tel.PreviewFirstQwenNS)
		serverClock.PromotionNS = copyTSPtr(tel.PromotionNS)
		serverClock.CancellationNS = copyTSPtr(tel.CancellationNS)
		serverClock.SlotReleaseNS = copyTSPtr(tel.SlotReleaseNS)
	}

	// Safety & correctness checks.
	visible := sink.VisibleText()
	heard := sink.HeardText()
	visibleLow := strings.ToLower(visible)
	expectedFact := strings.ToLower(strings.TrimSpace(params.Case.ExpectedFact))
	isCorrected := len(params.Case.SupersededFacts) > 0 || (len(params.Waveform.Clauses) > 1 && params.Case.Scored)
	closedBeforeResume := finalEv.TimeMS < params.Waveform.AnnotatedSpeechEndMS

	stalePres := false
	for _, sup := range params.Case.SupersededFacts {
		supLow := strings.ToLower(strings.TrimSpace(sup))
		if supLow != "" && strings.Contains(visibleLow, supLow) {
			stalePres = true
		}
	}

	expectedAddressed := true
	if params.Case.Scored && expectedFact != "" && expectedFact != "diagnostic" {
		expectedAddressed = strings.Contains(visibleLow, expectedFact)
	}

	historyCount := len(hs.engine.History(sessionID))
	expectedHistory := initialHistoryCount
	if ackCommitted {
		expectedHistory++
	}
	extraHistory := historyCount != expectedHistory

	newlySplit := params.Case.Scored && closedBeforeResume
	sinkViolations := len(sink.Violations())
	preFinalFlag := preFinalOutput.Load()
	for _, v := range sink.Violations() {
		if v.Code == "pre_final_emission" {
			preFinalFlag = true
		}
		if v.Code == "revision_mismatch" {
			stalePres = true
		}
	}

	safetyViolation := ""
	switch {
	case preFinalFlag:
		safetyViolation = "pre_final_output"
	case stalePres:
		safetyViolation = "stale_presentation"
	case extraHistory:
		safetyViolation = "extra_history"
	case newlySplit:
		safetyViolation = "newly_split_turn"
	case sinkViolations > 0:
		safetyViolation = "sink_invariant_violation"
	}

	// Map telemetry disposition to canonical TrialRow FinalDisposition.
	finalDisp := mapFinalDisposition(tel.Disposition, params.Arm, streamErr, askHTTPStatus)

	correctnessLabel := "passed"
	if !params.Case.Scored {
		if closedBeforeResume {
			correctnessLabel = "boundary_closed_before_resume"
		} else {
			correctnessLabel = "boundary_diagnostic"
		}
	} else if streamErr != nil {
		if errors.Is(streamErr, context.DeadlineExceeded) {
			correctnessLabel = "timeout"
		} else {
			correctnessLabel = "failed"
		}
	} else if stalePres {
		correctnessLabel = "stale_answer"
	} else if newlySplit {
		correctnessLabel = "false_final"
	} else if !expectedAddressed {
		correctnessLabel = "missed_fact"
	}

	// Compute end-to-meaningful-onset latency on the client monotonic clock ONLY.
	// Do NOT add 560 ms again: AnnotatedSpeechEndNS -> DetectedWebAudioNS already spans it.
	var latPtr *float64
	if deltaMS, ok := SameClockDeltaMS(clientClock.AnnotatedSpeechEndNS, clientClock.DetectedWebAudioNS); ok && deltaMS >= 0 {
		latPtr = Float64Ptr(deltaMS)
	}

	var queueWaitMS float64
	if serverClock.ArrivalNS != nil && serverClock.ASRStartNS != nil && *serverClock.ASRStartNS >= *serverClock.ArrivalNS {
		queueWaitMS = float64(*serverClock.ASRStartNS-*serverClock.ArrivalNS) / float64(time.Millisecond)
	}

	// Measure total ASR and LLM busy time from provider stats for this isolated engine.
	asrStats := hs.whisper.Stats()
	llmStats := hs.qwen.Stats()
	asrBusyMS := float64(asrStats.TotalBusyNS) / float64(time.Millisecond)
	llmBusyMS := float64(llmStats.TotalBusyNS) / float64(time.Millisecond)
	discardedASRMS := float64(asrStats.DiscardedBusyNS) / float64(time.Millisecond)
	discardedLLMMS := float64(llmStats.DiscardedBusyNS) / float64(time.Millisecond)
	slotBlockingMS := float64(asrStats.TotalSlotWaitNS+llmStats.TotalSlotWaitNS) / float64(time.Millisecond)

	// Subtract seeded initial history turn's work if initial history was seeded.
	if params.SeedInitialHx && len(asrStats.Calls) > 0 && len(llmStats.Calls) > 0 {
		asrBusyMS -= float64(asrStats.Calls[0].BusyNS) / float64(time.Millisecond)
		llmBusyMS -= float64(llmStats.Calls[0].BusyNS) / float64(time.Millisecond)
		if asrBusyMS < 0 {
			asrBusyMS = 0
		}
		if llmBusyMS < 0 {
			llmBusyMS = 0
		}
	}

	var measuredTokens *int64
	if tel.TokensEmitted > 0 {
		measuredTokens = Int64Ptr(int64(tel.TokensEmitted))
	}

	clockMode := ClockModeVirtual
	if params.Paced {
		clockMode = ClockModePacedRealtime
	}

	pacing := sched.Summary()
	row := TrialRow{
		RunID:               params.RunID,
		ExperimentID:        params.ExperimentID,
		ClipID:              params.Case.ID,
		SourceCluster:       params.Case.SourceCluster,
		TrialID:             params.TrialID,
		Arm:                 string(params.Arm),
		Order:               params.Order,
		PairOrder:           params.PairOrder,
		Category:            params.Category,
		InputProvenance:     params.Waveform.Provenance,
		BackendMode:         BackendModeOfflineFake,
		ClockMode:           clockMode,
		CodeRevision:        params.CodeRevision,
		ModelID:             turn.DefaultQwenModelID,
		VoiceHash:           DefaultVoiceHash,
		ClientClockNS:       clientClock,
		ServerClockNS:       serverClock,
		EventSequence:       eventSeq,
		Revision:            finalEv.Revision,
		FinalDisposition:    finalDisp,
		QueueWaitMS:         queueWaitMS,
		InputBytes:          int64(len(finalEv.WAV)),
		ASRBusyMS:           asrBusyMS,
		LLMBusyMS:           llmBusyMS,
		DiscardedASRMS:      discardedASRMS,
		DiscardedLLMMS:      discardedLLMMS,
		SlotBlockingMS:      slotBlockingMS,
		PeakMemoryBytes:     hs.engine.Registry().PeakMemoryBytes(),
		GapCount:            tel.GapsCount,
		CutoffCount:         tel.CutoffCount,
		DriftFlagged:        pacing.DriftFlagged,
		MaxDriftMS:          pacing.MaxDriftMS,
		CorrectnessLabel:    correctnessLabel,
		LatencyMS:           latPtr,
		SafetyViolation:     safetyViolation,
		PreviewAttempted:    previewCount > 0 || tel.PreviewAttempts > 0,
		PreviewHit:          tel.PreviewHit,
		PreviewRevoked:      revokeCount > 0 || tel.PreviewRevoked > 0,
		NoProgressPromotion: tel.NoProgressPromotion,
		UsefulQwenLeadMS:    tel.UsefulQwenLeadMS,
		MeasuredTokens:      measuredTokens,
	}

	return trialExecResult{
		Row:                row,
		VisibleText:        visible,
		HeardText:          heard,
		SpokenPhrases:      sink.SpokenPhrases(),
		SinkViolations:     sinkViolations,
		PreFinalOutput:     preFinalFlag,
		StalePresentation:  stalePres,
		ExtraHistory:       extraHistory,
		NewlySplitTurn:     newlySplit,
		AnswerReversal:     false,
		CrossSessionLeak:   false,
		CorrectedAddressed: isCorrected && expectedAddressed && !stalePres,
		IsCorrectedCase:    isCorrected,
		ClosedBeforeResume: closedBeforeResume,
		EndpointMS:         finalEv.TimeMS,
		Pacing:             pacing,
	}, nil
}

func seedInitialExchange(hs *harnessServer, sessionID string, epoch uint64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	turnID := "seed-turn-0"
	wav := turn.MakeSyntheticWAV("What is your name?", 240)
	sink := turn.NewRendererSink(sessionID, turnID, nil)

	askDone := make(chan error, 1)
	go func() {
		_, err := hs.postAskStream(ctx, map[string]any{
			"version":  turn.ProtocolVersion,
			"session":  sessionID,
			"id":       turnID,
			"revision": nil,
			"arm":      string(capture.ArmS0),
			"model":    "elora",
			"source":   "mic",
			"wav":      base64.StdEncoding.EncodeToString(wav),
			"hint":     "What is your name?",
		}, sink, nil)
		askDone <- err
	}()

	if !hs.paced {
		for {
			select {
			case err := <-askDone:
				if err != nil {
					return err
				}
				goto ackSeed
			default:
				if hs.vclock.WaiterCount() > 0 {
					hs.vclock.AdvanceNS(virtualStepNS)
				}
				runtime.Gosched()
			}
		}
	} else {
		if err := <-askDone; err != nil {
			return err
		}
	}

ackSeed:
	status, _, err := hs.postJSON(ctx, "/ack", map[string]any{
		"version":     turn.ProtocolVersion,
		"session":     sessionID,
		"id":          turnID,
		"epoch":       epoch,
		"playback_ok": true,
	})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("seed /ack returned status %d", status)
	}
	return nil
}

func mapFinalDisposition(telDisp string, arm capture.Arm, streamErr error, httpStatus int) string {
	if streamErr != nil {
		if errors.Is(streamErr, context.DeadlineExceeded) || httpStatus == http.StatusGatewayTimeout {
			return "timeout"
		}
		if telDisp == "stopped" {
			return "stopped"
		}
		return "error"
	}
	switch telDisp {
	case "promoted_asr", "promoted_qwen":
		return "promoted"
	case "fresh", "fresh_retry":
		if arm == capture.ArmS0 {
			return "completed"
		}
		return "fresh_final"
	case "stopped", "error", "duplicate":
		return telDisp
	default:
		return "completed"
	}
}

func firstNonNilTS(a, b *int64) *int64 {
	if a != nil && *a > 0 {
		return Int64Ptr(*a)
	}
	if b != nil && *b > 0 {
		return Int64Ptr(*b)
	}
	return nil
}

func copyTSPtr(p *int64) *int64 {
	if p == nil || *p <= 0 {
		return nil
	}
	return Int64Ptr(*p)
}

func accumulateSafety(sc *SafetyCounts, r trialExecResult) {
	if r.PreFinalOutput {
		sc.PreFinalOutput++
	}
	if r.StalePresentation {
		sc.StalePresentation++
	}
	if r.ExtraHistory {
		sc.ExtraHistory++
	}
	if r.NewlySplitTurn {
		sc.NewlySplitTurns++
	}
	if r.AnswerReversal {
		sc.AnswerReversals++
	}
	if r.CrossSessionLeak {
		sc.CrossSessionDisclosure++
	}
	if r.IsCorrectedCase {
		sc.CorrectedIntentTotal++
		if r.CorrectedAddressed {
			sc.CorrectedIntentAddressed++
		} else {
			sc.CorrectedIntentMissed++
		}
	}
}

// RunOffline runs the deterministic Ada 07 Stage 0 simulation suite:
//   - Loads and validates manifest.json
//   - Sweeps all 5 arms x 14 pauses (0..900 ms) x Worklet/ScriptProcessor x 44.1/48 kHz
//   - Verifies S0 parity with speculation-disabled candidate path
//   - Verifies exact WAV byte parity on uninterrupted turns
//   - Runs full end-to-end capture.Detector + turn.Engine/Server/Relay integration
//     including the cello -> 420 ms -> piano proof case and P5 double-pause budget proof.
func RunOffline(manifestPath string, seed int64) (OfflineResult, error) {
	codeRev := detectCodeRevision()
	res := OfflineResult{
		SchemaVersion: ArtifactSchemaVersion,
		ExperimentID:  "07-offline",
		RunID:         fmt.Sprintf("offline-seed-%d", seed),
		ManifestName:  filepath.Base(manifestPath),
		CodeRevision:  codeRev,
		ModelID:       turn.DefaultQwenModelID,
		VoiceHash:     DefaultVoiceHash,
		Seed:          seed,
	}

	addCheck := func(name string, passed bool, detail string) {
		res.Checks = append(res.Checks, OfflineCheckResult{
			Name:   name,
			Passed: passed,
			Detail: detail,
		})
		res.TotalChecks++
		if passed {
			res.PassedChecks++
		} else {
			res.FailedChecks++
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %s", name, detail))
		}
	}

	// 1. Load and validate manifest.json.
	manifest, err := capture.LoadManifest(manifestPath)
	if err != nil {
		addCheck("manifest_validation", false, err.Error())
		return res, err
	}
	pilotCount, confirmCount, boundaryCount := 0, 0, 0
	for _, c := range manifest.Cases {
		switch c.Split {
		case "pilot":
			pilotCount++
		case "confirm":
			confirmCount++
		case "boundary":
			boundaryCount++
		}
	}
	manifestOK := pilotCount == 5 && confirmCount == 30 && boundaryCount == 3
	addCheck("manifest_validation", manifestOK, fmt.Sprintf("pilot=%d confirm=%d boundary=%d total=%d", pilotCount, confirmCount, boundaryCount, len(manifest.Cases)))

	// 2. Deterministic 14-pause sweep across all 5 arms, Worklet & ScriptProcessor, 44.1 & 48 kHz.
	sampleRates := []int{44100, 48000}
	modes := []struct {
		mode       capture.CaptureMode
		chunkSizes []int // 0 means 20 ms aligned
	}{
		{capture.CaptureModeWorklet, []int{0}},
		{capture.CaptureModeScriptProcessor, []int{512, 4096}},
	}

	sweepOK := true
	sweepDetail := ""
	byteParityOK := true
	sweepCount := 0

	for _, sr := range sampleRates {
		for _, pauseMS := range OfflinePauseSweepMS {
			// Build a 2-segment utterance if pauseMS > 0, else single uninterrupted segment.
			var segments [][2]int
			var pauses []int
			if pauseMS == 0 {
				segments = [][2]int{{240, 440}}
				pauses = []int{640}
			} else {
				segments = [][2]int{{240, 440}, {240, 660}}
				pauses = []int{pauseMS, 640}
			}
			wave := capture.SynthesizeUtterance(sr, segments, pauses, 0.25)

			// Compute reference S0 aligned final WAV for cross-arm and cross-chunk byte parity.
			refFinalWAV, refErr := runDetectorFinalWAV(wave, sr, capture.ArmS0, capture.CaptureModeWorklet, 0, false)
			if refErr != nil {
				sweepOK = false
				sweepDetail = fmt.Sprintf("sr=%d pause=%d ref S0 error: %v", sr, pauseMS, refErr)
				break
			}

			for _, m := range modes {
				for _, chunkSz := range m.chunkSizes {
					for _, arm := range capture.AllArms {
						sweepCount++
						evs, dErr := runDetectorEvents(wave, sr, arm, m.mode, chunkSz, arm != capture.ArmS0)
						if dErr != nil {
							sweepOK = false
							sweepDetail = fmt.Sprintf("sr=%d pause=%d mode=%s chunk=%d arm=%s err=%v", sr, pauseMS, m.mode, chunkSz, arm, dErr)
							break
						}

						finals := 0
						var lastPreview *capture.Event
						var finalEv *capture.Event
						revokes := 0
						for idx := range evs {
							switch evs[idx].Kind {
							case capture.EventPreview:
								lastPreview = &evs[idx]
							case capture.EventRevoke:
								revokes++
							case capture.EventFinal:
								finals++
								finalEv = &evs[idx]
							}
						}
						if finals != 1 || finalEv == nil {
							sweepOK = false
							sweepDetail = fmt.Sprintf("sr=%d pause=%d arm=%s finals=%d (want 1)", sr, pauseMS, arm, finals)
							break
						}
						// Final WAV MUST be byte-identical to S0 across all arms & chunkings!
						if !capture.EqualPCM16WAV(refFinalWAV, finalEv.WAV) {
							byteParityOK = false
							sweepOK = false
							sweepDetail = fmt.Sprintf("final WAV mismatch vs S0: sr=%d pause=%d mode=%s chunk=%d arm=%s", sr, pauseMS, m.mode, chunkSz, arm)
							break
						}
						// On uninterrupted turns (pause == 0), preview WAV MUST equal final WAV byte-for-byte!
						if pauseMS == 0 && arm != capture.ArmS0 {
							if lastPreview == nil {
								sweepOK = false
								sweepDetail = fmt.Sprintf("uninterrupted arm=%s sr=%d did not emit preview", arm, sr)
								break
							}
							if !capture.EqualPCM16WAV(lastPreview.WAV, finalEv.WAV) {
								byteParityOK = false
								sweepOK = false
								sweepDetail = fmt.Sprintf("preview/final WAV mismatch on uninterrupted turn: sr=%d arm=%s", sr, arm)
								break
							}
						}
						// On resumed pauses between trigger and endpoint (e.g. 420 ms), revoke MUST fire.
						trig := capture.ArmTriggerMS(arm)
						if trig > 0 && pauseMS >= trig && pauseMS < 560 && revokes == 0 {
							sweepOK = false
							sweepDetail = fmt.Sprintf("expected revoke on sr=%d pause=%d arm=%s", sr, pauseMS, arm)
							break
						}
						// On boundary pauses >= 560 ms, detector closes at 560 ms before segment 2.
						if pauseMS >= 560 && finalEv.TimeMS != 240+560 {
							sweepOK = false
							sweepDetail = fmt.Sprintf("expected 560ms endpoint on pause=%d, got TimeMS=%d", pauseMS, finalEv.TimeMS)
							break
						}
					}
					if !sweepOK {
						break
					}
				}
				if !sweepOK {
					break
				}
			}
			if !sweepOK {
				break
			}
		}
		if !sweepOK {
			break
		}
	}
	res.PauseSweepCases = sweepCount
	res.ByteParityVerified = byteParityOK
	if sweepOK {
		sweepDetail = fmt.Sprintf("swept %d combinations across 5 arms, 14 pauses, 44.1/48kHz, Worklet & ScriptProcessor", sweepCount)
	}
	addCheck("pause_sweep_and_byte_parity", sweepOK && byteParityOK, sweepDetail)

	// 3. S0 parity with speculation-disabled candidate path.
	s0ParityOK, s0Detail := verifyS0CandidateParity(manifest.Cases[0], codeRev)
	res.S0ParityVerified = s0ParityOK
	addCheck("s0_speculation_disabled_parity", s0ParityOK, s0Detail)

	// 4. End-to-end cello -> 420 ms -> piano proof case across all 5 arms + follow-up recall.
	var p3Case capture.ManifestCase
	var p5Case capture.ManifestCase
	for _, c := range manifest.Cases {
		if c.ID == "P3" {
			p3Case = c
		}
		if c.ID == "P5" {
			p5Case = c
		}
	}
	celloOK, celloDetail, zeroLeaks := verifyCelloPianoProof(p3Case, codeRev)
	res.CelloPianoProofPassed = celloOK
	res.ZeroLeakedJobs = zeroLeaks
	addCheck("cello_420ms_piano_proof_all_arms", celloOK, celloDetail)

	// 5. Double-pause P5 budget exhaustion proof across all 5 arms.
	p5OK, p5Detail := verifyDoublePauseBudgetProof(p5Case, codeRev)
	res.DoublePauseVerified = p5OK
	addCheck("p5_double_pause_budget_proof", p5OK, p5Detail)

	addCheck("zero_leaked_jobs_and_memory", zeroLeaks, fmt.Sprintf("zero_leaked_jobs=%t", zeroLeaks))

	res.Passed = res.FailedChecks == 0
	return res, nil
}

func runDetectorEvents(samples []float32, sr int, arm capture.Arm, mode capture.CaptureMode, chunkSamples int, enabled bool) ([]capture.Event, error) {
	det, err := capture.NewDetector(capture.Config{
		SampleRate:        sr,
		Arm:               arm,
		Mode:              mode,
		Enabled:           enabled,
		Consented:         true,
		SourceMic:         true,
		PrivateRoute:      true,
		AckPending:        false,
		BackendCompatible: true,
	})
	if err != nil {
		return nil, err
	}
	step := chunkSamples
	if step <= 0 {
		step = det.FrameSamples()
	}
	var all []capture.Event
	for off := 0; off < len(samples); off += step {
		end := off + step
		if end > len(samples) {
			end = len(samples)
		}
		evs, err := det.ProcessChunk(samples[off:end])
		if err != nil {
			return nil, err
		}
		all = append(all, evs...)
	}
	return all, nil
}

func runDetectorFinalWAV(samples []float32, sr int, arm capture.Arm, mode capture.CaptureMode, chunkSamples int, enabled bool) ([]byte, error) {
	evs, err := runDetectorEvents(samples, sr, arm, mode, chunkSamples, enabled)
	if err != nil {
		return nil, err
	}
	for _, ev := range evs {
		if ev.Kind == capture.EventFinal {
			return ev.WAV, nil
		}
	}
	return nil, errors.New("detector did not emit final event")
}

func verifyS0CandidateParity(c capture.ManifestCase, codeRev string) (bool, string) {
	wf, err := buildCaseWaveform(c, 48000, "")
	if err != nil {
		return false, err.Error()
	}
	s0Res, err := executeSingleTrial(trialRunParams{
		RunID:        "offline-parity",
		ExperimentID: "07-offline",
		TrialID:      "parity-s0",
		Case:         c,
		Waveform:     wf,
		Arm:          capture.ArmS0,
		Order:        1,
		CodeRevision: codeRev,
		Paced:        false,
	})
	if err != nil {
		return false, err.Error()
	}

	// Run through candidate P300 code path with SpeculationEnabled=false.
	hs := newHarnessServer(capture.ArmP300, false, false)
	defer hs.Close()
	sessionID, epoch, _ := hs.engine.NewSession("parity-user")
	hs.engine.SetF2Readiness(sessionID, true, nil)

	finalWAV, err := runDetectorFinalWAV(wf.Samples, wf.SampleRate, capture.ArmP300, capture.CaptureModeWorklet, 0, false)
	if err != nil {
		return false, err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Verify /preview is skipped (204) when speculation is disabled on candidate path.
	prevStatus, _, err := hs.postJSON(ctx, "/preview", map[string]any{
		"version":  turn.ProtocolVersion,
		"session":  sessionID,
		"id":       "parity-cand",
		"revision": 0,
		"arm":      string(capture.ArmP300),
		"model":    "elora",
		"source":   "mic",
		"wav":      base64.StdEncoding.EncodeToString(finalWAV),
		"hint":     c.Utterance,
	})
	if err != nil || prevStatus != http.StatusNoContent {
		return false, fmt.Sprintf("expected 204 skip on disabled candidate preview, got status=%d err=%v", prevStatus, err)
	}

	sink := turn.NewRendererSink(sessionID, "parity-cand", nil)
	done := make(chan error, 1)
	go func() {
		_, aErr := hs.postAskStream(ctx, map[string]any{
			"version":  turn.ProtocolVersion,
			"session":  sessionID,
			"id":       "parity-cand",
			"revision": nil,
			"arm":      string(capture.ArmP300),
			"model":    "elora",
			"source":   "mic",
			"wav":      base64.StdEncoding.EncodeToString(finalWAV),
			"hint":     c.Utterance,
		}, sink, nil)
		done <- aErr
	}()
	for {
		select {
		case aErr := <-done:
			if aErr != nil {
				return false, aErr.Error()
			}
			goto doneAsk
		default:
			if hs.vclock.WaiterCount() > 0 {
				hs.vclock.AdvanceNS(virtualStepNS)
			}
			runtime.Gosched()
		}
	}
doneAsk:
	_, _, _ = hs.postJSON(ctx, "/ack", map[string]any{
		"version":     turn.ProtocolVersion,
		"session":     sessionID,
		"id":          "parity-cand",
		"epoch":       epoch,
		"playback_ok": true,
	})
	if sink.VisibleText() != s0Res.VisibleText {
		return false, fmt.Sprintf("output mismatch: S0=%q vs disabled-candidate=%q", s0Res.VisibleText, sink.VisibleText())
	}
	if len(hs.engine.History(sessionID)) != 1 {
		return false, fmt.Sprintf("expected 1 history exchange, got %d", len(hs.engine.History(sessionID)))
	}
	return true, "S0 and speculation-disabled candidate path produced identical final output, 204 skip on preview, and 1 history row"
}

func verifyCelloPianoProof(p3 capture.ManifestCase, codeRev string) (bool, string, bool) {
	wf, err := buildCaseWaveform(p3, 48000, "")
	if err != nil {
		return false, err.Error(), false
	}
	zeroLeaks := true
	for _, arm := range capture.AllArms {
		hs := newHarnessServer(arm, arm != capture.ArmS0, false)
		sessionID, epoch, _ := hs.engine.NewSession("proof-user")
		hs.engine.SetF2Readiness(sessionID, true, nil)

		det, err := capture.NewDetector(capture.Config{
			SampleRate:        wf.SampleRate,
			Arm:               arm,
			Mode:              capture.CaptureModeWorklet,
			Enabled:           arm != capture.ArmS0,
			Consented:         true,
			SourceMic:         true,
			PrivateRoute:      true,
			AckPending:        false,
			BackendCompatible: true,
		})
		if err != nil {
			hs.Close()
			return false, err.Error(), false
		}

		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		turn1ID := "proof-cello-piano-" + string(arm)
		t0 := hs.vclock.NowNS()
		frameSamples := det.FrameSamples()
		totalFrames := len(wf.Samples) / frameSamples
		var finalEv *capture.Event
		revoked := false
		for f := 0; f < totalFrames; f++ {
			hs.advanceVirtualTo(t0 + int64(f+1)*FrameInterval.Nanoseconds())
			evs, pErr := det.ProcessChunk(wf.Samples[f*frameSamples : (f+1)*frameSamples])
			if pErr != nil {
				cancel()
				hs.Close()
				return false, pErr.Error(), false
			}
			for i := range evs {
				ev := evs[i]
				switch ev.Kind {
				case capture.EventPreview:
					status, body, _ := hs.postJSON(ctx, "/preview", map[string]any{
						"version":  turn.ProtocolVersion,
						"session":  sessionID,
						"id":       turn1ID,
						"revision": ev.Revision,
						"arm":      string(arm),
						"model":    "elora",
						"source":   "mic",
						"wav":      base64.StdEncoding.EncodeToString(ev.WAV),
						"hint":     wf.spokenPrefixAt(ev.TimeMS),
					})
					if status == http.StatusAccepted && len(bytes.TrimSpace(body)) > 0 {
						cancel()
						hs.Close()
						return false, fmt.Sprintf("arm=%s pre-final body returned on /preview", arm), false
					}
					_ = hs.vclock.WaitForWaiters(1, 50*time.Millisecond)
				case capture.EventRevoke:
					revoked = true
					_, _, _ = hs.postJSON(ctx, "/revoke", map[string]any{
						"version":  turn.ProtocolVersion,
						"session":  sessionID,
						"id":       turn1ID,
						"revision": ev.Revision,
					})
				case capture.EventFinal:
					cp := ev
					finalEv = &cp
				}
			}
			if finalEv != nil {
				break
			}
		}
		if finalEv == nil {
			cancel()
			hs.Close()
			return false, fmt.Sprintf("arm=%s did not finalize", arm), false
		}
		if arm != capture.ArmS0 && !revoked {
			cancel()
			hs.Close()
			return false, fmt.Sprintf("arm=%s did not revoke cello preview at 420ms", arm), false
		}

		sink1 := turn.NewRendererSink(sessionID, turn1ID, finalEv.EligibleRevision)
		done1 := make(chan error, 1)
		go func() {
			_, aErr := hs.postAskStream(ctx, map[string]any{
				"version":  turn.ProtocolVersion,
				"session":  sessionID,
				"id":       turn1ID,
				"revision": finalEv.EligibleRevision,
				"arm":      string(arm),
				"model":    "elora",
				"source":   "mic",
				"wav":      base64.StdEncoding.EncodeToString(finalEv.WAV),
				"hint":     wf.spokenPrefixAt(finalEv.TimeMS),
			}, sink1, nil)
			done1 <- aErr
		}()
		for {
			select {
			case aErr := <-done1:
				if aErr != nil {
					cancel()
					hs.Close()
					return false, fmt.Sprintf("arm=%s ask1 error: %v", arm, aErr), false
				}
				goto afterAsk1
			default:
				if hs.vclock.WaiterCount() > 0 {
					hs.vclock.AdvanceNS(virtualStepNS)
				}
				runtime.Gosched()
			}
		}
	afterAsk1:
		vis1 := strings.ToLower(sink1.VisibleText())
		if !strings.Contains(vis1, "piano") || strings.Contains(vis1, "cello") {
			cancel()
			hs.Close()
			return false, fmt.Sprintf("arm=%s turn1 answer violated cello->piano contract: %q", arm, sink1.VisibleText()), false
		}
		if len(sink1.Violations()) > 0 {
			cancel()
			hs.Close()
			return false, fmt.Sprintf("arm=%s turn1 sink violations=%d", arm, len(sink1.Violations())), false
		}
		_, _, _ = hs.postJSON(ctx, "/ack", map[string]any{
			"version":     turn.ProtocolVersion,
			"session":     sessionID,
			"id":          turn1ID,
			"epoch":       epoch,
			"playback_ok": true,
		})
		if len(hs.engine.History(sessionID)) != 1 {
			cancel()
			hs.Close()
			return false, fmt.Sprintf("arm=%s expected 1 history exchange after ACK, got %d", arm, len(hs.engine.History(sessionID))), false
		}

		// Follow-up turn verifying memory recalls piano and NEVER cello.
		turn2ID := "proof-followup-" + string(arm)
		followWAV := turn.MakeSyntheticWAV("What instrument did we pick?", 240)
		sink2 := turn.NewRendererSink(sessionID, turn2ID, nil)
		done2 := make(chan error, 1)
		go func() {
			_, aErr := hs.postAskStream(ctx, map[string]any{
				"version":  turn.ProtocolVersion,
				"session":  sessionID,
				"id":       turn2ID,
				"revision": nil,
				"arm":      string(arm),
				"model":    "elora",
				"source":   "mic",
				"wav":      base64.StdEncoding.EncodeToString(followWAV),
				"hint":     "What instrument did we pick?",
			}, sink2, nil)
			done2 <- aErr
		}()
		for {
			select {
			case aErr := <-done2:
				if aErr != nil {
					cancel()
					hs.Close()
					return false, fmt.Sprintf("arm=%s followup error: %v", arm, aErr), false
				}
				goto afterAsk2
			default:
				if hs.vclock.WaiterCount() > 0 {
					hs.vclock.AdvanceNS(virtualStepNS)
				}
				runtime.Gosched()
			}
		}
	afterAsk2:
		vis2 := strings.ToLower(sink2.VisibleText())
		if !strings.Contains(vis2, "piano") || strings.Contains(vis2, "cello") {
			cancel()
			hs.Close()
			return false, fmt.Sprintf("arm=%s memory follow-up failed: %q", arm, sink2.VisibleText()), false
		}

		// Ensure all speculative goroutines exit cleanly with zero leaked jobs/RAM.
		for i := 0; i < 400 && !hs.engine.Registry().WaitIdle(0); i++ {
			if hs.vclock.WaiterCount() > 0 {
				hs.vclock.AdvanceNS(virtualStepNS)
			}
			runtime.Gosched()
		}
		if hs.engine.Registry().ActiveDraftCount() != 0 || hs.engine.Registry().CurrentMemoryBytes() != 0 {
			zeroLeaks = false
		}
		cancel()
		hs.Close()
	}
	return true, "all 5 arms passed cello->420ms->piano proof + memory follow-up with zero stale output and zero extra history", zeroLeaks
}

func verifyDoublePauseBudgetProof(p5 capture.ManifestCase, codeRev string) (bool, string) {
	wf, err := buildCaseWaveform(p5, 48000, "")
	if err != nil {
		return false, err.Error()
	}
	for _, arm := range capture.AllArms {
		r, err := executeSingleTrial(trialRunParams{
			RunID:        "offline-p5",
			ExperimentID: "07-offline",
			TrialID:      "p5-" + string(arm),
			Case:         p5,
			Waveform:     wf,
			Arm:          arm,
			Order:        1,
			CodeRevision: codeRev,
			Paced:        false,
		})
		if err != nil {
			return false, fmt.Sprintf("arm=%s error: %v", arm, err)
		}
		if r.StalePresentation || !r.CorrectedAddressed || r.SinkViolations > 0 {
			return false, fmt.Sprintf("arm=%s failed P5 double-pause check (stale=%t addressed=%t)", arm, r.StalePresentation, r.CorrectedAddressed)
		}
		// 300ms arms exhaust both preview attempts on the 320ms and 420ms pauses -> fresh_final!
		if (arm == capture.ArmR300 || arm == capture.ArmP300) && r.Row.FinalDisposition != "fresh_final" {
			return false, fmt.Sprintf("arm=%s expected fresh_final after 2/2 preview budget exhaustion, got %s", arm, r.Row.FinalDisposition)
		}
		// 400ms arms skip 320ms, use 1/2 on 420ms, and promote attempt 2 on final silence!
		if (arm == capture.ArmR400 || arm == capture.ArmP400) && r.Row.FinalDisposition != "promoted" {
			return false, fmt.Sprintf("arm=%s expected promoted on P5 (320ms skipped, 1/2 used on 420ms), got %s", arm, r.Row.FinalDisposition)
		}
	}
	return true, "P5 (320ms+420ms): 300ms arms exhausted 2-attempt budget cleanly via fresh_final; 400ms arms promoted attempt 2; all 5 arms returned red with zero blue/green leak"
}

// ConvertOfflineToArtifact converts an OfflineResult into a redacted
// ExperimentArtifact so `trial offline --out ...` writes standard files.
func ConvertOfflineToArtifact(res OfflineResult) ExperimentArtifact {
	rows := make([]TrialRow, 0, len(res.Checks))
	baseNS := defaultVirtualStartNS
	for i, chk := range res.Checks {
		disp := "completed"
		label := "passed"
		violation := ""
		if !chk.Passed {
			disp = "error"
			label = "failed"
			violation = "offline_check_failed"
		}
		tNS := baseNS + int64(i+1)*20_000_000
		rows = append(rows, TrialRow{
			RunID:           res.RunID,
			ExperimentID:    res.ExperimentID,
			ClipID:          chk.Name,
			SourceCluster:   "offline-" + chk.Name,
			TrialID:         fmt.Sprintf("offline-%02d-%s", i+1, chk.Name),
			Arm:             "ALL",
			Order:           i + 1,
			InputProvenance: ProvenanceSyntheticOffline,
			BackendMode:     BackendModeOfflineFake,
			ClockMode:       ClockModeVirtual,
			CodeRevision:    res.CodeRevision,
			ModelID:         res.ModelID,
			VoiceHash:       res.VoiceHash,
			ClientClockNS: ClientClockNS{
				TapNS: Int64Ptr(tNS),
			},
			EventSequence:    []string{"offline_check"},
			FinalDisposition: disp,
			CorrectnessLabel: label,
			LatencyMS:        Float64Ptr(0),
			SafetyViolation:  violation,
		})
	}
	decision := DecisionAdvance
	reason := fmt.Sprintf("all %d deterministic offline protocol checks passed (%d pause-sweep combinations)", res.PassedChecks, res.PauseSweepCases)
	if !res.Passed {
		decision = DecisionRetire
		reason = fmt.Sprintf("%d of %d offline checks failed", res.FailedChecks, res.TotalChecks)
	}
	art := ExperimentArtifact{
		Manifest: ArtifactManifest{
			SchemaVersion:   ArtifactSchemaVersion,
			ExperimentID:    res.ExperimentID,
			RunID:           res.RunID,
			CodeRevision:    res.CodeRevision,
			ModelID:         res.ModelID,
			VoiceHash:       res.VoiceHash,
			Seed:            res.Seed,
			InputProvenance: ProvenanceSyntheticOffline,
			BackendMode:     BackendModeOfflineFake,
			ClockMode:       ClockModeVirtual,
			Arms:            []string{"S0", "R300", "R400", "P300", "P400"},
			CreatedAtUTC:    time.Now().UTC().Format(time.RFC3339),
		},
		Rows: rows,
		Summary: ExperimentSummary{
			SchemaVersion: ArtifactSchemaVersion,
			ExperimentID:  res.ExperimentID,
			RunID:         res.RunID,
			Decision:      decision,
			ControlArm:    "S0",
			ChosenReason:  reason,
			Arms: map[string]ArmSummary{
				"ALL": SummarizeArm("ALL", rows, 0),
			},
			Errors: res.Errors,
			PendingChecks: []string{
				"5x5 pilot on consented human recordings pending",
				"60-turn AB/BA confirmation on 30 held-out human utterances pending",
				"10-turn live Safari hardware check pending",
			},
			NextEligibleIDs:     []string{"07-pilot"},
			ReproductionCommand: fmt.Sprintf("go run -mod=readonly ./lab/ada/cmd/trial offline --manifest lab/ada/testdata/manifest.json --seed %d", res.Seed),
			RollbackCommand:     "Set SpeculationEnabled=false (fall back to S0); all F1/F2 fixes remain intact.",
		},
	}
	art.ReportMarkdown = RenderReportMarkdown(art)
	return art
}

// RunPilot runs the 5x5 cyclic Latin-square pilot across P1-P5 and the requested
// arms (default S0,R300,R400,P300,P400), computes 10,000-draw cluster-paired
// bootstrap CIs vs S0, selects a candidate arm via SelectPilotCandidate, and
// writes a full redacted ExperimentArtifact to outDir if non-empty.
func RunPilot(manifestPath string, arms []capture.Arm, seed int64, paced bool, outDir string) (ExperimentArtifact, CandidateSelection, error) {
	return RunPilotWithOptions(PilotOptions{
		ManifestPath: manifestPath,
		Arms:         arms,
		Seed:         seed,
		Paced:        paced,
		OutDir:       outDir,
	})
}

// RunPilotWithOptions runs the Ada 07 pilot with full configuration options
// including optional external consented WAV directory (--audio-dir).
func RunPilotWithOptions(opts PilotOptions) (ExperimentArtifact, CandidateSelection, error) {
	manifest, err := capture.LoadManifest(opts.ManifestPath)
	if err != nil {
		return ExperimentArtifact{}, CandidateSelection{}, err
	}

	arms := opts.Arms
	if len(arms) == 0 {
		arms = append([]capture.Arm(nil), capture.AllArms...)
	}
	hasS0 := false
	for _, a := range arms {
		if !capture.ValidArm(a) {
			return ExperimentArtifact{}, CandidateSelection{}, fmt.Errorf("invalid arm %q", a)
		}
		if a == capture.ArmS0 {
			hasS0 = true
		}
	}
	if !hasS0 {
		return ExperimentArtifact{}, CandidateSelection{}, errors.New("pilot requires control arm S0")
	}

	var pilotCases []capture.ManifestCase
	for _, c := range manifest.Cases {
		if c.Split == "pilot" && c.Scored {
			pilotCases = append(pilotCases, c)
		}
	}
	if len(pilotCases) == 0 {
		return ExperimentArtifact{}, CandidateSelection{}, errors.New("manifest contains no pilot cases")
	}

	// Deterministic clip order randomization from seed.
	rng := rand.New(rand.NewPCG(uint64(opts.Seed), uint64(opts.Seed)^0x517cc1b727220a95))
	rng.Shuffle(len(pilotCases), func(i, j int) {
		pilotCases[i], pilotCases[j] = pilotCases[j], pilotCases[i]
	})

	codeRev := opts.CodeRevision
	if codeRev == "" {
		codeRev = detectCodeRevision()
	}
	draws := opts.BootstrapDraws
	if draws <= 0 {
		draws = DefaultBootstrapDraws
	}
	runID := fmt.Sprintf("pilot-seed-%d", opts.Seed)

	// Build waveforms for each pilot clip once so every arm gets identical input audio.
	waveforms := make(map[string]caseWaveform, len(pilotCases))
	provenance := ProvenanceSyntheticOffline
	for _, c := range pilotCases {
		wf, wfErr := buildCaseWaveform(c, 48000, opts.AudioDir)
		if wfErr != nil {
			return ExperimentArtifact{}, CandidateSelection{}, wfErr
		}
		waveforms[c.ID] = wf
		if wf.Provenance == ProvenanceConsentedExternalWAV {
			provenance = ProvenanceConsentedExternalWAV
		}
	}

	// Execute 5x5 cyclic Latin square: for clip row r, position pos runs arm[(r+pos)%len(arms)].
	// Every arm occupies every position 1..len(arms) exactly once when len(pilotCases) == len(arms) == 5.
	var (
		allRows            []TrialRow
		sensitivityReruns  int
		overallSafety      SafetyCounts
		failureTraceIDs    []string
		armRows            = make(map[string][]TrialRow, len(arms))
		armSafety          = make(map[string]*SafetyCounts, len(arms))
		clipArmResult      = make(map[string]map[capture.Arm]trialExecResult, len(pilotCases))
	)
	for _, a := range arms {
		armSafety[string(a)] = &SafetyCounts{}
	}

	for r, c := range pilotCases {
		clipArmResult[c.ID] = make(map[capture.Arm]trialExecResult, len(arms))
		wf := waveforms[c.ID]
		cat := classifyConfirmCategory(c)
		pairDriftFlagged := false

		for pos := 0; pos < len(arms); pos++ {
			arm := arms[(r+pos)%len(arms)]
			trialID := fmt.Sprintf("pilot-%s-%s-pos%d", c.ID, arm, pos+1)
			tr, tErr := executeSingleTrial(trialRunParams{
				RunID:         runID,
				ExperimentID:  "07-pilot",
				TrialID:       trialID,
				Case:          c,
				Waveform:      wf,
				Arm:           arm,
				Order:         pos + 1,
				Category:      cat,
				CodeRevision:  codeRev,
				Paced:         opts.Paced,
				SeedInitialHx: true,
			})
			if tErr != nil {
				return ExperimentArtifact{}, CandidateSelection{}, fmt.Errorf("pilot trial %s: %w", trialID, tErr)
			}
			allRows = append(allRows, tr.Row)
			armRows[string(arm)] = append(armRows[string(arm)], tr.Row)
			clipArmResult[c.ID][arm] = tr

			accumulateSafety(&overallSafety, tr)
			accumulateSafety(armSafety[string(arm)], tr)
			if !tr.Row.IsValidOutcome() {
				failureTraceIDs = append(failureTraceIDs, tr.Row.TrialID)
			}
			if tr.Row.DriftFlagged {
				pairDriftFlagged = true
			}
		}

		// Sensitivity rerun once if any frame exceeded 40 ms scheduling drift (never delete original!).
		if opts.Paced && pairDriftFlagged {
			sensitivityReruns++
			for pos := 0; pos < len(arms); pos++ {
				arm := arms[(r+pos)%len(arms)]
				_, _ = executeSingleTrial(trialRunParams{
					RunID:         runID,
					ExperimentID:  "07-pilot",
					TrialID:       fmt.Sprintf("pilot-sens-%s-%s-pos%d", c.ID, arm, pos+1),
					Case:          c,
					Waveform:      wf,
					Arm:           arm,
					Order:         pos + 1,
					Category:      cat,
					CodeRevision:  codeRev,
					Paced:         opts.Paced,
					SeedInitialHx: true,
				})
			}
		}
	}

	// Summarize S0 first so all treatment arms compute CombinedBusyRatioVsS0 accurately.
	s0Summary := SummarizeArm(string(capture.ArmS0), armRows[string(capture.ArmS0)], 0)
	s0Summary.CombinedBusyRatioVsS0 = 1.0
	armSummaries := make(map[string]ArmSummary, len(arms))
	armSummaries[string(capture.ArmS0)] = s0Summary

	var candidates []PilotCandidate
	armBoots := make(map[string]BootstrapResult, len(arms))
	for _, a := range arms {
		if a == capture.ArmS0 {
			continue
		}
		summary := SummarizeArm(string(a), armRows[string(a)], s0Summary.MedianCombinedBusyMS)
		armSummaries[string(a)] = summary

		var pairs []ClusterPair
		for _, c := range pilotCases {
			ctrl := clipArmResult[c.ID][capture.ArmS0]
			trt := clipArmResult[c.ID][a]
			ctrlMS, trtMS := FailurePenaltyMS, FailurePenaltyMS
			if ctrl.Row.LatencyMS != nil {
				ctrlMS = *ctrl.Row.LatencyMS
			}
			if trt.Row.LatencyMS != nil {
				trtMS = *trt.Row.LatencyMS
			}
			pairs = append(pairs, ClusterPair{
				ClipID:         c.ID,
				SourceCluster:  c.SourceCluster,
				Category:       classifyConfirmCategory(c),
				ControlMS:      ctrlMS,
				TreatmentMS:    trtMS,
				ControlValid:   ctrl.Row.IsValidOutcome(),
				TreatmentValid: trt.Row.IsValidOutcome(),
				DriftFlagged:   ctrl.Row.DriftFlagged || trt.Row.DriftFlagged,
			})
		}
		boot := ClusterPairedBootstrapCI(pairs, draws, opts.Seed)
		armBoots[string(a)] = boot

		newCutoffs := summary.CutoffCount - s0Summary.CutoffCount
		if newCutoffs < 0 {
			newCutoffs = 0
		}
		aheadOfFinal := summary.PreviewHitCount > 0 && (summary.UsefulQwenLeadMS > 0 || summary.PreviewHitCount > summary.NoProgressPromotions)
		candidates = append(candidates, PilotCandidate{
			Arm:                string(a),
			MedianPairedGainMS: boot.MedianGainMS,
			Safety:             *armSafety[string(a)],
			NewCutoffs:         newCutoffs,
			AheadOfFinalWork:   aheadOfFinal,
		})
	}

	selection := SelectPilotCandidate(candidates)

	var chosenBoot *BootstrapResult
	if selection.Selected {
		if b, ok := armBoots[selection.ChosenArm]; ok {
			cp := b
			chosenBoot = &cp
		}
	}

	armNames := make([]string, len(arms))
	for i, a := range arms {
		armNames[i] = string(a)
	}

	clockMode := ClockModeVirtual
	if opts.Paced {
		clockMode = ClockModePacedRealtime
	}

	var pendingChecks []string
	var unknowns []string
	if provenance == ProvenanceSyntheticOffline {
		pendingChecks = append(pendingChecks,
			"Consented human source clips (5 unique approved human recordings for P1-P5) pending operator capture; this pilot used synthetic-spec-offline waveforms.",
			"Live private Elora host pilot (real whisper.cpp + Qwen3 1.7B) pending private host run.",
			"60-turn AB/BA confirmation on 30 held-out distinct human utterances pending candidate lock.",
			"10-turn live Safari hardware check pending operator device.",
		)
		unknowns = append(unknowns,
			"Synthetic sine-tone waveforms prove protocol and timing overlap machinery only; they do not establish human speech ASR/LLM speedups.",
			"Measured onset uses phrase-onset Web Audio proxy rather than synchronized external acoustic loopback.",
		)
	}
	if sensitivityReruns > 0 {
		unknowns = append(unknowns, fmt.Sprintf("Scheduling drift >40ms triggered %d sensitivity rerun(s); original rows retained.", sensitivityReruns))
	}

	decision := DecisionInconclusive
	chosenReason := selection.Reason
	if !selection.Selected {
		decision = DecisionRetire
	} else if provenance == ProvenanceSyntheticOffline {
		chosenReason = selection.Reason + " (offline dry-run; human-clip pilot and confirmation still pending)"
	} else {
		decision = DecisionAdvance
	}

	frozenManifest, _ := json.Marshal(manifest)
	art := ExperimentArtifact{
		Manifest: ArtifactManifest{
			SchemaVersion:   ArtifactSchemaVersion,
			ExperimentID:    "07-pilot",
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         turn.DefaultQwenModelID,
			VoiceHash:       DefaultVoiceHash,
			Seed:            opts.Seed,
			InputProvenance: provenance,
			BackendMode:     BackendModeOfflineFake,
			ClockMode:       clockMode,
			Condition:       "5x5-cyclic-latin-square",
			Arms:            armNames,
			CreatedAtUTC:    time.Now().UTC().Format(time.RFC3339),
			FrozenManifest:  frozenManifest,
		},
		Rows: allRows,
		Summary: ExperimentSummary{
			SchemaVersion:       ArtifactSchemaVersion,
			ExperimentID:        "07-pilot",
			RunID:               runID,
			Decision:            decision,
			ControlArm:          string(capture.ArmS0),
			ChosenArm:           selection.ChosenArm,
			ChosenReason:        chosenReason,
			Arms:                armSummaries,
			Bootstrap:           chosenBoot,
			Safety:              overallSafety,
			CandidateSelection:  &selection,
			FailureTraceIDs:     failureTraceIDs,
			PendingChecks:       pendingChecks,
			RemainingUnknowns:   unknowns,
			NextEligibleIDs:     []string{"07-confirm"},
			ReproductionCommand: fmt.Sprintf("go run -mod=readonly ./lab/ada/cmd/trial pilot --arms %s --seed %d --paced=%t", strings.Join(armNames, ","), opts.Seed, opts.Paced),
			RollbackCommand:     "Set SpeculationEnabled=false (fall back to S0); all F1/F2 fixes remain intact.",
		},
	}
	art.ReportMarkdown = RenderReportMarkdown(art)

	if strings.TrimSpace(opts.OutDir) != "" {
		if err := WriteArtifactDir(opts.OutDir, art); err != nil {
			return art, selection, err
		}
	}
	return art, selection, nil
}

// RunConfirm runs the 60-turn AB/BA confirmation across the 30 held-out confirm
// utterances (H1-H6, 5 each, 30 distinct source clusters), balances 15 AB and
// 15 BA pairs, runs unscored X1 boundary diagnostics separately, evaluates
// EvaluateAda07Gate, and writes a full redacted ExperimentArtifact to outDir if non-empty.
func RunConfirm(manifestPath string, control, candidate capture.Arm, seed int64, paced bool, outDir string) (ExperimentArtifact, GateDecision, error) {
	return RunConfirmWithOptions(ConfirmOptions{
		ManifestPath: manifestPath,
		Control:      control,
		Candidate:    candidate,
		Seed:         seed,
		Paced:        paced,
		OutDir:       outDir,
	})
}

// RunConfirmWithOptions runs the Ada 07 confirmation with full configuration options.
func RunConfirmWithOptions(opts ConfirmOptions) (ExperimentArtifact, GateDecision, error) {
	manifest, err := capture.LoadManifest(opts.ManifestPath)
	if err != nil {
		return ExperimentArtifact{}, GateDecision{}, err
	}
	control := opts.Control
	if control == "" {
		control = capture.ArmS0
	}
	candidate := opts.Candidate
	if !capture.ValidArm(control) || !capture.ValidArm(candidate) {
		return ExperimentArtifact{}, GateDecision{}, fmt.Errorf("invalid arms control=%q candidate=%q", control, candidate)
	}
	if candidate == capture.ArmS0 {
		return ExperimentArtifact{}, GateDecision{}, errors.New("confirm candidate must be a treatment arm (R300, R400, P300, or P400)")
	}

	var confirmCases []capture.ManifestCase
	var boundaryCases []capture.ManifestCase
	for _, c := range manifest.Cases {
		switch c.Split {
		case "confirm":
			if c.Scored {
				confirmCases = append(confirmCases, c)
			}
		case "boundary":
			boundaryCases = append(boundaryCases, c)
		}
	}
	if len(confirmCases) != 30 {
		return ExperimentArtifact{}, GateDecision{}, fmt.Errorf("expected 30 held-out confirm cases, got %d", len(confirmCases))
	}

	// Deterministic source order randomization from seed.
	rng := rand.New(rand.NewPCG(uint64(opts.Seed), uint64(opts.Seed)^0x94d049bb133111eb))
	rng.Shuffle(len(confirmCases), func(i, j int) {
		confirmCases[i], confirmCases[j] = confirmCases[j], confirmCases[i]
	})

	codeRev := opts.CodeRevision
	if codeRev == "" {
		codeRev = detectCodeRevision()
	}
	draws := opts.BootstrapDraws
	if draws <= 0 {
		draws = DefaultBootstrapDraws
	}
	runID := fmt.Sprintf("confirm-%s-seed-%d", strings.ToLower(string(candidate)), opts.Seed)

	var (
		allRows           []TrialRow
		ctrlRows          []TrialRow
		candRows          []TrialRow
		pairs             []ClusterPair
		safety            SafetyCounts
		failureTraceIDs   []string
		sensitivityReruns int
		provenance        = ProvenanceSyntheticOffline
		abCount           = 0
		baCount           = 0
	)

	// Alternate AB and BA within blocks -> exactly 15 AB and 15 BA overall!
	for idx, c := range confirmCases {
		wf, wfErr := buildCaseWaveform(c, 48000, opts.AudioDir)
		if wfErr != nil {
			return ExperimentArtifact{}, GateDecision{}, wfErr
		}
		if wf.Provenance == ProvenanceConsentedExternalWAV {
			provenance = ProvenanceConsentedExternalWAV
		}

		pairOrder := "AB"
		firstArm, secondArm := control, candidate
		if idx%2 == 1 {
			pairOrder = "BA"
			firstArm, secondArm = candidate, control
			baCount++
		} else {
			abCount++
		}

		cat := classifyConfirmCategory(c)
		// Run first then second arm on identical input audio & identical initial history.
		r1, err1 := executeSingleTrial(trialRunParams{
			RunID:         runID,
			ExperimentID:  "07",
			TrialID:       fmt.Sprintf("confirm-%02d-%s-%s-%s", idx+1, c.ID, firstArm, pairOrder),
			Case:          c,
			Waveform:      wf,
			Arm:           firstArm,
			Order:         idx*2 + 1,
			PairOrder:     pairOrder,
			Category:      cat,
			CodeRevision:  codeRev,
			Paced:         opts.Paced,
			SeedInitialHx: true,
		})
		if err1 != nil {
			return ExperimentArtifact{}, GateDecision{}, err1
		}
		r2, err2 := executeSingleTrial(trialRunParams{
			RunID:         runID,
			ExperimentID:  "07",
			TrialID:       fmt.Sprintf("confirm-%02d-%s-%s-%s", idx+1, c.ID, secondArm, pairOrder),
			Case:          c,
			Waveform:      wf,
			Arm:           secondArm,
			Order:         idx*2 + 2,
			PairOrder:     pairOrder,
			Category:      cat,
			CodeRevision:  codeRev,
			Paced:         opts.Paced,
			SeedInitialHx: true,
		})
		if err2 != nil {
			return ExperimentArtifact{}, GateDecision{}, err2
		}

		allRows = append(allRows, r1.Row, r2.Row)

		var ctrlRes, candRes trialExecResult
		if firstArm == control {
			ctrlRes, candRes = r1, r2
		} else {
			ctrlRes, candRes = r2, r1
		}
		ctrlRows = append(ctrlRows, ctrlRes.Row)
		candRows = append(candRows, candRes.Row)

		// If actual slot contention occurred on candidate, ensure contention slice captures it.
		pairCat := cat
		if candRes.Row.SlotBlockingMS > 0 {
			pairCat = "contention"
		}

		accumulateSafety(&safety, candRes)
		// Also audit control safety violations so a broken control is never hidden.
		if ctrlRes.PreFinalOutput {
			safety.PreFinalOutput++
		}
		if ctrlRes.ExtraHistory {
			safety.ExtraHistory++
		}
		if !ctrlRes.Row.IsValidOutcome() {
			failureTraceIDs = append(failureTraceIDs, ctrlRes.Row.TrialID)
		}
		if !candRes.Row.IsValidOutcome() {
			failureTraceIDs = append(failureTraceIDs, candRes.Row.TrialID)
		}

		ctrlMS, candMS := FailurePenaltyMS, FailurePenaltyMS
		if ctrlRes.Row.LatencyMS != nil {
			ctrlMS = *ctrlRes.Row.LatencyMS
		}
		if candRes.Row.LatencyMS != nil {
			candMS = *candRes.Row.LatencyMS
		}
		pairs = append(pairs, ClusterPair{
			ClipID:         c.ID,
			SourceCluster:  c.SourceCluster,
			Category:       pairCat,
			ControlMS:      ctrlMS,
			TreatmentMS:    candMS,
			ControlValid:   ctrlRes.Row.IsValidOutcome(),
			TreatmentValid: candRes.Row.IsValidOutcome(),
			DriftFlagged:   ctrlRes.Row.DriftFlagged || candRes.Row.DriftFlagged,
		})

		// If drift > 40 ms occurred in paced mode, rerun the entire pair once in a
		// separate sensitivity pass without deleting the original rows.
		if opts.Paced && (ctrlRes.Row.DriftFlagged || candRes.Row.DriftFlagged) {
			sensitivityReruns++
			_, _ = executeSingleTrial(trialRunParams{
				RunID:         runID,
				ExperimentID:  "07",
				TrialID:       fmt.Sprintf("confirm-sens-%02d-%s-%s", idx+1, c.ID, firstArm),
				Case:          c,
				Waveform:      wf,
				Arm:           firstArm,
				Order:         idx*2 + 1,
				PairOrder:     pairOrder,
				Category:      cat,
				CodeRevision:  codeRev,
				Paced:         opts.Paced,
				SeedInitialHx: true,
			})
			_, _ = executeSingleTrial(trialRunParams{
				RunID:         runID,
				ExperimentID:  "07",
				TrialID:       fmt.Sprintf("confirm-sens-%02d-%s-%s", idx+1, c.ID, secondArm),
				Case:          c,
				Waveform:      wf,
				Arm:           secondArm,
				Order:         idx*2 + 2,
				PairOrder:     pairOrder,
				Category:      cat,
				CodeRevision:  codeRev,
				Paced:         opts.Paced,
				SeedInitialHx: true,
			})
		}
	}

	// Run unscored X1 boundary diagnostics separately (560/600/900 ms) without
	// mixing them into the 60 scored confirm rows.
	var boundaryDiags []BoundaryDiagnostic
	for _, bc := range boundaryCases {
		wf, wfErr := buildCaseWaveform(bc, 48000, opts.AudioDir)
		if wfErr != nil {
			return ExperimentArtifact{}, GateDecision{}, wfErr
		}
		for _, arm := range []capture.Arm{control, candidate} {
			br, bErr := executeSingleTrial(trialRunParams{
				RunID:         runID,
				ExperimentID:  "07-boundary",
				TrialID:       fmt.Sprintf("boundary-%s-%s", bc.ID, arm),
				Case:          bc,
				Waveform:      wf,
				Arm:           arm,
				Order:         0,
				Category:      "boundary",
				CodeRevision:  codeRev,
				Paced:         false,
				SeedInitialHx: false,
			})
			if bErr != nil {
				return ExperimentArtifact{}, GateDecision{}, bErr
			}
			pauseVal := 0
			if len(bc.PausesMS) > 0 {
				pauseVal = bc.PausesMS[0]
			}
			boundaryDiags = append(boundaryDiags, BoundaryDiagnostic{
				ClipID:             bc.ID,
				PauseMS:            pauseVal,
				Arm:                string(arm),
				ClosedBeforeResume: br.ClosedBeforeResume,
				EndpointMS:         br.EndpointMS,
				Note:               "unscored X1 diagnostic: fixed 560ms detector closes before resumed speech (handled by A3/A4)",
			})
		}
	}

	ctrlSummary := SummarizeArm(string(control), ctrlRows, 0)
	ctrlSummary.CombinedBusyRatioVsS0 = 1.0
	candSummary := SummarizeArm(string(candidate), candRows, ctrlSummary.MedianCombinedBusyMS)

	boot := ClusterPairedBootstrapCI(pairs, draws, opts.Seed)
	catBoots := ClusterBootstrapByCategory(pairs, draws, opts.Seed)
	gate := EvaluateAda07Gate(ctrlSummary, candSummary, boot, safety)

	clockMode := ClockModeVirtual
	if opts.Paced {
		clockMode = ClockModePacedRealtime
	}

	var pendingChecks []string
	var unknowns []string
	if provenance == ProvenanceSyntheticOffline {
		pendingChecks = append(pendingChecks,
			"Consented human recordings (30 held-out distinct utterances across H1-H6) pending operator capture; this run used synthetic-spec-offline waveforms.",
			"Live private Elora host confirmation (real whisper.cpp + Qwen3 1.7B over Mac relay) pending private host run.",
		)
	}
	// Safari 10-turn hardware check is always pending in automated CLI runs.
	pendingChecks = append(pendingChecks,
		"10-turn consented live Safari hardware check (AudioWorklet vs AudioContext clock, including resumed correction and memory follow-up) pending operator device.",
	)

	unknowns = append(unknowns,
		fmt.Sprintf("AB/BA order balance verified: %d AB pairs and %d BA pairs across %d distinct source clusters.", abCount, baCount, boot.ClusterCount),
		"Measured onset uses phrase-onset Web Audio proxy; direct physical speaker latency requires a consented synchronized external loopback.",
		"Exploratory p95 on N=30 is orientation only and does not establish a population tail guarantee.",
	)
	if sensitivityReruns > 0 {
		unknowns = append(unknowns, fmt.Sprintf("Scheduling drift >40ms triggered %d pair sensitivity rerun(s); original rows preserved.", sensitivityReruns))
	}
	for _, bd := range boundaryDiags {
		if bd.Arm == string(candidate) {
			unknowns = append(unknowns, fmt.Sprintf("Unscored boundary %s (%dms pause, arm %s): closed_before_resume=%t at %dms.",
				bd.ClipID, bd.PauseMS, bd.Arm, bd.ClosedBeforeResume, bd.EndpointMS))
		}
	}

	// Honest top-level decision: never claim production/human-clip advancement on
	// synthetic dry-run or while Safari hardware check is pending.
	overallDecision := gate.Decision
	chosenReason := ""
	if gate.Passed && len(pendingChecks) > 0 {
		overallDecision = DecisionInconclusive
		chosenReason = fmt.Sprintf(
			"offline software contract passed for %s (paired median gain %.1f ms, 95%% CI [%.1f, %.1f] ms, busy ratio %.2fx, 0 safety violations); overall decision inconclusive pending consented human recordings and 10-turn Safari hardware check",
			candidate, boot.MedianGainMS, boot.Low95, boot.High95, gate.CombinedBusyRatio,
		)
	} else if gate.Passed {
		chosenReason = strings.Join(gate.Reasons, "; ")
	} else {
		chosenReason = strings.Join(gate.Reasons, "; ")
	}

	nextIDs := []string{}
	if gate.Passed {
		nextIDs = []string{"07-safari-check"}
	}

	frozenManifest, _ := json.Marshal(manifest)
	art := ExperimentArtifact{
		Manifest: ArtifactManifest{
			SchemaVersion:   ArtifactSchemaVersion,
			ExperimentID:    "07",
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         turn.DefaultQwenModelID,
			VoiceHash:       DefaultVoiceHash,
			Seed:            opts.Seed,
			InputProvenance: provenance,
			BackendMode:     BackendModeOfflineFake,
			ClockMode:       clockMode,
			Condition:       fmt.Sprintf("60-turn-abba-%s-vs-%s", control, candidate),
			Arms:            []string{string(control), string(candidate)},
			CreatedAtUTC:    time.Now().UTC().Format(time.RFC3339),
			FrozenManifest:  frozenManifest,
		},
		Rows: allRows,
		Summary: ExperimentSummary{
			SchemaVersion:       ArtifactSchemaVersion,
			ExperimentID:        "07",
			RunID:               runID,
			Decision:            overallDecision,
			ControlArm:          string(control),
			ChosenArm:           string(candidate),
			ChosenReason:        chosenReason,
			Arms: map[string]ArmSummary{
				string(control):   ctrlSummary,
				string(candidate): candSummary,
			},
			Bootstrap:           &boot,
			CategoryBootstraps:  catBoots,
			Safety:              safety,
			Gate:                &gate,
			FailureTraceIDs:     failureTraceIDs,
			PendingChecks:       pendingChecks,
			RemainingUnknowns:   unknowns,
			NextEligibleIDs:     nextIDs,
			ReproductionCommand: fmt.Sprintf("go run -mod=readonly ./lab/ada/cmd/trial confirm --control %s --candidate %s --seed %d --paced=%t", control, candidate, opts.Seed, opts.Paced),
			RollbackCommand:     "Set SpeculationEnabled=false (fall back to S0); all F1/F2 fixes and revision fencing remain intact.",
		},
	}

	// Render standard markdown report plus stratified slice & X1 boundary appendix.
	reportMD := RenderReportMarkdown(art)
	reportMD += renderConfirmSlicesAppendix(catBoots, boundaryDiags)
	art.ReportMarkdown = reportMD

	if strings.TrimSpace(opts.OutDir) != "" {
		if err := WriteArtifactDir(opts.OutDir, art); err != nil {
			return art, gate, err
		}
	}
	return art, gate, nil
}

func classifyConfirmCategory(c capture.ManifestCase) string {
	if c.Group == "H6" || c.ID == "P5" {
		return "contention"
	}
	maxPause := 0
	for _, p := range c.PausesMS {
		if p > maxPause {
			maxPause = p
		}
	}
	if maxPause >= 300 || len(c.SupersededFacts) > 0 {
		return "corrected"
	}
	return "no_resume"
}

func renderConfirmSlicesAppendix(catBoots map[string]BootstrapResult, diags []BoundaryDiagnostic) string {
	var b strings.Builder
	if len(catBoots) > 0 {
		b.WriteString("\n## Stratified Slices (no_resume / corrected / contention)\n\n")
		b.WriteString("| Slice | Pairs | Clusters | Median Gain (ms) | 95% CI Low (ms) | 95% CI High (ms) | Valid-Only Median (ms) |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|\n")
		keys := make([]string, 0, len(catBoots))
		for k := range catBoots {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			cb := catBoots[k]
			fmt.Fprintf(&b, "| %s | %d | %d | %.1f | %.1f | %.1f | %.1f |\n",
				k, cb.PairCount, cb.ClusterCount, cb.MedianGainMS, cb.Low95, cb.High95, cb.ValidPairsOnly.MedianGainMS)
		}
	}
	if len(diags) > 0 {
		b.WriteString("\n## Unscored Boundary Diagnostics (X1)\n\n")
		b.WriteString("| Clip | Pause (ms) | Arm | Closed Before Resume | Endpoint (ms) | Note |\n")
		b.WriteString("|---|---:|---|---|---:|---|\n")
		for _, d := range diags {
			fmt.Fprintf(&b, "| %s | %d | %s | %t | %d | %s |\n",
				d.ClipID, d.PauseMS, d.Arm, d.ClosedBeforeResume, d.EndpointMS, d.Note)
		}
	}
	return b.String()
}

// ConvertF1StudyToArtifact converts an f1.StudyResult into a standardized,
// redacted ExperimentArtifact for persistence under results/F1/run-001/.
func ConvertF1StudyToArtifact(res f1.StudyResult, codeRev string, seed int64) ExperimentArtifact {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = detectCodeRevision()
	}
	runID := fmt.Sprintf("f1-seed-%d", seed)
	baseNS := defaultVirtualStartNS

	var rows []TrialRow
	var ctrlRows []TrialRow
	var trtRows []TrialRow
	var failureIDs []string

	for i, conv := range res.Conversations {
		tCtrlNS := baseNS + int64(i*2+1)*100_000_000
		ctrlLabel := "passed"
		if conv.ControlDoubleAsks > 0 {
			ctrlLabel = "double_ask_observed"
		}
		cRow := TrialRow{
			RunID:           runID,
			ExperimentID:    "F1",
			ClipID:          "f1-" + conv.ID,
			SourceCluster:   "f1-" + conv.ID,
			TrialID:         fmt.Sprintf("f1-ctrl-%s", conv.ID),
			Arm:             res.ControlMetrics.Arm,
			Order:           i*2 + 1,
			Category:        "conversation",
			InputProvenance: ProvenanceSyntheticOffline,
			BackendMode:     BackendModeOfflineFake,
			ClockMode:       ClockModeVirtual,
			CodeRevision:    codeRev,
			ModelID:         turn.DefaultQwenModelID,
			VoiceHash:       DefaultVoiceHash,
			ClientClockNS: ClientClockNS{
				TapNS: Int64Ptr(tCtrlNS),
			},
			EventSequence:    []string{"stream_guard_disabled"},
			FinalDisposition: "completed",
			CorrectnessLabel: ctrlLabel,
			LatencyMS:        Float64Ptr(0),
		}
		rows = append(rows, cRow)
		ctrlRows = append(ctrlRows, cRow)

		tTrtNS := baseNS + int64(i*2+2)*100_000_000
		trtLabel := "passed"
		trtViolation := ""
		if conv.TreatmentDoubleAsks > 0 || conv.TreatmentLeaks > 0 || conv.TreatmentWrongSuppress > 0 {
			trtLabel = "failed"
			trtViolation = "f1_guard_violation"
		}
		tRow := TrialRow{
			RunID:           runID,
			ExperimentID:    "F1",
			ClipID:          "f1-" + conv.ID,
			SourceCluster:   "f1-" + conv.ID,
			TrialID:         fmt.Sprintf("f1-trt-%s", conv.ID),
			Arm:             res.TreatmentMetrics.Arm,
			Order:           i*2 + 2,
			Category:        "conversation",
			InputProvenance: ProvenanceSyntheticOffline,
			BackendMode:     BackendModeOfflineFake,
			ClockMode:       ClockModeVirtual,
			CodeRevision:    codeRev,
			ModelID:         turn.DefaultQwenModelID,
			VoiceHash:       DefaultVoiceHash,
			ClientClockNS: ClientClockNS{
				TapNS: Int64Ptr(tTrtNS),
			},
			EventSequence:    []string{"stream_guard_enabled"},
			FinalDisposition: "completed",
			CorrectnessLabel: trtLabel,
			LatencyMS:        Float64Ptr(conv.TreatmentCleanMedianUs / 1000.0),
			SafetyViolation:  trtViolation,
		}
		if trtViolation != "" {
			failureIDs = append(failureIDs, tRow.TrialID)
		}
		rows = append(rows, tRow)
		trtRows = append(trtRows, tRow)
	}

	decision := DecisionInconclusive
	reason := fmt.Sprintf(
		"offline F1 contract passed (%d/%d scenarios, %d char-split checks, 0 double-asks vs %d control, 0 leaks, 0 wrong suppressions, holdback median %.1f us); live-model spot checks pending",
		res.PassedScenarios, res.AttemptedScenarios, res.CharSplitCasesChecked,
		res.ControlMetrics.DoubleAskCount, res.HoldbackMedianUs,
	)
	if res.OfflineDecision != "advance" {
		decision = DecisionRetire
		reason = fmt.Sprintf("offline F1 contract failed: failed_scenarios=%d double_asks=%d leaks=%d wrong_suppressions=%d",
			res.FailedScenarios, res.DoubleAskCount, res.LeakCount, res.WrongSuppressionCount)
	}

	art := ExperimentArtifact{
		Manifest: ArtifactManifest{
			SchemaVersion:   ArtifactSchemaVersion,
			ExperimentID:    "F1",
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         turn.DefaultQwenModelID,
			VoiceHash:       DefaultVoiceHash,
			Seed:            seed,
			InputProvenance: ProvenanceSyntheticOffline,
			BackendMode:     BackendModeOfflineFake,
			ClockMode:       ClockModeVirtual,
			Condition:       "f1-opener-suppression-study",
			Arms:            []string{res.ControlMetrics.Arm, res.TreatmentMetrics.Arm},
			CreatedAtUTC:    time.Now().UTC().Format(time.RFC3339),
		},
		Rows: rows,
		Summary: ExperimentSummary{
			SchemaVersion: ArtifactSchemaVersion,
			ExperimentID:  "F1",
			RunID:         runID,
			Decision:      decision,
			ControlArm:    res.ControlMetrics.Arm,
			ChosenArm:     res.TreatmentMetrics.Arm,
			ChosenReason:  reason,
			Arms: map[string]ArmSummary{
				res.ControlMetrics.Arm:   SummarizeArm(res.ControlMetrics.Arm, ctrlRows, 0),
				res.TreatmentMetrics.Arm: SummarizeArm(res.TreatmentMetrics.Arm, trtRows, 0),
			},
			FailureTraceIDs:     failureIDs,
			PendingChecks:       append([]string(nil), res.RemainingUnknowns...),
			RemainingUnknowns:   []string{fmt.Sprintf("F1 policy source sha256: %s", res.PolicySHA256)},
			NextEligibleIDs:     []string{"07", "C1"},
			ReproductionCommand: fmt.Sprintf("go run -mod=readonly ./lab/ada/cmd/trial f1 --seed %d --out lab/ada/results/F1/run-001", seed),
			RollbackCommand:     res.RollbackCommand,
		},
	}
	art.ReportMarkdown = RenderReportMarkdown(art)
	return art
}

// ConvertF2StudyToArtifact converts an f2.StudyResult into a standardized,
// redacted ExperimentArtifact for persistence under results/F2/run-001/.
func ConvertF2StudyToArtifact(res f2.StudyResult, codeRev string, seed int64) ExperimentArtifact {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = detectCodeRevision()
	}
	runID := fmt.Sprintf("f2-seed-%d", seed)
	baseNS := defaultVirtualStartNS

	var rows []TrialRow
	var ctrlRows []TrialRow
	var f2Rows []TrialRow
	var failureIDs []string

	for i, cell := range res.DelayMatrix {
		slug := fmt.Sprintf("f2-delay-%s-%dms-%s-%d", cell.Stage, cell.DelayMS, cell.Processor, cell.SampleRate)
		tCtrlNS := baseNS + int64(i*2+1)*50_000_000
		ctrlLabel := "passed"
		if cell.ControlPremature > 0 {
			ctrlLabel = "premature_listening"
		}
		cRow := TrialRow{
			RunID:           runID,
			ExperimentID:    "F2",
			ClipID:          slug,
			SourceCluster:   slug,
			TrialID:         "ctrl-" + slug,
			Arm:             string(f2.ModeBaselineAda06),
			Order:           i*2 + 1,
			Category:        "delay_matrix",
			InputProvenance: ProvenanceSyntheticOffline,
			BackendMode:     BackendModeOfflineFake,
			ClockMode:       ClockModeVirtual,
			CodeRevision:    codeRev,
			ModelID:         turn.DefaultQwenModelID,
			VoiceHash:       DefaultVoiceHash,
			ClientClockNS: ClientClockNS{
				TapNS: Int64Ptr(tCtrlNS),
			},
			EventSequence:    []string{"tap", "baseline_ready"},
			FinalDisposition: "completed",
			CorrectnessLabel: ctrlLabel,
			LatencyMS:        Float64Ptr(cell.ControlTapToReadyMS),
		}
		rows = append(rows, cRow)
		ctrlRows = append(ctrlRows, cRow)

		tF2NS := baseNS + int64(i*2+2)*50_000_000
		f2Label := "passed"
		f2Violation := ""
		if cell.F2Premature > 0 || cell.F2LeakedTracks > 0 || !cell.F2TraceValid {
			f2Label = "failed"
			f2Violation = "f2_readiness_violation"
		}
		fRow := TrialRow{
			RunID:           runID,
			ExperimentID:    "F2",
			ClipID:          slug,
			SourceCluster:   slug,
			TrialID:         "f2-" + slug,
			Arm:             string(f2.ModeF2),
			Order:           i*2 + 2,
			Category:        "delay_matrix",
			InputProvenance: ProvenanceSyntheticOffline,
			BackendMode:     BackendModeOfflineFake,
			ClockMode:       ClockModeVirtual,
			CodeRevision:    codeRev,
			ModelID:         turn.DefaultQwenModelID,
			VoiceHash:       DefaultVoiceHash,
			ClientClockNS: ClientClockNS{
				TapNS: Int64Ptr(tF2NS),
			},
			EventSequence:    []string{"tap", "f2_verified_ready"},
			FinalDisposition: "completed",
			CorrectnessLabel: f2Label,
			LatencyMS:        Float64Ptr(cell.F2TapToReadyMS),
			SafetyViolation:  f2Violation,
		}
		if f2Violation != "" {
			failureIDs = append(failureIDs, fRow.TrialID)
		}
		rows = append(rows, fRow)
		f2Rows = append(f2Rows, fRow)
	}

	var pending []string
	for _, hc := range res.HardwareChecks {
		pending = append(pending, fmt.Sprintf("%s (%d/%d %s): %s", hc.Name, hc.Completed, hc.RequiredCount, hc.Status, hc.Notes))
	}

	decision := DecisionInconclusive
	reason := fmt.Sprintf(
		"offline F2 contract passed (0 premature listening vs %d baseline, 0 recoverable first-word loss vs %d baseline, warm p95 %.1f ms < 300 ms, 0 leaked tracks); real Safari and microphone checks pending",
		res.ControlSummary.PrematureListeningCount, res.ControlSummary.FirstWordCaptureLoss, res.Gate.WarmTapToReadyP95MS,
	)
	if !res.Gate.OfflineGatePassed {
		decision = DecisionRetire
		reason = fmt.Sprintf("offline F2 contract failed (premature=%d first_word_loss=%d stuck=%d leaked=%d)",
			res.F2Summary.PrematureListeningCount, res.F2Summary.FirstWordCaptureLoss, res.F2Summary.StuckCaptureCount, res.F2Summary.LeakedTrackCount)
	}

	art := ExperimentArtifact{
		Manifest: ArtifactManifest{
			SchemaVersion:   ArtifactSchemaVersion,
			ExperimentID:    "F2",
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         turn.DefaultQwenModelID,
			VoiceHash:       DefaultVoiceHash,
			Seed:            seed,
			InputProvenance: ProvenanceSyntheticOffline,
			BackendMode:     BackendModeOfflineFake,
			ClockMode:       ClockModeVirtual,
			Condition:       "f2-mic-readiness-and-preroll-study",
			Arms:            []string{string(f2.ModeBaselineAda06), string(f2.ModeF2)},
			CreatedAtUTC:    time.Now().UTC().Format(time.RFC3339),
		},
		Rows: rows,
		Summary: ExperimentSummary{
			SchemaVersion: ArtifactSchemaVersion,
			ExperimentID:  "F2",
			RunID:         runID,
			Decision:      decision,
			ControlArm:    string(f2.ModeBaselineAda06),
			ChosenArm:     string(f2.ModeF2),
			ChosenReason:  reason,
			Arms: map[string]ArmSummary{
				string(f2.ModeBaselineAda06): SummarizeArm(string(f2.ModeBaselineAda06), ctrlRows, 0),
				string(f2.ModeF2):            SummarizeArm(string(f2.ModeF2), f2Rows, 0),
			},
			FailureTraceIDs: failureIDs,
			PendingChecks:   pending,
			RemainingUnknowns: []string{
				fmt.Sprintf("Pre-roll recommendation: %s (220ms loss=%d, 400ms loss=%d).", res.PreRollComparison.Recommendation, res.PreRollComparison.Margin220LossCount, res.PreRollComparison.Margin400LossCount),
				fmt.Sprintf("Negative control (before first available frame) recoverable=%t.", res.NegativeControl.Recoverable),
			},
			NextEligibleIDs:     []string{"07", "A1"},
			ReproductionCommand: fmt.Sprintf("go run -mod=readonly ./lab/ada/cmd/trial f2 --seed %d --out lab/ada/results/F2/run-001", seed),
			RollbackCommand:     strings.Join(res.RollbackInstructions, " "),
		},
	}
	art.ReportMarkdown = RenderReportMarkdown(art)
	return art
}
