#!/usr/bin/env bash
# Cognitive-complexity ceilings. Prints a line for the production and test worst
# cases, naming the average on the production line, and exits:
#
#   0  every function is at or below its ceiling
#   1  at least one function is over its ceiling
#   2  nothing could be measured: the command did not build, the analysis failed,
#      a ceiling or the average was not a number, or nothing was scored
#
# Usage: scripts/check-complexity.sh [production] [test] [average]
#
# The ceilings live here and nowhere else: verify.sh calls this script and so does
# CI, so a number cannot drift between them. The defaults are 15 per production
# function, 20 per test function and a 7 average over production code.
#
# Two function ceilings rather than one, because the metric's nesting premium
# over-charges test harnesses: a table inside a case inside a subtest loop pays
# +1+2+3 for iterating over inputs, which no reader experiences as nesting.
# Measured over the Go standard library, golang.org/x/tools and staticcheck, test
# medians equal production medians (5-7) and test p90 is lower, so 20 corrects
# that premium; it is not a concession that tests may be worse.
#
# Generated files are not special-cased: nothing in the analyzer detects them, so
# a generated file is scored like any other and will breach a ceiling somewhere.
# The tree contains none today. A generated file must either stay out of the tree
# or carry the ignore directive on every function in it -- the directive is read
# per declaration, so one comment at the top of the file does nothing. This script
# will not silently exempt a file.
#
# This is deliberately not golangci-lint's gocognit linter. That linter takes one
# min-complexity for the whole run and cannot re-threshold a path, so any single
# number is either too tight for tests or too loose for production; excluding a
# path instead would drop the majority of the code in a test-heavy module.
#
# The command's own exit code cannot express these ceilings either. One -over
# threshold applies to the whole run, and its exit 1 means "the threshold produced
# output" or a fatal error, not "this function is over its ceiling". So the runs
# below use -over -1 (report everything, always exit 0) and the comparison
# happens here, per ceiling.
#
# Policy: raise a ceiling only after the tree is comfortably inside it, never to
# make a change pass. The value is a ratchet, not a target.
set -euo pipefail

script_dir=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(CDPATH='' cd -- "$script_dir/.." && pwd)
cd "$root"

prod_ceiling=${1:-15}
test_ceiling=${2:-20}
avg_ceiling=${3:-7}

# awk coerces a non-numeric ceiling to 0, which would pass every function, so a
# typo is rejected before it can be used.
for n in "$prod_ceiling" "$test_ceiling" "$avg_ceiling"; do
	if ! [[ "$n" =~ ^[0-9]+([.][0-9]+)?$ ]]; then
		echo "complexity: ceiling '${n}' is not a number"
		exit 2
	fi
done

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
bin="$tmp/gocognit"

if ! go build -o "$bin" ./cmd/gocognit >"$tmp/build.log" 2>&1; then
	echo "complexity: the command failed to build"
	cat "$tmp/build.log"
	exit 2
fi

# The report format is chosen here rather than the default: the default is
# space-separated, so a checkout path containing a space would shift the fields
# and score a test function against the production ceiling. Tabs cannot appear in
# a Go path, and -over -1 is the value that also reports complexity-0 functions,
# which keeps an all-trivial tree from looking unmeasured. -over -1 cannot make
# the command exit 1, since that branch needs a positive threshold.
if ! "$bin" -over -1 -f $'{{.Complexity}}\t{{.FuncName}}\t{{.Pos}}' . >"$tmp/all" 2>"$tmp/err"; then
	echo "complexity: analysis failed"
	cat "$tmp/err"
	exit 2
fi

# The average is a second invocation, not arithmetic over $tmp/all: the average
# ceiling is over production code, and the report above includes test functions,
# which are the higher-ceiling half. -avg takes -test=false, so it is the only
# place that number can come from.
#
# The value is extracted with sed rather than a field split, so no parse here
# depends on the default report format.
avg=$("$bin" -avg -test=false . 2>"$tmp/avg.err" | sed -n 's/^Average: \(.*\)$/\1/p' | tail -1) || {
	echo "complexity: the average could not be measured"
	cat "$tmp/avg.err"
	exit 2
}

if ! [[ "$avg" =~ ^[0-9]+([.][0-9]+)?$ ]]; then
	echo "complexity: the average '${avg}' is not a number"
	exit 2
fi

read -r worst_prod worst_test worst_prod_func worst_test_func < <(
	awk -F'\t' '
		{ test = ($3 ~ /_test\.go:/) }
		test { if ($1 + 0 > wt) { wt = $1 + 0; wtf = $2 } next }
		{ if ($1 + 0 > wp) { wp = $1 + 0; wpf = $2 } }
		END { printf "%d %d %s %s\n", wp, wt, wpf, wtf }
	' "$tmp/all"
)

# The count matters more than the tail of the list: it says whether this is a
# handful of functions or a tree-wide problem, and the listing stops at 20 lines
# so a failing CI log stays readable.
offenders() {
	local rows total
	rows=$(awk -F'\t' -v ceiling="$1" -v want="$2" '
		{ test = ($3 ~ /_test\.go:/) ? 1 : 0 }
		test == want && $1 + 0 > ceiling + 0
	' "$tmp/all" | sort -k1 -nr)

	total=$(printf '%s\n' "$rows" | grep -c . || true)
	printf '%s\n' "$rows" | awk -F'\t' '{ printf "  %s %s %s\n", $1, $2, $3 }' | sed -n '1,20p'

	if [ "$total" -gt 20 ]; then
		echo "  ... $(($total - 20)) more over the ceiling"
	fi
}

status=0

if [ "${worst_prod_func:-}" = "" ]; then
	echo "complexity: production: no function was scored"
	exit 2
fi

if awk -v w="$worst_prod" -v c="$prod_ceiling" 'BEGIN { exit !(w + 0 > c + 0) }'; then
	echo "complexity: production worst ${worst_prod} (${worst_prod_func}) > ${prod_ceiling}"
	offenders "$prod_ceiling" 0
	status=1
else
	echo "complexity: production worst ${worst_prod} (${worst_prod_func}) <= ${prod_ceiling}, average ${avg} <= ${avg_ceiling}"
fi

if [ "${worst_test_func:-}" = "" ]; then
	echo "complexity: tests: no test function was scored"
	exit 2
fi

if awk -v w="$worst_test" -v c="$test_ceiling" 'BEGIN { exit !(w + 0 > c + 0) }'; then
	echo "complexity: tests worst ${worst_test} (${worst_test_func}) > ${test_ceiling}"
	offenders "$test_ceiling" 1
	status=1
else
	echo "complexity: tests worst ${worst_test} (${worst_test_func}) <= ${test_ceiling}"
fi

if awk -v a="$avg" -v c="$avg_ceiling" 'BEGIN { exit !(a + 0 > c + 0) }'; then
	echo "complexity: production average ${avg} > ${avg_ceiling}"
	status=1
fi

exit "$status"
