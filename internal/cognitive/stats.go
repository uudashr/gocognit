package cognitive

import (
	"go/ast"
	"go/token"
	"go/types"
)

// Diagnostic is one complexity increment with its position resolved against a
// *token.FileSet.
type Diagnostic struct {
	Inc     int
	Nesting int
	Text    string
	Pos     token.Position
}

// Stat is the cognitive complexity of one function, with positions resolved
// against the *token.FileSet the statistics were built from.
type Stat struct {
	PkgName     string
	FuncName    string
	Complexity  int
	Pos         token.Position
	Diagnostics []Diagnostic
}

// resolveDiagnostics resolves the walk's increments against fset. The result is
// non-nil even when there are no increments: the public Stat.Diagnostics keeps
// that property, so a template's {{if .Diagnostics}} sees an empty slice rather
// than nil, and only JSON's omitempty hides the field.
func resolveDiagnostics(fset *token.FileSet, diags []PosDiagnostic) []Diagnostic {
	out := make([]Diagnostic, 0, len(diags))

	for _, diag := range diags {
		out = append(out, Diagnostic{
			Inc:     diag.Inc,
			Nesting: diag.Nesting,
			Text:    diag.Text,
			Pos:     fset.Position(diag.Pos),
		})
	}

	return out
}

// StatsOptions controls how Stats calculates complexity statistics.
type StatsOptions struct {
	IncludeDiagnostics bool
	IgnoreErrorChecks  bool
}

// Stats builds the statistics for the package made up of files. Recursion is
// detected across the whole set, so indirect recursion is counted. When info is
// non-nil it is used to resolve calls precisely; otherwise a syntactic
// approximation is used.
func Stats(files []*ast.File, fset *token.FileSet, info *types.Info, enableDiagnostics bool) []Stat {
	return StatsWithOptions(files, fset, info, StatsOptions{
		IncludeDiagnostics: enableDiagnostics,
	})
}

// StatsWithOptions builds the statistics for the package made up of files
// using the given options.
func StatsWithOptions(files []*ast.File, fset *token.FileSet, info *types.Info, opts StatsOptions) []Stat {
	recursive := RecursiveFuncs(files, info)

	var stats []Stat

	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}

			d := ParseDirective(fn.Doc)
			if d.Ignore {
				continue
			}

			res := Scan(fn, ScanOptions{
				IncludeDiagnostics: opts.IncludeDiagnostics,
				IgnoreErrorChecks:  opts.IgnoreErrorChecks,
				Recursive:          recursive[fn],
			})

			stats = append(stats, Stat{
				PkgName:     f.Name.Name,
				FuncName:    FuncName(fn),
				Complexity:  res.Complexity,
				Diagnostics: resolveDiagnostics(fset, res.Diagnostics),
				Pos:         fset.Position(fn.Pos()),
			})
		}
	}

	return stats
}
