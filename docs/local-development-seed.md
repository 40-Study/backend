# Chạy local & seed dữ liệu demo

Hướng dẫn dựng đủ backend + dữ liệu demo để web có nội dung hiển thị.

## 1. Hạ tầng

```bash
cd backend
docker compose up -d postgres redis minio minio_createbuckets rabbitmq
```

Bốn service này là đủ cho luồng duyệt khoá học / đăng nhập. Các service còn lại
trong `docker-compose.yaml` (judge0, livekit, nginx, mbbank-api) chỉ cần khi làm
việc với chấm bài, livestream hoặc thanh toán.

## 2. Cấu hình `.env`

Các biến host phải trỏ về máy local:

```
PORT=5001
DB_HOST=localhost
REDIS_HOST=localhost
MINIO_HOST=localhost

RABBITMQ_HOST=localhost
RABBITMQ_PORT=5672
RABBITMQ_USER=guest
RABBITMQ_PASSWORD=guest
RABBITMQ_VHOST=/
```

> `PORT=5001` chỉ áp dụng cho dev local (macOS AirPlay chiếm cổng 5000; web `.env.example` cũng trỏ về 5001).
> Production giữ `PORT` riêng của nó (hiện 5000, khớp upstream trong `nginx/nginx.conf`); đổi cổng prod
> phải sửa `.env` prod và nginx trong cùng một lần deploy. Giá trị mặc định trong code vẫn là 5000 khi
> không có `PORT`. Nếu GitHub OAuth App local đã đăng ký callback `http://localhost:5000/api/auth/oauth/github/callback`,
> hãy sửa thành `http://localhost:5001/api/auth/oauth/github/callback` (xem `docs/oauth-setup.md`).

Thiếu nhóm `RABBITMQ_*` thì backend vẫn chạy nhưng báo `403 username or password
not allowed`, kèm theo đó là queue bài tập / chứng chỉ / lời mời phụ huynh không
hoạt động.

### URL file cho điện thoại/máy khác (`MINIO_PUBLIC_ENDPOINT`)

Mọi URL file trả cho client (ảnh upload, presigned tải tài liệu bài học, URL upload video) dựng từ
`MINIO_PUBLIC_ENDPOINT`; để trống thì dùng địa chỉ nội bộ `MINIO_HOST:MINIO_PORT` (`internal/storage/public_url.go`).
Với `MINIO_HOST=localhost` và biến này trống, URL có dạng `http://localhost:9000/...`: chỉ chính máy chạy backend
mở được, điện thoại hay máy khác thì không. Đây là cấu hình, không phải lỗi code.

- Ngoài `ENVIRONMENT=dev|test`, backend dừng khởi động nếu thiếu `MINIO_PUBLIC_ENDPOINT`
  (`internal/config/minio_public_endpoint.go`).
- Presigned URL (tài liệu bài học, đính kèm tin nhắn, PDF chứng chỉ, part upload video) được ký thẳng với host của
  `MINIO_PUBLIC_ENDPOINT` (`internal/storage/presign_public_client.go`); host nằm trong chữ ký
  (`X-Amz-SignedHeaders=host`) nên đường đi tới MinIO phải giữ nguyên header `Host` (không viết lại `Host`), không thì
  MinIO trả `SignatureDoesNotMatch`. Chỉ dùng scheme + host của biến này cho URL ký sẵn: MinIO phải được phục vụ ở gốc
  của host, tiền tố path (vd `https://cdn/x/minio`) chỉ áp cho URL không chữ ký và backend in cảnh báo khi khởi động.
- `MINIO_REGION` (mặc định `us-east-1`) phải khớp region của server MinIO; lệch thì mọi URL presigned bị từ chối.
  Ký URL không gọi mạng tới `MINIO_PUBLIC_ENDPOINT` nên container backend không cần với tới host công khai.
- Thử trên điện thoại cùng mạng LAN khi backend chạy trên máy (như mục 4): đặt `MINIO_PUBLIC_ENDPOINT` là địa chỉ mà
  điện thoại mở được, ví dụ `http://<IP LAN của máy>:<MINIO_API_HOST_PORT>`.

## 3. Seed dữ liệu

```bash
go run ./cmd/seed              # roles/permissions + toàn bộ dữ liệu demo
go run ./cmd/seed -mode=base   # chỉ roles/permissions
```

Command từ chối chạy khi `ENVIRONMENT=prod` để tránh nạp tài khoản/mật khẩu demo
vào database thật. Trường hợp đặc biệt bắt buộc phải seed production cần truyền
`-allow-production` một cách tường minh.

Seeder idempotent — chạy lại nhiều lần không sinh bản ghi trùng (tra theo email,
slug, code trước khi tạo).

Dữ liệu sinh ra: 6 user, 2 tổ chức, 6 danh mục, 21 tag, 5 khoá học kèm chương +
bài học + nội dung bài học, 4 lượt ghi danh kèm tiến độ, 3 voucher.

### Bài code để thử editor và máy chấm

`SeedDemoCodePractice` lấy đề từ ngân hàng đề `internal/database/seeds/demo_code_bank_data.go`
(29 đề stdin/stdout: 10 dễ, 10 trung bình, 9 khó, 159 test, test đầu công khai, có test ẩn) và tạo:

