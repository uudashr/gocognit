package cognitive

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// TestRecursiveNodes exercises the Tarjan core directly. Only pointer identity
// matters, so the nodes are synthetic declarations; names are deliberately all
// the same to prove the algorithm keys on identity rather than name.
func TestRecursiveNodes(t *testing.T) {
	tests := []struct {
		name      string
		nodeCount int
		edges     [][2]int // node index -> node index
		want      []int    // node indices expected to be recursive
	}{
		{name: "empty", nodeCount: 0},
		{name: "isolated", nodeCount: 1},
		{name: "self loop", nodeCount: 1, edges: [][2]int{{0, 0}}, want: []int{0}},
		{name: "pair", nodeCount: 2, edges: [][2]int{{0, 1}, {1, 0}}, want: []int{0, 1}},
		{name: "triple", nodeCount: 3, edges: [][2]int{{0, 1}, {1, 2}, {2, 0}}, want: []int{0, 1, 2}},
		{name: "tail into self loop", nodeCount: 2, edges: [][2]int{{0, 1}, {1, 1}}, want: []int{1}},
		{name: "tail into pair", nodeCount: 3, edges: [][2]int{{0, 1}, {1, 2}, {2, 1}}, want: []int{1, 2}},
		{name: "diamond is acyclic", nodeCount: 4, edges: [][2]int{{0, 1}, {0, 2}, {1, 3}, {2, 3}}},
		{name: "exit from cycle", nodeCount: 3, edges: [][2]int{{0, 1}, {1, 0}, {1, 2}}, want: []int{0, 1}},
		{name: "two disjoint cycles", nodeCount: 5, edges: [][2]int{{0, 1}, {1, 0}, {2, 3}, {3, 2}}, want: []int{0, 1, 2, 3}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			nodes := make([]*ast.FuncDecl, tt.nodeCount)
			adjacency := make(map[*ast.FuncDecl][]*ast.FuncDecl, tt.nodeCount)

			for i := range nodes {
				nodes[i] = &ast.FuncDecl{Name: ast.NewIdent("f")}
				adjacency[nodes[i]] = nil
			}

			for _, e := range tt.edges {
				adjacency[nodes[e[0]]] = append(adjacency[nodes[e[0]]], nodes[e[1]])
			}

			want := make(map[*ast.FuncDecl]bool, len(tt.want))
			for _, i := range tt.want {
				want[nodes[i]] = true
			}

			got := recursiveNodes(nodes, adjacency)

			for i, n := range nodes {
				if got[n] != want[n] {
					t.Errorf("node %d: recursive = %v, want %v", i, got[n], want[n])
				}
			}
		})
	}
}

// TestRecursiveFuncsSyntactic pins the behavior of the type-less fallback used
// by the command line tool. It resolves package-level functions across files
// and direct receiver calls, but (by design) cannot see mutual method
// recursion, which the analyzer resolves with type information.
func TestRecursiveFuncsSyntactic(t *testing.T) {
	fset := token.NewFileSet()

	var files []*ast.File
	for _, name := range []string{"../../testdata/src/f/f.go", "../../testdata/src/f/f2.go"} {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}

		files = append(files, f)
	}

	got := RecursiveFuncs(files, nil)

	want := map[string]bool{
		"Fib":              true,
		"MutualA":          true,
		"MutualB":          true,
		"Cycle1":           true,
		"Cycle2":           true,
		"Cycle3":           true,
		"Sum":              true,  // generic instantiation is resolved with types
		"CallerCallsCycle": false, // calls into a cycle without being in one
		"helper":           false,
		"notRecursive":     false,
		"Walk":             false, // mutual method calls need type information
		"Step":             false,
		"Loop":             true, // direct receiver self-call is recognized
	}

	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}

			if got[fn] != want[fn.Name.Name] {
				t.Errorf("RecursiveFuncs(%s) = %v, want %v", fn.Name.Name, got[fn], want[fn.Name.Name])
			}
		}
	}
}
