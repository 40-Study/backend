# Hỗ trợ học video và lớp live

Phần triển khai dùng `VIETTEL_AI_BASE_URL`, `VIETTEL_AI_MODEL`, `VIETTEL_AI_API_KEY` của backend. Model đang cấu hình trong môi trường dự án là `DeepSeek-V4-Flash`. Không đưa khóa vào web hoặc Python. Endpoint sinh câu hỏi độc lập với service gRPC AI cũ.

## Giao diện

- Báo cáo giáo viên tổng hợp: `/teacher/study-insights` (**Nhịp học AI** trong menu). Có chọn khóa/chương/bài, biểu đồ, nội dung cần củng cố, tìm kiếm/lọc/phân trang và mở chi tiết quiz từng học viên. Tên học viên được backend bổ sung sau khi kiểm tra quyền trên bài/phòng. Các bản ghi seed được đánh dấu `is_demo` và hiển thị nhãn demo.

- Học sinh: panel **Nhịp học của bạn** bên dưới video, hoặc panel gọn bên trái phòng live.
- Giáo viên: **Trợ giảng AI** trong trang sửa bài có video và trong phòng live của chủ phòng.
- Video: chọn video/audio hoặc nhập VTT/SRT, kiểm tra bản chép lời và lưu phụ đề; học sinh học lại dùng transcript có sẵn. Dừng/tua lại chỉ xác định kiến thức cần ôn. Khi video kết thúc, hệ thống tạo 5 câu ưu tiên những đoạn đó; cũng có thể bấm **Tổng kết & luyện tập**.
- Live: chủ phòng bật mic AI riêng hoặc nhập transcript. Audio gửi Gipformer theo đoạn 20 giây; mỗi 180 giây transcript mới tạo 3 câu dùng chung trong Redis. Lời chào/điểm danh không đủ kiến thức sẽ không tạo quiz. Mic AI có nút dừng riêng, độc lập với mic của lớp.
- Học liệu: tự đọc tối đa ba tệp PDF có lớp văn bản, DOCX, PPTX, TXT/MD được phép xem trong bài (cả VOD lẫn phòng live gắn với bài học qua `lesson_content_id`), mỗi tệp tối đa 3 MB; ghép với bài viết và nội dung giáo viên bổ sung. Chọn các đoạn liên quan bằng lexical retrieval, giới hạn ngữ cảnh; chưa có vector embedding index/OCR PDF scan. UI báo khi có tệp không trích xuất được.

## API

Tất cả là POST `/api/study-assist/*`, có auth, same-origin, rate limit theo người dùng. Scope JSON là **một** trong `{"lesson_id":"UUID"}` hoặc `{"session_id":"UUID"}`. Quyền bài học dùng chung luật ghi danh/preview/khóa tuần tự; live dùng kiểm tra thành viên và host hiện tại của LivestreamService.

| Endpoint | Dữ liệu thêm | Kết quả |
| --- | --- | --- |
| `generate` | `segments:[{start,end,text}], materials, count:1..10` | tóm tắt, số câu; không trả đáp án |
| `next` | không | ticket, deadline, server_time; null nếu chưa có câu/cooldown |
| `answer` | `ticket_id, choice:0..3 hoặc null` | chấm ở server, đáp án + giải thích sau nộp |
| `status` | không | tóm tắt pool và ticket chưa nộp để khôi phục sau tải lại |
| `observe` | `id:UUID, position, seconds, on_tab_seconds, pauses, rewinds` | 204; chỉ tín hiệu tổng hợp |
| `report` | không | học sinh xem mình; giáo viên phụ trách xem cả bài/phòng |
| `transcribe` | multipart scope + `audio` ≤3 MB | timestamped transcript; chỉ giáo viên phụ trách |
| `document` | multipart scope + `file` ≤3 MB | nội dung học liệu đã trích xuất |

`generate` live chỉ host. Video cho phép người học tạo ôn tập riêng từ phần đã học. Transcript/học liệu do client cung cấp để hỗ trợ luyện tập, không phải dữ liệu tin cậy dùng cho thi chính thức.

## Người nói, chương 5 phút và hỏi đáp 4 lớp

