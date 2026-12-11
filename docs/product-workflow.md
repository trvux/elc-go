# Luồng sản phẩm: trạng thái, quyền, đường đọc

Kiểm theo code ngày 2026-12-08 (nhánh `fix/93-san-pham-nhap-khong-lo`). Mỗi mệnh đề có nguồn `file:dòng`. Dòng có thể lệch khi code đổi; sửa tài liệu này trong cùng PR đổi luồng.

## a. Sơ đồ trạng thái

```mermaid
stateDiagram-v2
    [*] --> draft: tạo mới (POST /products)
    draft --> proposed: submit
    proposed --> published: approve
    proposed --> draft: reject (ghi rejection_reason + một dòng product_rejections)
    published --> archived: archive
    archived --> published: unarchive (không qua duyệt lại)

    note right of draft
        Xoá mềm (DELETE) và restore là cột
        deleted_at, độc lập với trạng thái:
        trạng thái giữ nguyên khi xoá hoặc khôi phục.
    end note
```

| Bước | Route | Quyền cần | Vai được làm | Nguồn |
|---|---|---|---|---|
| Tạo (luôn `draft`) | `POST /products` | `content:write` | user, admin, super_admin | routes.go:27-28; types.go:200 |
| Sửa (`PUT`) | `PUT /products/{id}` | `content:write` | user, admin, super_admin | routes.go:29; revision.go `EditProduct` |
| Xem bản sửa đang mở | `GET /{id}/revision` | `content:write` | user, admin, super_admin | routes.go |
| Huỷ bản sửa | `DELETE /{id}/revision` | `content:write` | user, admin, super_admin | routes.go |
| Duyệt bản sửa `{revision_id, version}` | `POST /{id}/revision/approve` | `content:publish` | admin, super_admin | routes.go |
| Trả về bản sửa `{revision_id, version, reason}` (bắt buộc lý do) | `POST /{id}/revision/reject` | `content:publish` | admin, super_admin | routes.go |
| Gửi duyệt `draft → proposed` | `POST /{id}/submit` | `content:write` | user, admin, super_admin | routes.go:31; types.go:352 |
| Duyệt `proposed → published` | `POST /{id}/approve` | `content:publish` | admin, super_admin | routes.go:36-37; types.go:364 |
| Từ chối `proposed → draft` | `POST /{id}/reject` | `content:publish` | admin, super_admin | routes.go:38; types.go:379 |
| Lịch sử trả về (mới nhất trước) | `GET /{id}/rejections` | `content:write` | user, admin, super_admin | routes.go:32; reject_product.go |
| Ngừng bán `published → archived` | `POST /{id}/archive` | `content:publish` | admin, super_admin | routes.go:39; types.go:393 |
| Bán lại `archived → published` | `POST /{id}/unarchive` | `content:publish` | admin, super_admin | routes.go:40; types.go:407 |
| Xoá mềm | `DELETE /{id}` | `content:delete` | admin, super_admin | routes.go:44-46; postgres_repository.go:624 |
| Khôi phục | `POST /{id}/restore` | `content:write` | user, admin, super_admin | routes.go:30; postgres_repository.go:632 |

Vai và quyền: `user` chỉ có `content:write`; `admin` có write, delete, publish; `super_admin` có mọi quyền; `member` không có quyền nội dung (permission.go:43-53, `HasPermission` trả true cho super_admin). Mỗi chuyển trạng thái sai nguồn trả lỗi validation (types.go:352-415).

### a2. Bản sửa chờ duyệt (#95)

**Chỉ bật khi `PUT` có header `X-ELC-Review: 1`** (giao diện mới). Không có header thì lưu thẳng, trả 200 như trước #95, kể cả sản phẩm đang hiện: giao diện cũ chưa có chỗ duyệt. Vì vậy trong lúc chuyển đổi, duyệt **chưa phải chốt chặn**; và bản sửa đang chờ, nếu duyệt sau một lần lưu thẳng, sẽ ghi đè các trường nó chứa. Bỏ header khi chuyển hẳn (elc-temp#171).

Khi có header, người không có `content:publish` (vai `user`) sửa sản phẩm `published` hoặc `archived`: web giữ bản cũ, bản sửa nằm ở `product_revisions` chờ duyệt (`PUT` trả **202** kèm bản sửa). Sửa `draft`/`proposed`, hoặc người có `content:publish` sửa: lưu thẳng, trả **200** như cũ. `archived` cũng chờ duyệt vì `unarchive` đưa lên lại mà không duyệt.

