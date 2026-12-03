#!/usr/bin/env bash
# Acceptance gate for the gocognit refactor: every section prints PASS/FAIL and
# any failing section makes the script exit non-zero.
#
# Usage: scripts/verify.sh [--with-golden] [--update-api] [--self-test]
#   --with-golden  recapture the CLI goldens from testdata/fixtures and byte-diff
#   --update-api   rewrite expected-api.txt from the current public API snapshot
#   --self-test    prove the gate can fail (mutates temp copies only)
set -euo pipefail

script_dir=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(CDPATH='' cd -- "$script_dir/.." && pwd)
cd "$root"

fixtures_dir="$root/testdata/fixtures"

# Coverage is measured for the whole module, not per package: the refactor moves
# code into internal/ packages, which keeps the module total meaningful while a
# per-package root floor would measure a different statement set. Measured value
# on this tree: 56.3%. Raise it when coverage grows; a drop is a regression.
coverage_floor_module=56.3

# Exactly the goldens testdata/golden must contain: capture-cli-golden.sh writes
# these eight artifacts from the frozen fixture tree.
golden_files=(
	cli-exact-json-d.json
	cli-format.txt
	cli-ignore.json
	cli-json-d.json
	cli-json.json
	cli-notest.json
	cli-over.text
	cli-text.txt
)

# Fragments the API snapshot must contain. These close the two historical blind
# spots: `go doc .` elided long signatures (so a changed trailing parameter was
# invisible) and never listed methods at all.
api_required=(
	'func ComplexityStats('
	'func ComplexityStatsWithDiagnostic('
	'enableDiagnostics bool'
	'func (s Stat) String() string'
	'Diagnostics []Diagnostic'
	'Inc     int'
)

with_golden=false
update_api=false
self_test=false
for arg in "$@"; do
	case "$arg" in
	--with-golden) with_golden=true ;;
	--update-api) update_api=true ;;
	--self-test) self_test=true ;;
	*)
		echo "unknown option: $arg" >&2
		exit 2
		;;
	esac
done

tmp_dir=$(mktemp -d)
trap 'rm -rf "$tmp_dir"' EXIT

tab=$(printf '\t')
failures=0

section() { printf '\n== %s\n' "$1"; }
pass() { printf 'PASS  %s\n' "$1"; }
fail() {
	printf 'FAIL  %s\n' "$1"
	failures=$((failures + 1))
}
note() { printf 'NOTE  %s\n' "$1"; }

