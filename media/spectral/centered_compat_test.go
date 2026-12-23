package spectral

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/WillBeebe/fari/wire/million"
	wirespectral "github.com/WillBeebe/fari/wire/spectral"
)

const (
	centeredV1SchemaBytes  = 1061
	centeredV1SchemaSHA256 = "09e4f9ec7ad95d4a73899cf2dd534cc10b3ebee4181a71e3fc038d4bb4e0941f"
	centeredV1BundleDigest = "f4610d135203c8d3c254a30449d5ec1fe024e156216c08319954a0abd29431ac"
)

type centeredCompatVector struct {
	N                int
	WantCount        int
	NaivePaddedCount int
	LastHop          uint64
	LastCenter       int64
	LastSupportStart int64
	LastSupportEnd   int64 // exclusive, unpadded input coordinates
	Words            []million.Word
}

var centeredCompatVectors = []centeredCompatVector{
	{
		N:                1,
		WantCount:        1,
		NaivePaddedCount: 1,
		LastHop:          0,
		LastCenter:       0,
		LastSupportStart: -1024,
		LastSupportEnd:   1024,
		Words: []million.Word{
			{999999, 999999, 999999, 999999, 999999, 999999, 999999, 999999},
		},
	},
	{
		N:                511,
		WantCount:        1,
		NaivePaddedCount: 2,
		LastHop:          0,
		LastCenter:       0,
		LastSupportStart: -1024,
		LastSupportEnd:   1024,
		Words: []million.Word{
			{857372, 706868, 707499, 996956, 598880, 578074, 728397, 716965},
		},
	},
	{
		N:                512,
		WantCount:        2,
		NaivePaddedCount: 2,
		LastHop:          1,
		LastCenter:       512,
		LastSupportStart: -512,
		LastSupportEnd:   1536,
		Words: []million.Word{
			{857372, 706868, 707499, 996957, 598880, 578074, 728397, 716965},
			{857372, 686667, 677399, 997159, 598880, 598074, 728397, 716965},
		},
	},
	{
		N:                1023,
		WantCount:        2,
		NaivePaddedCount: 3,
		LastHop:          1,
		LastCenter:       512,
		LastSupportStart: -512,
		LastSupportEnd:   1536,
		Words: []million.Word{
			{857373, 706867, 697299, 996755, 588880, 568074, 728297, 706865},
			{867273, 696564, 636699, 996255, 578979, 568073, 728297, 706865},
		},
	},
	{
		N:                1024,
		WantCount:        3,
		NaivePaddedCount: 3,
		LastHop:          2,
		LastCenter:       1024,
		LastSupportStart: 0,
		LastSupportEnd:   2048,
		Words: []million.Word{
			{857373, 706867, 697299, 996755, 588880, 568074, 728297, 706865},
			{867273, 686464, 636699, 996255, 588979, 568073, 718297, 706865},
			{857272, 686465, 657199, 996962, 648980, 628074, 728297, 716965},
		},
	},
	{
		N:                2048,
		WantCount:        5,
		NaivePaddedCount: 5,
		LastHop:          4,
		LastCenter:       2048,
		LastSupportStart: 1024,
		LastSupportEnd:   3072,
		Words: []million.Word{
			{857373, 706867, 697299, 996755, 588880, 568074, 728297, 706865},
			{867273, 696463, 626499, 996154, 568879, 548073, 718197, 706865},
			{867274, 686463, 596299, 995954, 558979, 548073, 718197, 706865},
			{867273, 686463, 616499, 996156, 588979, 558073, 718197, 706865},
			{857272, 686466, 677399, 996863, 668979, 588073, 728297, 716865},
		},
	},
	{
		N:                2049,
		WantCount:        5,
		NaivePaddedCount: 5,
		LastHop:          4,
		LastCenter:       2048,
		LastSupportStart: 1024,
		LastSupportEnd:   3072,
		Words: []million.Word{
			{857373, 706867, 697299, 996755, 588880, 568074, 728297, 706865},
			{867273, 696463, 626499, 996154, 568879, 548073, 718197, 706865},
			{867274, 686463, 596299, 995954, 558979, 548073, 718197, 706865},
			{867273, 686463, 616499, 996156, 588979, 558073, 718197, 706865},
			{857272, 686466, 677399, 996862, 668979, 588073, 728297, 716965},
		},
	},
	{
		N:                2559,
		WantCount:        5,
		NaivePaddedCount: 6,
		LastHop:          4,
		LastCenter:       2048,
		LastSupportStart: 1024,
		LastSupportEnd:   3072,
		Words: []million.Word{
			{857373, 706867, 697299, 996755, 588880, 568074, 728297, 706865},
			{867273, 696463, 626499, 996154, 568879, 548073, 718197, 706865},
			{867274, 686463, 596299, 995954, 558979, 548073, 718197, 706865},
			{867274, 686463, 596299, 995954, 558979, 548073, 718197, 706865},
			{867274, 686463, 606399, 996256, 578979, 558073, 718197, 706865},
		},
	},
	{
		N:                2560,
		WantCount:        6,
		NaivePaddedCount: 6,
		LastHop:          5,
		LastCenter:       2560,
		LastSupportStart: 1536,
		LastSupportEnd:   3584,
		Words: []million.Word{
			{857373, 706867, 697299, 996755, 588880, 568074, 728297, 706865},
			{867273, 696463, 626499, 996154, 568879, 548073, 718197, 706865},
			{867274, 686463, 596299, 995954, 558979, 548073, 718197, 706865},
			{867274, 686463, 596299, 995954, 558979, 548073, 718197, 706865},
			{867274, 686463, 606399, 996256, 578979, 558073, 718197, 706865},
			{857374, 686466, 657099, 997163, 648979, 578074, 728297, 716865},
		},
	},
}

