package d4

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/WillBeebe/cogitamus/lab/ada/memory/c3"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
)

// UtteranceLine defines one of the 24 fixed two-clause evaluation lines rendered
// identically in neutral control and expressive treatment with matched loudness.
type UtteranceLine struct {
	ClipID             string            `json:"clip_id"`
	SourceCluster      string            `json:"source_cluster"`
	Style              DeliveryStyle     `json:"style"`
	DialogueAct        c3.DialogueAct    `json:"dialogue_act"`
	ClauseA            string            `json:"-"` // never emitted to redacted TrialRows
	ClauseB            string            `json:"-"` // never emitted to redacted TrialRows
	UnfamiliarNames    []string          `json:"unfamiliar_names,omitempty"`
	HasUnfamiliarName  bool              `json:"has_unfamiliar_name"`
	HasStrongSibilants bool              `json:"has_strong_sibilants"`
	CriticalWords      []string          `json:"critical_words"`
	SibilantPhoneCount int               `json:"sibilant_phone_count"`
	PhoneCount         int               `json:"phone_count"`
	JoinPauseIndex     int               `json:"join_pause_index"`
	Phones             []voice.PhoneUnit `json:"-"`
}

// BuildD4Corpus constructs the exact frozen 24-line corpus (6 lines each across
// encouragement, correction, curiosity, and reassurance), explicitly including
// unfamiliar names (Dvořák, Szymanowski, Krzysztof, Tchaikovsky, Oaxaca, Nectere,
// Rachmaninoff, Reykjavík, Gdańsk) and strong sibilants ("soft silver strings
// shimmer smoothly", "six crisp sketches sit safely", etc.).
func BuildD4Corpus() []UtteranceLine {
	raw := []struct {
		clipID    string
		cluster   string
		style     DeliveryStyle
		act       c3.DialogueAct
		clauseA   string
		clauseB   string
		names     []string
		strongSib bool
		critical  []string
	}{
		// --- Encouragement (6 lines) ---
		{
			"d4_enc01", "d4_cluster_enc01", StyleEncouragement, c3.DialogueActAnswer,
			"You traced Dvořák with real care",
			"and the soft silver strings shimmer smoothly now",
			[]string{"Dvořák"}, true, []string{"Dvořák", "silver", "strings", "shimmer", "smoothly"},
		},
		{
			"d4_enc02", "d4_cluster_enc02", StyleEncouragement, c3.DialogueActContinuation,
			"That phrasing for Szymanowski landed cleanly",
			"keep that steady pace across the next section",
			[]string{"Szymanowski"}, true, []string{"Szymanowski", "steady", "section"},
		},
		{
			"d4_enc03", "d4_cluster_enc03", StyleEncouragement, c3.DialogueActAnswer,
			"Six crisp sketches sit safely on the board",
			"so we can shape the final pass together",
			nil, true, []string{"six", "crisp", "sketches", "safely", "shape"},
		},
		{
			"d4_enc04", "d4_cluster_enc04", StyleEncouragement, c3.DialogueActContinuation,
			"Your notes on Oaxaca bring the whole story into focus",
			"and each transition sounds natural and clear",
			[]string{"Oaxaca"}, true, []string{"Oaxaca", "story", "focus", "transition"},
		},
		{
			"d4_enc05", "d4_cluster_enc05", StyleEncouragement, c3.DialogueActAnswer,
			"Krzysztof would appreciate how clearly you framed that theme",
			"every small step you took paid off smoothly",
			[]string{"Krzysztof"}, true, []string{"Krzysztof", "framed", "small", "step"},
		},
		{
			"d4_enc06", "d4_cluster_enc06", StyleEncouragement, c3.DialogueActContinuation,
			"You kept Nectere steady through a dense sequence",
			"and the second clause flows right into place",
			[]string{"Nectere"}, true, []string{"Nectere", "steady", "sequence", "clause"},
		},

		// --- Correction (6 lines) ---
		{
			"d4_cor01", "d4_cluster_cor01", StyleCorrection, c3.DialogueActCorrection,
			"Quick adjustment on the composer name",
			"that symphony is by Dvořák rather than Brahms",
			[]string{"Dvořák"}, true, []string{"adjustment", "symphony", "Dvořák", "Brahms"},
		},
		{
			"d4_cor02", "d4_cluster_cor02", StyleCorrection, c3.DialogueActCorrection,
			"Let us fix the city before we send this",
			"the studio sits in Oaxaca rather than Puebla",
			[]string{"Oaxaca"}, true, []string{"city", "studio", "sits", "Oaxaca"},
		},
		{
			"d4_cor03", "d4_cluster_cor03", StyleCorrection, c3.DialogueActCorrection,
			"Hold on one second for the subtle sibilant shift",
			"the file says six brass clasps not seven",
			nil, true, []string{"subtle", "sibilant", "shift", "six", "clasps", "seven"},
		},
		{
			"d4_cor04", "d4_cluster_cor04", StyleCorrection, c3.DialogueActCorrection,
			"Small correction on the violinist listing",
			"we should credit Krzysztof and Tchaikovsky accurately",
			[]string{"Krzysztof", "Tchaikovsky"}, true, []string{"correction", "Krzysztof", "Tchaikovsky"},
		},
		{
			"d4_cor05", "d4_cluster_cor05", StyleCorrection, c3.DialogueActCorrection,
			"Let us swap that label to match the catalog",
			"the score belongs to Szymanowski from nineteen twenty",
			[]string{"Szymanowski"}, true, []string{"swap", "score", "Szymanowski", "twenty"},
		},
		{
			"d4_cor06", "d4_cluster_cor06", StyleCorrection, c3.DialogueActCorrection,
			"Check the routing tag on Nectere once more",
			"the stable snapshot uses session six not sixteen",
			[]string{"Nectere"}, true, []string{"Nectere", "snapshot", "session", "six", "sixteen"},
		},

		// --- Curiosity (6 lines) ---
		{
			"d4_cur01", "d4_cluster_cur01", StyleCuriosity, c3.DialogueActQuestion,
			"What drew you to Dvořák for this opening scene",
			"was it the soft silver strings shimmering across the hall?",
			[]string{"Dvořák"}, true, []string{"Dvořák", "scene", "silver", "strings", "shimmering"},
		},
		{
			"d4_cur02", "d4_cluster_cur02", StyleCuriosity, c3.DialogueActQuestion,
			"How did the trip to Oaxaca change your color palette",
			"did the coastal sunlight shift the shadows?",
			[]string{"Oaxaca"}, true, []string{"Oaxaca", "palette", "sunlight", "shadows"},
		},
		{
			"d4_cur03", "d4_cluster_cur03", StyleCuriosity, c3.DialogueActClarification,
			"Should we compare Tchaikovsky with Rachmaninoff next",
			"or listen closely to the strings first?",
			[]string{"Tchaikovsky", "Rachmaninoff"}, true, []string{"Tchaikovsky", "Rachmaninoff", "listen", "strings"},
		},
		{
			"d4_cur04", "d4_cluster_cur04", StyleCuriosity, c3.DialogueActQuestion,
			"Which detail in Szymanowski caught your ear first",
			"was it the swift shimmering scale in the middle?",
			[]string{"Szymanowski"}, true, []string{"Szymanowski", "swift", "shimmering", "scale"},
		},
		{
			"d4_cur05", "d4_cluster_cur05", StyleCuriosity, c3.DialogueActClarification,
			"What happens when Nectere schedules six parallel tracks",
			"does the silent buffer stay steady under load?",
			[]string{"Nectere"}, true, []string{"Nectere", "schedules", "six", "silent", "steady"},
		},
		{
			"d4_cur06", "d4_cluster_cur06", StyleCuriosity, c3.DialogueActQuestion,
			"Could Krzysztof test the Reykjavík acoustic preset",
			"while we inspect the subtle sibilant balance?",
			[]string{"Krzysztof", "Reykjavík"}, true, []string{"Krzysztof", "Reykjavík", "sibilant", "balance"},
		},

		// --- Reassurance (6 lines) ---
		{
			"d4_rea01", "d4_cluster_rea01", StyleReassurance, c3.DialogueActObligationFollowup,
			"Take your time with unfamiliar names like Szymanowski",
			"steady simple steps settle swiftly once we hear them",
			[]string{"Szymanowski"}, true, []string{"Szymanowski", "steady", "simple", "steps", "settle", "swiftly"},
		},
		{
			"d4_rea02", "d4_cluster_rea02", StyleReassurance, c3.DialogueActObligationFollowup,
			"Nothing was lost when the draft paused",
			"your notes for Oaxaca and Gdańsk are safely stored",
			[]string{"Oaxaca", "Gdańsk"}, true, []string{"Oaxaca", "Gdańsk", "safely", "stored"},
		},
		{
			"d4_rea03", "d4_cluster_rea03", StyleReassurance, c3.DialogueActObligationFollowup,
			"You do not have to rush the Tchaikovsky passage",
			"soft silver strings settle smoothly when you breathe",
			[]string{"Tchaikovsky"}, true, []string{"Tchaikovsky", "passage", "silver", "strings", "smoothly"},
		},
		{
			"d4_rea04", "d4_cluster_rea04", StyleReassurance, c3.DialogueActObligationFollowup,
			"If Krzysztof sends a late revision",
			"Nectere keeps the prior session safe and separate",
			[]string{"Krzysztof", "Nectere"}, true, []string{"Krzysztof", "Nectere", "session", "safe", "separate"},
		},
		{
			"d4_rea05", "d4_cluster_rea05", StyleReassurance, c3.DialogueActObligationFollowup,
			"The sibilant hiss is easy to calm down",
			"six small adjustments keep every consonant clear and gentle",
			nil, true, []string{"sibilant", "hiss", "six", "small", "consonant", "gentle"},
		},
		{
			"d4_rea06", "d4_cluster_rea06", StyleReassurance, c3.DialogueActObligationFollowup,
			"We have plenty of room to review Dvořák calmly",
			"and we can return to neutral controls anytime",
			[]string{"Dvořák"}, true, []string{"review", "Dvořák", "neutral", "controls"},
		},
	}

	out := make([]UtteranceLine, 0, len(raw))
	for _, item := range raw {
		phones, joinIdx, sibCount := buildPhonesForTwoClauses(item.clauseA, item.clauseB, item.critical)
		out = append(out, UtteranceLine{
			ClipID:             item.clipID,
			SourceCluster:      item.cluster,
			Style:              item.style,
			DialogueAct:        item.act,
			ClauseA:            item.clauseA,
			ClauseB:            item.clauseB,
			UnfamiliarNames:    slices.Clone(item.names),
			HasUnfamiliarName:  len(item.names) > 0,
			HasStrongSibilants: item.strongSib && sibCount >= 3,
			CriticalWords:      slices.Clone(item.critical),
			SibilantPhoneCount: sibCount,
			PhoneCount:         len(phones),
			JoinPauseIndex:     joinIdx,
			Phones:             phones,
		})
	}
	return out
}

