package catalog

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// AuditConfig configures on-disk L0 invariant verification.
type AuditConfig struct {
	RepoRoot            string
	MaxFastHashBytes    int64
	RequiredNegativeIDs []string
}

// DefaultRequiredNegativeIDs enumerates every negative, inconclusive,
// counterexample, harm, tie, and block outcome that must be retained verbatim
// in the catalog without cherry-picking.
func DefaultRequiredNegativeIDs() []string {
	return []string{
		"matrix21_dnlc_negative_surplus",
		"matrix21_damage_advantage_negative",
		"matrix21_worth_advancing_false",
		"matrix21_copied_obs_clean_drop",
		"baselines_placebo_moving_cup_zero",
		"baselines_placebo_synth_zero",
		"baselines_mismatch_moving_cup_harm",
		"baselines_mismatch_synth_harm",
		"baselines_copied_obs_harm",
		"baselines_shuffled_history_harm",
		"baselines_explicit_horiz_overall_drop",
		"baselines_empty_memory_zero",
		"capacity_shared_vision_svc_counterexample",
		"capacity_hub_congestion_failure",
		"capacity_bridge_congestion_failure",
		"capacity_multi_blocker_failure",
		"trefoil18_central_hub_spof",
		"trefoil18_connected_zero_evidence",
		"memoria_k4_zero_claim_ties",
		"memoria_random_edit_harm",
		"memoria_shrinkage_floor_breach",
		"memoria_raw_facts_stale_fallback",
		"visual_local_gguf_conflict",
		"visual_live_probe_blocked",
		"scenes_lc_private_inconclusive",
		"scenes_colocated_single_source_zero_gain",
		"scenes_cx_l_to_c_depth_offline",
		"scenes_cx_common_source_outage",
		"scenes_cx_correlated_systematic_bias",
		"scenes_cx_ambiguous_reflection",
		"vinyl_optical_only_shifted_camera_drop",
		"vinyl_stored_score_silent_hallucination",
		"vinyl_stored_score_wrong_record_harm",
		"vinyl_stored_score_speed_desync",
		"runtime_stale_replica_unfenced_harm",
		"runtime_rt_domain_shift_prior_inversion",
		"runtime_rt_stale_replica_unfenced_drift",
		"runtime_rt_schema_version_skew_fallback",
		"runtime_rt_correlated_cluster_quorum_loss",
		"runtime_rt_overconfident_noise_amplification",
	}
}

// SHA256EntryResult records one checked entry inside a SHA256SUMS manifest.
type SHA256EntryResult struct {
	ManifestPath string
	RelTarget    string
	ExpectedHex  string
	ActualHex    string
	SizeBytes    int64
	Hashed       bool
	Err          string
}

// SHA256CheckReport summarizes verifying a single SHA256SUMS manifest file.
type SHA256CheckReport struct {
	ManifestPath string
	Entries      []SHA256EntryResult
	HashedCount  int
	SkippedCount int
	SkippedPaths []string
	Failures     []string
}

// RunL0Audit verifies all on-disk L0 invariants across lab/resilience and
// enforces catalog-level negative-preservation and execution-mode guardrails.
func RunL0Audit(cat *EvidenceCatalog, cfg AuditConfig) (L0InvariantAudit, error) {
	return runL0Audit(cat, cfg, nil)
}

