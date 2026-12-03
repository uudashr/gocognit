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
