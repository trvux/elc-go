-- Chỉ cho scripts/test-integration.sh, chạy SAU migration. Các trigger này có từ
-- thời Supabase, không migration nào tạo, nhưng code dựa vào chúng để bump
-- updated_at (vd ApplyRevision phát hiện sửa đồng thời). Danh sách theo DB dev.
CREATE OR REPLACE FUNCTION public.update_updated_at_column() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END; $$;

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['branches', 'news', 'pages', 'products', 'projects'] LOOP
        EXECUTE format('DROP TRIGGER IF EXISTS %I ON %I', 'update_' || t || '_modtime', t);
        EXECUTE format('CREATE TRIGGER %I BEFORE UPDATE ON %I FOR EACH ROW EXECUTE FUNCTION public.update_updated_at_column()',
                       'update_' || t || '_modtime', t);
    END LOOP;
END $$;
