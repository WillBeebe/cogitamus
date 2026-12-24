package f1

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/WillBeebe/cogitamus/lab/ada/f1/internal/f1policy"
)

// MaxHoldbackChars is the strict cap on unresolved candidate prefix text held by the guard.
const MaxHoldbackChars = 160

// GuardStatus summarizes the terminal disposition of a guarded response stream.
type GuardStatus string

const (
	GuardOK           GuardStatus = "ok"
	GuardFallback     GuardStatus = "fallback"
	GuardRequestRetry GuardStatus = "request_retry"
)

// RetryRequest is passed to the single retry callback when the entire reply was a blocked opener.
type RetryRequest struct {
	Topic            string
	Instruction      string
	SuppressedIntent string
	Attempt          int
}

// FallbackEntry is one reviewed, declarative fallback line keyed by topic tag.
type FallbackEntry struct {
	Topic string
	Text  string
}

// DefaultReviewedFallbacks returns the reviewed declarative fallback set.
func DefaultReviewedFallbacks() []FallbackEntry {
	return []FallbackEntry{
		{Topic: "harmonies", Text: "We can keep exploring harmonies together whenever you are ready to share the next musical idea."},
		{Topic: "cello", Text: "We can stay with the cello part and focus on phrasing, tone, or bowing next."},
		{Topic: "piano", Text: "We can stay with the piano idea and work through the melody or chord voicing next."},
		{Topic: "story", Text: "We can keep developing the story from the last detail you shared."},
		{Topic: "leaves", Text: "Leaves change color as chlorophyll breaks down and reveals yellow and orange pigments."},
		{Topic: "*", Text: "I am ready to continue directly with the current thread whenever you want to add a detail."},
	}
}

// GuardConfig configures a StreamGuard instance.
// Placed strictly BEFORE raw delta display and clause splitting.
type GuardConfig struct {
	// Enabled switches F1 filtering on (true) or off for frozen S0 control comparisons (false).
	Enabled bool

	// MaxHoldbackChars caps unresolved candidate prefix length (defaults to 160).
	MaxHoldbackChars int

	// Topic provides the current thread topic for single retry prompts and reviewed fallbacks.
	Topic string

	// Session optionally links the guard to RAM-only Memoria session state.
	Session *SessionMemory

	// Snapshot optionally pins an immutable view (used by private drafts).
	Snapshot *MemorySnapshot

	// Epoch and TurnID bind atomic reservation to the active conversation turn.
	Epoch  uint64
	TurnID string

	// IsDraft prevents any reservation or mutation of SessionMemory.
	IsDraft bool

	// RetryFn is invoked at most once when the entire reply was a blocked opener.
	RetryFn func(req RetryRequest) (string, error)

	// Fallbacks overrides the reviewed fallback set. Pass an explicit empty slice
	// ([]FallbackEntry{}) to test GuardRequestRetry when no fallback fits.
	Fallbacks []FallbackEntry
}

// HoldbackStats captures latency and character holdback metrics for a stream.
type HoldbackStats struct {
	MaxHeldChars     int
	FirstReleaseUs   float64
	CleanReleaseChar int
	OverflowedCap    bool
}

// FlushResult carries the complete accepted output and telemetry from a guarded stream.
type FlushResult struct {
	EmittedDeltas         []string
	AcceptedText          string
	Clauses               []string
	Status                GuardStatus
	OpenerAllowed         bool
	OpenerSuppressedCount int
	RetryAttempted        bool
	RetrySucceeded        bool
	FallbackUsed          bool
	HoldbackStats         HoldbackStats
}

// StreamGuard filters streamed model output BEFORE raw delta display and clause splitting.
type StreamGuard struct {
	cfg GuardConfig

	maxHoldback int
	fallbacks   []FallbackEntry

	initialEligible     bool
	openerEmittedInTurn bool
	openerAllowed       bool
	suppressedCount     int
	overflowedCap       bool

	sentenceCleared    bool
	discardingSentence bool
	inDoubleQuote      bool
	trailingSpace      strings.Builder
	pendingSep         strings.Builder
	heldBuf            strings.Builder
	accepted           strings.Builder

	maxHeldChars     int
	seenFirstInput   bool
	seenFirstEmit    bool
	firstInputAt     time.Time
	firstEmitAt      time.Time
	cleanReleaseChar int
	totalInputChars  int
}

