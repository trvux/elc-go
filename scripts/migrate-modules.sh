#!/bin/sh
# In ra các bước migration theo scripts/migrate-order.txt, mỗi dòng `module` hoặc `module@N`.
# Lỗi (exit 1) nếu: một module có migrations/ mà không có trong danh sách (hoặc ngược lại), hoặc
# một module không có dòng `module` (chạy hết) ở cuối.
# Dùng: scripts/migrate-modules.sh [thư-mục-gốc-repo]
set -eu
ROOT="${1:-$(cd "$(dirname "$0")/.." && pwd)}"
ORDER="$ROOT/scripts/migrate-order.txt"
if [ ! -r "$ORDER" ]; then
  echo "migrate-modules: thiếu $ORDER" >&2
  exit 1
fi
T="${TMPDIR:-/tmp}/mm.$$"
trap 'rm -f "$T".*' EXIT
{ grep -v '^[[:space:]]*#' "$ORDER" | grep -v '^[[:space:]]*$' || true; } | tr -d ' \r' >"$T.steps"
sed 's/@.*//' "$T.steps" | sort -u >"$T.want"
for d in "$ROOT"/internal/*/migrations; do basename "$(dirname "$d")"; done | sort >"$T.have"
missing=$(comm -23 "$T.have" "$T.want")
extra=$(comm -13 "$T.have" "$T.want")
bad=0
[ -z "$missing" ] || { echo "migrate-modules: module có migrations nhưng thiếu trong migrate-order.txt: $(echo $missing)" >&2; bad=1; }
[ -z "$extra" ] || { echo "migrate-modules: migrate-order.txt ghi module không có migrations/: $(echo $extra)" >&2; bad=1; }
# the last step of every module must be the plain one, or the module would stop half way
for m in $(cat "$T.want"); do
  last=$(grep -E "^$m(@[0-9]+)?\$" "$T.steps" | tail -1)
  [ "$last" = "$m" ] || { echo "migrate-modules: dòng cuối của $m phải là '$m' (chạy hết), đang là '$last'" >&2; bad=1; }
done
[ "$bad" -eq 0 ] || exit 1
cat "$T.steps"
