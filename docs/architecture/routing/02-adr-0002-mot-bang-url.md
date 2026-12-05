# ADR 0002: Một bảng URL, bỏ `slug_registry`

Ngày 2026-12-06. Trạng thái: **đã duyệt 2026-12-06**.

## Bối cảnh
`urls` (khoá: đường dẫn) nói URL sống, redirect hay gỡ. `slug_registry` (khoá: slug) nói slug thuộc loại nào và chặn trùng slug. Mỗi lần mở trang `/san-pham/{slug}`, Next gọi Go thêm một lần để hỏi bảng sau.

## Kiểm trên DB local
- Mọi dòng còn hiệu lực của `slug_registry` đều có trong `urls`, kèm `entity_table`, `entity_id`.
- `urls` còn phủ thêm news, pages, branches.
- Có 1 slug đang sống ở hơn một đường dẫn.
- `urls` **chưa chặn trùng**: hai nội dung cùng đường dẫn thì một cái thắng, không báo lỗi. `slug_registry` chặn bằng `check_slug_conflict`.

## Quyết định
`urls` là bảng định tuyến duy nhất: đường dẫn → (cho qua kèm loại và ID | 308 | 410). Bảng đẩy sang Next mang cả loại và ID, trang không gọi `/slug-registry` nữa.

## Thứ tự bắt buộc
1. Chuyển luật chặn trùng slug sang `urls`, có test.
2. Next lấy loại và ID từ bảng định tuyến.
3. So kết quả hai nguồn trên toàn bộ slug.
4. Bỏ API `/slug-registry`, rồi trigger, rồi bảng (backup trước).

## Chặn trùng: database làm
Mọi đường ghi (admin, script, SQL tay) đều qua database, nên trigger trên `urls` từ chối khi đường dẫn đã thuộc nội dung khác chưa xoá, kèm thông báo tiếng Việt như `check_slug_conflict` hiện nay. Go đổi lỗi đó thành 409. Form có thể kiểm trước cho tiện, không thay được database. Trang trong `pages` cũng không được lấy đường dẫn của route tĩnh.

## Duy nhất theo đường dẫn
Khoá của `urls` là đường dẫn, nên luật là: một đường dẫn, một nội dung.

| Ví dụ | Nay | Sau |
|---|---|---|
| sản phẩm và thương hiệu cùng `daikin` (đều `/san-pham/daikin`) | chặn | chặn |
| sản phẩm và dự án cùng `abc` (`/san-pham/abc`, `/du-an/abc`) | chặn | **cho** |
| chi nhánh và loại dự án cùng `van-phong` | cho (đang có thật) | cho |

## Đưa loại và ID tới trang: rewrite
Proxy rewrite `/san-pham/{slug}` sang route nội bộ theo loại và ID; URL người dùng thấy không đổi.

| Thử | Header | Rewrite |
|---|---|---|
| Cache được | không (`no-store`) | được (`x-nextjs-cache: HIT`) |
| Client giả mạo | giả được header nếu không xoá | route nội bộ bị chặn 404 |

**Ràng buộc đã thấy:** với `HOSTNAME=127.0.0.1` (production hiện nay), Next coi đích rewrite là địa chỉ ngoài, tự gọi lại chính nó, Proxy chạy lần hai và chặn route nội bộ. Với `HOSTNAME=localhost` thì đúng. Bước 1.8 phải đổi và kiểm cả nginx, healthcheck.
