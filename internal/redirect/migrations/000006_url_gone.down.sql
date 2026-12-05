-- Back to the rules of 000004. Rows keep the state they have.
DROP TRIGGER IF EXISTS trg_urls_guard ON urls;
DROP FUNCTION IF EXISTS elc_urls_guard();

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
        -- a 410 decision is remembered through drafts and ends once the path answers again
        keep_gone    = (u.keep_gone OR u.status = 'gone') AND EXCLUDED.status NOT IN ('live', 'redirect'),
        status       = CASE WHEN EXCLUDED.status = 'undecided' AND (u.keep_gone OR u.status = 'gone')
                            THEN 'gone' ELSE EXCLUDED.status END,
        target       = EXCLUDED.target,
        -- keep the last owner after the content row is hard deleted
        entity_table = COALESCE(EXCLUDED.entity_table, u.entity_table),
        entity_id    = COALESCE(EXCLUDED.entity_id, u.entity_id),
        changed_at   = now()
    WHERE (u.keep_gone, u.status, u.target, u.entity_table, u.entity_id) IS DISTINCT FROM
          ((u.keep_gone OR u.status = 'gone') AND EXCLUDED.status NOT IN ('live', 'redirect'),
           CASE WHEN EXCLUDED.status = 'undecided' AND (u.keep_gone OR u.status = 'gone')
                THEN 'gone' ELSE EXCLUDED.status END,
           EXCLUDED.target,
           COALESCE(EXCLUDED.entity_table, u.entity_table),
           COALESCE(EXCLUDED.entity_id, u.entity_id));
END;
$$ LANGUAGE plpgsql;

DROP FUNCTION IF EXISTS elc_url_turns_gone(TEXT, BOOLEAN, TEXT);
