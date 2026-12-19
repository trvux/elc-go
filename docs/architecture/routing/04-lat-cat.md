# Tổng quan và lát cắt

## Toàn hệ thống (trên xuống)
| Lát | Phạm vi | Trạng thái |
|---|---|---|
| 1 | Cửa vào và định tuyến | đang thiết kế (tài liệu này) |
| 2 | Dựng trang và cache (độ trễ) | sau lát 1 |
| 3 | Máy đọc: SEO, sitemap, llms, IndexNow | chưa |
| 4 | Lead và đo lường | chưa |
| 5 | Admin, đăng nhập, ghi dữ liệu | chưa |
| 6 | Dữ liệu: schema, migration, backup | chưa |

## Lát 1 chia nhỏ (mỗi cái một PR, theo thứ tự)

Làm **đường mỏng** trước (0.1 đến 0.3): chỉ redirect, đi hết database, Go, Next, server, chỉ ghi log. Rồi mới làm dày. Khách không thấy gì đổi cho tới bước 1.5.

| # | Repo | Việc | Xong khi |
|---|---|---|---|
| 0.1 | elc-go | `GET /routing-stream` đẩy bảng redirect (`LISTEN/NOTIFY`) | kết nối nhận đủ redirect và bản mới khi đổi |
| 0.2 | elc-temp | Next nhận bảng, chỉ ghi log quyết định 308 | log đúng, response không đổi |
| 0.3 | elc-temp | Lên server, so redirect với nginx | không lệch ngoài danh sách đã duyệt |
| 1.1 | elc-go | Bảng đầy đủ (live, redirect, gone), tự đánh dấu `gone` khi xoá, có nhịp | client 0.2 vẫn chạy, có nhịp |
| 1.2 | elc-temp | Router đầy đủ: 410 cho dòng `gone`, watchdog, bản lưu đĩa, từ chối bảng sai định dạng | test từng luật và từng kiểu hỏng; chưa bật |
| 1.3 | elc-temp | So toàn bộ URL và đường dẫn trong log | không lệch ngoài danh sách |
| 1.4 | elc-temp | Kiểm soát: header, log, trang `/admin/routing`, ô kiểm URL | gõ một URL thấy kết quả và lý do |
| 1.5 | elc-temp | Bật router, rút luật khỏi nginx | curl ma trận đúng; có đường quay lại đã thử; đã nạp URL cũ Googlebot còn gọi (duyệt trước) |
| 1.6 | elc-temp | Xoá `live.py`, timer, file map; cập nhật docs | ma trận 0 lệch trước và sau (bỏ hạn một tuần, 08/12/2026) |
| 1.7 | cả hai | Redirect: nháp, đưa lên, lịch sử, khôi phục | xem trước được và khôi phục được một thay đổi sai |
| 1.8 | cả hai | Chặn trùng đường dẫn trên `urls`; trang tự tra loại và ID từ `urls` qua Go | trang dựng đúng khi `ROUTING=off`, không gọi `/slug-registry`; trùng bị từ chối |
| 1.9 | elc-go | Bỏ `slug_registry`: API, trigger, bảng | đã so hai nguồn, backup, chạy yên một tuần |
| 1.10 | elc-go | Cảnh báo định tuyến qua email và Zalo | cố ý làm hỏng thì nhận được cả hai, hồi phục có tin báo |

Thứ tự chạy: 0.1 đến 0.3, rồi 1.1 đến 1.6, rồi 1.8, 1.9; 1.7 làm lúc nào cũng được sau 1.5; 1.10 phải xong trước 1.5.

Cảnh báo web sập và đầy đĩa vẫn ở elc-go#9, nên dùng chung đường gửi.

`live.py` tự thêm redirect `/about`, `/contact`, `/privacy` ngoài bảng `urls`: ở 0.3 ghi là khác biệt, trước 1.5 phải đưa vào `urls` bằng migration.

## AC và TDD (bắt buộc cho mọi bước)
- **AC** (tiêu chí nghiệm thu) nằm trong issue của bước, mỗi dòng kiểm được là đạt hay không. Chưa có AC thì chưa làm. Đổi AC phải được chủ dự án duyệt.
- **TDD:** viết test cho AC, chạy thấy **đỏ**, viết code ít nhất cho **xanh**, rồi mới dọn.
- AC chỉ kiểm được trên server (nginx, pm2) thì ghi lệnh kiểm và kết quả thật.
- PR liệt kê từng AC kèm test hoặc lệnh đã kiểm. Còn AC chưa đạt thì chưa merge.

Trạng thái từng bước: u-huey/elc-temp#64 (cập nhật bằng `python3 lat-cat.py`).
