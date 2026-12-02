# Seed dữ liệu lớn (LOCAL/DEV)

Bổ sung lên nền seed Go (`go run ./cmd/seed`) một bộ dữ liệu giả **có nghĩa** phủ toàn bộ hệ thống
(~35.000 dòng / ~120 bảng). Không dùng cho staging/production.

```bash
go run ./cmd/seed                                          # 1. seed nền (roles, permissions, demo Go)
python3 scripts/seed_rich/gen_seed.py > scripts/seed-rich-demo.sql   # 2. sinh SQL (sinh lại mỗi ngày nạp: lịch học căn theo thứ của hôm nay)
docker exec -i study_postgres psql -q -U study_user -d study_db -v ON_ERROR_STOP=1 < scripts/seed-rich-demo.sql
```

- Idempotent: UUID cố định (uuid5) + `ON CONFLICT DO NOTHING`, chạy lại không nhân bản.
- Thời gian tương đối theo `now()`/`current_date`; cuối file tính lại bộ đếm (học viên, rating, member_count, rank BXH...).
- Mật khẩu mọi tài khoản mới = mật khẩu demo của seed Go (`seeds.DemoPassword`).

## Tài khoản

| Vai trò | Email | Ghi chú |
|---|---|---|
| Học viên | `hocvien01..60@demo.com` | 58 khoá (`hocvien58` bị khoá, `hocvien59` chưa xác thực, `hocvien60` lâu không đăng nhập). Nhiều lớp nhất: `hocvien12`, `hocvien57` |
| Giáo viên | `giaovien01..12@demo.com` | Đã duyệt, có khoá học, lớp, ví/rút tiền |
| Ứng viên GV | `ungvien01..03@demo.com` | 2 chờ duyệt, 1 bị từ chối |
| Phụ huynh | `phuhuynh01..15@demo.com` | Liên kết 1–3 con, có đơn xin nghỉ, thông báo về con |
| Quản trị | `quantri01..02@demo.com` | SYSTEM_ADMIN |

Tài khoản seed Go (`student1..3`, `teacher1..2`, `parent1`, `admin`) cũng được gắn thêm lớp, đơn hàng, nhóm, con.

## Dữ liệu có gì

- 4 tổ chức mới (trung tâm, bootcamp, trường THCS) + vai trò tổ chức; 8 danh mục, 32 tag.
- 28 khoá học (22 published, nháp/chờ duyệt/từ chối/lưu trữ), ~330 bài học có video, bài đọc, quiz cuối chương (câu hỏi thật + giải thích), bài tập code chấm tự động.
- 12 lớp học (đang chạy, sắp khai giảng, đã kết thúc) với lịch, ~270 buổi, livestream (đã kết thúc/đang live/sắp tới) + bản ghi, chat, bảng trắng, điểm danh, bài tập/bài nộp/điểm, tổng kết, xin gia hạn, xin nghỉ.
- ~330 đơn hàng trải 7 tháng (mọi trạng thái, voucher, hoàn tiền) → báo cáo doanh thu; ghi danh + tiến độ, chứng chỉ, quiz attempts, phân tích phiên học.
- Đánh giá, thảo luận/hỏi đáp, diễn đàn, ghi chú, wishlist, giỏ hàng.
- Bạn bè, chặn, nhóm học, hội thoại 1-1/nhóm (reaction, file, mention).
- Thành tích, streak/điểm danh ngày, BXH tuần/tháng/all-time, ví xu, phần thưởng, voucher của tôi.
- 7 cuộc thi (quiz/code/mixed, mọi trạng thái) có bài nộp, xếp hạng, giải thưởng.
- Thông báo cho mọi vai trò, lịch cá nhân, rút tiền GV, báo cáo vi phạm, nhật ký quản trị, upload video.

## Demo màn nhịp học AI

Sau seed nền, nạp thêm dữ liệu cho màn học và báo cáo AI:

```bash
python3 scripts/seed_rich/study_assist_demo.py           # xem quy mô, chưa ghi dữ liệu
python3 scripts/seed_rich/study_assist_demo.py --apply   # nạp Postgres + Redis local
```

Script chỉ nhận `DB_HOST=localhost/127.0.0.1`, `DB_PORT=15432`, `DB_NAME=study_db` và Redis của `study_redis` ở cổng `16380`. Tự đọc thông tin đăng nhập từ `.env`, không in khóa/mật khẩu ra log. Không chạy cho production.

- Dùng các tài khoản học viên demo có sẵn, bổ sung ghi danh cho lớp mô phỏng tối đa 32 học viên mỗi khóa có video.
- 54 bài học có lịch sử tương tác, quiz đúng/sai/hết giờ; có thêm báo cáo cho các phòng live hiện có. Không tạo phòng LiveKit mới và không gửi thông báo.
- PostgreSQL giữ các phiên/sự kiện demo; Redis cung cấp báo cáo qua API thật. Các hàng mô phỏng có `is_demo=true` để giao diện ghi rõ **Dữ liệu demo**.
- UUID cố định, kiểm tra trùng bản ghi và `HSETNX`: chạy lại không nhân đôi phiên học/sự kiện. Chỉ làm mới nội dung các ticket giả do chính script tạo; không ghi đè đáp án thật của người học.
- Báo cáo Redis lưu 24 giờ. Khi hết hạn, chạy lại `--apply` để có dữ liệu minh họa mới.

Xem tại `http://localhost:3000/teacher/study-insights`, đăng nhập tài khoản seed `teacher1@demo.com` với mật khẩu demo trong `seeds.DemoPassword`. Chọn menu **Nhịp học AI**; có tìm kiếm, lọc học viên cần ôn, chi tiết câu hỏi và xuất JSON.

## Lưu ý cơ sở dữ liệu

`point_transactions` bị bỏ qua: FK `fk_user_points_transactions` đang trỏ `user_points(id)` thay vì
`user_points(user_id)`, nên app cũng không ghi được lịch sử điểm — cần sửa migration.
