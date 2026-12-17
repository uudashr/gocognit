// Package cognitive implements the cognitive complexity engine behind the
// gocognit API. It is internal so the public package can stay a facade over the
// scoring code instead of owning it.
package cognitive

import (
	"go/ast"
	"go/token"
	"go/types"
)

type ScanOptions struct {
	// IncludeDiagnostics records one diagnostic per increment.
	IncludeDiagnostics bool

	// IgnoreErrorChecks skips complexity increments for idiomatic Go error
	// checks (`if err != nil { return err }`). Requires TypesInfo to be non-nil.
	IgnoreErrorChecks bool

	// TypesInfo provides type information for type-based error check detection.
	TypesInfo *types.Info

	// Recursive reports whether fn takes part in a recursion cycle. The
	// increment is a property of the function, not of each call, so it is
	// applied once after the walk.
	Recursive bool
}

// PosDiagnostic is one complexity increment with the position the AST walk saw:
// a token.Pos that has not been resolved against a *token.FileSet.
type PosDiagnostic struct {
	Inc     int
	Nesting int
	Text    string
	Pos     token.Pos
}

// PosResult is the outcome of a scan. Positions stay unresolved because the
// scoring arithmetic never needs a file set: the statistics builders resolve
// them, and the single-function view of the API exposes token.Pos values
// directly.
type PosResult struct {
	Diagnostics []PosDiagnostic
	Complexity  int
}

// Scan scores the function declaration and reports the increments that produced
// the score. The scan itself is package-blind; callers decide whether fn is
// recursive and say so in opts.
func Scan(fn *ast.FuncDecl, opts ScanOptions) PosResult {
	v := complexityVisitor{
		diagnosticsEnabled: opts.IncludeDiagnostics,
		ignoreErrorChecks:  opts.IgnoreErrorChecks,
		typesInfo:          opts.TypesInfo,
	}

	ast.Walk(&v, fn)

	if opts.Recursive {
		v.incComplexity("recursion", fn.Pos())
	}

	return PosResult{
		Diagnostics: v.diagnostics,
		Complexity:  v.complexity,
	}
}

type complexityVisitor struct {
	complexity      int
	nesting         int
	elseNodes       map[ast.Node]bool
	calculatedExprs map[ast.Expr]bool

	diagnosticsEnabled bool
	diagnostics        []PosDiagnostic

	ignoreErrorChecks bool
	typesInfo         *types.Info
}

func (v *complexityVisitor) incNesting() {
	v.nesting++
}

func (v *complexityVisitor) decNesting() {
	v.nesting--
}

func (v *complexityVisitor) incComplexity(text string, pos token.Pos) {
	v.complexity++

	if !v.diagnosticsEnabled {
		return
	}

	v.diagnostics = append(v.diagnostics, PosDiagnostic{
		Inc:  1,
		Text: text,
		Pos:  pos,
	})
}

func (v *complexityVisitor) nestIncComplexity(text string, pos token.Pos) {
	v.complexity += (v.nesting + 1)

	if !v.diagnosticsEnabled {
		return
	}

	v.diagnostics = append(v.diagnostics, PosDiagnostic{
		Inc:     v.nesting + 1,
		Nesting: v.nesting,
		Text:    text,
		Pos:     pos,
	})
}

func (v *complexityVisitor) markAsElseNode(n ast.Node) {
	if v.elseNodes == nil {
		v.elseNodes = make(map[ast.Node]bool)
	}

	v.elseNodes[n] = true
}

func (v *complexityVisitor) markedAsElseNode(n ast.Node) bool {
	if v.elseNodes == nil {
		return false
	}

	return v.elseNodes[n]
}

func (v *complexityVisitor) markCalculated(e ast.Expr) {
	if v.calculatedExprs == nil {
		v.calculatedExprs = make(map[ast.Expr]bool)
	}

	v.calculatedExprs[e] = true
}

func (v *complexityVisitor) isCalculated(e ast.Expr) bool {
	if v.calculatedExprs == nil {
		return false
	}

	return v.calculatedExprs[e]
}

