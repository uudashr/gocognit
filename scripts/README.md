# Regression harness

`bash scripts/verify.sh` is the acceptance gate: build, `go test -race`, module
coverage, a public-API diff against `expected-api.txt`, the CLI exit-code
contract, `golangci-lint` (the linters, the `go vet` passes and the formatters),
and with `--with-golden` a byte-diff of the captured CLI output. Every section
prints PASS/FAIL; the script exits non-zero on any failure. The header records
`go version` and the workspace path.

## Frozen fixture tree

The CLI goldens are captured from `testdata/fixtures/` and only from there.
That directory is a small, self-contained Go module (`go.mod` says
`module fixtures`, `go 1.24`, no requirements) that is **frozen**: no refactor
task may edit it.

Why: capturing from the repository root, as the first version of this harness
did, makes the goldens describe the repository's own source text instead of CLI
behavior. The refactor moves code (`internal/cognitive`), which shifts every
line number and byte offset, deletes `rangeiter.go` and `recv_pre118.go`, and
adds tests. "Goldens unchanged" would then be unsatisfiable exactly when it
matters, and re-baselining at that moment would erase the parity evidence. A
frozen input tree keeps the goldens invariant across refactors.

Every construct the goldens must pin lives in the fixture module:

| File                       | Pins                                                       |
| -------------------------- | ---------------------------------------------------------- |
| `nest.go`                  | nested `if`, `else if`, `else`, `else { if ... }` nesting  |
| `recursion.go`             | direct, mutual, receiver-method, and generic-instantiation recursion |
| `switch.go`                | `switch`, type switch with Init/Assign, `select`           |
| `loops.go`                 | `for`, range over ints, range over a func, labelled break/continue, `go func(){}()` |
| `logic.go`                 | chained, mixed, and parenthesized `&&`/`\|\|`                |
| `ignore.go`                | bare `//gocognit:ignore` vs a doc comment mentioning gocognit |
| `stub.go`                  | body-less `func Stub()`: not scored, so it neither appears nor counts towards `-avg` |
| `buildtag_included.go` / `buildtag_excluded.go` | duplicated `BuildTag` under an exclusive *custom* build tag (`fixtures_buildtag`, never set): exactly one survives, and the pair keeps the file set GOOS-neutral |
| `methodrec.go`            | cross-type mutual method recursion (`Alpha.Step`/`Beta.Step`) the syntactic resolver cannot see; exact mode scores both 2 instead of 1 and the syntactic run emits the `-exact-recursion` hint |
| `x_test.go`                | `-test` / `-test=false`                                    |
| `vendor/example.com/dep/dep.go` | vendored code, skipped by the directory walk unless named explicitly |
| `.hidden/hidden.go`        | dot-directory code, skipped by the directory walk unless named explicitly |

`stub.go` needs a `//go:linkname` directive because gc rejects a body-less
declaration in a pure-Go package; the declaration, not its implementation, is
what the syntactic walk scores.

The module type-checks on its own: `cd testdata/fixtures && go build ./... &&
go vet ./...`. It is under `testdata/`, so the repository's `./...` patterns
ignore it.

`check_golden` refuses to run when `git status --porcelain -uall --
testdata/fixtures` is non-empty: an untracked or edited fixture would make the
goldens describe a local change instead of the committed frozen corpus. It also
requires `testdata/golden/` to contain exactly the eight expected files, so an
extra artifact is reported instead of silently ignored.

## Eight golden artifacts

`bash scripts/capture-cli-golden.sh` writes these, all captured with the
absolute fixture path and normalized to `<FIXTURES>`. Passing the path
explicitly matters: `testdata/` is skipped by a directory walk, so the
captures would otherwise find nothing.

- `cli-json-d.json` — `-over 0 -json -d`
- `cli-json.json` — `-over 0 -json`
- `cli-text.txt` — `-over 0 -top 1000 -avg`
- `cli-exact-json-d.json` — `-over 0 -exact-recursion -json -d`
- `cli-ignore.json` — `-over 0 -json -d -ignore loops`. It used to pass
  `-ignore hidden`, but dot-directories are skipped by the walk anyway now, so
  that invocation filtered nothing and the artifact would have duplicated
  `cli-json.json`. Ignoring `loops` keeps the flag exercised against a directory
  the walk does visit.
