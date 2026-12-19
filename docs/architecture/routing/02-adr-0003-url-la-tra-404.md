# ADR 0003: URL lạ trả 404, chỉ 410 khi được đánh dấu gỡ

Ngày 2026-12-06. Trạng thái: **đã duyệt 2026-12-06** (chủ dự án giao agent duyệt độc lập; bản này đã gồm các sửa của lượt duyệt). Sửa một phần `03-thiet-ke.md`.

## Bối cảnh
Thiết kế đã duyệt trả 410 cho mọi URL không có trong bảng, kế thừa `live.py`. Vì vậy bảng thiếu dòng là trang đang bán bị 410, và phải có ngưỡng 300 / 85% để đỡ. Chủ dự án chọn đi theo cơ chế Vercel: URL lạ do Next trả 404; docs redirect của Vercel không mô tả ngưỡng nào.

## Quyết định
1. Router quyết theo thứ tự: trang tĩnh, file `public/`, route metadata của bản build → đi tiếp; redirect → 308; dòng `gone`, hoặc `draft` còn `keep_gone` → 410; mẫu dò quét → 404 ngắn; còn lại đi tiếp, Next trả 404. Khoá tra: giải mã `%XX` theo từng đoạn (không giải `%2F`), chuẩn NFC, bỏ `/` cuối, bỏ query. `/x.md` tra theo `/x`.
2. Bỏ ngưỡng 300 / 85%. Vẫn giữ: bảng sai định dạng, hoặc một khoá redirect tới hai đích (xem "Sửa đổi: đường dẫn trùng"), thì từ chối; chưa có bảng thì đi tiếp.
3. Bỏ luật chữ hoa 410 (đi tiếp, Next trả 404).
4. Router không cần danh sách trang tĩnh để cho qua, nhưng vẫn đọc trang tĩnh, file `public/`, route metadata từ bản build (không khai tay) để redirect và `gone` không đè lên chúng. Trang tĩnh thắng, ghi log một lần mỗi bản bảng, hiện ở `/admin/routing`. (Khác Vercel, giống `live.py` hiện nay.)
5. PR CI so với `main` và in danh sách trang tĩnh bị mất. Job deploy, trước `rsync`, hỏi bảng `urls` trên server: trang bị mất nào chưa có redirect hoặc `gone` thì dừng deploy.
6. Dựng trang không phụ thuộc router: trang tự tra `urls` theo đường dẫn (ADR 0002 đã sửa). Router chỉ quyết 308, 410, 404 ngắn.
7. Trang tĩnh không ghi vào `urls`; deploy không ghi database. "Trang tĩnh" = mọi route trong manifest bản build trừ các route `[slug]` của nội dung, cộng file `public/`, route metadata và `/_next/`.

## Bù chỗ mất
| Mất | Bù |
|---|---|
| Rác dò quét tới Next | Sau khi tra bảng (dòng trong `urls` luôn thắng), Proxy trả 404 `no-store`, không dựng trang, cho mẫu neo chặt (đuôi `.php`, `.env`, `/.git/`, đoạn đầu bắt đầu `wp-`); chừa `/.well-known/` và file khoá IndexNow. Kết quả giống Next tự trả nên không phải luật định tuyến. Test CI: mẫu không trúng route, file `public/` hay dòng nào trong bảng |
| Nội dung bị xoá chỉ còn 404 | `elc_url_refresh` đổi theo **chuyển trạng thái**: đường dẫn đang `live`, `draft` hoặc `redirect` mà không còn gì trả lời (xoá mềm, xoá cứng, tắt hay xoá redirect) thành `gone`. Dòng `undecided` (đã hoàn tác) gọi lại vẫn `undecided`. Khôi phục, đăng lại tự về `live`. Gỡ đăng là `draft` (404), trừ khi còn `keep_gone` (410) |
| URL cũ ngoài bảng đang 410 thành 404 | Nạp một lần vào `urls` dạng `gone` những đường dẫn Googlebot còn gọi. Googlebot kiểm bằng IP theo danh sách của Google; chuẩn hoá giống khoá tra; bỏ mẫu dò quét và đường dẫn trùng trang tĩnh; `ON CONFLICT DO NOTHING`; ghi nguồn vào `note`; đếm và duyệt trước khi nạp; file nạp không để trong repo. Phạm vi: mọi đường dẫn Googlebot thật đã nhận 410, không giới hạn tiền tố; bỏ thêm đường dẫn router không thấy (matcher bỏ qua, `/_next/`) và đường dẫn trùng route bản build (kể cả `/api/*`, `/admin/*`). Dùng toàn bộ log nginx còn giữ, chạy ngay trước 1.5 |
| Bỏ ngưỡng chống dữ liệu xấu | Database từ chối `INSERT`/`UPDATE` đặt `gone` hoặc `redirect` cho đường dẫn có nội dung đang đăng; Next từ chối bảng có một khoá redirect tới hai đích |

