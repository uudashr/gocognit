[![Go Reference](https://pkg.go.dev/badge/github.com/uudashr/gocognit/v2.svg)](https://pkg.go.dev/github.com/uudashr/gocognit/v2)
[![go-recipes](https://raw.githubusercontent.com/nikolaydubina/go-recipes/main/badge.svg?raw=true)](https://github.com/nikolaydubina/go-recipes)

# Gocognit
Gocognit calculates cognitive complexities of functions (and methods) in Go source code. A measurement of how hard does the code is intuitively to understand.

## Understanding the complexity

Given code using `if` statement,
```go
func GetWords(number int) string {
    if number == 1 {            // +1
        return "one"
    } else if number == 2 {     // +1
        return "a couple"
    } else if number == 3 {     // +1
        return "a few"
    } else {                    // +1
        return "lots"
    }
} // Cognitive complexity = 4
```

Above code can be refactored using `switch` statement,
```go
func GetWords(number int) string {
    switch number {             // +1
        case 1:
            return "one"
        case 2:
            return "a couple"
        case 3:
            return "a few"
        default:
            return "lots"
    }
} // Cognitive complexity = 1
```

As you see above codes are the same, but the second code are easier to understand, that is why the cognitive complexity score are lower compare to the first one.

## Comparison with cyclomatic complexity

### Example 1
#### Cyclomatic complexity
```go
func GetWords(number int) string {      // +1
    switch number {
        case 1:                         // +1
            return "one"
        case 2:                         // +1
            return "a couple"
        case 3:                         // +1
             return "a few"
        default:
             return "lots"
    }
} // Cyclomatic complexity = 4
```

####  Cognitive complexity
```go
func GetWords(number int) string {
    switch number {                     // +1
        case 1:
            return "one"
        case 2:
            return "a couple"
        case 3:
            return "a few"
        default:
            return "lots"
    }
} // Cognitive complexity = 1
```

Cognitive complexity give lower score compare to cyclomatic complexity.

### Example 2
#### Cyclomatic complexity
```go
func SumOfPrimes(max int) int {         // +1
    var total int

OUT:
    for i := 1; i < max; i++ {          // +1
        for j := 2; j < i; j++ {        // +1
            if i%j == 0 {               // +1
                continue OUT
            }
        }
        total += i
    }

    return total
} // Cyclomatic complexity = 4
```

#### Cognitive complexity
```go
func SumOfPrimes(max int) int {
    var total int

OUT:
    for i := 1; i < max; i++ {          // +1
        for j := 2; j < i; j++ {        // +2 (nesting = 1)
            if i%j == 0 {               // +3 (nesting = 2)
                continue OUT            // +1
            }
        }
        total += i
    }

    return total
} // Cognitive complexity = 7
```

Cognitive complexity give higher score compare to cyclomatic complexity.

## Rules

The cognitive complexity of a function is calculated according to the
following rules:
> Note: these rules are specific for Go, please see the [original whitepaper](https://www.sonarsource.com/docs/CognitiveComplexity.pdf) for more complete reference.

### Increments
There is an increment for each of the following:
1. `if`, `else if`, `else`
2. `switch`, `select`
3. `for`
4. `goto` LABEL, `break` LABEL, `continue` LABEL
5. sequence of binary logical operators
6. each method in a recursion cycle

### Nesting level
The following structures increment the nesting level:
1. `if`, `else if`, `else`
2. `switch`, `select`
3. `for`
4. function literal or lambda

### Nesting increments
The following structures receive a nesting increment commensurate with their nested depth inside nesting structures:
1. `if`
2. `switch`, `select`
3. `for`

## Installation

```shell
go install github.com/uudashr/gocognit/v2/cmd/gocognit@latest
```

or 

```shell
go get github.com/uudashr/gocognit/v2/cmd/gocognit
```

## Using the library

```go
import "github.com/uudashr/gocognit/v2"
```

`Analyzer` plugs into
[`golang.org/x/tools/go/analysis`](https://pkg.go.dev/golang.org/x/tools/go/analysis),
which is how the command and golangci-lint drive it. `Complexity` scores one
`*ast.FuncDecl`, and `ComplexityStats` scores a whole `*ast.File` when you have
already parsed the source.

## Migrating from v1

v2 is the same tool with a smaller library surface. The module path gained a
major-version suffix, and the v1 helpers that only wrapped `Complexity`,
`ComplexityStats` or `Analyzer` were dropped. If you only use the command,
nothing changed beyond the install path: the flags, the output formats and the
JSON schema are identical.

### The import

```diff
-import "github.com/uudashr/gocognit"
+import "github.com/uudashr/gocognit/v2"
```

### Removed symbols

| Removed in v2 | Use instead |
|---|---|
| `ComplexityStatsForFiles` | `ComplexityStats` per file, or `Analyzer` |
| `ComplexityStatsForFilesWithDiagnostic` | `ComplexityStatsWithDiagnostic`, or `Analyzer` |
| `ScanComplexity`, `ScanComplexityWithRecursion` | `Complexity` |
| `ScanResult` | `Complexity`, or the `[]Stat` that `ComplexityStats` returns |
| `RecursiveFuncs`, `PossibleMethodRecursion` | not public in v2; score through `Complexity` or `ComplexityStats` |

`RecursiveFuncs` still drives the scoring inside `internal/cognitive`, it is just
no longer exported: recursion is reported as part of the score, which is what
callers used it for.

#### Caveat for multi-file callers

`ComplexityStatsForFiles` took a whole package, so it detected recursion that
crosses file boundaries. `ComplexityStats` takes a single `*ast.File`, so it only
sees recursion inside that file. Two functions in different files that call each
other score `1` each when the files are analysed together, and `0` with
`ComplexityStats` on one file alone.

If you need package-wide recursion detection, drive `Analyzer`, which uses type
information and covers the whole package. For single-file use the two are
identical.

### What did not change

- `Complexity`, `ComplexityStats`, `ComplexityStatsWithDiagnostic`
- `Stat`, `Diagnostic`, `DiagnosticPosition`, and their `String()` methods
- `Analyzer` and `Doc` (the `Doc` symbol; its text was corrected in v2)
- the command line flags, the default text output, the `-f` template fields, and
  the `-json` schema
- the recursion scoring, including the `-exact-recursion` mode

### `ComplexityStats`'s accumulator is unchanged on purpose

```go
func ComplexityStats(f *ast.File, fset *token.FileSet, stats []Stat) []Stat
```

It still takes and returns the accumulator slice instead of allocating the
result itself. golangci-lint and five other consumers call it that way, so
changing the shape would break them for no behavioural gain. Pass `nil` when you
have no earlier statistics to append to.

## Usage

```
$ gocognit
Calculate cognitive complexities of Go functions.

Usage:

  gocognit [<flag> ...] <Go file or directory> ...

Flags:

  -over N           show functions with complexity > N only
                    and return exit code 1 if the output is non-empty
  -top N            show the top N most complex functions only
  -avg              show the average complexity over all functions,
                    not depending on whether -over or -top are set;
                    with -json the average goes to stderr so stdout stays
                    one valid JSON document
  -test             whether test files are included (default true)
  -json             encode the output as JSON
  -d                include the per-function diagnostics in each Stat; they are
                    only visible with -json, or when -f references
                    .Diagnostics (the default -f does not, so -d alone shows
                    nothing new)
  -f format         string the format to use
                    (default "{{.Complexity}} {{.PkgName}} {{.FuncName}} {{.Pos}}")
  -ignore expr      ignore files matching the given regexp
  -ignore-error-checks
                    ignore idiomatic error checks (if err != nil { return err };
                    requires type-checking)
  -exact-recursion  work out what each call points to, the way the compiler
                    does, so recursion is scored exactly. Slower, and the code
                    must build; without it, mutually recursive methods may be
                    under-counted

The (default) output fields for each line are:

  {{.Complexity}} {{.PkgName}} {{.FuncName}} {{.Pos}}

or equal to <complexity> <package> <function> <file:row:column>

The struct being passed to the template is:

  type Stat struct {
    PkgName     string
    FuncName    string
    Complexity  int
    Pos         token.Position
    Diagnostics []Diagnostic
  }

  type Diagnostic struct {
    Inc     int
    Nesting int
    Text    string
    Pos     DiagnosticPosition
  }

  type DiagnosticPosition struct {
    Offset int
    Line   int
    Column int
  }
```

Examples:

```
$ gocognit .
$ gocognit main.go
$ gocognit -top 10 src/
$ gocognit -over 25 docker
$ gocognit -avg .
$ gocognit -ignore "_test|testdata" .
```

### What is analysed

When a path is a directory, gocognit walks it and applies the compiler's own
file-selection rules instead of parsing every `.go` file it finds:

- **build constraints are honoured** (`//go:build`, `// +build`), using the
  host's build context, so `_windows.go` and tag-excluded files are not scored.
  The context is the host's, which means results can differ between machines for
  sources that declare `GOOS`/`GOARCH`/`cgo` constraints — the same way a build
  does.
- **`vendor/`, `testdata/`, and names beginning with `.` or `_` are skipped**,
  the same as Go's `./...` pattern. Vendored packages, test fixtures and
  dot-directories therefore do not inflate a codebase's numbers, and a fixture
  that does not parse (routine under `testdata/`) no longer fails the run.
  Two of Go's five exclusions are not applied yet: a directory containing its own
  `go.mod`, and directories matched by a `go.mod` ignore directive.
- **a declaration with no body is not scored.** An assembly or `//go:linkname`
  stub has nothing to measure, so it neither appears in the report nor counts
  towards `-avg`; counting it would report a function nobody can read and drag
  the average down. This is the same rule `//gocognit:ignore` applies.

A path you name **explicitly** is always analysed, whatever its constraints or
location: `gocognit vendor/example.com/dep/dep.go` scores that file,
`gocognit testdata/fixtures` scores the fixtures, and `gocognit ./...` does not
pick either up on its own.

The one exception is `-exact-recursion`, where the type checker decides which
files exist: naming a file that its own build constraints exclude reports nothing
and says so. A named file that does not exist is an error in both modes.

### Conformance to the specification

gocognit implements the SonarSource *Cognitive Complexity* whitepaper (G. Ann
Campbell, v1.7). The recursion rule is in §"Recursion" and Appendix B1:

> "a fundamental increment for **each method in a recursion cycle, whether direct
> or indirect**"

and the v1.1 change log records the moment indirect recursion was added to it. The
author restated it at SATURN 2017: *"we're going to increment once for each method
in a recursion cycle… a recursion cycle of two methods would be plus one on each
method."* gocognit charges **one** increment per method in a cycle, not one per
recursive call, which is what the specification asks for.

Detecting a cycle needs a call graph, so how much of the rule can be honoured
depends on what is statically resolvable:

| Cycle | gocognit |
|---|---|
| A function calls itself | yes |
| A method calls itself through its receiver | yes |
| Functions in one package calling each other across files | yes |
| Methods calling each other, resolved by type | with `-exact-recursion` |
| Recursion through a generic instantiation | with `-exact-recursion` |
| A cycle that closes through an **interface** | no — dispatch is dynamic |
| A cycle crossing **package** boundaries | no — needs whole-program analysis |
| Recursion through a **function value or closure** | no — not statically decidable |

So gocognit is conformant for every cycle that is statically resolvable within a
single package, and deliberately not for the last three. Those are not gaps a
later release will close; they are undecidable for any analyzer that works a
package at a time.

When you pass a single file, gocognit still reads the rest of that file's package
as context, so cross-file cycles are scored the same way as when you pass the
directory. Only the file you named is reported.

#### Why `-exact-recursion` is not the default

`-exact-recursion` asks the type checker to resolve call targets. That buys the
method-cycle cases above, but it also means:

- **the code must compile** — gocognit is routinely run on work in progress;
- **a package that fails to load contributes nothing**, while the syntactic path
  still scores whatever it can parse.

Both modes honour build constraints with the host's build context (see *What is
analysed*), so `GOOS` affects them the same way; the difference is that exact mode
additionally needs the package to build, and resolves call targets through the
type checker. A metric used as a CI gate should not change because a dependency is
missing, so the default resolves what the syntax allows and the flag is there for
when exactness matters more than robustness. The default stays silent about the
cycles it cannot see; the limitation is documented here, in the table above,
instead of on every run.

Note that several implementations of this metric — including the reference
analyzers it was published with — do not implement the recursion increment at all.
gocognit implements it for everything a package-scoped analyzer can see.

## Ignore individual functions
Ignore individual functions by specifying `gocognit:ignore` directive.
```go
//gocognit:ignore
func IgnoreMe() {
    // ...
}
```

## Diagnostic
To understand how the complexity are calculated, we can enable the diagnostic by using `-d` flag.

Example:
```shell
$ gocognit -json -d .
```

It will show the diagnostic output in JSON format
<details>

<summary>JSON Output</summary>
    
```json
[
    {
        "PkgName": "prime",
        "FuncName": "SumOfPrimes",
        "Complexity": 7,
        "Pos": {
            "Filename": "prime.go",
            "Offset": 15,
            "Line": 3,
            "Column": 1
        },
        "Diagnostics": [
            {
                "Inc": 1,
                "Text": "for",
                "Pos": {
                    "Offset": 69,
                    "Line": 7,
                    "Column": 2
                }
            },
            {
                "Inc": 2,
                "Nesting": 1,
                "Text": "for",
                "Pos": {
                    "Offset": 104,
                    "Line": 8,
                    "Column": 3
                }
            },
            {
                "Inc": 3,
                "Nesting": 2,
                "Text": "if",
                "Pos": {
                    "Offset": 152,
                    "Line": 9,
                    "Column": 4
                }
            },
            {
                "Inc": 1,
                "Text": "continue",
                "Pos": {
                    "Offset": 190,
                    "Line": 10,
                    "Column": 5
                }
            }
        ]
    }
]
```
</details>

## Related project
- [Gocyclo](https://github.com/fzipp/gocyclo) where the code are based on.
- [Cognitive Complexity: A new way of measuring understandability](https://www.sonarsource.com/docs/CognitiveComplexity.pdf) white paper by G. Ann Campbell.
