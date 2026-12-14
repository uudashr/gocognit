#!/usr/bin/env bash
# Acceptance gate for the gocognit refactor: every section prints PASS/FAIL and
# any failing section makes the script exit non-zero.
#
# Usage: scripts/verify.sh [--with-golden] [--update-api] [--allow-shrink] [--self-test]
#   --with-golden  recapture the CLI goldens from testdata/fixtures and byte-diff
#   --update-api   rewrite expected-api.txt from the current public API snapshot
#   --allow-shrink only with --update-api: permit writing a snapshot with fewer
#                  lines than the current expected-api.txt, for an intentional,
#                  documented API shrink (an accidental one must still fail)
#   --self-test    prove the gate can fail (mutates temp copies only)
set -euo pipefail

script_dir=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(CDPATH='' cd -- "$script_dir/.." && pwd)
cd "$root"

fixtures_dir="$root/testdata/fixtures"

# Coverage is measured for the whole module, not per package: code moving into
# internal/ keeps the module total meaningful, while a per-package floor would
# measure a different statement set. The floor itself lives in
# scripts/check-coverage.sh, which CI calls too, so the number has one home.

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
# api_required is every declaration the verified surface promises to keep. The
# --update-api guard refuses to write a snapshot missing any of them, so an
# accidental (or habitual) --allow-shrink cannot quietly drop one of the symbols
# external consumers rely on. Keep this in step with the intended public surface:
# 8 declarations, 3 exported methods, and the 3 documented struct fragments.
api_required=(
	'const Doc ='
	'var Analyzer ='
	'func Complexity('
	'func ComplexityStats('
	'func ComplexityStatsWithDiagnostic('
	'type Stat struct {'
	'type Diagnostic struct {'
	'type DiagnosticPosition struct {'
	'func (s Stat) String() string'
	'func (d Diagnostic) String() string'
	'func (pos DiagnosticPosition) String() string'
	'enableDiagnostics bool'
	'Diagnostics []Diagnostic'
	'Inc     int'
)

with_golden=false
update_api=false
allow_shrink=false
self_test=false
for arg in "$@"; do
	case "$arg" in
	--with-golden) with_golden=true ;;
	--update-api) update_api=true ;;
	--allow-shrink) allow_shrink=true ;;
	--self-test) self_test=true ;;
	*)
		echo "unknown option: $arg" >&2
		exit 2
		;;
	esac
done

if $allow_shrink && ! $update_api; then
	echo "--allow-shrink is only valid together with --update-api" >&2
	exit 2
fi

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

# tamper_remove_line <source> <pattern> <out> <expected-lines>: copy source to
# out and drop the single line matching pattern. Returns non-zero unless the
# copy really lost exactly one line, so a missing or empty source cannot be
# mistaken for a passing negative control.
tamper_remove_line() {
	local source=$1 pattern=$2 out=$3 expected=$4 lines

	cp "$source" "$out"
	grep -v -- "$pattern" "$out" >"$out.tmp"
	mv "$out.tmp" "$out"

	lines=$(wc -l <"$out" | tr -d ' ')
	[ "$lines" -eq "$expected" ]
}

check_environment() {
	section "environment"

	printf 'go version: %s\n' "$(go version)"
	printf 'go env:     %s\n' "$(go env GOOS GOARCH | tr '\n' ' ')"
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

	local out status=0
	out=$(bash "$script_dir/check-coverage.sh" 2>&1) || status=$?

	case "$status" in
	0)
		pass "$out"
		;;
	1)
		fail "$out"
		;;
	*)
		fail "coverage: tests failed"
		printf '%s\n' "$out"
		;;
	esac
}