func runL0Audit(cat *EvidenceCatalog, cfg AuditConfig, prechecked map[string]SHA256CheckReport) (L0InvariantAudit, error) {
	if cat == nil {
		return L0InvariantAudit{}, fmt.Errorf("%w: nil catalog", ErrAuditFailed)
	}
	repoRoot, err := ResolveRepoRoot(cfg.RepoRoot)
	if err != nil {
		return L0InvariantAudit{}, err
	}
	resilienceDir := filepath.Join(repoRoot, "lab", "resilience")

	maxHashBytes := cfg.MaxFastHashBytes

	audit := L0InvariantAudit{
		ResilienceRoot: "lab/resilience",
		ModeCounts:     make(map[string]int),
		OutcomeCounts:  make(map[string]int),
	}

	// 1. AST import-blinding verification via sealed.CheckDir.
	violations, err := sealed.CheckDir(resilienceDir)
	if err != nil {
		return audit, fmt.Errorf("%w: sealed.CheckDir: %v", ErrAuditFailed, err)
	}
	audit.ASTViolations = len(violations)
	audit.ASTBlindingPassed = len(violations) == 0
	for _, v := range violations {
		audit.ASTViolationDetails = append(audit.ASTViolationDetails, v.String())
	}

	// 2. Zero .py files and zero global math/rand (v1 or v2) across cogitamus/lab/resilience
	// and any sibling Catena resilience trees present on disk.
	pyFiles, randFiles, scannedTrees, err := scanCrossRepoResiliencePurity(repoRoot, resilienceDir)
	if err != nil {
		return audit, fmt.Errorf("%w: workspace scan: %v", ErrAuditFailed, err)
	}
	audit.CrossRepoResilienceTrees = scannedTrees
	audit.PythonFilesFound = len(pyFiles)
	audit.PythonFiles = pyFiles
	audit.GlobalMathRandFilesFound = len(randFiles)
	audit.GlobalMathRandFiles = randFiles

	// 3. Verify spec/manifest.json and historical/testdata/MANIFEST.json.
	if err := spec.VerifyRepoManifests(repoRoot); err != nil {
		return audit, fmt.Errorf("%w: VerifyRepoManifests: %v", ErrAuditFailed, err)
	}
	specDigest, err := spec.DefaultManifest().Digest()
	if err != nil {
		return audit, fmt.Errorf("%w: manifest digest: %v", ErrAuditFailed, err)
	}
	audit.SpecManifestVerified = true
	audit.SpecManifestDigest = specDigest
	audit.HistoricalManifestSHA256 = spec.HistoricalManifestSHA256
	audit.HistoricalFileCount = spec.HistoricalFileCount

	// 4. Discover and verify all upstream SHA256SUMS under lab/resilience
	// (excluding catalog/results/SHA256SUMS which is generated as an output).
	manifests, err := discoverUpstreamSHA256Manifests(repoRoot, resilienceDir)
	if err != nil {
		return audit, fmt.Errorf("%w: discover SHA256SUMS: %v", ErrAuditFailed, err)
	}
	audit.SHA256ManifestsChecked = len(manifests)
	for _, mf := range manifests {
		var rep SHA256CheckReport
		var err error
		if cached, ok := prechecked[mf]; ok {
			rep = cached
		} else {
			rep, err = VerifySHA256SUMSFile(repoRoot, mf, maxHashBytes)
			if err != nil {
				audit.SHA256Failures = append(audit.SHA256Failures, fmt.Sprintf("%s: %v", mf, err))
				continue
			}
		}
		audit.SHA256EntriesTotal += len(rep.Entries)
		audit.SHA256FilesHashed += rep.HashedCount
		audit.SHA256FilesStatSkipped += rep.SkippedCount
		audit.SHA256SkippedPaths = append(audit.SHA256SkippedPaths, rep.SkippedPaths...)
		audit.SHA256Failures = append(audit.SHA256Failures, rep.Failures...)
	}
	slices.Sort(audit.SHA256SkippedPaths)
	slices.Sort(audit.SHA256Failures)

	// 5. Negative-result preservation and mode-label guardrails over cat.
	requiredNegs := cfg.RequiredNegativeIDs
	if len(requiredNegs) == 0 {
		requiredNegs = DefaultRequiredNegativeIDs()
	}
	evaluateCatalogGuardrails(cat, requiredNegs, &audit)

	audit.Passed = audit.ASTBlindingPassed &&
		audit.PythonFilesFound == 0 &&
		audit.GlobalMathRandFilesFound == 0 &&
		audit.SpecManifestVerified &&
		audit.SHA256ManifestsChecked > 0 &&
		len(audit.SHA256Failures) == 0 &&
		audit.NegativeRetentionComplete &&
		audit.ModeLabelGuardrailPassed

	if !audit.Passed {
		return audit, fmt.Errorf("%w: ast=%v py=%d rand=%d shaFailures=%v negComplete=%v missingNeg=%v modeOK=%v liveClaims=%v",
			ErrAuditFailed,
			audit.ASTBlindingPassed,
			audit.PythonFilesFound,
			audit.GlobalMathRandFilesFound,
			audit.SHA256Failures,
			audit.NegativeRetentionComplete,
			audit.MissingNegativeIDs,
			audit.ModeLabelGuardrailPassed,
			audit.UnrunLiveClaimsDetected,
		)
	}
	return audit, nil
}