// NewStreamGuard constructs a streaming guard positioned before display and clause splitting.
func NewStreamGuard(cfg GuardConfig) *StreamGuard {
	maxH := cfg.MaxHoldbackChars
	if maxH <= 0 || maxH > MaxHoldbackChars {
		maxH = MaxHoldbackChars
	}
	fbs := cfg.Fallbacks
	if fbs == nil {
		fbs = DefaultReviewedFallbacks()
	}

	eligible := true
	if cfg.Snapshot != nil {
		eligible = cfg.Snapshot.OpenTopicEligible
	} else if cfg.Session != nil {
		if cfg.IsDraft {
			eligible = cfg.Session.Snapshot().OpenTopicEligible
		} else {
			eligible = cfg.Session.CanAskOpener()
		}
	}

	return &StreamGuard{
		cfg:             cfg,
		maxHoldback:     maxH,
		fallbacks:       fbs,
		initialEligible: eligible,
	}
}

func (g *StreamGuard) currentlyEligible() bool {
	if g.openerEmittedInTurn {
		return false
	}
	if !g.initialEligible {
		return false
	}
	if g.cfg.Session != nil && !g.cfg.IsDraft {
		return g.cfg.Session.CanAskOpener()
	}
	return true
}

// Push processes one streamed delta chunk and returns zero or more accepted
// deltas ready for immediate display and downstream clause splitting.
func (g *StreamGuard) Push(chunk string) []string {
	if chunk == "" {
		return nil
	}
	if !g.seenFirstInput {
		g.seenFirstInput = true
		g.firstInputAt = time.Now()
	}

	if !g.cfg.Enabled {
		g.accepted.WriteString(chunk)
		g.recordEmit(len([]rune(chunk)))
		return []string{chunk}
	}

	var out []string
	var batch strings.Builder
	flushBatch := func() {
		if batch.Len() > 0 {
			s := batch.String()
			out = append(out, s)
			g.accepted.WriteString(s)
			g.recordEmit(len([]rune(s)))
			batch.Reset()
		}
	}

	runes := []rune(chunk)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		g.totalInputChars++

		if r == '"' || r == '“' || r == '”' {
			g.inDoubleQuote = !g.inDoubleQuote
		}

		// If the current unresolved candidate sentence exceeded the holdback cap and
		// was discarded fail-closed, swallow the remainder of that sentence until a terminator.
		if g.discardingSentence {
			if !g.inDoubleQuote && isSentenceTerminator(r) {
				g.discardingSentence = false
			}
			continue
		}

		// If the current sentence has already been cleared as unrelated, stream immediately
		// unless a sentence boundary or mid-sentence clause separator opens a new candidate.
		if g.sentenceCleared {
			if !g.inDoubleQuote && isSentenceTerminator(r) {
				if g.trailingSpace.Len() > 0 {
					batch.WriteString(g.trailingSpace.String())
					g.trailingSpace.Reset()
				}
				batch.WriteRune(r)
				g.sentenceCleared = false
				continue
			}
			if !g.inDoubleQuote && isClauseSeparator(r) {
				flushBatch()
				g.sentenceCleared = false
				if g.trailingSpace.Len() > 0 {
					g.pendingSep.WriteString(g.trailingSpace.String())
					g.trailingSpace.Reset()
				}
				g.pendingSep.WriteRune(r)
				continue
			}
			if !g.inDoubleQuote && unicode.IsSpace(r) {
				g.trailingSpace.WriteRune(r)
				continue
			}
			if g.trailingSpace.Len() > 0 {
				batch.WriteString(g.trailingSpace.String())
				g.trailingSpace.Reset()
			}
			batch.WriteRune(r)
			continue
		}

		// Before any non-space content enters the candidate buffer, hold leading separators
		// so dropping a trailing opener leaves zero dangling spaces or dashes.
		if g.heldBuf.Len() == 0 && unicode.IsSpace(r) {
			if g.accepted.Len() > 0 || batch.Len() > 0 || g.pendingSep.Len() > 0 {
				g.pendingSep.WriteRune(r)
			}
			continue
		}

		g.heldBuf.WriteRune(r)
		heldRunes := len([]rune(g.heldBuf.String()))
		if heldRunes > g.maxHeldChars {
			g.maxHeldChars = heldRunes
		}

		// Complete sentence boundary outside quotes: resolve candidate sentence now.
		if !g.inDoubleQuote && isSentenceTerminator(r) {
			candidate := g.heldBuf.String()
			sep := g.pendingSep.String()
			g.heldBuf.Reset()
			g.pendingSep.Reset()

			if emit, text := g.resolveCandidate(candidate, true); emit {
				batch.WriteString(sep)
				batch.WriteString(text)
			}
			continue
		}

		// Check whether the partial buffer could still grow into an opener.
		partial := g.heldBuf.String()
		if !CouldStartOpener(partial) {
			batch.WriteString(g.pendingSep.String())
			batch.WriteString(partial)
			g.pendingSep.Reset()
			g.heldBuf.Reset()
			g.sentenceCleared = true
			continue
		}

		// Still a candidate prefix: enforce 160-character cap via Fari 4 policy.
		action, err := f1policy.DecideHoldback(
			true,
			g.currentlyEligible(),
			true,
			false,
			uint64(heldRunes),
			uint64(g.maxHoldback),
		)
		if err == nil && action == f1policy.OpenerActionFallback {
			// Fail closed: discard unresolved candidate sentence through its end.
			g.heldBuf.Reset()
			g.pendingSep.Reset()
			g.suppressedCount++
			g.overflowedCap = true
			g.discardingSentence = true
		}
	}

	flushBatch()
	return out
}

