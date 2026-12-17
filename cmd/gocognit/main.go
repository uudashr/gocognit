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
//	-ignore-error-checks
//	                  ignore idiomatic error checks (if err != nil { return err };
//	                  requires type-checking)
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
  -ignore-error-checks
                    ignore idiomatic error checks (if err != nil { return err };
                    requires type-checking)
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

const logPrefix = "gocognit: "

type cliOptions struct {
	over              int
	top               int
	avg               bool
	includeTests      bool
	format            string
	jsonEncode        bool
	enableDiagnostics bool
	ignoreExpr        string
	ignoreErrorChecks bool
	exactRecursion    bool
}

// A flag added here must also be added to the documented flag lists: those lists
// are checked against these registrations.
func registerFlags(fs *flag.FlagSet, opts *cliOptions) {
	fs.IntVar(&opts.over, "over", defaultOverFlagVal, "show functions with complexity > N only")
	fs.IntVar(&opts.top, "top", defaultTopFlagVal, "show the top N most complex functions only")
	fs.BoolVar(&opts.avg, "avg", false, "show the average complexity")
	fs.BoolVar(&opts.includeTests, "test", true, "indicates whether test files should be included")
	fs.StringVar(&opts.format, "f", defaultFormat, "the format to use")
	fs.BoolVar(&opts.jsonEncode, "json", false, "encode the output as JSON")
	fs.BoolVar(&opts.enableDiagnostics, "d", false, "enable diagnostic output")
	fs.StringVar(&opts.ignoreExpr, "ignore", "", "ignore files matching the given regexp")
	fs.BoolVar(&opts.ignoreErrorChecks, "ignore-error-checks", false, "ignore idiomatic error checks (if err != nil { return err }; requires type-checking)")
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

// execute reports fatal errors through the runner's logger and exits 1, which is
// what the former log.Fatal calls did.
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
	if r.opts.exactRecursion || r.opts.ignoreErrorChecks {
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

// exactRecursionLoad is one go/packages invocation: the config to load with, the
// pattern naming what to load, and the target the loaded packages are narrowed
// back to.
type exactRecursionLoad struct {
	cfg     *packages.Config
	pattern string
	target  scanTarget
}

// exactRecursionLoadFor configures the load for path, which is either one file
// or a directory tree. A file is loaded through the package that holds it, so
// the load directory is its parent and the pattern names the file; anything else
// is loaded as ./... from the path itself.
func (r *runner) exactRecursionLoadFor(path string) (*exactRecursionLoad, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}

	cfg := &packages.Config{
		Mode:  exactRecursionLoadMode,
		Tests: r.opts.includeTests,
	}

	if !isDir(path) {
		cfg.Dir = filepath.Dir(absPath)

		return &exactRecursionLoad{cfg: cfg, pattern: "file=" + absPath, target: fileTarget(absPath)}, nil
	}

	cfg.Dir = absPath

	return &exactRecursionLoad{cfg: cfg, pattern: "./...", target: dirTarget(absPath)}, nil
}

// exactRecursionStats scores the loaded packages that belong to the target.
// usable reports whether anything could be scored and hadErrors whether any
// package reported errors, which the caller turns into a failure and a warning
// respectively.
func (r *runner) exactRecursionStats(pkgs []*packages.Package, tgt scanTarget) (stats []gocognit.Stat, usable, hadErrors bool) {
	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			hadErrors = true
		}

		// Skip a package with no type information, and any that the target does
		// not own.
		if pkg.TypesInfo == nil || pkg.Types == nil || !packageWithinTarget(pkg, tgt) {
			continue
		}

		usable = true
		stats = appendCognitiveStats(stats, cognitive.StatsWithOptions(pkg.Syntax, pkg.Fset, pkg.TypesInfo, cognitive.StatsOptions{
			IncludeDiagnostics: r.opts.enableDiagnostics,
			IgnoreErrorChecks:  r.opts.ignoreErrorChecks,
		}))
	}

	return stats, usable, hadErrors
}

// analyzeExactRecursionPath returns an error when path cannot be loaded with
// types, which is what lets the caller fall back to syntax.
func (r *runner) analyzeExactRecursionPath(path string) ([]gocognit.Stat, error) {
	load, err := r.exactRecursionLoadFor(path)
	if err != nil {
		return nil, err
	}

	pkgs, err := packages.Load(load.cfg, load.pattern)
	if err != nil {
		return nil, err
	}

	if len(pkgs) == 0 {
		// A file= pattern yields no packages when the named file is excluded, by
		// its own build constraints or by -test=false. Nothing loaded means
		// nothing to score, and saying so is the difference between "clean" and
		// "never looked at".
		if load.target.isFile {
			r.log.Printf("%s: excluded by build constraints or -test, nothing to report", path)
		}

		return nil, nil
	}

	stats, usable, hadErrors := r.exactRecursionStats(pkgs, load.target)

	if !usable {
		return nil, fmt.Errorf("no type information available for %s", path)
	}

	if hadErrors {
		r.log.Printf("warning: %s: some packages have type errors, results may be incomplete", path)
	}

	return filterStatFiles(dedupeStats(stats), load.target), nil
}