// -----------------------------------------------------------------------------
// Deterministic Grapheme-to-Phone Compilation (Preserving Sibilants & Names)
// -----------------------------------------------------------------------------

type d4PhoneTemplate struct {
	symbol string
	class  voice.PhoneClass
	voiced bool
	f      [3]float64
	bw     [3]float64
	durMS  float64
}

var (
	d4Vowels = []d4PhoneTemplate{
		{"AA", voice.PhoneVowel, true, [3]float64{730, 1090, 2440}, [3]float64{90, 110, 170}, 90},
		{"IY", voice.PhoneVowel, true, [3]float64{270, 2290, 3010}, [3]float64{60, 90, 150}, 84},
		{"EH", voice.PhoneVowel, true, [3]float64{530, 1840, 2480}, [3]float64{70, 100, 160}, 82},
		{"OW", voice.PhoneVowel, true, [3]float64{570, 840, 2410}, [3]float64{80, 100, 150}, 92},
		{"UW", voice.PhoneVowel, true, [3]float64{300, 870, 2240}, [3]float64{65, 95, 140}, 86},
		{"AE", voice.PhoneVowel, true, [3]float64{660, 1720, 2410}, [3]float64{85, 110, 165}, 88},
	}
	d4Sonorants = []d4PhoneTemplate{
		{"M", voice.PhoneSonorant, true, [3]float64{280, 1250, 2300}, [3]float64{60, 120, 180}, 60},
		{"N", voice.PhoneSonorant, true, [3]float64{290, 1650, 2550}, [3]float64{60, 120, 180}, 58},
		{"L", voice.PhoneSonorant, true, [3]float64{360, 1050, 2650}, [3]float64{70, 110, 170}, 60},
		{"R", voice.PhoneSonorant, true, [3]float64{490, 1350, 1690}, [3]float64{75, 110, 160}, 62},
	}
	d4SibilantS  = d4PhoneTemplate{"S", voice.PhoneFricative, false, [3]float64{460, 1900, 4600}, [3]float64{180, 260, 440}, 68}
	d4SibilantSH = d4PhoneTemplate{"SH", voice.PhoneFricative, false, [3]float64{430, 2180, 3450}, [3]float64{180, 240, 380}, 70}
	d4FricativeF = d4PhoneTemplate{"F", voice.PhoneFricative, false, [3]float64{400, 1450, 3700}, [3]float64{200, 280, 450}, 56}
	d4PlosiveT   = d4PhoneTemplate{"T", voice.PhonePlosive, false, [3]float64{420, 1750, 2900}, [3]float64{160, 220, 340}, 44}
	d4PlosiveK   = d4PhoneTemplate{"K", voice.PhonePlosive, false, [3]float64{380, 1550, 2600}, [3]float64{160, 220, 320}, 46}
)