func scanCrossRepoResiliencePurity(repoRoot, resilienceDir string) (pyFiles, randFiles, scannedTrees []string, err error) {
	type treeTarget struct {
		label string
		dir   string
	}
	targets := []treeTarget{{label: "cogitamus/lab/resilience", dir: resilienceDir}}
	parentDir := filepath.Dir(repoRoot)
	for _, sib := range []treeTarget{
		{label: "pgwire", dir: filepath.Join(parentDir, "pgwire")},
		{label: "memoria/engine/lab/resilience", dir: filepath.Join(parentDir, "memoria", "engine", "lab", "resilience")},
		{label: "nectere/experiments/resilience", dir: filepath.Join(parentDir, "nectere", "experiments", "resilience")},
	} {
		if info, statErr := os.Stat(sib.dir); statErr == nil && info.IsDir() {
			targets = append(targets, sib)
		}
	}

	for _, t := range targets {
		scannedTrees = append(scannedTrees, t.label)
		py, rnd, scanErr := scanPythonAndGlobalRand(t.dir)
		if scanErr != nil {
			return nil, nil, nil, fmt.Errorf("%s: %w", t.label, scanErr)
		}
		for _, p := range py {
			if t.label == "cogitamus/lab/resilience" {
				pyFiles = append(pyFiles, p)
			} else {
				pyFiles = append(pyFiles, t.label+"/"+p)
			}
		}
		for _, r := range rnd {
			if t.label == "cogitamus/lab/resilience" {
				randFiles = append(randFiles, r)
			} else {
				randFiles = append(randFiles, t.label+"/"+r)
			}
		}
	}
	slices.Sort(pyFiles)
	slices.Sort(randFiles)
	return pyFiles, randFiles, scannedTrees, nil
}

