package main

import (
	"bytes"
	"errors"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"text/template"

	"github.com/uudashr/gocognit/v2"
	"github.com/uudashr/gocognit/v2/internal/cognitive"
)

func testStat(filename string, line int, name string) gocognit.Stat {
	return gocognit.Stat{
		FuncName: name,
		Pos:      token.Position{Filename: filename, Line: line, Column: 1},
	}
}

func TestDedupeStats(t *testing.T) {
	in := []gocognit.Stat{
		testStat("/p/a.go", 1, "A"),
		testStat("/p/a.go", 1, "A"), // duplicate from a test variant
		testStat("/p/a.go", 2, "B"),
		testStat("/p/b.go", 1, "A"), // same name, different position
	}

	got := dedupeStats(in)
	if len(got) != 3 {
		t.Fatalf("dedupeStats returned %d stats, want 3: %v", len(got), got)
	}
}

func TestStatFileWithinTarget(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		target   string
		isFile   bool
		want     bool
	}{
		{name: "dir direct child", filename: "/p/a.go", target: "/p", want: true},
		{name: "dir nested child", filename: "/p/sub/a.go", target: "/p", want: true},
		{name: "dir outside", filename: "/q/a.go", target: "/p", want: false},
		{name: "dir prefix is not membership", filename: "/px/a.go", target: "/p", want: false},
		{name: "file exact", filename: "/p/a.go", target: "/p/a.go", isFile: true, want: true},
		{name: "file other", filename: "/p/b.go", target: "/p/a.go", isFile: true, want: false},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			if got := statFileWithinTarget(tt.filename, tt.target, tt.isFile); got != tt.want {
				t.Errorf("statFileWithinTarget(%q, %q, %v) = %v, want %v", tt.filename, tt.target, tt.isFile, got, tt.want)
			}
		})
	}
}

func TestFilterStatFiles(t *testing.T) {
	stats := []gocognit.Stat{
		testStat("/p/a.go", 1, "A"),
		testStat("/p/sub/b.go", 1, "B"),
		testStat("/other/c.go", 1, "C"),
	}

	dir := filterStatFiles(stats, "/p", false)
	if len(dir) != 2 {
		t.Fatalf("dir filter kept %d stats, want 2: %v", len(dir), dir)
	}

	file := filterStatFiles(stats, "/p/a.go", true)
	if len(file) != 1 || file[0].FuncName != "A" {
		t.Fatalf("file filter = %v, want only A", file)
	}
}

// schemaSources lists every place this repository documents the template/JSON
// schema. They are checked together because they drifted once already: three
// copies existed and the code changed underneath them.
func schemaSources(t *testing.T) []struct{ name, text string } {
	t.Helper()

	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}

	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}

	if file.Doc == nil {
		t.Fatal("cmd/gocognit/main.go has no package doc comment")
	}

	return []struct{ name, text string }{
		{name: "usageDoc", text: usageDoc},
		{name: "package doc comment", text: file.Doc.Text()},
		{name: "README.md", text: string(readme)},
	}
}

// TestDocumentedSchemasMatchTypes keeps every documented schema in step with the
// types the template and the JSON encoder actually receive. The docs drifted
// once already (Diagnostic.Inc documented as a string, Stat.Diagnostics as a
// []Diagnostics) and nothing caught it, so every copy is checked now.
func TestDocumentedSchemasMatchTypes(t *testing.T) {
	documented := []struct {
		name string
		typ  reflect.Type
	}{
		{name: "Stat", typ: reflect.TypeOf(gocognit.Stat{})},
		{name: "Diagnostic", typ: reflect.TypeOf(gocognit.Diagnostic{})},
		{name: "DiagnosticPosition", typ: reflect.TypeOf(gocognit.DiagnosticPosition{})},
	}

	for _, src := range schemaSources(t) {
		for _, tt := range documented {
			t.Run(src.name+"/"+tt.name, func(t *testing.T) {
				fromDoc, ok := documentedStructFields(t, src.name, src.text, tt.name)
				if !ok {
					if src.name == "usageDoc" {
						t.Fatalf("%s must document %s", src.name, tt.name)
					}

					t.Skipf("%s does not document %s", src.name, tt.name)
				}

				fromCode := structFieldTypes(tt.typ)

				for _, name := range sortedKeys(fromCode) {
					docType, documentedHere := fromDoc[name]
					if !documentedHere {
						t.Errorf("%s does not document field %s.%s (%s)", src.name, tt.name, name, fromCode[name])

						continue
					}

					if docType != fromCode[name] {
						t.Errorf("%s documents %s.%s as %q, want %q", src.name, tt.name, name, docType, fromCode[name])
					}
				}

				for _, name := range sortedKeys(fromDoc) {
					if _, existsInCode := fromCode[name]; !existsInCode {
						t.Errorf("%s documents %s.%s, which gocognit.%s does not have", src.name, tt.name, name, tt.name)
					}
				}
			})
		}
	}
}

