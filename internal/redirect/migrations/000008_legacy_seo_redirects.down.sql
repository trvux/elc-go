-- Takes the 11 redirects back out. Only rows this migration wrote and nobody has touched since
-- (same note); a redirect an admin re-created by hand stays.
DELETE FROM redirects
WHERE from_path IN (
    '/dich-vu/thu-mua-may-lanh-cu-gia-cao',
    '/san-pham/may-lanh-treo-tuong/lg/may-lanh-lg-inverter-25hp-1-pha-idh24m1',
    '/san-pham/may-lanh-treo-tuong/may-lanh-lg-inverter-2hp-1-pha-iec18m2',
    '/san-pham/may-lanh-am-tran/daikin',
    '/hang_sx/daikin',
    '/cau-lac-bo-bida-hoang-sao-tai-324-tan-ky-tan-quy',
    '/ve-sinh-may-lanh-chuyen-nghiep-tai-tp-hcm-ve-sinh-may-lanh-gia-tot',
    '/chinh-sach-bao-hanh',
    '/he-thong-cap-khi-tuoi/may-loc-khong-khi',
    '/the-river-thu-thiem-nghiem-thu-hoan-thanh',
    '/trung-tam-cai-nghien-xuan-hop'
)
  AND source = 'manual'
  AND note = 'legacy-seo-redirect 2026-12-07 (nguon: Googlebot 410)';

-- Deleting a redirect turns its ledger row into `gone` with the automatic note, and 000006 sets
-- keep_gone on it. These paths had no `urls` row before the migration, so the rollback removes the
-- rows instead of leaving eleven 410s behind. This is only safe for a path with no `urls` row before
-- `up`: a path that was already `gone` with an empty note and no owner would be deleted here and
-- answer 404. Production has no such row (SELECT on 2026-12-07). A row with any other note was
-- decided by a person and stays.
DELETE FROM urls
WHERE path IN (
    '/dich-vu/thu-mua-may-lanh-cu-gia-cao',
    '/san-pham/may-lanh-treo-tuong/lg/may-lanh-lg-inverter-25hp-1-pha-idh24m1',
    '/san-pham/may-lanh-treo-tuong/may-lanh-lg-inverter-2hp-1-pha-iec18m2',
    '/san-pham/may-lanh-am-tran/daikin',
    '/hang_sx/daikin',
    '/cau-lac-bo-bida-hoang-sao-tai-324-tan-ky-tan-quy',
    '/ve-sinh-may-lanh-chuyen-nghiep-tai-tp-hcm-ve-sinh-may-lanh-gia-tot',
    '/chinh-sach-bao-hanh',
    '/he-thong-cap-khi-tuoi/may-loc-khong-khi',
    '/the-river-thu-thiem-nghiem-thu-hoan-thanh',
    '/trung-tam-cai-nghien-xuan-hop'
)
  AND status = 'gone'
  AND note = 'tự động: nội dung biến mất'
  AND entity_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM redirects r WHERE r.from_path = urls.path);