func scanPythonAndGlobalRand(resilienceDir string) (pyFiles, randFiles []string, err error) {
	fset := token.NewFileSet()
	err = filepath.WalkDir(resilienceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if d.IsDir() {
			if path != resilienceDir && (name == "vendor" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(resilienceDir, path)
		if relErr != nil {
			rel = path
		}
		relSlash := filepath.ToSlash(rel)

		if strings.HasSuffix(strings.ToLower(name), ".py") {
			pyFiles = append(pyFiles, relSlash)
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.Contains("/"+relSlash+"/", "/testdata/") {
			return nil
		}
		astFile, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			return fmt.Errorf("parse %s: %w", relSlash, parseErr)
		}
		var v2Idents []string
		hasGlobalRand := false
		for _, imp := range astFile.Imports {
			unq, unqErr := strconv.Unquote(imp.Path.Value)
			if unqErr != nil {
				return unqErr
			}
			if unq == "math/rand" {
				hasGlobalRand = true
				break
			}
			if unq == "math/rand/v2" {
				alias := "rand"
				if imp.Name != nil && imp.Name.Name != "" {
					alias = imp.Name.Name
				}
				if alias == "." {
					hasGlobalRand = true
					break
				}
				if alias != "_" {
					v2Idents = append(v2Idents, alias)
				}
			}
		}
		if !hasGlobalRand && len(v2Idents) > 0 {
			hasGlobalRand = usesGlobalMathRandV2(astFile, v2Idents)
		}
		if hasGlobalRand {
			randFiles = append(randFiles, relSlash)
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	slices.Sort(pyFiles)
	slices.Sort(randFiles)
	return pyFiles, randFiles, nil
}

func usesGlobalMathRandV2(astFile *ast.File, aliases []string) bool {
	aliasSet := make(map[string]struct{}, len(aliases))
	for _, a := range aliases {
		aliasSet[a] = struct{}{}
	}
	found := false
	ast.Inspect(astFile, func(n ast.Node) bool {
		if found {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if _, isRandPkg := aliasSet[id.Name]; !isRandPkg {
			return true
		}
		// Only deterministic local PRNG constructors/types are permitted on math/rand/v2.
		switch sel.Sel.Name {
		case "New", "NewPCG", "NewChaCha8", "Rand", "Source", "PCG", "ChaCha8":
			return true
		default:
			found = true
			return false
		}
	})
	return found
}

func discoverUpstreamSHA256Manifests(repoRoot, resilienceDir string) ([]string, error) {
	var manifests []string
	err := filepath.WalkDir(resilienceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != resilienceDir && (d.Name() == "vendor" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "SHA256SUMS" {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == "lab/resilience/catalog/results/SHA256SUMS" {
			return nil
		}
		manifests = append(manifests, relSlash)
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(manifests)
	return manifests, nil
}

// VerifySHA256SUMSFile parses and verifies a SHA256SUMS manifest relative to
// repoRoot. Files exceeding maxHashBytes (when maxHashBytes > 0) are stat- and
// format-verified without full-file reads so 445 MiB screen113.json never
// stalls fast-mode test runs.
func VerifySHA256SUMSFile(repoRoot, manifestRel string, maxHashBytes int64) (SHA256CheckReport, error) {
	absManifest := filepath.Join(repoRoot, filepath.FromSlash(manifestRel))
	raw, err := os.ReadFile(absManifest)
	if err != nil {
		return SHA256CheckReport{}, err
	}
	manifestDir := filepath.Dir(absManifest)
	rep := SHA256CheckReport{
		ManifestPath: filepath.ToSlash(manifestRel),
	}

	sc := bufio.NewScanner(strings.NewReader(string(raw)))
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		expectedHex, relTarget, ok := parseSHA256SumLine(line)
		if !ok || !spec.IsValidSHA256(expectedHex) {
			rep.Failures = append(rep.Failures, fmt.Sprintf("%s:%d malformed SHA256SUMS entry %q", rep.ManifestPath, lineNo, line))
			continue
		}
		cleanRel := filepath.Clean(filepath.FromSlash(relTarget))
		if filepath.IsAbs(cleanRel) || cleanRel == "." || strings.HasPrefix(cleanRel, "..") {
			rep.Failures = append(rep.Failures, fmt.Sprintf("%s:%d unsafe relative path %q", rep.ManifestPath, lineNo, relTarget))
			continue
		}
		targetAbs := filepath.Join(manifestDir, cleanRel)
		targetRelRepo, relErr := filepath.Rel(repoRoot, targetAbs)
		if relErr != nil {
			targetRelRepo = filepath.Join(filepath.Dir(manifestRel), relTarget)
		}
		targetRelRepo = filepath.ToSlash(targetRelRepo)

		info, statErr := os.Stat(targetAbs)
		if statErr != nil {
			rep.Failures = append(rep.Failures, fmt.Sprintf("%s: missing %s: %v", rep.ManifestPath, relTarget, statErr))
			continue
		}
		if !info.Mode().IsRegular() {
			rep.Failures = append(rep.Failures, fmt.Sprintf("%s: %s is not a regular file", rep.ManifestPath, relTarget))
			continue
		}

		entry := SHA256EntryResult{
			ManifestPath: rep.ManifestPath,
			RelTarget:    filepath.ToSlash(relTarget),
			ExpectedHex:  expectedHex,
			SizeBytes:    info.Size(),
		}

		if maxHashBytes > 0 && info.Size() > maxHashBytes {
			rep.SkippedCount++
			rep.SkippedPaths = append(rep.SkippedPaths, targetRelRepo)
			rep.Entries = append(rep.Entries, entry)
			continue
		}

		actualHex, hashErr := hashFileSHA256(targetAbs)
		if hashErr != nil {
			entry.Err = hashErr.Error()
			rep.Failures = append(rep.Failures, fmt.Sprintf("%s: hash %s: %v", rep.ManifestPath, relTarget, hashErr))
			rep.Entries = append(rep.Entries, entry)
			continue
		}
		entry.Hashed = true
		entry.ActualHex = actualHex
		rep.HashedCount++
		if actualHex != expectedHex {
			entry.Err = fmt.Sprintf("got %s != want %s", actualHex, expectedHex)
			rep.Failures = append(rep.Failures, fmt.Sprintf("%s: %s digest %s != %s", rep.ManifestPath, relTarget, actualHex, expectedHex))
		}
		rep.Entries = append(rep.Entries, entry)
	}
	if err := sc.Err(); err != nil {
		return SHA256CheckReport{}, err
	}
	if len(rep.Entries) == 0 && len(rep.Failures) == 0 {
		rep.Failures = append(rep.Failures, fmt.Sprintf("%s: empty SHA256SUMS manifest", rep.ManifestPath))
	}
	return rep, nil
}

// VerifyOutputChecksums checks lab/resilience/catalog/results/SHA256SUMS directly.
func VerifyOutputChecksums(repoRoot, resultsRelDir string) error {
	manifestRel := filepath.ToSlash(filepath.Join(resultsRelDir, "SHA256SUMS"))
	rep, err := VerifySHA256SUMSFile(repoRoot, manifestRel, 0)
	if err != nil {
		return fmt.Errorf("%w: verify output SHA256SUMS: %v", ErrAuditFailed, err)
	}
	if len(rep.Failures) > 0 {
		return fmt.Errorf("%w: output SHA256SUMS failures: %s", ErrAuditFailed, strings.Join(rep.Failures, "; "))
	}
	return nil
}

func evaluateCatalogGuardrails(cat *EvidenceCatalog, requiredNegs []string, audit *L0InvariantAudit) {
	byID := make(map[string]OutcomeEntry, len(cat.Outcomes))
	var liveClaims []string
	var hasLiveBlockedProbe bool

	for _, o := range cat.Outcomes {
		byID[o.ID] = o
		audit.OutcomeCounts[string(o.Kind)]++
		audit.ModeCounts[string(o.ExecutionMode)]++

		if !o.ExecutionMode.Valid() {
			liveClaims = append(liveClaims, fmt.Sprintf("invalid_mode:%s=%s", o.ID, o.ExecutionMode))
		}
		modeAttr := strings.ToLower(o.Attributes["model_execution_claim"])
		if modeAttr == "live-cpu-qwen3" || modeAttr == "live_trial" || modeAttr == "live-llm-completed" {
			liveClaims = append(liveClaims, fmt.Sprintf("unrun_live_claim:%s", o.ID))
		}
		if o.ID == "visual_live_probe_blocked" {
			hasLiveBlockedProbe = true
			if o.ExecutionMode != ExecLiveBlocked || o.Flags["reachable"] {
				liveClaims = append(liveClaims, "visual_live_probe_blocked_must_be_live_blocked_and_unreachable")
			}
		}
		if o.PackageID == "cogitamus-pkg08-12" && strings.HasPrefix(o.ID, "visual_") && o.ID != "visual_live_probe_blocked" {
			if o.ExecutionMode != ExecArchivedFixture {
				liveClaims = append(liveClaims, fmt.Sprintf("visual_entry_%s_must_be_archived_fixture_got_%s", o.ID, o.ExecutionMode))
			}
		}
		if o.PackageID == "cogitamus-pkg08-12" && strings.HasPrefix(o.ID, "scenes_") {
			if o.ExecutionMode != ExecDeterministicReader {
				liveClaims = append(liveClaims, fmt.Sprintf("scenes_entry_%s_must_be_deterministic_reader_got_%s", o.ID, o.ExecutionMode))
			}
		}
	}
	if !hasLiveBlockedProbe {
		liveClaims = append(liveClaims, "missing_visual_live_probe_blocked")
	}
	for _, ft := range cat.FailureTraces {
		if !ft.ExecutionMode.Valid() {
			liveClaims = append(liveClaims, fmt.Sprintf("invalid_trace_mode:%s=%s", ft.ID, ft.ExecutionMode))
		}
	}

	retained := 0
	var missing []string
	for _, reqID := range requiredNegs {
		entry, ok := byID[reqID]
		if !ok {
			missing = append(missing, reqID)
			continue
		}
		if !entry.PreservationRequired || entry.Kind == OutcomeWin {
			missing = append(missing, reqID+"(improper_classification)")
			continue
		}
		retained++
	}
	slices.Sort(missing)
	slices.Sort(liveClaims)

	audit.NegativeResultsRetained = retained
	audit.MissingNegativeIDs = missing
	audit.NegativeRetentionComplete = len(missing) == 0
	audit.UnrunLiveClaimsDetected = liveClaims
	audit.ModeLabelGuardrailPassed = len(liveClaims) == 0
}

func parseSHA256SumLine(line string) (digest, target string, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return "", "", false
	}
	digest = strings.ToLower(fields[0])
	idx := strings.Index(line, fields[0])
	rest := strings.TrimSpace(line[idx+len(fields[0]):])
	rest = strings.TrimPrefix(rest, "*")
	return digest, strings.TrimSpace(rest), rest != ""
}

func hashFileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
