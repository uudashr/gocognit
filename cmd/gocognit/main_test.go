package main

import (
	"bytes"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"reflect"
	"sort"
	"strings"
	"testing"
	"text/template"

	"github.com/uudashr/gocognit"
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

// TestUsageDocMatchesTypes keeps the schema that usageDoc advertises in step
// with the types the template and the JSON encoder actually receive. The two
// drifted once already: the doc claimed Diagnostic.Inc was a string and
// Stat.Diagnostics was a []Diagnostics, and nothing caught it.
func TestUsageDocMatchesTypes(t *testing.T) {
	documented := []struct {
		name string
		typ  reflect.Type
	}{
		{name: "Stat", typ: reflect.TypeOf(gocognit.Stat{})},
		{name: "Diagnostic", typ: reflect.TypeOf(gocognit.Diagnostic{})},
		{name: "DiagnosticPosition", typ: reflect.TypeOf(gocognit.DiagnosticPosition{})},
	}

	for _, tt := range documented {
		t.Run(tt.name, func(t *testing.T) {
			fromDoc := usageStructFields(t, tt.name)
			fromCode := structFieldTypes(tt.typ)

			for _, name := range sortedKeys(fromCode) {
				docType, ok := fromDoc[name]
				if !ok {
					t.Errorf("usageDoc does not document field %s.%s (%s)", tt.name, name, fromCode[name])

					continue
				}

				if docType != fromCode[name] {
					t.Errorf("usageDoc documents %s.%s as %q, want %q", tt.name, name, docType, fromCode[name])
				}
			}

			for _, name := range sortedKeys(fromDoc) {
				if _, ok := fromCode[name]; !ok {
					t.Errorf("usageDoc documents %s.%s, which gocognit.%s does not have", tt.name, name, tt.name)
				}
			}
		})
	}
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

// usageStructFields returns the field name -> type pairs of the struct block
// that usageDoc documents for typeName, with the types spelled as usageDoc
// spells them.
func usageStructFields(t *testing.T, typeName string) map[string]string {
	t.Helper()

	block := usageStructBlock(t, typeName)

	file, err := parser.ParseFile(token.NewFileSet(), "usageDoc.go", "package doc\n\n"+block+"\n", 0)
	if err != nil {
		t.Fatalf("usageDoc struct block for %s does not parse: %v", typeName, err)
	}

	fields := make(map[string]string)

	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}

		for _, spec := range gen.Specs {
			structType, ok := spec.(*ast.TypeSpec).Type.(*ast.StructType)
			if !ok {
				t.Fatalf("usageDoc block for %s is not a struct", typeName)
			}

			for _, field := range structType.Fields.List {
				fieldType := types.ExprString(field.Type)
				for _, name := range field.Names {
					fields[name.Name] = fieldType
				}
			}
		}
	}

	return fields
}

// usageStructBlock returns the "type <typeName> struct { ... }" text that
// usageDoc documents, brace-matched so a truncated block cannot be mistaken for
// a complete one.
func usageStructBlock(t *testing.T, typeName string) string {
	t.Helper()

	marker := "type " + typeName + " struct {"
	if n := strings.Count(usageDoc, marker); n != 1 {
		t.Fatalf("usageDoc documents %q %d times, want exactly 1", marker, n)
	}

	start := strings.Index(usageDoc, marker)
	depth := 0

	for i := start; i < len(usageDoc); i++ {
		switch usageDoc[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return usageDoc[start : i+1]
			}
		}
	}

	t.Fatalf("usageDoc struct block for %s is unbalanced", typeName)

	return ""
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
