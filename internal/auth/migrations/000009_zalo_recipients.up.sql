-- An admin links their own Zalo to the alert bot (elc-go#58): the app makes a one-time code,
-- the admin sends it to the bot, and the sender's chat_id lands in zalo_recipients.

-- Only the SHA-256 of the code is stored, never the code. A new code replaces the user's old
-- ones (done by the app), and used_at makes matching idempotent.
CREATE TABLE IF NOT EXISTS zalo_link_codes (
    code_hash  text PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz
);
CREATE INDEX IF NOT EXISTS zalo_link_codes_user_id_idx ON zalo_link_codes (user_id);

-- Who may receive alerts is decided when sending (JOIN users: still active, still admin), so
-- losing the role needs no row change here.
CREATE TABLE IF NOT EXISTS zalo_recipients (
    user_id      uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    chat_id      text NOT NULL UNIQUE,
    display_name text,
    linked_at    timestamptz NOT NULL DEFAULT now()
);
