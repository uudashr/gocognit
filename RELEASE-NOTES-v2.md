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
- `ForRangeIter`, `CountDown`, `DoCount`, `FilteredMap`, `DoFilter` → removed,
  they were never library API

## Unchanged

The command line flags, the default text output, the `-f` template fields, the
`-json` schema, the `ComplexityStats` accumulator signature, and the recursion
scoring including `-exact-recursion`.

## Caveat for multi-file callers

`ComplexityStatsForFiles` analysed a whole package and so detected recursion
across file boundaries. `ComplexityStats` takes a single `*ast.File` and only sees
recursion inside it. If you relied on package-wide detection, drive `Analyzer`.

See "Migrating from v1" in the README for the symbol-by-symbol replacements.
