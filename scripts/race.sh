#!/usr/bin/env bash
# One shard of the race tests: scripts/race.sh <shard> <shards>.
# fair, lovebird and pp take minutes each under -race, so their tests are
# dealt round robin across the shards; shard 0 also runs every other package.
# A name two of them share runs wherever it lands in each, so none is missed.
# ponytail: round robin by name, not by time; weigh by duration if one
# shard keeps running long.
set -euo pipefail
shard=$1
shards=$2
slow=(./internal/modules/fair ./internal/modules/lovebird ./internal/modules/pp)

names=$(go test -list . "${slow[@]}" | grep -E '^(Test|Example|Fuzz)' | sort -u |
	awk -v s="$shard" -v n="$shards" '(NR - 1) % n == s' | paste -sd '|')
args=(-race -timeout 20m)
[ -n "$names" ] && go test "${args[@]}" -run "^($names)\$" "${slow[@]}"

if [ "$shard" = 0 ]; then
	go test "${args[@]}" $(go list ./... | grep -vE '/internal/modules/(fair|lovebird|pp)$')
fi
