package sealed

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func writeFixtureFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", full, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", full, err)
		}
	}
}

func assertViolation(t *testing.T, violations []BlindingViolation, rule BlindingRule, transitive bool, expectedPath []string) {
	t.Helper()
	for _, v := range violations {
		if v.Rule == rule && v.Transitive == transitive && slices.Equal(v.Path, expectedPath) {
			return
		}
	}
	t.Fatalf("missing expected violation rule=%s transitive=%v path=%v; got %v", rule, transitive, expectedPath, violations)
}

func TestLiveResilienceImportBlinding(t *testing.T) {
	// Test scanning lab/resilience directly and via repo root.
	for _, root := range []string{"..", filepath.Join("..", "..", "..")} {
		graph, err := BuildImportGraph(root)
		if err != nil {
			t.Fatalf("BuildImportGraph(%q): %v", root, err)
		}
		node, ok := graph.Packages["sealed"]
		if !ok {
			t.Fatalf("BuildImportGraph(%q) did not discover sealed package; keys=%v", root, graph.Packages)
		}
		if len(node.DirectImports) == 0 {
			t.Fatalf("expected non-empty AST imports on sealed package")
		}
		violations := CheckImportBlinding(graph)
		if len(violations) != 0 {
			t.Fatalf("live lab/resilience tree (%q) has blinding violations: %v", root, violations)
		}
	}

	// Verify all .go files in sealed (including *_test.go) use Go stdlib only.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, entry.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", entry.Name(), err)
			}
			if !isStdlibImport(p) {
				t.Fatalf("sealed file %s imports non-stdlib package %q", entry.Name(), p)
			}
		}
	}
}

func TestImportBlindingPositiveArchitectureFixture(t *testing.T) {
	tmp := t.TempDir()
	writeFixtureFiles(t, tmp, map[string]string{
		"go.mod": "module example.com/cogitamus\n\ngo 1.26.0\n",
		"lab/resilience/spec/spec.go": `package spec
import "fmt"
var _ = fmt.Sprint
`,
		"lab/resilience/sealed/sealed.go": `package sealed
import (
	"crypto/sha256"
	"example.com/cogitamus/lab/resilience/spec"
)
var _ = sha256.Size
var _ = spec.Init
`,
		"lab/resilience/world/scene/scene.go": `package scene
import "example.com/cogitamus/lab/resilience/spec"
`,
		"lab/resilience/model/adapter.go": `package model
import "example.com/cogitamus/lab/resilience/spec"
`,
		"lab/resilience/fari/codec.go": `package fari
import "example.com/cogitamus/lab/resilience/spec"
`,
		"lab/resilience/control/depth/depth.go": `package depth
import (
	"example.com/cogitamus/lab/resilience/fari"
	"example.com/cogitamus/lab/resilience/spec"
)
`,
		"lab/resilience/eval/scorer.go": `package eval
import (
	"example.com/cogitamus/lab/resilience/sealed"
	"example.com/cogitamus/lab/resilience/spec"
)
`,
		"lab/resilience/replay/runner.go": `package replay
import (
	"example.com/cogitamus/lab/resilience/control/depth"
	"example.com/cogitamus/lab/resilience/eval"
	"example.com/cogitamus/lab/resilience/model"
	"example.com/cogitamus/lab/resilience/sealed"
	"example.com/cogitamus/lab/resilience/world/scene"
)
`,
	})

	violations, err := CheckDir(tmp)
	if err != nil {
		t.Fatalf("CheckDir: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 violations in clean resilience architecture, got: %v", violations)
	}
}

func TestImportBlindingNegativeControlAndWorkerToSealed(t *testing.T) {
	t.Run("direct_control_to_sealed", func(t *testing.T) {
		tmp := t.TempDir()
		writeFixtureFiles(t, tmp, map[string]string{
			"go.mod": "module example.com/res\n\ngo 1.26.0\n",
			"sealed/sealed.go": `package sealed
import "crypto/sha256"
`,
			"control/depth/depth.go": `package depth
import "example.com/res/sealed"
`,
		})
		violations, err := CheckDir(tmp)
		if err != nil {
			t.Fatalf("CheckDir: %v", err)
		}
		assertViolation(t, violations, RuleNoControlOrWorkerToSealed, false, []string{"control/depth", "sealed"})
	})

	t.Run("transitive_control_to_sealed", func(t *testing.T) {
		tmp := t.TempDir()
		writeFixtureFiles(t, tmp, map[string]string{
			"go.mod": "module example.com/res\n\ngo 1.26.0\n",
			"sealed/sealed.go": `package sealed
import "fmt"
`,
			"helper/bridge.go": `package helper
import _ "example.com/res/sealed"
`,
			"control/router/router.go": `package router
import "example.com/res/helper"
`,
		})
		violations, err := CheckDir(tmp)
		if err != nil {
			t.Fatalf("CheckDir: %v", err)
		}
		assertViolation(t, violations, RuleNoControlOrWorkerToSealed, true, []string{"control/router", "helper", "sealed"})
	})

	t.Run("direct_and_transitive_worker_packages_to_sealed", func(t *testing.T) {
		tmp := t.TempDir()
		writeFixtureFiles(t, tmp, map[string]string{
			"sealed/sealed.go": `package sealed
import "fmt"
`,
			"bridge/bridge.go": `package bridge
import "github.com/WillBeebe/cogitamus/lab/resilience/sealed"
`,
			"world/scene/scene.go": `package scene
import "github.com/WillBeebe/cogitamus/lab/resilience/sealed"
`,
			"model/qwen.go": `package model
import "github.com/WillBeebe/cogitamus/lab/resilience/bridge"
`,
			"fari/wire.go": `package fari
import "github.com/WillBeebe/cogitamus/lab/resilience/sealed"
`,
		})
		violations, err := CheckDir(tmp)
		if err != nil {
			t.Fatalf("CheckDir: %v", err)
		}
		assertViolation(t, violations, RuleNoControlOrWorkerToSealed, false, []string{"world/scene", "sealed"})
		assertViolation(t, violations, RuleNoControlOrWorkerToSealed, true, []string{"model", "bridge", "sealed"})
		assertViolation(t, violations, RuleNoControlOrWorkerToSealed, false, []string{"fari", "sealed"})
	})
}

