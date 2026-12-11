-- Down for 1.9: recreate slug_registry, its functions and triggers exactly as production had them
-- (dumped with pg_get_functiondef / pg_get_triggerdef before the drop). Rows are NOT rebuilt
-- here: restore them from the pg_dump backup taken before the drop (or let the triggers
-- repopulate on the next write). Bare function names resolve through the default search_path.
CREATE TABLE IF NOT EXISTS slug_registry (
    slug        text PRIMARY KEY,
    entity_type text NOT NULL,
    entity_id   uuid NOT NULL,
    created_at  timestamptz DEFAULT now(),
    updated_at  timestamptz,
    deleted_at  timestamptz,
    CONSTRAINT slug_registry_entity_type_check CHECK ((entity_type = ANY (ARRAY['page'::text, 'product'::text, 'category'::text, 'categories'::text, 'group'::text, 'brand'::text, 'project'::text, 'project_type'::text, 'service_group'::text, 'service'::text, 'news_category'::text, 'news'::text, 'hp_page'::text])))
);
CREATE INDEX IF NOT EXISTS slug_registry_entity_idx ON slug_registry (entity_type, entity_id);
ALTER TABLE slug_registry ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS "Cho phép tất cả mọi người đọc" ON slug_registry;
CREATE POLICY "Cho phép tất cả mọi người đọc" ON slug_registry FOR SELECT USING (true);

CREATE OR REPLACE FUNCTION public.check_slug_conflict(p_slug text, p_entity_id uuid, p_entity_type text)
 RETURNS void
 LANGUAGE plpgsql
AS $function$
DECLARE
  conflicting_record RECORD;
  type_vn TEXT;
  entity_name TEXT := '';
BEGIN
  SELECT entity_type, entity_id INTO conflicting_record FROM slug_registry
  WHERE slug = p_slug AND deleted_at IS NULL AND (entity_id <> p_entity_id OR entity_type <> p_entity_type);
  IF FOUND THEN
    IF conflicting_record.entity_type = 'group' THEN
      type_vn := 'nhóm danh mục'; SELECT name INTO entity_name FROM group_categories WHERE id = conflicting_record.entity_id;
    ELSIF conflicting_record.entity_type = 'category' THEN
      type_vn := 'danh mục sản phẩm'; SELECT name INTO entity_name FROM categories WHERE id = conflicting_record.entity_id;
    ELSIF conflicting_record.entity_type = 'brand' THEN
      type_vn := 'thương hiệu'; SELECT name INTO entity_name FROM brands WHERE id = conflicting_record.entity_id;
    ELSIF conflicting_record.entity_type = 'product' THEN
      type_vn := 'sản phẩm'; SELECT name INTO entity_name FROM products WHERE id = conflicting_record.entity_id;
    ELSIF conflicting_record.entity_type = 'hp_page' THEN
      type_vn := 'trang công suất máy lạnh'; SELECT name INTO entity_name FROM hp_pages WHERE id = conflicting_record.entity_id;
    ELSE
      type_vn := conflicting_record.entity_type;
    END IF;
    RAISE EXCEPTION 'Đường dẫn (slug) "%" đã trùng với % "%" đang hoạt động trong hệ thống. Vui lòng chọn đường dẫn khác.', p_slug, type_vn, COALESCE(entity_name, 'chưa xác định');
  END IF;
END;
$function$
;
CREATE OR REPLACE FUNCTION public.sync_brand_slug_registry()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.slug IS NOT NULL AND NEW.slug <> '' AND NEW.deleted_at IS NULL THEN
      PERFORM check_slug_conflict(NEW.slug, NEW.id, 'brand');

      INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
      VALUES (NEW.slug, 'brand', NEW.id, NOW()) 
      ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
    END IF; 
    RETURN NEW;
  ELSIF TG_OP = 'UPDATE' THEN
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
      UPDATE slug_registry SET deleted_at = NEW.deleted_at, updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'brand';
    ELSIF NEW.deleted_at IS NULL AND OLD.deleted_at IS NOT NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        PERFORM check_slug_conflict(NEW.slug, NEW.id, 'brand');

        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
        VALUES (NEW.slug, 'brand', NEW.id, NOW()) 
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
    ELSIF OLD.slug IS DISTINCT FROM NEW.slug AND NEW.deleted_at IS NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        PERFORM check_slug_conflict(NEW.slug, NEW.id, 'brand');
      END IF;

      UPDATE slug_registry SET deleted_at = NOW(), updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'brand';
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
        VALUES (NEW.slug, 'brand', NEW.id, NOW()) 
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
    ELSIF NEW.deleted_at IS NULL THEN
      UPDATE slug_registry SET updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'brand';
    END IF; 
    RETURN NEW;
  ELSIF TG_OP = 'DELETE' THEN
    DELETE FROM slug_registry WHERE entity_id = OLD.id AND entity_type = 'brand'; 
    RETURN OLD;
  END IF; 
  RETURN NULL;
