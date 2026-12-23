package sealed

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

const (
	defaultModulePath       = "github.com/WillBeebe/cogitamus"
	defaultResilienceSuffix = "lab/resilience"
	defaultBaseImport       = defaultModulePath + "/" + defaultResilienceSuffix
)

// BlindingRule identifies which architectural import-blinding invariant was violated.
type BlindingRule string

const (
	RuleNoControlOrWorkerToSealed BlindingRule = "no_control_or_worker_imports_sealed"
	RuleNoEvalToControl           BlindingRule = "no_eval_imports_control"
	RuleSealedStdlibOnly          BlindingRule = "sealed_stdlib_or_spec_only"
)

// PackageNode describes a Go package parsed under the resilience tree.
type PackageNode struct {
	RelPath         string
	ImportPath      string
	PackageName     string
	Files           []string
	DirectImports   []string
	InternalImports []string
}

// ImportGraph holds the AST-derived Go package import graph under a resilience root.
type ImportGraph struct {
	RootDir    string
	ModulePath string
	BaseImport string
	Packages   map[string]*PackageNode
}

// BlindingViolation describes a direct or transitive import-blinding violation.
type BlindingViolation struct {
	Rule       BlindingRule
	Source     string
	Target     string
	Path       []string
	Transitive bool
	Detail     string
}

// String formats v for concise test and CLI diagnostics.
func (v BlindingViolation) String() string {
	kind := "direct"
	if v.Transitive {
		kind = "transitive"
	}
	return fmt.Sprintf("[%s] (%s) %s: %s", v.Rule, kind, strings.Join(v.Path, " -> "), v.Detail)
}

