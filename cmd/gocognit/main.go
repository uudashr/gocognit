// GoCognitive calculates the cognitive complexities of functions and
// methods in Go source code.
//
// Usage:
//
//	gocognit [<flag> ...] <Go file or directory> ...
//
// Flags:
//
//	-over N           show functions with complexity > N only
//	                  and return exit code 1 if the output is non-empty
//	-top N            show the top N most complex functions only
//	-avg              show the average complexity over all functions,
//	                  not depending on whether -over or -top are set;
//	                  with -json the average goes to stderr so stdout stays
//	                  one valid JSON document
//	-test             whether test files are included (default true)
//	-json             encode the output as JSON
//	-d                include the per-function diagnostics in each Stat; they are
//	                  only visible with -json, or when -f references
//	                  .Diagnostics (the default -f does not, so -d alone shows
//	                  nothing new)
//	-f format         string the format to use
//	                  (default "{{.Complexity}} {{.PkgName}} {{.FuncName}} {{.Pos}}")
//	-ignore expr      ignore files matching the given regexp
//	-exact-recursion  work out what each call points to, the way the compiler
//	                  does, so recursion is scored exactly. Slower, and the code
//	                  must build; without it, mutually recursive methods may be
//	                  under-counted
//
// The (default) output fields for each line are:
//
//	{{.Complexity}} {{.PkgName}} {{.FuncName}} {{.Pos}}
//
// or equal to <complexity> <package> <function> <file:row:column>
//
// The struct being passed to the template is:
//
//	type Stat struct {
//	  PkgName     string
//	  FuncName    string
//	  Complexity  int
//	  Pos         token.Position
//	  Diagnostics []Diagnostic
//	}
//
//	type Diagnostic struct {
//	  Inc     int
//	  Nesting int
//	  Text    string
//	  Pos     DiagnosticPosition
//	}
//
//	type DiagnosticPosition struct {
//	  Offset int
//	  Line   int
//	  Column int
//	}
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"text/template"

	"github.com/uudashr/gocognit/v2"
	"github.com/uudashr/gocognit/v2/internal/cognitive"
	"golang.org/x/tools/go/packages"
)

const usageDoc = `Calculate cognitive complexities of Go functions.

Usage:

  gocognit [<flag> ...] <Go file or directory> ...

Flags:

  -over N           show functions with complexity > N only
                    and return exit code 1 if the output is non-empty
  -top N            show the top N most complex functions only
  -avg              show the average complexity over all functions,
                    not depending on whether -over or -top are set;
                    with -json the average goes to stderr so stdout stays
                    one valid JSON document
  -test             whether test files are included (default true)
  -json             encode the output as JSON
  -d                include the per-function diagnostics in each Stat; they are
                    only visible with -json, or when -f references
                    .Diagnostics (the default -f does not, so -d alone shows
                    nothing new)
  -f format         string the format to use
                    (default "{{.Complexity}} {{.PkgName}} {{.FuncName}} {{.Pos}}")
  -ignore expr      ignore files matching the given regexp
  -exact-recursion  work out what each call points to, the way the compiler
                    does, so recursion is scored exactly. Slower, and the code
                    must build; without it, mutually recursive methods may be
                    under-counted

The (default) output fields for each line are:

  {{.Complexity}} {{.PkgName}} {{.FuncName}} {{.Pos}}

or equal to <complexity> <package> <function> <file:row:column>

The struct being passed to the template is:

  type Stat struct {
    PkgName     string
    FuncName    string
    Complexity  int
    Pos         token.Position
    Diagnostics []Diagnostic
  }

  type Diagnostic struct {
    Inc     int
    Nesting int
    Text    string
    Pos     DiagnosticPosition
  }

  type DiagnosticPosition struct {
    Offset int
    Line   int
    Column int
  }
`

const (
	defaultOverFlagVal = 0
	defaultTopFlagVal  = -1
)

const defaultFormat = "{{.Complexity}} {{.PkgName}} {{.FuncName}} {{.Pos}}"

