-- State changes of the URL ledger (internal/redirect/migrations/000003, 000006).
-- Run on a COPY of the database, never production; everything is rolled back:
--   psql -v ON_ERROR_STOP=1 -d <copy> -f scripts/test-url-ledger.sql
BEGIN;
-- keep is urls.keep_gone; by default only a gone row carries it
CREATE FUNCTION pg_temp.expect(p TEXT, want TEXT, step TEXT, keep BOOLEAN DEFAULT NULL) RETURNS void AS $$
DECLARE got RECORD;
BEGIN
    SELECT status, keep_gone INTO got FROM urls WHERE path = p;
    IF got.status IS DISTINCT FROM want OR got.keep_gone IS DISTINCT FROM COALESCE(keep, want = 'gone') THEN
        RAISE EXCEPTION '%: % is % (keep_gone %), want %', step, p, COALESCE(got.status, '(no row)'), got.keep_gone, want;
    END IF;
    RAISE NOTICE 'ok  %', step;
END $$ LANGUAGE plpgsql;

CREATE FUNCTION pg_temp.news(s TEXT, pub BOOLEAN) RETURNS void AS $$
    INSERT INTO news (title, slug, content, is_published) VALUES ('t', s, '{}'::jsonb, pub);
$$ LANGUAGE sql;

-- news: publish flag, slug change, soft delete, hard delete
SELECT pg_temp.news('zz-ledger-a', false);
SELECT pg_temp.expect('/tin-tuc/zz-ledger-a', 'draft', 'insert unpublished');
UPDATE news SET is_published = true WHERE slug = 'zz-ledger-a';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-a', 'live', 'publish');
UPDATE news SET slug = 'zz-ledger-b' WHERE slug = 'zz-ledger-a';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'live', 'new slug');
SELECT pg_temp.expect('/tin-tuc/zz-ledger-a', 'redirect', 'old slug only redirects');
UPDATE news SET is_published = false WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'draft', 'unpublish is not gone');
UPDATE news SET deleted_at = now() WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'gone', 'soft delete');
SELECT elc_url_refresh('/tin-tuc/zz-ledger-b');
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'gone', 'gone survives refresh');
UPDATE news SET deleted_at = NULL, is_published = true WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'live', 'restore');
DELETE FROM news WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'gone', 'hard delete');

-- a gone path stays 410 through a draft, and ends when published
SELECT pg_temp.news('zz-ledger-b', false);
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'draft', 'draft over gone', true);
DELETE FROM news WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'gone', 'gone survives a draft');
SELECT pg_temp.news('zz-ledger-b', false);
UPDATE news SET is_published = true WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'live', 'published again');
UPDATE news SET deleted_at = now() WHERE slug = 'zz-ledger-b';
UPDATE news SET deleted_at = NULL, is_published = false WHERE slug = 'zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'draft', 'restored as draft', true);
DELETE FROM news WHERE slug = 'zz-ledger-b';

-- staff undo a decision (what Go's Decide writes); a refresh leaves it alone
UPDATE urls SET status = 'undecided', keep_gone = false WHERE path = '/tin-tuc/zz-ledger-b';
SELECT elc_url_refresh('/tin-tuc/zz-ledger-b');
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'undecided', 'undone stays undecided');

-- redirects: add, switch off, switch on, remove
INSERT INTO redirects (from_path, to_path) VALUES ('/tin-tuc/zz-ledger-b', '/tin-tuc');
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'redirect', 'redirect added');
UPDATE redirects SET is_active = false WHERE from_path = '/tin-tuc/zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'gone', 'redirect off');
UPDATE redirects SET is_active = true WHERE from_path = '/tin-tuc/zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'redirect', 'redirect on');
DELETE FROM redirects WHERE from_path = '/tin-tuc/zz-ledger-b';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-b', 'gone', 'redirect removed');
DO $$ BEGIN
    IF (SELECT note FROM urls WHERE path = '/tin-tuc/zz-ledger-b') <> 'tự động: nội dung biến mất' THEN
        RAISE EXCEPTION 'automatic gone has no note';
    END IF;
