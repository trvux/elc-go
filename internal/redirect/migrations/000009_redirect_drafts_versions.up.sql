-- Routing 1.7 (trvux/elc-temp#70): hand edits to redirects go to a draft and take
-- effect only when published; each publish is a numbered version; every change to
-- `redirects` (publish, slug change, SQL by hand) is kept with who made it.
-- Slug-change redirects (migration 000002) still take effect at once.

-- One publish. Numbers have no gaps: the next one is taken under the release lock.
CREATE TABLE IF NOT EXISTS redirect_versions (
    id            BIGINT PRIMARY KEY,
    published_by  TEXT NOT NULL,
    published_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    note          TEXT NOT NULL DEFAULT '',
    restored_from BIGINT REFERENCES redirect_versions (id),
    -- last history row when the version was published: where "the state at this
    -- version" ends, for a restore
    history_seq   BIGINT NOT NULL DEFAULT 0
);

-- Every change to a row of `redirects`. before/after: {to_path, is_active, source, note},
-- NULL when the row did not exist. actor: a user id, 'auto:slug' or 'sql'.
CREATE TABLE IF NOT EXISTS redirect_history (
    seq        BIGSERIAL PRIMARY KEY,
    from_path  TEXT NOT NULL,
    before     JSONB,
    after      JSONB,
    actor      TEXT NOT NULL,
    version_id BIGINT REFERENCES redirect_versions (id),
    changed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_redirect_history_path ON redirect_history (from_path, seq);
CREATE INDEX IF NOT EXISTS idx_redirect_history_version ON redirect_history (version_id);

-- The shared draft: at most one pending change per path. Nothing reads it for routing.
CREATE TABLE IF NOT EXISTS redirect_drafts (
    from_path     TEXT PRIMARY KEY,
    action        TEXT NOT NULL,
    to_path       TEXT NOT NULL DEFAULT '',
    is_active     BOOLEAN NOT NULL DEFAULT true,
    note          TEXT NOT NULL DEFAULT '',
    restored_from BIGINT REFERENCES redirect_versions (id),
    drafted_by    TEXT NOT NULL,
    drafted_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_redirect_drafts_action CHECK (action IN ('upsert', 'delete')),
    CONSTRAINT chk_redirect_drafts_to CHECK (action = 'delete' OR to_path <> '')
);

CREATE OR REPLACE FUNCTION elc_redirect_state(r redirects) RETURNS JSONB AS $$
    SELECT jsonb_build_object('to_path', r.to_path, 'is_active', r.is_active, 'source', r.source, 'note', r.note)
$$ LANGUAGE sql IMMUTABLE;

-- The publish sets elc.actor and elc.version_id for its transaction. Without them
-- the change came from a trigger (a slug change) or from SQL typed by hand.
CREATE OR REPLACE FUNCTION elc_redirect_history() RETURNS trigger AS $$
DECLARE
    b JSONB;
    a JSONB;
    who TEXT := NULLIF(current_setting('elc.actor', true), '');
BEGIN
    IF TG_OP <> 'INSERT' THEN b := elc_redirect_state(OLD); END IF;
    IF TG_OP <> 'DELETE' THEN a := elc_redirect_state(NEW); END IF;
    IF b IS NOT DISTINCT FROM a AND (TG_OP <> 'UPDATE' OR OLD.from_path = NEW.from_path) THEN
        RETURN NULL;
    END IF;
    IF who IS NULL THEN
        who := CASE WHEN pg_trigger_depth() > 1 THEN 'auto:slug' ELSE 'sql' END;
    END IF;
    IF TG_OP = 'UPDATE' AND OLD.from_path <> NEW.from_path THEN
        INSERT INTO redirect_history (from_path, before, after, actor, version_id)
        VALUES (OLD.from_path, b, NULL, who, NULLIF(current_setting('elc.version_id', true), '')::BIGINT);
        b := NULL;
    END IF;
    INSERT INTO redirect_history (from_path, before, after, actor, version_id)
    VALUES (COALESCE(NEW.from_path, OLD.from_path), b, a, who,
            NULLIF(current_setting('elc.version_id', true), '')::BIGINT);
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_redirect_history ON redirects;
CREATE TRIGGER trg_redirect_history AFTER INSERT OR UPDATE OR DELETE ON redirects
    FOR EACH ROW EXECUTE FUNCTION elc_redirect_history();

-- Same as migration 000002, plus the shared release lock.
CREATE OR REPLACE FUNCTION elc_record_slug_redirect() RETURNS trigger AS $$
DECLARE
    prefix   TEXT := TG_ARGV[0];
    old_path TEXT;
    new_path TEXT;
BEGIN
    IF NEW.slug IS NULL OR NEW.slug = '' OR OLD.slug IS NULL OR OLD.slug = '' THEN
        RETURN NEW;
    END IF;
    -- a soft-deleted row is not a live URL, nothing to preserve
    IF to_jsonb(NEW)->>'deleted_at' IS NOT NULL THEN
        RETURN NEW;
    END IF;

    -- Shared side of the publish lock (routing 1.7): a slug change never interleaves
    -- with a publish, so a version's history boundary is exact for a restore.
    PERFORM pg_advisory_xact_lock_shared(hashtext('elc_redirect_release'));

    old_path := prefix || OLD.slug;
    new_path := prefix || NEW.slug;

    DELETE FROM redirects WHERE from_path = new_path;
    UPDATE redirects SET to_path = new_path, updated_at = now() WHERE to_path = old_path;
    INSERT INTO redirects (from_path, to_path, source, note)
    VALUES (old_path, new_path, 'auto', 'Slug đổi trên bảng ' || TG_TABLE_NAME)
    ON CONFLICT (from_path) DO UPDATE
        SET to_path = EXCLUDED.to_path, is_active = true, source = 'auto',
            note = EXCLUDED.note, updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
