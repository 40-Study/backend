# Đánh giá hiệu suất buổi học bằng AI gửi phụ huynh (UC-G8)

Tài liệu đặc tả kỹ thuật cho tính năng tự động đánh giá hiệu suất học tập bằng AI sau mỗi **bài học video** (`learning_sessions`) hoặc **buổi học trực tuyến** (`livestream_sessions`), lưu bền vững vào PostgreSQL, gửi thông báo thời gian thực tới phụ huynh và học sinh, và cho phép người dùng bấm trực tiếp vào để xem báo cáo phân tích chi tiết.

## 1. Kiến trúc tổng thể

```text
[Video ended / End button]             [Teacher ends Live Classroom]
POST /api/learning-sessions/:id/end    POST /api/livestreams/:id/end
           │                                       │
           ▼                                       ▼
   LearningSessionService                  LivestreamService
     onSessionEnded hook                     onSessionEnded hook
           │                                       │
           └──────────────► SessionEvaluationService ◄──────────────┘
                                   │
           ┌───────────────────────┼───────────────────────┐
           ▼                       ▼                       ▼
   Thu thập Telemetry      Chấm điểm đa chiều      Gọi Viettel AI LLM
  - Events / Rewinds       - Focus (0..100)        (DeepSeek-V4-Flash)
  - LessonProgress         - Engagement (0..100)   + Fallback quy tắc
  - Participants / Chat    - Comprehension         khi AI không sẵn sàng
  - Redis StudyAssist      - Discipline
  - Baseline 5 phiên gần   - Timeline 4-6 chặng
                                   │
                                   ▼
                     PostgreSQL `session_evaluations`
                                   │
                                   ▼
                     ParentActivityNotifier + WebSocket
              ┌────────────────────┴────────────────────┐
              ▼                                         ▼
  Phụ huynh (`can_view_progress=true`)              Học sinh
  type: `child_session_evaluated`             type: `session_evaluated`
  → /parent/children/:id?tab=evaluations      → /learning-evaluations
     &eval=:evalId                               ?eval=:evalId
```

## 2. Cơ sở dữ liệu & Kiểm soát quyền

- Bảng `session_evaluations` (`backend/internal/model/session_evaluation.go`), khóa duy nhất `(source_type, source_session_id, student_id)` đảm bảo idempotent.
- Lưu JSONB: `metrics_json`, `timeline_json`, `ai_analysis_json`.
- Theo dõi vòng phản hồi phụ huynh: `notified_parent_count`, `notified_at`, `parent_viewed_at`, `parent_viewed_by`, `parent_note`, `parent_note_by`, `parent_note_at`.
- Ràng buộc `chk_notifications_notification_type` được đồng bộ qua SSOT `model.NotificationTypes` với hai loại mới:
  - `child_session_evaluated`
  - `session_evaluated`
- Quyền truy cập của phụ huynh tái sử dụng `ParentChildService.childRelationWithProgress`: bắt buộc liên kết `ACTIVE` và `can_view_progress = true` (nếu thiếu trả 403 `ERR_CHILD_NOT_LINKED` hoặc `ERR_CHILD_PERMISSION_DENIED`).

## 3. API Endpoints

| Method | Endpoint | Vai trò | Mô tả |
|---|---|---|---|
| `GET` | `/api/parent/children/:id/session-evaluations` | Phụ huynh | Danh sách báo cáo AI + KPI tổng hợp (lọc `source_type`, `band`, `search`, phân trang) |
| `GET` | `/api/parent/children/:id/session-evaluations/:evalId` | Phụ huynh | Chi tiết báo cáo AI (tự động ghi nhận `parent_viewed_at` lần đầu xem) |
| `POST` | `/api/parent/children/:id/session-evaluations/:evalId/note` | Phụ huynh | Lưu lời nhắn khích lệ (≤ 500 ký tự) và gửi thông báo tới con |
| `POST` | `/api/parent/children/:id/session-evaluations/:evalId/regenerate` | Phụ huynh | Chạy lại phân tích AI (giới hạn tần suất + cooldown 60 giây) |
| `GET` | `/api/me/session-evaluations` | Học sinh | Lịch sử báo cáo AI của bản thân |
| `GET` | `/api/me/session-evaluations/:evalId` | Học sinh | Xem chi tiết báo cáo AI và lời nhắn từ phụ huynh |
| `POST` | `/api/learning-sessions/:id/evaluate` | Học sinh | Chốt (nếu chưa chốt) và trả ngay báo cáo AI cho phiên học video |
| `POST` | `/api/livestreams/:id/evaluate` | GV / Học sinh | Đánh giá buổi học trực tuyến (chủ phòng đánh giá cả lớp; học sinh đánh giá bản thân) |

## 4. Giao diện Web

- **Điều hướng từ thông báo**: Chuông trên header (`header.tsx`), trang `/notifications`, và toast WebSocket thời gian thực (`use-notification-socket.ts`) đều dùng chung `getNotificationHref` (`notification-route.ts` & `child-notification.ts`) để bấm vào mở thẳng đúng báo cáo AI (`?eval=<id>`).
- **Cổng phụ huynh**:
  - Trang chủ phụ huynh `/home` (`parent-home-overview.tsx`): mục **Đánh giá buổi học AI mới nhất** cho từng con, bấm thẳng vào từng buổi học.
  - Trang chi tiết con `/parent/children/[id]`: tab **Đánh giá AI** (`child-evaluations-tab.tsx`) kèm KPI, bộ lọc Video/Trực tuyến/Mức độ, tìm kiếm và hộp thoại chi tiết (`session-evaluation-detail.tsx`).
- **Cổng học sinh**:
  - Ngay dưới video (`lesson-session-feedback.tsx`): sau khi kết thúc phiên video, hiển thị tóm tắt điểm AI, huy hiệu "Đã gửi về phụ huynh", nút mở chi tiết và nút tua thẳng tới mốc khó trong video.
  - Trang riêng `/learning-evaluations` trong menu bên trái (**Đánh giá AI**).
