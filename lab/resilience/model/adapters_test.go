package model

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReplayAdapterFailClosedCacheMissAndDigestMismatch(t *testing.T) {
	card := makeTestCard("qwen-replay", "qwen3-vl:2b-instruct", "replay", "replay://archive-1", "qwen3", "offline",
		CapabilityText, CapabilityStructuredJSON)

	seed := int64(17)
	temp := 0.0
	inv := Invocation{
		SystemPrompt: "Classify scene.",
		Prompt:       "What color is the mug?",
		Temperature:  &temp,
		Seed:         &seed,
		RequireJSON:  true,
	}

	det, err := NewDeterministicAdapter(DeterministicConfig{
		Card: card,
		Responses: map[string]string{
			"What color is the mug?": `{"color":"red"}`,
		},
	})
	if err != nil {
		t.Fatalf("NewDeterministicAdapter: %v", err)
	}
	origReply, err := det.Invoke(context.Background(), inv)
	if err != nil {
		t.Fatalf("det.Invoke: %v", err)
	}

	rec, err := MakeReplayRecord(inv, origReply)
	if err != nil {
		t.Fatalf("MakeReplayRecord: %v", err)
	}

	replay, err := NewReplayAdapter(card, rec)
	if err != nil {
		t.Fatalf("NewReplayAdapter: %v", err)
	}

	// Exact hit succeeds and sets Replayed=true.
	got, err := replay.Invoke(context.Background(), inv)
	if err != nil {
		t.Fatalf("replay.Invoke: %v", err)
	}
	if !got.Replayed || got.Text != `{"color":"red"}` {
		t.Fatalf("unexpected replay reply: %+v", got)
	}
	if err := VerifyAttestation(inv, got); err != nil {
		t.Fatalf("VerifyAttestation: %v", err)
	}

	// Archive Save/Load round-trip preserves valid replay.
	var archiveBuf bytes.Buffer
	if err := replay.SaveArchive(&archiveBuf); err != nil {
		t.Fatalf("SaveArchive: %v", err)
	}
	reloaded, err := NewReplayAdapter(card)
	if err != nil {
		t.Fatalf("NewReplayAdapter empty: %v", err)
	}
	if err := reloaded.LoadArchive(&archiveBuf); err != nil {
		t.Fatalf("LoadArchive: %v", err)
	}
	if err := reloaded.VerifyArchive(); err != nil {
		t.Fatalf("VerifyArchive: %v", err)
	}
	if _, err := reloaded.Invoke(context.Background(), inv); err != nil {
		t.Fatalf("reloaded.Invoke: %v", err)
	}

	// Cache misses fail closed with ErrReplayCacheMiss.
	missPrompt := inv.Clone()
	missPrompt.Prompt = "What color is the cup?"
	if _, err := replay.Invoke(context.Background(), missPrompt); !errors.Is(err, ErrReplayCacheMiss) {
		t.Fatalf("expected ErrReplayCacheMiss on altered prompt, got %v", err)
	}
	otherSeed := int64(18)
	missSeed := inv.Clone()
	missSeed.Seed = &otherSeed
	if _, err := replay.Invoke(context.Background(), missSeed); !errors.Is(err, ErrReplayCacheMiss) {
		t.Fatalf("expected ErrReplayCacheMiss on altered seed, got %v", err)
	}

	// Tampered reply text without updating OutputDigest must fail closed with ErrDigestMismatch.
	tamperedText := rec
	tamperedText.Reply = rec.Reply.Clone()
	tamperedText.Reply.Text = `{"color":"blue"}`
	badReplay1, err := NewReplayAdapter(card, tamperedText)
	if err != nil {
		t.Fatalf("NewReplayAdapter tampered text: %v", err)
	}
	if _, err := badReplay1.Invoke(context.Background(), inv); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch on tampered text, got %v", err)
	}

	// Tampered InputDigest inside stored record must fail closed with ErrDigestMismatch.
	tamperedIn := rec
	tamperedIn.InputDigest = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
	badReplay2, err := NewReplayAdapter(card, tamperedIn)
	if err != nil {
		t.Fatalf("NewReplayAdapter tampered input: %v", err)
	}
	if _, err := badReplay2.Invoke(context.Background(), inv); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch on tampered input digest, got %v", err)
	}

	// Missing OutputDigest in stored record must fail closed with ErrDigestMismatch.
	missingOut := rec
	missingOut.Reply = rec.Reply.Clone()
	missingOut.Reply.OutputDigest = ""
	badReplay3, err := NewReplayAdapter(card, missingOut)
	if err != nil {
		t.Fatalf("NewReplayAdapter missing output digest: %v", err)
	}
	if _, err := badReplay3.Invoke(context.Background(), inv); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch on empty output digest, got %v", err)
	}
}

