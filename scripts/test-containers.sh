#!/usr/bin/env bash
# Start or remove idle containers for testing the UI.
#
#   scripts/test-containers.sh        add 20 containers
#   scripts/test-containers.sh 5      add 5 containers
#   scripts/test-containers.sh rm     remove all containers made by this script

set -euo pipefail

prefix="nawa-test"
label="nawa.test=1" # only containers with this label are ever removed
image="busybox:latest"

if [[ "${1:-}" == "rm" ]]; then
    ids=$(docker ps -aq --filter "label=$label")
    if [[ -z "$ids" ]]; then
        echo "no test containers to remove"
        exit 0
    fi
    # shellcheck disable=SC2086 # one argument per ID
    docker rm -f $ids >/dev/null
    echo "removed $(wc -l <<<"$ids") test containers"
    exit 0
fi

count="${1:-20}"
if [[ ! "$count" =~ ^[1-9][0-9]*$ ]]; then
    echo "usage: $0 [count | rm]" >&2
    exit 1
fi

# Continue numbering after the highest test container that already exists.
names=$(docker ps -a --filter "label=$label" --format '{{.Names}}')
last=$(sed -n "s/^$prefix-0*\([0-9]\+\)$/\1/p" <<<"$names" | sort -n | tail -n 1)
first=$((${last:-0} + 1))

for ((n = first; n < first + count; n++)); do
    name=$(printf '%s-%02d' "$prefix" "$n")
    # --init lets Stop work right away instead of waiting for a timeout.
    docker run -d --init --network none --label "$label" --name "$name" "$image" sleep infinity >/dev/null
done

echo "started $count containers, $prefix-$(printf '%02d' "$first") to $name"
