package cognitive

import (
	"go/ast"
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