func TestReplayAdapterDirectValidationAndJSONEnrichment(t *testing.T) {
	card := makeTestCard("qwen-replay", "qwen3-vl:2b-instruct", "replay", "replay://archive-1", "qwen3", "offline",
		CapabilityText, CapabilityStructuredJSON)
	inv := Invocation{Prompt: "extract", RequireJSON: true}
	inDig, err := inv.Digest()
	if err != nil {
		t.Fatalf("inv.Digest: %v", err)
	}

	makeSignedRec := func(reply AttestedReply) ReplayRecord {
		reply.InputDigest = inDig
		reply.OutputDigest = ComputeOutputDigest(reply)
		reply.ReceiptDigest = ComputeReceiptDigest(reply)
		return ReplayRecord{
			Key:         inDig,
			InputDigest: inDig,
			Reply:       reply,
		}
	}

	// Unenriched JSON reply (Text valid JSON, ParsedJSON nil, OutputDigest over empty ParsedJSON)
	// must verify pre-existing digests first, then enrich ParsedJSON and recompute digests.
	unenriched := makeSignedRec(AttestedReply{
		Model:         card.Identity,
		FailureDomain: FailureDomain{Provider: "replay"}, // partial domain -> must backfill
		Text:          `{"ok":true}`,
		Usage:         TokenUsage{InputTokens: 4, OutputTokens: 3},
	})
	replayOK, err := NewReplayAdapter(card, unenriched)
	if err != nil {
		t.Fatalf("NewReplayAdapter unenriched: %v", err)
	}
	got, err := replayOK.Invoke(context.Background(), inv)
	if err != nil {
		t.Fatalf("replayOK.Invoke: %v", err)
	}
	if string(got.ParsedJSON) != `{"ok":true}` {
		t.Fatalf("expected ParsedJSON populated, got %q", got.ParsedJSON)
	}
	if err := got.FailureDomain.ValidateForDiversity(); err != nil {
		t.Fatalf("expected partial domain backfilled, got %v (%+v)", err, got.FailureDomain)
	}
	if err := VerifyAttestation(inv, got); err != nil {
		t.Fatalf("VerifyAttestation: %v", err)
	}

	// Direct ReplayAdapter.Invoke checks FailureDomain, Model.Name, Usage, and RequireJSON.
	cases := []struct {
		name    string
		rec     ReplayRecord
		wantErr error
	}{
		{
			name: "failure domain mismatch",
			rec: makeSignedRec(AttestedReply{
				Model:         card.Identity,
				FailureDomain: FailureDomain{Provider: "other-provider"},
				Text:          `{"ok":true}`,
			}),
			wantErr: ErrDomainMismatch,
		},
		{
			name: "model name mismatch",
			rec: makeSignedRec(AttestedReply{
				Model:         ModelIdentity{ID: card.Identity.ID, Name: "wrong-model-name"},
				FailureDomain: card.Domain,
				Text:          `{"ok":true}`,
			}),
			wantErr: ErrModelMismatch,
		},
		{
			name: "invalid usage",
			rec: makeSignedRec(AttestedReply{
				Model:         card.Identity,
				FailureDomain: card.Domain,
				Text:          `{"ok":true}`,
				Usage:         TokenUsage{InputTokens: -1},
			}),
			wantErr: ErrInvalidResponse,
		},
		{
			name: "non-json text when RequireJSON is true",
			rec: makeSignedRec(AttestedReply{
				Model:         card.Identity,
				FailureDomain: card.Domain,
				Text:          "not json",
			}),
			wantErr: ErrInvalidResponse,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ra, err := NewReplayAdapter(card, tc.rec)
			if err != nil {
				t.Fatalf("NewReplayAdapter: %v", err)
			}
			if _, err := ra.Invoke(context.Background(), inv); !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected %v, got %v", tc.wantErr, err)
			}
		})
	}

	// JSONSchema non-empty with RequireJSON=false must also validate JSON on direct ReplayAdapter.Invoke.
	schemaInv := Invocation{Prompt: "schema-only", JSONSchema: json.RawMessage(`{"type":"object"}`)}
	schemaInDig, _ := schemaInv.Digest()
	badSchemaReply := AttestedReply{
		Model:         card.Identity,
		FailureDomain: card.Domain,
		Text:          "not json",
		InputDigest:   schemaInDig,
	}
	badSchemaReply.OutputDigest = ComputeOutputDigest(badSchemaReply)
	raSchema, err := NewReplayAdapter(card, ReplayRecord{Key: schemaInDig, InputDigest: schemaInDig, Reply: badSchemaReply})
	if err != nil {
		t.Fatalf("NewReplayAdapter schema: %v", err)
	}
	if _, err := raSchema.Invoke(context.Background(), schemaInv); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("expected ErrInvalidResponse for non-json reply with JSONSchema, got %v", err)
	}
}

