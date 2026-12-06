-- Takes the three aliases back out. Only rows this migration wrote and nobody has touched since
-- (same note); an alias an admin re-created by hand stays.
DELETE FROM redirects
WHERE from_path IN ('/about', '/contact', '/privacy')
  AND source = 'manual'
  AND note = 'Alias tiếng Anh cho AI agent (trước đây live.py tự thêm vào nginx)';

-- Deleting a redirect turns its ledger row into `gone` with the automatic note (a path that answered
-- and no longer does), and 000006 sets keep_gone on it. These three had no row before this
-- migration, so the rollback removes them instead of leaving three 410s behind. A row with any
-- other note was decided by a person and stays.
DELETE FROM urls
WHERE path IN ('/about', '/contact', '/privacy')
  AND status = 'gone'
  AND note = 'tự động: nội dung biến mất'
  AND entity_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM redirects r WHERE r.from_path = urls.path);