// logPrefix starts every diagnostic the command writes to stderr, so the
// messages stay attributable when they are interleaved with other output.
const logPrefix = "gocognit: "

// cliOptions is the parsed command line of one run.
type cliOptions struct {
	over              int
	top               int
	avg               bool
	includeTests      bool
	format            string
	jsonEncode        bool
	enableDiagnostics bool
	ignoreExpr        string
	exactRecursion    bool
}

// registerFlags registers the flags on fs. These registrations are the
// authority the documented flag lists are checked against, see
// TestDocumentedFlagsMatchRegistered.
func registerFlags(fs *flag.FlagSet, opts *cliOptions) {
	fs.IntVar(&opts.over, "over", defaultOverFlagVal, "show functions with complexity > N only")
	fs.IntVar(&opts.top, "top", defaultTopFlagVal, "show the top N most complex functions only")
	fs.BoolVar(&opts.avg, "avg", false, "show the average complexity")
	fs.BoolVar(&opts.includeTests, "test", true, "indicates whether test files should be included")
	fs.StringVar(&opts.format, "f", defaultFormat, "the format to use")
	fs.BoolVar(&opts.jsonEncode, "json", false, "encode the output as JSON")
	fs.BoolVar(&opts.enableDiagnostics, "d", false, "enable diagnostic output")
	fs.StringVar(&opts.ignoreExpr, "ignore", "", "ignore files matching the given regexp")
	fs.BoolVar(&opts.exactRecursion, "exact-recursion", false, "work out what each call points to, like the compiler, so recursion is scored exactly (slower; the code must build)")
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run executes one command line and returns the process exit code: 0 on
// success, 1 when -over N produced output or a fatal error occurred, and 2 for
// usage and flag errors.
//
// It owns its flag set and writes only to the given writers, so the whole
// command can be exercised in process: nothing here touches os.Exit, the global
// flag.CommandLine, or the global logger.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("gocognit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { _, _ = fmt.Fprint(stderr, usageDoc) }

	var opts cliOptions

	registerFlags(fs, &opts)

	// flag prints the parse error and then calls fs.Usage itself, so only the
	// exit code is left here. -h is not special: the process-wide Usage it used
	// to call exited 2 after printing the usage text, and that is kept.
	if err := fs.Parse(args); err != nil {
		return 2
	}

	paths := fs.Args()
	if len(paths) == 0 {
		fs.Usage()

		return 2
	}

	r := &runner{
		stdout: stdout,
		stderr: stderr,
		log:    log.New(stderr, logPrefix, 0),
		opts:   opts,
	}

	return r.execute(paths)
}

// runner is the state of one invocation: where the report and the warnings go,
// and the flags it was given. Keeping that state per run rather than per process
// is what makes two in-process runs behave like two process runs.
type runner struct {
	stdout io.Writer
	stderr io.Writer
	log    *log.Logger
	opts   cliOptions
}

// execute analyses paths, writes the report, and returns the exit code. Fatal
// errors are reported through the runner's logger and exit with 1, which is what
// the former log.Fatal calls did.
func (r *runner) execute(paths []string) int {
	tmpl, err := template.New("gocognit").Parse(r.opts.format)
	if err != nil {
		r.log.Print(err)

		return 1
	}

	stats, err := r.analyze(paths)
	if err != nil {
		r.log.Print(err)

		return 1
	}

	sort.Sort(byComplexity(stats))

	ignoreRegexp, err := prepareRegexp(r.opts.ignoreExpr)
	if err != nil {
		r.log.Print(err)

		return 1
	}

	filteredStats := filterStats(stats, ignoreRegexp, r.opts.top, r.opts.over)

	var written int
	if r.opts.jsonEncode {
		written, err = writeJSONStats(r.stdout, filteredStats)
	} else {
		written, err = writeTextStats(r.stdout, filteredStats, tmpl)
	}

	if err != nil {
		r.log.Print(err)

		return 1
	}

	if r.opts.avg {
		// With -json, stdout must stay a single valid JSON document, so the
		// human-readable average joins the other notes on stderr. Without it,
		// all output is human-readable and the report keeps one stream.
		avgOut := r.stdout
		if r.opts.jsonEncode {
			avgOut = r.stderr
		}

		showAverage(avgOut, stats)
	}

	if r.opts.over > 0 && written > 0 {
		return 1
	}

	return 0
}