func TestDeterministicAdapterReproducibilityAndRules(t *testing.T) {
	card := makeTestCard("det-reader", "deterministic-v1", "synthetic", "local://deterministic", "rule-engine", "local",
		CapabilityText, CapabilityStructuredJSON, CapabilityDeterministicSeed)

	det, err := NewDeterministicAdapter(DeterministicConfig{
		Card: card,
		Rules: []DeterministicRule{
			{PromptContains: "cup", Response: `{"side":"left"}`},
		},
		SimulatedLatency: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewDeterministicAdapter: %v", err)
	}

	inv := Invocation{Prompt: "Which side is the cup?", RequireJSON: true}
	r1, err := det.Invoke(context.Background(), inv)
	if err != nil {
		t.Fatalf("det.Invoke 1: %v", err)
	}
	r2, err := det.Invoke(context.Background(), inv)
	if err != nil {
		t.Fatalf("det.Invoke 2: %v", err)
	}
	if !r1.Synthetic || r1.Text != r2.Text || r1.InputDigest != r2.InputDigest || r1.OutputDigest != r2.OutputDigest {
		t.Fatalf("deterministic adapter not reproducible: %+v vs %+v", r1, r2)
	}

	// Context timeout cancels SimulatedLatency cleanly.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Millisecond)
	defer cancel()
	if _, err := det.Invoke(ctx, inv); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded during simulated latency, got %v", err)
	}
}

