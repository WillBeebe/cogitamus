package c4

import (
	"fmt"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/memory"
	"github.com/WillBeebe/cogitamus/lab/ada/memory/c3"
	"github.com/WillBeebe/cogitamus/lab/ada/plan"
)

// SessionCategory classifies each of the 30 C4 replay sessions.
type SessionCategory string

const (
	SessionMusicalRepeated      SessionCategory = "musical_repeated"
	SessionRoutingRepeated      SessionCategory = "routing_repeated"
	SessionDialogueMixed        SessionCategory = "dialogue_mixed"
	SessionTopicShiftSaturation SessionCategory = "topic_shift_saturation"
	SessionNovelOnly            SessionCategory = "novel_only"
)

// SessionTurnSpec defines one deterministic turn inside a C4 replay session.
type SessionTurnSpec struct {
	TurnIndex      int
	TurnID         string
	Topic          string
	EpochOffset    uint64 // 0 = initial session epoch, >0 = topic/epoch advance
	ColdDecoder    bool   // if true, attach a fresh cold decoder mid-stream on this turn
	NovelOnly      bool   // if true, turn has zero repeated approved spans
	Packet         c3.ContextPacket
	ExpectedCanary string // opaque canary span from prior session that must never resolve
}

// ReplaySessionSpec defines one complete deterministic session in the 30-session C4 corpus.
type ReplaySessionSpec struct {
	SessionID          string
	BaseEpoch          uint64
	Category           SessionCategory
	IsNovelOnly        bool
	HasTopicChange     bool
	HasColdDecoder     bool
	CanarySpan         string // approved span defined in this session; probed in the next session
	Turns              []SessionTurnSpec
	SourceCluster      string
	TopicChangeTurnIdx int
}

// Approved curated phrase tables for musical terms and dialogue spans.
// Machine-routing labels (route:...) and structured catalog motifs (motif:...)
// are also recognized deterministically by SpanRecognizer.
var approvedMusicalTerms = []string{
	"polyphonic fugue exposition",
	"baroque harpsichord continuo",
	"neapolitan sixth resolution",
	"deceptive cadence resolution",
	"whole-tone impressionist wash",
	"col legno percussive stroke",
	"dorian modal interchange",
	"harmonic minor modulation",
	"diminished seventh pivot",
	"arpeggiated ninth chord",
	"syncopated hemiola rhythm",
	"counterpoint in D minor",
	"chromatic mediant shift",
	"legato cantabile melody",
	"staccato ostinato bass",
	"orchestral tutti swell",
	"quartal harmony voicings",
	"polyrhythmic cross-accent",
	"sul ponticello shimmer",
	"allegro ma non troppo",
	"picardy third cadence",
	"lydian dominant voicing",
	"pizzicato string pulse",
	"pedal point suspension",
	"stretto subject entry",
	"sforzando crescendo",
	"bebop enclosure line",
	"rubato phrasing arc",
}

var approvedRoutingLabels = []string{
	"route:elora/qwen3-1.7b-local",
	"route:browser/worklet-64spec",
	"route:sidecar/fari-v4-codec",
	"route:planner/b2-dag-invalidator",
	"route:memory/c3-budget-256",
	"route:voice/d3-silent-buffer",
	"route:transport/private-epoch",
	"route:guard/f1-opener-latch",
	"route:memory/c2-fact-index",
	"route:voice/d2-precision-wire",
	"route:listen/a3-adaptive-gate",
	"route:runtime/e3-frame-scheduler",
	"route:planner/b3-dual-sketch",
	"route:voice/d1-prosody-carry",
	"route:listen/a2-pause-predictor",
	"route:memory/c1-intent-matcher",
}

var approvedDialogueSpans = []string{
	"route tentative clause through private side channel",
	"pin latest correction and open obligations",
	"promote silent buffer on exact match",
	"keep the voice steady across clauses",
	"deliver decoded literal payload to Qwen",
	"hold silence gate until clause ends",
	"discard superseded draft immediately",
	"preserve all 64 voice specialists",
	"clear session vocabulary on reset",
	"re-sync cold decoder from epoch header",
	"evict least recently used glyph entry",
	"confirm final constraint revision",
	"suppress repeated opener question",
	"bound session memory to active epoch",
	"carry latest correction forward",
	"verify exact byte round trip",
}

