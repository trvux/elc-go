-- Contract step 3 of the service restructure (docs/rfc-service-restructure.md in elc-temp).
-- Services are grouped by `line`; the service-group module, its admin page and every
-- reader of services.group_id are gone (code deployed first). Drops the column, the
-- table and the slug registry rows that pointed at it.
ALTER TABLE services DROP COLUMN IF EXISTS group_id;
-- slug_registry is absent on a database built from empty migrations (elc-go#19).
DO $slug_registry$
BEGIN
  IF to_regclass('public.slug_registry') IS NOT NULL THEN
    DELETE FROM slug_registry WHERE entity_type = 'service_group';
  END IF;
END $slug_registry$;
DROP TABLE IF EXISTS service_groups;
