-- Chỉ cho scripts/test-integration.sh: vài dòng "đang sống" mà test cần có sẵn.
INSERT INTO group_categories (name, slug) VALUES ('Seed nhóm', 'seed-nhom');
INSERT INTO categories (name, slug, group_id)
  SELECT 'Seed danh mục', 'seed-danh-muc', id FROM group_categories WHERE slug = 'seed-nhom';
INSERT INTO categories (name, slug) VALUES ('Seed danh mục 2', 'seed-danh-muc-2');
INSERT INTO brands (name, slug) VALUES ('Seed hãng', 'seed-hang');
INSERT INTO products (name, slug, status, category_id, brand_id)
  SELECT 'Seed sản phẩm', 'seed-san-pham', 'published', c.id, b.id
  FROM categories c, brands b WHERE c.slug = 'seed-danh-muc' AND b.slug = 'seed-hang';
INSERT INTO hp_pages (name, slug) VALUES ('Seed công suất', 'seed-cong-suat');
INSERT INTO project_type (name, slug) VALUES ('Seed loại dự án', 'seed-loai-du-an');
INSERT INTO projects (title, slug, is_published) VALUES ('Seed dự án', 'seed-du-an', true);
-- một đường dẫn không "live" cho test tra cứu
INSERT INTO urls (path, status, note) VALUES ('/san-pham/seed-gone', 'gone', 'seed');
INSERT INTO inquiries (name, phone, created_at) VALUES
  ('Seed 1', '0900000001', now() - interval '3 days'),
  ('Seed 2', '0900000002', now() - interval '2 days'),
  ('Seed 3', '0900000003', now() - interval '1 day');
