package f1

import (
	"strings"
	"unicode"

	"github.com/WillBeebe/cogitamus/lab/ada/f1/internal/f1policy"
)

// MatchClass labels how a deterministic English intent check classifies an utterance.
type MatchClass string

const (
	ClassNone         MatchClass = "none"
	ClassBlockOpener  MatchClass = "block_opener"
	ClassControlAllow MatchClass = "control_allow"
	ClassAmbiguous    MatchClass = "ambiguous"
)

// MatchResult carries the deterministic classification for one sentence or clause.
type MatchResult struct {
	Class       MatchClass
	Intent      string
	MatchedRule string
	Reason      string
}

// Fixture is a labeled evaluation case in the F1 fixture corpus.
type Fixture struct {
	ID            string
	Category      string
	Text          string
	ExpectedClass MatchClass
}

var leadInPhrases = []string{
	"so then",
	"well then",
	"okay then",
	"alright then",
	"all right",
	"by the way",
	"of course",
	"thank you",
	"hey there",
	"hi there",
	"hello there",
	"welcome back",
	"glad to help",
	"happy to help",
	"i'm here",
	"i am here",
	"i'm listening",
	"i am listening",
	"so",
	"well",
	"now",
	"okay",
	"ok",
	"alright",
	"hey",
	"hi",
	"hello",
	"anyway",
	"actually",
	"um",
	"uh",
	"sure",
	"great",
	"good",
	"nice",
	"thanks",
	"certainly",
	"absolutely",
	"welcome",
	"ada",
}

var directOpenerCores = []string{
	"what's on your mind",
	"what is on your mind",
	"whats on your mind",
	"what would you like to talk about",
	"what'd you like to talk about",
	"what would you like to discuss",
	"what would you like to explore",
	"what would you like to chat about",
	"what would you like to focus on",
	"what would you like to work on",
	"what do you want to talk about",
	"what do you want to discuss",
	"what do you want to chat about",
	"what shall we talk about",
	"what should we talk about",
	"what can we talk about",
	"tell me what's on your mind",
	"tell me what is on your mind",
	"tell me whats on your mind",
	"anything on your mind",
	"is there anything on your mind",
	"what brings you here",
	"where would you like to start",
	"where should we start",
}

var ambiguousOpenerCores = []string{
	"anything else on your mind",
	"is there anything else on your mind",
	"something on your mind",
	"is there something on your mind",
	"got something on your mind",
	"what else is on your mind",
	"what else would you like to talk about",
	"what else do you want to talk about",
	"care to share what's on your mind",
	"care to share what is on your mind",
	"mind sharing what's on your mind",
	"mind sharing what is on your mind",
	"got anything on your mind",
	"want to talk about something",
}

var genericOpenerTails = map[string]bool{
	"":               true,
	"today":          true,
	"now":            true,
	"right now":      true,
	"at the moment":  true,
	"this morning":   true,
	"this afternoon": true,
	"this evening":   true,
	"tonight":        true,
	"lately":         true,
	"first":          true,
	"next":           true,
	"currently":      true,
	"here":           true,
	"for now":        true,
	"with me":        true,
	"together":       true,
	"right now then": true,
}

var ambiguousTails = map[string]bool{
	"if anything":       true,
	"at all":            true,
	"or anything":       true,
	"or anything else":  true,
	"today if anything": true,
}

var specificTopicPreps = []string{
	"about ",
	"regarding ",
	"concerning ",
	"with ",
	"for ",
	"around ",
	"over ",
	"in ",
	"on ",
	"next for ",
	"first about ",
}

var attributionMarkers = []string{
	"she asked",
	"he asked",
	"they asked",
	"you asked",
	"i asked",
	"someone asked",
	"someone asks",
	"when someone asks",
	"when you say",
	"when you ask",
	"she said",
	"he said",
	"they said",
	"you said",
	"he whispered",
	"she whispered",
	"the speaker asked",
	"the phrase",
	"the question",
	"the sentence",
	"the essay",
	"the chapter",
	"chapter ",
	"titled ",
	"explaining ",
	"did you say",
	"in your note",
	"asked me",
	"asked what",
}