func referenceCenteredPaddedWords(t *testing.T, pcm []byte, rightPad int) []million.Word {
	t.Helper()
	if len(pcm)%StereoFrameBytes != 0 || len(pcm) == 0 {
		t.Fatalf("invalid pcm byte length %d", len(pcm))
	}
	n := len(pcm) / StereoFrameBytes
	padded := make([]float32, (CenteredLookahead+n+rightPad)*2)
	for i := range n {
		l := math.Float32frombits(binary.LittleEndian.Uint32(pcm[8*i:]))
		r := math.Float32frombits(binary.LittleEndian.Uint32(pcm[8*i+4:]))
		padded[2*(CenteredLookahead+i)] = l
		padded[2*(CenteredLookahead+i)+1] = r
	}
	// Put a non-zero sentinel at the 1025th trailing pad sample (index 1024+N+1024)
	// when rightPad > 1024 to prove no authoritative v1 hop reads past N+1024 exclusive.
	if rightPad > CenteredLookahead {
		sentinel := CenteredLookahead + n + CenteredLookahead
		padded[2*sentinel] = 1e6
		padded[2*sentinel+1] = -1e6
	}
	count := n/HopFrames + 1
	spec := newSpectrum()
	out := make([]million.Word, 0, count)
	var win [fftWidth * 2]float32
	for h := range count {
		start := h * HopFrames
		end := start + fftWidth
		if end > CenteredLookahead+n+CenteredLookahead {
			t.Fatalf("hop %d padded slice [%d,%d) exceeds N+1024 bound (%d)", h, start, end, CenteredLookahead+n+CenteredLookahead)
		}
		copy(win[:], padded[2*start:2*end])
		levels := spec.measure(&win)
		var word million.Word
		for j := range word {
			id, err := million.EncodeBands([3]float64(levels[3*j : 3*j+3]))
			if err != nil {
				t.Fatalf("hop %d encode band group %d: %v", h, j, err)
			}
			word[j] = id
		}
		out = append(out, word)
	}
	return out
}

func TestCenteredV1SchemaDigestUnchanged(t *testing.T) {
	body := []byte(wirespectral.Schema())
	if len(body) != centeredV1SchemaBytes {
		t.Fatalf("wirespectral.Schema() length = %d, want %d", len(body), centeredV1SchemaBytes)
	}
	gotSHA := fmt.Sprintf("%x", sha256.Sum256(body))
	if gotSHA != centeredV1SchemaSHA256 {
		t.Fatalf("wirespectral.Schema() sha256 = %s, want %s", gotSHA, centeredV1SchemaSHA256)
	}
	if wirespectral.Bundle != centeredV1BundleDigest {
		t.Fatalf("wirespectral.Bundle = %s, want %s", wirespectral.Bundle, centeredV1BundleDigest)
	}
	gotBundle, err := million.BundleDigest(gotSHA)
	if err != nil {
		t.Fatalf("million.BundleDigest: %v", err)
	}
	if gotBundle != centeredV1BundleDigest {
		t.Fatalf("million.BundleDigest = %s, want %s", gotBundle, centeredV1BundleDigest)
	}
	var spec struct {
		Schema         string `json:"schema"`
		Profile        string `json:"profile"`
		PaddingSamples [2]int `json:"padding_samples"`
		HopSamples     int    `json:"hop_samples"`
		Count          string `json:"count"`
	}
	if err := json.Unmarshal(body, &spec); err != nil {
		t.Fatalf("unmarshal wirespectral.Schema(): %v", err)
	}
	if spec.Schema != "cogitamus/spectral-24-million/v1" ||
		spec.Profile != wirespectral.Profile ||
		spec.PaddingSamples != [2]int{1024, 1025} ||
		spec.HopSamples != HopFrames ||
		spec.Count != "floor(unpadded_stereo_frame_count/512) + 1" {
		t.Fatalf("unexpected spectral-v1 contract fields: %+v", spec)
	}
}

