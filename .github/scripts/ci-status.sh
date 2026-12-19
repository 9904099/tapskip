#!/usr/bin/env bash
# Append a result line to <file> on the orphan ci-status branch.
#   bash .github/scripts/ci-status.sh ci.md "CI success · main @ abc1234 · …"
# The newest line is first; the file keeps the last 50 entries.
set -euo pipefail
file=$1
line=$2
git config user.name "github-actions[bot]"
git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
work=$(mktemp -d)
for attempt in 1 2 3 4 5; do
  rm -rf "$work" && mkdir -p "$work"
  if git fetch -q origin ci-status 2>/dev/null; then
    git worktree add -q --detach "$work" FETCH_HEAD
  else
    git worktree add -q --detach "$work" HEAD
    (cd "$work" && git checkout -q --orphan ci-status-new && git rm -rfq . && git clean -fdq)
  fi
  (
    cd "$work"
    { echo "- $line"; [[ -f "$file" ]] && head -n 49 "$file"; } > "$file.new"
    mv "$file.new" "$file"
    git add "$file"
    git commit -qm "ci-status: $line"
  )
  if (cd "$work" && git push -q origin HEAD:refs/heads/ci-status); then
    git worktree remove --force "$work"
    exit 0
  fi
  git worktree remove --force "$work"
  sleep $((attempt * 3))
done
echo "could not update ci-status" >&2
exit 1
