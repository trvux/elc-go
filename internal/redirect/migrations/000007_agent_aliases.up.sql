-- Routing step 1.5 (trvux/elc-temp#68, trvux/elc-go#64): the English aliases that AI agents probe
-- become rows of `redirects`. Until now only scripts/nginx-live/live.py added them to nginx, so
-- they were not in `urls` and the router would answer 404 once nginx stops doing it.
--
-- Three rows, not six: the router answers /about.md with the Markdown twin of /about's target.
-- Renaming a target page moves its alias too, as for any other redirect (trigger from 000002).
-- A path with a published page of its own is left alone, as live.py did. Safe to run twice.
INSERT INTO redirects (from_path, to_path, source, note)
SELECT a.from_path, a.to_path, 'manual', 'Alias tiếng Anh cho AI agent (trước đây live.py tự thêm vào nginx)'
FROM (VALUES
    ('/about',   '/gioi-thieu-ve-dien-may-elc'),
    ('/contact', '/thong-tin'),
    ('/privacy', '/chinh-sach-thu-thap-va-xu-ly-du-lieu-ca-nhan')
) AS a(from_path, to_path)
WHERE NOT EXISTS (
    SELECT 1 FROM elc_content_urls() c
    WHERE c.path = a.from_path AND NOT c.deleted AND c.published
)
ON CONFLICT (from_path) DO NOTHING;