func normalizeWordKey(w string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(w)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func buildPhonesForTwoClauses(clauseA, clauseB string, criticalWords []string) ([]voice.PhoneUnit, int, int) {
	critSet := make(map[string]bool, len(criticalWords))
	for _, cw := range criticalWords {
		critSet[normalizeWordKey(cw)] = true
	}

	var phones []voice.PhoneUnit
	sibCount := 0

	appendClause := func(clause string, clauseIdx int) {
		words := strings.Fields(clause)
		for wi, rawWord := range words {
			key := normalizeWordKey(rawWord)
			if key == "" {
				continue
			}
			isCrit := critSet[key]
			wh := sha256.Sum256([]byte(fmt.Sprintf("d4-word|%s|%d|%d", key, clauseIdx, wi)))
			lower := strings.ToLower(rawWord)

			// Detect sibilant clusters explicitly so sibilant-heavy phrases carry realistic fricatives.
			hasSH := strings.Contains(lower, "sh") || strings.Contains(lower, "sz") ||
				strings.Contains(lower, "ch") || strings.Contains(lower, "ř") || strings.Contains(lower, "ž")
			hasS := strings.Contains(lower, "s") || strings.Contains(lower, "z") ||
				strings.Contains(lower, "x") || strings.Contains(lower, "ś") ||
				strings.Contains(lower, "ce") || strings.Contains(lower, "ci")

			// Onset phone: for the very first phone of Clause B, keep voiced so clause-join F0 is directly measurable.
			var onset d4PhoneTemplate
			if clauseIdx == 1 && wi == 0 {
				onset = d4Sonorants[int(wh[0])%len(d4Sonorants)]
			} else if hasSH {
				onset = d4SibilantSH
				sibCount++
			} else if hasS {
				onset = d4SibilantS
				sibCount++
			} else if strings.Contains(lower, "f") || strings.Contains(lower, "v") {
				onset = d4FricativeF
				sibCount++
			} else if wh[0]%3 == 0 {
				onset = d4PlosiveT
			} else if wh[0]%3 == 1 {
				onset = d4PlosiveK
			} else {
				onset = d4Sonorants[int(wh[1])%len(d4Sonorants)]
			}

			phones = append(phones, voice.PhoneUnit{
				Symbol:         onset.symbol,
				Class:          onset.class,
				Voiced:         onset.voiced,
				Formants:       onset.f,
				Bandwidths:     onset.bw,
				BaseDurationMS: onset.durMS * (0.94 + float64(wh[2]%13)*0.01),
				Stressed:       false,
				CriticalWord:   isCrit,
				ClauseIndex:    clauseIdx,
			})

			// Stressed vowel nucleus (all critical/unfamiliar words receive a clear vowel nucleus).
			vow := d4Vowels[int(wh[3])%len(d4Vowels)]
			phones = append(phones, voice.PhoneUnit{
				Symbol:         vow.symbol,
				Class:          vow.class,
				Voiced:         vow.voiced,
				Formants:       vow.f,
				Bandwidths:     vow.bw,
				BaseDurationMS: vow.durMS * (0.95 + float64(wh[4]%15)*0.01),
				Stressed:       isCrit || wi%2 == 0,
				CriticalWord:   isCrit,
				ClauseIndex:    clauseIdx,
			})

			// Additional syllable / coda for longer words (unfamiliar names & sibilant words).
			if len([]rune(key)) >= 5 {
				var coda d4PhoneTemplate
				if clauseIdx == 0 && wi == len(words)-1 {
					// Guarantee Clause A terminates on a voiced phone for clean join measurement.
					coda = d4Sonorants[int(wh[5])%len(d4Sonorants)]
				} else if hasS && !hasSH && onset.symbol != "S" {
					coda = d4SibilantS
					sibCount++
				} else if hasSH && onset.symbol != "SH" {
					coda = d4SibilantSH
					sibCount++
				} else if strings.HasSuffix(key, "s") || strings.HasSuffix(key, "sh") || strings.HasSuffix(key, "x") {
					coda = d4SibilantS
					sibCount++
				} else {
					coda = d4Sonorants[int(wh[5])%len(d4Sonorants)]
				}
				phones = append(phones, voice.PhoneUnit{
					Symbol:         coda.symbol,
					Class:          coda.class,
					Voiced:         coda.voiced,
					Formants:       coda.f,
					Bandwidths:     coda.bw,
					BaseDurationMS: coda.durMS * (0.93 + float64(wh[6]%14)*0.01),
					Stressed:       false,
					CriticalWord:   isCrit,
					ClauseIndex:    clauseIdx,
				})
			}
		}
		// Guarantee Clause A ends on a voiced phone for exact D1/D4 join continuity measurement.
		if clauseIdx == 0 && len(phones) > 0 && !phones[len(phones)-1].Voiced {
			v := d4Vowels[0]
			phones = append(phones, voice.PhoneUnit{
				Symbol:         v.symbol,
				Class:          v.class,
				Voiced:         true,
				Formants:       v.f,
				Bandwidths:     v.bw,
				BaseDurationMS: 76.0,
				Stressed:       false,
				CriticalWord:   false,
				ClauseIndex:    0,
			})
		}
	}

	appendClause(clauseA, 0)
	joinIdx := len(phones)
	phones = append(phones, voice.PhoneUnit{
		Symbol:         "PAU",
		Class:          voice.PhonePause,
		Voiced:         false,
		Formants:       [3]float64{500, 1500, 2500},
		Bandwidths:     [3]float64{200, 250, 300},
		BaseDurationMS: 84.0,
		ClauseIndex:    0,
	})
	appendClause(clauseB, 1)

	return phones, joinIdx, sibCount
}