func (v *complexityVisitor) Visit(n ast.Node) ast.Visitor {
	switch n := n.(type) {
	case *ast.IfStmt:
		return v.visitIfStmt(n)
	case *ast.SwitchStmt:
		return v.visitSwitchStmt(n)
	case *ast.TypeSwitchStmt:
		return v.visitTypeSwitchStmt(n)
	case *ast.SelectStmt:
		return v.visitSelectStmt(n)
	case *ast.ForStmt:
		return v.visitForStmt(n)
	case *ast.RangeStmt:
		return v.visitRangeStmt(n)
	case *ast.FuncLit:
		return v.visitFuncLit(n)
	case *ast.BranchStmt:
		return v.visitBranchStmt(n)
	case *ast.BinaryExpr:
		return v.visitBinaryExpr(n)
	}

	return v
}

func (v *complexityVisitor) visitIfStmt(n *ast.IfStmt) ast.Visitor {
	if v.ignoreErrorChecks && v.isIdiomaticErrorCheck(n) {
		if n := n.Init; n != nil {
			ast.Walk(v, n)
		}

		ast.Walk(v, n.Cond)

		v.incNesting()
		ast.Walk(v, n.Body)
		v.decNesting()

		return nil
	}

	v.incIfComplexity(n, "if", n.Pos())

	if n := n.Init; n != nil {
		ast.Walk(v, n)
	}

	ast.Walk(v, n.Cond)

	v.incNesting()
	ast.Walk(v, n.Body)
	v.decNesting()

	if _, ok := n.Else.(*ast.BlockStmt); ok {
		v.incComplexity("else", n.Else.Pos())

		v.incNesting()
		ast.Walk(v, n.Else)
		v.decNesting()
	} else if _, ok := n.Else.(*ast.IfStmt); ok {
		v.markAsElseNode(n.Else)
		ast.Walk(v, n.Else)
	}

	return nil
}

var errorInterface = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

func (v *complexityVisitor) isIdiomaticErrorCheck(n *ast.IfStmt) bool {
	if n.Else != nil || v.markedAsElseNode(n) || v.typesInfo == nil {
		return false
	}

	errExpr := checkedErrorExpr(n.Cond, v.typesInfo)
	if errExpr == nil {
		return false
	}

	return bodyReturnsError(n.Body, errExpr, v.typesInfo)
}

func checkedErrorExpr(cond ast.Expr, info *types.Info) ast.Expr {
	bin, ok := unwrapParen(cond).(*ast.BinaryExpr)
	if !ok || bin.Op != token.NEQ {
		return nil
	}

	x := unwrapParen(bin.X)
	y := unwrapParen(bin.Y)

	if isErrorExpr(x, info) && isNilExpr(y, info) {
		return x
	}

	if isNilExpr(x, info) && isErrorExpr(y, info) {
		return y
	}

	return nil
}

func unwrapParen(e ast.Expr) ast.Expr {
	for {
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return e
		}
		e = p.X
	}
}

func isNilExpr(expr ast.Expr, info *types.Info) bool {
	ident, ok := expr.(*ast.Ident)
	if !ok || ident.Name != "nil" {
		return false
	}

	return info.TypeOf(ident) == types.Typ[types.UntypedNil]
}

func isErrorExpr(expr ast.Expr, info *types.Info) bool {
	t := info.TypeOf(expr)
	if t == nil || t == types.Typ[types.Invalid] || t == types.Typ[types.UntypedNil] {
		return false
	}

	return types.Implements(t, errorInterface)
}

func bodyReturnsError(body *ast.BlockStmt, errExpr ast.Expr, info *types.Info) bool {
	if body == nil || len(body.List) != 1 {
		return false
	}

	ret, ok := body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) == 0 {
		return false
	}

	for _, res := range ret.Results {
		if sameErrorExpr(unwrapParen(res), errExpr, info) {
			return true
		}
	}

	return false
}

func sameErrorExpr(a, b ast.Expr, info *types.Info) bool {
	switch a := a.(type) {
	case *ast.Ident:
		bIdent, ok := b.(*ast.Ident)
		if !ok {
			return false
		}

		objA := info.ObjectOf(a)
		objB := info.ObjectOf(bIdent)

		return objA != nil && objA == objB
	case *ast.SelectorExpr:
		bSel, ok := b.(*ast.SelectorExpr)
		if !ok {
			return false
		}

		objA := info.ObjectOf(a.Sel)
		objB := info.ObjectOf(bSel.Sel)

		return objA != nil && objA == objB && sameErrorExpr(a.X, bSel.X, info)
	default:
		return false
	}
}

