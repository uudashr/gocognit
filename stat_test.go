package gocognit_test

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"

	"github.com/uudashr/gocognit/v2"
)

// TestDiagnosticPositionString pins how a diagnostic position renders: an
// unset position renders as "-", a position with only a line renders as the
// line, and a column adds a ":N" suffix. The boundary between set and unset is
// decided by the line number, so it is pinned through the rendering it produces.
func TestDiagnosticPositionString(t *testing.T) {
	tests := []struct {
		name string
		pos  gocognit.DiagnosticPosition
		want string
	}{
		{name: "zero position", pos: gocognit.DiagnosticPosition{}, want: "-"},
		{name: "offset without line", pos: gocognit.DiagnosticPosition{Offset: 42}, want: "-"},
		{name: "line only", pos: gocognit.DiagnosticPosition{Line: 7}, want: "7"},
		{name: "line and column", pos: gocognit.DiagnosticPosition{Line: 7, Column: 3}, want: "7:3"},
		{name: "zero column adds no suffix", pos: gocognit.DiagnosticPosition{Line: 12, Column: 0}, want: "12"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.pos.String(); got != tt.want {
				t.Errorf("DiagnosticPosition%+v.String() = %q, want %q", tt.pos, got, tt.want)
			}
		})
	}
}

// TestDiagnosticString pins the diagnostic rendering of the template schema: a
// fundamental increment shows only its weight, a nesting increment also shows
// the nesting level.
func TestDiagnosticString(t *testing.T) {
	tests := []struct {
		name string
		diag gocognit.Diagnostic
		want string
	}{
		{name: "fundamental", diag: gocognit.Diagnostic{Inc: 2}, want: "+2"},
		{name: "nesting", diag: gocognit.Diagnostic{Inc: 2, Nesting: 3}, want: "+2 (nesting=3)"},
		{name: "nesting zero is fundamental", diag: gocognit.Diagnostic{Inc: 1, Nesting: 0}, want: "+1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.diag.String(); got != tt.want {
				t.Errorf("Diagnostic%+v.String() = %q, want %q", tt.diag, got, tt.want)
			}
		})
	}
}

// TestStatString pins the default line format: complexity, package, function,
// position. An unset position renders as "-", exactly as token.Position does.
func TestStatString(t *testing.T) {
	stat := gocognit.Stat{
		PkgName:    "fixtures",
		FuncName:   "Nest",
		Complexity: 8,
		Pos:        token.Position{Filename: "nest.go", Line: 5, Column: 1},
	}

	if got, want := stat.String(), "8 fixtures Nest nest.go:5:1"; got != want {
		t.Errorf("Stat.String() = %q, want %q", got, want)
	}

	noPos := gocognit.Stat{PkgName: "fixtures", FuncName: "Nest", Complexity: 8}
	if got, want := noPos.String(), "8 fixtures Nest -"; got != want {
		t.Errorf("Stat.String() without a position = %q, want %q", got, want)
	}
}

// statJSONSnapshot is the JSON contract golangci-lint and other consumers read.
// The field names, their order, and the omitted zero values are all part of it.
const statJSONSnapshot = `{"PkgName":"fixtures","FuncName":"Nest","Complexity":7,` +
	`"Pos":{"Filename":"nest.go","Offset":168,"Line":5,"Column":1},` +
	`"Diagnostics":[` +
	`{"Inc":1,"Text":"if","Pos":{"Offset":192,"Line":6,"Column":2}},` +
	`{"Inc":2,"Nesting":1,"Text":"if","Pos":{"Offset":205,"Line":7,"Column":3}}` +
	`]}`

