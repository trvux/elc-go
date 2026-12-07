-- Routing 1.8 (trvux/elc-temp#71): the database refuses a second content row on a path.
-- `urls` has one row per path, so the rule lives in the one function that writes it,
-- which every content trigger already calls. slug_registry stayed until 1.9 (it still blocked
-- the same slug under different prefixes); this adds the rule that outlives it.

-- "loại "tên"" of one content row, for the error message. Dynamic SQL because the name
-- column differs per table (name or title); the table comes from elc_content_urls() only.
CREATE OR REPLACE FUNCTION elc_content_label(tbl TEXT, id UUID) RETURNS TEXT AS $$
DECLARE
    kind TEXT;
    nm   TEXT;
BEGIN
    kind := CASE tbl
        WHEN 'branches' THEN 'chi nhánh'
        WHEN 'brands' THEN 'thương hiệu'
        WHEN 'categories' THEN 'danh mục sản phẩm'
        WHEN 'group_categories' THEN 'nhóm danh mục'
        WHEN 'hp_pages' THEN 'trang công suất máy lạnh'
        WHEN 'products' THEN 'sản phẩm'
        WHEN 'news' THEN 'tin tức'
        WHEN 'projects' THEN 'dự án'
        WHEN 'project_type' THEN 'loại dự án'
        WHEN 'services' THEN 'dịch vụ'
        WHEN 'pages' THEN 'trang'
        ELSE tbl END;
    EXECUTE format('SELECT COALESCE(to_jsonb(x)->>''name'', to_jsonb(x)->>''title'', x.slug) FROM %I x WHERE x.id = $1', tbl)
        INTO nm USING id;
    RETURN kind || ' "' || COALESCE(nm, 'chưa xác định') || '"';
END;
$$ LANGUAGE plpgsql STABLE;

-- Paths with more than one content row not deleted (drafts count).
CREATE OR REPLACE FUNCTION elc_urls_duplicate_paths() RETURNS TABLE (path TEXT, owners TEXT) AS $$
    SELECT u.path, string_agg(elc_content_label(u.entity_table, u.entity_id), ', ' ORDER BY u.entity_table)
    FROM elc_content_urls() u
    WHERE NOT u.deleted
    GROUP BY u.path
    HAVING count(*) > 1
$$ LANGUAGE sql STABLE;

-- Stop here, with the paths, if the data already breaks the rule: staff must fix those first.
DO $$
DECLARE
    d TEXT;
BEGIN
    SELECT string_agg(path || ' (' || owners || ')', '; ') INTO d FROM elc_urls_duplicate_paths();
    IF d IS NOT NULL THEN
        RAISE EXCEPTION 'Không thể chặn trùng đường dẫn: còn đường dẫn có nhiều nội dung: %', d;
    END IF;
END $$;

-- The one place that decides a path's state. Safe to call any number of times.
CREATE OR REPLACE FUNCTION elc_url_refresh(p TEXT) RETURNS void AS $$
DECLARE
    c        RECORD;
    r_target TEXT;
    new_status TEXT;
    dup_count  INTEGER;
    dup_owners TEXT;
    auto_note CONSTANT TEXT := 'tự động: nội dung biến mất';
BEGIN
    IF p IS NULL OR p NOT LIKE '/%' THEN
        RETURN;
    END IF;

    -- One refresh per path at a time, held to commit: the reads below then see
    -- whatever the other transaction wrote instead of overwriting it.
    PERFORM pg_advisory_xact_lock(hashtext('elc_url'), hashtext(p));

    -- One path, one content row (routing 1.8, trvux/elc-temp#71). Drafts hold a path too;
    -- deleted rows, redirects, gone and undecided do not. Raised inside the writer's own
    -- transaction, so the content change that caused it is rolled back.
    SELECT count(*), string_agg(elc_content_label(u.entity_table, u.entity_id), ', ' ORDER BY u.entity_table)
      INTO dup_count, dup_owners
    FROM elc_content_urls() u
    WHERE u.path = p AND NOT u.deleted;
    IF dup_count > 1 THEN
        RAISE EXCEPTION 'Đường dẫn "%" đang thuộc về nhiều nội dung cùng lúc: %. Vui lòng chọn đường dẫn khác.', p, dup_owners
            USING ERRCODE = 'unique_violation';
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
        -- a 410 is remembered through drafts and ends once the path answers again
        keep_gone    = (u.keep_gone OR u.status = 'gone' OR elc_url_turns_gone(u.status, u.keep_gone, EXCLUDED.status))
                       AND EXCLUDED.status NOT IN ('live', 'redirect'),
        status       = CASE WHEN elc_url_turns_gone(u.status, u.keep_gone, EXCLUDED.status)
                            THEN 'gone' ELSE EXCLUDED.status END,
        note         = CASE
                           WHEN u.note = '' AND u.status IN ('live', 'draft', 'redirect')
                                AND elc_url_turns_gone(u.status, u.keep_gone, EXCLUDED.status) THEN auto_note
                           WHEN u.note = auto_note AND EXCLUDED.status IN ('live', 'redirect') THEN ''
                           ELSE u.note END,
        target       = EXCLUDED.target,
        -- keep the last owner after the content row is hard deleted
        entity_table = COALESCE(EXCLUDED.entity_table, u.entity_table),
        entity_id    = COALESCE(EXCLUDED.entity_id, u.entity_id),
        changed_at   = now()
    WHERE (u.keep_gone, u.status, u.target, u.entity_table, u.entity_id) IS DISTINCT FROM
          ((u.keep_gone OR u.status = 'gone' OR elc_url_turns_gone(u.status, u.keep_gone, EXCLUDED.status))
               AND EXCLUDED.status NOT IN ('live', 'redirect'),
           CASE WHEN elc_url_turns_gone(u.status, u.keep_gone, EXCLUDED.status)
                THEN 'gone' ELSE EXCLUDED.status END,
           EXCLUDED.target,
           COALESCE(EXCLUDED.entity_table, u.entity_table),
           COALESCE(EXCLUDED.entity_id, u.entity_id));
END;
$$ LANGUAGE plpgsql;