// scanTarget is what a run was asked to analyse: one file, or a directory tree.
// It is a type rather than a bool parameter so the call site reads as a sentence.
type scanTarget struct {
	path   string
	isFile bool
}

func fileTarget(path string) scanTarget {
	return scanTarget{path: filepath.Clean(path), isFile: true}
}

func dirTarget(path string) scanTarget {
	return scanTarget{path: filepath.Clean(path)}
}

func (t scanTarget) contains(filename string) bool {
	filename = filepath.Clean(filename)

	if t.isFile {
		return filename == t.path
	}

	return filename == t.path || strings.HasPrefix(filename, t.path+string(filepath.Separator))
}

// packageWithinTarget excludes dependency packages and the generated test-main
// package, whose only file lives in the build cache outside the requested path.
func packageWithinTarget(pkg *packages.Package, tgt scanTarget) bool {
	for _, filename := range pkg.GoFiles {
		if tgt.contains(filename) {
			return true
		}
	}

	return false
}

// filterStatFiles narrows the statistics to the target. A single-file argument
// still loads its whole package, so the report has to be narrowed back.
func filterStatFiles(stats []gocognit.Stat, tgt scanTarget) []gocognit.Stat {
	out := stats[:0]

	for _, stat := range stats {
		if tgt.contains(stat.Pos.Filename) {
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

// analyzeFile parses fname and reports only its functions. The other files of its
// package in the same directory are parsed as recursion context only, so a
// single-file argument scores indirect recursion the way a directory argument
// does.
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

	fileStats := appendCognitiveStats(nil, cognitive.StatsWithOptions(files, fset, nil, cognitive.StatsOptions{
		IncludeDiagnostics: r.opts.enableDiagnostics,
		IgnoreErrorChecks:  r.opts.ignoreErrorChecks,
	}))

	return append(stats, filterStatFilesForFile(fileStats, absTarget)...), nil
}

// packageSiblings returns the Go files in fname's directory that can be part of
// the same package. The package clause is checked by the caller, which parses
// them anyway; the requested file is left out so its statistics are never built
// twice.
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

// filterStatFilesForFile handles file names that were parsed under a relative
// path, so each one is made absolute before it is compared.
func filterStatFilesForFile(stats []gocognit.Stat, absFile string) []gocognit.Stat {
	out := stats[:0]
	tgt := fileTarget(absFile)

	for _, stat := range stats {
		absFilename, err := filepath.Abs(stat.Pos.Filename)
		if err != nil {
			continue
		}

		if tgt.contains(absFilename) {
			out = append(out, stat)
		}
	}

	return out
}

// appendCognitiveStats converts internal statistics to the public form. The
// command converts on its own rather than importing the root package's helper,
// because it reaches internal/cognitive directly for the package-aware and
// diagnostic paths; TestAppendCognitiveStatsMatchesRootPackage keeps the two
// conversions in step.
func appendCognitiveStats(stats []gocognit.Stat, internal []cognitive.Stat) []gocognit.Stat {
	for _, stat := range internal {
		// An empty result must stay an empty slice rather than nil, so this
		// conversion produces the same Go value as the root package's; the test
		// compares them with reflection. Templates and JSON cannot tell the two
		// apart.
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

// collectGoFilesByDir walks dirname and returns the .go files to analyse, keyed
// by the directory holding them. Grouping by directory lets analyzeDirFiles
// parse each package once.
func (r *runner) collectGoFilesByDir(dirname string) (map[string][]string, error) {
	byDir := make(map[string][]string)

	err := filepath.Walk(dirname, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if info.IsDir() {
			// The root of the walk is always entered, so a path named explicitly
			// is analysed even when it is called vendor/ or testdata/.
			if path != dirname && skipDir(info.Name()) {
				return filepath.SkipDir
			}

			return nil
		}

		if !r.selectsWalkedFile(path) {
			return nil
		}

		dir := filepath.Dir(path)
		byDir[dir] = append(byDir[dir], path)

		return nil
	})

	return byDir, err
}

// selectsWalkedFile reports whether a file met during the walk is analysed: it
// must be a .go file, kept by -test, and selected by the host's build context.
func (r *runner) selectsWalkedFile(path string) bool {
	if !strings.HasSuffix(path, ".go") {
		return false
	}

	if !r.opts.includeTests && strings.HasSuffix(path, "_test.go") {
		return false
	}

	return matchesBuildContext(path)
}

func (r *runner) analyzeDir(dirname string, stats []gocognit.Stat) ([]gocognit.Stat, error) {
	byDir, err := r.collectGoFilesByDir(dirname)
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

// analyzeDirFiles groups by package so that recursion is detected across the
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
		stats = appendCognitiveStats(stats, cognitive.StatsWithOptions(byPkg[name], fset, nil, cognitive.StatsOptions{
			IncludeDiagnostics: r.opts.enableDiagnostics,
			IgnoreErrorChecks:  r.opts.ignoreErrorChecks,
		}))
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