func (r *runner) analyzePath(path string) ([]gocognit.Stat, error) {
	if r.opts.exactRecursion {
		// A named file is checked for existence before the loader is asked about
		// it. The loader reports a missing file as "no packages load", which
		// would leave the command exiting 0 having analysed nothing; opening it
		// yields the same *os.PathError text the parser path produces.
		if !isDir(path) {
			f, err := os.Open(path)
			if err != nil {
				return nil, err
			}

			_ = f.Close()
		}

		stats, err := r.analyzeExactRecursionPath(path)
		if err == nil {
			return stats, nil
		}

		r.log.Printf("warning: %s: type-aware analysis failed, falling back to syntax: %v", path, err)
	}

	return r.analyzeSyntacticPath(path)
}

func (r *runner) analyzeSyntacticPath(path string) ([]gocognit.Stat, error) {
	if isDir(path) {
		return r.analyzeDir(path, nil)
	}

	return r.analyzeFile(path, nil)
}

func (r *runner) analyze(paths []string) ([]gocognit.Stat, error) {
	var out []gocognit.Stat

	for _, path := range paths {
		stats, err := r.analyzePath(path)
		if err != nil {
			return nil, err
		}

		out = append(out, stats...)
	}

	return out, nil
}

func isDir(filename string) bool {
	fi, err := os.Stat(filename)

	return err == nil && fi.IsDir()
}

// skipDir reports whether a directory met during a directory walk is left out.
// vendor/ holds third-party code, testdata/ holds fixtures, and Go's own ./...
// pattern ignores names starting with "." or "_" and directories named
// "testdata", so the walk matches that convention. Only walked directories are
// affected: a path the user names explicitly (gocognit ./vendor/dep,
// gocognit testdata/fixtures) is always analysed.
func skipDir(name string) bool {
	return name == "vendor" || name == "testdata" ||
		strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// matchesBuildContext reports whether the file belongs to the build under the
// host's build context, so //go:build constraints are honoured instead of every
// .go file being parsed. This is what the compiler does, and what
// -exact-recursion already did, so the two modes agree on the file set.
//
// The context is the host's: a _windows.go file is skipped on darwin and
// analysed on windows, and //go:build cgo follows whether cgo is enabled. That
// is the compiler's own rule, and it is why a result may differ between
// machines even though the sources are identical.
//
// An error means the constraints could not be evaluated; the file is then
// analysed, because reporting a file is better than dropping it silently.
func matchesBuildContext(path string) bool {
	ok, err := build.Default.MatchFile(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return true
	}

	return ok
}

// exactRecursionLoadMode is what go/packages needs to hand out a usable types.Info.
// NeedImports and NeedDeps matter: without them, loading a package that imports
// anything fails with `package "fmt" without types was imported`.
const exactRecursionLoadMode = packages.NeedName | packages.NeedFiles | packages.NeedImports |
	packages.NeedDeps | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo

// analyzeExactRecursionPath scores path using type information, so calls are resolved
// exactly (including mutual method recursion). It returns an error when path
// cannot be loaded with types, letting the caller fall back to syntax.
func (r *runner) analyzeExactRecursionPath(path string) ([]gocognit.Stat, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	cfg := &packages.Config{
		Mode:  exactRecursionLoadMode,
		Tests: r.opts.includeTests,
	}

	isFile := !isDir(path)
	if isFile {
		cfg.Dir = filepath.Dir(absPath)
	} else {
		cfg.Dir = absPath
	}

	pattern := "./..."
	if isFile {
		pattern = "file=" + absPath
	}

	pkgs, err := packages.Load(cfg, pattern)
	if err != nil {
		return nil, err
	}

	if len(pkgs) == 0 {
		if isFile {
			r.warnNotInBuild(path)
		}

		return nil, nil
	}

	var (
		stats     []gocognit.Stat
		usable    bool
		hadErrors bool
		inBuild   bool
	)

	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			hadErrors = true
		}

		if isFile && packageWithinTarget(pkg, absPath, true) {
			inBuild = true
		}

		// Skip packages without full type information, dependency packages,
		// and the generated test-main package (whose only file lives in the
		// build cache, outside the requested path).
		if pkg.TypesInfo == nil || pkg.Types == nil || !packageWithinTarget(pkg, absPath, isFile) {
			continue
		}

		usable = true
		stats = appendCognitiveStats(stats, cognitive.Stats(pkg.Syntax, pkg.Fset, pkg.TypesInfo, r.opts.enableDiagnostics))
	}

	if !usable {
		return nil, fmt.Errorf("no type information available for %s", path)
	}

	if hadErrors {
		r.log.Printf("warning: %s: some packages have type errors, results may be incomplete", path)
	}

	// A named file that no loaded package owns is not part of the build: its own
	// constraints excluded it. Say so, because reporting nothing and exiting 0 is
	// indistinguishable from a clean file. A directory argument is not warned
	// about, since excluding files is the point of the walk.
	if isFile && !inBuild {
		r.warnNotInBuild(path)
	}

	return filterStatFiles(dedupeStats(stats), absPath, isFile), nil
}

