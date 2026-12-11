# Ai nhận cảnh báo hệ thống

Xem danh sách thật đang áp dụng: `GET /admin/alerts/recipients` (admin, super_admin; giao diện admin: mục "Ai nhận cảnh báo", elc-temp#209). Trang đó đọc đúng các danh sách mà kênh gửi dùng, nên không thể lệch với thực tế.

## Cảnh báo gồm gì

- **Định tuyến** (Go báo): Next không nghe luồng định tuyến (`next_missing`), Next giữ bảng cũ (`next_stale`), Go không đọc được bảng `urls` (`go_read`). Gửi một lần khi hỏng, một lần khi hồi phục.
- **Go chết, web (Next) sập hoặc không vào được từ bên ngoài, ổ đĩa đầy** (script `deploy/alert-watchdog.sh` trên máy chủ, ngoài Go): xem `deploy/alert-watchdog.md`.
- Tin **hồ sơ khách mới** (lead) là việc khác, theo `CanReceiveLeadNotices` (mọi vai nhân viên), không nằm trong tài liệu này.

## Ai nhận, ở đâu quyết định

Vai trò được nhận cảnh báo chỉ định nghĩa một chỗ: `domain.CanReceiveAlerts` (`admin`, `super_admin`). Mọi nơi trong Go dùng hàm đó; script watchdog là bash ngoài Go nên có hai danh sách riêng, và test `TestWatchdogRolesMatchCanReceiveAlerts` bắt khi chúng lệch.

| Kênh | Nguồn | Lý do hiện trên trang |
|---|---|---|
| Email | `ADMIN_EMAILS` trong `.env`, mục có vai admin hoặc super_admin | `env` |
| Email | mọi tài khoản admin/super_admin đang hoạt động trong DB (kể cả người được thăng cấp trong giao diện) | `account` |
| Zalo | `ALERT_ZALO_CHAT_IDS` trong `.env` | `env` |
| Zalo | admin/super_admin đang hoạt động đã tự gắn Zalo (mục "Nhận cảnh báo Zalo") | `linked` |

Danh sách đọc lúc gửi: đổi vai trò, khoá tài khoản, hay gắn Zalo có hiệu lực ngay, không cần deploy. Khi DB đọc không được thì dùng danh sách cuối cùng đã biết cộng phần trong `.env` (DB thường sập đúng lúc cần báo).

Hai trạng thái trên trang cần phân biệt: kênh **chưa cấu hình** (email: chưa có `SMTP_HOST`; Zalo: chưa có `ZALO_BOT_TOKEN`) và kênh **đã cấu hình nhưng không có ai nhận**. Trường hợp sau là nguy hiểm nhất: hệ thống hỏng mà không ai biết.

## Thêm hoặc bớt một người

- **Thêm admin nhận email:** thăng tài khoản lên admin/super_admin ở trang Tài khoản. Không cần sửa `.env`.
- **Thêm người nhận Zalo:** người đó là admin, tự gắn ở mục "Nhận cảnh báo Zalo" (mã dùng một lần). Muốn thêm một chat cố định không gắn tài khoản: thêm id vào `ALERT_ZALO_CHAT_IDS` rồi restart (cần người quản trị máy chủ).
- **Bớt:** hạ vai trò hoặc khoá tài khoản (email và Zalo dừng ngay). Mục đến từ `.env` thì phải xoá khỏi `.env` rồi restart.

## Giới hạn đã biết

- Script watchdog (Go chết, web sập, đĩa đầy) chỉ đọc `ADMIN_EMAILS` cho email, và `ALERT_ZALO_CHAT_IDS` cộng Zalo đã gắn trong DB cho Zalo. Admin chỉ có trong DB không nhận **email** khi Go chết (Go không còn chạy để đọc DB cho nó).
- Kênh email gửi tối đa khoảng 10 người trong hạn của kênh; nhiều hơn thì người cuối có thể bị cắt (có log).

Mỗi dòng trả thêm `is_me: true` khi là của người đang gọi (email trùng email tài khoản, hoặc chat Zalo họ đã gắn). Không có `is_me` thì là người khác. Chat id vẫn che, không lộ.
