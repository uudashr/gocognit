package main

import (
	"bytes"
	"errors"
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

	"github.com/uudashr/gocognit"
	"github.com/uudashr/gocognit/internal/cognitive"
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

// flagLineRe matches one entry of a documented "Flags:" block, e.g.
// "  -ignore expr      ignore files matching the given regexp".
var flagLineRe = regexp.MustCompile(`^  -([a-z][a-z0-9-]*)`)

// TestDocumentedFlagsMatchRegistered keeps every documented flag list in step
// with the flags main actually registers. The schema drifted in four separate
// copies before anything noticed, so the flag list is pinned the same way: the
// registrations in main.go are the only authority.
func TestDocumentedFlagsMatchRegistered(t *testing.T) {
	want := registeredFlagNames(t)

	for _, src := range schemaSources(t) {
		if src.name == "package doc comment" {
			// The package comment documents types, not flags.
			continue
		}

		t.Run(src.name, func(t *testing.T) {
			got := documentedFlagNames(t, src.name, src.text)
			assertSameStrings(t, src.name+" flags", got, want)
		})
	}
}

// registeredFlagNames returns the flag names main registers, in sorted order.
// The name is the first string literal argument of each `flag.XxxVar(...)` or
// `flag.Xxx(...)` call, so both the Var and the value-returning forms work.
func registeredFlagNames(t *testing.T) []string {
	t.Helper()

	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}

	var names []string

	ast.Inspect(file, func(n ast.Node) bool {
		call, isCall := n.(*ast.CallExpr)
		if !isCall {
			return true
		}

		sel, isSelector := call.Fun.(*ast.SelectorExpr)
		if !isSelector {
			return true
		}

		if pkg, isIdent := sel.X.(*ast.Ident); !isIdent || pkg.Name != "flag" {
			return true
		}

		for _, arg := range call.Args {
			lit, isLiteral := arg.(*ast.BasicLit)
			if !isLiteral || lit.Kind != token.STRING {
				continue
			}

			name, unquoteErr := strconv.Unquote(lit.Value)
			if unquoteErr != nil {
				t.Fatalf("unquote flag name %s: %v", lit.Value, unquoteErr)
			}

			names = append(names, name)

			break
		}

		return true
	})

	if len(names) == 0 {
		t.Fatal("found no flag registrations in main.go")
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
	qualifier := path.Base(typ.PkgPath()) + "."

	fields := make(map[string]string, typ.NumField())
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		fields[field.Name] = strings.ReplaceAll(field.Type.String(), qualifier, "")
	}

	return fields
}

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
				fromRoot := gocognit.ComplexityStatsForFilesWithDiagnostic(files, fset, nil, nil, enableDiagnostics)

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
