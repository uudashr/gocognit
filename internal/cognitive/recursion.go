package cognitive

import (
	"go/ast"
	"go/types"
)

// RecursiveFuncs reports which top-level functions and methods in files take
// part in a recursion cycle, whether direct or indirect.
//
// A function is reported when it lies on a cycle of mutually recursive calls
// (a strongly connected component with more than one member) or when it calls
// itself directly. All declarations of the given files are expected to belong
// to the same package.
//
// When info is non-nil it is used to resolve calls with type information. That
// covers methods and references across files of the same package. When info is
// nil a syntactic approximation is used: package-level functions and direct
// calls through a method's own receiver are recognized, but mutual method
// recursion may go undetected. Calls into other packages are never resolved.
//
// See also [Scan], which scores a declaration with the result, and [Stats],
// which builds the statistics for a whole package.
func RecursiveFuncs(files []*ast.File, info *types.Info) map[*ast.FuncDecl]bool {
	decls, byName, byObj := collectDecls(files, info)

	if len(decls) == 0 {
		return nil
	}

	adjacency := make(map[*ast.FuncDecl][]*ast.FuncDecl, len(decls))
	for _, fn := range decls {
		adjacency[fn] = calleesInPackage(fn, info, byName, byObj)
	}

	return recursiveNodes(decls, adjacency)
}

// collectDecls gathers the function declarations of files that have a body and
// indexes them for the call resolver, by type object when info is available and
// by name otherwise.
func collectDecls(files []*ast.File, info *types.Info) ([]*ast.FuncDecl, map[string]*ast.FuncDecl, map[*types.Func]*ast.FuncDecl) {
	var decls []*ast.FuncDecl
	byName := make(map[string]*ast.FuncDecl)
	byObj := make(map[*types.Func]*ast.FuncDecl)

	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}

			decls = append(decls, fn)
			indexDecl(fn, info, byName, byObj)
		}
	}

	return decls, byName, byObj
}

// indexDecl records fn in the index the call resolver will look it up in. Type
// information and the syntactic name index are mutually exclusive: the name
// index only exists for package-level functions, and only when no type
// information is available.
func indexDecl(fn *ast.FuncDecl, info *types.Info, byName map[string]*ast.FuncDecl, byObj map[*types.Func]*ast.FuncDecl) {
	if info != nil {
		if obj, ok := info.Defs[fn.Name].(*types.Func); ok {
			byObj[obj] = fn
		}

		return
	}

	if fn.Recv == nil {
		byName[fn.Name.Name] = fn
	}
}

// DirectRecursive reports whether fn calls itself. It is the recursion
// detection available to the single-function API, which has no package
// context; [RecursiveFuncs] is used when the whole package is available. Both
// share the same call resolver, so direct self-calls are recognized in the
// same shapes (plain calls, generic instantiations and calls through a
// method's own receiver).
func DirectRecursive(fn *ast.FuncDecl) bool {
	if fn.Body == nil {
		return false
	}

	byName := make(map[string]*ast.FuncDecl)
	if fn.Recv == nil {
		byName[fn.Name.Name] = fn
	}

	for _, callee := range calleesInPackage(fn, nil, byName, nil) {
		if callee == fn {
			return true
		}
	}

	return false
}

func calleesInPackage(fn *ast.FuncDecl, info *types.Info, byName map[string]*ast.FuncDecl, byObj map[*types.Func]*ast.FuncDecl) []*ast.FuncDecl {
	var out []*ast.FuncDecl

	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}

		if target := resolveCall(call.Fun, fn, info, byName, byObj); target != nil {
			out = append(out, target)
		}

		return true
	})

	return out
}

// resolveCall returns nil when fun is not a declaration in the analysed package.
func resolveCall(fun ast.Expr, current *ast.FuncDecl, info *types.Info, byName map[string]*ast.FuncDecl, byObj map[*types.Func]*ast.FuncDecl) *ast.FuncDecl {
	switch f := fun.(type) {
	case *ast.ParenExpr:
		return resolveCall(f.X, current, info, byName, byObj)
	case *ast.IndexExpr: // generic instantiation, e.g. F[int](x)
		return resolveCall(f.X, current, info, byName, byObj)
	case *ast.IndexListExpr:
		return resolveCall(f.X, current, info, byName, byObj)
	case *ast.Ident:
		return resolveIdent(f, info, byName, byObj)
	case *ast.SelectorExpr:
		return resolveSelector(f, current, info, byObj)
	}

	return nil
}

// resolveIdent resolves a plain name. Type information wins outright; without
// it the declaration attached to the identifier wins, and the package name
// index is the last resort.
func resolveIdent(id *ast.Ident, info *types.Info, byName map[string]*ast.FuncDecl, byObj map[*types.Func]*ast.FuncDecl) *ast.FuncDecl {
	if info != nil {
		if obj, ok := info.Uses[id].(*types.Func); ok {
			return byObj[obj]
		}

		return nil
	}

	if id.Obj != nil {
		if fd, ok := id.Obj.Decl.(*ast.FuncDecl); ok && fd.Body != nil {
			return fd
		}

		return nil
	}

	return byName[id.Name]
}

// resolveSelector resolves a qualified call. Type information wins outright;
// without it the only supported shape is a call through the current method's
// own receiver, e.g. (n *Node) Walk calling n.Walk.
func resolveSelector(sel *ast.SelectorExpr, current *ast.FuncDecl, info *types.Info, byObj map[*types.Func]*ast.FuncDecl) *ast.FuncDecl {
	if info != nil {
		if obj, ok := info.Uses[sel.Sel].(*types.Func); ok {
			return byObj[obj]
		}

		return nil
	}

	if current.Recv == nil || sel.Sel.Name != current.Name.Name {
		return nil
	}

	id, ok := sel.X.(*ast.Ident)
	if ok && isReceiverName(current, id.Name) {
		return current
	}

	return nil
}

