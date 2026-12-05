# Tiến độ lát cắt

Sinh bằng `python3 lat-cat.py`, đừng sửa tay. ✅ xong, 🔄 đang có PR, ⬜ chưa.

- **Lát dọc:** một kết quả dùng được, xuyên từ database tới server.
- **Lát ngang:** một tầng kỹ thuật, phục vụ nhiều lát dọc.

## Dọc nhân ngang (lát hệ thống 1)

| Lát dọc | Database | Go API | Next router | Trang, admin | Server | Xong |
|---|---|---|---|---|---|---|
| Đổi nội dung thì URL đúng ngay | [1.1](https://github.com/trvux/elc-go/issues/44) ⬜ | [1.1](https://github.com/trvux/elc-go/issues/44) ⬜ | [1.2](https://github.com/trvux/elc-temp/issues/65) ⬜<br>[1.3](https://github.com/trvux/elc-temp/issues/66) ⬜<br>[1.5](https://github.com/trvux/elc-temp/issues/68) ⬜ |  | [1.3](https://github.com/trvux/elc-temp/issues/66) ⬜<br>[1.5](https://github.com/trvux/elc-temp/issues/68) ⬜<br>[1.6](https://github.com/trvux/elc-temp/issues/69) ⬜ | 0/5 |
| Biết router đang làm gì, hỏng thì được báo |  | [1.10](https://github.com/trvux/elc-go/issues/46) ⬜ | [1.4](https://github.com/trvux/elc-temp/issues/67) ⬜ | [1.4](https://github.com/trvux/elc-temp/issues/67) ⬜ | [1.10](https://github.com/trvux/elc-go/issues/46) ⬜ | 0/2 |
| Sửa redirect an toàn, quay lại được | [1.7](https://github.com/trvux/elc-temp/issues/70) ⬜ | [1.7](https://github.com/trvux/elc-temp/issues/70) ⬜ |  | [1.7](https://github.com/trvux/elc-temp/issues/70) ⬜ |  | 0/1 |
| Mở trang từ một bảng duy nhất | [1.8](https://github.com/trvux/elc-temp/issues/71) ⬜<br>[1.9](https://github.com/trvux/elc-go/issues/45) ⬜ | [1.8](https://github.com/trvux/elc-temp/issues/71) ⬜<br>[1.9](https://github.com/trvux/elc-go/issues/45) ⬜ | [1.8](https://github.com/trvux/elc-temp/issues/71) ⬜ |  |  | 0/2 |
| **Xong theo tầng** | 0/4 | 0/5 | 0/5 | 0/2 | 0/4 | **0/10** |

## Từng bước

| Bước | Việc | Trạng thái |
|---|---|---|
| 1.1 | Go đẩy bảng định tuyến | [1.1](https://github.com/trvux/elc-go/issues/44) ⬜ |
| 1.2 | Router, bản lưu đĩa | [1.2](https://github.com/trvux/elc-temp/issues/65) ⬜ |
| 1.3 | Chỉ ghi log, so với nginx | [1.3](https://github.com/trvux/elc-temp/issues/66) ⬜ |
| 1.4 | Header, log, trang kiểm URL | [1.4](https://github.com/trvux/elc-temp/issues/67) ⬜ |
| 1.5 | Bật router, rút luật nginx | [1.5](https://github.com/trvux/elc-temp/issues/68) ⬜ |
| 1.6 | Xoá live.py, timer | [1.6](https://github.com/trvux/elc-temp/issues/69) ⬜ |
| 1.7 | Redirect: nháp, phiên bản | [1.7](https://github.com/trvux/elc-temp/issues/70) ⬜ |
| 1.8 | Một bảng URL | [1.8](https://github.com/trvux/elc-temp/issues/71) ⬜ |
| 1.9 | Bỏ slug_registry | [1.9](https://github.com/trvux/elc-go/issues/45) ⬜ |
| 1.10 | Cảnh báo email, Zalo | [1.10](https://github.com/trvux/elc-go/issues/46) ⬜ |

Thứ tự: 1.1 đến 1.6, rồi 1.8, 1.9. 1.7 sau 1.5. 1.10 xong trước 1.5.

## Toàn hệ thống

| Lát | Phạm vi | Trạng thái |
|---|---|---|
| 1 | Cửa vào và định tuyến | đang làm |
| 2 | Dựng trang và cache | chưa thiết kế |
| 3 | Máy đọc: SEO, sitemap, llms, IndexNow | chưa thiết kế |
| 4 | Lead và đo lường | chưa thiết kế |
| 5 | Admin, đăng nhập, ghi dữ liệu | chưa thiết kế |
| 6 | Dữ liệu: schema, migration, backup | chưa thiết kế |
