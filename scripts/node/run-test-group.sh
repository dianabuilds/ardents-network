#!/bin/sh
# Keep one timeout for the whole group. Go accepts an empty or partially
# matching -test.run expression, so check the very same selection first.
set -eu
binary=$1
test "$2" = '-timeout=3m' || { echo 'native test group requires its registered timeout' >&2; exit 2; }
timeout=${2#-timeout=}
shift 2
test "$#" -gt 0
pattern=$(IFS='|'; printf '^(%s)$' "$*")
expected=$(printf '%s\n' "$@" | LC_ALL=C sort)
observed=$("$binary" -test.list="$pattern")
test "$(printf '%s\n' "$observed" | LC_ALL=C sort)" = "$expected" || {
    printf 'Native test group differs. Expected:\n%s\nDiscovered:\n%s\n' "$expected" "$observed" >&2
    exit 2
}
exec "$binary" -test.v=true -test.run="$pattern" -test.timeout="$timeout"
