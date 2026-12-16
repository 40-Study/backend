# Đo tải backend bằng k6 (CHỈ DB LOCAL)

Bộ đo bốn đường nóng của backend, mỗi kịch bản chạy ở nhiều bậc người dùng ảo (VU), mỗi bậc là một lần chạy k6
riêng trong 2 phút, có ghi CPU/RAM của backend, PostgreSQL, k6 và Judge0.

| Mã | Kịch bản | Endpoint | Hành vi một VU | Bậc VU |
|---|---|---|---|---|
| K1 | Khách duyệt danh mục | `GET /api/courses`, `GET /api/courses/slug/:slug` | danh sách → nghỉ 1 s → chi tiết → nghỉ 1 s | 10, 50, 100, 200 |
| K2 | Ghi tiến độ video | `PUT /api/lessons/:lessonId/progress` | gửi tiến độ mỗi 10 s như trình phát web | 10, 50, 100, 200 |
| K3 | Nộp bài code 20 test | `POST /api/lessons/:lessonId/exercises/:id/submit` | nộp Python, chờ Judge0 chấm đủ 20 test, nghỉ 10 s | 1, 5, 10, 20 |
| K4 | Vào phòng học | `POST /api/livestream/:id/join` | vào phòng (ký token LiveKit), nghỉ 5 s, lặp | 10, 50, 100, 200 |

Không đo luồng AI (chat, AI Studio): thời gian phụ thuộc dịch vụ mô hình bên ngoài.

## Chuẩn bị

Tuyệt đối không bắn tải vào DB chung của nhóm (ngrok). Mọi biến `DB_*` phải trỏ PostgreSQL local.

1. Seed nền + `scripts/seed_rich` + `scripts/seed_bulk` vào DB local (khoảng 380 tài khoản, 69 khoá published).
   Hai script seed cũ thiếu cột `orders.buyer_id`, `orders.beneficiary_user_id` mới thêm: khi nạp, tạo tạm một
   trigger `BEFORE INSERT ON orders` gán hai cột này bằng `user_id`, nạp xong thì xoá.
2. `psql -h 127.0.0.1 -U study_user -d study_db -v ON_ERROR_STOP=1 -f perf/fixtures.sql`
   (bài code 20 test, ghi danh nhóm học viên vào khoá đích, nới sức chứa phòng live).
3. Xuất danh sách cho k6 vào `perf/k6/data/` (bản trong repo khớp bộ seed hiện tại):

   ```bash
   Q() { psql -h 127.0.0.1 -U study_user -d study_db -Atc "$1"; }
   Q "select email from users where (email like 'seed+hs%@40study.test' or email like 'hocvien%@demo.com') and is_active and is_verified and locked_at is null and deleted_at is null order by email" > perf/k6/data/students.txt
   Q "select l.id from sections s join lessons l on l.section_id=s.id where s.course_id='d22a8be9-3b9b-5536-9cb4-66e86c1df5cb' and s.deleted_at is null order by s.display_order,l.display_order" > perf/k6/data/lessons.txt
   Q "select slug from courses where status='published' and deleted_at is null order by slug" > perf/k6/data/slugs.txt
   ```
4. Build và chạy backend với DB local, tin proxy 127.0.0.1 (k6 gửi `X-Forwarded-For` riêng cho từng học viên khi
   đăng nhập, giống backend đứng sau nginx; nhờ vậy giới hạn 5 lần/phút/IP của `/login` không chặn bước chuẩn bị):

   ```bash
   go build -o tmp/api-perf.exe ./cmd/api
   DB_HOST=127.0.0.1 DB_PORT=5432 DB_NAME=study_db DB_USER=study_user DB_PASSWORD=... \
   TRUSTED_PROXIES=127.0.0.1/32,::1/128 ./tmp/api-perf.exe
   ```

## Chạy

```bash
K6=k6 bash perf/run_all.sh results/<ngày> 1      # lượt 1
K6=k6 bash perf/run_all.sh results/<ngày> 2      # lượt 2
python perf/analyze.py perf/results/<ngày> <thư mục ảnh>   # bảng Markdown + biểu đồ p95
```

Một kịch bản lẻ: `cd perf/k6 && k6 run -e VUS=50 -e DURATION=2m k2-progress.js`.

Số liệu chỉ tính pha đo (scenario `main`); các lần đăng nhập ở `setup()` không tính.

Thông lượng tối đa của K1 (không nghỉ): `cd perf/k6 && k6 run -e THINK=0 -e VUS=25 -e DURATION=1m k1-catalog.js`.

## Kết quả 16/12/2026

Số liệu thô ở `results/2026-12-16/` (JSON của k6, log, CSV tài nguyên; `k1-max_*` là K1 không nghỉ).
Phát hiện chính:

- K1 p95 ≈ 7 ms tới 200 VU. Không nghỉ: 1.665 req/s ở 10 VU nhưng tụt còn 652 ở 25 VU và 308 ở 50 VU.
- K2 p95 vượt 300 ms từ 50 VU (452 ms), 1,22 s ở 200 VU; trung vị luôn ≈ 14 ms.
- Nguyên nhân K1/K2/K4: `SetMaxIdleConns(10)` trong `internal/database/postgres.go`. Quá 10 truy vấn song song thì
  kết nối dư bị đóng và phải mở lại: K1 không nghỉ 25 VU mở 1.136 phiên PostgreSQL mới trong 30 s (10 VU: 3 phiên);
  mở một kết nối trên máy đo (PG 18 Windows) mất trung vị 43 ms so với 0,12 ms một truy vấn.
- K3: Judge0 `COUNT=1` (một worker) nên chấm tuần tự: 6,5 s khi 1 người nộp, p95 15,7 s ở 5 VU, 68,8 s ở 20 VU
  (7–19% yêu cầu lỗi, chạm trần chờ 90 s).
