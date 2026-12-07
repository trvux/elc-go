DROP TRIGGER IF EXISTS trg_redirect_history ON redirects;
DROP FUNCTION IF EXISTS elc_redirect_history();
DROP FUNCTION IF EXISTS elc_redirect_state(redirects);
DROP TABLE IF EXISTS redirect_drafts;
DROP TABLE IF EXISTS redirect_history;
DROP TABLE IF EXISTS redirect_versions;