func TestImportBlindingNegativeEvalToControl(t *testing.T) {
	t.Run("direct_eval_to_control", func(t *testing.T) {
		tmp := t.TempDir()
		writeFixtureFiles(t, tmp, map[string]string{
			"go.mod": "module example.com/res\n\ngo 1.26.0\n",
			"control/policy.go": `package control
import "fmt"
`,
			"eval/scorer/scorer.go": `package scorer
import "example.com/res/control"
`,
		})
		violations, err := CheckDir(tmp)
		if err != nil {
			t.Fatalf("CheckDir: %v", err)
		}
		assertViolation(t, violations, RuleNoEvalToControl, false, []string{"eval/scorer", "control"})
	})

	t.Run("transitive_eval_to_control", func(t *testing.T) {
		tmp := t.TempDir()
		writeFixtureFiles(t, tmp, map[string]string{
			"go.mod": "module example.com/res\n\ngo 1.26.0\n",
			"control/lateral/lat.go": `package lateral
import "fmt"
`,
			"replay/harness.go": `package replay
import "example.com/res/control/lateral"
`,
			"eval/scorer.go": `package eval
import "example.com/res/replay"
`,
		})
		violations, err := CheckDir(tmp)
		if err != nil {
			t.Fatalf("CheckDir: %v", err)
		}
		assertViolation(t, violations, RuleNoEvalToControl, true, []string{"eval", "replay", "control/lateral"})
	})
}

func TestImportBlindingNegativeSealedDependencies(t *testing.T) {
	for _, forbidden := range []string{"control", "eval", "world", "model", "replay"} {
		t.Run("direct_sealed_to_"+forbidden, func(t *testing.T) {
			tmp := t.TempDir()
			writeFixtureFiles(t, tmp, map[string]string{
				"go.mod":              "module example.com/res\n\ngo 1.26.0\n",
				forbidden + "/pkg.go": "package " + forbidden + "\n",
				"sealed/sealed.go":    "package sealed\nimport \"example.com/res/" + forbidden + "\"\n",
			})
			violations, err := CheckDir(tmp)
			if err != nil {
				t.Fatalf("CheckDir: %v", err)
			}
			assertViolation(t, violations, RuleSealedStdlibOnly, false, []string{"sealed", forbidden})
		})
	}

	t.Run("direct_sealed_to_external_non_stdlib", func(t *testing.T) {
		tmp := t.TempDir()
		writeFixtureFiles(t, tmp, map[string]string{
			"go.mod": "module example.com/res\n\ngo 1.26.0\n",
			"sealed/sealed.go": `package sealed
import "github.com/WillBeebe/nectere/fari"
`,
		})
		violations, err := CheckDir(tmp)
		if err != nil {
			t.Fatalf("CheckDir: %v", err)
		}
		assertViolation(t, violations, RuleSealedStdlibOnly, false, []string{"sealed", "github.com/WillBeebe/nectere/fari"})
	})

	t.Run("transitive_sealed_via_spec_to_control_and_external", func(t *testing.T) {
		tmp := t.TempDir()
		writeFixtureFiles(t, tmp, map[string]string{
			"go.mod": "module example.com/res\n\ngo 1.26.0\n",
			"control/c.go": `package control
`,
			"spec/spec.go": `package spec
import (
	"example.com/res/control"
	"github.com/WillBeebe/memoria"
)
`,
			"sealed/sealed.go": `package sealed
import "example.com/res/spec"
`,
		})
		violations, err := CheckDir(tmp)
		if err != nil {
			t.Fatalf("CheckDir: %v", err)
		}
		assertViolation(t, violations, RuleSealedStdlibOnly, true, []string{"sealed", "spec", "control"})
		assertViolation(t, violations, RuleSealedStdlibOnly, true, []string{"sealed", "spec", "github.com/WillBeebe/memoria"})
	})
}