// warnNotInBuild explains a named file that produced no statistics because the
// build does not include it.
func (r *runner) warnNotInBuild(path string) {
	r.log.Printf("%s: not part of the build, nothing to report", path)
}

// packageWithinTarget reports whether pkg owns a file inside the requested
// path. This excludes dependencies and the generated test-main package.
func packageWithinTarget(pkg *packages.Package, target string, isFile bool) bool {
	for _, filename := range pkg.GoFiles {
		if statFileWithinTarget(filename, target, isFile) {
			return true
		}
	}

	return false
}

func statFileWithinTarget(filename, target string, isFile bool) bool {
	filename = filepath.Clean(filename)
	target = filepath.Clean(target)

	if isFile {
		return filename == target
	}

	return filename == target || strings.HasPrefix(filename, target+string(filepath.Separator))
}

// filterStatFiles keeps only the statistics for the requested path, so that a
// single-file argument reports just that file even though the whole package was
// needed to resolve its calls.
func filterStatFiles(stats []gocognit.Stat, target string, isFile bool) []gocognit.Stat {
	out := stats[:0]

	for _, stat := range stats {
		if statFileWithinTarget(stat.Pos.Filename, target, isFile) {
			out = append(out, stat)
		}
	}

	return out
}

// dedupeStats removes duplicates produced by the test variants go/packages
// returns (the base package, the internal-test variant, and the external-test
// variant all contain the same non-test files).
func dedupeStats(stats []gocognit.Stat) []gocognit.Stat {
	type key struct {
		filename string
		line     int
		column   int
		funcName string
	}

	seen := make(map[key]bool, len(stats))
	out := stats[:0]

	for _, stat := range stats {
		k := key{stat.Pos.Filename, stat.Pos.Line, stat.Pos.Column, stat.FuncName}
		if seen[k] {
			continue
		}

		seen[k] = true
		out = append(out, stat)
	}

	return out
}

// analyzeFile analyzes the file at fname. The other files of its package in the
// same directory are parsed as recursion context only, so a single-file argument
// scores indirect recursion the way a directory argument does. Only the
// requested file's functions are reported.
func (r *runner) analyzeFile(fname string, stats []gocognit.Stat) ([]gocognit.Stat, error) {
	absTarget, err := filepath.Abs(fname)
	if err != nil {
		return nil, err
	}

	fset := token.NewFileSet()

	f, err := parser.ParseFile(fset, fname, nil, parser.ParseComments)
	if err != nil {
		return nil, err
	}

	files := []*ast.File{f}

	for _, sibling := range r.packageSiblings(fname, absTarget) {
		siblingFile, err := parser.ParseFile(fset, sibling, nil, parser.ParseComments)
		if err != nil {
			// Best effort: one unparsable sibling must not stop a run that was
			// pointed at a file which parses on its own.
			continue
		}

		if siblingFile.Name.Name != f.Name.Name {
			continue
		}

		files = append(files, siblingFile)
	}

	fileStats := appendCognitiveStats(nil, cognitive.Stats(files, fset, nil, r.opts.enableDiagnostics))

	return append(stats, filterStatFilesForFile(fileStats, absTarget)...), nil
}

