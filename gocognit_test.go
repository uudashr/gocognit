package gocognit_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"

	"github.com/uudashr/gocognit/v2"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	testdata := analysistest.TestData()
	setOverFlag(t, "0")
	analysistest.Run(t, testdata, gocognit.Analyzer, "a")
}

func TestAnalyzerOver3(t *testing.T) {
	testdata := analysistest.TestData()
	setOverFlag(t, "3")
	analysistest.Run(t, testdata, gocognit.Analyzer, "b")
}

func TestAnalyzerGenerics(t *testing.T) {
	testdata := analysistest.TestData()
	setOverFlag(t, "0")
	analysistest.Run(t, testdata, gocognit.Analyzer, "c")
}

func TestAnalyzerComplex(t *testing.T) {
	testdata := analysistest.TestData()
	setOverFlag(t, "0")
	analysistest.Run(t, testdata, gocognit.Analyzer, "d")
}

func TestAnalyzerLogicalOp(t *testing.T) {
	testdata := analysistest.TestData()
	setOverFlag(t, "0")
	analysistest.Run(t, testdata, gocognit.Analyzer, "e")
}

func TestAnalyzerRecursion(t *testing.T) {
	testdata := analysistest.TestData()
	setOverFlag(t, "0")
	analysistest.Run(t, testdata, gocognit.Analyzer, "f")
}

func TestAnalyzerWithIgnoreErrorChecks(t *testing.T) {
	testdata := analysistest.TestData()
	setOverFlag(t, "0")
	setIgnoreErrorChecksFlag(t, "true")
	t.Cleanup(func() {
		setIgnoreErrorChecksFlag(t, "false")
	})
	analysistest.Run(t, testdata, gocognit.Analyzer, "g")
}

// setOverFlag sets the analyzer's -over flag, which is shared by every test in
// this file, so a rejected value must fail the test instead of being ignored.
func setOverFlag(t *testing.T, value string) {
	t.Helper()

	if err := gocognit.Analyzer.Flags.Set("over", value); err != nil {
		t.Fatalf("set -over=%s: %v", value, err)
	}
}

func setIgnoreErrorChecksFlag(t *testing.T, value string) {
	t.Helper()

	if err := gocognit.Analyzer.Flags.Set("ignore-error-checks", value); err != nil {
		t.Fatalf("set -ignore-error-checks=%s: %v", value, err)
	}
}

func TestComplexityWithOptions(t *testing.T) {
	const src = `package p

func handle(err error, flag bool) error {
	if err != nil {
		return err
	}
	if flag {
		return nil
	}
	return nil
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "opts.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}

	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs:  make(map[*ast.Ident]types.Object),
		Uses:  make(map[*ast.Ident]types.Object),
	}
	conf := types.Config{Importer: importer.Default()}
	if _, err := conf.Check("p", fset, []*ast.File{f}, info); err != nil {
		t.Fatal(err)
	}

	fn := f.Decls[0].(*ast.FuncDecl)

	if got := gocognit.ComplexityWithOptions(fn, gocognit.ComplexityOptions{}); got != 2 {
		t.Errorf("default ComplexityWithOptions = %d, want 2", got)
	}
	if got := gocognit.ComplexityWithOptions(fn, gocognit.ComplexityOptions{IgnoreErrorChecks: true, TypesInfo: info}); got != 1 {
		t.Errorf("IgnoreErrorChecks ComplexityWithOptions = %d, want 1", got)
	}

	stats := gocognit.ComplexityStatsWithOptions(f, fset, nil, gocognit.ComplexityOptions{
		Diagnostics:       true,
		IgnoreErrorChecks: true,
		TypesInfo:         info,
	})
	if len(stats) != 1 || stats[0].Complexity != 1 {
		t.Fatalf("ComplexityStatsWithOptions = %+v, want 1 stat with Complexity 1", stats)
	}
	if len(stats[0].Diagnostics) != 1 {
		t.Fatalf("ComplexityStatsWithOptions diagnostics = %d, want 1", len(stats[0].Diagnostics))
	}
}

// TestComplexityDirectRecursion pins the single-function API (Complexity). It
// has no package context, so only direct self-calls are counted; direct
// method and generic self-calls are covered by the shared resolver, but
// indirect cycles are out of reach.
func TestComplexityDirectRecursion(t *testing.T) {
	fset := token.NewFileSet()
	byName := make(map[string]*ast.FuncDecl)

	for _, name := range []string{"testdata/src/f/f.go", "testdata/src/f/f2.go"} {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}

		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				byName[fn.Name.Name] = fn
			}
		}
	}

	want := map[string]int{
		"Fib":              2, // if + direct recursion
		"Sum":              2, // if + generic direct recursion
		"Loop":             1, // direct method self-call
		"MutualA":          1, // indirect only: not visible without the package
		"MutualB":          0,
		"Walk":             1, // only the for; mutual method recursion is indirect
		"Step":             0,
		"notRecursive":     1,
		"CallerCallsCycle": 1, // calls into a cycle but is not recursive itself
		"helper":           0,
	}

	for name, expected := range want {
		fn, ok := byName[name]
		if !ok {
			t.Fatalf("function %s not found", name)
		}

		if got := gocognit.Complexity(fn); got != expected {
			t.Errorf("Complexity(%s) = %d, want %d", name, got, expected)
		}
	}
}
