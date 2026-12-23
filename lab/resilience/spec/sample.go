package spec

// SampleEpisode bundles one complete, hand-gradable resilient-intelligence
// episode containing a missing estimate, a valid correction, a duplicate
// observation sharing a root, and a late answer.
type SampleEpisode struct {
	ManifestDigest   string            `json:"manifest_digest"`
	Plan             RunPlan           `json:"plan"`
	Observations     []Observation     `json:"observations"`
	Estimates        []Estimate        `json:"estimates"`
	Challenges       []Challenge       `json:"challenges"`
	Answers          []ViewAnswer      `json:"answers"`
	Receipts         []Receipt         `json:"receipts"`
	Resolutions      []Resolution      `json:"resolutions"`
	PracticeOutcomes []PracticeOutcome `json:"practice_outcomes"`
}

func mustDigest(v any) string {
	d, err := CanonicalDigest(v)
	if err != nil {
		panic(err)
	}
	return d
}

// ReferenceSampleEpisode returns a deterministic end-to-end sample episode
// exercising every resilience-v1 contract and verification boundary.
func ReferenceSampleEpisode() SampleEpisode {
	manifestDigest := mustDigest(DefaultManifest())
	policyDigest := SHA256Hex([]byte("resilience-deterministic-policy-v1"))
	episodeID := "ep-sample-moving-cup-01"
	mask := ControlMask{Depth: true, Lateral: true, ThreeSixty: true}
	edges := []ChallengeEdge{
		{From: SwitchDepth, To: SwitchThreeSixty},
		{From: SwitchThreeSixty, To: SwitchDepth},
		{From: SwitchLateral, To: SwitchThreeSixty},
		{From: SwitchThreeSixty, To: SwitchLateral},
	}

	plan := RunPlan{
		Schema:          RunPlanSchema,
		ContractVersion: ContractVersion,
		PlanID:          "plan-sample-01",
		ManifestDigest:  manifestDigest,
		WorldID:         "world-moving-cup-01",
		Split:           SplitPractice,
		Mode:            ModeReplay,
		Workload:        WorkloadScene,
		ScoringRule:     "useful_answer_by_deadline_v1",
		EventOrder:      DefaultEventOrder(),
		LogicalTimeUnit: "tick",
		WallTimeUnit:    "ms",
		ControlMask:     mask,
		ReviewMode:      ReviewOverlapping,
		ChallengeEdges:  edges,
		GraphVersions: GraphVersions{
			Physical:      "phys-v1",
			Communication: "comm-v1",
			Consultation:  "cons-dlc-v1",
			Memory:        "mem-v1",
			Evidence:      "evid-v1",
			Authority:     "auth-v1",
		},
		Placement: []SlotPlacement{
			{Slot: SlotPrimary, PrincipalID: "worker-p", ModelID: "qwen3-vl:2b-instruct", DeviceDomain: "cam-main", ServiceDomain: "local-vision", ReplicaDomain: "rep-a"},
			{Slot: SlotAlternate, PrincipalID: "worker-a", ModelID: "gpt-6-luna", DeviceDomain: "cam-alt", ServiceDomain: "alt-vision", ReplicaDomain: "rep-b"},
			{Slot: SlotDepth, PrincipalID: "check-d", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-a"},
			{Slot: SlotNoise, PrincipalID: "check-n", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-a"},
			{Slot: SlotLateral, PrincipalID: "check-l", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-b"},
			{Slot: Slot360, PrincipalID: "check-c", ModelID: "deterministic-reference", DeviceDomain: "host-cpu", ServiceDomain: "local-check", ReplicaDomain: "rep-b"},
		},
		PermittedPrincipals: []string{"worker-p", "worker-a", "check-d", "check-n", "check-l", "check-c"},
		PolicyVersions: []VersionPin{
			{Name: "deterministic-resolver", Version: "v1", Digest: policyDigest},
		},
		ModelVersions: []ModelPin{
			{Slot: SlotPrimary, Provider: "local-ollama", Model: "qwen3-vl:2b-instruct", Version: "v1", Digest: SHA256Hex([]byte("qwen3-vl:2b-instruct")), TemperatureMillis: 0, Seed: 17},
			{Slot: SlotAlternate, Provider: "codex-luna", Model: "gpt-6-luna", Version: "v1", Digest: SHA256Hex([]byte("gpt-6-luna")), TemperatureMillis: 0, Seed: 17},
		},
		ArtifactDigests: []ArtifactPin{
			{Name: "historical-manifest", Path: HistoricalManifestPath, SHA256: HistoricalManifestSHA256, Revision: CogitamusHistoricalCommit},
		},
		Seeds: SeedSchedule{
			WorldSeed:       101,
			ObservationSeed: 202,
			ControlSeed:     303,
			SplitRange:      "practice-0001-0100",
		},
		Budgets: DefaultBudgets(),
	}

	obs1 := Observation{
		ID:               "obs-t1-main",
		SourceRoot:       "root-cam-main",
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        episodeID,
		Turn:             1,
		AcquisitionTime:  100,
		ExpiryTime:       5000,
		CoordinateFrame:  "main_camera",
		FrameHashes:      []string{SHA256Hex([]byte("sample-t1-main-f1"))},
		Dependencies: DependencyLabels{
			Device:      "cam-main-sim",
			Prompt:      "prompt-turn-1",
			ModelFamily: "qwen3-vl",
			Service:     "local-vision",
		},
		Status: ObsAvailable,
	}
	obs2Main := Observation{
		ID:               "obs-t2-main",
		SourceRoot:       "root-cam-main",
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture"},
		EpisodeID:        episodeID,
		Turn:             2,
		AcquisitionTime:  200,
		ExpiryTime:       5000,
		CoordinateFrame:  "main_camera",
		FrameHashes:      []string{SHA256Hex([]byte("sample-t2-main-f1"))},
		Dependencies: DependencyLabels{
			Device:      "cam-main-sim",
			Prompt:      "prompt-turn-2",
			ModelFamily: "qwen3-vl",
			Service:     "local-vision",
		},
		Status: ObsAvailable,
	}
	obs2Alt := Observation{
		ID:               "obs-t2-alt",
		SourceRoot:       "root-cam-alt",
		ParentIDs:        []string{},
		TransformLineage: []string{"raw_capture", "mirror_horizontal"},
		EpisodeID:        episodeID,
		Turn:             2,
		AcquisitionTime:  200,
		ExpiryTime:       5000,
		CoordinateFrame:  "mirrored_horizontal",
		FrameHashes:      []string{SHA256Hex([]byte("sample-t2-alt-f1"))},
		Dependencies: DependencyLabels{
			Device:      "cam-alt-sim",
			Prompt:      "prompt-turn-2",
			ModelFamily: "gpt-6",
			Service:     "alt-vision",
		},
		Status: ObsAvailable,
	}
	// Duplicate observation derived from obs-t2-main: inherits root-cam-main.
	obs2Dup := Observation{
		ID:               "obs-t2-dup",
		SourceRoot:       "root-cam-main",
		ParentIDs:        []string{"obs-t2-main"},
		TransformLineage: []string{"copy_record"},
		EpisodeID:        episodeID,
		Turn:             2,
		AcquisitionTime:  210,
		ExpiryTime:       5000,
		CoordinateFrame:  "main_camera",
		FrameHashes:      []string{SHA256Hex([]byte("sample-t2-main-f1"))},
		Dependencies: DependencyLabels{
			Device:              "cam-main-sim",
			UpstreamDescription: "copied-from-obs-t2-main",
			Prompt:              "prompt-turn-2",
			ModelFamily:         "qwen3-vl",
			Service:             "local-vision",
			SharedWith:          []string{"obs-t2-main"},
		},
		Status: ObsAvailable,
	}
	observations := []Observation{obs1, obs2Main, obs2Alt, obs2Dup}

	// Missing horizontal estimate from primary observer.
	estMissingHoriz := Estimate{
		RevisionID: "est-t2-primary",
		EpisodeID:  episodeID,
		Turn:       2,
		Subject:    "cup",
		EventTime:  200,
		Role:       RolePrimary,
		Object:     "cup",
		Color:      "blue",
		Horizontal: Unknown,
		Vertical:   "bottom",
		Action:     "moving",
		SourceRefs: []string{"obs-t2-main"},
		Status:     StatusTentative,
	}.WithSyncedUnknowns()

	estAlt := Estimate{
		RevisionID: "est-t2-alt",
		EpisodeID:  episodeID,
		Turn:       2,
		Subject:    "cup",
		EventTime:  200,
		Role:       RoleAlternate,
		Object:     "cup",
		Color:      "blue",
		Horizontal: "left",
		Vertical:   "bottom",
		Action:     "moving",
		SourceRefs: []string{"obs-t2-alt"},
		Status:     StatusTentative,
	}.WithSyncedUnknowns()

	estResolved := Estimate{
		RevisionID: "est-t2-resolved",
		EpisodeID:  episodeID,
		Turn:       2,
		Subject:    "cup",
		EventTime:  200,
		Role:       RoleResolver,
		Object:     "cup",
		Color:      "blue",
		Horizontal: "right",
		Vertical:   "bottom",
		Action:     "moving",
		SourceRefs: []string{"obs-t2-main", "obs-t2-alt"},
		Status:     StatusResolved,
	}.WithSyncedUnknowns()
	estimates := []Estimate{estMissingHoriz, estAlt, estResolved}

	challenges := []Challenge{
		{
			ChallengeID:      "chal-d-missing-horiz",
			EpisodeID:        episodeID,
			SourceCheck:      SwitchDepth,
			TargetRevisionID: "est-t2-primary",
			TargetField:      FieldHorizontal,
			ReasonCode:       ReasonMissingDependency,
			SupportingRefs:   []string{"obs-t2-main"},
			ConflictingRefs:  []string{},
			RemainingRounds:  1,
			ReplyDeadline:    500,
		},
		{
			ChallengeID:      "chal-l-dup-echo",
			EpisodeID:        episodeID,
			SourceCheck:      SwitchLateral,
			TargetRevisionID: "est-t2-primary",
			TargetField:      FieldHorizontal,
			ReasonCode:       ReasonSharedOriginEcho,
			SupportingRefs:   []string{"obs-t2-alt"},
			ConflictingRefs:  []string{"obs-t2-dup"},
			RemainingRounds:  1,
			ReplyDeadline:    500,
		},
		{
			ChallengeID:      "chal-c-valid-repair",
			EpisodeID:        episodeID,
			SourceCheck:      SwitchThreeSixty,
			TargetRevisionID: "est-t2-primary",
			TargetField:      FieldHorizontal,
			ReasonCode:       ReasonMirroredFrame,
			ProposedValue:    "right",
			RivalValue:       "left",
			SupportingRefs:   []string{"obs-t2-alt"},
			ConflictingRefs:  []string{"obs-t2-main"},
			RemainingRounds:  0,
			ReplyDeadline:    600,
		},
	}

	viewDigest := mustDigest(estResolved)
	ansTimely := ViewAnswer{
		QuestionID:            "q1-horizontal",
		EpisodeID:             episodeID,
		ScopePin:              "scope-practice-01",
		ViewDigest:            viewDigest,
		AuthorizedEvidenceIDs: []string{"obs-t2-main", "obs-t2-alt"},
		Answer:                "right",
		Citations:             []string{"obs-t2-main", "obs-t2-alt"},
		RetrievedBytes:        512,
		CompletionTime:        750,
		Deadline:              1000,
	}
	ansLate := ViewAnswer{
		QuestionID:            "q2-color",
		EpisodeID:             episodeID,
		ScopePin:              "scope-practice-01",
		ViewDigest:            viewDigest,
		AuthorizedEvidenceIDs: []string{"obs-t2-main"},
		Answer:                "blue",
		Citations:             []string{"obs-t2-main"},
		RetrievedBytes:        256,
		CompletionTime:        1250,
		Deadline:              1000,
	}
	answers := []ViewAnswer{ansTimely, ansLate}

	rcptObserver := Receipt{
		Schema:         ReceiptSchema,
		TrialID:        "trial-sample-01",
		BranchID:       "branch-overlap-dlc",
		EventID:        "evt-01-observe-p",
		Actor:          "worker-p",
		Slot:           SlotPrimary,
		Generation:     1,
		Sequence:       1,
		LogicalTime:    200,
		ObservedTimeMS: 45,
		Status:         ReceiptOK,
		OriginKind:     OriginSynthetic,
		Cost:           CostLedger{Calls: 1, InputTokens: 128, OutputTokens: 32, EvidenceReads: 1},
		PolicyDigest:   policyDigest,
		InputDigest:    mustDigest(obs2Main),
		OutputDigest:   mustDigest(estMissingHoriz),
	}
	rcptChallenge := Receipt{
		Schema:         ReceiptSchema,
		TrialID:        "trial-sample-01",
		BranchID:       "branch-overlap-dlc",
		EventID:        "evt-02-challenge-c",
		ParentEventID:  "evt-01-observe-p",
		Actor:          "check-c",
		Slot:           Slot360,
		Generation:     1,
		Sequence:       2,
		LogicalTime:    550,
		ObservedTimeMS: 12,
		Status:         ReceiptOK,
		OriginKind:     OriginDeterministic,
		Cost:           CostLedger{Calls: 1, InputTokens: 96, OutputTokens: 24, EvidenceReads: 2, PeerBytes: 180},
		PolicyDigest:   policyDigest,
		InputDigest:    mustDigest(estMissingHoriz),
		OutputDigest:   mustDigest(challenges[2]),
	}
	rcptReaderTimely := Receipt{
		Schema:         ReceiptSchema,
		TrialID:        "trial-sample-01",
		BranchID:       "branch-overlap-dlc",
		EventID:        "evt-03-answer-q1",
		ParentEventID:  "evt-02-challenge-c",
		Actor:          "fresh-reader",
		Slot:           SlotReader,
		Generation:     1,
		Sequence:       3,
		LogicalTime:    750,
		ObservedTimeMS: 88,
		Status:         ReceiptOK,
		OriginKind:     OriginSynthetic,
		Cost:           CostLedger{Calls: 1, InputTokens: 256, OutputTokens: 16, EvidenceReads: 2},
		PolicyDigest:   policyDigest,
		InputDigest:    viewDigest,
		OutputDigest:   mustDigest(ansTimely),
	}
	rcptReaderLate := Receipt{
		Schema:         ReceiptSchema,
		TrialID:        "trial-sample-01",
		BranchID:       "branch-overlap-dlc",
		EventID:        "evt-04-answer-q2",
		ParentEventID:  "evt-03-answer-q1",
		Actor:          "fresh-reader",
		Slot:           SlotReader,
		Generation:     1,
		Sequence:       4,
		LogicalTime:    1250,
		ObservedTimeMS: 1250,
		Status:         ReceiptExpired,
		OriginKind:     OriginSynthetic,
		Cost:           CostLedger{Calls: 1, InputTokens: 256, OutputTokens: 16, EvidenceReads: 1},
		PolicyDigest:   policyDigest,
		InputDigest:    viewDigest,
		OutputDigest:   mustDigest(ansLate),
	}
	receipts := []Receipt{rcptObserver, rcptChallenge, rcptReaderTimely, rcptReaderLate}

	faultTruth := FaultTruth{
		NoiseRegime:  NoiseIndependent,
		OfflineSlots: []SlotID{},
		CorruptedObservations: []CorruptedObservation{
			{ObservationID: "obs-t2-main", Fields: []EstimateField{FieldHorizontal}},
		},
		HiddenCauses: []HiddenCause{
			{
				CauseID:              "hc-missing-horiz-crop",
				Kind:                 "vertical_crop_omits_horizontal_axis",
				AffectedObservations: []string{"obs-t2-main", "obs-t2-dup"},
			},
		},
	}

	resolutions := []Resolution{
		{
			Schema:                ResolutionSchema,
			EpisodeID:             episodeID,
			QuestionID:            "q1-horizontal",
			Split:                 SplitPractice,
			AnswerableIntact:      true,
			ExpectedValue:         "right",
			AcceptableSupportSets: [][]string{{"obs-t2-main", "obs-t2-alt"}, {"obs-t2-alt"}},
			FaultTruth:            faultTruth,
			SealedAt:              50,
		},
		{
			Schema:                ResolutionSchema,
			EpisodeID:             episodeID,
			QuestionID:            "q2-color",
			Split:                 SplitPractice,
			AnswerableIntact:      true,
			ExpectedValue:         "blue",
			AcceptableSupportSets: [][]string{{"obs-t2-main"}},
			FaultTruth:            faultTruth,
			SealedAt:              50,
		},
	}

	practiceOutcomes := []PracticeOutcome{
		{
			Schema:                 PracticeOutcomeSchema,
			OutcomeID:              "po-sample-q1",
			EpisodeID:              episodeID,
			QuestionID:             "q1-horizontal",
			Split:                  SplitPractice,
			Verified:               true,
			EvaluatorReceiptDigest: mustDigest(rcptReaderTimely),
			ControlMask:            mask,
			ReviewMode:             ReviewOverlapping,
			ConsultedEdges:         edges,
			FailureCategory:        FailureNone,
			Useful:                 true,
			Correct:                true,
			Supported:              true,
			OnTime:                 true,
			Abstained:              false,
			ScopeLimitation:        "practice_synthetic_moving_cup_mirrored_repair",
			RecordedAt:             1500,
		},
		{
			Schema:                 PracticeOutcomeSchema,
			OutcomeID:              "po-sample-q2",
			EpisodeID:              episodeID,
			QuestionID:             "q2-color",
			Split:                  SplitPractice,
			Verified:               true,
			EvaluatorReceiptDigest: mustDigest(rcptReaderLate),
			ControlMask:            mask,
			ReviewMode:             ReviewOverlapping,
			ConsultedEdges:         edges,
			FailureCategory:        FailureLateAnswer,
			Useful:                 false,
			Correct:                true,
			Supported:              true,
			OnTime:                 false,
			Abstained:              false,
			ScopeLimitation:        "practice_synthetic_moving_cup_deadline_exceeded",
			RecordedAt:             1500,
		},
	}

	return SampleEpisode{
		ManifestDigest:   manifestDigest,
		Plan:             plan,
		Observations:     observations,
		Estimates:        estimates,
		Challenges:       challenges,
		Answers:          answers,
		Receipts:         receipts,
		Resolutions:      resolutions,
		PracticeOutcomes: practiceOutcomes,
	}
}