// flagLineRe matches one entry of a documented "Flags:" block. The two copies
// are indented differently — usageDoc and README with two spaces, the package
// doc comment with a tab after `//` — so accept any leading whitespace and
// require the dash immediately after it, which continuation lines never have.
var flagLineRe = regexp.MustCompile(`^[[:space:]]+-([a-z][a-z0-9-]*)`)

// TestDocumentedFlagsMatchRegistered keeps every documented flag list in step
// with the flags the command actually registers. The schema drifted across four
// separate copies before anything noticed, so the flag list is pinned the same
// way: the flags registered on run()'s own FlagSet are the only authority.
//
// All three copies are checked, including the package doc comment. An earlier
// version of this test skipped that one on the assumption that the package
// comment documented types only; it documented flags too, and was the worst of
// the three (missing -ignore and -exact-recursion entirely).
func TestDocumentedFlagsMatchRegistered(t *testing.T) {
	want := registeredFlagNames(t)

	for _, src := range schemaSources(t) {
		t.Run(src.name, func(t *testing.T) {
			got := documentedFlagNames(t, src.name, src.text)
			assertSameStrings(t, src.name+" flags", got, want)
		})
	}
}

// registeredFlagNames returns the names registerFlags registers, in sorted
// order. It registers into a real FlagSet and asks that FlagSet, so the pinned
// list cannot drift from the flags run() actually offers, and a flag registered
// but documented nowhere shows up as an extra name.
func registeredFlagNames(t *testing.T) []string {
	t.Helper()

	fs := flag.NewFlagSet("gocognit", flag.ContinueOnError)

	var opts cliOptions

	registerFlags(fs, &opts)

	var names []string

	fs.VisitAll(func(f *flag.Flag) {
		names = append(names, f.Name)
	})

	if len(names) == 0 {
		t.Fatal("registerFlags registered no flags")
	}

	sort.Strings(names)

	return names
}

// documentedFlagNames returns the flag names a documented "Flags:" block lists.
func documentedFlagNames(t *testing.T, label, source string) []string {
	t.Helper()

	const marker = "Flags:"

	idx := strings.Index(source, marker)
	if idx < 0 {
		t.Fatalf("%s has no %q section", label, marker)
	}

	lines := strings.Split(source[idx+len(marker):], "\n")

	start := -1

	for i, line := range lines {
		if flagLineRe.MatchString(line) {
			start = i

			break
		}
	}

	if start < 0 {
		t.Fatalf("%s documents no flags", label)
	}

	var names []string

	for _, line := range lines[start:] {
		if strings.TrimSpace(line) == "" {
			break
		}

		if match := flagLineRe.FindStringSubmatch(line); match != nil {
			names = append(names, match[1])
		}
	}

	sort.Strings(names)

	return names
}

func assertSameStrings(t *testing.T, label string, got, want []string) {
	t.Helper()

	if slices.Equal(got, want) {
		return
	}

	t.Errorf("%s: got %v, want %v (missing %v, extra %v)",
		label, got, want, difference(want, got), difference(got, want))
}

func difference(subject, other []string) []string {
	var out []string

	for _, item := range subject {
		if !slices.Contains(other, item) {
			out = append(out, item)
		}
	}

	return out
}