- Mỗi đoạn transcript có thể kèm `speaker_id`, `speaker_name`, `speaker_role` (`teacher|student`); payload cũ không có các trường này vẫn hợp lệ.
- Khi mốc cuối của transcript vượt một ranh giới 300 giây, chương vừa khép (`[i*300, (i+1)*300]`, `i` bắt đầu từ 0) được tóm tắt nền bằng flow harness `lecture-chapter` (`reasoning_profile` FAST, `is_final=false`); harness tắt thì gọi Viettel AI trực tiếp với model cấu hình ở `VIETTEL_AI_MODEL`; cả hai đều không có thì bỏ qua và ghi log. Nếu `AI_HARNESS_FLOWS` liệt kê tường minh các flow thì phải thêm `lecture-chapter`. Kết quả nằm ở `StudyLectureContext.Chapters` (Redis, 24 giờ), mỗi chương chạy đúng một lần nhờ Redis lock.
- Khi buổi/video kết thúc, bước lưu trữ gọi `StudyAssistService.FinalizeLectureChapters(ctx, scope)` (đồng bộ, gọi lại an toàn): bù các chương còn thiếu rồi tóm tắt đoạn dở dang cuối cùng (từ ranh giới gần nhất tới mốc cuối) với `is_final=true`, chương kết thúc đúng chỗ bản chép lời dừng.
- `POST /api/internal/study-assist/transcript-ingest` (note-taker, không có auth người dùng): body `{session_id, segments:[…]}`, trả `{accepted}` (số đoạn mới sau khi khử trùng theo `speaker_id`+`start`+`end`). Header `X-Harness-Timestamp` + `X-Harness-Signature` ký HMAC-SHA256 `<unix_ts>.<sha256_hex(body)>` bằng `AI_HARNESS_SHARED_SECRET`, lệch đồng hồ tối đa 300 giây, đúng như `AI/ai_harness/security/signing.py`. Thiếu bí mật hoặc chữ ký sai trả 401.
- Token LiveKit do backend cấp mang thuộc tính participant `role` = `teacher` (host, GV lớp, GV dạy thay, admin giám sát) hoặc `student`; note-taker đọc `participant.attributes["role"]`.
- Ghi chú AI cả phòng: `GET|POST /api/study-assist/rooms/:roomName/ai-notes`, POST body `{enabled: bool}`, cả hai trả `{enabled}`. Chỉ người điều hành phòng (host, GV lớp/instructor khoá, GV dạy thay, admin) gọi được. Công tắc là khoá `ai_notes` (`"on"`/`"off"`) trong metadata phòng LiveKit; backend đọc metadata hiện tại, gộp khoá này rồi ghi lại nên các khoá khác (cài đặt phòng) không mất, và khoá/mở bảng trắng cũng gộp theo cách đó. Phòng chưa mở: GET trả `enabled=false`, POST trả 409.
- `ask/stream` gửi root_edu 4 lớp: mọi chương từ 00:00 đến hiện tại (`bundle.chapters`), 4 phút lời giảng nguyên văn gần nhất, tối đa 8 đoạn khớp từ khóa câu hỏi kèm tên và vai trò người nói, và học liệu.
- `observe` nhận thêm các trường bin chú ý tùy chọn (`bin_start_sec`, `gaze_aligned_seconds`, `taking_notes_seconds`, `look_away_seconds`, `face_absent_seconds`, `drowsy_seconds`, `interaction_count`, `focus_score`, `state`, `camera_mode`, `calibration_quality`). Có `AttentionBinRecorder` được gắn thì bin được chuyển cho recorder; không thì bị bỏ qua và hành vi cũ không đổi.

## Thời hạn và tính điểm

- Pool live dùng chung phòng; pool video riêng từng học sinh. Cache ngữ cảnh 20 phút, khóa sinh để tránh các request chạy trùng. Live chỉ giao câu tạo trong 5 phút gần nhất, loại câu đã xem và cooldown 5 phút **ở server**.
- Deadline 30 giây tính theo server; reload không cấp lại thời gian. Nộp lại trả cùng kết quả. Hết giờ hoặc rời trang không nộp được tính timeout khi lấy báo cáo/quiz tiếp.
- Điểm nắm bài: câu đúng/tổng trọng số, easy=1, medium=2, hard=3. Điểm phản hồi: tỷ lệ có đáp án đúng hạn, bao gồm cả đáp án sai. Tỷ lệ ở tab là một chỉ báo riêng; chỉ hiện sau 60 giây có tín hiệu. Không cộng ba số thành kết luận tự động về sự chăm chỉ.
- Luyện tập không sửa điểm chính thức/XP/điểm danh. Dữ liệu thiết bị do client khai, không dùng làm bằng chứng chống gian lận.
- Kết quả và biểu đồ lưu Redis 24 giờ kể từ hoạt động cuối; giáo viên có nút xuất JSON. Chưa ghi lịch sử quiz AI dài hạn vào PostgreSQL. Các sự kiện xem video gốc vẫn lưu qua learning-session API hiện có.

## Camera và quyền riêng tư

MediaPipe Face Landmarker chạy Web Worker 2 FPS, WASM cùng origin; tệp model tải từ Google khi người dùng bật. Hiệu chỉnh median 5 giây, cập nhật baseline có giới hạn trong 2 phút đầu. Yaw lớn/không có mặt/nhắm mắt liên tục 10 giây chỉ là tín hiệu nhắc. Cúi ghi chép không tự bị đánh dấu; chế độ ghi chép giảm trọng số trong 2 phút.

Leaky bucket: tín hiệu rời tab (`visibilitychange` hoặc `window.blur`) hoặc camera cần nhắc +2/s, hồi phục −1/s, mốc 40 nhắc nhẹ, mốc 80 có thể xin quiz (sau 10 giây cảnh báo với camera, hoặc ngay khi quay lại sau khi rời tab/cửa sổ đủ lâu). Khi dùng trong phòng LiveKit, camera MediaPipe tái sử dụng bản sao local camera track của LiveKit nếu đang bật để tránh xung đột thiết bị. Với học sinh live không bật camera, hệ thống có nhắc kiểm tra nhẹ định kỳ mỗi 12 phút; xem video không di chuột/phím không bị coi là bỏ học. Hình ảnh, landmark, góc mặt và blendshape không rời trình duyệt. Chỉ gửi số giây ở tab và số dừng/tua lại; camera không tạo quyết định chấm điểm.

## Chạy và kiểm tra

Khởi động worker theo `AI/speech_to_text/README.md`, Redis, restart backend để đăng ký route, rồi chạy web bằng `npm run dev`. Các lifecycle script của web copy WASM từ phiên bản MediaPipe đã pin.

```sh
# backend
go test ./internal/service ./internal/handler ./internal/router ./internal/app -run 'Study|AIGenerateQuiz|LearningSessionRoutes' -count=1
# web
npm run typecheck
npm test -- src/lib/study-assist.test.ts src/components/study-assist/study-quiz-card.test.tsx src/hooks/use-engagement-tracker.test.tsx
```

Kiểm tra thủ công camera cần trình duyệt và quyền thiết bị thật; test tự động không giả định camera chứng minh sự chú ý. Kiểm tra STT dùng sample WAV chính thức của Gipformer; không dùng âm thanh học sinh.