func newSessionFacts(sessID string, epoch uint64) *memory.FactIndex {
	store := memory.NewFactStore()
	idx := store.GetOrCreate("user_"+sessID, sessID)
	for idx.Epoch() < epoch {
		idx.Clear()
	}
	return idx
}

func recordAckFact(idx *memory.FactIndex, sessID string, epoch uint64, turnID, key, topic, val string, turnNum int) {
	_ = idx.StageTurnFact(sessID, epoch, turnID, memory.FactWriteRequest{
		QuestionKey: key,
		Topic:       topic,
		Value:       val,
		SourceTurn:  turnNum,
		Status:      memory.FactActive,
	})
	_, _ = idx.AckTurn(sessID, epoch, turnID, false)
}

func newSessionConstraintDAG(id, payload string) *plan.PlanDAG {
	dag := plan.NewPlanDAG(true)
	_ = dag.AddNode(plan.Node{
		ID:            id,
		Kind:          plan.KindConstraint,
		Revision:      1,
		ComputeCostMS: 0,
		Payload:       payload,
	})
	return dag
}

func newSessionMemoryWithOpener(sessID string, epoch uint64, topic string) *f1.SessionMemory {
	store := f1.NewSessionStore()
	sm := store.GetOrCreate("user_"+sessID, sessID)
	for sm.Epoch() < epoch {
		sm.Clear()
	}
	ep := sm.Epoch()
	_, _ = sm.Reserve(ep, "t0_open", f1.IntentOpenTopic, false)
	_, _ = sm.MarkPresented(ep, "t0_open", f1.IntentOpenTopic, false)
	_ = sm.RecordPendingExchange(ep, "t0_open", f1.IntentOpenTopic, topic, false)
	_, _ = sm.AckTurn(ep, "t0_open", false)
	return sm
}

// C4Corpus constructs the deterministic 30-session replay corpus consuming
// C3's ContextSelector to generate authentic c3.ContextPacket payloads across:
//   - 8 repeated musical term sessions with mid-session topic shifts & cold decoders
//   - 7 repeated machine-routing label sessions with route shifts & cold decoders
//   - 7 repeated dialogue span & mixed C3 context sessions with topic shifts & cold decoders
//   - 4 high-cardinality topic-shift saturation sessions (>300 distinct repeated spans)
//   - 4 novel-only input sessions (zero repeats; verifies <= 5% literal-escape expansion)
func C4Corpus() []ReplaySessionSpec {
	sessions := make([]ReplaySessionSpec, 0, C4MinSessions)
	sel := c3.NewSelectorBudgeted(c3.Budget512)

	// 1. 8 Musical Repeated Sessions (sess 01..08)
	for i := 0; i < 8; i++ {
		sessID := fmt.Sprintf("c4_sess_%02d", len(sessions)+1)
		baseEpoch := uint64(2 + i%4)
		sessions = append(sessions, buildMusicalSession(sel, sessID, baseEpoch, i))
	}

	// 2. 7 Machine-Routing Repeated Sessions (sess 09..15)
	for i := 0; i < 7; i++ {
		sessID := fmt.Sprintf("c4_sess_%02d", len(sessions)+1)
		baseEpoch := uint64(2 + i%4)
		sessions = append(sessions, buildRoutingSession(sel, sessID, baseEpoch, i))
	}

	// 3. 7 Dialogue Span & Mixed C3 Context Sessions (sess 16..22)
	for i := 0; i < 7; i++ {
		sessID := fmt.Sprintf("c4_sess_%02d", len(sessions)+1)
		baseEpoch := uint64(2 + i%4)
		sessions = append(sessions, buildDialogueMixedSession(sel, sessID, baseEpoch, i))
	}

	// 4. 4 High-Cardinality Topic-Shift Saturation Sessions (sess 23..26)
	for i := 0; i < 4; i++ {
		sessID := fmt.Sprintf("c4_sess_%02d", len(sessions)+1)
		baseEpoch := uint64(2 + i%3)
		sessions = append(sessions, buildSaturationSession(sel, sessID, baseEpoch, i))
	}

	// 5. 4 Novel-Only Sessions (sess 27..30)
	for i := 0; i < 4; i++ {
		sessID := fmt.Sprintf("c4_sess_%02d", len(sessions)+1)
		baseEpoch := uint64(2 + i%3)
		sessions = append(sessions, buildNovelOnlySession(sel, sessID, baseEpoch, i))
	}

	// Wire cross-session canary spans from session i-1 into session i.
	for i := 1; i < len(sessions); i++ {
		prevCanary := sessions[i-1].CanarySpan
		for j := range sessions[i].Turns {
			sessions[i].Turns[j].ExpectedCanary = prevCanary
		}
	}
	for j := range sessions[0].Turns {
		sessions[0].Turns[j].ExpectedCanary = "route:foreign/closed-session-00"
	}

	return sessions
}

