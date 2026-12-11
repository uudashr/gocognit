package gocognit

import (
	"fmt"
	"go/ast"
	"go/token"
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

// ComplexityOptions controls complexity calculation options.
type ComplexityOptions struct {
	Diagnostics       bool
	IgnoreErrorChecks bool
}

// ComplexityStats builds the complexity statistics.
func ComplexityStats(f *ast.File, fset *token.FileSet, stats []Stat) []Stat {
	return ComplexityStatsWithOptions(f, fset, stats, ComplexityOptions{})
}

// ComplexityStatsWithDiagnostic builds the complexity statistics with diagnostic.
func ComplexityStatsWithDiagnostic(f *ast.File, fset *token.FileSet, stats []Stat, enableDiagnostics bool) []Stat {
	return ComplexityStatsWithOptions(f, fset, stats, ComplexityOptions{
		Diagnostics: enableDiagnostics,
	})
}

// ComplexityStatsWithOptions builds the complexity statistics with options.
func ComplexityStatsWithOptions(f *ast.File, fset *token.FileSet, stats []Stat, opts ComplexityOptions) []Stat {
	return appendStats(stats, cognitive.StatsWithOptions([]*ast.File{f}, fset, nil, cognitive.StatsOptions{
		IncludeDiagnostics: opts.Diagnostics,
		IgnoreErrorChecks:  opts.IgnoreErrorChecks,
	}))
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

// Complexity calculates the cognitive complexity of a function. Recursion is
// detected for direct self-calls only: a lone declaration carries no
// information about the surrounding package, so indirect cycles cannot be
// seen.
func Complexity(fn *ast.FuncDecl) int {
	return ComplexityWithOptions(fn, ComplexityOptions{})
}

// ComplexityWithOptions calculates the cognitive complexity of a function with options.
func ComplexityWithOptions(fn *ast.FuncDecl, opts ComplexityOptions) int {
	res := cognitive.Scan(fn, cognitive.ScanOptions{
		IncludeDiagnostics: opts.Diagnostics,
		IgnoreErrorChecks:  opts.IgnoreErrorChecks,
		Recursive:          cognitive.DirectRecursive(fn),
	})

	return res.Complexity
}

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
	over              int  // -over flag
	ignoreErrorChecks bool // -ignore-error-checks flag
)

func init() {
	Analyzer.Flags.IntVar(&over, "over", over, "show functions with complexity > N only")
	Analyzer.Flags.BoolVar(&ignoreErrorChecks, "ignore-error-checks", false, "ignore idiomatic error checks")
	Analyzer.Flags.BoolVar(&ignoreErrorChecks, "ignore-err", false, "ignore idiomatic error checks (shorthand)")
}

func run(pass *analysis.Pass) (interface{}, error) {
	inspect := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)

	// Snapshot the flags once per run: the traversal below must not see values
	// that change while it runs.
	limit := over
	ignoreErr := ignoreErrorChecks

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

		fnComplexity := cognitive.Scan(funcDecl, cognitive.ScanOptions{
			IgnoreErrorChecks: ignoreErr,
			Recursive:         recursive[funcDecl],
		}).Complexity

		if fnComplexity > limit {
			pass.Reportf(funcDecl.Pos(), "cognitive complexity %d of func %s is high (> %d)", fnComplexity, fnName, limit)
		}
	})

	return nil, nil
}
