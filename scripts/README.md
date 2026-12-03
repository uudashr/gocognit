# Regression harness

`bash scripts/verify.sh` is the acceptance gate: build, `go vet` (empty output),
`go test -race`, coverage floors, a public-API diff against `expected-api.txt`,
lint (report-only), and with `--with-golden` a byte-diff of the captured CLI
output. Every section prints PASS/FAIL; the script exits non-zero on any failure.

`bash scripts/verify.sh --with-golden` adds the golden check. Regenerate the
goldens with `bash scripts/capture-cli-golden.sh` only when the CLI output is
meant to change. Regenerate the API snapshot with `bash scripts/verify.sh
--update-api` only when the public surface is meant to change.

`golangci-lint` is report-only: it is not installed on every machine, and master
already reports errcheck findings, so it never decides whether the gate passes.

Goldens record the absolute checkout path of the analyzed files, so
`capture-cli-golden.sh` rewrites the repository root to `<ROOT>`. That makes a
golden byte-identical on any machine and any checkout directory. Coverage floors
(79.8% root, 10.2% `./cmd/gocognit`) are today's measured values; raise them as
coverage grows.

`bash scripts/verify.sh --self-test` proves the gate is able to fail: it asserts
the API snapshot captures type-associated `func` lines (the un-indented ones are
not the whole surface), that the API comparator notices a removed symbol, that
two consecutive golden captures are byte-identical, and that the golden
comparator notices a one-byte change. Run it after touching any of this
machinery; a comparator that cannot fail turns the gate into a no-op.