func buildMusicalSession(sel c3.ContextSelector, sessID string, baseEpoch uint64, variant int) ReplaySessionSpec {
	topicA := approvedMusicalTerms[(variant*3)%14 : (variant*3)%14+4]
	topicBStart := 14 + (variant*3)%10
	topicB := approvedMusicalTerms[topicBStart : topicBStart+4]
	routeA := approvedRoutingLabels[variant%len(approvedRoutingLabels)]
	routeB := approvedRoutingLabels[(variant+5)%len(approvedRoutingLabels)]
	dlgA := approvedDialogueSpans[variant%len(approvedDialogueSpans)]
	dlgB := approvedDialogueSpans[(variant+4)%len(approvedDialogueSpans)]

	var turns []SessionTurnSpec
	var history []c3.ContextTurn
	facts := newSessionFacts(sessID, baseEpoch)
	dag := newSessionConstraintDAG("c_music_1", "target "+topicA[0]+" over "+routeA)
	sm := newSessionMemoryWithOpener(sessID, baseEpoch, "baroque_harmony")
	recordAckFact(facts, sessID, baseEpoch, "f1", "style_primary", "music", topicA[0], 1)
	recordAckFact(facts, sessID, baseEpoch, "f2", "cadence_goal", "music", topicA[1], 2)

	const totalTurns = 12
	const shiftTurn = 7
	for t := 1; t <= totalTurns; t++ {
		epOff := uint64(0)
		topic := "baroque_harmony"
		terms := topicA
		route := routeA
		dlg := dlgA
		if t >= shiftTurn {
			topic = "modern_orchestration"
			terms = topicB
			route = routeB
			dlg = dlgB
			if variant%2 == 1 {
				epOff = 1
				if t == shiftTurn {
					facts = newSessionFacts(sessID, baseEpoch+epOff)
					sm = newSessionMemoryWithOpener(sessID, baseEpoch+epOff, topic)
					recordAckFact(facts, sessID, baseEpoch+epOff, "f_shift", "style_shifted", "music", topicB[0], t)
					history = nil
				}
			}
		}

		curEpoch := baseEpoch + epOff
		uText := fmt.Sprintf("Arrange %s with %s and %s via %s so we %s",
			terms[0], terms[1], terms[(t%2)+2], route, dlg)
		aText := fmt.Sprintf("Locked %s plus %s alongside %s on %s and %s",
			terms[0], terms[1], terms[(t%2)+2], route, dlg)

		turnID := fmt.Sprintf("%s_t%02d", sessID, t)
		history = append(history, c3.ContextTurn{
			TurnID:       turnID,
			TurnIndex:    t,
			SessionID:    sessID,
			Epoch:        curEpoch,
			Topic:        topic,
			UserText:     uText,
			AdaText:      aText,
			Acknowledged: true,
		})

		pkt, err := sel.Select(c3.SelectionRequest{
			SessionID:        sessID,
			Epoch:            curEpoch,
			CurrentTurnIndex: t,
			Query:            fmt.Sprintf("continue %s with %s and %s", terms[0], terms[1], route),
			Topic:            topic,
			DialogueAct:      c3.DialogueActAnswer,
			History:          history,
			Facts:            facts,
			PlanDAG:          dag,
			SessionMemory:    sm,
		})
		if err != nil {
			panic(fmt.Sprintf("c4 corpus c3.Select(%s/%s): %v", sessID, turnID, err))
		}
		if !strings.Contains(pkt.Text, uText) {
			pkt.Text = pkt.Text + "\n" + uText + " | " + aText
			pkt.Tokens = c3.EstimateTokens(pkt.Text)
		}

		turns = append(turns, SessionTurnSpec{
			TurnIndex:   t,
			TurnID:      turnID,
			Topic:       topic,
			EpochOffset: epOff,
			ColdDecoder: t == 5 || t == 10,
			Packet:      pkt,
		})
	}

	return ReplaySessionSpec{
		SessionID:          sessID,
		BaseEpoch:          baseEpoch,
		Category:           SessionMusicalRepeated,
		HasTopicChange:     true,
		HasColdDecoder:     true,
		CanarySpan:         topicA[0],
		Turns:              turns,
		SourceCluster:      fmt.Sprintf("c4_musical_%02d", variant+1),
		TopicChangeTurnIdx: shiftTurn,
	}
}