func TestOpenAICompatAdapterViaHTTPTestServer(t *testing.T) {
	var capturedPath string
	var capturedAuth string
	var capturedCustomHeader string
	var capturedBody map[string]any

	imgBytes := []byte{0xff, 0xd8, 0xff, 0xe0, 0x01, 0x02}
	wantDataURL := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(imgBytes)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")
		capturedCustomHeader = r.Header.Get("X-Cogitamus-Slot")

		if err := json.NewDecoder(r.Body).Decode(&capturedBody); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-test-1",
			"model": "qwen3-vl:2b-instruct",
			"choices": []map[string]any{
				{
					"index": 0,
					"message": map[string]any{
						"role":    "assistant",
						"content": `{"object":"mug","position":"left"}`,
					},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{
				"prompt_tokens":     42,
				"completion_tokens": 11,
				"total_tokens":      53,
			},
		})
	}))
	defer srv.Close()

	card := makeTestCard("qwen-http", "qwen3-vl:2b-instruct", "ollama", srv.URL, "qwen3", "local-gpu",
		CapabilityText, CapabilityVision, CapabilityStructuredJSON, CapabilityDeterministicSeed)
	card.CostPer1KTokens = 0.002

	adapter, err := NewOpenAICompatAdapter(OpenAICompatConfig{
		Card:         card,
		BaseURL:      srv.URL,
		APIKey:       "test-secret-key",
		ExtraHeaders: map[string]string{"X-Cogitamus-Slot": "observer-P"},
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatAdapter: %v", err)
	}

	audited, err := NewAuditedInvoker(card, adapter, AuditPolicy{
		DefaultTimeout:      2 * time.Second,
		TotalTokenBudget:    1000,
		EnforceCapabilities: true,
	})
	if err != nil {
		t.Fatalf("NewAuditedInvoker: %v", err)
	}

	temp := 0.0
	seed := int64(17)
	inv := Invocation{
		SystemPrompt:    "Return JSON only.",
		Prompt:          "Locate the mug.",
		Media:           []MediaInput{{Kind: "image", MIMEType: "image/jpeg", Data: imgBytes, Label: "frame-1"}},
		Temperature:     &temp,
		Seed:            &seed,
		MaxOutputTokens: 128,
		RequireJSON:     true,
	}

	reply, err := audited.Invoke(context.Background(), inv)
	if err != nil {
		t.Fatalf("audited.Invoke(OpenAICompat): %v", err)
	}
	if err := VerifyAttestation(inv, reply); err != nil {
		t.Fatalf("VerifyAttestation: %v", err)
	}

	if capturedPath != "/v1/chat/completions" {
		t.Fatalf("unexpected request path %q", capturedPath)
	}
	if capturedAuth != "Bearer test-secret-key" || capturedCustomHeader != "observer-P" {
		t.Fatalf("unexpected headers auth=%q custom=%q", capturedAuth, capturedCustomHeader)
	}
	if capturedBody["model"] != "qwen3-vl:2b-instruct" || capturedBody["stream"] != false {
		t.Fatalf("unexpected request payload: %+v", capturedBody)
	}

	// Verify multimodal image_url encoding in the user message.
	msgs, _ := capturedBody["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages (system + user), got %d", len(msgs))
	}
	userMsg, _ := msgs[1].(map[string]any)
	parts, _ := userMsg["content"].([]any)
	if len(parts) != 2 {
		t.Fatalf("expected 2 multimodal parts, got %d", len(parts))
	}
	imgPart, _ := parts[1].(map[string]any)
	imgURLMap, _ := imgPart["image_url"].(map[string]any)
	if imgURLMap["url"] != wantDataURL {
		t.Fatalf("unexpected image_url %v", imgURLMap["url"])
	}

	if reply.Usage.InputTokens != 42 || reply.Usage.OutputTokens != 11 || reply.Usage.TotalTokens != 53 {
		t.Fatalf("unexpected usage: %+v", reply.Usage)
	}
	if reply.ProviderRawID != "chatcmpl-test-1" || string(reply.ParsedJSON) != `{"object":"mug","position":"left"}` {
		t.Fatalf("unexpected reply details: %+v", reply)
	}
}

