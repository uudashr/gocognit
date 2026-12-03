package gocognit_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/uudashr/gocognit/v2"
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

// TestComplexityStatsAppendsToExisting pins the append contract the public API
// documents: ComplexityStats appends to the statistics it is given, keeping a
// non-empty accumulator's entries first, rather than dropping them.
//
// The exact-recursion contract that compared the syntactic and type-aware
// passes used to be pinned here too, through the now-removed
// ComplexityStatsForFiles; that assertion now lives next to the engine it
// exercises, as internal/cognitive.TestStatsExactRecursion.
func TestComplexityStatsAppendsToExisting(t *testing.T) {
	fset := token.NewFileSet()
	f := parseFixture(t, fset, "src", "f", "f.go")

	single := gocognit.ComplexityStats(f, fset, nil)

	existing := []gocognit.Stat{{PkgName: "existing", FuncName: "Kept", Complexity: 42}}
	appended := gocognit.ComplexityStats(f, fset, existing)

	if !reflect.DeepEqual(appended[0], existing[0]) {
		t.Errorf("appended[0] = %v, want the existing statistic %v", appended[0], existing[0])
	}

	if len(appended) != len(existing)+len(single) {
		t.Errorf("ComplexityStats appended %d statistics to %d, want %d", len(appended)-len(existing), len(existing), len(single))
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
