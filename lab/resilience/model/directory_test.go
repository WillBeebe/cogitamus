package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func makeTestCard(id, name, provider, endpoint, family, cluster string, caps ...Capability) ModelCard {
	return ModelCard{
		Identity: ModelIdentity{
			ID:      id,
			Name:    name,
			Version: "v1",
		},
		Domain: FailureDomain{
			Provider:        provider,
			ServiceEndpoint: endpoint,
			ModelFamily:     family,
			HostCluster:     cluster,
		},
		Capabilities:     caps,
		MaxContextTokens: 8192,
		MaxOutputTokens:  2048,
	}
}

func TestInvocationDigestAndMediaAttestation(t *testing.T) {
	tempZero := 0.0
	negZero := -tempZero
	seed := int64(17)
	img := []byte("fake-jpeg-bytes-123")
	sum := sha256.Sum256(img)
	rawHex := hex.EncodeToString(sum[:])

	inv1 := Invocation{
		Model:        "qwen-2b",
		SystemPrompt: "Be concise.",
		Prompt:       "Where is the red mug?",
		Media: []MediaInput{
			{Kind: "image", MIMEType: "image/jpeg", Data: img, SHA256: rawHex, Label: "cam-1"},
		},
		Temperature:     &tempZero,
		Seed:            &seed,
		MaxOutputTokens: 128,
		RequireJSON:     true,
		JSONSchema:      json.RawMessage(`{ "type": "object", "properties": { "pos": { "type": "string" } } }`),
		Metadata:        map[string]string{"a": "1", "b": "2"},
	}
	inv2 := Invocation{
		Model:        "qwen-2b",
		SystemPrompt: "Be concise.",
		Prompt:       "Where is the red mug?",
		Media: []MediaInput{
			{Kind: "image", MIMEType: "image/jpeg", Data: img, SHA256: "SHA256:" + rawHex, Label: "cam-1"},
		},
		Temperature:     &negZero,
		Seed:            &seed,
		MaxOutputTokens: 128,
		RequireJSON:     true,
		JSONSchema:      json.RawMessage(`{"type":"object","properties":{"pos":{"type":"string"}}}`),
		Metadata:        map[string]string{"b": "2", "a": "1"},
	}

	d1, err := inv1.Digest()
	if err != nil {
		t.Fatalf("inv1.Digest: %v", err)
	}
	d2, err := inv2.Digest()
	if err != nil {
		t.Fatalf("inv2.Digest: %v", err)
	}
	if d1 != d2 {
		t.Fatalf("expected canonical digests to match, got %s vs %s", d1, d2)
	}

	// Changing a single byte of media or prompt must change the digest.
	inv3 := inv1.Clone()
	inv3.Media[0].Data[0] ^= 0xff
	inv3.Media[0].SHA256 = ""
	d3, err := inv3.Digest()
	if err != nil {
		t.Fatalf("inv3.Digest: %v", err)
	}
	if d3 == d1 {
		t.Fatal("expected different media bytes to yield distinct input digest")
	}

	// Declared media SHA-256 mismatch must fail closed.
	badMedia := inv1.Clone()
	badMedia.Media[0].Data[0] ^= 0x01
	if _, err := badMedia.Digest(); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch for media tampering, got %v", err)
	}
}

func TestModelDirectorySelectionAndIsolation(t *testing.T) {
	dir, err := NewModelDirectory(
		ModelCard{
			Identity:         ModelIdentity{ID: "cloud-expensive", Name: "gpt-6-luna"},
			Domain:           FailureDomain{Provider: "openai", ServiceEndpoint: "https://api.openai.com/v1", ModelFamily: "luna", HostCluster: "us-east"},
			Capabilities:     []Capability{CapabilityText, CapabilityVision, CapabilityStructuredJSON},
			MaxContextTokens: 32768,
			MaxOutputTokens:  4096,
			CostPer1KTokens:  0.02,
			TypicalLatency:   300 * time.Millisecond,
		},
		ModelCard{
			Identity:         ModelIdentity{ID: "local-qwen", Name: "qwen3-vl:2b-instruct"},
			Domain:           FailureDomain{Provider: "ollama", ServiceEndpoint: "http://127.0.0.1:4191", ModelFamily: "qwen3", HostCluster: "local-gpu"},
			Capabilities:     []Capability{CapabilityText, CapabilityVision, CapabilityStructuredJSON, CapabilityDeterministicSeed},
			MaxContextTokens: 8192,
			MaxOutputTokens:  2048,
			CostPer1KTokens:  0,
			TypicalLatency:   120 * time.Millisecond,
			Local:            true,
		},
	)
	if err != nil {
		t.Fatalf("NewModelDirectory: %v", err)
	}

	// Duplicate ID must fail closed.
	if err := dir.Register(makeTestCard("local-qwen", "other", "p", "e", "f", "c", CapabilityText)); !errors.Is(err, ErrDuplicateModel) {
		t.Fatalf("expected ErrDuplicateModel, got %v", err)
	}

	// Mutating retrieved card must not affect directory state.
	got, err := dir.Get("local-qwen")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got.Capabilities[0] = "mutated"
	got2, err := dir.Get("local-qwen")
	if err != nil {
		t.Fatalf("Get 2: %v", err)
	}
	if got2.Capabilities[0] != CapabilityText {
		t.Fatalf("directory state mutated through returned clone: %v", got2.Capabilities)
	}

	// Select honors capabilities, context, seed, and cost ranking.
	sel, err := dir.Select(ModelRequirement{
		Capabilities:       []Capability{CapabilityVision},
		RequireJSON:        true,
		RequireSeedSupport: true,
		MinContextTokens:   8192,
	})
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if sel.Identity.ID != "local-qwen" {
		t.Fatalf("Select picked %s, want local-qwen", sel.Identity.ID)
	}

	// Disabling local-qwen removes it from Select.
	if err := dir.SetDisabled("local-qwen", true); err != nil {
		t.Fatalf("SetDisabled: %v", err)
	}
	sel, err = dir.Select(ModelRequirement{Capabilities: []Capability{CapabilityVision}, RequireJSON: true})
	if err != nil {
		t.Fatalf("Select after disable: %v", err)
	}
	if sel.Identity.ID != "cloud-expensive" {
		t.Fatalf("Select picked %s, want cloud-expensive", sel.Identity.ID)
	}
	if _, err := dir.Select(ModelRequirement{RequireSeedSupport: true}); !errors.Is(err, ErrModelNotFound) {
		t.Fatalf("expected ErrModelNotFound when seed support disabled, got %v", err)
	}
}

