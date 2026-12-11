-- Leads staff still have to be told about (elc-go#55). A queue in the database, so a failed send
-- is tried again and a restart or deploy loses nothing. Only new rows: no old lead is announced.
CREATE TABLE inquiry_notifications (
    inquiry_id      uuid PRIMARY KEY REFERENCES inquiries (id) ON DELETE CASCADE,
    attempts        integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    delivered_to    text[] NOT NULL DEFAULT '{}',
    sent_at         timestamptz,
    failed_at       timestamptz,
    last_error      text
);

CREATE INDEX inquiry_notifications_waiting ON inquiry_notifications (next_attempt_at)
    WHERE sent_at IS NULL AND failed_at IS NULL;
