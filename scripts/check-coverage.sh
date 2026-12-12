#!/usr/bin/env bash
# Module coverage floor. Prints one line and exits:
#
#   0  coverage is at or above the floor
#   1  coverage is below the floor
#   2  the tests failed, so there is no measurement
#
# Usage: scripts/check-coverage.sh [floor]
#
# The floor lives here and nowhere else: the acceptance gate calls this script and
# so does CI, so the number cannot drift between them.
#
# Coverage is measured for the whole module, not per package: code moving into
# internal/ keeps the module total meaningful, while a per-package floor would
# measure a different statement set.
#
# The floor sits one point below the measured value on purpose. At 92.0% the tree
# has 613 statements with 564 covered, so a floor of exactly 92.0 leaves no slack:
# one uncovered line (564/614 = 91.86%) or one statement losing cover
# (563/613 = 91.83%) trips it, turning an ordinary change into an opaque failure
# and inviting someone to lower the number. The budget absorbs that noise while
# still failing on a real regression (7 statements lost: 557/613 = 90.9%).
#
# Policy: raise the floor when coverage grows materially; never lower it to make a
# change pass.
set -euo pipefail

script_dir=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(CDPATH='' cd -- "$script_dir/.." && pwd)
cd "$root"

floor=${1:-91.0}

# awk coerces a non-numeric floor to 0, so a typo would pass everything.
if ! [[ "$floor" =~ ^[0-9]+([.][0-9]+)?$ ]]; then
	echo "coverage: floor '${floor}' is not a number"
	exit 2
fi

profile=$(mktemp)
log=$(mktemp)
trap 'rm -f "$profile" "$log"' EXIT

if ! go test -count=1 -coverpkg=./... -coverprofile="$profile" ./... >"$log" 2>&1; then
	echo "coverage: tests failed"
	cat "$log"
	exit 2
fi

got=$(go tool cover -func="$profile" | tail -1 | awk '{print $NF}' | tr -d '%')

if awk -v got="$got" -v floor="$floor" 'BEGIN { exit !(got + 0 >= floor + 0) }'; then
	echo "module coverage: ${got}% >= ${floor}%"
	exit 0
fi

echo "module coverage: ${got}% < ${floor}%"
exit 1
