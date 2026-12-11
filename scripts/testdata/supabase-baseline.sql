-- Chỉ cho scripts/test-integration.sh trên database trống.
-- Bảng slug_registry có từ thời Supabase, không migration nào tạo, nhưng
-- migration của hp-page và service cần nó. Bản này suy ra
-- từ cách repo dùng, KHÔNG phải bản chép định nghĩa trên production.
CREATE TABLE IF NOT EXISTS slug_registry (
    slug        TEXT PRIMARY KEY,
    entity_type TEXT NOT NULL,
    entity_id   UUID NOT NULL,
    created_at  TIMESTAMPTZ DEFAULT now(),
    updated_at  TIMESTAMPTZ DEFAULT now(),
    deleted_at  TIMESTAMPTZ
);
