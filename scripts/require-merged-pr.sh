#!/usr/bin/env bash
# Chỉ cho deploy commit sinh ra từ việc merge một PR vào main.
# Dùng: require-merged-pr.sh <owner/repo> <sha>   (cần gh và GH_TOKEN)
set -euo pipefail
repo=$1
sha=$2

# GitHub có thể chậm vài giây mới gắn commit vừa merge với PR của nó.
for attempt in 1 2 3 4 5; do
  pr=$(gh api "repos/$repo/commits/$sha/pulls" \
    --jq "[.[] | select(.merged_at != null and .base.ref == \"main\" and .merge_commit_sha == \"$sha\")][0].number // empty")
  if [ -n "$pr" ]; then
    echo "Commit $sha đến từ PR #$pr."
    exit 0
  fi
  if [ "$attempt" -lt 5 ]; then sleep 5; fi
done

echo "Commit $sha không đến từ PR đã merge vào main: không deploy." >&2
exit 1
