#!/bin/bash
# In bảng khoá ngoại (markdown) từ một database thật, để docs/database-erd-golang.md mục 3 không
# phải viết tay (elc-go#10). Chỉ đọc. Nên chạy trên database dựng từ migration (sạch, không có bảng
# riêng của máy dev):
#   make migrate-up-all DATABASE_URL=postgresql://elc:...@localhost:5432/zz_erd_test
#   PSQL="docker exec -i elc-postgres psql -U elc -d zz_erd_test" scripts/gen-erd-fk.sh
# PSQL là lệnh chạy psql tới database đó (mặc định: psql "$DATABASE_URL").
set -euo pipefail
PSQL_CMD=${PSQL:-psql "${DATABASE_URL:?cần PSQL hoặc DATABASE_URL}"}
echo '| Bảng nguồn | Khóa ngoại | Bảng đích | Khi xóa dòng đích |'
echo '| :--- | :--- | :--- | :--- |'
$PSQL_CMD -tA -F '|' <<'SQL' | awk -F'|' '{printf "| %s | %s | %s(%s) | %s |\n", $1, $2, $3, $4, $5}'
SELECT c.conrelid::regclass::text,
       (SELECT string_agg(a.attname, ', ' ORDER BY k.ord) FROM unnest(c.conkey) WITH ORDINALITY k(attnum, ord)
          JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum),
       c.confrelid::regclass::text,
       (SELECT string_agg(a.attname, ', ' ORDER BY k.ord) FROM unnest(c.confkey) WITH ORDINALITY k(attnum, ord)
          JOIN pg_attribute a ON a.attrelid = c.confrelid AND a.attnum = k.attnum),
       CASE c.confdeltype WHEN 'a' THEN 'NO ACTION' WHEN 'r' THEN 'RESTRICT' WHEN 'c' THEN 'CASCADE'
                          WHEN 'n' THEN 'SET NULL' WHEN 'd' THEN 'SET DEFAULT' END
FROM pg_constraint c
WHERE c.contype = 'f' AND c.connamespace = 'public'::regnamespace
  AND c.conrelid::regclass::text NOT LIKE 'schema\_migrations%'
ORDER BY 1, 2, 3;
SQL
