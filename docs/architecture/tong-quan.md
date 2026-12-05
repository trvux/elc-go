# Kiến trúc ELC: tổng quan

Nguồn kiểm: code trên `main`, cấu hình đọc trên server ngày 2026-12-05. Mục tiêu do chủ dự án xác nhận. Cloudflare và Google chưa xem.

## 1. Bài toán

ELC là nhà thầu điều hoà và thông gió làm trọn từ khảo sát tới thi công. Hai dòng tiền đều cần: **bán lẻ** máy và thiết bị (ngắn hạn), **dự án công trình** (trung và dài hạn). Khách: chủ nhà, kiến trúc sư, người đại diện công trình, người mua lẻ.

Hệ thống phải, theo thứ tự:

1. Thu được yêu cầu tư vấn về **một chỗ** và đo được nguồn, kết quả.
2. Được tìm thấy (Google, công cụ trả lời bằng AI). Lượng truy cập khoảng 1.000 mỗi ngày, còn thấp.
3. Tạo lòng tin bằng dự án thật và thông số đúng.
4. Cho nhân viên tự quản nội dung, sau này dùng AI qua CLI và MCP.

Ngoài phạm vi: thanh toán online, kho, kế toán, quản lý tiến độ thi công.

## 2. C1: Toàn cảnh

```mermaid
flowchart LR
  khach([Khách]) --> elc[Hệ thống ELC]
  nv([Nhân viên]) --> elc
  khach -. gọi, nhắn trực tiếp: hệ thống không ghi được .-> kenh[Zalo, Messenger, hotline]
  kenh --> nv
  google[Google: tìm kiếm, đăng nhập, GA4] <--> elc
  cf[Cloudflare] --- elc
  elc --> r2[Cloudflare R2: ảnh, file, backup]
  elc --> smtp[Máy chủ email]
  elc --> indexnow[IndexNow]
```

## 3. C2: Các khối đang chạy

```mermaid
flowchart TB
  cf[Cloudflare] --> nginx
  subgraph vps[Một VPS]
    nginx[nginx: chuyển hướng, 410] --> next[Next.js, PM2: website và admin]
    next --> go[Go API, Docker]
    go --> pg[(Postgres, Docker)]
    timer[timer 2 phút: live.py] -->|đọc slug, redirects| pg
    timer -->|sinh cấu hình, reload| nginx
    cron[cron 3 giờ sáng: backup] --> pg
  end
  go --> r2[R2]
  cron --> r2
  gha[GitHub Actions] -->|deploy| vps
  ngoai[Script ngoài repo: seo-harness, ads-api] -.->|seo-harness ghi qua SSH| pg
```

| Khối | Làm gì | Mã nguồn |
|---|---|---|
| nginx | HTTPS, chuyển hướng, trả 410, chuyển tiếp vào Next | file site trên server; phần sinh tự động từ `elc-temp/scripts/nginx-live/` |
| Next.js | Website công khai và trang admin | `elc-temp` |
| Go API | Nghiệp vụ, phân quyền, tải file | `elc-go` |
| Postgres | Dữ liệu; có trigger tự ghi slug và redirect | migration trong `elc-go/internal/*/migrations` |
| timer | Mỗi 2 phút dựng lại danh sách URL sống và redirect | `live.py`, **chép tay** lên server, không theo deploy |
| cron | Backup database lên R2 | `elc-go/scripts/backup-postgres.sh` |

### Một URL đi qua đâu

nginx xét theo thứ tự: bỏ `www` và dấu `/` cuối (301) → redirect trong bảng (308) → bản Markdown đã gỡ → URL có chữ hoa (410) → không nằm trong danh sách sống (410) → Next.js. Next còn khai báo redirect riêng trong `next.config.ts`.

## 4. Phân vùng

| Vùng | Gồm | Mục tiêu phục vụ |
|---|---|---|
| `leads` | inquiry, event, adsconversion, recently-viewed | 1 |
| `seo` | redirect, slug-registry, sitemap, nginx, llms.txt | 2 |
| `content` | news, page, hp-page, faq, contact, branch, service, project, review, contentvar | 2, 3 |
| `catalog` | product, brand, category, group, attribute, project-type | 2, 3 |
| `auth` | auth, admin-users | 4 |
| `platform` | platform, upload, settings, dashboard | nền |
| `ops` | CI, deploy, VPS, quy trình | nền |
| `ui` | design system, component dùng chung | 3 |

Chủ đề xuyên vùng: **đường dẫn** (Google → Cloudflare → nginx → Next → Go, database, script) và **dữ liệu** (schema, migration, script).

## 5. Đã thấy lệch, chưa phân tích

- Nhiều tầng cùng quyết định một URL (nginx, bảng redirect, `next.config.ts`).
- Database trống không dựng được từ migration (#19).
- Có thứ ghi vào hệ thống mà không qua review: `seo-harness` (ngoài git), `live.py` chép tay.
- Lead qua Zalo, Messenger, điện thoại không vào hệ thống.

## 6. Tiếp theo

ERD toàn hệ thống và các luồng xuyên hệ thống, rồi đi sâu từng vùng: đường dẫn, dữ liệu, sau đó phần còn lại.
