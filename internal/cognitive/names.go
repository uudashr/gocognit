package cognitive

import (
	"fmt"
	"go/ast"
)

// FuncName returns the name representation of a function or method:
// "(Type).Name" for methods or simply "Name" for functions.
func FuncName(fn *ast.FuncDecl) string {
	if fn.Recv != nil {
		if fn.Recv.NumFields() > 0 {
			typ := fn.Recv.List[0].Type

			return fmt.Sprintf("(%s).%s", RecvString(typ), fn.Name)
		}
	}

	return fn.Name.Name
}

// RecvString returns a string representation of recv of the
// form "T", "*T", or "BADRECV" (if not a proper receiver type).
func RecvString(recv ast.Expr) string {
	switch t := recv.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return "*" + RecvString(t.X)
	case *ast.IndexExpr:
		return RecvString(t.X)
	case *ast.IndexListExpr:
		return RecvString(t.X)
	}

	return "BADRECV"
}
