package f1

import (
	"fmt"
	"strings"
)

// IntentSummary is a compact, transcript-free summary of one tracked intent for provider.stream.
type IntentSummary struct {
	Intent            string
	Status            IntentStatus
	AskedTurnID       string
	AnswerTurnID      string
	CorrectionPointer string
}

// ProviderContext is the compact summary injected into the Go equivalent of provider.stream.
type ProviderContext struct {
	Epoch               uint64
	StateVersion        uint64
	OpenTopicSuppressed bool
	AskedIntents        []IntentSummary
	Instruction         string
	Summary             string
}

// BuildProviderContext builds a compact summary of already asked and answered intents
// from an immutable MemorySnapshot without including raw conversation transcripts.
func BuildProviderContext(snap MemorySnapshot) ProviderContext {
	ctx := ProviderContext{
		Epoch:               snap.Epoch,
		StateVersion:        snap.StateVersion,
		OpenTopicSuppressed: !snap.OpenTopicEligible,
	}

	if snap.PinnedOpenTopic != nil && snap.PinnedOpenTopic.Status != StatusUnasked {
		ctx.AskedIntents = append(ctx.AskedIntents, IntentSummary{
			Intent:            snap.PinnedOpenTopic.Intent,
			Status:            snap.PinnedOpenTopic.Status,
			AskedTurnID:       snap.PinnedOpenTopic.AskedTurnID,
			AnswerTurnID:      snap.PinnedOpenTopic.AnswerTurnID,
			CorrectionPointer: snap.PinnedOpenTopic.CorrectionPointer,
		})
	}
	for _, rec := range snap.OtherIntents {
		if rec.Status == StatusUnasked {
			continue
		}
		ctx.AskedIntents = append(ctx.AskedIntents, IntentSummary{
			Intent:            rec.Intent,
			Status:            rec.Status,
			AskedTurnID:       rec.AskedTurnID,
			AnswerTurnID:      rec.AnswerTurnID,
			CorrectionPointer: rec.CorrectionPointer,
		})
	}

	if ctx.OpenTopicSuppressed {
		ctx.Instruction = "Opener already used in this epoch. Do not ask what is on the user's mind or solicit a new open topic. Answer directly, continue the specific thread, or end naturally."
	} else {
		ctx.Instruction = "Answer directly, continue the specific thread, or end naturally. At most one open-topic invitation is permitted in this epoch; none is required."
	}

	ctx.Summary = FormatProviderSummary(ctx)
	return ctx
}

// FormatProviderSummary renders a compact single-block summary suitable for provider.stream.
func FormatProviderSummary(ctx ProviderContext) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[memoria epoch=%d v=%d open_topic_suppressed=%t]", ctx.Epoch, ctx.StateVersion, ctx.OpenTopicSuppressed)
	if len(ctx.AskedIntents) > 0 {
		b.WriteString(" asked_intents=")
		for i, it := range ctx.AskedIntents {
			if i > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, "%s:%s", it.Intent, it.Status)
			if it.AskedTurnID != "" {
				fmt.Fprintf(&b, "(asked=%s", it.AskedTurnID)
				if it.AnswerTurnID != "" {
					fmt.Fprintf(&b, ",ans=%s", it.AnswerTurnID)
				}
				if it.CorrectionPointer != "" {
					fmt.Fprintf(&b, ",prev=%s", it.CorrectionPointer)
				}
				b.WriteByte(')')
			}
		}
	}
	b.WriteString("\n")
	b.WriteString(ctx.Instruction)
	return b.String()
}
