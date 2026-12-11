-- Not undone on purpose: on production these triggers predate this migration, so dropping them
-- here would remove what the application depends on.
SELECT 1;
