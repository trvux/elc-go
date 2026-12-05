# ADR 0003: URL lạ trả 404, chỉ 410 khi được đánh dấu gỡ

Ngày 2026-12-06. Trạng thái: **chờ chủ dự án duyệt**. Sửa một phần `03-thiet-ke.md`.

## Bối cảnh
Thiết kế đã duyệt trả 410 cho mọi URL không có trong bảng, kế thừa `live.py`. Vì vậy bảng thiếu dòng là trang đang bán bị 410, và phải có ngưỡng 300 / 85% để đỡ. Chủ dự án chọn đi theo cơ chế Vercel: URL lạ do Next trả 404; docs redirect của Vercel không mô tả ngưỡng nào.

## Quyết định
1. Router quyết: redirect → 308; dòng `gone` → 410; **còn lại đi tiếp**, Next trả 404.
2. Bỏ ngưỡng 300 / 85%. Vẫn giữ: bảng sai định dạng thì từ chối; chưa có bảng thì đi tiếp.
3. Bỏ luật chữ hoa 410 (đi tiếp, Next trả 404).
4. Router không cần biết trang tĩnh để cho qua. Redirect hoặc `gone` trùng trang tĩnh: trang tĩnh thắng, ghi log.
5. Giữ CI: trang tĩnh biến mất mà không kèm redirect hoặc `gone` thì đỏ.

## Bù chỗ mất
| Mất | Bù |
|---|---|
| Rác dò quét tới Next | Proxy trả 404 ngắn, không dựng trang, cho mẫu dò quét (`.php`, `.env`, `wp-`...). Đây là luật mẫu như Vercel Firewall, không phải danh sách URL |
| Nội dung bị xoá chỉ còn 404 | Từ nay xoá nội dung mà không có redirect thì database tự đánh dấu `gone` (trước: chờ người quyết). Hoàn tác được ở admin |
| URL cũ ngoài bảng đang 410 sẽ thành 404 | Nạp một lần vào `urls` dạng `gone` những đường dẫn dưới tiền tố nội dung mà Googlebot còn gọi (đếm và duyệt trước khi nạp) |

## Số đo trên production (2026-12-06, 15 ngày log nginx)
- 164.331 request GET/HEAD, 38.316 trả 410 (khoảng 2.500 mỗi ngày).
- Trong đó: dò quét 17.257; dưới tiền tố nội dung 9.975 (5.957 đường dẫn); khác 11.084. Phân loại bằng mẫu, xấp xỉ.
- Next trả **mã 404 thật** cho đường dẫn lạ ở mọi tiền tố, 0,08 đến 0,31 giây, khoảng 51 KB.
- `urls`: live 504, redirect 685, gone 4, draft 3.
- Next chạy **1 tiến trình, fork mode**, dù `deploy.yml` khai cluster 2 (elc-temp#18).

## Cách khác
Giữ 410 theo danh sách sống và giữ ngưỡng: ít đổi hành vi, nhưng lỗi dữ liệu vẫn giết được trang đang bán.

## Hệ quả
- Được: thiếu dữ liệu không làm chết trang; giống Vercel; bớt luật.
- Mất: URL chưa từng được ghi nhận trả 404 thay vì 410; Next phải chịu thêm tải của request lạ.
- nginx và Next sẽ lệch có chủ ý khi so ở 1.3 (410 thành 404).

## Kèm theo
- Bản lưu bảng nằm ngoài thư mục deploy (`rsync --delete` xoá), ví dụ `/var/lib/elc-routing/`.
- Chặn `/agent-md/*` khi còn `HOSTNAME=127.0.0.1` có thể làm hỏng Markdown (chưa thử): thử trên bản standalone ở 1.2; hỏng thì đổi `HOSTNAME` ngay trong 1.5.
- `elc-temp` chạy test TypeScript trong CI trước bước 0.2.