- 5 cuộc thi CODING công khai: 4 đang mở (cơ bản, chuỗi & mảng, giải thuật nâng cao, sprint 60 phút)
  và 1 sắp mở. Lịch tính lại theo lúc seed nên chạy lại seed là cuộc thi lại đang mở.
- 8 bài code về nhà cho mỗi lớp **active, đã khai giảng, do tài khoản `@demo.com` tạo** (gồm lớp của `-mode=scale`;
  lớp của người khác trên DB dùng chung không bị đụng): còn hạn, sắp hết hạn, quá hạn nhưng cho nộp muộn (sẽ kích hoạt
  thông báo quá hạn cho phụ huynh), và một bài hẹn giờ công bố. Ngôn ngữ: Python, JavaScript, C++, Java, Go.
- Đề và test chỉ được tạo một lần: sửa ngân hàng đề không cập nhật DB đã seed (xoá bài/cuộc thi cũ rồi seed lại). Lịch
  (hạn nộp, giờ mở cuộc thi) thì tính lại theo hôm nay mỗi lần seed.

Đầu ra mong đợi không viết tay. Sửa hoặc thêm đề trong `scripts/seed_code_bank/problems_*.py` rồi sinh lại:

```bash
python3 scripts/seed_code_bank/gen_code_bank.py --judge0 http://localhost:2358
```

Script chạy lời giải mẫu của từng đề để sinh output, chạy lại trên Judge0 (Python 3.8, CPU 2 giây như lúc chấm thật) và dừng nếu có test
không Accepted, rồi ghi lại file Go. Bỏ `--judge0` nếu không có máy chấm (chỉ chạy cục bộ).

## 4. Chạy server

```bash
go run ./cmd/api    # backend :5001, tự AutoMigrate khi khởi động
```

## 5. Tài khoản demo

Mật khẩu chung: `Demo@123`

| Email | Vai trò |
|-------|---------|
| admin@demo.com | SYSTEM_ADMIN |
| teacher1@demo.com | TEACHER (Nguyễn Văn A) |
| teacher2@demo.com | TEACHER (Trần Thị B) |
| student1@demo.com | STUDENT (Lê Văn C) — đã ghi danh 3 khoá |
| student2@demo.com | STUDENT (Phạm Thị D) — đã ghi danh 1 khoá |
| parent1@demo.com | PARENT (Hoàng Văn E) |
| student6@demo.com | STUDENT (Ngô Minh Khôi) — chỉ học trong lớp tổ chức của teacher1, không ghi danh khoá |
| student7@demo.com | STUDENT (Lý Thanh Mai) — chỉ học trong lớp; phụ huynh đã tắt liên hệ giáo viên |
| student8@demo.com | STUDENT (Trịnh Quốc Bảo) — chỉ học trong lớp; đã chặn teacher1 |
| student9@demo.com | STUDENT (Phạm Gia Huy) — chỉ ở lớp cá nhân (không khoá, không tổ chức) của teacher1: không vào danh bạ, nhắn không được |
| parent2@demo.com | PARENT (Ngô Văn Hùng) — cha của student6, cho phép liên hệ giáo viên |
| parent3@demo.com | PARENT (Lý Thị Hoa) — mẹ của student7, đã tắt liên hệ giáo viên |
| teacher3@demo.com | TEACHER + STUDENT (Đặng Thu Trang) — hai vai trò: học viên trong lớp tổ chức của teacher1, đồng thời dạy lớp tổ chức riêng có student6 |
| student10@demo.com | STUDENT + PARENT (Vũ Thị Lan) — học viên trong lớp của teacher1 và phụ huynh (cho phép liên hệ giáo viên) của student11: MỘT dòng gộp trong danh bạ |
| student11@demo.com | STUDENT (Đỗ Minh Quân) — học viên lớp của teacher1, con của student10 |

student6..9 và parent2..3 dựng danh bạ nhắn tin của teacher1 (`GET /api/teachers/me/contacts`): student6, student7, student8 và parent2 có trong danh bạ; parent3 bị ẩn; student9 không có trong danh bạ (lớp cá nhân không cấp quyền nhắn); student8 hiện nhưng nhắn không được vì đã chặn.

Hai ca kiểm tra trên trình duyệt (cùng mật khẩu `Demo@123`):

- **Hai vai trò** — đăng nhập `teacher3@demo.com`, đổi vai trò đang dùng giữa TEACHER và STUDENT: hộp thoại tin nhắn và nhãn vai trò phải đổi theo. Vai TEACHER: danh bạ có student6 và parent2. Teacher1 thấy teacher3 như một học viên.
- **Dòng gộp** — đăng nhập `teacher1@demo.com`, mở danh bạ: student10 chỉ MỘT dòng, hiện ở cả tab Học viên (ngữ cảnh lớp) lẫn tab Phụ huynh (con: student11).

Endpoint login yêu cầu `device_info.device_id` là UUID hợp lệ:

```json
{
  "email": "student1@demo.com",
  "password": "Demo@123",
  "device_info": { "device_id": "<uuid>", "device_name": "Chrome", "os": "windows" }
}
```

Login có rate limit — gọi liên tiếp nhiều tài khoản sẽ nhận `429`, chờ rồi thử lại.

## 6. Web

Trong `web/.env`:

```
NEXT_PUBLIC_API_URL=http://localhost:5001/api
```

```bash
cd web && npm install && npm run dev   # :3000
```

Backend đã bật CORS cho `http://localhost:3000` kèm credentials.