# check_complexity asserts the ceilings from check-complexity.sh. That script owns
# the numbers, which is why none are repeated here: a comment that restates them
# is the same stale-copy class as the coverage floor that used to appear in three
# places. The script does the comparison (one -over threshold cannot express
# several ceilings) and this section only translates its exit code into PASS/FAIL.
check_complexity() {
	section "cognitive complexity"

	local out status=0
	out=$(bash "$script_dir/check-complexity.sh" 2>&1) || status=$?

	case "$status" in
	0)
		if [ -z "$out" ]; then
			fail "cognitive complexity: the check passed but reported nothing"
			return
		fi

		while IFS= read -r line; do
			pass "$line"
		done <<<"$out"
		;;
	1)
		fail "cognitive complexity: a function is over its ceiling"
		printf '%s\n' "$out"
		;;
	*)
		fail "complexity: no measurement"
		printf '%s\n' "$out"
		;;
	esac
}

# check_api asserts the snapshot's required fragments unconditionally (not only
# under --self-test), compares it to expected-api.txt, and refuses to overwrite
# expected-api.txt with a degraded snapshot.
# api_missing_fragments prints the api_required fragments that file does not
# contain, one per line, and returns 1 when any are missing. Extracted so the
# self-test can prove the list has teeth against a tampered copy, rather than
# only asserting the happy path on the real snapshot.
api_missing_fragments() {
	local file=$1 required status=0

	for required in "${api_required[@]}"; do
		if ! grep -qF -- "$required" "$file"; then
			printf '%s\n' "$required"
			status=1
		fi
	done

	return "$status"
}

