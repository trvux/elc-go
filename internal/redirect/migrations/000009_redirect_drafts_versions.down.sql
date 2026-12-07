-- Drops pending drafts, versions and the whole redirect history.
DROP TRIGGER IF EXISTS trg_redirect_history ON redirects;
DROP FUNCTION IF EXISTS elc_redirect_history();
DROP FUNCTION IF EXISTS elc_redirect_state(redirects);
DROP TABLE IF EXISTS redirect_drafts;
DROP TABLE IF EXISTS redirect_history;
DROP TABLE IF EXISTS redirect_versions;

-- Back to migration 000002's function (without the release lock).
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