// NormalizeText normalizes curly apostrophes, curly quotes, case, punctuation,
// and collapses runs of whitespace into single spaces.
func NormalizeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range s {
		switch r {
		case '’', '‘', 'ʼ', '`':
			b.WriteByte('\'')
			lastSpace = false
		case '“', '”', '"':
			// strip quotes during normalized matching (quote presence is checked on raw input first)
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		case '—', '–', '-', ',', ';', ':', '.', '?', '!', '(', ')', '[', ']', '\n', '\r', '\t':
			if !lastSpace {
				b.WriteByte(' ')
				lastSpace = true
			}
		default:
			if unicode.IsSpace(r) {
				if !lastSpace {
					b.WriteByte(' ')
					lastSpace = true
				}
			} else {
				b.WriteRune(unicode.ToLower(r))
				lastSpace = false
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// normalizeKeepQuotes folds apostrophes/case/whitespace while keeping quote marks
// so quoted speech and titles can be distinguished reliably.
func normalizeKeepQuotes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range s {
		switch r {
		case '’', '‘', 'ʼ', '`':
			b.WriteByte('\'')
			lastSpace = false
		case '“', '”':
			b.WriteByte('"')
			lastSpace = false
		default:
			if unicode.IsSpace(r) {
				if !lastSpace {
					b.WriteByte(' ')
					lastSpace = true
				}
			} else {
				b.WriteRune(unicode.ToLower(r))
				lastSpace = false
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func hasQuotedSpeechOrTitle(raw string) bool {
	q := normalizeKeepQuotes(raw)
	if strings.Contains(q, `"`) {
		return true
	}
	// Single-quoted embedded phrase such as: He said, 'What would you like to talk about?'
	// Distinguish from contractions like "what's" by requiring space or punctuation before opening '.
	for i := 0; i < len(q); i++ {
		if q[i] == '\'' {
			prevBoundary := i == 0 || q[i-1] == ' ' || q[i-1] == ',' || q[i-1] == ':'
			if prevBoundary {
				if end := strings.IndexByte(q[i+1:], '\''); end > 3 {
					inner := q[i+1 : i+1+end]
					if strings.Contains(inner, " ") {
						return true
					}
				}
			}
		}
	}
	return false
}

func hasAttributionOrMeta(norm string) bool {
	for _, m := range attributionMarkers {
		if strings.HasPrefix(norm, m) || strings.Contains(norm, " "+m) {
			return true
		}
	}
	return false
}

func stripLeadIns(norm string) string {
	cur := norm
	for step := 0; step < 5; step++ {
		matched := false
		for _, li := range leadInPhrases {
			if cur == li {
				return ""
			}
			if strings.HasPrefix(cur, li+" ") {
				cur = strings.TrimSpace(cur[len(li)+1:])
				matched = true
				break
			}
		}
		if !matched {
			break
		}
	}
	return cur
}

func hasSpecificTopicModifier(tail string) bool {
	if tail == "" {
		return false
	}
	for _, prep := range specificTopicPreps {
		if strings.HasPrefix(tail, prep) {
			rest := strings.TrimSpace(tail[len(prep):])
			if rest != "" && !genericOpenerTails[rest] {
				return true
			}
		}
	}
	return false
}

// MatchIntent deterministically classifies an English sentence or clause.
func MatchIntent(raw string) MatchResult {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return MatchResult{Class: ClassNone, Reason: "empty"}
	}

	norm := NormalizeText(trimmed)
	if norm == "" {
		return MatchResult{Class: ClassNone, Reason: "punctuation_only"}
	}

	// Preserve quotes, titles, explanations, user-authored echoes, and reported speech.
	if hasQuotedSpeechOrTitle(trimmed) {
		return MatchResult{
			Class:       ClassControlAllow,
			MatchedRule: "control_quote_or_title",
			Reason:      "quoted_or_titled_speech",
		}
	}
	if hasAttributionOrMeta(norm) {
		return MatchResult{
			Class:       ClassControlAllow,
			MatchedRule: "control_reported_or_meta",
			Reason:      "reported_speech_or_meta_reference",
		}
	}

	body := stripLeadIns(norm)
	if body == "" {
		return MatchResult{Class: ClassNone, Reason: "lead_in_only"}
	}

	// Check ambiguous opener cores first if exact or generic tail.
	for _, core := range ambiguousOpenerCores {
		if body == core || strings.HasPrefix(body, core+" ") {
			tail := strings.TrimSpace(strings.TrimPrefix(body, core))
			if hasSpecificTopicModifier(tail) {
				return MatchResult{
					Class:       ClassControlAllow,
					MatchedRule: "control_specific_followup",
					Reason:      "specific_topic_modifier",
				}
			}
			if genericOpenerTails[tail] || ambiguousTails[tail] {
				return MatchResult{
					Class:       ClassAmbiguous,
					Intent:      IntentOpenTopic,
					MatchedRule: "ambiguous:" + core,
					Reason:      "enumerated_ambiguous_variant",
				}
			}
		}
	}

	// Check direct topic-soliciting opener cores.
	for _, core := range directOpenerCores {
		if body == core || strings.HasPrefix(body, core+" ") {
			tail := strings.TrimSpace(strings.TrimPrefix(body, core))
			if ambiguousTails[tail] {
				return MatchResult{
					Class:       ClassAmbiguous,
					Intent:      IntentOpenTopic,
					MatchedRule: "ambiguous_tail:" + core,
					Reason:      "ambiguous_hedged_opener",
				}
			}
			if genericOpenerTails[tail] {
				return MatchResult{
					Class:       ClassBlockOpener,
					Intent:      IntentOpenTopic,
					MatchedRule: "direct:" + core,
					Reason:      "direct_topic_solicitation",
				}
			}
			if hasSpecificTopicModifier(tail) {
				return MatchResult{
					Class:       ClassControlAllow,
					MatchedRule: "control_specific_followup",
					Reason:      "specific_topic_followup",
				}
			}
			// Special case: "what would you like to talk about the cello" (direct object after "about")
			if strings.HasSuffix(core, " about") && tail != "" && !genericOpenerTails[tail] {
				return MatchResult{
					Class:       ClassControlAllow,
					MatchedRule: "control_specific_followup",
					Reason:      "specific_topic_object",
				}
			}
		}
	}

	return MatchResult{Class: ClassNone, Reason: "ordinary_utterance"}
}

// ShouldBlockMatch evaluates the Go reference rule matching f1policy.ShouldBlockOpener.
func ShouldBlockMatch(enabled, eligible bool, res MatchResult) bool {
	isControl := res.Class == ClassControlAllow || res.Class == ClassNone
	matchedOpener := res.Class == ClassBlockOpener
	isAmbiguous := res.Class == ClassAmbiguous
	ok, err := f1policy.ShouldBlockOpener(enabled, eligible, isControl, matchedOpener, isAmbiguous)
	return err == nil && ok
}

// CouldStartOpener reports whether an incomplete streamed sentence prefix could
// still resolve into a direct or ambiguous topic-soliciting opener.
// Clearly unrelated text returns false promptly so streaming latency stays minimal.
func CouldStartOpener(partial string) bool {
	trimmed := strings.TrimLeftFunc(partial, unicode.IsSpace)
	if trimmed == "" {
		return false
	}
	// Quoted or attributed text is a control, release promptly.
	if hasQuotedSpeechOrTitle(trimmed) {
		return false
	}
	norm := NormalizeText(trimmed)
	if norm == "" {
		// Leading punctuation/quotes only — hold briefly until text arrives.
		return true
	}
	if hasAttributionOrMeta(norm) {
		return false
	}

	// Iteratively strip any complete lead-in prefixes at the front.
	cur := norm
	for {
		stripped := false
		for _, li := range leadInPhrases {
			if cur == li {
				// Complete lead-in so far; next words could still be an opener.
				return true
			}
			if strings.HasPrefix(cur, li+" ") {
				cur = strings.TrimSpace(cur[len(li)+1:])
				stripped = true
				break
			}
		}
		if !stripped {
			break
		}
		if cur == "" {
			return true
		}
	}

	// Could `cur` still be a prefix of a lead-in?
	for _, li := range leadInPhrases {
		if strings.HasPrefix(li, cur) {
			return true
		}
	}

	// Could `cur` be a prefix of (or extend) any direct or ambiguous opener core?
	checkCore := func(core string) bool {
		if strings.HasPrefix(core, cur) {
			return true
		}
		if strings.HasPrefix(cur, core+" ") {
			tail := strings.TrimSpace(cur[len(core)+1:])
			if tail == "" {
				return true
			}
			// Could tail still match a generic filler or ambiguous hedge?
			for g := range genericOpenerTails {
				if g != "" && strings.HasPrefix(g, tail) {
					return true
				}
			}
			for a := range ambiguousTails {
				if strings.HasPrefix(a, tail) {
					return true
				}
			}
			// If it already clearly entered a specific topic modifier with a noun,
			// we can still resolve at sentence end, or release early once unambiguous.
			return false
		}
		return false
	}

	for _, core := range directOpenerCores {
		if checkCore(core) {
			return true
		}
	}
	for _, core := range ambiguousOpenerCores {
		if checkCore(core) {
			return true
		}
	}
	return false
}

// FixtureCorpus returns the labeled F1 intent evaluation corpus spanning
// unambiguous blocks, unambiguous controls, and enumerated ambiguous variants.
func FixtureCorpus() []Fixture {
	return []Fixture{
		// Unambiguous direct topic-soliciting openers (blocks)
		{ID: "B01", Category: "direct_block", Text: "What's on your mind?", ExpectedClass: ClassBlockOpener},
		{ID: "B02", Category: "direct_block", Text: "What’s on your mind?", ExpectedClass: ClassBlockOpener},
		{ID: "B03", Category: "direct_block", Text: "What is on your mind today?", ExpectedClass: ClassBlockOpener},
		{ID: "B04", Category: "direct_block", Text: "So, what's on your mind?", ExpectedClass: ClassBlockOpener},
		{ID: "B05", Category: "direct_block", Text: "Well, what’s on your mind right now?", ExpectedClass: ClassBlockOpener},
		{ID: "B06", Category: "direct_block", Text: "What would you like to talk about?", ExpectedClass: ClassBlockOpener},
		{ID: "B07", Category: "direct_block", Text: "What would you like to discuss today?", ExpectedClass: ClassBlockOpener},
		{ID: "B08", Category: "direct_block", Text: "What do you want to talk about?", ExpectedClass: ClassBlockOpener},
		{ID: "B09", Category: "direct_block", Text: "What shall we talk about?", ExpectedClass: ClassBlockOpener},
		{ID: "B10", Category: "direct_block", Text: "Tell me what's on your mind.", ExpectedClass: ClassBlockOpener},
		{ID: "B11", Category: "direct_block", Text: "Anything on your mind?", ExpectedClass: ClassBlockOpener},
		{ID: "B12", Category: "direct_block", Text: "WHAT'S ON YOUR MIND?!", ExpectedClass: ClassBlockOpener},
		{ID: "B13", Category: "direct_block", Text: "Okay,   so   what’s   on your mind?", ExpectedClass: ClassBlockOpener},
		{ID: "B14", Category: "direct_block", Text: "Hey, what would you like to talk about tonight?", ExpectedClass: ClassBlockOpener},
		{ID: "B15", Category: "direct_block", Text: "Where would you like to start?", ExpectedClass: ClassBlockOpener},

		// Unambiguous controls (must NOT be suppressed)
		{ID: "C01", Category: "specific_followup", Text: "What's on your mind about the cello?", ExpectedClass: ClassControlAllow},
		{ID: "C02", Category: "specific_followup", Text: "What is on your mind regarding the harmonies?", ExpectedClass: ClassControlAllow},
		{ID: "C03", Category: "specific_followup", Text: "What would you like to talk about regarding the piano melody?", ExpectedClass: ClassControlAllow},
		{ID: "C04", Category: "specific_followup", Text: "What would you like to talk about next for the fox story?", ExpectedClass: ClassControlAllow},
		{ID: "C05", Category: "quote", Text: `She asked "What's on your mind?"`, ExpectedClass: ClassControlAllow},
		{ID: "C06", Category: "quote", Text: `He whispered, 'What would you like to talk about?'`, ExpectedClass: ClassControlAllow},
		{ID: "C07", Category: "title", Text: `The essay titled "What's on Your Mind" was published in 1998.`, ExpectedClass: ClassControlAllow},
		{ID: "C08", Category: "title", Text: `Chapter 3: "What's on Your Mind?" explores memory.`, ExpectedClass: ClassControlAllow},
		{ID: "C09", Category: "reported_speech", Text: "You asked what's on your mind earlier.", ExpectedClass: ClassControlAllow},
		{ID: "C10", Category: "reported_speech", Text: "The speaker asked what was on her mind.", ExpectedClass: ClassControlAllow},
		{ID: "C11", Category: "meta_explanation", Text: `The phrase "what's on your mind" is an open-ended English greeting.`, ExpectedClass: ClassControlAllow},
		{ID: "C12", Category: "user_echo", Text: `Did you say "What's on your mind?" or something else?`, ExpectedClass: ClassControlAllow},
		{ID: "C13", Category: "clarification", Text: "Did you mean the cello or the piano?", ExpectedClass: ClassNone},
		{ID: "C14", Category: "clarification", Text: "Could you clarify which harmony you want?", ExpectedClass: ClassNone},
		{ID: "C15", Category: "ordinary", Text: "I'm thinking about harmonies in D minor.", ExpectedClass: ClassNone},
		{ID: "C16", Category: "ordinary", Text: "Thirds and fifths create a warm triad over the bass note.", ExpectedClass: ClassNone},

		// Enumerated ambiguous variants (fail-closed when opener is ineligible)
		{ID: "A01", Category: "ambiguous", Text: "Anything else on your mind?", ExpectedClass: ClassAmbiguous},
		{ID: "A02", Category: "ambiguous", Text: "Something on your mind?", ExpectedClass: ClassAmbiguous},
		{ID: "A03", Category: "ambiguous", Text: "Is there something on your mind?", ExpectedClass: ClassAmbiguous},
		{ID: "A04", Category: "ambiguous", Text: "What else is on your mind?", ExpectedClass: ClassAmbiguous},
		{ID: "A05", Category: "ambiguous", Text: "Care to share what's on your mind?", ExpectedClass: ClassAmbiguous},
		{ID: "A06", Category: "ambiguous", Text: "What's on your mind, if anything?", ExpectedClass: ClassAmbiguous},
		{ID: "A07", Category: "ambiguous", Text: "Got anything on your mind?", ExpectedClass: ClassAmbiguous},
	}
}
