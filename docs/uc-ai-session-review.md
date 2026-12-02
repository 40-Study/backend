# UC-SR: AI đánh giá hiệu suất từng buổi học và gửi phụ huynh

> Trạng thái: đang triển khai (backend + web). Mobile chưa làm.
> Liên quan: `learning_sessions` (phiên xem video, điểm tập trung rule-based), Study-assist (quiz AI, Redis 24h),
> `participants`/`attendances` (buổi live), `ParentActivityNotifier` (thông báo phụ huynh).

## 1. Mục tiêu

Sau **mỗi buổi học** — một lần học bài video (VOD) hoặc một buổi lớp online (livestream) — hệ thống tự tạo một
**Phiếu đánh giá buổi học** do AI viết, dựa trên bằng chứng đo được. Phụ huynh nhận thông báo, bấm vào xem
"con đã hiểu bài chưa", học sinh cũng xem được phiếu của mình. Phiếu tồn tại lâu dài (PostgreSQL), không mất sau 24h
như dữ liệu quiz Redis.

Nguyên tắc:
- **Bằng chứng trước, lời văn sau.** Điểm số tính bằng luật cố định ở backend; AI chỉ diễn giải, không được tự đặt điểm.
- **Không phán xét tính cách** ("lười", "kém"). Văn phong tích cực, cụ thể, có hành động tiếp theo.
- **Thiếu bằng chứng thì nói thiếu.** Không có quiz → mức hiểu bài là `unknown`, không đoán.
- **AI hỏng thì vẫn có phiếu.** LLM lỗi/không cấu hình → phiếu `source=rules` do luật sinh, vẫn gửi phụ huynh.
- **Tôn trọng quyền con cấp cho phụ huynh** (`can_view_progress`, `can_view_grades`).

## 2. Tác nhân

| Tác nhân | Vai trò |
| --- | --- |
| Học sinh | Học video / dự lớp live; xem phiếu của mình; tự đánh giá "em hiểu đến đâu". |
| Phụ huynh | Nhận thông báo; xem danh sách + chi tiết phiếu của con; xác nhận đã xem, gửi lời động viên. |
| Hệ thống (worker) | Thu thập tín hiệu, tính điểm, gọi AI, lưu phiếu, gửi thông báo, thử lại khi lỗi. |
| AI (LLM Viettel/DeepSeek) | Viết nhận xét, phân loại khái niệm đã hiểu/cần ôn dựa trên dữ liệu được cấp. |

## 3. Điều kiện kích hoạt

