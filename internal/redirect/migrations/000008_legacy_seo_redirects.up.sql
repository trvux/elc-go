-- Routing step 1.5 (trvux/elc-temp#68): 11 old URLs that Googlebot still asks for and nginx answers
-- with 410, although a new page replaces each of them. They become rows of `redirects` (308), so the
-- crawler moves its index entry to the new page instead of dropping it.
--
-- Renaming a target page moves its row too, as for any other redirect (trigger from 000002).
-- A path with a page of its own (live in the ledger, or published content) is left alone.
-- Safe to run twice.
INSERT INTO redirects (from_path, to_path, source, note)
SELECT a.from_path, a.to_path, 'manual', 'legacy-seo-redirect 2026-12-07 (nguon: Googlebot 410)'
FROM (VALUES
    ('/dich-vu/thu-mua-may-lanh-cu-gia-cao', '/dich-vu/thu-cu-doi-moi-cac-dong-may-lanh'),
    ('/san-pham/may-lanh-treo-tuong/lg/may-lanh-lg-inverter-25hp-1-pha-idh24m1', '/san-pham/may-lanh-lg-inverter-25hp-idh24m1'),
    ('/san-pham/may-lanh-treo-tuong/may-lanh-lg-inverter-2hp-1-pha-iec18m2', '/san-pham/may-lanh-lg-inverter-2hp-iec18m2'),
    ('/san-pham/may-lanh-am-tran/daikin', '/san-pham/daikin'),
    ('/hang_sx/daikin', '/san-pham/daikin'),
    ('/cau-lac-bo-bida-hoang-sao-tai-324-tan-ky-tan-quy', '/du-an/lap-dat-he-thong-dieu-hoa-khong-khi-cho-cau-lac-bo-bida-hoang-sao-quan-tan-phu'),
    ('/ve-sinh-may-lanh-chuyen-nghiep-tai-tp-hcm-ve-sinh-may-lanh-gia-tot', '/dich-vu/ve-sinh-bao-tri-cac-dong-may-lanh'),
    ('/chinh-sach-bao-hanh', '/chinh-sach-bao-hanh-san-pham'),
    ('/he-thong-cap-khi-tuoi/may-loc-khong-khi', '/san-pham/cap-khi-tuoi-thu-hoi-nhiet'),
    ('/the-river-thu-thiem-nghiem-thu-hoan-thanh', '/du-an/he-thong-loc-khong-khi-trung-tam-cao-cap-tai-the-river-thu-thiem'),
    ('/trung-tam-cai-nghien-xuan-hop', '/du-an/dien-may-elc-hoan-thanh-he-thong-loc-cap-khi-tuoi-thu-hoi-nhiet-menred-hagisu-cho-trung-tam-cai-nghien-xuan-hop-dong-nai')
) AS a(from_path, to_path)
WHERE NOT EXISTS (
    SELECT 1 FROM urls u
    WHERE u.path = a.from_path AND u.status IN ('live', 'redirect')
)
AND NOT EXISTS (
    SELECT 1 FROM elc_content_urls() c
    WHERE c.path = a.from_path AND NOT c.deleted AND c.published
)
ON CONFLICT (from_path) DO NOTHING;
