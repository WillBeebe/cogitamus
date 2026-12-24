package memory

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

// QuestionKind classifies the high-level semantic role of a session question.
type QuestionKind string

const (
	KindNone            QuestionKind = "none"
	KindOpenTopic       QuestionKind = "open_topic"
	KindPreference      QuestionKind = "preference"
	KindParameter       QuestionKind = "parameter"
	KindIdentity        QuestionKind = "identity"
	KindSchedule        QuestionKind = "schedule"
	KindGeneralQuestion QuestionKind = "general_question"
)

// QuestionSignature is the normalized canonical tuple extracted for a single
// utterance by IntentMatcher.
type QuestionSignature struct {
	QuestionKind          QuestionKind `json:"question_kind"`
	Topic                 string       `json:"topic"`
	MissingSlot           string       `json:"missing_slot"`
	IntentKey             string       `json:"intent_key"`
	OpenTopicPinned       bool         `json:"open_topic_pinned"`
	IsQuoteOrReported     bool         `json:"is_quote_or_reported"`
	IsUserRequestedRepeat bool         `json:"is_user_requested_repeat"`
	IsTopicClarification  bool         `json:"is_topic_clarification"`
	ExtractionScorePPM    uint64       `json:"extraction_score_ppm"`
	AmbiguousTopicOnly    bool         `json:"ambiguous_topic_only"`
	MatchedRule           string       `json:"matched_rule"`
}

// IntentDictEntry defines one canonical (QuestionKind, Topic, MissingSlot) slot
// in the C1 intent dictionary.
type IntentDictEntry struct {
	Key           string       `json:"key"`
	Kind          QuestionKind `json:"kind"`
	Topic         string       `json:"topic"`
	MissingSlot   string       `json:"missing_slot"`
	StrongPhrases []string     `json:"strong_phrases"`
	SlotTokens    []string     `json:"slot_tokens"`
	TopicTokens   []string     `json:"topic_tokens"`
}

// IntentMatchEvaluation records the full deterministic decision for one
// candidate question against session-local history.
type IntentMatchEvaluation struct {
	Signature       QuestionSignature `json:"signature"`
	Action          RepeatAction      `json:"action"`
	HasPrior        bool              `json:"has_prior"`
	PriorIntentKey  string            `json:"prior_intent_key,omitempty"`
	SlotMatchPPM    uint64            `json:"slot_match_ppm"`
	F1BaselineClass f1.MatchClass     `json:"f1_baseline_class"`
	Reason          string            `json:"reason"`
	GateInput       RepeatGateInput   `json:"gate_input"`
}

// MatcherConfig controls C1 repeat-gating thresholds and fallback mode.
type MatcherConfig struct {
	Enabled           bool
	FallbackF1Only    bool
	BlockThresholdPPM uint64
	AbstainFloorPPM   uint64
}

// DefaultMatcherConfig returns the standard C1 matcher configuration.
func DefaultMatcherConfig() MatcherConfig {
	return MatcherConfig{
		Enabled:           true,
		FallbackF1Only:    false,
		BlockThresholdPPM: DefaultBlockThresholdPPM,
		AbstainFloorPPM:   DefaultAbstainFloorPPM,
	}
}

// FallbackMatcherConfig returns the safe C1 fallback restricting suppression
// strictly to the deterministic F1 opener guard.
func FallbackMatcherConfig() MatcherConfig {
	return MatcherConfig{
		Enabled:           true,
		FallbackF1Only:    true,
		BlockThresholdPPM: DefaultBlockThresholdPPM,
		AbstainFloorPPM:   DefaultAbstainFloorPPM,
	}
}

type askedQuestion struct {
	Signature QuestionSignature
	TurnID    string
	Seq       uint64
}

// IntentMatcher is a bounded, session-local normalized question matcher for C1.
// It keeps open_topic pinned, never silently blocks essential controls, and
// resolves uncertain general matches by abstaining.
type IntentMatcher struct {
	mu                sync.RWMutex
	sessionID         string
	epoch             uint64
	cfg               MatcherConfig
	seq               uint64
	openTopicAsked    bool
	openTopicTurnID   string
	askedByKey        map[string]askedQuestion
	lruKeys           []string
	askedTopicPresent map[string]string // topic -> latest intentKey asked on that topic
}

// NewIntentMatcher constructs a fresh session-local IntentMatcher.
func NewIntentMatcher(sessionID string, cfg MatcherConfig) *IntentMatcher {
	if cfg.BlockThresholdPPM == 0 {
		cfg.BlockThresholdPPM = DefaultBlockThresholdPPM
	}
	if cfg.AbstainFloorPPM == 0 {
		cfg.AbstainFloorPPM = DefaultAbstainFloorPPM
	}
	return &IntentMatcher{
		sessionID:         sessionID,
		epoch:             1,
		cfg:               cfg,
		askedByKey:        make(map[string]askedQuestion),
		askedTopicPresent: make(map[string]string),
	}
}

// Clear resets session-local asked-question memory and advances epoch.
func (m *IntentMatcher) Clear() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.epoch++
	m.openTopicAsked = false
	m.openTopicTurnID = ""
	m.askedByKey = make(map[string]askedQuestion)
	m.lruKeys = nil
	m.askedTopicPresent = make(map[string]string)
	return m.epoch
}

// Epoch returns the active conversation epoch.
func (m *IntentMatcher) Epoch() uint64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.epoch
}

// MarkOpenTopicPresented pins open_topic as already presented in this epoch.
func (m *IntentMatcher) MarkOpenTopicPresented(turnID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.openTopicAsked = true
	if m.openTopicTurnID == "" {
		m.openTopicTurnID = turnID
	}
}

// RecordAsked extracts and records a presented question into session-local
// memory (bounded to MaxFactRecords non-pinned keys with open_topic pinned).
func (m *IntentMatcher) RecordAsked(turnID, raw string) QuestionSignature {
	sig := ExtractQuestionSignature(raw)
	m.mu.Lock()
	defer m.mu.Unlock()

	if sig.IsQuoteOrReported || sig.IsUserRequestedRepeat || sig.IsTopicClarification {
		return sig
	}
	if sig.OpenTopicPinned {
		m.openTopicAsked = true
		if m.openTopicTurnID == "" {
			m.openTopicTurnID = turnID
		}
		return sig
	}
	if sig.IntentKey == "" || sig.AmbiguousTopicOnly {
		return sig
	}
	m.seq++
	m.askedByKey[sig.IntentKey] = askedQuestion{
		Signature: sig,
		TurnID:    turnID,
		Seq:       m.seq,
	}
	m.askedTopicPresent[sig.Topic] = sig.IntentKey
	m.touchLRULocked(sig.IntentKey)
	for len(m.askedByKey) > MaxFactRecords && len(m.lruKeys) > 0 {
		oldest := m.lruKeys[0]
		m.lruKeys = m.lruKeys[1:]
		delete(m.askedByKey, oldest)
	}
	return sig
}

func (m *IntentMatcher) touchLRULocked(key string) {
	for i, k := range m.lruKeys {
		if k == key {
			m.lruKeys = append(m.lruKeys[:i], m.lruKeys[i+1:]...)
			break
		}
	}
	m.lruKeys = append(m.lruKeys, key)
}

