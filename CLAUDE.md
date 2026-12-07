# Luật cho AI

Làm theo [CONTRIBUTING.md](CONTRIBUTING.md). Thêm:

- Trình hiện trạng và cách định sửa, chờ đồng ý rồi mới sửa code.
- Không merge PR, không push `main`.
- Ghi rõ cái gì đã kiểm, cái gì chưa.
- Giải thích bằng lời đơn giản; người dùng phải hiểu được thay đổi.

## Định tuyến URL đã có pattern, bắt buộc tuân theo

Áp dụng khi chạm tới slug, đường dẫn, redirect, 308/410, bảng `urls`, `slug_registry`, `proxy.ts`, route trong `app/`, trigger URL, nginx, sitemap, noindex.

Đọc trước khi sửa: `docs/architecture/routing/` (thiết kế, ba ADR; ADR 0003 sửa một phần thiết kế). Việc theo lát và tiến độ: trvux/elc-temp#64.

1. Một nguồn sự thật: bảng `urls`. Không thêm danh sách URL hay redirect ở nơi khác.
2. Trùng đường dẫn giữa các nội dung do database chặn; route của code thắng trong Next (database không biết route của code). Kiểm ở form hay API chỉ để báo sớm.
3. Đổi dữ liệu: trigger, `NOTIFY`, Go đẩy, Next giữ trong bộ nhớ. Không thêm script định kỳ hay timer.
4. Hỏng thì dùng bản cuối, không hết hạn. Không có bảng thì cho đi tiếp, không trả 410. URL không có trong bảng: Next trả 404; 410 chỉ cho dòng `gone`, hoặc `draft` còn `keep_gone`.
5. Mỗi quyết định giải thích được: header, log, trang kiểm URL.
6. Đổi tiền tố hay route: kèm migration và redirect trong cùng thay đổi.

Từ 1.6 (elc-temp#69): `live.py`, timer và map nginx đã xoá; nginx chỉ chuẩn hoá `/` cuối và www, không thêm luật URL vào nginx. Muốn làm khác: viết ADR mới, chờ chủ dự án duyệt.
