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

// TestComplexityStatsDiagnosticsNonNil pins the nil-vs-empty contract of
// Stat.Diagnostics: the field is always a non-nil slice, even for a function
// with no increments. Templates and JSON cannot tell nil from empty, so this is
// a property of the API's shape rather than of its rendering: the reason to hold
// it is that both conversion paths must produce the same Go value.
func TestComplexityStatsDiagnosticsNonNil(t *testing.T) {
	const src = "package p\n\nfunc Plain() {}\n"

	fset := token.NewFileSet()

	f, err := parser.ParseFile(fset, "p.go", src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse source: %v", err)
	}

	for _, tt := range []struct {
		name              string
		enableDiagnostics bool
	}{
		{name: "default"},
		{name: "diagnostics enabled", enableDiagnostics: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var stats []gocognit.Stat
			if tt.enableDiagnostics {
				stats = gocognit.ComplexityStatsWithDiagnostic(f, fset, nil, true)
			} else {
				stats = gocognit.ComplexityStats(f, fset, nil)
			}

			assertDiagnosticsNonNil(t, stats)
		})
	}
}

// assertDiagnosticsNonNil holds one conversion path's output to the contract the
// test above pins: one statistic, an empty-but-non-nil Diagnostics, hidden from
// JSON by omitempty. Templates and JSON cannot tell nil from empty, so both
// halves are asserted — the Go shape and the rendering.
func assertDiagnosticsNonNil(t *testing.T, stats []gocognit.Stat) {
	t.Helper()

	if len(stats) != 1 {
		t.Fatalf("ComplexityStats returned %d stats, want 1", len(stats))
	}

	if reflect.ValueOf(stats[0].Diagnostics).IsNil() {
		t.Fatal("Stat.Diagnostics is nil, want an empty non-nil slice")
	}

	if len(stats[0].Diagnostics) != 0 {
		t.Fatalf("Stat.Diagnostics = %v, want none for a function without increments", stats[0].Diagnostics)
	}

	data, err := json.Marshal(stats[0])
	if err != nil {
		t.Fatalf("marshal stat: %v", err)
	}

	if strings.Contains(string(data), "Diagnostics") {
		t.Errorf("JSON = %s, want the empty Diagnostics field hidden by omitempty", data)
	}
}