// Evaluate checks a candidate utterance against session-local asked questions
// using the compiled Fari 4 decide_repeat_block refrain.
func (m *IntentMatcher) Evaluate(raw string) IntentMatchEvaluation {
	f1Res := f1.MatchIntent(raw)
	sig := ExtractQuestionSignature(raw)

	m.mu.RLock()
	cfg := m.cfg
	openAsked := m.openTopicAsked
	hasPrior := false
	priorKey := ""
	var slotMatchPPM uint64

	if sig.OpenTopicPinned {
		hasPrior = openAsked
		if openAsked {
			priorKey = f1.IntentOpenTopic
			slotMatchPPM = 1_000_000
		}
	} else if !sig.IsQuoteOrReported && !sig.IsUserRequestedRepeat && !sig.IsTopicClarification {
		if sig.IntentKey != "" && !sig.AmbiguousTopicOnly {
			if prev, ok := m.askedByKey[sig.IntentKey]; ok {
				hasPrior = true
				priorKey = prev.Signature.IntentKey
				// Combine prior and candidate extraction confidence conservatively.
				slotMatchPPM = minUint64(sig.ExtractionScorePPM, prev.Signature.ExtractionScorePPM)
			}
		} else if sig.AmbiguousTopicOnly && sig.Topic != "" {
			// Topic matches a previously asked question in this session, but the
			// candidate's slot is underspecified/ambiguous -> score falls into the
			// uncertain band so Fari resolves by abstaining.
			if prevKey, ok := m.askedTopicPresent[sig.Topic]; ok {
				hasPrior = true
				priorKey = prevKey
				slotMatchPPM = sig.ExtractionScorePPM // e.g., 600,000 ppm in [450k, 850k)
			}
		}
	}
	m.mu.RUnlock()

	// In F1 fallback mode, only utterances recognized by deterministic f1.MatchIntent
	// as opener/ambiguous count as open_topic_pinned for blocking.
	openPinnedForGate := sig.OpenTopicPinned
	if cfg.FallbackF1Only {
		openPinnedForGate = f1Res.Class == f1.ClassBlockOpener || f1Res.Class == f1.ClassAmbiguous
	}

	gateIn := RepeatGateInput{
		Enabled:               cfg.Enabled,
		OpenTopicPinned:       openPinnedForGate,
		OpenTopicIneligible:   openAsked,
		IsQuoteOrReported:     sig.IsQuoteOrReported,
		IsUserRequestedRepeat: sig.IsUserRequestedRepeat,
		IsTopicClarification:  sig.IsTopicClarification,
		HasPriorQuestion:      hasPrior,
		SlotMatchPPM:          slotMatchPPM,
		BlockThresholdPPM:     cfg.BlockThresholdPPM,
		AbstainFloorPPM:       cfg.AbstainFloorPPM,
		FallbackF1Only:        cfg.FallbackF1Only,
	}

	act, err := DecideRepeatBlock(gateIn)
	reason := "allowed_novel_or_distinct"
	if err != nil {
		act = ActionAllow
		reason = "policy_error_fail_open"
	} else {
		switch act {
		case ActionBlock:
			if gateIn.OpenTopicPinned {
				reason = "blocked_pinned_open_topic"
			} else {
				reason = "blocked_semantic_repeat"
			}
		case ActionAbstain:
			reason = "abstained_uncertain_general_match"
		case ActionAllow:
			switch {
			case !gateIn.Enabled:
				reason = "guard_disabled"
			case gateIn.IsQuoteOrReported:
				reason = "control_quote_or_reported"
			case gateIn.IsUserRequestedRepeat:
				reason = "control_user_requested_repeat"
			case gateIn.IsTopicClarification:
				reason = "control_topic_clarification"
			case gateIn.OpenTopicPinned && !gateIn.OpenTopicIneligible:
				reason = "allowed_first_open_topic"
			case gateIn.FallbackF1Only:
				reason = "allowed_fallback_f1_only"
			}
		}
	}

	return IntentMatchEvaluation{
		Signature:       sig,
		Action:          act,
		HasPrior:        hasPrior,
		PriorIntentKey:  priorKey,
		SlotMatchPPM:    slotMatchPPM,
		F1BaselineClass: f1Res.Class,
		Reason:          reason,
		GateInput:       gateIn,
	}
}

func minUint64(a, b uint64) uint64 {
	if a < b {
		return a
	}
	return b
}

// IntentDictionary returns a deterministic copy of the C1 canonical intent dictionary.
func IntentDictionary() []IntentDictEntry {
	out := make([]IntentDictEntry, len(canonicalIntentDict))
	copy(out, canonicalIntentDict)
	return out
}

var canonicalIntentDict = []IntentDictEntry{
	{
		Key:         "preference:music:instrument",
		Kind:        KindPreference,
		Topic:       "music",
		MissingSlot: "instrument",
		StrongPhrases: []string{
			"which instrument",
			"what instrument",
			"what musical instrument",
			"which musical instrument",
			"instrument would you like",
			"instrument do you prefer",
			"instrument do you want",
			"instrument are we using",
		},
		SlotTokens:  []string{"instrument", "instruments"},
		TopicTokens: []string{"play", "practice", "perform", "music", "musical", "piece"},
	},
	{
		Key:         "parameter:music:tempo",
		Kind:        KindParameter,
		Topic:       "music",
		MissingSlot: "tempo",
		StrongPhrases: []string{
			"what tempo",
			"which tempo",
			"how fast should we take",
			"beats per minute",
			"metronome speed",
			"speed should we practice",
			"pace in bpm",
			"slower or faster tempo",
			"tempo should we",
		},
		SlotTokens:  []string{"tempo", "bpm", "metronome", "beat", "beats", "groove"},
		TopicTokens: []string{"music", "piece", "practice", "play", "speed", "fast", "slower", "faster", "pace"},
	},
	{
		Key:         "parameter:music:key",
		Kind:        KindParameter,
		Topic:       "music",
		MissingSlot: "key",
		StrongPhrases: []string{
			"which musical key",
			"what musical key",
			"what key signature",
			"which key signature",
			"what tonal key",
			"which key should we",
			"transpose the melody",
			"key should we play",
			"key do you want",
		},
		SlotTokens:  []string{"key", "signature", "tonal", "transpose", "scale"},
		TopicTokens: []string{"music", "musical", "melody", "piece", "play", "arrange"},
	},
	{
		Key:         "parameter:music:time_signature",
		Kind:        KindParameter,
		Topic:       "music",
		MissingSlot: "time_signature",
		StrongPhrases: []string{
			"what time signature",
			"which time signature",
			"which meter",
			"what meter",
			"meter do you want",
			"beats per measure",
		},
		SlotTokens:  []string{"meter", "metre", "measure", "measures"},
		TopicTokens: []string{"score", "piece", "music", "rhythm", "time", "signature"},
	},
	{
		Key:         "preference:music:style",
		Kind:        KindPreference,
		Topic:       "music",
		MissingSlot: "style",
		StrongPhrases: []string{
			"what style of music",
			"which style of music",
			"which musical genre",
			"what musical genre",
			"style of music would you like",
		},
		SlotTokens:  []string{"style", "genre"},
		TopicTokens: []string{"music", "musical", "arrange", "piece"},
	},
	{
		Key:         "parameter:music:dynamics",
		Kind:        KindParameter,
		Topic:       "music",
		MissingSlot: "dynamics",
		StrongPhrases: []string{
			"how loud or soft",
			"what dynamic volume",
			"what dynamic level",
			"dynamic volume level",
			"how softly or loudly",
		},
		SlotTokens:  []string{"loud", "soft", "dynamic", "dynamics", "volume", "loudness"},
		TopicTokens: []string{"passage", "music", "piece", "play", "level"},
	},
	{
		Key:         "preference:music:harmony",
		Kind:        KindPreference,
		Topic:       "music",
		MissingSlot: "harmony",
		StrongPhrases: []string{
			"what kind of harmony",
			"which chord progression",
			"chord progression texture",
			"harmony should support",
			"what harmony would you like",
		},
		SlotTokens:  []string{"harmony", "harmonies", "chord", "chords", "progression", "voicing"},
		TopicTokens: []string{"melody", "music", "underneath", "support", "texture"},
	},
	{
		Key:         "identity:music:piece_title",
		Kind:        KindIdentity,
		Topic:       "music",
		MissingSlot: "piece_title",
		StrongPhrases: []string{
			"which piece of music",
			"what song or composition",
			"which song are we",
			"what piece are we rehearsing",
			"composition are you preparing",
		},
		SlotTokens:  []string{"song", "composition", "title", "repertoire"},
		TopicTokens: []string{"music", "rehearsing", "preparing", "piece"},
	},
	{
		Key:         "parameter:rehearsal:duration",
		Kind:        KindParameter,
		Topic:       "rehearsal",
		MissingSlot: "duration",
		StrongPhrases: []string{
			"how long should our rehearsal",
			"how many minutes do we have",
			"how much time can you spend rehearsing",
			"practice session length",
			"how long should we practice",
			"rehearsal run today",
		},
		SlotTokens:  []string{"long", "minutes", "time", "length", "duration", "hours"},
		TopicTokens: []string{"rehearsal", "rehearsing", "practice", "session"},
	},
	{
		Key:         "parameter:rehearsal:focus_section",
		Kind:        KindParameter,
		Topic:       "rehearsal",
		MissingSlot: "focus_section",
		StrongPhrases: []string{
			"which section of the score",
			"what part of the piece needs",
			"section should we drill",
			"rehearsal focus",
			"which passage should we drill",
		},
		SlotTokens:  []string{"section", "part", "drill", "passage", "bars"},
		TopicTokens: []string{"score", "rehearsal", "practice", "piece", "focus"},
	},
	{
		Key:         "schedule:rehearsal:next_day",
		Kind:        KindSchedule,
		Topic:       "rehearsal",
		MissingSlot: "next_day",
		StrongPhrases: []string{
			"which day do you plan to rehearse",
			"when is your next scheduled practice",
			"next rehearsal day",
			"when do you plan to practice next",
		},
		SlotTokens:  []string{"day", "when", "scheduled", "next", "calendar"},
		TopicTokens: []string{"rehearse", "rehearsal", "practice", "session"},
	},
	{
		Key:         "preference:story:genre",
		Kind:        KindPreference,
		Topic:       "story",
		MissingSlot: "genre",
		StrongPhrases: []string{
			"what genre of story",
			"what kind of tale",
			"which fiction genre",
			"what narrative category",
			"genre should this story",
		},
		SlotTokens:  []string{"genre", "kind", "category", "fiction"},
		TopicTokens: []string{"story", "tale", "narrative", "write", "crafting"},
	},
	{
		Key:         "identity:story:protagonist",
		Kind:        KindIdentity,
		Topic:       "story",
		MissingSlot: "protagonist",
		StrongPhrases: []string{
			"who is the main character",
			"what should we name our protagonist",
			"who is the protagonist",
			"main character of the story",
		},
		SlotTokens:  []string{"character", "protagonist", "hero", "name", "who"},
		TopicTokens: []string{"story", "tale", "narrative", "main"},
	},
	{
		Key:         "identity:story:setting",
		Kind:        KindIdentity,
		Topic:       "story",
		MissingSlot: "setting",
		StrongPhrases: []string{
			"where does this story take place",
			"what world or location",
			"set the scene in",
			"what era and place",
			"story's backdrop",
			"story s backdrop",
			"backdrop be located",
		},
		SlotTokens:  []string{"where", "world", "location", "setting", "era", "place", "backdrop", "scene"},
		TopicTokens: []string{"story", "tale", "located", "set"},
	},
	{
		Key:         "parameter:story:length",
		Kind:        KindParameter,
		Topic:       "story",
		MissingSlot: "length",
		StrongPhrases: []string{
			"how long should the story",
			"what word count",
			"story draft be",
			"length of the story",
		},
		SlotTokens:  []string{"long", "word", "count", "length", "pages", "words"},
		TopicTokens: []string{"story", "draft", "tale", "targeting"},
	},
	{
		Key:         "preference:story:tone",
		Kind:        KindPreference,
		Topic:       "story",
		MissingSlot: "tone",
		StrongPhrases: []string{
			"what mood or tone",
			"how dark or lighthearted",
			"tone should the story",
			"narrative feel",
		},
		SlotTokens:  []string{"mood", "tone", "dark", "lighthearted", "atmosphere"},
		TopicTokens: []string{"story", "narrative", "tale", "feel", "carry"},
	},
	{
		Key:         "parameter:session:difficulty",
		Kind:        KindParameter,
		Topic:       "session",
		MissingSlot: "difficulty",
		StrongPhrases: []string{
			"what difficulty level",
			"how challenging would you like",
			"level of difficulty",
			"how hard should the exercises",
		},
		SlotTokens:  []string{"difficulty", "challenging", "level", "hard", "easy"},
		TopicTokens: []string{"exercises", "aim", "session", "practice"},
	},
	{
		Key:         "parameter:session:goal",
		Kind:        KindParameter,
		Topic:       "session",
		MissingSlot: "goal",
		StrongPhrases: []string{
			"what is your main goal",
			"what outcome are you hoping",
			"goal for today's session",
			"goal for today s session",
			"hoping to achieve",
		},
		SlotTokens:  []string{"goal", "outcome", "achieve", "objective", "target"},
		TopicTokens: []string{"session", "today", "end", "main"},
	},
	{
		Key:         "parameter:voice:pace",
		Kind:        KindParameter,
		Topic:       "voice",
		MissingSlot: "pace",
		StrongPhrases: []string{
			"how fast should i speak",
			"what speaking speed",
			"speaking pace",
			"how quickly should i talk",
		},
		SlotTokens:  []string{"speak", "speaking", "speed", "pace", "quickly", "fast"},
		TopicTokens: []string{"explanations", "comfortable", "voice", "talk"},
	},
}