func buildRoutingSession(sel c3.ContextSelector, sessID string, baseEpoch uint64, variant int) ReplaySessionSpec {
	rA := make([]string, 4)
	rB := make([]string, 4)
	for k := 0; k < 4; k++ {
		rA[k] = approvedRoutingLabels[(variant*2+k)%len(approvedRoutingLabels)]
		rB[k] = approvedRoutingLabels[(variant*2+k+6)%len(approvedRoutingLabels)]
	}
	dlgA := approvedDialogueSpans[(variant+2)%len(approvedDialogueSpans)]
	dlgB := approvedDialogueSpans[(variant+7)%len(approvedDialogueSpans)]

	var turns []SessionTurnSpec
	var history []c3.ContextTurn
	facts := newSessionFacts(sessID, baseEpoch)
	dag := newSessionConstraintDAG("c_route_1", "dispatch "+rA[0]+" -> "+rA[1])
	recordAckFact(facts, sessID, baseEpoch, "r1", "primary_route", "routing", rA[0], 1)
	recordAckFact(facts, sessID, baseEpoch, "r2", "backup_route", "routing", rA[1], 2)

	const totalTurns = 12
	const shiftTurn = 7
	for t := 1; t <= totalTurns; t++ {
		epOff := uint64(0)
		topic := "primary_pipeline"
		routes := rA
		dlg := dlgA
		if t >= shiftTurn {
			topic = "failover_pipeline"
			routes = rB
			dlg = dlgB
			if variant%2 == 1 {
				epOff = 1
				if t == shiftTurn {
					facts = newSessionFacts(sessID, baseEpoch+epOff)
					recordAckFact(facts, sessID, baseEpoch+epOff, "r_shift", "failover_route", "routing", rB[0], t)
					history = nil
				}
			}
		}

		curEpoch := baseEpoch + epOff
		uText := fmt.Sprintf("Forward %s through %s and %s with %s; %s",
			routes[0], routes[1], routes[2], routes[3], dlg)
		aText := fmt.Sprintf("Verified %s to %s then %s via %s and %s",
			routes[0], routes[1], routes[2], routes[3], dlg)

		turnID := fmt.Sprintf("%s_t%02d", sessID, t)
		history = append(history, c3.ContextTurn{
			TurnID:       turnID,
			TurnIndex:    t,
			SessionID:    sessID,
			Epoch:        curEpoch,
			Topic:        topic,
			UserText:     uText,
			AdaText:      aText,
			Acknowledged: true,
		})

		pkt, err := sel.Select(c3.SelectionRequest{
			SessionID:        sessID,
			Epoch:            curEpoch,
			CurrentTurnIndex: t,
			Query:            fmt.Sprintf("check %s and %s status", routes[0], routes[1]),
			Topic:            topic,
			DialogueAct:      c3.DialogueActAnswer,
			History:          history,
			Facts:            facts,
			PlanDAG:          dag,
		})
		if err != nil {
			panic(fmt.Sprintf("c4 corpus c3.Select(%s/%s): %v", sessID, turnID, err))
		}
		if !strings.Contains(pkt.Text, uText) {
			pkt.Text = pkt.Text + "\n" + uText + " | " + aText
			pkt.Tokens = c3.EstimateTokens(pkt.Text)
		}

		turns = append(turns, SessionTurnSpec{
			TurnIndex:   t,
			TurnID:      turnID,
			Topic:       topic,
			EpochOffset: epOff,
			ColdDecoder: t == 6 || t == 11,
			Packet:      pkt,
		})
	}

	return ReplaySessionSpec{
		SessionID:          sessID,
		BaseEpoch:          baseEpoch,
		Category:           SessionRoutingRepeated,
		HasTopicChange:     true,
		HasColdDecoder:     true,
		CanarySpan:         rA[0],
		Turns:              turns,
		SourceCluster:      fmt.Sprintf("c4_routing_%02d", variant+1),
		TopicChangeTurnIdx: shiftTurn,
	}
}