END $$;

-- drafts: delete, rename
SELECT pg_temp.news('zz-ledger-d', false);
DELETE FROM news WHERE slug = 'zz-ledger-d';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-d', 'gone', 'delete a draft');
SELECT pg_temp.news('zz-ledger-e', false);
UPDATE news SET slug = 'zz-ledger-f' WHERE slug = 'zz-ledger-e';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-e', 'redirect', 'rename a draft, old');
SELECT pg_temp.expect('/tin-tuc/zz-ledger-f', 'draft', 'rename a draft, new');

-- slug changes: with a soft delete, to nothing, and back
SELECT pg_temp.news('zz-ledger-g', true);
UPDATE news SET slug = 'zz-ledger-h', deleted_at = now() WHERE slug = 'zz-ledger-g';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-g', 'gone', 'rename and delete, old');
SELECT pg_temp.expect('/tin-tuc/zz-ledger-h', 'undecided', 'rename and delete, new never answered');
SELECT pg_temp.news('zz-ledger-i', true);
UPDATE news SET slug = '' WHERE slug = 'zz-ledger-i';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-i', 'gone', 'slug emptied');
SELECT pg_temp.news('zz-ledger-j', true);
UPDATE news SET slug = 'zz-ledger-k' WHERE slug = 'zz-ledger-j';
UPDATE news SET slug = 'zz-ledger-j' WHERE slug = 'zz-ledger-k';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-j', 'live', 'renamed back');
SELECT pg_temp.expect('/tin-tuc/zz-ledger-k', 'redirect', 'renamed back, other name');

-- replaced by delete and insert; content that arrives already deleted
DELETE FROM news WHERE slug = 'zz-ledger-j';
SELECT pg_temp.news('zz-ledger-j', true);
SELECT pg_temp.expect('/tin-tuc/zz-ledger-j', 'live', 'delete then create again');
INSERT INTO news (title, slug, content, is_published, deleted_at) VALUES ('t', 'zz-ledger-m', '{}'::jsonb, true, now());
SELECT pg_temp.expect('/tin-tuc/zz-ledger-m', 'undecided', 'never answered is not gone');

-- hand writes cannot take down a published page
CREATE FUNCTION pg_temp.refused(sql TEXT, step TEXT) RETURNS void AS $$
BEGIN
    EXECUTE sql;
    RAISE EXCEPTION '%: was accepted', step;
EXCEPTION WHEN check_violation THEN
    RAISE NOTICE 'ok  %', step;
END $$ LANGUAGE plpgsql;
SELECT pg_temp.refused($q$UPDATE urls SET status = 'gone' WHERE path = '/tin-tuc/zz-ledger-j'$q$, 'update to gone refused');
SELECT pg_temp.refused($q$UPDATE urls SET status = 'redirect', target = '/tin-tuc' WHERE path = '/tin-tuc/zz-ledger-j'$q$, 'update to redirect refused');
DELETE FROM urls WHERE path = '/tin-tuc/zz-ledger-j';
SELECT pg_temp.refused($q$INSERT INTO urls (path, status) VALUES ('/tin-tuc/zz-ledger-j', 'gone')$q$, 'insert gone refused');
SELECT pg_temp.refused($q$INSERT INTO urls (path, status, target) VALUES ('/tin-tuc/zz-ledger-j', 'redirect', '/tin-tuc')$q$, 'insert redirect refused');
UPDATE urls SET status = 'gone', keep_gone = true WHERE path = '/tin-tuc/zz-ledger-d';
SELECT pg_temp.expect('/tin-tuc/zz-ledger-d', 'gone', 'a decision on a dead path is accepted');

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
        PERFORM pg_temp.expect(r.path, 'gone', r.entity_table || ' soft delete');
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
