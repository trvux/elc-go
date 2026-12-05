#!/usr/bin/env bash
# Chỉ cho deploy khi MỌI commit kể từ lần deploy trước đều sinh ra từ việc
# merge một PR vào main. Chỉ kiểm commit mới nhất là chưa đủ: deploy chép
# toàn bộ code, nên commit đẩy thẳng trước đó sẽ lên server theo.
# Dùng: require-merged-pr.sh <owner/repo> <sha-đã-deploy> <sha-sắp-deploy>
set -euo pipefail
repo=$1
base=$2
head=$3

if [ -z "$base" ]; then
  echo "Không tìm thấy lần deploy thành công nào để so: không deploy." >&2
  exit 1
fi

# "ahead" hoặc "identical" nghĩa là head chứa base. Khác đi là lịch sử đã bị
# viết lại, hoặc đang chạy lại một commit cũ hơn bản đang chạy.
status=$(gh api "repos/$repo/compare/$base...$head" --jq .status)
if [ "$status" != "ahead" ] && [ "$status" != "identical" ]; then
  echo "Commit $head không nối tiếp bản đã deploy $base ($status): không deploy." >&2
  exit 1
fi

commits=$(gh api --paginate "repos/$repo/compare/$base...$head" --jq '.commits[].sha')

for sha in $commits; do
  pr=""
  # GitHub có thể chậm vài giây mới gắn commit vừa merge với PR của nó.
  for attempt in 1 2 3 4 5; do
    pr=$(gh api "repos/$repo/commits/$sha/pulls" \
      --jq "[.[] | select(.merged_at != null and .base.ref == \"main\" and .merge_commit_sha == \"$sha\")][0].number // empty")
    if [ -n "$pr" ]; then break; fi
    if [ "$attempt" -lt 5 ]; then sleep 5; fi
  done
  if [ -z "$pr" ]; then
    echo "Commit $sha không đến từ PR đã merge vào main: không deploy." >&2
    echo "Xem CONTRIBUTING.md, mục deploy bị chặn." >&2
    exit 1
  fi
  echo "Commit $sha đến từ PR #$pr."
done
