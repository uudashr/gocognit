#!/usr/bin/env bash
# Captures the gocognit CLI output into golden files, so a later refactor can be
# proven behavior-preserving.
#
# The goldens are captured from testdata/fixtures ONLY. That tree is a frozen
# module: no refactor task may edit it, so the goldens describe CLI behavior and
# do not move when the repository's own source is refactored (code moves, line
# numbers shift, files are deleted or added).
#
# Every invocation receives the absolute fixture path. The syntactic path emits
# the path exactly as given and the -exact-recursion path emits absolute paths,
# so passing an absolute path keeps both modes consistent; the fixture root is
# then rewritten to the literal token <FIXTURES>.
#
# Usage: scripts/capture-cli-golden.sh [output-dir]   (default: testdata/golden)
set -euo pipefail

script_dir=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(CDPATH='' cd -- "$script_dir/.." && pwd)
out_dir=${1:-"$root/testdata/golden"}
fixtures_dir="$root/testdata/fixtures"

tmp_dir=$(mktemp -d)
trap 'rm -rf "$tmp_dir"' EXIT

bin="$tmp_dir/gocognit"
(cd "$root" && go build -o "$bin" ./cmd/gocognit)

mkdir -p "$out_dir"

# $root is interpolated into a sed program as a BRE and as part of the pattern,
# so every character that has meaning to sed is backslash-escaped first. Without
# this, a checkout path containing [ ] \ . * ^ $ & | would either break the
# expression or over-match, leaving absolute paths in the goldens.
esc=$(printf '%s' "$fixtures_dir" | sed 's/[][\\.*^$&|/]/\\&/g')

# encoding/json escapes & < > as \u0026 \u003c \u003e, so on a checkout path
# containing one of those characters the raw form never appears in a JSON
# artifact and the sed rewrite above silently leaves the machine-specific path
# in place. Both the raw and the JSON-escaped form are rewritten to <FIXTURES>;
# the assertion below then proves no artifact still carries the checkout path.
fixtures_html=$(printf '%s' "$fixtures_dir" | sed 's/&/\\u0026/g; s/</\\u003c/g; s/>/\\u003e/g')
esc_html=$(printf '%s' "$fixtures_html" | sed 's/[][\\.*^$&|/]/\\&/g')

# capture <name> <allowed-exit> <flag>...: run the CLI on the frozen fixture
# tree, keep stdout only, normalize the fixture root, and move the finished file
# into place. <allowed-exit> is 0 for normal captures; cli-over.text legitimately
# exits 1 because -over N returns 1 when the output is non-empty.
capture() {
	local name=$1 allowed=$2
	shift 2

	local status=0
	"$bin" "$@" "$fixtures_dir" 2>/dev/null | sed -e "s|$esc|<FIXTURES>|g" -e "s|$esc_html|<FIXTURES>|g" >"$tmp_dir/$name" || status=$?

	if [ "$status" -ne 0 ] && [ "$status" -ne "$allowed" ]; then
		echo "capture $name: CLI exited $status (allowed: $allowed)" >&2
		return 1
	fi

	# Never commit a machine-specific path. Both the raw and the JSON-escaped
	# form are rejected; failing loudly here is the whole point of the
	# normalization, because a leaked path makes the goldens red elsewhere.
	if grep -qF -e "$fixtures_dir" -e "$fixtures_html" "$tmp_dir/$name"; then
		echo "capture $name: checkout path leaked into the golden (raw or JSON-escaped)" >&2
		return 1
	fi

	mv "$tmp_dir/$name" "$out_dir/$name"
}

capture cli-json-d.json 0 -over 0 -json -d
capture cli-json.json 0 -over 0 -json
capture cli-text.txt 0 -over 0 -top 1000 -avg
capture cli-exact-json-d.json 0 -over 0 -exact-recursion -json -d
capture cli-ignore.json 0 -over 0 -json -d -ignore hidden
capture cli-notest.json 0 -over 0 -json -d -test=false
capture cli-format.txt 0 -over 0 -f '{{.Complexity}}|{{.PkgName}}|{{.FuncName}}|{{.Pos}}'
capture cli-over.text 1 -over 2

echo "captured 8 golden files into $out_dir"
