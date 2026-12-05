-- URL ledger: one row per public path the site has ever had, with its current state.
-- Rows are never deleted, so a path stays known after its content is gone.
-- Nothing reads this table yet: nginx is still built from the content tables and
-- `redirects` (elc-temp scripts/nginx-live/live.py). See trvux/elc-temp#40.
--
-- status: live      published content answers this path
--         redirect  an active row in `redirects` starts here
--         draft     content exists but is not published
--         gone      a person decided it stays 410
--         undecided nothing answers it and nobody has decided
CREATE TABLE IF NOT EXISTS urls (
    path          TEXT PRIMARY KEY,
    status        TEXT NOT NULL,
    target        TEXT,
    entity_table  TEXT,
    entity_id     UUID,
    note          TEXT NOT NULL DEFAULT '',
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    changed_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_urls_status CHECK (status IN ('live', 'redirect', 'draft', 'gone', 'undecided')),
    CONSTRAINT chk_urls_path CHECK (path LIKE '/%')
);
CREATE INDEX IF NOT EXISTS idx_urls_status ON urls (status);

-- Every content row that has a public path. plpgsql (not a view) so that later
-- migrations of these tables are not blocked by a dependency on their columns.
-- Prefixes must match migration 000002 and live.py.
CREATE OR REPLACE FUNCTION elc_content_urls()
RETURNS TABLE (path TEXT, entity_table TEXT, entity_id UUID, deleted BOOLEAN, published BOOLEAN) AS $$
BEGIN
    RETURN QUERY
    SELECT c.p, c.t, c.i, c.d, c.pub FROM (
        SELECT '/thong-tin/' || x.slug AS p, 'branches' AS t, x.id AS i, x.deleted_at IS NOT NULL AS d, x.is_published IS NOT FALSE AS pub, x.slug AS s FROM branches x
        UNION ALL SELECT '/san-pham/' || x.slug, 'brands', x.id, x.deleted_at IS NOT NULL, true, x.slug FROM brands x
        UNION ALL SELECT '/san-pham/' || x.slug, 'categories', x.id, x.deleted_at IS NOT NULL, true, x.slug FROM categories x
        UNION ALL SELECT '/san-pham/' || x.slug, 'group_categories', x.id, x.deleted_at IS NOT NULL, true, x.slug FROM group_categories x
        UNION ALL SELECT '/san-pham/' || x.slug, 'hp_pages', x.id, x.deleted_at IS NOT NULL, true, x.slug FROM hp_pages x
        UNION ALL SELECT '/san-pham/' || x.slug, 'products', x.id, x.deleted_at IS NOT NULL, COALESCE(x.status::text = 'published', false), x.slug FROM products x
        UNION ALL SELECT '/tin-tuc/' || x.slug, 'news', x.id, x.deleted_at IS NOT NULL, x.is_published IS NOT FALSE, x.slug FROM news x
        UNION ALL SELECT '/du-an/' || x.slug, 'projects', x.id, x.deleted_at IS NOT NULL, x.is_published IS NOT FALSE, x.slug FROM projects x
        UNION ALL SELECT '/du-an/' || x.slug, 'project_type', x.id, x.deleted_at IS NOT NULL, true, x.slug FROM project_type x
        UNION ALL SELECT '/dich-vu/' || x.slug, 'services', x.id, x.deleted_at IS NOT NULL, x.is_published IS NOT FALSE, x.slug FROM services x
        UNION ALL SELECT '/' || x.slug, 'pages', x.id, x.deleted_at IS NOT NULL, x.is_published IS NOT FALSE, x.slug FROM pages x
    ) c
    WHERE c.s IS NOT NULL AND c.s <> '';
END;
$$ LANGUAGE plpgsql STABLE;

-- The one place that decides a path's state. Safe to call any number of times.
CREATE OR REPLACE FUNCTION elc_url_refresh(p TEXT) RETURNS void AS $$
DECLARE
    c        RECORD;
    r_target TEXT;
    new_status TEXT;
