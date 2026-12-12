package gocognit_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// privateRefPattern matches references a reader of this repository cannot
// resolve: paths into directories that are not part of it, and internal
// identifiers that exist only in the maintainer's working copy.
//
// This is checked because such references have leaked before: comments cited a
// decision log and task briefs that an external reader cannot open, and the
// private paths also reached public pull-request text.
//
// A plain repository-wide search for these patterns will match this file, which
// is why the walk below skips it. That match is the denylist naming the shapes it
// forbids, not a reference to them.
var privateRefPattern = regexp.MustCompile(
	`\.work/|briefs/|(?:^|[^\w./])docs/|(?:^|[\s(])(?:\.{1,2}/)+docs/|` +
		`\b(?:PLAN|METRICS|LOG|STATE|FINAL-REPORT|ADR)\.md\b|` +
		`\b(?:ADR[- ]?)?D\d+[a-z]?\b|\bT\d+[a-z]?\b|\bF\d+[a-z]?\b`)

// plantedRefs is known-bad text covering every alternative in the pattern, so a
// branch that is deleted or a class that stops matching fails the control.
const plantedRefs = "x .work/a briefs/b docs/c.md PLAN.md METRICS.md LOG.md ADR.md ADRD12 ADR D12 D12a T4e F1 F1a"

// skippedDirs are the root-level directories that are not part of the
// repository: two are excluded from version control and .git is not source.
// Only direct children of the scanned root are skipped, so a future directory
// that merely shares a name is still scanned.
var skippedDirs = map[string]bool{".git": true, ".work": true, "docs": true}

// scannedExt lists the file kinds that carry prose, comments or snapshots.
var scannedExt = map[string]bool{
	".go": true, ".md": true, ".sh": true, ".txt": true, ".text": true,
	".yml": true, ".yaml": true, ".json": true,
}

// TestNoPrivateDocumentReferences keeps tracked text free of references an
// outside reader cannot follow. When it fails, say the thing inline instead of
// citing it: "the public types are real types rather than aliases, so go doc
// still documents their String methods" rather than a decision number.
//
// The test assumes the working directory is the module root, which holds for
// `go test ./` and `go test ./...` while this file stays in the root package.
// The scanned-count assertion below fails loudly if that ever stops being true,
// rather than reporting a clean tree it never looked at.
func TestNoPrivateDocumentReferences(t *testing.T) {
	assertPatternHasTeeth(t)

	self, err := filepath.Abs("private_refs_test.go")
	if err != nil {
		t.Fatalf("resolve own path: %v", err)
	}

	findings, scanned := scanTree(".", self)

	if scanned == 0 {
		t.Fatal("scanned no files: the walk root or the extension list is wrong, so a clean result would be meaningless")
	}

	for _, f := range findings {
		t.Errorf("private reference that an outside reader cannot resolve: %s", f)
	}
}

// TestPrivateRefScannerFindsPlantedReferences proves the scanner discovers and
// reports, not merely that the pattern compiles. Without this, a walk that
// scanned nothing would look exactly like a clean tree — the failure mode that
// made three earlier searches in this repository report success while matching
// nothing.
func TestPrivateRefScannerFindsPlantedReferences(t *testing.T) {
	root := t.TempDir()

	write := func(name, content string) {
		path := filepath.Join(root, name)

		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", name, err)
		}

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	write("doc.md", "see .work/x for the brief\n")
	write("code.go", "package p\n\n// cites ADR D12 and T4e\n")
	write("clean.txt", "nothing private here\n")
	write("snap.json", "see F1\n")
	write("notes.text", "see T4\n")
	write("rel.md", "see ./docs/x.md\n")
	write("ignored.bin", "see .work/x\n") // unscanned extension

	findings, scanned := scanTree(root, "")

	if scanned != 6 {
		t.Errorf("scanned %d files, want 6 (the scanned extensions only)", scanned)
	}

	if len(findings) != 5 {
		t.Fatalf("findings = %v, want five (doc.md, code.go, snap.json, notes.text, rel.md)", findings)
	}

	joined := strings.Join(findings, "\n")

	for _, want := range []string{"doc.md:1:", "code.go:3:"} {
		if !strings.Contains(joined, want) {
			t.Errorf("findings do not report %q in path:line form:\n%s", want, joined)
		}
	}
}

// scanTree walks root, skipping the excluded root-level directories and self,
// and returns a "path:line: reference" description per match plus the number of
// files it actually read.
func scanTree(root, self string) ([]string, int) {
	var (
		findings []string
		scanned  int
	)

	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			// Root only: a nested directory that happens to share a name is
			// real source and must still be scanned.
			if path != root && filepath.Dir(path) == root && skippedDirs[d.Name()] {
				return filepath.SkipDir
			}

			return nil
		}

		if !scannedExt[filepath.Ext(path)] {
			return nil
		}

		if abs, absErr := filepath.Abs(path); absErr == nil && abs == self {
			return nil
		}

		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}

		scanned++

		for i, line := range strings.Split(string(content), "\n") {
			if m := privateRefPattern.FindString(line); m != "" {
				findings = append(findings, filepath.ToSlash(path)+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(m))
			}
		}

		return nil
	})
	if walkErr != nil {
		return []string{"walk failed: " + walkErr.Error()}, scanned
	}

	return findings, scanned
}

// assertPatternHasTeeth fails when the pattern stops matching the planted
// references. A pattern that matches nothing reports a clean tree forever, so
// every clean result in this file depends on this assertion passing.
func assertPatternHasTeeth(t *testing.T) {
	t.Helper()

	got := make(map[string]bool)

	for _, m := range privateRefPattern.FindAllString(plantedRefs, -1) {
		got[strings.TrimLeft(m, " ")] = true
	}

	const want = 13
	if len(got) != want {
		t.Fatalf("pattern matched %d of %d planted references (%v); the check is broken, so a clean result means nothing", len(got), want, got)
	}
}
