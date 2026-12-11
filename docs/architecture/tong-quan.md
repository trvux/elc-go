# Kiến trúc tổng quan

Trạng thái: **bản nháp chờ chủ dự án duyệt** (elc-go#23). Mọi điều dưới đây lấy từ code, `docker-compose.yml`, `deploy.yml` và các tài liệu có sẵn; chỗ chưa tự kiểm được ghi ở mục "Chưa kiểm". Đi sâu từng mảng: `routing/` (định tuyến URL), `../alerts.md` (cảnh báo), `../product-workflow.md` (duyệt sản phẩm), `../backup-restore.md` (sao lưu).

## 1. Bài toán

ELC bán và lắp đặt điện máy (máy lạnh, thông gió...) cho khách có dự án và hộ gia đình. Hệ thống phải làm được ba việc:

1. **Cho khách tìm và hiểu sản phẩm, dịch vụ, dự án** trên web công khai, tìm được qua Google và AI.
2. **Nhận hồ sơ của khách** (hạng mục, bản vẽ, địa chỉ) và báo ngay cho nhân viên.
3. **Cho nhân viên quản lý nội dung và hồ sơ** ở trang quản trị, có phân quyền và duyệt trước khi sản phẩm hiện ra.

Một người làm hết, traffic thấp, nên ưu tiên đơn giản và dễ vận hành: một máy chủ, một cơ sở dữ liệu, không hàng đợi hay dịch vụ ngầm.

## 2. Ngữ cảnh (C1): ai và hệ thống nào nói chuyện với nhau

```mermaid
flowchart LR
  KH[Khách: trình duyệt, Google, AI chat] --> ELC
  NV[Nhân viên, admin] --> ELC
  subgraph ELC["Hệ thống ELC"]
    WEB[Web: Next.js]
    API[API: Go]
  end
  WEB <--> API
  API --> R2[(Cloudflare R2: ảnh, file khách)]
  API --> SMTP[SMTP: thư đăng nhập, cảnh báo]
  API --> ZALO[Zalo Bot: cảnh báo, báo hồ sơ mới]
  API --> GA4[GA4: sự kiện chuyển đổi]
  NV -. đăng nhập .-> GG[Google OAuth]
  API -.-> GG
```

| Bên ngoài | Dùng để | Nằm ở |
|---|---|---|
| Google OAuth | nhân viên đăng nhập (kèm đường thư magic link) | `internal/auth` |
| Cloudflare R2 | ảnh công khai; file khách gửi (bản vẽ, ảnh công trình) ở bucket **riêng**, nhân viên xem bằng link ký | `internal/upload` |
| SMTP | thư đăng nhập, cảnh báo hệ thống, báo hồ sơ mới | `internal/auth`, `internal/platform/alert` |
| Zalo Bot | cảnh báo hệ thống, báo hồ sơ mới; admin tự gắn Zalo bằng mã dùng một lần | `internal/platform/zalobot`, `internal/platform/alert` |
| GA4 (Measurement Protocol) | gửi sự kiện chuyển đổi khi có hồ sơ | `internal/adsconversion` |

## 3. Container (C2): chạy ở đâu

Một máy chủ VPS. Hai ứng dụng và một cơ sở dữ liệu:

```mermaid
flowchart TD
  CF[Cloudflare] --> NG[nginx: TLS, www, dấu / cuối]
  subgraph VPS
    NG --> NX["Web: Next.js (repo elc-temp, pm2)"]
    NX -- "GO_API_URL=localhost:8090" --> GO["API: Go (repo elc-go, Docker 'elc-go')"]
    GO --> PG[("Postgres 17 (Docker 'elc-postgres', volume pgdata)")]
    WD["alert-watchdog (systemd, ngoài Go)"] -. nghe Docker events .-> GO
  end
```

- **API Go** (repo này): một binary (`cmd/server`), chi + pgx, cổng 8090 **chỉ mở trên loopback** (`127.0.0.1:8090`); chỉ Next trên cùng máy gọi được. Container `elc-go`.
- **Web Next.js** (repo `elc-temp`): trang công khai và trang quản trị, chạy bằng pm2, gọi API Go qua `GO_API_URL`. Bộ định tuyến URL nằm trong Next (Proxy) và nhận bảng từ Go qua luồng `/routing-stream` (xem `routing/`).
- **Postgres**: không mở cổng ra ngoài mạng Docker. Một database `elc` cho mọi module.
- **nginx** chỉ chuẩn hoá `/` cuối và www; luật URL không nằm ở nginx.
- **Redis**: chỉ có trong `docker-compose.override.yml` cho máy dev; production và code Go hiện không dùng.
- **Watchdog** (`deploy/alert-watchdog.sh`): chạy trên máy chủ ngoài Go, vì Go chết thì không tự báo được.

## 4. Phân vùng trong API Go

Code chia theo **module nghiệp vụ** (`internal/<module>`), mỗi module có bốn lớp: `domain` (luật nghiệp vụ, không biết ai), `application` (use case), `infrastructure` (Postgres, dịch vụ ngoài), `presentation` (HTTP). Phụ thuộc đi một chiều vào trong. `internal/platform/*` là phần dùng chung (lỗi, HTTP, ghi log, cảnh báo, giới hạn tần suất...) và **không import module nghiệp vụ**; cái cần từ module (vd. quy tắc vai trò nhận cảnh báo) được truyền vào từ `cmd/server/main.go`, nơi duy nhất ráp mọi thứ.

| Vùng (label) | Module |
|---|---|
| `area:catalog` | product, brand, category, group, attribute, project-type |
| `area:content` | news, page, hp-page, faq, contact, branch, service, project, review, contentvar |
| `area:leads` | inquiry, event, adsconversion, recently-viewed |
| `area:seo` | redirect (bảng `urls`, sitemap, luồng định tuyến) |
| `area:auth` | auth (đăng nhập, vai trò, liên kết Zalo) |
| `area:platform` | platform, upload, settings |

(Bảng đầy đủ và quy ước label: `CONTRIBUTING.md`.)

**Cơ sở dữ liệu.** Mỗi module có thư mục `migrations/` riêng và bảng theo dõi riêng `schema_migrations_<module>`. Migration có khoá ngoại chéo module, nên thứ tự áp nằm ở `scripts/migrate-order.txt` (`attribute` và `product` phụ thuộc vòng nên tách đôi). Một lệnh `make migrate-up-all` dựng được schema trên database trống, CI kiểm việc đó.

**Vai trò.** `super_admin` > `admin` > `user` (nhân viên làm nội dung) > `member` (ai đăng nhập cũng có, không quyền quản trị). Quy tắc nằm ở `internal/auth/domain/permission.go`.

## 5. Ba luồng chính

**Đổi nội dung thì URL đúng ngay.** Admin sửa trong Go → trigger ghi bảng `urls` → `NOTIFY` → Go đẩy bảng mới qua `/routing-stream` → Next giữ trong bộ nhớ và quyết 308/410/404. Bảng `urls` là nguồn sự thật duy nhất; hỏng thì dùng bản cuối, không làm chết trang đang sống. Chi tiết: `routing/03-thiet-ke.md`.

**Khách gửi hồ sơ.** Form trên web → API Go lưu `inquiries` (file đính kèm vào R2 bucket riêng) → hàng đợi trong database; bộ báo hồ sơ mới (chạy nền, 15 giây một lần, khởi động lại không mất) gửi Zalo cho nhân viên, thêm email cho admin chưa gắn Zalo, và báo cảnh báo hệ thống khi Zalo của một người liên tục lỗi → gửi sự kiện sang GA4.

**Cảnh báo hệ thống.** Go tự báo khi định tuyến hỏng (Next không nghe, Next giữ bảng cũ, Go không đọc được bảng); watchdog báo khi chính Go chết. Người nhận do `domain.CanReceiveAlerts` quyết; xem ai đang nhận ở `GET /admin/alerts/recipients`. Chi tiết: `../alerts.md`.

**Sản phẩm chờ duyệt.** Nhân viên sửa sản phẩm đang hiện thì bản sửa nằm ở `product_revisions` chờ quản trị duyệt (chỉ khi giao diện mới gửi header `X-ELC-Review`). Chi tiết: `../product-workflow.md`.

## 6. Triển khai và vận hành

- **Merge vào `main` là deploy** (trừ PR chỉ đổi `.md` và `docs/`): GitHub Actions kiểm commit đến từ PR đã merge, `go build/vet/test`, rồi rsync lên VPS, ghi `.env` từ secret, chạy `scripts/migrate-all.sh` **trước khi** thay container, rồi khởi động lại.
- **CI**: `go test ./...`, và job `integration` dựng database trống bằng `make migrate-up-all` rồi chạy test tag `integration`.
- **Sao lưu**: cron 03:00 trên VPS, `pg_dump` giữ 30 ngày, bản thứ hai ở R2 (`../backup-restore.md`). `scripts/sync-dev-db-from-prod.sh` chỉ làm mới DB dev từ prod, không phải sao lưu.
- **Làm giao diện mới**: giao diện mới (elc-temp) chạy song song bản cũ sau công tắc theo người dùng; API đổi hành vi phải tương thích ngược (`CONTRIBUTING.md`).

## 7. Giới hạn đã biết

- Một máy chủ, một database: không dự phòng nóng; khôi phục bằng bản sao lưu.
- Watchdog (Go chết) chỉ đọc `ADMIN_EMAILS` cho email, không đọc database.
- Cảnh báo web (Next) sập và đĩa đầy do watchdog đảm nhiệm (`deploy/alert-watchdog.md`); chưa theo dõi RAM, CPU, Postgres riêng.
- Bảng `urls` và router là nguồn duy nhất của URL; không thêm luật URL ở nginx hay code khác (`routing/`).

## Đã kiểm trên máy chủ (12/12/2026, lệnh chỉ đọc)

- Cloudflare đứng trước nginx: có `/etc/nginx/conf.d/cloudflare-realip.conf` (lấy IP thật khách từ Cloudflare).
- nginx 1.24 nghe 80 và 443, chuyển `dienmayelc.com.vn` (và www) tới `localhost:3000`.
- Next chạy bằng pm2, tiến trình `elc-tem` (thư mục `/var/www/elc-tem`), nghe `127.0.0.1:3000`.
- API Go: container `elc-go` nghe `127.0.0.1:8090`; Postgres nằm trong container `elc-postgres`, không mở cổng ra ngoài.
- Không có container Redis trên production.
- Watchdog `elc-alert-watchdog` đã cài và `active` + `enabled`.
- Cron sao lưu 03:00 có thật.

Mỗi lần merge code vào `main` là deploy: thực tế đúng như `CONTRIBUTING.md` mô tả (mọi lần chạy `deploy.yml` hôm nay đều thành công).