// TestWriteTextStats pins the contract of the text writer: it reports how many
// statistics it wrote and surfaces a failing write instead of dropping it.
func TestWriteTextStats(t *testing.T) {
	tmpl := template.Must(template.New("gocognit").Parse(defaultFormat))
	stats := []gocognit.Stat{
		testStat("/p/a.go", 1, "A"),
		testStat("/p/b.go", 2, "B"),
	}

	var buf bytes.Buffer

	written, err := writeTextStats(&buf, stats, tmpl)
	if err != nil {
		t.Fatalf("writeTextStats returned an error: %v", err)
	}

	if written != len(stats) {
		t.Errorf("writeTextStats wrote %d stats, want %d", written, len(stats))
	}

	want := "0  A /p/a.go:1:1\n0  B /p/b.go:2:1\n"
	if buf.String() != want {
		t.Errorf("writeTextStats output = %q, want %q", buf.String(), want)
	}

	// A failed write, including the newline that separates two statistics, must
	// reach the caller rather than being discarded.
	writer := refuseNewlineWriter{}

	if _, err := writeTextStats(writer, stats, tmpl); err == nil {
		t.Error("writeTextStats dropped the error from the line terminator write")
	}
}

// documentedStructFields returns the field name -> type pairs of the struct
// block that source documents for typeName, with types spelled as documented.
// The second result is false when the source does not document that type.
func documentedStructFields(t *testing.T, label, source, typeName string) (map[string]string, bool) {
	t.Helper()

	marker := "type " + typeName + " struct {"
	if n := strings.Count(source, marker); n > 1 {
		t.Fatalf("%s documents %q %d times, want at most 1", label, marker, n)
	}

	block, ok := documentedStructBlock(source, typeName)
	if !ok {
		return nil, false
	}

	file, err := parser.ParseFile(token.NewFileSet(), label+".go", "package doc\n\n"+block+"\n", 0)
	if err != nil {
		t.Fatalf("%s struct block for %s does not parse: %v", label, typeName, err)
	}

	fields := make(map[string]string)

	for _, decl := range file.Decls {
		gen, isGen := decl.(*ast.GenDecl)
		if !isGen || gen.Tok != token.TYPE {
			continue
		}

		for _, spec := range gen.Specs {
			structType, isStruct := spec.(*ast.TypeSpec).Type.(*ast.StructType)
			if !isStruct {
				t.Fatalf("%s block for %s is not a struct", label, typeName)
			}

			for _, field := range structType.Fields.List {
				fieldType := types.ExprString(field.Type)
				for _, name := range field.Names {
					fields[name.Name] = fieldType
				}
			}
		}
	}

	return fields, true
}

// documentedStructBlock returns the "type <typeName> struct { ... }" text that
// source documents, brace-matched so a truncated block cannot be mistaken for a
// complete one.
func documentedStructBlock(source, typeName string) (string, bool) {
	marker := "type " + typeName + " struct {"
	start := strings.Index(source, marker)
	if start < 0 {
		return "", false
	}

	depth := 0

	for i := start; i < len(source); i++ {
		switch source[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return source[start : i+1], true
			}
		}
	}

	return "", false
}

// structFieldTypes returns the field name -> type pairs of a struct type. The
// gocognit package qualifier is dropped so the names line up with usageDoc,
// which shows types the way a template user sees them.
func structFieldTypes(typ reflect.Type) map[string]string {
	qualifier := path.Base(majorVersionSuffixRe.ReplaceAllString(typ.PkgPath(), "")) + "."

	fields := make(map[string]string, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		fields[field.Name] = strings.ReplaceAll(field.Type.String(), qualifier, "")
	}

	return fields
}

// majorVersionSuffixRe strips a Go modules major-version suffix ("/v2", "/v3",
// ...) from an import path: path.Base alone would otherwise yield "v2" instead
// of the package's actual name, since a package's declared name is not derived
// from its import path.
var majorVersionSuffixRe = regexp.MustCompile(`/v[2-9][0-9]*$`)

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	return keys
}

// refuseNewlineWriter accepts everything except the newline that terminates a
// line, so writeTextStats has to propagate the error from fmt.Fprintln.
type refuseNewlineWriter struct{}

func (refuseNewlineWriter) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("\n")) {
		return 0, errWriteRefused
	}

	return len(p), nil
}

var errWriteRefused = errors.New("write refused")