END; $function$
;
CREATE OR REPLACE FUNCTION public.sync_category_slug_registry()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.slug IS NOT NULL AND NEW.slug <> '' AND NEW.deleted_at IS NULL THEN
      PERFORM check_slug_conflict(NEW.slug, NEW.id, 'category');

      INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
      VALUES (NEW.slug, 'category', NEW.id, NOW()) 
      ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
    END IF; 
    RETURN NEW;
  ELSIF TG_OP = 'UPDATE' THEN
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
      UPDATE slug_registry SET deleted_at = NEW.deleted_at, updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'category';
    ELSIF NEW.deleted_at IS NULL AND OLD.deleted_at IS NOT NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        PERFORM check_slug_conflict(NEW.slug, NEW.id, 'category');

        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
        VALUES (NEW.slug, 'category', NEW.id, NOW()) 
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
    ELSIF OLD.slug IS DISTINCT FROM NEW.slug AND NEW.deleted_at IS NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        PERFORM check_slug_conflict(NEW.slug, NEW.id, 'category');
      END IF;

      UPDATE slug_registry SET deleted_at = NOW(), updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'category';
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
        VALUES (NEW.slug, 'category', NEW.id, NOW()) 
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
    ELSIF NEW.deleted_at IS NULL THEN
      UPDATE slug_registry SET updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'category';
    END IF; 
    RETURN NEW;
  ELSIF TG_OP = 'DELETE' THEN
    DELETE FROM slug_registry WHERE entity_id = OLD.id AND entity_type = 'category'; 
    RETURN OLD;
  END IF; 
  RETURN NULL;
END; $function$
;
CREATE OR REPLACE FUNCTION public.sync_group_slug_registry()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.slug IS NOT NULL AND NEW.slug <> '' AND NEW.deleted_at IS NULL THEN
      PERFORM check_slug_conflict(NEW.slug, NEW.id, 'group');

      INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
      VALUES (NEW.slug, 'group', NEW.id, NOW()) 
      ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
    END IF; 
    RETURN NEW;
    
  ELSIF TG_OP = 'UPDATE' THEN
    -- Khi xóa mềm thực thể
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
      UPDATE slug_registry SET deleted_at = NEW.deleted_at, updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'group';
      
    -- Khi khôi phục thực thể
    ELSIF NEW.deleted_at IS NULL AND OLD.deleted_at IS NOT NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        PERFORM check_slug_conflict(NEW.slug, NEW.id, 'group');

        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
        VALUES (NEW.slug, 'group', NEW.id, NOW()) 
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
      
    -- Khi thay đổi slug
    ELSIF OLD.slug IS DISTINCT FROM NEW.slug AND NEW.deleted_at IS NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        PERFORM check_slug_conflict(NEW.slug, NEW.id, 'group');
      END IF;

      UPDATE slug_registry SET deleted_at = NOW(), updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'group';
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
        VALUES (NEW.slug, 'group', NEW.id, NOW()) 
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
      
    -- Cập nhật thông tin khác
    ELSIF NEW.deleted_at IS NULL THEN
      UPDATE slug_registry SET updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'group';
    END IF; 
    RETURN NEW;
    
  ELSIF TG_OP = 'DELETE' THEN 
    DELETE FROM slug_registry WHERE entity_id = OLD.id AND entity_type = 'group'; 
    RETURN OLD;
  END IF; 
  RETURN NULL;
END; $function$
;
CREATE OR REPLACE FUNCTION public.sync_hp_page_slug_registry()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.slug IS NOT NULL AND NEW.slug <> '' AND NEW.deleted_at IS NULL THEN
      PERFORM check_slug_conflict(NEW.slug, NEW.id, 'hp_page');
      INSERT INTO slug_registry (slug, entity_type, entity_id, created_at)
      VALUES (NEW.slug, 'hp_page', NEW.id, NOW())
      ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
    END IF;
    RETURN NEW;
  ELSIF TG_OP = 'UPDATE' THEN
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
      UPDATE slug_registry SET deleted_at = NEW.deleted_at, updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'hp_page';
    ELSIF NEW.deleted_at IS NULL AND OLD.deleted_at IS NOT NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        PERFORM check_slug_conflict(NEW.slug, NEW.id, 'hp_page');
        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) VALUES (NEW.slug, 'hp_page', NEW.id, NOW())
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
    ELSIF OLD.slug IS DISTINCT FROM NEW.slug AND NEW.deleted_at IS NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN PERFORM check_slug_conflict(NEW.slug, NEW.id, 'hp_page'); END IF;
      UPDATE slug_registry SET deleted_at = NOW(), updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'hp_page';
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) VALUES (NEW.slug, 'hp_page', NEW.id, NOW())
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
    ELSIF NEW.deleted_at IS NULL THEN
      UPDATE slug_registry SET updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'hp_page';
    END IF;
    RETURN NEW;
  ELSIF TG_OP = 'DELETE' THEN
    DELETE FROM slug_registry WHERE entity_id = OLD.id AND entity_type = 'hp_page';
    RETURN OLD;
  END IF;
