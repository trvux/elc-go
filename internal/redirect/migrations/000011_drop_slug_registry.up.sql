-- Routing 1.9 (trvux/elc-go#45): slug_registry is gone. `urls` is the only routing table
-- (ADR 0002); 1.8 added the database rule that blocks two contents on one path.
-- Backup and restore test come first (see the PR); this file only removes objects.
DROP TRIGGER IF EXISTS trg_brand_slug_registry ON brands;
DROP TRIGGER IF EXISTS trg_category_slug_registry ON categories;
DROP TRIGGER IF EXISTS trg_group_slug_registry ON group_categories;
DROP TRIGGER IF EXISTS trg_hp_page_slug_registry ON hp_pages;
DROP TRIGGER IF EXISTS trg_product_slug_registry ON products;
DROP TRIGGER IF EXISTS trg_sync_project_slug ON projects;
DROP TRIGGER IF EXISTS trigger_sync_project_type_slug ON project_type;
DROP TRIGGER IF EXISTS trigger_sync_service_slug ON services;
DROP FUNCTION IF EXISTS sync_brand_slug_registry();
DROP FUNCTION IF EXISTS sync_category_slug_registry();
DROP FUNCTION IF EXISTS sync_group_slug_registry();
DROP FUNCTION IF EXISTS sync_hp_page_slug_registry();
DROP FUNCTION IF EXISTS sync_product_slug_registry();
DROP FUNCTION IF EXISTS sync_project_slug_registry();
DROP FUNCTION IF EXISTS sync_project_type_slug();
DROP FUNCTION IF EXISTS sync_slug_registry();
DROP FUNCTION IF EXISTS check_slug_conflict(text, uuid, text);
DROP TABLE IF EXISTS slug_registry;
