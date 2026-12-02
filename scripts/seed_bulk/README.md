# seed_bulk — dữ liệu test số lượng lớn (CHỈ DB LOCAL)

Bơm thêm một bộ dữ liệu tiếng Việt "như thật" để test website: giáo viên, học sinh, phụ huynh, khoá học,
lớp học, phòng live, bài tập, điểm, điểm danh, phiên học. Chạy **sau** seed nền (`go run ./cmd/seed`), có thể
chạy cùng/sau `scripts/seed_rich` — hai bộ dùng UUID namespace và email khác nhau, không đè lên nhau.

```bash
cd backend/scripts/seed_bulk
./run.sh             # nạp (idempotent: chạy lại không nhân đôi)
./run.sh --refresh   # xoá dữ liệu seed_bulk rồi nạp lại -> ngày giờ (lịch, buổi live, phiên học) tính lại theo hôm nay
./run.sh --reset     # chỉ xoá dữ liệu seed_bulk
```

`run.sh` sinh SQL bằng `gen_bulk.py` rồi nạp qua `docker exec study_postgres psql` (đổi bằng biến
`SEED_PG_CONTAINER`, `SEED_DB_USER`, `SEED_DB_NAME`). Cần Python 3, không cần thư viện ngoài.

- **Idempotent**: UUID cố định (uuid5) + `ON CONFLICT DO NOTHING`. Mọi tài khoản có email `seed+<mã>@40study.test`.
- **Thời gian tương đối** theo `now()`/`current_date` lúc nạp. Dữ liệu "cũ dần" theo ngày; khi muốn buổi live/lịch
  khớp hôm nay thì chạy `--refresh`. 3 phòng live ở trạng thái `live` được tạo lúc nạp (không có LiveKit room thật).
- `--reset` chỉ xoá các dòng có id do script tạo. Nếu app đã tạo dữ liệu tham chiếu tới chúng (ví dụ đánh giá buổi học,
  đơn hàng của tài khoản seed), lệnh có thể báo lỗi khoá ngoại — xoá các dòng đó trước.

## Mật khẩu

Mọi tài khoản seed_bulk dùng **chung mật khẩu demo của seed Go** (hằng `DemoPassword` trong
`backend/internal/database/seeds/demo_helpers.go`) — script copy hash từ `student1@demo.com`.

## Tài khoản

| Vai trò | Email | Ghi chú |
|---|---|---|
| Giáo viên | `seed+gv01..gv10@40study.test` | Đã duyệt. `gv01` Tin học/Scratch, `gv02` Python (nhiều lớp nhất), `gv03` C++ HSG (có phòng đang live), `gv04` Web, `gv05` Toán, `gv06` Tiếng Anh (có phòng đang live), `gv07` Văn phòng, `gv08` AI, `gv09` Arduino, `gv10` Kỹ năng |
| Học sinh | `seed+hs001..hs080@40study.test` | 11–20 tuổi, mỗi em 1–7 lớp (TB 3,3), ghi danh 2–8 khoá (TB 4,7), có bài nộp, quiz, điểm danh, phiên học 35 ngày gần nhất |
| Phụ huynh | `seed+ph01..ph30@40study.test` | Liên kết **active, đủ quyền** với 1–3 con (`ph01` → `hs001, hs002`; `ph06` → 3 con) |

## Quy mô (một lần nạp)

| Loại | Số lượng |
|---|---|
| Giáo viên / học sinh / phụ huynh | 10 / 80 / 30 (60 liên kết phụ huynh–con) |
| Danh mục mới | 4 (Tin học phổ thông, Toán & Tư duy, Ngoại ngữ, Kỹ năng học tập) |
| Khoá học | 25 (23 published, 1 chờ duyệt, 1 nháp), 97 chương, 342 bài giảng, 606 nội dung (video/bài đọc/quiz), 97 quiz, 388 câu hỏi |
| Lớp học | 20, 30 lịch tuần, 314 buổi học, 267 lượt ghi danh lớp |
| Phòng live (`livestream_sessions`) | 264: 126 đã kết thúc, 3 đang live, 121 sắp tới, 14 huỷ; 1.540 participants (joined_at/left_at), 705 tin nhắn chat |
| Bài tập | 100 (homework/live_coding/project, có test case), 751 bài nộp, 773 điểm (bài tập + giữa kỳ) |
| Ghi danh khoá | 375, 3.237 tiến độ bài học, 892 lượt làm quiz |
| Điểm danh | 2.026 |
| Phiên học (`learning_sessions`) | ~2.800 đã kết thúc (focus_score, active_seconds, label) + ~14.000 sự kiện |
| Khác | 111 đánh giá khoá học, ~120 thông báo con vắng/đi muộn cho phụ huynh |

## File

- `catalog.py` — nội dung: giáo viên, khoá học/chương/bài, ngân hàng câu hỏi, bài tập code.
- `gen_bulk.py` — sinh SQL (`--reset` để sinh lệnh xoá).
- `run.sh` — sinh + nạp.