- `cli-notest.json` — `-over 0 -json -d -test=false`
- `cli-format.txt` — `-over 0 -f '{{.Complexity}}|{{.PkgName}}|{{.FuncName}}|{{.Pos}}'`
- `cli-over.text` — `-over 2` (plain format; legitimately exits 1)

`-json -avg` is deliberately not captured: the average goes to
stderr, and the capture script keeps stdout only, so the artifact would be
byte-identical to `cli-json.json` and pin nothing new. That stdout stays one
valid JSON document while `-avg` is set is pinned by
`TestRunAverageJSONKeepsStdoutParseable` instead.

The fixture root is escaped before it is interpolated into `sed`, so a checkout
path containing `[ ] \ . * ^ $ & |` cannot break the BRE or over-match. A
checkout path containing `&`, `<` or `>` is additionally rewritten in its
JSON-escaped form (`\u0026`, `\u003c`, `\u003e`), because `json.Encoder` emits
those and the raw form never appears in a JSON artifact. After every capture the
script asserts that neither the raw nor the escaped checkout path occurs in the
artifact and fails loudly if it does, so a machine-specific golden cannot be
committed silently.

Portability: the `<FIXTURES>` rewrite makes goldens reproducible on POSIX systems
regardless of checkout location. The fixture file set is GOOS-neutral: the only
build-tagged files are selected by `fixtures_buildtag`, which nobody sets, so
`GOOS=darwin|linux|windows go list -f '{{.GoFiles}}' .` from `testdata/fixtures`
returns the same files and `cli-exact-json-d.json` (which goes through
`packages.Load` and therefore honours build tags) does not encode the capture
host's OS. The syntactic goldens still contain both `BuildTag` entries, the
exact golden exactly one. Goldens are **not** byte-identical on Windows, where
`Pos.Filename` uses `\`, and the tie order among equal complexities follows the
Go `sort` implementation because `byComplexity.Less` uses `>=` (it is an
inconsistent comparator; fixing it is a later task). The gate prints
`go version` and `go env GOOS GOARCH` so the recording platform is visible.

## Exit-code contract

`check_exit_codes` builds the CLI once and asserts, without any golden, that
`-over 1 testdata/fixtures` exits 1 (non-empty output), `-over 100000
testdata/fixtures` exits 0 (empty output), and a nonexistent path exits
non-zero.

## Recursion engines

`check_recursion_engines` runs the CLI twice on the frozen fixtures without any
golden and compares the two scores: the mutual method pair in `methodrec.go`
cannot be attributed from the source alone, so `(Alpha).Step` and `(Beta).Step`
score lower syntactically than under `-exact-recursion`, which resolves the
cycle. Combined with the two JSON goldens this pins exact-mode *scoring*, not
just that a type-aware load happened: both methods score 1 syntactically and 2
exactly, while every other shared entry keeps the same score.

On a golden mismatch `check_golden` prints the capped raw `diff -u` plus a
`sorted-line diff` of the two files. A one-entry change in tie order produces a
huge raw diff but an empty sorted-line diff, so a reviewer can tell order churn
from a real value change.

## Module coverage

Coverage is one module-level measurement,
`go test -count=1 -coverpkg=./... -coverprofile=... ./...` plus
`go tool cover -func | tail -1`, with a single floor. A per-package root floor
breaks as soon as code moves into `internal/`; the module total stays meaningful.
Raise the floor when coverage grows; a drop is a regression.

The floor and the measurement live in `scripts/check-coverage.sh`, which prints one
line and exits 0 above the floor, 1 below it and 2 when it could not measure. The
gate calls it and so does CI, so the number has one home and cannot drift between
them.

## Cognitive complexity

The tree is held to two ceilings by `scripts/check-complexity.sh`, one per
production function and one (higher) per test function, plus a ceiling on the
production average. The script is the only place those numbers are written: this
section describes the policy, and printing the values here would create a second
copy to go stale, exactly as the coverage floor did when it was repeated in three
places. The script prints a line for the production and test worst cases and exits
0 inside the ceilings, 1 when any function or the average is over, and 2 when
nothing could be measured. The gate calls it and so does CI.

Two function ceilings rather than one because the metric's nesting premium
over-charges test harnesses: a table inside a case inside a subtest loop pays
+1+2+3 for iterating over inputs, which no reader experiences as nesting. Across
the Go standard library, `golang.org/x/tools` and staticcheck, test medians equal
production medians (both in the middle single digits) and test p90 is lower, so
the test ceiling corrects that premium; it is not a licence for tests to be
worse.

Generated files are not special-cased: nothing in the analyzer detects them, so a
generated file is scored like any other and would blow both ceilings. The tree
contains none today. A generated file must either stay out of the tree or carry
`//gocognit:ignore` on every function in it, because the directive is read per
declaration; the check will not quietly exempt a file.