func TestOpenAICompatAdapterErrorsAndTimeout(t *testing.T) {
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": map[string]any{
				"message": "rate limit exceeded",
				"type":    "rate_limit_error",
				"code":    "429",
			},
		})
	}))
	defer errSrv.Close()

	card := makeTestCard("cloud-err", "luna", "openai", errSrv.URL, "luna", "cloud", CapabilityText)
	adapter, err := NewOpenAICompatAdapter(OpenAICompatConfig{Card: card, BaseURL: errSrv.URL + "/v1"})
	if err != nil {
		t.Fatalf("NewOpenAICompatAdapter: %v", err)
	}
	_, err = adapter.Invoke(context.Background(), Invocation{Prompt: "hi"})
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusTooManyRequests || !strings.Contains(httpErr.Message, "rate limit") {
		t.Fatalf("expected structured *HTTPError 429, got %v", err)
	}

	// Slow server must respect context timeout.
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(200 * time.Millisecond):
		case <-r.Context().Done():
		}
	}))
	defer slowSrv.Close()

	slowAdapter, err := NewOpenAICompatAdapter(OpenAICompatConfig{Card: card, BaseURL: slowSrv.URL})
	if err != nil {
		t.Fatalf("NewOpenAICompatAdapter slow: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := slowAdapter.Invoke(ctx, Invocation{Prompt: "hi"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected DeadlineExceeded from slow OpenAI server, got %v", err)
	}

	// Array content parts and invalid/empty choices handling.
	partsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "application/json")
		if len(body.Messages) > 0 && body.Messages[0].Content == "empty" {
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "c0", "choices": []any{}})
			return
		}
		if len(body.Messages) > 0 && body.Messages[0].Content == "badjson" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "c1",
				"choices": []map[string]any{{
					"message":       map[string]any{"role": "assistant", "content": "not-json"},
					"finish_reason": "stop",
				}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "c2",
			"choices": []map[string]any{{
				"message": map[string]any{
					"role": "assistant",
					"content": []map[string]any{
						{"type": "text", "text": "hello "},
						{"type": "text", "text": "world"},
					},
				},
				"finish_reason": "stop",
			}},
		})
	}))
	defer partsSrv.Close()

	partsAdapter, err := NewOpenAICompatAdapter(OpenAICompatConfig{Card: card, BaseURL: partsSrv.URL})
	if err != nil {
		t.Fatalf("NewOpenAICompatAdapter parts: %v", err)
	}
	rep, err := partsAdapter.Invoke(context.Background(), Invocation{Prompt: "parts"})
	if err != nil || rep.Text != "hello world" {
		t.Fatalf("expected joined array parts 'hello world', got %+v err=%v", rep, err)
	}
	if _, err := partsAdapter.Invoke(context.Background(), Invocation{Prompt: "empty"}); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("expected ErrInvalidResponse for empty choices, got %v", err)
	}
	if _, err := partsAdapter.Invoke(context.Background(), Invocation{Prompt: "badjson", RequireJSON: true}); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("expected ErrInvalidResponse for non-JSON reply with RequireJSON, got %v", err)
	}
}

