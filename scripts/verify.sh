#!/usr/bin/env bash
# Acceptance gate for the gocognit refactor: every section prints PASS/FAIL and
# any failing section makes the script exit non-zero.
#
# Usage: scripts/verify.sh [--with-golden] [--update-api] [--self-test]
#   --with-golden  also recapture the CLI goldens into a temp dir and byte-diff
#   --update-api   rewrite expected-api.txt from the current public API snapshot
#   --self-test    prove the gate can fail (mutates temp copies only)
set -euo pipefail

script_dir=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(CDPATH='' cd -- "$script_dir/.." && pwd)
cd "$root"

# Coverage floors: measured on master @ e304e03. Raise them when coverage grows;
# a drop below these numbers is treated as a regression.
coverage_floor_gocognit=79.8
coverage_floor_cmd=10.2

golden_files=(cli-json-d.json cli-json.json cli-text.txt cli-exact-json-d.json)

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

failures=0

section() { printf '\n== %s\n' "$1"; }
pass() { printf 'PASS  %s\n' "$1"; }
fail() {
	printf 'FAIL  %s\n' "$1"
	failures=$((failures + 1))
}
note() { printf 'NOTE  %s\n' "$1"; }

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

# check_coverage <package> <floor-percent> <label>
check_coverage() {
	local pkg=$1 floor=$2 label=$3
	local profile="$tmp_dir/cover-$(echo "$pkg" | tr -c 'a-zA-Z0-9' '_').out"

	if ! go test -count=1 -coverprofile="$profile" "$pkg" >"$tmp_dir/cover.log" 2>&1; then
		fail "coverage $label: tests failed"
		cat "$tmp_dir/cover.log"
		return
	fi

	local total
	total=$(go tool cover -func="$profile" | tail -1 | awk '{print $NF}' | tr -d '%')

	if awk -v got="$total" -v floor="$floor" 'BEGIN { exit !(got + 0 >= floor + 0) }'; then
		pass "coverage $label: ${total}% >= ${floor}%"
	else
		fail "coverage $label: ${total}% < ${floor}%"
	fi
}

check_coverage_all() {
	section "coverage floors"

	check_coverage "." "$coverage_floor_gocognit" "gocognit"
	check_coverage "./cmd/gocognit" "$coverage_floor_cmd" "cmd/gocognit"
}

# api_snapshot writes the public surface: every top-level exported func, type,
# var and const that `go doc .` prints, sorted for a stable diff.
#
# `go doc .` prints functions that are associated with a type indented under
# that type, e.g.
#
#     type Stat struct{ ... }
#         func ComplexityStats(f *ast.File, fset *token.FileSet, stats []Stat) []Stat
#
# Those indented lines are where the load-bearing API lives, so they MUST be
# captured; matching only column-0 lines silently drops ComplexityStats,
# ComplexityStatsWithDiagnostic, the ForFiles variants and the Scan* pair.
api_snapshot() {
	go doc . | grep -E '^(func|type|var|const) |^    func ' | sort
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

check_api() {
	section "public API snapshot (expected-api.txt)"

	if ! api_snapshot >"$tmp_dir/api.txt" 2>"$tmp_dir/api.err"; then
		fail "go doc . failed"
		cat "$tmp_dir/api.err"
		return
	fi

	if $update_api; then
		cp "$tmp_dir/api.txt" "$root/expected-api.txt"
		pass "expected-api.txt rewritten from go doc ."
		return
	fi

	if diff -u "$root/expected-api.txt" "$tmp_dir/api.txt" >"$tmp_dir/api.diff"; then
		pass "public API unchanged"
	else
		fail "public API changed (run scripts/verify.sh --update-api if intended)"
		cat "$tmp_dir/api.diff"
	fi
}

# check_self_test proves the gate is capable of failing. Without this, a bug in
# the comparator (which happened once: indented `func` lines were not captured)
# turns the gate into a no-op that always prints PASS.
check_self_test() {
	section "self-test: the gate must be able to fail"

	if ! $self_test; then
		note "SKIP  --self-test not given"
		return
	fi

	api_snapshot >"$tmp_dir/self-api.txt"

	# Guard against the exact historical defect: type-associated funcs missing.
	if grep -q '^    func ComplexityStats(' "$tmp_dir/self-api.txt"; then
		pass "API snapshot captures type-associated funcs (ComplexityStats)"
	else
		fail "API snapshot dropped type-associated funcs - the gate cannot detect their removal"
	fi

	# The comparator must notice a symbol disappearing.
	if grep -v '^    func ComplexityStats(' "$tmp_dir/self-api.txt" >"$tmp_dir/self-api-tampered.txt" &&
		! diff -q "$tmp_dir/self-api-tampered.txt" "$tmp_dir/self-api.txt" >/dev/null 2>&1; then
		pass "API comparator detects a removed symbol"
	else
		fail "API comparator did not detect a removed symbol"
	fi

	# Goldens must be reproducible; two captures must agree byte for byte.
	if bash "$script_dir/capture-cli-golden.sh" "$tmp_dir/self-g1" >/dev/null 2>&1 &&
		bash "$script_dir/capture-cli-golden.sh" "$tmp_dir/self-g2" >/dev/null 2>&1; then
		if diff -r -q "$tmp_dir/self-g1" "$tmp_dir/self-g2" >/dev/null 2>&1; then
			pass "golden capture is deterministic across two runs"
		else
			fail "golden capture is not deterministic"
			diff -r "$tmp_dir/self-g1" "$tmp_dir/self-g2" | head -20
		fi

		# The comparator must notice a one-byte change.
		printf 'x' >>"$tmp_dir/self-g1/cli-json.json"
		if diff -q "$tmp_dir/self-g1/cli-json.json" "$tmp_dir/self-g2/cli-json.json" >/dev/null 2>&1; then
			fail "golden comparator did not detect a byte change"
		else
			pass "golden comparator detects a byte change"
		fi
	else
		fail "golden capture failed during self-test"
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

check_golden() {
	section "golden CLI output (testdata/golden)"

	if ! $with_golden; then
		note "SKIP  --with-golden not given, goldens not compared"
		return
	fi

	if ! bash "$script_dir/capture-cli-golden.sh" "$tmp_dir/golden" >"$tmp_dir/capture.log" 2>&1; then
		fail "capture-cli-golden.sh failed"
		cat "$tmp_dir/capture.log"
		return
	fi

	local name
	for name in "${golden_files[@]}"; do
		if diff -q "$root/testdata/golden/$name" "$tmp_dir/golden/$name" >/dev/null 2>&1; then
			pass "golden $name"
		else
			fail "golden $name differs"
			diff -u "$root/testdata/golden/$name" "$tmp_dir/golden/$name" >"$tmp_dir/golden.diff" || true
			head -40 "$tmp_dir/golden.diff"
		fi
	done
}

check_build
check_vet
check_gofmt
check_tests
check_coverage_all
check_api
check_lint
check_golden
check_self_test

printf '\n'
if [ "$failures" -eq 0 ]; then
	echo "ALL CHECKS PASSED"
	exit 0
fi

echo "CHECKS FAILED ($failures failing section(s))"
exit 1