func TestImportBlindingCycleAndEdgeCases(t *testing.T) {
	// Cyclic helper graph must terminate and still catch transitive control -> sealed.
	tmp := t.TempDir()
	writeFixtureFiles(t, tmp, map[string]string{
		"go.mod": "module example.com/res\n\ngo 1.26.0\n",
		"sealed/sealed.go": `package sealed
import "fmt"
`,
		"a/a.go": `package a
import "example.com/res/b"
`,
		"b/b.go": `package b
import (
	"example.com/res/a"
	"example.com/res/sealed"
)
`,
		"control/c.go": `package control
import "example.com/res/a"
`,
	})
	violations, err := CheckDir(tmp)
	if err != nil {
		t.Fatalf("CheckDir: %v", err)
	}
	assertViolation(t, violations, RuleNoControlOrWorkerToSealed, true, []string{"control", "a", "b", "sealed"})
	if !strings.Contains(violations[0].String(), "transitive") {
		t.Fatalf("expected transitive formatting in Violation.String(), got %q", violations[0].String())
	}

	// Build-ignored file should not trigger false positives.
	ignoredTmp := t.TempDir()
	writeFixtureFiles(t, ignoredTmp, map[string]string{
		"go.mod": "module example.com/res\n\ngo 1.26.0\n",
		"control/c.go": `//go:build ignore

package control
import "example.com/res/sealed"
`,
		"control/ok.go": `package control
import "fmt"
`,
	})
	ignoredViolations, err := CheckDir(ignoredTmp)
	if err != nil {
		t.Fatalf("CheckDir ignored fixture: %v", err)
	}
	if len(ignoredViolations) != 0 {
		t.Fatalf("expected 0 violations when only //go:build ignore file imports sealed, got %v", ignoredViolations)
	}
}

func TestImportBlindingBuildConstraints(t *testing.T) {
	mustCatch := []struct {
		name   string
		header string
	}{
		{name: "negated_windows", header: "//go:build !windows\n\n"},
		{name: "negated_cgo", header: "//go:build !cgo\n\n"},
		{name: "negated_race", header: "//go:build !race\n\n"},
		{name: "positive_plus_negated", header: "//go:build linux && !windows\n\n"},
		{name: "plus_build_negated", header: "// +build !windows\n\n"},
		{name: "negated_ignore", header: "//go:build !ignore\n\n"},
		{name: "ignore_or_negated_windows", header: "//go:build ignore || !windows\n\n"},
		{name: "ignore_or_linux", header: "//go:build ignore || linux\n\n"},
		{name: "gobuild_overrides_plusbuild_ignore", header: "//go:build linux\n// +build ignore\n\n"},
		{name: "plus_build_ignore_without_blank_line", header: "// +build ignore\n"},
		{name: "contradictory_ignore", header: "//go:build ignore && !ignore\n\n"},
	}

	for _, tc := range mustCatch {
		t.Run("must_catch_"+tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			writeFixtureFiles(t, tmp, map[string]string{
				"go.mod": "module example.com/res\n\ngo 1.26.0\n",
				"sealed/sealed.go": `package sealed
import "fmt"
`,
				"control/leak.go": tc.header + `package control
import "example.com/res/sealed"
`,
			})
			violations, err := CheckDir(tmp)
			if err != nil {
				t.Fatalf("CheckDir: %v", err)
			}
			assertViolation(t, violations, RuleNoControlOrWorkerToSealed, false, []string{"control", "sealed"})
		})
	}

	mustIgnore := []struct {
		name   string
		header string
	}{
		{name: "gobuild_ignore", header: "//go:build ignore\n\n"},
		{name: "plusbuild_ignore", header: "// +build ignore\n\n"},
		{name: "paired_gobuild_and_plusbuild_ignore", header: "//go:build ignore\n// +build ignore\n\n"},
		{name: "ignore_and_negated_windows", header: "//go:build ignore && !windows\n\n"},
		{name: "ignore_and_linux", header: "//go:build ignore && linux\n\n"},
		{name: "large_conjunction_with_ignore", header: "//go:build ignore && (t1 || t2 || t3 || t4 || t5 || t6 || t7 || t8 || t9 || t10 || t11 || t12 || t13)\n\n"},
	}

	for _, tc := range mustIgnore {
		t.Run("must_ignore_"+tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			writeFixtureFiles(t, tmp, map[string]string{
				"go.mod": "module example.com/res\n\ngo 1.26.0\n",
				"sealed/sealed.go": `package sealed
import "fmt"
`,
				"control/script.go": tc.header + `package control
import "example.com/res/sealed"
`,
				"control/ok.go": `package control
import "fmt"
`,
			})
			violations, err := CheckDir(tmp)
			if err != nil {
				t.Fatalf("CheckDir: %v", err)
			}
			if len(violations) != 0 {
				t.Fatalf("expected 0 violations for %s, got %v", tc.name, violations)
			}
		})
	}
}
