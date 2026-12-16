-- Dữ liệu cố định cho phép đo hiệu năng (CHỈ DB LOCAL, nạp sau seed nền + seed_rich + seed_bulk).
-- Chạy lại được nhiều lần: UUID cố định + ON CONFLICT DO NOTHING.
--   psql -h 127.0.0.1 -U study_user -d study_db -v ON_ERROR_STOP=1 -f perf/fixtures.sql
BEGIN;

-- Nhóm học viên dùng cho K2-K4: học viên seed đang hoạt động, đã xác thực, chưa bị khoá.
CREATE TEMP TABLE perf_pool ON COMMIT DROP AS
SELECT id FROM users
WHERE (email LIKE 'seed+hs%@40study.test' OR email LIKE 'hocvien%@demo.com')
  AND is_active AND is_verified AND locked_at IS NULL AND deleted_at IS NULL;

-- Khoá đích: "Cấu trúc dữ liệu & Giải thuật (C++)" của seed_rich.
CREATE TEMP TABLE perf_target ON COMMIT DROP AS
SELECT c.id AS course_id, c.instructor_id,
       (SELECT l.id FROM sections s JOIN lessons l ON l.section_id = s.id
         WHERE s.course_id = c.id AND s.deleted_at IS NULL
         ORDER BY s.display_order, l.display_order LIMIT 1) AS lesson_id
FROM courses c WHERE c.id = 'd22a8be9-3b9b-5536-9cb4-66e86c1df5cb';

-- K2/K3: ghi danh cả nhóm vào khoá đích.
INSERT INTO enrollments (user_id, course_id, enrolled_at, created_at, updated_at)
SELECT p.id, t.course_id, now(), now(), now() FROM perf_pool p CROSS JOIN perf_target t
ON CONFLICT DO NOTHING;

-- K3: bài code Python 20 test (tổng 1..n), gắn vào bài học đầu tiên của khoá đích.
INSERT INTO course_exercises (id, created_at, updated_at, title, description, difficulty, language, starter_code,
                              time_limit, memory_limit, pass_percentage, created_by)
SELECT 'a0000000-0000-4000-8000-00000000e001', now(), now(), 'Tổng từ 1 đến n (đo tải)',
       'Đọc số nguyên n, in tổng 1 + 2 + ... + n.', 'easy', ARRAY['python'],
       'n = int(input())', 2, 128, 100, t.instructor_id
FROM perf_target t
ON CONFLICT DO NOTHING;

INSERT INTO exercise_test_cases (id, exercise_id, input, expected_output, is_hidden, display_order, created_at)
SELECT ('a0000000-0000-4000-8000-0000000c' || lpad(g::text, 4, '0'))::uuid,
       'a0000000-0000-4000-8000-00000000e001', (g * 1000)::text, ((g * 1000)::bigint * (g * 1000 + 1) / 2)::text,
       g > 5, g, now()
FROM generate_series(1, 20) AS g
ON CONFLICT DO NOTHING;

INSERT INTO lesson_contents (id, lesson_id, type, title, exercise_id, is_mandatory, display_order, created_at, updated_at)
SELECT 'a0000000-0000-4000-8000-00000000c0e1', t.lesson_id, 'exercise', 'Bài tập đo tải',
       'a0000000-0000-4000-8000-00000000e001', false, 99, now(), now()
FROM perf_target t
ON CONFLICT DO NOTHING;

-- K4: thêm cả nhóm vào lớp có phòng đang live của seed_bulk, nới sức chứa và giờ kết thúc.
INSERT INTO student_classes (student_id, class_id, enrolled_at, status, created_at)
SELECT p.id, 'd65bcd0e-5e8b-5d2c-8da9-0eaa7c1a06ba', now(), 'active', now() FROM perf_pool p
ON CONFLICT DO NOTHING;

UPDATE livestream_sessions
SET max_viewers = 1000, scheduled_end_at = now() + interval '2 days', status = 'live'
WHERE id = '587089e4-6932-50cf-be72-53c579007f93';

COMMIT;

-- Danh sách tài khoản cho k6 (email,lesson_id của khoá đích).
-- \copy (...) TO 'perf/k6/data/students.csv' CSV HEADER  -- xem perf/README.md
