# gocognit v2

## Breaking changes

The module path is now `github.com/uudashr/gocognit/v2`:

```diff
-import "github.com/uudashr/gocognit"
+import "github.com/uudashr/gocognit/v2"
```

Install the command from the new path:

```shell
go install github.com/uudashr/gocognit/v2/cmd/gocognit@latest
```

The public library surface is 8 declarations plus three `String()` methods. These
v1 symbols are gone:

- `ComplexityStatsForFiles` → `ComplexityStats` per file, or `Analyzer`
- `ComplexityStatsForFilesWithDiagnostic` → `ComplexityStatsWithDiagnostic`, or
  `Analyzer`
- `ScanComplexity`, `ScanComplexityWithRecursion`, `ScanResult` → `Complexity`
- `RecursiveFuncs`, `PossibleMethodRecursion` → not public in v2

## Command line changes

No flag was added or removed, but four behaviours changed. All of them fix output
that was wrong or misleading.

**`-json` output is one JSON document.** With `-avg`, the average used to be
appended to stdout after the closing `]`, so the stream was not parseable. The
average is now written to stderr and stdout stays a single JSON array. Nothing
else about the `-json` schema changed.

**`-avg` reports `n/a` when nothing was scored**, instead of `NaN`. An empty
directory, or a path whose files declare no functions, has no mean to report.

**File selection follows the compiler's build rules.** A directory walk now skips
`vendor/`, `testdata/`, and directories whose names begin with `.` or `_`, and it
honours `//go:build` constraints instead of parsing every `.go` file. Previously a
function behind an excluded build tag could be counted twice, and vendored and
fixture code counted as if it were yours. A path you name explicitly is still
analysed whatever its constraints or location, so
`gocognit testdata/fixtures` still works.

Two of Go's own exclusions are not applied yet: a directory holding its own
`go.mod`, and directories matched by a `go.mod` ignore directive.

Two consequences are worth knowing before upgrading:

- numbers drop for repositories with vendored code or fixtures. On this project
  itself, `gocognit .` used to report 107 of 234 functions from `testdata/`.
- results now depend on the build context, as a build does: a `_windows.go` file is
  skipped on Linux and analysed on Windows, and `//go:build cgo` follows whether
  cgo is enabled. `-exact-recursion` already behaved this way.

One exception to the explicit-path rule: it holds in the default mode. With
`-exact-recursion` the type checker decides which files exist, so naming a file
that its own build constraints exclude reports nothing — and now says so, instead
of exiting silently. A named file that does not exist is an error in both modes.

**`-avg` no longer counts declarations without a body.** Assembly and
`//go:linkname` stubs have nothing to score, so they neither appear in the report
nor enter the average. `//gocognit:ignore` has the same effect.

## Unchanged

The flags themselves, the text output format, the `-f` template fields, the `-json`
schema, the `ComplexityStats` accumulator signature, and the recursion scoring
including `-exact-recursion`.

## Caveat for multi-file callers

`ComplexityStatsForFiles` analysed a whole package and so detected recursion
across file boundaries. `ComplexityStats` takes a single `*ast.File` and only sees
recursion inside it. If you relied on package-wide detection, drive `Analyzer`.

See "Migrating from v1" in the README for the symbol-by-symbol replacements.
