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
| Việc | Cách |
|---|---|
| Sự cố cần báo | bảng bị từ chối; Next mất kết nối hoặc giữ bảng cũ quá 1 phút; Go không trả lời |
| Ai gửi | Go gửi khi Go còn sống (email dùng SMTP sẵn có). Go chết thì một kiểm tra riêng trên server gửi |
| Zalo | Zalo Bot API `sendMessage` ([tài liệu](https://bot.zapps.me/docs/apis/sendMessage/)): cần tạo bot, token, `chat_id` (lấy bằng cách nhắn cho bot) |
| Chống spam | báo khi bắt đầu hỏng và khi hồi phục, không lặp. Zalo có hạn mức tin hằng tháng, tài liệu đã đọc không ghi con số |

## Kiểm soát
| Công cụ | Nội dung |
|---|---|
| Trang `/admin/routing` | phiên bản đang chạy, nạp lúc nào, số live/redirect/gone, lần từ chối gần nhất |
| Ô "kiểm URL" | gõ đường dẫn, trả kết quả và **lý do** (luật nào, dòng nào) |
| Header `x-elc-route` | quyết định và phiên bản, để xem bằng curl |
| Log, bộ đếm | số 308, 410; đường dẫn 410 nhiều nhất |
| Cảnh báo | bảng cũ quá 1 phút, bảng bị từ chối (cùng elc-go#9) |
| Lịch sử, khôi phục redirect | ai đổi gì, quay lại bản trước. Làm sau cùng |
| Nháp rồi mới đưa lên (kiểu Vercel) | có, làm cùng lịch sử |

## Chuyển đổi không gián đoạn
1. Next chạy router ở chế độ chỉ ghi log, nginx vẫn quyết.
2. So toàn bộ URL đã biết (`scripts/url-inventory`) và đường dẫn trong log: hai bên phải trùng, trừ khác biệt đã ghi.
3. Bật router trong Next; nginx bỏ luật 308, 410 (giữ luật `/` cuối chung). Quay lại = trả file nginx cũ.
4. Chạy yên một tuần rồi mới xoá `live.py`, timer.

## Kiểm chứng
- Test bảng quyết định cho từng luật.
- Test trên bản build standalone: bộ nhớ còn dùng chung, Go chết, khởi động lại.
- Thử thêm: cluster 2 tiến trình, Go treo, tải đồng thời.

## Để người làm quyết
Định dạng JSON của bảng, chỗ lưu file trên đĩa, giao diện trang admin.
