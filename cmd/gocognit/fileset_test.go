package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// writeGoTree writes src under a fresh temp dir and returns its root. Keys are
// slash-separated paths relative to the root, so a test can build the directory
// shapes the walker has to judge (vendor/, dot-dirs, build-tagged files).
func writeGoTree(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()

	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))

		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", name, err)
		}

		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	return dir
}

// runFuncNames runs the CLI with a function-name template and returns the
// reported names sorted, so a test can compare whole sets. -over -1 reports
// every statistic, including zero-complexity ones.
func runFuncNames(t *testing.T, args ...string) []string {
	t.Helper()

	out, stderr, code := runCLI(t, append([]string{"-over", "-1", "-f", "{{.FuncName}}"}, args...)...)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr)
	}

	names := nonEmptyLines(out)
	sort.Strings(names)

	return names
}

func assertFuncNames(t *testing.T, got, want []string) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("reported functions = %v, want %v", got, want)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("reported functions = %v, want %v", got, want)
		}
	}
}

// TestRunSkipsVendorDotAndUnderscoreDirs pins the directory-walk rule: vendor/
// holds third-party code and Go's own ./... ignores names beginning with "." or
// "_", so gocognit must not score functions from any of them.
func TestRunSkipsVendorDotAndUnderscoreDirs(t *testing.T) {
	root := writeGoTree(t, map[string]string{
		"normal.go":           "package p\n\nfunc Normal(n int) int {\n\tif n > 0 {\n\t\treturn 1\n\t}\n\n\treturn 0\n}\n",
		"vendor/x/dep.go":     "package dep\n\nfunc Vendored() int { return 0 }\n",
		".hidden/h.go":        "package hidden\n\nfunc Dotted() int { return 0 }\n",
		"_skip/u.go":          "package skipped\n\nfunc Underscored() int { return 0 }\n",
		"testdata/t.go":       "package fixtures\n\nfunc Fixture() int { return 0 }\n",
		"nested/deep/deep.go": "package deep\n\nfunc Nested() int { return 0 }\n",
		"nested/_skip/bad.go": "package bad\n\nfunc DeepUnderscored() int { return 0 }\n",
	})

	assertFuncNames(t, runFuncNames(t, root), []string{"Nested", "Normal"})
}

// TestRunExplicitPathBeatsDirectorySkip pins the other half of the rule: the
// skips apply to what the walk discovers, not to what the user names. Naming a
// vendored, dot-directory or underscore-path file must still score it, otherwise
// there is no way to inspect such code deliberately.
func TestRunExplicitPathBeatsDirectorySkip(t *testing.T) {
	root := writeGoTree(t, map[string]string{
		"vendor/x/dep.go": "package dep\n\nfunc Vendored() int { return 0 }\n",
		".hidden/h.go":    "package hidden\n\nfunc Dotted() int { return 0 }\n",
		"_skip/u.go":      "package skipped\n\nfunc Underscored() int { return 0 }\n",
		"testdata/t.go":   "package fixtures\n\nfunc Fixture() int { return 0 }\n",
	})

	cases := []struct {
		path string
		want []string
	}{
		{path: "vendor/x/dep.go", want: []string{"Vendored"}},
		{path: ".hidden/h.go", want: []string{"Dotted"}},
		{path: "_skip/u.go", want: []string{"Underscored"}},
		{path: "testdata/t.go", want: []string{"Fixture"}},
	}

	for _, tt := range cases {
		t.Run(tt.path, func(t *testing.T) {
			assertFuncNames(t, runFuncNames(t, filepath.Join(root, filepath.FromSlash(tt.path))), tt.want)
		})
	}

	// Naming the skipped directory itself must work too, not just a file in it.
	assertFuncNames(t, runFuncNames(t, filepath.Join(root, "_skip")), []string{"Underscored"})
}

// TestRunHonoursBuildConstraints pins that a file excluded by its //go:build
// line is not scored by a directory walk, while naming it explicitly still
// scores it. The constraint is a custom tag, so the result does not depend on
// the host's GOOS.
func TestRunHonoursBuildConstraints(t *testing.T) {
	root := writeGoTree(t, map[string]string{
		"always.go": "package p\n\nfunc Always() int { return 0 }\n",
		"tagged.go": "//go:build fixtures_never_set\n\npackage p\n\nfunc Tagged() int { return 0 }\n",
	})

	assertFuncNames(t, runFuncNames(t, root), []string{"Always"})
	assertFuncNames(t, runFuncNames(t, filepath.Join(root, "tagged.go")), []string{"Tagged"})
}