func TestComlinkRemoteAdapterLoopbackAndMockFailures(t *testing.T) {
	remoteCard := makeTestCard("comlink-qwen", "qwen3-vl:2b-instruct", "comlink-remote", "comlink://peer-gpu-1", "qwen3", "remote-workstation",
		CapabilityText, CapabilityStructuredJSON)

	// Remote worker backed by DeterministicAdapter + AuditedInvoker over a real TCP loopback listener.
	workerDet, err := NewDeterministicAdapter(DeterministicConfig{
		Card: remoteCard,
		Responses: map[string]string{
			"check lateral view": `{"agreement":false,"conflict":"mirrored_frame"}`,
		},
	})
	if err != nil {
		t.Fatalf("NewDeterministicAdapter: %v", err)
	}
	workerAudited, err := NewAuditedInvoker(remoteCard, workerDet, AuditPolicy{DefaultTimeout: time.Second})
	if err != nil {
		t.Fatalf("NewAuditedInvoker: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen loopback: %v", err)
	}
	defer ln.Close()

	httpSrv := &http.Server{
		Handler: NewComlinkHTTPHandler("peer-gpu-1", workerAudited),
	}
	go func() {
		_ = httpSrv.Serve(ln)
	}()
	defer httpSrv.Close()

	loopbackURL := "http://" + ln.Addr().String()
	transport, err := NewComlinkHTTPTransport(loopbackURL, &http.Client{Timeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("NewComlinkHTTPTransport: %v", err)
	}

	comlinkAdapter, err := NewComlinkRemoteAdapter(ComlinkRemoteConfig{
		Card:           remoteCard,
		Transport:      transport,
		ExpectedPeerID: "peer-gpu-1",
	})
	if err != nil {
		t.Fatalf("NewComlinkRemoteAdapter: %v", err)
	}

	callerAudited, err := NewAuditedInvoker(remoteCard, comlinkAdapter, AuditPolicy{
		DefaultTimeout:      2 * time.Second,
		TotalTokenBudget:    1000,
		EnforceCapabilities: true,
	})
	if err != nil {
		t.Fatalf("NewAuditedInvoker caller: %v", err)
	}

	inv := Invocation{Prompt: "check lateral view", RequireJSON: true}
	reply, err := callerAudited.Invoke(context.Background(), inv)
	if err != nil {
		t.Fatalf("callerAudited.Invoke(ComlinkRemote): %v", err)
	}
	if err := VerifyAttestation(inv, reply); err != nil {
		t.Fatalf("VerifyAttestation: %v", err)
	}
	if string(reply.ParsedJSON) != `{"agreement":false,"conflict":"mirrored_frame"}` {
		t.Fatalf("unexpected remote parsed JSON: %s", reply.ParsedJSON)
	}

	// Mock transport fail-closed security checks.
	goodInDigest, _ := inv.Digest()
	validReply := AttestedReply{
		Model:         remoteCard.Identity,
		FailureDomain: remoteCard.Domain,
		Text:          `{"ok":true}`,
		ParsedJSON:    json.RawMessage(`{"ok":true}`),
		InputDigest:   goodInDigest,
		Usage:         TokenUsage{InputTokens: 5, OutputTokens: 3, TotalTokens: 8},
	}
	validReply.OutputDigest = ComputeOutputDigest(validReply)

	mockCases := []struct {
		name    string
		resp    RemoteInvocationResponse
		wantErr error
	}{
		{
			name: "wrong peer id fails closed",
			resp: RemoteInvocationResponse{
				ProtocolVersion: ComlinkModelProtocolV1,
				PeerID:          "spoofed-peer",
				Reply:           validReply.Clone(),
			},
			wantErr: ErrRemoteInvocation,
		},
		{
			name: "tampered remote text fails closed on output digest",
			resp: func() RemoteInvocationResponse {
				r := validReply.Clone()
				r.Text = `{"ok":false}`
				return RemoteInvocationResponse{ProtocolVersion: ComlinkModelProtocolV1, PeerID: "peer-gpu-1", Reply: r}
			}(),
			wantErr: ErrDigestMismatch,
		},
		{
			name: "missing remote output digest fails closed",
			resp: func() RemoteInvocationResponse {
				r := validReply.Clone()
				r.OutputDigest = ""
				return RemoteInvocationResponse{ProtocolVersion: ComlinkModelProtocolV1, PeerID: "peer-gpu-1", Reply: r}
			}(),
			wantErr: ErrDigestMismatch,
		},
		{
			name: "mismatched remote input digest fails closed",
			resp: func() RemoteInvocationResponse {
				r := validReply.Clone()
				r.InputDigest = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
				return RemoteInvocationResponse{ProtocolVersion: ComlinkModelProtocolV1, PeerID: "peer-gpu-1", Reply: r}
			}(),
			wantErr: ErrDigestMismatch,
		},
		{
			name: "remote failure domain mismatch fails closed",
			resp: func() RemoteInvocationResponse {
				r := validReply.Clone()
				r.FailureDomain.Provider = "hijacked-provider"
				return RemoteInvocationResponse{ProtocolVersion: ComlinkModelProtocolV1, PeerID: "peer-gpu-1", Reply: r}
			}(),
			wantErr: ErrDomainMismatch,
		},
		{
			name: "remote model name mismatch fails closed",
			resp: func() RemoteInvocationResponse {
				r := validReply.Clone()
				r.Model.Name = "spoofed-model-name"
				return RemoteInvocationResponse{ProtocolVersion: ComlinkModelProtocolV1, PeerID: "peer-gpu-1", Reply: r}
			}(),
			wantErr: ErrModelMismatch,
		},
	}

	for _, tc := range mockCases {
		t.Run(tc.name, func(t *testing.T) {
			mockAdapter, err := NewComlinkRemoteAdapter(ComlinkRemoteConfig{
				Card:           remoteCard,
				ExpectedPeerID: "peer-gpu-1",
				Transport: RemoteTransportFunc(func(ctx context.Context, req RemoteInvocationRequest) (RemoteInvocationResponse, error) {
					return tc.resp, nil
				}),
			})
			if err != nil {
				t.Fatalf("NewComlinkRemoteAdapter mock: %v", err)
			}
			if _, err := mockAdapter.Invoke(context.Background(), inv); !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected %v, got %v", tc.wantErr, err)
			}
		})
	}

	// Unenriched remote JSON reply (ParsedJSON nil, OutputDigest & ReceiptDigest computed over
	// empty ParsedJSON) + partial FailureDomain must verify BEFORE mutation, then enrich & backfill.
	t.Run("unenriched remote json reply and partial failure domain", func(t *testing.T) {
		unenriched := AttestedReply{
			Model:         ModelIdentity{ID: remoteCard.Identity.ID},
			FailureDomain: FailureDomain{Provider: remoteCard.Domain.Provider},
			Text:          `{"ok":true}`,
			InputDigest:   goodInDigest,
			Usage:         TokenUsage{InputTokens: 5, OutputTokens: 3, TotalTokens: 8},
		}
		unenriched.OutputDigest = ComputeOutputDigest(unenriched)
		unenriched.ReceiptDigest = ComputeReceiptDigest(unenriched)

		mockAdapter, err := NewComlinkRemoteAdapter(ComlinkRemoteConfig{
			Card:           remoteCard,
			ExpectedPeerID: "peer-gpu-1",
			Transport: RemoteTransportFunc(func(ctx context.Context, req RemoteInvocationRequest) (RemoteInvocationResponse, error) {
				return RemoteInvocationResponse{
					ProtocolVersion: ComlinkModelProtocolV1,
					PeerID:          "peer-gpu-1",
					Reply:           unenriched,
				}, nil
			}),
		})
		if err != nil {
			t.Fatalf("NewComlinkRemoteAdapter unenriched: %v", err)
		}
		got, err := mockAdapter.Invoke(context.Background(), inv)
		if err != nil {
			t.Fatalf("mockAdapter.Invoke unenriched: %v", err)
		}
		if string(got.ParsedJSON) != `{"ok":true}` {
			t.Fatalf("expected ParsedJSON populated, got %q", got.ParsedJSON)
		}
		if err := got.FailureDomain.ValidateForDiversity(); err != nil {
			t.Fatalf("expected backfilled FailureDomain, got %v (%+v)", err, got.FailureDomain)
		}
		if err := VerifyAttestation(inv, got); err != nil {
			t.Fatalf("VerifyAttestation failed: %v", err)
		}
	})

	// NewComlinkHTTPHandler must reject payloads exceeding defaultMaxResponseBytes with 413.
	t.Run("http handler rejects oversized request body", func(t *testing.T) {
		handler := NewComlinkHTTPHandler("peer-gpu-1", workerAudited)
		oversized := bytes.Repeat([]byte("a"), int(defaultMaxResponseBytes)+1)
		req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(oversized))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected HTTP 413 RequestEntityTooLarge, got %d body=%s", rec.Code, rec.Body.String())
		}
		var errResp RemoteInvocationResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
			t.Fatalf("decode handler error response: %v", err)
		}
		if errResp.ErrorCode != "request_too_large" {
			t.Fatalf("expected error_code request_too_large, got %q", errResp.ErrorCode)
		}
	})
}