// TestAppendCognitiveStatsMatchesRootPackage proves the two conversion paths
// agree. ADR D12 keeps the public types as real types in the root package, so
// the root wrappers and this command each convert the internal statistics on
// their own; for the same input they must render the same JSON, or one path has
// drifted from the other.
//
// The root package's public API only converts one file at a time
// (ComplexityStatsWithDiagnostic), so the "package" case below builds fromRoot
// by calling it once per file and concatenating the results. That is
// equivalent to the whole-package call only because none of these fixtures
// call across files; the fixtures were chosen so the comparison is still a
// fair one, not because recursion handling is being skipped on purpose.
func TestAppendCognitiveStatsMatchesRootPackage(t *testing.T) {
	cases := []struct {
		name  string
		files []string
	}{
		{name: "single file", files: []string{"logic.go"}},
		{name: "package", files: []string{"logic.go", "loops.go", "nest.go", "switch.go"}},
	}

	for _, tt := range cases {
		for _, enableDiagnostics := range []bool{false, true} {
			t.Run(tt.name+"/"+strconv.FormatBool(enableDiagnostics), func(t *testing.T) {
				fset := token.NewFileSet()

				var files []*ast.File
				for _, name := range tt.files {
					f, err := parser.ParseFile(fset, filepath.Join("..", "..", "testdata", "fixtures", name), nil, parser.ParseComments)
					if err != nil {
						t.Fatalf("parse %s: %v", name, err)
					}

					files = append(files, f)
				}

				converted := appendCognitiveStats(nil, cognitive.Stats(files, fset, nil, enableDiagnostics))

				var fromRoot []gocognit.Stat
				for _, f := range files {
					fromRoot = gocognit.ComplexityStatsWithDiagnostic(f, fset, fromRoot, enableDiagnostics)
				}

				for i, stat := range converted {
					if reflect.ValueOf(stat.Diagnostics).IsNil() {
						t.Fatalf("stat %d: the command conversion produced nil Diagnostics, want an empty slice", i)
					}
				}

				convertedJSON := statsJSON(t, converted)
				rootJSON := statsJSON(t, fromRoot)

				if convertedJSON != rootJSON {
					t.Fatalf("conversion paths disagree:\ncmd:  %s\nroot: %s", convertedJSON, rootJSON)
				}

				if enableDiagnostics && !strings.Contains(convertedJSON, "Diagnostics") {
					t.Fatalf("fixture produced no diagnostics, so the comparison does not exercise them: %s", convertedJSON)
				}
			})
		}
	}
}

// statsJSON renders statistics with the command's JSON encoder, so the
// comparison covers the JSON contract and not just the Go values.
func statsJSON(t *testing.T, stats []gocognit.Stat) string {
	t.Helper()

	var buf bytes.Buffer
	if _, err := writeJSONStats(&buf, stats); err != nil {
		t.Fatalf("writeJSONStats: %v", err)
	}

	return buf.String()
}

func TestAnalyzeFileIgnoreErrorChecks(t *testing.T) {
	const content = `package test

func Do(err error) error {
	if err != nil {
		return err
	}
	return nil
}
`
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "test.go")
	if err := os.WriteFile(filePath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	rDefault := &runner{}
	statsDefault, err := rDefault.analyzeFile(filePath, nil)
	if err != nil {
		t.Fatalf("analyzeFile failed: %v", err)
	}
	if len(statsDefault) != 1 || statsDefault[0].Complexity != 1 {
		t.Fatalf("expected complexity 1 by default, got %v", statsDefault)
	}

	rIgnored := &runner{opts: cliOptions{ignoreErrorChecks: true}}
	statsIgnored, err := rIgnored.analyzeFile(filePath, nil)
	if err != nil {
		t.Fatalf("analyzeFile failed: %v", err)
	}
	if len(statsIgnored) != 1 || statsIgnored[0].Complexity != 0 {
		t.Fatalf("expected complexity 0 with ignoreErrorChecks, got %v", statsIgnored)
	}
}

func TestRunIgnoreErrorChecksFlags(t *testing.T) {
	const content = `package test

func Do(err error) error {
	if err != nil {
		return err
	}
	return nil
}
`
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "test.go")
	if err := os.WriteFile(filePath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, flagName := range []string{"-ignore-error-checks", "-ignore-err"} {
		t.Run(flagName, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run([]string{flagName, "-over", "0", filePath}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("run(%s) exit = %d, stderr = %q, stdout = %q, want 0", flagName, code, stderr.String(), stdout.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("run(%s) stdout = %q, want empty", flagName, stdout.String())
			}
		})
	}
}
