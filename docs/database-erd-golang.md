# Sơ đồ ERD và Quan hệ Database trong backend Golang (elc-go)

Tài liệu thiết kế sơ đồ quan hệ thực thể (ERD) và danh sách khóa ngoại của các module trong backend Golang (`elc-go`). Mục 3 **sinh từ database dựng bằng migration** (`scripts/gen-erd-fk.sh`), không viết tay; mục 1 và 2 là bản rút gọn dễ đọc, khi lệch thì mục 3 đúng. Bảng không có khoá ngoại (vd. `urls`, `users`, `sessions`, `faqs`, `branches`, `pages`) không xuất hiện ở sơ đồ.

## 1. Sơ đồ ERD (Entity Relationship Diagram - Golang Core)

```mermaid
erDiagram
    GROUP_CATEGORIES ||--o{ CATEGORIES : "group_id"
    CATEGORIES ||--o{ PRODUCTS : "category_id"
    BRANDS ||--o{ PRODUCTS : "brand_id"
    BRANDS ||--o{ PRODUCT_LINES : "brand_id"
    PRODUCT_LINES ||--o{ PRODUCTS : "product_line_id"
    
    PRODUCTS ||--o{ PRODUCT_VARIANTS : "product_id"
    PRODUCTS ||--o{ PRODUCT_OPTIONS : "product_id"
    PRODUCT_OPTIONS ||--o{ PRODUCT_OPTION_VALUES : "option_id"
    PRODUCT_VARIANTS ||--o{ PRODUCT_VARIANT_OPTION_VALUES : "variant_id"
    PRODUCT_OPTION_VALUES ||--o{ PRODUCT_VARIANT_OPTION_VALUES : "option_value_id"
    PRODUCT_VARIANTS ||--o{ PRODUCT_VARIANT_COMPONENTS : "parent_variant_id"
    PRODUCT_VARIANTS ||--o{ PRODUCT_VARIANT_COMPONENTS : "component_variant_id"

    CATEGORIES ||--o{ CATEGORY_ATTRIBUTE_DEFINITIONS : "category_id"
    ATTRIBUTE_DEFINITIONS ||--o{ CATEGORY_ATTRIBUTE_DEFINITIONS : "attribute_definition_id"
    PRODUCTS ||--o{ PRODUCT_ATTRIBUTE_VALUES : "product_id"
    ATTRIBUTE_DEFINITIONS ||--o{ PRODUCT_ATTRIBUTE_VALUES : "attribute_definition_id"


    CATEGORIES ||--o{ SERVICES : "category_id"

    PROJECT_TYPE ||--o{ PROJECTS : "project_type_id"
    PROJECT_TYPE ||--o{ PROJECT_TYPE_CATEGORY : "project_type_id"
    CATEGORIES ||--o{ PROJECT_TYPE_CATEGORY : "category_id"
    PROJECTS ||--o{ PROJECT_CATEGORY : "project_id"
    CATEGORIES ||--o{ PROJECT_CATEGORY : "category_id"
    PROJECTS ||--o{ PROJECT_SERVICE : "project_id"
    SERVICES ||--o{ PROJECT_SERVICE : "service_id"

    CATEGORIES ||--o{ NEWS : "category_id"

    PRODUCTS ||--o{ REVIEWS : "product_id"
    PRODUCTS ||--o{ PRODUCT_REVISIONS : "product_id"
    PRODUCTS ||--o{ PRODUCT_REJECTIONS : "product_id"
    PRODUCT_REVISIONS ||--o{ PRODUCT_REJECTIONS : "revision_id"
    INQUIRIES ||--o{ INQUIRY_NOTIFICATIONS : "inquiry_id"
    PRODUCTS ||--o{ INQUIRIES : "product_id"
    SERVICES ||--o{ INQUIRIES : "service_id"
    PROJECTS ||--o{ INQUIRIES : "project_id"
    PRODUCTS ||--o{ RECENTLY_VIEWED_ITEMS : "product_id"
```

## 2. Chi tiết kiến trúc các Module trong Golang (`elc-go/internal`)

### Module Product V2 & Catalog (`internal/product`, `internal/category`, `internal/brand`)
1. **`group_categories` -> `categories` (1 - N)**
   - Nhóm danh mục gốc quản lý các danh mục con.
2. **`brands` -> `product_lines` (1 - N)**
   - Quản lý dòng sản phẩm theo từng thương hiệu (ví dụ: dòng máy lạnh FTKB, FTKF của Daikin).
3. **`categories`, `brands`, `product_lines` -> `products` (1 - N)**
   - Mỗi sản phẩm thuộc 1 danh mục, 1 thương hiệu và có thể liên kết 1 dòng sản phẩm.
4. **`products` -> `product_variants` (1 - N)**
   - Đơn vị bán lẻ thực tế (Purchasable Unit) chứa mã MPN, SKU, GTIN, giá vốn, giá niêm yết, giá khuyến mãi, phần trăm giảm giá và trạng thái tồn kho.
5. **`products` -> `product_options` -> `product_option_values` (1 - N - N)**
   - Quản lý tùy chọn thuộc tính biến thể (Màu sắc, Dung tích, Công suất) và giá trị tương ứng.
6. **`product_variant_option_values` (N - N Join Table)**
   - Khóa ghép `(variant_id, option_value_id)` xác định cấu hình cho từng biến thể.
7. **`product_variant_components` (Self-referencing N - N)**
   - Quản lý các bộ sản phẩm combo / split-system (Dàn nóng + Dàn lạnh ghép thành 1 bộ bán lẻ).