```mermaid
stateDiagram-v2
    [*] --> pending: nhân viên PUT kèm header (202)
    pending --> pending: sửa tiếp (ghi đè, người sửa sau)
    pending --> applied: quản trị approve (áp payload như PUT thường)
    pending --> rejected: quản trị reject {reason} (ghi product_rejections)
    rejected --> pending: nhân viên sửa lại
    pending --> discarded: DELETE /revision
    rejected --> discarded: DELETE /revision
```

- Mỗi sản phẩm tối đa một bản đang mở (`pending` hoặc `rejected`), do unique index có điều kiện chặn (product/migrations/000026_product_revisions.up.sql). Hai người cùng sửa thì bản sau ghi đè.
- `payload` là body `PUT` đã kiểm hợp lệ lúc lưu, chỉ giữ các khóa đúng tên (viết đúng chữ thường; khóa lạ bị bỏ), nên thứ quản trị xem, thứ đã kiểm và thứ được áp là một. Body tối đa 2 MiB. Duyệt thì kiểm lại theo luật hiện tại; sai thì 400, bản sửa vẫn `pending`.
- Duyệt chạy trong một transaction: đánh dấu `applied` rồi ghi sản phẩm bằng đúng đường `Update`. Nhờ vậy đổi slug thì trigger `urls` chạy như sửa thường: slug cũ thành `redirect` (308). Khi bản sửa còn chờ thì `urls` không đổi.
- Mỗi lần ghi đè, `version` tăng 1. Duyệt và trả về phải gửi `revision_id` (trường `id`) và `version` lấy từ `GET /revision`; cần cả hai vì bản sửa mới sau khi bản cũ bị huỷ hay đã áp lại bắt đầu từ `version` 1. Lệch (nhân viên vừa sửa tiếp hoặc thay bản khác), hay bản sửa vừa bị người khác quyết: 409. Duyệt mà sản phẩm đã đổi từ lúc đọc (ví dụ vừa bị ngừng bán hay quản trị vừa sửa thẳng): 409, không ghi gì.
- `PUT` (và duyệt bản sửa) không ghi `status`/`rejection_reason`; chuyển trạng thái (duyệt, gửi duyệt, lưu trữ, bỏ lưu trữ) đi qua `SaveStatus` chỉ ghi hai cột đó. Nhờ vậy nhân viên sửa thẳng sản phẩm `proposed` đúng lúc quản trị duyệt không kéo `status` về `proposed` (#99). Hai người sửa nội dung cùng lúc vẫn là bản sau ghi đè.
- Danh sách "Chờ duyệt": `GET /products?pending_revision=true` (chỉ nhân viên, khách bị bỏ cờ). Với nhân viên, mỗi sản phẩm trong `GET /products` và `GET /products/{id}` có `has_pending_revision`; khách không thấy trường này.
- Ngoài phạm vi: FAQ (bảng `faqs`), file ảnh đã tải lên (file lên kho ngay, chỉ đường dẫn nằm trong payload).

## b. Sequence

### b1. Nhân viên sửa và gửi duyệt

```mermaid
sequenceDiagram
    actor NV as Nhân viên (user)
    participant API as Go /products
    participant DB as Postgres
    NV->>API: POST /products (token, content:write)
    API->>DB: INSERT status=draft
    NV->>API: PUT /products/{id} (sửa nội dung)
    API->>DB: UPDATE, ghi lại cây biến thể nếu payload có variants
    NV->>API: POST /products/{id}/submit
    API->>DB: UPDATE status=proposed
    Note over API: nếu không phải draft thì lỗi validation (types.go:353)
```

### b2. Quản trị duyệt

```mermaid
sequenceDiagram
    actor QT as Quản trị (admin, super_admin)
    participant API as Go /products
    participant DB as Postgres
    participant U as bảng urls (trigger)
    alt duyệt
        QT->>API: POST /{id}/approve (content:publish)
        API->>DB: status=published, rejection_reason=NULL
        DB->>U: trigger: dòng /san-pham/slug thành live
    else từ chối
        QT->>API: POST /{id}/reject {reason}
        API->>DB: một transaction: status=draft, rejection_reason=reason,<br/>INSERT product_rejections (ai, lúc nào, lý do)
    end
```

Lịch sử trả về (#96): mỗi lần trả về thêm một dòng `product_rejections` (`rejected_by` = người trả về, `revision_id` null khi trả về bản gốc). Duyệt không xoá dòng nào; `rejection_reason` trên `products` vẫn giữ lý do mới nhất và bị xoá khi duyệt, giữ một bản phát hành rồi bỏ. Dòng backfill từ `rejection_reason` cũ có `rejected_by` null (product/migrations/000025_product_rejections.up.sql).

Nguồn: types.go:364-390; trạng thái `urls`: `published` của sản phẩm là `status = 'published'` (redirect/migrations/000003_url_ledger.up.sql:38), `live` khi chưa xoá và published, `draft` khi chưa xoá nhưng chưa published (redirect/migrations/000010_unique_path.up.sql:90-96); trigger theo cột `status` của `products` (000003:132).

### b3. Khách đọc trang công khai

```mermaid
sequenceDiagram
    actor K as Khách
    participant N as Next (proxy)
    participant U as bảng urls
    participant API as Go /products
    K->>N: GET /san-pham/{slug}
    N->>U: tra đường dẫn (bản trong bộ nhớ, Go đẩy qua /routing-stream)
    alt dòng live
        N->>API: GET /products/slug/{slug}
        API-->>N: sản phẩm published
        N-->>K: 200
    else draft, không có dòng
        N-->>K: 404
    end
```

Phía Next thuộc repo `elc-temp`, không kiểm trong tài liệu này; luật 4 trong `CLAUDE.md` mô tả hành vi. Go phục vụ `/routing-stream` chỉ trên 127.0.0.1 (redirect/presentation/routing_handler.go:16-19).

### b4. Đường đọc của người chưa đăng nhập (sau sửa #93)

```mermaid
sequenceDiagram
    actor K as Khách / token không có content:write
    participant R as routes.go (OptionalAuth)
    participant H as handler
    participant DB as Postgres
    K->>R: GET /products, /count, /slug/{slug}, /{id}; POST /by-ids
    R->>H: gắn role nếu token hợp lệ; token sai hoặc thiếu thì coi là khách
    alt danh sách, count
        H->>DB: filter ép status=published, include_deleted=false (bỏ ?status=)
    else theo id, slug
        H->>DB: đọc theo id/slug
        H-->>K: 404 nếu không phải published
    else by-ids
        H-->>K: bỏ các sản phẩm không phải published
    end
```

Nguồn: `OptionalAuth` routes.go:14-23; `isStaff` handler.go:155; `publicFilter` handler.go:163; `visibleTo` handler.go:172; áp dụng handler.go:194, 214, 235, 251, 272-280. Facet, total, search dùng chung filter nên cùng bị ép. Lý do chọn handler thay vì repo: repo không biết ai đang hỏi; quy tắc "ai thấy gì" nằm một chỗ cạnh `isStaff`; hằng trạng thái chỉ ở `domain.ProductStatusPublished`. Test: `internal/product/presentation/handler_test.go`. Nhân viên (`content:write`) và admin vẫn thấy mọi trạng thái.

Chỗ khác đã kiểm: `capacity_siblings` tự lọc published (infrastructure/capacity_sibling_repository.go:57); sitemap và noindex đi qua `urls.status='live'` (redirect/infrastructure/sitemap_repository.go:58-63); số đếm contentvar và recently-viewed đã thêm lọc published trong #93.

## c. Điểm đã biết (chỉ ghi, chưa sửa)

1. **Sửa sản phẩm đang `published` lên website ngay, không qua duyệt.** `UpdateProduct` không kiểm trạng thái (application/update_product.go:14-103), route `PUT` chỉ cần `content:write` (routes.go:29), và `repo.Update` ghi thẳng vào dòng sản phẩm (postgres_repository.go:528). Dòng `urls` vẫn `live` vì trạng thái không đổi.
2. **`rejection_reason`: code Go không xoá khi gửi lại duyệt.** `Reject` đặt lý do (types.go:379-387); `SubmitForReview` không đụng tới (types.go:352-361), `PUT` cũng không; chỉ `Approve` xoá (types.go:364-372). Nên sau khi gửi lại, API vẫn trả `rejection_reason` cho tới khi duyệt. Nếu giao diện không hiện lý do sau khi gửi lại thì là do giao diện ẩn (`elc-temp/modules/catalog/presentation/components/product-editor.tsx:527`, điều kiện hiển thị chưa kiểm). Điều này khác với mô tả ban đầu "mất sau khi gửi lại".
3. **`PUT` tạo lại id biến thể mỗi lần lưu.** Khi payload có `variants`, repo xoá cả cây rồi chèn lại (postgres_repository.go:572-583; variant_repository.go:278-282), nên `product_variants.id` đổi. Ghi chú trong code: chưa có module đơn hàng hay giá bám vào id này (postgres_repository.go:565-572).
4. Xoá mềm và restore không đổi `status` (postgres_repository.go:624-638): sản phẩm `published` bị xoá rồi restore quay lại `published` ngay.
