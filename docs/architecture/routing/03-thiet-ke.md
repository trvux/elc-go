# Thiết kế: định tuyến trong Next, có kiểm soát

Trạng thái: **đã duyệt 2026-12-06**, sửa theo `02-adr-0003-...` cùng ngày. Dữ liệu: `01-du-lieu.md`. Quyết định: `02-adr-0001-...`, `02-adr-0002-...`.

## Mục đích
Nhìn vào là biết URL nào đi đâu và vì sao; đổi là lan ngay; hỏng thì không làm chết trang đang sống.

## Mục tiêu / Không làm
- Đạt: bỏ `live.py`, timer, file map; đổi lan trong vài giây; có trang kiểm soát.
- Không làm đợt này: cache trang, tăng tốc dựng trang, đổi cấu trúc URL, luật Cloudflare.
- Thất bại nếu: trang đang sống bị 410, hoặc hành vi 301/308/404/410 khác mô tả ở đây mà không ai quyết.

## Tổng quan
```mermaid
flowchart TD
  subgraph QUYET["Control plane"]
    AD[Admin] --> GO[Go] --> U[(urls, trigger)]
    U -- NOTIFY --> API["Go: GET /routing-stream"]
  end
  subgraph CHAY["Data plane"]
    CF[Cloudflare] --> NG[nginx: TLS, www, http, / cuối] --> PX[Next Proxy]
    PX --> M[(bảng trong bộ nhớ)]
    PX --> OUT{308, 410, đi tiếp}
  end
  API -- đẩy khi đổi --> M
  M --> D[(bản lưu trên đĩa)]
```

## Mô hình đã chốt
| Phần | Cơ chế |
|---|---|
| Nguồn sự thật | một bảng `urls` trong Postgres (thay cả `slug_registry`) |
| Trang tĩnh | lấy từ manifest bản build, không ghi vào `urls` |
| Báo đổi | trigger, `NOTIFY` |
| Phát bảng | Go đẩy toàn bộ bảng qua kết nối giữ lâu, có nhịp |
| Tra | bộ nhớ trong Next Proxy |
| Dự phòng | bản lưu đĩa; không có bảng thì cho đi tiếp |
| Chặn bảng xấu | sai định dạng, hoặc một đường dẫn redirect tới hai đích, thì từ chối (ADR 0003, "Sửa đổi: đường dẫn trùng") |
| Kiểm soát | trang trạng thái, kiểm URL, header, log, cảnh báo, nháp, phiên bản |

Đã chốt thêm: trang tự tra loại và ID từ `urls` theo đường dẫn; đường dẫn duy nhất do database chặn (ADR 0002). Bắt buộc tuân theo: mục "Định tuyến URL" trong `CLAUDE.md` của hai repo.

## Quyết định cho một request
1. Trang tĩnh, file `public/`, route metadata (lấy từ bản build) và đường dẫn hạ tầng: đi tiếp.
2. Redirect trong bảng: 308 (đã gộp chuỗi, bỏ vòng và đích chết, giữ query).
3. Dòng `gone`, hoặc `draft` còn `keep_gone`: 410; client xin Markdown thì 410 Markdown.
4. Mẫu dò quét: 404 ngắn, không dựng trang.
5. Còn lại: đi tiếp, Next trả 404.

Khoá tra: giải mã `%XX` theo từng đoạn (không giải `%2F`), chuẩn NFC, bỏ `/` cuối và query; `.md` tra theo trang gốc.

## Đổi route trong code (thư mục `app/`)
Trang tĩnh và đường dẫn hạ tầng **không khai tay**: lấy từ manifest của bản build. Trong CI có test:
- mọi trang tĩnh trong `app/` đều đi qua được router, và trang tĩnh bị mất phải có redirect hoặc `gone` (ADR 0003 mục 5);
- mỗi tiền tố trong trigger SQL (`/san-pham/`, `/tin-tuc/`...) có route `[slug]` tương ứng.

Đổi tên thư mục `[slug]` thì phải kèm migration đổi tiền tố và sinh redirect cho URL cũ; test trên chặn deploy nếu quên.

## Nháp rồi mới đưa lên
Redirect sửa tay vào **nháp**, xem trước kết quả, bấm đưa lên; mỗi lần đưa lên là một phiên bản, khôi phục được. Redirect tự sinh do đổi slug có hiệu lực ngay.