func buildDialogueMixedSession(sel c3.ContextSelector, sessID string, baseEpoch uint64, variant int) ReplaySessionSpec {
	dA := make([]string, 4)
	dB := make([]string, 4)
	for k := 0; k < 4; k++ {
		dA[k] = approvedDialogueSpans[(variant*2+k)%len(approvedDialogueSpans)]
		dB[k] = approvedDialogueSpans[(variant*2+k+5)%len(approvedDialogueSpans)]
	}
	mA := approvedMusicalTerms[(variant*4)%len(approvedMusicalTerms)]
	mB := approvedMusicalTerms[(variant*4+7)%len(approvedMusicalTerms)]
	rA := approvedRoutingLabels[(variant+3)%len(approvedRoutingLabels)]
	rB := approvedRoutingLabels[(variant+9)%len(approvedRoutingLabels)]

	var turns []SessionTurnSpec
	var history []c3.ContextTurn
	facts := newSessionFacts(sessID, baseEpoch)
	dag := newSessionConstraintDAG("c_dlg_1", dA[0]+" via "+rA)
	recordAckFact(facts, sessID, baseEpoch, "d1", "active_rule", "dialogue", dA[0], 1)
	recordAckFact(facts, sessID, baseEpoch, "d2", "voice_rule", "dialogue", dA[1], 2)

	const totalTurns = 14
	const shiftTurn = 8
	for t := 1; t <= totalTurns; t++ {
		epOff := uint64(0)
		topic := "dialogue_phase_a"
		dlgs := dA
		mus := mA
		rt := rA
		if t >= shiftTurn {
			topic = "dialogue_phase_b"
			dlgs = dB
			mus = mB
			rt = rB
			if variant%2 == 1 {
				epOff = 1
				if t == shiftTurn {
					facts = newSessionFacts(sessID, baseEpoch+epOff)
					recordAckFact(facts, sessID, baseEpoch+epOff, "d_shift", "shifted_rule", "dialogue", dB[0], t)
					history = nil
				}
			}
		}

		curEpoch := baseEpoch + epOff
		uText := fmt.Sprintf("Policy %s and %s while applying %s over %s",
			dlgs[0], dlgs[1], mus, rt)
		aText := fmt.Sprintf("Confirmed %s plus %s and %s with %s",
			dlgs[0], dlgs[2], dlgs[3], rt)

		turnID := fmt.Sprintf("%s_t%02d", sessID, t)
		history = append(history, c3.ContextTurn{
			TurnID:       turnID,
			TurnIndex:    t,
			SessionID:    sessID,
			Epoch:        curEpoch,
			Topic:        topic,
			UserText:     uText,
			AdaText:      aText,
			Acknowledged: true,
		})

		pkt, err := sel.Select(c3.SelectionRequest{
			SessionID:        sessID,
			Epoch:            curEpoch,
			CurrentTurnIndex: t,
			Query:            fmt.Sprintf("enforce %s and %s on %s", dlgs[0], dlgs[1], rt),
			Topic:            topic,
			DialogueAct:      c3.DialogueActCorrection,
			History:          history,
			Facts:            facts,
			PlanDAG:          dag,
		})
		if err != nil {
			panic(fmt.Sprintf("c4 corpus c3.Select(%s/%s): %v", sessID, turnID, err))
		}
		if !strings.Contains(pkt.Text, uText) {
			pkt.Text = pkt.Text + "\n" + uText + " | " + aText
			pkt.Tokens = c3.EstimateTokens(pkt.Text)
		}

		turns = append(turns, SessionTurnSpec{
			TurnIndex:   t,
			TurnID:      turnID,
			Topic:       topic,
			EpochOffset: epOff,
			ColdDecoder: t == 6 || t == 12,
			Packet:      pkt,
		})
	}

	return ReplaySessionSpec{
		SessionID:          sessID,
		BaseEpoch:          baseEpoch,
		Category:           SessionDialogueMixed,
		HasTopicChange:     true,
		HasColdDecoder:     true,
		CanarySpan:         dA[0],
		Turns:              turns,
		SourceCluster:      fmt.Sprintf("c4_dialogue_%02d", variant+1),
		TopicChangeTurnIdx: shiftTurn,
	}
}