### Module Thuộc tính động (`internal/attribute`)
1. **`attribute_definitions` -> `category_attribute_definitions` <- `categories` (N - N)**
   - Chuẩn hóa các trường thông số kỹ thuật (Spec metadata). Gán thuộc tính dùng chung vào các danh mục tương ứng.
2. **`products` -> `product_attribute_values` <- `attribute_definitions` (N - N)**
   - Lưu giá trị thuộc tính cho từng sản phẩm theo các kiểu dữ liệu (`value_text`, `value_number`, `value_boolean`).

### Module Dịch vụ & Dự án (`internal/service`, `internal/project`, `internal/project-type`)
1. **`services`** thuộc một danh mục (`category_id`); nhóm dịch vụ (`service_groups`) đã bỏ, dịch vụ chia theo cột `line`.
2. **`project_type` -> `projects` (1 - N)**
   - Phân loại công trình / dự án thi công.
3. **`project_category`, `project_service` (N - N Join Tables)**
   - Liên kết dự án với danh mục sản phẩm liên quan và các dịch vụ đã triển khai.

### Module Tin tức (`internal/news`)
1. **`categories` -> `news` (1 - N)**
   - Danh mục phân loại bài viết.

### Module Tương tác & Khách hàng (`internal/review`, `internal/recently-viewed`, `internal/inquiry`)
1. **`products` -> `reviews` (1 - N)**
   - Lưu trữ đánh giá, số sao rating và nhận xét sản phẩm.
2. **`products` -> `recently_viewed_items` (1 - N)**
   - Quản lý lịch sử xem sản phẩm của người dùng.
3. **`inquiries` -> `inquiry_notifications` (1 - N)**
   - Yêu cầu tư vấn, báo giá, liên hệ từ khách (có thể gắn sản phẩm, dịch vụ hoặc dự án); hàng đợi báo nhân viên nằm ở `inquiry_notifications`.

### Module Hệ thống & SEO (`internal/redirect`, `internal/branch`, `internal/contact`)
1. **`urls`**
   - Bảng định tuyến duy nhất (`path`, `status`, `target`, `entity_table`, `entity_id`); database chặn hai nội dung trùng đường dẫn. `slug_registry` đã bỏ ở routing 1.9.
2. **`branches` & `contacts`**
   - Danh sách chi nhánh, cửa hàng, bản đồ Google Maps và các kênh liên hệ.

---

## 3. Bảng tổng hợp quan hệ khóa ngoại (sinh từ database)

Sinh bằng `scripts/gen-erd-fk.sh` trên database dựng từ migration (`make migrate-up-all`); chạy lại khi schema đổi.

| Bảng nguồn | Khóa ngoại | Bảng đích | Khi xóa dòng đích |
| :--- | :--- | :--- | :--- |
| categories | group_id | group_categories(id) | SET NULL |
| category_attribute_definitions | attribute_definition_id | attribute_definitions(id) | CASCADE |
| category_attribute_definitions | category_id | categories(id) | CASCADE |
| inquiries | product_id | products(id) | SET NULL |
| inquiries | project_id | projects(id) | SET NULL |
| inquiries | service_id | services(id) | SET NULL |
| inquiry_notifications | inquiry_id | inquiries(id) | CASCADE |
| news | category_id | categories(id) | SET NULL |
| product_attribute_values | attribute_definition_id | attribute_definitions(id) | CASCADE |
| product_attribute_values | product_id | products(id) | CASCADE |
| product_lines | brand_id | brands(id) | CASCADE |
| product_lines | category_id | categories(id) | SET NULL |
| product_option_values | option_id | product_options(id) | CASCADE |
| product_options | product_id | products(id) | CASCADE |
| product_rejections | product_id | products(id) | CASCADE |
| product_rejections | revision_id | product_revisions(id) | CASCADE |
| product_revisions | product_id | products(id) | CASCADE |
| product_variant_components | component_variant_id | product_variants(id) | CASCADE |
| product_variant_components | parent_variant_id | product_variants(id) | CASCADE |
| product_variant_option_values | option_value_id | product_option_values(id) | CASCADE |
| product_variant_option_values | variant_id | product_variants(id) | CASCADE |
| product_variants | product_id | products(id) | CASCADE |
| products | brand_id | brands(id) | SET NULL |
| products | category_id | categories(id) | RESTRICT |
| products | default_variant_id | product_variants(id) | SET NULL |
| products | product_line_id | product_lines(id) | SET NULL |
| project_category | category_id | categories(id) | CASCADE |
| project_category | project_id | projects(id) | CASCADE |
| project_service | project_id | projects(id) | CASCADE |
| project_service | service_id | services(id) | CASCADE |
| project_type_category | category_id | categories(id) | CASCADE |
| project_type_category | project_type_id | project_type(id) | CASCADE |
| projects | project_type_id | project_type(id) | SET NULL |
| recently_viewed_items | product_id | products(id) | CASCADE |
| redirect_drafts | restored_from | redirect_versions(id) | NO ACTION |
| redirect_history | version_id | redirect_versions(id) | NO ACTION |
| redirect_versions | restored_from | redirect_versions(id) | NO ACTION |
| reviews | news_id | news(id) | CASCADE |
| reviews | product_id | products(id) | CASCADE |
| reviews | project_id | projects(id) | CASCADE |
| reviews | service_id | services(id) | CASCADE |
| service_categories | category_id | categories(id) | CASCADE |
| service_categories | service_id | services(id) | CASCADE |
| sessions | user_id | users(id) | NO ACTION |
| verification_tokens | invited_by | users(id) | NO ACTION |
| verification_tokens | user_id | users(id) | NO ACTION |
| zalo_link_codes | user_id | users(id) | CASCADE |
| zalo_recipients | user_id | users(id) | CASCADE |
