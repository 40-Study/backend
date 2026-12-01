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
> không có `PORT`. Nếu GitHub OAuth App local đã đăng ký callback `http://localhost:5000/oauth/github/callback`,
> hãy sửa thành `http://localhost:5001/oauth/github/callback`.

Thiếu nhóm `RABBITMQ_*` thì backend vẫn chạy nhưng báo `403 username or password
not allowed`, kèm theo đó là queue bài tập / chứng chỉ / lời mời phụ huynh không
hoạt động.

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