// TestStatJSONSnapshot pins the JSON shape of a Stat and its round trip: the
// encoder's output is compared byte for byte, and decoding it must give back the
// value it came from.
func TestStatJSONSnapshot(t *testing.T) {
	stat := gocognit.Stat{
		PkgName:    "fixtures",
		FuncName:   "Nest",
		Complexity: 7,
		Pos:        token.Position{Filename: "nest.go", Offset: 168, Line: 5, Column: 1},
		Diagnostics: []gocognit.Diagnostic{
			{Inc: 1, Text: "if", Pos: gocognit.DiagnosticPosition{Offset: 192, Line: 6, Column: 2}},
			{Inc: 2, Nesting: 1, Text: "if", Pos: gocognit.DiagnosticPosition{Offset: 205, Line: 7, Column: 3}},
		},
	}

	data, err := json.Marshal(stat)
	if err != nil {
		t.Fatalf("marshal Stat: %v", err)
	}

	if got := string(data); got != statJSONSnapshot {
		t.Errorf("Stat JSON = %s\nwant       %s", got, statJSONSnapshot)
	}

	var roundTripped gocognit.Stat
	if err := json.Unmarshal(data, &roundTripped); err != nil {
		t.Fatalf("unmarshal Stat: %v", err)
	}

	if !reflect.DeepEqual(roundTripped, stat) {
		t.Errorf("JSON round trip = %+v, want %+v", roundTripped, stat)
	}
}

// TestStatJSONOmitsEmptyFields pins the omitempty contract that keeps the
// golangci-lint output small: no diagnostics means no "Diagnostics" key, and an
// increment without nesting means no "Nesting" key.
func TestStatJSONOmitsEmptyFields(t *testing.T) {
	bare := gocognit.Stat{
		PkgName:    "fixtures",
		FuncName:   "Plain",
		Complexity: 0,
		Diagnostics: []gocognit.Diagnostic{
			{Inc: 1, Text: "if", Pos: gocognit.DiagnosticPosition{Line: 3, Column: 2}},
		},
	}

	data, err := json.Marshal(bare)
	if err != nil {
		t.Fatalf("marshal Stat: %v", err)
	}

	if strings.Contains(string(data), `"Nesting"`) {
		t.Errorf("Stat JSON = %s, want the zero Nesting field hidden by omitempty", data)
	}

	noDiagnostics := gocognit.Stat{PkgName: "fixtures", FuncName: "Plain"}
	data, err = json.Marshal(noDiagnostics)
	if err != nil {
		t.Fatalf("marshal Stat: %v", err)
	}

	if strings.Contains(string(data), `"Diagnostics"`) {
		t.Errorf("Stat JSON = %s, want the empty Diagnostics field hidden by omitempty", data)
	}
}

// TestStatJSONFromRealDiagnostics checks the omitempty contract on statistics
// that came out of the analysis rather than hand-built values: the fixture has
// both fundamental and nesting increments, and only the nesting ones may carry a
// "Nesting" field.
func TestStatJSONFromRealDiagnostics(t *testing.T) {
	fset := token.NewFileSet()

	f, err := parser.ParseFile(fset, "testdata/fixtures/nest.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}

	stats := gocognit.ComplexityStatsWithDiagnostic(f, fset, nil, true)
	if len(stats) != 1 || len(stats[0].Diagnostics) == 0 {
		t.Fatalf("fixture produced no diagnostics: %+v", stats)
	}

	data, err := json.Marshal(stats[0])
	if err != nil {
		t.Fatalf("marshal Stat: %v", err)
	}

	var nesting, fundamental int

	for _, diag := range stats[0].Diagnostics {
		if diag.Nesting == 0 {
			fundamental++

			continue
		}

		nesting++
	}

	if fundamental == 0 || nesting == 0 {
		t.Fatalf("fixture diagnostics do not cover both kinds (fundamental %d, nesting %d)", fundamental, nesting)
	}

	if got := strings.Count(string(data), `"Nesting"`); got != nesting {
		t.Errorf("Stat JSON has %d Nesting fields, want %d (one per nesting increment, none for fundamental ones): %s", got, nesting, data)
	}
}