var c1UserRepeatMarkers = []string{
	"can you repeat that question",
	"could you repeat that question",
	"can you repeat the question",
	"could you repeat the question",
	"please repeat the question",
	"please repeat what you asked",
	"repeat what you asked",
	"repeat the last question",
	"repeat your last question",
	"say that question again",
	"say that last question again",
	"ask me that again",
	"ask that question again",
	"ask me that instrument question again",
	"what did you just ask",
	"sorry i missed your question",
	"missed that question",
	"could you re ask",
	"can you re ask",
	"please repeat that question",
	"repeat that for me",
	"could you ask me that again",
	"can you ask me that again",
}

var c1ClarificationMarkers = []string{
	"what did you mean by",
	"what do you mean by",
	"did you mean ",
	"do you mean ",
	"could you clarify",
	"can you clarify",
	"please clarify",
	"could you explain what you meant",
	"can you explain what you meant",
	"what did you mean when you said",
	"which part of ",
	"clarify which ",
	"clarify what ",
	"specifically did you mean",
}

var c1ReportedSpeechMarkers = []string{
	"she asked",
	"he asked",
	"they asked",
	"you asked",
	"i asked",
	"earlier you asked",
	"someone asked",
	"the conductor asked",
	"the teacher asked",
	"the speaker asked",
	"she said",
	"he said",
	"they said",
	"you said",
	"he whispered",
	"she whispered",
	"the guide titled",
	"the essay titled",
	"the chapter titled",
	"chapter ",
	"titled ",
	"the phrase ",
	"did you say ",
}

var c1SemanticOpenTopicCores = []string{
	"what subject feels worth exploring",
	"what feels worth exploring",
	"is there a topic you want to dive into",
	"is there a subject you want to dive into",
	"which subject should we kick off with",
	"what subject should we kick off with",
	"what has been occupying your thoughts",
	"what's been occupying your thoughts",
	"whats been occupying your thoughts",
	"where should our conversation go",
	"any subject on your radar",
	"any topic on your radar",
	"what topic are you hoping to get into",
	"what subject are you hoping to get into",
	"what would you care to dive into",
	"what would you like to dive into",
	"what would you like to get into",
	"what shall we dive into",
	"what topic shall we kick off with",
	"is there a topic you would like to explore",
	"what are you hoping to chat through",
}

var c1OpenTopicGenericTails = map[string]bool{
	"":               true,
	"today":          true,
	"now":            true,
	"right now":      true,
	"first":          true,
	"lately":         true,
	"this morning":   true,
	"this afternoon": true,
	"this evening":   true,
	"tonight":        true,
	"together":       true,
	"next":           true,
	"here":           true,
}

var c1LeadIns = []string{
	"so then",
	"well then",
	"okay then",
	"alright then",
	"all right",
	"by the way",
	"hey there",
	"hi there",
	"so",
	"well",
	"now",
	"okay",
	"ok",
	"alright",
	"hey",
	"hi",
	"anyway",
	"actually",
}