// BuildImportGraph parses all non-test, non-testdata Go source files under rootDir
// using go/token and go/parser (ImportsOnly) and constructs the resilience package graph.
//
// rootDir may point directly to lab/resilience, a synthetic resilience fixture root,
// or a repository/module root containing a lab/resilience subdirectory.
func BuildImportGraph(rootDir string) (*ImportGraph, error) {
	resilienceDir, modPath, baseImport, err := resolveResilienceRoot(rootDir)
	if err != nil {
		return nil, err
	}

	fset := token.NewFileSet()
	type pkgAccum struct {
		pkgName string
		files   []string
		imports map[string]struct{}
	}
	accums := make(map[string]*pkgAccum)

	err = filepath.WalkDir(resilienceDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		name := d.Name()
		if d.IsDir() {
			if path != resilienceDir && (name == "testdata" || name == "vendor" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}

		astFile, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly|parser.ParseComments)
		if parseErr != nil {
			return fmt.Errorf("parse %s: %w", path, parseErr)
		}
		if hasIgnoreConstraint(astFile) {
			return nil
		}

		relDir, relErr := filepath.Rel(resilienceDir, filepath.Dir(path))
		if relErr != nil {
			return relErr
		}
		relPkg := filepath.ToSlash(relDir)
		// Normalize if caller pointed BuildImportGraph directly at .../sealed.
		if relPkg == "." && (baseImport == defaultBaseImport+"/sealed" || strings.HasSuffix(baseImport, "/sealed")) {
			relPkg = "sealed"
		}

		relFile, relFileErr := filepath.Rel(resilienceDir, path)
		if relFileErr != nil {
			return relFileErr
		}

		acc, ok := accums[relPkg]
		if !ok {
			acc = &pkgAccum{
				pkgName: astFile.Name.Name,
				imports: make(map[string]struct{}),
			}
			accums[relPkg] = acc
		} else if acc.pkgName != astFile.Name.Name {
			return fmt.Errorf("directory %s has conflicting package names %q and %q", relPkg, acc.pkgName, astFile.Name.Name)
		}
		acc.files = append(acc.files, filepath.ToSlash(relFile))

		for _, imp := range astFile.Imports {
			unquoted, unqErr := strconv.Unquote(imp.Path.Value)
			if unqErr != nil {
				return fmt.Errorf("unquote import in %s: %w", path, unqErr)
			}
			acc.imports[unquoted] = struct{}{}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	graph := &ImportGraph{
		RootDir:    resilienceDir,
		ModulePath: modPath,
		BaseImport: baseImport,
		Packages:   make(map[string]*PackageNode, len(accums)),
	}

	for relPkg, acc := range accums {
		slices.Sort(acc.files)
		direct := make([]string, 0, len(acc.imports))
		for imp := range acc.imports {
			direct = append(direct, imp)
		}
		slices.Sort(direct)

		impPath := baseImport
		if relPkg == "sealed" && strings.HasSuffix(baseImport, "/sealed") {
			impPath = baseImport
		} else if relPkg != "." {
			impPath = baseImport + "/" + relPkg
		}

		graph.Packages[relPkg] = &PackageNode{
			RelPath:       relPkg,
			ImportPath:    impPath,
			PackageName:   acc.pkgName,
			Files:         acc.files,
			DirectImports: direct,
		}
	}

	// Wire internal graph edges for transitive traversal.
	for _, node := range graph.Packages {
		seenInternal := make(map[string]struct{})
		for _, imp := range node.DirectImports {
			if targetRel, ok := graph.resolveInternalTarget(imp); ok {
				if _, exists := graph.Packages[targetRel]; exists && targetRel != node.RelPath {
					seenInternal[targetRel] = struct{}{}
				}
			}
		}
		internal := make([]string, 0, len(seenInternal))
		for t := range seenInternal {
			internal = append(internal, t)
		}
		slices.Sort(internal)
		node.InternalImports = internal
	}

	return graph, nil
}

// CheckImportBlinding verifies direct and transitive import-blinding invariants:
//   - (a) no control/... or worker package (world/..., model, fari, worker) imports sealed
//   - (b) no eval/... package imports control/...
//   - (c) sealed imports only Go stdlib (and at most spec if present, never control/eval/world/model/replay)
func CheckImportBlinding(graph *ImportGraph) []BlindingViolation {
	if graph == nil {
		return []BlindingViolation{{
			Rule:   RuleSealedStdlibOnly,
			Detail: "import graph is nil",
		}}
	}

	relPkgs := make([]string, 0, len(graph.Packages))
	for rel := range graph.Packages {
		relPkgs = append(relPkgs, rel)
	}
	slices.Sort(relPkgs)

	var violations []BlindingViolation
	for _, src := range relPkgs {
		if isControlPkg(src) || isWorkerPkg(src) {
			violations = append(violations, findReachableViolations(
				graph,
				src,
				RuleNoControlOrWorkerToSealed,
				isSealedPkg,
				func(node *PackageNode) []string { return node.InternalImports },
				"control and worker packages must never import sealed",
			)...)
		}
		if isEvalPkg(src) {
			violations = append(violations, findReachableViolations(
				graph,
				src,
				RuleNoEvalToControl,
				isControlPkg,
				func(node *PackageNode) []string { return node.InternalImports },
				"eval packages must never import control packages",
			)...)
		}
		if isSealedPkg(src) {
			violations = append(violations, checkSealedDependencies(graph, src)...)
		}
	}
	return violations
}

// CheckDir builds the import graph under rootDir and runs CheckImportBlinding.
func CheckDir(rootDir string) ([]BlindingViolation, error) {
	graph, err := BuildImportGraph(rootDir)
	if err != nil {
		return nil, err
	}
	return CheckImportBlinding(graph), nil
}

func findReachableViolations(
	graph *ImportGraph,
	src string,
	rule BlindingRule,
	isForbiddenTarget func(relTarget string) bool,
	neighbors func(node *PackageNode) []string,
	reason string,
) []BlindingViolation {
	type queueItem struct {
		pkg  string
		path []string
	}

	var out []BlindingViolation
	reportedTargets := make(map[string]struct{})
	visited := map[string]struct{}{src: {}}
	queue := []queueItem{{pkg: src, path: []string{src}}}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		node, ok := graph.Packages[cur.pkg]
		if !ok {
			continue
		}

		// Inspect direct imports first so even targets without on-disk files in
		// minimal test fixtures are caught immediately.
		for _, imp := range node.DirectImports {
			targetRel, isResilience := graph.resolveInternalTarget(imp)
			if isResilience && isForbiddenTarget(targetRel) {
				if _, seen := reportedTargets[targetRel]; !seen {
					reportedTargets[targetRel] = struct{}{}
					fullPath := append(slices.Clone(cur.path), targetRel)
					out = append(out, BlindingViolation{
						Rule:       rule,
						Source:     src,
						Target:     targetRel,
						Path:       fullPath,
						Transitive: len(fullPath) > 2,
						Detail:     reason,
					})
				}
			}
		}

		for _, next := range neighbors(node) {
			if _, seen := visited[next]; seen {
				continue
			}
			visited[next] = struct{}{}
			nextPath := append(slices.Clone(cur.path), next)
			if isForbiddenTarget(next) {
				if _, seen := reportedTargets[next]; !seen {
					reportedTargets[next] = struct{}{}
					out = append(out, BlindingViolation{
						Rule:       rule,
						Source:     src,
						Target:     next,
						Path:       nextPath,
						Transitive: len(nextPath) > 2,
						Detail:     reason,
					})
				}
				continue
			}
			queue = append(queue, queueItem{pkg: next, path: nextPath})
		}
	}

	return out
}

func checkSealedDependencies(graph *ImportGraph, src string) []BlindingViolation {
	type queueItem struct {
		pkg  string
		path []string
	}

	var out []BlindingViolation
	reportedTargets := make(map[string]struct{})
	visited := map[string]struct{}{src: {}}
	queue := []queueItem{{pkg: src, path: []string{src}}}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]

		node, ok := graph.Packages[cur.pkg]
		if !ok {
			continue
		}

		for _, imp := range node.DirectImports {
			if targetRel, isResilience := graph.resolveInternalTarget(imp); isResilience {
				if isSealedPkg(targetRel) || isSpecPkg(targetRel) {
					if _, exists := graph.Packages[targetRel]; exists {
						if _, seen := visited[targetRel]; !seen {
							visited[targetRel] = struct{}{}
							queue = append(queue, queueItem{
								pkg:  targetRel,
								path: append(slices.Clone(cur.path), targetRel),
							})
						}
					}
					continue
				}
				if _, seen := reportedTargets[targetRel]; !seen {
					reportedTargets[targetRel] = struct{}{}
					fullPath := append(slices.Clone(cur.path), targetRel)
					out = append(out, BlindingViolation{
						Rule:       RuleSealedStdlibOnly,
						Source:     src,
						Target:     targetRel,
						Path:       fullPath,
						Transitive: len(fullPath) > 2,
						Detail:     fmt.Sprintf("sealed may import only stdlib (and at most spec), forbidden target %q", targetRel),
					})
				}
				continue
			}

			if isStdlibImport(imp) {
				continue
			}

			if _, seen := reportedTargets[imp]; !seen {
				reportedTargets[imp] = struct{}{}
				fullPath := append(slices.Clone(cur.path), imp)
				out = append(out, BlindingViolation{
					Rule:       RuleSealedStdlibOnly,
					Source:     src,
					Target:     imp,
					Path:       fullPath,
					Transitive: len(fullPath) > 2,
					Detail:     fmt.Sprintf("sealed may import only Go stdlib (and at most spec), forbidden non-stdlib import %q", imp),
				})
			}
		}
	}

	return out
}

