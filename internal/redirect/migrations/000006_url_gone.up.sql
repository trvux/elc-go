-- Routing step 1.1 (trvux/elc-go#49):
--   * a path that was answering and no longer does becomes `gone` (410), no staff decision needed.
--     `undecided` stays for paths staff have undone and paths that never answered;
--   * a hand write cannot mark a published page `gone` or `redirect`.
-- Rows are not rewritten: the rule applies to changes from now on.

-- Whether a refresh that finds nothing answering turns this row into `gone`.
CREATE OR REPLACE FUNCTION elc_url_turns_gone(old_status TEXT, keep_gone BOOLEAN, new_status TEXT)
RETURNS BOOLEAN AS $$
    SELECT new_status = 'undecided' AND (keep_gone OR old_status IN ('gone', 'live', 'draft', 'redirect'))
$$ LANGUAGE sql IMMUTABLE;

-- The one place that decides a path's state. Safe to call any number of times.
CREATE OR REPLACE FUNCTION elc_url_refresh(p TEXT) RETURNS void AS $$
DECLARE
    c        RECORD;
    r_target TEXT;
    new_status TEXT;
    auto_note CONSTANT TEXT := 'tự động: nội dung biến mất';
BEGIN
    IF p IS NULL OR p NOT LIKE '/%' THEN
        RETURN;
    END IF;

    -- One refresh per path at a time, held to commit: the reads below then see
    -- whatever the other transaction wrote instead of overwriting it.
    PERFORM pg_advisory_xact_lock(hashtext('elc_url'), hashtext(p));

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

CREATE OR REPLACE FUNCTION elc_urls_guard() RETURNS trigger AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM elc_content_urls() c WHERE c.path = NEW.path AND NOT c.deleted AND c.published) THEN
        RAISE EXCEPTION 'Đường dẫn % đang có nội dung được đăng, không thể đặt thành %', NEW.path, NEW.status
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_urls_guard ON urls;
CREATE TRIGGER trg_urls_guard BEFORE INSERT OR UPDATE ON urls
    FOR EACH ROW WHEN (NEW.status IN ('gone', 'redirect')) EXECUTE FUNCTION elc_urls_guard();
