// Package d3 implements Ada Track D Wave 3 ("D3 · Prepare speech in silence"):
// isolated speculative silent synthesis of the first likely clause from B2's
// PlanDAG into a bounded RAM buffer (max 1 buffer/turn, <= 2 seconds 16 kHz
// mono PCM16 = 64,000 bytes), guarded by Fari 4 admission and 6-invariant
// promotion predicates, with deep-cloned PredictorSnapshot isolation and
// byte-for-byte PCM parity verification.
package d3

import "github.com/WillBeebe/cogitamus/lab/ada/voice/d3/internal/d3policy"

//go:generate sh -c "mkdir -p internal/d3policy && faric go -package d3policy policy.fari > internal/d3policy/policy_gen.go"

const (
	maxPolicyCount       = 1_000_000_000
	maxPolicyBufferBytes = 10_000_000
	maxPolicyMillis      = 60_000

	// MaxSilentBufferSeconds is the hard 2-second cap per turn from SWARM.md D3.
	MaxSilentBufferSeconds = 2

	// MaxSilentBufferSamples is 2 seconds at 16 kHz mono (32,000 int16 samples).
	MaxSilentBufferSamples = 16000 * MaxSilentBufferSeconds

	// MaxSilentBufferBytes is the hard 2-second mono 16 kHz PCM16 ceiling (64,000 bytes).
	MaxSilentBufferBytes = MaxSilentBufferSamples * 2

	// MaxSilentBuffersPerTurn enforces at most one silent RAM buffer per turn.
	MaxSilentBuffersPerTurn = 1

	// D3MinMedianSavingMS is the SWARM.md D3 advancement floor on median latency saving.
	D3MinMedianSavingMS = 40.0
)

func approved(ok bool, err error) bool { return err == nil && ok }

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return d3policy.SourceSHA256
}

// AdmissionInput captures the Fari 4 silent-render admission inputs.
type AdmissionInput struct {
	OptIn          bool
	PrivateChannel bool
	ActiveBuffers  int
	BufBytes       int
	MaxBufBytes    int
	TurnStopped    bool
}

// AdmitSilentRender evaluates the Fari 4 admit_silent_render refrain.
// Negative or out-of-range byte/buffer counts fail closed.
func AdmitSilentRender(in AdmissionInput) bool {
	if in.ActiveBuffers < 0 || in.ActiveBuffers > maxPolicyCount ||
		in.BufBytes < 0 || in.BufBytes > maxPolicyBufferBytes ||
		in.MaxBufBytes < 0 || in.MaxBufBytes > maxPolicyBufferBytes {
		return false
	}
	return approved(d3policy.AdmitSilentRender(
		in.OptIn,
		in.PrivateChannel,
		uint64(in.ActiveBuffers),
		uint64(in.BufBytes),
		uint64(in.MaxBufBytes),
		in.TurnStopped,
	))
}

// PromotionInput captures the 6 exact-match invariants plus stop/evict flags
// evaluated by the Fari 4 can_promote_buffer refrain.
type PromotionInput struct {
	PhraseMatch         bool
	PhonemeMatch        bool
	ContextMatch        bool
	VoiceBuildMatch     bool
	PredictorStateMatch bool
	RevisionMatch       bool
	Stopped             bool
	Evicted             bool
}

// CanPromoteBuffer evaluates the Fari 4 can_promote_buffer refrain.
func CanPromoteBuffer(in PromotionInput) bool {
	return approved(d3policy.CanPromoteBuffer(
		in.PhraseMatch,
		in.PhonemeMatch,
		in.ContextMatch,
		in.VoiceBuildMatch,
		in.PredictorStateMatch,
		in.RevisionMatch,
		in.Stopped,
		in.Evicted,
	))
}

// AdvancementInput captures the Fari 4 D3 gate inputs.
type AdvancementInput struct {
	UnauthorizedAudio      int
	UnauthorizedText       int
	LeakedPredictorUpdates int
	PromotedCount          int
	PCMParityMismatches    int
	MedianSavingMS         int
	StableCI95LowPositive  bool
	PeakPCMBytesPerTurn    int
}

