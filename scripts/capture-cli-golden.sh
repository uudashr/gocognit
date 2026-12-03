#!/usr/bin/env bash
# Captures the gocognit CLI output into golden files, so a later refactor can be
# proven behavior-preserving. The absolute repository root is rewritten to the
# literal token <ROOT>, so goldens do not depend on where the checkout lives.
#
# Usage: scripts/capture-cli-golden.sh [output-dir]   (default: testdata/golden)
set -euo pipefail

script_dir=$(CDPATH='' cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
root=$(CDPATH='' cd -- "$script_dir/.." && pwd)
out_dir=${1:-"$root/testdata/golden"}

tmp_dir=$(mktemp -d)
trap 'rm -rf "$tmp_dir"' EXIT

bin="$tmp_dir/gocognit"
(cd "$root" && go build -o "$bin" ./cmd/gocognit)

mkdir -p "$out_dir"

# capture <name> <flag>...: run the CLI on the repository root, keep stdout only,
# normalize the root path, then move the finished file into place (idempotent).
capture() {
	local name=$1
	shift

	"$bin" "$@" "$root" 2>/dev/null | sed "s|$root|<ROOT>|g" >"$tmp_dir/$name"
	mv "$tmp_dir/$name" "$out_dir/$name"
}

capture cli-json-d.json -over 0 -json -d
capture cli-json.json -over 0 -json
capture cli-text.txt -over 0 -top 1000 -avg
capture cli-exact-json-d.json -over 0 -exact-recursion -json -d

echo "captured 4 golden files into $out_dir"