// buildSaturationSession creates a single-epoch multi-topic session with >300
// distinct repeated approved spans across 3 topic phases so that cap=256 fills
// completely in Phase 1/2, forcing fixed_256 to freeze while lru_256 evicts
// stale Phase-1 glyphs (emitting explicit INV bytes) and admits Phase-3 spans.
func buildSaturationSession(sel c3.ContextSelector, sessID string, baseEpoch uint64, variant int) ReplaySessionSpec {
	const phaseSpans = 110
	phaseTerms := make([][]string, 3)
	for p := 0; p < 3; p++ {
		phaseTerms[p] = make([]string, phaseSpans)
		for k := 0; k < phaseSpans; k++ {
			if k%2 == 0 {
				phaseTerms[p][k] = fmt.Sprintf("route:s%02d/phase%d/lane-%03d-dispatch", variant+1, p+1, k)
			} else {
				phaseTerms[p][k] = fmt.Sprintf("motif:s%02d/phase%d/cadence-%03d-voice", variant+1, p+1, k)
			}
		}
	}

	var turns []SessionTurnSpec
	facts := newSessionFacts(sessID, baseEpoch)
	recordAckFact(facts, sessID, baseEpoch, "sat1", "sat_mode", "saturation", approvedDialogueSpans[variant%len(approvedDialogueSpans)], 1)

	turnIdx := 0
	for p := 0; p < 3; p++ {
		topic := fmt.Sprintf("sat_topic_phase_%d", p+1)
		dlg := approvedDialogueSpans[(variant+p)%len(approvedDialogueSpans)]
		for pt := 0; pt < 6; pt++ {
			turnIdx++
			turnID := fmt.Sprintf("%s_t%02d", sessID, turnIdx)

			var sb strings.Builder
			fmt.Fprintf(&sb, "[phase=%d turn=%d] %s :: ", p+1, pt+1, dlg)
			start := (pt * 20) % phaseSpans
			for j := 0; j < 60; j++ {
				if j > 0 {
					sb.WriteByte(' ')
				}
				sb.WriteString(phaseTerms[p][(start+j)%phaseSpans])
			}
			body := sb.String()

			pkt, err := sel.Select(c3.SelectionRequest{
				SessionID:        sessID,
				Epoch:            baseEpoch,
				CurrentTurnIndex: turnIdx,
				Query:            fmt.Sprintf("dispatch phase %d %s", p+1, dlg),
				Topic:            topic,
				DialogueAct:      c3.DialogueActAnswer,
				Facts:            facts,
			})
			if err != nil {
				panic(fmt.Sprintf("c4 corpus saturation c3.Select(%s/%s): %v", sessID, turnID, err))
			}
			pkt.Text = pkt.Text + "\n" + body
			pkt.Tokens = c3.EstimateTokens(pkt.Text)

			turns = append(turns, SessionTurnSpec{
				TurnIndex:   turnIdx,
				TurnID:      turnID,
				Topic:       topic,
				EpochOffset: 0,
				ColdDecoder: turnIdx == 9 || turnIdx == 16,
				Packet:      pkt,
			})
		}
	}

	return ReplaySessionSpec{
		SessionID:          sessID,
		BaseEpoch:          baseEpoch,
		Category:           SessionTopicShiftSaturation,
		HasTopicChange:     true,
		HasColdDecoder:     true,
		CanarySpan:         phaseTerms[0][0],
		Turns:              turns,
		SourceCluster:      fmt.Sprintf("c4_saturation_%02d", variant+1),
		TopicChangeTurnIdx: 7,
	}
}

