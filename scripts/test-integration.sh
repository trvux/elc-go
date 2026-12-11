#!/usr/bin/env bash
# Chạy toàn bộ test tag `integration` trên một Postgres TRỐNG, dùng một lần
# (CI, hoặc `docker run` tạm). Test ghi và xoá dữ liệu: không trỏ vào DB dev
# hay production.
#
#   DATABASE_URL=postgres://postgres:it@127.0.0.1:55443/elc_test scripts/test-integration.sh
#
# Cần `migrate` và `psql` trong PATH.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${DATABASE_URL:?cần DATABASE_URL của một database trống}"
# Neo hai đầu, một "@", không "?": tham số trên URL có thể đổi host hay database.
safe_url='^postgres(ql)?://[^@/?]+@(localhost|127\.0\.0\.1):[0-9]+/[A-Za-z0-9_]+_test$'
if ! [[ $DATABASE_URL =~ $safe_url ]]; then
  echo "DATABASE_URL phải là localhost, tên database kết thúc _test, không tham số" >&2
  exit 1
fi

# Migration chia theo module và có khóa ngoại chéo module, nên không có thứ tự
# chữ cái nào chạy được trên DB trống (production có sẵn bảng từ Supabase).
# Chạy nhiều vòng: module lỗi được trả về version trước đó (mỗi file là một
# transaction nên không để lại gì) rồi thử lại ở vòng sau.
up() {
  local mod=$1 url="${DATABASE_URL}?sslmode=disable&x-migrations-table=schema_migrations_${1//-/_}"
  local out version
  out=$(migrate -path "internal/$mod/migrations" -database "$url" "${@:2}" 2>&1) && return 0
  last_error="[$mod] $out"
  version=$(migrate -path "internal/$mod/migrations" -database "$url" version 2>&1 | awk '{print $1}')
  # Không phải số (kể cả "error: ...") thì dừng hẳn: lỗi số học trong bash sẽ
  # bỏ cả vòng lặp bên ngoài mà set -e không chặn.
  if ! [[ $version =~ ^[0-9]+$ ]]; then
    echo "$last_error" >&2
    exit 1
  fi
  version=$((10#$version - 1))
  [ "$version" -gt 0 ] || version=-1
  migrate -path "internal/$mod/migrations" -database "$url" force -- "$version" >/dev/null 2>&1
  return 1
}

psql "$DATABASE_URL" -q -v ON_ERROR_STOP=1 -f scripts/testdata/supabase-baseline.sql

pending=()
for dir in internal/*/migrations; do pending+=("$(basename "$(dirname "$dir")")"); done
last_error=""
for pass in $(seq 1 20); do
  failed=()
  for mod in "${pending[@]}"; do
    # redirect/000011 xoá slug_registry, mà hp-page/000001 và service/000009 còn
    # đọc bảng này: giữ redirect ở 10 cho tới khi mọi module xong.
    if [ "$mod" = redirect ]; then step=(goto 10); else step=(up); fi
    up "$mod" "${step[@]}" || failed+=("$mod")
  done
  [ ${#failed[@]} -eq 0 ] && break
  if [ "$pass" -eq 20 ]; then
    echo "migration không xong: ${failed[*]}" >&2
    echo "$last_error" >&2
    exit 1
  fi
  pending=("${failed[@]}")
done
up redirect up || { echo "$last_error" >&2; exit 1; }
echo "migration xong sau $pass vòng"

psql "$DATABASE_URL" -q -v ON_ERROR_STOP=1 -f scripts/testdata/legacy-triggers.sql
psql "$DATABASE_URL" -q -v ON_ERROR_STOP=1 -f scripts/testdata/seed.sql

# Database dùng một lần nên bật luôn các test xóa dữ liệu.
export ZALO_TEST_DESTRUCTIVE=1 ALIAS_TEST_DESTRUCTIVE=1
# -p 1: các package dùng chung một database.
log=$(mktemp)
trap 'rm -f "$log"' EXIT
go test -tags=integration -count=1 -p 1 -v "$@" ./... 2>&1 | tee "$log" |
  awk '!/^(=== |[ ]*--- PASS|PASS$)/'

# Skip là xanh giả (thiếu seed thì test tự bỏ qua). Chỉ cho phép test gửi mail thật.
skipped=$(grep -E -- '--- SKIP' "$log" | grep -v 'TestSMTPEmailSender_SendText_RealServer' || true)
if [ -n "$skipped" ]; then
  printf 'test bị skip ngoài dự kiến:\n%s\n' "$skipped" >&2
  exit 1
fi