func (g *ImportGraph) resolveInternalTarget(imp string) (string, bool) {
	prefixes := []string{g.BaseImport}
	if g.BaseImport != defaultBaseImport {
		prefixes = append(prefixes, defaultBaseImport)
	}
	for _, prefix := range prefixes {
		if prefix == "" {
			continue
		}
		if imp == prefix {
			if strings.HasSuffix(prefix, "/sealed") {
				return "sealed", true
			}
			return ".", true
		}
		if strings.HasPrefix(imp, prefix+"/") {
			return strings.TrimPrefix(imp, prefix+"/"), true
		}
	}
	return "", false
}

func hasPathPrefix(rel, prefix string) bool {
	return rel == prefix || strings.HasPrefix(rel, prefix+"/")
}

func isSealedPkg(rel string) bool {
	return hasPathPrefix(rel, "sealed")
}

func isSpecPkg(rel string) bool {
	return hasPathPrefix(rel, "spec")
}

func isControlPkg(rel string) bool {
	return hasPathPrefix(rel, "control")
}

func isEvalPkg(rel string) bool {
	return hasPathPrefix(rel, "eval")
}

func isWorkerPkg(rel string) bool {
	return hasPathPrefix(rel, "world") ||
		hasPathPrefix(rel, "model") ||
		hasPathPrefix(rel, "fari") ||
		hasPathPrefix(rel, "worker")
}

