package gocognit_test

import (
	"os"
	"path/filepath"
	"regexp"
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
	`\.work/|briefs/|docs/[a-z0-9_-]+\.md|` +
		`\b(?:PLAN|METRICS|LOG|STATE|FINAL-REPORT|ADR)\.md\b|` +
		`\b(?:ADR )?D\d+\b|\bT\d+[a-z]?\b|\bF\d+\b`)

// skippedDirs are not part of the repository: two are excluded locally, and
// .git is not source at all.
var skippedDirs = map[string]bool{".git": true, ".work": true, "docs": true}

// scannedExt lists the file kinds that carry prose or comments.
var scannedExt = map[string]bool{
	".go": true, ".md": true, ".sh": true, ".txt": true, ".yml": true, ".yaml": true,
}

// TestNoPrivateDocumentReferences keeps tracked text free of references an
// outside reader cannot follow. When it fails, say the thing inline instead of
// citing it: "the public types are real types rather than aliases, so go doc
// still documents their String methods" rather than a decision number.
func TestNoPrivateDocumentReferences(t *testing.T) {
	// Positive control. A pattern that does not match known-bad text makes the
	// rest of this test worthless: it would report "clean" forever. A previous
	// sweep in this repository used a word-boundary pattern that git grep does
	// not implement, and it matched nothing while reporting success.
	const planted = "x .work/a PLAN.md ADR D12 T4 F1"
	if got := len(uniqueStrings(privateRefPattern.FindAllString(planted, -1))); got != 5 {
		t.Fatalf("pattern matched %d of 5 planted references; the check is broken, so a clean result means nothing", got)
	}

	self, err := filepath.Abs("private_refs_test.go")
	if err != nil {
		t.Fatalf("resolve own path: %v", err)
	}

	var findings []string

	walkErr := filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() {
			if path != "." && skippedDirs[d.Name()] {
				return filepath.SkipDir
			}

			return nil
		}

		if !scannedExt[filepath.Ext(path)] {
			return nil
		}

		// This file holds the pattern and the planted control; scanning it would
		// report itself.
		if abs, absErr := filepath.Abs(path); absErr == nil && abs == self {
			return nil
		}

		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}

		for i, line := range strings.Split(string(content), "\n") {
			if m := privateRefPattern.FindString(line); m != "" {
				findings = append(findings, filepath.ToSlash(path)+":"+itoa(i+1)+": "+strings.TrimSpace(m))
			}
		}

		return nil
	})
	if walkErr != nil {
		t.Fatalf("walk repository: %v", walkErr)
	}

	for _, f := range findings {
		t.Errorf("private reference that an outside reader cannot resolve: %s", f)
	}
}

// uniqueStrings returns the distinct values, so the positive control counts
// kinds of reference rather than occurrences.
func uniqueStrings(in []string) []string {
	seen := make(map[string]bool, len(in))

	var out []string

	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}

	return out
}

// itoa avoids pulling strconv into a test that only needs a line number.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}

	var digits []byte

	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}

	return string(digits)
}