// TestRunMalformedBuildConstraintFailsOpen pins the error path of
// matchesBuildContext: when the constraint cannot be parsed MatchFile reports an
// error, and the file is analysed anyway. Reporting a file is better than
// dropping it silently because its header is unparsable.
func TestRunMalformedBuildConstraintFailsOpen(t *testing.T) {
	root := writeGoTree(t, map[string]string{
		"bad.go": "//go:build (((\n\npackage p\n\nfunc Bad() int { return 0 }\n",
	})

	assertFuncNames(t, runFuncNames(t, root), []string{"Bad"})
}

// TestRunExcludedSiblingIsNotRecursionContext pins that the build-context filter
// also applies to the sibling files read as recursion context. A and B call each
// other, but B lives in a build-excluded file, so A is not part of a cycle and
// must not receive the recursion increment: 1 from its single if, not 2.
func TestRunExcludedSiblingIsNotRecursionContext(t *testing.T) {
	root := writeGoTree(t, map[string]string{
		"a.go": "package p\n\nfunc A(n int) int {\n\tif n > 0 {\n\t\treturn B(n - 1)\n\t}\n\n\treturn 0\n}\n",
		"b.go": "//go:build fixtures_never_set\n\npackage p\n\nfunc B(n int) int {\n\tif n > 0 {\n\t\treturn A(n - 1)\n\t}\n\n\treturn 0\n}\n",
	})

	out, stderr, code := runCLI(t, "-over", "-1", "-f", "{{.FuncName}}={{.Complexity}}", filepath.Join(root, "a.go"))
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr)
	}

	if got := nonEmptyLines(out); len(got) != 1 || got[0] != "A=1" {
		t.Errorf("single-file report = %v, want [A=1]: an excluded sibling must not form a recursion cycle", got)
	}
}

// TestRunBodylessDeclarationIsNotScored pins the rule that a declaration with no
// body has nothing to score, so it must not appear and must not enter the -avg
// denominator. With the stub counted, the average of {2, 0} would be 1.
func TestRunBodylessDeclarationIsNotScored(t *testing.T) {
	root := writeGoTree(t, map[string]string{
		"a.go": "package p\n\nfunc Scored(n int) int {\n\tif n > 0 {\n\t\treturn 1\n\t}\n\n\tif n < 0 {\n\t\treturn -1\n\t}\n\n\treturn 0\n}\n",
		// The parser accepts a body-less declaration; gc would not, which is why
		// the real fixture needs //go:linkname. Scoring never type-checks.
		"stub.go": "package p\n\nfunc Stub()\n",
	})

	assertFuncNames(t, runFuncNames(t, root), []string{"Scored"})

	out, stderr, code := runCLI(t, "-over", "-1", "-avg", root)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr)
	}

	if got := nonEmptyLines(out); len(got) != 2 || got[1] != "Average: 2" {
		t.Errorf("report = %v, want a single stat and \"Average: 2\" (the stub must not halve it)", got)
	}
}

// TestRunBrokenFileInTestdataDoesNotAbort is the scenario PR #49 was written
// for: a repository whose testdata holds Go files that do not parse (parser,
// linter and codegen fixtures routinely do). Because testdata is not part of the
// build, the run must still report the real code and exit 0.
func TestRunBrokenFileInTestdataDoesNotAbort(t *testing.T) {
	root := writeGoTree(t, map[string]string{
		"real.go":              "package p\n\nfunc Real(n int) int {\n\tif n > 0 {\n\t\treturn 1\n\t}\n\n\treturn 0\n}\n",
		"testdata/bad.go":      "package fixtures\n\nfunc Broken( {\n",
		"testdata/nested/x.go": "package nested\n\nfunc Nested( {\n",
	})

	assertFuncNames(t, runFuncNames(t, root), []string{"Real"})

	// A broken fixture must not turn a clean run into a failure.
	if _, stderr, code := runCLI(t, "-over", "-1", root); code != 0 {
		t.Errorf("exit code = %d, want 0: testdata is not part of the build\nstderr: %s", code, stderr)
	}

	// The same tree with -exact-recursion must agree.
	if _, stderr, code := runCLI(t, "-over", "-1", "-exact-recursion", root); code != 0 {
		t.Errorf("-exact-recursion exit code = %d, want 0\nstderr: %s", code, stderr)
	}
}

