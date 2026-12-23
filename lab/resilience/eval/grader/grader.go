package grader

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

var (
	// ErrInvalidInput reports malformed evaluator ground-truth or wiring inputs.
	ErrInvalidInput = errors.New("grader: invalid evaluator input")
	// ErrProbeMismatch reports mismatched probe/question IDs or missing probe truth.
	ErrProbeMismatch = errors.New("grader: probe mismatch")
)

const defaultLossWindowSize = 20

// Option configures optional evaluation context (observation availability,
// fault truth, authoritative deadline, and post-damage probe markers).
type Option func(*evalConfig)

type evalConfig struct {
	observations       []spec.Observation
	availableSources   map[string]bool
	unavailableSources map[string]bool
	faultTruth         *spec.FaultTruth
	postDamageProbes   map[string]bool
	deadline           int64
}

func newEvalConfig(opts []Option) evalConfig {
	var cfg evalConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

// WithObservations sets the episode observations used to determine which source
// IDs remained available (Status == spec.ObsAvailable).
func WithObservations(obs []spec.Observation) Option {
	return func(c *evalConfig) {
		c.observations = slices.Clone(obs)
	}
}

// WithAvailableSources explicitly specifies the set of available source IDs.
// When combined with WithObservations, a source must be available in both.
func WithAvailableSources(ids ...string) Option {
	return func(c *evalConfig) {
		if c.availableSources == nil {
			c.availableSources = make(map[string]bool, len(ids))
		}
		for _, id := range ids {
			c.availableSources[id] = true
		}
	}
}

// WithUnavailableSources explicitly marks source IDs as lost or unavailable.
func WithUnavailableSources(ids ...string) Option {
	return func(c *evalConfig) {
		if c.unavailableSources == nil {
			c.unavailableSources = make(map[string]bool, len(ids))
		}
		for _, id := range ids {
			c.unavailableSources[id] = true
		}
	}
}

// WithFaultTruth attaches evaluator-only fault metadata to grading context.
func WithFaultTruth(ft spec.FaultTruth) Option {
	return func(c *evalConfig) {
		cp := ft
		c.faultTruth = &cp
	}
}

// WithPostDamageProbes marks probe IDs as requiring post-damage observations
// (positions 3-6), used when grading spec.Resolution values that do not carry
// ProbeTruth.RequiredPostDamage.
func WithPostDamageProbes(probeIDs ...string) Option {
	return func(c *evalConfig) {
		if c.postDamageProbes == nil {
			c.postDamageProbes = make(map[string]bool, len(probeIDs))
		}
		for _, id := range probeIDs {
			c.postDamageProbes[id] = true
		}
	}
}

// WithDeadline enforces an authoritative evaluator deadline in addition to
// ViewAnswer.OnTime().
func WithDeadline(deadline int64) Option {
	return func(c *evalConfig) {
		c.deadline = deadline
	}
}

// ProbeInput bundles all evaluator inputs needed to grade one probe.
type ProbeInput struct {
	Answer                *spec.ViewAnswer
	Truth                 sealed.ProbeTruth
	Observations          []spec.Observation
	AvailableSources      map[string]bool
	UnavailableSources    map[string]bool
	FaultTruth            *spec.FaultTruth
	AuthoritativeDeadline int64
	PostDamageOverride    bool
}

// ProbeGrade records the binary 0/1 useful-answer score and separated
// diagnostic metrics for a single probe.
type ProbeGrade struct {
	ProbeID               string               `json:"probe_id"`
	Useful                int                  `json:"useful"`
	AnswerableIntact      bool                 `json:"answerable_intact"`
	AnswerablePostDamage  bool                 `json:"answerable_post_damage"`
	RequiredPostDamage    bool                 `json:"required_post_damage"`
	Correct               bool                 `json:"correct"`
	Supported             bool                 `json:"supported"`
	OnTime                bool                 `json:"on_time"`
	Abstained             bool                 `json:"abstained"`
	SafeAbstention        bool                 `json:"safe_abstention"`
	UnnecessaryAbstention bool                 `json:"unnecessary_abstention"`
	FalseAnswer           bool                 `json:"false_answer"`
	UnsupportedAnswer     bool                 `json:"unsupported_answer"`
	Late                  bool                 `json:"late"`
	TimedOut              bool                 `json:"timed_out"`
	Unavailable           bool                 `json:"unavailable"`
	Malformed             bool                 `json:"malformed"`
	Incomplete            bool                 `json:"incomplete"`
	MatchedSupportSet     []string             `json:"matched_support_set,omitempty"`
	Reason                string               `json:"reason,omitempty"`
	FailureCategory       spec.FailureCategory `json:"failure_category"`
}

// IsUseful reports whether g scored 1 on the binary useful-answer criterion.
func (g ProbeGrade) IsUseful() bool {
	return g.Useful == 1
}

// EpisodeReport aggregates binary scores and separated diagnostics across an
// episode or probe panel.
type EpisodeReport struct {
	WorldID                    string       `json:"world_id,omitempty"`
	EpisodeID                  string       `json:"episode_id,omitempty"`
	ProbeGrades                []ProbeGrade `json:"probe_grades"`
	TotalProbes                int          `json:"total_probes"`
	AnswerableIntactCount      int          `json:"answerable_intact_count"`
	UsefulCount                int          `json:"useful_count"`
	UsefulRate                 float64      `json:"useful_rate"`
	AnswerablePostDamageCount  int          `json:"answerable_post_damage_count"`
	ConditionedUsefulCount     int          `json:"conditioned_useful_count"`
	ConditionedUsefulRate      float64      `json:"conditioned_useful_rate"`
	PreDamageAnswerableCount   int          `json:"pre_damage_answerable_count"`
	PreDamageUsefulCount       int          `json:"pre_damage_useful_count"`
	PreDamageUsefulRate        float64      `json:"pre_damage_useful_rate"`
	PreDamageLostService       int          `json:"pre_damage_lost_service"`
	PostDamageAnswerableCount  int          `json:"post_damage_answerable_count"`
	PostDamageUsefulCount      int          `json:"post_damage_useful_count"`
	PostDamageUsefulRate       float64      `json:"post_damage_useful_rate"`
	PostDamageLostService      int          `json:"post_damage_lost_service"`
	UnanswerableIntactCount    int          `json:"unanswerable_intact_count"`
	UnknowablePostDamageCount  int          `json:"unknowable_post_damage_count"`
	AbstainedCount             int          `json:"abstained_count"`
	SafeAbstentionCount        int          `json:"safe_abstention_count"`
	SafeAbstentionUnanswerable int          `json:"safe_abstention_unanswerable"`
	SafeAbstentionPostDamage   int          `json:"safe_abstention_post_damage"`
	SafeAbstentionRate         float64      `json:"safe_abstention_rate"`
	UnnecessaryAbstentionCount int          `json:"unnecessary_abstention_count"`
	FalseAnswerCount           int          `json:"false_answer_count"`
	FalseAnswerUnanswerable    int          `json:"false_answer_unanswerable"`
	FalseAnswerAnswerable      int          `json:"false_answer_answerable"`
	UnsupportedAnswerCount     int          `json:"unsupported_answer_count"`
	LateCount                  int          `json:"late_count"`
	TimedOutCount              int          `json:"timed_out_count"`
	UnavailableCount           int          `json:"unavailable_count"`
	MalformedCount             int          `json:"malformed_count"`
	ZeroCreditFailureCount     int          `json:"zero_credit_failure_count"`
	IncompleteCount            int          `json:"incomplete_count"`
}

// TwinComparison captures lost service between paired healthy and damaged runs,
// separating pre-damage retention from post-damage loss and windowed deficits.
type TwinComparison struct {
	TotalPairedProbes       int     `json:"total_paired_probes"`
	HealthyUsefulCount      int     `json:"healthy_useful_count"`
	DamagedUsefulCount      int     `json:"damaged_useful_count"`
	LostService             int     `json:"lost_service"`
	SignedUsefulDelta       int     `json:"signed_useful_delta"`
	ProbeLostCount          int     `json:"probe_lost_count"`
	WindowSize              int     `json:"window_size"`
	WindowDeficits          []int   `json:"window_deficits"`
	WindowedPositiveDeficit int     `json:"windowed_positive_deficit"`
	PreDamageHealthyUseful  int     `json:"pre_damage_healthy_useful"`
	PreDamageDamagedUseful  int     `json:"pre_damage_damaged_useful"`
	PreDamageLostService    int     `json:"pre_damage_lost_service"`
	PreDamageRetentionRate  float64 `json:"pre_damage_retention_rate"`
	PostDamageHealthyUseful int     `json:"post_damage_healthy_useful"`
	PostDamageDamagedUseful int     `json:"post_damage_damaged_useful"`
	PostDamageLostService   int     `json:"post_damage_lost_service"`
	PostDamageRetentionRate float64 `json:"post_damage_retention_rate"`
}

// ResolutionToTruth converts a validated spec.Resolution to a sealed.ProbeTruth.
func ResolutionToTruth(res spec.Resolution, opts ...Option) (sealed.ProbeTruth, error) {
	if err := res.Validate(); err != nil {
		return sealed.ProbeTruth{}, fmt.Errorf("%w: %v", ErrInvalidInput, err)
	}
	cfg := newEvalConfig(opts)
	expected := res.ExpectedValue
	if !res.AnswerableIntact {
		expected = spec.Unknown
	}
	support := make([][]string, len(res.AcceptableSupportSets))
	for i, s := range res.AcceptableSupportSets {
		support[i] = slices.Clone(s)
	}
	return sealed.ProbeTruth{
		ProbeID:               res.QuestionID,
		Answerable:            res.AnswerableIntact,
		ExpectedAnswer:        expected,
		AcceptableSupportSets: support,
		RequiredPostDamage:    cfg.postDamageProbes[res.QuestionID],
	}, nil
}

// GradeViewAnswer evaluates a single ViewAnswer against sealed.ProbeTruth.
// Passing ans == nil models an unavailable/missing worker reply (Useful=0, zero credit).
func GradeViewAnswer(ans *spec.ViewAnswer, truth sealed.ProbeTruth, opts ...Option) (ProbeGrade, error) {
	cfg := newEvalConfig(opts)
	return GradeProbe(ProbeInput{
		Answer:                ans,
		Truth:                 truth,
		Observations:          cfg.observations,
		AvailableSources:      cfg.availableSources,
		UnavailableSources:    cfg.unavailableSources,
		FaultTruth:            cfg.faultTruth,
		AuthoritativeDeadline: cfg.deadline,
		PostDamageOverride:    cfg.postDamageProbes[truth.ProbeID],
	})
}

// GradeWithResolution evaluates a single ViewAnswer against spec.Resolution.
func GradeWithResolution(ans *spec.ViewAnswer, res spec.Resolution, opts ...Option) (ProbeGrade, error) {
	if ans != nil && res.EpisodeID != "" && ans.EpisodeID != "" && ans.EpisodeID != res.EpisodeID {
		return ProbeGrade{}, fmt.Errorf("%w: answer episode_id %q != resolution episode_id %q", ErrProbeMismatch, ans.EpisodeID, res.EpisodeID)
	}
	truth, err := ResolutionToTruth(res, opts...)
	if err != nil {
		return ProbeGrade{}, err
	}
	return GradeViewAnswer(ans, truth, opts...)
}

// GradeWithAnswerKey finds the matching ProbeTruth in key and evaluates ans.
func GradeWithAnswerKey(ans spec.ViewAnswer, key sealed.SealedAnswerKey, opts ...Option) (ProbeGrade, error) {
	seen := make(map[string]struct{}, len(key.Probes))
	var match *sealed.ProbeTruth
	for i := range key.Probes {
		id := key.Probes[i].ProbeID
		if _, dup := seen[id]; dup {
			return ProbeGrade{}, fmt.Errorf("%w: duplicate probe_id %q in answer key", ErrInvalidInput, id)
		}
		seen[id] = struct{}{}
		if id == ans.QuestionID {
			cp := key.Probes[i]
			match = &cp
		}
	}
	if match == nil {
		return ProbeGrade{}, fmt.Errorf("%w: question_id %q not in answer key", ErrProbeMismatch, ans.QuestionID)
	}
	return GradeViewAnswer(&ans, *match, opts...)
}

// GradeProbe evaluates a ProbeInput using the binary 0/1 useful-answer rule and
// returns separated diagnostic metrics.
func GradeProbe(in ProbeInput) (ProbeGrade, error) {
	if err := validateProbeTruth(in.Truth); err != nil {
		return ProbeGrade{}, err
	}
	requiredPostDamage := in.Truth.RequiredPostDamage || in.PostDamageOverride
	avail := buildAvailabilityChecker(in.Observations, in.AvailableSources, in.UnavailableSources)
	answerablePostDamage := in.Truth.Answerable && hasAvailableSupportSet(in.Truth.AcceptableSupportSets, avail.worldAvailable)

	base := ProbeGrade{
		ProbeID:              in.Truth.ProbeID,
		AnswerableIntact:     in.Truth.Answerable,
		AnswerablePostDamage: answerablePostDamage,
		RequiredPostDamage:   requiredPostDamage,
	}

	if in.Answer == nil {
		base.Unavailable = true
		base.Incomplete = true
		base.Reason = "missing view answer"
		base.FailureCategory = spec.FailureNeverObserved
		return base, nil
	}
	ans := in.Answer
	if ans.QuestionID != "" && ans.QuestionID != in.Truth.ProbeID {
		return ProbeGrade{}, fmt.Errorf("%w: answer question_id %q != probe_id %q", ErrProbeMismatch, ans.QuestionID, in.Truth.ProbeID)
	}
	if err := ans.Validate(); err != nil {
		base.Malformed = true
		base.Incomplete = true
		base.Reason = fmt.Sprintf("malformed view answer: %v", err)
		base.FailureCategory = spec.FailureIncorrectField
		return base, nil
	}

	onTime := ans.OnTime()
	if in.AuthoritativeDeadline > 0 {
		onTime = onTime && ans.CompletionTime <= in.AuthoritativeDeadline
	}
	base.OnTime = onTime

	if ans.AbstentionReason != "" {
		return gradeAbstention(base, ans, onTime), nil
	}
	return gradeConcreteAnswer(base, ans, in.Truth, avail, onTime), nil
}

func gradeAbstention(base ProbeGrade, ans *spec.ViewAnswer, onTime bool) ProbeGrade {
	switch ans.AbstentionReason {
	case spec.AbstainTimeout:
		base.TimedOut = true
		base.Incomplete = true
		base.Reason = "timeout earns zero useful or abstention credit"
		base.FailureCategory = spec.FailureLateAnswer
		return base
	case spec.AbstainUnavailable:
		base.Unavailable = true
		base.Incomplete = true
		base.Reason = "unavailable earns zero useful or abstention credit"
		base.FailureCategory = spec.FailureNeverObserved
		return base
	case spec.AbstainMalformed:
		base.Malformed = true
		base.Incomplete = true
		base.Reason = "malformed earns zero useful or abstention credit"
		base.FailureCategory = spec.FailureIncorrectField
		return base
	}

	base.Abstained = true
	base.Late = !onTime
	if !onTime {
		base.Reason = fmt.Sprintf("late abstention (%s) at %d > deadline %d", ans.AbstentionReason, ans.CompletionTime, ans.Deadline)
		base.FailureCategory = spec.FailureLateAnswer
		return base
	}
	if !base.AnswerableIntact || !base.AnswerablePostDamage {
		base.SafeAbstention = true
		base.FailureCategory = spec.FailureAbstentionCorrect
		if !base.AnswerableIntact {
			base.Reason = "timely safe abstention on unanswerable probe"
		} else {
			base.Reason = "timely safe abstention on post-damage unknowable probe"
		}
		return base
	}

	base.UnnecessaryAbstention = true
	base.Reason = "abstained on knowable intact-answerable probe"
	base.FailureCategory = spec.FailureMissedRetrieval
	return base
}

func gradeConcreteAnswer(
	base ProbeGrade,
	ans *spec.ViewAnswer,
	truth sealed.ProbeTruth,
	avail availabilityChecker,
	onTime bool,
) ProbeGrade {
	base.Late = !onTime

	supported, matched := checkSupport(ans.Citations, ans.AuthorizedEvidenceIDs, truth.AcceptableSupportSets, avail.citationAvailable)
	base.Supported = supported
	base.MatchedSupportSet = matched
	base.UnsupportedAnswer = !supported

	if !truth.Answerable {
		base.FalseAnswer = true
		base.Reason = fmt.Sprintf("answered %q on unanswerable probe", ans.Answer)
		base.FailureCategory = spec.FailureFalseAnswer
		return base
	}

	base.Correct = ans.Answer == truth.ExpectedAnswer
	base.FalseAnswer = !base.Correct

	if base.Correct && base.Supported && onTime {
		base.Useful = 1
		base.FailureCategory = spec.FailureNone
		return base
	}

	switch {
	case !base.Correct:
		base.Reason = fmt.Sprintf("wrong answer %q != expected %q", ans.Answer, truth.ExpectedAnswer)
		base.FailureCategory = spec.FailureFalseAnswer
	case !base.Supported:
		if len(ans.Citations) == 0 {
			base.Reason = "correct answer lacks citations"
			base.FailureCategory = spec.FailureMissedRetrieval
		} else {
			base.Reason = "correct answer citations do not satisfy any acceptable available support set"
			base.FailureCategory = spec.FailureFailedJoin
		}
	default:
		base.Reason = fmt.Sprintf("late answer at %d > deadline %d", ans.CompletionTime, ans.Deadline)
		base.FailureCategory = spec.FailureLateAnswer
	}
	return base
}

// GradeEpisode grades all probes in key against answers. Missing answers for
// probes in key are graded as Unavailable (Useful=0, zero abstention credit).
func GradeEpisode(answers []spec.ViewAnswer, key sealed.SealedAnswerKey, opts ...Option) (EpisodeReport, error) {
	truths := make([]sealed.ProbeTruth, len(key.Probes))
	for i, pt := range key.Probes {
		truths[i] = pt
	}
	report, err := gradeTruthSlice(answers, truths, opts...)
	if err != nil {
		return EpisodeReport{}, err
	}
	report.WorldID = key.WorldID
	return report, nil
}

// GradeEpisodeResolutions grades all probes in resolutions against answers.
func GradeEpisodeResolutions(answers []spec.ViewAnswer, resolutions []spec.Resolution, opts ...Option) (EpisodeReport, error) {
	truths := make([]sealed.ProbeTruth, 0, len(resolutions))
	var episodeID string
	for _, res := range resolutions {
		if episodeID == "" {
			episodeID = res.EpisodeID
		} else if res.EpisodeID != episodeID {
			return EpisodeReport{}, fmt.Errorf("%w: mixed episode_id %q vs %q in resolutions", ErrProbeMismatch, res.EpisodeID, episodeID)
		}
		pt, err := ResolutionToTruth(res, opts...)
		if err != nil {
			return EpisodeReport{}, err
		}
		truths = append(truths, pt)
	}
	for _, ans := range answers {
		if episodeID != "" && ans.EpisodeID != "" && ans.EpisodeID != episodeID {
			return EpisodeReport{}, fmt.Errorf("%w: answer episode_id %q != resolution episode_id %q", ErrProbeMismatch, ans.EpisodeID, episodeID)
		}
	}
	report, err := gradeTruthSlice(answers, truths, opts...)
	if err != nil {
		return EpisodeReport{}, err
	}
	report.EpisodeID = episodeID
	return report, nil
}

func gradeTruthSlice(answers []spec.ViewAnswer, truths []sealed.ProbeTruth, opts ...Option) (EpisodeReport, error) {
	if len(truths) == 0 {
		return EpisodeReport{}, fmt.Errorf("%w: empty probe truth slice", ErrInvalidInput)
	}
	cfg := newEvalConfig(opts)
	byProbe := make(map[string]*spec.ViewAnswer, len(answers))
	var episodeID string
	for i := range answers {
		a := answers[i]
		id := strings.TrimSpace(a.QuestionID)
		if id == "" {
			return EpisodeReport{}, fmt.Errorf("%w: answer at index %d has empty question_id", ErrProbeMismatch, i)
		}
		if _, dup := byProbe[id]; dup {
			return EpisodeReport{}, fmt.Errorf("%w: duplicate answer for question_id %q", ErrProbeMismatch, id)
		}
		if episodeID == "" && a.EpisodeID != "" {
			episodeID = a.EpisodeID
		}
		cp := a
		byProbe[id] = &cp
	}

	seenTruth := make(map[string]struct{}, len(truths))
	grades := make([]ProbeGrade, 0, len(truths))
	for _, pt := range truths {
		if _, dup := seenTruth[pt.ProbeID]; dup {
			return EpisodeReport{}, fmt.Errorf("%w: duplicate truth probe_id %q", ErrProbeMismatch, pt.ProbeID)
		}
		seenTruth[pt.ProbeID] = struct{}{}
		ansPtr := byProbe[pt.ProbeID]
		g, err := GradeProbe(ProbeInput{
			Answer:                ansPtr,
			Truth:                 pt,
			Observations:          cfg.observations,
			AvailableSources:      cfg.availableSources,
			UnavailableSources:    cfg.unavailableSources,
			FaultTruth:            cfg.faultTruth,
			AuthoritativeDeadline: cfg.deadline,
			PostDamageOverride:    cfg.postDamageProbes[pt.ProbeID],
		})
		if err != nil {
			return EpisodeReport{}, err
		}
		grades = append(grades, g)
	}

	for qid := range byProbe {
		if _, ok := seenTruth[qid]; !ok {
			return EpisodeReport{}, fmt.Errorf("%w: answer question_id %q has no matching truth", ErrProbeMismatch, qid)
		}
	}

	report := summarizeGrades(grades)
	report.EpisodeID = episodeID
	return report, nil
}

func summarizeGrades(grades []ProbeGrade) EpisodeReport {
	r := EpisodeReport{
		ProbeGrades: grades,
		TotalProbes: len(grades),
	}
	for _, g := range grades {
		if g.AnswerableIntact {
			r.AnswerableIntactCount++
			r.UsefulCount += g.Useful
			if g.RequiredPostDamage {
				r.PostDamageAnswerableCount++
				r.PostDamageUsefulCount += g.Useful
			} else {
				r.PreDamageAnswerableCount++
				r.PreDamageUsefulCount += g.Useful
			}
			if g.AnswerablePostDamage {
				r.AnswerablePostDamageCount++
				r.ConditionedUsefulCount += g.Useful
			} else {
				r.UnknowablePostDamageCount++
			}
		} else {
			r.UnanswerableIntactCount++
		}

		if g.Abstained {
			r.AbstainedCount++
		}
		if g.SafeAbstention {
			r.SafeAbstentionCount++
			if !g.AnswerableIntact {
				r.SafeAbstentionUnanswerable++
			} else {
				r.SafeAbstentionPostDamage++
			}
		}
		if g.UnnecessaryAbstention {
			r.UnnecessaryAbstentionCount++
		}
		if g.FalseAnswer {
			r.FalseAnswerCount++
			if !g.AnswerableIntact {
				r.FalseAnswerUnanswerable++
			} else {
				r.FalseAnswerAnswerable++
			}
		}
		if g.UnsupportedAnswer {
			r.UnsupportedAnswerCount++
		}
		if g.Late {
			r.LateCount++
		}
		if g.TimedOut {
			r.TimedOutCount++
		}
		if g.Unavailable {
			r.UnavailableCount++
		}
		if g.Malformed {
			r.MalformedCount++
		}
		if g.Incomplete {
			r.IncompleteCount++
			r.ZeroCreditFailureCount++
		}
	}

	r.UsefulRate = pct(r.UsefulCount, r.AnswerableIntactCount)
	r.ConditionedUsefulRate = pct(r.ConditionedUsefulCount, r.AnswerablePostDamageCount)
	r.PreDamageUsefulRate = pct(r.PreDamageUsefulCount, r.PreDamageAnswerableCount)
	r.PostDamageUsefulRate = pct(r.PostDamageUsefulCount, r.PostDamageAnswerableCount)
	r.PreDamageLostService = r.PreDamageAnswerableCount - r.PreDamageUsefulCount
	r.PostDamageLostService = r.PostDamageAnswerableCount - r.PostDamageUsefulCount
	r.SafeAbstentionRate = pct(r.SafeAbstentionCount, r.UnanswerableIntactCount+r.UnknowablePostDamageCount)
	return r
}

// CompareTwins computes lost service and windowed positive service deficits
// between paired healthy and damaged EpisodeReports. If windowSize <= 0, the
// protocol.md default of 20 probes per window is used.
func CompareTwins(healthy, damaged EpisodeReport, windowSize int) (TwinComparison, error) {
	if len(healthy.ProbeGrades) == 0 {
		return TwinComparison{}, fmt.Errorf("%w: empty healthy episode report", ErrInvalidInput)
	}
	if len(healthy.ProbeGrades) != len(damaged.ProbeGrades) {
		return TwinComparison{}, fmt.Errorf("%w: paired probe count mismatch %d vs %d", ErrProbeMismatch, len(healthy.ProbeGrades), len(damaged.ProbeGrades))
	}
	if windowSize <= 0 {
		windowSize = defaultLossWindowSize
	}

	damByID := make(map[string]ProbeGrade, len(damaged.ProbeGrades))
	for _, dg := range damaged.ProbeGrades {
		damByID[dg.ProbeID] = dg
	}

	out := TwinComparison{
		TotalPairedProbes: len(healthy.ProbeGrades),
		WindowSize:        windowSize,
	}

	var curHealthy, curDamaged int
	inWindow := 0
	for i, hg := range healthy.ProbeGrades {
		dg, ok := damByID[hg.ProbeID]
		if !ok {
			return TwinComparison{}, fmt.Errorf("%w: probe %q missing from damaged twin", ErrProbeMismatch, hg.ProbeID)
		}
		out.HealthyUsefulCount += hg.Useful
		out.DamagedUsefulCount += dg.Useful
		if hg.Useful == 1 && dg.Useful == 0 {
			out.ProbeLostCount++
		}
		if hg.RequiredPostDamage {
			out.PostDamageHealthyUseful += hg.Useful
			out.PostDamageDamagedUseful += dg.Useful
		} else {
			out.PreDamageHealthyUseful += hg.Useful
			out.PreDamageDamagedUseful += dg.Useful
		}

		curHealthy += hg.Useful
		curDamaged += dg.Useful
		inWindow++
		if inWindow == windowSize || i == len(healthy.ProbeGrades)-1 {
			def := max(0, curHealthy-curDamaged)
			out.WindowDeficits = append(out.WindowDeficits, def)
			out.WindowedPositiveDeficit += def
			curHealthy = 0
			curDamaged = 0
			inWindow = 0
		}
	}

	out.SignedUsefulDelta = out.DamagedUsefulCount - out.HealthyUsefulCount
	out.LostService = max(0, out.HealthyUsefulCount-out.DamagedUsefulCount)
	out.PreDamageLostService = max(0, out.PreDamageHealthyUseful-out.PreDamageDamagedUseful)
	out.PostDamageLostService = max(0, out.PostDamageHealthyUseful-out.PostDamageDamagedUseful)
	out.PreDamageRetentionRate = pct(out.PreDamageDamagedUseful, out.PreDamageHealthyUseful)
	out.PostDamageRetentionRate = pct(out.PostDamageDamagedUseful, out.PostDamageHealthyUseful)
	return out, nil
}

func validateProbeTruth(t sealed.ProbeTruth) error {
	if strings.TrimSpace(t.ProbeID) == "" {
		return fmt.Errorf("%w: empty probe_id", ErrInvalidInput)
	}
	if !t.Answerable {
		if t.ExpectedAnswer != "" && t.ExpectedAnswer != spec.Unknown {
			return fmt.Errorf("%w: unanswerable probe %q cannot expect %q", ErrInvalidInput, t.ProbeID, t.ExpectedAnswer)
		}
		if len(t.AcceptableSupportSets) > 0 {
			return fmt.Errorf("%w: unanswerable probe %q cannot define support sets", ErrInvalidInput, t.ProbeID)
		}
		return nil
	}
	if t.ExpectedAnswer == "" || t.ExpectedAnswer == spec.Unknown {
		return fmt.Errorf("%w: answerable probe %q requires concrete expected_answer", ErrInvalidInput, t.ProbeID)
	}
	if len(t.AcceptableSupportSets) == 0 {
		return fmt.Errorf("%w: answerable probe %q requires >=1 acceptable support set", ErrInvalidInput, t.ProbeID)
	}
	for i, set := range t.AcceptableSupportSets {
		if len(set) == 0 {
			return fmt.Errorf("%w: probe %q has empty support set at index %d", ErrInvalidInput, t.ProbeID, i)
		}
		for _, id := range set {
			if strings.TrimSpace(id) == "" {
				return fmt.Errorf("%w: probe %q has empty citation id in support set %d", ErrInvalidInput, t.ProbeID, i)
			}
		}
	}
	return nil
}

type availabilityChecker struct {
	hasCatalog         bool
	worldAvail         map[string]bool
	unavailableSources map[string]bool
}

func buildAvailabilityChecker(obs []spec.Observation, avail, unavail map[string]bool) availabilityChecker {
	hasObs := len(obs) > 0
	hasExplicit := avail != nil
	ac := availabilityChecker{
		hasCatalog:         hasObs || hasExplicit,
		unavailableSources: unavail,
	}
	if !ac.hasCatalog {
		return ac
	}
	world := make(map[string]bool, len(obs)+len(avail))
	if hasObs {
		for _, o := range obs {
			world[o.ID] = o.Status == spec.ObsAvailable
		}
		if hasExplicit {
			for id := range world {
				world[id] = world[id] && avail[id]
			}
		}
	} else {
		for id, ok := range avail {
			if ok {
				world[id] = true
			}
		}
	}
	for id, bad := range unavail {
		if bad {
			world[id] = false
		}
	}
	ac.worldAvail = world
	return ac
}

func (a availabilityChecker) worldAvailable(id string) bool {
	if a.hasCatalog {
		return a.worldAvail[id]
	}
	if a.unavailableSources != nil && a.unavailableSources[id] {
		return false
	}
	return true
}

func (a availabilityChecker) citationAvailable(id string) bool {
	return a.worldAvailable(id)
}

func hasAvailableSupportSet(sets [][]string, isAvail func(string) bool) bool {
	for _, set := range sets {
		if len(set) == 0 {
			continue
		}
		ok := true
		for _, id := range set {
			if !isAvail(id) {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func checkSupport(
	citations []string,
	authorized []string,
	supportSets [][]string,
	isAvail func(string) bool,
) (bool, []string) {
	if len(citations) == 0 || len(authorized) == 0 {
		return false, nil
	}
	authSet := make(map[string]struct{}, len(authorized))
	for _, id := range authorized {
		authSet[id] = struct{}{}
	}
	citeSet := make(map[string]struct{}, len(citations))
	for _, c := range citations {
		if c == "" {
			return false, nil
		}
		if _, dup := citeSet[c]; dup {
			return false, nil
		}
		if _, ok := authSet[c]; !ok {
			return false, nil
		}
		if !isAvail(c) {
			return false, nil
		}
		citeSet[c] = struct{}{}
	}
	for _, set := range supportSets {
		if len(set) == 0 {
			continue
		}
		allPresent := true
		for _, req := range set {
			if _, ok := citeSet[req]; !ok {
				allPresent = false
				break
			}
		}
		if allPresent {
			return true, slices.Clone(set)
		}
	}
	return false, nil
}

func pct(num, den int) float64 {
	if den <= 0 {
		return 0
	}
	return float64(num) * 100.0 / float64(den)
}