func TestSelectDiversePairFailClosedOnEveryAxis(t *testing.T) {
	base := makeTestCard("model-a", "distinct-name-alpha", "ollama", "http://127.0.0.1:4191/v1", "qwen3", "cluster-a", CapabilityText, CapabilityVision)

	cases := []struct {
		name string
		b    ModelCard
	}{
		{
			name: "shared provider despite distinct model names",
			b:    makeTestCard("model-b", "distinct-name-beta", "Ollama", "http://10.0.0.2:8080/v1", "llama3", "cluster-b", CapabilityText, CapabilityVision),
		},
		{
			name: "shared service endpoint normalized trailing slash and default port",
			b:    makeTestCard("model-b", "distinct-name-beta", "vllm", "HTTP://127.0.0.1:4191/v1/", "llama3", "cluster-b", CapabilityText, CapabilityVision),
		},
		{
			name: "shared https default port endpoint",
			b:    makeTestCard("model-b", "distinct-name-beta", "vllm", "https://api.example.com:443/v1", "llama3", "cluster-b", CapabilityText, CapabilityVision),
		},
		{
			name: "shared model family across different providers and names",
			b:    makeTestCard("model-b", "qwen3-vl-32b-cloud", "together", "https://api.together.xyz/v1", "Qwen3", "cluster-b", CapabilityText, CapabilityVision),
		},
		{
			name: "shared host cluster",
			b:    makeTestCard("model-b", "distinct-name-beta", "vllm", "http://127.0.0.1:4192/v1", "llama3", "CLUSTER-A", CapabilityText, CapabilityVision),
		},
		{
			name: "incomplete failure domain missing host_cluster fails closed",
			b:    makeTestCard("model-b", "distinct-name-beta", "openai", "https://api.openai.com/v1", "gpt-6", "", CapabilityText, CapabilityVision),
		},
		{
			name: "incomplete failure domain missing service_endpoint fails closed",
			b:    makeTestCard("model-b", "distinct-name-beta", "openai", "", "gpt-6", "cluster-b", CapabilityText, CapabilityVision),
		},
		{
			name: "incomplete failure domain missing model_family fails closed",
			b:    makeTestCard("model-b", "distinct-name-beta", "openai", "https://api.openai.com/v1", "", "cluster-b", CapabilityText, CapabilityVision),
		},
		{
			name: "incomplete failure domain missing provider fails closed",
			b:    makeTestCard("model-b", "distinct-name-beta", "", "https://api.openai.com/v1", "gpt-6", "cluster-b", CapabilityText, CapabilityVision),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := base.Clone()
			if tc.name == "shared https default port endpoint" {
				a.Domain.ServiceEndpoint = "https://api.example.com/v1/"
			}
			dir, err := NewModelDirectory(a, tc.b)
			if err != nil {
				t.Fatalf("NewModelDirectory: %v", err)
			}
			if _, _, err := dir.SelectDiversePair(ModelRequirement{Capabilities: []Capability{CapabilityVision}}); !errors.Is(err, ErrNoDiverseFailureDomain) {
				t.Fatalf("expected ErrNoDiverseFailureDomain, got %v", err)
			}
			if _, err := dir.SelectDiverseSet(ModelRequirement{Capabilities: []Capability{CapabilityVision}}, 2); !errors.Is(err, ErrNoDiverseFailureDomain) {
				t.Fatalf("SelectDiverseSet expected ErrNoDiverseFailureDomain, got %v", err)
			}
		})
	}
}