Đã làm ở 1.7 (elc-temp#70), migration `000009_redirect_drafts_versions`, mã `internal/redirect/application/release.go`:
- **Nháp chung** cả nhóm, bảng `redirect_drafts`, một dòng mỗi đường dẫn. `POST/PUT/DELETE /admin/redirects` chỉ ghi nháp; `urls` không đổi.
- **Đưa lên** (`POST /admin/redirects/draft/publish`): một transaction, khoá advisory, áp từng dòng nháp qua đúng luật cũ (không chuỗi, không vòng, trỏ lại), một dòng lỗi thì huỷ cả lần. Thành phiên bản số tiếp theo (`redirect_versions`, không nhảy số).
- **Xem trước** (`.../draft/preview`): chạy y hệt rồi rollback, trả các thay đổi sẽ xảy ra.
- **Lịch sử**: trigger trên `redirects` ghi `redirect_history` (trước, sau, ai, phiên bản) cho mọi đường ghi. Không qua đưa lên thì người là `auto:slug` (trigger đổi slug) hoặc `sql`.
- **Khôi phục phiên bản N** (`POST .../versions/{n}/restore`): các đường dẫn mà phiên bản sau N đã đổi được đưa về trạng thái lúc N, vào nháp, rồi đưa lên như thường. Redirect không phiên bản nào đụng tới sau N để nguyên. Đường dẫn có redirect tự sinh do đổi slug sau N thì **không khôi phục** (URL cũ phải giữ redirect), chỉ cảnh báo; bị sửa bằng SQL sau N thì khôi phục kèm cảnh báo. Nháp phải trống mới khôi phục được.
- **Khoá**: sửa nháp, khôi phục và đưa lên cùng một khoá advisory, nên nháp lưu trong lúc đang đưa lên không bị mất. Trigger đổi slug lấy phía chia sẻ của khoá này: đổi slug đợi lần đưa lên đang chạy (vài mili giây), để mốc lịch sử của phiên bản chính xác.
- **Quyền**: sửa nháp, xem trước cần `content:write`; đưa lên và khôi phục cần `content:delete` (vì có thể xoá redirect), như `DELETE /admin/redirects/{id}`.

## Khi hỏng
| Hỏng | Xử lý |
|---|---|
| Go chết | dùng bản trong bộ nhớ, không hết hạn; tự nối lại |
| Kết nối treo | **bắt buộc**: Go gửi nhịp định kỳ, Next nối lại khi im quá 3 nhịp (đã thử) |
| Next khởi động lại, Go chết | nạp bản lưu trên đĩa |
| Không có cả hai | cho mọi URL đi tiếp, báo động. **Không bao giờ 410 khi chưa có bảng** |
| Bảng mới sai định dạng, hoặc một đường dẫn redirect tới hai đích | từ chối, giữ bản cũ, báo động |
| Router có lỗi | công tắc `ROUTING=off`: đi tiếp hết; trang nội dung vẫn dựng được vì không cần router |

308 trả `Cache-Control: public, max-age=300`: redirect sai sống tối đa 5 phút. 410 trả `no-store` như nay. 404 không được cache dài.

## Cảnh báo: email và Zalo
Mã: `internal/platform/alert` (Tracker, Notifier, kênh Zalo và Email), `internal/redirect/application/routing_health.go`, `deploy/alert-watchdog.sh`. Kế hoạch và quyết định: `plans/routing/12-ke-hoach-1.10.md`.

| Việc | Cách |
|---|---|
| Sự cố cần báo | ba loại, mỗi loại phải kéo dài **liền 60 giây** mới báo: `routing.next_missing` (không web nào nghe stream), `routing.next_stale` (có web giữ bảng cũ hơn bảng hiện tại), `routing.go_read` (Go không đọc được bảng từ database); và Go chết (xem dưới) |
| Cách Go biết | theo sự kiện, không ticker: mỗi điều kiện có một `time.AfterFunc` 60 giây, huỷ khi điều kiện hết. Web nối `/routing-stream?have=<version>` (12 ký tự hex; chuỗi khác coi như không biết). "Đang giữ" nghĩa là Go đã gửi bảng `v` và nhịp tim sau đó (10 giây) ghi thành công. Web từ chối một bảng sẽ ngắt kết nối và nối lại với bản cũ (khi elc-temp#89 đã deploy), nên cũng bị báo là `next_stale` |
| Ai gửi | Go khi còn sống, qua Zalo và email (SMTP sẵn có). Go chết thì `deploy/alert-watchdog.sh` trên máy chủ, nghe `docker events` của container `elc-go`, báo sau 60 giây không `healthy` |
| Người nhận | Zalo: các `chat_id` trong secret `ALERT_ZALO_CHAT_IDS` cộng `chat_id` của `admin`/`super_admin` còn `active` đã tự gắn Zalo (bảng `zalo_recipients`, đọc lúc gửi; database lỗi hoặc chậm thì dùng danh sách tốt gần nhất, được nạp một lần nền lúc Go khởi động nên khởi động lại giữa sự cố vẫn có danh sách; token: `ZALO_BOT_TOKEN`, có token là kênh bật dù `ALERT_ZALO_CHAT_IDS` trống). Email: mọi tài khoản `admin` và `super_admin` trong `ADMIN_EMAILS`. Kênh thiếu cấu hình bị tắt, Go ghi một dòng cảnh báo lúc khởi động |
| Zalo | Zalo Bot API `sendMessage` ([tài liệu](https://bot.zapps.me/docs/apis/sendMessage/)): `chat_id`, `text` 1 đến 2000 ký tự. Gói miễn phí: 3.000 tin mỗi tháng, 50 người mỗi bot (đọc 2026-12-06) |
| Chống spam | một tin khi hỏng, một tin khi hồi phục (sau khi ổn định 60 giây). Cùng một sự cố không báo lại. Chập chờn: tối đa 3 lần mở sự cố mỗi giờ cho mỗi loại, lần thứ ba kèm câu giải thích, các lần sau im cho tới khi hết giờ. Go khởi động lại giữa sự cố thì báo lại một lần, kèm câu "Go vừa khởi động lại" |
| Tắt Go khi deploy | không phải sự cố: Go huỷ các hẹn giờ đang chờ khi tắt; watchdog không báo nếu `die`, `start`, `healthy` xảy ra trong 60 giây |
| Gửi lỗi | mỗi kênh gửi song song và không chặn nhau. Email: mỗi người nhận có hạn riêng 25 giây (`emailRecipientTimeout`), gửi lần lượt, hạn cả kênh = số người × 25 giây + 5 giây đệm (trong sự cố email, tin có thể đến chậm tới số người × 25 giây). Trần SMTP 30 giây chỉ cho thư cảnh báo (`SendText`); mail đăng nhập giữ trần 10 giây; một người chậm hoặc lỗi chỉ làm hỏng thư của người đó. Không thử lại tự động (thư cắt sau DATA có thể đã đến, thử lại sẽ trùng). Zalo: mỗi chat có hạn riêng 5 giây (`zaloRecipientTimeout`), gửi lần lượt, hạn cả kênh = 50 chat (mức tối đa của bot) × 5 giây + 5 giây đệm; danh sách người nhận động đọc có hạn riêng 2 giây (database treo không làm mất chat cố định), một kênh lỗi không chặn kênh kia; lỗi chỉ ghi log, không chứa token hay chat_id đầy đủ |

## Kiểm soát
| Công cụ | Nội dung |
|---|---|
| Trang `/admin/routing` | phiên bản đang chạy, nạp lúc nào, số live/redirect/gone, lần từ chối gần nhất |
| Ô "kiểm URL" | gõ đường dẫn, trả kết quả và **lý do** (luật nào, dòng nào) |
| Header `x-elc-route` | quyết định và phiên bản, để xem bằng curl |
| Log, bộ đếm | số 308, 410; đường dẫn 410 nhiều nhất |
| Cảnh báo | bảng cũ quá 1 phút, bảng bị từ chối (qua `next_stale`), Go chết (xem mục Cảnh báo) |
| Lịch sử, khôi phục redirect | ai đổi gì, quay lại bản trước (1.7) |
| Nháp rồi mới đưa lên (kiểu Vercel) | có (1.7), xem mục "Nháp rồi mới đưa lên" |

## Chuyển đổi không gián đoạn
1. Next chạy router ở chế độ chỉ ghi log, nginx vẫn quyết.
2. So toàn bộ URL đã biết (`scripts/url-inventory`) và đường dẫn trong log: hai bên phải trùng, trừ khác biệt đã ghi.
3. Bật router trong Next; nginx bỏ luật 308, 410 (giữ luật `/` cuối chung). Quay lại = trả file nginx cũ.
4. Chạy yên một tuần rồi mới xoá `live.py`, timer. (Chủ dự án bỏ hạn một tuần ngày 08/12/2026; thay bằng ma trận 0 lệch trước và sau, elc-temp#69.)

## Kiểm chứng
- Test bảng quyết định cho từng luật.
- Test trên bản build standalone: bộ nhớ còn dùng chung, Go chết, khởi động lại.
- Thử thêm: cluster 2 tiến trình, Go treo, tải đồng thời.

## Để người làm quyết
Định dạng JSON của bảng, chỗ lưu file trên đĩa, giao diện trang admin.
