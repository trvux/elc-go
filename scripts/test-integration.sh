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
case "$DATABASE_URL" in
  *@localhost:*/*_test | *@127.0.0.1:*/*_test) ;;
  *) echo "DATABASE_URL phải là localhost và tên database kết thúc _test" >&2; exit 1 ;;
esac

# Migration chia theo module và có khóa ngoại chéo module, nên không có thứ tự
# chữ cái nào chạy được trên DB trống (production có sẵn bảng từ Supabase).
# Chạy nhiều vòng: module lỗi được trả về version trước đó (mỗi file là một
# transaction nên không để lại gì) rồi thử lại ở vòng sau.
up() {
  local mod=$1 url="${DATABASE_URL}?sslmode=disable&x-migrations-table=schema_migrations_${1//-/_}"
  local out version
  out=$(migrate -path "internal/$mod/migrations" -database "$url" up 2>&1) && return 0
  last_error="[$mod] $out"
  version=$(migrate -path "internal/$mod/migrations" -database "$url" version 2>&1 | awk '{print $1}')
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
  for mod in "${pending[@]}"; do up "$mod" || failed+=("$mod"); done
  [ ${#failed[@]} -eq 0 ] && break
  if [ "$pass" -eq 20 ]; then
    echo "migration không xong: ${failed[*]}" >&2
    echo "$last_error" >&2
    exit 1
  fi
  pending=("${failed[@]}")
done
echo "migration xong sau $pass vòng"

psql "$DATABASE_URL" -q -v ON_ERROR_STOP=1 -f scripts/testdata/seed.sql

# Database dùng một lần nên bật luôn các test xóa dữ liệu.
export ZALO_TEST_DESTRUCTIVE=1 ALIAS_TEST_DESTRUCTIVE=1
# -p 1: các package dùng chung một database.
go test -tags=integration -count=1 -p 1 "$@" ./...
