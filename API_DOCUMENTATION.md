# 40Study LMS - API Documentation

> Tài liệu tổng hợp tất cả API endpoints và phân tích các tính năng còn thiếu cho hệ thống LMS hoàn chỉnh.
>
> Cập nhật: 2026-04-10

---

## Mục lục

1. [Tổng quan](#tổng-quan)
2. [API Endpoints hiện có](#api-endpoints-hiện-có)
3. [Phân tích tính năng còn thiếu](#phân-tích-tính-năng-còn-thiếu)
4. [Đề xuất API mới](#đề-xuất-api-mới)

---

## Tổng quan

### Thống kê

| Metric | Số lượng |
|--------|----------|
| Tổng số endpoints | 200+ |
| Router files | 27 |
| Handler files | 43 |
| DTO files | 40+ |
| Public endpoints | ~40 |
| Auth-required endpoints | ~160 |

### Modules chính

1. Authentication & Authorization
2. Courses & Learning Content
3. Classes & Students
4. Orders, Payments & Cart
5. Livestream & Interactive Features
6. Assignments & Submissions
7. Role-Based Access Control
8. Gamification & Analytics
9. Wallet & Transactions
10. Notifications & Communication

---

## Định dạng lỗi chung

Mọi phản hồi lỗi (status >= 400) là JSON `{ "code", "message" }` (middleware `internal/middleware/error_response_format.go`):

- `code`: mã ổn định để client rẽ nhánh. Handler đã gửi `code` thì giữ nguyên; thiếu thì lấy mã trần trong `message`/`error` (vd `LIVESTREAM_STATE_CONFLICT`, `LESSON_LOCKED`), nếu không có thì theo status: 400 `ERR_INVALID_REQUEST` (có `errors[]` thì `ERR_VALIDATION`), 401 `ERR_UNAUTHORIZED`, 403 `ERR_FORBIDDEN`, 404 `ERR_NOT_FOUND`, 405 `ERR_METHOD_NOT_ALLOWED`, 409 `ERR_CONFLICT`, 422 `ERR_VALIDATION`, 426 `ERR_UPGRADE_REQUIRED`, 5xx `ERR_INTERNAL`, 4xx khác `ERR_CLIENT_<status>`.
- 429 của bộ giới hạn tần suất / khoá đăng nhập (`{ error, retry_after }`, không có `code`) đi qua nguyên vẹn để client hiện "thử lại sau N giây"; 429 nghiệp vụ có `code` thì chuẩn hoá như lỗi khác.
- `message`: câu tiếng Việt hiện thẳng cho người dùng; câu tiếng Việt handler đã gửi (ở `message` hoặc `error`) được giữ nguyên. Ngoại lệ: 403 của phòng live/chat/bảng trắng và mọi mã trần `LIVESTREAM_*` giữ mã trong `message` (`NOT_SESSION_MEMBER`, `KICKED`, `LIVESTREAM_STATE_CONFLICT`, ...) vì client phòng live đọc mã ở đó; `code` mang cùng giá trị.
- Lỗi nhập liệu thêm `errors: [{ field, tag, message }]`; `field` là tên JSON của trường (`memory_limit`), `message` tiếng Việt theo từng luật (required, min, max, oneof, email, ...). Body JSON sai kiểu một trường cũng ra `ERR_VALIDATION` kèm `errors[]` nêu trường đó.
- Chuỗi lỗi Go, SQL, validator không bao giờ tới client: bị thay bằng câu tiếng Việt và chỉ ghi log server (`[ERROR-HIDDEN]`). Câu nghiệp vụ tiếng Anh cũ vẫn nằm ở `error` cho client đang dịch theo câu đó. Lỗi Go trả về từ handler, panic và route không tồn tại cũng ra JSON này (không còn text thuần của Fiber).
- Điểm danh trùng (`POST /api/sessions/:sessionId/attendances` và bản hàng loạt): `409 { "code": "ATTENDANCE_ALREADY_RECORDED", "message", "student_id" }`, khác `409 CLASS_ARCHIVED`; cả khi hai request song song cùng ghi (vi phạm unique `idx_session_student`).

## API Endpoints hiện có

### 1. Authentication & Authorization

#### 1.1 Auth Core

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/auth/register/request` | RequestRegister | Gửi OTP đăng ký |
| POST | `/api/auth/register` | Register | Đăng ký (verify OTP) |
| POST | `/api/auth/login` | Login | Đăng nhập |
| POST | `/api/auth/select-role` | SelectRole | Chọn role khi login |
| POST | `/api/auth/select-org` | SelectOrg | **[Cần đăng nhập]** Đổi tổ chức đang hoạt động (giữ nguyên role), cấp lại token — KHÔNG phải bước 3 của login. (BLOCKER-1, review 260915: `select-role` luôn hoàn tất login trong một bước; endpoint này dùng SAU khi đã có access token, không dùng `session_token`.) |
| POST | `/api/auth/refresh-token` | RefreshToken | Làm mới access token |
| POST | `/api/auth/reset-password/request` | RequestPasswordReset | Gửi OTP reset password |
| POST | `/api/auth/reset-password` | ResetPassword | Reset password |
| GET | `/api/auth/system-roles` | GetSystemRoleOptions | Lấy danh sách system roles |

#### 1.2 OAuth

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/auth/oauth/:provider` | RedirectToProvider | Redirect tới OAuth provider |
| GET | `/api/auth/oauth/:provider/callback` | ProviderCallback | Callback từ OAuth |
| POST | `/api/auth/oauth/exchange` | ExchangeMobileCode | App mobile đổi mã một lần + PKCE lấy phiên (xem mục 04/12/2026) |
| GET | `/api/auth/linked-accounts` | ListLinkedAccounts | Lấy linked accounts |
| DELETE | `/api/auth/linked-accounts/:provider` | DisconnectProvider | Hủy liên kết OAuth |

#### 1.3 User Profile

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/auth/me` | GetMe | Lấy profile hiện tại |
| PUT | `/api/auth/me` | UpdateMe | Cập nhật profile |
| DELETE | `/api/auth/me` | DeleteAccount | Xóa tài khoản |
| GET | `/api/auth/my-roles` | GetMyRoles | Lấy roles của user |
| POST | `/api/auth/switch-role` | SwitchRole | Chuyển role |
| GET | `/api/auth/me/profiles` | GetMyProfiles | Lấy tất cả profiles |
| POST | `/api/auth/me/profiles` | CreateProfile | Tạo profile mới |
| DELETE | `/api/auth/me/profiles/:id` | DeleteProfile | Xóa profile |

#### 1.4 Devices & Sessions

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/auth/devices` | GetAllDevices | Lấy tất cả devices đã login |
| POST | `/api/auth/logout` | LogoutOneDevice | Logout 1 device |
| POST | `/api/auth/logout-all` | LogoutAll | Logout tất cả devices |
| PUT | `/api/auth/change-password` | ChangePassword | Đổi mật khẩu |

#### 1.5 Me Extra

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/me/children` | GetChildren | Lấy con (cho parent) |
| GET | `/api/me/organizations` | GetOrganizations | Lấy organizations |
| GET | `/api/me/org-roles` | GetMyOrgRoles | Lấy org roles |
| GET | `/api/me/system-roles` | GetMySystemRoles | Lấy system roles |

---

### 2. Role & Permission Management

#### 2.1 System Roles

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/system-roles` | GetAllSystemRoles | Lấy tất cả system roles |
| POST | `/api/system-roles` | CreateSystemRole | Tạo system role |
| GET | `/api/system-roles/:id` | GetSystemRole | Lấy system role theo ID |
| PUT | `/api/system-roles/:id` | UpdateSystemRole | Cập nhật system role |
| DELETE | `/api/system-roles/:id` | DeleteSystemRole | Xóa system role |
| PATCH | `/api/system-roles/:id/restore` | RestoreSystemRole | Khôi phục system role |
| GET | `/api/system-roles/:id/permissions` | GetSystemRolePermissions | Lấy permissions |
| POST | `/api/system-roles/:id/permissions` | AddPermissionsToSystemRole | Thêm permissions |
| PUT | `/api/system-roles/:id/permissions` | SetSystemRolePermissions | Set permissions |
| DELETE | `/api/system-roles/:id/permissions` | RemovePermissionsFromSystemRole | Xóa permissions |
| GET | `/api/system-roles/:system_role_id/users` | GetUsersBySystemRole | Lấy users có role |

#### 2.2 Organization Roles

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/org-roles` | CreateRole | Tạo org role |
| GET | `/api/org-roles` | GetAllRoles | Lấy tất cả org roles |
| GET | `/api/org-roles/:id` | GetRole | Lấy org role theo ID |
| PUT | `/api/org-roles/:id` | UpdateRole | Cập nhật org role |
| DELETE | `/api/org-roles/:id` | DeleteRole | Xóa org role |
| PATCH | `/api/org-roles/:id/restore` | RestoreRole | Khôi phục org role |
| GET | `/api/org-roles/:id/permissions` | GetRolePermissions | Lấy permissions |
| POST | `/api/org-roles/:id/permissions` | AddPermissionsToRole | Thêm permissions |
| PUT | `/api/org-roles/:id/permissions` | SetRolePermissions | Set permissions |
| DELETE | `/api/org-roles/:id/permissions` | RemovePermissionsFromRole | Xóa permissions |
| GET | `/api/org-roles/:role_id/users` | GetUsersWithOrgRoleSimple | Lấy users có role |

#### 2.2a Quyền tổ chức và vai mặc định (GD0, 04/12/2026)

Danh mục quyền phạm vi tổ chức (SSOT `data/permissions/org_owner_permissions.json`) nay có **30 quyền** (7 quyền cũ giữ nguyên
tên). Chỉ các quyền này gán được cho org role (`/api/org-roles/:id/permissions` trả `403` với quyền khác, kể cả admin) và chỉ
chúng được cộng vào quyền người dùng theo `active_org_id`. Quyền `*_MANAGE` bao hàm `*_VIEW` tương ứng ở các cổng sau này
(any-of). System role `ORG_OWNER` trong `data/roles.json` **không** được thêm quyền mới.

Mỗi tổ chức có 6 vai mặc định: `ORG_OWNER`, `ORG_ADMIN`, `ORG_ACADEMIC` (giáo vụ), `ORG_ACCOUNTANT` (kế toán), `ORG_TEACHER`,
`ORG_STUDENT` (hai vai cuối không mang quyền quản trị). Cột "Owner/Admin/Giáo vụ/Kế toán" là bộ quyền mặc định:

| Quyền | Mô tả | Trước GD0 | ORG_OWNER | ORG_ADMIN | ORG_ACADEMIC | ORG_ACCOUNTANT |
|-------|-------|-----------|-----------|-----------|--------------|----------------|
| `ORG_MEMBERS_MANAGE` | Mời giảng viên/học viên vào tổ chức hoặc xoá họ khỏi tổ chức | có | x | x |  |  |
| `ORG_ROLES_MANAGE` | Tạo và phân quyền các vai trò nội bộ (ví dụ: trợ giảng, quản lý lớp) | có | x | x |  |  |
| `ORG_PROFILE_MANAGE` | Sửa hồ sơ tổ chức (tên, mô tả, múi giờ) | mới | x | x |  |  |
| `ORG_AUDIT_VIEW` | Xem nhật ký hoạt động của tổ chức | mới | x | x |  |  |
| `ORG_INVITATIONS_MANAGE` | Gửi, thu hồi lời mời tham gia tổ chức | mới | x | x |  |  |
| `ORG_DASHBOARD_VIEW` | Xem trang tổng quan của tổ chức | mới | x | x | x | x |
| `ORG_COURSES_VIEW` | Xem các khoá học thuộc tổ chức | mới | x | x | x |  |
| `ORG_COURSES_MANAGE` | Tạo, sửa, giao người phụ trách các khoá học thuộc tổ chức | mới | x | x | x |  |
| `COURSES_APPROVE_OWN_ORG` | Duyệt các khoá học do giảng viên trong tổ chức tạo ra trước khi công khai | có | x | x | x |  |
| `COURSES_DELETE_ORG` | Quyền xoá hoặc lưu trữ các khoá học thuộc sở hữu của tổ chức | có | x | x |  |  |
| `ORG_CATEGORIES_MANAGE` | Tạo, sửa, xoá các danh mục khoá học nội bộ của tổ chức | có | x | x | x |  |
| `ORG_CLASSES_VIEW` | Xem các lớp học thuộc tổ chức | mới | x | x | x |  |
| `ORG_CLASSES_MANAGE` | Tạo, sửa, lưu trữ lớp học và gán giảng viên, học viên vào lớp của tổ chức | mới | x | x | x |  |
| `ORG_ASSIGNMENTS_MANAGE` | Quản lý bài tập và chấm điểm trong các lớp của tổ chức | mới | x | x | x |  |
| `ORG_SCHEDULE_MANAGE` | Quản lý lịch học, buổi học và giảng viên dạy thay của tổ chức | mới | x | x | x |  |
| `ORG_BRANCHES_MANAGE` | Quản lý chi nhánh và phòng học của tổ chức | mới | x | x | x |  |
| `ORG_STUDENTS_VIEW` | Xem danh sách và hồ sơ học viên của tổ chức | mới | x | x | x |  |
| `ORG_STUDENTS_MANAGE` | Thêm, sửa, xoá học viên khỏi tổ chức | mới | x | x | x |  |
| `TRACKING_VIEW_ORG_STUDENTS` | Xem tiến độ học tập của toàn bộ học viên thuộc tổ chức | có | x | x | x |  |
| `ORG_STUDENT_ALERTS_MANAGE` | Xem và xử lý cảnh báo học tập của học viên trong tổ chức | mới | x | x | x |  |
| `ORG_STAFF_VIEW` | Xem hồ sơ nhân sự của tổ chức | mới | x | x | x | x |
| `ORG_STAFF_MANAGE` | Tạo, sửa hồ sơ nhân sự của tổ chức | mới | x | x |  |  |
| `ORG_CONTRACTS_VIEW` | Xem hợp đồng của nhân sự trong tổ chức | mới | x | x |  | x |
| `ORG_CONTRACTS_MANAGE` | Tạo, sửa, chấm dứt hợp đồng của nhân sự trong tổ chức | mới | x | x |  |  |
| `ORG_TIMESHEETS_VIEW` | Xem bảng chấm công của nhân sự trong tổ chức | mới | x | x | x | x |
| `ORG_TIMESHEETS_APPROVE` | Duyệt bảng chấm công của nhân sự trong tổ chức | mới | x | x |  |  |
| `ORG_LEAVE_APPROVE` | Duyệt đơn xin nghỉ của giảng viên trong tổ chức | mới | x | x | x |  |
| `ORG_FINANCE_VIEW` | Xem tình hình tài chính (học phí, doanh thu) của tổ chức | mới | x | x |  | x |
| `ORG_PLATFORM_FEE_MANAGE` | Xem và thanh toán phí sàn của tổ chức | mới | x | x |  | x |
| `REPORTS_VIEW_ORG` | Xem báo cáo tổng quan về doanh thu và tăng trưởng của tổ chức | có | x | x |  | x |

- **Tạo tổ chức** (`POST /api/organizations`): **đổi hành vi**, tạo đủ 6 vai mặc định (trước: 3) với quyền như bảng trên.
- **Khởi động server** (backfill, idempotent, an toàn khi hai instance chạy cùng lúc, giới hạn 2 phút; lỗi chỉ ghi log): một
  câu truy vấn tìm tổ chức còn việc, chỉ xử lý các tổ chức đó. Tổ chức được bổ sung vai mặc định còn thiếu. Bộ quyền mặc định chỉ
  được cấp cho vai **do hệ thống tạo** (có dấu trong `org_role_permission_seeds`); vai cùng tên có sẵn từ trước (tổ chức tự tạo
  vai tên `ORG_ADMIN`..., vai mặc định đổi tên rồi tạo lại) bị bỏ qua và ghi log, không được nâng quyền. Quyền chưa từng cấp
  được cấp một lần, quyền người quản trị đã gỡ không bị cấp lại; riêng `ORG_OWNER` luôn được giữ đủ 30 quyền. Vai có sẵn từ
  trước mà đang mang `ORG_MEMBERS_MANAGE` được cấp thêm **một lần** `ORG_CLASSES_VIEW`, `ORG_CLASSES_MANAGE`,
  `ORG_ASSIGNMENTS_MANAGE`, `ORG_SCHEDULE_MANAGE`, `ORG_STUDENTS_VIEW`, `TRACKING_VIEW_ORG_STUDENTS`,
  `ORG_STUDENT_ALERTS_MANAGE`, `ORG_LEAVE_APPROVE` (các cổng lớp/học viên sẽ chuyển khỏi `ORG_MEMBERS_MANAGE`); vai tạo hoặc
  đặt quyền qua `/api/org-roles` từ bản này trở đi không nhận bước tương thích đó.
- **Tên vai giữ riêng**: `POST /api/org-roles` và `PUT /api/org-roles/:id` (đổi tên) với tên `ORG_OWNER`, `ORG_ADMIN`,
  `ORG_ACADEMIC`, `ORG_ACCOUNTANT`, `ORG_TEACHER`, `ORG_STUDENT` (không phân biệt hoa thường) bởi người không phải quản trị hệ
  thống: `400 ROLE_NAME_RESERVED`. Tạo/đổi tên **system role** thành các tên đó: `409 ERR_ROLE_NAME_EXISTS` (cả admin).
- **`PUT /api/organizations/:id`**: **đổi hành vi**, cần `ORG_PROFILE_MANAGE` (org role trong đúng tổ chức, đang chọn tổ chức
  đó) hoặc quản trị hệ thống; trước đây là `ORG_ROLES_MANAGE`.
- **`DELETE /api/organizations/:id`** (kể cả `hard_delete=true`): **đổi hành vi**, chỉ quản trị hệ thống
  (`SYSTEM_SETTINGS_MANAGE`). Chủ tổ chức và `ORG_ADMIN` nhận `403`.
- **Gán/gỡ vai `ORG_OWNER` qua API thành viên** (`POST /api/users/:user_id/org-roles`, `DELETE
  /api/users/:user_id/org-roles/:org_role_id`): **đổi hành vi**, người không phải quản trị hệ thống (kể cả chủ tổ chức,
  `ORG_ADMIN`) nhận `403 {"code": "USE_OWNERSHIP_TRANSFER"}` (chuyển quyền sở hữu là luồng riêng, xem §3c). Gỡ bản gán
  `ORG_OWNER` đang hiệu lực **cuối cùng** của một tổ chức còn hoạt động trả `409 {"code": "LAST_ORG_OWNER"}`, kể cả quản trị
  hệ thống (xoá tổ chức không bị ảnh hưởng).
- **`DELETE /api/auth/me`** (xoá tài khoản): **đổi hành vi**, người là chủ tổ chức duy nhất của một tổ chức còn hoạt động
  nhận `409 {"code": "LAST_ORG_OWNER"}`.
- **Tổ chức không còn hoạt động**: tổ chức đã xoá hoặc `status` khác `active` không cấp quyền tổ chức nào (cả
  `RequireOrgPermission` lẫn quyền theo `active_org_id`); quản trị hệ thống không bị ảnh hưởng.
- **Khoá vai `ORG_OWNER`** (`PUT /api/org-roles/:id` đổi tên, `DELETE /api/org-roles/:id`, `POST|PUT|DELETE
  /api/org-roles/:id/permissions`): **đổi hành vi**, trên org role tên `ORG_OWNER` người gọi không phải quản trị hệ thống
  (kể cả `ORG_ADMIN`/người có `ORG_ROLES_MANAGE`) nhận `403 {"code": "ORG_OWNER_ROLE_LOCKED", "message": "..."}`. Sửa mô tả
  (gửi lại đúng tên cũ) vẫn được. Quản trị hệ thống (`SYSTEM_SETTINGS_MANAGE`) không bị khoá. Các org role khác người có
  `ORG_ROLES_MANAGE` trong tổ chức (gồm `ORG_ADMIN`) sửa được, trong phạm vi 30 quyền tổ chức.
- **`RequireOrgPermission`** (`PUT /api/organizations/:id`, `GET /api/organizations/:organization_id/classes` (nay `RequireOrgAnyPermission`, mục 2.2b),
  `.../members`, `.../roles/:role_id/users`, `.../user-lookup`): **đổi hành vi**, chỉ qua khi (1) vai đang chọn là quản trị hệ
  thống (system role đang chọn mang `SYSTEM_SETTINGS_MANAGE` và quyền yêu cầu), hoặc (2) người dùng có quyền yêu cầu qua
  **org role đang active trong đúng tổ chức trên URL** và `active_org_id` trong token là tổ chức đó. Trước đây quyền tổ chức
  đến từ **system role** (vd system role `ORG_OWNER`) được cho qua ở mọi tổ chức; nay bị `403`. Chủ tổ chức thật (org role
  `ORG_OWNER`/`ORG_ADMIN` của tổ chức đó, đã chọn tổ chức) không bị ảnh hưởng.
- **Quyền tổ chức từ system role** (`GET /api/auth/me/permissions`, `RequirePermissions`, kiểm quyền trong handler): **đổi
  hành vi**, quyền phạm vi tổ chức (bảng trên) đến từ system role chỉ được tính khi vai đang chọn là quản trị hệ thống
  (`SYSTEM_SETTINGS_MANAGE`). Người giữ system role `ORG_OWNER` mà không có org role ở tổ chức đang chọn không còn thấy/không
  còn dùng được quyền `ORG_*`; quyền system khác (vd của `TEACHER`) giữ nguyên.
- **Đăng nhập / đổi vai**: `ORG_ADMIN`, `ORG_ACADEMIC`, `ORG_ACCOUNTANT` chọn được qua `switch-role`/`select-role`
  (`role_type: "organization"`), thành claim `active_role`. Chúng không mang quyền system role nào (kể cả khi người dùng giữ
  `TEACHER`) và **bị** khoá phí sàn của tổ chức đang chọn như `ORG_OWNER`: tổ chức hết hạn thì chỉ đọc (GET/HEAD qua, ghi
  `403 PLATFORM_FEE_EXPIRED`), xem mục "Phí sàn theo kỳ".

#### 2.2b Ai quản lý lớp, bài tập, lịch, đơn nghỉ, học viên của tổ chức (GD0 B0b, 04/12/2026)

**Đổi hành vi**: các luồng dưới đây trước dùng `ORG_MEMBERS_MANAGE` (quyền quản lý **thành viên**) làm cổng "quản trị tổ chức của
lớp", riêng trang quản lý bài tập dùng tên vai `ORG_OWNER`. Nay mỗi luồng đi theo quyền riêng (any-of), xét bằng **org role
active trong tổ chức sở hữu tài nguyên** (tổ chức của lớp, không theo `active_org_id` của token), tổ chức chưa xoá và
`status = active`. System role (kể cả system role `ORG_OWNER`) không bao giờ được tính; lớp cá nhân (`organization_id` rỗng)
không thuộc quyền tổ chức nào. `ORG_MEMBERS_MANAGE` nay chỉ còn dùng cho quản lý thành viên.

**Phí sàn (quyết định 04/12)**: lớp của tổ chức đang hết hạn phí sàn là **chỉ đọc** với vai tổ chức. Cột "Đọc" vẫn hoạt động
(chi tiết/danh sách lớp, học viên, lịch, buổi, điểm danh (xem), đơn vắng (xem), bài tập/thống kê/danh sách học viên của bài,
`scope=org` với `can_write: false`, danh sách học viên/cảnh báo/ngưỡng); cột "Ghi" trả `403 PLATFORM_FEE_EXPIRED` (kiểm quyền
trước, người ngoài vẫn `404`). Giảng viên (system `TEACHER`, giảng viên lớp, trợ giảng, người dạy thay, người tạo lớp, chủ khoá)
vẫn bị khoá toàn bộ như trước. Middleware `PlatformFeeLock` (theo tổ chức đang chọn trong token) không đổi.

| Luồng | Đọc | Ghi |
|-------|-----|-----|
| Lớp: `GET /api/classes`, `/api/classes/:id`, học viên, giảng viên, `can_manage`/`can_assign_teachers`, sửa/kích hoạt/lưu trữ lớp, gán giảng viên, ghi danh, chấm điểm, gán/gỡ nội dung bài học vào lớp (`/api/lesson-contents/:id/classes`) | `ORG_CLASSES_VIEW` \| `ORG_CLASSES_MANAGE` | `ORG_CLASSES_MANAGE` |
| Tạo lớp trong tổ chức (`POST /api/classes` có `organization_id`) | - | `ORG_CLASSES_MANAGE`, **hoặc** vai `ORG_TEACHER` active trong tổ chức (giảng viên tự mở lớp). Chỉ là thành viên (kế toán, học viên, vai không có quyền) → `403 NOT_ORG_MEMBER` (trước: mọi thành viên active). GD1 B1c: không còn đòi hồ sơ giảng viên; `primary_teacher_id` chỉ cho `ORG_CLASSES_MANAGE` (xem "Tạo lớp tổ chức (GD1 B1c)") |
| `GET /api/organizations/:organization_id/classes` (`RequireOrgAnyPermission`, `active_org_id` phải khớp) | `ORG_CLASSES_VIEW` \| `ORG_CLASSES_MANAGE` | - |
| Lịch, buổi học, điểm danh, đơn vắng của học viên (`/api/classes/:id/schedules`, `/sessions`, `/attendances`, absence requests) | `ORG_CLASSES_VIEW` \| `ORG_CLASSES_MANAGE` \| `ORG_SCHEDULE_MANAGE` | `ORG_CLASSES_MANAGE` \| `ORG_SCHEDULE_MANAGE` |
| Bài tập: xem bài/đáp án/bài nộp để chấm, thống kê, danh sách học viên của bài, `scope=org` | `ORG_CLASSES_VIEW` \| `ORG_CLASSES_MANAGE` \| `ORG_ASSIGNMENTS_MANAGE` | `ORG_ASSIGNMENTS_MANAGE` (sửa/xoá/công bố, test case, nhắc, gia hạn, đóng, nhân bản, chốt điểm, cho/gỡ điểm 0: sổ điểm lớp nhận `ORG_CLASSES_MANAGE` \| `ORG_ASSIGNMENTS_MANAGE` cho riêng các thao tác này) |
| Duyệt đơn nghỉ giảng viên (`/api/leave-requests...`) | `ORG_LEAVE_APPROVE` | `ORG_LEAVE_APPROVE` |
| Chi nhánh / phòng học (`/api/organizations/:organization_id/branches`, `/rooms`, GD1 B1d §3d) | `ORG_BRANCHES_MANAGE` \| `ORG_CLASSES_VIEW` \| `ORG_CLASSES_MANAGE` \| `ORG_SCHEDULE_MANAGE` | `ORG_BRANCHES_MANAGE` |
| Lịch tổng (`GET /api/organizations/:organization_id/schedule`, §3d) | `ORG_CLASSES_VIEW` \| `ORG_CLASSES_MANAGE` \| `ORG_SCHEDULE_MANAGE` | - |
| Học viên / cảnh báo (`/api/teachers/me/student-insights...`, `/api/teachers/me/student-alerts...`, ngưỡng cảnh báo) | `TRACKING_VIEW_ORG_STUDENTS` \| `ORG_STUDENTS_VIEW` \| `ORG_STUDENT_ALERTS_MANAGE` | `ORG_STUDENT_ALERTS_MANAGE` (bỏ qua cảnh báo, tính lại, sửa/xoá ngưỡng lớp và học viên; `PUT` ngưỡng mặc định của mình: vai `TEACHER`, quản lý lớp trực tiếp, hoặc `ORG_STUDENT_ALERTS_MANAGE`) |

- Chủ tổ chức (`ORG_OWNER`, luôn đủ 30 quyền) và vai có sẵn từ trước mang `ORG_MEMBERS_MANAGE` (đã được cấp quyền tương thích
  khi khởi động) **giữ nguyên** hành vi. `ORG_ADMIN` và `ORG_ACADEMIC` (giáo vụ) nay quản lý được lớp, bài tập, lịch, đơn nghỉ,
  học viên/cảnh báo; `ORG_ACCOUNTANT`, `ORG_TEACHER`, `ORG_STUDENT` không được nâng quyền nào ở đây. Vai tạo sau GD0 chỉ có
  `ORG_MEMBERS_MANAGE` **không còn** xem/quản lý lớp của tổ chức (`GET /api/organizations/:organization_id/classes` → `403`,
  lớp → `404`).
- **Bài tập, đổi hành vi**: quyền ghi trước chỉ dành cho người giữ vai tên `ORG_OWNER`; nay là bất kỳ ai có
  `ORG_ASSIGNMENTS_MANAGE` ở tổ chức của lớp (gồm `ORG_ADMIN`, `ORG_ACADEMIC`, vai cũ mang `ORG_MEMBERS_MANAGE`). `scope=org`
  (`/api/teacher/assignments`, `/todo`, `/todo/count`) nhận người có quyền đọc bài tập ở tổ chức đang chọn (trước: chỉ chủ);
  `can_write` mỗi dòng = có `ORG_ASSIGNMENTS_MANAGE` ở tổ chức đó **hoặc** người gọi tự quản lý bài (giảng viên lớp/chủ khoá/host
  phiên), khớp quyền ghi thật.
- Người ngoài tổ chức (kể cả chủ của tổ chức khác) luôn nhận `404` trên lớp/bài/đơn/học viên/cảnh báo của tổ chức đó và không
  thấy chúng trong danh sách.
- Xem lớp chỉ cần `ORG_CLASSES_VIEW` \| `ORG_CLASSES_MANAGE`: các quyền theo nghiệp vụ (`ORG_ASSIGNMENTS_MANAGE`,
  `ORG_SCHEDULE_MANAGE`, `ORG_LEAVE_APPROVE`, `ORG_STUDENT_ALERTS_MANAGE`) **không** tự mở chi tiết/danh sách lớp; vai tuỳ chỉnh
  cần xem lớp phải được cấp thêm `ORG_CLASSES_VIEW`.
- Người có quyền ghi lịch (`ORG_SCHEDULE_MANAGE` / `ORG_CLASSES_MANAGE`) mà đồng thời là trợ giảng của lớp thì ghi được điểm
  danh (`can_mark_attendance: true`).
- Việc **chỉ chủ tổ chức** được làm (chuyển quyền sở hữu, sửa vai `ORG_OWNER`) vẫn kiểm theo tên vai `ORG_OWNER`, không theo quyền.

#### 2.3 User-Role Mapping

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/users/:user_id/system-roles` | GetUserSystemRoles | Lấy system roles của user |
| POST | `/api/users/:user_id/system-roles` | AssignSystemRolesToUser | Gán system roles |
| DELETE | `/api/users/:user_id/system-roles/:system_role_id` | RevokeSystemRoleFromUser | Thu hồi system role |
| GET | `/api/users/:user_id/org-roles` | GetUserOrgRoles | Lấy org roles của user |
| POST | `/api/users/:user_id/org-roles` | AssignOrgRolesToUser | Gán org roles |
| DELETE | `/api/users/:user_id/org-roles/:org_role_id` | RevokeOrgRoleFromUser | Thu hồi org role |

#### 2.4 Permissions

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/permissions` | GetAllPermissions | Lấy tất cả permissions |
| GET | `/api/permissions/:id` | GetPermissionByID | Lấy permission theo ID |
| PUT | `/api/permissions/:id` | UpdatePermission | Cập nhật permission |

---

### 3. Organizations

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/organizations` | CreateOrganization | Tạo organization |
| GET | `/api/organizations` | GetAllOrganizations | Lấy tất cả organizations |
| GET | `/api/organizations/:id` | GetOrganization | Lấy organization theo ID |
| PUT | `/api/organizations/:id` | UpdateOrganization | Cập nhật hồ sơ tổ chức (`ORG_PROFILE_MANAGE`, xem §3b) |
| GET | `/api/organizations/:id/profile` | GetOrganizationProfile | Hồ sơ tổ chức cho màn cài đặt (`ORG_PROFILE_MANAGE`, §3b) |
| GET | `/api/organizations/:id/ownership-transfer` | OrgOwnershipTransferHandler.Get | Yêu cầu chuyển quyền sở hữu đang chờ (§3c) |
| POST | `/api/organizations/:id/ownership-transfer` | OrgOwnershipTransferHandler.Request | Chủ tổ chức tạo yêu cầu chuyển quyền (§3c) |
| DELETE | `/api/organizations/:id/ownership-transfer` | OrgOwnershipTransferHandler.Cancel | Chủ tổ chức huỷ yêu cầu (§3c) |
| POST | `/api/organizations/:id/ownership-transfer/accept` | OrgOwnershipTransferHandler.Accept | Người nhận xác nhận bằng OTP (§3c) |
| DELETE | `/api/organizations/:id` | DeleteOrganization | Xóa organization |
| GET | `/api/organizations/:organization_id/members` | GetOrganizationMembers | Lấy members |
| GET | `/api/organizations/:organization_id/roles/:role_id/users` | GetUsersWithOrgRole | Lấy users với role |
| GET | `/api/organizations/:organization_id/audit-logs` | AuditLogHandler.List | Nhật ký hoạt động của tổ chức (`ORG_AUDIT_VIEW`) |
| GET | `/api/organizations/:organization_id/audit-logs/actions` | AuditLogHandler.Actions | Mã hành động lọc được của nhật ký tổ chức |
| GET/POST | `/api/organizations/:organization_id/branches` | OrgBranchHandler | Chi nhánh của tổ chức (§3d) |
| GET/PUT/DELETE | `/api/organizations/:organization_id/branches/:branch_id` | OrgBranchHandler | Một chi nhánh (§3d) |
| GET/POST | `/api/organizations/:organization_id/rooms` | OrgBranchHandler | Phòng học của tổ chức (§3d) |
| GET/PUT/DELETE | `/api/organizations/:organization_id/rooms/:room_id` | OrgBranchHandler | Một phòng (§3d) |
| GET | `/api/organizations/:organization_id/schedule` | OrgBranchHandler.Schedule | Lịch tổng + cờ trùng giảng viên/phòng (§3d) |
| GET | `/api/organizations/:organization_id/wallet`, `/wallet/transactions` | OrgWalletHandler | Ví doanh thu tổ chức: số dư, sổ cái (§3e, `ORG_FINANCE_VIEW`) |

#### 3a. Nhật ký hoạt động tổ chức (GD0 B0c, 04/12/2026)

- **Cột mới** `audit_logs.organization_id` (uuid, **nullable**, thêm lúc khởi động với `lock_timeout` 5s, chỉ sửa catalog) +
  index `idx_audit_logs_org_created (organization_id, created_at DESC)` tạo bằng `CREATE INDEX CONCURRENTLY` ngoài giao dịch
  (index INVALID còn sót từ lần tạo bị ngắt thì drop concurrently rồi tạo lại). Chạy lại không lỗi. Dòng cũ **không** được điền
  lại: chúng là `NULL` và không hiện trong nhật ký tổ chức.
- **Dòng nào có `organization_id`**: chỉ hành động tổ chức mà server biết chắc tổ chức (URL đã được phân quyền, hoặc tổ chức của
  chính đối tượng sau khi service đã kiểm tổ chức). **Không** suy ra từ `active_org_id` của token: hành động cá nhân/hệ thống
  làm lúc đang chọn một tổ chức vẫn ghi `NULL`. Hiện ghi kèm tổ chức:

  | Route | action | Tổ chức lấy từ |
  |-------|--------|----------------|
  | `PUT /api/organizations/:id` | `organization.update` | `:id` |
  | `POST /api/org-roles` | `org_role.create` | `organization_id` của vai vừa tạo |
  | `PUT /api/org-roles/:id`, `DELETE /api/org-roles/:id`, `PATCH /api/org-roles/:id/restore` | `org_role.update` / `org_role.delete` / `org_role.restore` | tổ chức của vai (xoá cứng: tra trước khi xoá) |
  | `POST\|PUT\|DELETE /api/org-roles/:id/permissions` | `org_role.permissions_change` | tổ chức của vai |
  | `POST /api/users/:user_id/org-roles` | `user.org_role_assign` | `organization_id` trong body (đã đối chiếu tổ chức đang chọn) |
  | `DELETE /api/users/:user_id/org-roles/:org_role_id` | `user.org_role_revoke` | tổ chức của bản gán |

  Phân quyền các route trên **không đổi**. Quản trị hệ thống làm các thao tác này thì dòng cũng mang tổ chức tương ứng.
- **`GET /api/organizations/:organization_id/audit-logs`**: quản trị hệ thống, hoặc org role có `ORG_AUDIT_VIEW` (mặc định
  `ORG_OWNER`, `ORG_ADMIN`) trong **đúng tổ chức trên URL** và đang chọn tổ chức đó (`RequireOrgPermission`); khác: `403`
  (vd chủ tổ chức A đọc tổ chức B, `ORG_ACADEMIC`). `:organization_id` sai định dạng: `400 INVALID_ORGANIZATION_ID`.
  Query và response giống `GET /api/admin/audit-logs` (`page`, `page_size` ≤ 100, `actor_id`, `action`, `target_type`,
  `target_id`, `from`, `to`; `{data: {items, total, page, page_size}}`), nhưng **luôn** chỉ trả dòng của tổ chức trên URL: không
  có tham số nào ghi đè tổ chức (gửi `organization_id` trong query bị bỏ qua). `action` phải thuộc danh sách của `/actions`,
  khác: `400 INVALID_FILTER`. Bị chặn quyền (cổng `RequireOrgPermission`, dùng chung cho mọi route `ORG_*` theo URL):
  `403 {"code": "ERR_FORBIDDEN", "message": "Bạn không có quyền thực hiện thao tác này.", "error": "...", "success": false}`,
  với `error` = `"forbidden: missing permission ORG_AUDIT_VIEW"` (không có quyền trong tổ chức trên URL) hoặc `"forbidden:
  active organization does not match"` (có quyền nhưng token đang chọn tổ chức khác: đổi tổ chức rồi gọi lại). Web rẽ nhánh
  theo `code`/status, không theo `error`. `:organization_id` không phải UUID ở bước này: `400 {"message": "invalid
  organization_id"}` (code mặc định của 400). Thiếu/sai token: `401`.
  **Che người ngoài tổ chức** (người chưa từng có bản gán vai trò trong tổ chức, mọi trạng thái, và chưa từng là đối tượng của dòng
  `user.org_role_assign` của tổ chức): người thực hiện ngoài tổ chức
  (vd quản trị hệ thống) hiện `actor: {id: null, name: "Quản trị hệ thống", email: ""}`, `ip: null` và `actor_masked: true`;
  đối tượng là người dùng ngoài tổ chức thì `metadata.target_user_name`, `metadata.target_user_id` (và `metadata.target_name`,
  `target_id` khi `target_type = "user"`) bị bỏ/null, kèm `target_masked: true`. Hai khoá `actor_masked`/`target_masked` chỉ
  xuất hiện khi `true` (dòng không bị che không có khoá). **Đổi hành vi (GD0 B0d)**: trước đây `actor.id` của người ngoài
  vẫn hiện và không có cờ. Lọc `actor_id` bằng id của người ngoài tổ chức trả danh sách rỗng (`total: 0`), không phải lỗi,
  để không dò được id quản trị hệ thống; tương tự lọc `target_id` khi `target_type = user`, hoặc `target_type` bỏ trống mà
  `target_id` là id một tài khoản ngoài tổ chức (id vai trò/tổ chức... lọc bình thường). Nhật ký admin không che, không có hai
  cờ.
- **`GET /api/organizations/:organization_id/audit-logs/actions`**: cùng quyền, trả các mã ở bảng trên (`organization.update`,
  `org_role.create`, `org_role.update`, `org_role.delete`, `org_role.restore`, `org_role.permissions_change`,
  `user.org_role_assign`, `user.org_role_revoke`, và từ GD0 B0d `organization.ownership_transfer_request`,
  `organization.ownership_transfer_accept`, `organization.ownership_transfer_cancel`, `organization.ownership_transfer_decline`;
  từ GD2 B2b `leave.approve`, `leave.reject`).
  Các PR sau thêm mã khi bắt đầu ghi
  kèm tổ chức.
- **`GET /api/admin/audit-logs`** (+ `/actions`): không đổi, vẫn trả mọi dòng (có hoặc không có tổ chức).

#### 3b. Hồ sơ tổ chức (GD0 B0d, 04/12/2026)

- **`GET /api/organizations/:id/profile`** (mới): quản trị hệ thống, hoặc org role có `ORG_PROFILE_MANAGE` (mặc định
  `ORG_OWNER`, `ORG_ADMIN`) trong đúng tổ chức và đang chọn tổ chức đó; khác `403` (vd `ORG_ACADEMIC`). Trả
  `{data: {id, name, description?, status, timezone?, created_at, updated_at}}`. Tổ chức không tồn tại: `404 ERR_NOT_FOUND`.
- **`PUT /api/organizations/:id`**: thêm trường `timezone` (tên múi giờ IANA, vd `Asia/Ho_Chi_Minh`; tên không có hoặc dài
  quá 50 ký tự: `400 ERR_VALIDATION`; server nhúng CSDL múi giờ nên không phụ thuộc máy chủ). Lỗi validate của POST/PUT tổ chức
  nay có `code: "ERR_VALIDATION"` ngay từ handler.
  Chỉ sửa được `name`, `description`, `timezone`; `status` và mọi trường khác gửi kèm **bị bỏ qua** (kể cả quản trị hệ thống),
  không có trường phí sàn nào sửa qua route này. Nhật ký `organization.update` (gắn tổ chức) thêm `metadata.fields` = danh sách
  trường đã gửi (không ghi giá trị).
- Response tổ chức (`POST`/`PUT`/`GET /api/organizations...`) có thêm `timezone` (bỏ khi null).

#### 3c. Chuyển quyền sở hữu tổ chức (GD0 B0d, 04/12/2026)

Chủ tổ chức chuyển quyền cho một thành viên; người nhận xác nhận bằng OTP gửi tới email của **người nhận**. Phân quyền theo
**tên vai** `ORG_OWNER` (bản gán active, tài khoản hoạt động), không theo quyền: `ORG_ADMIN` và quản trị hệ thống (không là
chủ) nhận `403 ORG_OWNER_ONLY`. Route chỉ cần đăng nhập; không phụ thuộc tổ chức đang chọn trong token. Mỗi tổ chức có tối đa
một yêu cầu đang chờ (Redis, hết hạn sau **15 phút**); tạo yêu cầu mới **ghi đè** yêu cầu cũ (mã cũ hết hiệu lực, đặt lại số
lần sai).

- **`POST /api/organizations/:id/ownership-transfer`** `{target_user_id: uuid, keep_as: "ORG_ADMIN" | "none", password?:
  string, initiator_otp?: "6 chữ số"}` → `201 {message, data: Transfer}`. `keep_as`: sau khi chuyển, người chuyển giữ vai
  `ORG_ADMIN` hay không giữ vai quản trị nào. Các vai khác của hai người (vd `ORG_TEACHER`) giữ nguyên.
  **Xác nhận người chuyển** (review bảo mật, 05/12), theo `has_password` của `GET /api/auth/me`:
  - `has_password = true`: gửi `password` (mật khẩu của **người chuyển**); `initiator_otp` bị bỏ qua.
  - `has_password = false` (chỉ đăng nhập Google/Facebook), giống xoá tài khoản bằng OTP:
    1. Gửi body **không** có `initiator_otp` → nếu qua mọi kiểm tra (chủ, tổ chức, phí sàn, người nhận, vai mặc định), máy
       chủ gửi mã 6 số tới **email người chuyển** và trả `202 {code: "INITIATOR_OTP_SENT", message}` (không có `data`, CHƯA
       tạo yêu cầu, người nhận chưa nhận gì). Gửi lại bước 1 thì mã mới thay mã cũ.
    2. Gửi lại **cùng** `target_user_id`, `keep_as` kèm `initiator_otp` → `201` như trên. Mã hiệu lực 15 phút, dùng một lần,
       tối đa 5 lượt nhập mỗi mã (lượt thứ 5 sai thì huỷ mã), gắn với đúng người nhận + `keep_as` của bước 1 (đổi thì
       `ERR_OTP_EXPIRED`, quay lại bước 1). Máy chủ chỉ lưu hash của mã, không ghi log/nhật ký mã. Lượt 202 có dòng nhật ký
       `..._request` (status 202, `metadata.result = "initiator_otp_sent"`).
  Thứ tự kiểm: người gọi là chủ → mật khẩu / mã người chuyển → tổ chức/phí sàn → người nhận → vai mặc định, nên người không
  phải chủ luôn nhận `403` (kể cả khi tổ chức không tồn tại). `:id` được chuẩn hoá (mọi cách viết uuid hợp lệ là cùng một tổ
  chức); `:id` sai định dạng hoặc toàn số 0: `400 INVALID_ORGANIZATION_ID` trước khi tính giới hạn.
  **Giới hạn** (tính mọi request kể cả lỗi: sai mật khẩu, sai mã người chuyển, lượt 202 lấy mã): tối đa **3** request / 15
  phút cho mỗi (người gọi, tổ chức) **và** tối đa **5** request / 15 phút cho mỗi người gọi cộng dồn mọi tổ chức; vượt một
  trong hai: `429 {code: "ERR_RATE_LIMITED", message, retry_after}` (giây, kèm header `Retry-After`). Redis lỗi ở bộ đếm
  giới hạn: `503 {code: "ERR_SERVICE_UNAVAILABLE"}`. Khi tạo yêu cầu thành công,
  người chuyển và mọi chủ tổ chức khác nhận **email báo** (không có mã); người nhận nhận email mã, kèm link
  `<FRONTEND_URL>/ownership-transfer/accept?org=<orgID>` (web cần có route này; `FRONTEND_URL` rỗng thì email không có link).
  Kết quả / lỗi:
  | Status | code | Khi |
  |--------|------|-----|
  | 202 | `INITIATOR_OTP_SENT` | `has_password = false`, chưa gửi `initiator_otp`: đã gửi mã tới email người chuyển (bước 1) |
  | 400 | `INVALID_ORGANIZATION_ID` | `:id` sai định dạng |
  | 400 | `ERR_VALIDATION` | thiếu/sai `target_user_id`, `keep_as`; `initiator_otp` không phải 6 chữ số |
  | 400 | `ERR_PASSWORD_REQUIRED` | tài khoản có mật khẩu mà không gửi `password` |
  | 400 | `ERR_INVALID_PASSWORD` | sai mật khẩu (cùng mã với xoá tài khoản; message tiếng Việt) |
  | 400 | `ERR_INVALID_OTP` | sai `initiator_otp` (còn lượt) |
  | 400 | `ERR_OTP_EXPIRED` | `initiator_otp` hết hạn, chưa lấy, đã dùng, hoặc khác người nhận/`keep_as` của bước 1 |
  | 429 | `ERR_OTP_TOO_MANY_ATTEMPTS` | sai `initiator_otp` lượt thứ 5 (mã bị huỷ, quay lại bước 1) |
  | 409 | `ORG_DEFAULT_ROLE_MISSING` | tổ chức thiếu vai `ORG_OWNER` (hoặc `ORG_ADMIN` khi `keep_as = ORG_ADMIN`) |
  | 429 | `ERR_RATE_LIMITED` | quá 3 lần / 15 phút cho tổ chức này, hoặc 5 lần / 15 phút của người gọi trên mọi tổ chức |
  | 503 | `ERR_SERVICE_UNAVAILABLE` | Redis lỗi ở bộ đếm giới hạn |
  | 400 | `TRANSFER_TARGET_SELF` | chuyển cho chính mình |
  | 400 | `TRANSFER_TARGET_NOT_MEMBER` | người nhận không tồn tại, bị khoá/xoá, hoặc không có vai active trong tổ chức |
  | 400 | `TRANSFER_TARGET_UNVERIFIED` | người nhận chưa xác minh email |
  | 403 | `ORG_OWNER_ONLY` | người gọi không phải chủ tổ chức |
  | 403 | `PLATFORM_FEE_EXPIRED` | tổ chức đang hết hạn phí sàn (cùng mã với khoá phí sàn) |
  | 404 | `ORG_NOT_FOUND` | tổ chức đã xoá mềm mà người gọi vẫn còn bản gán chủ (hiếm) |
  | 409 | `ORG_NOT_ACTIVE` | tổ chức có `status` khác `active` |
  | 409 | `TRANSFER_TARGET_ALREADY_OWNER` | người nhận đã là chủ |
  | 503 | `ERR_OTP_UNAVAILABLE` | Redis lỗi (đọc/ghi yêu cầu hoặc mã người chuyển) |
  | 500 | `ERR_INTERNAL` | lỗi khác của máy chủ (vd CSDL) |
- **`GET /api/organizations/:id/ownership-transfer`** → `200 {data: Transfer}` cho chủ tổ chức hoặc chính người nhận; người
  khác hoặc không có yêu cầu: `404 TRANSFER_NOT_FOUND`.
- **`DELETE /api/organizations/:id/ownership-transfer`** → `200 {message, declined: bool}`. Chủ tổ chức (bất kỳ chủ đang hiệu
  lực nào) huỷ yêu cầu (`declined: false`, nhật ký `..._cancel`), hoặc **người nhận từ chối** (`declined: true`, nhật ký
  `organization.ownership_transfer_decline`). Người khác: `403 ORG_OWNER_ONLY`; chủ mà không có yêu cầu: `404
  TRANSFER_NOT_FOUND`. Chỉ xoá đúng yêu cầu đã đọc (yêu cầu mới ghi đè giữa chừng không bị xoá).
- **`POST /api/organizations/:id/ownership-transfer/accept`** `{otp: "6 chữ số"}` → `200 {message, data: Transfer}`. Chỉ người
  nhận; người khác nhận `404 TRANSFER_NOT_FOUND` (không tốn lượt thử). Mỗi lượt nhập mã (đúng hay sai) tốn một lượt, tối đa
  **5** lượt mỗi yêu cầu; lượt thứ 5 sai thì yêu cầu bị huỷ. Mã dùng một lần: nhiều request đồng thời cùng mã chỉ một request
  thành công. Mã sai/hết lượt có dòng nhật ký `..._accept` với status 400/429 và `metadata.result` = `invalid_otp` |
  `too_many_attempts` (không ghi mã). Thành công: người nhận thành `ORG_OWNER`, mọi bản gán `ORG_OWNER` của người chuyển bị thu hồi, `keep_as =
  ORG_ADMIN` thì người chuyển được gán (hoặc bật lại) `ORG_ADMIN`; tổ chức luôn còn ít nhất một chủ. Access token cũ của **cả
  hai** người trả `401 ROLE_CHANGED`; web làm mới token (refresh vẫn được chấp nhận, như sau khi duyệt giáo viên). Refresh của
  chủ cũ đang ở `active_role = ORG_OWNER` của tổ chức này trả `role_changed: true` và `active_role` mới: `ORG_ADMIN` (giữ
  `active_org`) khi `keep_as = ORG_ADMIN` (bản gán active, tổ chức còn hoạt động), ngược lại vai vào cửa (system role ưu
  tiên cao nhất, token không còn `active_org`);
  không còn vai nào thì refresh lỗi như cũ (phải đăng nhập lại). Người
  chuyển và mọi chủ khác (trừ người nhận) nhận email báo đã chuyển. Xoá/khoá tài khoản của người chuyển hoặc người nhận chạy
  cùng lúc được xếp hàng (khoá dòng tài khoản): không bao giờ để tổ chức chỉ còn chủ là tài khoản đã khoá. Lỗi:
  | Status | code | Khi |
  |--------|------|-----|
  | 400 | `ERR_VALIDATION` | `otp` không phải 6 chữ số |
  | 400 | `ERR_INVALID_OTP` | sai mã (còn lượt) |
  | 429 | `ERR_OTP_TOO_MANY_ATTEMPTS` | hết 5 lượt; yêu cầu bị huỷ, chủ phải tạo lại |
  | 404 | `TRANSFER_NOT_FOUND` | không có yêu cầu/hết hạn/đã dùng/đã huỷ/bị ghi đè, hoặc email người nhận đã đổi |
  | 403 | `PLATFORM_FEE_EXPIRED` | tổ chức hết hạn phí sàn (không tốn lượt thử) |
  | 409 | `ORG_NOT_ACTIVE` / 404 `ORG_NOT_FOUND` | tổ chức không còn hoạt động |
  | 409 | `TRANSFER_STALE` | lúc xác nhận: người chuyển không còn là chủ, hoặc người nhận không còn hợp lệ (mã đã bị dùng) |
  | 503 | `ERR_OTP_UNAVAILABLE` | Redis lỗi |
- `Transfer` = `{organization_id, from: {id, user_name, full_name?}, to: {id, user_name, full_name?}, keep_as, expires_at}`.
  Không bao giờ chứa OTP hay email.
- Khoá phí sàn ở cấp app (`PLATFORM_FEE_EXPIRED`) vẫn áp như mọi route ghi khi vai đang chọn làm việc cho tổ chức hết hạn.
- Nhật ký (gắn tổ chức, hiện trong §3a): `organization.ownership_transfer_request` (người chuyển), `..._cancel` (chủ huỷ),
  `..._decline` (người nhận từ chối), `..._accept` (người nhận; cả lần nhập mã sai), `metadata`: `from_user_id`,
  `target_user_id`, `target_user_name`, `keep_as` (lần sai: `result`, `target_user_id`). Không ghi OTP hay mật khẩu.
- **Xoá tài khoản** (`DELETE /api/auth/me`) khi là chủ duy nhất của một tổ chức còn hoạt động vẫn `409 LAST_ORG_OWNER` (GD0
  B0a); chuyển quyền trước rồi xoá. **Xoá tổ chức** (kể cả `hard_delete=true`) vẫn chỉ quản trị hệ thống.

#### 3d. Chi nhánh, phòng học, lịch tổng của tổ chức (GD1 B1d, 05/12/2026)

**Bảng mới** (AutoMigrate, chạy lại không lỗi, không FK): `org_branches (id, organization_id, name, address, status, created_at,
updated_at, deleted_at)`, `org_rooms (id, organization_id, branch_id, name, capacity, status, created_at, updated_at, deleted_at)`.
`status` ∈ `active` | `inactive`. Tên chi nhánh duy nhất trong tổ chức, tên phòng duy nhất trong chi nhánh (không phân biệt hoa
thường, chỉ tính dòng chưa xoá: partial unique index `idx_org_branches_org_name_live`, `idx_org_rooms_branch_name_live`). Cột mới
nullable + index thường: `classes.room_id` (phòng mặc định của lớp), `class_sessions.room_id` (phòng riêng của buổi). **Phòng
hiệu lực** của buổi = `class_sessions.room_id`, không có thì `classes.room_id`.

Mọi route dưới đây: `RequireOrgAnyPermission("organization_id", ...)` (org role active trong đúng tổ chức trên URL **và**
`active_org_id` của token khớp; quản trị hệ thống theo vai đang chọn). Khoá phí sàn: tổ chức hết hạn thì ghi `403
PLATFORM_FEE_EXPIRED`, đọc vẫn được. Id chi nhánh/phòng của tổ chức khác trên URL của mình: `404`. Ghi nhật ký kèm tổ chức (§3a).

| Method | Path | Quyền (any-of) | Mô tả |
|--------|------|----------------|-------|
| GET | `/api/organizations/:organization_id/branches?status=&keyword=` | `ORG_BRANCHES_MANAGE` \| `ORG_CLASSES_VIEW` \| `ORG_CLASSES_MANAGE` \| `ORG_SCHEDULE_MANAGE` | `{data: Branch[]}` sắp theo tên |
| POST | `/api/organizations/:organization_id/branches` | `ORG_BRANCHES_MANAGE` | `{name, address?, status?}` → `201 {data: Branch}`; nhật ký `org_branch.create` |
| GET | `/api/organizations/:organization_id/branches/:branch_id` | như GET danh sách | `{data: Branch}` |
| PUT | `/api/organizations/:organization_id/branches/:branch_id` | `ORG_BRANCHES_MANAGE` | `{name?, address?, status?}` (address `""` = xoá) → `{data: Branch}`; `org_branch.update` |
| DELETE | `/api/organizations/:organization_id/branches/:branch_id` | `ORG_BRANCHES_MANAGE` | Xoá mềm; còn phòng chưa xoá (active hay inactive) → `409 ERR_BRANCH_HAS_ROOMS`; `org_branch.delete` |
| GET | `/api/organizations/:organization_id/rooms?branch_id=&status=&keyword=` | như GET chi nhánh | `{data: Room[]}` sắp theo tên chi nhánh, tên phòng |
| POST | `/api/organizations/:organization_id/rooms` | `ORG_BRANCHES_MANAGE` | `{branch_id, name, capacity? (>=1), status?}` → `201 {data: Room}`; `org_room.create` |
| GET | `/api/organizations/:organization_id/rooms/:room_id` | như GET chi nhánh | `{data: Room}` |
| PUT | `/api/organizations/:organization_id/rooms/:room_id` | `ORG_BRANCHES_MANAGE` | `{branch_id?, name?, capacity?, clear_capacity?, status?}` → `{data: Room}`; `org_room.update` |
| DELETE | `/api/organizations/:organization_id/rooms/:room_id` | `ORG_BRANCHES_MANAGE` | Xoá mềm; phòng đang dùng → `409 ERR_ROOM_IN_USE`; `org_room.delete` |
| GET | `/api/organizations/:organization_id/schedule?from=&to=&branch_id=&room_id=&teacher_id=` | `ORG_CLASSES_VIEW` \| `ORG_CLASSES_MANAGE` \| `ORG_SCHEDULE_MANAGE` | Lịch tổng (dưới) |

- `Branch` = `{id, organization_id, name, address?, status, room_count, created_at, updated_at}`;
  `Room` = `{id, organization_id, branch_id, branch_name, name, capacity?, status, created_at, updated_at}`.
- Vai mặc định: `ORG_OWNER`, `ORG_ADMIN`, `ORG_ACADEMIC` đọc + ghi; `ORG_ACCOUNTANT`, `ORG_TEACHER`, `ORG_STUDENT` không đọc,
  không ghi (`403`). Vai tuỳ chỉnh chỉ có `ORG_CLASSES_VIEW` / `ORG_SCHEDULE_MANAGE` đọc được (để chọn phòng), ghi `403`.
- **Phòng đang dùng** (không xoá được): là phòng mặc định của lớp chưa xoá và chưa lưu trữ, hoặc là phòng hiệu lực của buổi chưa
  huỷ từ hôm nay (giờ VN) trở đi. Phòng/chi nhánh `inactive` vẫn hiện trong danh sách, không gắn mới vào lớp/buổi được.
- Lỗi: `400 ERR_VALIDATION` (body/trường sai, `status` query khác active/inactive), `400 ERR_NAME_REQUIRED` (tên rỗng sau khi
  cắt khoảng trắng), `400 ERR_BRANCH_INVALID` (`branch_id` không phải chi nhánh chưa xoá của tổ chức này), `400 ERR_INVALID_ID`,
  `404 ERR_BRANCH_NOT_FOUND` / `ERR_ROOM_NOT_FOUND`, `409 ERR_BRANCH_NAME_TAKEN` / `ERR_ROOM_NAME_TAKEN`,
  `409 ERR_BRANCH_HAS_ROOMS`, `409 ERR_ROOM_IN_USE`.

**Gắn phòng vào lớp và buổi** (mọi người đang ghi được lớp/buổi theo luật cũ, mục 2.2b):

- `POST /api/classes` thêm `room_id?`; `PUT /api/classes/:id` thêm `room_id?` và `clear_room?: true` (gỡ; `clear_room` thắng
  `room_id`). Phản hồi lớp có `room_id` (vắng khi không có).
- `POST /api/classes/:classId/sessions` thêm `room_id?` (không gửi = dùng phòng của lớp); `PUT .../sessions/:id` thêm `room_id?`,
  `clear_room?: true` (buổi dùng lại phòng của lớp). Phản hồi buổi có `room_id` (phòng RIÊNG của buổi; vắng = dùng phòng lớp).
- Phòng phải chưa xoá, thuộc **đúng tổ chức của lớp**, phòng và chi nhánh đang `active`: sai → `400 ERR_ROOM_INVALID` (không nói
  rõ điều nào). Lớp cá nhân gắn phòng → `400 ERR_ROOM_ORG_CLASS_ONLY`.
- **Trùng phòng bị chặn**: tạo buổi, tạo từ lịch lặp (`/sessions/from-schedule`), hoặc sửa buổi còn hiệu lực có đổi
  ngày/giờ/phòng (kể cả `clear_room` về phòng lớp) hay mở lại buổi đã huỷ, mà phòng hiệu lực đã có buổi chưa huỷ của **lớp
  khác** (cùng tổ chức) giao giờ → `409 ERR_ROOM_BUSY` `{code, message, room_id, conflict_session_id}`. Kiểm trong transaction
  ghi buổi, dưới khoá theo (phòng, ngày) và giữ `FOR SHARE` dòng phòng: hai lớp đặt cùng phòng đồng thời chỉ một lọt, phòng không
  bị xoá giữa chừng. Đổi phòng mặc định của lớp (`PUT /classes/:id room_id`) mà một buổi chưa huỷ từ hôm nay của lớp (không có
  phòng riêng) giao giờ với buổi lớp khác đang dùng phòng đó → cũng `409 ERR_ROOM_BUSY`; lần xuất hiện của lịch tuần CHƯA sinh
  thành buổi không được xét (lịch tổng gắn cờ khi sinh). Không có `force`.
- **Trùng giờ giữ nguyên hành vi cũ**: trùng buổi của chính lớp hoặc của giảng viên → `409` trùng giờ (`ErrSessionOverlap`) như
  trước, kiểm TRƯỚC phòng; trùng với chính lớp không bao giờ thành `ERR_ROOM_BUSY` (Dạy ngay giữ `ERR_START_NOW_CLASS_OVERLAP`,
  bấm đúp vẫn ra cùng một buổi). Buổi vừa trùng giảng viên vừa trùng phòng nhận lỗi trùng giờ.
- Sinh buổi hàng loạt (`/sessions/generate`): ngày mà phòng của lớp đã bị lớp khác chiếm bị bỏ qua, `skipped[].reason =
  "room_busy"` (một truy vấn cho cả khoảng, không khoá theo phòng). Xác nhận lịch (`/schedule-plan`): buổi trùng phòng làm hỏng cả
  lần xác nhận, `409 ERR_ROOM_BUSY` kèm chỉ số buổi như lỗi trùng giờ. Buổi bù khi huỷ: khung có phòng của lớp bận bị coi như
  không trống (tìm khung kế tiếp). Lịch tổng vẫn gắn cờ mọi trùng phòng còn sót (ví dụ buổi tạo trước khi gắn phòng).
- Mở lại lớp đã lưu trữ mà phòng mặc định đã xoá / ngưng hoạt động (hoặc chi nhánh ngưng): phòng của lớp tự gỡ (`room_id` null).
- Ai ghi được lớp/buổi (kể cả giảng viên lớp tổ chức `ORG_TEACHER`, không có quyền xem danh sách phòng) đặt được `room_id` qua route lớp/buổi khi biết id phòng; `ERR_ROOM_BUSY` trả `conflict_session_id` là id buổi của lớp khác cùng tổ chức (chỉ id, không kèm chi tiết) — chủ ý giữ nguyên.

**Lịch tổng** `GET /api/organizations/:organization_id/schedule`:

- `from`, `to` bắt buộc (`YYYY-MM-DD`, `from` ≤ `to`, tối đa 62 ngày), sai → `400 ERR_SCHEDULE_RANGE_INVALID`. Lọc tuỳ chọn:
  `branch_id`, `room_id` (theo phòng hiệu lực), `teacher_id` (người dạy thay của buổi, không có thì giảng viên lớp); id sai định
  dạng → `400 ERR_INVALID_ID`.
- Gồm buổi **đã có** trong `class_sessions` (chưa huỷ, chưa xoá) của mọi lớp chưa xoá thuộc tổ chức; lịch lặp tuần chưa sinh buổi
  không có mặt.
- `200 {data: {from, to, conflict_count, entries: Entry[]}}`, `Entry` = `{session_id, class_id, class_name, course_name?,
  session_number, date, day_of_week, start_time, end_time, status (suy ra theo giờ VN như buổi), topic?, substitute_teacher_id?,
  room: {id, name, capacity?, branch_id?, branch_name?, source: "session"|"class", deleted?} | null,
  teachers: [{id, name, role: "primary"|"assistant"|"substitute"}], has_conflict,
  conflicts: {room: [session_id...], teacher: [{teacher_id, session_ids: [...], other_org_session_ids: [...]}]}}`.
- `conflicts.room`: buổi chưa huỷ khác (cùng tổ chức) có cùng phòng hiệu lực, giao giờ. `conflicts.teacher`: theo từng giảng
  viên của buổi, buổi chưa huỷ khác giao giờ có chung giảng viên đó, xét **mọi tổ chức và lớp cá nhân**: `session_ids` là buổi của
  chính tổ chức; `other_org_session_ids` chỉ là id buổi ở nơi khác (không lộ lớp, tổ chức, giờ). Danh sách xung đột không bị bộ
  lọc thu hẹp.

#### 3e. Ví doanh thu của tổ chức (ORG-3.1, ORG-3.2, 05/12/2026)

Doanh thu bán khoá học **của tổ chức** (`courses.organization_id` khác NULL) vào **ví tổ chức**, không vào thu nhập giảng viên.
Khoá cá nhân (`organization_id` NULL) giữ nguyên: thu nhập giảng viên tính trực tiếp từ đơn như trước.

**Bảng mới** (AutoMigrate, chạy lại không lỗi, không FK): `org_wallets (id, organization_id UNIQUE, currency, created_at)` (tạo khi có
bút toán đầu tiên của tổ chức) và `org_wallet_transactions (id, wallet_id, organization_id, order_id, order_item_id, course_id,
type, gross_amount, platform_fee, amount, currency, occurred_at, created_at)`. Sổ cái **chỉ ghi thêm**: không có đường sửa/xoá
dòng; số dư KHÔNG lưu, luôn là `SUM(amount)`. Ràng buộc duy nhất `(order_item_id, type)`, nên webhook / đối soát lặp lại
không ghi có hai lần. `type` ∈ `sale` | `refund`.

- **Ghi có** (`type = sale`): trong cùng transaction hoàn tất đơn (`PaymentService`, sau khi chốt `orders.platform_fee_amount`),
  mỗi `order_item` của khoá thuộc tổ chức có `final_price > 0` ghi một dòng: `gross_amount = final_price`,
  `platform_fee` = phần phí đã chốt của đơn chia cho item (cùng phép chia, cùng cách dồn phần dư làm tròn với thu nhập giảng
  viên), `amount = gross_amount - platform_fee`. Lỗi ghi sổ làm cả đơn rollback. Đơn lẫn khoá cá nhân và khoá tổ chức: mỗi bên
  nhận phần của mình.
- **Hoàn tiền** (`POST /api/orders/admin/:id/refund`): cùng transaction ghi dòng `refund` đối ứng cho từng dòng `sale` của đơn
  (`gross_amount`, `platform_fee`, `amount` đều đảo dấu, đúng số đã ghi có). Hoàn lần hai vẫn `409 ErrOrderAlreadyRefunded`.
- **Thu nhập giảng viên** (`GET /api/wallet/teacher/me`, `/transactions`, thu nhập từng khoá, tổng quan, rút tiền, trang admin
  rút tiền) **không còn tính** item của tổ chức, kể cả khi người tạo khoá là giảng viên đó. Item thuộc tổ chức khi khoá còn
  `organization_id` **hoặc** item đã có dòng `sale` trong sổ (điều kiện sau là gốc: xoá cứng tổ chức làm `organization_id` về
  NULL, doanh thu đã ghi vào ví tổ chức không quay lại giảng viên).
- **Xoá cứng tổ chức** (`DELETE /api/organizations/:id?hard_delete=true`) khi tổ chức đã có bút toán ví: `409 ERR_ORG_HAS_WALLET`
  (xoá mềm vẫn được). Tổ chức chưa có bút toán xoá cứng như cũ.
- **Ràng buộc DB**: `chk_org_wallet_tx_type` (`sale` | `refund`) và `chk_org_wallet_tx_amount_sign` (`sale` có `amount >= 0`,
  `refund` có `amount <= 0`).
- **Ghi bù lúc khởi động** (`repository.BackfillOrgWalletLedger`, idempotent theo `(order_item_id, type)`): đơn `completed` / `refunded`
  của khoá tổ chức bán trước khi có ví được ghi `sale` (và `refund` cho đơn đã hoàn) bằng cùng phép chia phí, `occurred_at` =
  `paid_at` / `refunded_at`. Trước khi ghi, log `[ORG-WALLET]` cảnh báo từng giảng viên có tổng yêu cầu rút (đã chuyển + đang giữ
  chỗ) lớn hơn thu nhập còn lại; yêu cầu rút KHÔNG bị đụng. Log tổng kết: số đơn, số dòng sale/refund, số giảng viên bị ảnh hưởng.
- **Báo cáo doanh thu admin** (`GET /api/admin/reports/revenue`): thêm `org_share_amount` = tổng phần sau phí của các item khoá
  thuộc tổ chức trong đơn `completed` tạo trong kỳ; `teacher_share_amount = net_revenue - platform_fee_amount - org_share_amount`.
  Khoá cá nhân và đơn không có khoá tổ chức: `org_share_amount = 0`, số cũ không đổi.

| Method | Path | Quyền | Mô tả |
|--------|------|-------|-------|
| GET | `/api/organizations/:organization_id/wallet` | `ORG_FINANCE_VIEW` | `{data: {organization_id, balance, total_sales, total_refunded, entry_count, currency}}`; `balance = total_sales - total_refunded`; tổ chức chưa có bút toán: toàn số `0` |
| GET | `/api/organizations/:organization_id/wallet/transactions?page=1&limit=20` | `ORG_FINANCE_VIEW` | `{data: {transactions, total_count, page, limit, total_pages}}`, mới nhất trước; `limit` kẹp 1..100 |

- Cổng: `RequireOrgAnyPermission("organization_id", "ORG_FINANCE_VIEW")` (org role active trong đúng tổ chức trên URL **và**
  `active_org_id` khớp; quản trị hệ thống theo vai đang chọn). Vai mặc định `ORG_OWNER`, `ORG_ADMIN`, `ORG_ACCOUNTANT` đọc được;
  `ORG_ACADEMIC`, `ORG_TEACHER`, `ORG_STUDENT`, người ngoài tổ chức: `403`. Chỉ đọc; không có rút tiền hay chia doanh thu.
- Số tiền là decimal dạng chuỗi JSON (`"449100"`). Một bút toán: `{id, entry_type, order_id, order_item_id, order_number,
  course_id, course_name, gross_amount, platform_fee, amount, currency, occurred_at}`; `refund` có ba số tiền âm.


---

### 4. Courses

#### 4.1 Course CRUD

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/courses` | GetAllCourses | Lấy tất cả courses (public) |
| GET | `/api/courses/slug/:slug` | GetCourseBySlug | Lấy course theo slug |
| GET | `/api/courses/:id` | GetCourseByID | Lấy course theo ID |
| POST | `/api/courses` | CreateCourse | Tạo course |
| PUT | `/api/courses/:id` | UpdateCourse | Cập nhật course |
| DELETE | `/api/courses/:id` | DeleteCourse | Xóa course |

**Phase 1 §2 + C-1 (review vòng 2):** `GET /api/courses/:id` (yêu cầu auth) trả thêm cho mỗi
lesson `locked: bool`, `lock_reason: null|"previous_incomplete"|"not_enrolled"`, và
`progress: {status, watched_pct, last_position_seconds}` — tính theo ĐÚNG người đang gọi. Bài bị
khoá **lược bỏ hẳn key `contents`** (tag `omitempty` — key VẮNG MẶT, không phải `contents: []`),
nên client phải đọc `contents?.length ?? 0`; bài mở trả `contents` đầy đủ.
Chủ khoá (`instructor_id` trùng người gọi) và admin hệ thống không bao giờ bị khoá. HTTP vẫn 200
khi bài bị khoá, không phải 403 — client đọc `locked`/`lock_reason` để dựng danh sách khoá.

**Discord #3 — trạng thái ghi danh của người xem:** `GET /api/courses/slug/:slug` (OptionalAuth) và
`GET /api/courses/:id` (auth) luôn trả thêm `is_enrolled: bool` và `enrollment_id: string(uuid)|null`.
Khách (không gửi token) nhận `false` / `null`. "Đã ghi danh" = có bản ghi ghi danh chưa huỷ (huỷ là
soft-delete) — đúng nguồn mà luật khoá bài dùng, nên `is_enrolled: true` nghĩa là vào học được. Không
lọc `expires_at` vì đường học bài cũng chưa lọc. Danh sách `GET /api/courses` KHÔNG có hai trường này.

**Request DTO (CreateCourseDTO):**
```json
{
  "instructor_id": "uuid",
  "category_id": "uuid",
  "title": "string",
  "short_description": "string",
  "description": "string",
  "thumbnail_url": "string",
  "preview_video_url": "string",
  "level": "beginner|intermediate|advanced",
  "language": "string",
  "price": 0,
  "discount_price": 0,
  "discount_expires_at": "RFC3339",
  "requirements": ["string"],
  "objectives": ["string"],
  "target_audience": ["string"],
  "is_free": false,
  "tag_ids": ["uuid"]
}
```

**Phase 1 §2 — khoá học tuần tự (2 công tắc trong `UpdateCourseDTO`, PUT `/api/courses/:id`):**
- `sequential: bool` (mặc định `false`) — bật thì bài N chỉ mở khi bài N-1 (bỏ qua bài
  preview/miễn phí) đã `completed`.
- `min_video_pct: int` (1..100, mặc định `90`) — ngưỡng `watched_pct` để server tự chốt
  `completed` cho tiến độ xem video (xem §7).

#### 4.2 Sections

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/courses/:course_id/sections` | CreateSection | Tạo section |
| GET | `/api/courses/:course_id/sections` | GetAllSections | Lấy sections |
| GET | `/api/courses/:course_id/sections/:id` | GetSectionByID | Lấy section theo ID |
| PUT | `/api/courses/:course_id/sections/reorder` | ReorderSections | Sắp xếp lại sections |
| PUT | `/api/courses/:course_id/sections/:id` | UpdateSection | Cập nhật section |
| DELETE | `/api/courses/:course_id/sections/:id` | DeleteSection | Xóa section |

**Phase 1 §2:** `GET /api/courses/:course_id/sections` (curriculum thật của trang học) trả thêm
cho mỗi lesson `locked: bool`, `lock_reason: null|"previous_incomplete"|"not_enrolled"`,
`progress: {status, watched_pct, last_position_seconds}` — tính theo ĐÚNG người dùng đang gọi
(route yêu cầu auth). `GET /api/courses/slug/:slug` (public, xem trước khi mua) cũng trả
`locked`/`lock_reason` nhưng chỉ biết "chưa enroll" (không biết tiến độ), nên mọi bài không phải
`is_preview` đều `locked: true, lock_reason: "not_enrolled"`; không có `progress`.

#### 4.3 Lessons

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/sections/:section_id/lessons` | CreateLesson | Tạo lesson |
| GET | `/api/sections/:section_id/lessons` | GetAllLessons | Lấy lessons |
| PUT | `/api/sections/:section_id/lessons/reorder` | ReorderLessons | Sắp xếp lại lessons |
| GET | `/api/lessons/:id` | GetLessonByID | Lấy lesson theo ID |
| PUT | `/api/lessons/:id` | UpdateLesson | Cập nhật lesson |
| DELETE | `/api/lessons/:id` | DeleteLesson | Xóa lesson |

**Phase 1 §2 + C-1 (review vòng 2):** `GET /api/sections/:section_id/lessons` nay là route yêu cầu
auth, và mỗi lesson trả thêm `locked`/`lock_reason`/`progress` theo người đang gọi; bài bị khoá
**lược bỏ hẳn key `contents`** (không phải `contents: []` — xem ghi chú ở `GET /api/courses/:id`).
Đây là một trong hai đường lấy danh sách lesson (đường kia là `GET /api/courses/:id`), cả hai dùng
CHUNG một hàm quyết định khoá nên không lệch nhau.

**Phase 1 §2:** `GET /api/lessons/:lesson_id/contents` trả **403** `{"message": "LESSON_LOCKED"}`
nếu bài đang bị khoá đối với người gọi (chặn ở tầng API, không chỉ ẩn ở UI).

**B-2 (review vòng 2 PR #60) — `GET /api/lessons/:id` khi bài bị khoá:** endpoint này (khác với
`GET /api/lessons/:lesson_id/contents` ở trên) trả **200** kèm metadata của lesson (title,
duration, is_preview...) nhưng **lược bỏ key `contents`** (không phải `contents: []` — tag
`omitempty`) và `locked: true`, `lock_reason` set đúng lý do
(`not_enrolled` | `previous_incomplete`) — KHÔNG trả lỗi, vì đây là endpoint "xem thông tin bài"
tổng quan (khác ngữ nghĩa "lấy nội dung để phát" của endpoint contents). Trước bản vá, endpoint
này bỏ qua hoàn toàn việc tính khoá và luôn trả `contents` thật (kể cả `video_url`/HLS url) bất
kể người gọi có được xem bài đó hay không.

**CAO-4 (review vòng 2):** giảng viên sở hữu khoá học chứa bài học, hoặc admin hệ thống, KHÔNG
BAO GIỜ bị khoá — áp dụng thống nhất trên cả ba nơi tính khoá: `GET /api/lessons/:id`,
`GET /api/lessons/:lesson_id/contents`, và `GET /api/courses/:course_id/sections`.

**Bảo mật video HLS (B-2, đã sửa):** các route `/api/hls/*` chỉ phục vụ URL có chữ ký HMAC ngắn hạn (query `exp`, `uid` tuỳ chọn, `sig`), do API nội dung bài học cấp qua `video_hls_url`. Chữ ký gắn với `upload_id` và thời hạn (2 giờ); thiếu, sai hoặc hết hạn trả 403 (`HLS_URL_INVALID` / `HLS_URL_EXPIRED`). Chỉ người được xem bài (đã ghi danh, chủ khoá, admin) hoặc khách xem bài preview của khoá đã publish mới nhận URL ký. `video_url` (file gốc, chữ ký phạm vi riêng) chỉ trả cho chủ khoá/admin. Cần biến môi trường `HLS_SIGNING_SECRET` (>= 32 ký tự); thiếu thì backend không khởi động. Bucket video (`MINIO_BUCKET_NAME`) là private: backend gỡ policy public-read mỗi lần khởi động, nên URL MinIO/CDN trực tiếp tới video trả 403 AccessDenied. Phụ đề `.vtt` trong bucket này được trả qua `GET /api/hls/object?key=..&exp=..&sig=..` (URL ký, chỉ `.vtt`) — `subtitle_url` trong response nội dung bài học đã là URL ký đó. Khi gắn `video_url` (upload nội bộ) vào nội dung bài học, upload phải do chính người thao tác tải lên hoặc người đó là admin: khác thì 403 `UPLOAD_NOT_OWNED`, upload không tồn tại 404 `UPLOAD_NOT_FOUND`. Ghi `subtitle_url` trỏ file `.vtt` trong bucket video (`PUT /api/lessons/:id` hoặc nội dung bài học) cũng phải do chính người ghi tải lên (hoặc admin), lỗi tương tự. `subtitle_url` không thuộc bucket video (URL ngoài, bucket khác) không được ký và bị bỏ khỏi response (có log cảnh báo). Backend dừng khởi động nếu không đặt được bucket video private (cần quyền `s3:PutBucketPolicy` / `s3:DeleteBucketPolicy`).

**Phase 1 §4 — phụ đề:** `PUT /api/lessons/:id` (`UpdateLessonDTO`) nhận thêm
`subtitle_url: string|null` — đây là đường GHI mà web dùng thật; backend lưu vào đúng
`lesson_content` type=`video` của bài và trả lại ở `LessonContentResponseDTO.subtitle_url`
(nguồn authoritative). `LessonResponseDTO.subtitle_url` chỉ là bản dự phòng. Gửi `""` để gỡ
phụ đề đang có. Bài **chưa có** content type=`video` nào thì trả **400**
`{"message": "LESSON_HAS_NO_VIDEO"}` (message cố định, không âm thầm bỏ qua) — đúng dạng với
`LESSON_LOCKED` ở §2.

#### 4.4 Lesson Content

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/lessons/:lesson_id/contents` | CreateContent | Tạo content |
| GET | `/api/lessons/:lesson_id/contents` | GetContent | Lấy contents (403 `LESSON_LOCKED` nếu bài chưa mở) |
| PUT | `/api/lessons/:lesson_id/contents/reorder` | ReorderContents | Sắp xếp lại contents |
| PUT | `/api/lessons/:lesson_id/contents/:id` | UpdateContent | Cập nhật content (nhận `subtitle_url`) |
| DELETE | `/api/lessons/:lesson_id/contents/:id` | DeleteContent | Xóa content |

#### 4.4b Lesson Attachments (Discord #9)

| Method | Path | Quyền | Mô tả |
|--------|------|-------|-------|
| GET | `/api/lessons/:lessonId/attachments` | Người xem được bài | Danh sách tài liệu, kèm URL tải có hạn |
| POST | `/api/lessons/:lessonId/attachments` | Chủ khoá / admin | Upload (multipart, field `file`) |
| DELETE | `/api/lessons/:lessonId/attachments/:attachmentId` | Chủ khoá / admin | Xoá bản ghi + object |

Mọi route cần đăng nhập (401 nếu thiếu token).

- **GET** `200 {"message", "data": {"items": [Attachment]}}`, thứ tự cũ trước mới sau.
- **POST** `201 {"message", "data": Attachment}`.
- **DELETE** `200 {"message"}`.

```json
{
  "id": "uuid",
  "file_name": "de-cuong.pdf",
  "file_size": 12345,
  "mime_type": "application/pdf",
  "url": "https://<MINIO_PUBLIC_ENDPOINT>/<bucket>/lesson-attachments/...?X-Amz-...",
  "url_expires_at": "2026-11-29T10:15:00Z",
  "created_at": "2026-11-29T10:00:00Z"
}
```

`url` là presigned GET MinIO, hạn **15 phút** (`url_expires_at`, UTC). Hết hạn thì gọi lại GET danh sách;
không lưu `url` lâu dài. File nằm ở bucket private `MINIO_BUCKET_NAME`, URL công khai trực tiếp không tải được.

Quyền xem dùng lại luật của `GET /api/lessons/:lesson_id/contents`: học viên đã ghi danh, bài
`is_preview` của khoá đã publish (mọi người đã đăng nhập), chủ khoá, admin hệ thống. Ghi/xoá dùng luật
của nội dung bài (chủ khoá hoặc admin).

| Tình huống | HTTP | Body |
|---|---|---|
| Bài không tồn tại / id sai định dạng / khoá chưa publish mà không được xem | 404 | `{"code": "ERR_NOT_FOUND", "message"}` |
| Thấy bài nhưng bài đang khoá với người xem (chưa ghi danh, học tuần tự) | 403 | `{"code": "LESSON_LOCKED", "message": "LESSON_LOCKED"}` |
| POST/DELETE bởi người không phải chủ khoá/admin | 403 | `{"code": "NOT_COURSE_OWNER", "message"}` |
| POST/DELETE khi khoá đang chờ duyệt | 409 | `COURSE_PENDING_REVIEW` (như sửa nội dung bài) |
| Thiếu file / file rỗng | 400 | `{"code": "ATTACHMENT_FILE_REQUIRED"}` |
| Loại file không cho phép | 400 | `{"code": "ATTACHMENT_TYPE_NOT_ALLOWED"}` |
| File > 4 MB | 413 | `{"code": "ATTACHMENT_TOO_LARGE"}` (body > 4 MiB bị Fiber chặn 413 trước) |
| `attachmentId` không thuộc bài này | 404 | `{"code": "ERR_NOT_FOUND"}` |

Loại file nhận: `pdf`, `docx`, `xlsx`, `pptx`, `zip`, `txt`, `png`, `jpg`/`jpeg`. Kiểm cả đuôi file lẫn nội dung
(magic bytes): đổi tên `.html` thành `.pdf` vẫn bị từ chối. Office cũ (`.doc`, `.ppt`, `.xls`) không nhận.
Xoá: bản ghi xoá trước, object MinIO xoá sau; lỗi xoá object chỉ ghi log, request vẫn `200`.

#### 4.5 Categories & Tags

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/categories` | GetAllCategories | Lấy categories (public) |
| GET | `/api/categories/:id` | GetCategoryByID | Lấy category theo ID |
| POST | `/api/categories` | CreateCategory | Tạo category |
| PUT | `/api/categories/:id` | UpdateCategory | Cập nhật category |
| DELETE | `/api/categories/:id` | DeleteCategory | Xóa category |
| GET | `/api/tags` | GetAllTags | Lấy tags (public) |
| GET | `/api/tags/:id` | GetTagByID | Lấy tag theo ID |
| POST | `/api/tags` | CreateTag | Tạo tag |
| PUT | `/api/tags/:id` | UpdateTag | Cập nhật tag |
| DELETE | `/api/tags/:id` | DeleteTag | Xóa tag |

#### 4.6 Khoá học thuộc tổ chức (05/12/2026)

Cột `courses.organization_id` (uuid, nullable, có index, FK `organizations(id)` ON DELETE SET NULL). **Rỗng = khoá cá nhân**, giữ nguyên mọi hành vi cũ (chủ khoá hoặc admin). Khoá của tổ chức thuộc về tổ chức; người tạo vẫn là tác giả (`instructor_id`). Một giảng viên có thể thuộc nhiều tổ chức: mỗi khoá chỉ gắn một tổ chức, chọn lúc tạo.

`organization_id` chỉ nhận lúc **tạo** khoá (`POST /api/courses`), không có trong body `PUT /api/courses/:id`. Response khoá (`CourseResponseDTO`) có thêm `organization_id` (vắng với khoá cá nhân).

`POST /api/courses` thêm trường tuỳ chọn `organization_id`:

| Người gọi | Kết quả |
|-----------|---------|
| không gửi `organization_id` | khoá cá nhân như cũ (cần `COURSES_CREATE`) |
| có `ORG_COURSES_MANAGE` trong đúng tổ chức (chủ tổ chức, quản trị, giáo vụ), kể cả khi không có `COURSES_CREATE` | `201`, khoá thuộc tổ chức |
| giảng viên có `COURSES_CREATE` và vai `ORG_TEACHER` active trong tổ chức | `201` |
| vai `ORG_TEACHER` mà không có `COURSES_CREATE`; kế toán; người ngoài; chủ tổ chức khác; vai đã bị gỡ; tổ chức không tồn tại hoặc đã xoá mềm / không hoạt động | `403` `COURSE_ORG_FORBIDDEN` |
| tổ chức hết hạn phí sàn | `403` `PLATFORM_FEE_EXPIRED` (khoá của tổ chức tính phí sàn theo tổ chức; khoá cá nhân vẫn theo giảng viên) |

Phí sàn: `PlatformFeeLock.CourseLocked` trả theo **tổ chức** với khoá của tổ chức (theo giảng viên với khoá cá nhân), nên khoá của tổ chức hết hạn bị ẩn khỏi cửa hàng và chặn học viên mới như khoá của giảng viên hết hạn; sửa khoá cũng bị chặn (`PLATFORM_FEE_EXPIRED`) với mọi người trừ admin hệ thống.

#### 4.7 Quản lý khoá học của tổ chức (05/12/2026)

Quyền theo từng việc (dùng helper `orgManagesCourse` / `orgReadsCourse` trong `internal/service/org_access.go`, đúng tổ chức sở hữu khoá, org role active, tổ chức còn hoạt động; vai hệ thống không bao giờ được tính; **khoá cá nhân không bao giờ bị nâng quyền**, kể cả khi tác giả là thành viên tổ chức):

| Việc | Quyền (any-of) | `ORG_OWNER` / `ORG_ADMIN` | `ORG_ACADEMIC` | `ORG_ACCOUNTANT` / `ORG_TEACHER` / người ngoài / tổ chức khác |
|------|----------------|:---:|:---:|:---:|
| Xem danh sách, mở chi tiết khoá nháp / chờ duyệt / lưu trữ | `ORG_COURSES_VIEW`, `ORG_COURSES_MANAGE`, `COURSES_APPROVE_OWN_ORG` | có | có | không |
| Sửa thông tin, mở lại khoá lưu trữ, đổi giảng viên phụ trách | `ORG_COURSES_MANAGE` | có | có | không |
| Lưu trữ (ẩn) khoá `published -> archived` | `COURSES_DELETE_ORG` | có | không (`403 COURSE_ARCHIVE_FORBIDDEN`) | không |

Tác giả (giảng viên tạo khoá) vẫn sửa được khoá của mình như trước. Nội dung bài học (chương, bài, quiz) vẫn do giảng viên phụ trách chỉnh sửa; người quản lý tổ chức đọc được nội dung qua `GET /api/courses/:id` (không bị khoá bài, không thấy đường dẫn video gốc).

**Danh sách khoá của tổ chức**: `GET /api/organizations/:organization_id/courses?status=&keyword=&instructor_id=&page=&page_size=` (Bearer; active_org_id phải khớp tổ chức trên URL, hoặc admin hệ thống). Trả `{data: {courses: [CourseResponseDTO], total, page, page_size}}`, mọi trạng thái nếu không lọc `status` (`draft|pending_review|published|rejected|archived`, giá trị lạ `400`). `organization_id` lấy từ URL, **không** đọc từ query nên không xem được khoá của tổ chức khác.

**Sửa khoá**: dùng lại `PUT /api/courses/:id`. Người quản lý tổ chức nhận cùng luật và cùng lỗi như tác giả (`409 COURSE_PENDING_REVIEW` khi đang chờ duyệt, `400 COURSE_STATUS_CHANGE_NOT_ALLOWED` khi đổi trạng thái không hợp lệ: PUT không xuất bản được). Thêm trường:

| Trường | Ý nghĩa |
|--------|---------|
| `instructor_id` | đổi giảng viên phụ trách. Chỉ khoá của tổ chức, bởi người có `ORG_COURSES_MANAGE` hoặc admin hệ thống. Người mới phải là giảng viên và là thành viên active của tổ chức (admin: chỉ cần là giảng viên). Gửi lại đúng người hiện tại không đổi gì. Response mang `instructor` mới |

Lỗi: `403` (không phải chủ khoá / không có quyền tổ chức), `403 PLATFORM_FEE_EXPIRED` (tổ chức hết hạn phí sàn: khoá chỉ đọc, người có quyền tổ chức và cả tác giả nhận mã này, admin hệ thống không bị chặn), `403 COURSE_REASSIGN_FORBIDDEN` (tác giả tự chuyển khoá), `403 COURSE_ARCHIVE_FORBIDDEN`, `400 COURSE_PERSONAL_REASSIGN` (khoá cá nhân), `400 COURSE_INSTRUCTOR_NOT_ORG_MEMBER`, `400 COURSE_INSTRUCTOR_NOT_TEACHER`.

---

### 5. Classes

#### 5.1 Class CRUD

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/classes` | CreateClass | Tạo class |
| GET | `/api/classes` | GetAllClasses | Lấy classes (public) |
| GET | `/api/classes/me` | GetMyClasses | Lớp tôi được phân công + lớp có buổi tôi dạy thay chưa qua cửa sổ truy cập, mới tạo trước. Lớp dạy thay đang trong cửa sổ (cùng luật xem lớp của `GET /api/classes/:id`) là dòng đủ; cửa sổ chưa mở là dòng tối giản `{id, name, course_id, course_name, teacher_role:"substitute", can_manage:false, can_assign_teachers:false, access_opens_at}` (chi tiết lớp còn 404 tới `access_opens_at`). Mỗi dòng có `teacher_role` (`primary`/`assistant`/`substitute`), `can_manage`, `can_assign_teachers` (cùng luật với `GET /api/classes/:id`; người dạy thay không có quyền ghi) |
| GET | `/api/classes/:id` | GetClassByID | Lấy class theo ID |
| PUT | `/api/classes/:id` | UpdateClass | Cập nhật class |
| DELETE | `/api/classes/:id` | DeleteClass | Xóa class |
| GET | `/api/courses/:course_id/classes` | GetClassesByCourseID | Lấy classes trong course |
| POST | `/api/courses/:course_id/classes` | CreateClassForCourse | Tạo class trong course |
| GET | `/api/courses/:course_id/classes/:id/contents` | GetContentScheduleForClass | Lấy schedule content |

**Model fields:**
- `start_date` - Ngày bắt đầu lớp
- `end_date` - Ngày kết thúc lớp
- `room_id` - Phòng mặc định của lớp tổ chức (GD1 B1d, §3d); `PUT` gỡ bằng `clear_room: true`. Buổi học cũng có `room_id` riêng.

#### 5.2 Teacher-Class

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/classes/:id/teachers` | AssignTeacherToClass | Gán teacher |
| DELETE | `/api/classes/:id/teachers/:teacherId` | RemoveTeacherFromClass | Xóa teacher |
| GET | `/api/classes/:id/teachers` | GetTeachersByClass | Lấy teachers |

#### 5.3 Student-Class

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/classes/:id/students` | EnrollStudentToClass | Ghi danh student. Một học viên chỉ học MỘT lớp mỗi khoá: đã học một lớp khác (đang `active`) của cùng khoá thì `409 ERR_ALREADY_IN_COURSE_CLASS` kèm `class_id`, `class_name` (lớp đang học), `course_id`. Lớp không gắn khoá và lớp của khoá khác không bị ràng buộc |
| DELETE | `/api/classes/:id/students/:studentId` | RemoveStudentFromClass | Xóa student |
| GET | `/api/classes/:id/students` | GetStudentsByClass | Lấy students |

#### 5.4 Class Lesson Content (Schedule)

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/lesson-contents/:id/classes/bulk` | BulkAssignClassesToContent | Gán nhiều classes |
| POST | `/api/lesson-contents/:id/classes` | AssignClassToContent | Gán class với schedule |
| GET | `/api/lesson-contents/:id/classes` | GetClassesForContent | Lấy classes của content |
| PUT | `/api/lesson-contents/:id/classes/:class_id` | UpdateClassContentSchedule | Cập nhật schedule |
| DELETE | `/api/lesson-contents/:id/classes/:class_id` | RemoveClassFromContent | Xóa class khỏi content |

**Schedule fields:**
- `open_date` - Ngày mở content
- `due_date` - Deadline
- `scheduled_at` - Giờ livestream bắt đầu
- `end_at` - Giờ livestream kết thúc

**Bảo mật (issue #58, vá 2026-09-15):** cả 5 endpoint (bao gồm
`GET /api/courses/:course_id/classes/:id/contents` = `GetContentScheduleForClass`) giờ đòi hỏi
người gọi là **GV của lớp / instructor của khoá chứa lớp / admin hệ thống** cho các thao tác
GHI (gán/sửa/xoá lịch); riêng 2 endpoint ĐỌC
(`GetClassesForContent`, `GetContentScheduleForClass`) cho phép thêm **học sinh của lớp** đọc
lịch của chính lớp mình. Người không thoả điều kiện nhận **403**. Trước đây nhóm này chỉ có
`auth` (đăng nhập), không kiểm quyền gì — bất kỳ user nào cũng gán/sửa/xoá được lịch của lớp
bất kỳ, hoặc đọc được lịch/tên lớp của lớp bất kỳ.

---

### 6. Attendance

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/classes/:classId/attendances` | MarkAttendance | Điểm danh (bulk) |
| GET | `/api/classes/:classId/attendances` | GetAllAttendances | Lấy attendances |
| GET | `/api/classes/:classId/attendances/:id` | GetAttendanceByID | Lấy attendance theo ID |
| PUT | `/api/classes/:classId/attendances/:id` | UpdateAttendance | Cập nhật attendance |
| DELETE | `/api/classes/:classId/attendances/:id` | DeleteAttendance | Xóa attendance |

**Model fields:**
- `date` - Ngày điểm danh (DATE type)
- `status` - present/absent/late/excused

---

### 7. Enrollment & Progress

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/courses/:courseId/enroll` | Enroll | Ghi danh course |
| DELETE | `/api/courses/:courseId/enroll` | Unenroll | Hủy ghi danh |
| GET | `/api/enrollments` | GetMyEnrollments | Lấy enrollments của tôi |
| GET | `/api/enrollments/:id` | GetEnrollmentDetail | Chi tiết enrollment |
| PUT | `/api/lessons/:lessonId/progress` | UpdateLessonProgress | Cập nhật tiến độ (JSON body) |
| POST | `/api/progress` | TrackProgressBeacon | Nhận tiến độ từ `navigator.sendBeacon` khi đóng tab (body `text/plain`, không đặt được header) |
| GET | `/api/lessons/:lessonId/quizzes` | GetQuizzesByLesson | Quiz của bài học — mảng phẳng, `200 []` khi bài không có quiz |

Ghi chú về `GET /api/lessons/:lessonId/quizzes`: trả **mảng phẳng** (không bọc envelope)
vì web unwrap một lớp rồi gọi `.length`; trả `200 []` chứ không `404` khi bài không có
quiz, để client phân biệt được "bài rỗng" với "route không tồn tại".

**Phase 1 §1 — chống tua (mở rộng `PUT /lessons/:lessonId/progress` và `POST /progress`):**

Request (cả 2 đường, 3 field mới đều optional để client cũ vẫn chạy):
```json
{
  "position_seconds": 754,
  "duration_seconds": 1200,
  "played_ranges": [[0, 120], [118, 754]]
}
```
Server merge `played_ranges` với dữ liệu đã lưu (`lesson_progress.played_ranges`, JSONB). Một
khoảng có `end` vượt quá `duration` (sai số làm tròn phía client, hoặc heartbeat cuối trước khi
video kết thúc) bị **CẮT (clamp)** về `duration`, KHÔNG bị bỏ — chỉ khi `start` CŨNG đã vượt quá
`duration` (vô lý, không clamp về gì được) thì khoảng đó mới bị loại hoàn toàn. `watched_seconds`
= tổng độ dài sau merge, `watched_pct = round(watched_seconds/duration*100, 1)`. Server tự chốt
`completed` khi `watched_pct >= course.min_video_pct`; client gửi thẳng `status: "completed"` mà
chưa đạt ngưỡng thì bị **bỏ qua** (không phải lỗi — response vẫn trả `status` thật). `completed`
là bất biến (không bao giờ hạ cấp) — client cũ vẫn có thể gửi kèm `status` (vd `in_progress` khi
đóng tab) trong body heartbeat, giá trị này bị bỏ qua hoàn toàn nếu bài đã `completed`, không lỗi
và không hạ cấp.

**B-1 (review vòng 2 PR #60) — `duration` dùng để tính `watched_pct` LUÔN LÀ GIÁ TRỊ SERVER, không
phải `duration_seconds` client gửi lên:** trước bản vá, server tin thẳng `duration_seconds` do
client tự khai làm mẫu số — một client (lỗi hoặc cố ý) khai `duration_seconds` nhỏ hơn nhiều so
với độ dài thật của video khiến `watched_pct` nhảy gần 100% chỉ với vài giây xem thật. Từ bản vá
này, mẫu số ưu tiên `lesson_contents.duration` (content type=`video` của bài), sau đó
`lesson_videos.duration_seconds` (bảng legacy) — `duration_seconds` client gửi CHỈ được dùng khi
CẢ HAI nguồn trên đều bằng 0 (bài chưa gắn content video nào, dữ liệu thiếu), và giá trị đó khi
dùng sẽ được lưu **sticky-max** (không bao giờ giảm) trên bản ghi tiến độ — một request sau đó
khai một `duration_seconds` nhỏ hơn không được phép hạ mẫu số xuống.

**Giới hạn theo thời gian thực (chống gửi tay `played_ranges`):** server không thấy video được
phát nên không tin `played_ranges` là đã xem; nó chỉ cho tính thêm số giây MỚI mà thời gian thực
cho phép. Mỗi bản ghi `lesson_progress` có một ngân sách (`progress_credit_seconds`, mốc
`progress_credited_at`, không xuất ra JSON) tăng `2 × 1.1` giây mỗi giây thực (tốc độ phát tối đa
2x + 10% sai số), trần `max(1800, độ dài video × 1.1)` giây — bài dài hơn 27 phút thì trần theo độ
dài bài, để client chỉ gửi một lần ở cuối video vẫn chốt được.

Gốc của ngân sách ở lần ghi `played_ranges` ĐẦU TIÊN của bài (hàng chưa có `progress_credited_at`,
gồm cả bản ghi cũ):
- Học viên đã mở phiên học cho bài này (`POST /learning-sessions`, giờ `created_at` của server) trong
  24 giờ trước: tính từ phiên SỚM nhất đó, ngân sách = `thời gian thực kể từ lúc mở phiên × 2.2`
  (tối thiểu 30 giây, tối đa bằng trần). Web tạo phiên khi mở bài có video; app mobile tạo phiên ở
  lần phát đầu và chỉ gửi `played_ranges` một lần ở 90% và một lần ở cuối video
  (`PUT /lessons/:id/progress`), nên cần gốc này mới chốt được bài.
- Không có phiên nào (chưa tạo, tạo lỗi/429, hoặc quá 24 giờ): ngân sách ban đầu 30 giây (đủ một
  nhịp heartbeat 10 giây ở 2x), KHÔNG tính từ `created_at` của bản ghi.

Từ lần ghi thứ hai, ngân sách tính từ `progress_credited_at` như trên (không đọc lại phiên). Mỗi
request chỉ tiêu ngân sách cho phần `played_ranges` chưa có trong dữ liệu đã lưu; xem lại đoạn đã
tính không tốn gì. Phần vượt ngân sách bị cắt từ cuối (giữ đoạn đầu theo thời gian video), các
khoảng đã lưu giữ nguyên, request vẫn trả `200`. Hệ quả: `{"played_ranges":[[0,D]]}` gửi tay trên
bài chưa xem chỉ được ~30 giây; tạo phiên rồi gửi tay ngay vẫn bị chặn theo thời gian đã trôi qua kể
từ lúc mở phiên × 2.2; xem thật ở 2x, heartbeat đầu lỗi rồi gửi dồn, backlog dài, mobile gửi một lần ở
90%/cuối video, beacon đóng tab và nhiều tab của cùng một người đều nằm trong ngân sách. Lưu ý còn
lại: chờ đủ thời gian thực (có hoặc không có phiên) rồi mới gửi tay vẫn được tính (tối đa 2.2 giây
video mỗi giây chờ) — không thể phân biệt với xem thật nếu không có tín hiệu từ trình phát.

**Đơn vị:** `duration_seconds` (request) là **giây**, do client đọc trực tiếp từ media player;
`lesson_contents.duration` (đã có từ trước) cũng lưu **giây**, cùng đơn vị. `lessons.duration_minutes`
là **phút** — không dùng trường này để tính `watched_pct`, chỉ hiển thị tổng thời lượng bài học.

Response `data` (`LessonProgressStateDTO`, đổi kiểu trả về so với bản trước Phase 1):
```json
{
  "lesson_id": "uuid",
  "status": "not_started|in_progress|completed",
  "watched_seconds": 700,
  "watched_pct": 58.3,
  "last_position_seconds": 754,
  "completed_at": "2026-09-15T05:00:00Z|null",
  "next_lesson_unlocked": true
}
```

---

### 7b. Notes (Ghi chú theo mốc thời gian — Phase 1 §3)

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/lessons/:lessonId/notes` | ListByLesson | Ghi chú của TÔI trong 1 bài — `?sort=newest\|oldest` (mặc định newest) |
| POST | `/api/lessons/:lessonId/notes` | CreateNote | Tạo ghi chú (`{timestamp_seconds, content}`), 201 |
| GET | `/api/courses/:courseId/notes` | ListByCourse | Ghi chú của TÔI trong cả khoá — `?section_id=&sort=` |
| PUT | `/api/notes/:id` | UpdateNote | Sửa (`timestamp_seconds?`, `content?`) |
| DELETE | `/api/notes/:id` | DeleteNote | Xóa |

`Note`: `{id, lesson_id, lesson_title, section_id, section_title, course_id, timestamp_seconds,
content, created_at, updated_at}`. Chỉ chủ sở hữu đọc/sửa/xoá (so `user_id`); tạo ghi chú yêu
cầu đã enroll khoá chứa bài học đó. `content` tối đa 2000 ký tự.

---

### 7c. Quiz — chế độ practice/official (Phase 1 §6)

Dùng lại 22 route quiz đã có (chưa liệt kê đầy đủ trong tài liệu này — xem `internal/router/quiz_router.go`).
Hai thay đổi của Phase 1:

- `POST /api/quizzes/:id/start` nhận thêm body optional `{"mode": "official"|"practice"}`
  (mặc định `official`). `practice` không tính vào `quiz_max_attempts` (không tính điểm khoá —
  `quiz_pass_score` để Phase 2). Response thêm `mode` để client biết đang ở chế độ nào.
- `GET /api/quizzes/:id/attempts/:attemptId` — mỗi câu trong `answers[]` trả thêm
  `correct_answer_ids: string[]`; trường này và `explanation` **chỉ xuất hiện sau khi đã nộp bài**
  (`attempt.completed_at != null`) — đang làm dở thì cả hai đều vắng mặt, tránh lộ đáp án đúng.

**BREAKING CHANGE (B-3, review vòng 2 PR #60) — `is_correct`/`explanation` giấu trước khi nộp
bài trên `GET /api/quizzes/:id` và `GET /api/quizzes/:id/questions`:**

Trước bản vá này, hai endpoint đọc quiz THÔ (không phải attempt) trả về nguyên vẹn
`Question.explanation` và `Answer.is_correct` cho BẤT KỲ ai gọi có đăng nhập — kể cả học viên
chưa nộp bài, đọc thẳng đáp án đúng từ `GET /api/quizzes/:id/questions` trước khi làm bài.

- `AnswerResponseDTO.is_correct` đổi từ `bool` (`omitempty`, luôn hiện khi `true`) sang
  **`*bool` optional** (`omitempty`) — **web phải đổi kiểu `QuizAnswer.is_correct` sang
  optional/nullable** để đọc đúng trường hợp field này VẮNG MẶT trong response.
- `QuestionResponseDTO.explanation` (đã là `*string, omitempty` từ trước) giờ cũng bị đặt `null`
  cùng điều kiện.
- **Điều kiện hiện đầy đủ:** người gọi là instructor sở hữu khoá học chứa quiz này (qua
  `Quiz.CourseID` trực tiếp, hoặc `Quiz.LessonID` → section → course, hoặc — với quiz gắn
  livestream — `Quiz.SessionID.HostID == userID` hoặc `Quiz.SessionID.CourseID`), hoặc admin hệ
  thống. Mọi người gọi khác (kể cả đã đăng nhập, đã enroll khoá) nhận `is_correct`/`explanation`
  = vắng mặt (`null`) trên CẢ HAI endpoint này.
- Đáp án đúng vẫn xem được đúng như trước qua `GET /api/quizzes/:id/attempts/:attemptId` **sau
  khi nộp bài** — không đổi gì ở đường đó.

**CAO-6 (review vòng 2) — chế độ `practice` không lẫn vào thống kê giảng viên:**

- Attempt mode=`practice` **vẫn được chấm điểm** để học viên thấy kết quả ngay (không đổi hành
  vi `SubmitQuiz`).
- `GET /api/quizzes/:id/results` (`GetQuizResults`, danh sách attempt cho GV) và
  `GET /api/quizzes/:id/statistics` (`GetQuizStatistics`, điểm trung bình/cao/thấp/pass-rate)
  giờ **CHỈ tính trên attempt `mode="official"`** — attempt `practice` không còn kéo lệch số
  liệu GV nhìn thấy.
- `POST /api/quizzes/:id/submit` nhận thêm body optional `attempt_id: string` (uuid) — client đã
  nhận `attempt_id` từ response của `POST /start`, gửi lại để nộp ĐÚNG attempt đang dở khi có
  CẢ MỘT attempt `official` VÀ một attempt `practice` cùng dang dở cho cùng quiz (ví dụ mở hai
  tab). Không gửi (client cũ) → hành vi cũ được giữ nguyên: chọn attempt dang dở MỚI NHẤT.

---

### 8. Cart & Orders

#### 8.1 Cart

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/cart` | GetCart | Lấy giỏ hàng |
| POST | `/api/cart` | AddToCart | Thêm vào giỏ |
| DELETE | `/api/cart` | RemoveFromCart | Xóa khỏi giỏ |
| DELETE | `/api/cart/clear` | ClearCart | Xóa toàn bộ giỏ |
| GET | `/api/cart/check/:courseID` | CheckCourseInCart | Kiểm tra course trong giỏ |
| PUT | `/api/cart/:courseID/class` | SetCartClass | Đổi/bỏ lớp đã chọn của một mục giỏ, body `{"class_id": uuid\|null}` |

#### 8.2 Orders

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/orders` | CreateOrder | Tạo order |
| GET | `/api/orders/me` | GetUserOrders | Lấy orders của tôi |
| GET | `/api/orders/:id` | GetOrder | Chi tiết order |
| POST | `/api/orders/:id/cancel` | CancelOrder | Hủy order |
| POST | `/api/orders/:id/payment-intent` | CreatePaymentIntent | Tạo payment intent |
| GET | `/api/orders/:id/payment-status` | GetPaymentStatus | Lấy trạng thái payment |
| POST | `/api/orders/:id/check-payment` | CheckPayment | Kiểm tra payment |
| GET | `/api/orders/admin` | ListOrders | Danh sách đơn của mọi người dùng (admin, quyền `PAYMENTS_MANAGE`) |

**Query của `GET /api/orders/admin`:** `page`, `limit` (mặc định 1 / 20), `status` (một trong các trạng thái đơn, sai trả 400), `user_id`, `from`, `to` (RFC3339) và:

| Param | Ý nghĩa |
|-------|---------|
| `q` | Tìm theo **mã đơn** (vd `FX-000226`) **hoặc email / họ tên / tên đăng nhập của người mua**. Khớp "chứa chuỗi", không phân biệt hoa/thường **và dấu tiếng Việt** (`nguyen` khớp `Nguyễn`); ký tự `%` `_` `\` khớp literal. Cắt khoảng trắng hai đầu; rỗng hoặc vắng = không lọc. Kết hợp AND với các tham số còn lại; `total` và phân trang tính trên tập đã lọc. |

**Request DTO (CreateOrderRequest):**
```json
{
  "source": "cart|buy_now",
  "course_ids": ["uuid"],
  "coupon_code": "string",
  "note": "string",
  "idempotency_key": "string",
  "class_selections": [{"course_id": "uuid", "class_id": "uuid"}]
}
```

#### 8.3 Chọn lớp khi mua khoá

Học viên xem lớp + lịch học của khoá TRƯỚC khi mua và chọn lớp lúc mua; mọi chỗ nhận `class_id` đều TUỲ CHỌN (client cũ/mobile không đổi).

- `GET /api/courses/:course_id/open-classes` (công khai, đăng nhập tuỳ chọn): `{"data": [...]}` các lớp `status=active` chưa kết thúc (`end_date` rỗng hoặc >= hôm nay giờ VN) của khoá đã xuất bản (khoá không tồn tại / chưa xuất bản: 404). Mỗi lớp: `id, name, description, start_date, end_date, max_students (null = không giới hạn), student_count, seats_left (null = không giới hạn), is_full, organization_name, teachers[{id, full_name}] (thiếu tên thì "Giáo viên", không bao giờ lộ tên đăng nhập), schedules[{day_of_week (0 = Chủ nhật), start_time, end_time, room, effective_from, effective_until}]` (chỉ lịch đang hoạt động), `next_session {date, start_time, end_time}|null` (buổi chưa huỷ có giờ bắt đầu sớm nhất còn ở tương lai, không giới hạn số ngày; không có buổi nào thì suy từ lịch định kỳ, tính từ max(hôm nay, `start_date`)), `is_member` (người gọi đã trong lớp; khách luôn false).
- `GET /api/me/classes` (cần đăng nhập, khách 401): `{"data": [{"class_id", "class_name", "status", "is_ended", "partner_locked", "course_id"?, "course_title"?}]}` = MỌI lớp người gọi đang học (`student_classes` active, lớp chưa xoá), kể cả lớp không gắn khoá (không có `course_id`/`course_title`) và nhiều lớp cùng khoá (dữ liệu cũ trước luật một lớp mỗi khoá); lớp đã kết thúc/lưu trữ vẫn có (`is_ended`, `status`); vào sau cùng trước; chưa có lớp nào thì `[]`. Trang "Lớp của tôi" của học viên dựng từ endpoint này (trước đây suy lớp từ các khoá đã ghi danh qua `/courses/:id/my-class` nên lớp không gắn khoá không hiện và hai lớp cùng khoá chỉ hiện một). `GET /api/classes/me` vẫn chỉ là lớp giảng dạy.
- `GET /api/courses/:course_id/my-class` (cần đăng nhập, khách 401): `{"data": {"class_id", "class_name", "status", "is_ended"} | null}` = lớp người gọi đang học (`student_classes` active, lớp chưa xoá) trong khoá, vào sau cùng trước; `null` khi chưa có lớp nào (kể cả khoá không tồn tại). `status` là trạng thái của lớp, `is_ended` = lớp đã qua `end_date` (giờ VN).
- `POST /api/cart` nhận thêm `class_id`; `GET /api/cart` và `POST /api/cart` trả thêm `class_id`, `class_name` (null khi chưa chọn). Lớp đã bị xoá mềm coi như chưa chọn: `class_id` trả null và checkout bỏ qua lựa chọn đó.
- `POST /api/orders`: `class_selections` ghi đè lớp của mục giỏ (`source=cart`) hoặc là nguồn duy nhất (`buy_now`); mục thuộc khoá không có trong đơn bị bỏ qua. Mục đơn trả `class_id`, `class_name`. Cùng `idempotency_key` mà lớp hiện tại của request (mục giỏ còn lại, hoặc `class_selections`) khác lớp của đơn đã tạo: trả lỗi "idempotency payload mismatch" như khi key dùng lại với payload khác, không replay lặng lẽ; retry sau khi giỏ đã dọn vẫn replay đơn cũ.
- `POST /api/courses/:courseId/enroll` (khoá miễn phí) nhận body tuỳ chọn `{"class_id": uuid}`; body rỗng vẫn hợp lệ. Khoá được kiểm TRƯỚC lớp: khoá chưa xuất bản trả 404, khoá ngừng bán 409 `COURSE_NOT_FOR_SALE` (không lộ tên lớp/chỗ).
- Lỗi (cart, order, enroll; body `{code, message, course_id, class_id, class_name, course_title}`): **400 `CLASS_NOT_OPEN`** (lớp không thuộc khoá, không `active` hoặc đã kết thúc) và **409 `CLASS_FULL`**. Chỗ chỉ được giữ khi xếp lớp thật (không giữ chỗ lúc vào giỏ/đặt đơn): kiểm lúc tạo đơn (fail fast) và kiểm lại dưới khoá hàng lúc hoàn tất đơn.
- Sau khi đơn hoàn tất (trả tiền, 0đ, đối soát) hoặc ghi danh miễn phí, học viên được xếp vào lớp đã chọn. Lỗi lớp (đầy, đóng, sai khoá) KHÔNG làm hỏng đơn: học viên vẫn ở trong khoá, chưa có lớp, được log và báo học viên + giảng viên. Không chọn lớp mà khoá có lớp `active`: báo giảng viên chủ khoá cần xếp lớp. Thông báo dùng loại `course_update`, `reference_type` `class` (hoặc `course`), `reference_id` tương ứng, `data` `{course_id, class_id, kind, order_id?}`. Giáo viên/tổ chức thêm tay (`POST /classes/:id/students`) cũng báo học viên. Luật một học viên một lớp mỗi khoá (mã `ERR_ALREADY_IN_COURSE_CLASS`, 409, kèm `class_id`/`class_name` của lớp đang học và `course_id`): chặn ở `POST /classes/:id/students`, khi chọn lớp lúc thêm giỏ (`POST /cart`, `PUT /cart/:courseID/class`), tạo đơn (`class_selections`, gồm phụ huynh mua cho con) và ghi danh miễn phí (`class_id`), và khi đổi `course_id` của lớp (`PUT /classes/:id`) làm một học viên của lớp học hai lớp của khoá đích (kèm `student_id`). Chọn đúng lớp đang học không phải xung đột. Dữ liệu cũ đã học hai lớp cùng khoá giữ nguyên, chỉ không thêm được nữa. Xếp lớp: học viên đã ở một lớp khác của cùng khoá (giáo viên xếp tay) thì không xếp thêm lớp thứ hai (chỉ log, không thông báo); dòng `student_classes` cũ (dropped/completed) của đúng lớp đó được bật lại thành active và báo "đã được xếp lớp". "Cần xếp lớp" chỉ gửi khi khoá còn lớp `active` CHƯA kết thúc. Thêm tay vào lớp không gắn khoá vẫn báo học viên (câu không nhắc khoá).
- Xếp thay thế: lớp đã chọn không nhận được lúc xếp lớp (đầy, không còn `active`, đã kết thúc, bị xoá) thì học viên được xếp vào lớp mở khác của CÙNG khoá theo luật `open-classes` (còn chỗ, chưa kết thúc, không bị khoá phí sàn), ưu tiên `start_date` sớm nhất (rỗng xếp cuối), rồi nhiều chỗ trống nhất, dưới cùng khoá lớp với xếp thường. Báo học viên "Lớp X đã đủ chỗ, bạn được xếp vào lớp Y của khoá Z." (`data.kind` = `class_reassigned`, `reference` = lớp mới). Không có lớp nào thì giữ hành vi cũ (báo học viên + giảng viên, chờ xếp tay). Chạy lại (đối soát, webhook) không xếp thêm hay báo thêm.
- `GET /api/orders/:id` (chủ đơn hoặc admin): mỗi mục đơn trả thêm `class_placement` ("assigned" = đang ở lớp đã chọn; "reassigned" = lớp đã chọn không nhận được nên được xếp sang lớp khác; "pending" = chưa có lớp, chờ giáo viên xếp; `null` với đơn chưa hoàn tất và khoá tự học) và `first_session_at` (RFC3339 giờ VN của buổi học sắp tới gần nhất của lớp đang ở, `null` khi chưa có lớp/lịch). Với đơn đã hoàn tất mà học viên đã có lớp, `class_id`/`class_name` là lớp họ ĐANG Ở (có thể khác lớp đã chọn); còn `pending` thì giữ lớp đã chọn.
- Rời lớp: huỷ ghi danh (`DELETE /courses/:id/enroll`) và hoàn tiền đơn (thu hồi ghi danh) đặt `student_classes.status` = `dropped` cho mọi lớp của khoá (không xoá dòng, giữ điểm danh/điểm). Dòng `dropped` không giữ chỗ (số chỗ, `GET /classes/:id/students` và `student_count` bỏ qua) và được bật lại khi học viên được xếp lại vào đúng lớp còn chỗ. Lớp không có `end_date` mà đã có buổi học, mọi buổi (chưa huỷ) đều trước hôm nay và không còn lịch lặp sắp tới thì coi là đã kết thúc: không hiện ở `open-classes`, không chọn/mua được.
- Chữa bước xếp lớp dở: `order_items.class_assigned_at` (nullable) được ghi khi bước xếp lớp của mục XONG (xếp được, hoặc thất bại dứt khoát đã báo). Mục có `class_id` mà `class_assigned_at` NULL trên đơn `completed` (tiến trình chết giữa commit và xếp lớp) được chạy lại, idempotent: ở kiểm tra thanh toán / `payment-status` của đơn đã hoàn tất, và ở job đối soát định kỳ (sau 30 giây kể từ lúc hoàn tất, để không chạy chồng lượt vừa commit). Đơn 0đ xếp lớp TRƯỚC khi dọn giỏ; dọn giỏ lỗi chỉ được log, không chặn xếp lớp.

### Hình thức học (`delivery_mode`) và đăng ký báo khai giảng

- `courses.delivery_mode`: `self_paced` (mặc định, mọi khoá cũ; học video, mua là học ngay) | `cohort` (học theo lớp có lịch). Có trong `POST /courses` + `PUT /courses/:id` (tuỳ chọn; giá trị lạ -> 400) và mọi response khoá học mang `level` (`GET /courses`, `/courses/slug/:slug`, `/courses/:id`, `/courses/mine`, giỏ hàng/wishlist `course`, trang công khai giáo viên).
- Khoá `cohort` chưa có lớp "mở còn chỗ" (cùng quy tắc `open-classes`: `status=active`, chưa kết thúc, chưa đủ chỗ) thì mua không được: `POST /cart`, `POST /orders` (`source=cart` và `buy_now`), `POST /courses/:courseId/enroll` trả **409 `COURSE_NO_OPEN_CLASS`** ("Khoá học chưa mở lớp, hãy đăng ký nhận thông báo khai giảng", kèm `course_id`). Lớp học viên chọn mà đầy/đóng thì `CLASS_FULL`/`CLASS_NOT_OPEN` vẫn thắng. Không áp cho hoàn tất đơn đã trả tiền.
- **Khoá tự học không có lớp** (chỉ khoá `cohort` mới có lớp):
  - `POST /api/classes` và `POST /api/courses/:course_id/classes` với khoá `self_paced` trả **422 `COURSE_NOT_COHORT`** (`message` tiếng Việt: "Khoá tự học không có lớp. Hãy đổi khoá sang hình thức học theo lớp trước khi tạo lớp."). `PUT /api/classes/:id` đổi `course_id` sang khoá tự học khác cũng trả lỗi này; gửi lại đúng `course_id` hiện tại thì không kiểm, nên lớp cũ vẫn sửa được. Lưu ý: client đọc `code`/`message` của 422.
  - `PUT /api/courses/:id` đổi `delivery_mode` từ `cohort` sang `self_paced` khi khoá còn lớp chưa lưu trữ (`draft`/`active`, chưa xoá) trả **409 `COURSE_HAS_CLASSES`**. Gửi lại `self_paced` cho khoá đã là `self_paced`, hay đổi khi mọi lớp đã `archived`, thì bình thường.
  - Dữ liệu cũ: migration khi khởi động đổi khoá `self_paced` đang có lớp chưa lưu trữ sang `cohort` (idempotent, log số khoá đã đổi). Khoá `cohort` vẫn chỉ bán khi còn lớp mở còn chỗ.
  - `GET /api/me/timetable` (học viên) và lịch/timetable của con phụ huynh chỉ hiện buổi của lớp mà học viên còn ghi danh khoá của lớp (chưa xoá, chưa hết hạn); lớp của khoá `self_paced` không bao giờ hiện. Lớp không gắn khoá (lớp cá nhân/tổ chức) giữ nguyên.
  - Khoá tự học không có lớp nên mọi lựa chọn lớp cho khoá đó bị **bỏ qua** (không lỗi `CLASS_NOT_OPEN`, không tạo thành viên lớp): `class_id` còn trong giỏ, `class_selections` của `POST /orders` (`source=cart` và `buy_now`), `class_id` của `POST /cart`, `PUT /cart/:courseID/class` và `POST /courses/:courseId/enroll`. `GET /cart` không trả `class_id`/`class_name` cho khoá tự học. Khoá `cohort` giữ nguyên kiểm tra lớp (400 `CLASS_NOT_OPEN`, 409 `CLASS_FULL`).
- `GET /api/enrollments` (và chi tiết ghi danh khi có thông tin khoá): mỗi phần tử thêm `course_delivery_mode` (`self_paced` | `cohort`, từ `courses.delivery_mode`, lấy cùng lượt Preload khoá nên không thêm truy vấn) để thẻ "Khoá học của tôi" hiện nhãn hình thức học. Vắng khi không có thông tin khoá (vd phản hồi `POST /courses/:courseId/enroll` vừa tạo).
- `PUT /api/classes/:id` (và `PUT /api/courses/:course_id/classes/:id`) có thêm hai lỗi **422** kèm `code` và `message` tiếng Việt:
  - `CLASS_CAPACITY_BELOW_ENROLLED`: `max_students` nhỏ hơn số học viên đang trong lớp (cùng cách đếm với lúc xếp học viên vào lớp). Bằng đúng số học viên thì được. Chỉ kiểm khi request gửi `max_students`.
  - `CLASS_INVALID_DATE_RANGE`: `end_date` trước `start_date`, tính trên giá trị sau khi áp request (gửi riêng một đầu thì so với đầu còn lại đã lưu). Cùng ngày thì được. Chỉ kiểm khi request gửi `start_date` hoặc `end_date`, nên lớp cũ có dữ liệu sai vẫn sửa được tên/mô tả.
- `GET|POST|DELETE /api/courses/:course_id/intake-subscription` (cần đăng nhập), luôn trả `{"data": {"subscribed": bool}}`. GET: có dòng đang chờ (`notified_at` rỗng). POST idempotent (tạo dòng hoặc đặt lại `notified_at` về null), lỗi: 404 khoá chưa xuất bản, 400 `COURSE_NOT_COHORT`, 409 `ALREADY_ENROLLED`, 409 `COURSE_HAS_OPEN_CLASS`. DELETE xoá dòng.
- Người đang chờ chỉ được báo khi khoá thật sự mua được, tức có lớp "mở còn chỗ" (cùng quy tắc trên). Kiểm lại sau mỗi lần tạo lớp, sửa lớp (`status`, `end_date`, `max_students`, đổi khoá) và gỡ học viên khỏi lớp (`DELETE /api/classes/:id/students/:studentId`, nhả một chỗ): nếu mua được thì mọi người đang chờ nhận thông báo `course_update` ("Khoá {khoá} đã mở lớp", nội dung nêu một lớp còn chỗ, `reference_type=course`, `data={course_id, class_id}` với `class_id` là lớp còn chỗ đó) và `notified_at` được đặt. Bật lại một lớp đã đầy không báo ai, người chờ vẫn chờ. Idempotent (người đã được báo không bị báo lại); chạy sau khi lớp đã lưu, lỗi chỉ log.
- Ghi danh miễn phí thành công (`POST /courses/:courseId/enroll`) và hoàn tất đơn (trả phí, hoặc đơn 0đ kể cả `buy_now`) gỡ các khoá đó khỏi giỏ của học viên; khoá khác trong giỏ giữ nguyên. Gỡ giỏ lỗi chỉ log, không làm hỏng ghi danh.
- `GET /api/courses/:id` cho chủ khoá/admin có thêm `intake_subscriber_count` (số người đang chờ); phản hồi công khai không có khoá này.

---

### 9. Vouchers

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/vouchers/public` | GetPublicVouchers | Lấy vouchers public |
| GET | `/api/vouchers/code/:code` | GetVoucherByCode | Lấy voucher theo code |
| GET | `/api/vouchers/me` | GetUserSavedVouchers | Lấy vouchers đã lưu |
| POST | `/api/vouchers/:id/save` | SaveVoucher | Lưu voucher |
| DELETE | `/api/vouchers/:id/save` | UnsaveVoucher | Bỏ lưu voucher |
| POST | `/api/vouchers` | CreateVoucher | Tạo voucher |
| GET | `/api/vouchers` | GetAllVouchers | Lấy tất cả vouchers |
| GET | `/api/vouchers/:id` | GetVoucher | Chi tiết voucher |
| PUT | `/api/vouchers/:id` | UpdateVoucher | Cập nhật voucher |
| DELETE | `/api/vouchers/:id` | DeleteVoucher | Xóa voucher |
| POST | `/api/vouchers/:id/restore` | RestoreVoucher | Khôi phục voucher |
| POST | `/api/vouchers/:id/activate` | ActivateVoucher | Kích hoạt voucher |
| POST | `/api/vouchers/:id/deactivate` | DeactivateVoucher | Vô hiệu hóa voucher |
| GET | `/api/vouchers/:id/stats` | GetVoucherStats | Thống kê voucher |

---

### 10. Teachers

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/teachers` | GetAllTeachers | Lấy teachers (public) |
| GET | `/api/teachers/:id` | GetTeacher | Chi tiết teacher |
| DELETE | `/api/teachers/:id` | DeleteTeacher | Xóa teacher |
| GET | `/api/teachers/me/students` | GetMyStudents | Lấy students của tôi |
| GET | `/api/teachers/me/contacts` | GetMyContacts | Danh bạ giáo viên nhắn được (xem 10.1) |
| GET | `/api/teachers/:id/reviews` | TeacherReview.List | Đánh giá các khoá của giảng viên, công khai (xem 20c) |
| POST | `/api/teacher-profiles` | CreateTeacherProfile | Tạo teacher profile |
| GET | `/api/teacher-profiles` | GetAllTeacherProfiles | Lấy teacher profiles |
| GET | `/api/teacher-profiles/:id` | GetTeacherProfileByID | Chi tiết profile |
| PUT | `/api/teacher-profiles/:id` | UpdateTeacherProfile | Cập nhật profile |
| DELETE | `/api/teacher-profiles/:id` | DeleteTeacherProfile | Xóa profile |

#### 10.1 Danh bạ giáo viên: `GET /api/teachers/me/contacts`

Trả những người giáo viên đang dùng vai TEACHER được phép nhắn tin: học viên (ghi danh khoá của giáo viên, hoặc đang học một lớp chưa lưu trữ mà giáo viên tạo / là chủ khoá / được gán dạy, với điều kiện lớp đó gắn với một khoá hoặc một tổ chức còn sống; lớp cá nhân không khoá không tổ chức KHÔNG cấp quyền nhắn) và phụ huynh của họ (liên kết `active` và `can_contact_teachers = true`). Dùng chung một định nghĩa (`TeacherReachRepository`) với guard `POST /conversations/direct`: ai có trong danh bạ thì tạo được cuộc trò chuyện, ngoại trừ người đã chặn giáo viên (vẫn hiện để web ghi "Đã chặn", nhưng tạo cuộc trò chuyện trả 403).

- Auth: Bearer; vai đang dùng trong token phải là TEACHER, sai vai trả `403 { "code": "NOT_TEACHER" }`.
- Query: `q` (tên, tài khoản; không phân biệt dấu/hoa thường; với phụ huynh khớp cả tên con; không tìm theo email), `kind=student|parent|all` (mặc định `all`, giá trị khác trả `400 INVALID_CONTACT_KIND`), `class_id`, `course_id` (UUID, sai định dạng trả `400`), `limit` (mặc định 200, tối đa 500).
- Mỗi người một dòng. Sắp xếp: đang online trước, rồi tên A→Z. `total` là số người khớp bộ lọc trước khi cắt `limit`. `filters` là toàn bộ khoá/lớp của giáo viên (không bị `q`/`kind` thu hẹp) để web dựng bộ lọc mà không gọi thêm API.
- `is_blocked`: true khi có chặn ở MỘT trong hai chiều giữa giáo viên và người đó (người bị chặn vẫn nằm trong danh bạ). Phụ huynh luôn có `contexts: []`.
- Không trả số điện thoại hay email.

```json
{
  "message": "Contacts retrieved successfully",
  "data": {
    "contacts": [
      { "user_id": "uuid", "kind": "student", "name": "Nguyễn Văn An", "user_name": "an.nv", "avatar": null, "is_online": true, "is_blocked": false,
        "contexts": [{ "course_id": "uuid|null", "course_name": "Python cơ bản", "class_id": "uuid|null", "class_name": "10A1", "completed": false }],
        "children": [] },
      { "user_id": "uuid", "kind": "parent", "name": "Trần Thị Bình", "user_name": "binh.tt", "avatar": null, "is_online": false, "is_blocked": false,
        "contexts": [], "children": [{ "user_id": "uuid", "name": "Nguyễn Văn An" }] }
    ],
    "total": 2,
    "filters": { "courses": [{ "id": "uuid", "name": "Python cơ bản" }], "classes": [{ "id": "uuid", "name": "10A1", "course_id": "uuid" }] }
  }
}
```

Thay đổi guard đi kèm: giáo viên nhắn được học viên chỉ học trong lớp gắn khoá hoặc tổ chức (trước đây `403`), học viên của lớp cá nhân không khoá không tổ chức thì không, và học viên của lớp đã lưu trữ không còn nhắn được qua nhánh lớp.

---

### 11. File Upload & Media

#### 11.1 Basic Upload

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/upload` | UploadImage | Upload ảnh |
| POST | `/api/upload/any` | Upload | Upload file bất kỳ |
| DELETE | `/api/upload` | DeleteFile | Xóa file |

#### 11.2 Video Upload

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/videos/health` | Health | Health check |
| POST | `/api/videos/upload/init` | InitVideoUpload | Khởi tạo upload |
| POST | `/api/videos/upload/presigned-urls` | GetPresignedURLs | Lấy presigned URLs |
| POST | `/api/videos/upload/chunk-complete` | CompleteChunkUpload | Hoàn thành chunk |
| POST | `/api/videos/upload/complete` | CompleteVideoUpload | Hoàn thành upload |
| GET | `/api/videos/upload/:upload_id/status` | GetUploadStatus | Trạng thái upload |
| GET | `/api/videos/upload/:upload_id/resume` | GetResumeInfo | Thông tin resume |
| GET | `/api/videos/upload/incomplete` | GetIncompleteUploads | Uploads chưa hoàn thành |
| DELETE | `/api/videos/upload/:upload_id` | AbortUpload | Hủy upload |
| POST | `/api/videos/upload/:upload_id/reprocess` | ReprocessVideo | Re-process video |
| GET | `/api/videos/processing/queue` | GetProcessingQueue | Queue đang xử lý |

**Trường `url` của `POST /api/videos/upload/complete` (V-I, review web):** response trả thêm
`data.url` — URL của chính object vừa upload, dựng từ `bucket` + `object_key` thật của upload
record. Web cần trường này để lấy URL file nó vừa upload (VD file phụ đề `.vtt` gắn vào lesson
content); trước đây response chỉ có `object_key` nên web phải yêu cầu giáo viên dán URL thủ công.
Khi `MINIO_PUBLIC_ENDPOINT` được cấu hình, host trong `url` là endpoint public đó thay vì
`MINIO_HOST:MINIO_PORT` nội bộ.

#### 11.3 HLS Streaming (yêu cầu URL ký)

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/hls/:upload_id/info` | GetVideoInfo | Thông tin video |
| GET | `/api/hls/:upload_id/master.m3u8` | GetMasterPlaylist | Master playlist |
| GET | `/api/hls/:upload_id/video.mp4` | StreamOriginalVideo | Stream original |
| GET | `/api/hls/:upload_id/:quality/index.m3u8` | GetPlaylist | Quality playlist |
| GET | `/api/hls/:upload_id/:quality/:segment` | GetSegment | Video segment |

---

### 12. Livestream

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/livestream` | Create | Tạo livestream |
| GET | `/api/livestream` | GetAll | Lấy livestreams |
| GET | `/api/livestream/:id` | GetByID | Chi tiết livestream |
| PUT | `/api/livestream/:id` | Update | Cập nhật livestream |
| DELETE | `/api/livestream/:id` | Delete | Xóa livestream |
| POST | `/api/livestream/:id/start` | Start | Bắt đầu livestream |
| POST | `/api/livestream/:id/end` | End | Kết thúc livestream: dừng ghi hình đang mở, xoá phòng; phòng của một buổi học thì buổi đó được chốt `completed` và `end_time` cắt về phút kết thúc thật khi lúc đó nằm trong giờ của buổi hôm nay (kết thúc trước giờ bắt đầu hoặc sau giờ dự kiến thì giữ giờ dự kiến; buổi đã huỷ giữ nguyên). Buổi đã xong không chiếm giờ còn lại nên "Dạy ngay" bấm lại tạo buổi MỚI với phòng mới. Phòng không còn `live` thì `409` |
| POST | `/api/livestream/:id/join` | Join | Tham gia livestream |
| POST | `/api/livestream/:id/leave` | Leave | Rời livestream |
| GET | `/api/livestream/:id/participants` | GetParticipants | Lấy participants |
| POST | `/api/livestream/:id/mute` | MuteParticipant | Tắt microphone hoặc camera đang phát của học sinh; giữ quyền tự bật lại |
| POST | `/api/livestream/:id/kick` | KickParticipant | Kick participant |
| POST | `/api/livestream/:id/lock-whiteboard` | LockWhiteboard | Lock whiteboard |
| POST | `/api/livestream/:id/unlock-whiteboard` | UnlockWhiteboard | Unlock whiteboard |
| POST | `/api/livestream/:id/screenshare/start` | StartScreenShare | Bắt đầu share màn hình |
| POST | `/api/livestream/:id/screenshare/stop` | StopScreenShare | Dừng share màn hình |
| POST | `/api/livestream/:id/screenshare/enable` | EnableStudentScreenShare | Cho học viên chia sẻ màn hình (mặc định) |
| POST | `/api/livestream/:id/screenshare/disable` | DisableStudentScreenShare | Cấm học viên chia sẻ màn hình, thu quyền người đang chia sẻ |

**Camera/microphone:** Học sinh mặc định được phát `camera` và `microphone`; thiết bị vẫn tắt khi mới vào phòng.
Giáo viên/người quản trị phiên có thể gọi `POST /api/livestream/:id/mute` với
`{"user_id":"<student UUID>","action":"mute","source":"camera"}` để tắt camera hoặc `source:"microphone"`
để tắt mic. Bỏ `source` giữ tương thích với client cũ: tắt mic. API chỉ tắt track được chọn, không thu quyền
phát, không bật thiết bị từ xa, không đổi quyền bảng trắng hoặc chia sẻ màn hình. Học sinh có thể tự bật lại.
Quyền màn hình vẫn cấp riêng qua `/screenshare/start`; `/screenshare/stop` giữ nguyên quyền camera/microphone.

**Cài đặt chia sẻ màn hình của học viên (`settings.is_screen_share_enabled`).** Người quản trị phiên gọi
`POST /api/livestream/:id/screenshare/enable|disable` (body rỗng). Cờ ghi vào `settings` và metadata phòng LiveKit nên mọi
client (kể cả người vào muộn) đọc được trạng thái. Khi tắt: `/screenshare/start` cho học viên trả `409` với
`code: "SCREEN_SHARE_DISABLED"`, và mọi học viên đang được cấp nguồn màn hình bị thu quyền ngay (LiveKit gỡ track), cam/mic giữ
nguyên. Host/giáo viên vẫn tự chia sẻ được. Buổi tạo trước khi có cờ (thiếu khoá trong `settings`) tính là bật. Học viên tự
gọi `start` vẫn nhận `403` như trước (chỉ người quản trị phiên được gọi).

**Schedule fields:**
- `scheduled_at` - Giờ dự kiến bắt đầu
- `started_at` - Giờ thực tế bắt đầu
- `ended_at` - Giờ kết thúc

**Khung phòng và vòng đời tự động (12/2026).** Buổi có `scheduled_at` (T) có khung phòng `[T - 15 phút, E + 15 phút)`, E =
`scheduled_end_at` hoặc T + 1 giờ, tính lại từ lịch đang lưu mỗi lần:
- `POST /:id/start` ngoài khung trả `409` (trước T-15: chưa tới giờ mở phòng; từ E+15: phòng đã đóng), mọi vai trò kể cả
  host. `POST /:id/join` chỉ từ T-15 cho mọi vai trò (trước đây host 30 phút). Buổi lẻ (không gắn buổi học) từ E+15 trả
  `409 SESSION_ENDED` dù job chưa chạy, và token cấp ra hết hạn đúng E+15 (token cũ không vào lại được sau khi đóng).
- Job `one_off_livestream_lifecycle_sweep` (30 giây, chạy được nhiều instance) cho buổi lẻ: đóng trước — `scheduled`/`live`
  tới E+15 thành `ended` (đóng cứng, dừng ghi hình, xoá phòng LiveKit, ngắt mọi người); dọn phòng LiveKit thất bại thì thử
  lại (cột `room_closed_at`); rồi mở — `scheduled` trong khung được mở phòng (một `room_name` cố định), LiveKit lỗi thì lượt
  sau thử lại. Buổi đã kết thúc/huỷ không bao giờ mở lại. Phiên gắn buổi học vẫn do job phòng buổi học quản.
  Phiên mở tay không có `scheduled_at` đang `live` tự đóng sau `started_at` + 4 giờ
  (`OneOffUnscheduledMaxDuration`); phiên chưa từng bắt đầu thì không tự đóng.
- Sau E+15 `status` trả ra là `ended` (kèm `is_overdue=true` nếu chưa từng bắt đầu) cho MỌI người xem, kể cả chủ buổi
  (trước đây chủ buổi vẫn thấy `scheduled`); bộ lọc `?status=` cùng định nghĩa.

**`POST /api/livestream` nhận `class_session_id` (uuid, tuỳ chọn).** Có thì buổi live là phòng của buổi học đó: buổi phải
thuộc `class_id` (`400` nếu không), chưa huỷ/kết thúc và chưa quá giờ kết thúc + 15 phút (`409`), không tồn tại `404`.
Buổi đã có phòng thì trả lại phòng đó (không tạo phiên thứ hai); chưa có thì tạo phiên theo giờ của buổi và gắn vào buổi,
job phòng buổi học mở phòng ở T-15 và gửi một thông báo "phòng đã mở". Không có `class_session_id` mà giờ live trùng một
buổi sắp/đang diễn ra của lớp thì cũng gắn vào buổi đó như trên.

**Bảo mật (issue #58, vá 2026-09-15):** danh tính người gọi cho MỌI endpoint ở trên lấy từ
access token (`extractUserID`), không bao giờ từ body/URL. Các trường sau đã bị XÓA khỏi
request body và bị Fiber bỏ qua lặng lẽ nếu client vẫn gửi — **không phải lỗi, không đổi status
code**, nhưng client không nên gửi nữa:
- `POST /api/livestream/:id/join` — body không còn `user_id`, `role`. Vai trò (`teacher`/
  `student`) được server tự suy ra từ quan hệ thật (host/GV lớp/instructor khoá/học sinh đã
  enroll); người không có quan hệ gì với phiên nhận **403**.
- `POST /api/livestream/:id/screenshare/start|stop` — body không còn `user_id`.

Các endpoint quản trị phiên (`Update`, `Delete`, `Start`, `End`, `mute`, `kick`,
`lock/unlock-whiteboard`, `screenshare/*`) giờ trả **403** nếu người gọi không phải host của
phiên và cũng không phải GV của lớp/instructor của khoá chứa lớp đó — trước đây không kiểm gì.
`kick` còn chặn riêng trường hợp kick chính host (**403**).

**Bảo mật vòng 2 (issue #58, vá 2026-09-15):**
- `GET /api/livestream/:id`, `GET /api/livestream`, `GET /api/livestream/:id/participants` —
  trước đây bất kỳ user đăng nhập nào cũng xem/liệt kê được phiên bất kỳ. Giờ đòi hỏi người gọi
  là **thành viên phiên** (host/GV lớp/instructor khoá/học sinh đã enroll) mới xem được chi
  tiết/roster (**403** nếu không); `GET /api/livestream` chỉ liệt kê các phiên người gọi có
  quan hệ, trừ khi người gọi có quyền `SYSTEM_SETTINGS_MANAGE` (thấy toàn bộ).
  Phiên của lớp đã xoá mềm không còn hiện với học viên (cùng luật với timetable), cũng như ở
  `GET /api/parent/children/:childId/live-sessions` của phụ huynh; chủ buổi, giảng viên của lớp và instructor của khoá vẫn thấy.
- `GET /api/livestream?status=&page=&page_size=` phân trang sẵn: `{ data, total, page, page_size }`, `page_size` 1-100
  (thiếu hoặc < 1 về 20, lớn hơn 100 kẹp về 100), xếp `created_at` giảm dần với `id` phá hoà nên các trang không lặp/sót khi nhiều buổi tạo cùng lúc.
  Web cần lấy hết buổi đã kết thúc thì đọc `total` và gọi các trang tiếp theo (`page=2, 3, ...`).
- `class_id=<uuid>` (tuỳ chọn) chỉ lấy buổi của một lớp, cùng phân trang/`total` (trang lớp dùng tham số này thay vì
  tải 100 buổi rồi lọc ở web). Chỉ thu hẹp trong phạm vi quyền ở trên: lớp người gọi không dạy/học trả danh sách rỗng.
  Sai dạng UUID: `400 { "error": "invalid class_id" }`. Kết hợp được với `status`, `host_id`, `lesson_content_id`.
- `POST /api/livestream/:id/join` kiểm thành viên TRƯỚC trạng thái phiên: người không thuộc phiên (vd phụ huynh) luôn
  nhận `403 NOT_SESSION_MEMBER`, kể cả khi phiên đã kết thúc/huỷ/chưa tới giờ. Thành viên vẫn nhận lỗi trạng thái như cũ
  (`409 SESSION_ENDED`, ...), rồi `KICKED`, rồi phòng đầy.
- **Mã lỗi 403 cố định** (field `message` trong envelope JSON, web nên ghim vào field này thay
  vì so chuỗi): `NOT_SESSION_MEMBER` (không phải thành viên phiên/lớp), `NOT_SESSION_HOST`
  (thiếu quyền quản trị), `CANNOT_KICK_HOST`, `WHITEBOARD_LOCKED`, `KICKED` (đã bị kick khỏi
  chính phiên này — xem bên dưới). Áp dụng thống nhất cho mọi endpoint livestream/chat/
  whiteboard.
- `POST /api/livestream/:id/kick` — giờ **bền vững qua DB** (trước đây chỉ ngắt kết nối
  LiveKit, gọi lại `join` là vào lại được ngay). Người đã bị kick gọi lại
  `POST /api/livestream/:id/join` nhận **403** với `message: "KICKED"`.
- `POST /api/livestream/:id/screenshare/start|stop` — body **có lại** field `user_id`, nhưng
  đổi ý nghĩa: đây là **mục tiêu được duyệt/thu hồi chia sẻ màn hình** (host chỉ định học sinh
  nào), không phải danh tính người gọi (danh tính người gọi vẫn luôn lấy từ token, không đổi).
  Bỏ trống `user_id` = duyệt/thu hồi cho chính người gọi. Chỉ người có quyền quản trị phiên
  mới gọi được endpoint này. **Duyệt chia sẻ màn hình KHÔNG mở kèm camera/microphone** — học
  sinh được duyệt chỉ publish được hình/tiếng của màn hình, không tự bật được cam/mic qua
  endpoint này.
- LiveKit token (cấp khi `join`) rút ngắn thời hạn hiệu lực từ 24h xuống 4h.
- **Học sinh đã nghỉ lớp không còn là "thành viên"** (issue #58, vá 2026-09-15 vòng 3): học sinh
  có `student_classes.status` là `dropped`/`completed`/`pending` không còn join được phiên, không
  đọc/gửi được chat, và không còn thấy phiên đó trong `GET /api/livestream`. Dữ liệu cũ với
  `status` rỗng/NULL vẫn được coi là `active`.

---

### 13. Chat & Whiteboard

#### 13.1 Chat

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/chat/send` | Send | Gửi tin nhắn |
| GET | `/api/chat/:sessionId/messages` | GetMessages | Lấy tin nhắn |
| DELETE | `/api/chat/:id` | DeleteMessage | Xóa tin nhắn |
| POST | `/api/chat/:id/pin` | PinMessage | Ghim tin nhắn |
| POST | `/api/chat/:id/unpin` | UnPinMessage | Bỏ ghim tin nhắn |

**Bảo mật (issue #58, vá 2026-09-15):**
- `POST /api/chat/send` — body không còn `user_id` (đã xóa khỏi `SendChatMessageDTO`); người
  gửi lấy từ token. Người gọi phải là **thành viên của phiên** (host/GV lớp/instructor
  khoá/học sinh đã enroll) — không thì **403**. Trường `user_id` cũ trong body bị bỏ qua lặng
  lẽ nếu client vẫn gửi.
- `GET /api/chat/:sessionId/messages` — giờ đòi hỏi người gọi là thành viên phiên (**403** nếu
  không) — trước đây bất kỳ user đăng nhập nào cũng đọc được chat của phiên bất kỳ.
- `DELETE /api/chat/:id` — **đổi hợp đồng**: message id lấy từ URL `:id` (không còn từ body
  `message_id`), người xóa lấy từ token (không còn từ body `deleted_by`). Cho phép nếu là
  **tác giả tin nhắn** hoặc **người quản trị phiên** (host/GV lớp/instructor khoá); người lạ
  nhận 403. *Ghi chú:* trước bản vá này, endpoint luôn trả 400 khi gọi không kèm body đúng
  format — nếu web hiện đang gọi `DELETE /chat/:messageId` không kèm body (đúng như
  `chat.service.ts` đang làm) thì đây là một cải thiện, không phải thay đổi hành vi cần sửa.
- `POST /api/chat/:id/pin` và `/unpin` — giờ là thao tác **kiểm duyệt**, chỉ người quản trị
  phiên mới gọi được (**403** với người khác) — trước đây không kiểm gì.

#### 13.2 Whiteboard

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/whiteboard/:sessionId/snapshot` | GetSnapshot | Lấy snapshot |
| POST | `/api/whiteboard/:sessionId/snapshot` | SaveSnapshot | Lưu snapshot |
| POST | `/api/whiteboard/:sessionId/event` | BroadcastEvent | Broadcast event |

**Ảnh trong snapshot (`files`):** `POST .../snapshot` nhận thêm `files`: map `fileId -> {id, mimeType, created, dataURL}`;
`GET` trả lại `files` (snapshot cũ chưa có ảnh trả `{}`). `dataURL` là URL ảnh đã upload qua `POST /api/upload`, không nhúng base64.
Server từ chối **400** (`code` ổn định, `message` tiếng Việt) khi: quá 200 ảnh (`WHITEBOARD_TOO_MANY_FILES`), hoặc có ảnh
`mimeType` không phải `image/*` / `dataURL` không nằm dưới `MINIO_PUBLIC_ENDPOINT` (`WHITEBOARD_INVALID_FILE`). Server không bao giờ tải các URL này.

**Bảo mật (issue #58, vá 2026-09-15):** cả 3 endpoint giờ đòi hỏi người gọi là **thành viên của
phiên** (host/GV lớp/instructor khoá/học sinh đã enroll) — trả **403** nếu không. Trước đây bất
kỳ user đăng nhập nào cũng đọc/ghi/phát được bảng trắng của bất kỳ phiên nào. Không đổi
path/body field nào — chỉ thêm kiểm quyền.

**Bảo mật vòng 2 (issue #58, vá 2026-09-15):**
- `POST /api/whiteboard/:sessionId/snapshot` (SaveSnapshot) — khi bảng đang bị khoá
  (`lock-whiteboard`), giờ trả **403** (`message: "WHITEBOARD_LOCKED"`) nếu người gọi không
  phải người quản trị phiên. Trước đây chỉ `BroadcastEvent` (realtime) kiểm khoá bảng, còn lưu
  snapshot thì không — học sinh ghi đè được toàn bộ trạng thái đã lưu kể cả khi GV đã khoá.
- Khi GV khoá/mở bảng (`lock-whiteboard`/`unlock-whiteboard`), quyền gửi dữ liệu qua LiveKit
  data-channel (vẽ bảng) của mọi người tham gia không phải host/GV được đồng bộ theo (tắt khi
  khoá, bật lại khi mở) — trước đây chỉ đổi trạng thái trong DB, không đồng bộ LiveKit thật.

---

### 14. Assignments & Submissions

#### 14.1 Assignments

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/assignments` | Create | Tạo assignment |
| GET | `/api/assignments` | GetBySession | Lấy assignments theo session |
| GET | `/api/me/assignments` | GetMine | Bài tập đã công bố của MỌI lớp/phiên người gọi đang học (QA7 C16) |
| GET | `/api/assignments/:id` | GetByID | Chi tiết assignment |
| GET | `/api/assignments/:id/sandbox` | GetSandbox | Lấy sandbox |
| PUT | `/api/assignments/:id` | Update | Cập nhật assignment |
| DELETE | `/api/assignments/:id` | Delete | Xóa assignment |
| POST | `/api/assignments/:id/publish` | Publish | Publish assignment |
| POST | `/api/assignments/:id/unpublish` | Unpublish | Unpublish assignment |
| GET | `/api/assignments/:id/testcases` | GetTestCases | Lấy test cases |
| POST | `/api/assignments/:id/testcases` | AddTestCase | Thêm test case |
| POST | `/api/assignments/:id/testcases/import` | ImportTestCases | Import test cases |
| DELETE | `/api/assignments/:id/testcases/:tcId` | DeleteTestCase | Xóa test case |
| PUT | `/api/assignments/:id/testcases/:tcId` | UpdateTestCase | Sửa một test case (2026-12-04) |

**Quyền nhóm sửa bài (2026-12-04, quyết định PO 04/12: chủ tổ chức xem và sửa mọi thứ trong tổ chức):** `PUT /api/assignments/:id`,
`DELETE /api/assignments/:id`, `POST .../publish`, `POST .../unpublish`, `POST .../testcases`, `POST .../testcases/import`,
`PUT .../testcases/:tcId`, `DELETE .../testcases/:tcId` dùng cùng luật **ghi** của "Quản lý bài tập của giảng viên"
(`AssignmentManageService.AuthorizeEdit`): chủ phiên live / giảng viên khoá / giảng viên lớp (`CanManage`), admin, hoặc người có
**`ORG_ASSIGNMENTS_MANAGE`** ở tổ chức của lớp chứa bài (GD0 B0b, mục 2.2b; trước: chỉ vai `ORG_OWNER`). Vai tổ chức chỉ có quyền
xem lớp: không sửa được. Không xem được bài (người ngoài, chủ tổ chức khác) → 404 `ERR_NOT_FOUND`; xem được mà không có quyền (học viên) → 403 `ERR_FORBIDDEN`; quyền đến từ vai chủ tổ chức mà lớp
của đối tác đang hết hạn phí sàn → 403 `PLATFORM_FEE_EXPIRED` (vai tổ chức có quyền đọc bài tập vẫn **xem** được bài, chỉ đọc);
người không có quyền trên bài ở lớp đang khoá phí sàn (học viên, người ngoài) → 404 như bài không xem được (không lộ bài tồn tại /
đang khoá). Thân lỗi quyền (404/403) giờ là `{ code, message }` (trước là
`{ error }`); 401 thiếu đăng nhập và 400 id sai định dạng vẫn là `{ error }` như cũ. `POST .../testcases` và `.../import` cũng chạy
validator: `input`/`expected_output` bắt buộc, import ≥ 1 mục → 400 `ERR_VALIDATION` kèm `errors`.
`GET .../testcases` vẫn theo quyền xem; `include_hidden=true` có hiệu lực với người sửa được bài (kể cả chủ tổ chức).
`GET /api/assignments/:id` (theo quyền xem) trả thêm `data.can_write: bool` = người gọi qua luật sửa bài ở trên (`AuthorizeEdit`;
từ chối / khoá phí sàn → `false`; lỗi hạ tầng ghi log và `false`, vẫn 200). Vai đang dùng là `STUDENT` / `ORG_STUDENT` / `PARENT`
luôn nhận `can_write: false` mà không kiểm quyền sửa. Chỉ để client ẩn/hiện nút sửa; các route ghi vẫn tự kiểm quyền.

**PUT `/api/assignments/:id`** — mọi trường tuỳ chọn (bỏ trống = giữ nguyên): `title` (3..255), `description`, `difficulty`
(`easy|medium|hard`), `language` (mảng, ≥ 1 phần tử), `starter_code`, `time_limit`, `memory_limit`, `start_time`, `end_time` (RFC3339;
`null`, bỏ trống hoặc chuỗi rỗng = giữ nguyên — không xoá được mốc qua PUT),
`allow_late_submission`, `late_penalty_percent`, `max_late_days`, `grace_period_minutes`. Không đổi được qua đây: `type`, lớp/phiên,
`closed_at` (dùng `/close`, `/reopen`, `/extend`), công bố (dùng `/publish`, `/unpublish`). Lỗi:
- 400 `ERR_VALIDATION` `{ code, message, errors: [{field, tag, message}] }` khi sai tag (tên quá ngắn, difficulty lạ, `language: []`).
- 400 `ERR_INVALID_TIME` (kèm `field`: `start_time` | `end_time`) khi thời điểm không đúng RFC3339 — trước đây bị bỏ qua im lặng.
- 400 `ERR_INVALID_TIME_RANGE` khi `start_time` hoặc `end_time` THỰC SỰ đổi (so tới giây) mà sau khi gộp với giá trị đang lưu
  `start_time` không trước `end_time`. Gửi lại đúng giá trị cũ không bị xét (bài cũ đang lệch vẫn sửa được tiêu đề).
- `POST /api/assignments` (tạo bài) theo cùng luật: thời điểm sai RFC3339 → 400 `ERR_INVALID_TIME` (kèm `field`; trước đây bị bỏ qua),
  có cả hai mốc mà `start_time` không trước `end_time` → 400 `ERR_INVALID_TIME_RANGE`; chuỗi rỗng = không gửi. Web (`toISOString`,
  `formatLocalISO`) và mobile (`toUtc().toIso8601String()`) đều gửi RFC3339 hợp lệ.
- 400 `ERR_DUE_DATE_IN_PAST` khi đổi `end_time` sang mốc đã qua (gửi lại `end_time` cũ thì không bị chặn).

**PUT `/api/assignments/:id/testcases/:tcId`** — body `{ input?, expected_output?, is_hidden?, display_order? }` (bỏ trống = giữ
nguyên; `input`/`expected_output` gửi thì không rỗng; `display_order` ≥ 0; sai → 400 `ERR_VALIDATION`). Test case không thuộc bài /
không tồn tại → 404 `ERR_NOT_FOUND`. Đổi `input` hoặc `expected_output` thì chấm lại như thêm/xoá test case (xem "Chấm lại khi đổi
test case"); đổi `is_hidden` (ẩn ↔ hiện) cũng chấm lại để `test_results` của bài nộp cũ được chụp lại theo trạng thái ẩn mới; chỉ
đổi `display_order` thì không chấm lại. Test case bị xoá giữa chừng (không ghi được dòng nào) → 404. → `{ message, data: TestCase }`
(dòng đọc lại sau khi ghi, `updated_at` mới).

**Schedule fields:**
- `start_time` - Giờ mở assignment
- `end_time` - Deadline
- `duration_minutes` - Thời gian làm bài

#### 14.2 Submissions

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| POST | `/api/submissions` | Submit | Nộp bài |
| POST | `/api/submissions/run` | RunCode | Chạy code với test |
| POST | `/api/submissions/run-custom` | RunCustomCode | Chạy code với custom test |
| POST | `/api/submissions/execute` | ExecuteCode | Chạy code tự do (cần đăng nhập, 20 lần/phút) |
| GET | `/api/submissions/:id` | GetByID | Chi tiết submission |
| GET | `/api/submissions/assignment/:assignmentId` | GetByAssignment | Submissions của assignment |
| GET | `/api/submissions/my/:assignmentId` | GetMySubmissions | Submissions của tôi |
| GET | `/api/submissions/user/:userId` | GetByUser | Submissions của user |

---

### 15. Analytics

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/analytics/livestream/:sessionId` | GetLivestreamAnalytics | Analytics livestream |
| GET | `/api/analytics/assignment/:assignmentId` | GetAssignmentAnalytics | Analytics assignment |
| GET | `/api/analytics/participants/:sessionId` | GetParticipantAnalytics | Analytics participants |
| GET | `/api/teacher/analytics/overview?months=6` | TeacherAnalyticsOverviewHandler.Overview | Tổng quan của CHÍNH giảng viên đăng nhập (vai TEACHER đang hoạt động, vai khác `403 NOT_TEACHER`). `months` 1..12 (mặc định 6, tháng hiện tại là tháng cuối, cắt tháng theo giờ Việt Nam). Trả `{ months, from, to, summary, enrollment_trend[], attendance_by_class[], assignment_submissions[], quiz_scores, revenue_by_month[], top_lessons[] }`. Mọi mục theo cùng khoảng `months` (bài tập tạo trong khoảng, lượt quiz chính thức nộp trong khoảng, bài học truy cập trong khoảng). Phạm vi: lớp được gán (`teacher_classes`) hoặc lớp của khoá mình là chủ; khoá/quiz của mình. Tỉ lệ 0..1, `null` khi chưa có mẫu. `enrollment_trend` và `revenue_by_month` đủ mọi tháng (tháng trống = 0); doanh thu là đơn `completed` sau phí nền tảng đã chốt, khớp ví giảng viên |

---

### 16. Gamification

#### 16.1 Achievements

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/achievements` | ListAchievements | Lấy achievements (public) |
| GET | `/api/achievements/me` | GetMyAchievements | Achievements của tôi |
| POST | `/api/achievements/:id/unlock` | UnlockAchievement | Unlock achievement |

#### 16.2 Leaderboard

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/leaderboard` | GetLeaderboard | Top users (public) |
| GET | `/api/leaderboard/me` | GetMyRank | Rank của tôi |

#### 16.3 Public Profile

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/users/:id/public-profile` | GetPublicProfile | Profile công khai |

---

### 17. Wallet

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/wallet/me` | GetWallet | Lấy ví student |
| GET | `/api/wallet/transactions` | GetTransactions | Lịch sử giao dịch |
| GET | `/api/wallet/teacher/me` | GetTeacherWallet | Lấy ví teacher (không tính khoá của tổ chức, xem §3e) |
| GET | `/api/wallet/teacher/transactions` | GetTeacherTransactions | Giao dịch teacher |
| PUT | `/api/wallet/teacher/bank-info` | UpdateBankInfo | Cập nhật bank info |

---

### 18. Parent Invitations

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/invitations/validate/:token` | ValidateInvitationToken | Validate token (public) |
| POST | `/api/invitations/invite` | InviteParent | Mời parent |
| GET | `/api/invitations/pending` | GetPendingInvitations | Invitations chờ |
| GET | `/api/invitations/sent` | GetSentInvitations | Invitations đã gửi |
| POST | `/api/invitations/:id/respond` | RespondToInvitation | Phản hồi invitation |
| POST | `/api/invitations/:id/revoke` | RevokeInvitation | Thu hồi invitation |

---

### 19. Discussion Forum

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/discussions` | ListPosts | Lấy posts (public, đăng nhập tuỳ chọn để có `user_vote`) — `?category=` lọc theo chuyên mục; `category=general` gồm cả bài `general` và bài chưa phân loại (category NULL/rỗng), khớp số đếm chip "Chung" của web |
| GET | `/api/discussions/:slug` | GetPostBySlug | Post theo slug |
| POST | `/api/discussions` | CreatePost | Tạo post — nhận thêm `lesson_id` (optional, Phase 1 §5) |
| GET | `/api/lessons/:lessonId/discussions` | ListByLesson | Hỏi đáp theo bài (Phase 1 §5) — `?page=&limit=`, cùng shape `ListPosts`, **yêu cầu đăng nhập (xem CAO-5 dưới)** |
| POST | `/api/discussions/:slug/comments` | AddComment | Thêm comment |
| POST | `/api/discussions/:id/vote` | Vote | Vote post/comment |
| DELETE | `/api/discussions/:id/vote` | RemoveVote | Xóa vote |
| DELETE | `/api/discussions/:id` | DeletePost | Xóa post |

**BREAKING CHANGE (CAO-5, review vòng 2 PR #60):** `GET /api/lessons/:lessonId/discussions`
TRƯỚC ĐÂY đăng ký "public" (không auth) — nhưng handler đã viết sẵn logic đọc `user_id` optional
để tính `user_vote` (đúng như `ListPosts`), nên trên đường public thật, `user_id` không bao giờ
được điền và `user_vote` LUÔN sai/rỗng ngay cả với chính người đang đăng nhập. Route này giờ nằm
sau `AuthMiddleware` — **cần token hợp lệ** (đổi từ public sang yêu cầu đăng nhập), đổi lại
`user_vote` tính đúng. `GET /api/discussions` (không theo lesson) vẫn public, nay đăng nhập tuỳ chọn để trả `user_vote`
(xem mục "API học viên" 12/2026).

---

### 20. Notifications

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/notifications` | ListNotifications | Lấy notifications |
| GET | `/api/notifications/unread-count` | GetUnreadCount | Số chưa đọc |
| GET | `/api/notifications/settings` | GetSettings | Cài đặt notifications |
| PUT | `/api/notifications/settings` | UpdateSettings | Cập nhật cài đặt |
| PATCH | `/api/notifications/read-all` | MarkAllAsRead | Đánh dấu tất cả đã đọc |
| PATCH | `/api/notifications/:id/read` | MarkAsRead | Đánh dấu đã đọc |
| DELETE | `/api/notifications/:id` | DeleteNotification | Xóa notification |
| POST | `/api/notifications/send` | SendNotification | Gửi notification |
| POST | `/api/notifications/devices` | RegisterDevice | Đăng ký token FCM của thiết bị |
| DELETE | `/api/notifications/devices` | UnregisterDevice | Huỷ token FCM của thiết bị |

**Push thiết bị qua FCM (2026-12-04).** Ngoài bản ghi in-app và sự kiện WebSocket `notification`, backend gửi thêm push
FCM tới điện thoại/trình duyệt của người nhận, với **cùng điều kiện** phát `notification` (các cột `push_*` bên dưới tắt
cả push). Tin nhắn mới (`new_message`) chỉ push cho người đang offline, giống bản ghi in-app. Server không có
`FIREBASE_CREDENTIALS_FILE`/`FIREBASE_CREDENTIALS_JSON` thì không gửi push, các API dưới vẫn hoạt động.

- `POST /api/notifications/devices` body `{ "token": "<FCM registration token>", "platform": "android" | "ios" | "web" }`
  → `200 { "message": "Device registered" }`. Gọi mỗi lần đăng nhập/mở app và khi FCM đổi token (gọi lại cùng token chỉ
  cập nhật thời điểm dùng). Token đã thuộc tài khoản khác trên cùng máy sẽ chuyển sang người gọi. Mỗi người giữ tối đa 10
  token mới nhất. Lỗi `400`: `ERR_DEVICE_TOKEN_REQUIRED`, `ERR_DEVICE_TOKEN_INVALID` (dài quá 4096 ký tự),
  `ERR_DEVICE_PLATFORM_INVALID`.
- `DELETE /api/notifications/devices` body `{ "token": "..." }` → `200 { "message": "Device unregistered" }`. Gọi **trước**
  khi đăng xuất (API cần đăng nhập). Token không có hoặc của người khác: vẫn `200`, không làm gì.
- Nội dung push: `notification.title`/`body` = `title`/`content` của thông báo. `data` (mọi giá trị là chuỗi):
  `notification_type`, `notification_id` (vắng với tin nhắn), `reference_type`, `reference_id`, `created_at`, `data`
  (chuỗi JSON của cột `notifications.data`, nếu có). Android dùng kênh `fortex_default`, độ ưu tiên cao.
- Token FCM báo không còn hợp lệ (gỡ app, hết hạn) bị xoá tự động sau lần gửi.

**Cài đặt thông báo có tác dụng khi gửi (2026-12-01).** (Từ 2026-12-04 có thêm push FCM, xem trên: cùng điều kiện với
sự kiện realtime.) Chưa có email cho các loại này; thông báo tới người dùng qua bản ghi in-app (`GET /api/notifications`) và sự kiện WebSocket `notification` phát
lúc tạo. Các cột `push_*` điều khiển sự kiện realtime đó: tắt thì **không phát** `notification` cho loại tương ứng, nhưng
bản ghi in-app **vẫn được lưu** (không mất thông tin như khoá học bị gỡ, kết quả duyệt khoá).

| Cột | Loại thông báo bị tắt đẩy realtime |
|-----|-----------------------------------|
| `push_course_updates` | `course_update`, `new_lesson` |
| `push_quiz_reminders` | `quiz_reminder` |
| `push_promotions` (mặc định `false`) | `promotion` (broadcast khuyến mãi còn lọc hẳn người nhận theo cột này như trước) |
| `push_achievements` | `achievement`, `certificate_earned`, `point_earned` |
| `push_streak_reminders` | `streak` |
| `push_child_focus_alerts` (2026-12-06) | `child_distracted` (phụ huynh: con mất tập trung khi học video) |

Mọi loại khác (`system`, `payment_*`, `friend_*`, `group_added`, `parent_invitation_*`, `absence_request_*`, `child_*` trừ `child_distracted`,
`lesson_reminder`, `event_reminder`) là thông báo tài khoản/giao dịch/bảo mật hoặc nhắc lịch: luôn được đẩy. Các cột
`email_*` được lưu nhưng chưa có nơi gửi email tương ứng. Người chưa từng lưu cài đặt dùng giá trị mặc định.
Sửa kèm: `PUT /api/notifications/settings` lần **đầu tiên** với giá trị `false` (ví dụ `push_course_updates: false`)
trước đây bị lưu và trả thành `true` (cột mặc định `true`); nay lưu và trả đúng `false`.

**Nhắc lịch `PUT /api/reminders/settings` (2026-12-01).** Gửi `is_enabled: false` nay lưu và trả `false` (trước đây phản
hồi và lần `GET` sau đều là `true`, cả khi tạo mới lẫn khi tắt cấu hình đang bật). Không gửi `is_enabled`: cấu hình mới được bật, cấu hình đã có **giữ nguyên** trạng thái đang lưu (không tự bật lại).
`id` trong phản hồi là id thật của dòng (dòng cũ khi cập nhật).

**Nhắc lịch `GET /api/reminders/settings` (2026-12-03).** Luôn trả đủ 4 loại theo thứ tự `class`, `livestream`, `assignment`,
`quiz`. Loại đã lưu trả dòng trong DB (có `id`); loại chưa lưu trả cấu hình mặc định **không có `id`**:
`{ "event_type", "remind_before_minutes": [15], "channels": ["in_app"], "is_enabled": true }` (bật giống mặc định khi `PUT`
tạo mới mà không gửi `is_enabled`). Mặc định này là cái bộ gửi dùng cho người chưa lưu cấu hình: nhắc trước 15 phút và lúc
bắt đầu qua thông báo trong app (bản ghi hộp thông báo + sự kiện WebSocket `notification`; chưa có push thiết bị FCM/APNs).

**Giới hạn hiện tại:** từ 04/12/2026 bộ gửi đọc `is_enabled` và `remind_before_minutes` của loại `class` và `livestream`
(xem mục "Nhắc lịch theo cài đặt" bên dưới). `channels` vẫn chỉ được lưu, mọi nhắc đều là thông báo trong app. Loại
`assignment` và `quiz` **chưa có bộ gửi nhắc** nào.
Kênh `channels` nhận chuỗi tự do (vd `in_app`, `push`, `email`), chưa kiểm theo danh sách. Trước đây user chưa lưu gì nhận `[]`. GET không ghi dòng nào. Dòng mặc định
**không có field `id`** (chưa có bản ghi); client coi `id` là tuỳ chọn và dùng `event_type` làm khoá. `PUT` một loại sẽ tạo
dòng thật, các lần `GET` sau trả `id` của nó.

**Phân trang `page_size` / `limit` (2026-12-03).** Giá trị lớn hơn tối đa của API nay bị **kẹp về tối đa** (thường 50 hoặc
100) thay vì rơi về mặc định (20, hoặc 10 với thảo luận); thiếu hoặc < 1 vẫn dùng mặc định. Ví dụ
`GET /api/absence-requests?page_size=100` trả tối đa 50 dòng với `page_size: 50`, không còn âm thầm trả 20. Client đọc
`page_size`/`total` trong phản hồi để biết có cần gọi trang tiếp. Metadata `page`/`page_size` (hoặc `limit`) trong phản hồi là
giá trị **đã kẹp, thật sự dùng cho truy vấn**, không phải giá trị client gửi (vd `GET /api/livestream?page_size=500` báo
`page_size: 100`; nhóm, hội thoại/tin nhắn, chat và người tham gia livestream cũng vậy). Áp dụng thêm cho (tối đa 100,
mặc định 20): danh sách lớp (`GET /api/classes`, lớp của tổ chức), giảng viên/học viên của lớp, bài tập theo lớp/phiên
(`GET /api/classes/:classId/assignments`, `GET /api/assignments?session_id=`), giao dịch ví học viên/giảng viên và yêu cầu
rút tiền (`limit`, kéo theo `total_pages`), voucher công khai và voucher đã lưu (`GET /api/vouchers/public`,
`GET /api/vouchers/me`: `limit` đã kẹp, `offset` âm về 0).

**Đăng nhập (2026-12-03).** Object `user` trong mọi phản hồi đăng nhập (`/auth/login`, OAuth, `/auth/select-role`,
`/auth/switch-role`, chọn/đổi hồ sơ và tổ chức, nhánh `needs_role_registration`) có cùng các field như `GET /auth/me`,
gồm `full_name` và `avatar_url` (vắng khi người dùng chưa đặt). `/auth/refresh-token` không trả `user`.

---

### 20b. Nhắn tin: sự kiện kênh cá nhân và reaction (2026-12-01)

Thêm (không đổi sự kiện cũ). Gói đầy đủ `conversation_message` vẫn chỉ phát ở kênh `conversation:<id>`. Ngoài ra:

| Sự kiện WebSocket | Gửi tới | Khi nào | Payload |
|-------------------|---------|---------|---------|
| `conversation_new_message` | kênh cá nhân `user:<id>` của **mọi thành viên còn trong hội thoại trừ người gửi** | sau mỗi `POST /api/conversations/:id/messages` thành công | `{ conversation_id, message_id, sender_id, sender_name, type, preview, is_muted, created_at }`. `preview` = nội dung cắt còn 100 ký tự (+ `…`), rỗng với tin không có chữ; `is_muted` = người nhận đã tắt tiếng hội thoại |
| `conversation_created` | kênh cá nhân của người còn lại | `POST /api/conversations/direct` tạo DM **mới** (mở lại DM đã có thì không phát) | `{ conversation_id, type: "DIRECT", created_by, created_at }` |

Client chưa mở hội thoại dùng hai sự kiện này để cập nhật danh sách hội thoại / số chưa đọc thay vì poll; khi mở hội
thoại vẫn đăng ký `conversation:<id>` để nhận tin đầy đủ. Chưa tạo bản ghi `notifications` cho tin nhắn (CHECK
`notification_type` không có loại tin nhắn).

`DELETE /api/conversations/:id/messages/:messageId/reactions/:emoji`: `:emoji` nay được giải mã phần trăm đúng một lần
(gửi `👍` dạng `%F0%9F%91%8D`). Trước đây không giải mã nên không khớp reaction nào: API trả 200 nhưng reaction vẫn còn.
Chuỗi mã hoá hỏng → 400 `Invalid emoji`.

### 20c. Tệp đính kèm tin nhắn (2026-12-01)

Hai bước: tải tệp lên, rồi gửi tin kèm `upload_id`.

**1. `POST /api/attachments/upload`** (cần đăng nhập, `multipart/form-data`, trường `file`) → **201**
`{ data: { upload_id, file_name, mime_type, file_size, created_at } }`.

- Tối đa **4 MB** (cùng giới hạn body của server). Loại nhận: ảnh `png, jpg/jpeg, gif, webp`, `pdf`, `docx, xlsx, pptx`,
  `zip`, `txt`. Kiểm cả đuôi lẫn nội dung thật (magic bytes): đuôi `.png` mà ruột là HTML vẫn bị từ chối.
- Lỗi: 400 `ATTACHMENT_FILE_REQUIRED` (thiếu `file`), 400 `ATTACHMENT_TYPE_NOT_ALLOWED`, 413 `ATTACHMENT_TOO_LARGE`, 401.
- Tệp vào bucket private; chưa gửi kèm tin nào thì chỉ người tải lên dùng được. Không gửi trong **24 giờ** thì bị job
  nền xoá (mỗi giờ quét một lần).
- **Hạn mức mỗi người** (2026-12-02), cấu hình qua biến môi trường, `<= 0` thì dùng mặc định:

| Hạn mức | Mặc định | Biến | Vượt thì |
|---------|----------|------|----------|
| Số lần tải lên mỗi phút | 20 | `MESSAGE_UPLOAD_PER_MINUTE` | 429 `{ code: "ATTACHMENT_RATE_LIMITED", message, retry_after }` + header `Retry-After` |
| Số tệp đã tải lên mà chưa gửi | 20 | `MESSAGE_UPLOAD_MAX_PENDING` | 429 `{ code: "ATTACHMENT_QUOTA_EXCEEDED", reason: "pending", limit, message }` |
| Tổng byte tải lên trong 24 giờ trượt (tính cả tệp đã gửi) | 200 MB (`209715200`) | `MESSAGE_UPLOAD_DAILY_BYTES` | 429 `{ code: "ATTACHMENT_QUOTA_EXCEEDED", reason: "daily_bytes", limit, message }` |

  Hạn mức tệp chờ/byte được kiểm trước khi đẩy tệp lên kho và chốt lại khi ghi (khoá theo người), nên tải song song
  không lọt quá hạn mức. Gửi tệp kèm tin, hoặc gỡ tệp (bên dưới), thì tệp đó không còn tính là "chưa gửi". Hạn mức byte
  là tổng byte **đã tải lên** trong 24 giờ: gỡ tệp, xoá tin hay xoá nhóm không trả lại byte (tệp vẫn được tính tới khi
  quá 24 giờ kể từ lúc tải). Redis lỗi thì route trả 503 (như mọi route dùng limiter chung).

**`DELETE /api/attachments/:upload_id`** (cần đăng nhập) → **200** `{ message }`. Gỡ một tệp **chưa gửi** của chính
mình (vd người dùng bỏ tệp khỏi ô soạn): trả lại một chỗ trong hạn mức tệp chờ gửi, xoá tệp khỏi kho (cố gắng, lỗi kho
không làm hỏng request). `upload_id` đã gỡ thì không gửi kèm tin được nữa (404 `ATTACHMENT_NOT_FOUND`). 404
`ATTACHMENT_NOT_FOUND` khi id sai định dạng, không tồn tại, của người khác, đã gửi kèm tin, hoặc đã gỡ.

**2. `POST /api/conversations/:id/messages`** nhận thêm `attachments: [upload_id, ...]` (tối đa 10, id trùng được gộp).
`content` có thể bỏ trống khi có tệp. Không gửi `type` thì server tự đặt `IMAGE` (toàn ảnh) hoặc `FILE` (có tệp khác).
Tin và tệp được ghi trong cùng một transaction: lỗi thì không có tin nào được tạo.

| Lỗi | Khi nào |
|-----|---------|
| 404 `ATTACHMENT_NOT_FOUND` | id không tồn tại hoặc **không phải tệp của người gửi** |
| 409 `ATTACHMENT_ALREADY_USED` | tệp đã gửi trong một tin khác (mỗi lần tải lên gửi được một lần) |
| 400 `TOO_MANY_ATTACHMENTS` | hơn 10 tệp |
| 503 `ATTACHMENTS_UNAVAILABLE` | server chưa bật đính kèm |

**Đọc**: mọi đường trả tin (gửi, sửa, danh sách, tìm kiếm, `last_message`, gói WebSocket `conversation_message`) có
`attachments: [{ id, file_name, file_url, url_expires_at, file_size, mime_type }]`. `file_url` là **presigned URL 15
phút**, chỉ cấp cho thành viên hội thoại (người ngoài nhận 404 như trước); hết hạn thì đọc lại tin để lấy link mới.
Gói nhẹ `conversation_new_message` có thêm `attachment_count` (bỏ qua khi 0).

**Xoá** (2026-12-02): xoá tin (`DELETE /api/conversations/:id/messages/:messageId`) hoặc xoá nhóm (hội thoại nhóm bị xoá
mềm) không gọi kho tệp, nên kho chậm/lỗi không làm hỏng thao tác xoá; link đã cấp hết hạn sau tối đa 15 phút và không
được cấp lại. Job nền mỗi giờ (cùng job dọn tệp không gửi) xoá object của tin đã xoá hoặc hội thoại đã xoá; dòng
`message_uploads` được giữ tới khi quá 24 giờ kể từ lúc tải để hạn mức byte vẫn tính. Rời nhóm/hội thoại không xoá gì:
thành viên còn lại vẫn đọc tin và tệp.

### 20d. File PDF chứng chỉ (2026-12-01)

`GET /api/certificates`, `GET /api/certificates/:id` và `POST /api/certificates` nay trả `certificate_url` dùng
được: **presigned URL 15 phút** tới file PDF (A4 ngang: họ tên, tên khoá, ngày cấp theo giờ Việt Nam, mã chứng chỉ;
font có đủ dấu tiếng Việt), kèm `certificate_url_expires_at`. Hết hạn thì gọi lại API để lấy link mới.

- PDF được dựng **lần đầu chứng chỉ được đọc** (kể cả chứng chỉ cấp trước bản này), lưu ở bucket private; cột
  `certificates.certificate_url` giữ object key, không phải URL.
- Cấp lại chứng chỉ sau thu hồi (mua lại và học xong) đổi ngày cấp nên PDF được dựng lại.
- Dựng/ký PDF lỗi thì `certificate_url` vắng mặt (danh sách vẫn trả bình thường); lần đọc sau thử lại.
- `GET /api/certificates/verify/:number` (công khai) không đổi, không có link PDF.

### 20e. Điểm thưởng học tập (2026-12-01)

Trước đây không có gì cộng `user_points.total_points` (chỉ dữ liệu seed). Nay server tự cộng, **mỗi sự kiện một lần
cho mỗi người** (khoá chống trùng trong `point_transactions`, nên học lại, nộp lại, retry hay gọi song song không cộng
thêm):

| Sự kiện | Điểm | `point_transactions.type` |
|---------|------|---------------------------|
| Bài học chuyển hoàn thành lần đầu (xem video đủ ngưỡng, hoặc đạt quiz của bài) | 10 | `lesson_complete` |
| Lần làm **chính thức** đạt đầu tiên của một quiz thuộc khoá đang ghi danh (luyện tập, cuộc thi, quiz tự soạn, quiz ngoài khoá không tính) | 20 | `quiz_pass` |
| Lần đầu một bài tập (lớp/buổi học) được chấm **đạt toàn bộ** (mọi test của máy chấm, hoặc mọi câu trắc nghiệm đúng); một lần cho mỗi bài tập (2026-12-02) | 30 | `assignment_pass` |
| Tiến độ khoá chạm 100% (một lần cho mỗi khoá) | 100 | `course_complete` |

Mỗi lần cộng: `total_points`, `current_points`, `lifetime_points` tăng; dòng `point_transactions` ghi `balance` sau
giao dịch; `leaderboard_entries` tuần và tháng hiện tại tăng `points` (+ `lessons_completed`/`quizzes_completed`), nên
`GET /api/leaderboard` cả ba kỳ phản ánh ngay. API không đổi shape.

Bài tập (`assignment_pass`): cộng ở nền ngay sau khi bài nộp được chấm xong, nên `verdict` của bài nộp vẫn trả như cũ.
Nộp lại, chấm lại hay chấm song song không cộng thêm. Không được điểm: bài chưa đạt hết test/câu, bài tự luận (ghi
`accepted` ngay khi nộp, không ai chấm) hoặc bài chưa chấm được (`pending`), và người quản lý bài tập nộp thử (giảng
viên, chủ khoá, admin, quản trị tổ chức). Điểm đã cộng không bị thu hồi khi sau đó có bài nộp trượt. Web/mobile: chỉ cần
hiển thị được loại giao dịch mới `assignment_pass` nếu có màn lịch sử điểm. Số điểm nằm một chỗ:
`internal/service/point_award_service.go` (`pointAwardRules`).

### 20f. Sửa nhỏ: đánh giá, lưu đáp án quiz, vào lại phòng livestream (2026-12-01)

- `GET /api/courses/:courseId/reviews`: `user_reaction` là reaction của **người xem lấy từ token** (route dùng
  OptionalAuth); query `?user_id=` bị bỏ qua (trước đây ai cũng xem được người khác đã thả reaction gì bằng cách gửi id
  của họ). Khách không có `user_reaction`. Gửi token hỏng/hết hạn: 401 như các route OptionalAuth khác.
- Nháp đáp án quiz (`POST /api/attempts/:attemptId/save-answer`, lưu ở Redis) nay có hạn **24 giờ**, gia hạn
  mỗi lần lưu, và bị xoá khi nộp bài. Trước đây không có hạn và không bao giờ bị xoá. API không đổi.
- `POST /api/livestream/:id/join`: phòng đầy (`409 SESSION_FULL`) nay chỉ chặn người **mới**. Người đang có mặt
  trong phòng (rớt mạng, tải lại trang, đổi thiết bị) và host của buổi vào lại được, nhận token mới. Người đã rời
  phòng (không còn active) tính là người mới. Người bị kick nhận lỗi kick trước khi xét sức chứa.

---

### 20c. Tìm bài học/quiz, đánh giá theo giảng viên, mã lỗi nhóm học (2026-12-01)

Chỉ thêm, không đổi route cũ.

**Tìm bài học và quiz** (công khai, không cần token). Tìm khoá học vẫn là `GET /api/courses?keyword=`; hai route mới dùng
cùng cơ chế (không phân biệt hoa/thường và dấu tiếng Việt, `%`/`_` khớp theo nghĩa đen):

| Method | Path | Tìm trên | Mỗi dòng |
|--------|------|----------|----------|
| GET | `/api/search/lessons?keyword=&page=&page_size=` | tiêu đề, mô tả bài học | `lesson_id, title, snippet?, is_preview, section_id, section_title, course{id, slug, title, thumbnail_url?}` |
| GET | `/api/search/quizzes?keyword=&page=&page_size=` | tiêu đề, mô tả quiz | `quiz_id, title, snippet?, lesson_id?, course{id, slug, title, thumbnail_url?}` |

- Chỉ bài/quiz thuộc khoá **published** chưa xoá. Quiz gắn bài học lấy khoá của bài đó; quiz gắn thẳng khoá dùng `course_id`
  (khi đó không có `lesson_id`); quiz của buổi livestream hoặc không gắn khoá nào không bao giờ xuất hiện.
- `snippet` = tối đa 160 ký tự đầu của mô tả (+ `…`). Không trả nội dung bài, câu hỏi hay đáp án. Mở bài học vẫn theo quyền
  hiện có (ghi danh hoặc `is_preview`).
- `keyword` bắt buộc (sau khi cắt khoảng trắng), tối đa 100 ký tự; sai → `400 { "code": "ERR_VALIDATION" }`.
  `page` mặc định 1, `page_size` mặc định 20 (1..50, lớn hơn 50 kẹp về 50).
- Body: `{ "message", "data": { "data": [...], "total", "page", "page_size" } }`.

**Đánh giá theo giảng viên** `GET /api/teachers/:id/reviews?page=&page_size=` (công khai, token tuỳ chọn). `:id` là user id của giảng viên
(cùng id với `/api/teachers/:id/public-profile`). Gộp đánh giá của mọi khoá **published** chưa xoá mà người đó là giảng viên,
mới nhất trước.

```json
{ "message": "Teacher reviews retrieved successfully",
  "data": { "data": [ { "id": "uuid", "user_id": "uuid", "user_name": "Nguyễn Văn A", "avatar_url": null, "course_id": "uuid",
                        "rating": 5, "comment": "...", "created_at": "...", "updated_at": "...", "helpful_count": 2,
                        "course": { "id": "uuid", "title": "Python cơ bản", "slug": "python-co-ban" } } ],
            "total": 37, "page": 1, "page_size": 10, "average_rating": 4.62 } }
```

- Mỗi dòng có đúng các trường của `GET /api/courses/:courseId/reviews` cộng `course`. Không có `user_reaction`.
- Tác giả hiện theo cùng luật với đánh giá theo khoá (cài đặt "Hiển thị trên bảng xếp hạng"): `username` chỉ hiện tên đăng
  nhập, `anonymous` hiện "Học viên ẩn danh" với `user_id` = UUID rỗng và không có avatar. Gửi token (tuỳ chọn) thì chính
  tác giả và admin hệ thống thấy tên thật.
- `total` = tổng số đánh giá; `average_rating` = trung bình trên mọi đánh giá đó, 2 chữ số thập phân, 0 khi chưa có.
- `page_size` mặc định 10 (1..50). Không phải giảng viên đang hoạt động / không tồn tại → `404 ERR_NOT_FOUND`; id sai dạng → `400`.

**Nhóm học: mã lỗi ổn định.** Status và `message` (câu tiếng Anh cũ) giữ nguyên, nay luôn có `code`:

| Tình huống | Status | `code` |
|------------|--------|--------|
| Nhóm không tồn tại (sửa/xoá/mời…) | 400 (join, members: 404) | `GROUP_NOT_FOUND` |
| Không phải thành viên đang hoạt động (rời nhóm, thao tác cần vai) | 400 | `GROUP_NOT_MEMBER` |
| Thành viên nhưng thiếu vai (sửa/xoá nhóm, mời, đổi vai, gỡ, cấm, xem/duyệt yêu cầu) | 400 (members: 403) | `ERR_FORBIDDEN` |
| Chủ nhóm rời nhóm | 400 | `GROUP_OWNER_CANNOT_LEAVE` |
| Người bị thao tác không có trong nhóm | 400 | `GROUP_MEMBER_NOT_FOUND` |
| Đổi vai / gỡ / cấm chủ nhóm | 400 | `GROUP_OWNER_ROLE_LOCKED` / `GROUP_CANNOT_REMOVE_OWNER` / `GROUP_CANNOT_BAN_OWNER` |
| Bỏ cấm người không bị cấm | 400 | `GROUP_MEMBER_NOT_BANNED` |
| Yêu cầu xin vào không tồn tại hoặc thuộc nhóm khác | 400 | `GROUP_JOIN_REQUEST_NOT_FOUND` |
| Duyệt/từ chối yêu cầu đã xử lý | 400 | `GROUP_JOIN_REQUEST_NOT_PENDING` |
| `PUT /api/groups/:id` sai dữ liệu (cùng luật với tạo nhóm) | 400 | `ERR_VALIDATION` (+ `errors[]`) |

Các mã cũ (`GROUP_ALREADY_MEMBER`, `GROUP_BANNED`, `GROUP_FULL`, `GROUP_JOIN_REQUEST_EXISTS`, `GROUP_INVITE_NOT_ALLOWED`) không
đổi. Lỗi không xác định (DB…) của các route ghi nay là `500 ERR_INTERNAL` với câu chung, không còn trả câu lỗi nội bộ.

**Huỷ yêu cầu xin vào** `DELETE /api/groups/:id/join-request` (Bearer): người xin tự huỷ yêu cầu đang chờ của mình ở nhóm
PRIVATE/SECRET. `200 { "message": "Join request cancelled" }`; yêu cầu biến khỏi danh sách chờ duyệt và khỏi
`my_join_request`, sau đó xin lại được. Không có yêu cầu đang chờ (chưa xin, đã được duyệt/từ chối, nhóm không tồn tại)
→ `404 GROUP_JOIN_REQUEST_NOT_FOUND`; id sai dạng → `400 ERR_INVALID_REQUEST`.

---

### 21. User Preferences

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/preferences/privacy` | GetPrivacySettings | Lấy cài đặt privacy |
| PUT | `/api/preferences/privacy` | UpdatePrivacySettings | Cập nhật privacy |

---

### 22. Health Check

| Method | Path | Handler | Mô tả |
|--------|------|---------|-------|
| GET | `/api/health` | Health | Server health |

---

### 23. Trợ lý AI (lane BE-AI, contract C2 — 2026-11-29)

Backend gọi service AI (repo `40-Study/AI`, `proto/ai_service.proto`, gRPC `ai.AIService`) qua `AI_SERVICE_ADDR`
(mặc định `localhost:50052`; rỗng = tắt AI). Code sinh ở `internal/grpc/ai` (cách sinh lại: README trong thư mục đó).
Mọi route cần đăng nhập. AI chưa cấu hình / không kết nối được / quá giờ / tự báo lỗi → **503**
`{ "message", "code": "ai_unavailable", "error": "ai_unavailable" }` (gửi cả `code` lẫn `error`, cùng giá trị).

| Method | Path | Quyền / hạn mức | Mô tả |
|--------|------|-----------------|-------|
| GET | `/api/ai/health` | đăng nhập | `{ data: { healthy, models_status: {tên: trạng thái} } }`. AI tắt → **200** `healthy:false`, `models_status:{}` |
| POST | `/api/ai/chat` | 20 lượt/phút/user (chung với stream) | Body `{ session_id?, message (1..4000 ký tự), context? (≤8000) }` → `{ data: { session_id, response, tokens_used } }`. Không gửi `session_id` thì backend cấp mới. `session_id` được phạm vi theo user: backend gửi sang AI `"<user_id>:<session_id>"` nên hai tài khoản trùng `session_id` không dùng chung lịch sử; client luôn nhận lại id gốc |
| POST | `/api/ai/chat/stream` | như chat | Cùng body. `text/event-stream`, mỗi event `data: {"chunk": string, "is_final": bool}`, event cuối (`is_final: true`) có thêm `session_id` (id gốc); header `X-AI-Session-Id` mang cùng id ngay từ đầu luồng; lỗi giữa chừng `data: {"error":"ai_unavailable"}`. AI không kết nối được ngay từ đầu → 503 JSON (không mở SSE) |
| POST | `/api/ai/code-hint` | 10 lượt/phút/user | Xem dưới |
| POST | `/api/ai/quiz/generate` | `COURSES_CREATE` (giảng viên; admin qua `*`), 5 lượt/phút/user | Body `{ content (1..20000), num_questions (1..20), difficulty: easy\|medium\|hard, language: vi\|en }` → `{ data: { questions: [ { type, question, choices: [], correct_answer, explanation } ] } }`. Chỉ trả câu hỏi nháp, không lưu |

**Chat qua AI harness: ngữ cảnh trang, đính kèm, thẻ hành động (tương thích ngược)** — khi cờ harness `chat` bật
(`AI_HARNESS_ENABLED`, `AI_HARNESS_FLOWS`), body của `/api/ai/chat` và `/api/ai/chat/stream` nhận thêm hai trường tuỳ chọn:

- `page?: { kind, id?, path }` — màn hình đang mở; `kind` ∈ `home|course|learn|lesson|video|live_session|schedule|parent|parent_child|teacher|teacher_class|studio|other`
  (giá trị lạ thành `other`). Chỉ là bối cảnh cho AI, không cấp quyền gì. `id` là đối tượng của trang: `course`/`learn` nhận slug hoặc
  uuid của khoá; `lesson` uuid bài học; `video` uuid nội dung video hoặc bài học; `live_session` tên phòng (`room_name`);
  `parent_child` uuid của con; `teacher_class` uuid lớp. Backend kiểm quyền như với đính kèm cùng loại (khoá chưa công khai chỉ chủ
  khoá/admin, bài phải mở học được, buổi trực tuyến phải là thành viên, con phải đang liên kết, lớp phải được phân công); hợp lệ
  thì AI nhận tiêu đề và id của đối tượng, không hợp lệ thì `id` bị bỏ lặng lẽ (AI chỉ biết loại trang).
- `attachments?: [{ kind, id }]`, tối đa 5 (nhiều hơn → 400 `ERR_VALIDATION`); `kind` ∈ `course|lesson|video|session|child|class`.
  Backend kiểm quyền từng đính kèm theo người đang đăng nhập (bài học phải mở học được, `child` phải là con đang liên kết,
  `class`/`session` phải là lớp mình thuộc về...). Cái không hợp lệ bị bỏ, AI chỉ nhận tiêu đề và id của cái hợp lệ.

Lịch sử chat do server giữ: sau mỗi lượt có câu trả lời cuối (chat thường, stream, cả khi đường dự phòng trả lời), backend ghi câu hỏi
và câu trả lời (chỉ chữ) vào bảng `ai_chat_turns` theo `(user_id, session_id)`, giữ tối đa 40 lượt mỗi phiên và 50 phiên mỗi user (phiên cũ nhất bị xoá khi mở phiên mới); xoá tài khoản xoá luôn lịch sử chat này. Lượt sau của cùng phiên,
backend đọc ≤ 20 lượt gần nhất của chính người dùng đó và gửi sang harness (`history` trong `/v1/runs`); harness chỉ nạp khi
checkpoint của thread trống (khởi động lại, đường dự phòng), còn lại bỏ qua. Client không gửi được lịch sử (body không có trường
này), nên không giả được lượt `assistant`.
Hỏi đáp trong phòng live (`POST /api/study-assist/ask/stream`, theo `chat_session_id`) dùng cùng bảng với khoá `liveqa:<băm của buổi/bài + chat_session_id>`, cũng chỉ đọc lại đúng user đó.
- Phản hồi có thêm `actions?: [{ kind, target_id, label, href?, text?, recipient_user_id?, payload? }]` (JSON `/ai/chat`, và event cuối
  `is_final: true` của SSE). `kind` ∈ `open_course|open_lesson|message_child|message_teacher` cho mọi vai, cộng các kind của giảng viên/phụ huynh ở mục công cụ bên dưới (`payload` là dữ liệu đã chuẩn hoá để gửi vào API sẵn có). Backend đã kiểm đích hợp lệ với
  người đang chat nhưng **không thực hiện gì**: `open_*` chỉ điều hướng tới `href`; `message_*` chỉ gửi `text` tới
  `recipient_user_id` qua `POST /api/conversations/direct` rồi `POST /api/conversations/:id/messages` sau khi người dùng xác nhận.
- Vai trò gửi sang AI là danh sách đóng lấy từ `active_role` của JWT: đúng `STUDENT|TEACHER|PARENT` thì giữ nguyên; `SYSTEM_ADMIN`
  còn quyền quản trị → `ADMIN`; mọi tên vai khác (kể cả vai do tổ chức tự đặt tên `ADMIN`, `ORG_OWNER`) → `STUDENT`.

**POST `/api/internal/ai-tools/:tool`** — cổng nội bộ để AI harness lấy dữ liệu thật; **không dùng JWT người dùng**. Bắt buộc
header `X-Harness-Timestamp` + `X-Harness-Signature` (HMAC-SHA256 của `"<unix_ts>.<sha256_hex(body)>"` bằng
`AI_HARNESS_SHARED_SECRET`, lệch tối đa 300 s) và body `{ "tool": "<tên tool>", "actor": "<actor token>", "args": {...} }`.
`tool` trong body là bắt buộc và phải trùng `:tool` trên đường dẫn (chữ ký chỉ phủ body, nên request ký cho tool này không phát
lại được sang tool khác). Actor token do backend cấp
vào `bundle.platform_actor` khi mở run chat (`v1.<b64url(json{uid,role,exp,rid})>.<hmac>`, hết hạn sau timeout của run + 60 s).
Danh tính và vai trò chỉ lấy từ token; `args` (child_id, lesson_id...) chỉ là đầu vào và luôn được service kiểm lại.

- **401** chữ ký hoặc token sai/hết hạn, hoặc `body.tool` thiếu/khác đường dẫn; **404** tool không tồn tại; còn lại **200** `{ "ok": true, "data": {...} }` hoặc
  `{ "ok": false, "error": { "code", "message" } }` với `code` ∈ `permission_denied|not_linked|not_enrolled|not_found|invalid_args|unavailable`.
- Tool: `get_my_schedule`, `get_my_recent_learning`, `get_my_assignments`, `get_my_grades` (học viên; lịch cả giảng viên);
  `list_my_children`, `get_child_overview|schedule|recent_learning|grades|attendance|assignments` (phụ huynh, theo liên kết active và
  `can_view_*`); `search_courses`, `get_course_overview`, `get_teacher_profile` (mọi vai, chỉ dữ liệu công khai);
  `get_lesson_content` (đã ghi danh, bài học thử, chủ khoá, admin, và giảng viên được phân công một lớp đang hoạt động gắn với
  khoá đó; còn lại `not_enrolled`. Khoá chưa xuất bản hay khoá của đối tác đang bị khoá vẫn đóng với giảng viên của lớp);
  `get_my_classes`, `get_class_insights` (giảng viên được phân công lớp; lớp chỉ dạy thay không tính);
  `get_my_course_stats` (giảng viên/admin, `course?`, `period=30d|90d|all`; ghi danh, ghi danh mới, tỉ lệ hoàn thành và doanh thu theo
  khoá giảng viên sở hữu hoặc được phân công dạy; doanh thu chỉ ở khoá SỞ HỮU, là phần giảng viên sau phí nền tảng như trang Ví,
  bỏ đơn hoàn tiền; khoá không thuộc phạm vi trả `not_found`; admin bắt buộc chỉ rõ khoá; chỉ số tổng hợp, không tên hay thanh toán
  của từng học viên); `get_child_tuition` (phụ huynh, `child_id`: cần liên kết active và `can_make_payments`, đúng quyền của tab Học
  phí; trả đơn chưa thanh toán + đơn đã thanh toán gần đây của con) và `get_my_tuition` (học viên, đơn của chính mình) với tên
  khoá/lớp, số tiền, hạn thanh toán và chỗ thanh toán, không mã chuyển khoản, mã giao dịch hay phương thức thanh toán. `unpaid_total`/`unpaid_count` cộng trên mọi đơn chưa đóng; danh sách cắt ở 20 đơn mỗi trạng thái và có `truncated: true` khi bị cắt. Cùng số liệu
  khoá nằm ở `course_stats` của payload workspace Studio.
- Công cụ quản lý của giảng viên (chỉ vai `TEACHER`, đọc qua đúng service của web, mã lớp/bài tập/buổi phải thuộc giảng viên, sai là `permission_denied`):
  `get_class_students` (`class_id`; học sinh kèm điểm trung bình, chuyên cần; có tên, không email/SĐT), `get_teacher_assignments`
  (`class_id?`, `only_needs_grading?`; hạn nộp, đã nộp, cần chấm), `get_class_sessions` (`class_id`; buổi đã dạy gần nhất + sắp tới),
  `get_absence_requests` (`class_id?`, `status=pending|approved|rejected|all`), `get_my_wallet` (ví + phí sàn của chính giảng viên, không có
  thông tin ngân hàng hay mã thanh toán), `get_my_contests` (cuộc thi do chính giảng viên tạo), `get_teacher_analytics` (đúng một trong
  `session_id` livestream hoặc `assignment_id`), `get_livestream_chat` (`session_id`, `since?`, `limit?` 1-300, mặc định 100; tin nhắn chat buổi live cũ đến mới, có tên hiển thị,
  không email/SĐT/id người dùng; mỗi tin cắt 500 ký tự), `get_my_livestream_sessions` (`days_back?` 1-30, `status?`; các buổi live giảng viên quản trị, kể cả giáo viên dạy thay khi cửa sổ truy cập đang mở, kèm `session_id`),
  `get_livestream_room_overview` (`session_id`; người trong phòng, câu hỏi nhanh kèm ai chọn gì, mức tập trung từng học viên; tối đa 200 người, số theo trạng thái tính trên cả phòng). Chat, tên buổi, tên lớp, tên hiển thị và nội dung câu hỏi là dữ liệu không tin cậy;
  máy chủ không tóm tắt, AI của giảng viên tự tóm tắt từ dữ liệu này.
  AI Studio nhận `platform_actor` trong payload flow `studio` (token TEACHER, sống `240 s + 60 s`).
- Thẻ hành động của giảng viên (`outputs.actions`, backend chỉ kiểm đích thuộc giảng viên rồi gắn nhãn/đường dẫn): `message_student` (học sinh đang
  học lớp mình phụ trách, bắt buộc `text`), `approve_absence_request` / `reject_absence_request` (đơn còn `pending`, `text` là ghi chú tuỳ chọn),
  `open_class`, `open_grading` (bài tập mình quản lý), `open_absence_requests`. Ghi dữ liệu chỉ xảy ra trên web sau khi giảng viên bấm xác nhận.
- `get_my_contacts` (giảng viên; `class_id?`, `query?`, `kind=parent|student|all`): học sinh và phụ huynh nhắn được (cùng nguồn `GET /teachers/me/contacts`),
  mỗi người có `user_id`, `kind`, `name`, `classes`, `children` (phụ huynh), `can_message`; không email, SĐT hay tên đăng nhập; tối đa 30 dòng. `user_id` là mã đưa vào
  `target_id` của thẻ `message_student` / `message_parent`.
- Thẻ có `payload` đã chuẩn hoá (backend dựng lại sau khi kiểm quyền bằng đúng service của API ghi; web gửi nguyên payload vào API sẵn có sau khi xác nhận). Giờ đề xuất là
  ISO-8601 (thiếu múi giờ = giờ Việt Nam); thẻ tạo/dời lịch từ chối giờ quá khứ, `end <= start`, khác ngày hoặc dài quá 12 giờ. Tối đa 10 thẻ mỗi câu trả lời.
  - `message_parent` (giảng viên; `target_id` = user_id phụ huynh có liên kết active, cho phép liên hệ giảng viên, với học sinh mình dạy; `text` bắt buộc): `POST /api/conversations/direct {user_id}` rồi `POST /api/conversations/:id/messages {content}`.
  - `create_class_session` (`target_id` = class_id; đề xuất `start_at`, `end_at`, `title?`): payload `{class_id, date, start_time, end_time, topic?}` -> `POST /api/classes/:classId/sessions` với `{date, start_time, end_time, topic?}`.
  - `reschedule_class_session` (`target_id` = session_id, buổi `scheduled` chưa bắt đầu; `start_at`, `end_at`): payload `{class_id, session_id, date, start_time, end_time}` -> `PUT /api/classes/:classId/sessions/:id` với `{date, start_time, end_time}`.
  - `cancel_class_session` (`target_id` = session_id, buổi chưa bắt đầu; `reason?`): payload `{class_id, session_id, session_date, start_time, end_time, cancel_reason?}` -> `DELETE /api/classes/:classId/sessions/:id` (body tuỳ chọn `{cancel_reason}`).
  - `extend_assignment_deadline` (`target_id` = assignment_id mình quản lý, đã có hạn; `due_at` sau hạn hiện tại): payload `{assignment_id, end_time, previous_end_time}` -> `PUT /api/assignments/:id {end_time}` (dời hạn cả bài; chưa có dời hạn riêng từng học sinh).
  - `start_class_now` ("Dạy ngay"; `target_id` = class_id mình quản lý, lớp `active`; `duration_minutes?` 30..240 mặc định 60, `topic?`): payload `{class_id, duration_minutes, topic?}` -> `POST /api/classes/:classId/sessions/start-now {duration_minutes, topic?}` rồi chuyển tới `join_url` của phản hồi.
  - `create_leave_request` (`target_id` = session_id mình dạy, chưa kết thúc; `reason` bắt buộc): payload `{session_id, class_id, reason}` -> `POST /api/me/leave-requests {session_id, reason}`. Bản xem trước (`label`) nói rõ hệ quả: lớp tổ chức đơn chờ tổ chức duyệt; lớp cá nhân đơn được duyệt ngay và buổi có thể bị huỷ ngay. Kết quả MCP `confirm_action` có `status` và `session_outcome` của đơn.
  - `create_personal_event` (TEACHER, PARENT, STUDENT; không `target_id`; `title`, `start_at`, `end_at?` mặc định +1 giờ, `note?`): payload `{title, start_time, end_time, description?, is_all_day:false}` -> `POST /api/me/events`.
  - `add_evaluation_note` (PARENT; `target_id` = id phiếu đánh giá, `child_id`, `text`/`note` tối đa 500 ký tự; cần liên kết active và `can_view_progress`): payload `{child_id, evaluation_id, note}` -> `POST /api/parent/children/:childId/session-evaluations/:evalId/note {note}`.
  - `open_tuition` (PARENT; `target_id` = child_id đã liên kết): chỉ điều hướng tới `/parent/children/:id?tab=tuition`.
- `get_child_recent_learning`: thiếu `can_view_grades` thì không có điểm, xếp loại hay mức rủi ro nào (`scores_hidden: true`); thiếu
  `can_view_attendance` thì không có buổi học trực tuyến (`live_sessions_hidden: true`). `search_courses` với `for_child_id` chỉ
  đánh dấu `already_enrolled` khi liên kết có `can_view_progress`.
- Lịch và tổng quan của con (`get_child_overview.classes`, `get_child_schedule`) kèm khoá (`course_id`, `course_title`) và giảng viên
  chính (`teacher_id`, `teacher_name`) của từng lớp. `get_child_recent_learning.class_sessions` là các buổi lớp đã diễn ra; trạng thái
  có mặt/vắng (`attendance`) chỉ kèm khi có `can_view_attendance`. `get_my_schedule.live_sessions` là buổi học trực tuyến của các lớp
  người gọi thuộc về (chưa gắn với buổi lớp nào trong `sessions`).
- Buổi lớp trong `class_sessions` (của học viên và của con) ghi rõ `session_status` + `session_status_label` và `attended`
  (`yes|no|unknown`) + `attendance_label` theo điểm danh thật; chưa điểm danh hoặc không được xem chuyên cần là `unknown`.
  `get_my_assignments` / `get_child_assignments` đặt bài đúng trạng thái đang lọc ở `assignments`, bài ở trạng thái khác ở
  `other_assignments` (rút gọn). Khi dữ liệu bị ẩn vì thiếu quyền, kết quả có `ghi_chu` (câu tiếng Việt để AI dùng), nói rõ quyền do
  chính học sinh bật cho phụ huynh ở Cài đặt › Gia đình; lỗi `permission_denied` của tool phụ huynh cũng kèm câu đó. Thiếu quyền xem
  điểm thì bài đã nộp mang nhãn "điểm đang được ẩn", không phải "chưa có điểm".
- Mọi dòng có ngày trong các tool lịch/buổi học kèm `weekday` tiếng Việt tính sẵn ("Thứ Hai" ... "Chủ nhật"); buổi có người dạy
  thay kèm `substitute_teacher_name`.
- `error.message` là câu tiếng Việt cố định theo mã lỗi; lời của lỗi nội bộ không được chuyển sang AI.
- Kết quả đã rút gọn: không email, số điện thoại, ngân hàng, địa chỉ, URL tệp, test ẩn hay đáp án. Lời thoại video chỉ đọc từ
  tệp phụ đề `.vtt` trong bucket video (`MINIO_BUCKET_NAME`).
- `search_courses` xếp hạng ngữ nghĩa qua harness `POST /v1/embed` khi có; harness không có route embedding thì dùng khớp từ khoá không dấu.

**POST `/api/ai/code-hint`** — body `{ assignment_id? | lesson_content_id? (đúng MỘT trong hai), language, source_code (1..20000), last_submission_id?, hint_level: 1|2|3 }`
→ `{ data: { hint, error_category, hint_level } }`.

- Quyền: `assignment_id` dùng luật xem/nộp bài của assignment (`AssignmentService.CanView`); `lesson_content_id` phải là nội dung
  `exercise` trong bài người gọi xem được (khoá bài → 403 `LESSON_LOCKED`; không thấy → 404 `ERR_NOT_FOUND`).
  `last_submission_id` phải là bài nộp CỦA người gọi cho đúng bài tập, không thì 404. Body sai → 400 `ERR_VALIDATION`.
- `error_category` (rule-based, không cần AI) lấy từ bài nộp đã chấm gần nhất (hoặc `last_submission_id`): compilation_error → `syntax`,
  runtime_error → `runtime`, memory_limit(_exceeded) → `mle`, time_limit(_exceeded) → `tle`, wrong_answer → `wrong_answer`;
  chưa nộp / accepted / đang chấm → `null`.
- AI tắt → 503 như trên, body có thêm `error_category` và `hint_level`.
- Prompt: system prompt tiếng Việt cấm đưa lời giải hoàn chỉnh; mức 1 = một hướng tư duy, 2 = chỉ chỗ sai, 3 = giả mã từng bước.
  Chỉ gửi đề, tối đa 3 test CÔNG KHAI, kết quả chấm và code hiện tại; **không bao giờ gửi test ẩn**. Không trừ xu.

### Quản lý bài tập của giảng viên (2026-12-04)

Trang "Việc cần làm", danh sách bài có lọc, chi tiết bài (Tổng quan · Bài nộp · Chưa nộp · Gia hạn · Cài đặt) và badge menu.
Code: `internal/service/assignment_manage_*.go`, `grade_assignment_finalize.go`, `submission_window_rejudge.go`,
`internal/repository/assignment_manage_repository.go`, router `assignment_manage_router.go`. Mọi route cần đăng nhập
(`AuthMiddleware`); thành công trả `{ "data": ... }`; lỗi `{ code, message, ...fields }`.

**Định nghĩa chung**

- Học viên của bài = học viên ĐANG học lớp của bài (`student_classes` active). Người đã rời lớp không được tính, không được nhắc,
  không được chốt điểm.
- Chỉ bài nộp **MỚI NHẤT** của mỗi học viên được tính (thống kê, chờ chốt, chốt điểm, chấm lại).
- "Chờ chốt" = bài nộp mới nhất đã chấm tự động (code đã có verdict khác `pending`/`system_error`, hoặc trắc nghiệm) mà học
  viên chưa có điểm đã chốt của bài (`grades.is_final=true`, `grades.assignment_id` = bài) trong sổ điểm lớp.
- "Cần chấm tay" = bài nộp mới nhất ngôn ngữ không chấm tự động (tự luận `text`, ngôn ngữ ngoài máy chấm) chưa có điểm đã chốt.
- "Kẹt" = bài code `pending` quá 15 phút; "lỗi chấm" = verdict `system_error`.
- `status` của bài: `draft` (chưa công bố), `scheduled` (đã công bố, `start_time` ở tương lai), `closed` (đóng sớm,
  `closed_at` ≤ bây giờ), `past_due` (`end_time` + `grace_period_minutes` đã qua; mặc định ân hạn 15 phút), `open`.
- `kind`: `code` | `multiple_choice` (ngôn ngữ `json`) | `essay` (`text`).
- Quyền:
  - **Ghi** (nhắc nộp, gia hạn, đóng/mở, nhân bản, chấm lại, duyệt/từ chối gia hạn, chốt điểm, cho 0 điểm; và cả nhóm sửa bài
    `PUT`/`DELETE /api/assignments/:id`, công bố/huỷ công bố, thêm/import/sửa/xoá test case — xem mục 14.1) = chủ phiên live /
    giảng viên khoá / giảng viên được gán lớp (`AssignmentService.CanManage`), admin (SYSTEM_SETTINGS_MANAGE), hoặc người có
    `ORG_ASSIGNMENTS_MANAGE` ở tổ chức của lớp (GD0 B0b; `ORG_OWNER` có mọi quyền tổ chức nên vẫn sửa mọi thứ trong tổ chức).
  - **Đọc** (thống kê, danh sách học viên, lịch sử nhắc, danh sách gia hạn) = như ghi, hoặc người có `ORG_CLASSES_VIEW` /
    `ORG_CLASSES_MANAGE` / `ORG_ASSIGNMENTS_MANAGE` ở tổ chức của lớp.
  - Không có quyền mà xem được bài (vd học viên) → 403 `ERR_FORBIDDEN`; không xem được → 404 `ERR_NOT_FOUND` (không lộ bài lớp
    khác). Chốt điểm / cho 0 điểm còn qua sổ điểm lớp (quyền chấm lớp: nhánh tổ chức nhận `ORG_CLASSES_MANAGE` hoặc
    `ORG_ASSIGNMENTS_MANAGE`, nên `can_write: true` luôn chốt được; lớp chưa lưu trữ, lớp chưa chốt tổng kết).
  - **Phí sàn** (quyết định 04/12, mục 2.2b): quyền GHI đến từ vai tổ chức theo cùng luật `classAccessAsAdmin`: kiểm quyền trước
    (404/403 như trên), rồi lớp của đối tác đang hết hạn phí sàn → 403 `PLATFORM_FEE_EXPIRED`. Quyền ĐỌC đến từ vai tổ chức
    (thống kê, danh sách học viên của bài, gia hạn chờ duyệt, ...) vẫn hoạt động trên lớp khoá (chỉ đọc). Giảng viên quản lý
    bài trực tiếp (`CanManage`) và admin không đi nhánh này (vai `TEACHER` hết hạn đã bị middleware `PlatformFeeLock` chặn).
- Thời gian RFC3339, trả về UTC.

**Lỗi chung của nhóm**: 400 `ERR_VALIDATION` (body sai, kèm `errors`), 400 `ERR_INVALID_REQUEST` (JSON hỏng), 400 `ERR_INVALID_ID`,
400 `ERR_INVALID_TIME`, 400 `ERR_INVALID_FILTER` (kèm `value`), 401 `ERR_UNAUTHORIZED`, 403 `ERR_FORBIDDEN`, 404 `ERR_NOT_FOUND`,
409 `CLASS_ARCHIVED` (lớp đã lưu trữ), 409 `ASSIGNMENT_NO_CLASS` (bài không gắn lớp), 409 `ASSIGNMENT_NOT_PUBLISHED`,
409 `GRADES_FINALIZED` (lớp đã chốt điểm tổng kết), 403 `PLATFORM_FEE_EXPIRED` (quyền qua vai tổ chức, đối tác hết hạn phí sàn).

#### Việc cần làm + badge

**GET `/api/teacher/assignments/todo?class_id=&limit=&scope=`** — mặc định (`scope` rỗng hoặc `me`): bài người gọi quản lý (lớp
chưa lưu trữ). `limit` = số mục tối đa mỗi nhóm (mặc định 20, tối đa 100); `count` của mỗi nhóm là tổng thật. Chỉ quét bài có hạn
trong 30 ngày gần nhất, chưa có hạn, chưa công bố, hoặc còn bài nộp chưa chốt điểm / gia hạn chờ duyệt.

`scope=org` (tuỳ chọn): mọi bài của lớp thuộc **tổ chức đang chọn** trong token (`active_org_id`). Server kiểm lại trong DB rằng
người gọi có `ORG_CLASSES_VIEW` / `ORG_CLASSES_MANAGE` / `ORG_ASSIGNMENTS_MANAGE` qua org role của tổ chức đó (GD0 B0b; trước: chỉ
chủ `ORG_OWNER`); không có tổ chức đang chọn / không có quyền → 403 `ERR_FORBIDDEN` (không tin claim vai, không đọc tổ chức từ
query); tổ chức đang hết hạn phí sàn: vẫn liệt kê (chỉ đọc, quyết định 04/12) nhưng quyền ghi theo tổ chức tắt (`can_write` chỉ
còn đúng với bài người gọi tự quản lý; ghi qua vai tổ chức → 403 `PLATFORM_FEE_EXPIRED`). Ở scope=org: `badge_count = 0`, tổng việc nằm ở
`org_badge_count` — **không cộng vào badge cá nhân**. `scope` khác `me`/`org` → 400 `ERR_INVALID_FILTER`.

```json
{ "data": {
  "generated_at": "...", "scope": "me", "badge_count": 4, "org_badge_count": null,
  "pending_extensions":    { "count": 1, "items": [ { "request_id", "assignment_id", "assignment_title", "class_id", "class_name",
                              "student_id", "student_name", "reason", "requested_days", "requested_until", "created_at" } ] },
  "awaiting_finalization": { "count": 1, "items": [TeacherAssignmentItem] },
  "overdue_missing":       { "count": 1, "items": [TeacherAssignmentItem] },
  "due_soon":              { "count": 1, "items": [TeacherAssignmentItem] },
  "stuck_submissions":     { "count": 1, "items": [TeacherAssignmentItem] },
  "unpublished":           { "count": 1, "items": [TeacherAssignmentItem] } } }
```

- `awaiting_finalization`: bài có `awaiting_finalization_count` + `needs_manual_grading_count` > 0.
- `overdue_missing`: đã hết nhận bài trong 14 ngày gần nhất — `end_time` + ân hạn đã qua, HOẶC đóng sớm — và
  `unresolved_missing_count` > 0 (chưa nộp, chưa có điểm của bài — vd chưa "cho 0 điểm" — và không có gia hạn riêng mà
  `approved_until` + ân hạn còn ở tương lai).
- `due_soon`: đang mở, hạn trong 48 giờ tới (kèm `submitted_count`/`student_count`).
- `stuck_submissions`: `stuck_pending_count` + `judge_error_count` > 0.
- `unpublished`: `draft` hoặc `scheduled`.
- **`badge_count` = gia hạn chờ duyệt + số bài chờ chốt + số bài quá hạn còn người chưa nộp + số bài có bài nộp kẹt/lỗi chấm**
  (KHÔNG tính sắp hạn, nháp — quyết định PO 04/12).

**GET `/api/teacher/assignments/todo/count?scope=`** — chỉ các con số cho badge:
`{ data: { scope, badge_count, org_badge_count?, pending_extensions, awaiting_finalization, overdue_missing, stuck_submissions, due_soon,
unpublished } }`. Kết quả được cache trong Redis 30 giây theo (người gọi, scope, tổ chức); không chủ động xoá cache khi dữ liệu đổi,
nên badge có thể trễ tối đa 30 giây. Cùng luật `scope` như trên.

#### Danh sách bài có lọc

**GET `/api/teacher/assignments`** — query: `scope` (`me` mặc định | `org`, như trên), `class_id`,
`status` (csv: `draft,scheduled,open,past_due,closed,awaiting_finalization`; nhiều giá trị là phép **HỢP** — bài khớp bất kỳ trạng
thái nào; `awaiting_finalization` = còn học viên chờ chốt hoặc cần chấm tay),
`type` (csv: `live_coding,homework,project`), `kind` (csv: `code,multiple_choice,essay`), `due_from`, `due_to` (RFC3339, lọc `end_time`),
`q` (tìm theo tên), `sort` (`due_asc` mặc định, `due_desc`, `created_desc`, `created_asc`, `title_asc`, `awaiting_desc`),
`page` (≥1), `page_size` (mặc định 20, tối đa 100). Một câu SQL tổng hợp (CTE + `count(*) OVER()`), không N+1. Sĩ số và số liệu
không tính học viên đã rời lớp hay tài khoản đã xoá mềm.

`{ data: { items: [TeacherAssignmentItem], total, page, page_size } }` với

`TeacherAssignmentItem` = `{ id, title, type, kind, status, class_id, class_name, session_id, start_time, end_time, closed_at,
is_published, created_at, allow_late_submission, max_late_days, grace_period_minutes, zero_grade_allowed, can_write, student_count,
submitted_count, not_submitted_count, unresolved_missing_count, awaiting_finalization_count, needs_manual_grading_count,
finalized_count, stuck_pending_count, judge_error_count, pending_extension_count }`.

Luật hạn nộp trên mỗi `TeacherAssignmentItem` (cả danh sách và mọi nhóm của "Việc cần làm"; lấy từ cột `assignments` trong cùng câu
SQL tổng hợp, không truy vấn thêm) — để web quyết định nút "Cho 0 điểm" không cần gọi thêm:

- `allow_late_submission` (bool), `max_late_days` (số ngày nộp muộn tối đa; **`null` = không giới hạn ngày** — cột lưu 0; chỉ có
  nghĩa khi `allow_late_submission=true`), `grace_period_minutes` (ân hạn, phút), `closed_at` (đóng sớm; vắng nếu không đặt).
- `zero_grade_allowed` (bool, tính lúc trả lời): `POST /api/assignments/:id/zero-grades` sẽ KHÔNG bị chặn bởi luật thời gian — dùng
  đúng hàm của endpoint đó: bài đã công bố VÀ đã hết cửa sổ nộp bài chung (đóng sớm; hoặc qua `end_time` + ân hạn khi không cho nộp
  muộn; hoặc qua `end_time` + `max_late_days` ngày khi cho nộp muộn có giới hạn; cho nộp muộn không giới hạn → chỉ khi đã đóng sớm;
  không có `end_time` → chỉ khi đã đóng sớm). `false` ↔ endpoint trả 409 `ASSIGNMENT_NOT_PUBLISHED` / `ASSIGNMENT_NOT_OVERDUE`. Cờ
  KHÔNG xét quyền (xem `can_write`), quyền chấm sổ điểm, lớp đã chốt tổng kết, hay hạn riêng từng học viên (học viên còn hạn riêng
  vẫn bị bỏ qua với `extension_active`). **Web hiện nút "Cho 0 điểm" khi `zero_grade_allowed && can_write`.**
- `can_write` (bool): người gọi qua được luật **ghi** (`authorizeWrite`) trên bài. Tính trong cùng câu SQL: phạm vi cá nhân chỉ gồm
  bài người gọi quản lý nên luôn `true`; `scope=org`: người gọi có `ORG_ASSIGNMENTS_MANAGE` ở tổ chức đó, hoặc tự quản lý bài
  (host phiên, giảng viên lớp, giảng viên chủ khoá) (tổ chức đang hết hạn phí sàn thì cả `scope=org` đã trả 403 trước).

Giá trị lọc lạ → 400 `ERR_INVALID_FILTER`.

#### Chi tiết bài

**GET `/api/assignments/:id/stats`** (quyền đọc) — Tổng quan:
`{ assignment: TeacherAssignmentRef & { can_write }, student_count, submitted_count, submit_rate, graded_count, accepted_count, accepted_rate,
average_score, compile_error_count, late_count, awaiting_finalization_count, finalized_count, verdict_breakdown {verdict: n},
score_distribution [{from, to, count}] (10 khoảng 0-9 … 90-100 trên điểm 0..100), most_failed_tests [{number, hidden, failed_count,
run_count, fail_rate}] (top 10, từ `test_results` của bài nộp mới nhất), not_submitted [{student_id, student_name, user_name,
avatar_url, last_reminded_at, can_remind_at}], quality_warnings [{code, message, value, test_number?}] }`. Tỉ lệ là phần trăm, 1 chữ
số thập phân.

`assignment.can_write` (2026-12-04): người gọi có quyền **ghi** trên bài (cùng luật `authorizeWrite`: `CanManage`, admin, hoặc
chủ tổ chức của lớp khi lớp không khoá phí sàn) — client dùng để ẩn/hiện nút nhắc, gia hạn, đóng, chốt điểm, sửa bài. Thống kê chỉ
cần quyền đọc nên quản trị tổ chức không phải chủ nhận `can_write: false` (không phải lỗi). Đường ghi của chủ tổ chức vướng khoá phí
sàn → `can_write: false`. Từ 04/12 (GD0 B0e) lớp khoá ở middleware cho vai tổ chức chỉ đọc nên GET tới được service; ở service
(GD0 B0b) đường đọc qua vai tổ chức vẫn mở nên thống kê vẫn trả, thao tác ghi vẫn `403 PLATFORM_FEE_EXPIRED`. Lỗi
hạ tầng khi kiểm quyền ghi (DB...) chỉ ghi log và trả `can_write: false`, không làm hỏng thống kê.

Cảnh báo chất lượng (cần ≥ 5 bài đã chấm, bỏ qua bài tự luận): `LOW_ACCEPTED_RATE` (Accepted < 30%), `TEST_HOTSPOT` (một test
trượt ≥ 60% với ≥ 5 lượt chạy), `MANY_COMPILE_ERRORS` (bài code, lỗi biên dịch ≥ 30%).

**GET `/api/assignments/:id/roster?state=&page=&page_size=`** (quyền đọc) — tab Bài nộp / Chưa nộp. `state`: `all` (mặc định),
`submitted`, `not_submitted`, `awaiting_finalization`, `needs_manual_grading`, `finalized`, `judging`, `stuck`. `page_size` mặc định 50.
`{ assignment, counts {state: n}, items: [ { student_id, student_name, user_name, avatar_url, state, attempts,
latest_submission {id, language, verdict, score, test_cases_passed, total_test_cases, is_late, submitted_at, regrading},
grade {id, score, max_score, is_final, auto_zero}, last_reminded_at, can_remind_at,
extension {id, status, requested_until, approved_until, active_until} } ],
total, page, page_size }`. `state` của dòng: `not_submitted | finalized | needs_manual_grading | judge_error | stuck_pending | judging |
awaiting_finalization`.

#### Nhắc nộp

**POST `/api/assignments/:id/reminders`** (quyền ghi, bài đã công bố, lớp chưa lưu trữ) — body `{ student_ids?: [uuid] (≤500),
message?: string (≤500) }`. `student_ids` rỗng = mọi học viên đang học chưa nộp.
→ `{ data: { reminded: [uuid], skipped: [{student_id, reason: "already_submitted"|"cooldown", next_allowed_at?}], cooldown_hours: 24 } }`.

- Chỉ gửi **học viên** (không gửi phụ huynh), thông báo `assignment_reminder` (in-app + realtime), `reference_type=assignment`,
  `data {assignment_id, class_id, end_time}`.
- **Cooldown: mỗi (bài, học viên) nhắc tối đa 1 lần trong 24 giờ trượt** tính từ lần nhắc trước (`model.AssignmentReminderCooldown`;
  quyết định PO 04/12: chọn cửa sổ 24 giờ thay cho "ngày lịch VN" để không nhắc 2 lần sát nhau qua nửa đêm). Kiểm trong transaction
  có advisory lock theo bài nên gọi song song không nhắc trùng. Lịch sử ở bảng `assignment_reminders`.
- Lỗi: 400 `STUDENT_NOT_IN_CLASS` (kèm `student_id`), 409 `REMINDER_COOLDOWN` (không ai được nhắc vì còn cooldown, kèm
  `next_allowed_at`), 409 `NOTHING_TO_REMIND`.

**GET `/api/assignments/:id/reminders`** (quyền đọc) — 200 dòng mới nhất:
`[{ id, student_id, student_name, sent_by, sent_by_name, message, created_at }]`.

#### Chốt điểm hàng loạt (có xem trước)

**POST `/api/assignments/:id/finalize-grades`** (quyền ghi + quyền chấm sổ điểm lớp) — body `{ mode?: "accepted"|"auto_graded",
student_ids?: [uuid], dry_run?: bool }`.

- Bước 1 `dry_run: true`: trả danh sách sẽ chốt, KHÔNG ghi gì (chạy trong transaction rồi rollback, cùng mọi kiểm tra).
  Bước 2 gọi lại `dry_run: false` để xác nhận.
- `mode=accepted` (mặc định): chỉ bài nộp MỚI NHẤT đạt toàn bộ test/câu (`verdict=accepted`, `total_test_cases>0`).
  `auto_graded`: mọi bài nộp mới nhất đã chấm tự động có kết quả.
- Mỗi học viên: đã có điểm đã chốt → bỏ qua `already_final`; có điểm 0 TỰ ĐỘNG chưa chốt (do "cho 0 điểm", học viên nộp
  sau đó) → thay bằng điểm tự động của bài nộp và chốt (`action=replace_auto_zero`); có điểm CHƯA chốt khác (giảng viên nhập tay)
  → GIỮ điểm đó, chỉ đặt `is_final=true` (`action=keep_manual`); chưa có → tạo điểm `title="Bài tập: <tên bài>"`, `grade_type=assignment|project`,
  thang 10 (hoặc thang của cột cùng tên + loại nếu có đúng một cột), `score = điểm bài nộp (0..100, đã trừ phạt nộp muộn) × thang / 100`,
  `is_final=true` (`action=create`).
- Kiểm lại trong khoá lớp: học viên đã rời lớp → `departed`.
- KHÔNG đụng `final_grades`: chỉnh tay `letter_grade_overridden` / `gpa_overridden` (PR #240) giữ nguyên; điểm tổng kết tính lại khi
  giảng viên bấm tính như trước.
- `{ data: { dry_run, items: [{student_id, student_name, submission_id, auto_score, score, max_score,
  action: "create"|"keep_manual"|"replace_auto_zero", grade_id (null khi dry_run)}], finalized, created, kept_manual, replaced_auto_zero,
  skipped: [{student_id, reason}] } }`.
- Lý do bỏ qua: `not_accepted`, `not_auto_graded` (cần chấm tay), `not_graded_yet` (đang chấm/kẹt/lỗi chấm), `already_final`,
  `departed`, `column_conflict` / `column_ambiguous` (cột sổ điểm), `not_in_class`, `no_submission` (chỉ khi gửi `student_ids`).
- Lỗi: 403 `ERR_FORBIDDEN` (không có quyền chấm lớp), 409 `GRADES_FINALIZED`, 409 `CLASS_ARCHIVED`.

#### Cho 0 điểm

**POST `/api/assignments/:id/zero-grades`** (quyền ghi + quyền chấm sổ điểm lớp) — body `{ student_ids?: [uuid] }` (rỗng = mọi
học viên chưa nộp). Chỉ khi **đã hết cửa sổ nộp bài**: bài đã đóng sớm, hoặc đã qua `end_time` + ân hạn mà không cho nộp muộn,
hoặc đã qua `end_time` + `max_late_days` khi cho nộp muộn (cho nộp muộn không giới hạn ngày thì chỉ khi đóng sớm) — cùng luật với
đường nộp bài; không thì 409 `ASSIGNMENT_NOT_OVERDUE`. Bài phải đã công bố. Web đọc trước được qua `zero_grade_allowed` của
`TeacherAssignmentItem` (danh sách / việc cần làm).

- Ghi điểm 0 **chưa chốt** (`is_final=false`) có dấu `grades.auto_zero_at`, cùng tên/loại/cột như chốt điểm. Không báo phụ huynh.
- Bỏ qua: `already_submitted`, `extension_active` (hạn riêng đã duyệt muộn nhất — `active_until` của roster — vẫn cho nộp),
  `has_grade` (đã có điểm của bài), `departed`. "Chưa nộp" và "không có hạn riêng còn hiệu lực" được kiểm lại BÊN TRONG khoá sổ
  điểm lớp.
- → `{ data: { affected: [uuid], skipped: [{student_id, reason}] } }`. Học viên không thuộc lớp → 400 `STUDENT_NOT_IN_CLASS`.

**POST `/api/assignments/:id/zero-grades/undo`** (quyền như trên) — hoàn tác: body `{ student_ids: [uuid] }` **bắt buộc, không rỗng**
(≤500; thiếu → 400 `ERR_VALIDATION`). Chỉ gỡ điểm 0 TỰ ĐỘNG (có `auto_zero_at`) chưa chốt; điểm 0 giảng viên tự nhập không bao giờ
bị gỡ (`no_auto_zero_grade`); điểm tự động đã chốt không gỡ (`grade_final`); không thuộc lớp → `not_in_class`. Giảng viên sửa
điểm qua API sổ điểm thì dấu `auto_zero_at` bị xoá (điểm thành điểm giảng viên nhập). Cùng dạng phản hồi.

#### Hạn nộp: gia hạn cả lớp, đóng sớm, mở lại

- **POST `/api/assignments/:id/extend`** (quyền ghi) — body `{ end_time }` (bắt buộc; ở tương lai, không thì 400
  `ERR_DUE_DATE_IN_PAST`; sau hạn hiện tại, không thì 400 `EXTEND_NOT_LATER`; sau `start_time`, không thì 400 `ERR_INVALID_TIME_RANGE`).
  Đặt `end_time` mới và xoá `closed_at`. **Gia hạn riêng đã duyệt muộn hơn hạn mới vẫn giữ hiệu lực** (quyết định PO 04/12).
- **POST `/api/assignments/:id/close`** (quyền ghi, bài đã công bố) — đặt `closed_at = now`. Từ đó học viên nộp bài nhận
  409 `ASSIGNMENT_CLOSED`, trừ người có gia hạn riêng còn hiệu lực. Đua giữa đóng và nộp: bài nộp được ghi với `created_at` ≥
  `closed_at` (đóng xen giữa lúc kiểm và lúc ghi) bị xoá mềm ngay và trả 409 `ASSIGNMENT_CLOSED`. Đã đóng → 409
  `ASSIGNMENT_ALREADY_CLOSED`.
- **POST `/api/assignments/:id/reopen`** (quyền ghi) — xoá `closed_at`, giữ `end_time`. Đang mở → 409 `ASSIGNMENT_NOT_CLOSED`.
- Cả ba trả `{ data: TeacherAssignmentRef }` = `{ id, title, type, kind, status, class_id, class_name, session_id, start_time,
  end_time, closed_at }` và (bài đã công bố) báo học viên đang học: `assignment_deadline_changed`,
  `data {assignment_id, class_id, action: "extended"|"closed"|"reopened", end_time, closed_at}`.
- `AssignmentResponseDTO` (mọi API bài tập cũ) thêm `closed_at` (omitempty).

#### Nhân bản / giao cho lớp khác

**POST `/api/assignments/:id/duplicate`** (quyền ghi trên bài gốc) — body `{ class_id (bắt buộc), title?, start_time?, end_time? }`.
Người gọi phải quản lý lớp đích (`CanManageTarget`), có `ORG_ASSIGNMENTS_MANAGE` ở tổ chức của lớp đích, hoặc là admin; lớp đích phải **cùng tổ chức** với
lớp của bài gốc (hoặc cả hai là lớp cá nhân). Không đạt → 404 `ERR_NOT_FOUND` "Không tìm thấy lớp."; quyền trên lớp đích chỉ đến
từ vai tổ chức mà lớp đích đang khoá phí sàn → 403 `PLATFORM_FEE_EXPIRED`; lớp đích lưu trữ → 409
`CLASS_ARCHIVED`. Bản sao là **bản nháp** (`is_published=false`, không đóng, gắn lớp, không gắn phiên live; `live_coding` →
`homework`), sao **mọi test case kể cả test ẩn**, KHÔNG sao bài nộp/điểm/gia hạn/lịch sử nhắc. `start_time`/`end_time` theo body
(`end_time` phải ở tương lai), không có thì giữ của bài gốc nếu còn ở tương lai; `start_time` phải trước `end_time` (400
`ERR_INVALID_TIME_RANGE`). → 201 `{ data: { assignment: AssignmentResponse, test_case_count, hidden_test_case_count } }` — phản hồi
không chứa test case / expected output.

#### Chấm lại khi đổi test case

Trước đây thêm / xoá / import test case **không** chấm lại gì (verdict cũ theo bộ test cũ). Nay:

- Sau `POST /api/assignments/:id/testcases`, `POST /api/assignments/:id/testcases/import`, `DELETE /api/assignments/:id/testcases/:tcId`,
  `PUT /api/assignments/:id/testcases/:tcId` (khi đổi input/expected_output/is_hidden)
  thành công (các đường gọi `AssignmentService.AddTestCase/ImportTestCases/DeleteTestCase/UpdateTestCase`): bài đang có dấu chấm lại được đặt lại
  mốc, bài nộp **mới nhất** chưa có dấu của từng người (chỉ bài code đã có kết quả) được đánh dấu theo lô 500, thứ tự cố định, lặp
  tới khi hết — không giới hạn tổng. Verdict cũ giữ nguyên tới khi có kết quả mới.
- Một runner mỗi bài (khoá Redis `assignment:regrade:<id>` TTL 30 phút qua `SweepLocker`, khoá trong tiến trình khi không có Redis),
  tối đa **2 runner mỗi tiến trình** (hết chỗ thì để job quét chạy sau), nghỉ 200 ms giữa hai lần chấm, chấm theo bộ test hiện tại.
  **Chỉ xoá dấu khi chấm lại thành công**; xoá có điều kiện theo mốc (đổi test trong lúc chấm thì dấu mới được giữ để chấm lại).
- Máy chấm không trả lời: dừng, **giữ verdict cũ và giữ dấu** (khác lần nộp đầu ghi `system_error`). Lỗi khác của một bài: giữ dấu,
  bỏ qua bài đó trong lượt chạy. Job `assignment_regrade_sweep` (5 phút) chạy lại các bài còn dấu, kể cả khi tiến trình chết.
- Index một phần `idx_submissions_regrade_mark` (assignment_id WHERE regrade_requested_at IS NOT NULL AND deleted_at IS NULL).
- **Điểm đã chốt không tự cập nhật** khi chấm lại: phản hồi chấm lại tay có `finalized_grades` (số điểm đã chốt của bài) để giao
  diện nhắc giảng viên xem lại.
- **POST `/api/assignments/:id/regrade`** (quyền ghi) — chấm lại tay. → 202 `{ data: { marked, started, finalized_grades } }`. Bài
  không phải code → 400 `ASSIGNMENT_NOT_AUTO_JUDGED`.

#### Gia hạn từng học viên

Bảng `extension_requests` có từ trước nhưng chưa có API nào; nay có luồng tối thiểu. Hạn của học viên khi nộp bài =
max(`end_time`, `approved_until` muộn nhất đã duyệt); ân hạn / phạt nộp muộn tính từ hạn đó.

- **POST `/api/assignments/:id/extension-requests`** (học viên đang học lớp) — body `{ reason (1..1000, cắt khoảng trắng rồi phải
  khác rỗng — không thì 400 `ERR_VALIDATION`), requested_until }`.
  Bài phải đã công bố, có hạn (409 `ASSIGNMENT_NO_DEADLINE`); `requested_until` sau hạn hiện tại và ở tương lai (400
  `EXTENSION_UNTIL_INVALID`), tối đa 30 ngày sau hạn (400 `EXTENSION_TOO_LONG`); mỗi bài một yêu cầu đang chờ (409
  `EXTENSION_REQUEST_EXISTS`). Không phải học viên đang học → 403 `ERR_FORBIDDEN`. → 201 `{ data: ExtensionRequest }`.
- **GET `/api/assignments/:id/extension-requests?status=pending|approved|rejected`** — người quản lý/chủ tổ chức thấy tất cả;
  học viên chỉ thấy của mình. status lạ → 400 `ERR_INVALID_STATUS`.
- **POST `/api/extension-requests/:requestId/approve`** (quyền ghi trên bài) — body `{ approved_until?, note? (≤1000) }`
  (`approved_until` mặc định = hạn học viên xin; phải ở tương lai và sau hạn của bài — 400 `EXTENSION_UNTIL_INVALID` — và tối đa 30
  ngày sau hạn — 400 `EXTENSION_TOO_LONG`). **POST `/api/extension-requests/:requestId/reject`** — body
  `{ note? }`. Yêu cầu đã xử lý → 409 `EXTENSION_REQUEST_NOT_PENDING`; không thấy / bài người khác → 404. Báo học viên
  `assignment_extension_decided`. Phản hồi tạo / duyệt / từ chối có `student_name`.
- `ExtensionRequest` = `{ id, assignment_id, student_id, student_name, reason, requested_days, requested_until, status, reviewed_by,
  reviewed_at, review_note, approved_until, created_at }`.

#### Báo phụ huynh khi quá hạn

Job `assignment_overdue_parent_sweep` (15 phút, hàng đợi `notifications`): bài đã công bố, lớp chưa lưu trữ, `end_time` + ân hạn đã
qua trong 7 ngày gần nhất **và sau lần đầu job chạy trên DB** (mốc ở bảng `assignment_job_markers`, để lần triển khai đầu không báo
dồn bài đã quá hạn từ trước); học viên đang học (tài khoản chưa xoá) chưa nộp, và hạn của học viên = max(`end_time`, hạn riêng đã
duyệt muộn nhất) + ân hạn đã qua → thông báo `child_assignment_overdue` cho phụ huynh liên kết `active` có `can_view_progress`,
`data {child_id, child_name, assignment_id, assignment_title, class_id, end_time}`.
**Một lần cho mỗi (bài, học viên)**: dấu ở bảng `assignment_overdue_parent_notices` (khoá chính ghép) được nhận bằng một câu
`INSERT ... ON CONFLICT DO NOTHING RETURNING` trước khi gửi, nên nhiều instance cùng chạy không gửi trùng. Gửi thông báo lỗi → gỡ
dấu, lần quét sau thử lại.

#### Thông báo, migration, ghi chú vận hành

- Loại thông báo mới (thêm vào `model.NotificationTypes` + tag CHECK): `assignment_reminder`, `child_assignment_overdue`,
  `assignment_extension_decided`, `assignment_deadline_changed`. **CHECK** `chk_notifications_notification_type` nay đồng bộ kiểu
  **chỉ mở rộng** (`buildGrowOnlyCheckConstraintSQL`): constraint đã chứa mọi giá trị yêu cầu (kể cả có giá trị thừa của bản backend
  khác) thì để nguyên; thiếu thì thêm vào và giữ giá trị thừa đang có. **Lưu ý**: binary CŨ (trước thay đổi này) vẫn dùng bản đồng
  bộ chính xác, nên nếu nó khởi động lại sau binary mới trên DB dùng chung thì CHECK bị thu hẹp → gửi 4 loại mới lỗi vi phạm CHECK
  (chỉ ghi log, thao tác chính vẫn thành công) cho tới khi binary mới khởi động lại. Từ bản này trở đi các bản không thu hẹp nhau.
- "Push" = bản ghi thông báo in-app + sự kiện WebSocket realtime (`NotificationService.SendNotification`); backend chưa có FCM.
- Migration (chỉ thêm, idempotent, AutoMigrate lúc khởi động; binary cũ vẫn chạy được):
  `assignments.closed_at timestamptz NULL`, `submissions.regrade_requested_at timestamptz NULL`, bảng `assignment_reminders`
  (`id, assignment_id, student_id, sent_by, message, created_at`, index `(assignment_id, student_id, created_at)`, FK cascade),
  bảng `assignment_overdue_parent_notices` (`assignment_id, student_id` khoá chính, `parent_count, created_at`),
  bảng `assignment_job_markers` (`name` khoá chính, `started_at`), cột `grades.auto_zero_at timestamptz NULL`, index
  `idx_submissions_latest` (assignment_id, user_id, created_at DESC, id DESC WHERE deleted_at IS NULL) và
  `idx_submissions_regrade_mark` (đều `CREATE INDEX IF NOT EXISTS` trong post-migration).
- Binary cũ không biết `closed_at` nên vẫn nhận bài nộp của bài đã đóng sớm cho tới khi mọi instance được cập nhật.

---

### 24. Bảng công giảng viên của tổ chức (ORG_OWNER, 05/12/2026)

Các route trong bảng dưới đây nằm dưới `/api/organizations/:organization_id/...` và cần đăng nhập. Id (`:organization_id`, `:id`) sai định dạng: `400
ERR_INVALID_ID`; body JSON hỏng: `400 ERR_INVALID_BODY`. Quyền kiểm hai lớp: `RequireOrgAnyPermission` ở router (org role active
trong **đúng tổ chức trên URL** và đó là tổ chức đang chọn trong token, hoặc quản trị hệ thống) và `orgAllows` ở service (không
bao giờ tính system role; tổ chức xoá mềm / đình chỉ không cấp quyền nào). Không đủ quyền: `403 ORG_FORBIDDEN`. Tổ chức hết hạn
phí sàn là **chỉ đọc**: mọi thao tác ghi `403 PLATFORM_FEE_EXPIRED`.

Hai bảng mới: `org_timesheets` (`id, organization_id, teacher_id, month date (ngày đầu tháng), sessions_count,
substitute_sessions, taught_minutes, attendance_sessions, live_sessions, live_minutes, status, confirmed_at, approved_at,
approved_by, ...`; unique `(organization_id, teacher_id, month)`) và `org_timesheet_months` (một dòng cho mỗi tháng đã khoá:
`organization_id, month, locked_at, locked_by`). `status` đi `draft -> confirmed -> approved`. Tháng trên URL là `YYYY-MM`
(sai định dạng: `400 TIMESHEET_BAD_MONTH`).

Số liệu được **sinh** từ dữ liệu có sẵn, không nhập tay, chỉ cho lớp thuộc tổ chức:
- Buổi tính công (`class_sessions`): chưa huỷ và (đã `completed` hoặc đã quá giờ kết thúc theo Asia/Ho_Chi_Minh; cột `status`
  không tự cập nhật nên không dựa riêng vào nó). Tháng lấy theo ngày buổi học.
- Người được tính công là người dạy thật, lấy theo thứ tự: `class_sessions.taught_by` (người đã được ghi lúc dạy, còn tài khoản) ->
  `substitute_teacher_id` -> giảng viên chính HIỆN TẠI của lớp (cho buổi cũ chưa ghi). Buổi dạy thay tính cho người dạy thay,
  **không** tính cho giảng viên gốc; `substitute_sessions` đếm các buổi mà người dạy là người dạy thay của buổi và khác giảng viên
  chính (đã nằm trong `sessions_count`).
- `class_sessions.taught_by` (cột mới, nullable, không FK, không index; không có trong JSON trả về): ghi cho buổi chưa huỷ khi buổi
  được chốt `completed` bởi phiên live (kết thúc theo giờ hoặc giảng viên kết thúc tay), khi `PUT /api/sessions/:id` đặt
  `completed` cho buổi ĐÃ qua giờ kết thúc, và khi đổi hoặc gỡ giảng viên chính của lớp (ghi cho mọi buổi đã dạy chưa ghi, nên công
  của buổi đã dạy ở lại người chính cũ). Giá trị: người dạy thay của buổi, không có thì host phòng live gắn buổi, không có thì
  giảng viên chính lúc ghi. Đã ghi thì không đổi, trừ hai trường hợp xoá: đưa buổi về `scheduled`, và đổi người dạy thay khi buổi
  chưa qua giờ kết thúc (để người dạy thay mới được tính).
- `taught_minutes`: tổng phút theo giờ buổi học. `attendance_sessions`: số buổi đã có điểm danh (`session_attendances`).
- `live_sessions` / `live_minutes`: livestream (`livestream_sessions`) đã kết thúc do người đó host, tháng theo `started_at`.

| Method | Path | Quyền | Mô tả |
|--------|------|-------|-------|
| GET | `/timesheets/:month` | `ORG_TIMESHEETS_VIEW` hoặc `ORG_TIMESHEETS_APPROVE` | `{month, locked, locked_at?, fee_locked, items[]}`. Chưa sinh thì `items` rỗng |
| GET | `/timesheets/:month/teachers/:teacherId/sessions` | như trên | `{items[]}` chứa chi tiết buổi dạy của giảng viên theo dữ liệu hiện tại |
| POST | `/timesheets/:month/generate` | `ORG_TIMESHEETS_APPROVE` | Sinh / sinh lại cả tháng. Idempotent: dữ liệu không đổi thì không ghi gì; dữ liệu đổi thì số liệu cập nhật và dòng về `draft`. Không sinh tháng chưa tới (`400 TIMESHEET_FUTURE_MONTH`) |
| POST | `/timesheets/:month/teachers/:teacherId/approve` | `ORG_TIMESHEETS_APPROVE` | Duyệt dòng đã xác nhận. Tính lại ngay trước khi duyệt: số liệu đã đổi so với lúc giảng viên xác nhận thì dòng về `draft` và `409 TIMESHEET_CHANGED`. Chưa xác nhận: `409 TIMESHEET_NOT_CONFIRMED` |
| POST | `/timesheets/:month/lock` | `ORG_TIMESHEETS_APPROVE` | Khoá tháng đã kết thúc (`409 TIMESHEET_MONTH_NOT_ENDED` nếu chưa hết tháng): sinh lại lần cuối các dòng CHƯA duyệt, duyệt nốt chúng, ghi khoá; dòng đã duyệt giữ nguyên số liệu và người duyệt (không bị sinh lại kéo về nháp rồi duyệt đè). Khoá lại tháng đã khoá không đổi gì |
| GET | `/timesheets/me/:month` | chỉ cần đăng nhập | `{month, locked, fee_locked, timesheet, sessions[]}` của chính người gọi. Bản xem trước có `persisted=false` và không có `id` |
| POST | `/timesheets/me/:month/confirm` | chỉ cần đăng nhập | Giảng viên xác nhận bảng công của chính mình (`draft -> confirmed`). Đã duyệt: `409 TIMESHEET_APPROVED` |

- **Tháng đã khoá bất biến**: sinh lại, xác nhận, duyệt đều `409 TIMESHEET_LOCKED`.
- Chi tiết buổi dạy luôn lấy theo dữ liệu hiện tại. Dòng đã duyệt giữ tổng công đã lưu cho đến khi sinh lại. Tháng đã khoá giữ tổng công đã chốt. Trong hai trường hợp này, tổng công có thể khác chi tiết nếu buổi dạy được chỉnh sau đó.
- Phía giảng viên (`/me/...`) không đòi quyền tổ chức; người gọi luôn là chủ dòng (không nhận `teacher_id` từ client), nên người
  dạy thay không phải thành viên vẫn xác nhận được phần mình dạy. Tổ chức không còn hoạt động: `403 ORG_FORBIDDEN`.
- `GET /api/me/timesheet-organizations/:month` cần đăng nhập và trả `{items: [{id, name, fee_locked}]}` trong `data`.
  Danh sách gồm các tổ chức còn hoạt động mà người gọi đang là thành viên hoặc có buổi dạy, livestream tính công hay dòng công đã lưu trong tháng. Dùng cho bộ chọn tổ chức, kể cả khi người gọi dạy thay ngoài tổ chức hoặc đã rời tổ chức.
- Mọi thao tác ghi cùng (tổ chức, tháng) nối đuôi nhau bằng `pg_advisory_xact_lock`, nên sinh / xác nhận / duyệt / khoá song song không lẫn nhau.
- Vai mặc định: `ORG_OWNER`, `ORG_ADMIN` xem + duyệt + khoá; `ORG_ACADEMIC`, `ORG_ACCOUNTANT` chỉ xem; `ORG_TEACHER` không có quyền
  tổ chức nhưng xác nhận bảng của mình.
- Nhật ký tổ chức ghi thêm `timesheet.submit` (giảng viên xác nhận, `target_type = organization`) và `timesheet.approve`
  (duyệt từng giảng viên: `target_type = user`; khoá tháng: `target_type = organization`, metadata `scope = month_lock`).

---

## Thay đổi hợp đồng QA3 (2026-11-04)

### Chính sách mật khẩu mới (P-04)

Một luật DUY NHẤT cho mật khẩu MỚI: `POST /api/auth/register/request` (`password`), `POST /api/auth/reset-password`
(`new_password`) và `PUT /api/auth/change-password` (`new_password`). Luật: **tối thiểu 8 ký tự, có ít nhất 1 chữ in hoa,
1 chữ số và 1 ký tự đặc biệt** (ký tự đặc biệt = không phải chữ, không phải số, không phải khoảng trắng). Tối đa 72 ký tự.
Vi phạm trả `400` với `errors[].tag = "strong_password"` và `errors[].message` là câu tiếng Việt cố định:

> Mật khẩu phải có ít nhất 8 ký tự, gồm ít nhất 1 chữ in hoa, 1 chữ số và 1 ký tự đặc biệt

`POST /api/auth/login` KHÔNG áp luật này: tài khoản có mật khẩu yếu cũ vẫn đăng nhập được. Nguồn luật:
`utils.IsStrongPassword` / `utils.PasswordPolicyMessage`.

### Ví voucher có `eligible` (Q7)

`GET /api/vouchers/me` (đăng nhập): mỗi phần tử của `vouchers[]` giữ nguyên các field cũ (`id`, `voucher_id`, `source`,
`saved_at`, `voucher{...}`) và thêm:

| Field | Kiểu | Ý nghĩa |
|---|---|---|
| `eligible` | bool | `true` nếu người gọi dùng được mã ngay bây giờ |
| `ineligible_reason` | string | Câu tiếng Việt khi `eligible = false` (đã tắt, chưa đến ngày, hết hạn, đơn hàng đầu tiên, hết lượt toàn hệ thống, hết lượt của bạn, mã đổi bằng điểm, mã không còn tồn tại); chuỗi rỗng khi dùng được |

Dùng đúng các luật của đường áp mã (`ValidateAndApplyVoucher` + `LockAndCheckUsagePerUser`). Không xét giỏ hàng nên
mức mua tối thiểu và phương thức thanh toán không nằm trong `eligible`.

### Huỷ đơn khi ngân hàng không trả lời (Q8)

`POST /api/orders/:id/check-payment` (nút "Tôi đã chuyển khoản") ghi nhận chủ đơn đã báo chuyển khoản
(`orders.transfer_reported_at`, chỉ ghi một lần). Poll `GET /orders/:id/payment-status`, job nền và admin bấm hộ không ghi nhận.

`POST /api/orders/:id/cancel` trên đơn `processing` đã có mã chuyển khoản:

| Tình huống | Kết quả |
|---|---|
| Ngân hàng xác nhận có tiền khớp | `409 ERR_ORDER_ALREADY_PAID`, đơn hoàn tất, không huỷ |
| Ngân hàng **không trả lời**, chủ đơn **chưa** báo chuyển khoản | huỷ được (`200`) |
| Ngân hàng **không trả lời**, chủ đơn **đã** báo chuyển khoản | `503 ERR_PAYMENT_PROVIDER_UNAVAILABLE`, đơn giữ nguyên |
| Ngân hàng trả lời nhưng đang ân hạn, hoặc có giao dịch sai số tiền | `409 ERR_PAYMENT_VERIFYING`, đơn giữ nguyên |

Cả hai lỗi trả `{ "code": ..., "message": <câu tiếng Việt> }`.

### Học phí phụ huynh: mua cho con và trả hộ đơn của con (Discord #8)

Phụ huynh vẫn bị `403 ERR_PARENT_CANNOT_PURCHASE` ở mọi route `/api/orders`, `/api/cart` (C6): không tự mua cho mình.
Phụ huynh mua cho con bằng `POST /api/parent/children/:id/orders` (dưới), hoặc trả hộ đơn con tự tạo. Phụ huynh xem và
thanh toán qua các route dưới (prefix `/api/parent/children/:id/orders`, cần đăng nhập). Không
có luồng thanh toán riêng: các route gọi đúng logic `/orders/:id/payment-intent|payment-status|check-payment` với chủ đơn là
con, nên mã chuyển khoản, hạn giữ đơn, đối soát ngân hàng và cấp quyền học khi khớp tiền giữ nguyên.

Envelope thành công `{ "message": "success", "data": ... }`. Thứ tự kiểm (C17): id sai `400 ERR_INVALID_ID`; chưa liên kết
/ liên kết chưa kích hoạt `403 ERR_CHILD_NOT_LINKED`; con tắt `can_make_payments` `403 ERR_CHILD_PERMISSION_DENIED`; sau đó
đơn không tồn tại hoặc không phải của con `404 ERR_NOT_FOUND`.

| Method | Path | Mô tả |
|---|---|---|
| POST | `/` | **Mua ngay cho con.** Header **`Idempotency-Key` bắt buộc**. Body `{ "course_ids": ["<uuid>"] (1–10), "class_selections"?: [{ "course_id", "class_id" }], "coupon_code"?, "note"? }`. `201`, `data` như chi tiết đơn + `payment_state`. Đơn 0đ hoàn tất ngay (con được ghi danh). Thanh toán tiếp bằng `/:orderId/payment-intent` |
| GET | `/` `?status=&page=&limit=` | Đơn của con, mới nhất trước (`limit` tối đa 50). `data` cùng dạng `GET /orders/me` (`orders[]`, `total_count`, `page`, `limit`, `total_pages`), mỗi đơn thêm `payment_state` |
| GET | `/:orderId` | Chi tiết đơn (như `GET /orders/:id`) + `payment_state` |
| POST | `/:orderId/payment-intent` | Header **`Idempotency-Key` bắt buộc**; body `{ "payment_method": "qr_transfer" \| "bank_transfer" }`; `data` như `POST /orders/:id/payment-intent` (`payment_code`, `qr_content`, `bank_transfer_info`, `amount`, `expired_at`) |
| GET | `/:orderId/payment-status` | Kiểm tra thanh toán (như `GET /orders/:id/payment-status`) + `payment_state` |
| POST | `/:orderId/check-payment` | Phụ huynh bấm "Tôi đã chuyển khoản" (ghi nhận `transfer_reported_at` như chủ đơn) + `payment_state` |
| GET | `/:orderId/receipt` | Biên lai PDF (`application/pdf`, `Content-Disposition: attachment; filename="bien-lai-<order_number>.pdf"`). Đơn chưa `completed` (kể cả đã hoàn tiền): `409 ERR_RECEIPT_NOT_AVAILABLE` |

Biên lai chỉ ghi **Người thanh toán: <tên> (phụ huynh)** khi hệ thống đã ghi nhận một phụ huynh là người trả đơn (kể cả đơn phụ huynh mua cho con: người đặt đơn chưa chắc là người trả): phụ huynh đó cấp mã chuyển khoản (gọi payment-intent lúc đơn còn pending) hoặc bấm check-payment. Ghi nhận lưu ở order_status_histories (	o_status = 'parent_payer', ctor = id phụ huynh). Không có ghi nhận (con tự cấp mã và tự trả) thì biên lai chỉ in **Người tải biên lai: <tên>**, không khẳng định ai đã trả.

**Mua cho con (`POST /`).** Đơn thuộc về con: `user_id = beneficiary_user_id = con`, cột `orders.buyer_id` = phụ huynh
đặt đơn (đơn tự mua: `buyer_id = beneficiary_user_id = user_id`; cột NOT NULL, CHECK `beneficiary_user_id = user_id`). Vì
vậy đơn hiện ở "Đơn hàng của tôi" của con, ghi danh và xếp lớp cho con, voucher xét theo con (đơn đầu tiên, lượt mỗi
người), đối soát ngân hàng như đơn thường. Đơn trả về thêm `purchaser_id` (= `orders.buyer_id`, người đặt),
`beneficiary_user_id`, `purchased_by_parent: true`; chi tiết đơn thêm `purchased_by { id, full_name, email }` (người
đặt). Lưu ý: `buyer` (tên cũ) là **chủ đơn = người học**, không phải người đặt.
Kiểm theo thứ tự: liên kết + `can_make_payments` (403 như trên); khoá theo lớp chưa chọn lớp `400 ERR_CLASS_REQUIRED`
(`course_id`); lớp đầy/chưa mở `409 CLASS_FULL`/`CLASS_NOT_OPEN` như `/orders`; rồi trong transaction tạo đơn (khoá theo
con): con đã học khoá `409 ERR_ALREADY_ENROLLED` (`course_id`); con đang có đơn chưa thanh toán chứa khoá
`409 ERR_CHILD_ORDER_OPEN` (`order_id`, trả đơn đó thay vì tạo đơn mới) hoặc `409 ERR_PAYMENT_VERIFYING`; lớp trùng giờ
(lịch lặp tuần hoặc buổi cụ thể từ hôm nay) với lớp con đang học, lớp đã chọn ở đơn mở khác của con, hoặc lớp khác trong
cùng đơn `409 ERR_SCHEDULE_CONFLICT` (`course_id`, `class_id`, `conflict_class_id`, `conflict_class_name`); voucher:
`400 ERR_COUPON_INVALID`, `400 ERR_VOUCHER_USAGE_LIMIT` (con hết lượt), voucher đơn đầu tiên như `/orders`. Gửi lại cùng
`Idempotency-Key` trả lại đúng đơn đã tạo; key quá 128 ký tự `400 IDEMPOTENCY_KEY_INVALID`. Liên kết được kiểm lại khi cấp
mã chuyển khoản (`403`) và khi ghi danh: tiền đã về mà liên kết đã gỡ thì con **vẫn được ghi danh** (không giữ tiền
treo), đơn có dòng `order_status_histories.to_status = 'buyer_link_inactive'` để admin xử lý.

Đơn phụ huynh tạo: con xem và thanh toán được (`/orders/:id/payment-intent`) nhưng **không huỷ** (`POST /orders/:id/cancel`
của con: `403 ERR_ORDER_CREATED_BY_PARENT`) và không đổi giá (con mua lại cùng khoá mà không trả lại nguyên đơn được, vd giá đã đổi: `409
ERR_ORDER_IN_PROGRESS` kèm `"created_by_parent": true`, message "Đơn này do phụ huynh tạo, nhờ phụ huynh huỷ nếu muốn
tự mua.", đơn giữ nguyên). Phụ huynh **đã đặt đơn** huỷ bằng `POST /:orderId/cancel` (body tuỳ chọn
`{ "reason" }`): `200 { order_id, status: "cancelled" }`; đơn con tự tạo hoặc phụ huynh khác đặt `403
ERR_NOT_ORDER_PURCHASER`; đơn không phải của con `404`; đơn đã trả/đang đối chiếu như huỷ đơn thường (`409`), đơn không còn
huỷ được `409 ERR_ORDER_NOT_CANCELLABLE`.

Thông báo khi đơn hoàn tất (sau commit, qua cùng kênh socket `payment_status` + thông báo in-app `payment_success`,
`reference_type = order`; mỗi người đúng một thông báo): đơn tự mua: chủ đơn + phụ huynh đã cấp mã trả hộ. Đơn phụ huynh
mua: con nhận "Phụ huynh đã mua khoá học cho bạn"; phụ huynh đặt đơn và phụ huynh đã cấp mã (nếu khác) nhận "Thanh toán
thành công", `data { order_id, child_id, parent_id }`. Đơn 0đ phụ huynh mua cũng báo như vậy ngay khi tạo.
`GET /api/orders/admin`: đơn phụ huynh mua thêm `purchased_by_parent`, `purchaser_id`, `purchaser_email`.

`payment_state`: `pending` (chưa thanh toán / đang chờ chuyển khoản), `success` (đã thanh toán; đơn hoàn tiền sau đó vẫn
`success`, xem `status`), `failed` (huỷ, hết hạn, thất bại), `unknown` (chưa đối soát được: ở danh sách/chi tiết là đơn
`processing` có mã đã quá hạn và đang trong ân hạn đối soát; ở `payment-status`/`check-payment` là `reconciling` hoặc
`bank_unavailable`).

Idempotency (`payment-intent`): thiếu header `400 ERR_IDEMPOTENCY_KEY_REQUIRED`. Cùng key, cùng phụ huynh, cùng đơn trong
24 giờ trả lại nguyên phản hồi lần đầu kèm header `Idempotent-Replay: true` (không chạy lại). Chỉ phản hồi `2xx` được lưu: lỗi
nghiệp vụ nhả key để gửi lại sau. Đang chạy dở `409 IDEMPOTENCY_IN_PROGRESS`; cùng key khác body `422 IDEMPOTENCY_KEY_REUSED`;
Redis lỗi `503 IDEMPOTENCY_UNAVAILABLE`. Key quá 128 ký tự `400 IDEMPOTENCY_KEY_INVALID`.

Lỗi thanh toán giống `/orders`: `409 ERR_ORDER_EXPIRED`, `409 ERR_ORDER_ALREADY_PAID`, `409 ERR_PAYMENT_VERIFYING`
(có thể kèm `retry_after_at`), `409 COURSE_NOT_FOR_SALE`, voucher đơn đầu tiên; thêm `409 ERR_ORDER_NOT_PAYABLE` (đơn đã
huỷ/không ở trạng thái chờ) và `503 ERR_PAYMENT_PROVIDER_UNAVAILABLE`.

### Phí sàn theo kỳ (Discord "Chưa có phí sàn theo kỳ", 12/2026)

Giảng viên độc lập (vai `TEACHER`) và trung tâm (tổ chức) đóng phí sàn theo tháng / quý / năm, kỳ dài rẻ hơn. Admin tạo
**mức phí** theo đối tượng (`TEACHER` hoặc `ORG`) và quy mô, rồi **gán** mức cho từng giảng viên / tổ chức. Phí sàn theo
kỳ chạy **song song** với % phí sàn trên mỗi đơn (`/admin/settings/platform-fee`), không có dùng thử.

**Mặc định an toàn khi triển khai:** giảng viên / tổ chức **chưa được gán mức** thì không bị áp phí, không bị khoá
(`GET /platform-fee/me` trả `enforced: false`). Gán lần đầu mà không gửi `paid_until` thì hạn đầu = lúc gán + 30 ngày
(đủ thời gian báo trước 30 ngày), không khoá ngay.

**Ai sở hữu gì:** khoá học thuộc giảng viên chủ khoá (đăng ký `TEACHER` của `courses.instructor_id`). Trung tâm chỉ
sở hữu **lớp** (`classes.organization_id`). Lớp cá nhân (không thuộc tổ chức) theo giảng viên chính, không có thì người
tạo lớp. Trung tâm hết hạn thì lớp của trung tâm bị khoá, kể cả việc học nội dung khoá học **qua lớp đó**. Bản thân khoá
học (cửa hàng, học viên tự học) vẫn theo đăng ký của giảng viên chủ khoá.

**Khoá khi hết hạn** (`now >= paid_until`, tính trực tiếp, không chờ job; cache 30 giây, xoá ngay khi trả tiền / gán lại):

- Vai đối tác (middleware): API `/api/*` trả `403 { code: "PLATFORM_FEE_EXPIRED", message, owner_type,
  paid_until }`, **trừ** `/api/platform-fee/*`, `/api/admin/platform-fee/*`, `/api/auth/*` (đăng nhập, hồ sơ, đổi
  vai/tổ chức), `/api/me/organizations`, `/api/me/org-roles`, `/api/me/system-roles`, `/api/notifications/*`, `/api/ws`,
  `/api/health` (danh sách tiền tố là tập đóng, có test snapshot). Ai bị chặn:
  - vai `TEACHER` có đăng ký hết hạn: **khoá toàn bộ**, mọi method kể cả GET (luật 02/12, không đổi);
  - mọi vai làm việc cho tổ chức đang chọn (`active_org_id`, trừ `ORG_STUDENT`, `STUDENT`, `PARENT`, `SYSTEM_ADMIN`,
    `TEACHER_APPLICANT`) theo đăng ký của tổ chức: **chỉ đọc** (chốt 04/12/2026): `GET`/`HEAD` đi tiếp, method ghi
    (`POST`/`PUT`/`PATCH`/`DELETE`...) bị chặn. Gồm `ORG_OWNER`, `ORG_ADMIN`, `ORG_ACADEMIC`, `ORG_ACCOUNTANT`, `ORG_TEACHER`
    và vai tuỳ chỉnh. Đóng phí (`/api/platform-fee/*`) vẫn được. Cổng khoá theo lớp / khoá ở service (mục dưới) không đổi:
    GET qua middleware vẫn có thể bị service trả `403 PLATFORM_FEE_EXPIRED` ở những chỗ service đã khoá cả đọc.
  Vai `TEACHER` đang chọn một tổ chức hết hạn chịu cả hai luật (giảng viên hết hạn thì khoá toàn bộ). Chỉ vai đối tác bị
  khoá: giảng viên hết hạn vẫn học ở vai học viên; học viên / phụ huynh bị khoá theo nội dung (`PARTNER_FEE_EXPIRED`, dưới).
  So đường dẫn không phân biệt hoa thường.
- Theo chính lớp / khoá (service, không phụ thuộc vai hay tổ chức trong token, nên đổi vai / rời tổ chức không né
  được): mọi thao tác quản lý lớp của đối tác hết hạn (sửa lớp, ghi danh, buổi học, điểm danh (xem, điểm, sửa, điểm
  hàng loạt, kể cả người dạy thay), bài tập, chấm điểm, nội dung lớp, điều hành phiên live, kể cả host) và mọi thao tác
  sửa / tạo khoá học của giảng viên hết hạn (kể cả sửa quiz / câu hỏi đã có) trả
  `403 PLATFORM_FEE_EXPIRED`. Chủ trung tâm hết hạn mất quyền quản trị (ghi) lớp của trung tâm; vai tổ chức có quyền đọc vẫn
  xem được lớp (chỉ đọc, mục 2.2b). Admin hệ thống không bị chặn.
  Ngoại lệ chỉ đọc cho lớp của **tổ chức** hết hạn (04/12): đọc phiên live (chi tiết phiên, người tham gia, bản ghi) vẫn mở
  cho người dạy của phiên (host, giảng viên lớp, người dạy thay); vào phòng, chat, bảng trắng vẫn `403 PLATFORM_FEE_EXPIRED`,
  học viên vẫn `PARTNER_FEE_EXPIRED`. Lớp cá nhân của giảng viên hết hạn khoá cả đọc như trước.
- Học viên của đối tác bị khoá: xem bài học / nội dung bài / tài liệu đính kèm / `GET /courses/:id`, quiz (xem, bắt
  đầu, lưu đáp án, nộp), nộp và chạy bài tập lớp, lịch nội dung lớp, vào phòng live, xem phiên / bản ghi / chat / bảng
  trắng của phiên, tự điểm danh vào / ra trả `403 { code: "PARTNER_FEE_EXPIRED", message }`. Job tự mở phòng live
  (T-15) và job nhắc giờ học bỏ qua lớp của đối tác bị khoá: không tạo phiên, không mở phòng, không gửi thông báo.
  Thêm vào giỏ, tạo đơn, ghi danh miễn phí khoá của giảng viên bị khoá cũng trả `PARTNER_FEE_EXPIRED`.
  Lớp của trung tâm hết hạn: học viên không xem được lớp, buổi học, phiên live, bài tập (danh sách, chi tiết, "bài của
  tôi" bỏ bài của lớp đó ngay trong truy vấn nên `total` khớp các trang), không học nội dung khoá qua lớp đó
  (`PARTNER_FEE_EXPIRED`), trừ khi tự mua khoá (đơn hoàn tất không qua lớp của trung tâm hết hạn): khi đó vẫn học khoá,
  chỉ phần của lớp bị khoá. `GET /courses/:id/my-class` vẫn trả lớp kèm `partner_locked: true` để web báo lớp tạm khoá;
  lớp không hiện ở
  `GET /courses/:id/open-classes`, chọn lớp khi thêm giỏ / tạo đơn / ghi danh trả `400 CLASS_NOT_OPEN`. Chat của lớp chỉ
  có trong phiên live (đã chặn); kênh realtime không có kênh lớp / khoá nên không cần chặn thêm.
- URL HLS đã ký trước lúc khoá còn dùng được tới hết TTL 2 giờ (`hlsauth.TTL`); URL mới không được cấp.
- Mọi đường học dùng luật khoá bài (danh sách chương / bài của khoá, tiến độ bài, phiên học) cũng trả
  `PARTNER_FEE_EXPIRED` cho học viên.
- Cửa hàng: `GET /courses`, trang giảng viên công khai, tìm bài học / quiz và gợi ý khoá cho phụ huynh ẩn khoá của giảng
  viên hết hạn; `GET /courses/slug/:slug` và bài xem thử công khai trả 404
  với người chưa ghi danh (học viên đã ghi danh vẫn thấy trang khoá, bài học trả `PARTNER_FEE_EXPIRED`).
- Trả tiền xong mở khoá ngay.

**Đối tác** (cần đăng nhập). Ai xem / đóng phí (GD0 B0e, 04/12/2026):

- vai `TEACHER`: phí sàn của chính mình;
- vai khác đang chọn tổ chức: phí sàn của tổ chức đó, theo quyền của **org role** trong tổ chức đang chọn (không tính system
  role): `ORG_PLATFORM_FEE_MANAGE` (mặc định `ORG_OWNER`, `ORG_ADMIN`, `ORG_ACCOUNTANT`) xem và tạo / kiểm tra thanh toán hoá
  đơn; chỉ có `ORG_FINANCE_VIEW` thì chỉ xem (3 route `GET`), `POST` trả `403 PLATFORM_FEE_NOT_PARTNER`;
- còn lại (vd `ORG_ACADEMIC`, `ORG_STUDENT`, không chọn tổ chức): `403 PLATFORM_FEE_NOT_PARTNER` ở mọi route dưới.

Thông báo "đã nhận phí" của tổ chức vẫn gửi cho các chủ tổ chức đang hoạt động.
Envelope `{ "data": ... }`.

| Method | Path | Mô tả |
|---|---|---|
| GET | `/api/platform-fee/me` | `{ owner_type, owner_id, owner_name, enforced, subscription }`. `subscription` (null khi chưa gán): `id, owner_type, owner_id, owner_name, tier, period, status (ACTIVE/LOCKED), locked, paid_until, days_left, locked_at, pending_invoices, created_at, updated_at`. `tier`: `id, target, name, scale, description, monthly_price, quarterly_price, yearly_price, is_active, options[] { period, months, amount, monthly_equivalent, saving }` |
| GET | `/api/platform-fee/tiers` | Các mức phí ĐANG MỞ cho loại đối tác của người gọi (giảng viên thấy mức của giảng viên), mỗi mức kèm `options[]` giá từng kỳ; để xem trước khi được gán. Không có trường `subscription_count` (số liệu của admin). Cùng quyền xem với `/platform-fee/me` |
| GET | `/api/platform-fee/invoices?status=&page=&page_size=` | `{ items[], total, page, page_size }` (mới nhất trước). `review_pending: true` trên hoá đơn còn khoản chuyển chờ admin đối soát |
| POST | `/api/platform-fee/invoices` `{ "period": "MONTHLY"\|"QUARTERLY"\|"YEARLY" }` | Tạo hoá đơn theo giá hiện tại của mức (đã có hoá đơn chờ cùng kỳ thì trả lại hoá đơn đó). `201`. Chưa gán mức: `404 PLATFORM_FEE_NOT_ENFORCED` |
| GET | `/api/platform-fee/invoices/:id` | Hoá đơn (của chủ khác: 404) |
| POST | `/api/platform-fee/invoices/:id/verify` | Đối chiếu ngân hàng. Chưa thấy tiền: hoá đơn vẫn `PENDING` (200). Khớp (tiền tới trước `expires_at`): `PAID` + `paid_until` mới. Sai số tiền: `409 PLATFORM_FEE_AMOUNT_MISMATCH` (khoản đó vào hàng đối soát). Tiền cho hoá đơn đã huỷ / hết hạn: 200, hoá đơn giữ nguyên, `review_pending: true`. Ngân hàng lỗi: `503 ERR_PAYMENT_PROVIDER_UNAVAILABLE` |

Hoá đơn: `id, subscription_id, owner_type, owner_id, tier_id, tier_name, period, months, amount, currency, status
(PENDING/PAID/CANCELLED), payment_code, bank_transfer_info { bank_name, account_number, account_name, content },
created_at, expires_at, cancelled_at, cancel_reason (SUPERSEDED/TIER_CHANGED/UNASSIGNED/EXPIRED), paid_at,
period_start, period_end, paid_until, review_pending`. Chuyển khoản với nội dung `40STUDY <payment_code>` (cùng QR +
đối soát MB với đơn hàng và mua xu; `bank_transaction_usages.reference_type = "platform_fee_invoice"`, một giao dịch chỉ
trả được một khoản). Gia hạn: còn hạn thì cộng từ `paid_until` cũ, đã hết hạn thì cộng từ lúc tiền vào (nếu ghi nhận muộn tới mức hạn
mới đã qua thì cộng từ lúc ghi nhận); cộng theo tháng lịch giữ ngày neo (31/01 + 1 tháng = 28/02, rồi 31/03, không trượt về 28).

Vòng đời hoá đơn: hoá đơn chờ trả được trong 30 ngày (`expires_at`); quá hạn thì bị huỷ (`EXPIRED`), tạo lại cùng kỳ
sinh hoá đơn mới theo giá hiện hành. Trả một hoá đơn thì các hoá đơn chờ khác của đăng ký bị huỷ (`SUPERSEDED`); đổi
mức hoặc sửa giá mức huỷ hoá đơn chờ (`TIER_CHANGED`); bỏ áp phí huỷ hoá đơn chờ (`UNASSIGNED`). Hoá đơn đã huỷ không
bao giờ tự cộng hạn: tiền tới theo mã của nó (hoặc sai số tiền, hoặc chủ không còn đăng ký) được ghi vào **hàng đối
soát** và báo các `SYSTEM_ADMIN`; admin chọn cộng hạn hoặc đã hoàn tiền.

**Admin** (quyền `SYSTEM_SETTINGS_MANAGE`):

| Method | Path | Mô tả |
|---|---|---|
| GET | `/api/admin/platform-fee/tiers?target=&active=true` | Danh sách mức + `subscription_count` |
| POST | `/api/admin/platform-fee/tiers` | `{ target, name, scale, description?, monthly_price, quarterly_price, yearly_price, is_active? }`. Giá > 0, tối đa 2 số lẻ; quý < 3 tháng, năm < 4 quý (`400 PLATFORM_FEE_INVALID_PRICES`) |
| PUT | `/api/admin/platform-fee/tiers/:id` | Sửa (không đổi `target` khi đang có người dùng). Đổi giá thì huỷ hoá đơn chờ của mức (đối tác tạo lại theo giá mới) |
| DELETE | `/api/admin/platform-fee/tiers/:id` | Xoá mềm; đang được gán: `409 PLATFORM_FEE_TIER_IN_USE` |
| GET | `/api/admin/platform-fee/owners?type=TEACHER\|ORG&q=` | Tìm giảng viên / tổ chức để gán (tối đa 20) `[{ id, name, email? }]` |
| GET | `/api/admin/platform-fee/subscriptions?owner_type=&state=active\|expiring\|expired&within_days=30&page=&page_size=` | Danh sách đăng ký (`expiring` = còn hạn và hết trong `within_days` ngày) |
| POST | `/api/admin/platform-fee/subscriptions` | `{ owner_type, owner_id, tier_id, period?, paid_until?, force_short_notice? }` gán / đổi mức. Đổi mức thì huỷ hoá đơn chờ. `paid_until` (tương lai) đặt hạn và mở khoá. Hạn gán lần đầu hoặc hạn bị rút ngắn phải cách hiện tại >= 30 ngày, nếu không `400 PLATFORM_FEE_SHORT_NOTICE`, trừ khi gửi `force_short_notice: true`. Ghi nhật ký quản trị `platform_fee.assign` kèm `force_short_notice`. Thông báo gán mức tính luôn là mốc nhắc của hạn đó (không nhắc trùng) |
| DELETE | `/api/admin/platform-fee/subscriptions/:id` | Bỏ áp phí (huỷ hoá đơn chờ, mở khoá). Nhật ký `platform_fee.unassign` |
| GET | `/api/admin/platform-fee/payment-reviews?status=OPEN\|RESOLVED&page=&page_size=` | Hàng đối soát: `{ items[] { id, invoice_id, payment_code, invoice_status, invoice_amount, owner_type, owner_id, owner_name, bank_transaction_id, amount, transaction_at, reason (INVOICE_CANCELLED/AMOUNT_MISMATCH/NO_SUBSCRIPTION/DUPLICATE), status, resolution, note, resolved_by, resolved_at, created_at }, total, page, page_size }` |
| POST | `/api/admin/platform-fee/payment-reviews/:id/resolve` | `{ action: "EXTEND"\|"REFUND", note? }`. `EXTEND` ghi nhận hoá đơn (kể cả đã huỷ; đăng ký đã bỏ rồi gán lại thì cộng vào đăng ký hiện tại) và cộng hạn theo kỳ của hoá đơn. Hoá đơn đã trả bằng khoản khác (kể cả mục `DUPLICATE`): `409 PLATFORM_FEE_INVOICE_ALREADY_PAID`. `REFUND` chỉ đóng mục. Cả hai tiêu thụ giao dịch; giao dịch đã được ghi nhận ở đường khác: `409 PLATFORM_FEE_TXN_USED`, mục vẫn mở. Đã xử lý: `409 PLATFORM_FEE_REVIEW_RESOLVED`. Nhật ký `platform_fee.review_resolve` |
| GET | `/api/admin/platform-fee/invoices?subscription_id=&status=&page=&page_size=` | Hoá đơn |
| POST | `/api/admin/platform-fee/invoices/:id/verify` | Admin đối chiếu hộ |

**Đối chiếu nền** (trong job đối chiếu thanh toán chung `payment_reconcile_sweep` (`PAYMENT_RECONCILE_INTERVAL_MINUTES`), cùng chu kỳ với đơn hàng và nạp xu; không
còn job riêng): huỷ hoá đơn chờ quá hạn trả hơn 1 ngày, rồi đối chiếu ngân hàng mọi hoá
đơn chờ còn hạn, hoá đơn bị huỷ và hoá đơn đã trả trong 7 ngày qua (tối đa 50 lượt tra mỗi lần, xoay vòng theo lần kiểm
gần nhất nên không hoá đơn nào bị bỏ đói). Đối tác không bấm kiểm tra vẫn được ghi nhận và mở khoá; tiền cho hoá đơn đã
huỷ vào hàng đối soát; khoản chuyển thêm theo mã của hoá đơn đã trả (chuyển hai lần) vào hàng đối soát với lý do
`DUPLICATE` để admin hoàn tiền. Sửa giá mức và tạo hoá đơn cùng lúc: hoá đơn chờ việc sửa giá xong rồi lấy giá mới.

**Job `platform_fee_period`** (mỗi giờ, chạy lặp an toàn, duyệt hết theo trang): còn <= 30 ngày thì tạo sẵn hoá đơn cho kỳ của đăng ký; nhắc
hạn ở mốc 30, 7, 1 ngày (mỗi mốc một lần cho mỗi hạn, thông báo `system`, `reference_type = platform_subscription`);
hết hạn thì ghi `LOCKED` và báo khoá một lần. Thông báo tới giảng viên, hoặc tới các `ORG_OWNER` của tổ chức. Trả tiền
thành công báo qua kênh thanh toán chung: sự kiện socket `payment_status` `{ reference_type: "platform_fee_invoice",
reference_id, status: "completed", amount, paid_at }` và thông báo in-app `payment_success` (đúng một lần mỗi hoá đơn).

### Xin phép vắng (Discord #6) + học sinh tự xin phép, cảnh báo nghỉ nhiều (04/12/2026)

Xin phép vắng **một buổi học** (`class_sessions`) của lớp học sinh đang học (`student_classes.status = active`): phụ huynh
đã liên kết xin cho con, hoặc **học sinh tự xin**. Giảng viên lớp duyệt hoặc từ chối. Chỉ xin được **trước giờ bắt đầu**
buổi (ngày + `start_time`, giờ Việt Nam; buổi đã `in_progress`/`completed` cũng coi là đã bắt đầu) — áp dụng cho cả phụ
huynh (trước đây phụ huynh xin được cả buổi đã qua). Duyệt thì điểm danh buổi đó thành `excused` trong cùng transaction,
**chỉ khi** chưa điểm danh hoặc đang `absent`; đã `present`/`late` thì giữ nguyên (đơn vẫn chuyển `approved`). Ghi chú
điểm danh cũ giữ nguyên. Trạng thái đơn: `pending`, `approved`, `rejected`, `cancelled`.

Học sinh tự gửi: phụ huynh đang liên kết **chỉ nhận thông báo** (không duyệt/từ chối/huỷ); không có phụ huynh thì đơn đi
thẳng tới giảng viên. Mỗi bên chỉ huỷ được đơn `pending` **do bên mình gửi**: học sinh huỷ đơn phụ huynh gửi hoặc phụ huynh
huỷ đơn con tự gửi đều `403 ERR_ABSENCE_NOT_REQUESTER`. Lớp đã lưu trữ không nhận đơn mới (`409 ERR_CLASS_ARCHIVED`), vì
giảng viên không duyệt được đơn của lớp lưu trữ.

| Method | Path | Ai | Body / query | Thành công |
|---|---|---|---|---|
| GET | `/api/student/absence-requests/preview` | Học sinh (`active_role` `STUDENT`/`ORG_STUDENT`) | `?session_id=` | `200` |
| POST | `/api/student/absence-requests` | Học sinh | `{ "session_id", "reason", "confirm_warnings": false }` | `201` |
| GET | `/api/student/absence-requests` | Học sinh | `?status=&page=&page_size=` (mọi đơn của mình, cả đơn phụ huynh gửi) | `200` |
| POST | `/api/student/absence-requests/:requestId/cancel` | Học sinh gửi đơn | | `200` |
| GET | `/api/parent/children/:id/absence-requests/preview` | Phụ huynh đã liên kết | `?session_id=` | `200` |
| POST | `/api/parent/children/:id/absence-requests` | Phụ huynh đã liên kết | `{ "session_id": "<uuid>", "reason": "...", "confirm_warnings": false }` (reason bắt buộc, ≤ 1000) | `201` |
| GET | `/api/parent/children/:id/absence-requests` | Phụ huynh đã liên kết | `?status=&page=&page_size=` | `200` |
| POST | `/api/parent/children/:id/absence-requests/:requestId/cancel` | Phụ huynh đã liên kết | | `200` |
| GET | `/api/absence-requests` | Giảng viên | `?class_id=&status=&page=&page_size=`; không có `class_id` = mọi lớp mình được phân công | `200` |
| POST | `/api/absence-requests/:requestId/approve` | Người quản lý lớp | `{ "note": "..." }` tuỳ chọn | `200` |
| POST | `/api/absence-requests/:requestId/reject` | Người quản lý lớp | `{ "note": "..." }` **bắt buộc** (bỏ khoảng trắng, ≤ 1000); thiếu = `400 ERR_VALIDATION` | `200` |

Route `/api/student/...` sai vai đang hoạt động: `403 NOT_STUDENT`.

**Cảnh báo nghỉ nhiều (không bao giờ chặn, chỉ bắt xác nhận).** Thống kê tính **cả buổi đang xin**. Một buổi là "vắng" khi
điểm danh `absent`/`excused` **hoặc** có đơn `pending`/`approved`; mỗi buổi đếm một lần (có cả hai dấu hiệu vẫn là 1). Chỉ
xét buổi chưa huỷ, chưa xoá.

- `MONTHLY_ABSENCES`: ≥ 3 buổi vắng (mọi lớp) trong tháng dương lịch của buổi đang xin.
- `CLASS_ABSENCE_RATE`: số buổi vắng trong lớp ≥ 20% **số buổi của lớp** và ≥ 2 buổi. "Số buổi của lớp" = mọi buổi
  chưa huỷ, chưa xoá của lớp (cả đã qua lẫn sắp tới), không phải chỉ các buổi đã diễn ra.
- `CONSECUTIVE_ABSENCES`: chuỗi buổi vắng liền nhau có chứa buổi đang xin dài ≥ 3. Thứ tự = ngày + giờ bắt đầu trong các
  buổi chưa huỷ của lớp (buổi huỷ không cắt chuỗi).

`preview` trả buổi + thống kê (`data`):

```json
{ "session_id": "uuid", "class_id": "uuid", "class_name": "Toán 9A", "session_number": 7, "session_date": "2027-02-15",
  "start_time": "08:00", "end_time": "09:30",
  "absence_stats": { "month": "2027-02", "month_absences": 3, "class_sessions": 10, "class_absences": 3,
    "class_absence_rate": 0.3, "consecutive_absences": 3,
    "warnings": [ { "code": "MONTHLY_ABSENCES", "message": "Đây sẽ là buổi vắng thứ 3 trong tháng 02/2027." },
                  { "code": "CLASS_ABSENCE_RATE", "message": "Số buổi vắng ở lớp Toán 9A sẽ là 3/10 buổi (30%)." },
                  { "code": "CONSECUTIVE_ABSENCES", "message": "Đây sẽ là 3 buổi vắng liên tiếp ở lớp Toán 9A." } ] } }
```

Gửi đơn khi `warnings` không rỗng mà chưa xác nhận: `409 ERR_ABSENCE_CONFIRM_REQUIRED`, body
`{ code, message, absence_stats }` (không lưu gì). Gửi lại với `confirm_warnings: true` là được. "Chưa xác nhận":

- Route học sinh: `confirm_warnings` thiếu hoặc `false`.
- Route phụ huynh: chỉ khi gửi **rõ** `confirm_warnings: false`. **Thiếu** trường (app mobile phụ huynh bản cũ chưa có
  luồng xác nhận) được coi là đã xác nhận, để bản cũ không bị 409. Client mới luôn gửi trường này (web gửi `false` ở lần
  đầu, `true` sau khi người dùng bấm "Vẫn gửi đơn").

Một đơn (`data`, danh sách là `data.items[]` kèm `total`, `page`, `page_size`; `page_size` tối đa 50). `parent_id` chỉ có
khi phụ huynh gửi (`parent_name` rỗng khi học sinh tự gửi); `requester_*` là người gửi; `absence_stats` như trên, tính cho
buổi của đơn, **chỉ có ở đơn `pending`** (giảng viên dùng khi duyệt; đơn đã xử lý/huỷ không có). Phản hồi của `approve` có
thêm `attendance_updated` (bool): `false` khi điểm danh đã là có mặt/đi muộn/có phép nên giữ nguyên:

```json
{ "id": "uuid", "student_id": "uuid", "student_name": "Nguyễn An", "parent_id": "uuid", "parent_name": "Nguyễn Bình",
  "requester_id": "uuid", "requester_role": "PARENT", "requester_name": "Nguyễn Bình",
  "session_id": "uuid", "class_id": "uuid", "class_name": "Toán 9A", "session_number": 3, "session_date": "2026-12-02",
  "start_time": "08:00", "end_time": "09:30", "reason": "Con bị sốt", "status": "approved",
  "review_note": "Đã nhận", "reviewed_by": "uuid", "reviewed_at": "2026-11-29T10:00:00+07:00", "created_at": "...",
  "absence_stats": { "month": "2026-12", "month_absences": 1, "class_sessions": 12, "class_absences": 1,
    "class_absence_rate": 0.0833, "consecutive_absences": 1, "warnings": [] } }
```

Lỗi: chưa liên kết `403 ERR_CHILD_NOT_LINKED`; buổi không tồn tại hoặc không thuộc lớp học sinh đang học (kể cả lớp đã rời)
`404 ERR_NOT_FOUND`; `session_id` sai dạng `400 ERR_INVALID_ID`; buổi đã bắt đầu/đã qua `422 ERR_SESSION_ALREADY_STARTED`;
buổi đã huỷ `409 ERR_SESSION_CANCELLED` (cả lúc gửi lẫn lúc duyệt: buổi bị huỷ sau khi gửi thì không duyệt được, chỉ từ
chối); đã có đơn chờ duyệt cho học sinh + buổi đó (kể cả do người khác gửi) `409 ERR_ABSENCE_REQUEST_DUPLICATE`; buổi đã
được cho phép `409 ERR_ABSENCE_ALREADY_APPROVED` (hai lỗi này còn được unique partial index trên đơn `pending`/`approved`
chặn ở DB, an toàn khi gửi đồng thời; `preview` cũng trả hai lỗi này); có cảnh báo chưa xác nhận
`409 ERR_ABSENCE_CONFIRM_REQUIRED`; học sinh huỷ đơn do phụ huynh gửi `403 ERR_ABSENCE_NOT_REQUESTER`; huỷ/duyệt đơn đã xử
lý `409 ERR_ABSENCE_REQUEST_NOT_PENDING` (duyệt chuyển trạng thái có điều kiện `status = pending` trong transaction nên hai
người duyệt cùng lúc chỉ một người thắng); `status` lọc sai `400 ERR_INVALID_STATUS`. Duyệt/từ chối dùng đúng quyền ghi
điểm danh buổi: thành viên lớp không quản lý `403 ERR_FORBIDDEN`, người không thấy lớp `404 ERR_NOT_FOUND`, lớp đã lưu trữ
`409 ERR_CLASS_ARCHIVED`.

Thông báo: `absence_request_created` cho giảng viên được phân công vào lớp khi có đơn mới (cả đơn học sinh tự gửi);
`child_absence_requested` (mới) cho phụ huynh đang liên kết khi con tự gửi đơn; `absence_request_approved` /
`absence_request_rejected` cho phụ huynh đang liên kết **và** cho chính học sinh (hai thông báo, câu chữ riêng).
`reference_type = "absence_request"`, `reference_id` = id đơn, `data = { child_id, child_name, session_id, request_id }`.

Lưu ý triển khai `child_absence_requested`: loại này nằm trong CHECK `chk_notifications_notification_type`, được
RunPostMigrations đồng bộ theo `model.NotificationTypes` lúc khởi động. Nếu một backend bản CŨ (chưa có loại này) khởi động
lại trên DB dùng chung, nó đồng bộ CHECK về danh sách cũ (NOT VALID rồi VALIDATE; các dòng `child_absence_requested` đã có
làm VALIDATE thất bại nên constraint giữ trạng thái NOT VALID, backend cũ vẫn chạy). Trong khoảng đó INSERT thông báo
`child_absence_requested` mới bị DB từ chối (backend chỉ ghi log, đơn vẫn lưu) cho tới khi bản mới khởi động lại và đồng bộ
CHECK. Cùng rủi ro với mọi loại thông báo mới trước đây.

Dữ liệu (`absence_requests`): thêm `requester_user_id` (uuid, nullable) và `requester_role` (`PARENT`|`STUDENT`, NOT NULL
DEFAULT `'PARENT'`); `parent_user_id` thành nullable. Migration lúc khởi động chỉ thêm cột/nới ràng buộc: dòng cũ được điền
`requester_user_id = parent_user_id`, `requester_role = 'PARENT'`; thêm CHECK `chk_absence_requests_has_requester`
(`parent_user_id` hoặc `requester_user_id` khác NULL). `requester_user_id` để nullable vì backend bản cũ dùng chung DB vẫn
INSERT không có cột này (role mặc định `PARENT` vẫn đúng; lần khởi động sau tự điền).

### Lịch dạy của giảng viên (Discord: đơn xin nghỉ, trạng thái buổi, buổi từ lịch lặp, quyền điểm danh, giảng viên chính)

Chỉ thêm trường mới, không đổi trường đang dùng.

**Đơn xin nghỉ của giảng viên** (`teacher_leave_requests`): giảng viên xin nghỉ MỘT buổi của lớp mình được phân công (hoặc buổi mình được chỉ định dạy thay), có thể đề xuất người dạy thay. Chỉ thấy/rút đơn của chính mình. Trạng thái `pending`, `approved`, `rejected`, `cancelled`; đơn mới luôn `pending`; duyệt/từ chối xem mục "Duyệt đơn xin nghỉ của giảng viên" (04/12/2026). Một đơn thêm `teacher_name` (người xin nghỉ).

| Method | Path | Body / query | Thành công |
|---|---|---|---|
| GET | `/api/me/leave-requests` | `?status=&page=&page_size=` (page_size tối đa 50) | `200` `data: { items[], total, page, page_size }` |
| POST | `/api/me/leave-requests` | `{ "session_id": "<uuid>", "reason": "...", "substitute_teacher_id": "<uuid>" }` (reason bắt buộc, ≤ 1000; người dạy thay tuỳ chọn) | `201` `data` = đơn |
| GET | `/api/me/leave-requests/:id` | | `200` `data` = đơn |
| POST | `/api/me/leave-requests/:id/cancel` | rút đơn còn `pending` | `200` `data` = đơn |

**Lớp cá nhân tự duyệt (18/12/2026)**: `POST /api/me/leave-requests` cho buổi của lớp cá nhân trả `201` với đơn đã `approved` (`reviewed_by` = chính giảng viên, `review_note` ghi tự duyệt) cùng `session_outcome`, NẾU người xin nghỉ chịu trách nhiệm về buổi: giảng viên chính duy nhất của lớp, hoặc người dạy thay hiện tại của buổi. Trợ giảng thì đơn vẫn `pending` (không tự giao buổi cho ai, kể cả khi đề xuất người dạy thay) và chủ lớp / giảng viên chính duyệt qua `POST /api/leave-requests/:id/approve`. Đơn của lớp tổ chức luôn `pending` chờ người có `ORG_LEAVE_APPROVE`. Nếu bước huỷ buổi lỗi (vd buổi đã bắt đầu, không tìm được khung giờ bù) thì đơn bị rút (`cancelled`) và API trả lỗi.

**Kết quả với buổi khi duyệt (`session_outcome`: có ở phản hồi duyệt `POST /api/leave-requests/:id/approve`, phản hồi tự duyệt, và từ 18/12/2026 ở mọi đơn `approved` trong list/detail của `/api/me/leave-requests` và `/api/leave-requests`; giá trị được suy ra từ trạng thái hiện tại của buổi, không lưu cột riêng: buổi đang `cancelled` -> `session_cancelled`; đơn có người dạy thay -> `substitute_assigned`; còn lại `session_unchanged`. List/detail `/api/me/leave-requests` còn có `makeup_session_date` (YYYY-MM-DD, ngày buổi bù) khi `session_cancelled` và buổi huỷ có buổi bù; `session_cancel` vẫn chỉ có ở phản hồi lúc duyệt)**: `substitute_assigned` (có người dạy thay: buổi giữ, giao người đó); `session_cancelled` (không có người dạy thay và người xin nghỉ là người đang dạy buổi: giảng viên chính duy nhất của lớp khi buổi chưa giao ai, hoặc người dạy thay hiện tại của buổi): buổi bị huỷ (`status = cancelled`, `cancel_reason`), bài dồn sang buổi sau và thêm buổi bù như huỷ buổi thường, kèm `session_cancel` `{ cancelled_session_id, shifted_sessions, makeup_session?, class_end_date? }`; giảng viên lớp, học viên đang học và phụ huynh đã liên kết nhận thông báo "Buổi học đã huỷ"; `session_unchanged` (người xin nghỉ không phải người đang dạy buổi, vd trợ giảng: buổi giữ nguyên). Duyệt không người dạy thay mà buổi đã bắt đầu (không huỷ được): `409 ERR_SESSION_STARTED_NEEDS_SUBSTITUTE`, đơn vẫn `pending` (chọn người dạy thay hoặc từ chối); mã này khác `ERR_SESSION_ALREADY_ENDED` (buổi đã kết thúc, chỉ còn từ chối). Huỷ buổi lỗi thì đơn được đưa về `pending` và trả lỗi.

Một đơn: `{ id, teacher_id, session_id, class_id, class_name, session_number, session_date (YYYY-MM-DD), start_time, end_time, reason, status, substitute_teacher_id?, substitute_teacher_name?, review_note?, reviewed_by?, reviewed_at?, created_at, updated_at }`.
Lỗi: `400 ERR_VALIDATION` (lý do trống), `400 ERR_INVALID_SUBSTITUTE` (tự đề cử mình, không phải giảng viên, hoặc với lớp tổ chức không phải thành viên tổ chức), `400 ERR_INVALID_STATUS`, `404 ERR_NOT_FOUND` (buổi không thuộc lớp mình dạy, hoặc đơn của người khác), `409 ERR_SESSION_CANCELLED`, `409 ERR_SESSION_ALREADY_ENDED`, `409 ERR_LEAVE_REQUEST_DUPLICATE` (đã có đơn `pending`/`approved` cho buổi, DB chặn kể cả gửi đồng thời), `409 ERR_LEAVE_REQUEST_NOT_PENDING` (rút đơn đã xử lý).

**Trạng thái buổi** suy ra lúc đọc từ giờ Việt Nam, dùng chung cho `GET /classes/:classId/sessions[/:id]`, phản hồi tạo/sửa buổi và các mục buổi của `/me/timetable?sessions_from&sessions_to`: buổi chưa huỷ/chưa hoàn tất thành `in_progress` từ đúng giờ bắt đầu và `completed` từ đúng giờ kết thúc (cột `status` không bị ghi lại). Thêm vào buổi: `student_count` (học viên đang học), `attendance_count` (số người trong đó đã có dòng điểm danh), `attendance_complete` (có học viên và đủ mọi người); cùng ba trường (con trỏ, chỉ khi người gọi là TEACHER) ở mục buổi của timetable.

**Buổi thật từ một ngày của lịch lặp**: `POST /api/classes/:classId/sessions/from-schedule` `{ "schedule_id": "<uuid>", "date": "YYYY-MM-DD" }` (quyền như tạo buổi). Giờ lấy từ lịch, đổi giờ bằng `PUT .../sessions/:id`. `201 { data: buổi, created: true }` khi vừa tạo; gọi lại cùng (lịch, ngày), kể cả đồng thời với from-schedule khác, sinh hàng loạt hay tạo buổi lẻ (cùng một khoá tạo buổi theo lớp), `200 { data: buổi cũ, created: false }`; buổi lẻ chưa gắn lịch ở đúng khung giờ đó được gắn vào lịch thay vì tạo trùng. Buổi mang `schedule_id` + `date` để client ẩn lần dự kiến. Lỗi: `400 SCHEDULE_DATE_MISMATCH` (sai thứ, ngoài hiệu lực, lịch đã tắt), `404` (lịch không thuộc lớp), `409 SESSION_OCCURRENCE_CANCELLED` (ngày đó đã huỷ có chủ ý), `409` trùng giờ như tạo buổi.

**Dạy ngay** (mở phòng live của lớp bằng một cú bấm): `POST /api/classes/:classId/sessions/start-now` với body tuỳ chọn `{ "duration_minutes": 30..240 (mặc định 60), "topic"?: string (<= 200) }`. Quyền như tạo buổi (giảng viên lớp, chủ khoá, người tạo lớp, quản trị tổ chức, admin; lớp phải `active`, chưa lưu trữ, đối tác chưa hết hạn phí sàn). Tạo một BUỔI THẬT: ngày hôm nay (giờ Việt Nam), bắt đầu = bây giờ làm tròn xuống phút, kết thúc = bắt đầu + thời lượng (sát nửa đêm thì cắt ở 23:59; còn dưới 15 phút trong ngày thì `400 ERR_START_NOW_TOO_LATE`), cùng luật trùng giờ với `POST /sessions`; rồi gắn phiên live và mở phòng ngay (cùng đường với job mở phòng buổi học, host theo luật của job: người dạy thay nếu có, không thì giảng viên chính), báo "phòng đã mở" cho giảng viên và học viên của lớp đúng một lần. Lặp lại an toàn: buổi của lớp đang diễn ra bây giờ (kể cả buổi theo lịch) được trả lại và phòng của nó được mở nếu chưa mở, không tạo thêm buổi hay thông báo; bấm đúp hoặc nhiều yêu cầu đồng thời đều ra cùng một buổi. `200 { data: { session_id, class_id, livestream_id, room_name, join_url, date, start_time, end_time, already_running } }`; `join_url` là đường dẫn trang web của phòng (`/rooms/:livestream_id`; trang đó vào phòng bằng `POST /livestream/:id/join`). Lỗi: `400` thời lượng ngoài khoảng, `403/404` không quản lý được lớp, `409 ERR_CLASS_NOT_ACTIVE`, `409 ERR_START_NOW_CLASS_OVERLAP` trùng giờ với buổi hoặc lịch tuần SẮP diễn ra của chính lớp (thử thời lượng ngắn hơn), `409 ERR_START_NOW_TEACHER_OVERLAP` giảng viên đang có buổi dạy khác ở lớp khác trong khung giờ đó (rút ngắn không giúp được; thông báo nêu tên lớp đó chỉ khi người bấm xem được lớp ấy, không thì ghi "một lớp khác"), `409 ERR_CLASS_NO_TEACHER` lớp chưa có giảng viên, `403 PLATFORM_FEE_EXPIRED`, `503 ERR_ROOM_NOT_OPEN` (LiveKit chưa mở được phòng: buổi vẫn được giữ, bấm lại sẽ mở tiếp).

**Quyền điểm danh theo buổi** (`GET/POST /sessions/:sessionId/attendances`, `/bulk`, `PUT /:id`): đọc = giảng viên chính, trợ giảng, người dạy thay đúng buổi đó, admin, chủ/quản trị tổ chức của lớp, người tạo lớp/chủ khoá; ghi = giảng viên chính, người dạy thay của buổi, admin, chủ/quản trị tổ chức của lớp (kể cả bổ sung sau khi buổi kết thúc; ghi trước GIỜ BẮT ĐẦU của buổi, giờ Việt Nam, `422 ERR_SESSION_NOT_STARTED`). Trợ giảng, người tạo lớp và chủ khoá không được phân công chỉ xem. Người không có quan hệ nào `403 ATTENDANCE_READ_FORBIDDEN` (trước đây 404); chỉ có quyền xem mà ghi `403 ATTENDANCE_WRITE_FORBIDDEN`. Chi tiết và danh sách buổi trả thêm `viewer: { teacher_role: primary|assistant|substitute|admin|manager, can_read_attendance, can_mark_attendance }` (`can_mark_attendance=false` khi lớp đã lưu trữ, khớp `409 CLASS_ARCHIVED`; chưa tới giờ bắt đầu vẫn `true` nhưng ghi nhận `422`) để mobile mở màn chỉ xem.

**Người dạy thay**: `class_sessions.substitute_teacher_id` (nullable, trả ở buổi và mục timetable). `/me/timetable` của giảng viên thêm `teacher_role` (`primary|assistant|substitute`, buổi dạy thay luôn là `substitute`) và gồm cả buổi mình dạy thay dù lớp không thuộc `teacher_classes`; người dạy thay mở được chi tiết buổi và đọc/ghi điểm danh đúng buổi đó trong cửa sổ truy cập (bên dưới). Người dạy thay được gán khi duyệt đơn xin nghỉ (`POST /api/leave-requests/:requestId/approve`, 04/12/2026); khi duyệt làm đổi người dạy của buổi, học viên đang học lớp nhận thông báo `session_substitute_changed` và phụ huynh đang liên kết nhận `child_substitute_changed` (`reference_type=class_session`, `reference_id` = id buổi, `data` `{session_id, class_id, substitute_teacher_id}`); mục buổi cụ thể trong `/me/timetable` của học viên có `teacher_name` = tên người dạy thay (không phải giảng viên chính) khi buổi có `substitute_teacher_id`; dữ liệu demo vẫn seed sẵn cho `teacher2@demo.com`.

**Một giảng viên chính mỗi lớp**: `teacher_classes.role = 'primary'` tối đa một dòng mỗi lớp (service kiểm + unique index một phần `uq_teacher_classes_one_primary`; lúc migrate nếu dữ liệu cũ còn lớp có nhiều giảng viên chính thì bỏ qua index và ghi log, không sửa dòng nào). `POST /classes/:id/teachers` không nêu `role`: `primary` nếu lớp chưa có, ngược lại `assistant` (trước đây luôn `primary`). `role: primary` khi lớp đã có: `409 PRIMARY_TEACHER_EXISTS` (lớp cá nhân: `409 PERSONAL_CLASS_ASSISTANT_ONLY`; lớp cá nhân chỉ thêm trợ giảng). Đổi giảng viên chính: `PUT /api/classes/:id/teachers/:teacherId` `{ "role": "primary" }` hoán vai với giảng viên chính cũ trong một transaction (lớp cá nhân `409 PERSONAL_CLASS_ASSISTANT_ONLY`; hạ người chính duy nhất xuống `assistant`, hay gỡ người đó khi lớp còn giảng viên khác: `409 PRIMARY_TEACHER_REQUIRED`). Luồng đơn/duyệt phân công lớp tổ chức chưa có.

**Cửa sổ truy cập của người dạy thay**: mọi quyền cấp qua việc dạy thay chỉ có hiệu lực từ 24 giờ trước giờ bắt đầu tới 48 giờ sau giờ kết thúc của buổi mình dạy (giờ Việt Nam; hằng số `substituteAccessLead`/`substituteAccessGrace`), buổi đã huỷ không cấp gì; ngoài cửa sổ họ như người ngoài (404 ở lớp, `403 ATTENDANCE_READ_FORBIDDEN` ở điểm danh). Trong cửa sổ họ mở được chi tiết buổi, đọc/ghi điểm danh buổi đó, `GET /classes/:id` của lớp ở chế độ chỉ đọc (`can_manage=false`) và phòng livestream gắn với buổi (vào bằng vai `teacher`). Với phiên live gắn với buổi của mình họ có quyền điều hành như host RIÊNG phiên đó: `POST /livestream/:id/start` (chỉ từ 15 phút trước giờ hẹn, sớm hơn `409`), kết thúc, mute/kick, khoá bảng, duyệt chia sẻ màn hình, kiểm duyệt chat, token phòng có quyền quản trị; không sửa/xoá phiên, không quản trị lớp, không đụng phiên khác của lớp. Họ không được thêm vào `teacher_classes`. Người dạy thay được chỉ định khi duyệt đơn xin nghỉ (mục "Duyệt đơn xin nghỉ của giảng viên", 04/12/2026).

**Trạng thái buổi cho phụ huynh**: lịch sắp tới và danh sách buổi của con dùng cùng trạng thái tính từ giờ như giảng viên (buổi hôm nay đã qua giờ kết thúc không còn nằm trong lịch sắp tới).

### Lịch lớp theo khung chương trình (đề xuất, xác nhận, huỷ buổi dồn bài)

- **Đề xuất lịch** `POST /api/schedule-proposals` (không lưu gì): `{ "class_id"?: uuid, "course_id"?: uuid, "start_date": "YYYY-MM-DD", "slots": [{ "day_of_week": 0..6 (0 = Chủ nhật), "start_time": "HH:MM", "end_time": "HH:MM", "room"?: string }], "lessons_per_session"?: 1 }` (chỉ hỗ trợ 1: mỗi buổi lưu một bài; gửi >1 thì `400 LESSONS_PER_SESSION_UNSUPPORTED`). Gửi đúng một trong `class_id` (lớp đã có; quyền người quản lý lớp) hoặc `course_id` (đang tạo lớp; chủ khoá hoặc admin). Bài của khoá xếp theo `display_order` của chương rồi của bài; số buổi = số bài; buổi N dạy bài N; các buổi xếp theo lịch tuần kể từ `start_date` (gồm cả ngày đó); không trừ ngày lễ. `200 { data: { course_id, class_id?, start_date, end_date, lesson_count, lessons_per_session, session_count, slots[], sessions: [{ session_number, date, day_of_week, start_time, end_time, room?, lesson_id, lesson_title, section_id, lessons: [{ id, title, section_id, section_title }], conflict }] } }`. `conflict`: trùng giờ một buổi chưa huỷ (của lớp chưa xoá) của lớp hoặc của giảng viên lớp khi gửi `class_id`; của chính người gọi (người sẽ tạo và dạy lớp) khi gửi `course_id`. Lỗi: `400 SCHEDULE_PROPOSAL_TARGET` (gửi cả hai hoặc không gửi id nào), `400 SCHEDULE_DATE_IN_PAST` (trước hôm nay giờ Việt Nam), `400 WEEKLY_SLOTS_OVERLAP` (hai khung cùng thứ giao nhau), `400 INVALID_DAY_OF_WEEK`, `400` giờ kết thúc không sau giờ bắt đầu, `400 Validation failed` (thiếu `slots`, quá 14 khung), `403` không phải chủ khoá / không quản lý lớp, `404` lớp không xem được, `422 COURSE_NOT_COHORT` (khoá tự học không có lớp), `422 COURSE_HAS_NO_LESSONS`, `422 CLASS_WITHOUT_COURSE`.
- **Xác nhận lịch** `POST /api/classes/:classId/schedule-plan` (người quản lý lớp: giảng viên lớp, chủ khoá, người tạo lớp, admin): `{ "start_date", "slots": [...như trên], "sessions": [{ "date", "start_time", "end_time", "lesson_id"?: uuid, "room"?: string }] (1..500) }`, thường là `sessions` của bản đề xuất mà giảng viên đã sửa ngày, giờ hoặc bài. Trong MỘT transaction (dưới khoá tạo buổi của lớp): tạo lịch tuần từ `slots` với `materialized: true` (mọi buổi đã sinh sẵn: thời khoá biểu `GET /me/timetable?sessions_from&sessions_to` báo mọi ngày lặp không có buổi chưa huỷ của lịch đó, như buổi đã dời ngày/giờ hay khung bị bỏ qua khi tìm buổi bù, trong `cancelled_occurrences`, nên lịch không vẽ buổi "ma"; buổi kế tiếp của lớp cũng không suy từ lịch này) (`effective_from = start_date`, `effective_until` = ngày buổi cuối), tạo các buổi theo thứ tự thời gian với `session_number` 1..N, buổi đúng thứ + giờ của một khung thì mang `schedule_id` của khung đó, gắn `lesson_id`/`section_id`; đặt `start_date`/`end_date` của lớp theo buổi đầu/cuối. Bất kỳ lỗi nào thì không lưu gì. `201 { data: { class_id, start_date, end_date, session_count, schedules: [lịch tuần], sessions: [buổi] } }`. Lỗi của một buổi có thêm `index` (vị trí trong `sessions[]` của request) để client tô đúng dòng: `409 SESSION_OVERLAP` (trùng giờ với buổi của lớp, của giảng viên lớp, hoặc hai buổi trong chính bản xác nhận), `400 LESSON_NOT_IN_COURSE` (bài không thuộc khoá của lớp), `400 DUPLICATE_SESSION_LESSON` (một bài gắn hai buổi), `400 SCHEDULE_DATE_IN_PAST` (buổi trước lúc này theo giờ Việt Nam, kể cả hôm nay đã qua giờ bắt đầu, hoặc trước `start_date`), `400 SESSION_TIME_ORDER`, `400 INVALID_DATE`. Lỗi khác: `409 CLASS_SCHEDULE_EXISTS` (lớp đã có lịch tuần đang hoạt động còn hiệu lực từ hôm nay, lịch đã hết hạn không tính, hoặc buổi chưa huỷ từ hôm nay), `422 COURSE_NOT_COHORT`, `403`/`404` như các route ghi khác của lớp, `409 CLASS_ARCHIVED`.
- **Buổi gắn bài**: `class_sessions.lesson_id`, `class_sessions.section_id` (null được, khoá ngoại tới `lessons`/`sections`, `ON DELETE SET NULL`), `class_sessions.makeup_for_session_id` (buổi bù cho buổi đã huỷ đó), `class_schedules.materialized`. `GET /api/classes/:classId/sessions[/:id]`, phản hồi tạo/sửa buổi: thêm `lesson_id`, `lesson_title`, `section_id` (theo chương hiện tại của bài), `makeup_for_session_id` (không có khi trống). Lịch tuần trả thêm `materialized`. `POST /api/classes/:classId/schedules` (tạo lịch tuần tay) chạy dưới cùng khoá của lớp với "Xác nhận lịch".
- **Huỷ buổi có bài** (`DELETE /api/classes/:classId/sessions/:id` hoặc `PUT` với `status: "cancelled"`, cùng luật R4): trong một transaction dưới khoá của lớp, buổi được đọc lại `FOR UPDATE` (đã huỷ, do huỷ đồng thời hay bấm hai lần, thì không làm gì thêm) và chỉ các cột đổi được ghi. Bài của buổi huỷ và của các buổi có bài phía sau lùi sang buổi có bài kế tiếp; buổi huỷ không giữ bài (`lesson_id` null); bài cuối sang một **buổi bù** thêm ở cuối lịch: khung giờ tuần đầu tiên còn trống, không trước lúc này (giờ Việt Nam), sau buổi chưa huỷ muộn nhất, không trùng buổi của lớp hay của giảng viên lớp và không rơi vào khung đã huỷ có chủ ý (buổi huỷ của lịch đó, hoặc buổi huỷ bất kỳ của lớp giao giờ cùng ngày); lớp không có lịch tuần thì cùng thứ, cùng giờ với buổi cuối ở các tuần sau. Buổi bù có `notes` "Buổi bù cho buổi N ngày dd/mm/yyyy"; `end_date` của lớp và `effective_until` của lịch tuần lùi tới ngày buổi bù. Sau khi lưu: thông báo in-app `lesson_reminder` "Buổi học đã huỷ" cho giảng viên lớp và giảng viên dạy thay của buổi huỷ và các buổi nhận bài mới (`reference_type: "teacher_schedule"`), học viên đang học (`reference_type: "student_schedule"`), và phụ huynh đã liên kết (status active) của học viên (`reference_type: "child_schedule"`, `reference_id` = id học viên), trừ người vừa huỷ. `DELETE` trả thêm `data: { cancelled_session_id, shifted_sessions, makeup_session?, class_end_date? }`; body `{ "cancel_reason" }` không bắt buộc (DELETE không body, không Content-Type được nhận; trước đây trả `400 Invalid request body`). Không tìm được khung trống trong 6 tháng: `409 MAKEUP_SLOT_NOT_FOUND`, buổi chưa bị huỷ. Huỷ buổi không gắn bài: như cũ (không dồn, không buổi bù). Sau khi lưu, phòng live theo buổi được đồng bộ cho buổi huỷ (đóng phòng), các buổi nhận bài mới và buổi bù. Huỷ lại buổi đã huỷ (kể cả buổi đã qua giờ) trả `200` và không dồn bài lần nữa. Mở lại (`PUT status` khác `cancelled`) buổi đã huỷ có buổi bù: `409 SESSION_LESSONS_SHIFTED` (bài đã lùi sang buổi khác; thêm buổi mới thay vì mở lại).

### QA5 contract notes (backend-qa5)

- **C1** `GET /api/assignments?session_id=` và `GET /api/classes/:classId/assignments`: mỗi bài có `my_submission: null | { id, status, score, max_score, submitted_at }` (bài nộp mới nhất của người gọi). `status` = `graded` khi đã có điểm (`score`/`max_score` là số), `submitted` khi đã nộp mà chưa chấm (`score`/`max_score` null). Riêng `GET /api/classes/:classId/assignments` với người quản lý lớp: mỗi bài thêm `student_count` (học viên đang học), `submitted_count` (học viên đang học đã nộp), `needs_grading_count` (đã nộp mà chưa có điểm của bài trong sổ điểm lớp); học viên không nhận ba trường này. Ba số chỉ tính học viên ĐANG học lớp, nên có thể nhỏ hơn số dòng "Chưa chấm" ở màn chấm bài (màn đó liệt kê mọi người đã nộp, kể cả người đã nghỉ lớp hoặc tài khoản giảng viên nộp thử).
- **C2** `POST /api/orders` → `409 ERR_PAYMENT_VERIFYING` kèm `retry_after_at` (RFC3339) khi chỉ có đơn đã huỷ chặn mua lại: hết chặn 30 phút sau lúc huỷ. Đơn `processing` đang đối chiếu không có `retry_after_at`.
- **C3** `GET /api/parent/children/:id/attendance`: `stats` tính trên toàn bộ bản ghi của con; `records` vẫn phân trang (`total`, `page`, `page_size`).
- `GET /api/parent/children/:id/schedule`: `upcoming_sessions` sắp theo ngày + giờ, tối đa 20. `GET /api/parent/children/:id/assignments`: `stats` thêm `pending_review` (bài nộp tốt nhất còn `pending`) và `needs_retry` (đã nộp chưa đạt); `pending_review + needs_retry = in_progress`.
- **C4** Dòng nhật ký admin: `metadata.target_name` (tên đối tượng, kể cả đã xoá) với user, course, contest, voucher, category, tag, system_role, org_role, permission, organization, order, report. Loại chưa có tên (withdrawal, setting, broadcast) không có khoá này.
- **C5** `POST /api/classes/:id/schedules`, `PUT .../:scheduleId`: lịch tuần trùng thứ + giờ + khoảng hiệu lực với lịch tuần đang hoạt động của lớp active khác mà giảng viên của lớp cũng dạy thì bị chặn: `409 { code: "SCHEDULE_TEACHER_OVERLAP", message, conflicts: [{ class_id, class_name, weekday, start_time, end_time }] }`, không lưu gì. Phản hồi thành công vẫn có `data.warnings` (và bản sao `warnings` ở cấp ngoài) luôn là mảng rỗng, giữ để client cũ không vỡ.
- **Sửa/xoá lịch tuần lan sang buổi** `PUT`/`DELETE .../schedules/:scheduleId`: các buổi sinh từ lịch (`schedule_id`) còn `scheduled`, chưa tới giờ bắt đầu, chưa điểm danh, không phải buổi bù và vẫn đúng thứ/giờ của luật cũ (chưa sửa riêng) được dời sang thứ/giờ mới trong cùng tuần (giữ nguyên số buổi, bài, giảng viên dạy thay); buổi có ngày mới ngoài `effective_from`..`effective_until` (hoặc lịch bị xoá) bị xoá mềm; tuần mới được luật phủ tới (vd. kéo `effective_from` về trước) giữa buổi đầu và buổi cuối đã sinh thì sinh thêm buổi. Tất cả trong một transaction; buổi dời/sinh trùng giờ (lớp, giảng viên, phòng) thì `409 { code: "SCHEDULE_CHANGE_CONFLICT", message, conflict_dates: ["YYYY-MM-DD"] }` và không gì đổi. Chỉ đổi `room` không đụng buổi. Tắt lịch (`is_active=false`) không đụng buổi đã sinh. Giảng viên, giảng viên dạy thay, học viên và phụ huynh nhận thông báo "Lịch học đã thay đổi".

### QA5 round 2 contract notes (backend-r2)

- **R1** `GET /api/quizzes/:id/attempts/:attemptId` (và `.../progress`) trên attempt **đã nộp**: `answers[]` có MỌI câu của đề theo `display_order`, kể cả câu bỏ trống. Câu bỏ trống cùng dạng với câu đã trả lời: `id` = `00000000-0000-0000-0000-000000000000`, `selected_answer_ids: []`, `is_correct: false`, `points_earned: 0`, kèm `correct_answer_ids` và `explanation`. Chưa nộp thì không đổi (không lộ đáp án).
- **R2** `GET /api/me/attendances`: mỗi dòng thêm `class_name` (tên lớp), `class_id` (id lớp, dùng để lọc theo lớp vì tên lớp không duy nhất) và `session_title` (chủ đề buổi, không có chủ đề thì `"Buổi N"`). Ba trường này chỉ có ở endpoint này. Lọc buổi live theo lớp: `GET /api/livestream?class_id=` (chỉ thu hẹp trong các buổi người gọi vốn thấy).
- **R3** Mỗi mục `entries` của timetable (`/api/me/timetable`, `/api/classes/:id/timetable`, timetable của con phụ huynh) thêm `teacher_name`: tên hiển thị của giảng viên chính của lớp (vai trò `primary`, người được gán sớm nhất nếu có nhiều). Lớp không có giảng viên chính thì vắng trường.
- **R3b** Mỗi mục `entries` của timetable (`/api/me/timetable` gồm lịch lặp, buổi cụ thể và buổi dạy thay; `/api/classes/:id/timetable`; timetable của con phụ huynh, gồm buổi live) luôn có `class_name` (tên lớp) và thêm `course_name` khi lớp gắn một khoá còn sống (không có thì vắng). Lớp đã xoá mềm không còn xuất hiện trong timetable (trước đây lịch/buổi của nó lọt vào với `class_name` rỗng), kể cả mục đọc từ cache lặp tuần 15 phút theo người dùng được ghi trước khi lớp bị xoá. Cache lặp tuần này (`timetable:user:<id>[:personal|:org:<orgID>]`) được xoá ngay khi thêm/gỡ học viên khỏi lớp, gán/gỡ giảng viên và tạo/sửa/xoá lịch lặp của lớp, nên lịch tuần đổi ngay thay vì tới 15 phút. Người dạy thay không nằm trong cache nên đổi người dạy thay không cần xoá. Lớp đã lưu trữ (`archived`) vẫn hiện.
- **Phòng live tự động cho buổi học theo lịch.** Job nền quét mỗi 30 giây (an toàn khi chạy nhiều instance):
  - **T-15** (từ 15 phút trước giờ bắt đầu tới giờ kết thúc) với buổi `scheduled`/`in_progress` của lớp `active`: tạo một phiên live cho buổi (host = người dạy thay của buổi nếu có, không thì giảng viên chính của lớp; tiêu đề "Buổi N: chủ đề"; `scheduled_at`/`scheduled_end_at` = giờ buổi), gắn vào `class_sessions.livestream_session_id`, mở phòng LiveKit. Mỗi buổi tối đa một phiên (tạo dưới khoá hàng của buổi); buổi đã có phiên gắn tay giữ phiên đó; lớp đã có phiên live tạo tay (chưa gắn buổi nào) trùng giờ buổi thì gắn và mở phiên đó (giờ và host của phiên đổi theo buổi), không tạo phòng thứ hai; không nhận phiên của lớp khác hay phiên đã gắn buổi khác. LiveKit không tới được: phiên giữ `scheduled`, lượt quét sau thử lại.
  - Phòng mở xong: thông báo in-app loại mới `live_room_opened` ("Phòng học đã mở", `reference_type = livestream`, `reference_id` = id phiên, web mở `/rooms/:id`) cho giảng viên của lớp, host và học viên đang học lớp (không gửi phụ huynh), tối đa một lần mỗi người cho mỗi phòng (người chưa nhận thì lượt sau gửi nốt; người dùng xoá thông báo thì không gửi lại, dấu đã báo lưu ở bảng `live_room_opened_receipts`). Nhắc lịch của buổi đi qua buổi (`class_session`), không nhắc lần hai qua phiên đã gắn: người đã thật sự nhận "Phòng học đã mở" của buổi không nhận thêm nhắc "Lớp học bắt đầu sau 15 phút" (phòng chưa mở được thì vẫn nhắc), vẫn nhận "Đến giờ vào học" lúc T-0 (người dạy thay nhận như giảng viên); phụ huynh vẫn nhận cả T-15 và T-0.
  - **Hết giờ + 15 phút**: phiên còn `scheduled`/`live` được đóng (dừng ghi hình đang chạy, xoá phòng LiveKit, dọn Redis, `status = ended`). Host còn trong phòng thì hoãn đóng từng bước 5 phút, tối đa tới hết giờ + 60 phút rồi đóng hẳn. Buổi chuyển `completed` chỉ khi phòng đã thật sự mở (buổi đã huỷ giữ nguyên; phòng chưa từng mở được thì buổi giữ trạng thái như buổi không phòng).
  - **Dời/huỷ buổi** (`PUT` / `DELETE` buổi học) khi buổi đã có phòng (chỉ khi đổi ngày/giờ/trạng thái; sửa ghi chú, chủ đề thì không đụng phòng, và chỉ ghi đúng các cột được sửa nên không xoá phòng đã gắn): dời mà giờ mới vẫn trong khung mở thì phòng dời theo; dời ra ngoài khung thì phòng cũ đóng (`ended`) + bỏ gắn, job tạo phòng mới lúc T-15 của giờ mới; huỷ buổi thì phòng đóng (`ended`), không gửi thêm thông báo nào; phòng đã đóng mà buổi vừa mở lại sau huỷ hoặc thật sự dời giờ (chưa hết giờ) thì bỏ gắn để job tạo phòng mới; buổi chốt `completed` hay sửa trạng thái khác giữ phòng đã đóng (còn trỏ tới bản ghi).
  - Phiên live tạo tay cũng tự mở lúc **T-15** (trước là T-5); học viên vào phòng chưa live từ **15 phút** trước giờ hẹn (trước là 10).
- Mục **buổi cụ thể** của `GET /api/me/timetable?sessions_from=&sessions_to=` thêm `livestream_session_id` (phiên live gắn với buổi) và `livestream_status` (trạng thái hiệu lực của phiên: `scheduled` | `live` | `ended` | `cancelled`). Buổi chưa có phiên (hoặc phiên đã xoá) và mục lịch lặp: cả hai vắng.
- Mục **buổi cụ thể** của thời khoá biểu còn có `notes` (ghi chú của buổi: mô tả, "Địa điểm: ..." giảng viên nhập khi thêm buổi lẻ/buổi bù); vắng khi không có và ở mục lịch lặp.
- Tạo buổi lẻ/buổi bù (`POST /api/classes/:classId/sessions`) và dời buổi (`PUT .../sessions/:id`) còn trả `409` trùng giờ khi giao giờ với một buổi của lịch lặp tuần CHƯA sinh thành buổi (lịch đang bật, chưa "Xác nhận lịch", đúng thứ và trong hiệu lực, ngày đó chưa có buổi của lịch kể cả buổi đã huỷ), cùng phạm vi lớp/giảng viên như buổi đã sinh. Sinh buổi từ chính lịch lặp không bị ảnh hưởng.
- **R4** `DELETE /api/classes/:id/sessions/:sessionId`: buổi đã tới giờ bắt đầu (`date` + `start_time`, giờ Việt Nam) trả `422 { "code": "ERR_SESSION_ALREADY_STARTED", "message": "Buổi học đã bắt đầu hoặc đã diễn ra nên không thể huỷ." }`, buổi không đổi trạng thái.

### QA6 contract notes (backend-qa6)

- **C6** `POST /api/courses/:courseId/enroll`, `POST /api/cart`, `POST /api/orders`, `POST /api/orders/:id/payment-intent`, `POST /api/orders/:id/check-payment`: người gọi có vai **đang chọn** là `PARENT` nhận `403 { "code": "ERR_PARENT_CANNOT_PURCHASE", "message": "Tài khoản phụ huynh không đăng ký hoặc mua khoá học cho chính mình. ..." }`. Hai route thanh toán cũng chặn, nên đơn do phụ huynh tạo trước khi có luật này không thanh toán được bằng vai phụ huynh. Tài khoản vừa là học viên vừa là phụ huynh vẫn mua được khi chọn vai học viên.
- **C7** `POST /api/auth/register` (xác thực OTP đăng ký) khi đăng ký đang chờ đã hết hạn hoặc không còn: `410 { "code": "ERR_REGISTRATION_EXPIRED", "message": "Phiên đăng ký đã hết hạn. Vui lòng đăng ký lại." }` (trước đây `400`), cùng mã với `POST /api/auth/register/resend-otp`. Sai OTP vẫn `400`.
- **C8** Admin xem chi tiết theo id: `GET /api/orders/admin/:id`, `GET /api/users/:id`. Id sai định dạng: `400 { "code": "ERR_INVALID_ID", "message": <tiếng Việt> }`. Id không có `404 { "code": "ERR_NOT_FOUND", "message": <tiếng Việt> }`. Đơn hàng: lỗi khác (DB) trả `500 ERR_INTERNAL` thay vì giả làm 404. `GET /api/contests/manage/:id`: id không có vẫn `404 CONTEST_NOT_FOUND` (như `/participants`, sửa, xoá, vì trang giảng viên trên web map mã này); id sai định dạng nay là `400 ERR_INVALID_ID` (xem C24 của QA8).
- **C9** `POST /api/vouchers`, `PUT /api/vouchers/:id`: trùng mã `409 { "code": "ERR_VOUCHER_CODE_EXISTS" }`, trùng tên `409 { "code": "ERR_VOUCHER_NAME_EXISTS" }` (với `PUT`: đổi tên sang tên của voucher khác; giữ nguyên tên của chính nó không phải trùng). Dữ liệu sai `400 { "code": "ERR_VALIDATION", "message": <câu tiếng Việt nêu trường sai đầu tiên>, "errors": [{ field, tag, message }] }`: số tiền (`discount_amount_money`, `max_discount_money`, `min_purchase_money`) phải là số nguyên đồng và tối đa 9.999.999.999; điểm và lượt dùng (`*_points`, `usage_limit`, `usage_per_user`) phải là số nguyên 0 đến 2.147.483.647 (số lẻ hoặc tràn trả `ERR_VALIDATION` thay vì `ERR_INVALID_REQUEST`); `name` 3 đến 255 ký tự; `discount_percent` lớn hơn 0 và tối đa 100. Thân JSON hỏng không nhận ra trường: `400 ERR_INVALID_REQUEST` (tiếng Việt). Các thông báo của service (ngày bắt đầu/kết thúc, thiếu giá trị giảm) cũng là tiếng Việt.
- **C10** `GET /api/quizzes/:id/attempts/:attemptId` (và `.../progress`): khi quiz có `show_correct_answers = false` và người xem không quản lý quiz (học viên làm bài, phụ huynh): mỗi dòng `answers[]` (kể cả dòng câu bỏ trống của R1) có `correct_answer_ids: null`, `explanation: null`, `is_correct: null` và `points_earned: null` (hai trường sau cũng lộ đáp án đúng của từng câu), và phản hồi có `answers_hidden: true`. Điểm tổng (`score`, `percentage`, `is_passed`) và số câu đúng giữ nguyên. Chủ quiz, giảng viên chủ khoá và admin thấy nguyên. `GET /api/contests/:id/my-result` không đổi: cuộc thi vẫn hiện đáp án sau khi đóng (luật cuộc thi §4.3). `answers_hidden` luôn có trong phản hồi (`false` khi không ẩn).
- **C11** Ngôn ngữ máy chấm không chạy được (ví dụ `dart`) không còn bị chạy ngầm như Python. `POST /api/submissions/run` và `POST /api/submissions/run-custom` với ngôn ngữ đó: `422 { "code": "ERR_LANGUAGE_UNSUPPORTED", "message": "Ngôn ngữ dart chưa hỗ trợ chấm tự động. Bài này được giảng viên chấm thủ công." }`, máy chấm không được gọi. `POST /api/submissions` (nộp bài) với ngôn ngữ đó vẫn `201` và lưu bài ở `verdict: "pending"` chờ giảng viên chấm tay, không bao giờ `runtime_error`. Mọi payload bài tập có `auto_grade: boolean`: `false` khi mọi ngôn ngữ của bài đều máy chấm không chạy được; `true` khi có ít nhất một ngôn ngữ chạy được, hoặc bài trắc nghiệm (`json`) / tự luận (`text`). Ngôn ngữ nộp/chạy phải nằm trong danh sách `language` của bài (không phân biệt hoa thường, bỏ khoảng trắng; `cpp` = `c++`, `python3` = `python`): `POST /api/submissions`, `/run`, `/run-custom` với ngôn ngữ ngoài danh sách trả `400 { "code": "ERR_LANGUAGE_NOT_ALLOWED", "message": "Bài này không cho phép ngôn ngữ <ngôn ngữ>. ..." }`, kiểm TRƯỚC kiểm ngôn ngữ-không-hỗ-trợ và không lưu bài nộp. Bài có danh sách rỗng không giới hạn. `json` / `text` so khớp không phân biệt hoa thường khi chấm.
- `GET /api/me/attendances` (và điểm danh của con phụ huynh): xếp theo ngày buổi học mới nhất trước (rồi giờ bắt đầu, rồi id), không theo lúc ghi điểm danh. Buổi đã xoá mềm vẫn có `session_title` ("Buổi N") và `class_name`. `total` đếm cùng phép JOIN với các dòng của trang.
- `GET /api/certificates/verify/:number`: số chứng chỉ không phân biệt hoa/thường và bỏ khoảng trắng hai đầu; phản hồi trả số gốc đã lưu.
- `PUT /api/classes/:classId/sessions/:id` với `status: "cancelled"`: cùng luật R4 như `DELETE` (buổi đã tới giờ bắt đầu: `422 ERR_SESSION_ALREADY_STARTED`, kiểm theo ngày/giờ đã lưu trước khi áp chỉnh sửa) và ghi `cancelled_at`.
- Dòng nhật ký `withdrawal.*`: `metadata.target_name` = "Yêu cầu rút tiền của <tên giảng viên>" (cập nhật C4: `withdrawal` đã có tên; `setting` và `broadcast` vẫn chưa).
- Mô tả quyền (`/api/permissions`) viết lại bằng tiếng Việt thống nhất ("xoá/khoá", "giảng viên/học viên"); `SYSTEM_SETTINGS_MANAGE` mô tả đúng phạm vi hiện có (phí nền tảng, gói xu, điều chỉnh xu).

### Code judge contract notes (máy chấm code)

- **Giới hạn bộ nhớ: 64..1500 MB** cho bài tập lớp (`memory_limit`, `POST/PUT /api/assignments`), bài tập khoá học (`memory_limit`) và 64..256 MB cho bài code của cuộc thi (`memory_limit_mb`); ngoài khoảng: `400 Validation failed` (field `memory_limit`). 64 MB là mức mọi ngôn ngữ của máy chấm khởi động được (đo trên máy chấm: Kotlin ~42 MB, Java ~30 MB, Node ~23 MB). Dòng cũ dưới 64 MB được chấm với 64 MB.
- **Giới hạn bộ nhớ có hiệu lực.** `memory_limit` của bài được áp thật (cgroup v2 cho mỗi lần chạy, xem `judge/init-cgroups.sh`). Vượt giới hạn: bài tập lớp `verdict: "memory_limit_exceeded"`, bài tập trong bài học và cuộc thi `status: "MEMORY_LIMIT"`, `/submissions/execute` `verdict: "MEMORY_LIMIT"`. `memory_used` / `memory_used_kb` / `memory` là bộ nhớ đỉnh thật (KB).
- **Quá thời gian.** Lần chạy bị dừng vì giới hạn thời gian báo thời gian không nhỏ hơn giới hạn (lấy max của CPU time, wall time và giới hạn CPU), không còn kiểu "20 ms".
- **Output quá lớn** (câu trả lời của Judge0 trên khoảng 4 MB, tức stdout khoảng 3 MB): là lỗi của bài làm, `RUNTIME_ERROR` / `runtime_error` kèm lời nhắn "Chương trình in ra quá nhiều dữ liệu ...", không còn `503 JUDGE_UNAVAILABLE`. Output hiển thị của mỗi test công khai bị cắt ở 16000 byte.
- **Nhiều test quá thời gian** (bài trong bài học, cuộc thi): khi đã có một test quá thời gian và ngân sách 90 s của request không đủ cho test tiếp theo, các test còn lại được tính `TIME_LIMIT` (không chạy) thay vì trả `503 JUDGE_UNAVAILABLE`.
- **`POST /api/submissions`, `/run`, `/run-custom`:** (chỉ bài nộp code; bài tự luận `text` và trắc nghiệm `json` giữ quy tắc cũ) mã nguồn rỗng hoặc toàn khoảng trắng, hoặc dài hơn 60000 byte, `custom_input` dài hơn 16000 byte: `400 { "message": "Validation failed", "errors": [{ "field": "code", ... }] }`, không lưu, không gọi máy chấm (cùng giới hạn với bài học, cuộc thi, execute). Rate limit theo người dùng: nộp 10 lần/phút, chạy thử (`/run` + `/run-custom` chung) 20 lần/phút, vượt thì `429`. Nộp code khi bài nộp code trước của cùng học viên cho cùng bài còn đang chấm (bài `pending` bằng ngôn ngữ máy chấm chạy được, tạo trong khoảng ngân sách chấm của bài): `409 { "code": "JUDGE_BUSY" }`. Nộp code vào bài code chưa có test case (công bố trước khi bắt buộc test): `400 { "code": "ASSIGNMENT_NO_TEST_CASES" }`, không lưu bài nộp. Bài trắc nghiệm nộp muộn: `score` trong `code` (JSON kết quả) đã trừ phạt, bằng cột `score`.
- **Cài đặt nộp muộn của bài tập lớp** (`POST /api/assignments`, `PUT /api/assignments/:id`): `allow_late_submission`, `late_penalty_percent` (0..100), `max_late_days` (0..365, 0 = không giới hạn), `grace_period_minutes` (0..10080). Khi tạo, trường bỏ trống lấy mặc định (10, 3, 15, `false`); giá trị 0 gửi rõ ràng được lưu đúng là 0 (trước đây bị thay bằng mặc định). `PUT` nhận cả bốn trường (bỏ trống = giữ nguyên). Ngoài khoảng: `400 Validation failed`.
- **Hạn nộp bài tập lớp** (`POST /api/submissions`): sau `end_time + grace_period_minutes` mà `allow_late_submission = false`: `409 { "code": "ASSIGNMENT_DEADLINE_PASSED", "message": "Bài tập đã quá hạn nộp." }`. Cho nộp muộn nhưng đã quá `end_time + max_late_days` ngày (`max_late_days = 0` là không giới hạn): `409 { "code": "ASSIGNMENT_LATE_WINDOW_CLOSED" }`. Trong hạn muộn: bài nộp có `is_late: true`, `late_penalty_percent` = số ngày muộn (tính từ `end_time`, ngày bắt đầu tính là một ngày) x `late_penalty_percent` của bài, tối đa 100. Điểm đã trừ phạt được LƯU ở cột `submissions.score` (0..100) khi chấm và mọi nơi đọc nguyên giá trị này: `score` của `GET /api/submissions/:id` và danh sách, `last_submission.score` của `GET /api/assignments/:id/sandbox` (kèm `last_submission.is_late` và `last_submission.late_penalty_percent`), `best_score` của bài tập trong dashboard phụ huynh, bài nộp "tốt nhất" (xếp theo `score`). Bài nộp cũ được tính lại một lần khi migrate. Hạn nộp chỉ ràng buộc học viên: giảng viên quản lý bài và admin nộp sau hạn vẫn được, không bị tính muộn. `/run`, `/run-custom` không bị chặn theo hạn.
- **Bài tập hẹn giờ bắt đầu** (đã công bố, `start_time` ở tương lai, trạng thái `scheduled`): trước `start_time` học viên/phụ huynh vẫn thấy bài trong danh sách (`GET /api/me/assignments`, theo lớp, theo phiên, `GET /api/assignments/:id`, chi tiết bài của con `GET /api/parent/children/:id/assignments/:assignmentId`) với tiêu đề, loại, ngôn ngữ và các mốc giờ, nhưng `description` và `starter_code` rỗng, `test_cases` vắng; `GET /api/assignments/:id/test-cases` trả `data: []`. `GET /api/assignments/:id/sandbox`, `POST /api/submissions`, `/run`, `/run-custom` trả `409 { "code": "ASSIGNMENT_NOT_STARTED" }`, không lưu, không gọi máy chấm. Người quản lý bài (giảng viên, admin, chủ/quản trị tổ chức của lớp) không bị ảnh hưởng. Từ `start_time` trở đi bài mở như bình thường.
- **Bài tập lập trình cần test case.** Bài có ngôn ngữ máy chấm chạy được (không phải `json`/`text`): `POST /api/assignments/:id/publish` khi chưa có test case, `PUT /api/assignments/:id` đổi sang ngôn ngữ lập trình khi đang công bố mà chưa có test, `DELETE /api/assignments/:id/testcases/:tcId` xoá test cuối của bài đang công bố: `400 { "code": "ASSIGNMENT_NO_TEST_CASES" }`. Bài cũ đã công bố không có test: `POST /api/submissions` với ngôn ngữ lập trình trả `400 { "code": "ASSIGNMENT_NO_TEST_CASES" }` và không lưu bài nộp; bài nộp cũ không có test vẫn giữ `pending`, không bao giờ `accepted`.
- **`GET /api/submissions/:id`** trả được cả bài nộp bài tập lớp lẫn bài nộp bài tập trong bài học (trước đây id bài tập khoá học luôn 404). Id không phải của cả hai: 404.
- **`GET /api/exercises/:id`, `GET /api/exercises/:id/testcases`:** chỉ người quản lý bài tập (người tạo, giảng viên chủ khoá, admin) hoặc học viên mở được một bài học có bài tập này (đã ghi danh, hoặc bài học thử) đọc được; người khác `404 { "code": "EXERCISE_NOT_FOUND" }`. `GET /api/exercises` chỉ liệt kê bài tập người gọi quản lý (admin: tất cả). Học viên dùng `GET /api/lessons/:lessonId/exercises/:id`.
- **`pass_percentage` của bài tập trong bài học:** kết quả nộp (`POST /api/lessons/:lessonId/exercises/:id/submit`, `last_submission` của `GET /api/lessons/:lessonId/exercises/:id`) có `pass_percentage` và `is_passed` (`score >= pass_percentage`). `status` vẫn là verdict của máy chấm (đúng một phần vẫn `WRONG_ANSWER`).
- **Nộp lại cùng `request_id`** (bài tập trong bài học): trả lại đúng `tests` của lần chấm đầu (test ẩn chỉ có `number`, `hidden`, `status`), không còn `tests: []`.
- **Kết quả chi tiết bài nộp bài tập lớp** (`GET /api/submissions/:id` trong `data`, `GET /api/submissions/assignment/:assignmentId`, `/my/:assignmentId`): thêm `compile_output` (chuỗi, không bắt buộc): output của trình biên dịch, CHỈ khi `compilation_error`, cắt ở 16000 byte; không bao giờ chứa output lúc chạy (traceback có thể lộ dữ liệu test ẩn; lỗi runtime của test công khai nằm ở `tests[].error`). Thêm `tests` (mảng, không bắt buộc, cùng dạng với `tests` của bài học/cuộc thi): `{ number, hidden, status, input?, output?, expected?, error?, execution_time_ms? }`, `status` theo bộ verdict của bài tập lớp (`accepted`, `wrong_answer`, `compilation_error`, ...); test ẩn chỉ có `number`, `hidden`, `status`, `execution_time_ms`. Lỗi biên dịch chỉ chạy máy chấm một lần, các test sau ghi `compilation_error`. Mỗi phần tử `tests` của bài học/cuộc thi cũng thêm `input` (chỉ test công khai) và `execution_time_ms`.
- **`POST /api/submissions/execute`:** `exit_code` là exit code thật của chương trình (0 khi bị dừng vì quá thời gian hoặc lỗi biên dịch; 137 khi bị dừng vì quá bộ nhớ, tức bị kill bằng SIGKILL). Thêm `status_id` (mã trạng thái Judge0: 3 chạy xong, 5 quá thời gian, 6 lỗi biên dịch, 7..12 lỗi runtime) và `verdict` (`ACCEPTED`, `TIME_LIMIT`, `MEMORY_LIMIT`, `COMPILATION_ERROR`, `RUNTIME_ERROR`). Trước đây `exit_code` mang mã trạng thái Judge0.


### QA7 contract notes (backend-qa7)

- **C12** `POST /api/sections/:section_id/lessons`, `PUT /api/lessons/:id`: `duration_minutes` là số phút **nguyên** từ 0 đến 1440 (bỏ trống = không đổi/mặc định). Âm, quá 1440, số lẻ (`2.5`), chữ hoặc tràn kiểu số trả `400 { "code": "ERR_VALIDATION", "message": "Thời lượng bài học phải là số phút nguyên từ 0 đến 1440.", "errors": [{ field: "duration_minutes", tag, message }] }`; không có bài nào được ghi.
- **C13** `POST /api/courses`, `PUT /api/courses/:id`: `price` và `discount_price` là **số nguyên đồng VND** từ 0 đến 1.000.000.000. Số lẻ hoặc ngoài khoảng: `400 { "code": "ERR_VALIDATION", "message": "Giá bán phải ... / Giá khuyến mãi phải ...", "errors": [...] }`, kiểm TRƯỚC khi chạm DB (giá khổng lồ không còn gây `numeric field overflow`). Số mũ khổng lồ (`1e20000000`, `1e-20000000`) bị chặn ngay: số mũ dương > 9 trả lỗi "Giá bán phải từ 0 đến 1.000.000.000 đ.", số mũ âm sâu hơn 30 chữ số thập phân trả lỗi "phải là số nguyên đồng"; kiểm TRƯỚC mọi phép so sánh nên không tốn CPU (cùng biên ở tầng service cho `discount_price` so với `price`). Handler khoá học (`course_handler.go`), bài học (mọi thao tác), vai trò hệ thống (mọi thao tác, kể cả quyền của vai trò), bài tập (`assignment_handler.go`) và `/api/me/assignments`, `/api/parent/children/:id/*` không bao giờ đưa `err.Error()` vào body: lỗi nghiệp vụ đã biết giữ nguyên status và câu tiếng Việt (`{ "message", "code"? }`), lỗi không xác định (DB, ...) là `500 { "code": "ERR_INTERNAL", "message": "Đã có lỗi xảy ra, vui lòng thử lại" }` (chi tiết chỉ ở log server), kể cả chỗ trước đây giả làm `400`/`404` (`GET /api/lessons/:id`, reorder bài học, các thao tác vai trò hệ thống). Id sai định dạng ở bài học/chương/vai trò là `400 { "code": "ERR_INVALID_ID", "message": <tiếng Việt> }`; body JSON sai kiểu là `400 { "code": "ERR_INVALID_REQUEST", ... }`. Cùng biên số mũ áp cho các trường decimal khác của body: `platform_fee_percent` (`PUT /api/admin/settings/platform-fee`, ngoài 0..100 hoặc số mũ khổng lồ: `400 invalid_percent`), `certificate_min_percentage` của cuộc thi (`400` lỗi trường) và `amount` của `POST /api/wallet/teacher/withdrawals` (`400 invalid_amount`); trường tiền voucher là số thực nên `1e20000000` bị `400` ngay từ bước đọc JSON. Mọi lỗi "không tìm thấy" (`apperr.NotFound`) kèm `"code": "ERR_NOT_FOUND"`. Bài tập vẫn trả `{"error": "invalid id"}` cho id sai (web nhận ra chuỗi này). `RespondServiceError` luôn kèm `"code": "ERR_INTERNAL"` ở nhánh 500. `PUT/DELETE /api/courses/:id` với khoá không có: `404` (trước là `400`); id sai định dạng `400 ERR_INVALID_ID`.
- **C14** `POST /api/system-roles`, `PUT /api/system-roles/:id`: tên trùng vai đã có (kể cả vai đã xoá mềm, unique index vẫn giữ chỗ) hoặc trùng tên vai dựng sẵn (`SYSTEM_ADMIN`, `ORG_OWNER`, `TEACHER`, `TEACHER_APPLICANT`, `STUDENT`, `PARENT`, không phân biệt hoa thường, bỏ khoảng trắng hai đầu) trả `409 { "code": "ERR_ROLE_NAME_EXISTS", "message": "Tên vai trò đã tồn tại ..." }`. Tên vai tự tạo duy nhất **không phân biệt hoa thường** (`Moderator` và `moderator` là một, kể cả vai đã xoá mềm); service kiểm trước khi ghi, và unique index `uq_system_roles_name_ci` trên `lower(name)` (post-migration, phủ cả vai đã xoá mềm) đóng khe hai request đồng thời khác hoa/thường: request thua cũng nhận `409 ERR_ROLE_NAME_EXISTS`. Khi nâng cấp DB cũ đang có hai vai trùng tên không phân biệt hoa thường, post-migration DỪNG với lỗi nêu tên + id từng dòng và API không khởi động; không dòng nào bị tự xoá hay đổi tên, người vận hành xử lý tay rồi khởi động lại. `PUT` giữ nguyên tên (kể cả đổi hoa/thường tên của chính vai đó) không phải trùng. Vai không có: `404 ERR_NOT_FOUND` (cả `DELETE`, `restore` và các thao tác quyền, trước là `400`); quyền không tồn tại `400`; thêm quyền đã có `409`.
- **C15** `GET /api/me/attendances`: mỗi dòng thêm `session_start_time` (RFC3339, giờ bắt đầu theo lịch của buổi ở múi giờ Việt Nam, ví dụ `2026-11-10T19:30:00+07:00`). Là mốc "buổi học diễn ra lúc nào", không phải lúc giáo viên ghi điểm danh (`created_at`) hay giờ vào lớp (`check_in_time`). Chỉ có ở endpoint này; vắng khi dữ liệu giờ của buổi hỏng.
- **C16** `GET /api/me/assignments?page=&page_size=` (đăng nhập; `page_size` 1-100, mặc định 20; thiếu hoặc nhỏ hơn 1 về 20, **lớn hơn 100 bị kẹp về 100**): MỌI bài tập **đã công bố** học viên thấy được: bài của các lớp đang học (`student_classes.status` active/rỗng) và bài của các phiên livestream thuộc các lớp đó, trừ phiên mà người gọi đã bị đuổi. Lớp đã rời/hoàn thành, lớp không tham gia, bản nháp không bao giờ xuất hiện. Cùng envelope `{ data, total, page, page_size }` và cùng dạng phần tử (kèm `my_submission`) với `GET /api/assignments?session_id=`; xếp mới nhất trước, `id` làm tie-breaker nên phân trang không lặp/sót.
- **C17** `GET /api/parent/children/:id/{overview,courses,grades,schedule,timetable,attendance,assignments}` đều trả `{ "code", "message" }` tiếng Việt: id sai định dạng `400 ERR_INVALID_ID`; chưa liên kết hoặc liên kết chưa kích hoạt `403 ERR_CHILD_NOT_LINKED`; liên kết hoạt động nhưng phụ huynh bị tắt quyền xem mục đó `403 ERR_CHILD_PERMISSION_DENIED`; học sinh không còn `404 ERR_NOT_FOUND` (mã này nay có ở mọi `404` của khoá học, chương, bài học, học sinh); mọi lỗi khác (DB, ...) `500 ERR_INTERNAL` chung, không lộ lỗi nội bộ. Chưa đăng nhập `401 ERR_UNAUTHORIZED`.
- **A03** `POST /api/vouchers`, `PUT /api/vouchers/:id`: `name` được cắt khoảng trắng hai đầu TRƯỚC khi kiểm: toàn khoảng trắng hoặc ngắn hơn 3 ký tự sau khi cắt trả `400 ERR_VALIDATION` ("Vui lòng nhập tên voucher." / "Tên voucher phải có từ 3 đến 255 ký tự."); tên lưu là tên đã cắt.
- **A09** Mọi `message` của `/api/vouchers*` là tiếng Việt: id sai `400 { "code": "ERR_INVALID_ID", "message": "ID voucher không hợp lệ." }`, không có `404 { "code": "ERR_NOT_FOUND", "message": "Không tìm thấy voucher." }` (cả `DELETE`, `restore`, `activate`, `deactivate` với voucher không có: `404`, trước là `400` kèm chữ tiếng Anh của tầng DB). Lỗi không xác định (DB, ...) của mọi thao tác voucher là `500 { "code": "ERR_INTERNAL", "message": <câu chung tiếng Việt của thao tác> }`, không lộ `err.Error()` (trước đây thao tác ghi trả `400` kèm `ERR_CREATE_VOUCHER`, `ERR_DELETE_VOUCHER`, ...); `GET /api/vouchers/:id` và tra theo mã cũng chỉ trả `404` khi voucher thật sự không có, lỗi DB là `500`. Lỗi nghiệp vụ của service (ngày bắt đầu/kết thúc, thiếu giá trị giảm) vẫn hiện nguyên văn với status và `code` riêng của nó (lỗi chưa có `code` mang `code` của thao tác, vd `ERR_UPDATE_VOUCHER`). `POST /api/vouchers/:id/restore` khôi phục được voucher đã xoá mềm (trước đây luôn `404`); voucher không có hoặc chưa bị xoá: `404 ERR_NOT_FOUND`.

### QA8 contract notes (backend-qa8)

- **C18** Mọi endpoint nhận email (`POST /api/auth/register/request`, `/register`, `/register/resend-otp`, `/login`, quên/đặt lại mật khẩu, lời mời phụ huynh, liên kết OAuth theo email) chuẩn hoá email (cắt khoảng trắng + chữ thường) TRƯỚC khi tra cứu hoặc lưu: đăng nhập bằng `Parent1@Demo.com` vào tài khoản `parent1@demo.com` thành công; đăng ký lại bằng email khác hoa/thường của tài khoản đã có trả "email already registered" như trước; khoá OTP đăng ký (`register:otp:{email}`), muối OTP và email lưu đều là chữ thường. Tra cứu theo `lower(email)`. Khi khởi động API tạo unique index `uq_users_email_ci` trên `lower(users.email)` (cùng mẫu `uq_system_roles_name_ci`): nếu DB còn email trùng khác hoa/thường thì API **dừng khởi động** với lỗi liệt kê email và id từng dòng, KHÔNG tự đổi hay xoá dòng nào (người vận hành đổi email các dòng thừa rồi khởi động lại; DB QA hiện 0 trùng).
- **C19** `POST /api/auth/register/request`, `POST /api/auth/register` (bước OTP, kiểm lại vì hai người có thể xin OTP cùng tên) và `PUT /api/auth/me`: `user_name` đã có tài khoản khác dùng (không phân biệt hoa/thường, kể cả tài khoản đã khoá) hoặc nằm trong tên dành riêng (`admin`, `root`, `support`, `fortex`, `40study`) trả `409 { "code": "ERR_USERNAME_EXISTS", "message": "Tên đăng nhập đã được dùng. Vui lòng chọn tên khác." }` (tên dành riêng: "Tên đăng nhập này được dành riêng. Vui lòng chọn tên khác."). Giữ nguyên hoặc đổi hoa/thường tên của CHÍNH mình luôn qua (kể cả tài khoản seed đang mang tên dành riêng); tái kích hoạt tài khoản đã xoá giữ được tên cũ của nó. Chưa có unique index trên `lower(user_name)` (seed có 8 cặp tên chỉ khác miền email, dọn seed trước).
- **C20** `PUT /api/wallet/teacher/bank-info`: ba trường được cắt khoảng trắng hai đầu rồi kiểm; sai trả `400 { "code": "ERR_VALIDATION", "message": <câu tiếng Việt của trường sai đầu tiên>, "errors": [{ "field", "tag", "message" }] }`: `bank_name` bắt buộc, tối đa 100 ký tự; `bank_account_number` chỉ gồm chữ số, 6 đến 20 chữ số; `bank_account_name` bắt buộc, tối đa 255 ký tự. Lỗi ghi DB là `500 { "code": "ERR_INTERNAL" }` không kèm lỗi SQL (trước đây là `ERR_UPDATE_BANK_INFO` kèm nguyên văn lỗi cột).
- **C21** `GET /api/classes/:classId/sessions`: thêm `order=asc|desc` (mặc định `asc`, ngày tăng dần như cũ) và `around=today`. Với `around=today` tham số `page` bị bỏ qua: trả trang chứa buổi đầu tiên không nằm trước hôm nay (giờ Việt Nam) theo thứ tự đang chọn, hoặc trang cuối khi mọi buổi đã qua; `data.page` của phản hồi là trang thực sự trả. Giá trị khác ở hai tham số: `400 ERR_VALIDATION`. `page_size` vẫn tối đa 50.
- **C22** `DELETE /api/auth/me`: sau khi mật khẩu đúng, nếu ví giảng viên còn số dư khả dụng > 0 hoặc còn yêu cầu rút `pending`/`approved` trả `409 { "code": "ERR_ACCOUNT_HAS_BALANCE", "message": "Ví của bạn còn số dư hoặc còn yêu cầu rút tiền đang xử lý. Hãy rút hết và chờ yêu cầu hoàn tất trước khi xoá tài khoản." }` và tài khoản KHÔNG bị khoá. Người không có thu nhập, hoặc đã rút hết, xoá như cũ (đặt `is_active=false` và `self_deleted_at`, thu hồi phiên). Mật khẩu sai trả `400 { "code": "ERR_INVALID_PASSWORD", "message": "invalid password" }` (câu giữ nguyên cho web cũ); lỗi không xác định (DB, ...) trả `500 { "code": "ERR_INTERNAL", "message": "Không thể xoá tài khoản. Vui lòng thử lại sau." }` và không lộ nội dung lỗi.
- **C23** `POST /api/users/:user_id/system-roles` với vai gán theo tổ chức (hiện chỉ `ORG_OWNER`; chủ tổ chức thật được gán trong từng tổ chức): `400 { "code": "ERR_ROLE_NOT_ASSIGNABLE", "message": "Vai trò Chủ tổ chức được gán trong từng tổ chức, không gán được như vai trò hệ thống." }`; cả lô bị từ chối, không gán vai nào.
- **C24** Mọi route cuộc thi có `:id` (`/api/contests/manage/:id`, `/participants`, `/api/contests/:id/join|start|submit|...`): id sai định dạng là `400 { "code": "ERR_INVALID_ID", "message": "Mã cuộc thi không hợp lệ." }` (trước: `INVALID_ID` + "Invalid contest ID"). **Lệch contract có chủ đích:** id không có vẫn là `404 CONTEST_NOT_FOUND` (không đổi sang `ERR_NOT_FOUND`) vì trang giảng viên và trang slug công khai của web map mã này; trang chi tiết admin đã coi mọi `404` là "không tìm thấy".
- **T02** `GET /api/wallet/teacher/transactions`: `buyer_name` là họ tên người mua (`full_name`, bỏ khoảng trắng đầu/cuối), không có thì mới về tên đăng nhập.
- **Lịch sử ví giảng viên (12/2026)** `GET /api/wallet/teacher/transactions?type=income|refund&status=<order status>&page&limit`: mỗi dòng là một **bút toán** theo từng order_item. `id` duy nhất, ổn định (`sale:<order_item_id>` / `refund:<order_item_id>`); `entry_type` `sale|refund`; `direction` `in|out|none`; `platform_fee` (phần phí đã chốt của đơn, chia theo giá bán, cùng công thức `total_earnings`), `net_amount` = `amount` − `platform_fee`, `balance_effect` = `net_amount` có dấu theo `direction`; `occurred_at` (lúc thanh toán, hoặc lúc hoàn với dòng refund). Mặc định chỉ đơn `completed` và `refunded`: đơn hoàn có hai dòng (thu nhập + hoàn tiền) triệt tiêu nhau, nên tổng `balance_effect` = `total_earnings` của `GET /api/wallet/teacher/me`. `type=income` (không kèm `status`) giữ nghĩa cũ: dòng sale của đơn `completed`; `type=refund` chỉ dòng refund (giá trị khác = cả hai). `status` lọc một trạng thái đơn bất kỳ (vd `pending`: dòng `direction: none`, `net_amount: 0`, `balance_effect: 0`); sai trạng thái trả `400 ERR_INVALID_STATUS`. Trường cũ giữ nguyên: `amount` (giá bán gộp), `type` (`income`/`expense`), `status`, `created_at` (lúc tạo đơn).
- **Sửa cuộc thi từng phần (12/2026)** `PUT /api/contests/:id`: body được ghép lên giá trị đang lưu. Không gửi key = giữ nguyên (mọi trường, kể cả `is_public`, `max_participants`, `prizes`, `problems`); `null` = xoá trường tuỳ chọn (`description`, `banner_url`, `course_id`, `certificate_min_percentage`); `""` (hoặc chỉ khoảng trắng) ở `description`/`banner_url` = xoá (lưu NULL); `prizes`/`problems`: không gửi hoặc `null` = giữ, `[]` = xoá hết, mảng = thay. Kết quả ghép được kiểm như khi tạo. `POST /api/contests` với `is_public: false` tạo cuộc thi riêng tư (trước đây default `true` của cột ghi đè `false`).
- **A01** `POST /api/vouchers` với `is_active: false` tạo voucher **tắt** (trước đây GORM thay `false` bằng default `true` của cột nên voucher thành "Đang chạy"); cùng lỗi với `accept_all_payment_methods: false`, nay cũng giữ đúng.
- **Tên tổ chức** `POST /api/organizations`, `PUT /api/organizations/:id`: tên trùng tổ chức khác không phân biệt hoa/thường trả `409 { "code": "ERR_ORG_NAME_EXISTS", "message": "Tên tổ chức đã tồn tại. Vui lòng chọn tên khác." }` (trước: `400` kèm "organization with this name already exists"). Đổi hoa/thường tên của chính tổ chức đó được. Không có index theo `lower(name)`: kiểm ở service (hai request đồng thời khác hoa/thường vẫn có thể cùng lọt).
- **PG-07** Lỗi validate `full_name` (bắt buộc / tối thiểu / tối đa) của `POST /api/auth/register/request` và mọi DTO có trường này: `message` tiếng Việt ("Họ và tên tối đa 255 ký tự."); trường khác giữ câu cũ.

### QA9 contract notes (backend-qa9)

- **PG-01** `POST /api/invitations/invite`: hạn mức lời mời phụ huynh mỗi học sinh trong 24 giờ lấy từ `PARENT_INVITATION_DAILY_LIMIT`. Biến thiếu, rỗng, không phải số nguyên hoặc âm dùng mặc định **10** (ghi log một lần lúc khởi động); trước đây thiếu biến thì hạn mức là 0 và MỌI lời mời bị từ chối ngay lần đầu ("Bạn đã đạt giới hạn gửi lời mời phụ huynh trong ngày"). Chỉ đặt tường minh `PARENT_INVITATION_DAILY_LIMIT=0` mới tắt hẳn tính năng: khi đó mọi lời mời trả `403 { "code": "ERR_FEATURE_DISABLED", "message": "Tính năng mời phụ huynh đang tạm tắt." }` (không còn câu "đã đạt giới hạn"), không chạm Redis/DB.
- **PG-05** `POST /api/auth/login` vào tài khoản **tự xoá** (`DELETE /api/auth/me`, mật khẩu đúng): `401 { "code": "ERR_ACCOUNT_DELETED", "message": "Tài khoản đã bị xoá. Liên hệ hỗ trợ nếu muốn khôi phục.", "error": ... }`. Tài khoản bị admin khoá vẫn `401 ACCOUNT_LOCKED` "Tài khoản đã bị khoá". Phân biệt bằng dấu ghi tường minh `users.self_deleted_at` (cột mới, nullable): `DELETE /api/auth/me` ghi dấu này; mở khoá/kích hoạt lại (admin mở khoá, hoặc đăng ký lại tài khoản đã xoá) xoá dấu. Tài khoản không hoạt động mà KHÔNG có dấu (admin khoá — có thêm `locked_by`/`locked_at`, admin xoá mềm giảng viên qua `DELETE /api/teachers/:id` — chỉ `is_active=false`, và các dòng khoá từ trước khi có `locked_*`) giữ nguyên `401 ACCOUNT_LOCKED`; không cần backfill. Lưu ý: xoá mềm giảng viên của admin KHÔNG ghi `locked_by`/`locked_at`. Cả hai đều không tính vào bộ đếm khoá đăng nhập (mật khẩu đã đúng); sai mật khẩu vẫn chỉ trả lỗi thông tin đăng nhập chung, không lộ trạng thái tài khoản.
- **PG-08** Thông báo nhắc buổi học gửi phụ huynh ("Đến giờ vào học" / "Lớp học bắt đầu sau 15 phút") không lặp chữ "buổi": tiêu đề buổi mở đầu bằng "Buổi" giữ nguyên ("Lê Văn C có Buổi 21: Pandas: đọc CSV bắt đầu lúc 19:30 · 26/11."), tiêu đề khác vẫn "có buổi <tiêu đề>". Chỉ ảnh hưởng thông báo tạo mới.
- **PG-09** `GET /api/certificates/verify/:number`: tham số đường dẫn được giải mã `%XX` một lần rồi bỏ khoảng trắng hai đầu, nên `/verify/CERT-1%20` và `/verify/%20CERT-1` tra như `CERT-1` (trước đây còn nguyên `%20` nên không khớp, phản hồi lặp `%20` trong `certificate_number`). Chỉ toàn khoảng trắng hoặc `%` hỏng: `400`.

### QA10 contract notes (backend-qa10)

- **ADMIN-03** `GET /api/users` (mỗi phần tử `items[]`) và `GET /api/users/:id`, và phản hồi `PUT /api/users/:id/status` (cùng DTO chi tiết) có thêm `self_deleted_at` (`string|null`, ISO 8601, luôn có mặt trong JSON). Khác `null` ⇔ chính chủ đã xoá tài khoản (`DELETE /api/auth/me`); khi đó `is_active=false` và `locked_reason`/`locked_at` thường là `null`. Tài khoản đang hoạt động, bị admin khoá, hoặc đã được khôi phục: `null`. Chỉ DTO admin lộ trường này (không có ở `/api/auth/me`, hồ sơ công khai). Khôi phục dùng đúng endpoint mở khoá `PUT /api/users/:id/status` `{ "is_active": true }`, đồng thời xoá `self_deleted_at`. Ngược lại, admin khoá (`{ "is_active": false, "reason": ... }`) một tài khoản ĐÃ tự xoá thì hành động mới nhất thắng: `self_deleted_at` bị xoá về `null`, có `locked_reason`/`locked_at`/`locked_by`, đăng nhập báo `401 ACCOUNT_LOCKED` (không còn `ERR_ACCOUNT_DELETED`) và web hiện "Đã khoá".
- **PG-05** `GET /api/certificates/verify/:number`: ngoài khoảng trắng hai đầu (PG-09), mã còn bỏ mọi ký tự định dạng vô hình ở **bất kỳ vị trí nào** (Unicode Cf: zero-width space/non-joiner/joiner U+200B-U+200D, word joiner U+2060, BOM U+FEFF, U+200E/F, U+00AD...) và NBSP U+00A0 trước khi tra; mã chứng chỉ chỉ gồm ASCII nên không mất thông tin. Mã chỉ toàn ký tự vô hình/khoảng trắng: `400` như mã rỗng. Khoá cache dùng mã đã làm sạch (mọi biến thể chung một khoá).
- **INVITE-LIMIT** `POST /api/invitations/invite`: khi học sinh đã dùng hết hạn mức trong 24 giờ (`PARENT_INVITATION_DAILY_LIMIT`) trả `429 { "code": "ERR_INVITATION_DAILY_LIMIT", "message": "Bạn đã đạt giới hạn gửi lời mời phụ huynh trong ngày. Vui lòng thử lại sau 24 giờ." }` (trước đây `400 { "message": ..., "data": { "status": "error" } }` chỉ phân biệt được theo câu chữ). Câu tiếng Việt giữ nguyên; web nhận biết theo `code` (backend cũ vẫn trả 400 + câu này). Các lỗi nghiệp vụ khác của endpoint (tự mời, đã mời, đã liên kết) giữ nguyên `400`. Hạn mức `=0` vẫn là `403 ERR_FEATURE_DISABLED`.

### Tạo/sửa khoá có phí và gửi duyệt (Q3-09)

- `POST /api/courses`, `PUT /api/courses/:id`: khoá có phí (`is_free` bỏ trống hoặc `false`) phải có `price > 0` (sau làm
  tròn 2 chữ số). Vi phạm trả `400 PAID_COURSE_PRICE_INVALID`. `PUT` chỉ kiểm khi request đổi `price` hoặc `is_free`.
- `POST /api/courses/:id/submit-review`: ngoài nội dung bài học, khoá phải có ảnh bìa (`thumbnail_url`), mô tả
  (`description`) và giá (khoá có phí). Thiếu trả `422 COURSE_INCOMPLETE` với `missing[]` (`thumbnail_url`,
  `description`, `price`) và `message` tiếng Việt nêu từng mục. Thứ tự kiểm: `COURSE_EMPTY` → `COURSE_LESSON_NO_CONTENT` → `COURSE_INCOMPLETE`.

### Lớp học và danh sách học viên giáo viên (Q3-06, Q3-08)

- `POST /api/classes`: người tạo (giảng viên, hoặc admin có hồ sơ giảng viên) được gán làm giảng viên **chính** của lớp
  trong cùng transaction, nên lớp có `teacher_count = 1` và xuất hiện ở `GET /api/classes/me`. Gọi
  `POST /classes/:id/teachers` cho chính người tạo sẽ nhận lỗi "đã được gán".
  Lớp tổ chức: xem mục "Tạo lớp tổ chức (GD1 B1c)" ngay dưới (có thể không có giảng viên chính).

### Tạo lớp tổ chức (GD1 B1c)

`POST /api/classes` và `POST /api/courses/:course_id/classes`, body:

```json
{
  "name": "Lớp 10A1",               // bắt buộc, 2–255 ký tự sau khi bỏ khoảng trắng hai đầu
  "description": "…",               // tuỳ chọn
  "course_id": "<uuid>",            // tuỳ chọn (route theo khoá tự điền)
  "organization_id": "<uuid>",      // tuỳ chọn; bỏ trống = lớp cá nhân
  "primary_teacher_id": "<uuid>",   // MỚI, tuỳ chọn; chỉ lớp tổ chức, chỉ người có ORG_CLASSES_MANAGE (hoặc admin)
  "max_students": 30,               // tuỳ chọn, >= 1
  "start_date": "YYYY-MM-DD",
  "end_date": "YYYY-MM-DD"
}
```

- **Quyền**: lớp tổ chức (có `organization_id`, không `course_id`) chỉ cần quyền tạo lớp của tổ chức
  (`ORG_CLASSES_MANAGE`, hoặc vai `ORG_TEACHER` active), **không** còn đòi hồ sơ giảng viên (vai hệ thống `TEACHER`):
  `ORG_OWNER`/`ORG_ADMIN`/`ORG_ACADEMIC` không phải giảng viên tạo được lớp. Lớp cá nhân (không `organization_id`, không
  `course_id`) vẫn chỉ giảng viên/admin. Lớp theo khoá (`course_id`, có hoặc không `organization_id`) giữ nguyên luật chủ khoá
  (lớp tổ chức gắn khoá tổ chức sẽ do B1a bổ sung).
- **Giảng viên chính**:
  - Có `primary_teacher_id`: phải là giảng viên (vai hệ thống `TEACHER` active), tài khoản còn hoạt động, **và** có bản gán vai
    tổ chức active (vai active, chưa xoá) trong chính tổ chức của lớp đang hoạt động. Vai `ORG_TEACHER` hay vai khác đều được,
    miễn là thành viên active (chặt hơn một chút so với `POST /api/classes/:id/teachers`). Sai, hoặc gửi cho lớp cá nhân → `400 INVALID_PRIMARY_TEACHER`.
    Người không có `ORG_CLASSES_MANAGE` (vd `ORG_TEACHER` tự mở lớp) gửi trường này → `403 PRIMARY_TEACHER_FORBIDDEN`.
  - Không gửi: người tạo là giảng viên chính nếu là giảng viên (giảng viên cá nhân, `ORG_TEACHER` có hồ sơ giảng viên, chủ
    khoá, admin có hồ sơ giảng viên). Không phải giảng viên (vd `ORG_ADMIN`) → lớp tạo xong **chưa có giảng viên chính**
    (`teacher_count = 0`), như admin tạo hộ trước đây. Người tạo vẫn quản lý lớp (`created_by` + quyền tổ chức), lớp **không**
    hiện ở `GET /api/classes/me` của họ (danh sách đó theo giảng viên lớp) mà ở `GET /api/organizations/:id/classes` /
    `GET /api/classes`. Gán giảng viên sau bằng `POST /api/classes/:id/teachers` (giảng viên đầu tiên mặc định thành chính).
    Thời khoá biểu/lịch hiển thị lớp không giảng viên với tên giảng viên trống; "Dạy ngay" trả `409 ERR_CLASS_NO_TEACHER`.
- **`ORG_TEACHER` chưa có hồ sơ giảng viên** (vai tổ chức `ORG_TEACHER` nhưng không có vai hệ thống `TEACHER`): vẫn tạo được lớp
  tổ chức, lớp không có giảng viên chính; vì không phải giảng viên chính nên người này không gán / gỡ giảng viên của lớp đó
  (xem "Phân công giảng viên lớp tổ chức").
- **Ngày**: `start_date` / `end_date` dạng `YYYY-MM-DD`, `end_date` không trước `start_date`; sai → `400 ERR_VALIDATION`.
- **Phân công giảng viên lớp tổ chức** (`POST /api/classes/:id/teachers`, `POST /api/courses/:course_id/classes/:id/teachers`,
  `PUT /api/classes/:id/teachers/:teacherId`, `DELETE /api/classes/:id/teachers/:teacherId`): admin hệ thống hoặc
  `ORG_CLASSES_MANAGE` trong tổ chức của lớp. Chủ lớp khác chỉ được khi **chính họ là giảng viên chính** của lớp hoặc là
  chủ khoá của lớp (giữ luật S4; lớp tổ chức gắn khoá sẽ do B1a xem lại), và không được đặt ai làm giảng viên chính (`role: "primary"` khi gán hoặc đổi vai) → `403
  PRIMARY_TEACHER_FORBIDDEN`; không phải giảng viên chính → `403` (`ErrNotClassOwner`, không có code). `can_assign_teachers` ở
  `GET /api/classes/:id` theo đúng luật này. Lớp cá nhân không đổi.
- **Người tạo lớp tổ chức** chỉ được tính là chủ lớp (`created_by`) khi còn là thành viên active của tổ chức (bản gán + vai
  active, tổ chức đang hoạt động, tài khoản còn hoạt động). Rời tổ chức thì mất quyền ghi theo `created_by` (quyền theo
  giảng viên lớp / chủ khoá / quyền tổ chức xét riêng).
- **Phí sàn**: tổ chức đích hết hạn phí sàn → `403 PLATFORM_FEE_EXPIRED` cho mọi vai tổ chức (kể cả khi token đang ở ngữ cảnh
  tổ chức khác nên middleware không chặn). Middleware vẫn chặn trước theo `active_org_id`. Admin hệ thống không bị khoá.
- **Lỗi** (mọi lỗi có `code` + `message`):

| HTTP | `code` | Khi nào |
|------|--------|---------|
| 400 | `ERR_VALIDATION` | `name` thiếu / dưới 2 / quá 255 ký tự, `max_students < 1`, ngày sai định dạng hoặc `end_date` trước `start_date` (`errors[]` theo trường) |
| 400 | `INVALID_PRIMARY_TEACHER` | `primary_teacher_id` không phải giảng viên thành viên active của tổ chức, hoặc gửi cho lớp cá nhân |
| 400 | `COURSE_NOT_FOUND` | `course_id` không tồn tại (status 400 và trường `error: "course not found"` giữ như cũ) |
| 400 | `ORG_NOT_FOUND` | admin gửi `organization_id` không tồn tại (status 400 giữ như cũ; người không phải admin nhận `403 NOT_ORG_MEMBER`) |
| 403 | `NOT_TEACHER` | lớp cá nhân mà người gọi không phải giảng viên |
| 403 | `NOT_ORG_MEMBER` | không có `ORG_CLASSES_MANAGE` / vai `ORG_TEACHER` trong tổ chức (kế toán, học viên, người ngoài, tổ chức không hoạt động) |
| 403 | `PRIMARY_TEACHER_FORBIDDEN` | gửi `primary_teacher_id` mà không có `ORG_CLASSES_MANAGE` (cũng dùng khi gán / đổi vai thành giảng viên chính ở lớp tổ chức) |
| 403 | `PLATFORM_FEE_EXPIRED` | tổ chức hết hạn phí sàn |
| 403 | (không có code) | lớp theo khoá mà không phải chủ khoá (như cũ) |
| 422 | `COURSE_NOT_COHORT` | như cũ |
- `GET /api/teachers/me/students`: ngoài học viên ghi danh khoá của giáo viên, gồm cả học viên **đang học** (status active)
  trong lớp của giáo viên (giảng viên được gán, người tạo lớp, hoặc chủ khoá của lớp) mà chưa ghi danh khoá nào; mỗi học viên
  một dòng. Dòng này có `class_id`/`class_name` nhưng không có `course_id`/`course_name`/`progress`. `page_size` tối đa **200**
  (vượt thì về 20).

### Livestream chưa cấu hình LiveKit (Q3-13)

`POST /api/livestream/:id/start` và `POST /api/livestream/:id/join` khi thiếu `LIVEKIT_API_KEY`, `LIVEKIT_API_SECRET`,
`LIVEKIT_NODE_IP` hoặc `LIVEKIT_NODE_PORT` trả `503` với `{ "code": "ERR_LIVE_UNAVAILABLE", "reason": "LIVEKIT_NOT_CONFIGURED", "message": "Dịch vụ học trực tuyến hiện chưa sẵn sàng. ..." }`
(không còn `500` "missing API key"). Khởi động API ghi log `[LIVEKIT] CHƯA CẤU HÌNH, thiếu: ...`. Đã cấu hình đủ thì lúc khởi động
API thử kết nối TCP tới `LIVEKIT_NODE_IP:LIVEKIT_NODE_PORT` (chạy nền, không chặn khởi động) và ghi
`[LIVEKIT] CẢNH BÁO: không kết nối được LiveKit tại <host:port> ...` khi không tới được.

`POST /api/livestream/:id/start` khi LiveKit đã cấu hình nhưng tạo phòng lỗi (trước: `500`; buổi luôn giữ `scheduled`):

- Lỗi mạng (không phân giải được host, connection refused, timeout; vd sai `LIVEKIT_NODE_IP`/`LIVEKIT_NODE_PORT`,
  LiveKit chưa chạy): `503` `{ "code": "ERR_LIVE_UNAVAILABLE", "reason": "LIVEKIT_UNREACHABLE", "message": ... }`.
- LiveKit trả lời nhưng từ chối (sai khoá/secret, request không hợp lệ) hoặc request bị huỷ: `502`
  `{ "code": "ERR_LIVE_ROOM_FAILED", "reason": "LIVEKIT_REQUEST_FAILED", "message": ... }`.

Mọi lần tạo phòng lỗi đều ghi log phía server `[LIVEKIT] mở phòng <room> thất bại: ...` kèm lỗi gốc và địa chỉ quản trị
LiveKit (chỉ host:port, không bao giờ có khoá/secret).

Dev cục bộ: xem `docs/livekit-local-development.md`.

### Vào phòng, chat và bảng trắng livestream (12/2026)

Thay đổi đều là bổ sung, các trường cũ giữ nguyên.

**`POST /api/livestream/:id/join`**

- `name` trong body **không còn bắt buộc và bị bỏ qua**. Tên hiển thị trong token LiveKit lấy từ hồ sơ (`full_name`,
  không có thì `user_name`). Response thêm `data.user_name` (cùng giá trị).
- Response thêm `data.host_id` (UUID chủ phòng của phiên) và `data.is_host` (`true` khi người gọi chính là `host_id`),
  có ở cả lần vào đầu lẫn vào lại. Client dùng để hiện ngay giao diện host, không phải chờ `GET /api/livestream/:id`.
  Chỉ dùng cho hiển thị: mọi thao tác quản trị phiên vẫn do server kiểm quyền. Lưu ý `role: "teacher"` không đồng
  nghĩa là host (GV lớp, instructor khoá, admin giám sát cũng là `teacher`).
- Response thêm `data.can_manage` (`true` khi người gọi điều hành được phòng: host, giảng viên / đồng giảng viên của lớp,
  instructor khoá, người dạy thay trong cửa sổ truy cập, admin). Cùng điều kiện cấp quyền quản trị phòng LiveKit; token của
  họ còn mang thuộc tính người tham gia `manager: "true"` (server ký, client không tự sửa được) để mọi người trong phòng
  nhận ra ai được khoá/mở bảng, tắt mic học sinh, duyệt chia sẻ màn hình. Chỉ dùng cho hiển thị: mọi thao tác vẫn do server
  kiểm quyền.

**`GET /api/livestream/:id`**: số liệu realtime LiveKit (`active_participants`, `num_publishers`, `participants`, ...)
lấy song song với trần 3 giây. LiveKit chậm hoặc không tới được thì vẫn trả chi tiết phiên ngay, chỉ thiếu số liệu
realtime (giá trị 0 / không có `participants`).
- Lỗi (trước đây `500 { "error": "..." }`); `error` vẫn giữ chuỗi cũ:

| Trường hợp | Status | `code` | `error` |
|---|---|---|---|
| Không có buổi | 404 | `ERR_NOT_FOUND` | `session not found` |
| Buổi đã kết thúc (không cấp token, kể cả host) | 409 | `SESSION_ENDED` | `session has ended` |
| Buổi đã huỷ | 409 | `SESSION_CANCELLED` | `session was cancelled` |
| Chưa live và chưa tới khung vào sớm (host 30 phút, người khác 15 phút trước giờ hẹn) | 409 | `SESSION_NOT_LIVE` | `session is not live` |
| Phòng đủ `max_viewers` | 409 | `SESSION_FULL` | `session is full` |

Các endpoint livestream khác trả "không có buổi" (`ErrSessionNotFound`) giờ cũng có `code: ERR_NOT_FOUND` và `message`.

**`GET /api/livestream/:id/participants`**: mỗi phần tử thêm `user_name` (tên hiển thị từ hồ sơ).

**Bảng trắng**

- Bảng khoá: host, giáo viên lớp, instructor khoá vẫn phát được sự kiện (`POST /api/whiteboard/:sessionId/event`); người
  khác vẫn bị bỏ qua lặng lẽ như cũ (`200`, không phát).
- Admin hệ thống (quyền `SYSTEM_SETTINGS_MANAGE`) đọc, lưu, phát sự kiện bảng trắng của mọi buổi, kể cả khi bảng khoá
  (khớp quyền giám sát khi `join`). Học sinh lưu snapshot khi bảng khoá: `403` `message: WHITEBOARD_LOCKED` (như cũ).
- `version` của snapshot do server giữ: lần lưu đầu là `1`, mỗi lần lưu sau tăng 1. `version` client gửi bị bỏ qua.
  Lưu là một câu upsert theo `session_id`, nên hai lần lưu đầu cùng lúc không còn trả `500`.

**Chat (LiveKit data channel)**

- Topic `lk-chat-message` (tin mới): ngoài `id`, `message`, `timestamp` (ms) có thêm `session_id`, `user_id`,
  `user_name`, `is_pinned`, `parent_id` (nếu có), `created_at` (RFC3339), cùng dạng phần tử của
  `GET /api/chat/:sessionId/messages`.
- Topic mới `lk-chat-event`, phát sau khi ghim, bỏ ghim, xoá thành công:

```json
{ "type": "message_pinned", "message_id": "uuid", "session_id": "uuid", "is_pinned": true,
  "is_deleted": false, "actor_id": "uuid", "timestamp": 1764567890123 }
```

`type`: `message_pinned` | `message_unpinned` | `message_deleted`.

### Học sinh bật/tắt quyền xem của từng phụ huynh

Học sinh tự quyết định mỗi phụ huynh đang liên kết được xem gì. Cả hai route cần đăng nhập; lỗi theo envelope
`{ "code", "message" }` tiếng Việt.

| Method | Path | Ai gọi | Body | Thành công |
|---|---|---|---|---|
| GET | `/api/family/parents` | Học sinh | | `200 { "message": "success", "data": [LinkedParent] }` |
| PATCH | `/api/family/parents/:id/permissions` | Học sinh của liên kết (`:id` = id tài khoản phụ huynh) | `{ "can_view_progress"?: bool, "can_view_grades"?: bool, "can_view_attendance"?: bool }` | `200 { "message": "Đã cập nhật quyền xem của phụ huynh.", "data": LinkedParent }` |

`LinkedParent`: `{ id, username, full_name?, avatar_url?, email, relationship, linked_at?, can_view_progress,
can_view_grades, can_view_attendance }` (ba cờ là quyền hiện tại; liên kết mới mặc định bật cả ba).

- Trường bỏ trống giữ nguyên giá trị cũ; phải gửi ít nhất một trường, nếu không `400 VALIDATION_FAILED`. Giá trị không
  phải boolean hoặc body không phải JSON: `400 INVALID_BODY`. `:id` không phải UUID: `400 INVALID_ID`.
- Chỉ liên kết **đang hoạt động** của chính người gọi (vai học sinh trong liên kết) mới đổi được. Phụ huynh, học sinh
  khác, liên kết còn chờ hoặc đã huỷ: `404 LINK_NOT_FOUND` (không phân biệt để không dò được liên kết của người khác).
- Có hiệu lực ngay với request kế tiếp của phụ huynh. Mỗi cờ chặn đúng các route sau (prefix
  `/api/parent/children/:id`); "chặn" = `403 ERR_CHILD_PERMISSION_DENIED`, "ẩn" = route vẫn `200` nhưng phần dữ liệu đó
  là mảng rỗng / số 0 / `null`:

| Cờ | Chặn (403) | Ẩn trong response |
|---|---|---|
| `can_view_progress` | `/courses`, `/assignments`, `/assignments/:assignmentId`, `/classes`, `/classes/:classId`, `/insights`, `/recommended-courses`, `/focus`, `/ai-report`, `/session-evaluations` và mọi route con của nó | |
| `can_view_grades` | `/grades` | điểm trong `/assignments/:assignmentId`, `/classes/:classId`, `/insights`, `/session-evaluations` (danh sách và chi tiết) |
| `can_view_attendance` | `/attendance`, `/timetable` | điểm danh trong `/classes/:classId` (kể cả trạng thái từng buổi), `/insights`, `/ai-report` |

- **Không** phụ thuộc cờ nào, chỉ cần liên kết đang hoạt động: `/overview` (trả kèm ba cờ để web biết mục nào bị tắt),
  `/schedule` (lịch tuần + buổi học sắp tới), `/live-sessions`, `/absence-requests`, `/orders`. Lưu ý `/timetable`
  (thời khoá biểu tuần mà tab "Lịch học" của web đọc) lại bị chặn theo `can_view_attendance`, trong khi `/schedule`
  thì không.
- Thông báo hoạt động của con gửi cho phụ huynh cũng theo các cờ này: điểm danh cần `can_view_attendance`, nộp bài và
  kết quả cần `can_view_progress`, điểm số chỉ kèm khi có `can_view_grades`.

### Phụ huynh xem lớp, bài tập, insight, gợi ý khoá (QA Discord 29/11: #7, #10-#14)

Chung cho 6 route dưới (prefix `/api/parent/children/:id`, cần đăng nhập): envelope `{ "message": "success", "data": ... }`;
lỗi giống **C17**: id con sai `400 ERR_INVALID_ID`, chưa liên kết / liên kết chưa kích hoạt `403 ERR_CHILD_NOT_LINKED`,
tắt quyền xem tiến độ (`can_view_progress=false`) `403 ERR_CHILD_PERMISSION_DENIED`; tài nguyên không thuộc con (lớp con
không học, bài của lớp khác, bài nháp, id không phải UUID) `404 ERR_NOT_FOUND`. Điểm chỉ trả khi `can_view_grades`,
điểm danh chỉ khi `can_view_attendance` (thiếu quyền: mảng rỗng / số 0 / `null`, không 403 cả màn).
Lưu ý: bản contract đầu tiên ghi "con không liên kết -> 404"; đã chốt giữ `403 ERR_CHILD_NOT_LINKED` cho khớp 7 route cũ
(C17) để mobile xử lý một kiểu lỗi; chỉ tài nguyên không thuộc con mới là `404`.

- `GET /assignments?status=&page=&page_size=` (#13): `status` ∈ `not_started`, `in_progress`, `completed`, `overdue` (đúng giá
  trị `status` của từng dòng); lọc bằng SQL trước khi đếm nên `total` là tổng **sau lọc**; `stats` vẫn là của toàn bộ bài.
  Giá trị khác: `400 ERR_INVALID_STATUS`. Không truyền: như cũ.
- `GET /classes?page=&page_size=` (#12): lớp con đang học hoặc đã hoàn thành (bỏ lớp đã rời), vào gần nhất trước.
  `items[]`: `{ id, name, course_id|null, teacher_name, instructor_id, schedule_summary, status }`; `schedule_summary` gộp lịch
  lặp tuần đang hiệu lực theo khung giờ, vd `"T2, T4 · 19:00–20:30"` (nhiều khung nối bằng `"; "`), rỗng nếu không có lịch.
  Kèm `total, page, page_size` (`page_size` 1-50, mặc định 20).
- `GET /classes/:classId` (#11): `{ id, name, course_id, status, teacher: { instructor_id, name, avatar_url }|null,
  sessions: [{ id, title, start_time, end_time, status, attendance_status }], grades: [{ assignment_id|null, title, score,
  max_score, graded_at }], attendance: { total_sessions, present, absent, late, excused } }`. `title` buổi = chủ đề, không có
  thì "Buổi N"; giờ buổi theo giờ Việt Nam; `attendance_status` ∈ `present|absent|late|excused|null` (chỉ của con);
  `total_sessions` = số buổi đã có bản ghi điểm danh (như `/attendance`).
- `GET /assignments/:assignmentId` (#14): `{ id, title, description, due_date, attachments: [], class_id, class_name,
  teacher_name, status, submission: { status, submitted_at, score, max_score, feedback, graded_at }|null }`. Phạm vi như danh
  sách (bài đã xuất bản của lớp con đang học). `submission` = bài nộp mới nhất (`status` là verdict: `pending`, `accepted`,
  `wrong_answer`, ...) + lần chấm mới nhất; chưa chấm thì các trường điểm `null`. KHÔNG trả test case (kể cả công khai),
  `expected_output`, `starter_code`, code bài nộp. `attachments` hiện luôn rỗng (bài tập chưa có đính kèm trong model).
- `GET /insights?period=week|month` (#10, mặc định `week`, khác `400 ERR_INVALID_PERIOD`): `{ period, range: { from, to },
  previous_range: { from, to }, metrics: { average_score, submitted_count, overdue_count, attendance_rate }, series: [{
  bucket_start, average_score, submitted_count }], notes: [string] }`. Giờ Việt Nam; kỳ kết thúc cuối hôm nay. `week` = 7
  ngày gần nhất, `series` theo ngày (7 mốc); `month` = 4 tuần gần nhất (28 ngày), `series` theo tuần (4 mốc). Chỉ số có
  `formula` tiếng Việt; `average_score`/`attendance_rate` có `value`, `previous` (`null` = kỳ đó không có dữ liệu) và `trend`
  `up|down|flat` (chênh dưới 1 điểm % là `flat`). `notes` sinh theo luật (không AI): điểm TB giảm/tăng > 10% so với kỳ
  trước, có bài quá hạn chưa nộp, chuyên cần < 80%, không nộp bài nào.
- `GET /recommended-courses?limit=` (#7, mặc định 10, tối đa 20): `{ items: [ <CourseResponseDTO như GET /courses> + reason ] }`.
  Khoá đã xuất bản, chưa xoá, con chưa ghi danh; ưu tiên cùng danh mục với khoá con đang/đã học (qua ghi danh hoặc lớp),
  xếp theo số học viên rồi điểm đánh giá; thiếu thì bù khoá phổ biến nhất còn lại. `reason` tiếng Việt.
- `GET /live-sessions?status=&page=&page_size=`: buổi live của các lớp con đang học (`student_classes` active, lớp chưa
  xoá), mới nhất trước (`COALESCE(started_at, scheduled_at, created_at)` giảm dần, `id` phá hoà). Chỉ cần liên kết
  `active`, **không** cần `can_view_progress`. Bỏ buổi con bị kick (cùng luật với quyền xem bản ghi). `page` lớn hơn
  100000 bị kẹp về 100000 (cả `GET /livestream`). **Envelope giống `GET /livestream`, không bọc `message`**: `{ data: [{ id,
  title, class_id, class_name, status, scheduled_at|null, scheduled_end_at|null, started_at|null, ended_at|null,
  has_recording }], total, page, page_size }` (`page_size` 1-100: thiếu hoặc < 1 về 20, lớn hơn 100 kẹp về 100). `status` lọc như `GET /livestream`
  (nhiều giá trị cách dấu phẩy; `ended` gồm cả buổi quá giờ chưa bắt đầu, và `status` trả ra là trạng thái hiển thị đó);
  bỏ trống = mọi trạng thái. `has_recording` = có ít nhất một bản ghi `completed`; mở bằng `GET /api/livestream/:id/recordings`.
  Chưa liên kết / liên kết chưa active: `403 ERR_CHILD_NOT_LINKED`; id con sai dạng: `400 ERR_INVALID_ID`.

### Câu hỏi nhanh / kiểm tra mức hiểu bài trong buổi live (08/12)

Envelope `{ "data": ... }`; lỗi 4xx có `code` ổn định + `message` tiếng Việt. Mọi route cần đăng nhập, nằm dưới
`/api/livestream/:id/polls` (`:id` = id buổi live). DB là nguồn sự thật (bảng `live_polls`, `live_poll_votes`); LiveKit chỉ
để cập nhật tức thời.

- `POST /polls` `{ kind?: "choice"|"understanding" (mặc định choice), question, options[2..6, mỗi cái <= 80 ký tự, không
  trùng], correct_option? }` -> `201 { data: Poll }`. `understanding` luôn dùng bộ "Hiểu rồi / Hơi mơ hồ / Chưa hiểu" (`options`
  bỏ qua, `question` có thể trống, không có `correct_option`). Chỉ người quản trị phiên (host, GV lớp, instructor khoá, người
  dạy thay; cùng `EnsureSessionManage` với ghim chat) và buổi phải đang `live`; tối đa 50 câu mỗi buổi (kiểm tra trong giao dịch có khoá theo buổi, tạo song song không vượt được). Lỗi: `400 POLL_INVALID`,
  `400 POLL_INVALID_OPTION`, `409 POLL_SESSION_NOT_LIVE`, `409 POLL_LIMIT_REACHED`, `403 NOT_SESSION_MEMBER`/`404` người ngoài lớp.
- `GET /polls` -> `{ data: Poll[] }` (cũ -> mới), cho mọi thành viên phiên (học viên vào muộn lấy câu đang mở ở đây).
- `POST /polls/:pollId/vote` `{ option_index }` -> `{ data: Poll }` (kèm `my_option`). Chỉ học viên của phiên (chưa bị kick);
  người dạy `403 POLL_MANAGER_CANNOT_VOTE`, người ngoài `403 NOT_SESSION_MEMBER`, bị kick `403 KICKED`. Mỗi người một phiếu,
  bầu lại = đổi lựa chọn (upsert một câu lệnh có điều kiện câu còn mở, khoá hàng câu hỏi nên phiếu không lọt vào sau lúc đóng). Học viên vẫn bình chọn và đổi được sau khi giáo viên công bố, cho tới khi câu đóng. `400 POLL_INVALID_OPTION` chỉ số ngoài `[0, len)`,
  `409 POLL_CLOSED`, `409 POLL_SESSION_NOT_LIVE`. Giới hạn 30 lần/phút/người (`429`).
- `POST /polls/:pollId/close` đóng (gọi lại vẫn `200`); `POST /polls/:pollId/reveal` công bố kết quả cho học viên khi câu còn mở;
  `POST /polls/:pollId/correct` `{ correct_option: int|null }` đánh dấu/bỏ đáp án đúng (chỉ `kind=choice`, cả sau khi đóng).
  Chỉ người quản trị phiên. Trả `{ data: Poll }` với số liệu đầy đủ.
- `GET /polls/:pollId/results` -> `{ data: Poll }`. Người quản trị nhận thêm `results.voters[] { user_id, user_name,
  option_index }` (ai chọn gì). Học viên chỉ nhận số liệu gộp, và chỉ khi đã công bố hoặc đã đóng; chưa thì `403 POLL_RESULTS_HIDDEN`.

`Poll`: `{ id, session_id, question, options[], kind, status: "open"|"closed", revealed, results_visible, created_at,
closed_at?, my_option?, results? }`. `results_visible = revealed || status == "closed"`. `results` =
`{ counts[] (đủ len(options)), voter_count, eligible_count, correct_option?, voters? }`. `eligible_count` = số học viên đã vào phòng ở bất kỳ lúc nào (kể cả đã rời, trừ người bị kick); câu còn mở tính theo phòng hiện tại, khi đóng thì chốt vào câu hỏi và không đổi nữa. `voter_count` không bao giờ vượt `eligible_count`; với học
viên `results` vắng khi `results_visible=false` (kể cả `correct_option`). Danh sách người bầu không bao giờ nằm trong gói phát.

**LiveKit data topic `live_poll`** (máy chủ phát, không có người gửi; web bỏ gói có người gửi): gói
`{ "type": "poll_opened"|"poll_updated"|"poll_closed", "session_id", "poll": Poll (không có my_option, không có voters),
"timestamp": ms }`. `poll_opened` tới cả phòng, không có số liệu. `poll_updated` (phiếu mới, công bố, đổi đáp án đúng) tới cả
phòng khi `results_visible`, còn chưa thì chỉ tới host và giáo viên đang trong phòng (`DestinationIdentities`). `poll_closed` tới cả
phòng kèm số liệu cuối; kết thúc buổi (giáo viên bấm kết thúc, hết giờ tự đóng, buổi lẻ hết giờ) cũng đóng mọi câu còn mở và phát `poll_closed` cho từng câu. Mốc `timestamp` lấy trước khi đọc dữ liệu nên gói đóng luôn mới hơn gói cập nhật đọc trước đó. Số phiếu được gộp: một câu phát `poll_updated` tối đa mỗi 500 ms (lần đầu phát ngay, các lần sau dồn
thành một gói cuối khoảng), gộp trong từng tiến trình.

### Ghi hình live, đóng băng chuỗi học, đổi xu lấy voucher (contract C3, 29/11)

Envelope thành công `{ "message": "success", "data": ... }`. Lỗi `{ "message", "code", "error" }` (`code` = `error` = mã
ổn định). Thời gian ISO-8601 UTC.

**Ghi hình (LiveKit Egress -> MP4 trên MinIO).** Cần đăng nhập.
- `POST /api/livestream/:id/recording/start` -> `{ recording_id, status: "starting"|"active" }`. Chỉ host / GV lớp /
  instructor khoá / admin (luật như `/end`, khác: `403 NOT_SESSION_HOST`). Phiên phải đang `live` (khác:
  `409 LIVESTREAM_STATE_CONFLICT`). Đang có bản ghi chưa xong: `409 RECORDING_ACTIVE` (chặn ở DB bằng partial unique index,
  hai request song song chỉ một cái thắng). Egress chưa cấu hình hoặc không trả lời: `503 RECORDING_UNAVAILABLE`.
- `POST /api/livestream/:id/recording/stop` -> `{ recording_id, status: "stopping"|"completed" }` (`failed` nếu Egress
  báo lỗi). Không có bản ghi đang chạy: `404 ERR_NOT_FOUND`. Quyền và 503 như start.
- `GET /api/livestream/:id/recordings` -> `[ { id, status: "active"|"completed"|"failed", started_at, ended_at|null,
  duration_seconds|null, playback_url|null } ]`, theo thứ tự ghi: đoạn bắt đầu sớm nhất trước (`started_at` tăng dần), nên
  phần tử thứ i là "Phần i". Người xem được phiên (như `GET /livestream/:id`; người lạ `403 NOT_SESSION_MEMBER`, phiên
  không có `404`), cộng thêm **phụ huynh** có liên kết `active` với một học viên đang học (`student_classes` active) lớp của
  phiên, CHỈ khi phiên đã `ended`. Quyền này chỉ để xem bản ghi: phụ huynh vẫn nhận `403` ở `GET /livestream/:id`, join,
  chat, bảng trắng. Liên kết `pending`/`revoked`, phụ huynh không liên kết, con đã rời hoặc hoàn thành lớp, con bị kick
  khỏi chính buổi đó (con nhận `403 KICKED` thì phụ huynh cũng không xem), phiên chưa kết thúc hoặc đã huỷ: `403
  NOT_SESSION_MEMBER`. Lớp đã xoá: `404`. Buổi chỉ gắn khoá (không lớp) chưa mở cho phụ huynh. Danh sách buổi cho phụ huynh: `GET /api/parent/children/:id/live-sessions?status=ended` (mục phụ huynh). "Đã kết thúc"
  dùng cùng định nghĩa với bộ lọc `status=ended` (gồm buổi quá giờ chưa bắt đầu).
  `playback_url` chỉ có khi `completed`. Vẫn đọc được khi Egress tắt. Mỗi phần tử có thêm `source`, `import_status`, `part`:
  - `source: "hosted"`: file trên MinIO, `playback_url` là presigned hạn 1 giờ.
  - `source: "external"`: link ở nền tảng khác (vd ClassIn), `playback_url` chính là link đó (phát thẳng, không ký).
  - `import_status`: `none|pending|done|failed` (sao link ngoài về MinIO, xem dưới); `part`: số phần GV nhập hoặc `null`.
  - `import_error` (chỉ người quản trị phiên: host, GV lớp, instructor khoá, admin; học viên/phụ huynh KHÔNG có trường
    này): lý do ngắn của lần sao thất bại, một trong: "Tệp quá dung lượng cho phép.", "Link không trỏ tới tệp video
    MP4.", "Link chuyển hướng tới host không được phép.", "Link không truy cập được." (có thể kèm "(HTTP 404)"), "Không
    lưu được về hệ thống.", "Quá thời gian lưu, hãy thử lại." (quá giờ, máy chủ dừng giữa chừng, hoặc lần lưu bị bỏ dở),
    "Lỗi không xác định khi lưu về hệ thống. Hãy thử lại.". Không chứa URL, host hay IP (chi tiết chỉ ở log).
  - Thứ tự: `part` tăng dần (`null` cuối), rồi `started_at` tăng dần.
  - `started_at` của bản ghi ngoài là ước lượng: giờ bắt đầu buổi (không có thì giờ hẹn); có `part` thì cộng thời lượng
    các phần nhỏ hơn đã thêm trước đó (`duration_seconds`, phần không rõ thời lượng tính 1 phút), để các phần không hiện
    cùng giờ. Phần nhỏ hơn thêm sau không dời giờ các phần đã có.
  - Cạnh `data` có `can_manage: bool` (envelope `{ message, data: [...], can_manage }`, `data` vẫn là mảng): người gọi
    được quản lý bản ghi của phiên này (quản trị phiên, lớp chưa lưu trữ, và tính năng bản ghi ngoài đang bật; cùng luật
    quyền với thêm / lưu về hệ thống / xoá). Riêng thêm bản ghi còn cần buổi đã kết thúc (khác: `409
    RECORDING_SESSION_NOT_ENDED`). Web dùng nó để bật công cụ theo từng phiên.
- `POST /api/livestream/:id/recordings/external` body `{ url, duration_seconds?, part? }` -> `201 { data: <phần tử như GET
  recordings> }` (`status: "completed"`, `source: "external"`, `import_status: "none"`). Quyền như `/recording/start`
  (host, GV lớp, instructor khoá, admin; người khác `403`, người không xem được lớp `404`); lớp đã lưu trữ: `409
  CLASS_ARCHIVED` ("Lớp đã lưu trữ, không thể thay đổi bản ghi.", như sửa/bắt đầu buổi). Buổi phải đã kết thúc (gồm buổi quá giờ chưa bắt đầu), khác: `409
  RECORDING_SESSION_NOT_ENDED` ("Buổi học chưa kết thúc nên chưa thêm được bản ghi."). `url`: `https`, cổng mặc định (không ghi hoặc `:443`), không có `user:pass`, tối đa 1000 ký
  tự, host khớp ĐÚNG một host trong `RECORDING_EXTERNAL_HOSTS` (mặc định `playback.eeo.cn`, cách dấu phẩy; không nhận host
  con), không phải IP nội bộ/đặc biệt (loopback, private, link-local, CGNAT, 0/8, 192.0.0/24, 198.18/15, 240/4, NAT64,
  6to4); sai: `400 RECORDING_URL_INVALID`. `duration_seconds` 0..86400, `part` 1..100, sai: `400 ERR_VALIDATION`. Mỗi buổi
  tối đa `RECORDING_EXTERNAL_MAX_PER_SESSION` (mặc định 20) bản ghi ngoài, quá: `409 RECORDING_LIMIT_REACHED`.
- `POST /api/livestream/:id/recordings/:recId/import` -> `{ data: { recording_id, import_status } }`: sao link ngoài về
  MinIO ở nền. `202` + `pending` khi vừa bắt đầu hoặc đang chạy (không mở lần chạy thứ hai: nhận việc bằng một câu UPDATE
  có điều kiện); `200` + `done` khi đã có file. Quyền và lớp lưu trữ như trên. Mỗi instance chạy cùng lúc tối đa
  `RECORDING_IMPORT_CONCURRENCY` (mặc định 2) lần sao; đầy thì `429 RECORDING_IMPORT_BUSY` (không xếp hàng, bấm lại sau).
  Bản ghi không thuộc phiên: `404`; không có link ngoài: `409 RECORDING_NO_SOURCE`; link không còn hợp lệ theo danh sách
  host hiện tại: `400 RECORDING_URL_INVALID`; MinIO chưa cấu hình: `503 RECORDING_UNAVAILABLE`.
  - Job: tải bằng client riêng (chỉ theo chuyển hướng tới host được phép, `https`, cổng 443, tối đa 5 lần, đích chuyển
    hướng tối đa 8000 ký tự; từ chối kết nối tới IP nội bộ SAU khi phân giải DNS). Chỉ nhận **video**: `Content-Type`
    `video/*` hoặc `application/octet-stream` VÀ hộp `ftyp` của MP4 ở byte 4..8, kiểm trước khi ghi gì vào MinIO (trang
    HTML/đăng nhập trả 200 bị từ chối, link gốc vẫn được phát). Stream thẳng vào MinIO (đệm một phần 16 MiB), dừng khi
    `Content-Length` hoặc số byte thực nhận vượt `RECORDING_IMPORT_MAX_BYTES` (mặc định 2 GiB; giá trị <= 0 về mặc
    định), tối đa 2 giờ.
  - Xong: `file_key = recordings/<session_id>/<recording_id>.mp4`, giữ `source_url`, `import_status: done`, từ đó
    `source: "hosted"`. Lỗi (kể cả panic): `import_status: failed` + `import_error`, object/multipart dở được dọn bằng
    context mới; gọi lại để chạy lại.
  - Máy chủ dừng (SIGINT/SIGTERM): lần lưu đang chạy bị huỷ, ghi `failed` ("Quá thời gian lưu, hãy thử lại."), máy chủ
    chờ tối đa 15 giây cho việc này rồi đóng HTTP (tối đa 15 giây nữa). Chạy API trong
    container thì cho thời gian dừng 35 giây (`stop_grace_period: 35s` trong compose, hoặc `docker run --stop-timeout 35`),
    vì mặc định 10 giây của Docker sẽ SIGKILL trước khi các lần lưu kịp ghi `failed`. Lần lưu `pending` quá thời gian của job (2 giờ, cộng 10 phút; tiến
    trình chết đột ngột) được chuyển sang `failed` với cùng lý do lúc khởi động, khi liệt kê bản ghi của buổi và khi gọi
    import, để web hiện lại nút "Thử lưu lại".
- `DELETE /api/livestream/:id/recordings/:recId` -> `200 { data: { recording_id } }`: xoá (mềm) một bản ghi NGOÀI (có
  `source_url`, kể cả đã lưu về hệ thống). Sau khi xoá dòng, LUÔN dọn khoá cố định
  `recordings/<session_id>/<recording_id>.mp4` (object và multipart dở) và `file_key` nếu khác, nên không sót file của
  một lần lưu vừa xong song song hay phần dở của lần lưu đã chết; MinIO tắt thì chỉ ghi log. Dùng khi GV
  thêm nhầm link hoặc đã đủ `RECORDING_EXTERNAL_MAX_PER_SESSION` (xoá xong là thêm được). Quyền và lớp lưu trữ như
  `recordings/external`. Đang lưu (`pending` chưa quá hạn): `409 RECORDING_IMPORT_PENDING` (điều kiện nằm trong câu xoá
  nên một lần lưu vừa bắt đầu song song không bị mất dòng); bản ghi Egress (không có `source_url`): `409
  RECORDING_NOT_EXTERNAL`; không thuộc phiên: `404`. Lưu ý: một lần lưu kẹt ở `pending` vì tiến trình chết (hoặc panic
  khi ghi kết quả) chặn xoá cho tới khi bị quét sang `failed` (quá 2 giờ 10 phút kể từ lúc bắt đầu; quét lúc khởi động,
  khi liệt kê và khi gọi import/xoá).
- Khi máy chủ đang dừng (sau SIGINT/SIGTERM), `recordings/external` và `recordings/:recId/import` trả `503
  RECORDING_UNAVAILABLE` (không nhận việc mới trong lúc chờ các lần lưu đang chạy kết thúc). Tín hiệu thứ hai dừng tiến
  trình ngay.
- Cột mới của `livestream_recordings` (AutoMigrate thêm cột, không xoá dữ liệu): `source_url` varchar(1000) NULL, `part`
  NULL, `import_status` varchar(20) NOT NULL DEFAULT `'none'` (check `none|pending|done|failed`), `import_error`
  varchar(1000) NULL, `import_started_at` NULL. Bản ghi `completed` có `source_url`, `file_key`, hoặc cả hai (bản ghi
  Egress đang ghi/lỗi có thể chưa có file).
- Trạng thái: repo chưa có webhook LiveKit nên bản ghi được chốt khi stop và được đồng bộ (Egress `ListEgress`) mỗi lần
  liệt kê / bắt đầu lại; egress chết mà DB chưa biết không khoá phiên. `GET /livestream/:id` có `active_recording = true`
  khi phòng LiveKit đang ghi HOẶC có bản ghi chưa xong trong DB.
- File: `MINIO_BUCKET_NAME` (bucket private), key `recordings/<session_id>/<recording_id>.mp4`.
- Cấu hình: `LIVEKIT_EGRESS_ENABLED=true`, service `livekit_egress` trong `docker-compose.yaml` (dùng chung Redis với
  LiveKit; nặng ~2-4 GB RAM, `docker compose up -d livekit_egress` khi cần), `LIVEKIT_EGRESS_S3_ENDPOINT` = địa chỉ MinIO
  mà container egress tới được (compose: `http://minio:9000`; rỗng = `http://MINIO_HOST:MINIO_PORT`). Bản ghi ngoài:
  `RECORDING_EXTERNAL_HOSTS`, `RECORDING_IMPORT_MAX_BYTES`, `RECORDING_IMPORT_CONCURRENCY`,
  `RECORDING_EXTERNAL_MAX_PER_SESSION`. Thiếu cấu hình thì
  khởi động API ghi log `[RECORDING] Egress chưa cấu hình` và chỉ các route ghi hình trả 503.

**Chuỗi ngày học.** Cần đăng nhập.
- `GET /api/gamification/streak/me` -> `{ current_streak, longest_streak, freeze_count, freeze_price_coins }`. `current_streak` và
  `longest_streak` đọc từ hoạt động học (cùng nguồn với `GET /api/student/learning-streak` và `stats.current_streak` của hồ sơ công
  khai, ngày giờ Việt Nam). `freeze_count`/`freeze_price_coins` chỉ còn để tương thích, không ảnh hưởng con số hiển thị.
- `POST /api/gamification/streak/freeze/purchase` đã ngừng bán: luôn trả `410 STREAK_FREEZE_DISCONTINUED`, không trừ xu. Thẻ đã mua
  trước đây giữ nguyên trong `user_streaks.freeze_count`.

**Đổi xu lấy voucher.** Cần đăng nhập, phụ huynh `403 COIN_WALLET_NOT_FOR_PARENT`.
- `GET /api/coins/rewards` -> `[ { id, voucher_id, title, description, coin_cost, stock|null, is_active } ]` (đang bật nên `is_active` luôn `true`, rẻ trước;
  `stock: null` = không giới hạn, `0` = hết hàng).
- `POST /api/coins/rewards/:id/redeem` (header `Idempotency-Key` khuyến nghị) -> `{ user_voucher_id, voucher_code, coin_balance }`.
  Một transaction: khoá dòng phần thưởng, trừ xu (ledger `SPEND_REWARD_REDEEM`), giảm stock, cấp `user_vouchers`
  (`source = coin_redeem`, luật như phát giải cuộc thi). Lỗi: hết hàng `409 OUT_OF_STOCK`, thiếu xu `409 INSUFFICIENT_COINS`,
  đã có voucher này trong ví `409 VOUCHER_ALREADY_OWNED`, voucher gốc tắt/hết hạn/hết lượt `409 REWARD_UNAVAILABLE`,
  không có / đang tắt `404 ERR_NOT_FOUND`. Lỗi nào cũng không trừ xu.
- Idempotency-Key: cùng key trong 24 giờ trả lại kết quả lần đầu (`Idempotent-Replay: true`); chỉ phản hồi 2xx được lưu,
  409 không lưu nên thử lại cùng key sau khi nạp xu được.
- Admin (`SYSTEM_SETTINGS_MANAGE`): `GET /api/admin/coin-rewards` (cả món đang tắt), `POST /api/admin/coin-rewards`
  `{ voucher_id, title, description?, coin_cost (>0), stock?|null }` -> 201, `PATCH /api/admin/coin-rewards/:id`
  `{ title?, description?, coin_cost?, stock?, clear_stock?, is_active? }` (`clear_stock: true` = bỏ giới hạn kho),
  `DELETE /api/admin/coin-rewards/:id` (xoá mềm). Voucher không tồn tại `400 ERR_VALIDATION`. GET/POST/PATCH admin trả cùng
  shape với danh sách công khai, `is_active` cho biết món đang bật hay tắt.

### Learning sessions, điểm tập trung, báo cáo phụ huynh, heatmap (contract C1 — plan 261129 web-gap-fill)

Mọi kết quả chấm điểm đều **rule-based** (không AI), field `source: "rule_based"`. Lỗi theo `apperr`: `{ message, code }`.

**Phiên học** (cần đăng nhập):
- `POST /api/learning-sessions` body `{ lesson_id, client_started_at }` -> `201 { data: { session_id } }`. Cùng luật xem bài
  với `GET /lessons/:id/contents`: bài/khoá không thấy `404 ERR_NOT_FOUND`, bài khoá (chưa ghi danh, học tuần tự)
  `403 LESSON_LOCKED` (bài preview mở; chủ khoá/admin bypass). `client_started_at` lệch > 24 giờ so với server thì dùng giờ server.
  Giới hạn **30 lần/phút mỗi user** -> `429 { code: "RATE_LIMITED", message, retry_after }` (header `Retry-After`).
- `POST /api/learning-sessions/:id/events` body `{ events: [ { type, at_ms, position_seconds?, from_seconds?, to_seconds?, rate? } ] }`
  -> `204`. `type` ∈ `pause, play, seek, rate_change, tab_hidden, tab_visible, window_blur, window_focus, idle_start,
  idle_end, interaction`; `at_ms` 0..86 400 000 (ms từ `client_started_at`). Tối đa 200 sự kiện/lần (`400 TOO_MANY_EVENTS`),
  5000 sự kiện/phiên (`409 SESSION_EVENT_LIMIT`), body > 64 KB `413 PAYLOAD_TOO_LARGE` (kiểm trước auth), giá trị sai `400 ERR_INVALID_EVENT`, body không phải JSON `400 ERR_INVALID_BODY`.
  Phiên của người khác `404`. Lô tới trong **60 giây sau end** vẫn nhận (`204`; web gửi lô cuối bằng sendBeacon và end bằng fetch
  keepalive nên hai request có thể đảo thứ tự) và đánh dấu phiên cần tính lại; quá 60 giây `409 SESSION_ENDED`.
- `POST /api/learning-sessions/:id/end` (body rỗng được) -> `200 { data: { session_id, focus_score, label, active_seconds,
  suggestions: [ { type, from_seconds?, to_seconds?, text } ], source } }`. Gọi lại trả **đúng** kết quả đã lưu (idempotent),
  trừ khi có lô tới muộn trong ân hạn: lần đọc kế tiếp (end hoặc series/báo cáo phụ huynh) tính lại một lần với cùng `ended_at`.
  Phiên < 60 giây: `focus_score`, `label` = `null`, `suggestions` rỗng.
- **sendBeacon**: `events` và `end` (cả `create`) đọc body thô nên nhận `Content-Type: text/plain;charset=UTF-8`; xác thực
  bằng cookie `accessToken` như `POST /api/progress`, có `SameOriginRequired` trước auth (Origin/Referer phải thuộc
  `ALLOWED_ORIGINS` khi dùng cookie; client Bearer không bị ảnh hưởng).
- Dọn dữ liệu: job asynq `learning_event_retention` (03:00 hằng ngày, queue `low`) xoá sự kiện thô cũ hơn
  `LEARNING_EVENT_RETENTION_DAYS` ngày (mặc định 90) của phiên đã chốt và không chờ tính lại. `learning_sessions` (điểm, nhãn,
  `active_seconds`) giữ nguyên nên series/báo cáo phụ huynh không đổi; heatmap tua lại chỉ phản ánh khoảng giữ sự kiện.
- Phiên bỏ treo (mở, 30 phút không có sự kiện) được chốt hộ, `ended_at` = lần hoạt động cuối: khi học viên mở phiên mới và
  khi phụ huynh đọc series/báo cáo.
- Ngưỡng phía client (web và mobile như nhau): `idle_start` sau 60 giây không thao tác khi video đang chạy, `idle_end`/`interaction`
  khi thao tác lại; `interaction` gửi tối đa 1 lần/10 giây. Backend tính idle từ `at_ms` của `idle_start` (60 giây chờ trước đó vẫn
  là active); `interaction` chỉ dùng để kết thúc idle, không cộng điểm. Mobile: app vào nền = `tab_hidden`, không có `window_*`.

**Công thức điểm tập trung** (`internal/service/learning_focus_rules.go`). Dòng thời gian đi theo `at_ms`; một khoảng là
*active* khi tab hiện + cửa sổ có focus + không idle. Độ dài phiên = giờ server lúc end − lúc tạo (sự kiện muộn hơn thì kéo dài);
T = độ dài phiên − thời gian nghỉ giải lao.

Tinh chỉnh chống báo nhầm (2026-12-06, đi kèm cảnh báo `child_distracted`):
- **Idle khi video đang phát** được ân hạn thêm 4 phút (tổng 5 phút không thao tác vẫn active); quá ân hạn chỉ trừ **một nửa**.
  Không chạm là tín hiệu yếu (chăm chú xem và bỏ đi trông như nhau) nên một mình nó không kéo phiên xuống `distracted`
  (A ≥ 0.5 → điểm ≥ 70); idle khi không phát (bài không video) vẫn trừ đủ.
- **Nghỉ giải lao**: đã có `play`, video đang dừng **rồi mới** rời tab/cửa sổ → khoảng rời bỏ khỏi T và khỏi active, không đếm lần
  chuyển (gồm cả "xem xong, dừng, sang tab khác rồi mới đóng"). Rời khi video **đang phát** rồi player tự dừng (app mobile vào nền)
  vẫn là mất tập trung. Bài không video: rời tab tính như cũ.
- **Rời dưới 5 giây** (alt-tab nhầm, liếc thông báo) không đếm là chuyển tab; lần rời được đếm lúc quay lại (hoặc lúc hết phiên).
- **Ôn bài**: bài đã `completed` trước lúc tạo phiên thì không gắn `superficial`.
- `focus_score = round(100 × (0.6·A + 0.25·D + 0.15·P))`, kẹp 0..100.
- `A` = thời gian active / T (tín hiệu chính, 0.6).
- `D` = 1 − min(1, số lần chuyển tab-cửa sổ mỗi 10 phút / 6) (0.25). Một lần rời = `tab_hidden` hoặc `window_blur` khi đang
  nhìn bài (ẩn tab kéo theo blur chỉ tính 1), kéo dài ≥ 5 giây, không phải nghỉ giải lao. 6 lần/10 phút = mất tập trung hoàn toàn.
- `P` = max(0, hệ số tốc độ − 0.1 × số lần tua tới ≥ 10 giây) (0.15); hệ số tốc độ = 1 khi tốc độ phát trung bình (theo thời
  gian phát) ≤ 1.25x, giảm tuyến tính về 0 ở 2x.
- `label` theo thứ tự: `abandoned` (rời trong 10 phút đầu và xem < 25% video; bài không có video: active < 2 phút) >
  `superficial` (tốc độ TB > 1.5x **và** ≥ 3 lần tua tới) > `distracted` (điểm < 60) > `effective`.
- `suggestions`: `take_break` khi active > 45 phút, hoặc ≥ 3 lần idle mà 3 lần cuối dài dần và lần cuối ≥ 1 phút;
  `rewatch` cho đoạn 10 giây bị các lần tua lùi trong phiên phủ qua ≥ 2 lần (gộp đoạn liền nhau, tối đa 3 đoạn). Lần tua lùi
  dài hơn 5 phút (phát lại từ đầu) bị bỏ qua.

**Cảnh báo phụ huynh `child_distracted`** (`internal/service/learning_focus_alert.go`, 2026-12-06). Khi một phiên chốt **lần
đầu** (không tính lần tính lại do lô muộn) với `label` = `distracted` hoặc `superficial`, T ≥ 3 phút và chốt chưa quá 6 giờ sau
`ended_at` (phiên treo chốt muộn không báo), backend gửi tới mọi phụ huynh liên kết active có `can_view_progress`. **Mỗi phiên một
thông báo, không giới hạn số lần.** `abandoned` không báo. `reference_type = user`, `reference_id` = id con, `data = { child_id,
child_name, learning_session_id, lesson_id, session_title, focus_score, focus_label, tab_switches, away_minutes }`; nội dung ghi lý
do (ví dụ "An mất tập trung khi học "Đệ quy" (43/100 điểm tập trung): chuyển tab/ứng dụng 8 lần, rời màn hình khoảng 5 phút.").
Tắt bằng `push_child_focus_alerts: false` (vẫn lưu hộp thông báo, chỉ không đẩy realtime/FCM). Phiếu đánh giá UC-G8 dùng lại
`label` đã chốt của phiên nên cùng nhãn với cảnh báo.

**Phụ huynh** (liên kết + quyền như mục trên: `403 ERR_CHILD_NOT_LINKED`, `403 ERR_CHILD_PERMISSION_DENIED` khi tắt
`can_view_progress`, `400 ERR_INVALID_PERIOD`; kỳ giống `/insights`):
- `GET /api/parent/children/:id/focus?period=week|month` -> `{ period, series: [ { bucket_start: "YYYY-MM-DD" (giờ VN),
  focus_score: TB điểm các phiên có điểm | null, study_minutes: tổng active_seconds / 60 } ] }`.
- `GET /api/parent/children/:id/ai-report?period=week|month` -> `{ summary, attendance, attitude, focus, progress_vs_goal
  (mỗi mục { value: number|null, text }), risk_level, generated_at, source }`. `attendance.value` = tỉ lệ chuyên cần của
  `/insights` (null khi không có buổi hoặc không có quyền); `attitude.value` = % phiên nhãn `effective`; `focus.value` = TB
  điểm tập trung; `progress_vs_goal.value` = phút học / (30 phút × số ngày kỳ) × 100 (chưa có mục tiêu do phụ huynh đặt nên
  dùng mặc định 30 phút/ngày). `risk_level`: đếm tín hiệu — (1) không học ≥ 3 ngày liên tiếp tính tới hôm nay hoặc chưa từng
  học (hoạt động = mở phiên, ghi tiến độ bài, nộp bài, làm quiz), (2) điểm tập trung TB giảm ≥ 10 điểm so với kỳ trước,
  (3) số bài quá hạn tăng so với kỳ trước, (4) chuyên cần < 80%, (5) điểm TB giảm > 10% tương đối. 0 = `low`, 1 = `medium`,
  ≥ 2 = `high`; không học ≥ 7 ngày = `high`. `summary` là câu tiếng Việt ghép theo mẫu, nêu lý do.

**Giảng viên**:
- `GET /api/teacher/courses/:courseId/rewind-heatmap?lesson_id=` -> `{ lesson_id, duration_seconds, buckets: [ { from_seconds,
  to_seconds, rewind_count } ] }`. Chủ khoá / admin; khoá không thấy `404`, thấy mà không phải chủ `403 ERR_NOT_COURSE_OWNER`,
  bài không thuộc khoá `404`. Rewind = `seek` có `to_seconds < from_seconds` (bỏ lần dài > 5 phút); mỗi ô đếm số lần tua lùi có
  đoạn [to, from] phủ qua ô. Ô 10 giây; video > 20 phút thì ô nới (bội số 5 giây) để ≤ 120 ô. `duration_seconds` = độ dài video
  thật (như tiến độ xem), không có thì vị trí xa nhất từng ghi nhận; 0 thì `buckets` rỗng.
- `GET /api/quizzes/:id/question-stats` -> `{ items: [ { question_id, content, attempts, wrong_rate, first_try_correct_rate,
  avg_think_seconds } ] }`, cùng quyền với `GET /quizzes/:id/statistics` (người tạo quiz, giảng viên chủ khoá, admin; còn lại
  `404`). Chỉ tính lượt đã nộp. `attempts` = số câu trả lời đã ghi; `wrong_rate` = sai / đã chấm (câu tự luận chưa chấm
  không vào mẫu số); `first_try_correct_rate` = đúng ở lượt nộp sớm nhất của mỗi học viên / số học viên có lượt đầu đã chấm;
  mẫu số 0 -> 0. `avg_think_seconds` luôn `null`: hệ thống chỉ lưu thời gian của cả lượt làm, không lưu theo câu.

**Thông báo phụ huynh** (`notification_type` mới, CHECK là tập cha): `child_absent`, `child_late` (điểm danh buổi học ghi
`absent`/`late` khi tạo hoặc khi sửa đổi trạng thái; cần `can_view_attendance`; điểm danh hàng loạt gửi ở nền, tối đa 4 đợt song song, lỗi chỉ log), `child_achievement` (con nhận huy hiệu;
cần `can_view_progress`). `reference_type: "user"`, `reference_id` = id con. Dữ liệu kèm ở field mới `data` (có ở
`GET /api/notifications` và payload websocket, vắng mặt với loại cũ): `{ child_id, child_name, session_id?, late_minutes?,
achievement_id?, achievement_name? }`. Mốc chuỗi ngày học: `StreakService.RecordActivity` (C3) gửi `child_achievement` sau khi ghi chuỗi khi chạm mốc 3, 7, 14, 30, 60, 100, 365 ngày (`achievement_id` vắng, `achievement_name` = "Chuỗi N ngày học liên tục").
Thông báo đơn xin phép vắng (`absence_request_created`/`approved`/`rejected`, `child_absence_requested`) cũng kèm `data`: `{ child_id, child_name,
session_id, request_id }`; `reference_type: "absence_request"`, `reference_id` = id đơn như cũ.

### API học viên: hồ sơ, bài tập, diễn đàn, đánh giá, cuộc thi (12/2026)

Mọi thay đổi là bổ sung (thêm field/mã lỗi), trừ hai chỗ đổi hành vi ghi rõ bên dưới (`full_name` của hồ sơ, `pending_assignments`).

- `GET /api/users/:id/public-profile`
  - **Đổi hành vi:** với người xem không phải chính chủ hay admin, `full_name` **không còn trả** khi hồ sơ bị rút gọn
    (`is_private: true`: `profile_visibility` = `private`, hoặc `friends` mà người xem không phải bạn) hoặc khi chủ hồ sơ chọn
    `leaderboard_display` = `username`/`anonymous` (kể cả hồ sơ công khai). Hiển thị `user_name` thay thế. Chính chủ và admin
    vẫn thấy `full_name`.
  - `stats.level`, `stats.level_progress` suy ra từ `stats.total_points`: 500 điểm một cấp, `level = total_points / 500 + 1`,
    `level_progress = (total_points % 500) * 100 / 500` (0-99). Không còn đọc cột `user_points.level` (trước nay không đường
    nào cập nhật nên đứng yên ở 1/0 với mọi user ngoài seed).
  - `stats.weekly_study_minutes`: mảng 7 số nguyên, phút học của 7 ngày gần nhất theo ngày Việt Nam (UTC+7), phần tử cuối là
    hôm nay. Nguồn: `active_seconds` của các phiên học đã chốt (`learning_sessions`, cùng nguồn với "phút học" của báo cáo
    phụ huynh), gom theo ngày bắt đầu phiên, mỗi ngày = tổng giây / 60 (làm tròn xuống). Phiên còn mở chưa được tính. Hồ sơ
    rút gọn trả `[]`.
- Tên tác giả theo `leaderboard_display` (cùng luật bảng xếp hạng), **đổi hành vi** với người xem không phải chính tác giả hay
  admin hệ thống, ở `GET /api/discussions`, `GET /api/discussions/:slug` (bài và bình luận), `GET /api/lessons/:lessonId/discussions`
  và `GET /api/courses/:courseId/reviews`. Field luôn có mặt: `username` thì `author_name`/`user_name` là tên đăng nhập;
  `anonymous` thì là "Học viên ẩn danh", `author_id`/`user_id` = `00000000-0000-0000-0000-000000000000` và không có
  `avatar_url`. Người xem lấy từ token, không từ query: `GET /api/courses/:courseId/reviews` nay gắn đăng nhập tuỳ chọn
  (token hỏng/hết hạn: `401`); `?user_id=` của route này vẫn chỉ dùng cho `user_reaction`, không mở được tên thật. Phản hồi
  tạo/sửa bài, bình luận, đánh giá trả tên thật vì người xem là chính tác giả.
- `GET /api/enrollments?status=active`, field `pending_assignments` của mỗi khoá: **đổi hành vi**, nay chỉ gồm bài học viên
  **chưa nộp lần nào**. Bài đã nộp (kể cả đang chờ chấm `pending` hoặc bị chấm sai) không còn được đếm; bài nộp đã xoá thì
  coi như chưa nộp. Trước đây chỉ loại bài có bài nộp `accepted`.
- `GET /api/me/assignments`: mỗi phần tử thêm `class_name` (lớp của bài; bài theo phiên livestream lấy lớp của phiên) và
  `course_id` (khoá của phiên, không có thì khoá của lớp). Vắng khi không xác định được (vd lớp không gắn khoá).
- `GET /api/me/assignments` thêm `course_name` (tên khoá ứng với `course_id`); `GET /api/livestream` thêm `class_name` (tên
  lớp của buổi) và `course_name` (khoá của buổi, không có thì khoá của lớp). Vắng khi lớp không gắn khoá, hoặc lớp/khoá đã xoá
  mềm. Tên nạp kèm truy vấn danh sách (preload theo trang), không thêm request; các endpoint chi tiết không có hai trường này.
- `GET /api/discussions`: gắn đăng nhập tuỳ chọn như `GET /api/discussions/:slug`. Có token hợp lệ thì mỗi bài có
  `user_vote` (`upvote`/`downvote`, vắng khi chưa vote). Không token vẫn `200` như cũ; token hỏng/hết hạn: `401` (giống route
  chi tiết).
- `POST /api/courses/:courseId/reviews`: hai lỗi 403 có mã riêng, câu `message` giữ nguyên:
  `403 { "code": "OWN_COURSE", "message": "Bạn không thể đánh giá khoá học của chính mình" }` (chủ khoá, có hay không tự ghi
  danh: kiểm trước ghi danh) và `403 { "code": "NOT_ENROLLED", "message": "Bạn cần đăng ký khoá học này mới đánh giá được" }`.
- `GET /api/contests/:slug`: tham số nhận cả **id (UUID)** lẫn slug. UUID tra theo id trước, không thấy thì tra như slug.
  Cùng luật hiển thị: bản nháp của người khác hay id không có trả `404 CONTEST_NOT_FOUND`.
- `GET /api/contests/:id/leaderboard`: mỗi dòng thêm `user_id` để mở hồ sơ. `null` khi thí sinh chọn ẩn danh
  (`leaderboard_display = anonymous`), trừ với chính họ và admin (cùng luật với `user_name`/`avatar_url`).
- `GET /api/attempts/:attemptId/progress`: thêm `saved_answers: [{ question_id, selected_answer_ids?, text_answer? }]`, các
  đáp án đã lưu qua `POST /api/attempts/:attemptId/save-answer` (mỗi câu giữ bản lưu mới nhất, xếp theo `question_id`), để
  client khôi phục bài đang làm. `[]` khi chưa lưu gì, bài đã nộp, hoặc người xem không phải chủ bài làm. Hai route này
  **không phục vụ cuộc thi**: với quiz gắn cuộc thi, thí sinh nhận `403 QUIZ_LOCKED_BY_CONTEST` ở cả hai; bài thi cuộc thi
  dùng `PUT /api/contests/:id/draft` bên dưới để lưu nháp.
- `PUT /api/contests/:id/draft` (mới, bài thi QUIZ): lưu nháp đáp án đang làm, body giống `/submit`
  (`{ "attempt_id", "answers": [{ question_id, selected_answer_ids?, text_answer? }] }`), ghi đè cả bộ. Trả
  `200 { attempt_id, saved_at, answer_count }`. Nháp **không** được chấm; chỉ `/submit` chấm theo body của nó. `POST
  /api/contests/:id/start` (mở lại bài, cùng attempt) thêm `saved_answers` (`[]` khi chưa có). Lỗi giống `/submit`:
  `409 CONTEST_ATTEMPT_MISMATCH` (attempt không phải của mình), `409 CONTEST_ALREADY_SUBMITTED`,
  `409 CONTEST_DEADLINE_PASSED`, `404 CONTEST_NOT_FOUND`; nháp quá lớn (> 500 câu, > 50 lựa chọn/câu, > 10.000 ký tự/câu,
  hoặc JSON > 512 KiB): `413 CONTEST_DRAFT_TOO_LARGE` (body vượt giới hạn chung 4 MiB của server bị chặn trước với 413 không
  có `code`). Giới hạn 60 request/phút/người. Nộp bài xong thì nháp bị xoá.
- `GET /api/lessons/:lessonId/attachments`: host của `url` lấy từ `MINIO_PUBLIC_ENDPOINT` (trống thì là
  `MINIO_HOST:MINIO_PORT`). URL `http://localhost:9000/...` nghĩa là môi trường chưa đặt biến này; xem
  `docs/local-development-seed.md` (mục cấu hình `.env`).

---

### Sửa lỗi từ forum bug-report: quiz-history, portfolio AI, xoá tài khoản OAuth, mã lỗi (04/12/2026)

- `GET /api/me/quiz-history?page=&page_size=` (mặc định 20, tối đa 100): trước đây luôn `[]`. Nay `data` là các lượt làm quiz
  của chính người gọi, mới nhất trước, không gồm lượt thi cuộc thi; thêm `total`. Mỗi mục có các trường của attempt (`id`,
  `quiz_id`, `mode`, `score`, `total_points`, `percentage`, `is_passed`, `time_spent_seconds`, `started_at`, `completed_at`)
  cộng `quiz_title`, `lesson_id`, `lesson_title`, `course_id`, `course_title` (khoá lấy từ quiz hoặc bài học → chương; vắng
  khi quiz không gắn khoá hoặc khoá đã xoá). Lỗi: `500 ERR_INTERNAL`.
- `POST /api/portfolio/chat`: **không còn tự lưu** portfolio khi AI trả `action=update`; client áp gợi ý vào bản nháp rồi
  lưu bằng `PUT /api/portfolio/me`. Muốn lưu ngay thì gửi thêm `"auto_save": true`.
- `GET /api/auth/me` (và object `user` trong response đăng nhập) thêm `has_password`: `false` với tài khoản tạo qua
  Google/Facebook chưa đặt mật khẩu.
- Xoá tài khoản không có mật khẩu: `POST /api/auth/me/delete-otp` (đăng nhập, 3 lần/10 phút/người) gửi mã 6 số tới email,
  hiệu lực 5 phút, trả `200 { data: { expires_in_seconds: 300 } }`; tài khoản có mật khẩu nhận `400 ERR_HAS_PASSWORD`. Sau đó
  `DELETE /api/auth/me` với `{ "otp": "123456" }`. Mã dùng một lần; sai 5 lần thì mã bị huỷ. Lỗi:
  `400 ERR_OTP_REQUIRED` (tài khoản không mật khẩu mà không gửi otp), `400 ERR_INVALID_OTP`, `400 ERR_OTP_EXPIRED` (hết hạn,
  đã dùng hoặc chưa xin mã), `429 ERR_OTP_TOO_MANY_ATTEMPTS`. Tài khoản có mật khẩu vẫn gửi `{ "password" }`; thiếu thì
  `400 ERR_PASSWORD_REQUIRED`, sai thì `400 ERR_INVALID_PASSWORD` như cũ.
- Mã lỗi mới (câu `message` giữ nguyên):
  - `POST /api/reports`: báo cáo trùng `400 ERR_REPORT_DUPLICATE`; `reported_id` sai `400 ERR_VALIDATION`; lỗi hệ thống
    `500 ERR_INTERNAL` (trước đây 400 kèm câu lỗi thô).
  - `POST /api/cart`: khoá đã trong giỏ `409 ERR_CART_ALREADY_ADDED`; đã ghi danh `409 ERR_ALREADY_ENROLLED`.
  - `POST /api/coins/gift`: `400 ERR_GIFT_SELF`, `400 ERR_GIFT_INVALID_AMOUNT`, `400 ERR_INSUFFICIENT_BALANCE`, người nhận
    không tồn tại hoặc bị khoá `404 ERR_NOT_FOUND`; lỗi hệ thống `500 ERR_INTERNAL`.
  - `POST /api/orders` với `coupon_code` bị từ chối: `400` với `message: "invalid coupon"` và `code` theo nguyên nhân:
    `ERR_VOUCHER_NOT_FOUND`, `ERR_VOUCHER_INACTIVE`, `ERR_VOUCHER_NOT_STARTED`, `ERR_VOUCHER_EXPIRED`,
    `ERR_VOUCHER_MIN_PURCHASE`, `ERR_VOUCHER_PAYMENT_METHOD`, `ERR_VOUCHER_USAGE_LIMIT`, `ERR_VOUCHER_USER_LIMIT`,
    `ERR_VOUCHER_NOT_MONEY_UNIT`, `ERR_VOUCHER_NOT_APPLICABLE`, còn lại `ERR_COUPON_INVALID` (trước đây `ERR_CREATE_ORDER`).
    Voucher cho đơn 0đ: `400 ERR_VOUCHER_NOT_APPLICABLE`. `VOUCHER_FIRST_ORDER_ONLY` giữ như cũ.

---

### Sửa lỗi từ forum bug-report: phụ huynh, lời mời, tin nhắn, lịch (03/12/2026)

- `GET /api/parent/children/:id/schedule`: mỗi phần tử `upcoming_sessions` thêm `instructor_id`, `instructor_name` (giảng
  viên dạy buổi đó: giảng viên dạy thay của buổi nếu có, không thì giảng viên chính của lớp; vắng khi lớp chưa có giảng viên).
  Query mới: `from`, `to` (`YYYY-MM-DD`, giờ Việt Nam; `from` sớm hơn hôm nay coi như hôm nay), `page`, `page_size`
  (mặc định 20, tối đa 100). Response thêm `upcoming_total` (tổng buổi khớp bộ lọc), `page`, `page_size`. Không gửi tham số
  thì như cũ: 20 buổi sắp tới gần nhất. Ngày sai định dạng: `400 ERR_VALIDATION`; `to` trước `from`: `400 ERR_INVALID_DATE_RANGE`.
- `GET /api/me/timetable`, lịch của con (`/parent/children/:id/schedule`, `/timetable`) và kiểm trùng lịch học viên: **đổi hành
  vi**, bỏ buổi và lịch của lớp đã lưu trữ (`status = archived`), khớp với chi tiết buổi vốn đã chặn lớp lưu trữ. Thời khoá
  biểu có cache 15 phút nên có thể còn thấy lớp vừa lưu trữ trong lúc đó.
- `GET /api/parent/children/:id/assignments`: `best_score` chỉ có khi phụ huynh có `can_view_grades` (như API chi tiết bài
  tập); không có quyền thì vắng khoá này. `test_cases_passed`/`total_test_cases` giữ nguyên.
- `GET /api/invitations/pending`: **đổi dạng phần tử** thành `{ id, student_user_id, relationship, status, message?, created_at,
  expires_at, student: { id, user_name, full_name?, avatar_url? } }`. Không còn `token_hash`, `invitee_email` và các trường
  nội bộ. Lời mời đã quá `expires_at` không còn trong danh sách.
- `GET /api/invitations/sent`: không còn `token_hash`; lời mời `invited`/`pending` đã quá hạn trả `status: "expired"`.
- `POST /api/invitations/:id/respond`, `POST /api/invitations/:id/revoke`: lỗi có status và `code` riêng thay vì luôn `400`
  kèm câu lỗi thô: `404 ERR_NOT_FOUND`, `409 INVITATION_EXPIRED`, `409 INVITATION_NOT_ACTIVE` (đã phản hồi/thu hồi),
  `403 INVITATION_NOT_FOR_YOU`, `403 INVITATION_NOT_OWNER` (thu hồi lời mời của người khác), `400 ERR_VALIDATION`. Lỗi không
  xác định của mọi route `/invitations/*`: `500 ERR_INTERNAL`, không lộ chuỗi lỗi nội bộ.
- `/api/notifications/*`: lỗi không xác định trả `500 ERR_INTERNAL`; body hỏng `400 ERR_INVALID_REQUEST`; id sai
  `400 ERR_INVALID_ID`; không tìm thấy `404 ERR_NOT_FOUND`.
- `GET /api/enrollments?status=`: nay được áp dụng. `active` = chưa học xong và chưa hết hạn truy cập; `completed` = đã học
  xong. Không gửi thì trả mọi ghi danh như cũ; giá trị khác: `400 ERR_INVALID_STATUS`. Ghi danh đã hoàn tiền bị xoá mềm nên
  không bao giờ có trong danh sách.
- `POST /api/attempts/:attemptId/save-answer`: lượt đã nộp trả `409 QUIZ_ATTEMPT_ALREADY_SUBMITTED`, không ghi nháp.
- Sự kiện WebSocket `conversation_new_message` (kênh `user:<id>`): thêm `sender_full_name` (họ tên người gửi, như
  `sender_full_name` của gói `conversation_message`; vắng khi chưa có họ tên). `sender_name` vẫn là tên đăng nhập.
- Thông báo mới `notification_type = new_message`: ghi cho thành viên hội thoại **không online** và không tắt tiếng hội thoại
  khi có tin mới. Mỗi hội thoại chỉ một thông báo chưa đọc: tin sau cập nhật `title` ("Tin nhắn mới từ {tên}"), `content`
  (trích tin), đưa lên đầu và tăng `data.message_count`. `reference_type = conversation`, `reference_id` = id hội thoại;
  `data = { conversation_id, message_id, sender_id, sender_name, message_count }`. `POST /api/conversations/:id/read` đánh
  dấu thông báo này đã đọc.
- Điểm danh: giáo viên sửa trạng thái khỏi `absent`/`late` thì thông báo `child_absent`/`child_late` của buổi đó bị xoá khỏi
  danh sách thông báo của phụ huynh; đổi giữa vắng và muộn thì thông báo cũ bị thay bằng thông báo mới.

---

### Duyệt đơn xin nghỉ của giảng viên (04/12/2026)

Trước đây đơn xin nghỉ (`/api/me/leave-requests`) nằm `pending` mãi vì không có API duyệt. Thêm nhóm route cho **người duyệt**
(cùng dáng `/api/absence-requests`). Cần đăng nhập; mọi phản hồi thành công `200 { message: "success", data }`.

**Ai được duyệt một đơn** (xét theo lớp của buổi trong đơn): admin hệ thống; chủ lớp (người tạo lớp hoặc giảng viên chủ khoá);
giảng viên **chính** của lớp (`teacher_classes.role = primary`); người có `ORG_LEAVE_APPROVE` ở tổ chức sở hữu lớp (GD0 B0b;
trước: `ORG_MEMBERS_MANAGE`). Trợ giảng không duyệt được. **Người xin nghỉ không bao giờ tự duyệt đơn của mình**, kể cả khi là admin
hay chủ lớp. Lớp của đối tác hết hạn phí sàn: chỉ admin hệ thống duyệt được.

| Method | Path | Body / query | Thành công |
|---|---|---|---|
| GET | `/api/leave-requests` | `?class_id=&organization_id=&teacher_id=&from=&to=&status=&page=&page_size=` (GD2 B2b thêm `organization_id`, `teacher_id`, `from`, `to`, xem cuối mục; page_size tối đa 50; `status` rỗng = mọi trạng thái, màn chờ duyệt gửi `status=pending`) | `data: { items[], total, page, page_size }` |
| GET | `/api/leave-requests/:requestId` | | `data` = đơn |
| POST | `/api/leave-requests/:requestId/approve` | `{ "substitute_teacher_id"?: "<uuid>", "note"?: "..." }` (body tuỳ chọn; note ≤ 1000) | `data` = đơn (`status: approved`) |
| POST | `/api/leave-requests/:requestId/reject` | `{ "note": "lý do" }` (bắt buộc, ≤ 1000) | `data` = đơn (`status: rejected`) |

- **Danh sách**: không gửi `class_id` = đơn của mọi lớp người gọi duyệt được (admin: mọi lớp chưa xoá); gửi `class_id` = chỉ lớp
  đó (lớp không tồn tại hoặc người gọi không duyệt được: `404 ERR_NOT_FOUND`). Đơn của chính người gọi không bao giờ có trong
  danh sách. Danh sách dùng đúng luật quyền duyệt từng đơn: lớp đang khoá phí sàn không hiện với người không phải admin; lớp
  đã lưu trữ vẫn hiện (xem và từ chối được, chỉ duyệt bị `409`). Mới nhất trước. `page` lớn hơn 10000 được kẹp về 10000 (áp
  dụng chung cho `/api/me/leave-requests` và danh sách đơn xin phép vắng).
- **Một đơn**: như `/api/me/leave-requests` (`{ id, teacher_id, teacher_name, session_id, class_id, class_name, session_number,
  session_date, start_time, end_time, reason, status, substitute_teacher_id?, substitute_teacher_name?, review_note?,
  reviewed_by?, reviewed_at?, created_at, updated_at }`).
- **Duyệt**: người dạy thay = `substitute_teacher_id` gửi lên (chọn hoặc đổi người giảng viên đề xuất), không gửi thì giữ người đã
  đề xuất trong đơn, có thể không có ai. Trong một transaction: đơn sang `approved` (chỉ khi còn `pending`), `review_note`,
  `reviewed_by`, `reviewed_at`, `substitute_teacher_id` của đơn = người dạy thay cuối cùng, và
  `class_sessions.substitute_teacher_id` của buổi = người đó. Từ đó người dạy thay có các quyền sẵn có của người dạy thay
  (buổi trong `/me/timetable`, lớp trong `/classes/me`, chi tiết buổi, điểm danh, phòng live của buổi, trong cửa sổ truy cập
  24 giờ trước tới 48 giờ sau buổi). Nếu người xin nghỉ chính là người dạy thay của buổi và duyệt không chọn ai, họ bị gỡ khỏi
  buổi (`substitute_teacher_id = null`, buổi về giảng viên của lớp). Duyệt không có người dạy thay với giảng viên của lớp thì buổi
  giữ nguyên.
- **Người dạy thay hợp lệ** (kiểm lại cả người đã đề xuất, vì có thể đã đổi từ lúc gửi): khác người xin nghỉ, đang có vai giảng
  viên (system role TEACHER active), với lớp tổ chức phải là thành viên active của tổ chức (không miễn cho admin), và không có
  buổi khác chưa huỷ trùng giờ mà họ đang dạy (buổi họ dạy thay, hoặc buổi của lớp họ được phân công mà không có người khác dạy
  thay và họ không có đơn nghỉ đã duyệt). Hai lần duyệt giao cùng một người cho hai buổi trùng giờ được xếp hàng, chỉ một lần lọt.
  Lớp chưa lưu trữ và người dạy thay hợp lệ được kiểm lại trong transaction duyệt (khoá `FOR SHARE`), nên lưu trữ lớp hay thu hồi
  vai/rời tổ chức chạy cùng lúc không lọt.
- **Từ chối**: đơn sang `rejected` kèm lý do; được cả khi lớp đã lưu trữ hoặc buổi đã huỷ/kết thúc (chỉ đóng đơn). Người dạy thay
  đề xuất trong đơn giữ nguyên để tra cứu, buổi không đổi.
- **Đồng thời**: đổi trạng thái là UPDATE có điều kiện `status = 'pending'`, nên duyệt hai lần, duyệt và từ chối, hay duyệt và
  giảng viên rút đơn cùng lúc thì chỉ một thao tác thắng, thao tác còn lại `409 ERR_LEAVE_REQUEST_NOT_PENDING` và (với duyệt)
  không gán người dạy thay. Dòng buổi được khoá `FOR UPDATE` trong lúc duyệt.

Lỗi:

| Mã | Khi nào |
|---|---|
| `400 ERR_INVALID_ID` | id đơn / `class_id` / `substitute_teacher_id` không phải UUID |
| `400 ERR_INVALID_REQUEST` | body không đọc được |
| `400 ERR_VALIDATION` | `note` quá 1000 ký tự; từ chối mà không có lý do |
| `400 ERR_INVALID_STATUS` | `status` lọc không thuộc `pending, approved, rejected, cancelled` |
| `400 ERR_INVALID_SUBSTITUTE` | người dạy thay là người xin nghỉ, không phải giảng viên, hoặc không thuộc tổ chức của lớp |
| `401 ERR_UNAUTHORIZED` | chưa đăng nhập |
| `403 ERR_LEAVE_SELF_REVIEW` | người xin nghỉ xem/duyệt/từ chối đơn của chính mình qua `/api/leave-requests` |
| `403 ERR_FORBIDDEN` | thành viên lớp (trợ giảng, học viên...) không có quyền duyệt |
| `404 ERR_NOT_FOUND` | đơn không tồn tại, lớp đã xoá, hoặc người gọi không liên quan tới lớp |
| `409 ERR_LEAVE_REQUEST_NOT_PENDING` | đơn đã duyệt / từ chối / rút |
| `409 ERR_CLASS_ARCHIVED` | duyệt đơn của lớp đã lưu trữ (từ chối vẫn được) |
| `409 ERR_SESSION_CANCELLED` | duyệt khi buổi đã huỷ hoặc bị xoá (hãy từ chối) |
| `409 ERR_SESSION_ALREADY_ENDED` | duyệt khi buổi đã qua giờ kết thúc (giờ Việt Nam) |
| `409 ERR_SESSION_STARTED_NEEDS_SUBSTITUTE` | duyệt không chọn người dạy thay mà buổi đã bắt đầu nên không huỷ được; đơn vẫn `pending`, hãy chọn người dạy thay hoặc từ chối |
| `409 ERR_SESSION_HAS_SUBSTITUTE` | buổi đã có người khác (không phải người xin nghỉ) dạy thay, và người được chọn khác người đó |
| `409 ERR_SUBSTITUTE_BUSY` | người dạy thay có buổi khác trùng giờ |

Thông báo (`notification_type` mới, `reference_type = "teacher_leave_request"`, `reference_id` = id đơn,
`data = { request_id, session_id, class_id }`): `teacher_leave_approved` / `teacher_leave_rejected` cho người xin nghỉ (kèm
ghi chú/lý do), `substitute_assigned` cho người dạy thay khi đơn được duyệt có người dạy thay. CHECK
`chk_notifications_notification_type` được đồng bộ lúc khởi động như các loại trước.

**Khu tổ chức duyệt đơn nghỉ (GD2 B2b, ORG-2.8, 05/12/2026)** — chỉ thêm, client cũ không đổi gì:

- `GET /api/leave-requests` nhận thêm query:
  - `organization_id=<uuid>`: chỉ đơn của lớp thuộc tổ chức đó. Người gọi phải có `ORG_LEAVE_APPROVE` ở đúng tổ chức (tổ chức
    còn hoạt động; admin hệ thống thì không cần), không thì `403 ERR_FORBIDDEN` (kể cả giảng viên chủ lớp/giảng viên chính của
    lớp trong tổ chức: khu tổ chức chỉ theo quyền tổ chức). Không bao giờ trả đơn của tổ chức khác hay lớp cá nhân. Gửi kèm
    `class_id` thì lớp phải thuộc tổ chức đó (không: `404 ERR_NOT_FOUND`). **Khác danh sách thường**: lớp tổ chức đang quá hạn
    phí sàn VẪN hiện (vai tổ chức quá hạn chỉ xem), mỗi đơn mang `fee_locked: true`.
  - `teacher_id=<uuid>`: chỉ đơn của giảng viên đó.
  - `from=YYYY-MM-DD`, `to=YYYY-MM-DD`: ngày của BUỔI xin nghỉ, gồm cả hai đầu. Sai dạng hoặc `from` sau `to`: `400 ERR_VALIDATION`.
  - `organization_id` / `teacher_id` không phải UUID (hoặc UUID rỗng): `400 ERR_INVALID_ID`; `class_id` sai dạng `400` như cũ.
- Một đơn thêm `organization_id?` (tổ chức sở hữu lớp; không có = lớp cá nhân, áp dụng cả `/api/me/leave-requests`) và
  `fee_locked?` (chỉ ở `/api/leave-requests`, chỉ xuất hiện khi `true`: lớp đang khoá phí sàn với người gọi; admin luôn không có) và
  `cancels_session_without_substitute?` (chỉ ở `/api/leave-requests` list/detail, chỉ xuất hiện khi `true`, chỉ với đơn `pending`: duyệt mà không chọn
  người dạy thay thì buổi bị huỷ, vì người xin nghỉ là người đang dạy buổi; trợ giảng hoặc buổi đã có người khác dạy thay thì không có).
- `GET /api/leave-requests?class_id=` (không kèm `organization_id`): người có `ORG_LEAVE_APPROVE` ở tổ chức của lớp xem được
  cả khi tổ chức quá hạn phí sàn (đơn mang `fee_locked: true`); người khác không duyệt được lớp vẫn `404`. `class_id` là UUID
  rỗng vẫn tới service và `404` như trước.
- **403 hay 404 với một đơn** (`GET/approve/reject/substitute-candidates` theo `:requestId`):
  - `404 ERR_NOT_FOUND`: đơn không tồn tại, lớp đã xoá, hoặc người gọi không có quan hệ nào với lớp (không vai trên lớp, không
    `ORG_LEAVE_APPROVE` ở tổ chức của lớp, không phải thành viên lớp) — kể cả kế toán / giảng viên của tổ chức.
  - `403 ERR_FORBIDDEN`: thành viên lớp (trợ giảng, học viên...) không có quyền duyệt; hoặc ô chọn người dạy thay của lớp cá
    nhân khi người gọi không phải chủ lớp/admin.
  - `403 ERR_LEAVE_SELF_REVIEW`: đơn của chính người gọi.
  - `403 PLATFORM_FEE_EXPIRED`: người có `ORG_LEAVE_APPROVE` ở tổ chức của lớp, tổ chức đang quá hạn phí sàn, gọi
    duyệt/từ chối/ô chọn người dạy thay (xem vẫn được, `fee_locked: true`; trước đây `404`). Chủ lớp / giảng viên chính của lớp
    đang khoá giữ luật cũ (`403 ERR_FORBIDDEN` nếu là thành viên lớp, không thì `404`).
  - Duyệt/từ chối/ô chọn người dạy thay tra khoá phí sàn ở chế độ chặt: lỗi DB khi tra khoá trả `500` (không coi như chưa khoá);
    các đường đọc vẫn cho qua như cũ.
- Quyền theo vai mặc định của tổ chức: `ORG_OWNER`, `ORG_ADMIN`, `ORG_ACADEMIC` có `ORG_LEAVE_APPROVE`; `ORG_ACCOUNTANT`,
  `ORG_TEACHER` không (danh sách lọc tổ chức `403 ERR_FORBIDDEN`, một đơn `404`).
- **Nhật ký**: duyệt/từ chối thành công ghi `leave.approve` / `leave.reject` (`target_type = "teacher_leave_request"`,
  `target_id` = id đơn, `metadata.target_name` = "Đơn xin nghỉ của <tên giảng viên>", `metadata.class_id`, `session_id`,
  `teacher_id`, `substitute_teacher_id?`). Đơn của lớp tổ chức: dòng gắn `organization_id` của lớp (hiện ở nhật ký tổ chức, hai
  mã có trong `/organizations/:organization_id/audit-logs/actions`). Đơn của lớp cá nhân: chỉ ghi khi người quyết định là admin hệ
  thống (cùng metadata, không gắn tổ chức); giảng viên duyệt đơn lớp mình không phải hành động quản trị nên không ghi.
- **Ô chọn người dạy thay** `GET /api/leave-requests/:requestId/substitute-candidates?keyword=` → `200 { data: { items: [{ id,
  user_name, full_name?, avatar_url?, busy }] } }` (tối đa 20, sắp theo tên; hạn mức 60 lần/phút mỗi user, vượt `429`). Chỉ người
  quyết định được đơn (luật 403/404 ở trên). Ứng viên luôn là giảng viên đang hoạt động (system role TEACHER active), trừ người xin
  nghỉ:
  - lớp tổ chức: thành viên active của tổ chức sở hữu lớp;
  - lớp cá nhân: chỉ chủ lớp (người tạo lớp / giảng viên chủ khoá) hoặc admin gọi được; ứng viên giới hạn ở giảng viên đã gắn với
    lớp, giảng viên chủ khoá, hoặc đang cùng một tổ chức (active) với người gọi — không lộ giảng viên toàn nền tảng.

  `busy: true` = có buổi khác trùng giờ với buổi trong đơn: chọn người đó thì duyệt trả `409 ERR_SUBSTITUTE_BUSY` (duyệt vẫn kiểm
  lại trong transaction, `busy` chỉ để báo trước).

| Mã thêm | Khi nào |
|---|---|
| `403 ERR_FORBIDDEN` | lọc `organization_id` mà không có `ORG_LEAVE_APPROVE` ở tổ chức đó |
| `403 PLATFORM_FEE_EXPIRED` | duyệt/từ chối/ô chọn người dạy thay trên lớp tổ chức đang quá hạn phí sàn (người có quyền tổ chức) |
| `429` | ô chọn người dạy thay quá 60 lần/phút |

### Đăng nhập Google/Facebook từ app mobile: deep link + mã một lần + PKCE (04/12/2026)

Trước đây callback OAuth luôn redirect về web (`FRONTEND_URL/oauth/callback?access_token=...`), app không nhận được phiên
đăng nhập. Nay app có luồng riêng theo OAuth 2.0 cho app native (RFC 8252) + PKCE (RFC 7636). **Luồng web không đổi.**

**Cấu hình backend:** `MOBILE_OAUTH_REDIRECT_URIS` (cách nhau bằng dấu phẩy, so khớp chính xác). Mặc định
`com.duong.fortystudy://oauth/callback`.

**App bắt buộc đăng ký scheme `com.duong.fortystudy`** (hiện app mobile **chưa** đăng ký scheme nào nên deep link không mở
được app): Android `intent-filter` với `<data android:scheme="com.duong.fortystudy" android:host="oauth" />`, iOS
`CFBundleURLTypes` → `CFBundleURLSchemes = com.duong.fortystudy`, hoặc `callbackUrlScheme: "com.duong.fortystudy"` nếu dùng
`flutter_web_auth_2`.

**Rủi ro custom scheme:** app khác trên máy có thể đăng ký trùng scheme và nhận deep link. PKCE làm mã bị chặn trở nên vô dụng,
nhưng khi phát hành nên chuyển sang **Android App Links / iOS Universal Links** (redirect_uri `https://` trên tên miền của
mình, có `assetlinks.json` / `apple-app-site-association`) rồi đặt URI đó vào `MOBILE_OAUTH_REDIRECT_URIS` (RFC 8252 §7.2).

**Các bước cho app:**

1. Tạo `code_verifier`: chuỗi ngẫu nhiên 43-128 ký tự `[A-Za-z0-9-._~]` (ví dụ 32 byte ngẫu nhiên mã hoá base64url không
   padding). Giữ trong bộ nhớ, không ghi log, không lưu đĩa. Tính
   `code_challenge = base64url_không_padding(SHA-256(code_verifier))` (43 ký tự).
2. Mở **trình duyệt hệ thống** (Custom Tabs / `ASWebAuthenticationSession`, không dùng WebView nhúng) tới:
   `GET /api/auth/oauth/{google|facebook|github}?redirect_uri=<URL-encode của com.duong.fortystudy://oauth/callback>&code_challenge=<challenge>&code_challenge_method=S256&device_id=<UUID>&device_name=<tên máy>&os=<hệ điều hành>`
   - `device_id` (UUID, tối đa như `/auth/login`), `device_name` (≤ 100 ký tự), `os` (≤ 50 ký tự) không bắt buộc nhưng nên gửi
     để quản lý phiên theo thiết bị.
   - `redirect_uri` không nằm trong allowlist: `400 { code: "ERR_OAUTH_INVALID_REDIRECT_URI" }` (hiện trong trình duyệt,
     backend **không** redirect về URI lạ).
   - `code_challenge_method` chỉ nhận `S256`; thiếu/sai PKCE: redirect về app với `?error=invalid_request`.
3. Người dùng đăng nhập ở Google/Facebook; backend xử lý callback rồi redirect về:
   - Thành công: `com.duong.fortystudy://oauth/callback?code=<mã một lần>`. **Không có token trong URL.**
   - Lỗi: `com.duong.fortystudy://oauth/callback?error=<mã>`; chỉ có mã, không có câu lỗi. Các mã:
     `access_denied` (người dùng huỷ), `invalid_request`, `link_unsupported`, `unsupported_provider`, `invalid_state`
     (lượt đăng nhập hết hạn 10 phút hoặc đã dùng), `provider_error`, `account_not_verified` (email đã có tài khoản chưa xác
     thực: đăng nhập bằng mật khẩu trước), `email_required` (tài khoản mạng xã hội không có email), `email_unverified`
     (Google/GitHub chưa xác thực email đó), `account_disabled`, `server_error`.
   - State hỏng/giả mạo nên backend không xác định được lượt của app: trình duyệt về trang `/login?error=...` của web như cũ;
     app coi việc phiên trình duyệt bị đóng mà không nhận deep link là huỷ.
4. Ngay khi nhận `code` (sống **60 giây**, dùng **một lần**), gọi:
   `POST /api/auth/oauth/exchange` body `{ "code": "<mã>", "code_verifier": "<verifier bước 1>", "redirect_uri": "com.duong.fortystudy://oauth/callback" }`
   - Thành công: `200 { message: "Login successful", data: <LoginResponseDto> }`, **cùng dạng `POST /api/auth/login`**, app xử
     lý như đăng nhập mật khẩu: một vai trò → `completed=true` + `access_token`/`refresh_token`/`user`/`active_role`; nhiều vai
     trò → `session_token` + `roles` rồi gọi `POST /api/auth/select-role`; người dùng mới chưa có vai trò →
     `needs_role_registration=true` + `session_token` (luồng chọn vai trò như web `/login/role`). Không đặt cookie.
   - `400 ERR_OAUTH_INVALID_GRANT`: mã sai/hết hạn/đã dùng, sai `code_verifier` hoặc sai `redirect_uri` (cùng một mã lỗi). Mã
     bị huỷ ngay lần đổi đầu tiên kể cả khi sai verifier: bắt đầu lại từ bước 1.
   - Phản hồi thành công có `Cache-Control: no-store`, `Pragma: no-cache`.
   - `400 ERR_VALIDATION` (thiếu trường, `code_verifier` < 43 ký tự), `401 ACCOUNT_LOCKED`, `429` (quá 30 lần/phút/IP),
     `500 ERR_INTERNAL`.

**Liên kết tài khoản (`mode=link`):** backend chưa có luồng liên kết gắn với người dùng đã đăng nhập (route bắt đầu là điều
hướng trình duyệt, không mang access token). Trước đây `?mode=link` bị bỏ qua và người dùng bị **đăng nhập** bằng tài khoản
mạng xã hội; nay bị từ chối: app nhận `?error=link_unsupported`, web về `/login?error=oauth account linking is not supported`.
Liên kết hiện chỉ xảy ra tự động khi đăng nhập bằng Google/Facebook có email trùng tài khoản đã xác thực. `mode` khác
`login`/`link` trả `invalid_request`.

**Tự liên kết theo email (đổi hành vi, cả web lẫn app):** đăng nhập mạng xã hội chỉ tự liên kết vào tài khoản có sẵn cùng
email, hoặc tạo tài khoản mới, khi provider **đã xác thực** email đó (Google `verified_email`; GitHub email nằm trong
`/user/emails` với `verified=true`; Facebook chỉ trả email đã xác nhận nên coi là đã xác thực). Chưa xác thực thì không đăng
nhập: app nhận `?error=email_unverified`, web về `/login?error=your <provider> email is not verified`. Tài khoản đã liên kết
từ trước vẫn đăng nhập bình thường.

**Giới hạn tần suất:** `GET /api/auth/oauth/:provider` 30 lần/phút/IP (mỗi lần ghi một state 10 phút vào Redis), áp dụng cả
web; `POST /api/auth/oauth/exchange` 30 lần/phút/IP. Vượt: `429`.

**Ghi chú bảo mật:** redirect_uri và code_challenge lưu trong state phía server (Redis, dùng một lần bằng `GETDEL`, 10 phút),
provider chỉ thấy chuỗi state ngẫu nhiên. Mã một lần 32 byte ngẫu nhiên, Redis chỉ lưu SHA-256 của mã; phiên/token chỉ được
tạo khi đổi mã đúng verifier. Luồng web vẫn đặt `access_token` trong URL `/oauth/callback` (rủi ro đã biết: lịch sử trình
duyệt, log, Referer; web đã có cookie HttpOnly nên nên bỏ tham số này trong lần sửa web sau).
### Nhắc lịch theo cài đặt, mã lỗi hết lượt làm quiz (04/12/2026)

- **Nhắc lịch theo `PUT /api/reminders/settings`.** Trước đây bộ gửi bỏ qua cài đặt và luôn nhắc trước 15 phút. Nay mỗi
  người nhận được nhắc theo cài đặt **của chính họ**: loại `class` cho buổi học và lịch tuần của lớp (kể cả buổi có phòng live
  gắn kèm), loại `livestream` cho buổi live lẻ không gắn buổi học.
  - Chưa lưu cấu hình: như mặc định `GET` trả về (bật, nhắc trước 15 phút).
  - `is_enabled: false`: không nhận nhắc nào của loại đó, kể cả "Đến giờ vào học" lúc bắt đầu.
  - `remind_before_minutes`: nhắc đúng các mốc đã chọn, mỗi mốc một thông báo (vd `[15, 1440]` nhắc trước 1 ngày và trước
    15 phút). Tiêu đề: "Lớp học bắt đầu sau 15 phút" / "... sau 1 giờ" / "... sau 1 ngày". Lúc bắt đầu vẫn có "Đến giờ
    vào học" nếu loại đang bật.
  - `PUT` nay kiểm `remind_before_minutes`: ít nhất 1 mốc, mỗi mốc từ `1` đến `1440` (1 ngày), sai thì `400 Validation
    failed`. Mobile hiện chỉ gửi 10/15/30/60. Dòng đã lưu từ trước có mốc ngoài khoảng này thì mốc đó bị bỏ qua; dòng
    đang bật mà không còn mốc hợp lệ nào (vd `[]`) được nhắc theo mặc định 15 phút.
  - Bộ gửi giữ tập mốc đang dùng trong bộ nhớ tối đa 1 phút, nên mốc mới lưu có hiệu lực trong khoảng 1 phút (vẫn kịp
    trong 2 phút ân hạn của mốc).
  - Phụ huynh nhận theo cài đặt của chính phụ huynh. Người đã nhận "Phòng học đã mở" của buổi không nhận thêm nhắc trước giờ
    của buổi đó (như cũ).
  - Mỗi (lịch, người nhận, mốc) chỉ một thông báo. Đổi mốc sau khi mốc cũ đã gửi thì mốc mới vẫn được gửi khi tới hạn. Mốc
    chỉ phát trong 2 phút sau khi tới hạn: đổi cài đặt sau thời điểm đó thì không nhắc bù.
  - `channels` chưa có tác dụng (mọi nhắc là thông báo trong app). Loại `assignment` và `quiz` **chưa có bộ gửi nhắc**
    (hạn nộp bài tập phụ thuộc gia hạn riêng từng học viên và trạng thái đã nộp), cài đặt của hai loại này chỉ được lưu.
- `POST /api/quizzes/:id/start` khi đã dùng hết số lần làm chính thức (`max_attempts`): vẫn `400`, nay có
  `code: "ERR_QUIZ_MAX_ATTEMPTS"` và `message` tiếng Việt ("Bạn đã dùng hết số lần làm bài kiểm tra này."). Khoá `error`
  vẫn là `"max attempts reached"` cho client cũ, nhưng client nên xử lý theo `code`. Lượt `practice` không bị giới hạn.
### Chốt điểm tổng kết giữ chỉnh sửa tay, bỏ người đã rời lớp (04/12/2026)

- `PUT /api/classes/:classId/final-grades/:id`: gửi `letter_grade` / `gpa` có giá trị là **sửa tay**; tính lại
  (`POST .../final-grades/calculate`) và chốt (`POST .../final-grades/finalize`) giữ nguyên giá trị đó (trước đây chốt ghi đè mất). Gửi `null` hoặc
  `""` là **bỏ sửa tay**: giá trị quay về số tính từ `weighted_average` (học viên `incomplete` thì để trống). Vắng mặt: giữ
  nguyên. **Đổi hành vi**: trước đây `null` bị bỏ qua như vắng mặt. `notes` không đổi (null/vắng = giữ nguyên). Kiểm tra mới:
  `letter_grade` tối đa 5 ký tự sau khi bỏ khoảng trắng hai đầu (chỉ toàn khoảng trắng = `""`, tức bỏ sửa tay), `gpa`
  trong [0, 4]; sai: `400 FINAL_GRADE_OVERRIDE_INVALID`. PUT theo id dòng của học viên đã rời lớp vẫn được (đó là dữ liệu
  giảng viên nhập), dù dòng này không còn trong danh sách GET.
- Phản hồi điểm tổng kết (`GET .../final-grades`, `POST .../final-grades/calculate`, PUT) thêm `letter_grade_overridden`, `gpa_overridden`
  (`true` = giá trị đang hiện là sửa tay). Dòng có từ trước bản này mặc định `false` (không biết dòng nào từng sửa tay).
- `weighted_average`, `status` và `rank` luôn theo điểm tính, không theo điểm chữ/GPA sửa tay: GPA thang 4 gom nhiều mức
  trung bình về cùng một số, xếp theo đó sẽ hoà hàng loạt và lệch với trung bình đang hiện.
- Chỉ học viên đang học lớp (`student_classes` active) có dòng tổng kết và hạng. Người đã nghỉ/bị gỡ mà còn điểm: không
  được tạo dòng, không chiếm hạng nên không đẩy hạng người khác. Dòng cũ của họ **không bị xoá** (giữ điểm, điểm chữ, GPA,
  ghi chú giảng viên đã nhập), chỉ bỏ `rank`, không bị đóng dấu khi chốt và không còn trong `GET .../final-grades` hay kết quả
  `POST .../final-grades/calculate`. Học viên quay lại lớp thì dòng cũ được tính lại như bình thường (giữ giá trị sửa tay).
- Sau khi chốt, tổng kết **đông cứng** (không tính lại được, 409 `GRADES_FINALIZED`): hạng là hạng tại thời điểm chốt.
  Học viên rời lớp SAU khi chốt không còn trong `GET .../final-grades` nhưng dòng đã chốt của họ giữ nguyên `rank`, nên
  hạng của người còn lại có thể có chỗ trống (vd 1, 3) — không đánh số lại để không đổi kết quả đã chốt.
### Sửa lỗi phân quyền: lộ đáp án trắc nghiệm, quyền theo vai đang chọn (04/12/2026)

- Bài tập trắc nghiệm (`starter_code` là JSON `{type:"multiple_choice", questions:[{question, answers, correctIndex}]}` hoặc
  định dạng cũ `{answers, correctIndex}`; tên khoá so **không phân biệt hoa thường**, như lúc chấm): **đổi hành vi**, người
  không được thấy đáp án nhận `starter_code` đã gỡ `correctIndex`/`correct_index`/`is_correct`/`answer`/`explanation`...;
  `question`, `answers` giữ nguyên. Áp dụng cho `GET /api/assignments/:id`, `GET /api/assignments/:id/sandbox`,
  `GET /api/assignments?session_id=`, `GET /api/classes/:classId/assignments`, `GET /api/me/assignments` (luôn gỡ). Được thấy
  bản đầy đủ: chủ bài (host phiên, giảng viên lớp/khoá), admin, và người có `ORG_CLASSES_VIEW` / `ORG_CLASSES_MANAGE` /
  `ORG_ASSIGNMENTS_MANAGE` ở tổ chức của lớp chứa bài (GD0 B0b; trước: `ORG_MEMBERS_MANAGE`). Quyền xem đáp án không thêm quyền sửa bài (sửa bài: `ORG_ASSIGNMENTS_MANAGE`, mục 14.1). Chấm điểm dùng bản đầy đủ trong DB, không đổi. Đáp án vẫn
  ẩn với học viên sau khi nộp (assignment chưa có cờ kiểu `show_correct_answers`); bài nộp vẫn trả điểm và số câu đúng.
  `starter_code` không phải trắc nghiệm (mã nguồn mẫu, JSON khác) trả nguyên vẹn.
- Cổng quyền (`RequirePermissions`, `RequireAnyPermission`, `RequireOrgPermission`, kiểm quyền trong handler như
  `POST /api/courses`, tạo bài tập, `is_admin` của cuộc thi, quyền admin `SYSTEM_SETTINGS_MANAGE`): **đổi hành vi**, quyền
  system role tính theo `active_role` trong token (cộng quyền org role theo `active_org_id` như cũ), không còn gộp mọi vai:
  - `ORG_OWNER` (system role, hoặc org role chủ tổ chức của `active_org_id` mà người dùng còn giữ): quyền của **mọi** system
    role đang giữ, như trước. Chủ tổ chức kiêm giảng viên vẫn tạo/sửa khoá học, bài học, cuộc thi mà không phải đổi vai.
  - `ORG_TEACHER` (org role giảng viên mặc định của `active_org_id`): thêm quyền system role `TEACHER` nếu đang giữ.
  - Org role tuỳ chỉnh (do chủ tổ chức tự đặt tên), `ORG_STUDENT`: không có quyền system role nào, chỉ quyền phạm vi tổ chức.
  - Vai khác (`STUDENT`, `PARENT`, `TEACHER_APPLICANT`, `TEACHER`, `SYSTEM_ADMIN`...): chỉ quyền của chính vai đó. Tài khoản
    giữ cả TEACHER và STUDENT đang ở vai STUDENT nhận `403` ở các route giáo viên; phải `switch-role` sang TEACHER.
  - Token không có `active_role`: không có quyền system role nào. Vai đã bị thu hồi trong DB không còn quyền dù token còn
    ghi tên vai.
- `GET /api/auth/me/permissions`: trả quyền theo đúng luật trên (cùng tập cổng áp dụng). Client cần nạp lại sau mỗi lần đổi vai.
- `POST /api/auth/switch-role`, `POST /api/auth/select-role`: **đổi hành vi**, vai hệ thống đã bị thu hồi (`status` khác
  `active`) hoặc vai tổ chức đã bị gỡ / bị vô hiệu hoá không còn chọn được (lỗi như khi không có vai). Org role có tên trùng
  **bất kỳ** system role nào (không phân biệt hoa thường, trừ `ORG_OWNER`) bị từ chối `400 ORG_ROLE_NAME_RESERVED`.
- `POST /api/auth/refresh-token` sau khi được duyệt giáo viên (`role_changed: true`): phiên đang ở vai `STUDENT` hoặc
  `TEACHER_APPLICANT` được chuyển sang `active_role: "TEACHER"`. Phiên ở ngữ cảnh tổ chức chỉ giữ vai nếu người dùng còn
  giữ vai đó, không thì refresh bị từ chối (đăng nhập lại).
### Sửa lỗi đơn hàng và đối soát chuyển khoản (04/12/2026)

- `POST /api/orders` (mọi `source`: `buy_now`, `cart`, kể cả "Tạo đơn mới" từ đơn hết hạn): **đổi hành vi**, học viên đã
  học một khoá trong đơn (ghi danh chưa xoá, chưa hết hạn) thì trả `409 ERR_ALREADY_ENROLLED` kèm `course_id`, message
  "Bạn đã học khoá học này rồi.", không tạo đơn và không trả lại đơn mở cũ của khoá đó. Trước đây chỉ phụ huynh mua cho con
  bị chặn; học viên tạo được đơn, trả tiền xong không được ghi danh thêm gì. Kiểm lại trong transaction tạo đơn nên ghi danh
  xảy ra giữa chừng cũng bị chặn. Ghi danh đã hết hạn thì vẫn mua lại được; trả tiền xong ghi danh được gia hạn (bỏ
  `expires_at`, giữ tiến độ cũ). Mã lỗi giống thêm vào giỏ và
  `POST /api/parent/children/:id/orders` (câu thông báo của phụ huynh vẫn là "Con đã học khoá học này rồi.").
- Mã nội dung chuyển khoản (`payment_code` của đơn hàng `PAY...`, mua xu `COIN...`, hoá đơn phí sàn `PFEE...`) nay viết
  **HOA** toàn bộ, ví dụ `PAY26120401234035740BBE`. Đối soát ngân hàng so mã không phân biệt hoa thường và bỏ khoảng trắng
  trong nội dung chuyển khoản, nên đơn đang mở mang mã chữ thường cũ vẫn khớp khi khách gõ HOA. Trước đây khách gõ HOA thì
  đơn đã trả tiền vẫn hết hạn "chưa thanh toán".
- Số tiền giao dịch service đối soát trả về backend đã bỏ dấu phân cách nghìn (`"1,500,000"` hay kiểu Việt Nam
  `"1.500.000"` thành `"1500000"`). Trước đây
  số tiền có dấu phẩy bị đọc thành 0 và đơn trả đủ bị coi là lệch tiền.

### Quản lý học viên của giảng viên: cảnh báo, chỉ số, hồ sơ học tập, nhắc học (04/12/2026)

Backend cho "Học viên cần chú ý", danh sách học viên kèm chỉ số, hồ sơ học tập theo tab, cài đặt ngưỡng (giảng viên / lớp /
học viên) và chuỗi ngày học + nhắc học kiểu Duolingo. Mọi response thành công dạng `{ "message": "success", "data": ... }`;
lỗi dạng `{ code, message }` (apperr).

**Phạm vi quyền (mọi route `/teachers/me/...`).** Giảng viên chỉ thấy học viên **đang học** (`student_classes` active) của lớp
mình **quản lý**: giảng viên được phân công (`teacher_classes`, cả trợ giảng), người tạo lớp, giảng viên chủ khoá, người có
`TRACKING_VIEW_ORG_STUDENTS` / `ORG_STUDENTS_VIEW` / `ORG_STUDENT_ALERTS_MANAGE` ở tổ chức sở hữu lớp (ghi ngưỡng, tính lại, bỏ
qua cảnh báo: `ORG_STUDENT_ALERTS_MANAGE`; GD0 B0b, trước: `ORG_MEMBERS_MANAGE`). Admin hệ thống **không** được nâng quyền
ở tính năng này. Lớp của đối tác hết hạn phí sàn bị loại khỏi danh sách, trừ lớp mà người gọi thấy nhờ quyền tổ chức (chỉ đọc,
mục 2.2b); thao tác theo lớp kiểm QUYỀN trước, khoá phí sàn sau: thao tác ghi (và đọc của giảng viên) nhận
`403 PLATFORM_FEE_EXPIRED`, người ngoài vẫn `404`.
Danh sách/cảnh báo/quét job chỉ lấy lớp `active`; hồ sơ học tập lấy thêm lớp `archived`. Ngoài phạm vi (lớp, học viên, cảnh
báo của người khác, học viên không thuộc lớp, `class_id` lớp khác) luôn `404 ERR_NOT_FOUND` — không dò được id. Không route
nào nhận `studentId` mà bỏ qua kiểm tra này.

#### Tín hiệu cảnh báo (mặc định, sửa được)

| `signal` | Cảnh báo khi | Tự đóng khi | `occurrence_key` |
|---|---|---|---|
| `absent_streak` | N buổi điểm danh gần nhất liên tiếp vắng (mặc định N=2). Buổi `excused` bỏ qua (không tính vắng, không phá chuỗi); buổi huỷ không tính | N buổi điểm danh gần nhất đều có mặt/đi muộn | ngày + id buổi vắng ĐẦU của chuỗi |
| `missed_assignments` | N bài hết hạn gần nhất liên tiếp không có bài nộp nào (N=2). Bài = homework/project của lớp + bài live của phiên live thuộc lớp, đã công bố, có hạn; bài hết hạn trước ngày vào lớp không tính | N bài hết hạn gần nhất đều đã nộp (nộp muộn vẫn tính) | id bài bỏ lỡ ĐẦU của chuỗi |
| `score_drop` | Điểm bài = điểm cao nhất của học viên ở bài (submissions.score, verdict khác pending), xếp theo hạn nộp. Mọi loại bài (live_coding/homework/project, chấm test code hoặc trắc nghiệm) lưu cùng thang 0-100 nên không quy đổi; **cột điểm nhập tay của sổ điểm (`grades`) không dùng**. TB **W** bài chấm gần nhất giảm ≥ **P%** so với TB **W** bài ngay trước đó (W=3, P=20). Giảm tính **tương đối**: `(TB_trước − TB_gần_nhất) / TB_trước × 100`; cần đủ 2W bài và TB_trước > 0 | TB W bài gần nhất ≥ TB_trước lúc phát hiện (`metadata.previous_avg`) | id bài mới nhất lúc phát hiện (theo đợt) |
| `inactive` | Nghỉ học ≥ D ngày (D=7), xem "Chuỗi ngày học" | Học lại 2 ngày liên tiếp (chuỗi ≥ 2) | ngày học gần nhất trước đợt nghỉ |
| `ai_needs_attention` | Bản đánh giá AI gần nhất (buổi live của lớp, hoặc bài video của khoá của lớp) có `performance_band = needs_attention` | Bản gần nhất không còn needs_attention | id bản đánh giá |
| `no_parent` | Không có liên kết phụ huynh `active` (tài khoản phụ huynh còn hoạt động) | Có liên kết active | ngày phát hiện (theo đợt) |

**Mức cảnh báo** (chốt 04/12) tính theo số tín hiệu đang mở của học viên **trong lớp**: `high` khi ≥ 2, `medium` khi 1, `none`
khi 0. Không lưu cột mức.

**Trạng thái** mỗi cảnh báo: `open` → `auto_resolved` (`resolution_reason`: `signal_recovered` đạt lại, `signal_disabled` giảng
viên tắt tín hiệu, `left_class` học viên không còn học lớp, `threshold_changed` giảng viên đổi ngưỡng và cảnh báo không còn đạt
ngưỡng mới — vẫn đúng theo ngưỡng lúc mở nhưng chưa đạt lại) hoặc `dismissed` (giảng viên bỏ qua, ghi chú tuỳ chọn). Mỗi (lớp,
học viên, tín hiệu) có tối đa MỘT cảnh báo `open` (unique partial index). Chỉ cảnh báo **đã bỏ qua** chặn tạo lại cùng lần xuất
hiện (unique `(class_id, student_id, signal, occurrence_key)`); chỉ mở lại khi có lần vi phạm MỚI (không mở lại theo thời gian).
Cảnh báo tự đóng (mọi lý do) được đổi `occurrence_key` thành `<key>#closed:<id>` nên KHÔNG chặn: bật lại tín hiệu, vào lại lớp,
đạt ngưỡng mới, hay cùng điều kiện quay lại trong ngày (vd gỡ phụ huynh) đều mở cảnh báo mới. Lượt tính lại không đổi lý do/
metadata thì không ghi (`evaluated_at` = lần thay đổi gần nhất); `score_drop` giữ `previous_avg` của lúc phát hiện. Với tín hiệu theo đợt (`score_drop`, `no_parent`) cảnh báo đã bỏ qua chặn tới khi điều kiện tự đóng được đáp ứng
một lần (`cleared_at`), sau đó đợt mới mới được cảnh báo. `reason` là câu tiếng Việt cụ thể (vd "Vắng 2 buổi liên tiếp (gần nhất
ngày 03/12/2026).", "Điểm trung bình 3 bài gần nhất (60.0) giảm 25% so với 3 bài trước đó (80.0)."); `metadata` là JSON theo
tín hiệu (`consecutive_absences`, `first_absent_date`, `last_session_id`; `consecutive_missed`, `last_missed_title`;
`recent_avg`, `previous_avg`, `drop_percent`, `window`; `inactive_days`, `last_active_date`; `evaluation_id`, `overall_score`...).

#### Lịch tính cảnh báo (job nền, asynq queue `low`)

- `student_alert_daily_sweep`: 06:00 giờ VN mỗi ngày, mọi lớp active, duyệt theo trang 200 lớp; `asynq.Timeout` 2 giờ,
  retry tối đa 3 lần. Khoá chạy (`lock:student-alert-sweep:run:<ngày>`) luôn được nhả khi lượt kết thúc, kể cả lỗi/huỷ, nên retry
  chạy được ngay; dấu "đã xong" (`lock:student-alert-sweep:done:<ngày>`, 20 giờ) chỉ đặt khi không lớp nào lỗi. Có lớp lỗi thì
  task trả lỗi để asynq retry (tính lại idempotent).
- `student_alert_recent_sessions`: mỗi 10 phút (`asynq.Timeout` 9 phút, không retry), chỉ các lớp có buổi (chưa huỷ, ngày hôm
  nay/hôm qua — index `class_sessions.date`) kết thúc trong 30 phút qua, hoặc có điểm danh vừa ghi/sửa trong 30 phút qua (index
  mới `idx_session_attendances_updated_at`). Hệ thống không có sự kiện "buổi kết thúc" (status completed không tự ghi), nên job quét theo giờ
  kết thúc của buổi.
- Tính lại tay: `POST /api/teachers/me/student-alerts/recompute?class_id=` (sau khi đổi ngưỡng).

Đa instance: khoá Redis theo khung lịch (`lock:student-alert-sweep:*`, `lock:student-alert-recent:<khung 10 phút>`) +
chống trùng bằng unique index; chạy lại là idempotent. Dữ liệu mỗi lớp đọc bằng vài câu gộp (không N+1).

#### Cảnh báo — "Học viên cần chú ý"

`GET /api/teachers/me/student-alerts?class_id=&course_id=&student_id=&signal=&level=&status=&page=1&page_size=20`

- `status`: `open` (mặc định) | `dismissed` | `auto_resolved` | `all`. `level`: `high` | `medium` (mức học viên trong lớp).
  `signal`: một trong bảng trên. Sai giá trị → `400 INVALID_INSIGHT_FILTER`; `class_id` ngoài phạm vi → `404`.
- Sắp xếp: số cảnh báo mở của học viên giảm dần, rồi `detected_at` mới nhất.
- `data`: `{ items, total, page, page_size, by_signal: {signal: n}, by_level: {high|medium: n} }` (đếm trên cùng bộ lọc trước
  khi áp `signal`/`level`, để hiện số trên tab lọc). Mỗi item:
  `{ id, signal, student_alert_level, student_open_alerts, status, reason, metadata, detected_at, evaluated_at, resolved_at?,
  resolution_reason?, dismissed_at?, dismissed_by?, dismiss_note?, student: {id, name, user_name, avatar_url?},
  class: {id, name, course_id?, course_title?}, parents: [{id, name, avatar_url?, relationship}] }`.
- Hành động trên UI: "Nhắn học viên" / "Nhắn phụ huynh" dùng API hội thoại sẵn có (`POST /api/conversations/direct` với
  `student.id` / `parents[].id`; quy tắc ai được nhắn ai giữ nguyên của API đó). "Bỏ qua" dùng route dưới.

`POST /api/teachers/me/student-alerts/:id/dismiss` body (tuỳ chọn) `{ "note": "..." }` (≤ 500 ký tự, không bắt buộc) →
`data` = item như trên với `status = "dismissed"`. Thứ tự kiểm: `404` cảnh báo ngoài phạm vi hoặc học viên không còn học lớp →
`409 CLASS_ARCHIVED` lớp đã lưu trữ → `409 STUDENT_ALERT_NOT_OPEN` khi đã đóng; `400 ERR_VALIDATION` note quá dài;
`400 ERR_INVALID_ID`.

`POST /api/teachers/me/student-alerts/recompute?class_id=` → `{ class_id, opened, updated, closed }`. Thiếu `class_id` `400`;
lớp ngoài phạm vi `404`; lớp đã lưu trữ `409 CLASS_ARCHIVED`; mỗi lớp tối đa 1 lần/phút, gọi dày hơn `429 ERR_RATE_LIMITED`.

#### Danh sách học viên kèm chỉ số

`GET /api/teachers/me/student-insights?class_id=&course_id=&alert_level=&signal=&q=&sort=&order=&page=1&page_size=20`

- Mỗi dòng là một cặp (học viên, lớp) vì chỉ số tính theo lớp. `q`: tìm tên/username không phân biệt hoa thường và dấu.
- `alert_level`: `high` | `medium` | `none` | `any` (≥ 1 cảnh báo mở). `signal`: có cảnh báo mở của tín hiệu đó.
- `sort`: `alert_level` (mặc định, = số cảnh báo mở, mặc định giảm dần) | `open_alerts` | `name` | `class` | `attendance_rate` |
  `submission_rate` | `avg_score` | `last_active` | `enrolled_at`; `order`: `asc` | `desc` (mặc định `asc`, trừ hai khoá cảnh báo).
  Giá trị chưa có dữ liệu (null) luôn xếp cuối. `last_active` sắp theo đúng giá trị hiển thị (ngày học gần nhất trong 90 ngày,
  không sớm hơn ngày vào lớp). Sai khoá → `400 INVALID_INSIGHT_FILTER`.
- Một câu SQL gộp cho lọc + sắp xếp + phân trang + tổng; ngày học gần nhất và chuỗi ngày học chỉ tính cho dòng của trang (trừ
  khi sắp theo `last_active`). Trang vượt quá cuối trả `items: []` với `total` đúng.
- Item: `{ student, class, enrolled_at, metrics, alert_level, open_alerts, signals: [..], last_active_date, inactive_days,
  current_streak, has_parent }`, với `metrics = { attendance_rate, attended_sessions, absent_sessions, excused_sessions,
  submission_rate, due_assignments, submitted_assignments, avg_score, graded_assignments }`:
  - `attendance_rate` = (có mặt + đi muộn) / (có mặt + đi muộn + vắng) × 100 trên buổi đã điểm danh, chưa huỷ (1 chữ số thập
    phân; `excused` không tính); `null` khi chưa có buổi điểm danh.
  - `submission_rate` = số bài đã nộp / số bài đã hết hạn (hạn sau ngày vào lớp) × 100; `null` khi chưa có bài hết hạn.
  - `avg_score` = trung bình điểm cao nhất của từng bài đã chấm (0-100); `null` khi chưa có bài chấm.

#### Hồ sơ học tập (tab)

Mọi route nhận `class_id` tuỳ chọn để thu hẹp về một lớp; chỉ trả dữ liệu của các lớp trong phạm vi mà học viên đang học.

- `GET /api/teachers/me/student-insights/:studentId` — Tổng quan: `{ student, classes: [{ class, class_status, enrolled_at,
  metrics, alert_level, open_alerts: [alert...] }], streak (như /student/learning-streak), parents, has_parent }`.
- `GET .../:studentId/assignments?page=&page_size=` — Bài tập (mới nhất trước): `{ items: [{ assignment_id, title, type, class,
  deadline, status, submissions, best_score, last_submitted_at, last_verdict }], total, page, page_size }`. `status`:
  `submitted` (có bài nộp đúng hạn) | `late` (chỉ nộp muộn) | `missed` (hết hạn, chưa nộp) | `pending` (chưa tới hạn/không hạn) |
  `not_required` (hạn trước ngày vào lớp).
- `GET .../:studentId/attendance?page=&page_size=` — Điểm danh: buổi đã tới ngày (mới nhất trước, gồm buổi huỷ):
  `{ summary: metrics (chỉ phần điểm danh), items: [{ session_id, session_number, topic?, date, start_time, end_time,
  session_status, class, attendance (present|late|absent|excused|not_recorded), late_minutes, absence_requests: [{ id, status,
  reason, requester_role, created_at, reviewed_at?, review_note? }] }], total, page, page_size }`.
- `GET .../:studentId/grades` — Điểm số: `{ classes: [{ class, grades: [{ id, column_id?, title, grade_type, score, max_score,
  weight, graded_at, feedback? }], final_grade: { weighted_average, letter_grade?, gpa?, rank?, status, finalized_at? } | null }] }`.
- `GET .../:studentId/progress` — Tiến độ học: ghi danh vào khoá của các lớp: `{ courses: [{ course_id, course_title,
  progress_percentage, completed_lessons, total_lessons, video_watched_seconds, time_spent_seconds, enrolled_at,
  last_accessed_at, completed_at }] }`.
- `GET .../:studentId/ai-evaluations?page=&page_size=` — Đánh giá AI: `{ items: [{ id, source_type, session_title,
  context_title, class_id?, course_id?, overall_score, focus_score, engagement_score, comprehension_score, discipline_score,
  performance_band, risk_level, ai_analysis, session_started_at, created_at }], total, page, page_size }`. Ghi chú riêng của
  phụ huynh không trả cho giảng viên.

Lỗi chung: `400 ERR_INVALID_ID` (id sai định dạng), `401 ERR_UNAUTHORIZED`, `404 ERR_NOT_FOUND` (ngoài phạm vi).

#### Ngưỡng cảnh báo (màn cài đặt)

Bốn lớp, cấp dưới thắng: **học viên trong lớp > lớp > giảng viên > mặc định hệ thống** (không có mặc định cấp tổ chức ở bản này).
Cấp "giảng viên" áp cho một lớp là dòng của **giảng viên chính** lớp (`teacher_classes.role = primary`, lớp chưa có thì người
tạo lớp). Giảng viên khác của lớp sửa được cấp lớp/học viên.

Trường (mọi trường `null` = kế thừa cấp trên): `absent_enabled`, `absent_consecutive` (1-20, mặc định 2), `missed_enabled`,
`missed_consecutive` (1-20, 2), `score_drop_enabled`, `score_drop_percent` (5-100, 20), `score_window` (2-10, 3),
`inactive_enabled`, `inactive_days` (2-60, 7), `ai_needs_attention_enabled`, `no_parent_enabled` (mặc định mọi `*_enabled` = true).

| Route | Ghi chú |
|---|---|
| `GET /api/teachers/me/alert-thresholds` | cấp giảng viên của người gọi |
| `PUT /api/teachers/me/alert-thresholds` | ghi THAY toàn bộ dòng (gửi `null` để bỏ ghi đè). Cần là giảng viên: vai hệ thống TEACHER, hoặc đang quản lý ít nhất một lớp (kể cả chủ/quản trị tổ chức); không thì `403 NOT_TEACHER` |
| `GET|PUT|DELETE /api/teachers/me/alert-thresholds/classes/:classId` | cấp lớp; PUT/DELETE cần lớp chưa lưu trữ |
| `GET|PUT|DELETE /api/teachers/me/alert-thresholds/classes/:classId/students/:studentId` | cấp học viên (đang học lớp) |

Response: `{ scope, teacher_id?, class_id?, student_id?, values (dòng của chính cấp này, null = chưa ghi đè), inherited (giá trị
nếu cấp này không ghi đè gì), effective (đang áp), sources: {field: default|teacher|class|student}, defaults, updated_at? }`.
DELETE trả response của cấp đó sau khi xoá. Lỗi: giá trị ngoài miền `400 INVALID_ALERT_THRESHOLD` kèm `field`, `min`, `max`
trong body lỗi (kiểm duy nhất ở service); body không phải JSON `400 ERR_INVALID_REQUEST`; lớp/học viên ngoài phạm vi `404`; lớp đã lưu
trữ `409 CLASS_ARCHIVED`. Đổi ngưỡng có hiệu lực ở lượt tính kế tiếp (hoặc gọi recompute); tắt một tín hiệu đóng cảnh báo đang mở
với `signal_disabled`; cảnh báo không còn đạt ngưỡng mới đóng với `threshold_changed`.

#### Chuỗi ngày học và nhắc học kiểu Duolingo

"Học" trong một ngày (giờ VN) — chốt 04/12: tiến độ bài/video (`lesson_progress.last_accessed_at` của bài đã bắt đầu,
`lesson_progress.completed_at`, mở trình phát `learning_sessions`), nộp bài tập (`submissions`), tham gia buổi học (vào phòng
live `participants.joined_at`, hoặc điểm danh có mặt/đi muộn `session_attendances`). Không tính làm quiz riêng lẻ, không có
đóng băng chuỗi. Chuỗi hiện tại = số ngày liên tiếp kết thúc ở hôm nay hoặc hôm qua (hôm nay chưa học thì chuỗi còn tới hết
ngày). `/api/gamification/streak/me` và hồ sơ công khai đọc cùng nguồn này.

`GET /api/student/learning-streak` (vai đang hoạt động là học sinh; khác → `403 NOT_STUDENT`) → `{ current_streak,
longest_streak (trong 400 ngày), last_active_date, inactive_days, active_today, at_risk (còn chuỗi nhưng hôm nay chưa học),
reminder_stage: none|gentle|strong, last_7_days: [{date, active}], activities: [..] }`. Chỉ đọc của chính mình.

Job `learning_inactivity_reminders` (mỗi giờ; chỉ gửi từ 18:00 giờ VN) cho học viên đang học ít nhất một lớp active. Số ngày nghỉ
= hôm nay − ngày học hiệu lực (ngày học gần nhất, không sớm hơn ngày vào lớp gần nhất):
- ngày 1-2: nhắc nhẹ cho học viên ("Chuỗi N ngày học sắp mất!"); từ ngày 3: nhắc mạnh hơn; tối đa **1 nhắc/ngày** mỗi học viên;
  thôi nhắc sau 30 ngày. Loại thông báo `streak` (đã có), `reference_type = learning_streak`, `reference_id` = id học viên,
  `data = { inactive_days, last_active_date, current_streak, stage }`. Học viên tắt `push_streak_reminders` vẫn có bản ghi trong
  hộp thông báo nhưng không nhận sự kiện realtime (cùng quy ước các loại khác, `notification_push_preferences.go`). Học viên đã có
  lượt nhắc hôm nay được bỏ qua trước khi đọc hoạt động học (các lượt 19h-23h không tính lại).
- ngày 7: báo phụ huynh có liên kết active **được xem tiến độ**, **một lần mỗi đợt nghỉ** (job lỡ thì bù tới ngày 10). Loại mới
  `child_inactive`, `reference_type = user`, `reference_id` = id con, `data = { child_id, child_name, inactive_days,
  last_active_date, since_enrollment }`. Con chưa học lần nào kể từ khi vào lớp (`since_enrollment = true`) thì nội dung là
  "... chưa có hoạt động học kể từ khi vào lớp ngày X". Cùng lúc giảng viên thấy học viên trong "Học viên cần chú ý" qua tín hiệu `inactive` (ngưỡng mặc định 7).
- "Push" hiện là thông báo trong app + sự kiện WebSocket `notification` (hệ thống chưa có kênh FCM/APNs).
- Idempotent/đa instance: khoá Redis theo giờ + sổ `learning_inactivity_notices` với `notice_key` duy nhất
  (`student:<id>:<ngày VN>`, `parent:<học viên>:<phụ huynh>:<ngày học gần nhất>`), ghi cùng transaction với thông báo (id thông
  báo tất định).

#### Dữ liệu / migration

Chỉ THÊM 3 bảng (AutoMigrate lúc khởi động, idempotent, backend cũ vẫn chạy) và một index
`idx_session_attendances_updated_at` trên bảng sẵn có (`CREATE INDEX IF NOT EXISTS`, post-migration):
- `student_alert_thresholds` (`scope` teacher|class|student, `teacher_id`/`class_id`/`student_id`, các cột ngưỡng nullable,
  `updated_by`); unique partial `uq_alert_threshold_teacher (teacher_id) WHERE scope='teacher'`, `uq_alert_threshold_class
  (class_id) WHERE scope='class'`, `uq_alert_threshold_student (class_id, student_id) WHERE scope='student'`; CHECK
  `chk_alert_threshold_scope_keys` (đúng khoá cho từng cấp).
- `student_alerts` (`class_id`, `student_id`, `signal`, `occurrence_key`, `status`, `reason`, `metadata` jsonb, `detected_at`,
  `evaluated_at`, `resolved_at`, `resolution_reason`, `dismissed_at`, `dismissed_by`, `dismiss_note`, `cleared_at`); unique
  partial `uq_student_alerts_open (class_id, student_id, signal) WHERE status='open'`, unique `uq_student_alerts_occurrence
  (class_id, student_id, signal, occurrence_key)`.
- `learning_inactivity_notices` (`notice_key` unique, `student_id`, `recipient_id`, `kind` student_gentle|student_strong|parent,
  `inactive_days`, `last_active_date`, `notification_id`, `sent_at`).

Loại thông báo mới `child_inactive` trong `model.NotificationTypes`: CHECK `chk_notifications_notification_type` được đồng bộ
lúc khởi động. Nếu backend bản CŨ khởi động lại trên DB dùng chung, nó đồng bộ CHECK về danh sách cũ (NOT VALID rồi VALIDATE;
dòng `child_inactive` đã có làm VALIDATE thất bại nên constraint giữ NOT VALID, bản cũ vẫn chạy); trong khoảng đó INSERT
`child_inactive` mới bị DB từ chối (job ghi log, transaction ghi sổ rollback nên lượt sau gửi lại) cho tới khi bản mới khởi
động lại.

### Học viên của tổ chức (ORG-2.x, 05/12/2026)

Màn học viên cho chủ / quản trị / giáo vụ của tổ chức, nằm dưới `/organizations/:organization_id/...`. Mọi response thành công
dạng `{ "message": "success", "data": ... }`; lỗi `{ code, message }`.

**Cổng quyền (mọi route dưới đây).** `RequireOrgAnyPermission` với `TRACKING_VIEW_ORG_STUDENTS` | `ORG_STUDENTS_VIEW` |
`ORG_STUDENTS_MANAGE` (MANAGE ngụ ý VIEW) | `ORG_STUDENT_ALERTS_MANAGE`; riêng hồ sơ tổng quan `GET .../students/:studentId` nhận thêm
`ORG_FINANCE_VIEW` (chỉ khối học phí, xem dưới). Người gọi phải có org role active trong ĐÚNG tổ chức trên URL và tổ chức đó là `active_org_id` của
token (khác -> `403`). Service kiểm lại bằng `orgAllows` (tổ chức đã xoá mềm / không `active` không cấp quyền; admin hệ thống không
được nâng quyền, như tính năng giảng viên). ORG_OWNER, ORG_ADMIN, ORG_ACADEMIC được phép; ORG_ACCOUNTANT, ORG_TEACHER, ORG_STUDENT,
người ngoài, chủ tổ chức khác: `403` (ORG_ACCOUNTANT chỉ vào được hồ sơ tổng quan, dạng chỉ học phí). `organization_id` sai định
dạng hoặc uuid rỗng: `400 ERR_INVALID_ID` (không bao giờ rơi về phạm vi giảng viên của người gọi). Tổ chức khoá phí sàn: các route đọc vẫn mở (chỉ đọc), route ghi bị lớp khoá phí sàn chặn
`403 PLATFORM_FEE_EXPIRED`. Không trả email / số điện thoại học viên ở bất kỳ route nào.

**Phạm vi dữ liệu.** Chỉ dữ liệu phát sinh trong tổ chức: lớp có `classes.organization_id` = tổ chức (kể cả lớp lưu trữ khi
đọc lịch sử), khoá có `courses.organization_id` = tổ chức (cột của ORG-1.1; chưa có cột thì bỏ nhánh khoá). Lớp cá nhân của
giảng viên đồng thời là nhân sự tổ chức và lớp của tổ chức khác **không** bao giờ lọt vào; `class_id` ngoài tổ chức -> `404`.

#### `GET /organizations/:organization_id/students` — danh bạ học viên (ORG-2.1)

Học viên = người giữ vai `ORG_STUDENT` active của tổ chức, HOẶC đang học (`student_classes` active) một lớp của tổ chức, HOẶC đã
ghi danh (`enrollments`) một khoá của tổ chức. Mỗi người một dòng.

Query: `q` (tên / tên đăng nhập, không phân biệt hoa thường và dấu, `%`/`_` khớp literal; điều kiện nằm ngay trong truy vấn danh bạ), `class_id`, `alert_level`
(`high` | `medium` | `none` | `any`; mức theo lớp nặng nhất), `sort` (`name` mặc định | `alerts` | `joined_at`), `order`
(`asc` | `desc`; `alerts` mặc định giảm dần), `page`, `page_size`. Giá trị sai -> `400 INVALID_INSIGHT_FILTER`.

```json
{ "items": [ { "student": { "id": "…", "name": "Trần Hải Long", "user_name": "hailong", "avatar_url": null },
    "is_member": false, "class_count": 2, "active_class_count": 1, "course_count": 0,
    "open_alerts": 2, "alert_level": "high", "joined_at": "2026-11-05T09:00:00+07:00" } ],
  "total": 4, "page": 1, "page_size": 20 }
```

`open_alerts` / `alert_level` chỉ tính cảnh báo đang mở ở lớp của tổ chức. `joined_at` = sớm nhất của lúc được cấp vai, vào lớp,
ghi danh khoá.

#### `GET /organizations/:organization_id/students/classes` — lớp của tổ chức để lọc

`data`: `[ { "id", "name" } ]` (lớp `active` và `archived` của tổ chức).

#### `GET /organizations/:organization_id/students/:studentId` — hồ sơ tổng quan (ORG-2.2)

Học viên phải thuộc danh bạ của tổ chức (như `GET /students`), không thì `404 ERR_NOT_FOUND`. Chỉ dữ liệu phát sinh trong tổ chức:

- `classes`: lớp của tổ chức (kể cả lưu trữ) mà học viên đang học, kèm chỉ số (chuyên cần, tỉ lệ nộp, điểm TB), mức cảnh báo và
  cảnh báo đang mở — cùng DTO với `GET /teachers/me/student-insights/:studentId`. Lớp cá nhân của giảng viên, lớp của tổ chức khác
  không bao giờ có mặt (kể cả khi người gọi vừa là chủ tổ chức vừa dạy lớp cá nhân đó).
- `courses`: ghi danh khoá thuộc tổ chức (`courses.organization_id`) kèm tiến độ.
- `parents` / `has_parent`: phụ huynh có liên kết `active`. Liên kết phụ huynh - học viên là của **toàn nền tảng** (không gắn tổ chức):
  tổ chức thấy mọi phụ huynh đang liên kết của học viên thuộc danh bạ.
- `fees_visible` / `fees`: đơn hàng (`orders`) có mục thuộc tổ chức (`order_items.class_id` là lớp của tổ chức, hoặc khoá của tổ chức).
  Mỗi đơn chỉ liệt kê và cộng `amount` các mục của tổ chức; mục khoá cá nhân / tổ chức khác trong cùng đơn không hiện. `orders` liệt kê
  đơn ở **mọi trạng thái** (`pending`, `completed`, `cancelled`, `refunded`, ...); `total_paid` chỉ cộng `amount` các đơn `completed`.
  Chỉ trả khi người gọi có `ORG_FINANCE_VIEW` hoặc `ORG_STUDENTS_MANAGE`; không thì `fees_visible=false`, `fees=null`. Tối đa 200 mục mới nhất.
- `fees_only`: `true` khi người gọi chỉ có quyền học phí (`ORG_FINANCE_VIEW`, vd ORG_ACCOUNTANT) mà không có quyền đọc học viên: chỉ
  trả nhận diện (`student`, `is_member`, `joined_at`) và `fees`; `classes`, `courses`, `parents` luôn rỗng, `has_parent=false` (không
  điểm, điểm danh, cảnh báo). Các tab chi tiết vẫn `403` với người này.
- Không có chuỗi ngày học (`streak`): đó là hoạt động toàn nền tảng, không phát sinh trong tổ chức.

```json
{ "student": { "id": "…", "name": "…", "user_name": "…" }, "is_member": true, "joined_at": "…",
  "classes": [ { "class": {…}, "class_status": "active", "enrolled_at": "…", "metrics": {…}, "alert_level": "medium", "open_alerts": [] } ],
  "courses": [ { "course_id": "…", "course_title": "…", "progress_percentage": 40, "completed_lessons": 4, "total_lessons": 10, "enrolled_at": "…" } ],
  "parents": [ { "id": "…", "name": "…", "relationship": "parent" } ], "has_parent": true,
  "fees_visible": true,
  "fees": { "orders": [ { "id": "…", "order_number": "ORD-…", "status": "completed", "currency": "VND", "amount": 100000,
      "paid_at": "…", "created_at": "…", "items": [ { "course_id": "…", "course_title": "…", "class_id": "…", "class_name": "…", "final_price": 100000 } ] } ],
    "total_paid": 100000 } }
```

#### Tab chi tiết: `GET /organizations/:organization_id/student-insights/:studentId/{assignments|attendance|grades|progress|ai-evaluations}`

Cùng handler, query (`class_id`, `page`, `page_size`) và response với `GET /teachers/me/student-insights/:studentId/...`, nhưng chỉ xét lớp
của tổ chức. Tab tiến độ (`progress`) chỉ gồm khoá **thuộc tổ chức** (`courses.organization_id` = tổ chức): lớp của tổ chức gắn khoá cá
nhân của giảng viên không làm lộ tiến độ khoá đó; DB chưa có cột `courses.organization_id` thì tab trả `courses: []`. `last_active_date`
(chỉ số "không học") tính từ hoạt động học trên **toàn nền tảng** của học viên, không riêng trong tổ chức. `class_id` ngoài tổ chức, học viên không học lớp nào của tổ chức, hoặc người gọi không có quyền: `404`. Đánh giá AI chỉ
lấy buổi của lớp (bỏ bài video theo khoá không gắn lớp). Học viên chỉ là thành viên / chỉ ghi danh khoá (chưa học lớp) nhận `404` ở các tab
này; web chỉ hiện tab khi tổng quan có lớp.

#### Cảnh báo sớm của tổ chức (ORG-2.3)

Job nền Asynq của "Học viên cần chú ý" (`student_alert_daily_sweep` 06:00 VN, `student_alert_recent_sessions` mỗi 10 phút) quét mọi
lớp `active` kể cả lớp của tổ chức, nên cảnh báo của lớp tổ chức luôn có sẵn: vắng N buổi liên tiếp (`absent_streak`), không nộp N
bài quá hạn liên tiếp (`missed_assignments`), điểm bài tập tụt (`score_drop`), không học (`inactive`), AI cần chú ý, chưa có phụ
huynh — ngưỡng mặc định và ý nghĩa từng tín hiệu xem bảng "Tín hiệu cảnh báo" ở mục trên. Các route dưới đây dùng lại handler và response
của `/teachers/me/...` nhưng chỉ xét lớp của tổ chức (lớp cá nhân của người gọi, lớp tổ chức khác không bao giờ có mặt; `class_id`
ngoài tổ chức: `404`).

| Route | Quyền |
|---|---|
| `GET /organizations/:organization_id/student-alerts?class_id=&course_id=&student_id=&signal=&level=&status=&page=&page_size=` | một trong các quyền đọc học viên |
| `POST /organizations/:organization_id/student-alerts/:id/dismiss` `{note?}` | `ORG_STUDENT_ALERTS_MANAGE` |
| `POST /organizations/:organization_id/student-alerts/recompute` (không `class_id`: mọi lớp `active` của tổ chức, bỏ lớp khoá phí sàn; có `class_id`: một lớp) | `ORG_STUDENT_ALERTS_MANAGE` |
| `GET\|PUT /organizations/:organization_id/alert-thresholds` (ngưỡng mặc định của TỔ CHỨC, `scope = "org"`) | đọc: các quyền đọc; ghi: `ORG_STUDENT_ALERTS_MANAGE` |
| `GET\|PUT\|DELETE /organizations/:organization_id/alert-thresholds/classes/:classId` | như trên |
| `GET\|PUT\|DELETE /organizations/:organization_id/alert-thresholds/classes/:classId/students/:studentId` | như trên |

Tính lại toàn tổ chức giới hạn 1 lần/phút/tổ chức (`429 ERR_RATE_LIMITED`).

- Có hàng đợi Asynq: xếp task `student_alert_recompute_org` (timeout 15 phút, không retry, duy nhất theo tổ chức trong 20 phút) và
  trả **`202`** `{ queued: true, deduped, errors: 0, classes: 0, opened: 0, updated: 0, closed: 0 }`. `deduped: true` khi tổ chức đã
  có task (không xếp thêm). **Cửa sổ 202 giả:** task lỗi / bị huỷ thì khoá duy nhất không được nhả, bấm lại trong phần còn lại của 20
  phút vẫn nhận `202 deduped` mà không task nào chạy; sau đó bấm lại được, job 06:00 cũng bắt kịp. Worker giữ khoá Redis theo tổ
  chức (hai lượt cùng tổ chức không chạy chồng), duyệt lớp theo lô 200, tra khoá phí sàn một lượt mỗi lô, lớp lỗi được đếm rồi đi tiếp.
- Có hàng đợi nhưng xếp lỗi (Redis hỏng): **`503 ERR_QUEUE_UNAVAILABLE`**, không chạy đồng bộ thay.
- Môi trường không cấu hình Asynq: chạy đồng bộ (tối đa 2 phút), trả `200` `{ queued: false, deduped: false, classes, opened,
  updated, closed, errors }` (`errors` = số lớp tính lỗi, bị bỏ qua).

**Nhật ký tổ chức.** `PUT .../alert-thresholds` (đích `organization`), `PUT|DELETE .../alert-thresholds/classes/:classId` (đích `class`),
`PUT|DELETE .../alert-thresholds/classes/:classId/students/:studentId` (đích `user` = học viên, `metadata.class_id`) ghi
`student_alert_threshold.update`; `POST .../student-alerts/recompute` ghi `student_alert.recompute` (đích `organization`,
`metadata.queued` / `metadata.deduped`; 503 không ghi). Cả hai gắn `organization_id` trên URL và có trong
ô lọc nhật ký tổ chức.

**Ngưỡng 5 cấp** (cấp dưới thắng): học viên trong lớp > lớp > **tổ chức** > giảng viên chính của lớp > mặc định hệ thống. Cấp tổ chức
chỉ áp cho lớp của tổ chức và đè ngưỡng mặc định riêng của giảng viên chính trên lớp đó (quyết định 05/12); lớp cá nhân không có cấp tổ
chức. Bỏ ngưỡng cấp tổ chức (về kế thừa): `PUT /organizations/:organization_id/alert-thresholds` với mọi trường `null` (không có
`DELETE` cho cấp tổ chức). Response `AlertThresholdsResponse` có `scope` thêm giá trị `org` (kèm `organization_id`) và `sources` thêm giá
trị `org`; `inherited` của cấp lớp / học viên đã gộp cả cấp tổ chức. Bảng `student_alert_thresholds`: thêm cột `organization_id`,
unique partial `uq_alert_threshold_org (organization_id) WHERE scope='org'`, CHECK `chk_alert_threshold_scope_keys` thêm nhánh `org`
(post-migration `student_alert_threshold_org_migration.go` sửa CHECK trên DB cũ, idempotent). Đổi ngưỡng tổ chức có hiệu lực ở lượt quét
kế tiếp hoặc ngay khi gọi tính lại.

Lớp khoá phí sàn: đọc cảnh báo / ngưỡng vẫn mở (chỉ đọc); bỏ qua cảnh báo, tính lại, ghi ngưỡng nhận `403 PLATFORM_FEE_EXPIRED`.

---

## Phân tích tính năng còn thiếu

### 1. SCHEDULING & TIMETABLE (Lịch học)

#### ❌ Thiếu: Class Timetable / Recurring Schedule

**Vấn đề:** Hiện tại chỉ có `start_date`/`end_date` cho class, không có lịch học định kỳ.

**Cần thêm:**

```
Model: ClassSchedule
- id: UUID
- class_id: UUID (FK)
- day_of_week: int (0-6, 0=Sunday)
- start_time: TIME (VD: 14:00)
- end_time: TIME (VD: 15:30)
- room: string (optional)
- is_active: bool
- effective_from: DATE
- effective_until: DATE (nullable)
```

**APIs cần tạo:**

| Method | Path | Mô tả |
|--------|------|-------|
| POST | `/api/classes/:id/schedules` | Tạo lịch học định kỳ |
| GET | `/api/classes/:id/schedules` | Lấy lịch học của class |
| PUT | `/api/classes/:id/schedules/:scheduleId` | Cập nhật lịch |
| DELETE | `/api/classes/:id/schedules/:scheduleId` | Xóa lịch |
| GET | `/api/classes/:id/timetable` | Lấy timetable tuần/tháng |
| GET | `/api/me/timetable` | Lấy timetable cá nhân |

**`GET /api/me/timetable` — nguồn lớp (dạy tự do vs tổ chức):**

Mỗi mục trong `entries` (của cả `/api/me/timetable`, `/api/classes/:id/timetable` và timetable phụ huynh) có thêm:

| Field | Kiểu | Ý nghĩa |
|-------|------|---------|
| `organization_id` | uuid, bỏ trống | Tổ chức sở hữu lớp. Không có = lớp cá nhân của giảng viên (dạy tự do) |
| `organization_name` | string, bỏ trống | Tên tổ chức. Tổ chức đã xoá mềm: vẫn có `organization_id`, không có tên |

Query params lọc (tuỳ chọn, dùng được cùng `sessions_from`/`sessions_to`, áp dụng cho cả giảng viên và học viên):

| Param | Ý nghĩa |
|-------|---------|
| `organization_id=<uuid>` | Chỉ lớp của tổ chức đó |
| `scope=personal` | Chỉ lớp cá nhân (không thuộc tổ chức) |
| (không gửi) | Mọi lớp, như trước |

`400` khi `organization_id` không phải UUID, `scope` khác `personal`, hoặc gửi cả hai. Kiểm tra trùng giờ khi tạo buổi vẫn tính chung mọi lớp của giảng viên, không phân biệt nguồn lớp.

---

#### ❌ Thiếu: Calendar View API

**Cần thêm:**

| Method | Path | Mô tả |
|--------|------|-------|
| GET | `/api/calendar` | Lấy events trong khoảng thời gian |
| GET | `/api/calendar/availability` | Kiểm tra slot trống |
| GET | `/api/calendar/conflicts` | Kiểm tra conflicts |

**Query params:**
- `start_date`: RFC3339
- `end_date`: RFC3339
- `types`: livestream,assignment,class (filter)
- `class_id`: filter theo class

---

#### ❌ Thiếu: Reminder Settings API

**Model: ReminderSetting**
```
- id: UUID
- user_id: UUID (FK)
- event_type: string (class|livestream|assignment|quiz)
- remind_before_minutes: int[] (VD: [30, 60, 1440])
- channels: string[] (email, push, sms)
- is_enabled: bool
```

**APIs cần tạo:**

| Method | Path | Mô tả |
|--------|------|-------|
| GET | `/api/reminders/settings` | Lấy cài đặt reminder |
| PUT | `/api/reminders/settings` | Cập nhật cài đặt |
| GET | `/api/reminders/upcoming` | Lấy events sắp tới |

---

### 2. ATTENDANCE (Điểm danh)

#### ❌ Thiếu: Time-based Attendance

**Vấn đề:** Chỉ có `date`, không track giờ đến/về.

**Cần cập nhật Model:**
```
Attendance (update)
+ check_in_time: TIMESTAMP (giờ đến)
+ check_out_time: TIMESTAMP (giờ về)
+ expected_time: TIME (giờ dự kiến)
+ late_minutes: int (số phút đi muộn)
+ early_leave_minutes: int (số phút về sớm)
+ location: string (online/offline/room)
+ device_info: jsonb (thiết bị điểm danh)
+ verified_by: UUID (teacher xác nhận)
```

**APIs cần thêm:**

| Method | Path | Mô tả |
|--------|------|-------|
| POST | `/api/classes/:id/attendances/check-in` | Student tự check-in |
| POST | `/api/classes/:id/attendances/check-out` | Student tự check-out |
| GET | `/api/classes/:id/attendances/today` | Attendance hôm nay |
| GET | `/api/classes/:id/attendances/stats` | Thống kê điểm danh |
| GET | `/api/me/attendances` | Lịch sử điểm danh của tôi |
| POST | `/api/livestream/:id/auto-attendance` | Điểm danh tự động từ livestream |

---

### 3. ASSIGNMENT & SUBMISSION

#### ❌ Thiếu: Late Submission Handling

**Cần cập nhật Model:**
```
Assignment (update)
+ allow_late_submission: bool
+ late_penalty_percent: int (VD: 10 = -10% per day)
+ max_late_days: int
+ grace_period_minutes: int (VD: 15 phút không tính muộn)
```

**APIs cần thêm:**

| Method | Path | Mô tả |
|--------|------|-------|
| POST | `/api/assignments/:id/extension-request` | Xin gia hạn |
| GET | `/api/assignments/:id/extension-requests` | Lấy yêu cầu gia hạn |
| POST | `/api/assignments/:id/extension-requests/:reqId/approve` | Duyệt gia hạn |
| POST | `/api/assignments/:id/extension-requests/:reqId/reject` | Từ chối gia hạn |

---

#### ❌ Thiếu: Auto-submit on Timeout

**Cần thêm logic:**
- Backend queue task để auto-submit khi hết giờ
- WebSocket event thông báo sắp hết giờ

---

### 4. QUIZ

#### ❌ Thiếu: Quiz CRUD APIs

**Hiện tại:** Có model Quiz nhưng không thấy handler/router đầy đủ.

**APIs cần tạo:**

| Method | Path | Mô tả |
|--------|------|-------|
| POST | `/api/quizzes` | Tạo quiz |
| GET | `/api/quizzes` | Lấy quizzes |
| GET | `/api/quizzes/:id` | Chi tiết quiz |
| PUT | `/api/quizzes/:id` | Cập nhật quiz |
| DELETE | `/api/quizzes/:id` | Xóa quiz |
| POST | `/api/quizzes/:id/questions` | Thêm câu hỏi |
| PUT | `/api/quizzes/:id/questions/:qId` | Cập nhật câu hỏi |
| DELETE | `/api/quizzes/:id/questions/:qId` | Xóa câu hỏi |
| POST | `/api/quizzes/:id/start` | Bắt đầu làm quiz |
| POST | `/api/quizzes/:id/submit` | Nộp quiz |
| GET | `/api/quizzes/:id/results` | Kết quả quiz |
| GET | `/api/quizzes/:id/attempts` | Lịch sử làm quiz |

---

### 5. COURSE PROGRESS

> **Trạng thái (2026-09-15):** các API dưới đây **chưa tồn tại**. `progress_router.go`,
> `extension_router.go`, `calendar_router.go` là file **comment 100%** — chúng khai báo
> `ProgressHandler` / `ExtensionHandler` / `CalendarHandler` / `ReminderHandler` nhưng
> **không handler nào trong 4 cái đó được implement** (0/4). Bảng "API cần thêm" bên dưới
> vì vậy vẫn đúng là *cần thêm*, không phải *đã có nhưng bị comment*.
>
> Hai thứ **đã** tồn tại và không nên thêm trùng:
> - `PUT /api/lessons/:lessonId/progress` (`EnrollmentHandler.UpdateLessonProgress`) — đường ghi tiến độ duy nhất, đã có kiểm tra quyền.
> - `POST /api/progress` (`EnrollmentHandler.TrackProgressBeacon`) — adapter cho `sendBeacon`, gọi lại cùng logic ghi ở trên.
>
> Ba thứ trùng tên ở nơi khác cần tránh tạo lại: `GET|PUT /api/reminders/settings` đã sống trong
> `schedule_router.go` (dùng `ScheduleHandler.GetReminderSettings` / `UpdateReminderSetting`);
> lớp `PersonalEvent` (`personal_events`) đã có ở `personal_event_routes.go`;
> `lesson_progress` model đã có ở `internal/model/enrollment.go`.

#### ❌ Thiếu: Time Spent Tracking

**Cần cập nhật/tạo Model:**
```
LessonProgress (update hoặc tạo mới)
+ time_spent_seconds: int
+ last_position_seconds: int (video position)
+ views_count: int
+ completed_at: TIMESTAMP
```

**APIs cần thêm:**

| Method | Path | Mô tả |
|--------|------|-------|
| POST | `/api/lessons/:id/track-time` | Track thời gian học |
| GET | `/api/courses/:id/my-progress` | Tiến độ khóa học |
| GET | `/api/me/learning-stats` | Thống kê học tập |

---

### 6. REPORTS & ANALYTICS

#### ❌ Thiếu: Teacher/Admin Reports

| Method | Path | Mô tả |
|--------|------|-------|
| GET | `/api/reports/class/:id/attendance` | Báo cáo điểm danh class |
| GET | `/api/reports/class/:id/grades` | Báo cáo điểm class |
| GET | `/api/reports/class/:id/engagement` | Báo cáo tương tác |
| GET | `/api/reports/student/:id` | Báo cáo học sinh |
| GET | `/api/reports/course/:id/revenue` | Báo cáo doanh thu |
| GET | `/api/reports/organization/overview` | Tổng quan organization |
| POST | `/api/reports/export` | Xuất báo cáo (CSV/PDF) |

---

### 7. STUDENT GRADES

#### ❌ Thiếu: Grade Management

**Model: Grade**
```
- id: UUID
- student_id: UUID
- class_id: UUID
- assignment_id: UUID (nullable)
- quiz_id: UUID (nullable)
- grade_type: string (assignment|quiz|midterm|final|attendance|participation)
- score: float
- max_score: float
- weight: float (trọng số)
- graded_by: UUID
- graded_at: TIMESTAMP
- feedback: text
- is_final: bool
```

**APIs cần tạo:**

| Method | Path | Mô tả |
|--------|------|-------|
| POST | `/api/classes/:id/grades` | Nhập điểm |
| GET | `/api/classes/:id/grades` | Lấy bảng điểm class |
| PUT | `/api/grades/:id` | Cập nhật điểm |
| GET | `/api/classes/:id/grades/student/:studentId` | Điểm của student |
| GET | `/api/me/grades` | Điểm của tôi |
| POST | `/api/classes/:id/grades/calculate-final` | Tính điểm tổng kết |
| POST | `/api/classes/:id/grades/export` | Xuất bảng điểm |

**Sổ điểm theo cột (hợp đồng hiện tại):**

- Điểm gắn cột qua `column_id` (FK `grade_columns`). POST `/classes/:id/grades`, POST `/classes/:id/grades/bulk`, PUT `/grades/:id` nhận `column_id`; điểm gắn cột lấy tên/loại/`max_score`/`weight` theo cột. Thiếu `column_id` (client cũ): nối theo `title` + `grade_type` vào đúng một cột còn sống (nhiều cột trùng: 400 `GRADE_COLUMN_AMBIGUOUS`; không cột nào: điểm rời, `column_id: null`).
- Một điểm còn sống mỗi (học viên, cột), unique index `uq_grades_student_column`. POST đơn lẻ trùng: 409 `GRADE_ALREADY_IN_COLUMN` (dùng PUT). POST bulk: ghi đè điểm đang có của cột (upsert): `score`, `max_score`/`weight`/`title`/`grade_type` (theo cột), `graded_at` và **`graded_by` = người gửi lô** (điểm được ghi lại là của người lưu sau cùng, kể cả khi giá trị không đổi); `feedback` không gửi thì giữ cũ; id dòng điểm giữ nguyên. Hai dòng cùng (học viên, cột) trong một lô: 409.
- PUT `/grades/:id` của điểm gắn cột kiểm theo `max_score` HIỆN TẠI của cột; `max_score`/`weight` gửi kèm bị bỏ qua.
- Cột: `weight` là PHÂN SỐ trong (0, 1] (0.3 = 30%); ngoài khoảng (vd gửi 30 thay vì 0.3): 400 `GRADE_COLUMN_WEIGHT_INVALID` với câu tiếng Việt. Đổi `max_score` của cột đã có điểm: 409 `GRADE_COLUMN_HAS_GRADES` trừ khi gửi `"force": true`; điểm đã nhập GIỮ NGUYÊN số (8/10 thành 8/20), không quy đổi; không bao giờ hạ dưới điểm đã nhập (400 `GRADE_COLUMN_MAX_BELOW_SCORES`). Xoá cột còn điểm: 409 `GRADE_COLUMN_HAS_GRADES`.
- GET `/classes/:id/grades`: `is_finalized`; mỗi học viên đang học một dòng (`grades: []` khi chưa có điểm, `membership_status: "active"`), sau đó người đã nghỉ/hoàn thành/bị gỡ còn điểm (`membership_status` = trạng thái `student_classes` hoặc `"removed"`).
- Điểm tổng kết (thang 10): mỗi cột một điểm (mới nhất theo `graded_at`), chuẩn hoá theo max của cột, nhân `weight` của cột. Điểm rời (không `column_id`) có `title` + `grade_type` khớp đúng một cột còn sống được tính là điểm của cột đó (thang = `max_score` của chính nó).
- Nhóm "khác" (lớp CÓ cột): mọi điểm rời không khớp cột nào (vd điểm bài tập chấm từ màn chấm bài của web, điểm cũ của cột đã xoá) gộp thành MỘT thành phần. Giá trị = trung bình ĐỀU các điểm đó (mỗi cặp `grade_type` + `title` lấy điểm mới nhất, chuẩn hoá thang 10; `weight` lưu trên dòng điểm bị bỏ qua). Trọng số = `max(0, 1 − Σ weight các cột còn sống)`; Σ weight cột ≥ 1 thì nhóm "khác" KHÔNG được tính. Ví dụ: cột 0.3/0.7 điểm 9/9 + ba bài 2/10 → 9; hạ cột thứ hai xuống 0.5 → nhóm "khác" nặng 0.2 → (9·0.3 + 9·0.5 + 2·0.2) / 1.0 = 7.6.
- Lớp KHÔNG có cột: trung bình đều mọi điểm (mỗi `grade_type` + `title` lấy điểm mới nhất). Trung bình chung = Σ(điểm·weight)/Σ weight trên các thành phần học viên có điểm. `grade_type` chỉ là nhãn. Học viên không có thành phần nào: `incomplete`, không xếp hạng.
- Chốt (`POST /classes/:id/final-grades/finalize`): tính lại rồi đóng dấu trong cùng transaction khoá lớp; lớp chưa ai có điểm: 409 `NO_GRADES_TO_FINALIZE`. Sau khi chốt, mọi thao tác ghi điểm/cột/tổng kết (kể cả tính lại, chốt lại): 409 `GRADES_FINALIZED`. Không có đường mở khoá.

---

### 8. TIMEZONE SUPPORT

#### ❌ Thiếu: Timezone Handling

**Cần thêm:**
- Field `timezone` trong User model
- Field `timezone` trong Organization model
- API để set timezone
- Logic convert timezone khi response

| Method | Path | Mô tả |
|--------|------|-------|
| PUT | `/api/me/timezone` | Cập nhật timezone |
| GET | `/api/timezones` | Lấy danh sách timezones |

---

### 9. BULK OPERATIONS

#### ❌ Thiếu: Bulk Schedule Operations

| Method | Path | Mô tả |
|--------|------|-------|
| POST | `/api/classes/:id/bulk-reschedule` | Dời lịch hàng loạt |
| POST | `/api/assignments/bulk-extend` | Gia hạn hàng loạt |
| POST | `/api/classes/:id/bulk-attendance` | Điểm danh hàng loạt |

---

### 10. CLASS SESSIONS (Buổi học cụ thể)

#### ❌ Thiếu: Individual Class Sessions

**Vấn đề:** Không có concept "buổi học" riêng lẻ, chỉ có livestream session.

**Model: ClassSession**
```
- id: UUID
- class_id: UUID
- schedule_id: UUID (từ recurring schedule)
- session_number: int (buổi thứ mấy)
- date: DATE
- start_time: TIME
- end_time: TIME
- status: scheduled|in_progress|completed|cancelled
- topic: string
- notes: text
- materials: jsonb (tài liệu buổi học)
- livestream_session_id: UUID (nullable, link tới livestream)
- created_at, updated_at
```

**APIs cần tạo:**

| Method | Path | Mô tả |
|--------|------|-------|
| GET | `/api/classes/:id/sessions` | Lấy danh sách buổi học |
| POST | `/api/classes/:id/sessions` | Tạo buổi học (ngoài recurring) |
| GET | `/api/classes/:id/sessions/:sessionId` | Chi tiết buổi học |
| PUT | `/api/classes/:id/sessions/:sessionId` | Cập nhật buổi học |
| DELETE | `/api/classes/:id/sessions/:sessionId` | Hủy buổi học |
| POST | `/api/classes/:id/sessions/generate` | Generate sessions từ recurring |

---

### 11. HOMEWORK/OFFLINE ASSIGNMENTS

#### ❌ Thiếu: Homework khác với Live Assignment

**Vấn đề:** Assignment hiện tại gắn với `session_id` (livestream), thiếu homework offline.

**Cần mở rộng:**
- Cho phép `session_id` nullable
- Thêm `class_id` cho homework
- Thêm `type`: live_coding | homework | project

---

### 12. TODO trong code

**File:** `internal/router/user_system_role_router.go`
- Line 23, 27, 42: Thiếu permission middleware cho admin routes

---

## Đề xuất API mới (Tổng hợp)

### Priority 1: Core Scheduling

```
# Class Timetable
POST   /api/classes/:id/schedules
GET    /api/classes/:id/schedules
PUT    /api/classes/:id/schedules/:scheduleId
DELETE /api/classes/:id/schedules/:scheduleId
GET    /api/classes/:id/timetable
GET    /api/me/timetable

# Class Sessions
GET    /api/classes/:id/sessions
POST   /api/classes/:id/sessions
GET    /api/classes/:id/sessions/:sessionId
PUT    /api/classes/:id/sessions/:sessionId
DELETE /api/classes/:id/sessions/:sessionId
POST   /api/classes/:id/sessions/generate

# Calendar
GET    /api/calendar
GET    /api/calendar/availability
GET    /api/calendar/conflicts
```

### Priority 2: Enhanced Attendance

```
POST   /api/classes/:id/attendances/check-in
POST   /api/classes/:id/attendances/check-out
GET    /api/classes/:id/attendances/today
GET    /api/classes/:id/attendances/stats
GET    /api/me/attendances
POST   /api/livestream/:id/auto-attendance
```

### Priority 3: Grade Management

```
POST   /api/classes/:id/grades
GET    /api/classes/:id/grades
PUT    /api/grades/:id
GET    /api/classes/:id/grades/student/:studentId
GET    /api/me/grades
POST   /api/classes/:id/grades/calculate-final
POST   /api/classes/:id/grades/export
```

### Priority 4: Quiz System

```
POST   /api/quizzes
GET    /api/quizzes
GET    /api/quizzes/:id
PUT    /api/quizzes/:id
DELETE /api/quizzes/:id
POST   /api/quizzes/:id/questions
PUT    /api/quizzes/:id/questions/:qId
DELETE /api/quizzes/:id/questions/:qId
POST   /api/quizzes/:id/start
POST   /api/quizzes/:id/submit
GET    /api/quizzes/:id/results
GET    /api/quizzes/:id/attempts
```

### Priority 5: Reports

```
GET    /api/reports/class/:id/attendance
GET    /api/reports/class/:id/grades
GET    /api/reports/class/:id/engagement
GET    /api/reports/student/:id
GET    /api/reports/course/:id/revenue
GET    /api/reports/organization/overview
POST   /api/reports/export
```

### Priority 6: Reminders & Extensions

```
GET    /api/reminders/settings
PUT    /api/reminders/settings
GET    /api/reminders/upcoming
POST   /api/assignments/:id/extension-request
GET    /api/assignments/:id/extension-requests
POST   /api/assignments/:id/extension-requests/:reqId/approve
POST   /api/assignments/:id/extension-requests/:reqId/reject
```

### Priority 7: Learning Progress

```
POST   /api/lessons/:id/track-time
GET    /api/courses/:id/my-progress
GET    /api/me/learning-stats
```

---

## Checklist Implementation

- [ ] Class Schedule (recurring timetable)
- [ ] Class Sessions (individual sessions)
- [ ] Calendar API
- [ ] Enhanced Attendance (check-in/out, time tracking)
- [ ] Grade Management
- [ ] Quiz CRUD + Attempt flow
- [ ] Reports & Analytics
- [ ] Reminder Settings
- [ ] Assignment Extensions
- [ ] Learning Progress Tracking
- [ ] Timezone Support
- [ ] Bulk Operations
- [ ] Permission middleware cho admin routes (TODO in code)

---

## Notes

1. **Timezone:** Nên dùng UTC trong DB, convert ở client hoặc response layer
2. **Scheduled tasks:** Dùng Asynq cho reminders, auto-submit, etc.
3. **WebSocket events:** Cần thêm events cho real-time updates (schedule changes, reminders)
4. **Caching:** Consider Redis cache cho timetable, calendar queries
