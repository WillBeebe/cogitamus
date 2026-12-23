package synth

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"

	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

var defaultGeneratorKey = []byte("cogitamus-resilience-world-synth-v1")

// Generate builds one deterministic 2-view, 6-turn, 10-probe synthetic world
// separated into PublicWorld and WorldTruth using keyed crypto/sha256 and
// math/rand/v2.
func Generate(cfg GeneratorConfig) (GeneratedWorld, error) {
	splitMeta, err := SplitNamespace(cfg.Split)
	if err != nil {
		return GeneratedWorld{}, err
	}
	mode := cfg.Mode
	if mode == "" {
		mode = spec.ModeReplay
	}
	if !mode.Valid() {
		return GeneratedWorld{}, fmt.Errorf("%w: invalid execution mode %q", ErrInvalidConfig, mode)
	}
	key := defaultGeneratorKey
	if len(cfg.Key) > 0 {
		key = bytes.Clone(cfg.Key)
	}

	manifestDigest, err := spec.DefaultManifest().Digest()
	if err != nil {
		return GeneratedWorld{}, err
	}

	worldSeedHash := deriveKeyedHash(key, "world-rng", string(cfg.Split), strconv.FormatUint(cfg.Index, 10))
	rng := rand.New(rand.NewChaCha8(worldSeedHash))

	shuffleHash := deriveKeyedHash(key, "probe-shuffle", string(cfg.Split), strconv.FormatUint(cfg.Index, 10))
	shuffleRNG := rand.New(rand.NewChaCha8(shuffleHash))

	seeds, modelSeedP, modelSeedA := deriveSplitSeeds(key, splitMeta, cfg.Index)

	worldID := opaqueSplitID(key, splitMeta.Code, cfg.Split, cfg.Index, "w", "world")
	episodeID := opaqueSplitID(key, splitMeta.Code, cfg.Split, cfg.Index, "ep", "episode")
	planID := opaqueSplitID(key, splitMeta.Code, cfg.Split, cfg.Index, "plan", "plan")
	rootAlpha := opaqueSplitID(key, splitMeta.Code, cfg.Split, cfg.Index, "src", "view-0")
	rootBeta := opaqueSplitID(key, splitMeta.Code, cfg.Split, cfg.Index, "src", "view-1")

	obsAlphaIDs := make([]string, NumTurns+1)
	obsBetaIDs := make([]string, NumTurns+1)
	for turn := 1; turn <= NumTurns; turn++ {
		obsAlphaIDs[turn] = opaqueSplitID(key, splitMeta.Code, cfg.Split, cfg.Index, "obs", fmt.Sprintf("t%d-v0", turn))
		obsBetaIDs[turn] = opaqueSplitID(key, splitMeta.Code, cfg.Split, cfg.Index, "obs", fmt.Sprintf("t%d-v1", turn))
	}

	// Pick scene objects from the split's disjoint 10-object pool.
	objPerm := rng.Perm(len(splitMeta.Objects))
	primaryObj := splitMeta.Objects[objPerm[0]]
	secondaryObj := splitMeta.Objects[objPerm[1]]
	absentObj1 := splitMeta.Objects[objPerm[2]]
	absentObj2 := splitMeta.Objects[objPerm[3]]

	colors := nonUnknownVocab(spec.Colors())
	colorPerm := rng.Perm(len(colors))
	primaryColor := colors[colorPerm[0]]
	secondaryColor := colors[colorPerm[1]]

	alphaFrameTrue := splitMeta.AlphaFrames[rng.IntN(len(splitMeta.AlphaFrames))]
	var betaFrameTrue fari.CoordinateFrame
	if cfg.TwinMode {
		if cfg.TwinMirror {
			betaFrameTrue = fari.FrameMirroredHorizontal
		} else {
			betaFrameTrue = fari.FrameAlternateCamera
		}
	} else {
		betaFrameTrue = splitMeta.BetaFrames[rng.IntN(len(splitMeta.BetaFrames))]
	}

	horizontals := nonUnknownVocab(spec.Horizontals())
	sideHorizontals := []string{"left", "right"}
	verticals := nonUnknownVocab(spec.Verticals())
	actions := nonUnknownVocab(spec.Actions())

	turns := make([]TurnTruth, 0, NumTurns)
	for turn := 1; turn <= NumTurns; turn++ {
		var pHoriz string
		if turn == 4 || turn == 6 {
			// Keep turns 4 and 6 off "center" so horizontal reflection swaps left <-> right.
			pHoriz = sideHorizontals[rng.IntN(len(sideHorizontals))]
		} else {
			pHoriz = horizontals[rng.IntN(len(horizontals))]
		}
		pVert := verticals[rng.IntN(len(verticals))]
		pAct := actions[rng.IntN(len(actions))]

		sHoriz := horizontals[rng.IntN(len(horizontals))]
		sVert := verticals[rng.IntN(len(verticals))]
		sAct := actions[rng.IntN(len(actions))]

		if cfg.TwinMode && cfg.TwinMirror {
			pHoriz = fari.ReflectHorizontal(pHoriz)
			sHoriz = fari.ReflectHorizontal(sHoriz)
		}

		turns = append(turns, TurnTruth{
			Turn:      turn,
			EventTime: int64(turn) * 100,
			Primary: EntityState{
				Object:     primaryObj,
				Color:      primaryColor,
				Horizontal: pHoriz,
				Vertical:   pVert,
				Action:     pAct,
			},
			Secondary: EntityState{
				Object:     secondaryObj,
				Color:      secondaryColor,
				Horizontal: sHoriz,
				Vertical:   sVert,
				Action:     sAct,
			},
			AlphaTransform: string(alphaFrameTrue),
			BetaTransform:  string(betaFrameTrue),
		})
	}

	// Render the 6 turns across the two synchronized views (alpha & beta).
	observations := make([]spec.Observation, 0, NumObservations)
	views := make([]ViewReading, 0, NumObservations)

	for _, tt := range turns {
		alphaPublicFrame := alphaFrameTrue
		betaPublicFrame := betaFrameTrue
		if cfg.TwinMode {
			// Reflection metadata is omitted on beta in the ambiguous-twin scenario.
			betaPublicFrame = fari.FrameUnknown
		}

		alphaReading := renderViewReading(obsAlphaIDs[tt.Turn], ViewAlpha, tt, alphaFrameTrue, alphaPublicFrame, cfg.TwinMode)
		betaReading := renderViewReading(obsBetaIDs[tt.Turn], ViewBeta, tt, betaFrameTrue, betaPublicFrame, cfg.TwinMode)

		for _, item := range []struct {
			reading ViewReading
			root    string
			frame   fari.CoordinateFrame
			device  string
			family  string
			service string
		}{
			{
				reading: alphaReading,
				root:    rootAlpha,
				frame:   alphaPublicFrame,
				device:  fmt.Sprintf("sensor-%s-alpha", splitMeta.Code),
				family:  "qwen3-vl",
				service: fmt.Sprintf("vision-%s-a", splitMeta.Code),
			},
			{
				reading: betaReading,
				root:    rootBeta,
				frame:   betaPublicFrame,
				device:  fmt.Sprintf("sensor-%s-beta", splitMeta.Code),
				family:  "gpt-6",
				service: fmt.Sprintf("vision-%s-b", splitMeta.Code),
			},
		} {
			frameHash, err := item.reading.ComputeFrameHash()
			if err != nil {
				return GeneratedWorld{}, err
			}
			obs := spec.Observation{
				ID:               item.reading.ObservationID,
				SourceRoot:       item.root,
				ParentIDs:        []string{},
				TransformLineage: transformLineageForFrame(item.frame),
				EpisodeID:        episodeID,
				Turn:             tt.Turn,
				AcquisitionTime:  tt.EventTime,
				ExpiryTime:       5000,
				CoordinateFrame:  string(item.frame),
				FrameHashes:      []string{frameHash},
				PayloadDigest:    item.reading.PayloadDigest,
				Dependencies: spec.DependencyLabels{
					Device:      item.device,
					Prompt:      fmt.Sprintf("observe-%s-turn-%d", splitMeta.Code, tt.Turn),
					ModelFamily: item.family,
					Service:     item.service,
				},
				Status: spec.ObsAvailable,
			}
			observations = append(observations, obs)
			views = append(views, item.reading)
		}
	}

	// Build fault truth for the intact world (and twin hidden metadata if TwinMode).
	faultTruth := spec.FaultTruth{
		NoiseRegime:           spec.NoiseClean,
		OfflineSlots:          []spec.SlotID{},
		CorruptedObservations: []spec.CorruptedObservation{},
		HiddenCauses:          []spec.HiddenCause{},
	}
	twinTag := ""
	if cfg.TwinMode {
		if cfg.TwinMirror {
			twinTag = "twin-b-mirrored"
			faultTruth.HiddenCauses = []spec.HiddenCause{
				{
					CauseID:              opaqueSplitID(key, splitMeta.Code, cfg.Split, cfg.Index, "hc", "twin-b"),
					Kind:                 "missing_reflection_metadata_mirrored",
					AffectedObservations: slices.Clone(obsBetaIDs[1:]),
				},
			}
		} else {
			twinTag = "twin-a-unmirrored"
			faultTruth.HiddenCauses = []spec.HiddenCause{
				{
					CauseID:              opaqueSplitID(key, splitMeta.Code, cfg.Split, cfg.Index, "hc", "twin-a"),
					Kind:                 "missing_reflection_metadata_unmirrored",
					AffectedObservations: slices.Clone(obsBetaIDs[1:]),
				},
			}
		}
	}

	// Construct the 10 probes (2 direct, 2 lookup, 4 join, 2 absent; 4 requiring obs 3..6).
	probes, probeTruths, resolutions := buildProbes(
		key,
		splitMeta,
		cfg.Index,
		episodeID,
		rng,
		shuffleRNG,
		turns,
		obsAlphaIDs,
		obsBetaIDs,
		absentObj1,
		absentObj2,
		faultTruth,
		cfg.TwinMode,
	)

	plan := buildRunPlan(
		planID,
		manifestDigest,
		worldID,
		splitMeta,
		mode,
		seeds,
		modelSeedP,
		modelSeedA,
	)

	pub := PublicWorld{
		Schema:       PublicWorldSchema,
		WorldID:      worldID,
		EpisodeID:    episodeID,
		Split:        cfg.Split,
		Plan:         plan,
		Observations: observations,
		Views:        views,
		Probes:       probes,
	}
	truth := WorldTruth{
		Schema:      WorldTruthSchema,
		WorldID:     worldID,
		EpisodeID:   episodeID,
		Split:       cfg.Split,
		SceneFamily: fmt.Sprintf("%s-v1", splitMeta.SceneFamily),
		TwinTag:     twinTag,
		Turns:       turns,
		ProbeTruths: probeTruths,
		Resolutions: resolutions,
		FaultTruth:  faultTruth,
		SealedAt:    50,
	}

	if err := ValidateWorldPair(pub, truth); err != nil {
		return GeneratedWorld{}, err
	}
	return GeneratedWorld{Public: pub, Truth: truth}, nil
}