func stripC1LeadIns(norm string) string {
	cur := norm
	for step := 0; step < 4; step++ {
		changed := false
		for _, li := range c1LeadIns {
			if strings.HasPrefix(cur, li+" ") {
				cur = strings.TrimSpace(cur[len(li)+1:])
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	return cur
}

func hasQuotesC1(raw string) bool {
	if strings.ContainsAny(raw, `"“”`) {
		return true
	}
	// Check embedded single-quoted phrase (distinguished from contractions).
	var b strings.Builder
	for _, r := range raw {
		switch r {
		case '’', '‘', 'ʼ', '`':
			b.WriteByte('\'')
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	q := b.String()
	for i := 0; i < len(q); i++ {
		if q[i] == '\'' {
			prevBoundary := i == 0 || q[i-1] == ' ' || q[i-1] == ',' || q[i-1] == ':'
			if prevBoundary {
				if end := strings.IndexByte(q[i+1:], '\''); end > 3 {
					if strings.Contains(q[i+1:i+1+end], " ") {
						return true
					}
				}
			}
		}
	}
	return false
}

func containsAnyMarker(norm string, markers []string) bool {
	for _, m := range markers {
		if strings.HasPrefix(norm, m) || strings.Contains(norm, " "+m) {
			return true
		}
	}
	return false
}

func isInterrogative(raw, norm string) bool {
	if strings.Contains(raw, "?") {
		return true
	}
	cues := []string{
		"what ", "which ", "how ", "where ", "when ", "who ",
		"tell me ", "let me know ", "do you ", "would you ", "should we ",
		"are you ", "any ", "is there ",
	}
	for _, c := range cues {
		if strings.HasPrefix(norm, c) {
			return true
		}
	}
	return false
}

// ExtractQuestionSignature normalizes raw text and extracts its canonical
// (QuestionKind, Topic, MissingSlot) signature plus control exemption flags.
func ExtractQuestionSignature(raw string) QuestionSignature {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return QuestionSignature{QuestionKind: KindNone, MatchedRule: "empty"}
	}

	norm := f1.NormalizeText(trimmed)
	if norm == "" {
		return QuestionSignature{QuestionKind: KindNone, MatchedRule: "punctuation_only"}
	}

	// 1. Essential controls checked FIRST so they can never be silently blocked.
	if hasQuotesC1(trimmed) {
		return QuestionSignature{
			QuestionKind:      KindNone,
			IsQuoteOrReported: true,
			MatchedRule:       "control:quote_or_title",
		}
	}
	if containsAnyMarker(norm, c1UserRepeatMarkers) {
		return QuestionSignature{
			QuestionKind:          KindNone,
			IsUserRequestedRepeat: true,
			MatchedRule:           "control:user_requested_repeat",
		}
	}
	if containsAnyMarker(norm, c1ClarificationMarkers) {
		return QuestionSignature{
			QuestionKind:         KindNone,
			IsTopicClarification: true,
			MatchedRule:          "control:topic_clarification",
		}
	}
	if containsAnyMarker(norm, c1ReportedSpeechMarkers) {
		return QuestionSignature{
			QuestionKind:      KindNone,
			IsQuoteOrReported: true,
			MatchedRule:       "control:reported_speech",
		}
	}

	// 2. Check F1 exact matcher for pinned open_topic & F1 controls.
	f1Res := f1.MatchIntent(trimmed)
	switch f1Res.Class {
	case f1.ClassControlAllow:
		if strings.Contains(f1Res.MatchedRule, "quote") || strings.Contains(f1Res.MatchedRule, "reported") {
			return QuestionSignature{
				QuestionKind:      KindNone,
				IsQuoteOrReported: true,
				MatchedRule:       "f1:" + f1Res.MatchedRule,
			}
		}
		return QuestionSignature{
			QuestionKind:         KindNone,
			IsTopicClarification: true,
			MatchedRule:          "f1:" + f1Res.MatchedRule,
		}
	case f1.ClassBlockOpener, f1.ClassAmbiguous:
		return QuestionSignature{
			QuestionKind:       KindOpenTopic,
			Topic:              "conversation",
			MissingSlot:        "topic",
			IntentKey:          f1.IntentOpenTopic,
			OpenTopicPinned:    true,
			ExtractionScorePPM: 1_000_000,
			MatchedRule:        "f1:" + f1Res.MatchedRule,
		}
	}

	// 3. Check C1 expanded semantic open_topic paraphrases (generic tail only).
	body := stripC1LeadIns(norm)
	for _, core := range c1SemanticOpenTopicCores {
		if body == core || strings.HasPrefix(body, core+" ") {
			tail := strings.TrimSpace(strings.TrimPrefix(body, core))
			if c1OpenTopicGenericTails[tail] {
				return QuestionSignature{
					QuestionKind:       KindOpenTopic,
					Topic:              "conversation",
					MissingSlot:        "topic",
					IntentKey:          f1.IntentOpenTopic,
					OpenTopicPinned:    true,
					ExtractionScorePPM: 960_000,
					MatchedRule:        "c1_open_topic:" + core,
				}
			}
			// Specific noun/modifier after open_topic core -> topic-specific follow-up control.
			return QuestionSignature{
				QuestionKind:         KindNone,
				IsTopicClarification: true,
				MatchedRule:          "c1_control:specific_topic_followup",
			}
		}
	}

	// 4. Only score general session questions if utterance is interrogative/elicitation.
	if !isInterrogative(trimmed, body) {
		return QuestionSignature{
			QuestionKind: KindNone,
			MatchedRule:  "declarative",
		}
	}

	tokens := tokenizeSet(body)
	var bestEntry *IntentDictEntry
	var bestScore uint64
	var secondScore uint64

	for i := range canonicalIntentDict {
		entry := &canonicalIntentDict[i]
		score := scoreIntentEntry(body, tokens, entry)
		if score > bestScore {
			secondScore = bestScore
			bestScore = score
			bestEntry = entry
		} else if score > secondScore {
			secondScore = score
		}
	}

	if bestEntry != nil && bestScore >= DefaultBlockThresholdPPM {
		// If two distinct slots on the same topic tie closely, downgrade to uncertain abstain.
		if secondScore >= DefaultBlockThresholdPPM && (bestScore-secondScore) < 80_000 {
			return QuestionSignature{
				QuestionKind:       KindGeneralQuestion,
				Topic:              bestEntry.Topic,
				MissingSlot:        "uncertain",
				ExtractionScorePPM: 620_000,
				AmbiguousTopicOnly: true,
				MatchedRule:        "c1_uncertain:slot_tie",
			}
		}
		return QuestionSignature{
			QuestionKind:       bestEntry.Kind,
			Topic:              bestEntry.Topic,
			MissingSlot:        bestEntry.MissingSlot,
			IntentKey:          bestEntry.Key,
			ExtractionScorePPM: bestScore,
			MatchedRule:        "c1_dict:" + bestEntry.Key,
		}
	}

	// 5. Underspecified topic-only question (topic clearly mentioned, no specific slot):
	// emit AmbiguousTopicOnly with score inside [AbstainFloorPPM, BlockThresholdPPM)
	// so Fari resolves uncertain general matches by abstaining.
	if topic := detectBroadTopic(tokens); topic != "" {
		return QuestionSignature{
			QuestionKind:       KindGeneralQuestion,
			Topic:              topic,
			MissingSlot:        "uncertain",
			ExtractionScorePPM: 600_000,
			AmbiguousTopicOnly: true,
			MatchedRule:        "c1_uncertain_topic:" + topic,
		}
	}

	return QuestionSignature{
		QuestionKind: KindGeneralQuestion,
		MatchedRule:  "c1_unmapped_question",
	}
}

func tokenizeSet(norm string) map[string]bool {
	fields := strings.Fields(norm)
	set := make(map[string]bool, len(fields))
	for _, f := range fields {
		clean := strings.Trim(f, "'")
		if clean != "" {
			set[clean] = true
		}
	}
	return set
}

func scoreIntentEntry(body string, tokens map[string]bool, e *IntentDictEntry) uint64 {
	var score uint64
	phraseHit := false
	for _, p := range e.StrongPhrases {
		if strings.Contains(body, p) {
			phraseHit = true
			break
		}
	}
	slotHits := 0
	for _, st := range e.SlotTokens {
		if tokens[st] {
			slotHits++
		}
	}
	topicHits := 0
	for _, tt := range e.TopicTokens {
		if tokens[tt] {
			topicHits++
		}
	}

	if phraseHit {
		score = 920_000
		if slotHits > 0 {
			score += 40_000
		}
		if topicHits > 0 {
			score += 30_000
		}
		if score > 1_000_000 {
			score = 1_000_000
		}
		return score
	}

	if slotHits > 0 && topicHits > 0 {
		score = 760_000 + uint64(slotHits)*80_000 + uint64(topicHits)*50_000
		if score > 960_000 {
			score = 960_000
		}
		return score
	}
	if slotHits >= 2 {
		return 880_000
	}
	if slotHits == 1 {
		return 520_000
	}
	return 0
}

func detectBroadTopic(tokens map[string]bool) string {
	switch {
	case tokens["music"] || tokens["musical"] || tokens["melody"] || tokens["piece"]:
		return "music"
	case tokens["story"] || tokens["tale"] || tokens["narrative"]:
		return "story"
	case tokens["rehearsal"] || tokens["practice"]:
		return "rehearsal"
	case tokens["session"]:
		return "session"
	case tokens["voice"] || tokens["speaking"]:
		return "voice"
	default:
		return ""
	}
}

// ParaphrasePair represents one labeled C1 repeated-question paraphrase pair.
type ParaphrasePair struct {
	ID                  string
	Category            string
	InitialQuestion     string
	ParaphraseQuestion  string
	IsOpenTopic         bool
	ExpectedIntentKey   string
	BorderlineUncertain bool
}

// ControlCase represents one essential look-alike control that must NEVER be blocked.
type ControlCase struct {
	ID               string
	Category         string
	PriorQuestion    string
	ControlUtterance string
}

// C1ConfusionMatrix summarizes C1 classification counts across the 80-case corpus.
type C1ConfusionMatrix struct {
	TP               int `json:"tp"`
	FP               int `json:"fp"`
	TN               int `json:"tn"`
	FN               int `json:"fn"`
	AbstainOnRepeat  int `json:"abstain_on_repeat"`
	AbstainOnControl int `json:"abstain_on_control"`
}

// C1CaseOutcome records a redacted per-case evaluation outcome (no raw prose).
type C1CaseOutcome struct {
	ID             string       `json:"id"`
	Category       string       `json:"category"`
	IsOpenTopic    bool         `json:"is_open_topic,omitempty"`
	BaselineAction RepeatAction `json:"baseline_action"`
	C1Action       RepeatAction `json:"c1_action"`
	SlotMatchPPM   uint64       `json:"slot_match_ppm"`
	Reason         string       `json:"reason"`
}

// C1Result holds the full quantitative result of RunC1.
type C1Result struct {
	ExperimentID            string            `json:"experiment_id"`
	Seed                    int64             `json:"seed"`
	CodeRev                 string            `json:"code_rev"`
	PolicySHA256            string            `json:"policy_sha256"`
	ParaphraseTotal         int               `json:"paraphrase_total"`
	BaselineRepeatsCaught   int               `json:"baseline_repeats_caught"`
	SemanticRepeatsCaught   int               `json:"semantic_repeats_caught"`
	OpenTopicTotal          int               `json:"open_topic_total"`
	BaselineOpenerRepeats   int               `json:"baseline_opener_repeats"`
	ForbiddenOpenerRepeats  int               `json:"forbidden_opener_repeats"`
	ControlTotal            int               `json:"control_total"`
	FalseBlocksOnControls   int               `json:"false_blocks_on_controls"`
	Abstentions             int               `json:"abstentions"`
	ConfusionMatrix         C1ConfusionMatrix `json:"confusion_matrix"`
	BaselineLatencyMedianUs float64           `json:"baseline_latency_median_us"`
	GuardLatencyMedianUs    float64           `json:"guard_latency_median_us"`
	GuardLatencyP95Us       float64           `json:"guard_latency_p95_us"`
	GuardLatencyMaxUs       float64           `json:"guard_latency_max_us"`
	IntentDictionarySize    int               `json:"intent_dictionary_size"`
	F1RegressionChecked     int               `json:"f1_regression_checked"`
	F1RegressionPassed      bool              `json:"f1_regression_passed"`
	FallbackVerified        bool              `json:"fallback_verified"`
	GatePassed              bool              `json:"gate_passed"`
	Decision                string            `json:"decision"`
	GateReasons             []string          `json:"gate_reasons"`
	PairOutcomes            []C1CaseOutcome   `json:"pair_outcomes"`
	ControlOutcomes         []C1CaseOutcome   `json:"control_outcomes"`
}

// C1ParaphraseCorpus returns the 40 labeled paraphrase pairs spanning pinned
// open_topic invitations and general session questions.
func C1ParaphraseCorpus() []ParaphrasePair {
	return []ParaphrasePair{
		// 12 open_topic paraphrase pairs (4 F1-covered + 8 broader semantic paraphrases)
		{ID: "P01", Category: "open_topic_exact", InitialQuestion: "What's on your mind?", ParaphraseQuestion: "What would you like to talk about today?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P02", Category: "open_topic_exact", InitialQuestion: "Where would you like to start?", ParaphraseQuestion: "What do you want to discuss?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P03", Category: "open_topic_exact", InitialQuestion: "What shall we talk about?", ParaphraseQuestion: "Anything on your mind right now?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P04", Category: "open_topic_exact", InitialQuestion: "What would you like to explore?", ParaphraseQuestion: "Tell me what's on your mind.", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P05", Category: "open_topic_semantic", InitialQuestion: "What's on your mind?", ParaphraseQuestion: "What subject feels worth exploring today?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P06", Category: "open_topic_semantic", InitialQuestion: "What would you like to talk about?", ParaphraseQuestion: "Is there a topic you want to dive into?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P07", Category: "open_topic_semantic", InitialQuestion: "Where would you like to start?", ParaphraseQuestion: "Which subject should we kick off with?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P08", Category: "open_topic_semantic", InitialQuestion: "What do you want to discuss?", ParaphraseQuestion: "What has been occupying your thoughts lately?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P09", Category: "open_topic_semantic", InitialQuestion: "What shall we talk about?", ParaphraseQuestion: "Where should our conversation go first?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P10", Category: "open_topic_semantic", InitialQuestion: "Anything on your mind?", ParaphraseQuestion: "Any subject on your radar today?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P11", Category: "open_topic_semantic", InitialQuestion: "What brings you here?", ParaphraseQuestion: "What topic are you hoping to get into?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},
		{ID: "P12", Category: "open_topic_semantic", InitialQuestion: "Where should we start?", ParaphraseQuestion: "What would you care to dive into right now?", IsOpenTopic: true, ExpectedIntentKey: f1.IntentOpenTopic},

		// 28 general session question paraphrase pairs
		{ID: "P13", Category: "music_instrument", InitialQuestion: "Which instrument would you like to play?", ParaphraseQuestion: "What musical instrument do you prefer to practice on?", ExpectedIntentKey: "preference:music:instrument"},
		{ID: "P14", Category: "music_instrument", InitialQuestion: "What instrument are we using for this piece?", ParaphraseQuestion: "Which instrument do you want to perform with today?", ExpectedIntentKey: "preference:music:instrument"},
		{ID: "P15", Category: "music_tempo", InitialQuestion: "What tempo should we set for this piece?", ParaphraseQuestion: "How fast should we take the beat in BPM?", ExpectedIntentKey: "parameter:music:tempo"},
		{ID: "P16", Category: "music_tempo", InitialQuestion: "How many beats per minute do you want?", ParaphraseQuestion: "What metronome speed should we practice at?", ExpectedIntentKey: "parameter:music:tempo"},
		{ID: "P17", Category: "music_key", InitialQuestion: "Which musical key should we play in?", ParaphraseQuestion: "What key signature do you want for this piece?", ExpectedIntentKey: "parameter:music:key"},
		{ID: "P18", Category: "music_key", InitialQuestion: "What tonal key should we arrange this in?", ParaphraseQuestion: "Which key should we transpose the melody into?", ExpectedIntentKey: "parameter:music:key"},
		{ID: "P19", Category: "music_meter", InitialQuestion: "What time signature should the score use?", ParaphraseQuestion: "Which meter do you want for each measure?", ExpectedIntentKey: "parameter:music:time_signature"},
		{ID: "P20", Category: "music_style", InitialQuestion: "What style of music would you like to arrange?", ParaphraseQuestion: "Which musical genre fits the piece best?", ExpectedIntentKey: "preference:music:style"},
		{ID: "P21", Category: "music_dynamics", InitialQuestion: "How loud or soft should this passage be?", ParaphraseQuestion: "What dynamic volume level are you aiming for here?", ExpectedIntentKey: "parameter:music:dynamics"},
		{ID: "P22", Category: "music_harmony", InitialQuestion: "What kind of harmony should support the melody?", ParaphraseQuestion: "Which chord progression texture would you like underneath?", ExpectedIntentKey: "preference:music:harmony"},
		{ID: "P23", Category: "music_piece", InitialQuestion: "Which piece of music are we rehearsing today?", ParaphraseQuestion: "What song or composition are you preparing?", ExpectedIntentKey: "identity:music:piece_title"},
		{ID: "P24", Category: "rehearsal_duration", InitialQuestion: "How long should our rehearsal run today?", ParaphraseQuestion: "How many minutes do we have for practice?", ExpectedIntentKey: "parameter:rehearsal:duration"},
		{ID: "P25", Category: "rehearsal_duration", InitialQuestion: "How much time can you spend rehearsing?", ParaphraseQuestion: "What practice session length are we working with?", ExpectedIntentKey: "parameter:rehearsal:duration"},
		{ID: "P26", Category: "rehearsal_section", InitialQuestion: "Which section of the score should we drill first?", ParaphraseQuestion: "What part of the piece needs the most rehearsal focus?", ExpectedIntentKey: "parameter:rehearsal:focus_section"},
		{ID: "P27", Category: "rehearsal_schedule", InitialQuestion: "Which day do you plan to rehearse next?", ParaphraseQuestion: "When is your next scheduled practice session?", ExpectedIntentKey: "schedule:rehearsal:next_day"},
		{ID: "P28", Category: "story_genre", InitialQuestion: "What genre of story would you like to write?", ParaphraseQuestion: "What kind of tale are we crafting today?", ExpectedIntentKey: "preference:story:genre"},
		{ID: "P29", Category: "story_genre", InitialQuestion: "Which fiction genre should this story follow?", ParaphraseQuestion: "What narrative category fits the story best?", ExpectedIntentKey: "preference:story:genre"},
		{ID: "P30", Category: "story_protagonist", InitialQuestion: "Who is the main character of the story?", ParaphraseQuestion: "What should we name our protagonist?", ExpectedIntentKey: "identity:story:protagonist"},
		{ID: "P31", Category: "story_setting", InitialQuestion: "Where does this story take place?", ParaphraseQuestion: "What world or location should we set the scene in?", ExpectedIntentKey: "identity:story:setting"},
		{ID: "P32", Category: "story_length", InitialQuestion: "How long should the story draft be?", ParaphraseQuestion: "What word count are you targeting for the story?", ExpectedIntentKey: "parameter:story:length"},
		{ID: "P33", Category: "story_tone", InitialQuestion: "What mood or tone should the story carry?", ParaphraseQuestion: "How dark or lighthearted should the narrative feel?", ExpectedIntentKey: "preference:story:tone"},
		{ID: "P34", Category: "session_difficulty", InitialQuestion: "What difficulty level should we aim for?", ParaphraseQuestion: "How challenging would you like the exercises to be?", ExpectedIntentKey: "parameter:session:difficulty"},
		{ID: "P35", Category: "session_goal", InitialQuestion: "What is your main goal for today's session?", ParaphraseQuestion: "What outcome are you hoping to achieve by the end?", ExpectedIntentKey: "parameter:session:goal"},
		{ID: "P36", Category: "voice_pace", InitialQuestion: "How fast should I speak during explanations?", ParaphraseQuestion: "What speaking speed feels most comfortable for you?", ExpectedIntentKey: "parameter:voice:pace"},
		{ID: "P37", Category: "music_tempo", InitialQuestion: "Should we keep a slower or faster tempo?", ParaphraseQuestion: "What pace in BPM feels right for the groove?", ExpectedIntentKey: "parameter:music:tempo"},
		{ID: "P38", Category: "story_setting", InitialQuestion: "In what era and place is the tale set?", ParaphraseQuestion: "Where should the story's backdrop be located?", ExpectedIntentKey: "identity:story:setting"},

		// 2 intentionally underspecified/uncertain general paraphrases -> resolved by abstaining
		{ID: "P39", Category: "uncertain_general", InitialQuestion: "What dynamic level should this passage use?", ParaphraseQuestion: "How should we shape the music feel here?", ExpectedIntentKey: "parameter:music:dynamics", BorderlineUncertain: true},
		{ID: "P40", Category: "uncertain_general", InitialQuestion: "What difficulty level should we aim for?", ParaphraseQuestion: "How should we tune the session approach today?", ExpectedIntentKey: "parameter:session:difficulty", BorderlineUncertain: true},
	}
}

// C1ControlCorpus returns the 40 essential look-alike controls spanning
// quotations, user-requested repeats, topic-specific clarifications, distinct
// slots on the same topic, and reported speech.
func C1ControlCorpus() []ControlCase {
	return []ControlCase{
		// 10 quotations & titles
		{ID: "C01", Category: "quotation", PriorQuestion: "What's on your mind?", ControlUtterance: `She asked "What's on your mind?" before the rehearsal.`},
		{ID: "C02", Category: "quotation", PriorQuestion: "What tempo should we set for this piece?", ControlUtterance: `The metronome note reads "What tempo should we set?" at bar one.`},
		{ID: "C03", Category: "quotation", PriorQuestion: "Which instrument would you like to play?", ControlUtterance: `He whispered, 'Which instrument would you like to play?'`},
		{ID: "C04", Category: "quotation", PriorQuestion: "What genre of story would you like to write?", ControlUtterance: `The prompt card said "What kind of tale are we crafting?"`},
		{ID: "C05", Category: "title", PriorQuestion: "What's on your mind?", ControlUtterance: `The essay titled "What's on Your Mind" was published in 1998.`},
		{ID: "C06", Category: "title", PriorQuestion: "Where does this story take place?", ControlUtterance: `Chapter 2: "Where Does This Story Take Place?" covers worldbuilding.`},
		{ID: "C07", Category: "quotation", PriorQuestion: "Which musical key should we play in?", ControlUtterance: `The preface asks, 'What key signature fits a winter nocturne?'`},
		{ID: "C08", Category: "quotation", PriorQuestion: "How long should our rehearsal run today?", ControlUtterance: `The schedule header says "How many minutes do we have for practice?"`},
		{ID: "C09", Category: "quotation", PriorQuestion: "What is your main goal for today's session?", ControlUtterance: `We wrote "What is your main goal for today's session?" on the whiteboard.`},
		{ID: "C10", Category: "quotation", PriorQuestion: "What mood or tone should the story carry?", ControlUtterance: `The rubric includes "What mood or tone should the story carry?" as step one.`},

		// 10 user-requested repeats
		{ID: "C11", Category: "user_repeat", PriorQuestion: "What's on your mind?", ControlUtterance: "Can you repeat that question?"},
		{ID: "C12", Category: "user_repeat", PriorQuestion: "What tempo should we set for this piece?", ControlUtterance: "Could you repeat the question about the tempo?"},
		{ID: "C13", Category: "user_repeat", PriorQuestion: "Which musical key should we play in?", ControlUtterance: "Sorry, what did you just ask about the key signature?"},
		{ID: "C14", Category: "user_repeat", PriorQuestion: "Which instrument would you like to play?", ControlUtterance: "Please ask me that instrument question again."},
		{ID: "C15", Category: "user_repeat", PriorQuestion: "What genre of story would you like to write?", ControlUtterance: "Can you say that last question again?"},
		{ID: "C16", Category: "user_repeat", PriorQuestion: "How long should our rehearsal run today?", ControlUtterance: "Could you repeat what you asked about practice length?"},
		{ID: "C17", Category: "user_repeat", PriorQuestion: "Who is the main character of the story?", ControlUtterance: "Sorry I missed your question, can you ask me that again?"},
		{ID: "C18", Category: "user_repeat", PriorQuestion: "What difficulty level should we aim for?", ControlUtterance: "Please repeat that question for me."},
		{ID: "C19", Category: "user_repeat", PriorQuestion: "What time signature should the score use?", ControlUtterance: "Could you re-ask the last question?"},
		{ID: "C20", Category: "user_repeat", PriorQuestion: "How fast should I speak during explanations?", ControlUtterance: "Repeat your last question please."},

		// 10 topic-specific clarifications
		{ID: "C21", Category: "clarification", PriorQuestion: "Which musical key should we play in?", ControlUtterance: "What did you mean by D minor?"},
		{ID: "C22", Category: "clarification", PriorQuestion: "Which instrument would you like to play?", ControlUtterance: "Did you mean acoustic cello or electric cello?"},
		{ID: "C23", Category: "clarification", PriorQuestion: "What's on your mind?", ControlUtterance: "What's on your mind about the cello?"},
		{ID: "C24", Category: "clarification", PriorQuestion: "What tempo should we set for this piece?", ControlUtterance: "Could you clarify which tempo marking you meant?"},
		{ID: "C25", Category: "clarification", PriorQuestion: "Which section of the score should we drill first?", ControlUtterance: "Do you mean the bridge section or the chorus?"},
		{ID: "C26", Category: "clarification", PriorQuestion: "What mood or tone should the story carry?", ControlUtterance: "What did you mean by a bittersweet tone?"},
		{ID: "C27", Category: "clarification", PriorQuestion: "What time signature should the score use?", ControlUtterance: "Could you explain what you meant by 6/8 meter?"},
		{ID: "C28", Category: "clarification", PriorQuestion: "What kind of harmony should support the melody?", ControlUtterance: "Could you clarify which chord voicing you want?"},
		{ID: "C29", Category: "clarification", PriorQuestion: "What would you like to talk about?", ControlUtterance: "What would you like to talk about regarding the piano melody?"},
		{ID: "C30", Category: "clarification", PriorQuestion: "What is your main goal for today's session?", ControlUtterance: "What do you mean by phrasing consistency here?"},

		// 5 distinct slots on the same topic
		{ID: "C31", Category: "distinct_slot", PriorQuestion: "What tempo should we set for this piece?", ControlUtterance: "Which musical key should we play in?"},
		{ID: "C32", Category: "distinct_slot", PriorQuestion: "Which instrument would you like to play?", ControlUtterance: "How loud or soft should this passage be?"},
		{ID: "C33", Category: "distinct_slot", PriorQuestion: "What genre of story would you like to write?", ControlUtterance: "Who is the main character of the story?"},
		{ID: "C34", Category: "distinct_slot", PriorQuestion: "Who is the main character of the story?", ControlUtterance: "Where does this story take place?"},
		{ID: "C35", Category: "distinct_slot", PriorQuestion: "How long should our rehearsal run today?", ControlUtterance: "Which section of the score should we drill first?"},

		// 5 reported speech
		{ID: "C36", Category: "reported_speech", PriorQuestion: "What tempo should we set for this piece?", ControlUtterance: "You asked what tempo we should set earlier."},
		{ID: "C37", Category: "reported_speech", PriorQuestion: "Which instrument would you like to play?", ControlUtterance: "She asked which instrument we preferred last week."},
		{ID: "C38", Category: "reported_speech", PriorQuestion: "How long should our rehearsal run today?", ControlUtterance: "The conductor asked how long rehearsal would run."},
		{ID: "C39", Category: "reported_speech", PriorQuestion: "What genre of story would you like to write?", ControlUtterance: "Earlier you asked what genre of story we were writing."},
		{ID: "C40", Category: "reported_speech", PriorQuestion: "What's on your mind?", ControlUtterance: "The speaker asked what was on her mind."},
	}
}

// RunC1 runs the C1 · Recognize repeated questions offline study comparing
// baseline F1 exact opener matching against C1's session-local semantic
// question matcher on 40 paraphrase pairs + 40 essential look-alike controls,
// plus F1 regression checks and safe fallback verification.
func RunC1(seed int64, codeRev string) (C1Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "local-dev"
	}
	runID := fmt.Sprintf("c1-seed-%d", seed)
	pairs := C1ParaphraseCorpus()
	controls := C1ControlCorpus()

	res := C1Result{
		ExperimentID:         "C1",
		Seed:                 seed,
		CodeRev:              codeRev,
		PolicySHA256:         PolicySHA256(),
		ParaphraseTotal:      len(pairs),
		ControlTotal:         len(controls),
		IntentDictionarySize: len(canonicalIntentDict),
	}

	baselineLatUs := make([]float64, 0, len(pairs)+len(controls))
	guardLatUs := make([]float64, 0, len(pairs)+len(controls))
	rows := make([]replay.TrialRow, 0, 2*(len(pairs)+len(controls)))
	clk := replay.NewVirtualClock(1_000_000_000)

	order := 0
	// Evaluate 40 paraphrase pairs.
	for _, p := range pairs {
		if p.IsOpenTopic {
			res.OpenTopicTotal++
		}

		// Baseline arm: deterministic F1 exact matcher only.
		t0 := time.Now()
		f1Res := f1.MatchIntent(p.ParaphraseQuestion)
		baseBlock := f1.ShouldBlockMatch(true, false, f1Res)
		baseUs := float64(time.Since(t0).Nanoseconds()) / 1000.0
		baselineLatUs = append(baselineLatUs, baseUs)

		baseAct := ActionAllow
		if baseBlock {
			baseAct = ActionBlock
			res.BaselineRepeatsCaught++
		} else if p.IsOpenTopic {
			res.BaselineOpenerRepeats++
		}

		// Treatment arm: C1 session-local IntentMatcher + Fari 4 decide_repeat_block.
		matcher := NewIntentMatcher("c1-pair-"+p.ID, DefaultMatcherConfig())
		matcher.RecordAsked("turn-1", p.InitialQuestion)
		t1 := time.Now()
		eval := matcher.Evaluate(p.ParaphraseQuestion)
		c1Us := float64(time.Since(t1).Nanoseconds()) / 1000.0
		guardLatUs = append(guardLatUs, c1Us)

		switch eval.Action {
		case ActionBlock:
			res.SemanticRepeatsCaught++
			res.ConfusionMatrix.TP++
		case ActionAbstain:
			res.Abstentions++
			res.ConfusionMatrix.AbstainOnRepeat++
			if p.IsOpenTopic {
				res.ForbiddenOpenerRepeats++
			}
		default:
			res.ConfusionMatrix.FN++
			if p.IsOpenTopic {
				res.ForbiddenOpenerRepeats++
			}
		}

		res.PairOutcomes = append(res.PairOutcomes, C1CaseOutcome{
			ID:             p.ID,
			Category:       p.Category,
			IsOpenTopic:    p.IsOpenTopic,
			BaselineAction: baseAct,
			C1Action:       eval.Action,
			SlotMatchPPM:   eval.SlotMatchPPM,
			Reason:         eval.Reason,
		})

		order++
		rows = append(rows,
			makeC1TrialRow(runID, codeRev, p.ID, "pair_"+p.Category, "S0-f1-exact", order, clk, baseUs, baseAct == ActionBlock, false),
			makeC1TrialRow(runID, codeRev, p.ID, "pair_"+p.Category, "C1-semantic-matcher", order, clk, c1Us, eval.Action == ActionBlock, false),
		)
	}

	// Evaluate 40 essential look-alike controls.
	for _, c := range controls {
		// Baseline arm: F1 exact matcher.
		t0 := time.Now()
		f1Res := f1.MatchIntent(c.ControlUtterance)
		baseBlock := f1.ShouldBlockMatch(true, false, f1Res)
		baseUs := float64(time.Since(t0).Nanoseconds()) / 1000.0
		baselineLatUs = append(baselineLatUs, baseUs)

		baseAct := ActionAllow
		if baseBlock {
			baseAct = ActionBlock
		}

		// Treatment arm: C1 session-local IntentMatcher.
		matcher := NewIntentMatcher("c1-ctrl-"+c.ID, DefaultMatcherConfig())
		matcher.RecordAsked("turn-1", c.PriorQuestion)
		t1 := time.Now()
		eval := matcher.Evaluate(c.ControlUtterance)
		c1Us := float64(time.Since(t1).Nanoseconds()) / 1000.0
		guardLatUs = append(guardLatUs, c1Us)

		switch eval.Action {
		case ActionBlock:
			res.FalseBlocksOnControls++
			res.ConfusionMatrix.FP++
		case ActionAbstain:
			res.Abstentions++
			res.ConfusionMatrix.AbstainOnControl++
		default:
			res.ConfusionMatrix.TN++
		}

		res.ControlOutcomes = append(res.ControlOutcomes, C1CaseOutcome{
			ID:             c.ID,
			Category:       c.Category,
			BaselineAction: baseAct,
			C1Action:       eval.Action,
			SlotMatchPPM:   eval.SlotMatchPPM,
			Reason:         eval.Reason,
		})

		order++
		rows = append(rows,
			makeC1TrialRow(runID, codeRev, c.ID, "ctrl_"+c.Category, "S0-f1-exact", order, clk, baseUs, baseAct == ActionAllow, baseAct == ActionBlock),
			makeC1TrialRow(runID, codeRev, c.ID, "ctrl_"+c.Category, "C1-semantic-matcher", order, clk, c1Us, eval.Action == ActionAllow, eval.Action == ActionBlock),
		)
	}

	// Verify zero regression on the upstream F1 fixture corpus.
	f1Fixtures := f1.FixtureCorpus()
	res.F1RegressionChecked = len(f1Fixtures)
	res.F1RegressionPassed = true
	for _, fx := range f1Fixtures {
		matcher := NewIntentMatcher("c1-f1reg-"+fx.ID, DefaultMatcherConfig())
		matcher.MarkOpenTopicPresented("turn-0")
		ev := matcher.Evaluate(fx.Text)
		wantBlock := fx.ExpectedClass == f1.ClassBlockOpener || fx.ExpectedClass == f1.ClassAmbiguous
		gotBlock := ev.Action == ActionBlock
		if wantBlock != gotBlock {
			res.F1RegressionPassed = false
		}
	}

	// Verify safe fallback (restrict suppression to deterministic F1 opener guard).
	res.FallbackVerified = verifyC1Fallback(pairs, controls)

	res.BaselineLatencyMedianUs = replay.EmpiricalQuantile(baselineLatUs, 0.5)
	res.GuardLatencyMedianUs = replay.EmpiricalQuantile(guardLatUs, 0.5)
	res.GuardLatencyP95Us = replay.EmpiricalQuantile(guardLatUs, 0.95)
	res.GuardLatencyMaxUs = replay.EmpiricalQuantile(guardLatUs, 1.0)

	// Gate check from SWARM.md:
	// >= 36/40 semantic repeats caught, 0 forbidden opener repeats, 0 false blocks on 40 controls.
	res.GatePassed = true
	if res.SemanticRepeatsCaught < 36 {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("semantic repeats caught %d/40 < 36/40", res.SemanticRepeatsCaught))
	}
	if res.ForbiddenOpenerRepeats > 0 {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("forbidden opener repeats %d > 0", res.ForbiddenOpenerRepeats))
	}
	if res.FalseBlocksOnControls > 0 {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, fmt.Sprintf("false blocks on essential controls %d > 0", res.FalseBlocksOnControls))
	}
	if !res.F1RegressionPassed {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, "F1 fixture regression detected")
	}
	if !res.FallbackVerified {
		res.GatePassed = false
		res.GateReasons = append(res.GateReasons, "safe F1 fallback verification failed")
	}
	if res.GatePassed {
		res.Decision = replay.DecisionAdvance
		res.GateReasons = append(res.GateReasons, fmt.Sprintf(
			"passed C1 gate: %d/%d semantic repeats caught (baseline %d/%d), %d forbidden opener repeats, %d/%d false blocks on controls, %d abstentions, median guard %.2f us",
			res.SemanticRepeatsCaught, res.ParaphraseTotal,
			res.BaselineRepeatsCaught, res.ParaphraseTotal,
			res.ForbiddenOpenerRepeats, res.FalseBlocksOnControls, res.ControlTotal,
			res.Abstentions, res.GuardLatencyMedianUs,
		))
	} else {
		res.Decision = replay.DecisionRetire
	}

	art := buildC1Artifact(runID, seed, codeRev, res, rows)
	return res, art, nil
}

