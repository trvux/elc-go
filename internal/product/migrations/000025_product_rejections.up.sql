-- Rejection history (#96). products.rejection_reason only ever held the latest
-- note and Approve cleared it; this table keeps one row per rejection, never
-- deleted on approve. revision_id is NULL when the original proposed product
-- was rejected; it will point at product_revisions once #95 lands (no FK yet,
-- that table does not exist). rejected_by has no FK to users: modules migrate
-- independently, and the auth module owns users.
CREATE TABLE product_rejections (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id  uuid NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    revision_id uuid,
    reason      text NOT NULL,
    rejected_by uuid,
    rejected_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX product_rejections_product_idx ON product_rejections (product_id, rejected_at DESC);

-- Backfill: the reasons still standing. Who rejected was never recorded
-- (rejected_by NULL); updated_at is the closest timestamp we have.
INSERT INTO product_rejections (product_id, reason, rejected_by, rejected_at)
SELECT id, rejection_reason, NULL, COALESCE(updated_at, now())
FROM products
WHERE rejection_reason IS NOT NULL;

-- products.rejection_reason stays for one release so the current admin UI
-- keeps working; drop it in a later migration (owner decision 08/12, #96).