// TestRunBrokenSourceFileStillFails is the counterpart the maintainer insisted
// on: skipping testdata must not be mistaken for tolerating errors. A file that
// IS part of the build and does not parse has to fail, loudly, with exit 1.
func TestRunBrokenSourceFileStillFails(t *testing.T) {
	root := writeGoTree(t, map[string]string{
		"good.go":   "package p\n\nfunc Good() int { return 0 }\n",
		"broken.go": "package p\n\nfunc Broken( {\n",
	})

	_, stderr, code := runCLI(t, "-over", "-1", root)
	if code != 1 {
		t.Fatalf("exit code = %d, want 1: a broken source file must not be tolerated", code)
	}

	if !strings.Contains(stderr, "expected") {
		t.Errorf("stderr = %q, want the parse error", stderr)
	}
}

// writeGoModule builds a temp module, so -exact-recursion has a package for the
// type checker to load. Without a go.mod the loader fails and the command falls
// back to the syntactic path, which would hide what these tests check.
func writeGoModule(t *testing.T, files map[string]string) string {
	t.Helper()

	all := map[string]string{"go.mod": "module example.com/m\n\ngo 1.21\n"}
	for name, content := range files {
		all[name] = content
	}

	return writeGoTree(t, all)
}

// TestRunExactRecursionMissingFileFails pins that a named file must exist before
// the type checker is asked about it. The loader reports a missing file as "no
// packages load", which used to leave the command exiting 0 having analysed
// nothing — a CI job would pass while measuring zero files.
func TestRunExactRecursionMissingFileFails(t *testing.T) {
	root := writeGoModule(t, map[string]string{
		"plain.go": "package m\n\nfunc Plain() int { return 0 }\n",
	})

	_, stderr, code := runCLI(t, "-exact-recursion", filepath.Join(root, "does-not-exist.go"))
	if code != 1 {
		t.Fatalf("exit code = %d, want 1: a named file that does not exist must not pass", code)
	}

	if !strings.Contains(stderr, "no such file or directory") {
		t.Errorf("stderr = %q, want the underlying file error", stderr)
	}
}

// TestRunExactRecursionWarnsWhenFileNotInBuild pins the other silence: a named
// file that exists but whose own build constraints exclude it. Reporting nothing
// and exiting 0 is indistinguishable from a clean file, so the command says so.
// A directory walk must stay quiet, because excluding files is the point of it.
func TestRunExactRecursionWarnsWhenFileNotInBuild(t *testing.T) {
	root := writeGoModule(t, map[string]string{
		"plain.go":  "package m\n\nfunc Plain() int { return 0 }\n",
		"tagged.go": "//go:build fixtures_never_set\n\npackage m\n\nfunc Tagged() int { return 0 }\n",
	})

	stdout, stderr, code := runCLI(t, "-over", "-1", "-exact-recursion", "-f", "{{.FuncName}}", filepath.Join(root, "tagged.go"))
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	if strings.TrimSpace(stdout) != "" {
		t.Errorf("stdout = %q, want nothing: the file is not part of the build", stdout)
	}

	// The whole message is pinned, not just its opening words, so a change to the
	// reason it gives is a test failure rather than a silent edit.
	want := "tagged.go: excluded by build constraints or -test, nothing to report"
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr = %q, want it to contain %q", stderr, want)
	}

	// The same directory, walked: the excluded file is expected there, so no
	// warning may be printed.
	_, dirStderr, code := runCLI(t, "-over", "-1", "-exact-recursion", root)
	if code != 0 {
		t.Fatalf("directory exit code = %d, want 0", code)
	}

	if strings.Contains(dirStderr, "excluded by build constraints") {
		t.Errorf("directory stderr = %q, want no exclusion warning for a walk", dirStderr)
	}
}