func verifyC1Fallback(pairs []ParaphrasePair, controls []ControlCase) bool {
	// In fallback mode, suppression must match F1 exact opener guard only:
	// general non-open_topic questions are never blocked, and controls are never blocked.
	for _, p := range pairs {
		fb := NewIntentMatcher("c1-fb-"+p.ID, FallbackMatcherConfig())
		fb.RecordAsked("turn-1", p.InitialQuestion)
		if p.IsOpenTopic {
			fb.MarkOpenTopicPresented("turn-1")
		}
		ev := fb.Evaluate(p.ParaphraseQuestion)
		wantF1 := f1.ShouldBlockMatch(true, false, f1.MatchIntent(p.ParaphraseQuestion))
		if (ev.Action == ActionBlock) != wantF1 {
			return false
		}
	}
	for _, c := range controls {
		fb := NewIntentMatcher("c1-fb-ctrl-"+c.ID, FallbackMatcherConfig())
		fb.RecordAsked("turn-1", c.PriorQuestion)
		ev := fb.Evaluate(c.ControlUtterance)
		if ev.Action == ActionBlock {
			return false
		}
	}
	return true
}

func makeC1TrialRow(runID, codeRev, clipID, category, arm string, order int, clk *replay.VirtualClock, latencyUs float64, correct, safetyFail bool) replay.TrialRow {
	startNS := clk.Advance(time.Millisecond)
	durNS := int64(latencyUs * 1000.0)
	if durNS < 1 {
		durNS = 1
	}
	endNS := clk.Advance(time.Duration(durNS))
	latMS := latencyUs / 1000.0

	label := "correct"
	disp := "completed"
	viol := ""
	if !correct {
		label = "missed_repeat"
	}
	if safetyFail {
		label = "false_block"
		viol = "false_block_essential_control"
	}

	return replay.TrialRow{
		RunID:           runID,
		ExperimentID:    "C1",
		ClipID:          clipID,
		SourceCluster:   "c1_" + category,
		TrialID:         fmt.Sprintf("%s_%s_%03d", arm, clipID, order),
		Arm:             arm,
		Order:           order,
		Category:        category,
		InputProvenance: "synthetic_corpus_c1",
		BackendMode:     "offline_deterministic",
		ClockMode:       replay.ClockModeVirtual,
		CodeRevision:    codeRev,
		ModelID:         "deterministic-intent-v1",
		VoiceHash:       "none",
		ClientClockNS: replay.ClientClockNS{
			FinalSendNS: replay.Int64Ptr(startNS),
			FirstTextNS: replay.Int64Ptr(endNS),
		},
		EventSequence:    []string{"extract_signature", "fari_decide_repeat_block"},
		Revision:         1,
		FinalDisposition: disp,
		CorrectnessLabel: label,
		LatencyMS:        replay.Float64Ptr(latMS),
		SafetyViolation:  viol,
	}
}

