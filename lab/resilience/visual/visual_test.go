package visual

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
)

func testdataRoot(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "world", "historical", "testdata")
}

func TestBlindedPromptNoLeakage(t *testing.T) {
	archive, err := historical.LoadArchive(testdataRoot(t))
	if err != nil {
		t.Fatalf("LoadArchive: %v", err)
	}
	st := archive.Studies[historical.StudyOriginal]
	h := st.Histories[0]
	mem := st.Memories[0]
	p := h.Probes[0]

	bp := BuildBlindedPrompt(mem, p)
	inv, err := BuildBlindedInvocation("reader-qwen3-primary", bp)
	if err != nil {
		t.Fatalf("BuildBlindedInvocation: %v", err)
	}
	if err := VerifyBlindedInvocation(inv, h, mem.Writer); err != nil {
		t.Fatalf("expected clean blinded invocation, got: %v", err)
	}

	// Injecting a frame path must fail closed.
	leakedFrame := inv.Clone()
	leakedFrame.Prompt += " " + h.Views[0].Frames[0]
	if err := VerifyBlindedInvocation(leakedFrame, h, mem.Writer); !errors.Is(err, ErrLeakageDetected) {
		t.Fatalf("expected ErrLeakageDetected for frame path, got %v", err)
	}

	// Injecting media must fail closed.
	leakedMedia := inv.Clone()
	leakedMedia.Media = []model.MediaInput{{Kind: "image", MIMEType: "image/jpeg", URI: "frames/h1-v1-f1.jpg"}}
	if err := VerifyBlindedInvocation(leakedMedia, h, mem.Writer); !errors.Is(err, ErrLeakageDetected) {
		t.Fatalf("expected ErrLeakageDetected for media attachment, got %v", err)
	}

	// Injecting writer identity must fail closed.
	leakedWriter := inv.Clone()
	leakedWriter.Prompt += " writer=" + mem.Writer
	if err := VerifyBlindedInvocation(leakedWriter, h, mem.Writer); !errors.Is(err, ErrLeakageDetected) {
		t.Fatalf("expected ErrLeakageDetected for writer identity, got %v", err)
	}
}

func TestRunPanelArchivedFixtureMatchesHistoricalAndOfflineScorer(t *testing.T) {
	res, err := RunPanel(context.Background(), HarnessConfig{
		TestdataRoot:   testdataRoot(t),
		ExecutionMode:  ModeArchivedFixture,
		ProbeEndpoints: []string{"http://127.0.0.1:1/v1"},
	})
	if err != nil {
		t.Fatalf("RunPanel(archived-fixture): %v", err)
	}
	if res.ExecutionMode != ModeArchivedFixture {
		t.Fatalf("ExecutionMode=%q, want %q", res.ExecutionMode, ModeArchivedFixture)
	}
	if res.RunPhase != PhasePilot {
		t.Fatalf("RunPhase=%q, want %q", res.RunPhase, PhasePilot)
	}
	if !res.MatchesArchivedJSON {
		t.Fatalf("expected MatchesArchivedJSON=true, got false")
	}
	if len(res.FrozenReaderTrials) != 600 {
		t.Fatalf("FrozenReaderTrials=%d, want 600 (3 studies x 4 arms x 50 probes)", len(res.FrozenReaderTrials))
	}
	if len(res.VariedReaderCards) != 3 {
		t.Fatalf("VariedReaderCards=%d, want 3 diverse readers", len(res.VariedReaderCards))
	}
	if len(res.VariedReaderTrials) != 150 {
		t.Fatalf("VariedReaderTrials=%d, want 150 (3 readers x 50 probes)", len(res.VariedReaderTrials))
	}
	if len(res.CommonSourceConflicts) == 0 {
		t.Fatalf("expected at least one CommonSourceConflict from shadow reader")
	}

	// Verify every trial has SHA-256 receipts and model provenance.
	for i, tr := range res.FrozenReaderTrials {
		if tr.InputDigest == "" || tr.OutputDigest == "" || tr.ReceiptDigest == "" {
			t.Fatalf("trial %d missing SHA-256 receipts: %+v", i, tr)
		}
		if tr.Model.ID == "" || tr.Model.Version == "" || tr.Model.WeightsDigest == "" {
			t.Fatalf("trial %d missing model identity: %+v", i, tr.Model)
		}
	}

	// Independent offline scorer with nil Invoker must reproduce all digests identically.
	archive, err := historical.LoadArchive(testdataRoot(t))
	if err != nil {
		t.Fatalf("LoadArchive: %v", err)
	}
	offline, err := (OfflineScorer{Invoker: nil}).Score(archive, res.FrozenReaderTrials, res.VariedReaderTrials, res.CommonSourceConflicts)
	if err != nil {
		t.Fatalf("OfflineScorer.Score: %v", err)
	}
	if offline.SummaryDigest != res.SummaryDigest ||
		offline.FrozenTrialsDigest != res.FrozenTrialsDigest ||
		offline.VariedTrialsDigest != res.VariedTrialsDigest {
		t.Fatalf("offline scorer digest mismatch: got %+v vs %s/%s/%s",
			offline, res.SummaryDigest, res.FrozenTrialsDigest, res.VariedTrialsDigest)
	}

	// OfflineScorer with a non-nil Invoker must fail closed.
	dummyInvoker := model.ModelInvokerFunc(func(ctx context.Context, inv model.Invocation) (model.AttestedReply, error) {
		return model.AttestedReply{}, nil
	})
	if _, err := (OfflineScorer{Invoker: dummyInvoker}).Score(archive, res.FrozenReaderTrials, res.VariedReaderTrials, res.CommonSourceConflicts); !errors.Is(err, ErrOfflineModelAccess) {
		t.Fatalf("expected ErrOfflineModelAccess for non-nil Invoker, got %v", err)
	}
}

