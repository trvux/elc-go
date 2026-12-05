DO $$
DECLARE
    t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY['branches','brands','categories','group_categories','hp_pages','products',
                             'news','projects','project_type','services','pages','redirects']
    LOOP
        EXECUTE format('DROP TRIGGER IF EXISTS trg_url_ledger ON %I', t);
        EXECUTE format('DROP TRIGGER IF EXISTS trg_url_ledger_update ON %I', t);
    END LOOP;
END $$;
DROP FUNCTION IF EXISTS elc_url_content_changed();
DROP FUNCTION IF EXISTS elc_url_redirect_changed();
DROP FUNCTION IF EXISTS elc_url_refresh(TEXT);
DROP FUNCTION IF EXISTS elc_content_urls();
DROP TABLE IF EXISTS urls;