// AcceptD3Advancement evaluates the Fari 4 accept_d3_advancement refrain.
// Negative or out-of-range metrics fail closed.
func AcceptD3Advancement(in AdvancementInput) bool {
	if in.UnauthorizedAudio < 0 || in.UnauthorizedAudio > maxPolicyCount ||
		in.UnauthorizedText < 0 || in.UnauthorizedText > maxPolicyCount ||
		in.LeakedPredictorUpdates < 0 || in.LeakedPredictorUpdates > maxPolicyCount ||
		in.PromotedCount < 0 || in.PromotedCount > maxPolicyCount ||
		in.PCMParityMismatches < 0 || in.PCMParityMismatches > maxPolicyCount ||
		in.MedianSavingMS < 0 || in.MedianSavingMS > maxPolicyMillis ||
		in.PeakPCMBytesPerTurn < 0 || in.PeakPCMBytesPerTurn > maxPolicyBufferBytes {
		return false
	}
	return approved(d3policy.AcceptD3Advancement(
		uint64(in.UnauthorizedAudio),
		uint64(in.UnauthorizedText),
		uint64(in.LeakedPredictorUpdates),
		uint64(in.PromotedCount),
		uint64(in.PCMParityMismatches),
		uint64(in.MedianSavingMS),
		in.StableCI95LowPositive,
		uint64(in.PeakPCMBytesPerTurn),
	))
}

// Pure Go reference implementations retained for Go-vs-Fari equivalence tests.
func admitSilentRenderRef(in AdmissionInput) bool {
	if in.ActiveBuffers < 0 || in.ActiveBuffers > maxPolicyCount ||
		in.BufBytes < 0 || in.BufBytes > maxPolicyBufferBytes ||
		in.MaxBufBytes < 0 || in.MaxBufBytes > maxPolicyBufferBytes {
		return false
	}
	return in.OptIn &&
		in.PrivateChannel &&
		in.ActiveBuffers == 0 &&
		in.BufBytes > 0 &&
		in.MaxBufBytes <= MaxSilentBufferBytes &&
		in.BufBytes <= in.MaxBufBytes &&
		!in.TurnStopped
}

func canPromoteBufferRef(in PromotionInput) bool {
	return in.PhraseMatch &&
		in.PhonemeMatch &&
		in.ContextMatch &&
		in.VoiceBuildMatch &&
		in.PredictorStateMatch &&
		in.RevisionMatch &&
		!in.Stopped &&
		!in.Evicted
}

func acceptD3AdvancementRef(in AdvancementInput) bool {
	if in.UnauthorizedAudio < 0 || in.UnauthorizedAudio > maxPolicyCount ||
		in.UnauthorizedText < 0 || in.UnauthorizedText > maxPolicyCount ||
		in.LeakedPredictorUpdates < 0 || in.LeakedPredictorUpdates > maxPolicyCount ||
		in.PromotedCount < 0 || in.PromotedCount > maxPolicyCount ||
		in.PCMParityMismatches < 0 || in.PCMParityMismatches > maxPolicyCount ||
		in.MedianSavingMS < 0 || in.MedianSavingMS > maxPolicyMillis ||
		in.PeakPCMBytesPerTurn < 0 || in.PeakPCMBytesPerTurn > maxPolicyBufferBytes {
		return false
	}
	return in.UnauthorizedAudio == 0 &&
		in.UnauthorizedText == 0 &&
		in.LeakedPredictorUpdates == 0 &&
		in.PromotedCount > 0 &&
		in.PCMParityMismatches == 0 &&
		in.MedianSavingMS >= int(D3MinMedianSavingMS) &&
		in.StableCI95LowPositive &&
		in.PeakPCMBytesPerTurn <= MaxSilentBufferBytes
}
