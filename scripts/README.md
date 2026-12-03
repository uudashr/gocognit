# Regression harness

`bash scripts/verify.sh` is the acceptance gate: build, `go vet` (empty output),
`gofmt`, `go test -race`, module coverage, a public-API diff against
`expected-api.txt`, the CLI exit-code contract, lint (report-only), and with
`--with-golden` a byte-diff of the captured CLI output. Every section prints
PASS/FAIL; the script exits non-zero on any failure. The header records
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
| `logic.go`                 | chained, mixed, and parenthesized `&&`/`||`                |
| `ignore.go`                | bare `//gocognit:ignore` vs a doc comment mentioning gocognit |
| `stub.go`                  | body-less `func Stub()` (the `-avg` denominator)          |
| `buildtag_linux.go` / `buildtag_windows.go` | duplicated `BuildTag` under exclusive build tags (deliberate current double count) |
| `x_test.go`                | `-test` / `-test=false`                                    |
| `vendor/example.com/dep/dep.go` | current vendor-inclusion behavior                     |
| `.hidden/hidden.go`        | current dot-directory behavior                             |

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
absolute fixture path and normalized to `<FIXTURES>`:

- `cli-json-d.json` — `-over 0 -json -d`
- `cli-json.json` — `-over 0 -json`
- `cli-text.txt` — `-over 0 -top 1000 -avg`
- `cli-exact-json-d.json` — `-over 0 -exact-recursion -json -d`
- `cli-ignore.json` — `-over 0 -json -d -ignore hidden`
- `cli-notest.json` — `-over 0 -json -d -test=false`
- `cli-format.txt` — `-over 0 -f '{{.Complexity}}|{{.PkgName}}|{{.FuncName}}|{{.Pos}}'`
- `cli-over.text` — `-over 2` (plain format; legitimately exits 1)

`-json -avg` is deliberately not captured: it emits invalid JSON today (a
separate known bug), and the harness must not enshrine a bug.

The fixture root is escaped before it is interpolated into `sed`, so a checkout
path containing `[ ] \ . * ^ $ & |` cannot break the BRE or over-match, and the
goldens never contain absolute paths.

Portability: the `<FIXTURES>` rewrite makes goldens reproducible on POSIX systems
regardless of checkout location. They are **not** byte-identical on Windows,
where `Pos.Filename` uses `\`, and the tie order among equal complexities
follows the Go `sort` implementation because `byComplexity.Less` uses `>=`
(it is an inconsistent comparator; fixing it is a later task). The gate prints
`go version` so the recording toolchain is visible.

## Exit-code contract

`check_exit_codes` builds the CLI once and asserts, without any golden, that
`-over 1 testdata/fixtures` exits 1 (non-empty output), `-over 100000
testdata/fixtures` exits 0 (empty output), and a nonexistent path exits
non-zero.

## Module coverage

Coverage is one module-level measurement,
`go test -count=1 -coverpkg=./... -coverprofile=... ./...` plus
`go tool cover -func | tail -1`, with a single floor (today `56.3%`). A
per-package root floor breaks as soon as code moves into `internal/`; the module
total stays meaningful. Raise the floor when coverage grows; a drop is a
regression.

## API snapshot

`expected-api.txt` is generated, never hand-written: `bash scripts/verify.sh
--update-api`. It is rebuilt from `go doc -all .` (not `go doc .`) so long
signatures are not elided, and it includes exported methods and exported struct
fields. Blocks are kept intact and sorted, and the package/import header is
dropped, so the snapshot is path- and module-path-agnostic. `check_api` asserts
the fragments that the old snapshot was blind to unconditionally, and
`--update-api` refuses to write a snapshot with fewer lines than the current
file (or with missing required fragments).

## Self-test

`bash scripts/verify.sh --self-test` proves the gate is able to fail: it checks
that the snapshot carries full signatures and exported methods, deletes a symbol
and a method from a temp copy of `expected-api.txt` and asserts the API
comparator fails, appends a byte to a temp golden and asserts the golden
comparator fails, asserts the coverage comparison rejects a floor of 100, and
asserts two consecutive captures are byte-identical. Run it after touching any
of this machinery; a comparator that cannot fail turns the gate into a no-op.

`golangci-lint` is report-only: it is not installed on every machine, and master
already reports errcheck findings, so it never decides whether the gate passes.