END; $function$
;
CREATE OR REPLACE FUNCTION public.sync_product_slug_registry()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.slug IS NOT NULL AND NEW.slug <> '' AND NEW.deleted_at IS NULL THEN
      PERFORM check_slug_conflict(NEW.slug, NEW.id, 'product');

      INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
      VALUES (NEW.slug, 'product', NEW.id, NOW()) 
      ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
    END IF; 
    RETURN NEW;
  ELSIF TG_OP = 'UPDATE' THEN
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
      UPDATE slug_registry SET deleted_at = NEW.deleted_at, updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'product';
    ELSIF NEW.deleted_at IS NULL AND OLD.deleted_at IS NOT NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        PERFORM check_slug_conflict(NEW.slug, NEW.id, 'product');

        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
        VALUES (NEW.slug, 'product', NEW.id, NOW()) 
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
    ELSIF OLD.slug IS DISTINCT FROM NEW.slug AND NEW.deleted_at IS NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        PERFORM check_slug_conflict(NEW.slug, NEW.id, 'product');
      END IF;

      UPDATE slug_registry SET deleted_at = NOW(), updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'product';
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
        VALUES (NEW.slug, 'product', NEW.id, NOW()) 
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
    ELSIF NEW.deleted_at IS NULL THEN
      UPDATE slug_registry SET updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'product';
    END IF; 
    RETURN NEW;
  ELSIF TG_OP = 'DELETE' THEN
    DELETE FROM slug_registry WHERE entity_id = OLD.id AND entity_type = 'product'; 
    RETURN OLD;
  END IF; 
  RETURN NULL;
END; $function$
;
CREATE OR REPLACE FUNCTION public.sync_project_slug_registry()
 RETURNS trigger
 LANGUAGE plpgsql
 SECURITY DEFINER
AS $function$
BEGIN
  IF TG_OP = 'INSERT' THEN
    IF NEW.slug IS NOT NULL AND NEW.slug <> '' AND NEW.deleted_at IS NULL THEN
      INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
      VALUES (NEW.slug, 'project', NEW.id, NOW()) 
      ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
    END IF; 
    RETURN NEW;
    
  ELSIF TG_OP = 'UPDATE' THEN
    -- Khi Soft Delete (xóa mềm)
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
      UPDATE slug_registry SET deleted_at = NEW.deleted_at, updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'project';
      
    -- Khi Khôi phục (Restore)
    ELSIF NEW.deleted_at IS NULL AND OLD.deleted_at IS NOT NULL THEN
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
        VALUES (NEW.slug, 'project', NEW.id, NOW()) 
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
      
    -- Khi đổi Slug bình thường
    ELSIF OLD.slug IS DISTINCT FROM NEW.slug AND NEW.deleted_at IS NULL THEN
      UPDATE slug_registry SET deleted_at = NOW(), updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'project';
      IF NEW.slug IS NOT NULL AND NEW.slug <> '' THEN
        INSERT INTO slug_registry (slug, entity_type, entity_id, created_at) 
        VALUES (NEW.slug, 'project', NEW.id, NOW()) 
        ON CONFLICT (slug) DO UPDATE SET deleted_at = NULL, entity_type = EXCLUDED.entity_type, entity_id = EXCLUDED.entity_id, updated_at = NOW();
      END IF;
      
    -- Khi cập nhật các trường khác
    ELSIF NEW.deleted_at IS NULL THEN
      UPDATE slug_registry SET updated_at = NOW() WHERE entity_id = OLD.id AND entity_type = 'project';
    END IF; 
    RETURN NEW;
    
  ELSIF TG_OP = 'DELETE' THEN 
    -- Hard delete (xóa vật lý)
    DELETE FROM slug_registry WHERE entity_id = OLD.id AND entity_type = 'project'; 
    RETURN OLD;
  END IF; 
  RETURN NULL;