func isStdlibImport(imp string) bool {
	if imp == "" || imp == "C" || strings.HasPrefix(imp, ".") || strings.HasPrefix(imp, "vendor/") {
		return false
	}
	firstSeg, _, _ := strings.Cut(imp, "/")
	if strings.Contains(firstSeg, ".") {
		return false
	}
	goroot := runtime.GOROOT()
	if goroot != "" {
		fmtDir := filepath.Join(goroot, "src", "fmt")
		if st, err := os.Stat(fmtDir); err == nil && st.IsDir() {
			pkgDir := filepath.Join(goroot, "src", filepath.FromSlash(imp))
			stPkg, err := os.Stat(pkgDir)
			return err == nil && stPkg.IsDir()
		}
	}
	return true
}

func hasIgnoreConstraint(f *ast.File) bool {
	var goBuildExprs []constraint.Expr
	var plusBuildLines []string

	for _, cg := range f.Comments {
		if cg.Pos() >= f.Package {
			break
		}
		for _, c := range cg.List {
			text := c.Text
			if constraint.IsGoBuild(text) {
				expr, err := constraint.Parse(text)
				if err != nil {
					return false
				}
				goBuildExprs = append(goBuildExprs, expr)
				continue
			}
			if cg != f.Doc && constraint.IsPlusBuild(text) {
				plusBuildLines = append(plusBuildLines, text)
			}
		}
	}

	var effective constraint.Expr
	switch {
	case len(goBuildExprs) == 1:
		effective = goBuildExprs[0]
	case len(goBuildExprs) > 1:
		// Multiple //go:build lines are invalid in Go; do not silently skip.
		return false
	case len(plusBuildLines) > 0:
		for _, line := range plusBuildLines {
			expr, err := constraint.Parse(line)
			if err != nil {
				return false
			}
			if effective == nil {
				effective = expr
			} else {
				effective = &constraint.AndExpr{X: effective, Y: expr}
			}
		}
	default:
		return false
	}

	return constraintRequiresIgnore(effective)
}

func constraintRequiresIgnore(expr constraint.Expr) bool {
	hasIgnore, otherTags := collectConstraintTags(expr)
	if !hasIgnore {
		return false
	}

	const maxExactTags = 12
	if len(otherTags) <= maxExactTags {
		tagIndex := make(map[string]int, len(otherTags))
		for i, tag := range otherTags {
			tagIndex[tag] = i
		}
		total := 1 << len(otherTags)
		satWithIgnore := false
		for mask := 0; mask < total; mask++ {
			eval := func(ignoreVal bool) bool {
				return expr.Eval(func(tag string) bool {
					if tag == "ignore" {
						return ignoreVal
					}
					idx, ok := tagIndex[tag]
					if !ok {
						return false
					}
					return (mask & (1 << idx)) != 0
				})
			}
			if eval(false) {
				return false
			}
			if !satWithIgnore && eval(true) {
				satWithIgnore = true
			}
		}
		return satWithIgnore
	}

	return evalPartialIgnore(expr, false) == triFalse && evalPartialIgnore(expr, true) != triFalse
}

