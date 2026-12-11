package cognitive

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// TestScanRecursionIncrement locks the per-cycle, flat contract: two recursive
// call sites produce exactly one increment, with Nesting 0, and it is
// attributed to the function declaration.
func TestScanRecursionIncrement(t *testing.T) {
	const src = `package p

func Fib(n int) int {
	if n <= 1 {
		return n
	}

	return Fib(n-1) + Fib(n-2)
}
`

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "p.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}

	fn, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok {
		t.Fatal("expected a FuncDecl")
	}

	res := Scan(fn, ScanOptions{IncludeDiagnostics: true, Recursive: true})
	if res.Complexity != 2 {
		t.Errorf("Complexity = %d, want 2 (if + one recursion)", res.Complexity)
	}

	increments := 0
	for _, d := range res.Diagnostics {
		if d.Text != "recursion" {
			continue
		}

		increments++
		if d.Inc != 1 || d.Nesting != 0 {
			t.Errorf("recursion diagnostic = {Inc:%d Nesting:%d}, want {1 0}", d.Inc, d.Nesting)
		}

		if d.Pos != fn.Pos() {
			t.Errorf("recursion diagnostic at %v, want declaration position %v", d.Pos, fn.Pos())
		}
	}

	if increments != 1 {
		t.Errorf("recursion increments = %d, want 1", increments)
	}

	if got := Scan(fn, ScanOptions{Recursive: false}).Complexity; got != 1 {
		t.Errorf("non-recursive Complexity = %d, want 1", got)
	}
}

func TestScanIgnoreErrorChecks(t *testing.T) {
	const src = `package p

func simple(err error) error {
	if err != nil {
		return err
	}
	return nil
}

func withInit(do func() error) error {
	if err := do(); err != nil {
		return err
	}
	return nil
}

func reversed(err error) error {
	if nil != err {
		return err
	}
	return nil
}

func parenthesized(err error) error {
	if (err) != (nil) {
		return err
	}
	return nil
}

func namedVariants(errFoo, myErr, custom_err error) error {
	if errFoo != nil {
		return errFoo
	}
	if myErr != nil {
		return myErr
	}
	if custom_err != nil {
		return custom_err
	}
	return nil
}

func withElse(err error) int {
	if err != nil {
		return 1
	} else {
		return 0
	}
}

func withElseIf(cond bool, err error) int {
	if cond {
		return 1
	} else if err != nil {
		return 2
	}
	return 0
}

func nestedInsideErrCheck(err error, flag bool) int {
	if err != nil {
		if flag {
			return 2
		}
		return 1
	}
	return 0
}

func nonErrNilCheck(x *int) int {
	if x != nil {
		return *x
	}
	return 0
}
`

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "errchecks.go", src, 0)
	if err != nil {
		t.Fatalf("parse source: %v", err)
	}

	funcs := make(map[string]*ast.FuncDecl)
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			funcs[fn.Name.Name] = fn
		}
	}

	cases := []struct {
		name        string
		wantDefault int
		wantIgnored int
	}{
		{name: "simple", wantDefault: 1, wantIgnored: 0},
		{name: "withInit", wantDefault: 1, wantIgnored: 0},
		{name: "reversed", wantDefault: 1, wantIgnored: 0},
		{name: "parenthesized", wantDefault: 1, wantIgnored: 0},
		{name: "namedVariants", wantDefault: 3, wantIgnored: 0},
		{name: "withElse", wantDefault: 2, wantIgnored: 2},
		{name: "withElseIf", wantDefault: 2, wantIgnored: 2},
		{name: "nestedInsideErrCheck", wantDefault: 3, wantIgnored: 2},
		{name: "nonErrNilCheck", wantDefault: 1, wantIgnored: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fn, ok := funcs[tc.name]
			if !ok {
				t.Fatalf("function %s not found", tc.name)
			}

			if got := Scan(fn, ScanOptions{}).Complexity; got != tc.wantDefault {
				t.Errorf("default Complexity = %d, want %d", got, tc.wantDefault)
			}

			if got := Scan(fn, ScanOptions{IgnoreErrorChecks: true}).Complexity; got != tc.wantIgnored {
				t.Errorf("IgnoreErrorChecks Complexity = %d, want %d", got, tc.wantIgnored)
			}
		})
	}
}