END; $function$
;
CREATE OR REPLACE FUNCTION public.sync_project_type_slug()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
  IF TG_OP = 'INSERT' AND NEW.deleted_at IS NULL THEN
    INSERT INTO slug_registry (slug, entity_type, entity_id) VALUES (NEW.slug, 'project_type', NEW.id);
  ELSIF TG_OP = 'UPDATE' THEN
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
      UPDATE slug_registry 
      SET deleted_at = NEW.deleted_at, slug = NEW.slug || '-deleted-' || EXTRACT(EPOCH FROM NOW())::BIGINT
      WHERE entity_type = 'project_type' AND entity_id = NEW.id;
    ELSIF NEW.deleted_at IS NULL AND OLD.deleted_at IS NOT NULL THEN
      UPDATE slug_registry SET deleted_at = NULL, slug = NEW.slug WHERE entity_type = 'project_type' AND entity_id = NEW.id;
    ELSIF NEW.deleted_at IS NULL AND OLD.slug <> NEW.slug THEN
      UPDATE slug_registry SET slug = NEW.slug WHERE entity_type = 'project_type' AND entity_id = NEW.id;
    END IF;
  ELSIF TG_OP = 'DELETE' THEN
    DELETE FROM slug_registry WHERE entity_type = 'project_type' AND entity_id = OLD.id;
  END IF;
  RETURN NEW;
END;
$function$
;
CREATE OR REPLACE FUNCTION public.sync_slug_registry()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
DECLARE
  v_entity_type TEXT;
BEGIN
  IF TG_TABLE_NAME = 'service_groups' THEN
    v_entity_type := 'service_group';
  ELSIF TG_TABLE_NAME = 'services' THEN
    v_entity_type := 'service';
  END IF;

  IF TG_OP = 'DELETE' THEN
    DELETE FROM slug_registry WHERE entity_type = v_entity_type AND entity_id = OLD.id;
    RETURN OLD;
  END IF;

  IF TG_OP = 'INSERT' AND NEW.deleted_at IS NULL THEN
    INSERT INTO slug_registry (slug, entity_type, entity_id) VALUES (NEW.slug, v_entity_type, NEW.id);
    RETURN NEW;
  END IF;

  IF TG_OP = 'UPDATE' THEN
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
      UPDATE slug_registry 
      SET deleted_at = NEW.deleted_at, slug = NEW.slug || '-deleted-' || EXTRACT(EPOCH FROM NOW())::BIGINT
      WHERE entity_type = v_entity_type AND entity_id = NEW.id;
    ELSIF NEW.deleted_at IS NULL AND OLD.deleted_at IS NOT NULL THEN
      UPDATE slug_registry SET deleted_at = NULL, slug = NEW.slug WHERE entity_type = v_entity_type AND entity_id = NEW.id;
    ELSIF NEW.deleted_at IS NULL AND OLD.slug <> NEW.slug THEN
      UPDATE slug_registry SET slug = NEW.slug WHERE entity_type = v_entity_type AND entity_id = NEW.id;
    END IF;
  END IF;

  RETURN NEW;
END;
$function$
;
CREATE TRIGGER trg_brand_slug_registry AFTER INSERT OR DELETE OR UPDATE ON public.brands FOR EACH ROW EXECUTE FUNCTION sync_brand_slug_registry();
CREATE TRIGGER trg_category_slug_registry AFTER INSERT OR DELETE OR UPDATE ON public.categories FOR EACH ROW EXECUTE FUNCTION sync_category_slug_registry();
CREATE TRIGGER trg_group_slug_registry AFTER INSERT OR DELETE OR UPDATE ON public.group_categories FOR EACH ROW EXECUTE FUNCTION sync_group_slug_registry();
CREATE TRIGGER trg_hp_page_slug_registry AFTER INSERT OR DELETE OR UPDATE ON public.hp_pages FOR EACH ROW EXECUTE FUNCTION sync_hp_page_slug_registry();
CREATE TRIGGER trg_product_slug_registry AFTER INSERT OR DELETE OR UPDATE ON public.products FOR EACH ROW EXECUTE FUNCTION sync_product_slug_registry();
CREATE TRIGGER trg_sync_project_slug AFTER INSERT OR DELETE OR UPDATE ON public.projects FOR EACH ROW EXECUTE FUNCTION sync_project_slug_registry();
CREATE TRIGGER trigger_sync_project_type_slug AFTER INSERT OR DELETE OR UPDATE ON public.project_type FOR EACH ROW EXECUTE FUNCTION sync_project_type_slug();
CREATE TRIGGER trigger_sync_service_slug AFTER INSERT OR DELETE OR UPDATE ON public.services FOR EACH ROW EXECUTE FUNCTION sync_slug_registry();