## Số đo trên production (2026-12-06, 15 ngày log nginx)
- 164.331 request GET/HEAD, 38.316 trả 410 (khoảng 2.500 mỗi ngày).
- Trong đó: dò quét 17.257; dưới tiền tố nội dung 9.975 (5.957 đường dẫn); khác 11.084. Phân loại bằng mẫu, xấp xỉ.
- Next trả **mã 404 thật** cho đường dẫn lạ ở mọi tiền tố, 0,08 đến 0,31 giây, khoảng 51 KB.
- `urls`: live 504, redirect 685, gone 4, draft 3.
- Next chạy **1 tiến trình, fork mode**, dù `deploy.yml` khai cluster 2 (elc-temp#18).

## Cách khác
Giữ 410 theo danh sách sống và giữ ngưỡng: ít đổi hành vi, nhưng lỗi dữ liệu vẫn giết được trang đang bán.

## Hệ quả
- Được: thiếu dữ liệu không làm chết trang; giống Vercel hơn; bớt luật.
- Mất: URL chưa từng được ghi nhận trả 404 thay vì 410; Next chịu thêm tải của request lạ.
- Rủi ro: đứt kết nối thì dòng `gone` cũ trong bộ nhớ vẫn chặn một trang vừa đăng lại trên chính đường dẫn đó, tới khi nối lại. Cảnh báo 1 phút (1.10) che chỗ này.
- nginx và Next lệch có chủ ý khi so ở 1.3 (410 thành 404).

## Kèm theo
- Bản lưu bảng nằm ngoài thư mục deploy (`rsync --delete` xoá), ví dụ `/var/lib/elc-routing/`.
- `/agent-md`: xem "Sửa đổi: router đầy đủ".
- `elc-temp` chạy test TypeScript trong CI trước bước 0.2 (u-huey/elc-temp#75).

## Sửa đổi: đường dẫn trùng (chủ dự án duyệt 2026-12-06)
Khoá tra gộp nhiều cách viết của một đường dẫn (NFC, NFD, `%XX`), còn Go chỉ gộp `/` cuối. Từ chối mọi khoá trùng thì một cặp như vậy làm Next kẹt ở bảng cũ.

Xét theo thứ tự:

| Các dòng cùng khoá | Next làm |
|---|---|
| nằm ở nhiều danh sách | chỉ giữ danh sách đứng trước: `live`, rồi `redirect`, rồi `gone`; ghi log |
| cùng `live`, hoặc cùng `gone` | nhận một |
| cùng `redirect`, đích cùng khoá | nhận một |
| cùng `redirect`, đích khác khoá | từ chối cả bảng, giữ bản cũ |

Đích trong site được so theo khoá tra, đích ngoài site so nguyên chuỗi. Một khoá có dòng `live` thì các redirect của nó không còn được xét, kể cả khi chúng khác đích.

Ngày duyệt, production có 8 cặp NFD/NFC (u-huey/elc-temp#82), cùng trạng thái, cùng đích.

## Bản gửi: redirect nào được gửi (chủ dự án duyệt 2026-12-06)
Go không gửi redirect vòng, chuỗi quá 10 bước, hoặc redirect có đích là trang `urls` biết không đang sống. Đường dẫn nguồn của redirect bị bỏ mà không còn dòng nào khác (và không phải trang tĩnh) thì Next trả 404; còn dòng `gone` cùng đường dẫn thì trả 410.

Go so đường dẫn theo chuỗi sau khi bỏ `/` cuối. Đích viết cách khác (NFC/NFD, `%XX`, có `?` hay `#`) bị coi là trang `urls` không biết nên vẫn được gửi. Vì vậy Next chỉ 308 khi đích, tra theo khoá tra, là trang live, trang tĩnh hoặc URL ngoài (AC của u-huey/elc-temp#73).

Bản gửi chưa mang lý do bỏ. Trang kiểm URL (bước 1.4) muốn giải thích thì phải bổ sung.

## Sửa đổi: router đầy đủ (chủ dự án giao Opus quyết 2026-12-06, u-huey/elc-temp#73)
| Chuyện | Chốt |
|---|---|
| Chế độ | `ROUTING=off` không làm gì; `enforce` trả 308, 410, 404 dò quét; giá trị khác chỉ ghi log. `enforce` bật ở bước 1.5 |
| `/agent-md/*` gọi từ ngoài | Chỉ trả 404 ở `enforce`: nginx còn rewrite URL chết sang `/agent-md/gone`. Bước 1.5 bỏ rewrite đó trước hoặc cùng lúc bật |
| Nhận ra rewrite Markdown nội bộ | Giữ rewrite đang chạy. Next tự gọi lại chính mình với `Host: localhost:PORT`; request từ nginx mang host thật, Host lạ bị `default_server` chặn. Proxy vẫn chạy hai lần cho một request Markdown |
| Chỗ lưu bảng | `~/.elc-routing/table.json` của user deploy |
| Danh sách trang tĩnh để so với `main` | Deploy lưu thành artifact, CI của PR tải về so |

Đã thử trên bản standalone với `HOSTNAME=127.0.0.1` (Next 16.4.6): đích rewrite dựng bằng `URL` thường với `127.0.0.1` (cách đề xuất trước đây) trả 500 `EPROTO` khi có `X-Forwarded-Proto: https`. Bật `skipProxyUrlNormalize` thì redirect của phần đăng nhập ra `https://localhost:PORT/...` (thử trên app nhỏ cùng mẫu code).