// Flush resolves any remaining buffered text at end of stream, executes at most one
// retry if the entire reply was blocked, and falls back deterministically if needed.
func (g *StreamGuard) Flush() (FlushResult, error) {
	var emitted []string
	if !g.cfg.Enabled {
		acc := g.accepted.String()
		return FlushResult{
			AcceptedText:  acc,
			Clauses:       SplitClauses(acc),
			Status:        GuardOK,
			HoldbackStats: g.buildStats(),
		}, nil
	}

	// Emit any buffered trailing space from a cleared sentence if no opener was dropped.
	if g.trailingSpace.Len() > 0 {
		sp := g.trailingSpace.String()
		g.trailingSpace.Reset()
		emitted = append(emitted, sp)
		g.accepted.WriteString(sp)
		g.recordEmit(len([]rune(sp)))
	}

	// Resolve any trailing unterminated candidate text.
	if g.heldBuf.Len() > 0 {
		candidate := g.heldBuf.String()
		sep := g.pendingSep.String()
		g.heldBuf.Reset()
		g.pendingSep.Reset()

		if emit, text := g.resolveCandidate(candidate, true); emit {
			frag := sep + text
			emitted = append(emitted, frag)
			g.accepted.WriteString(frag)
			g.recordEmit(len([]rune(frag)))
		}
	} else {
		g.pendingSep.Reset()
	}

	accepted := strings.TrimSpace(g.accepted.String())
	hasOtherContent := accepted != ""

	res := FlushResult{
		EmittedDeltas:         emitted,
		AcceptedText:          g.accepted.String(),
		Status:                GuardOK,
		OpenerAllowed:         g.openerAllowed,
		OpenerSuppressedCount: g.suppressedCount,
	}

	// If the opener (or capped uncertain prefix) was the ENTIRE answer, decide retry/fallback via Fari 4.
	if !hasOtherContent && g.suppressedCount > 0 {
		fbText, fbOK := g.selectFallback()
		action, err := f1policy.DecideDelivery(true, true, false, false, false, fbOK)
		if err != nil {
			return res, err
		}
		if action == f1policy.DeliveryActionRetryOnce && g.cfg.RetryFn != nil {
			res.RetryAttempted = true
			retryOut, retryErr := g.cfg.RetryFn(RetryRequest{
				Topic:            g.cfg.Topic,
				Instruction:      buildRetryInstruction(g.cfg.Topic),
				SuppressedIntent: IntentOpenTopic,
				Attempt:          1,
			})
			if retryErr == nil && strings.TrimSpace(retryOut) != "" {
				// Filter the retry output through a fresh non-retrying guard with opener ineligible.
				retrySnap := MemorySnapshot{Epoch: g.cfg.Epoch, OpenTopicEligible: false}
				sub := NewStreamGuard(GuardConfig{
					Enabled:          true,
					MaxHoldbackChars: g.maxHoldback,
					Topic:            g.cfg.Topic,
					Snapshot:         &retrySnap,
					Epoch:            g.cfg.Epoch,
					TurnID:           g.cfg.TurnID,
					IsDraft:          true,
					Fallbacks:        []FallbackEntry{},
				})
				subDeltas := sub.Push(retryOut)
				subFlush, _ := sub.Flush()
				subDeltas = append(subDeltas, subFlush.EmittedDeltas...)
				cleanRetry := strings.TrimSpace(strings.Join(subDeltas, ""))
				if cleanRetry != "" {
					res.RetrySucceeded = true
					res.Status = GuardOK
					res.EmittedDeltas = append(res.EmittedDeltas, cleanRetry)
					g.accepted.Reset()
					g.accepted.WriteString(cleanRetry)
					g.recordEmit(len([]rune(cleanRetry)))
					res.AcceptedText = cleanRetry
					res.Clauses = SplitClauses(cleanRetry)
					res.HoldbackStats = g.buildStats()
					return res, nil
				}
			}
		}

		// Retry unavailable, failed, or still triggered -> decide fallback vs request_retry.
		postAction, err := f1policy.DecideDelivery(true, true, false, true, false, fbOK)
		if err != nil {
			return res, err
		}
		switch postAction {
		case f1policy.DeliveryActionEmitFallback:
			res.FallbackUsed = true
			res.Status = GuardFallback
			res.EmittedDeltas = append(res.EmittedDeltas, fbText)
			g.accepted.Reset()
			g.accepted.WriteString(fbText)
			g.recordEmit(len([]rune(fbText)))
			res.AcceptedText = fbText
		default:
			res.Status = GuardRequestRetry
			res.AcceptedText = ""
		}
	}

	res.Clauses = SplitClauses(res.AcceptedText)
	res.HoldbackStats = g.buildStats()
	return res, nil
}

