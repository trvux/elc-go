#!/bin/sh
# In ra tên các module có migrations/ theo scripts/migrate-order.txt, mỗi dòng một tên.
# Lỗi (exit 1) nếu một module có thư mục migrations mà không có trong danh sách, hoặc ngược lại.
# Dùng: scripts/migrate-modules.sh [thư-mục-gốc-repo]
set -eu
ROOT="${1:-$(cd "$(dirname "$0")/.." && pwd)}"
ORDER="$ROOT/scripts/migrate-order.txt"
if [ ! -r "$ORDER" ]; then
  echo "migrate-modules: thiếu $ORDER" >&2
  exit 1
fi
listed=$(grep -v '^[[:space:]]*#' "$ORDER" | grep -v '^[[:space:]]*$' | tr -d ' \r')
for d in "$ROOT"/internal/*/migrations; do basename "$(dirname "$d")"; done | sort >"${TMPDIR:-/tmp}/mm.$$.have"
printf '%s\n' "$listed" | sort >"${TMPDIR:-/tmp}/mm.$$.want"
bad=0
missing=$(comm -23 "${TMPDIR:-/tmp}/mm.$$.have" "${TMPDIR:-/tmp}/mm.$$.want")
extra=$(comm -13 "${TMPDIR:-/tmp}/mm.$$.have" "${TMPDIR:-/tmp}/mm.$$.want")
rm -f "${TMPDIR:-/tmp}/mm.$$.have" "${TMPDIR:-/tmp}/mm.$$.want"
[ -z "$missing" ] || { echo "migrate-modules: module có migrations nhưng thiếu trong migrate-order.txt: $(echo $missing)" >&2; bad=1; }
[ -z "$extra" ] || { echo "migrate-modules: migrate-order.txt ghi module không có migrations/: $(echo $extra)" >&2; bad=1; }
[ "$bad" -eq 0 ] || exit 1
printf '%s\n' "$listed"
