# Nhiều bài giảng làm bối cảnh AI Studio

`POST /open-design/generate` nhận `lesson_ids: string[]` (tối đa 10 UUID).
`lesson_id` cũ vẫn được hỗ trợ; ID trùng được gộp. Mỗi bài được kiểm tra quyền
qua `DesignWorkspace.Lesson` trước khi gọi model. Một nguồn không truy cập được
trả 404, không âm thầm bỏ nguồn đó.

Mô tả, bài đọc và quiz được đóng gói thành tài liệu nguồn có nhãn riêng, với
ngân sách tổng khoảng 40.000 ký tự. Dữ liệu này được chuyển tới cả harness,
agent Go và chế độ soạn dự phòng. Danh sách nguồn cũng được nạp cho công cụ
đọc bài của harness. Video không có văn bản không được suy diễn thành transcript.

Web lưu `lessons` theo hội thoại, vẫn đọc được bản nháp cũ có `lesson`.
Chọn nguồn không đồng nghĩa chọn nơi lưu: lưu artifact vẫn vào một bài đích.