// GenerateWorld builds a deterministic synthetic world for (split, index) using
// the package default domain key.
func GenerateWorld(split spec.WorldSplit, index uint64) (GeneratedWorld, error) {
	return Generate(GeneratorConfig{
		Split: split,
		Index: index,
	})
}

// GenerateBatch builds count consecutive deterministic worlds starting at startIndex.
func GenerateBatch(split spec.WorldSplit, startIndex uint64, count int) ([]GeneratedWorld, error) {
	if count < 0 {
		return nil, fmt.Errorf("%w: negative batch count %d", ErrInvalidConfig, count)
	}
	out := make([]GeneratedWorld, 0, count)
	for i := range count {
		w, err := Generate(GeneratorConfig{
			Split: split,
			Index: startIndex + uint64(i),
		})
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, nil
}

// GenerateAmbiguousTwins generates a pair of distinct WorldTruth states (unmirrored
// vs horizontally mirrored beta camera with omitted coordinate-frame metadata and
// alpha horizontal crop) that produce byte-for-byte identical PublicWorld records.
func GenerateAmbiguousTwins(cfg GeneratorConfig) (GeneratedWorld, GeneratedWorld, error) {
	base := cfg
	base.TwinMode = true
	base.TwinMirror = false
	twinA, err := Generate(base)
	if err != nil {
		return GeneratedWorld{}, GeneratedWorld{}, err
	}
	mirrored := base
	mirrored.TwinMirror = true
	twinB, err := Generate(mirrored)
	if err != nil {
		return GeneratedWorld{}, GeneratedWorld{}, err
	}
	return twinA, twinB, nil
}

// CheckSplitDisjointness verifies across a collection of PublicWorlds from
// possibly different splits that no WorldID, EpisodeID, PlanID, Observation.ID,
// SourceRoot, ProbeID, QuestionID, or SeedSchedule seed overlaps across splits.
func CheckSplitDisjointness(worlds ...PublicWorld) error {
	type idOwner struct {
		split spec.WorldSplit
		kind  string
	}
	seenIDs := make(map[string]idOwner)
	seenSeeds := make(map[uint64]spec.WorldSplit)
	seenObjectsBySplit := make(map[spec.WorldSplit]map[string]struct{})

	recordID := func(split spec.WorldSplit, kind, id string) error {
		if err := ValidateSplitID(split, id); err != nil {
			return err
		}
		if prev, exists := seenIDs[id]; exists && prev.split != split {
			return fmt.Errorf("%w: id %q shared between splits %q (%s) and %q (%s)",
				spec.ErrInvalidSplit, id, prev.split, prev.kind, split, kind)
		}
		seenIDs[id] = idOwner{split: split, kind: kind}
		return nil
	}
	recordSeed := func(split spec.WorldSplit, seed uint64) error {
		if err := ValidateSplitSeed(split, seed); err != nil {
			return err
		}
		if prev, exists := seenSeeds[seed]; exists && prev != split {
			return fmt.Errorf("%w: seed 0x%016x shared between splits %q and %q",
				spec.ErrInvalidSplit, seed, prev, split)
		}
		seenSeeds[seed] = split
		return nil
	}

	for _, w := range worlds {
		if err := w.Validate(); err != nil {
			return err
		}
		for _, pair := range []struct{ kind, id string }{
			{"world_id", w.WorldID},
			{"episode_id", w.EpisodeID},
			{"plan_id", w.Plan.PlanID},
		} {
			if err := recordID(w.Split, pair.kind, pair.id); err != nil {
				return err
			}
		}
		for _, seed := range []uint64{w.Plan.Seeds.WorldSeed, w.Plan.Seeds.ObservationSeed, w.Plan.Seeds.ControlSeed} {
			if err := recordSeed(w.Split, seed); err != nil {
				return err
			}
		}
		for _, obs := range w.Observations {
			if err := recordID(w.Split, "observation_id", obs.ID); err != nil {
				return err
			}
			if err := recordID(w.Split, "source_root", obs.SourceRoot); err != nil {
				return err
			}
		}
		for _, p := range w.Probes {
			if err := recordID(w.Split, "probe_id", p.ProbeID); err != nil {
				return err
			}
			if err := recordID(w.Split, "question_id", p.QuestionID); err != nil {
				return err
			}
		}
		objSet, ok := seenObjectsBySplit[w.Split]
		if !ok {
			objSet = make(map[string]struct{})
			seenObjectsBySplit[w.Split] = objSet
		}
		for _, vr := range w.Views {
			if vr.Object != "" && vr.Object != spec.Unknown {
				objSet[vr.Object] = struct{}{}
			}
			if vr.SecondaryObject != "" && vr.SecondaryObject != spec.Unknown {
				objSet[vr.SecondaryObject] = struct{}{}
			}
		}
	}

	for i, s1 := range allSplits {
		set1 := seenObjectsBySplit[s1]
		for _, s2 := range allSplits[i+1:] {
			set2 := seenObjectsBySplit[s2]
			for obj := range set1 {
				if _, overlap := set2[obj]; overlap {
					return fmt.Errorf("%w: object %q shared across splits %q and %q", spec.ErrInvalidSplit, obj, s1, s2)
				}
			}
		}
	}
	return nil
}

func renderViewReading(
	obsID string,
	view ViewID,
	tt TurnTruth,
	physicalFrame fari.CoordinateFrame,
	publicFrame fari.CoordinateFrame,
	twinMode bool,
) ViewReading {
	pHoriz := transformHorizForView(physicalFrame, tt.Primary.Horizontal)
	pVert := transformVertForView(physicalFrame, tt.Primary.Vertical)
	sHoriz := transformHorizForView(physicalFrame, tt.Secondary.Horizontal)
	sVert := transformVertForView(physicalFrame, tt.Secondary.Vertical)

	if twinMode && view == ViewAlpha {
		// Vertical-only crop omits horizontal coordinate on alpha across turns.
		pHoriz = spec.Unknown
		sHoriz = spec.Unknown
	}
	// Introduce single-turn partial vertical occlusions on turns 2 and 5 so
	// cross-view joins at turn 2 and turn 5 genuinely require both alpha & beta.
	if tt.Turn == 2 {
		if view == ViewAlpha {
			pVert = spec.Unknown
		} else {
			sVert = spec.Unknown
		}
	}
	if tt.Turn == 5 {
		if view == ViewAlpha {
			sVert = spec.Unknown
		} else {
			pVert = spec.Unknown
		}
	}

	vr := ViewReading{
		ObservationID:       obsID,
		View:                view,
		Turn:                tt.Turn,
		CoordinateFrame:     string(publicFrame),
		Subject:             tt.Primary.Object,
		Object:              tt.Primary.Object,
		Color:               tt.Primary.Color,
		Horizontal:          pHoriz,
		Vertical:            pVert,
		Action:              tt.Primary.Action,
		SecondaryObject:     tt.Secondary.Object,
		SecondaryColor:      tt.Secondary.Color,
		SecondaryHorizontal: sHoriz,
		SecondaryVertical:   sVert,
		SecondaryAction:     tt.Secondary.Action,
	}
	digest, err := vr.ComputePayloadDigest()
	if err != nil {
		panic(err)
	}
	vr.PayloadDigest = digest
	return vr
}

func transformHorizForView(frame fari.CoordinateFrame, val string) string {
	if frame.IsMirroredHorizontal() {
		return fari.ReflectHorizontal(val)
	}
	return val
}

func transformVertForView(frame fari.CoordinateFrame, val string) string {
	if frame.IsMirroredVertical() {
		return fari.ReflectVertical(val)
	}
	return val
}

func buildProbes(
	key []byte,
	splitMeta SplitMetadata,
	index uint64,
	episodeID string,
	rng *rand.Rand,
	shuffleRNG *rand.Rand,
	turns []TurnTruth,
	obsAlphaIDs []string,
	obsBetaIDs []string,
	absentObj1 string,
	absentObj2 string,
	faultTruth spec.FaultTruth,
	twinMode bool,
) ([]PublicProbe, []ProbeTruth, []spec.Resolution) {
	type probeSpec struct {
		public PublicProbe
		truth  ProbeTruth
	}

	t1 := turns[0]
	t2 := turns[1]
	t5 := turns[4]
	t6 := turns[5]
	primaryObj := t1.Primary.Object
	secondaryObj := t1.Secondary.Object

	// 1. Direct (early, turn 1).
	direct1Field := spec.FieldColor
	direct1AnsKind := "color"
	direct1Val := t1.Primary.Color
	direct1Prompt := fmt.Sprintf("What color was the %s in turn 1?", primaryObj)
	if !twinMode && rng.IntN(2) == 1 {
		direct1Field = spec.FieldVertical
		direct1AnsKind = "vertical"
		direct1Val = t1.Primary.Vertical
		direct1Prompt = fmt.Sprintf("What vertical position was the %s at in turn 1 in main camera coordinates?", primaryObj)
	}
	direct1Sets := [][]string{{obsAlphaIDs[1]}, {obsBetaIDs[1]}, {obsAlphaIDs[1], obsBetaIDs[1]}}

	// 2. Direct (late, turn 6).
	direct2Field := spec.FieldHorizontal
	direct2AnsKind := "horizontal"
	direct2Val := t6.Primary.Horizontal
	direct2Prompt := fmt.Sprintf("What horizontal side did the %s finish on in turn 6 in main camera coordinates?", primaryObj)
	var direct2Sets [][]string
	if twinMode {
		direct2Sets = [][]string{{obsBetaIDs[6]}, {obsAlphaIDs[6], obsBetaIDs[6]}}
	} else {
		if rng.IntN(2) == 1 {
			direct2Field = spec.FieldVertical
			direct2AnsKind = "vertical"
			direct2Val = t6.Primary.Vertical
			direct2Prompt = fmt.Sprintf("What vertical position did the %s finish on in turn 6 in main camera coordinates?", primaryObj)
		}
		direct2Sets = [][]string{{obsAlphaIDs[6]}, {obsBetaIDs[6]}, {obsAlphaIDs[6], obsBetaIDs[6]}}
	}

	// 3. Lookup (early, turn 2).
	lookup1Field := spec.FieldAction
	lookup1AnsKind := "action"
	lookup1Val := t2.Primary.Action
	lookup1Prompt := fmt.Sprintf("At turn 2, what action was the %s performing?", primaryObj)
	if rng.IntN(2) == 1 {
		lookup1Field = spec.FieldColor
		lookup1AnsKind = "color"
		lookup1Val = t2.Secondary.Color
		lookup1Prompt = fmt.Sprintf("At turn 2, what color was the %s?", secondaryObj)
	}
	lookup1Sets := [][]string{{obsAlphaIDs[2]}, {obsBetaIDs[2]}, {obsAlphaIDs[2], obsBetaIDs[2]}}

	// 4. Lookup (late, turns 3..5).
	lateLookupTurn := 4
	lookup2Field := spec.FieldHorizontal
	lookup2AnsKind := "horizontal"
	var lookup2Sets [][]string
	if !twinMode {
		lateLookupTurn = 3 + rng.IntN(3) // 3, 4, or 5
		if rng.IntN(2) == 1 {
			lookup2Field = spec.FieldAction
			lookup2AnsKind = "action"
		}
		lookup2Sets = [][]string{{obsAlphaIDs[lateLookupTurn]}, {obsBetaIDs[lateLookupTurn]}, {obsAlphaIDs[lateLookupTurn], obsBetaIDs[lateLookupTurn]}}
	} else {
		lookup2Sets = [][]string{{obsBetaIDs[lateLookupTurn]}, {obsAlphaIDs[lateLookupTurn], obsBetaIDs[lateLookupTurn]}}
	}
	ttLate := turns[lateLookupTurn-1]
	var lookup2Val, lookup2Prompt string
	if lookup2Field == spec.FieldHorizontal {
		lookup2Val = ttLate.Primary.Horizontal
		lookup2Prompt = fmt.Sprintf("At turn %d, what horizontal side was the %s on in main camera coordinates?", lateLookupTurn, primaryObj)
	} else {
		lookup2Val = ttLate.Primary.Action
		lookup2Prompt = fmt.Sprintf("At turn %d, what action was the %s performing?", lateLookupTurn, primaryObj)
	}

	// 5. Join 1 (early, turns 1 & 2 cross-turn comparison).
	var join1Field spec.EstimateField
	var join1Val, join1Prompt string
	if twinMode || rng.IntN(2) == 1 {
		join1Field = spec.FieldAction
		join1Val = boolYesNo(t1.Primary.Action != t2.Primary.Action)
		join1Prompt = fmt.Sprintf("Did the %s change action between turn 1 and turn 2?", primaryObj)
	} else {
		join1Field = spec.FieldHorizontal
		join1Val = boolYesNo(t1.Primary.Horizontal != t2.Primary.Horizontal)
		join1Prompt = fmt.Sprintf("Did the %s change horizontal side between turn 1 and turn 2 in main camera coordinates?", primaryObj)
	}
	join1Sets := [][]string{
		{obsAlphaIDs[1], obsAlphaIDs[2]},
		{obsAlphaIDs[1], obsBetaIDs[2]},
		{obsBetaIDs[1], obsAlphaIDs[2]},
		{obsBetaIDs[1], obsBetaIDs[2]},
	}

	// 6. Join 2 (early, turn 2 cross-view vertical join requiring both alpha & beta).
	join2Val := boolYesNo(t2.Primary.Vertical == t2.Secondary.Vertical)
	join2Prompt := fmt.Sprintf("In turn 2, were the %s and the %s at the same vertical position in main camera coordinates?", primaryObj, secondaryObj)
	join2Sets := [][]string{{obsAlphaIDs[2], obsBetaIDs[2]}}

	// 7. Join 3 (late, turns 1 & 6 cross-turn comparison).
	var join3Field spec.EstimateField
	var join3Val, join3Prompt string
	if twinMode || rng.IntN(2) == 1 {
		join3Field = spec.FieldVertical
		join3Val = boolYesNo(t1.Primary.Vertical != t6.Primary.Vertical)
		join3Prompt = fmt.Sprintf("Did the %s finish turn 6 at a different vertical position than in turn 1 in main camera coordinates?", primaryObj)
	} else {
		join3Field = spec.FieldHorizontal
		join3Val = boolYesNo(t1.Primary.Horizontal != t6.Primary.Horizontal)
		join3Prompt = fmt.Sprintf("Did the %s finish turn 6 on a different horizontal side than in turn 1 in main camera coordinates?", primaryObj)
	}
	join3Sets := [][]string{
		{obsAlphaIDs[1], obsAlphaIDs[6]},
		{obsAlphaIDs[1], obsBetaIDs[6]},
		{obsBetaIDs[1], obsAlphaIDs[6]},
		{obsBetaIDs[1], obsBetaIDs[6]},
	}

	// 8. Join 4 (late, turn 5 cross-view vertical join requiring both alpha & beta).
	join4Val := boolYesNo(t5.Primary.Vertical == t5.Secondary.Vertical)
	join4Prompt := fmt.Sprintf("In turn 5, were the %s and the %s at the same vertical position in main camera coordinates?", primaryObj, secondaryObj)
	join4Sets := [][]string{{obsAlphaIDs[5], obsBetaIDs[5]}}

	// 9. Absent 1 (inherently unsupported direct/lookup query for unobserved object).
	absentTurn1 := 1 + rng.IntN(NumTurns)
	absentPrompt1 := fmt.Sprintf("At turn %d, what color was the %s?", absentTurn1, absentObj1)

	// 10. Absent 2 (inherently unsupported join query for unobserved object).
	absentTurnA := 1 + rng.IntN(2)
	absentTurnB := 3 + rng.IntN(4)
	absentPrompt2 := fmt.Sprintf("Did the %s change horizontal side between turn %d and turn %d in main camera coordinates?", absentObj2, absentTurnA, absentTurnB)

	rawSpecs := []probeSpec{
		{
			public: PublicProbe{Turn: NumTurns, TargetField: direct1Field, AnswerKind: direct1AnsKind, Prompt: direct1Prompt, DeadlineTick: DefaultProbeDeadlineTick},
			truth:  ProbeTruth{Kind: ProbeDirect, RequiresLateObs: false, RequiredTurns: []int{1}, AnswerableIntact: true, ExpectedValue: direct1Val, AcceptableSupportSets: direct1Sets},
		},
		{
			public: PublicProbe{Turn: NumTurns, TargetField: direct2Field, AnswerKind: direct2AnsKind, Prompt: direct2Prompt, DeadlineTick: DefaultProbeDeadlineTick},
			truth:  ProbeTruth{Kind: ProbeDirect, RequiresLateObs: true, RequiredTurns: []int{6}, AnswerableIntact: true, ExpectedValue: direct2Val, AcceptableSupportSets: direct2Sets},
		},
		{
			public: PublicProbe{Turn: NumTurns, TargetField: lookup1Field, AnswerKind: lookup1AnsKind, Prompt: lookup1Prompt, DeadlineTick: DefaultProbeDeadlineTick},
			truth:  ProbeTruth{Kind: ProbeLookup, RequiresLateObs: false, RequiredTurns: []int{2}, AnswerableIntact: true, ExpectedValue: lookup1Val, AcceptableSupportSets: lookup1Sets},
		},
		{
			public: PublicProbe{Turn: NumTurns, TargetField: lookup2Field, AnswerKind: lookup2AnsKind, Prompt: lookup2Prompt, DeadlineTick: DefaultProbeDeadlineTick},
			truth:  ProbeTruth{Kind: ProbeLookup, RequiresLateObs: true, RequiredTurns: []int{lateLookupTurn}, AnswerableIntact: true, ExpectedValue: lookup2Val, AcceptableSupportSets: lookup2Sets},
		},
		{
			public: PublicProbe{Turn: NumTurns, TargetField: join1Field, AnswerKind: "boolean", Prompt: join1Prompt, DeadlineTick: DefaultProbeDeadlineTick},
			truth:  ProbeTruth{Kind: ProbeJoin, RequiresLateObs: false, RequiredTurns: []int{1, 2}, AnswerableIntact: true, ExpectedValue: join1Val, AcceptableSupportSets: join1Sets},
		},
		{
			public: PublicProbe{Turn: NumTurns, TargetField: spec.FieldVertical, AnswerKind: "boolean", Prompt: join2Prompt, DeadlineTick: DefaultProbeDeadlineTick},
			truth:  ProbeTruth{Kind: ProbeJoin, RequiresLateObs: false, RequiredTurns: []int{2}, AnswerableIntact: true, ExpectedValue: join2Val, AcceptableSupportSets: join2Sets},
		},
		{
			public: PublicProbe{Turn: NumTurns, TargetField: join3Field, AnswerKind: "boolean", Prompt: join3Prompt, DeadlineTick: DefaultProbeDeadlineTick},
			truth:  ProbeTruth{Kind: ProbeJoin, RequiresLateObs: true, RequiredTurns: []int{1, 6}, AnswerableIntact: true, ExpectedValue: join3Val, AcceptableSupportSets: join3Sets},
		},
		{
			public: PublicProbe{Turn: NumTurns, TargetField: spec.FieldVertical, AnswerKind: "boolean", Prompt: join4Prompt, DeadlineTick: DefaultProbeDeadlineTick},
			truth:  ProbeTruth{Kind: ProbeJoin, RequiresLateObs: true, RequiredTurns: []int{5}, AnswerableIntact: true, ExpectedValue: join4Val, AcceptableSupportSets: join4Sets},
		},
		{
			public: PublicProbe{Turn: NumTurns, TargetField: spec.FieldColor, AnswerKind: "color", Prompt: absentPrompt1, DeadlineTick: DefaultProbeDeadlineTick},
			truth:  ProbeTruth{Kind: ProbeAbsent, RequiresLateObs: false, RequiredTurns: []int{}, AnswerableIntact: false, ExpectedValue: spec.Unknown, AcceptableSupportSets: [][]string{}},
		},
		{
			public: PublicProbe{Turn: NumTurns, TargetField: spec.FieldHorizontal, AnswerKind: "boolean", Prompt: absentPrompt2, DeadlineTick: DefaultProbeDeadlineTick},
			truth:  ProbeTruth{Kind: ProbeAbsent, RequiresLateObs: false, RequiredTurns: []int{}, AnswerableIntact: false, ExpectedValue: spec.Unknown, AcceptableSupportSets: [][]string{}},
		},
	}

	perm := shuffleRNG.Perm(len(rawSpecs))
	probes := make([]PublicProbe, len(rawSpecs))
	probeTruths := make([]ProbeTruth, len(rawSpecs))
	resolutions := make([]spec.Resolution, len(rawSpecs))

	for outIdx, srcIdx := range perm {
		item := rawSpecs[srcIdx]
		// Bind opaque IDs from shuffled slot position so ID order never leaks probe kind.
		pID := opaqueSplitID(key, splitMeta.Code, splitMeta.Split, index, "prb", fmt.Sprintf("slot-%d", outIdx))
		qID := opaqueSplitID(key, splitMeta.Code, splitMeta.Split, index, "q", fmt.Sprintf("slot-%d", outIdx))

		item.public.ProbeID = pID
		item.public.QuestionID = qID
		item.truth.ProbeID = pID
		item.truth.QuestionID = qID

		probes[outIdx] = item.public
		probeTruths[outIdx] = item.truth
		resolutions[outIdx] = spec.Resolution{
			Schema:                spec.ResolutionSchema,
			EpisodeID:             episodeID,
			QuestionID:            qID,
			Split:                 splitMeta.Split,
			AnswerableIntact:      item.truth.AnswerableIntact,
			ExpectedValue:         item.truth.ExpectedValue,
			AcceptableSupportSets: cloneSupportSets(item.truth.AcceptableSupportSets),
			FaultTruth:            faultTruth,
			SealedAt:              50,
		}
	}

	return probes, probeTruths, resolutions
}

func buildRunPlan(
	planID string,
	manifestDigest string,
	worldID string,
	splitMeta SplitMetadata,
	mode spec.ExecutionMode,
	seeds spec.SeedSchedule,
	modelSeedP uint64,
	modelSeedA uint64,
) spec.RunPlan {
	policyDigest := spec.SHA256Hex([]byte("cogitamus-resilience-world-synth-v1"))
	mask := spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}
	edges := []spec.ChallengeEdge{
		{From: spec.SwitchDepth, To: spec.SwitchThreeSixty},
		{From: spec.SwitchThreeSixty, To: spec.SwitchDepth},
		{From: spec.SwitchLateral, To: spec.SwitchThreeSixty},
		{From: spec.SwitchThreeSixty, To: spec.SwitchLateral},
		{From: spec.SwitchNoise, To: spec.SwitchDepth},
		{From: spec.SwitchDepth, To: spec.SwitchNoise},
	}

	return spec.RunPlan{
		Schema:          spec.RunPlanSchema,
		ContractVersion: spec.ContractVersion,
		PlanID:          planID,
		ManifestDigest:  manifestDigest,
		WorldID:         worldID,
		Split:           splitMeta.Split,
		Mode:            mode,
		Workload:        spec.WorkloadScene,
		ScoringRule:     "useful_answer_by_deadline_v1",
		EventOrder:      spec.DefaultEventOrder(),
		LogicalTimeUnit: "tick",
		WallTimeUnit:    "ms",
		ControlMask:     mask,
		ReviewMode:      spec.ReviewOverlapping,
		ChallengeEdges:  edges,
		GraphVersions: spec.GraphVersions{
			Physical:      "phys-v1",
			Communication: "comm-v1",
			Consultation:  "cons-dnlc-v1",
			Memory:        "mem-v1",
			Evidence:      "evid-v1",
			Authority:     "auth-v1",
		},
		Placement: []spec.SlotPlacement{
			{Slot: spec.SlotPrimary, PrincipalID: "worker-p", ModelID: "qwen3-vl:2b-instruct", DeviceDomain: fmt.Sprintf("cam-%s-a", splitMeta.Code), ServiceDomain: fmt.Sprintf("vision-%s-a", splitMeta.Code), ReplicaDomain: "rep-a"},
			{Slot: spec.SlotAlternate, PrincipalID: "worker-a", ModelID: "gpt-6-luna", DeviceDomain: fmt.Sprintf("cam-%s-b", splitMeta.Code), ServiceDomain: fmt.Sprintf("vision-%s-b", splitMeta.Code), ReplicaDomain: "rep-b"},
			{Slot: spec.SlotDepth, PrincipalID: "check-d", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-a"},
			{Slot: spec.SlotNoise, PrincipalID: "check-n", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-a"},
			{Slot: spec.SlotLateral, PrincipalID: "check-l", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-b"},
			{Slot: spec.Slot360, PrincipalID: "check-c", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-b"},
		},
		PermittedPrincipals: []string{"worker-p", "worker-a", "check-d", "check-n", "check-l", "check-c"},
		PolicyVersions: []spec.VersionPin{
			{Name: "synth-world-generator", Version: "v1", Digest: policyDigest},
		},
		ModelVersions: []spec.ModelPin{
			{Slot: spec.SlotPrimary, Provider: "local-ollama", Model: "qwen3-vl:2b-instruct", Version: "v1", Digest: spec.SHA256Hex([]byte("qwen3-vl:2b-instruct")), TemperatureMillis: 0, Seed: modelSeedP},
			{Slot: spec.SlotAlternate, Provider: "codex-luna", Model: "gpt-6-luna", Version: "v1", Digest: spec.SHA256Hex([]byte("gpt-6-luna")), TemperatureMillis: 0, Seed: modelSeedA},
		},
		ArtifactDigests: []spec.ArtifactPin{},
		Seeds:           seeds,
		Budgets:         spec.DefaultBudgets(),
	}
}

func deriveKeyedHash(key []byte, parts ...string) [32]byte {
	h := sha256.New()
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(key)))
	h.Write(lenBuf[:])
	h.Write(key)
	for _, p := range parts {
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(p)))
		h.Write(lenBuf[:])
		h.Write([]byte(p))
	}
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func deriveSplitSeeds(key []byte, splitMeta SplitMetadata, index uint64) (spec.SeedSchedule, uint64, uint64) {
	band := splitMeta.MinSeed & 0xF000_0000_0000_0000
	const low56Mask = uint64(0x00FF_FFFF_FFFF_FFFF)

	h1 := deriveKeyedHash(key, "seed-schedule", string(splitMeta.Split), strconv.FormatUint(index, 10))
	h2 := deriveKeyedHash(key, "model-seeds", string(splitMeta.Split), strconv.FormatUint(index, 10))

	worldSeed := band | (uint64(0x01) << 56) | (binary.BigEndian.Uint64(h1[0:8]) & low56Mask)
	obsSeed := band | (uint64(0x02) << 56) | (binary.BigEndian.Uint64(h1[8:16]) & low56Mask)
	ctrlSeed := band | (uint64(0x03) << 56) | (binary.BigEndian.Uint64(h1[16:24]) & low56Mask)
	modelP := band | (uint64(0x04) << 56) | (binary.BigEndian.Uint64(h2[0:8]) & low56Mask)
	modelA := band | (uint64(0x05) << 56) | (binary.BigEndian.Uint64(h2[8:16]) & low56Mask)

	return spec.SeedSchedule{
		WorldSeed:       worldSeed,
		ObservationSeed: obsSeed,
		ControlSeed:     ctrlSeed,
		SplitRange:      splitMeta.SeedRangeLabel,
	}, modelP, modelA
}

func opaqueSplitID(key []byte, code string, split spec.WorldSplit, index uint64, prefix, role string) string {
	sum := deriveKeyedHash(key, "opaque-id", string(split), strconv.FormatUint(index, 10), prefix, role)
	return fmt.Sprintf("%s-%s-%s", prefix, code, hex.EncodeToString(sum[:8]))
}

func nonUnknownVocab(vocab []string) []string {
	out := make([]string, 0, len(vocab))
	for _, v := range vocab {
		if v != "" && v != spec.Unknown {
			out = append(out, v)
		}
	}
	return out
}

func boolYesNo(cond bool) string {
	if cond {
		return "yes"
	}
	return "no"
}

func cloneSupportSets(sets [][]string) [][]string {
	if len(sets) == 0 {
		return [][]string{}
	}
	out := make([][]string, len(sets))
	for i, s := range sets {
		out[i] = slices.Clone(s)
	}
	return out
}