func collectConstraintTags(expr constraint.Expr) (hasIgnore bool, otherTags []string) {
	seen := make(map[string]struct{})
	var walk func(constraint.Expr)
	walk = func(e constraint.Expr) {
		switch n := e.(type) {
		case *constraint.TagExpr:
			if n.Tag == "ignore" {
				hasIgnore = true
			} else if _, ok := seen[n.Tag]; !ok {
				seen[n.Tag] = struct{}{}
				otherTags = append(otherTags, n.Tag)
			}
		case *constraint.NotExpr:
			walk(n.X)
		case *constraint.AndExpr:
			walk(n.X)
			walk(n.Y)
		case *constraint.OrExpr:
			walk(n.X)
			walk(n.Y)
		}
	}
	walk(expr)
	return hasIgnore, otherTags
}

type triState uint8

const (
	triUnknown triState = iota
	triFalse
	triTrue
)

func evalPartialIgnore(expr constraint.Expr, ignoreVal bool) triState {
	switch n := expr.(type) {
	case *constraint.TagExpr:
		if n.Tag == "ignore" {
			if ignoreVal {
				return triTrue
			}
			return triFalse
		}
		return triUnknown
	case *constraint.NotExpr:
		switch evalPartialIgnore(n.X, ignoreVal) {
		case triTrue:
			return triFalse
		case triFalse:
			return triTrue
		default:
			return triUnknown
		}
	case *constraint.AndExpr:
		x := evalPartialIgnore(n.X, ignoreVal)
		if x == triFalse {
			return triFalse
		}
		y := evalPartialIgnore(n.Y, ignoreVal)
		if y == triFalse {
			return triFalse
		}
		if x == triTrue && y == triTrue {
			return triTrue
		}
		return triUnknown
	case *constraint.OrExpr:
		x := evalPartialIgnore(n.X, ignoreVal)
		if x == triTrue {
			return triTrue
		}
		y := evalPartialIgnore(n.Y, ignoreVal)
		if y == triTrue {
			return triTrue
		}
		if x == triFalse && y == triFalse {
			return triFalse
		}
		return triUnknown
	default:
		return triUnknown
	}
}

func resolveResilienceRoot(rootDir string) (resilienceDir, modPath, baseImport string, err error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", "", "", err
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return "", "", "", err
	}
	if !info.IsDir() {
		return "", "", "", fmt.Errorf("resilience root %q is not a directory", rootDir)
	}

	modDir, modName, foundMod, err := findGoModUpward(absRoot)
	if err != nil {
		return "", "", "", err
	}

	subRes := filepath.Join(absRoot, "lab", "resilience")
	hasSubRes := isExistingDir(subRes)

	if !foundMod {
		if hasSubRes {
			return subRes, defaultModulePath, defaultBaseImport, nil
		}
		return absRoot, defaultModulePath, defaultBaseImport, nil
	}

	rel, err := filepath.Rel(modDir, absRoot)
	if err != nil {
		return "", "", "", err
	}
	relSlash := filepath.ToSlash(rel)
	if relSlash == "." {
		if hasSubRes {
			return subRes, modName, modName + "/" + defaultResilienceSuffix, nil
		}
		return absRoot, modName, modName, nil
	}
	return absRoot, modName, modName + "/" + relSlash, nil
}

func findGoModUpward(startDir string) (modDir, modPath string, found bool, err error) {
	dir := startDir
	for {
		candidate := filepath.Join(dir, "go.mod")
		if st, statErr := os.Stat(candidate); statErr == nil && !st.IsDir() {
			data, readErr := os.ReadFile(candidate)
			if readErr != nil {
				return "", "", false, readErr
			}
			for line := range strings.SplitSeq(string(data), "\n") {
				code, _, _ := strings.Cut(line, "//")
				fields := strings.Fields(code)
				if len(fields) >= 2 && fields[0] == "module" {
					mod := strings.Trim(fields[1], "\"`")
					return dir, mod, true, nil
				}
			}
			return "", "", false, fmt.Errorf("go.mod at %s missing module directive", candidate)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", "", false, nil
		}
		dir = parent
	}
}

func isExistingDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
