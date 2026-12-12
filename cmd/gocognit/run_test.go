package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/uudashr/gocognit/v2"
)

// fixturesDir is the frozen CLI fixture module. It is a module of its own, so
// -exact-recursion can load it with types. Every test below passes it exactly as
// written here: the syntactic path echoes the argument, so the expected output
// carries the same relative path.
func fixturesDir() string {
	return filepath.Join("..", "..", "testdata", "fixtures")
}

// fixturePath returns the path of one fixture file, as the CLI reports it.
func fixturePath(name string) string {
	return filepath.Join(fixturesDir(), name)
}

// runCLI executes one command line in process and returns what it wrote and the
// exit code it would have exited with.
func runCLI(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()

	var out, errOut bytes.Buffer

	code = run(args, &out, &errOut)

	return out.String(), errOut.String(), code
}

// TestRunOver covers the -over contract: only functions above the limit are
// printed, and a non-empty report exits 1. The four fixtures above the limit have
// distinct complexities, so the whole report is compared byte for byte; the
// goldens cover the tie-heavy case instead.
func TestRunOver(t *testing.T) {
	stdout, _, code := runCLI(t, "-over", "2", fixturesDir())
	if code != 1 {
		t.Errorf("exit code = %d, want 1 (a non-empty -over report)", code)
	}

	want := "11 fixtures Labels " + fixturePath("loops.go") + ":36:1\n" +
		"8 fixtures Nest " + fixturePath("nest.go") + ":5:1\n" +
		"6 fixtures Parenthesized " + fixturePath("logic.go") + ":19:1\n" +
		"3 fixtures Mixed " + fixturePath("logic.go") + ":13:1\n"

	if stdout != want {
		t.Errorf("-over 2 report = %q, want %q", stdout, want)
	}

	stdout, _, code = runCLI(t, "-over", "100000", fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0 (an empty -over report)", code)
	}

	if stdout != "" {
		t.Errorf("-over 100000 report = %q, want nothing", stdout)
	}
}

// TestRunTop covers -top: it caps the report without changing the exit code, and
// -top 0 reports nothing at all.
func TestRunTop(t *testing.T) {
	stdout, _, code := runCLI(t, "-over", "0", "-top", "2", fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0 (-over 0 never fails)", code)
	}

	want := "11 fixtures Labels " + fixturePath("loops.go") + ":36:1\n" +
		"8 fixtures Nest " + fixturePath("nest.go") + ":5:1\n"

	if stdout != want {
		t.Errorf("-top 2 report = %q, want %q", stdout, want)
	}

	stdout, _, code = runCLI(t, "-over", "0", "-top", "0", fixturesDir())
	if code != 0 || stdout != "" {
		t.Errorf("-top 0 = (%q, exit %d), want no report and exit 0", stdout, code)
	}
}

// TestRunOverWithTop covers the combination: -over decides the exit code and
// -top decides how much of the report is printed.
func TestRunOverWithTop(t *testing.T) {
	stdout, _, code := runCLI(t, "-over", "1", "-top", "1", fixturesDir())
	if code != 1 {
		t.Errorf("exit code = %d, want 1 (-over 1 printed something)", code)
	}

	want := "11 fixtures Labels " + fixturePath("loops.go") + ":36:1\n"
	if stdout != want {
		t.Errorf("-over 1 -top 1 report = %q, want %q", stdout, want)
	}
}

