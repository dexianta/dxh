#!/usr/bin/env bash
# Run a single Go package's tests in parallel across N isolated OS processes
# while compiling the test binary only once.
#
# Usage: scripts/go-test-sharded.sh <pkg> [shards] [extra -test.* flags...]
# Example:
#   DXH_TEST_BACKEND=socket scripts/go-test-sharded.sh ./internal/tui 4 -test.short
set -euo pipefail

if [ "$#" -lt 1 ]; then
  echo "usage: $0 <pkg> [shards] [extra -test.* flags...]" >&2
  exit 2
fi

pkg="$1"
shift
shards="${1:-4}"
if [ "$#" -ge 1 ]; then
  shift
fi

if ! [[ "$shards" =~ ^[1-9][0-9]*$ ]]; then
  echo "invalid shard count: $shards" >&2
  exit 2
fi

pkg_dir="$(go list -f '{{.Dir}}' "$pkg")"
base_tmp="${TMPDIR:-/tmp}"
base_tmp="${base_tmp%/}"
work_dir="$(mktemp -d "${base_tmp}/go-test-shard.XXXXXX")"
trap 'rm -rf "$work_dir"' EXIT

bin="$work_dir/pkg.test"
t0=$(date +%s)
go test -race -c -o "$bin" "$pkg"
t_compile=$(($(date +%s) - t0))

# Discover all top-level Test* functions (sorted for deterministic sharding).
tests=()
while IFS= read -r name; do
  [ -n "$name" ] && tests+=("$name")
done < <(cd "$pkg_dir" && "$bin" -test.list '^Test' | grep '^Test' | LC_ALL=C sort)

total="${#tests[@]}"
if [ "$total" -eq 0 ]; then
  echo "no tests found in $pkg" >&2
  exit 1
fi

if [ "$shards" -gt "$total" ]; then
  shards="$total"
fi

# Round-robin partition distributes clustered prefixes (e.g. TestHQ*, TestCatalog*) evenly.
for ((s = 0; s < shards; s++)); do
  : > "$work_dir/list-$s"
done
for ((i = 0; i < total; i++)); do
  s=$((i % shards))
  printf '%s\n' "${tests[$i]}" >> "$work_dir/list-$s"
done

echo "Compiled $pkg in ${t_compile}s — running $total tests across $shards shards (DXH_TEST_BACKEND=${DXH_TEST_BACKEND:-direct})"

pids=()
for ((s = 0; s < shards; s++)); do
  pattern="^($(paste -sd'|' "$work_dir/list-$s"))$"
  shard_home="$work_dir/home-$s"
  shard_tmp="$work_dir/tmp-$s"
  mkdir -p "$shard_home" "$shard_tmp"
  (
    cd "$pkg_dir"
    HOME="$shard_home" TMPDIR="$shard_tmp" \
      "$bin" -test.count=1 -test.timeout=8m "$@" -test.run "$pattern"
  ) > "$work_dir/out-$s.log" 2>&1 &
  pids+=("$!")
done

failed=0
for ((s = 0; s < shards; s++)); do
  if ! wait "${pids[$s]}"; then
    failed=1
    echo "=== SHARD $((s + 1))/$shards FAILED ($pkg) ===" >&2
    cat "$work_dir/out-$s.log" >&2
  fi
done

elapsed=$(($(date +%s) - t0))
if [ "$failed" -ne 0 ]; then
  echo "FAIL $pkg (${elapsed}s, $shards shards)" >&2
  exit 1
fi

echo "ok  	$pkg	${elapsed}s (compile ${t_compile}s, $total tests across $shards shards)"