# api_snapshot writes the public surface with nothing elided: every top-level
# func/type/var/const declaration, exported methods, and exported struct fields.
#
# `go doc .` elides long signatures ("...") and omits methods entirely, so the
# snapshot is rebuilt from `go doc -all .`. That output interleaves declarations
# with doc prose, and declarations can span lines (struct bodies, the Analyzer
# variable, the Doc constant), so an awk block reader keeps a declaration line
# and its continuation lines together. Blocks are sorted by their declaration
# line, keeping each block intact, and the
# `package gocognit // import "..."` header is dropped, so the snapshot is
# stable and does not depend on the checkout path or module path.
api_snapshot() {
	go doc -all . | awk '
		function emit(s) { seq++; print key "\t" seq "\t" s }
		BEGIN { inblock = 0; raw = 0; depth = 0; seq = 0; key = "" }
		{
			line = $0
			if (!inblock) {
				if (line ~ /^(func|type|var|const) /) {
					key = line
					seq = 0
					tmp = line; depth = gsub(/\{/, "", tmp)
					tmp = line; depth -= gsub(/\}/, "", tmp)
					tmp = line; raw = (gsub(/`/, "", tmp) % 2 == 1)
					emit(line)
					if (depth > 0 || raw) inblock = 1
				}
				next
			}
			emit(line)
			if (raw) {
				tmp = line
				if (gsub(/`/, "", tmp) % 2 == 1) raw = 0
			} else {
				tmp = line; depth += gsub(/\{/, "", tmp)
				tmp = line; depth -= gsub(/\}/, "", tmp)
			}
			if (depth <= 0 && !raw) inblock = 0
		}
	' | sort -t "$tab" -k1,1 -k2,2n | cut -f3-
}

# compare_api <expected> <actual>: unified diff of two API snapshots.
compare_api() { diff -u "$1" "$2"; }

# compare_file <expected> <actual>: unified diff of two golden files.
compare_file() { diff -u "$1" "$2"; }

# compare_coverage <got-percent> <floor-percent>: true when got >= floor.
compare_coverage() {
	awk -v got="$1" -v floor="$2" 'BEGIN { exit !(got + 0 >= floor + 0) }'
}

check_environment() {
	section "environment"

	printf 'go version: %s\n' "$(go version)"
	printf 'workspace:  %s\n' "$root"
	pass "toolchain recorded (goldens are POSIX-only; tie order follows the Go sort implementation)"
}

check_build() {
	section "go build ./..."

	local out
	if out=$(go build ./... 2>&1); then
		pass "go build ./..."
	else
		fail "go build ./..."
		printf '%s\n' "$out"
	fi
}

check_vet() {
	section "go vet ./..."

	local out
	if ! out=$(go vet ./... 2>&1); then
		fail "go vet ./... reported problems"
		printf '%s\n' "$out"
		return
	fi

	if [ -n "$out" ]; then
		fail "go vet ./... produced output (must be empty)"
		printf '%s\n' "$out"
		return
	fi

	pass "go vet ./... (empty output)"
}

check_gofmt() {
	section "gofmt"

	local out
	out=$(gofmt -l . 2>&1 | grep -v '^$' || true)

	if [ -z "$out" ]; then
		pass "gofmt -l (no files need formatting)"
	else
		fail "gofmt -l reported unformatted files"
		printf '%s\n' "$out"
	fi
}

check_tests() {
	section "go test -count=1 -race ./..."

	local out
	if out=$(go test -count=1 -race ./... 2>&1); then
		pass "go test -count=1 -race ./..."
	else
		fail "go test -count=1 -race ./..."
		printf '%s\n' "$out"
	fi
}

check_coverage() {
	section "module coverage"

	local profile="$tmp_dir/cover.out"
	if ! go test -count=1 -coverpkg=./... -coverprofile="$profile" ./... >"$tmp_dir/cover.log" 2>&1; then
		fail "coverage: tests failed"
		cat "$tmp_dir/cover.log"
		return
	fi

	local total
	total=$(go tool cover -func="$profile" | tail -1 | awk '{print $NF}' | tr -d '%')

	if compare_coverage "$total" "$coverage_floor_module"; then
		pass "module coverage: ${total}% >= ${coverage_floor_module}%"
	else
		fail "module coverage: ${total}% < ${coverage_floor_module}%"
	fi
}

# check_api asserts the snapshot's required fragments unconditionally (not only
# under --self-test), compares it to expected-api.txt, and refuses to overwrite
# expected-api.txt with a degraded snapshot.
check_api() {
	section "public API snapshot (expected-api.txt)"

	if ! api_snapshot >"$tmp_dir/api.txt" 2>"$tmp_dir/api.err"; then
		fail "go doc -all . failed"
		cat "$tmp_dir/api.err"
		return
	fi

	local required missing=0
	for required in "${api_required[@]}"; do
		if ! grep -qF -- "$required" "$tmp_dir/api.txt"; then
			fail "API snapshot is missing: $required"
			missing=$((missing + 1))
		fi
	done

	if [ "$missing" -eq 0 ]; then
		pass "API snapshot captures the full surface (${#api_required[@]} required fragments)"
	fi

	if $update_api; then
		local old_lines new_lines
		old_lines=$(wc -l <"$root/expected-api.txt" | tr -d ' ')
		new_lines=$(wc -l <"$tmp_dir/api.txt" | tr -d ' ')

		if [ "$missing" -ne 0 ]; then
			fail "--update-api refused: snapshot is missing required fragments"
			return
		fi

		if [ "$new_lines" -lt "$old_lines" ]; then
			fail "--update-api refused: new snapshot has $new_lines lines, expected-api.txt has $old_lines"
			return
		fi

		cp "$tmp_dir/api.txt" "$root/expected-api.txt"
		pass "expected-api.txt rewritten ($old_lines -> $new_lines lines)"
		return
	fi

	if compare_api "$root/expected-api.txt" "$tmp_dir/api.txt" >"$tmp_dir/api.diff"; then
		pass "public API unchanged"
	else
		fail "public API changed (run scripts/verify.sh --update-api if intended)"
		head -60 "$tmp_dir/api.diff"
	fi
}

# check_exit_codes pins the CLI exit-code contract without any golden: -over N
# exits 1 when it prints something, 0 when it prints nothing, and an unreadable
# path is an error.
check_exit_codes() {
	section "CLI exit codes"

	local bin="$tmp_dir/gocognit-exit"
	if ! go build -o "$bin" ./cmd/gocognit >"$tmp_dir/exit-build.log" 2>&1; then
		fail "CLI exit codes: build failed"
		cat "$tmp_dir/exit-build.log"
		return
	fi

	local rc
	rc=0
	"$bin" -over 1 "$fixtures_dir" >/dev/null 2>&1 || rc=$?
	if [ "$rc" -eq 1 ]; then
		pass "-over 1 on the fixtures exits 1 (non-empty output)"
	else
		fail "-over 1 on the fixtures exited $rc, want 1"
	fi

	rc=0
	"$bin" -over 100000 "$fixtures_dir" >/dev/null 2>&1 || rc=$?
	if [ "$rc" -eq 0 ]; then
		pass "-over 100000 on the fixtures exits 0 (empty output)"
	else
		fail "-over 100000 on the fixtures exited $rc, want 0"
	fi

	rc=0
	"$bin" -over 1 "$tmp_dir/does-not-exist.go" >/dev/null 2>&1 || rc=$?
	if [ "$rc" -ne 0 ]; then
		pass "a nonexistent path exits non-zero (got $rc)"
	else
		fail "a nonexistent path exited 0, want non-zero"
	fi
}

# check_golden compares the captured CLI output against testdata/golden. The
# capture runs on testdata/fixtures only; that tree is frozen, so the goldens
# describe CLI behavior instead of the repository's own (moving) source.
check_golden() {
	section "golden CLI output (testdata/golden)"

	if ! $with_golden; then
		note "SKIP  --with-golden not given, goldens not compared"
		return
	fi

	# F8: the fixture tree must not be dirty or untracked; otherwise the goldens
	# would encode a local edit instead of the committed frozen corpus.
	local dirty
	dirty=$(git status --porcelain -uall -- testdata/fixtures)
	if [ -n "$dirty" ]; then
		fail "frozen fixture tree testdata/fixtures is not clean"
		printf '%s\n' "$dirty" | sed 's/^/      /'
	else
		pass "frozen fixture tree testdata/fixtures is clean"
	fi

	# The golden directory must contain exactly the expected artifacts: an extra
	# file is silently ignored by a fixed-name loop, and a missing one must not
	# look like a pass.
	local expected_names actual_names
	expected_names=$(printf '%s\n' "${golden_files[@]}" | sort)
	actual_names=$(cd "$root/testdata/golden" 2>/dev/null && ls -1 | sort || true)
	if [ "$expected_names" = "$actual_names" ]; then
		pass "testdata/golden contains exactly ${#golden_files[@]} expected files"
	else
		fail "testdata/golden file set differs from the expected artifacts"
		diff -u <(printf '%s\n' "$expected_names") <(printf '%s\n' "$actual_names") | sed 's/^/      /' || true
	fi

	if ! bash "$script_dir/capture-cli-golden.sh" "$tmp_dir/golden" >"$tmp_dir/capture.log" 2>&1; then
		fail "capture-cli-golden.sh failed"
		cat "$tmp_dir/capture.log"
		return
	fi

	local name
	for name in "${golden_files[@]}"; do
		if compare_file "$root/testdata/golden/$name" "$tmp_dir/golden/$name" >"$tmp_dir/golden.diff"; then
			pass "golden $name"
		else
			fail "golden $name differs"
			head -40 "$tmp_dir/golden.diff"
		fi
	done
}

# check_self_test proves the gate is capable of failing. Without this, a bug in
# a comparator turns the gate into a no-op that always prints PASS.
check_self_test() {
	section "self-test: the gate must be able to fail"

	if ! $self_test; then
		note "SKIP  --self-test not given"
		return
	fi

	api_snapshot >"$tmp_dir/self-api.txt"

	# The snapshot itself must carry the two fragments `go doc .` used to hide.
	local required missing=0
	for required in 'enableDiagnostics bool' 'func (s Stat) String() string'; do
		if ! grep -qF -- "$required" "$tmp_dir/self-api.txt"; then
			fail "self-test: snapshot is missing $required"
			missing=$((missing + 1))
		fi
	done

	if [ "$missing" -eq 0 ]; then
		pass "self-test: snapshot carries full signatures and exported methods"
	fi

	# The API comparator must notice a removed symbol and a removed method.
	local tampered="$tmp_dir/tampered-api.txt"
	grep -v '^func ComplexityStats(f ' "$root/expected-api.txt" >"$tampered" || true
	if compare_api "$tampered" "$tmp_dir/self-api.txt" >/dev/null; then
		fail "self-test: API comparator did not detect a removed symbol"
	else
		pass "self-test: API comparator detects a removed symbol"
	fi

	grep -v '^func (s Stat) String() string$' "$root/expected-api.txt" >"$tampered" || true
	if compare_api "$tampered" "$tmp_dir/self-api.txt" >/dev/null; then
		fail "self-test: API comparator did not detect a removed method"
	else
		pass "self-test: API comparator detects a removed method"
	fi

	# The golden comparator must notice a one-byte change.
	local tampered_golden="$tmp_dir/tampered-cli-json.json"
	cp "$root/testdata/golden/cli-json.json" "$tampered_golden"
	printf 'x' >>"$tampered_golden"
	if compare_file "$tampered_golden" "$root/testdata/golden/cli-json.json" >/dev/null; then
		fail "self-test: golden comparator did not detect a byte change"
	else
		pass "self-test: golden comparator detects a byte change"
	fi

	# The coverage comparison must be able to fail.
	if compare_coverage "$coverage_floor_module" 100; then
		fail "self-test: coverage comparator accepted a floor of 100"
	else
		pass "self-test: coverage comparator rejects a floor of 100"
	fi

	# Goldens must be reproducible; two captures must agree byte for byte.
	if bash "$script_dir/capture-cli-golden.sh" "$tmp_dir/self-g1" >/dev/null 2>&1 &&
		bash "$script_dir/capture-cli-golden.sh" "$tmp_dir/self-g2" >/dev/null 2>&1; then
		if diff -r -q "$tmp_dir/self-g1" "$tmp_dir/self-g2" >/dev/null 2>&1; then
			pass "self-test: golden capture is deterministic across two runs"
		else
			fail "self-test: golden capture is not deterministic"
			diff -r "$tmp_dir/self-g1" "$tmp_dir/self-g2" | head -20 || true
		fi
	else
		fail "self-test: golden capture failed"
	fi
}

# The lint section is report-only: master @ e304e03 already reports errcheck
# findings, and this harness does not change .go files, so lint must not decide
# whether the gate passes.
check_lint() {
	section "golangci-lint run ./... (report-only)"

	if ! command -v golangci-lint >/dev/null 2>&1; then
		note "SKIP  golangci-lint not installed"
		return
	fi

	local out
	if out=$(golangci-lint run ./... 2>&1); then
		pass "golangci-lint run ./... (no findings)"
		return
	fi

	note "non-blocking: golangci-lint reported findings"
	printf '%s\n' "$out" | sed 's/^/      /'
}

check_environment
check_build
check_vet
check_gofmt
check_tests
check_coverage
check_api
check_exit_codes
check_golden
check_lint
check_self_test

printf '\n'
if [ "$failures" -eq 0 ]; then
	echo "ALL CHECKS PASSED"
	exit 0
fi

echo "CHECKS FAILED ($failures failing section(s))"
exit 1