func (v *complexityVisitor) visitSwitchStmt(n *ast.SwitchStmt) ast.Visitor {
	v.nestIncComplexity("switch", n.Pos())

	if n := n.Init; n != nil {
		ast.Walk(v, n)
	}

	if n := n.Tag; n != nil {
		ast.Walk(v, n)
	}

	v.incNesting()
	ast.Walk(v, n.Body)
	v.decNesting()

	return nil
}

func (v *complexityVisitor) visitTypeSwitchStmt(n *ast.TypeSwitchStmt) ast.Visitor {
	v.nestIncComplexity("switch", n.Pos())

	if n := n.Init; n != nil {
		ast.Walk(v, n)
	}

	if n := n.Assign; n != nil {
		ast.Walk(v, n)
	}

	v.incNesting()
	ast.Walk(v, n.Body)
	v.decNesting()

	return nil
}

func (v *complexityVisitor) visitSelectStmt(n *ast.SelectStmt) ast.Visitor {
	v.nestIncComplexity("select", n.Pos())

	v.incNesting()
	ast.Walk(v, n.Body)
	v.decNesting()

	return nil
}

func (v *complexityVisitor) visitForStmt(n *ast.ForStmt) ast.Visitor {
	v.nestIncComplexity("for", n.Pos())

	if n := n.Init; n != nil {
		ast.Walk(v, n)
	}

	if n := n.Cond; n != nil {
		ast.Walk(v, n)
	}

	if n := n.Post; n != nil {
		ast.Walk(v, n)
	}

	v.incNesting()
	ast.Walk(v, n.Body)
	v.decNesting()

	return nil
}

func (v *complexityVisitor) visitRangeStmt(n *ast.RangeStmt) ast.Visitor {
	v.nestIncComplexity("for", n.Pos())

	if n := n.Key; n != nil {
		ast.Walk(v, n)
	}

	if n := n.Value; n != nil {
		ast.Walk(v, n)
	}

	ast.Walk(v, n.X)

	v.incNesting()
	ast.Walk(v, n.Body)
	v.decNesting()

	return nil
}

func (v *complexityVisitor) visitFuncLit(n *ast.FuncLit) ast.Visitor {
	ast.Walk(v, n.Type)

	v.incNesting()
	ast.Walk(v, n.Body)
	v.decNesting()

	return nil
}

func (v *complexityVisitor) visitBranchStmt(n *ast.BranchStmt) ast.Visitor {
	if n.Label != nil {
		v.incComplexity(n.Tok.String(), n.Pos())
	}

	return v
}

func (v *complexityVisitor) visitBinaryExpr(n *ast.BinaryExpr) ast.Visitor {
	if isBinaryLogicalOp(n.Op) && !v.isCalculated(n) {
		ops := v.collectBinaryOps(n)

		var lastOp token.Token
		for _, op := range ops {
			if lastOp != op {
				v.incComplexity(op.String(), n.OpPos)
				lastOp = op
			}
		}
	}

	return v
}

func (v *complexityVisitor) collectBinaryOps(exp ast.Expr) []token.Token {
	v.markCalculated(exp)

	if paren, ok := exp.(*ast.ParenExpr); ok {
		return v.collectBinaryOps(paren.X)
	}

	if exp, ok := exp.(*ast.BinaryExpr); ok {
		return mergeBinaryOps(v.collectBinaryOps(exp.X), exp.Op, v.collectBinaryOps(exp.Y))
	}
	return nil
}

func (v *complexityVisitor) incIfComplexity(n *ast.IfStmt, text string, pos token.Pos) {
	if v.markedAsElseNode(n) {
		v.incComplexity(text, pos)
	} else {
		v.nestIncComplexity(text, pos)
	}
}

func mergeBinaryOps(x []token.Token, op token.Token, y []token.Token) []token.Token {
	var out []token.Token
	out = append(out, x...)

	if isBinaryLogicalOp(op) {
		out = append(out, op)
	}

	out = append(out, y...)
	return out
}

func isBinaryLogicalOp(op token.Token) bool {
	return op == token.LAND || op == token.LOR
}