// packageSiblings returns, sorted, the Go files in fname's directory that can be
// part of the same package. The package clause is checked by the caller, which
// parses them anyway; the requested file (absTarget) is left out so its
// statistics are never built twice.
func (r *runner) packageSiblings(fname, absTarget string) []string {
	dir := filepath.Dir(fname)

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	var paths []string

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}

		if !r.opts.includeTests && strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}

		path := filepath.Join(dir, entry.Name())

		absPath, err := filepath.Abs(path)
		if err != nil || absPath == absTarget {
			continue
		}

		// A sibling is implicit recursion context, not a path the user named,
		// so it follows the compiler's file set the way the directory walk does.
		if !matchesBuildContext(path) {
			continue
		}

		paths = append(paths, path)
	}

	sort.Strings(paths)

	return paths
}

// filterStatFilesForFile keeps only the statistics for the file at absFile. The
// statistics carry the file names they were parsed under, which may be relative,
// so each is made absolute before the comparison.
func filterStatFilesForFile(stats []gocognit.Stat, absFile string) []gocognit.Stat {
	out := stats[:0]

	for _, stat := range stats {
		absFilename, err := filepath.Abs(stat.Pos.Filename)
		if err != nil {
			continue
		}

		if statFileWithinTarget(absFilename, absFile, true) {
			out = append(out, stat)
		}
	}

	return out
}

// appendCognitiveStats converts internal statistics to the public form and
// appends them to stats. The command converts on its own, calling
// internal/cognitive directly, so the package-aware and diagnostic paths use
// the internal results without going through the root package's single-file
// API. The public types are real types in the root package rather than aliases
// of the internal ones, so the two conversions are deliberately separate and
// pinned together by TestAppendCognitiveStatsMatchesRootPackage.
//
// Why real types instead of aliases: an alias would move the public types'
// String methods into internal/cognitive, so `go doc` would stop documenting
// them for external users.
func appendCognitiveStats(stats []gocognit.Stat, internal []cognitive.Stat) []gocognit.Stat {
	for _, stat := range internal {
		diagnostics := make([]gocognit.Diagnostic, 0, len(stat.Diagnostics))
		for _, diagnostic := range stat.Diagnostics {
			diagnostics = append(diagnostics, gocognit.Diagnostic{
				Inc:     diagnostic.Inc,
				Nesting: diagnostic.Nesting,
				Text:    diagnostic.Text,
				Pos: gocognit.DiagnosticPosition{
					Offset: diagnostic.Pos.Offset,
					Line:   diagnostic.Pos.Line,
					Column: diagnostic.Pos.Column,
				},
			})
		}

		stats = append(stats, gocognit.Stat{
			PkgName:     stat.PkgName,
			FuncName:    stat.FuncName,
			Complexity:  stat.Complexity,
			Pos:         stat.Pos,
			Diagnostics: diagnostics,
		})
	}

	return stats
}

func (r *runner) analyzeDir(dirname string, stats []gocognit.Stat) ([]gocognit.Stat, error) {
	byDir := make(map[string][]string)

	err := filepath.Walk(dirname, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if info.IsDir() {
			if path != dirname && skipDir(info.Name()) {
				return filepath.SkipDir
			}

			return nil
		}

		if !strings.HasSuffix(path, ".go") {
			return nil
		}

		if !r.opts.includeTests && strings.HasSuffix(path, "_test.go") {
			return nil
		}

		if !matchesBuildContext(path) {
			return nil
		}

		dir := filepath.Dir(path)
		byDir[dir] = append(byDir[dir], path)

		return nil
	})

	if err != nil {
		return nil, err
	}

	dirs := make([]string, 0, len(byDir))
	for dir := range byDir {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	for _, dir := range dirs {
		stats, err = r.analyzeDirFiles(byDir[dir], stats)
		if err != nil {
			return nil, err
		}
	}

	return stats, nil
}