// TestRunJSON covers -json: the report is one JSON array of statistics with the
// documented fields, and the exit code contract is unchanged.
func TestRunJSON(t *testing.T) {
	stdout, stderr, code := runCLI(t, "-over", "0", "-json", fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	if stderr != "" {
		t.Errorf("stderr = %q, want nothing: -json alone writes only the report", stderr)
	}

	var stats []gocognit.Stat
	if err := json.Unmarshal([]byte(stdout), &stats); err != nil {
		t.Fatalf("decode -json report: %v\n%s", err, stdout)
	}

	if !strings.HasPrefix(stdout, "[\n    {") {
		t.Errorf("-json report is not indented with four spaces: %q", firstLine(stdout))
	}

	if len(stats) == 0 {
		t.Fatal("-json report is empty, want the fixture statistics")
	}

	byName := make(map[string]gocognit.Stat, len(stats))
	for _, stat := range stats {
		byName[stat.FuncName] = stat
	}

	labels, ok := byName["Labels"]
	if !ok {
		t.Fatalf("-json report has no Labels statistic: %s", stdout)
	}

	if labels.Complexity != 11 {
		t.Errorf("Labels complexity = %d, want 11", labels.Complexity)
	}

	if labels.PkgName != "fixtures" {
		t.Errorf("Labels package = %q, want %q", labels.PkgName, "fixtures")
	}

	if want := fixturePath("loops.go"); labels.Pos.Filename != want {
		t.Errorf("Labels file = %q, want %q", labels.Pos.Filename, want)
	}
}

// TestRunDiagnostics covers -d: with -json it adds the per-function increments,
// which is the only way they become visible.
func TestRunDiagnostics(t *testing.T) {
	stdout, _, code := runCLI(t, "-over", "0", "-json", "-d", fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	var stats []gocognit.Stat
	if err := json.Unmarshal([]byte(stdout), &stats); err != nil {
		t.Fatalf("decode -json -d report: %v\n%s", err, stdout)
	}

	for _, stat := range stats {
		if stat.FuncName != "Nest" {
			continue
		}

		if len(stat.Diagnostics) == 0 {
			t.Fatalf("Nest has no diagnostics under -d: %+v", stat)
		}

		var sawIf bool

		for _, diag := range stat.Diagnostics {
			if diag.Text == "if" && diag.Inc > 0 {
				sawIf = true
			}
		}

		if !sawIf {
			t.Errorf("Nest diagnostics = %+v, want at least one `if` increment", stat.Diagnostics)
		}

		return
	}

	t.Fatalf("-json -d report has no Nest statistic: %s", stdout)
}

// TestRunFormat covers -f: the report is rendered with the given template.
func TestRunFormat(t *testing.T) {
	stdout, _, code := runCLI(t, "-over", "0", "-f", "{{.Complexity}}|{{.PkgName}}|{{.FuncName}}", fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	lines := nonEmptyLines(stdout)
	if len(lines) == 0 {
		t.Fatal("-f report is empty")
	}

	lineRe := regexp.MustCompile(`^\d+\|[a-z]+\|.+$`)
	for _, line := range lines {
		if !lineRe.MatchString(line) {
			t.Errorf("-f rendered %q, want <complexity>|<package>|<function>", line)
		}
	}
}

// TestRunIgnore covers -ignore: a function whose file matches the expression is
// dropped from the report, and everything else stays.
func TestRunIgnore(t *testing.T) {
	all, _, code := runCLI(t, "-over", "0", "-f", "{{.FuncName}} {{.Pos}}", fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	if !strings.Contains(all, "loops.go") {
		t.Fatalf("the unfiltered report does not mention loops.go, so the test proves nothing:\n%s", all)
	}

	filtered, _, code := runCLI(t, "-over", "0", "-f", "{{.FuncName}} {{.Pos}}", "-ignore", `loops\.go`, fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	if strings.Contains(filtered, "loops.go") {
		t.Errorf("-ignore 'loops\\.go' still reports loops.go:\n%s", filtered)
	}

	if len(nonEmptyLines(filtered)) >= len(nonEmptyLines(all)) {
		t.Errorf("-ignore dropped nothing: %d lines before, %d after", len(nonEmptyLines(all)), len(nonEmptyLines(filtered)))
	}
}

// TestRunTestFiles covers -test: the default includes the fixture test file, and
// -test=false leaves it out.
func TestRunTestFiles(t *testing.T) {
	all, _, code := runCLI(t, "-over", "0", "-f", "{{.FuncName}}", fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	if !strings.Contains(all, "TestX") {
		t.Fatalf("the default report does not mention the test file's TestX:\n%s", all)
	}

	withoutTests, _, code := runCLI(t, "-over", "0", "-f", "{{.FuncName}}", "-test=false", fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	if strings.Contains(withoutTests, "TestX") {
		t.Errorf("-test=false still reports the test file's TestX:\n%s", withoutTests)
	}
}

// TestRunExactRecursion covers -exact-recursion: the mutual method recursion the
// syntactic pass cannot attribute is scored, so both methods of the fixture pair
// gain an increment.
func TestRunExactRecursion(t *testing.T) {
	syntactic, _, code := runCLI(t, "-over", "0", "-f", "{{.Complexity}} {{.FuncName}}", fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	exact, _, code := runCLI(t, "-over", "0", "-f", "{{.Complexity}} {{.FuncName}}", "-exact-recursion", fixturesDir())
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	for _, method := range []string{"(Alpha).Step", "(Beta).Step"} {
		wantSyntactic, wantExact := "1 "+method, "2 "+method
		if !containsLine(syntactic, wantSyntactic) {
			t.Errorf("syntactic report has no %q:\n%s", wantSyntactic, syntactic)
		}

		if !containsLine(exact, wantExact) {
			t.Errorf("-exact-recursion report has no %q:\n%s", wantExact, exact)
		}
	}
}

// TestRunExactRecursionFallback covers the fallback path: when a path cannot be
// loaded with types, -exact-recursion says so on stderr and still reports the
// syntactic result on stdout.
func TestRunExactRecursionFallback(t *testing.T) {
	dir := t.TempDir()

	const src = `package p

func Fallback(n int) int {
	if n > 0 {
		return 1
	}

	return 0
}
`
	if err := os.WriteFile(filepath.Join(dir, "fallback.go"), []byte(src), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	stdout, stderr, code := runCLI(t, "-over", "0", "-exact-recursion", dir)
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	if !strings.Contains(stderr, "type-aware analysis failed, falling back to syntax") {
		t.Errorf("stderr = %q, want the fallback warning", stderr)
	}

	if !strings.Contains(stdout, "Fallback") {
		t.Errorf("stdout = %q, want the syntactic result despite the fallback", stdout)
	}
}

// TestRunAverage covers -avg: the mean over every analysed function is printed
// after the report. -avg ignores -over and -top, so the expected value comes from
// a -json run with -over -1, which is the only setting that reports the
// zero-complexity functions the default report omits.
//
// The empty-input case is pinned by TestRunAverageEmptyInput: there is no mean
// to report, so -avg keeps the line and says so instead of printing NaN (T7b).
func TestRunAverage(t *testing.T) {
	jsonOut, _, code := runCLI(t, "-over", "-1", "-json", fixturesDir())
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	var stats []gocognit.Stat
	if err := json.Unmarshal([]byte(jsonOut), &stats); err != nil {
		t.Fatalf("decode -json report: %v", err)
	}

	if len(stats) == 0 {
		t.Fatal("the fixture report is empty, so the average cannot be checked")
	}

	total := 0
	for _, stat := range stats {
		total += stat.Complexity
	}

	want := fmt.Sprintf("Average: %.3g", float64(total)/float64(len(stats)))

	stdout, _, code := runCLI(t, "-over", "0", "-avg", fixturesDir())
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	lines := nonEmptyLines(stdout)
	if len(lines) == 0 {
		t.Fatal("-avg report is empty")
	}

	if got := lines[len(lines)-1]; got != want {
		t.Errorf("-avg last line = %q, want %q", got, want)
	}

	if strings.Contains(stdout, "NaN") {
		t.Errorf("-avg report contains NaN:\n%s", stdout)
	}
}

// TestRunAverageJSONKeepsStdoutParseable pins T7e: -json must leave stdout as one
// valid JSON document, so -avg moves its human-readable line to stderr. The value
// is unchanged and the report array is untouched; only the stream changes,
// because a consumer piping stdout into a JSON parser must never meet
// "Average: ..." after the closing bracket.
func TestRunAverageJSONKeepsStdoutParseable(t *testing.T) {
	// -over -1 is the only setting that reports the zero-complexity functions
	// the default report omits, so the JSON array's length matches the
	// denominator -avg uses over the unfiltered statistics (see T7g).
	stdout, stderr, code := runCLI(t, "-over", "-1", "-json", "-avg", fixturesDir())
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	var stats []gocognit.Stat
	if err := json.Unmarshal([]byte(stdout), &stats); err != nil {
		t.Fatalf("stdout is not one valid JSON document: %v\nstdout:\n%s", err, stdout)
	}

	if len(stats) == 0 {
		t.Fatal("the fixture report is empty, so the average cannot be checked")
	}

	if strings.Contains(stdout, "Average") {
		t.Errorf("stdout contains the average, so it is not pure JSON:\n%s", stdout)
	}

	total := 0
	for _, stat := range stats {
		total += stat.Complexity
	}

	want := fmt.Sprintf("Average: %.3g", float64(total)/float64(len(stats)))
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr = %q, want it to contain %q", stderr, want)
	}
}

// TestRunAverageEmptyInput pins T7b: a path whose only file declares no function
// yields no statistics, so there is no mean to report. -avg keeps its line (the
// average is the last line of the report, and scripts read it there) without
// inventing a statistic: NaN reads as a defect and 0 would claim every function
// scored zero.
func TestRunAverageEmptyInput(t *testing.T) {
	dir := t.TempDir()

	src := "package empty\n\nvar X = 1\n"
	if err := os.WriteFile(filepath.Join(dir, "empty.go"), []byte(src), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	stdout, stderr, code := runCLI(t, "-over", "-1", "-avg", dir)
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	if got := strings.TrimSpace(stdout); got != "Average: n/a" {
		t.Errorf("-avg output = %q, want %q", got, "Average: n/a")
	}

	if strings.Contains(stdout+stderr, "NaN") {
		t.Errorf("output contains NaN:\nstdout: %q\nstderr: %q", stdout, stderr)
	}

	// With -json the note must not touch stdout, so stdout stays parseable and
	// the average lands on stderr (the rule T7e established).
	jsonOut, jsonErr, code := runCLI(t, "-over", "-1", "-json", "-avg", dir)
	if code != 0 {
		t.Errorf("exit code = %d, want 0", code)
	}

	var stats []gocognit.Stat
	if err := json.Unmarshal([]byte(jsonOut), &stats); err != nil {
		t.Fatalf("stdout is not one valid JSON document: %v\nstdout:\n%s", err, jsonOut)
	}

	if len(stats) != 0 {
		t.Errorf("statistics = %d, want none", len(stats))
	}

	if !strings.Contains(jsonErr, "Average: n/a") {
		t.Errorf("stderr = %q, want it to contain %q", jsonErr, "Average: n/a")
	}
}

// TestRunUsageErrors covers the usage and flag error contract: both exit 2 and
// print the usage text, and a flag error also names the offending flag.
func TestRunUsageErrors(t *testing.T) {
	stdout, stderr, code := runCLI(t)
	if code != 2 {
		t.Errorf("exit code without arguments = %d, want 2", code)
	}

	if stdout != "" {
		t.Errorf("stdout without arguments = %q, want nothing", stdout)
	}

	if stderr != usageDoc {
		t.Errorf("stderr without arguments = %q, want the usage text", stderr)
	}

	stdout, stderr, code = runCLI(t, "-no-such-flag")
	if code != 2 {
		t.Errorf("exit code for an unknown flag = %d, want 2", code)
	}

	if stdout != "" {
		t.Errorf("stdout for an unknown flag = %q, want nothing", stdout)
	}

	if !strings.Contains(stderr, "flag provided but not defined: -no-such-flag") {
		t.Errorf("stderr for an unknown flag = %q, want the flag error", stderr)
	}

	if !strings.Contains(stderr, usageDoc) {
		t.Errorf("stderr for an unknown flag does not include the usage text: %q", stderr)
	}

	// -h is a usage error too: the process-wide Usage it used to reach exited 2.
	_, stderr, code = runCLI(t, "-h")
	if code != 2 {
		t.Errorf("exit code for -h = %d, want 2", code)
	}

	if stderr != usageDoc {
		t.Errorf("stderr for -h = %q, want the usage text", stderr)
	}
}

// TestRunFatalErrors covers the fatal error contract: a bad template, an
// unreadable path, and an invalid -ignore expression are reported on stderr with
// the command's prefix, print nothing on stdout, and exit non-zero.
func TestRunFatalErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "template parse error",
			args:    []string{"-over", "0", "-f", "{{.Complexity", fixturesDir()},
			wantErr: "unclosed action",
		},
		{
			name:    "nonexistent path",
			args:    []string{"-over", "0", fixturePath("does-not-exist.go")},
			wantErr: "does-not-exist.go",
		},
		{
			name:    "invalid ignore regexp",
			args:    []string{"-over", "0", "-ignore", "[", fixturesDir()},
			wantErr: "error parsing regexp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdout, stderr, code := runCLI(t, tt.args...)
			if code != 1 {
				t.Errorf("exit code = %d, want 1", code)
			}

			if stdout != "" {
				t.Errorf("stdout = %q, want nothing", stdout)
			}

			if !strings.Contains(stderr, tt.wantErr) {
				t.Errorf("stderr = %q, want it to mention %q", stderr, tt.wantErr)
			}

			if !strings.HasPrefix(stderr, logPrefix) {
				t.Errorf("stderr = %q, want the %q prefix", stderr, logPrefix)
			}
		})
	}
}

// firstLine returns the first line of s, for compact failure messages.
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}

	return s
}

// nonEmptyLines splits a report into its non-empty lines.
func nonEmptyLines(s string) []string {
	var lines []string

	for _, line := range strings.Split(s, "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}

	return lines
}

// containsLine reports whether report has line as one of its lines.
func containsLine(report, line string) bool {
	for _, got := range strings.Split(report, "\n") {
		if got == line {
			return true
		}
	}

	return false
}
