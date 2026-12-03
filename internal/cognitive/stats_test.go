package cognitive

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

// statComplexities maps FuncName to Complexity, which is how the test below
// asserts scores without depending on the order of the returned statistics.
func statComplexities(stats []Stat) map[string]int {
	out := make(map[string]int, len(stats))

	for _, stat := range stats {
		out[stat.FuncName] = stat.Complexity
	}

	return out
}

// TestStatsExactRecursion pins the contract -exact-recursion rests on, at
// engine level: with type information the mutual method recursion in the
// fixture is attributed to both methods, so each scores strictly higher than
// the syntactic approximation does. The CLI golden pins the same scores
// through the command.
func TestStatsExactRecursion(t *testing.T) {
	fset := token.NewFileSet()

	f, err := parser.ParseFile(fset, "../../testdata/fixtures/methodrec.go", nil, 0)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}

	files := []*ast.File{f}

	syntactic := statComplexities(Stats(files, fset, nil, false))
	exact := statComplexities(Stats(files, fset, typecheck(t, fset, files), false))

	// Each Step is one `if` (+1); the type-aware pass then adds the recursion
	// cycle (+1) the syntactic pass cannot see.
	wantExact := map[string]int{
		"(Alpha).Step": 2,
		"(Beta).Step":  2,
	}

	for name := range wantExact {
		if got, ok := syntactic[name]; !ok {
			t.Fatalf("the syntactic pass did not report %s", name)
		} else if got >= exact[name] {
			t.Errorf("%s: syntactic score %d, exact score %d, want the exact score strictly higher", name, got, exact[name])
		}

		if got := exact[name]; got != wantExact[name] {
			t.Errorf("exact %s = %d, want %d", name, got, wantExact[name])
		}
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
