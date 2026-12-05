# Quiz can thiệp 2 phút, phân tích buổi học và dữ liệu cho báo cáo AI sau buổi

Bổ sung cho `study-assist.md`. Mọi route dưới `/api/study-assist`, có auth; POST có same-origin. Scope là **một** trong `lesson_id` hoặc `session_id`. Phản hồi để các trường ở cấp cao nhất (contract web) và sao chép trong `data` như các route study-assist khác.

## Bảng dữ liệu (AutoMigrate)

| Bảng | Nội dung |
| --- | --- |
| `session_attention_bins` | bin 30 giây: `on_tab_seconds`, `gaze_aligned_seconds` (null khi tắt camera), ghi chú, lệch hướng, vắng mặt, buồn ngủ, `interaction_count`, `focus_score`, `state`, `camera_mode`, `calibration_quality`. Unique `(user_id, scope_type, scope_id, bin_start_sec)`: gửi lại cùng bin thì ghi đè, không cộng đôi. Không lưu ảnh/video. |
| `session_quiz_interventions` | bộ 1..3 câu, đáp án + giải thích (chỉ ở server tới khi nộp), `deadline = issued_at + 120s` (`issued_at` đặt sau khi AI sinh xong câu hỏi, nên AI chậm không làm mất thời gian của học sinh; client đếm theo `deadline - issued_at`), kết quả chấm, `weak_concepts`, `post_quiz_recovery_score`. Index unique một phần: tối đa một bộ `open` cho mỗi học sinh và scope. |
| `session_transcript_chunks`, `session_chapter_summaries` | lưu từ Redis khi buổi kết thúc: lời giảng (thời điểm + người nói, không có âm thanh) và chương 5 phút (hash `<context>:chapters`). |

`scope_type` là `vod` (scope_id = lesson) hoặc `live` (scope_id = phòng).

## Endpoint

| Endpoint | Ý nghĩa |
| --- | --- |
| `POST intervention/trigger` `{lesson_id\|session_id, trigger_sec, reason}` | `200 {quiz_set}` không có `correct_answer`; `204` khi giáo viên, đang làm bài thi chính thức, trong 5 phút cooldown, cửa sổ không có lời giảng, hoặc AI báo `is_teachable=false`; `409 STUDY_QUIZ_OPEN` khi còn bộ chưa nộp. |
| `POST intervention/submit` `{quiz_set_id, answers:[{question_id, choice\|null}]}` | chấm cả bộ; câu thiếu/null tính sai; nộp sau hạn (kể cả tự nộp lúc 00:00) vẫn chấm đáp án có gửi nhưng `timed_out=true`. Gọi lại trả kết quả đã lưu. Trả `correct_answer`, giải thích, `concept_tag`, `source_start/end`. |
| `GET session-analytics?lesson_id\|session_id[&user_id]` | `kpis`, `attention_bins`, `quiz_interventions`, `chapters`, thêm (chỉ giáo viên) `class_heatmap`. Quyền: chính học sinh (phải thuộc scope), phụ huynh liên kết active có `can_view_progress`, giáo viên khóa/lớp của scope, admin. Báo cáo AI đọc qua các route `session-evaluations` có sẵn. |

Chế độ thi: học sinh có `quiz_attempts` ở chế độ `official` chưa hoàn thành trong 6 giờ gần nhất (gồm lượt làm bài cuộc thi) thì không bị chen quiz.

`post_quiz_recovery_score` là điểm tập trung trung bình của các bin đến trong 2 phút sau khi nộp. Tính lười khi đọc analytics sau khi hết cửa sổ (+30 giây chờ client gửi bin), rồi giữ nguyên. `recovery_rate` là tỉ lệ bộ quiz có điểm này từ 55 trở lên. `focus_score` KPI là trung bình bin; `on_tab_pct` tính trên 30 giây mỗi bin; `gaze_aligned_pct` tính trên thời gian camera thật sự có dữ liệu (gaze + ghi chú + lệch hướng + vắng mặt của bin bật camera, cùng định nghĩa `camera_active_seconds` của coach), null nếu không có.

## Nối với Observe

`StudySessionAnalyticsService.RecordAttentionBin(ctx, userID string, scope, StudyAttentionBin)` implement `AttentionBinRecorder` của `study_attention_bin.go`. Khi Observe nhận trường bin mở rộng, recorder được gắn bằng `StudyAssistService.WithAttentionRecorder(analytics)` (nối trong `app/study_intervention_routes.go`). Tắt camera thì giá trị gaze bị bỏ, không lưu.

## Báo cáo AI sau buổi (UC-G8) và lưu trữ khi kết thúc buổi

Dùng lại `SessionEvaluationService` có sẵn (hook `SetOnSessionEnded` của phiên video và phòng live, bảng `session_evaluations`, thông báo phụ huynh). Phần thêm:

- Payload của đánh giá (`bundle.session` của flow harness `session-evaluation`, cũng là đầu vào của đường Viettel/luật dự phòng) có thêm `attention_bins`, `quiz_interventions`, `chapters`, `camera_mode` và `camera_active_seconds` của học sinh (`study_session_analytics_evidence.go`). Không có dữ liệu thì các mảng rỗng, `camera_mode="off"`, `camera_active_seconds=0` để AI biết là chưa có tín hiệu camera.
- Khi buổi kết thúc, hook gọi `FinalizeLectureChapters` (chương cuối `is_final`), rồi lưu transcript và chương từ Redis vào `session_transcript_chunks` / `session_chapter_summaries`, trước khi đánh giá. Nhiều học sinh cùng kết thúc một bài chỉ ghi lại archive một lần cho mỗi phiên bản của ngữ cảnh. Context Redis đã hết hạn thì giữ nguyên bản đã lưu.

Flow `distraction-quiz` gọi qua harness với reasoning profile `FAST`; harness tắt hoặc kết quả không qua kiểm tra (đáp án, 4 lựa chọn khác nhau, `concept_tag`, nguồn nằm trong cửa sổ) thì dùng Viettel AI trực tiếp với cùng bộ kiểm tra.
