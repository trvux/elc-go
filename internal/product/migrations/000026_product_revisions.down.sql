ALTER TABLE product_rejections DROP CONSTRAINT IF EXISTS product_rejections_revision_fk;
-- History rows of revision rejections lose their revision link.
UPDATE product_rejections SET revision_id = NULL WHERE revision_id IS NOT NULL;
DROP TABLE IF EXISTS product_revisions;
DROP TYPE IF EXISTS product_revision_status;
