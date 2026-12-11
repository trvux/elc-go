# MCP cho tin tức: cầu nối LLM cho nhân viên ELC (bản đầu)

Status: Chờ duyệt (2026-12-04). Chưa có code.

## Mục đích

Nhân viên dùng LLM để tìm, đọc, soạn và sửa tin tức ELC mà không phải copy dán.
Đây là phần rẻ nhất, dùng để đo token, số lượt gọi và tỷ lệ lỗi trước khi làm sản phẩm.

## Phạm vi

Làm:
- 3 tool: `search`, `get`, `propose_change`. Chỉ có `type: "news"`.
- Tạo bài nháp, sửa bài **đang là nháp**.
- Chạy trên máy dev, DB dev.

Không làm:
- Xuất bản, gỡ bài, xoá, khôi phục. Người làm trên trang admin.
- Sửa bài đang xuất bản. Upload ảnh.
- `describe`, `commit`. Làm khi cần sửa bài đang live (xem "Sau bản đầu").
- Đưa lên VPS, đăng nhập cho nhân viên.
- Sản phẩm, dự án.

Không được xảy ra: LLM làm thay đổi gì đó trên web công khai; sửa một đoạn làm mất ảnh, bảng hay khối khác.

## Cách làm

| Cách | Được | Mất |
|---|---|---|
| A. MCP gọi CLI gọi API | Dùng chung lệnh với dev | Thừa một lớp, phải viết CLI trước |
| **B. MCP nằm trong `elc-go`** (chọn) | Gọi thẳng use case `news/application`, ít lớp | Deploy chung với backend |
| C. MCP là service riêng | Lỗi không lan sang backend web | Thêm service và xác thực giữa hai bên |

Code mới ở `internal/mcp`. Endpoint Streamable HTTP `/mcp`, chỉ bật khi có biến môi trường `MCP_DEV_TOKEN`, request phải gửi token đó. Không bật trên prod.
Thư viện đề xuất: `modelcontextprotocol/go-sdk` (chưa thử với dự án này).

## Tool

### search(type, query?, status?, limit=10)
- `status`: `draft` | `published` | `all` (mặc định). Không trả bài đã xoá.
- Trả `total` và mỗi dòng: `id, title, slug, status, excerpt, updated_at, match`.
- `match`: `exact` khi `query` là id, slug hoặc URL bài; còn lại `fuzzy`. Không trả nội dung bài.

### get(type, ids[], include?)
- Luôn trả: `id, title, slug, status, excerpt, category_id, updated_at` và `not_included`.
- `include`: `article`, `seo` (meta_title, meta_description), `images`. Tối đa 5 id.
- `article` là danh sách khối: `{index, kind, markdown}`.

### propose_change(type, id?, expected_updated_at?, fields?, block_ops?)
- Không có `id`: tạo nháp. Cần `title`; `slug` server sinh nếu bỏ trống, trùng thì báo lỗi.
- Có `id`: bắt buộc `expected_updated_at`; lệch với DB thì từ chối, LLM phải đọc lại.
- `fields`: `title, slug, excerpt, meta_title, meta_description, category_id`. Trường không gửi giữ nguyên.
- `block_ops`: `replace(index, markdown)`, `insert_after(index, markdown)`, `delete(index)`. `index` theo bản đã đọc.
- Từ chối nếu bài đang xuất bản, đã xoá, hoặc có `is_published` trong yêu cầu. Bài mới luôn `is_published=false`.
- Ghi ngay vào nháp, trả phần khác biệt và link admin để xem.

Lỗi trả về phải nói trường nào sai và sửa thế nào.

## Chuyển đổi nội dung (server làm, không phải LLM)

- Nội dung lưu dạng JSON của trình soạn thảo. Một khối = một phần tử cấp cao nhất.
- Hỗ trợ hai chiều: đoạn văn, tiêu đề, danh sách, đậm, nghiêng, link.
- Khối khác (ảnh, bảng, đường kẻ, nút lạ) hoặc khối có thuộc tính Markdown không giữ được: `kind: "locked"`, Markdown chỉ để đọc; `replace` và `delete` bị từ chối.
- Khối không bị `block_ops` đụng tới giữ nguyên JSON gốc.
- Markdown đầu vào có cú pháp ngoài danh sách trên thì báo lỗi, không lặng lẽ bỏ.

## Ghi đè và nhật ký

- Kiểm `expected_updated_at` ngay trong câu `UPDATE` (`WHERE id AND updated_at`), không đọc rồi so riêng.
- Bảng `mcp_audit`: thời điểm, người (bản dev: `dev`), tool, id bài, giá trị trước, giá trị sau.

## Xong khi

1. Test chuyển đổi: mọi bài trong DB dev đi một vòng, khối không sửa giống hệt JSON gốc.
2. Test từ chối: sửa bài đã xuất bản, `expected_updated_at` cũ, `replace` khối `locked`, thiếu token.
3. Chạy thử bằng Claude Code nối vào `/mcp` trên máy dev, 3 việc: viết bài nháp mới, sửa một đoạn, tìm bài theo chủ đề.
4. Báo cáo số đo: token mỗi việc, số lượt gọi, số lần gọi lỗi.

## Sau bản đầu (chưa duyệt)

**Đăng nhập cho nhân viên.** Dùng claude.ai web/desktop cần endpoint HTTPS công khai và OAuth.
Claude nhận ba cách định danh client: Client ID Metadata Document, Dynamic Client Registration, hoặc client id đăng ký tay
([tài liệu](https://claude.com/docs/connectors/building/authentication)).
Đề xuất: mỗi nhân viên đăng nhập bằng tài khoản admin ELC sẵn có (Google hoặc magic link), quyền theo `role` hiện tại.
`elc-go` chưa làm máy chủ OAuth, nên đây là phần việc riêng, cần thiết kế riêng. Các LLM khác ngoài Claude: chưa kiểm.

**Sửa bài đang xuất bản và xoá:** thêm `commit` với bước người duyệt trên trang admin.

## Để người làm quyết

Thư viện chuyển Markdown, cách sinh slug, tên file và cấu trúc trong `internal/mcp`.
