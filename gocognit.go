package gocognit

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strconv"

	"github.com/uudashr/gocognit/v2/internal/cognitive"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
)

// Stat is statistic of the complexity.
type Stat struct {
	PkgName     string
	FuncName    string
	Complexity  int
	Pos         token.Position
	Diagnostics []Diagnostic `json:",omitempty"`
}

// Diagnostic contains information how the complexity increase.
type Diagnostic struct {
	Inc     int
	Nesting int `json:",omitempty"`
	Text    string
	Pos     DiagnosticPosition
}

// DiagnosticPosition is the position of the diagnostic.
type DiagnosticPosition struct {
	Offset int // offset, starting at 0
	Line   int // line number, starting at 1
	Column int // column number, starting at 1 (byte count)
}

func (pos DiagnosticPosition) isValid() bool {
	return pos.Line > 0
}

func (pos DiagnosticPosition) String() string {
	var s string
	if pos.isValid() {
		if s != "" {
			s += ":"
		}

		s += strconv.Itoa(pos.Line)
		if pos.Column != 0 {
			s += fmt.Sprintf(":%d", pos.Column)
		}
	}

	if s == "" {
		s = "-"
	}

	return s
}

func (d Diagnostic) String() string {
	if d.Nesting == 0 {
		return fmt.Sprintf("+%d", d.Inc)
	}

	return fmt.Sprintf("+%d (nesting=%d)", d.Inc, d.Nesting)
}

func (s Stat) String() string {
	return fmt.Sprintf("%d %s %s %s", s.Complexity, s.PkgName, s.FuncName, s.Pos)
}

// ComplexityStats builds the complexity statistics.
func ComplexityStats(f *ast.File, fset *token.FileSet, stats []Stat) []Stat {
	return ComplexityStatsWithDiagnostic(f, fset, stats, false)
}

// ComplexityStatsWithDiagnostic builds the complexity statistics with diagnostic.
func ComplexityStatsWithDiagnostic(f *ast.File, fset *token.FileSet, stats []Stat, enableDiagnostics bool) []Stat {
	return ComplexityStatsForFilesWithDiagnostic([]*ast.File{f}, fset, nil, stats, enableDiagnostics)
}

// ComplexityStatsForFiles builds the complexity statistics for a package made
// up of the given files. Recursion is detected across the whole set, so
// indirect recursion is counted. When info is non-nil it is used to resolve
// calls precisely; otherwise a syntactic approximation is used.
func ComplexityStatsForFiles(files []*ast.File, fset *token.FileSet, info *types.Info, stats []Stat) []Stat {
	return ComplexityStatsForFilesWithDiagnostic(files, fset, info, stats, false)
}

// ComplexityStatsForFilesWithDiagnostic builds the complexity statistics for a
// package made up of the given files, optionally with diagnostic output.
func ComplexityStatsForFilesWithDiagnostic(files []*ast.File, fset *token.FileSet, info *types.Info, stats []Stat, enableDiagnostics bool) []Stat {
	return appendStats(stats, cognitive.Stats(files, fset, info, enableDiagnostics))
}

// appendStats converts the internal statistics to their public form and appends
// them to out. The internal package cannot build Stat itself: that would make
// the public types aliases of internal ones and move their String methods out
// of this package, so the conversion lives here. cmd/gocognit keeps its own
// copy of it rather than importing this one.
func appendStats(out []Stat, stats []cognitive.Stat) []Stat {
	for _, stat := range stats {
		out = append(out, Stat{
			PkgName:     stat.PkgName,
			FuncName:    stat.FuncName,
			Complexity:  stat.Complexity,
			Pos:         stat.Pos,
			Diagnostics: convertDiagnostics(stat.Diagnostics),
		})
	}

	return out
}

