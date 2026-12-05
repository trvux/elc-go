# ADR 0001: Định tuyến URL chạy trong Next Proxy

Ngày 2026-12-06. Trạng thái: **đã duyệt 2026-12-06**.

## Bối cảnh
Luật URL nằm ở trigger DB, `live.py`, timer 2 phút và file nginx. Khó nhìn, khó test, không thấy trạng thái; trang mới có thể 410 tới 2 phút. Nguồn sự thật đã là bảng `urls`.

## Quyết định
Next Proxy giữ bảng định tuyến trong bộ nhớ và quyết 308, 410, đi tiếp. Go **đẩy** bảng (mẫu của Render): mỗi tiến trình Next mở một kết nối giữ lâu tới Go, nhận toàn bộ bảng khi nối và mỗi khi đổi. Go biết bảng đổi qua `LISTEN/NOTIFY` của Postgres. Next lưu bản cuối ra đĩa. nginx chỉ còn TLS, www, http, `/` cuối và chuyển tiếp.

## Cách khác
| Cách | Vì sao không chọn |
|---|---|
| B: router Go riêng | tách bạch hơn, không phụ thuộc Next; thêm một tiến trình đứng chắn site. Chủ dự án chọn A |
| C: giữ nginx, thay timer bằng đẩy | vẫn còn script và file map |
| Next hỏi mỗi 2 giây | đơn giản hơn nhưng trễ hơn và hỏi cả khi không đổi |

## Hệ quả
- Được: một chỗ quyết, có test, đổi lan trong dưới 1 giây (đã thử trên app tạm), thấy được trạng thái.
- Mất: bot rác đi tới Next; Next chết thì không còn 308, 410 (nginx cũng không phục vụ được trang).
- Rủi ro: dựa vào bộ nhớ dùng chung, trái khuyến cáo của Next. Giữ bằng test trên bản build thật trong CI.
- Frontend dựng lại thì phải mang router theo.

## Xem lại khi
Test trên thất bại sau khi nâng Next, hoặc cần chạy Next trên nhiều máy hay CDN edge. Lúc đó chuyển sang B.