// analyzeDirFiles parses and analyzes the Go files that live in one directory.
// Files are grouped by package so that recursion can be detected across the
// files of a package instead of one file at a time.
func (r *runner) analyzeDirFiles(filenames []string, stats []gocognit.Stat) ([]gocognit.Stat, error) {
	sort.Strings(filenames)

	fset := token.NewFileSet()

	byPkg := make(map[string][]*ast.File)
	var order []string

	for _, filename := range filenames {
		f, err := parser.ParseFile(fset, filename, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}

		name := f.Name.Name
		if _, ok := byPkg[name]; !ok {
			order = append(order, name)
		}

		byPkg[name] = append(byPkg[name], f)
	}

	for _, name := range order {
		stats = appendCognitiveStats(stats, cognitive.Stats(byPkg[name], fset, nil, r.opts.enableDiagnostics))
	}

	return stats, nil
}

func writeTextStats(w io.Writer, stats []gocognit.Stat, tmpl *template.Template) (int, error) {
	for i, stat := range stats {
		if err := tmpl.Execute(w, stat); err != nil {
			return i, err
		}

		if _, err := fmt.Fprintln(w); err != nil {
			return i, err
		}
	}

	return len(stats), nil
}

func writeJSONStats(w io.Writer, stats []gocognit.Stat) (int, error) {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "    ")
	if err := enc.Encode(stats); err != nil {
		return 0, err
	}

	return len(stats), nil
}

func prepareRegexp(expr string) (*regexp.Regexp, error) {
	if expr == "" {
		return nil, nil
	}

	return regexp.Compile(expr)
}

func filterStats(sortedStats []gocognit.Stat, ignoreRegexp *regexp.Regexp, top, over int) []gocognit.Stat {
	var filtered []gocognit.Stat

	i := 0
	for _, stat := range sortedStats {
		if i == top {
			break
		}

		if stat.Complexity <= over {
			break
		}

		if ignoreRegexp != nil && ignoreRegexp.MatchString(stat.Pos.Filename) {
			continue
		}

		filtered = append(filtered, stat)
		i++
	}

	return filtered
}

// showAverage writes the mean complexity. A failed write is dropped, as the
// report itself is what carries the exit code.
func showAverage(w io.Writer, stats []gocognit.Stat) {
	if len(stats) == 0 {
		// Nothing was scored, so there is no mean to report. Keep the line (the
		// average is the last line of the report, and scripts read it there)
		// without inventing a statistic: NaN reads as a defect, and 0 would
		// claim every function scored zero.
		_, _ = fmt.Fprintln(w, "Average: n/a")

		return
	}

	_, _ = fmt.Fprintf(w, "Average: %.3g\n", average(stats))
}

func average(stats []gocognit.Stat) float64 {
	total := 0
	for _, s := range stats {
		total += s.Complexity
	}

	return float64(total) / float64(len(stats))
}

type byComplexity []gocognit.Stat

func (s byComplexity) Len() int      { return len(s) }
func (s byComplexity) Swap(i, j int) { s[i], s[j] = s[j], s[i] }

// Less orders by descending complexity and breaks ties by source position, so
// the order is total: two statistics never compare both ways, which is what
// sort.Interface requires. The previous ">=" made Less(i, j) and Less(j, i)
// both true for equal complexities and left equal scores in an order that
// depended on the input, so removing a function could reshuffle unrelated ones.
func (s byComplexity) Less(i, j int) bool {
	if s[i].Complexity != s[j].Complexity {
		return s[i].Complexity > s[j].Complexity
	}

	if s[i].Pos.Filename != s[j].Pos.Filename {
		return s[i].Pos.Filename < s[j].Pos.Filename
	}

	if s[i].Pos.Line != s[j].Pos.Line {
		return s[i].Pos.Line < s[j].Pos.Line
	}

	return s[i].Pos.Column < s[j].Pos.Column
}
