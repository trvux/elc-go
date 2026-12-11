-- elc-go#19: the function and triggers below come from the Supabase era and no earlier migration
-- creates them, but the code relies on them (ApplyRevision detects concurrent edits through
-- products.updated_at). Production already has all of them, so each piece is created only when
-- missing: there this migration changes nothing. It lives here because redirect is the last
-- module in scripts/migrate-order.txt, after every table named below exists.
DO $$
DECLARE
    t RECORD;
BEGIN
    IF to_regprocedure('public.update_updated_at_column()') IS NULL THEN
        CREATE FUNCTION public.update_updated_at_column() RETURNS trigger LANGUAGE plpgsql AS $f$
        BEGIN
            NEW.updated_at = now();
            RETURN NEW;
        END;
        $f$;
    END IF;

    FOR t IN SELECT * FROM (VALUES
        ('branches',         'update_branches_modtime'),
        ('categories',       'update_category_updated_at'),
        ('group_categories', 'update_groups_updated_at'),
        ('news',             'update_news_updated_at'),
        ('news',             'update_news_modtime'),
        ('pages',            'update_pages_modtime'),
        ('products',         'update_products_modtime'),
        ('project_type',     'update_service_type_updated_at'),
        ('projects',         'update_projects_modtime')
    ) AS v(tbl, trg)
    LOOP
        IF to_regclass('public.' || t.tbl) IS NOT NULL AND NOT EXISTS (
            SELECT 1 FROM pg_trigger g
            WHERE g.tgrelid = to_regclass('public.' || t.tbl) AND g.tgname = t.trg AND NOT g.tgisinternal
        ) THEN
            EXECUTE format(
                'CREATE TRIGGER %I BEFORE UPDATE ON public.%I FOR EACH ROW EXECUTE FUNCTION public.update_updated_at_column()',
                t.trg, t.tbl);
        END IF;
    END LOOP;
END $$;
