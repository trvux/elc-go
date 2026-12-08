# Cách làm việc

Áp dụng cho mọi người và AI.

## Một việc đi như thế nào

issue → branch → commit → PR → CI xanh → review → squash merge → deploy

**Merge vào `main` là deploy lên server thật**, trừ PR chỉ đổi file `.md` hoặc thư mục `docs/`.

1. **Issue.** Hai dòng: chuyện gì, xong khi nào.
2. **Trình trước khi sửa** (ghi trong issue), độ dài theo mức rủi ro:
   Nhỏ 1 dòng; Vừa 3–5 dòng; Lớn đủ ba ý (hiện chạy thế nào, khó ở đâu, định đổi gì) và chờ duyệt.
   Mức Lớn: định tuyến, migration, auth, bảo mật, deploy/CI/VPS, xoá dữ liệu. Mức rủi ro không bỏ AC/TDD.
3. **Branch** từ `main`: `feat/N-ten`, `fix/N-ten`, `docs/N-ten`, `refactor/N-ten` (N là số issue).
4. **Commit** theo [Conventional Commits](https://www.conventionalcommits.org/): `fix(news): ...`.
5. **PR.** Tiêu đề cũng theo Conventional Commits.
6. **Review** do người không viết PR. PR do AI viết thì người duyệt.
7. **Squash merge** khi đã hiểu và CI xanh.

## Type và label của issue

Dùng chung cho `elc-go` và `elc-temp`. Mỗi issue có **một type**, **ít nhất một `area:`**, **một `priority:`**.

**Type**, xét từ trên xuống, khớp thì dừng:

1. `Bug`: đang sai hoặc không an toàn.
2. `Feature`: thêm hoặc đổi thứ khách, nhân viên hoặc API client nhìn thấy.
3. `Task`: còn lại (refactor, docs, hạ tầng, quy trình, công cụ vận hành nội bộ).

**Vùng** chia theo nghiệp vụ, không theo module:

| Label | Module hiện có |
|---|---|
| `area:catalog` | product, brand, category, group, attribute, attribute-definition, project-type, product-line, catalog |
| `area:content` | news, page, hp-page, faq, contact, branch, service, project, review, contentvar |
| `area:leads` | inquiry, event, adsconversion, recently-viewed |
| `area:seo` | redirect, slug-registry; cả sitemap, llms.txt, `platform/seo` |
| `area:auth` | auth, admin-users |
| `area:platform` | platform, upload, settings, dashboard (code dùng chung) |
| `area:ops` | CI, VPS, quy trình |
| `area:ui` | design system, component dùng chung |

PR thêm, xoá hoặc đổi tên module phải sửa bảng này. Cần bỏ một vùng thì đổi tên hoặc gộp label, đừng xoá.

**Ưu tiên:** `priority:high` đang hại người dùng, dữ liệu hoặc bảo mật; `priority:medium` làm trong đợt hiện tại; `priority:low` để sau.

**Thêm khi đúng:** `refactor`, `docs`, `security`, `performance`, `dependencies`, `database` (đổi bảng hoặc cột), `breaking-change`, `needs-decision`, `blocked`.

Không làm hoặc trùng thì đóng issue kèm lý do. Chỉ thêm label mới khi có vài issue cần nó.

## Chuyển sang giao diện mới: merge từng phần

Chốt 08/12/2026, theo dõi ở trvux/elc-temp#171.

- Không giữ nhánh dài chờ làm xong hết. Mỗi trang admin xong là một PR nhỏ merge vào `main`, sau công tắc theo người dùng: bật cho chủ dự án trước, trang cũ vẫn chạy cho người khác.
- API đổi hành vi phải tương thích ngược: giao diện mới bật bằng header, client cũ không đổi. Nhờ vậy PR merge ngay, không xếp hàng chờ giao diện.
- Việc buộc phải chờ: gắn nhãn `cho-chuyen-doi` và thêm vào danh sách ở elc-temp#171. Tra: `gh issue list --label cho-chuyen-doi` ở cả hai repo.
- PR xếp chồng: đổi base PR con sang `main` trước khi xoá nhánh cha, không thì GitHub tự đóng PR con.

## PR

- Một việc mỗi PR, khoảng 300 dòng thay đổi trở xuống. Xoá hoặc di chuyển code thuần để PR riêng.
- Mô tả có: thứ tự đọc file; trước, sau, vì sao; đã kiểm gì; rủi ro; `Closes #N`.
- Issue có mục "Cần đọc" 2–3 file cho người làm tiếp.
- **Kiểm xong mới mở PR.** CI xanh chưa đủ: phải chạy đúng thứ vừa đổi. Kiểm được mà chưa kiểm thì chưa mở.
- Mục rủi ro **chỉ ghi thứ không thể kiểm trước merge**, kèm vì sao và sẽ kiểm bằng cách nào. Không có thì ghi "Không".
- **Một mục tiêu trọn vẹn là một PR.** Chỉ tách khi hai phần duyệt hoặc bỏ được độc lập, hoặc quá lớn để đọc.
- Người mở PR tự theo dõi sau merge và báo kết quả; người duyệt không phải canh.
- Chưa hiểu thì không merge.

## Lỗ hổng bảo mật

Không ghi chi tiết vào issue hay PR. Làm theo [SECURITY.md](SECURITY.md).

## Code

- Viết thẳng: ít tầng, không thêm abstraction khi chỉ có một chỗ dùng.
- Comment giải thích *vì sao*, không kể lại code hay lịch sử sửa.
- Docs sai vì thay đổi của mình thì sửa trong cùng PR.
- Trước khi mở PR: `go build ./... && go vet ./... && go test ./...`

## Chặn đẩy thẳng `main`

GitHub gói Free không bảo vệ được `main` của repo private, nên có hai lớp:

- Trên máy, **mỗi người bật một lần sau khi clone**: `git config core.hooksPath .githooks`
- Trên GitHub Actions: commit không đến từ PR đã merge thì không được deploy.

Hai lớp này chặn nhầm lẫn, không chặn được người cố tình lách.

### Deploy bị chặn vì có commit đẩy thẳng

Mọi lần deploy sau đó đều đỏ, kể cả khi đã revert, vì commit vẫn nằm trong lịch sử. Cách gỡ:

1. Đọc commit mà log của `verify` nêu tên. Nội dung sai thì revert bằng một PR và merge trước.
2. Vào Actions → Deploy to VPS → Run workflow trên `main`. Lần chạy tay này không kiểm PR.
3. Sau khi nó xanh, các PR tiếp theo deploy bình thường.

Chỉ chạy tay khi đã đọc hết những gì sắp lên server.

## Rollback

Revert PR bằng một PR mới rồi merge. Migration phải tương thích ngược để bản cũ chạy được trên schema mới.
