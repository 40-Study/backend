# Nhiều bài giảng làm bối cảnh AI Studio

`POST /open-design/generate` nhận `lesson_ids: string[]` (tối đa 10 UUID).
`lesson_id` cũ vẫn được hỗ trợ; ID trùng được gộp. Mỗi bài được kiểm tra quyền
qua `DesignWorkspace.Lesson` trước khi gọi model. Một nguồn không truy cập được
trả 404, không âm thầm bỏ nguồn đó.

Mô tả, bài đọc và quiz được đóng gói thành tài liệu nguồn có nhãn riêng, với
ngân sách tổng khoảng 40.000 ký tự. Dữ liệu này được chuyển tới cả harness,
agent Go và chế độ soạn dự phòng. Danh sách nguồn cũng được nạp cho công cụ
đọc bài của harness. Video không có văn bản không được suy diễn thành transcript
(nguồn lời thoại: xem mục dưới).

Web lưu `lessons` theo hội thoại, vẫn đọc được bản nháp cũ có `lesson`.
Chọn nguồn không đồng nghĩa chọn nơi lưu: lưu artifact vẫn vào một bài đích.

## Học liệu AI Studio đọc và loại bản nháp

Ngoài mô tả, bài đọc và quiz, mỗi bài giảng đã gắn còn kèm:

- lời thoại video: phụ đề `.vtt` giáo viên tải lên, không có thì lời thoại đã lưu của phiên học video
  (`session_transcript_chunks`, `scope_type = 'vod'`), cuối cùng là `lesson_videos.transcription`. Không có nguồn nào
  thì video không có văn bản, AI không tự suy diễn;
- đề bài tập lập trình đã có và test mẫu công khai. Test ẩn chỉ được đếm, nội dung không gửi cho AI.

Khi chạy qua AI harness, workspace có thêm hai nguồn (mã ở `internal/service/open_design_material.go` và
`open_design_class_insights.go`):

- `live_sessions`: tối đa 5 buổi live đã kết thúc do giáo viên chủ trì hoặc thuộc lớp họ được phân công, kèm chương
  tóm tắt và lời giảng (người nói chỉ ghi vai trò, không ghi tên; nội dung là lời nói nguyên văn nên vẫn có thể nhắc tên ai đó). Cần bảng `session_chapter_summaries` /
  `session_transcript_chunks`; môi trường chưa có bảng thì nguồn này vắng mặt;
- `class_insights`: số liệu tổng hợp 90 ngày của lớp giáo viên được phân công (điểm trung bình từ
  `session_evaluations`, khái niệm trả lời sai từ `session_quiz_interventions`). Không có tên hay dữ liệu từng học sinh;
  số liệu của lớp hoặc buổi học có dưới 3 học sinh bị bỏ, vì trung bình của 1-2 em chính là điểm của từng em.

`output` nhận `slides | quiz | outline | reading | exercise`. Ba loại sau chỉ do harness soạn; khi harness không
sẵn sàng API trả 503 và không phát sự kiện "chuyển sang chế độ soạn dự phòng" (chế độ đó chỉ biết slide và quiz).

`POST /open-design/save` là đường duy nhất ghi bản nháp vào khoá học và chỉ được web gọi sau khi giáo viên xác
nhận. Dàn ý và bài đọc lưu thành nội dung `article`; bài tập lập trình tạo `course_exercises` + test rồi gắn nội
dung `exercise` (tên ngôn ngữ được đưa về dạng chuẩn, ví dụ `c++` thành `cpp`; gắn nội dung thất bại thì bài tập vừa
tạo bị xoá). Bài giảng phải thuộc khoá của giáo viên, nếu không trả 404 và không ghi gì.

Khoá học đang chờ duyệt không nhận nội dung mới: `save` trả 409 `COURSE_PENDING_REVIEW` trước khi ghi bản ghi nào
(web khoá các bài giảng của khoá đó trong hộp chọn). Lỗi lưu ngoài dự kiến được ghi log và trả 500
`ERR_STUDIO_SAVE_FAILED`. Các bước công cụ trong dòng thời gian hiện nhãn tiếng Việt
(`internal/service/open_design_tool_labels.go`), công cụ chưa có nhãn hiện "Đang xử lý".

Vai được dùng AI Studio: `TEACHER` và `SYSTEM_ADMIN` (theo vai đang dùng trong phiên). Quản trị hệ thống được coi
như chủ mọi khoá học và lớp (`OpenDesignWorkspace.AsAdmin`): đọc học liệu và lưu vào bài giảng của bất kỳ khoá nào.