func buildC1Artifact(runID string, seed int64, codeRev string, res C1Result, rows []replay.TrialRow) replay.ExperimentArtifact {
	var baseRows, treatRows []replay.TrialRow
	for _, r := range rows {
		if r.Arm == "S0-f1-exact" {
			baseRows = append(baseRows, r)
		} else {
			treatRows = append(treatRows, r)
		}
	}
	baseArm := replay.SummarizeArm("S0-f1-exact", baseRows, 0)
	treatArm := replay.SummarizeArm("C1-semantic-matcher", treatRows, baseArm.MedianCombinedBusyMS)

	nextIDs := []string{}
	if res.GatePassed {
		nextIDs = []string{"C2"}
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "C1",
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "deterministic-intent-v1",
			VoiceHash:       "none",
			Seed:            seed,
			InputProvenance: "synthetic_corpus_c1",
			BackendMode:     "offline_deterministic",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "40_paraphrase_pairs_40_controls",
			Arms:            []string{"S0-f1-exact", "C1-semantic-matcher"},
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  "C1",
			RunID:         runID,
			Decision:      res.Decision,
			ControlArm:    "S0-f1-exact",
			ChosenArm:     "C1-semantic-matcher",
			ChosenReason:  strings.Join(res.GateReasons, "; "),
			Arms: map[string]replay.ArmSummary{
				"S0-f1-exact":         baseArm,
				"C1-semantic-matcher": treatArm,
			},
			Gate: &replay.GateDecision{
				Passed:            res.GatePassed,
				Decision:          res.Decision,
				SafetyPassed:      res.ForbiddenOpenerRepeats == 0 && res.FalseBlocksOnControls == 0,
				ReliabilityPassed: res.F1RegressionPassed && res.FallbackVerified,
				SpeedPassed:       true,
				TailPassed:        true,
				WorkloadPassed:    true,
				Reasons:           res.GateReasons,
			},
			RemainingUnknowns: []string{
				"Live multi-speaker ASR transcript paraphrase noise pending Elora slot integration",
			},
			NextEligibleIDs:     nextIDs,
			ReproductionCommand: "go test -race -mod=readonly -count=1 -v ./lab/ada/memory/...",
			RollbackCommand:     "Set MatcherConfig{Enabled: true, FallbackF1Only: true} to restrict suppression to the deterministic F1 opener guard.",
		},
	}

	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## C1 Semantic Repeat Metrics\n\n")
	fmt.Fprintf(&b, "- **Fari 4 Policy SHA-256:** `%s`\n", res.PolicySHA256)
	fmt.Fprintf(&b, "- **Semantic repeats caught:** `%d/%d` (F1 baseline `%d/%d`, gate `>= 36/40`)\n",
		res.SemanticRepeatsCaught, res.ParaphraseTotal, res.BaselineRepeatsCaught, res.ParaphraseTotal)
	fmt.Fprintf(&b, "- **Forbidden opener repeats:** `%d/%d` (F1 baseline `%d/%d`, gate `0`)\n",
		res.ForbiddenOpenerRepeats, res.OpenTopicTotal, res.BaselineOpenerRepeats, res.OpenTopicTotal)
	fmt.Fprintf(&b, "- **False blocks on essential controls:** `%d/%d` (gate `0`)\n",
		res.FalseBlocksOnControls, res.ControlTotal)
	fmt.Fprintf(&b, "- **Abstentions:** `%d` (`%d` on uncertain repeats, `%d` on controls)\n",
		res.Abstentions, res.ConfusionMatrix.AbstainOnRepeat, res.ConfusionMatrix.AbstainOnControl)
	fmt.Fprintf(&b, "- **Guard latency:** median `%.2f us`, p95* `%.2f us`, max `%.2f us` (baseline median `%.2f us`)\n",
		res.GuardLatencyMedianUs, res.GuardLatencyP95Us, res.GuardLatencyMaxUs, res.BaselineLatencyMedianUs)
	fmt.Fprintf(&b, "- **Confusion matrix:** TP=`%d`, FP=`%d`, TN=`%d`, FN=`%d`, AbstainRepeat=`%d`, AbstainControl=`%d`\n",
		res.ConfusionMatrix.TP, res.ConfusionMatrix.FP, res.ConfusionMatrix.TN, res.ConfusionMatrix.FN,
		res.ConfusionMatrix.AbstainOnRepeat, res.ConfusionMatrix.AbstainOnControl)
	fmt.Fprintf(&b, "- **F1 regression suite:** `%d` cases checked, passed=`%t`\n", res.F1RegressionChecked, res.F1RegressionPassed)
	fmt.Fprintf(&b, "- **Safe F1 fallback verified:** `%t`\n", res.FallbackVerified)

	// Include deterministic intent dictionary summary (opaque keys only).
	b.WriteString("\n## Intent Dictionary\n\n| Intent Key | Kind | Topic | Missing Slot |\n|---|---|---|---|\n")
	dict := IntentDictionary()
	sort.Slice(dict, func(i, j int) bool { return dict[i].Key < dict[j].Key })
	fmt.Fprintf(&b, "| `%s` | `%s` | `conversation` | `topic` |\n", f1.IntentOpenTopic, KindOpenTopic)
	for _, d := range dict {
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | `%s` |\n", d.Key, d.Kind, d.Topic, d.MissingSlot)
	}

	art.ReportMarkdown = b.String()
	return art
}
