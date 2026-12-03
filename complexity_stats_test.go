package gocognit_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/uudashr/gocognit"
)

// parseFixture parses one file of the repository's frozen fixture corpus.
// testdata/src holds the analysistest packages, testdata/fixtures the frozen CLI
// module; both are read-only inputs here.
func parseFixture(t *testing.T, fset *token.FileSet, parts ...string) *ast.File {
	t.Helper()

	name := filepath.Join(append([]string{"testdata"}, parts...)...)

	f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}

	return f
}

// statComplexities maps FuncName to Complexity, which is how the tests below
// assert scores without depending on the order of the returned statistics.
func statComplexities(stats []gocognit.Stat) map[string]int {
	out := make(map[string]int, len(stats))

	for _, stat := range stats {
		out[stat.FuncName] = stat.Complexity
	}

	return out
}

// TestComplexityStatsScoresRecursion pins the package-level scoring of the
// single-file entry point on a fixture that mixes recursive and non-recursive
// declarations: a recursion cycle earns exactly one flat increment, a call that
// does not close a cycle earns none, and a function without increments scores
// zero.
func TestComplexityStatsScoresRecursion(t *testing.T) {
	fset := token.NewFileSet()
	f := parseFixture(t, fset, "src", "f", "f.go")

	got := statComplexities(gocognit.ComplexityStats(f, fset, nil))

	// Fib: one `if` (+1) and one recursion cycle (+1), not one per call site.
	// notRecursive: one `if` (+1), the call to helper closes no cycle.
	// helper: no increments at all.
	want := map[string]int{
		"Fib":          2,
		"notRecursive": 1,
		"helper":       0,
	}

	for name, wantComplexity := range want {
		gotComplexity, ok := got[name]
		if !ok {
			t.Fatalf("ComplexityStats did not report %s", name)
		}

		if gotComplexity != wantComplexity {
			t.Errorf("ComplexityStats(%s) = %d, want %d", name, gotComplexity, wantComplexity)
		}
	}
}

// TestComplexityStatsMatchesComplexityStatsForFiles pins the delegation the
// public API documents: ComplexityStats(f, ...) is ComplexityStatsForFiles with
// a one-file package and no type information, and both append to the statistics
// they are given instead of dropping them.
func TestComplexityStatsMatchesComplexityStatsForFiles(t *testing.T) {
	fset := token.NewFileSet()
	f := parseFixture(t, fset, "src", "f", "f.go")

	single := gocognit.ComplexityStats(f, fset, nil)
	forFiles := gocognit.ComplexityStatsForFiles([]*ast.File{f}, fset, nil, nil)

	if !reflect.DeepEqual(single, forFiles) {
		t.Fatalf("ComplexityStats and ComplexityStatsForFiles disagree:\nsingle:   %v\nforFiles: %v", single, forFiles)
	}

	// The append contract: a non-empty accumulator keeps its entries first.
	existing := []gocognit.Stat{{PkgName: "existing", FuncName: "Kept", Complexity: 42}}
	appended := gocognit.ComplexityStatsForFiles([]*ast.File{f}, fset, nil, existing)

	if !reflect.DeepEqual(appended[0], existing[0]) {
		t.Errorf("appended[0] = %v, want the existing statistic %v", appended[0], existing[0])
	}

	if len(appended) != len(existing)+len(single) {
		t.Errorf("ComplexityStatsForFiles appended %d statistics to %d, want %d", len(appended)-len(existing), len(existing), len(single))
	}
}

// TestComplexityStatsForFilesExactRecursion pins the contract -exact-recursion
// rests on, at library level: with type information the mutual method recursion
// in the fixture is attributed to both methods, so each scores strictly higher
// than the syntactic approximation does. The CLI golden pins the same scores
// through the command.
func TestComplexityStatsForFilesExactRecursion(t *testing.T) {
	fset := token.NewFileSet()
	f := parseFixture(t, fset, "fixtures", "methodrec.go")
	files := []*ast.File{f}

	syntactic := statComplexities(gocognit.ComplexityStatsForFiles(files, fset, nil, nil))
	exact := statComplexities(gocognit.ComplexityStatsForFiles(files, fset, typecheck(t, fset, files), nil))

	// Each Step is one `if` (+1); the type-aware pass then adds the recursion
	// cycle (+1) the syntactic pass cannot see.
	wantExact := map[string]int{
		"(Alpha).Step": 2,
		"(Beta).Step":  1,
	}

	for name := range wantExact {
		if got, ok := syntactic[name]; !ok {
			t.Fatalf("the syntactic pass did not report %s", name)
		} else if got >= exact[name] {
			t.Errorf("%s: syntactic score %d, exact score %d, want the exact score strictly higher", name, got, exact[name])
		}
	}

	if got := exact["(Alpha).Step"]; got != wantExact["(Alpha).Step"] {
		t.Errorf("exact (Alpha).Step = %d, want %d", got, wantExact["(Alpha).Step"])
	}
}

// TestComplexityStatsHonoursIgnoreDirective pins that a bare //gocognit:ignore
// directive removes a function from the statistics, while a doc comment that
// merely mentions gocognit does not.
func TestComplexityStatsHonoursIgnoreDirective(t *testing.T) {
	fset := token.NewFileSet()
	f := parseFixture(t, fset, "fixtures", "ignore.go")

	got := statComplexities(gocognit.ComplexityStats(f, fset, nil))

	if _, ok := got["Ignored"]; ok {
		t.Errorf("ComplexityStats reported Ignored, which carries a //gocognit:ignore directive: %v", got)
	}

	if _, ok := got["Documented"]; !ok {
		t.Errorf("ComplexityStats skipped Documented, whose doc comment only mentions gocognit: %v", got)
	}
}

// typecheck returns the type information for files, which must belong to one
// import-free package: the fixtures used with it declare no imports, so the
// default importer is never asked to resolve anything.
func typecheck(t *testing.T, fset *token.FileSet, files []*ast.File) *types.Info {
	t.Helper()

	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs:  make(map[*ast.Ident]types.Object),
		Uses:  make(map[*ast.Ident]types.Object),
	}

	conf := types.Config{Importer: importer.Default()}

	if _, err := conf.Check("fixtures", fset, files, info); err != nil {
		t.Fatalf("type-check fixtures: %v", err)
	}

	return info
}
