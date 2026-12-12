#!/bin/sh
# Runs the text-format plugin, building it on first use.
set -e

dir="$(cd "$(dirname "$0")" && pwd)"
bin="$dir/text-format"

if [ ! -x "$bin" ]; then
	root="$(cd "$dir/../.." && pwd)"

	# The plugin module replaces the thrift module with the repository root,
	# whose go.mod is not committed.
	[ -f "$root/go.mod" ] || printf 'module github.com/upfluence/thrift\n\ngo 1.25\n' > "$root/go.mod"

	# The plugin protocol runs on stdout.
	(cd "$dir" && go build -o "$bin" .) >&2
fi

exec "$bin" "$@"
