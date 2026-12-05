-- State changes of the URL ledger (internal/redirect/migrations/000003).
-- Run on a COPY of the database, never production; everything is rolled back:
--   psql -v ON_ERROR_STOP=1 -d <copy> -f scripts/test-url-ledger.sql
BEGIN;
CREATE FUNCTION pg_temp.expect(p TEXT, want TEXT, step TEXT) RETURNS void AS $$
DECLARE got TEXT;
BEGIN
    SELECT status INTO got FROM urls WHERE path = p;
    IF got IS DISTINCT FROM want THEN
        RAISE EXCEPTION '%: % is %, want %', step, p, COALESCE(got, '(no row)'), want;
    END IF;
    RAISE NOTICE 'ok  %', step;
END $$ LANGUAGE plpgsql;

-- news: publish flag, slug change, soft delete, hard delete
INSERT INTO news (title, slug, content, is_published) VALUES ('t', 'zz-ledger-a', '{}'::jsonb, false);
SELECT pg_temp.expect('/tin-tuc/zz-ledger-a', 'draft', 'insert unpublished');
UPDATE news SET is_published = true WHERE slug = 'zz-ledger-a';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-a', 'live', 'publish');
UPDATE news SET slug = 'zz-ledger-b' WHERE slug = 'zz-ledger-a';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'live', 'new slug');
SELECT pg_temp.expect('/tin-tuc/zz-ledger-a', 'redirect', 'old slug');
UPDATE news SET is_published = false WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'draft', 'unpublish');
UPDATE news SET deleted_at = now() WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'undecided', 'soft delete');

-- a decision holds through refreshes, and ends when the page comes back
UPDATE urls SET status = 'gone' WHERE path = '/tin-tuc/zz-ledger-b';
SELECT elc_url_refresh('/tin-tuc/zz-ledger-b');
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'gone', 'decision survives refresh');
UPDATE news SET deleted_at = NULL, is_published = true WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'live', 'restore');
DELETE FROM news WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'undecided', 'hard delete keeps the row');

-- a decision also survives a spell as a draft
UPDATE urls SET status = 'gone' WHERE path = '/tin-tuc/zz-ledger-b';
INSERT INTO news (title, slug, content, is_published) VALUES ('t', 'zz-ledger-b', '{}'::jsonb, false);
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'draft', 'draft over a decision');
DELETE FROM news WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'gone', 'decision survives a draft');

-- redirects: add, switch off, switch on, remove
UPDATE urls SET status = 'undecided', keep_gone = false WHERE path = '/tin-tuc/zz-ledger-b';
INSERT INTO redirects (from_path, to_path) VALUES ('/tin-tuc/zz-ledger-b', '/tin-tuc');
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'redirect', 'redirect added');
UPDATE redirects SET is_active = false WHERE from_path = '/tin-tuc/zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'undecided', 'redirect off');
UPDATE redirects SET is_active = true WHERE from_path = '/tin-tuc/zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'redirect', 'redirect on');
DELETE FROM redirects WHERE from_path = '/tin-tuc/zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'undecided', 'redirect removed');

-- every other content table, on a real live row: hide with a soft delete, bring back
DO $$
DECLARE
    r RECORD;
BEGIN
    FOR r IN SELECT DISTINCT ON (c.entity_table) c.* FROM elc_content_urls() c
             WHERE NOT c.deleted AND c.published
               AND (SELECT count(*) FROM elc_content_urls() d WHERE d.path = c.path) = 1
               AND NOT EXISTS (SELECT 1 FROM redirects x WHERE x.from_path = c.path)
             ORDER BY c.entity_table, c.path
    LOOP
        EXECUTE format('UPDATE %I SET deleted_at = now() WHERE id = %L', r.entity_table, r.entity_id);
        PERFORM pg_temp.expect(r.path, 'undecided', r.entity_table || ' soft delete');
        EXECUTE format('UPDATE %I SET deleted_at = NULL WHERE id = %L', r.entity_table, r.entity_id);
        PERFORM pg_temp.expect(r.path, 'live', r.entity_table || ' restore');
    END LOOP;
END $$;

-- products use `status`, not `is_published`
DO $$
DECLARE r RECORD;
BEGIN
    SELECT c.* INTO r FROM elc_content_urls() c
    WHERE c.entity_table = 'products' AND NOT c.deleted AND c.published
      AND NOT EXISTS (SELECT 1 FROM redirects x WHERE x.from_path = c.path) LIMIT 1;
    UPDATE products SET status = 'archived' WHERE id = r.entity_id;
    PERFORM pg_temp.expect(r.path, 'draft', 'product archived');
    UPDATE products SET status = 'published' WHERE id = r.entity_id;
    PERFORM pg_temp.expect(r.path, 'live', 'product published');
END $$;
ROLLBACK;