func TestSelectDiversePairAndSetNonGreedyBacktracking(t *testing.T) {
	// A (cheapest) conflicts with B on HostCluster and with C on Provider.
	// Only (B, C) is mutually diverse across all 4 axes!
	a := makeTestCard("a-cheapest", "model-a", "prov-1", "https://e1.example/v1", "fam-1", "cluster-1", CapabilityText)
	a.CostPer1KTokens = 0.001
	b := makeTestCard("b-mid", "model-b", "prov-2", "https://e2.example/v1", "fam-2", "cluster-1", CapabilityText)
	b.CostPer1KTokens = 0.010
	c := makeTestCard("c-mid", "model-c", "prov-1", "https://e3.example/v1", "fam-3", "cluster-2", CapabilityText)
	c.CostPer1KTokens = 0.020
	d := makeTestCard("d-fourth", "model-d", "prov-3", "https://e4.example/v1", "fam-4", "cluster-3", CapabilityText)
	d.CostPer1KTokens = 0.030

	dir, err := NewModelDirectory(a, b, c, d)
	if err != nil {
		t.Fatalf("NewModelDirectory: %v", err)
	}

	first, second, err := dir.SelectDiversePair(ModelRequirement{Capabilities: []Capability{CapabilityText}})
	if err != nil {
		t.Fatalf("SelectDiversePair: %v", err)
	}
	if _, conflict := first.Domain.ConflictsWith(second.Domain); conflict {
		t.Fatalf("returned pair has domain conflict: %+v vs %+v", first.Domain, second.Domain)
	}
	// Lowest-cost diverse pair should be (a, d) or (b, c); since a has cost 0.001 and d has 0.030,
	// backtracking picks (a, d) first! Let's also test without d so (b, c) MUST be chosen.
	dir3, err := NewModelDirectory(a, b, c)
	if err != nil {
		t.Fatalf("NewModelDirectory(a,b,c): %v", err)
	}
	p1, p2, err := dir3.SelectDiversePair(ModelRequirement{Capabilities: []Capability{CapabilityText}})
	if err != nil {
		t.Fatalf("SelectDiversePair(a,b,c) failed: %v", err)
	}
	if p1.Identity.ID != "b-mid" || p2.Identity.ID != "c-mid" {
		t.Fatalf("expected non-greedy backtracking to choose (b-mid, c-mid), got (%s, %s)", p1.Identity.ID, p2.Identity.ID)
	}

	// SelectDiverseSet(3) over {a, b, c, d}: {b, c, d} are pairwise diverse across all 4 axes.
	set3, err := dir.SelectDiverseSet(ModelRequirement{Capabilities: []Capability{CapabilityText}}, 3)
	if err != nil {
		t.Fatalf("SelectDiverseSet(3): %v", err)
	}
	if len(set3) != 3 {
		t.Fatalf("expected 3 models, got %d", len(set3))
	}
	for i := range set3 {
		for j := i + 1; j < len(set3); j++ {
			if reason, conflict := set3[i].Domain.ConflictsWith(set3[j].Domain); conflict {
				t.Fatalf("set3[%d] vs set3[%d] conflict: %s", i, j, reason)
			}
		}
	}

	// Asking for 4 diverse models from {a, b, c, d} must fail closed.
	if _, err := dir.SelectDiverseSet(ModelRequirement{Capabilities: []Capability{CapabilityText}}, 4); !errors.Is(err, ErrNoDiverseFailureDomain) {
		t.Fatalf("expected ErrNoDiverseFailureDomain for 4 models, got %v", err)
	}
}

func TestModelDirectoryConcurrentRace(t *testing.T) {
	var dir ModelDirectory
	for i := range 6 {
		c := makeTestCard(
			fmt.Sprintf("m-%d", i),
			fmt.Sprintf("model-%d", i),
			fmt.Sprintf("prov-%d", i),
			fmt.Sprintf("https://ep-%d.local/v1", i),
			fmt.Sprintf("fam-%d", i),
			fmt.Sprintf("cluster-%d", i),
			CapabilityText,
		)
		if err := dir.Register(c); err != nil {
			t.Fatalf("Register %d: %v", i, err)
		}
	}

	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for step := range 20 {
				if step%5 == 0 {
					_ = dir.Register(makeTestCard(
						fmt.Sprintf("dyn-%d-%d", id, step),
						"dyn",
						fmt.Sprintf("dp-%d-%d", id, step),
						fmt.Sprintf("https://de-%d-%d.local/v1", id, step),
						fmt.Sprintf("df-%d-%d", id, step),
						fmt.Sprintf("dc-%d-%d", id, step),
						CapabilityText,
					))
				}
				_ = dir.List()
				_, _ = dir.Select(ModelRequirement{Capabilities: []Capability{CapabilityText}})
				_, _, _ = dir.SelectDiversePair(ModelRequirement{Capabilities: []Capability{CapabilityText}})
			}
		}(g)
	}
	wg.Wait()
}