func TestCenteredV1CompatGoldenVectors(t *testing.T) {
	for _, tc := range centeredCompatVectors {
		t.Run(fmt.Sprintf("N=%d", tc.N), func(t *testing.T) {
			pcm := testStereo(tc.N)

			// 1. Authoritative count floor(N/512)+1 vs naive [1024,1025] window count floor((N+1)/512)+1.
			wantCount := tc.N/HopFrames + 1
			if wantCount != tc.WantCount || len(tc.Words) != tc.WantCount {
				t.Fatalf("authoritative count mismatch: floor(%d/512)+1=%d want=%d words=%d", tc.N, wantCount, tc.WantCount, len(tc.Words))
			}
			naiveCount := (tc.N+1)/HopFrames + 1
			if naiveCount != tc.NaivePaddedCount {
				t.Fatalf("naive count = %d, want %d", naiveCount, tc.NaivePaddedCount)
			}
			if tc.N%HopFrames == HopFrames-1 && naiveCount != wantCount+1 {
				t.Fatalf("expected +1 naive discrepancy at N=%d", tc.N)
			}

			// 2. Reference Analyze() matches hardcoded golden words and authoritative count.
			var analyzeWords []million.Word
			if err := Analyze(bytes.NewReader(pcm), func(hop uint64, w million.Word) error {
				if hop != uint64(len(analyzeWords)) {
					t.Fatalf("Analyze hop index = %d, want %d", hop, len(analyzeWords))
				}
				analyzeWords = append(analyzeWords, w)
				return nil
			}); err != nil {
				t.Fatalf("Analyze(N=%d): %v", tc.N, err)
			}
			if len(analyzeWords) != tc.WantCount {
				t.Fatalf("Analyze count = %d, want %d", len(analyzeWords), tc.WantCount)
			}
			if !slices.Equal(analyzeWords, tc.Words) {
				t.Fatalf("Analyze words mismatch:\ngot:  %v\nwant: %v", analyzeWords, tc.Words)
			}

			// 3. Independent direct padded-FFT reference confirms 1024 right padding suffices and
			//    a sentinel in the 1025th trailing pad sample has zero effect.
			ref1024 := referenceCenteredPaddedWords(t, pcm, CenteredLookahead)
			ref1025 := referenceCenteredPaddedWords(t, pcm, CenteredLookahead+1)
			if !slices.Equal(ref1024, tc.Words) || !slices.Equal(ref1025, tc.Words) {
				t.Fatalf("padded reference mismatch (1024 vs 1025 sentinel) at N=%d", tc.N)
			}

			// 4. NextWindowBounds(ModeCentered) produces exact unclipped centered supports
			//    ending no later than N + 1024 exclusive and stops strictly after LastHop.
			var bounds []WindowBounds
			for nextSample := uint64(0); ; nextSample += HopFrames {
				b, ok := NextWindowBounds(ModeCentered, nextSample, uint64(tc.N), true)
				if !ok {
					break
				}
				bounds = append(bounds, b)
			}
			if len(bounds) != tc.WantCount {
				t.Fatalf("NextWindowBounds(ModeCentered) count = %d, want %d", len(bounds), tc.WantCount)
			}
			last := bounds[len(bounds)-1]
			if uint64(len(bounds)-1) != tc.LastHop ||
				int64(last.SampleIndex) != tc.LastCenter ||
				last.WindowStart != tc.LastSupportStart ||
				last.WindowEnd != tc.LastSupportEnd {
				t.Fatalf("last bounds = %+v, want hop=%d center=%d support=[%d,%d)",
					last, tc.LastHop, tc.LastCenter, tc.LastSupportStart, tc.LastSupportEnd)
			}
			if last.WindowEnd > int64(tc.N)+CenteredLookahead {
				t.Fatalf("last centered support end %d exceeds N+1024 (%d)", last.WindowEnd, int64(tc.N)+CenteredLookahead)
			}
			if (tc.N%HopFrames == 0) != (last.WindowEnd == int64(tc.N)+CenteredLookahead) {
				t.Fatalf("N=%d: last WindowEnd==N+1024 (%v) must hold iff N%%512==0", tc.N, last.WindowEnd == int64(tc.N)+CenteredLookahead)
			}
			// Verify one step beyond LastHop is rejected (no phantom naive hop at N=511/1023/2559).
			if _, ok := NextWindowBounds(ModeCentered, uint64(tc.WantCount)*HopFrames, uint64(tc.N), true); ok {
				t.Fatalf("NextWindowBounds unexpectedly accepted phantom hop %d at N=%d", tc.WantCount, tc.N)
			}

			// 5. StreamAnalyzer(ModeCentered) matches Analyze bit-for-bit across both contiguous
			//    and fragmented chunking.
			for _, chunkBytes := range []int{len(pcm), 137 * StereoFrameBytes, 7} {
				sa, err := NewStreamAnalyzer(ModeCentered)
				if err != nil {
					t.Fatalf("NewStreamAnalyzer(ModeCentered): %v", err)
				}
				var hops []Hop
				for off := 0; off < len(pcm); off += chunkBytes {
					end := min(off+chunkBytes, len(pcm))
					got, err := sa.PushBytes(pcm[off:end])
					if err != nil {
						t.Fatalf("PushBytes(chunk=%d): %v", chunkBytes, err)
					}
					hops = append(hops, got...)
				}
				flushed, err := sa.Flush()
				if err != nil {
					t.Fatalf("Flush(chunk=%d): %v", chunkBytes, err)
				}
				hops = append(hops, flushed...)
				if len(hops) != tc.WantCount {
					t.Fatalf("StreamAnalyzer(ModeCentered, chunk=%d) count = %d, want %d", chunkBytes, len(hops), tc.WantCount)
				}
				for i, h := range hops {
					if h.Hop != uint64(i) || h.SampleIndex != uint64(i*HopFrames) {
						t.Fatalf("chunk=%d hop[%d] = (Hop=%d, SampleIndex=%d), want (%d, %d)",
							chunkBytes, i, h.Hop, h.SampleIndex, i, i*HopFrames)
					}
					if h.Word != tc.Words[i] {
						t.Fatalf("chunk=%d hop %d word = %v, want %v", chunkBytes, i, h.Word, tc.Words[i])
					}
					wantLo := uint64(max(int64(0), int64(h.SampleIndex)-CenteredLookahead))
					wantHi := uint64(min(int64(tc.N), int64(h.SampleIndex)+CenteredLookahead))
					if h.WindowStart != wantLo || h.WindowEnd != wantHi {
						t.Fatalf("chunk=%d hop %d clipped support = [%d,%d), want [%d,%d)",
							chunkBytes, i, h.WindowStart, h.WindowEnd, wantLo, wantHi)
					}
				}
			}

			// 6. Distinguish ModeCentered v1 (floor(N/512)+1) from ModeCausal (ceil(N/512)):
			//    causal mode uses zero lookahead and right-aligned EOF windows, not centered padding.
			causalCount := 0
			if err := AnalyzeMode(bytes.NewReader(pcm), ModeCausal, func(h Hop) error {
				if h.Lookahead != CausalLookahead {
					t.Fatalf("ModeCausal hop %d lookahead = %d, want 0", h.Hop, h.Lookahead)
				}
				causalCount++
				return nil
			}); err != nil {
				t.Fatalf("AnalyzeMode(ModeCausal, N=%d): %v", tc.N, err)
			}
			wantCausalCount := (tc.N + HopFrames - 1) / HopFrames
			if causalCount != wantCausalCount {
				t.Fatalf("ModeCausal count for N=%d = %d, want ceil(N/512)=%d", tc.N, causalCount, wantCausalCount)
			}
			if tc.N%HopFrames == 0 && causalCount == tc.WantCount {
				t.Fatalf("ModeCausal (%d) and ModeCentered (%d) should differ by 1 at exact hop multiple N=%d", causalCount, tc.WantCount, tc.N)
			}
		})
	}
}
