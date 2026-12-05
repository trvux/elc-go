-- Tell the API the URL ledger changed, so it can push the routing table to the web app.
-- The payload is empty: the listener rereads the table.
CREATE OR REPLACE FUNCTION elc_routing_notify() RETURNS trigger AS $$
BEGIN
    PERFORM pg_notify('elc_routing', '');
    RETURN NULL;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_routing_notify ON urls;
CREATE TRIGGER trg_routing_notify AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON urls
    FOR EACH STATEMENT EXECUTE FUNCTION elc_routing_notify();
