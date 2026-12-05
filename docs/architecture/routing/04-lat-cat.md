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
| # | Repo | Việc | Xong khi |
|---|---|---|---|
| 1.1 | elc-go | `GET /routing-stream` đẩy bảng (`LISTEN/NOTIFY`) | kết nối nhận đủ bảng và bản mới khi đổi |
| 1.2 | elc-temp | Router: hàm quyết định, nạp bảng, bản lưu đĩa | test từng luật và từng kiểu hỏng; chưa bật |
| 1.3 | elc-temp | Chế độ chỉ ghi log và công cụ so với nginx | so toàn bộ URL, không lệch ngoài danh sách |
| 1.4 | elc-temp | Kiểm soát: header, log, trang `/admin/routing`, ô kiểm URL | gõ một URL thấy kết quả và lý do |
| 1.5 | elc-temp | Bật router, rút luật khỏi nginx | curl ma trận đúng; có đường quay lại đã thử |
| 1.6 | elc-temp | Xoá `live.py`, timer, file map; cập nhật docs | sau một tuần chạy yên |
| 1.7 | cả hai | Redirect: nháp, đưa lên, lịch sử, khôi phục | xem trước được và khôi phục được một thay đổi sai |
| 1.8 | cả hai | Chặn trùng slug trên `urls`; Next lấy loại và ID từ bảng định tuyến | trang dựng đúng mà không gọi `/slug-registry`; trùng slug bị từ chối |
| 1.9 | elc-go | Bỏ `slug_registry`: API, trigger, bảng | đã so hai nguồn, backup, chạy yên một tuần |
| 1.10 | elc-go | Cảnh báo định tuyến qua email và Zalo | cố ý làm hỏng thì nhận được cả hai, hồi phục có tin báo |

Thứ tự chạy: 1.1 đến 1.6, rồi 1.8, 1.9; 1.7 làm lúc nào cũng được sau 1.5; 1.10 phải xong trước 1.5.

Cảnh báo web sập và đầy đĩa vẫn ở elc-go#9, nên dùng chung đường gửi.

Trạng thái từng bước: trvux/elc-temp#64 (cập nhật bằng `python3 lat-cat.py`).