func isReceiverName(fn *ast.FuncDecl, name string) bool {
	for _, field := range fn.Recv.List {
		for _, id := range field.Names {
			if id.Name == name {
				return true
			}
		}
	}

	return false
}

// recursiveNodes marks every node that lies on a cycle of adjacency: either a
// self-loop or a strongly connected component with more than one node. The
// traversal is Tarjan's, driven by an explicit work stack rather than by
// recursion, so that deeply nested call graphs cannot overflow the goroutine
// stack: the frames a recursive traversal would keep on the Go stack live in a
// tarjan value instead.
func recursiveNodes(nodes []*ast.FuncDecl, adjacency map[*ast.FuncDecl][]*ast.FuncDecl) map[*ast.FuncDecl]bool {
	t := newTarjan(nodes, adjacency)

	for _, root := range nodes {
		if t.visited(root) {
			continue
		}

		t.visit(root)
		for len(t.work) > 0 {
			t.step()
		}
	}

	t.markCyclesOfOne(nodes)

	if len(t.recursive) == 0 {
		return nil
	}

	return t.recursive
}

// tarjanFrame is one entry of the explicit work stack: the node whose edges are
// being followed and the position of the next edge to follow.
type tarjanFrame struct {
	node *ast.FuncDecl
	next int
}

// tarjan is the state of one traversal. work stands in for the call stack; the
// remaining fields are Tarjan's bookkeeping.
type tarjan struct {
	adjacency map[*ast.FuncDecl][]*ast.FuncDecl
	index     int
	indices   map[*ast.FuncDecl]int
	lowlink   map[*ast.FuncDecl]int
	onStack   map[*ast.FuncDecl]bool
	stack     []*ast.FuncDecl
	recursive map[*ast.FuncDecl]bool
	work      []tarjanFrame
}

func newTarjan(nodes []*ast.FuncDecl, adjacency map[*ast.FuncDecl][]*ast.FuncDecl) *tarjan {
	return &tarjan{
		adjacency: adjacency,
		indices:   make(map[*ast.FuncDecl]int, len(nodes)),
		lowlink:   make(map[*ast.FuncDecl]int, len(nodes)),
		onStack:   make(map[*ast.FuncDecl]bool, len(nodes)),
		recursive: make(map[*ast.FuncDecl]bool),
	}
}

// visited reports whether v has already been given a Tarjan index.
func (t *tarjan) visited(v *ast.FuncDecl) bool {
	_, ok := t.indices[v]
	return ok
}

// visit opens v: it numbers v, pushes it on the Tarjan stack and opens a work
// frame for its edges.
func (t *tarjan) visit(v *ast.FuncDecl) {
	t.indices[v] = t.index
	t.lowlink[v] = t.index
	t.index++
	t.stack = append(t.stack, v)
	t.onStack[v] = true
	t.work = append(t.work, tarjanFrame{node: v})
}

// step advances the traversal by one action on the frame at the top of the work
// stack: follow that node's next edge, or, once its edges are exhausted, close
// its component and return to the parent frame.
func (t *tarjan) step() {
	// Index rather than keep a pointer into t.work: descend may append a frame
	// and reallocate the slice.
	i := len(t.work) - 1
	v := t.work[i].node

	if t.work[i].next < len(t.adjacency[v]) {
		w := t.adjacency[v][t.work[i].next]
		t.work[i].next++
		t.descend(v, w)
		return
	}

	t.closeComponent(v)

	t.work = t.work[:i]
	t.relaxParent(v)
}

// descend follows the edge v -> w. An unvisited w opens a frame of its own; an
// edge back onto the Tarjan stack relaxes v's lowlink.
func (t *tarjan) descend(v, w *ast.FuncDecl) {
	if !t.visited(w) {
		t.visit(w)
		return
	}

	if t.onStack[w] && t.indices[w] < t.lowlink[v] {
		t.lowlink[v] = t.indices[w]
	}
}

// relaxParent folds v's lowlink into the frame below it, so the parent sees the
// lowest index reachable through v.
func (t *tarjan) relaxParent(v *ast.FuncDecl) {
	if len(t.work) == 0 {
		return
	}

	parent := t.work[len(t.work)-1].node
	if t.lowlink[v] < t.lowlink[parent] {
		t.lowlink[parent] = t.lowlink[v]
	}
}

// closeComponent pops the Tarjan stack down to v when v roots a strongly
// connected component, and marks the members of a component larger than one
// node.
func (t *tarjan) closeComponent(v *ast.FuncDecl) {
	if t.lowlink[v] != t.indices[v] {
		return
	}

	var component []*ast.FuncDecl
	for {
		w := t.stack[len(t.stack)-1]
		t.stack = t.stack[:len(t.stack)-1]
		t.onStack[w] = false
		component = append(component, w)
		if w == v {
			break
		}
	}

	if len(component) > 1 {
		for _, w := range component {
			t.recursive[w] = true
		}
	}
}

// markCyclesOfOne marks direct self-calls. The component pass above keeps only
// components with more than one node, but a self-loop is a cycle of one.
func (t *tarjan) markCyclesOfOne(nodes []*ast.FuncDecl) {
	for _, v := range nodes {
		for _, w := range t.adjacency[v] {
			if w == v {
				t.recursive[v] = true
				break
			}
		}
	}
}
