package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reportFieldMap splits a report of "name=value" lines into a map. Every fixture
// used by these tests has unique function names, so nothing is lost.
func reportFieldMap(report string) map[string]string {
	values := make(map[string]string)

	for _, line := range nonEmptyLines(report) {
		if name, value, ok := strings.Cut(line, "="); ok {
			values[name] = value
		}
	}

	return values
}

// TestRunSingleFileMatchesDirectoryRecursion covers the bug the single-file
// package context fixes: recursion is detected across the files of the package, so
// pointing at f.go alone scores the cycles it takes part in exactly as pointing at
// the directory does, and still reports only f.go's functions.
func TestRunSingleFileMatchesDirectoryRecursion(t *testing.T) {
	srcDir := filepath.Join("..", "..", "testdata", "src", "f")
	const format = "{{.FuncName}}={{.Complexity}}"

	dirReport, _, code := runCLI(t, "-over", "-1", "-f", format, srcDir)
	if code != 0 {
		t.Fatalf("directory run: exit code = %d, want 0", code)
	}

	fileReport, _, code := runCLI(t, "-over", "-1", "-f", format, filepath.Join(srcDir, "f.go"))
	if code != 0 {
		t.Fatalf("single-file run: exit code = %d, want 0", code)
	}

	dirValues := reportFieldMap(dirReport)
	fileValues := reportFieldMap(fileReport)

	fFunctions := []string{"Fib", "MutualA", "Cycle1", "notRecursive", "CallerCallsCycle", "helper", "Sum"}

	for _, name := range fFunctions {
		if got, want := fileValues[name], dirValues[name]; got != want {
			t.Errorf("%s complexity = %q for a single file, %q for the directory, want them equal", name, got, want)
		}
	}

	for name, want := range map[string]string{"MutualA": "2", "Cycle1": "2"} {
		if got := fileValues[name]; got != want {
			t.Errorf("%s complexity = %q, want %q (its cycle crosses into f2.go)", name, got, want)
		}
	}

	if len(fileValues) != len(fFunctions) {
		t.Errorf("single-file report = %v, want only the functions of f.go", fileValues)
	}

	for _, name := range []string{"MutualB", "Cycle2", "Cycle3", "(*Node).Walk", "(*Node).Step", "(*Node).Loop"} {
		if _, ok := fileValues[name]; ok {
			t.Errorf("single-file report leaked f2.go's %s", name)
		}
	}
}

// TestRunSingleFileSkipsUnparsableSibling covers the best-effort rule: a sibling
// that does not parse is left out of the recursion context instead of failing the
// run, so pointing at one good file keeps working.
func TestRunSingleFileSkipsUnparsableSibling(t *testing.T) {
	dir := t.TempDir()

	good := filepath.Join(dir, "good.go")

	const goodSrc = `package p

func Good(n int) int {
	if n > 0 {
		return 1
	}

	return 0
}
`
	if err := os.WriteFile(good, []byte(goodSrc), 0o600); err != nil {
		t.Fatalf("write good.go: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, "bad.go"), []byte("package p\n\nfunc Broken( {\n"), 0o600); err != nil {
		t.Fatalf("write bad.go: %v", err)
	}

	stdout, _, code := runCLI(t, "-over", "0", "-f", "{{.FuncName}}={{.Complexity}}", good)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (the broken sibling is skipped): %s", code, stdout)
	}

	if got, want := reportFieldMap(stdout), map[string]string{"Good": "1"}; len(got) != len(want) || got["Good"] != want["Good"] {
		t.Errorf("report = %v, want %v", got, want)
	}
}

// TestRunSingleFileTestSiblingContext covers the -test rule for the recursion
// context: a _test.go sibling is left out when -test is false, but a _test.go
// passed as the argument is always analysed.
func TestRunSingleFileTestSiblingContext(t *testing.T) {
	dir := t.TempDir()

	const baseSrc = `package p

func Base(n int) int {
	if n <= 0 {
		return 0
	}

	return TestSibling(n - 1)
}
`
	if err := os.WriteFile(filepath.Join(dir, "base.go"), []byte(baseSrc), 0o600); err != nil {
		t.Fatalf("write base.go: %v", err)
	}

	const testSrc = `package p

func TestSibling(n int) int {
	return Base(n - 1)
}
`
	if err := os.WriteFile(filepath.Join(dir, "base_test.go"), []byte(testSrc), 0o600); err != nil {
		t.Fatalf("write base_test.go: %v", err)
	}

	const format = "{{.FuncName}}={{.Complexity}}"
	base := filepath.Join(dir, "base.go")

	withTests, _, code := runCLI(t, "-over", "-1", "-f", format, base)
	if code != 0 {
		t.Fatalf("default run: exit code = %d, want 0", code)
	}

	if got, want := reportFieldMap(withTests)["Base"], "2"; got != want {
		t.Errorf("Base complexity = %q, want %q (base_test.go completes the cycle)", got, want)
	}

	withoutTests, _, code := runCLI(t, "-over", "-1", "-f", format, "-test=false", base)
	if code != 0 {
		t.Fatalf("-test=false run: exit code = %d, want 0", code)
	}

	if got, want := reportFieldMap(withoutTests)["Base"], "1"; got != want {
		t.Errorf("Base complexity = %q, want %q (-test=false leaves the sibling out)", got, want)
	}

	explicit, _, code := runCLI(t, "-over", "-1", "-f", format, "-test=false", filepath.Join(dir, "base_test.go"))
	if code != 0 {
		t.Fatalf("explicit _test.go run: exit code = %d, want 0", code)
	}

	if got, want := reportFieldMap(explicit)["TestSibling"], "1"; got != want {
		t.Errorf("TestSibling complexity = %q, want %q (an explicit _test.go is always analysed)", got, want)
	}
}