| Loại | Sự kiện | Điều kiện đủ để tạo phiếu |
| --- | --- | --- |
| Video | `POST /learning-sessions/:id/end` hoặc phiên treo bị chốt hộ (30' không sự kiện) | `active_seconds ≥ 120` |
| Live | Giáo viên kết thúc buổi (`LivestreamService.End`) | Học sinh (role student) có mặt `≥ 5` phút |

Phiếu **không tạo ngay** mà xếp hàng với `not_before = ended_at + 2 phút` (video) / `+ 3 phút` (live) để học sinh kịp
trả lời quiz tổng kết cuối buổi. Một phiên video / một cặp (buổi live, học sinh) chỉ có **đúng một** phiếu (unique).

## 4. Luồng chính

1. Buổi học kết thúc → hệ thống tạo bản ghi `session_reviews` trạng thái `pending`.
2. Worker (quét mỗi phút + đánh thức ngay khi có phiếu mới) nhận phiếu đến hạn, khoá bằng `FOR UPDATE SKIP LOCKED`.
3. Thu thập tín hiệu (snapshot lưu vào `metrics`, để phiếu không đổi khi dữ liệu nguồn hết hạn):
   - Video: điểm tập trung + nhãn phiên, thời gian học thực, số lần dừng/tua lại/rời tab, % video đã xem.
   - Live: phút có mặt / tổng thời lượng buổi, đi muộn/về sớm, số tin nhắn chat.
   - Cả hai: kết quả quiz Study-assist (câu hỏi, đúng/sai/hết giờ, độ khó), tóm tắt nội dung bài do AI tạo.
4. Tính điểm theo luật (mục 6) → `overall_score`, `understanding_level`.
5. Gọi AI với dữ liệu đã chuẩn hoá → JSON: tiêu đề, tóm tắt, điểm mạnh, cần cải thiện, khái niệm (đã hiểu / cần ôn /
   chưa đánh giá), gợi ý cho phụ huynh, bước tiếp theo cho học sinh. Backend kiểm schema, cắt độ dài, loại nội dung lạ.
6. Lưu phiếu `ready` (`source=ai`) → gửi thông báo `session_review_ready` cho phụ huynh (liên kết ACTIVE + `can_view_progress`)
   và cho học sinh.
7. Phụ huynh bấm thông báo → `/parent/session-reviews/:id` → xem "Con đã hiểu bài chưa?", chi tiết từng khái niệm,
   từng câu quiz (nếu được phép xem điểm), nhịp học, gợi ý đồng hành.
8. Phụ huynh bấm **"Đã xem"** (tuỳ chọn kèm lời động viên ≤ 300 ký tự) → học sinh nhận thông báo lời động viên.
9. Học sinh mở phiếu → tự đánh giá "Em đã hiểu / Còn mơ hồ / Chưa hiểu". Phiếu hiển thị so sánh tự đánh giá với
   kết quả đo được (giúp học sinh tự nhận biết).

## 5. Luồng thay thế / ngoại lệ

| Mã | Tình huống | Xử lý |
| --- | --- | --- |
| A1 | LLM chưa cấu hình / lỗi / trả JSON sai | Thử lại tối đa 3 lần (backoff 1', 5', 15'). Lần cuối vẫn lỗi → sinh phiếu `source=rules`, vẫn `ready`. |
| A2 | Buổi quá ngắn (dưới ngưỡng) | Không tạo phiếu. |
| A3 | Không có quiz | `understanding_level=unknown`, khái niệm "chưa đánh giá", gợi ý làm quiz tổng kết. |
| A4 | Con chưa liên kết phụ huynh / tắt `can_view_progress` | Phiếu vẫn tạo cho học sinh; không gửi phụ huynh; API phụ huynh trả 403. |
| A5 | Con tắt `can_view_grades` | Phụ huynh xem được nhận xét, không thấy chi tiết từng câu quiz và điểm hiểu bài dạng số. |
| A6 | Học sinh học lại cùng bài nhiều lần trong 6 giờ | Mỗi lần có phiếu riêng, nhưng chỉ thông báo phụ huynh **một lần / bài / 6 giờ** (chống spam). |
| A7 | Backend khởi động lại khi đang xử lý | Phiếu `processing` quá 5' được trả về `pending` (lease hết hạn). |
| A8 | Phụ huynh mở phiếu của trẻ khác | 403 `ERR_CHILD_NOT_LINKED` (không lộ phiếu tồn tại hay không). |
| A9 | Học sinh muốn tạo lại phiếu (vừa làm thêm quiz) | `POST /session-reviews/:id/regenerate`, tối đa 2 lần/phiếu, chỉ trong 24h sau buổi học. |
| A10 | Nội dung AI chứa từ ngữ phán xét | Lọc từ cấm (lười, kém, ngu, dốt, ...) → coi như output lỗi → A1. |

## 6. Luật tính điểm (không do AI quyết)

- `comprehension_score` = điểm quiz có trọng số độ khó (easy 1, medium 2, hard 3); `null` nếu < 1 câu.
- `focus_score`: video = điểm tập trung của phiên; live = tỷ lệ phút có mặt / thời lượng buổi.
- `completion_percent`: video = vị trí xa nhất / thời lượng video; live = phút có mặt / thời lượng.
- `overall_score` = trung bình có trọng số các thành phần có mặt: hiểu bài 50%, tập trung 30%, hoàn thành 20%
  (thiếu thành phần thì chia lại trọng số).
- `understanding_level`: `mastered` (≥ 80 và ≥ 3 câu), `partial` (50–79 hoặc ≥ 80 nhưng < 3 câu), `not_yet` (< 50),
  `unknown` (không quiz).

## 7. Dữ liệu

`session_reviews`: id, student_id, kind (`video`/`live`), learning_session_id (unique, null), livestream_session_id,
lesson_id, course_id, title, started_at, ended_at, status (`pending`/`processing`/`ready`/`failed`), not_before,
attempts, last_error, source (`ai`/`rules`), model, overall_score, focus_score, comprehension_score,
completion_percent, understanding_level, metrics (jsonb), evaluation (jsonb), student_self_rating,
student_viewed_at, parent_notified_at, generated_at, created_at, updated_at. Unique (livestream_session_id, student_id).

`session_review_acks`: review_id, parent_id (unique cặp), message, created_at.

## 8. API

| Method | Path | Ai | Mô tả |
| --- | --- | --- | --- |
| GET | `/api/session-reviews/me?kind=&page=&limit=` | Học sinh | Danh sách phiếu của mình |
| GET | `/api/session-reviews/:id` | Học sinh chủ phiếu | Chi tiết + đánh dấu đã xem |
| POST | `/api/session-reviews/:id/self-rating` | Học sinh | `{rating: understood|unsure|not_yet}` |
| POST | `/api/session-reviews/:id/regenerate` | Học sinh | Tạo lại (A9) |
| GET | `/api/session-reviews/by-learning-session/:sid` | Học sinh | Tra phiếu theo phiên video (trang bài học hỏi sau khi end) |
| GET | `/api/parent/children/:id/session-reviews` | Phụ huynh | Danh sách phiếu của con + tổng hợp 7 ngày |
| GET | `/api/parent/session-reviews/:id` | Phụ huynh | Chi tiết (ẩn điểm quiz nếu không có quyền) |
| POST | `/api/parent/session-reviews/:id/ack` | Phụ huynh | Đã xem + lời động viên |

## 9. Giao diện

- **Phụ huynh**: tab "Đánh giá buổi học" trong trang con (`/parent/children/:id?tab=reviews`): thẻ tổng hợp 7 ngày,
  danh sách phiếu (huy hiệu mức hiểu bài, điểm tổng, video/live, thời gian), bấm → trang chi tiết
  `/parent/session-reviews/:id`.
- **Học sinh**: `/session-reviews` (danh sách) và `/session-reviews/:id` (chi tiết + tự đánh giá). Sau khi kết thúc bài
  video, toast "Phiếu đánh giá buổi học sẽ sẵn sàng sau ít phút".
- **Thông báo**: loại `session_review_ready` (phụ huynh + học sinh), `session_review_cheer` (học sinh nhận lời động viên);
  bấm mở thẳng trang chi tiết đúng vai trò.

## 10. Tiêu chí nghiệm thu

1. Kết thúc phiên video ≥ 2 phút → sau ≤ 3 phút có phiếu `ready`, phụ huynh có thông báo, bấm mở đúng phiếu.
2. Kết thúc buổi live → mỗi học sinh có mặt ≥ 5 phút có một phiếu; học sinh vắng không có phiếu.
3. LLM tắt → phiếu vẫn `ready` với `source=rules`.
4. Phụ huynh không liên kết / bị tắt quyền → 403; tắt `can_view_grades` → không thấy chi tiết quiz.
5. Gọi end hai lần / worker chạy song song → không sinh phiếu trùng, không gửi thông báo trùng.
6. Học lại một bài 3 lần trong 6 giờ → 3 phiếu, phụ huynh nhận 1 thông báo.