// convertDiagnostics converts the internal diagnostics, keeping the field
// non-nil when there are none: omitempty hides it in JSON, but a template's
// {{if .Diagnostics}} must still see an empty slice rather than nil.
func convertDiagnostics(diags []cognitive.Diagnostic) []Diagnostic {
	out := make([]Diagnostic, 0, len(diags))

	for _, diag := range diags {
		out = append(out, Diagnostic{
			Inc:     diag.Inc,
			Nesting: diag.Nesting,
			Text:    diag.Text,
			Pos: DiagnosticPosition{
				Offset: diag.Pos.Offset,
				Line:   diag.Pos.Line,
				Column: diag.Pos.Column,
			},
		})
	}

	return out
}

// Complexity calculates the cognitive complexity of a function.
func Complexity(fn *ast.FuncDecl) int {
	res := ScanComplexity(fn, false)

	return res.Complexity
}

// ScanComplexity scans the function declaration. Recursion is detected for
// direct self-calls only: a lone declaration carries no information about the
// surrounding package, so indirect cycles cannot be seen. Prefer a
// package-aware entry point such as [ComplexityStatsForFiles], or combine
// [RecursiveFuncs] with [ScanComplexityWithRecursion].
func ScanComplexity(fn *ast.FuncDecl, includeDiagnostics bool) ScanResult {
	return scanComplexity(fn, cognitive.ScanOptions{
		IncludeDiagnostics: includeDiagnostics,
		Recursive:          cognitive.DirectRecursive(fn),
	})
}

// ScanComplexityWithRecursion scans the function declaration with recursion
// information from a package-level analysis (see [RecursiveFuncs]). When
// recursive is true, exactly one fundamental increment is added for the
// recursion cycle, regardless of how many recursive calls the function makes.
func ScanComplexityWithRecursion(fn *ast.FuncDecl, recursive bool, includeDiagnostics bool) ScanResult {
	return scanComplexity(fn, cognitive.ScanOptions{
		IncludeDiagnostics: includeDiagnostics,
		Recursive:          recursive,
	})
}

func scanComplexity(fn *ast.FuncDecl, opts cognitive.ScanOptions) ScanResult {
	res := cognitive.Scan(fn, opts)

	return ScanResult{
		Diagnostics: res.Diagnostics,
		Complexity:  res.Complexity,
	}
}

type ScanResult struct {
	Diagnostics []diagnostic
	Complexity  int
}

// diagnostic is the internal record of one increment. It keeps the unresolved
// token.Pos: this package's single-function API exposes positions that way and
// has no *token.FileSet to resolve them with.
type diagnostic = cognitive.PosDiagnostic

const Doc = `Find complex function using cognitive complexity calculation.

The gocognit analysis reports functions or methods which the complexity is over 
than the specified limit.`

// Analyzer reports a diagnostic for every function or method which is
// too complex specified by its -over flag.
var Analyzer = &analysis.Analyzer{
	Name:     "gocognit",
	Doc:      Doc,
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

var (
	over int // -over flag
)

func init() {
	Analyzer.Flags.IntVar(&over, "over", over, "show functions with complexity > N only")
}

func run(pass *analysis.Pass) (interface{}, error) {
	inspect := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)

	// Snapshot the flag once per run: the traversal below must not see a value
	// that changes while it runs.
	limit := over

	recursive := cognitive.RecursiveFuncs(pass.Files, pass.TypesInfo)

	nodeFilter := []ast.Node{
		(*ast.FuncDecl)(nil),
	}
	inspect.Preorder(nodeFilter, func(n ast.Node) {
		funcDecl := n.(*ast.FuncDecl)

		d := cognitive.ParseDirective(funcDecl.Doc)
		if d.Ignore {
			return
		}

		fnName := cognitive.FuncName(funcDecl)

		fnComplexity := ScanComplexityWithRecursion(funcDecl, recursive[funcDecl], false).Complexity

		if fnComplexity > limit {
			pass.Reportf(funcDecl.Pos(), "cognitive complexity %d of func %s is high (> %d)", fnComplexity, fnName, limit)
		}
	})

	return nil, nil
}