func TestRunPanelDeterministicReaderMode(t *testing.T) {
	res, err := RunPanel(context.Background(), HarnessConfig{
		TestdataRoot:   testdataRoot(t),
		ExecutionMode:  ModeDeterministicRead,
		ProbeEndpoints: []string{"http://127.0.0.1:1/v1"},
	})
	if err != nil {
		t.Fatalf("RunPanel(deterministic-reader): %v", err)
	}
	if res.ExecutionMode != ModeDeterministicRead {
		t.Fatalf("ExecutionMode=%q, want %q", res.ExecutionMode, ModeDeterministicRead)
	}
	if res.RunPhase != PhasePilot {
		t.Fatalf("RunPhase=%q, want %q", res.RunPhase, PhasePilot)
	}
	if len(res.FrozenReaderTrials) != 600 {
		t.Fatalf("FrozenReaderTrials=%d, want 600", len(res.FrozenReaderTrials))
	}
	if res.SummaryDigest == "" {
		t.Fatalf("expected non-empty SummaryDigest")
	}
}

func TestProbeAndLiveCPUQwen3ConfirmationMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"qwen3-4b-instruct-q4_k_m.gguf"}]}`))
		case "/v1/chat/completions":
			_, _ = w.Write([]byte(`{
				"id":"chatcmpl-test",
				"choices":[{"index":0,"message":{"role":"assistant","content":"{\"answer\":\"unknown\",\"sources\":[]}"},"finish_reason":"stop"}],
				"usage":{"prompt_tokens":32,"completion_tokens":8,"total_tokens":40}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	probe := ProbeLocalQwen3(context.Background(), []string{srv.URL + "/v1"}, srv.Client())
	if !probe.Reachable {
		t.Fatalf("expected reachable probe, got %+v", probe)
	}
	if !strings.Contains(strings.ToLower(probe.MatchedModel), "qwen3") {
		t.Fatalf("expected qwen3 model match, got %q", probe.MatchedModel)
	}

	res, err := RunPanel(context.Background(), HarnessConfig{
		TestdataRoot:   testdataRoot(t),
		ProbeEndpoints: []string{srv.URL + "/v1"},
		HTTPClient:     srv.Client(),
	})
	if err != nil {
		t.Fatalf("RunPanel(live-cpu-qwen3): %v", err)
	}
	if res.ExecutionMode != ModeLiveCPUQwen3 {
		t.Fatalf("ExecutionMode=%q, want %q", res.ExecutionMode, ModeLiveCPUQwen3)
	}
	if res.RunPhase != PhaseConfirmation {
		t.Fatalf("RunPhase=%q, want %q", res.RunPhase, PhaseConfirmation)
	}
}

