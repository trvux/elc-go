# Cảnh báo "Go chết" (watchdog)

Ai nhận cảnh báo nói chung: xem `docs/alerts.md`.

Go không thể tự báo khi nó chết, nên việc này chạy trên máy chủ, ngoài Go. `alert-watchdog.sh` nghe sự kiện Docker của container `elc-go` (không cron, không timer định kỳ). Container `unhealthy` hoặc mất liền 60 giây thì gửi một tin Zalo (tới `ALERT_ZALO_CHAT_IDS`) và một email (tới mọi `admin` và `super_admin` trong `ADMIN_EMAILS`, qua SMTP của `.env`). Có lại `healthy` thì gửi một tin hồi phục. Deploy bình thường (`die`, `start`, `healthy` trong 60 giây) không báo gì. Nếu chính luồng sự kiện đứt thì gửi tin "mất theo dõi Go" rồi thoát lỗi để systemd chạy lại.

Script đọc `/var/www/elc-go/.env`, không in token hay mật khẩu, và đưa chúng cho `curl` qua stdin chứ không qua tham số dòng lệnh. Trạng thái "đã báo" lưu ở `/var/lib/elc-alert-watchdog/state` để chạy lại dịch vụ không báo trùng.

## Cài một lần (chủ dự án bảo mới làm; cần root)

1. Bảo đảm repo trên máy chủ có thư mục `deploy/` (cùng chỗ với `internal/`): `ls /var/www/elc-go/deploy/alert-watchdog.sh`, rồi `chmod +x` nó.
2. `sudo cp /var/www/elc-go/deploy/elc-alert-watchdog.service /etc/systemd/system/`
3. `sudo systemctl daemon-reload && sudo systemctl enable --now elc-alert-watchdog`
4. Xem `systemctl status elc-alert-watchdog` (phải `active (running)`) và `journalctl -u elc-alert-watchdog -n 20`.

## Thử thật (ngoài giờ cao điểm, báo trước cho mọi người)

1. `docker stop elc-go`: sau khoảng 60 giây phải có một tin Zalo và một email "không trả lời".
2. `docker compose up -d` (hoặc `docker start elc-go`): khi `healthy` phải có một tin "đã hoạt động lại".
3. Chỉ định dạng sự kiện `health_status: unhealthy` là chưa kiểm trên Docker 29.3.0 của máy chủ (xem `plans/routing/12-ke-hoach-1.10.md`, Task 6). Để kiểm mà không đụng production, chạy một container tạm có health check luôn hỏng với tên khác và xem `docker events --filter container=<tên>`.

## Test của script

`bash deploy/alert-watchdog.test.sh` (khoảng 50 giây, không cần mạng hay Docker): dùng `docker` và `curl` giả. Chạy được trên bash 3.2 của macOS và bash của máy chủ.

## Giới hạn

- Chỉ theo dõi container `elc-go`; đổi tên bằng biến `CONTAINER`.
- SMTP cổng 465 dùng `smtps://`, cổng khác dùng STARTTLS (`--ssl-reqd`).
- Chưa kiểm gửi Zalo và email thật từ script này.
