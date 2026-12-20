#!/usr/bin/env bash
# Run a complete application snapshot in a private rehearsal.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
ref=${BACKEND_REF:-worktree}
export CANTEEN_STORE=local EXTENDDB_ENDPOINT=http://127.0.0.1:18080
export CANTEEN_DATE="${1:-$(TZ=Asia/Kolkata date -d '+2 days' +%Y%m%d)}"
CANTEEN_REHEARSAL=$(tr -d '-' </proc/sys/kernel/random/uuid)
export CANTEEN_REHEARSAL
build=$(mktemp -d "${TMPDIR:-/tmp}/canteen-preview.XXXXXXXX")
if [[ $ref == worktree ]]; then
    commit="working files"
    cp -R main.go go.{mod,sum} internal web "$build/"
else
    commit=$(git rev-parse --verify --end-of-options "$ref^{commit}")
    git archive "$commit" -- main.go go.mod go.sum internal web | tar -x -C "$build"
fi
cd "$build"
printf 'Backend %s, service date %s, build %s\n' "$commit" "$CANTEEN_DATE" "$build"
go build -o preview .
exec ./preview
