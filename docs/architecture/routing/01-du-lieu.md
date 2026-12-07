# Dữ liệu cho quyết định định tuyến (2026-12-06)

## Tài liệu Next 16.4.6 (bản đang dùng, `node_modules/next/dist/docs`)
- Proxy mặc định chạy runtime Node.js; self-host bằng `next start` không cần cấu hình thêm.
- Cảnh báo: "you should not attempt relying on shared modules or globals".
- Hướng dẫn redirect số lượng lớn: tự tra bảng trong Proxy ([nguồn](https://nextjs.org/docs/app/guides/redirecting)).

## Chạy thử (app tạm, Next 16.4.6, build standalone, macOS, 1 tiến trình)
Bảng giả 1.500 URL.

| Thử | Kết quả |
|---|---|
| Biến trong bộ nhớ sống qua nhiều request | có |
| Proxy và route handler thấy cùng một bảng | có |
| `setInterval` chạy khi không có request | có (số lần nạp tăng đều) |
| Nguồn đổi, bảng cập nhật | có, chu kỳ 1 giây |
| Nguồn chết | vẫn 308, 410, 200 theo bản cuối |
| Thời gian tra, 2.000 request | p99 0,002 ms |
| Request đầu (nạp bảng) | khoảng 13 ms |
| Khởi động lại khi nguồn đang chết | **bảng rỗng, mọi URL đi qua** |

Chưa thử: chế độ cluster 2 tiến trình, Linux, tải đồng thời, nguồn treo (không từ chối), bản lưu ra đĩa.
Hành vi dùng chung bộ nhớ **không được Next cam kết**, có thể đổi khi nâng phiên bản.

## Chạy thử lần 2: đẩy và bản lưu đĩa (2 tiến trình trên 2 cổng)
| Thử | Kết quả |
|---|---|
| Nguồn đẩy thay đổi | cả 2 tiến trình nhận, thấy sau chưa tới 0,2 giây |
| Nguồn chết, khởi động lại app | nạp từ đĩa, vẫn 308, 410 |
| Không đĩa, không nguồn | mọi URL đi qua |
| File đĩa hỏng | không sập, mọi URL đi qua |
| Nguồn sống lại | tự nối, 410 trở lại |

Đây là hai tiến trình riêng, không phải cluster PM2, và mỗi tiến trình một file lưu.

## CRUD và trigger (DB local, rollback hết)
`scripts/test-url-ledger.sql` chạy không lỗi. Đổi slug hai lần: cả hai URL cũ trỏ thẳng tới URL mới. Đổi về slug đầu: không vòng lặp. Gỡ đăng: URL thành `draft`, redirect cũ vẫn trỏ tới nó (router phải bỏ redirect có đích không sống).

## Chạy thử lần 3: Go và Postgres thật (DB tạm sao từ local, 481 dòng `urls`, đã xoá)
| Thử | Kết quả |
|---|---|
| Tạo và đăng bài | Next trả 200 sau 42 ms |
| Đổi slug, gỡ đăng | URL cũ 308, URL gỡ 410, thấy gần như ngay |
| Giao dịch rollback | không đẩy gì |
| Postgres cắt kết nối `LISTEN` | Go nối lại, nạp lại, thay đổi trong lúc đứt không mất |
| Kết nối treo (nuốt dữ liệu, không đóng), không watchdog | **sau 15 giây vẫn dùng bản cũ** |
| Như trên, watchdog 3 giây, Go gửi nhịp 1 giây | nối lại, nhận thay đổi sau 2,6 giây |

Server Go là bản thử, chưa phải code trong `elc-go`. Chưa thử: cluster PM2, Linux, tải đồng thời.

## Chạy thử lần 4: cluster PM2 trên Linux (container, Node 20.20.2, PM2 6.0.14, 2 worker)
50 request đồng thời, bảng khoảng 1.200 URL, nguồn giả.

| Chỉ số | Kết quả |
|---|---|
| Request | 39.625 |
| Trả sai mã (200/308/410) | 0 |
| Lỗi kết nối | 6, trong lượt có hai lần `pm2 reload` (chưa tách xem lỗi lúc nào) |
| Độ trễ p50 / p99 | 18 ms / 81 ms |
| Worker nhận bản đẩy, kể cả sau reload | 2 trên 2 |
| Đổi bảng 20 lần liên tục, reload khi nguồn chết | không trả sai |

Container chạy trên máy Mac, không phải VPS 2 CPU, nên số độ trễ không đại diện cho production.

## Hai bảng khác việc nhau
- `urls`: đường dẫn nào sống, redirect, gỡ. Router dùng.
- `slug_registry`: slug thuộc loại nào (sản phẩm, danh mục...) để Next chọn trang cần dựng. Đợt này không đụng.

## Hệ thật
- `live.py` chạy một lượt khoảng 0,3 giây; timer 2 phút (đã xoá ở 1.6, elc-temp#69).
- PM2 đang chạy fork (1 tiến trình), còn deploy.yml ghi cluster 2 (elc-temp#18).
- VPS 2 CPU, 3,8 GB.
- Bảng `urls` được trigger cập nhật; chưa có API công khai trả bảng, chưa có `LISTEN/NOTIFY`.

## Kiểm soát ở Vercel
- Redirect sửa lúc chạy vào bản nháp, xem lại rồi mới đưa lên; có lịch sử phiên bản và khôi phục ([nguồn](https://vercel.com/docs/routing/redirects/bulk-redirects)). Gói Pro, Enterprise.
- Luật định tuyến chạy trước cache; có header `x-vercel-cache` và trang Observability ([nguồn](https://vercel.com/docs/how-vercel-cdn-works)).