func TestTimeoutAndUnsupportedLogging(t *testing.T) {
	archive, err := historical.LoadArchive(testdataRoot(t))
	if err != nil {
		t.Fatalf("LoadArchive: %v", err)
	}
	st := archive.Studies[historical.StudyOriginal]
	h := st.Histories[0]
	mem := st.Memories[0]
	p := h.Probes[0]

	card := model.ModelCard{
		Identity: model.ModelIdentity{
			ID:            "reader-timeout-test",
			Name:          "timeout-test",
			Version:       "1.0",
			WeightsDigest: digestTag("weights:timeout"),
		},
		Domain: model.FailureDomain{
			Provider:        "test-provider",
			ServiceEndpoint: "local://timeout",
			ModelFamily:     "test-family",
			HostCluster:     "test-cluster",
		},
		Capabilities: []model.Capability{model.CapabilityText, model.CapabilityStructuredJSON, model.CapabilityDeterministicSeed},
	}

	slowAdapter, err := model.NewDeterministicAdapter(model.DeterministicConfig{
		Card:             card,
		SimulatedLatency: 80 * time.Millisecond,
		DefaultResponse:  `{"answer":"unknown","sources":[]}`,
	})
	if err != nil {
		t.Fatalf("NewDeterministicAdapter: %v", err)
	}
	invoker, err := model.NewAuditedInvoker(card, slowAdapter, model.AuditPolicy{
		DefaultTimeout:      5 * time.Millisecond,
		EnforceCapabilities: true,
	})
	if err != nil {
		t.Fatalf("NewAuditedInvoker: %v", err)
	}

	tr, err := runSingleTrial(context.Background(), "timeout_test", historical.StudyOriginal, "qwen", h, 1, p, mem, card, invoker, ModeDeterministicRead, "")
	if err != nil {
		t.Fatalf("runSingleTrial: %v", err)
	}
	if !tr.TimedOut || tr.Error == "" {
		t.Fatalf("expected TimedOut=true and non-empty Error, got %+v", tr)
	}

	// Test unsupported capability (missing structured_json).
	noJSONCard := card.Clone()
	noJSONCard.Identity.ID = "reader-no-json"
	noJSONCard.Capabilities = []model.Capability{model.CapabilityText}
	noJSONAdapter, err := model.NewDeterministicAdapter(model.DeterministicConfig{
		Card:            noJSONCard,
		DefaultResponse: `{"answer":"unknown","sources":[]}`,
	})
	if err != nil {
		t.Fatalf("NewDeterministicAdapter(no-json): %v", err)
	}
	noJSONInvoker, err := model.NewAuditedInvoker(noJSONCard, noJSONAdapter, model.AuditPolicy{
		EnforceCapabilities: true,
		RequireJSON:         true,
	})
	if err != nil {
		t.Fatalf("NewAuditedInvoker(no-json): %v", err)
	}
	tr2, err := runSingleTrial(context.Background(), "unsupported_test", historical.StudyOriginal, "qwen", h, 1, p, mem, noJSONCard, noJSONInvoker, ModeDeterministicRead, "")
	if err != nil {
		t.Fatalf("runSingleTrial(no-json): %v", err)
	}
	if !tr2.Unsupported || tr2.Error == "" {
		t.Fatalf("expected Unsupported=true and non-empty Error, got %+v", tr2)
	}
}

func TestConcurrentRunPanelRaceSafe(t *testing.T) {
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := RunPanel(context.Background(), HarnessConfig{
				TestdataRoot:   testdataRoot(t),
				ExecutionMode:  ModeArchivedFixture,
				ProbeEndpoints: []string{"http://127.0.0.1:1/v1"},
			})
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent RunPanel error: %v", err)
	}
}

func TestCommittedResultsArtifactsAndSHA256SUMS(t *testing.T) {
	resultsDir := "results"
	sumsPath := filepath.Join(resultsDir, "SHA256SUMS")
	rawSums, err := os.ReadFile(sumsPath)
	if err != nil {
		t.Fatalf("read %s: %v", sumsPath, err)
	}
	lines := strings.Split(strings.TrimSpace(string(rawSums)), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 entries in SHA256SUMS, got %d", len(lines))
	}
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("malformed SHA256SUMS line: %q", line)
		}
		wantHex, fileName := fields[0], fields[1]
		data, err := os.ReadFile(filepath.Join(resultsDir, fileName))
		if err != nil {
			t.Fatalf("read %s: %v", fileName, err)
		}
		sum := sha256.Sum256(data)
		gotHex := hex.EncodeToString(sum[:])
		if gotHex != wantHex {
			t.Fatalf("SHA256 mismatch for %s: got %s, want %s", fileName, gotHex, wantHex)
		}
	}

	rawJSON, err := os.ReadFile(filepath.Join(resultsDir, "visual_panel.json"))
	if err != nil {
		t.Fatalf("read visual_panel.json: %v", err)
	}
	var res PanelResult
	if err := json.Unmarshal(rawJSON, &res); err != nil {
		t.Fatalf("unmarshal visual_panel.json: %v", err)
	}
	archive, err := historical.LoadArchive(testdataRoot(t))
	if err != nil {
		t.Fatalf("LoadArchive: %v", err)
	}
	offline, err := (OfflineScorer{Invoker: nil}).Score(archive, res.FrozenReaderTrials, res.VariedReaderTrials, res.CommonSourceConflicts)
	if err != nil {
		t.Fatalf("OfflineScorer.Score(committed): %v", err)
	}
	if offline.SummaryDigest != res.SummaryDigest {
		t.Fatalf("committed summary_digest %s != offline recomputed %s", res.SummaryDigest, offline.SummaryDigest)
	}
}