BEGIN
    IF p IS NULL OR p NOT LIKE '/%' THEN
        RETURN;
    END IF;

    SELECT u.entity_table, u.entity_id, u.deleted, u.published INTO c
    FROM elc_content_urls() u
    WHERE u.path = p
    ORDER BY (NOT u.deleted AND u.published) DESC, u.deleted ASC, u.entity_table
    LIMIT 1;

    SELECT to_path INTO r_target FROM redirects WHERE from_path = p AND is_active;

    IF c.entity_id IS NOT NULL AND NOT c.deleted AND c.published THEN
        new_status := 'live';
        r_target := NULL;
    ELSIF r_target IS NOT NULL THEN
        new_status := 'redirect';
    ELSIF c.entity_id IS NOT NULL AND NOT c.deleted THEN
        new_status := 'draft';
    ELSE
        new_status := 'undecided';
    END IF;

    INSERT INTO urls AS u (path, status, target, entity_table, entity_id)
    VALUES (p, new_status, r_target, c.entity_table, c.entity_id)
    ON CONFLICT (path) DO UPDATE SET
        -- a 410 decision holds until something answers the path again
        status       = CASE WHEN u.status = 'gone' AND EXCLUDED.status = 'undecided' THEN 'gone' ELSE EXCLUDED.status END,
        target       = EXCLUDED.target,
        -- keep the last owner after the content row is hard deleted
        entity_table = COALESCE(EXCLUDED.entity_table, u.entity_table),
        entity_id    = COALESCE(EXCLUDED.entity_id, u.entity_id),
        changed_at   = now()
    WHERE (u.status, u.target, u.entity_table, u.entity_id) IS DISTINCT FROM
          (CASE WHEN u.status = 'gone' AND EXCLUDED.status = 'undecided' THEN 'gone' ELSE EXCLUDED.status END,
           EXCLUDED.target,
           COALESCE(EXCLUDED.entity_table, u.entity_table),
           COALESCE(EXCLUDED.entity_id, u.entity_id));
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION elc_url_content_changed() RETURNS trigger AS $$
BEGIN
    IF TG_OP <> 'INSERT' AND OLD.slug <> '' THEN
        PERFORM elc_url_refresh(TG_ARGV[0] || OLD.slug);
    END IF;
    IF TG_OP <> 'DELETE' AND NEW.slug <> '' THEN
        PERFORM elc_url_refresh(TG_ARGV[0] || NEW.slug);
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

CREATE OR REPLACE FUNCTION elc_url_redirect_changed() RETURNS trigger AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        PERFORM elc_url_refresh(OLD.from_path);
    END IF;
    IF TG_OP <> 'DELETE' THEN
        PERFORM elc_url_refresh(NEW.from_path);
    END IF;
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DO $$
DECLARE
    t RECORD;
    changed TEXT;
BEGIN
    FOR t IN SELECT * FROM (VALUES
        ('branches',         '/thong-tin/', 'is_published'),
        ('brands',           '/san-pham/',  NULL),
        ('categories',       '/san-pham/',  NULL),
        ('group_categories', '/san-pham/',  NULL),
        ('hp_pages',         '/san-pham/',  NULL),
        ('products',         '/san-pham/',  'status'),
        ('news',             '/tin-tuc/',   'is_published'),
        ('projects',         '/du-an/',     'is_published'),
        ('project_type',     '/du-an/',     NULL),
        ('services',         '/dich-vu/',   'is_published'),
        ('pages',            '/',           'is_published')
    ) AS v(tbl, prefix, visibility)
    LOOP
        changed := 'OLD.slug IS DISTINCT FROM NEW.slug OR OLD.deleted_at IS DISTINCT FROM NEW.deleted_at';
        IF t.visibility IS NOT NULL THEN
            changed := changed || format(' OR OLD.%1$I IS DISTINCT FROM NEW.%1$I', t.visibility);
        END IF;
        EXECUTE format('DROP TRIGGER IF EXISTS trg_url_ledger ON %I', t.tbl);
        EXECUTE format('DROP TRIGGER IF EXISTS trg_url_ledger_update ON %I', t.tbl);
        EXECUTE format('CREATE TRIGGER trg_url_ledger AFTER INSERT OR DELETE ON %I '
                       'FOR EACH ROW EXECUTE FUNCTION elc_url_content_changed(%L)', t.tbl, t.prefix);
        EXECUTE format('CREATE TRIGGER trg_url_ledger_update AFTER UPDATE ON %I '
                       'FOR EACH ROW WHEN (%s) EXECUTE FUNCTION elc_url_content_changed(%L)', t.tbl, changed, t.prefix);
    END LOOP;
END $$;

DROP TRIGGER IF EXISTS trg_url_ledger ON redirects;
CREATE TRIGGER trg_url_ledger AFTER INSERT OR UPDATE OR DELETE ON redirects
    FOR EACH ROW EXECUTE FUNCTION elc_url_redirect_changed();

-- Backfill: everything the content tables and `redirects` still remember.
SELECT elc_url_refresh(p) FROM (
    SELECT path AS p FROM elc_content_urls()
    UNION
    SELECT from_path FROM redirects
) known;

-- Paths the owner decided on 2026-12-05 to keep as 410.
INSERT INTO urls AS u (path, status, note) VALUES
    ('/dich-vu/lap-dat-may-loc-nuoc-gia-re', 'gone', 'quyết định 2026-12-05'),
    ('/san-pham/may-lanh-6hp',               'gone', 'quyết định 2026-12-05'),
    ('/san-pham/may-lanh-10hp',              'gone', 'quyết định 2026-12-05'),
    ('/san-pham/may-lanh/binh-thanh',        'gone', 'quyết định 2026-12-05')
ON CONFLICT (path) DO UPDATE SET status = 'gone', note = EXCLUDED.note, changed_at = now()
WHERE u.status = 'undecided';
