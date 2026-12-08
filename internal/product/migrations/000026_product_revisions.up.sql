-- Edits waiting for review (#95). An employee (no content:publish) editing a
-- published or archived product stores the PUT body here instead of changing
-- the live row; nothing in urls changes until an admin approves, which
-- replays the payload through the normal product update (same slug trigger,
-- same 308 from the old slug). created_by/decided_by have no FK to users:
-- the auth module owns that table and migrates separately.
CREATE TYPE product_revision_status AS ENUM ('pending', 'rejected', 'applied', 'discarded');

CREATE TABLE product_revisions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    product_id  uuid NOT NULL REFERENCES products(id) ON DELETE CASCADE,
    payload     jsonb NOT NULL,
    status      product_revision_status NOT NULL DEFAULT 'pending',
    -- +1 on every overwrite; approve/reject must name the version reviewed.
    version     integer NOT NULL DEFAULT 1,
    created_by  uuid,
    created_at  timestamptz NOT NULL DEFAULT now(),
    decided_by  uuid,
    decided_at  timestamptz
);

-- At most one open (pending or rejected) revision per product; a new edit
-- overwrites it (owner decision 08/12). Also the ON CONFLICT target.
CREATE UNIQUE INDEX product_revisions_one_open
    ON product_revisions (product_id)
    WHERE status IN ('pending', 'rejected');

ALTER TABLE product_rejections
    ADD CONSTRAINT product_rejections_revision_fk
    FOREIGN KEY (revision_id) REFERENCES product_revisions(id) ON DELETE CASCADE;
