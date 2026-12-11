#!/usr/bin/env bash
# Chạy toàn bộ test tag `integration` trên một Postgres TRỐNG, dùng một lần
# (CI, hoặc `docker run` tạm). Test ghi và xoá dữ liệu: không trỏ vào DB dev
# hay production.
#
#   DATABASE_URL=postgres://postgres:it@127.0.0.1:55443/elc_test scripts/test-integration.sh
#
# Cần `migrate`, `psql` và `make` trong PATH.
set -euo pipefail
cd "$(dirname "$0")/.."

: "${DATABASE_URL:?cần DATABASE_URL của một database trống}"
# Neo hai đầu, một "@", không "?": tham số trên URL có thể đổi host hay database.
safe_url='^postgres(ql)?://[^@/?]+@(localhost|127\.0\.0\.1):[0-9]+/[A-Za-z0-9_]+_test$'
if ! [[ $DATABASE_URL =~ $safe_url ]]; then
  echo "DATABASE_URL phải là localhost, tên database kết thúc _test, không tham số" >&2
  exit 1
fi

# Dựng schema bằng đúng lệnh mà người dùng chạy trên database trống (elc-go#19): thứ tự ở
# scripts/migrate-order.txt. Không còn vòng thử-lại hay bản baseline/trigger chép tay: nếu
# migration không tự dựng được schema thì bước này phải đỏ.
make migrate-up-all DATABASE_URL="${DATABASE_URL}" >/dev/null || {
  echo "migration không dựng được database trống: chạy lại 'make migrate-up-all DATABASE_URL=...' để xem lỗi" >&2
  exit 1
}

# Những thứ production có và code dựa vào: thiếu cái nào là migration chưa đủ.
missing=$(psql "$DATABASE_URL" -tA -v ON_ERROR_STOP=1 -c "
WITH want(kind, name) AS (
  SELECT 'trigger', t || '.' || n FROM (VALUES
    ('branches','update_branches_modtime'), ('categories','update_category_updated_at'),
    ('group_categories','update_groups_updated_at'), ('news','update_news_updated_at'),
    ('news','update_news_modtime'), ('pages','update_pages_modtime'), ('products','update_products_modtime'),
    ('project_type','update_service_type_updated_at'), ('projects','update_projects_modtime'),
    ('branches','trg_slug_redirect'), ('brands','trg_slug_redirect'), ('categories','trg_slug_redirect'),
    ('group_categories','trg_slug_redirect'), ('hp_pages','trg_slug_redirect'), ('news','trg_slug_redirect'),
    ('pages','trg_slug_redirect'), ('products','trg_slug_redirect'), ('project_type','trg_slug_redirect'),
    ('projects','trg_slug_redirect'), ('services','trg_slug_redirect')
  ) AS v(t, n)
  UNION ALL SELECT 'table', 'urls'
  UNION ALL SELECT 'function', 'update_updated_at_column'
)
SELECT w.kind || ' ' || w.name FROM want w WHERE NOT CASE w.kind
  WHEN 'trigger' THEN EXISTS (SELECT 1 FROM pg_trigger g WHERE NOT g.tgisinternal
      AND g.tgrelid = to_regclass('public.' || split_part(w.name, '.', 1)) AND g.tgname = split_part(w.name, '.', 2))
  WHEN 'table' THEN to_regclass('public.' || w.name) IS NOT NULL
  ELSE to_regprocedure('public.' || w.name || '()') IS NOT NULL END;")
if [ -n "$missing" ]; then
  printf 'database dựng từ migration thiếu:\n%s\n' "$missing" >&2
  exit 1
fi
echo "database trống dựng xong từ migration, đủ trigger và hàm"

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