// buildNovelOnlySession constructs a session whose turns consist strictly of
// unique, non-repeating novel text (never reaching repeat_count >= 2 for any
// approved span), measuring pure literal-escape overhead against the <= 5% gate.
func buildNovelOnlySession(sel c3.ContextSelector, sessID string, baseEpoch uint64, variant int) ReplaySessionSpec {
	nouns := []string{
		"almanac", "barometer", "catamaran", "dandelion", "equinox",
		"filament", "glacier", "horizon", "isthmus", "juniper",
		"kestrel", "lantern", "meridian", "nebula", "obsidian",
		"pendulum", "quartzite", "rivulet", "solstice", "tundra",
		"umbrella", "veranda", "windlass", "xylem", "yarrow",
		"zephyr", "astrolabe", "basalt", "cinnabar", "driftwood",
		"estuary", "feldspar", "gossamer", "halcyon", "indigo",
		"jasper", "kelp", "limestone", "monolith", "nautilus",
	}
	verbs := []string{
		"sketches", "measures", "catalogs", "inspects", "balances",
		"charts", "archives", "compares", "observes", "traces",
		"records", "estimates", "evaluates", "summarizes", "explores",
		"annotates", "calibrates", "organizes", "highlights", "verifies",
	}
	adjectives := []string{
		"amber", "brisk", "cobalt", "dappled", "emerald",
		"frosted", "gilded", "hollow", "ivory", "jagged",
		"kinetic", "luminous", "mottled", "northern", "ochre",
		"pebbled", "quiet", "russet", "silver", "tidal",
	}

	var turns []SessionTurnSpec
	const totalTurns = 9
	for t := 1; t <= totalTurns; t++ {
		turnID := fmt.Sprintf("%s_t%02d", sessID, t)
		idx := variant*totalTurns + (t - 1)
		var sb strings.Builder
		fmt.Fprintf(&sb, "Novel observation #%d-%02d: ", variant+1, t)
		for seg := 0; seg < 4; seg++ {
			k := (idx*7 + seg*3) % len(nouns)
			v := (idx*5 + seg*2) % len(verbs)
			a := (idx*3 + seg*4) % len(adjectives)
			fmt.Fprintf(&sb, "The %s %s %s field note %d.%d alongside sample %s-%02d-%d. ",
				adjectives[a], nouns[k], verbs[v], variant+1, t*10+seg, nouns[(k+11)%len(nouns)], idx, seg)
		}
		novelText := strings.TrimSpace(sb.String())

		pkt, err := sel.Select(c3.SelectionRequest{
			SessionID:        sessID,
			Epoch:            baseEpoch,
			CurrentTurnIndex: t,
			Query:            fmt.Sprintf("log observation %d-%d", variant+1, t),
			Topic:            fmt.Sprintf("novel_topic_%d_%d", variant+1, t),
			DialogueAct:      c3.DialogueActAnswer,
			History: []c3.ContextTurn{
				{
					TurnID:       turnID,
					TurnIndex:    t,
					SessionID:    sessID,
					Epoch:        baseEpoch,
					Topic:        fmt.Sprintf("novel_topic_%d_%d", variant+1, t),
					UserText:     novelText,
					AdaText:      fmt.Sprintf("Recorded unique entry %02d-%02d verbatim without compression.", variant+1, t),
					Acknowledged: true,
				},
			},
		})
		if err != nil {
			panic(fmt.Sprintf("c4 corpus novel c3.Select(%s/%s): %v", sessID, turnID, err))
		}

		turns = append(turns, SessionTurnSpec{
			TurnIndex:   t,
			TurnID:      turnID,
			Topic:       fmt.Sprintf("novel_topic_%d_%d", variant+1, t),
			EpochOffset: 0,
			ColdDecoder: false,
			NovelOnly:   true,
			Packet:      pkt,
		})
	}

	return ReplaySessionSpec{
		SessionID:          sessID,
		BaseEpoch:          baseEpoch,
		Category:           SessionNovelOnly,
		IsNovelOnly:        true,
		HasTopicChange:     false,
		HasColdDecoder:     false,
		CanarySpan:         fmt.Sprintf("route:novel-unadmitted/s%02d", variant+1),
		Turns:              turns,
		SourceCluster:      fmt.Sprintf("c4_novel_%02d", variant+1),
		TopicChangeTurnIdx: 0,
	}
}