This is deliberately **not** golangci-lint's `gocognit` linter, which stays
disabled in `.golangci.yml`. That linter takes one `min-complexity` for the whole
run and cannot re-threshold a path; excluding `_test.go` instead would drop the
majority of the code in a test-heavy module.

The command's own exit code cannot express these ceilings either. A single
`-over` threshold applies to the whole run, and its exit 1 means "the threshold
produced output, or a fatal error occurred", which is neither a per-function
verdict nor distinguishable from a failure to analyse. The check therefore runs
the command with `-over -1` — report everything, always exit 0 — and does the
comparison itself.

Policy: raise a ceiling only after the tree is comfortably inside it, never to
make a change pass. The numbers are a ratchet, not a target.

## API snapshot

`expected-api.txt` is generated, never hand-written: `bash scripts/verify.sh
--update-api`. It is rebuilt from `go doc -all .` (not `go doc .`) so long
signatures are not elided, and it includes exported methods and exported struct
fields. Blocks are kept intact and sorted, and the package/import header is
dropped, so the snapshot is path- and module-path-agnostic. `check_api` asserts
the fragments that the old snapshot was blind to unconditionally, and
`--update-api` refuses to write a snapshot with fewer lines than the current
file (or with missing required fragments).

An intentional, documented API shrink (removing symbols on purpose, not losing
a signature by accident) needs both flags together: `bash scripts/verify.sh
--update-api --allow-shrink`. `--allow-shrink` on its own, without
`--update-api`, is rejected (exit 2). With both flags the snapshot is still
written from the same unmodified pipeline, but the shrink is additionally
announced with a line containing both line counts and the phrase "intentional
shrink", so it cannot be mistaken for a routine update in CI logs. The refusal
itself is never weakened: `--update-api` alone still fails exactly as before
when the new snapshot is shorter.

## Self-test

`bash scripts/verify.sh --self-test` proves the gate is able to fail: it checks
that the snapshot carries full signatures and exported methods, asserts that
`expected-api.txt` and `testdata/golden/cli-json.json` exist and are non-empty,
deletes a symbol and a method from temp copies of `expected-api.txt` (asserting
each copy really lost exactly one line) and asserts the API comparator fails,
appends a byte to a temp copy of a golden and asserts the golden comparator
fails, asserts the coverage check rejects a floor of 100, and asserts two
consecutive captures are byte-identical. No negative control can pass because
its input was missing. Run it after touching any of this machinery; a comparator
that cannot fail turns the gate into a no-op.

`golangci-lint` carries three checks that used to be separate steps: the linters,
the `go vet` passes and the formatters (`gofumpt` and `goimports`). It is
configured by `.golangci.yml`, which pins the linter set explicitly — `default:
none` plus the five names — so a linter added to golangci-lint's own standard set
cannot change this gate without an edit here. Because a machine without the tool
would silently lose all three, its absence fails the gate rather than skipping it.