func (g *StreamGuard) resolveCandidate(candidate string, final bool) (bool, string) {
	_ = final
	match := MatchIntent(candidate)
	eligible := g.currentlyEligible()
	blocked := ShouldBlockMatch(true, eligible, match)
	if blocked {
		g.suppressedCount++
		return false, ""
	}

	// If this is a clear direct opener and we are eligible, atomically reserve it (unless draft).
	if match.Class == ClassBlockOpener {
		if g.cfg.Session != nil && !g.cfg.IsDraft {
			epoch := g.cfg.Epoch
			if epoch == 0 {
				epoch = g.cfg.Session.Epoch()
			}
			ok, err := g.cfg.Session.Reserve(epoch, g.cfg.TurnID, IntentOpenTopic, false)
			if err != nil || !ok {
				// Another turn won the reservation atomically -> block this one!
				g.suppressedCount++
				return false, ""
			}
		}
		g.openerEmittedInTurn = true
		g.openerAllowed = true
	}
	return true, candidate
}

func (g *StreamGuard) selectFallback() (string, bool) {
	if len(g.fallbacks) == 0 {
		return "", false
	}
	topicNorm := strings.ToLower(strings.TrimSpace(g.cfg.Topic))
	if topicNorm != "" {
		for _, fb := range g.fallbacks {
			if fb.Topic != "*" && strings.Contains(topicNorm, strings.ToLower(fb.Topic)) {
				return fb.Text, true
			}
		}
	}
	for _, fb := range g.fallbacks {
		if fb.Topic == "*" && strings.TrimSpace(fb.Text) != "" {
			return fb.Text, true
		}
	}
	return "", false
}

func (g *StreamGuard) recordEmit(runeCount int) {
	if !g.seenFirstEmit {
		g.seenFirstEmit = true
		g.firstEmitAt = time.Now()
		g.cleanReleaseChar = g.totalInputChars
	}
	_ = runeCount
}

func (g *StreamGuard) buildStats() HoldbackStats {
	var firstUs float64
	if g.seenFirstInput && g.seenFirstEmit {
		firstUs = float64(g.firstEmitAt.Sub(g.firstInputAt).Nanoseconds()) / 1000.0
	}
	return HoldbackStats{
		MaxHeldChars:     g.maxHeldChars,
		FirstReleaseUs:   firstUs,
		CleanReleaseChar: g.cleanReleaseChar,
		OverflowedCap:    g.overflowedCap,
	}
}

func buildRetryInstruction(topic string) string {
	t := strings.TrimSpace(topic)
	if t == "" {
		return "Do not ask an open-ended topic opener question. Answer directly with a concise declarative statement."
	}
	return fmt.Sprintf("Do not ask an open-ended topic opener question. Respond directly and declaratively about %q without asking what is on the user's mind.", t)
}

func isSentenceTerminator(r rune) bool {
	return r == '.' || r == '?' || r == '!' || r == '\n'
}

func isClauseSeparator(r rune) bool {
	return r == '—' || r == '–' || r == ';' || r == ':'
}

// SplitClauses performs simple downstream clause splitting strictly on accepted text.
// Respects double-quoted regions so quoted controls stay intact.
func SplitClauses(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	var clauses []string
	var cur strings.Builder
	inQuote := false
	for _, r := range text {
		if r == '"' || r == '“' || r == '”' {
			inQuote = !inQuote
		}
		cur.WriteRune(r)
		if !inQuote && isSentenceTerminator(r) {
			part := strings.TrimSpace(cur.String())
			if part != "" {
				clauses = append(clauses, part)
			}
			cur.Reset()
		}
	}
	if rest := strings.TrimSpace(cur.String()); rest != "" {
		clauses = append(clauses, rest)
	}
	return clauses
}
