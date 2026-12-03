package gocognit

import (
	"go/ast"
	"go/types"

	"github.com/uudashr/gocognit/v2/internal/cognitive"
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
// See also [ScanComplexityWithRecursion], which scores a declaration with the
// result, and [ComplexityStatsForFiles], which builds the statistics for a
// whole package.
func RecursiveFuncs(files []*ast.File, info *types.Info) map[*ast.FuncDecl]bool {
	return cognitive.RecursiveFuncs(files, info)
}

// PossibleMethodRecursion reports whether the type-less recursion analysis may
// have missed a cycle. Without type information a call such as x.M(...) cannot
// be attributed, so two declarations that each call a same-named method can
// look unrelated. When those unresolved calls would close a cycle that the
// resolved analysis did not find, this returns true.
//
// It is a heuristic intended for user guidance (for example, suggesting a
// type-aware run); it never affects complexity scores.
func PossibleMethodRecursion(files []*ast.File) bool {
	return cognitive.PossibleMethodRecursion(files)
}
