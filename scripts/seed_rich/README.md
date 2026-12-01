# Seed dữ liệu lớn (LOCAL/DEV)

Bổ sung lên nền seed Go (`go run ./cmd/seed`) một bộ dữ liệu giả **có nghĩa** phủ toàn bộ hệ thống
(~62.000 dòng / ~120 bảng). Không dùng cho staging/production.

```bash
go run ./cmd/seed                                                     # 1. seed nền (roles, permissions, demo Go)
python3 scripts/seed_rich/gen_seed.py > scripts/seed-rich-demo.sql     # 2. sinh SQL
docker exec -i study_postgres psql -q -U study_user -d study_db -v ON_ERROR_STOP=1 < scripts/seed-rich-demo.sql
```

- **Sinh lại SQL vào đúng ngày nạp**: lịch buổi học được căn theo thứ trong tuần của ngày sinh file.
- Tất định (không phụ thuộc `PYTHONHASHSEED`), UUID cố định (uuid5) + `ON CONFLICT DO NOTHING`: chạy lại không nhân bản.
- Thời gian tương đối theo `now()`/`current_date`; cuối file tính lại bộ đếm (học viên, rating, member_count, rank BXH...)
  và cập nhật mô tả markdown đầy đủ cho mọi khoá seed.
- Mật khẩu mọi tài khoản mới = mật khẩu demo của seed Go (`seeds.DemoPassword`).
- `point_transactions` cần khoá ngoại đúng `user_points(user_id)` (post-migration `runPointTransactionsFKFix`). DB cũ chưa
  chạy migration đó thì nạp sẽ lỗi 23503 ở bảng này.
- `scripts/seed-rich-demo.sql` là file sinh ra (~16 MB), không commit.

Cấu trúc: `catalog.py` (nội dung: khoá học, giáo trình, câu hỏi quiz, bài tập code, câu chữ thảo luận/đánh giá/tin nhắn),
`gen_seed.py` (đợt 1), `gen_seed_more.py` (đợt 2, chạy sau đợt 1 để không làm đổi dữ liệu đợt 1).

## Tài khoản

| Vai trò | Email | Ghi chú |
|---|---|---|
| Học viên | `hocvien01..200@demo.com` | `hocvien58` bị khoá, `hocvien59` chưa xác thực, `hocvien60` lâu không đăng nhập. Nhiều lớp nhất: `hocvien12`, `hocvien57` |
| Giáo viên | `giaovien01..12@demo.com` | Đã duyệt, có khoá học, lớp, ví/rút tiền |
| Ứng viên GV | `ungvien01..03@demo.com` | 2 chờ duyệt, 1 bị từ chối |
| Phụ huynh | `phuhuynh01..15@demo.com` | Liên kết 1–3 con, có đơn xin nghỉ, thông báo về con |
| Quản trị | `quantri01..02@demo.com` | SYSTEM_ADMIN |

Tài khoản seed Go (`student1..3`, `teacher1..2`, `parent1`, `admin`) cũng được gắn thêm lớp, đơn hàng, nhóm, con.

## Dữ liệu có gì

- 4 tổ chức (trung tâm, bootcamp, trường THCS) + vai trò tổ chức; 8 danh mục, ~35 tag.
- 44 khoá học (38 published + nháp/chờ duyệt/từ chối/lưu trữ), ~520 bài học: video, bài đọc, quiz cuối chương (câu hỏi thật +
  giải thích), bài tập code chấm tự động, tài liệu đính kèm, bài xem thử. Học viên phân bố theo độ "hot" (khoá nổi bật/miễn phí đông hơn).
- 12 lớp học (đang chạy, sắp khai giảng, đã kết thúc): lịch, ~270 buổi đúng thứ, livestream (đã kết thúc/đang live/sắp tới) + bản ghi,
  chat, bảng trắng, điểm danh, bài tập/bài nộp/điểm, tổng kết, xin gia hạn, xin nghỉ.
- ~770 đơn hàng trải nhiều tháng (mọi trạng thái, voucher, hoàn tiền) → báo cáo doanh thu; ghi danh + tiến độ, chứng chỉ, quiz attempts,
  phân tích phiên học.
- Đánh giá (+ hữu ích), thảo luận/hỏi đáp có giảng viên trả lời, diễn đàn, ghi chú, wishlist, giỏ hàng.
- Bạn bè, chặn, nhóm học, hội thoại 1-1/nhóm (reaction, file, mention).
- Thành tích, lịch sử điểm, streak/điểm danh ngày, BXH tuần/tháng/all-time, ví xu, phần thưởng, voucher của tôi.
- 7 cuộc thi (quiz/code/mixed, mọi trạng thái) có bài nộp, xếp hạng, giải thưởng.
- Thông báo cho mọi vai trò, lịch cá nhân, rút tiền GV, báo cáo vi phạm, nhật ký quản trị, upload video.