check_api() {
	section "public API snapshot (expected-api.txt)"

	if ! api_snapshot >"$tmp_dir/api.txt" 2>"$tmp_dir/api.err"; then
		fail "go doc -all . failed"
		cat "$tmp_dir/api.err"
		return
	fi

	local missing_list missing=0 required
	if missing_list=$(api_missing_fragments "$tmp_dir/api.txt"); then
		pass "API snapshot captures the full surface (${#api_required[@]} required fragments)"
	else
		while IFS= read -r required; do
			fail "API snapshot is missing: $required"
		done <<<"$missing_list"

		missing=1
	fi

	if $update_api; then
		local old_lines new_lines
		old_lines=$(wc -l <"$root/expected-api.txt" | tr -d ' ')
		new_lines=$(wc -l <"$tmp_dir/api.txt" | tr -d ' ')

		if [ "$missing" -ne 0 ]; then
			fail "--update-api refused: snapshot is missing required fragments"
			return
		fi

		if [ "$new_lines" -lt "$old_lines" ] && ! $allow_shrink; then
			fail "--update-api refused: new snapshot has $new_lines lines, expected-api.txt has $old_lines (pass --allow-shrink for an intentional shrink)"
			return
		fi

		cp "$tmp_dir/api.txt" "$root/expected-api.txt"
		if [ "$new_lines" -lt "$old_lines" ]; then
			printf 'WARNING intentional shrink: expected-api.txt rewritten %s -> %s lines (fewer than before, allowed by --allow-shrink)\n' "$old_lines" "$new_lines"
		fi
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

# check_recursion_engines pins the two recursion engines apart without goldens.
# testdata/fixtures/methodrec.go holds a mutually recursive method pair that the
# syntactic pass cannot attribute, so a plain run scores both methods lower than
# -exact-recursion, which resolves the cycle. The two JSON goldens pin the same
# numbers; this section holds even when --with-golden is not given.
check_recursion_engines() {
	section "recursion engines (syntactic vs -exact-recursion)"

	local bin="$tmp_dir/gocognit-recursion"
	if ! go build -o "$bin" ./cmd/gocognit >"$tmp_dir/recursion-build.log" 2>&1; then
		fail "recursion engines: build failed"
		cat "$tmp_dir/recursion-build.log"
		return
	fi

	local fmt_flag='{{.Complexity}} {{.FuncName}}'
	local syntactic_out="$tmp_dir/recursion-syntactic.out" exact_out="$tmp_dir/recursion-exact.out"
	if ! "$bin" -over 0 -f "$fmt_flag" "$fixtures_dir" >"$syntactic_out" 2>&1; then
		fail "recursion engines: syntactic run failed"
		cat "$syntactic_out"
		return
	fi

	if ! "$bin" -over 0 -f "$fmt_flag" -exact-recursion "$fixtures_dir" >"$exact_out" 2>&1; then
		fail "recursion engines: -exact-recursion run failed"
		cat "$exact_out"
		return
	fi

	local method syntactic exact
	for method in '(Alpha).Step' '(Beta).Step'; do
		syntactic=$(awk -v m="$method" '$2 == m { print $1 }' "$syntactic_out")
		exact=$(awk -v m="$method" '$2 == m { print $1 }' "$exact_out")

		if [ -z "$syntactic" ] || [ -z "$exact" ]; then
			fail "recursion engines: $method is missing from a report"
		elif [ "$syntactic" -lt "$exact" ]; then
			pass "recursion engines: $method scores $syntactic syntactically, $exact exactly"
		else
			fail "recursion engines: $method scores $syntactic syntactically, $exact exactly (want syntactic lower)"
		fi
	done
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

	# The fixture tree must not be dirty or untracked; otherwise the goldens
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

			# A one-entry change in tie order (byComplexity.Less uses >=) would
			# otherwise bury a real semantic delta under hundreds of diff lines.
			# The line-sorted diff stays silent when only the order churned and
			# shows just the lines whose content changed.
			local sorted_diff
			sorted_diff=$(diff <(sort "$root/testdata/golden/$name") <(sort "$tmp_dir/golden/$name") 2>&1 || true)
			if [ -z "$sorted_diff" ]; then
				printf '      sorted-line diff: identical multiset of lines (tie order churn only)\n'
			else
				printf '      sorted-line diff:\n'
				printf '%s\n' "$sorted_diff" | head -20 | sed 's/^/      /'
			fi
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

	# The snapshot itself must carry every promised fragment. Fail loudly, naming
	# each one, because a silently short list is how the surface drifts.
	local missing_list required
	if missing_list=$(api_missing_fragments "$tmp_dir/self-api.txt"); then
		pass "self-test: snapshot carries all ${#api_required[@]} required fragments (signatures, methods, fields)"
	else
		while IFS= read -r required; do
			fail "self-test: snapshot is missing $required"
		done <<<"$missing_list"
	fi

	# The API comparator must notice a removed symbol and a removed method.
	# Each control asserts its source first and tampers a copy, so it can only
	# pass when the comparator saw a real difference, never because its input
	# vanished. The copy must lose exactly one line.
	local api_source="$root/expected-api.txt"
	if [ ! -s "$api_source" ]; then
		fail "self-test: API negative control has no input ($api_source is missing or empty)"
		return
	fi
	pass "self-test: expected-api.txt exists and is non-empty"

	local source_lines tamper_dir
	source_lines=$(wc -l <"$api_source" | tr -d ' ')
	tamper_dir="$tmp_dir/self-tamper"
	mkdir -p "$tamper_dir"

	local tampered="$tamper_dir/tampered-api.txt"
	if ! tamper_remove_line "$api_source" '^func ComplexityStats(f ' "$tampered" $((source_lines - 1)); then
		fail "self-test: API symbol control did not remove exactly one line"
	elif compare_api "$tampered" "$tmp_dir/self-api.txt" >/dev/null; then
		fail "self-test: API comparator did not detect a removed symbol"
	else
		pass "self-test: API comparator detects a removed symbol"
	fi

	if ! tamper_remove_line "$api_source" '^func (s Stat) String() string$' "$tampered" $((source_lines - 1)); then
		fail "self-test: API method control did not remove exactly one line"
	elif compare_api "$tampered" "$tmp_dir/self-api.txt" >/dev/null; then
		fail "self-test: API comparator did not detect a removed method"
	else
		pass "self-test: API comparator detects a removed method"
	fi

	# The required-fragment list must have teeth of its own. Removing a symbol the
	# original six-item list did not cover must be reported as missing, otherwise
	# --allow-shrink could drop it without the earlier check noticing.
	local fragment_tampered="$tamper_dir/fragment-api.txt"
	local fragment_missing
	if ! tamper_remove_line "$api_source" '^func Complexity(' "$fragment_tampered" $((source_lines - 1)); then
		fail "self-test: required-fragment control did not remove exactly one line"
	else
		fragment_missing=$(api_missing_fragments "$fragment_tampered" || true)

		if grep -qF -- 'func Complexity(' <<<"$fragment_missing"; then
			pass "self-test: required-fragment list detects a removed symbol"
		else
			fail "self-test: required-fragment list did not detect a removed symbol"
		fi
	fi

	# The golden comparator must notice a one-byte change, again on a temp copy
	# of an input that is asserted to exist first.
	local golden_source="$root/testdata/golden/cli-json.json"
	if [ ! -s "$golden_source" ]; then
		fail "self-test: golden negative control has no input ($golden_source is missing or empty)"
		return
	fi
	pass "self-test: cli-json.json exists and is non-empty"

	local tampered_golden="$tamper_dir/tampered-cli-json.json"
	cp "$golden_source" "$tampered_golden"
	printf 'x' >>"$tampered_golden"
	if compare_file "$tampered_golden" "$golden_source" >/dev/null; then
		fail "self-test: golden comparator did not detect a byte change"
	else
		pass "self-test: golden comparator detects a byte change"
	fi

	# The coverage check must be able to fail on the floor, not only on a broken
	# run: exit 1 means "below the floor", exit 2 would mean the tests failed.
	local status=0
	bash "$script_dir/check-coverage.sh" 100 >/dev/null 2>&1 || status=$?

	if [ "$status" -eq 1 ]; then
		pass "self-test: coverage check rejects a floor of 100"
	else
		fail "self-test: coverage check exited ${status}, want 1 (floor rejected)"
	fi

	# The complexity check must be able to fail on a function ceiling, not only on
	# a broken build: exit 1 means "over the ceiling", exit 2 would mean there was
	# no measurement. The average ceiling is left impossible-proof (1000) so this
	# control cannot pass on the average instead of the per-function comparison.
	status=0
	bash "$script_dir/check-complexity.sh" 1 1000 1000 >/dev/null 2>&1 || status=$?

	if [ "$status" -eq 1 ]; then
		pass "self-test: complexity check rejects a per-function ceiling of 1"
	else
		fail "self-test: complexity check exited ${status}, want 1 (ceiling rejected)"
	fi

	# A ceiling typo must not silently become 0, which would pass every function.
	# Exit 2 on its own is also what a build failure returns, so the message must
	# name the rejection; the output is captured rather than discarded for that.
	local out
	status=0
	out=$(bash "$script_dir/check-complexity.sh" banana 2>&1) || status=$?

	if [ "$status" -eq 2 ] && printf '%s' "$out" | grep -q "is not a number"; then
		pass "self-test: complexity check rejects a non-numeric ceiling"
	else
		fail "self-test: complexity check exited ${status} ('${out}'), want 2 and a non-numeric ceiling message"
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

check_lint() {
	section "golangci-lint run ./... (linters, vet and formatting)"

	# The tool carries three checks that used to be separate steps: the linters,
	# the go vet passes, and the formatters. A machine without it would silently
	# lose all three, so its absence fails the gate rather than skipping it.
	if ! command -v golangci-lint >/dev/null 2>&1; then
		fail "golangci-lint is not installed; it now carries vet and formatting"
		return
	fi

	local out
	if out=$(golangci-lint run ./... 2>&1); then
		pass "golangci-lint run ./... (no findings)"
		return
	fi

	fail "golangci-lint run ./... reported findings"
	printf '%s\n' "$out"
}

check_environment
check_build
check_tests
check_coverage
check_complexity
check_api
check_exit_codes
check_recursion_engines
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
