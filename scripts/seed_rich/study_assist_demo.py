#!/usr/bin/env python3
"""Add local demo study reports to Postgres + Redis; never replace existing learner work.

python3 scripts/seed_rich/study_assist_demo.py --apply
Uses the local containers and backend .env; no credentials are printed.
"""
import argparse
import datetime as dt
import hashlib
import json
import random
import socket
import subprocess
import sys
import uuid
from pathlib import Path

import catalog

ROOT = Path(__file__).resolve().parents[2]
NS = uuid.UUID("30d61bfc-674a-4a94-8be7-e65cce677692")
NOW = dt.datetime.now(dt.timezone.utc)
DEMO_QUIZ = {
 "react": [
  ("Props trong React được dùng để làm gì?",["Truyền dữ liệu vào component","Xóa DOM","Tạo database","Biên dịch CSS"],0,"Props truyền dữ liệu từ component cha xuống component con."),
  ("Hook nào quản lý state trong function component?",["useRef","useState","useMemo","useId"],1,"useState tạo state và hàm cập nhật state cho component."),
  ("Vì sao phần tử trong danh sách cần key ổn định?",["Để đổi màu chữ","Để tải font","Để React nhận diện phần tử khi cập nhật","Để tạo API"],2,"Key ổn định giúp React phân biệt các phần tử giữa những lần render."),
  ("useEffect thường được dùng trong trường hợp nào?",["Khai báo kiểu TypeScript","Thực hiện tác vụ đồng bộ với hệ thống bên ngoài","Định nghĩa CSS","Thay thế mọi phép tính trong render"],1,"useEffect hỗ trợ đồng bộ với tác vụ bên ngoài như subscription hoặc API."),
 ],
 "git": [
  ("git status cho biết thông tin gì?",["Trạng thái thay đổi trong working tree","Mật khẩu GitHub","Dung lượng RAM","Cấu hình DNS"],0,"git status hiển thị những tệp đã thay đổi, được stage hoặc chưa được theo dõi."),
  ("Lệnh nào đưa thay đổi vào staging area?",["git push","git add","git log","git pull"],1,"git add chọn các thay đổi để đưa vào commit tiếp theo."),
  ("Một commit lưu lại điều gì?",["Toàn bộ tài khoản người dùng","Chỉ tên dự án","Một ảnh chụp trạng thái thay đổi cùng thông tin mô tả","Chỉ tệp README"],2,"Commit ghi lại một mốc của lịch sử dự án với thông điệp mô tả."),
  ("Lệnh nào gửi commit từ máy lên remote?",["git init","git status","git diff","git push"],3,"git push đẩy commit trên nhánh cục bộ lên remote tương ứng."),
 ],
 "flutter": [
  ("Đơn vị cơ bản để xây dựng giao diện Flutter là gì?",["Widget","SQL table","Docker image","Git branch"],0,"Flutter kết hợp các widget để tạo nên giao diện."),
  ("StatefulWidget phù hợp khi nào?",["Khi không có giao diện","Khi dữ liệu giao diện thay đổi trong quá trình chạy","Chỉ khi chạy trên web","Chỉ khi ứng dụng không có dữ liệu"],1,"StatefulWidget có đối tượng State để quản lý trạng thái thay đổi."),
  ("setState thông báo điều gì cho Flutter?",["Cần xóa ứng dụng","Cần tắt mạng","Trạng thái đã đổi và giao diện liên quan cần được dựng lại","Cần tạo database"],2,"setState đánh dấu phần giao diện tương ứng cần được dựng lại."),
  ("Hot reload hỗ trợ công việc nào?",["Xóa lịch sử Git","Áp dụng nhanh thay đổi mã để xem giao diện","Triển khai lên App Store","Tạo tài khoản người dùng"],1,"Hot reload giúp xem thay đổi nhanh trong quá trình phát triển."),
 ],
}
CONFIG = {}
for line in (ROOT / ".env").read_text().splitlines():
    key, sep, value = line.partition("=")
    if sep and not line.lstrip().startswith("#"):
        CONFIG[key.strip()] = value.strip().strip('"').strip("'")


def uid(*parts):
    return str(uuid.uuid5(NS, "/".join(map(str, parts))))


def stamp(value):
    return value.isoformat().replace("+00:00", "Z")


def sql(value):
    return "'" + str(value).replace("'", "''") + "'"


def psql(query):
    return subprocess.check_output(["docker", "exec", "-i", "study_postgres", "psql", "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-U", "study_user", "-d", "study_db"], input=query, text=True)


class Redis:
    def __init__(self):
        self.socket = socket.create_connection((CONFIG.get("REDIS_HOST", "localhost"), int(CONFIG.get("REDIS_PORT", "16379"))), timeout=15)
        self.file = self.socket.makefile("rb")
        if CONFIG.get("REDIS_PASSWORD"):
            self.call("AUTH", CONFIG["REDIS_PASSWORD"])
        self.call("SELECT", CONFIG.get("REDIS_DB", "0"))

    def call(self, *args):
        encoded = [str(a).encode() for a in args]
        self.socket.sendall(b"*" + str(len(encoded)).encode() + b"\r\n" + b"".join(b"$" + str(len(a)).encode() + b"\r\n" + a + b"\r\n" for a in encoded))
        line = self.file.readline()
        if not line:
            raise RuntimeError("Redis disconnected")
        kind, value = line[:1], line[1:-2]
        if kind == b"-":
            raise RuntimeError("Redis command failed")
        if kind == b":":
            return int(value)
        if kind == b"$":
            size = int(value)
            if size == -1:
                return None
            result = self.file.read(size)
            self.file.read(2)
            return result
        return value


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    if CONFIG.get("DB_HOST") not in ("localhost", "127.0.0.1") or CONFIG.get("DB_NAME") != "study_db" or CONFIG.get("DB_PORT") != "15432":
        raise SystemExit("This seed is restricted to the local study_db container on port 15432.")
    if CONFIG.get("REDIS_HOST") not in ("localhost", "127.0.0.1") or CONFIG.get("REDIS_PORT") != "16380":
        raise SystemExit("Redis must be the local study_redis container on port 16380.")
    rows = psql("""
    WITH ranked AS (
      SELECT l.id,l.title,c.id course_id,c.slug,c.title course_title,
       greatest(120,least(3600,coalesce(nullif(v.duration,0),nullif(l.duration_minutes,0)*60,900))) duration,
       row_number() OVER(PARTITION BY c.id ORDER BY s.display_order,l.display_order,l.id) rank
      FROM lessons l JOIN sections s ON s.id=l.section_id JOIN courses c ON c.id=s.course_id
      JOIN users owner ON owner.id=c.instructor_id
      JOIN LATERAL (SELECT duration FROM lesson_contents WHERE lesson_id=l.id AND type='video' LIMIT 1) v ON true
      WHERE c.status='published' AND c.deleted_at IS NULL AND owner.email LIKE '%@demo.com'
    ) SELECT row_to_json(ranked) FROM ranked WHERE rank<=2 ORDER BY slug,rank;
    """)
    lessons = [json.loads(line) for line in rows.splitlines() if line.strip()]
    if args.apply:
        # Fill demo course cohorts using existing fake accounts, preserving every existing enrollment.
        demo_students=json.loads(psql("SELECT coalesce(json_agg(id),'[]'::json) FROM (SELECT id FROM users WHERE email ~ '^(hocvien[0-9]+|student[0-9]+)@demo[.]com$' AND deleted_at IS NULL AND is_active AND is_verified ORDER BY email LIMIT 32) demo;"))
        cohort_sql=["BEGIN;"]
        for course_id in sorted({lesson["course_id"] for lesson in lessons}):
            for student_id in demo_students:
                enrollment_id=uid("enrollment",course_id,student_id)
                cohort_sql.append(f"INSERT INTO enrollments(id,user_id,course_id,enrolled_at,created_at,updated_at,progress_percentage,completed_lessons,total_lessons) SELECT {sql(enrollment_id)},{sql(student_id)},{sql(course_id)},now()-interval '7 days',now()-interval '7 days',now(),0,0,(SELECT count(*) FROM lessons l JOIN sections s ON s.id=l.section_id WHERE s.course_id={sql(course_id)}) WHERE NOT EXISTS(SELECT 1 FROM enrollments WHERE user_id={sql(student_id)} AND course_id={sql(course_id)}) ON CONFLICT DO NOTHING;")
            cohort_sql.append(f"UPDATE courses SET total_students=(SELECT count(*) FROM enrollments WHERE course_id={sql(course_id)} AND deleted_at IS NULL) WHERE id={sql(course_id)};")
        cohort_sql.append("COMMIT;");psql("\n".join(cohort_sql))
    enrollments = [json.loads(line) for line in psql("""SELECT json_build_object('course_id',e.course_id,'user_id',u.id,'name',u.full_name) FROM enrollments e JOIN users u ON u.id=e.user_id WHERE e.deleted_at IS NULL AND u.deleted_at IS NULL AND u.is_active AND u.email LIKE '%@demo.com' ORDER BY e.course_id,u.email;""").splitlines() if line.strip()]
    by_course = {}
    for row in enrollments:
        by_course.setdefault(row["course_id"], {})[row["user_id"]] = row
    print(json.dumps({"lessons": len(lessons), "enrolled_demo_students": len({r['user_id'] for r in enrollments}), "mode": "apply" if args.apply else "dry-run"}))
    if not args.apply:
        return
    redis = Redis()
    statements = ["BEGIN;"]
    catalog_by_slug = {course["slug"]: course for course in catalog.C}
    report_count, new_reports, session_count, event_count, ticket_count = 0, 0, 0, 0, 0
    for lesson in lessons:
        students = list(by_course.get(lesson["course_id"], {}).values())[:32]
        if not students:
            continue
        spec = catalog_by_slug.get(lesson["slug"], {})
        related=next((bank for term,bank in DEMO_QUIZ.items() if term in lesson["slug"]),[])
        questions = spec.get("quiz", []) or related or [("Khi cần củng cố một nội dung chưa hiểu, cách học nào phù hợp?", ["Xem lại ví dụ và tự giải thích", "Bỏ qua mọi ví dụ", "Chỉ đọc đáp án", "Tua hết bài giảng"], 0, "Xem lại và tự giải thích giúp xác định phần kiến thức chưa hiểu.")]
        duration = int(lesson["duration"])
        pool_questions = []
        for j, (question, options, correct, explanation) in enumerate(questions[:5]):
            start = int(duration * (j + 1) / (min(5, len(questions)) + 1))
            pool_questions.append(dict(id=uid("question", lesson["id"], j), question=question, options=options, correct_answer=correct, explanation=explanation, difficulty=["easy", "medium", "hard"][j % 3], source_start=start, source_end=min(start + 30, duration)))
        pool = dict(is_teachable=True, summary=spec.get("objectives", [f"Nắm các ý chính của {lesson['title']}.", "Đối chiếu ví dụ và luyện tập bằng câu hỏi ngắn."])[:5], questions=pool_questions, created_at=stamp(NOW))
        for index, student in enumerate(students):
            rng = random.Random(int(hashlib.sha256((lesson["id"] + student["user_id"]).encode()).hexdigest()[:12], 16))
            profile = index % 7
            presence = [0.97, 0.94, 0.91, 0.86, 0.79, 0.68, 0.55][profile]
            knowledge = [0.93, 0.86, 0.78, 0.69, 0.55, 0.72, 0.43][profile]
            timeline = {}
            for start in range(0, duration, 30):
                difficult = 0.35 * duration < start < 0.48 * duration or 0.72 * duration < start < 0.82 * duration
                seconds = min(30, duration - start)
                on_tab = round(seconds * max(0.15, min(1, presence + rng.uniform(-0.12, 0.06) - (0.08 if difficult else 0))), 2)
                timeline[start] = dict(seconds=seconds, on_tab_seconds=on_tab, pauses=rng.randint(0, 2) if difficult else int(rng.random() < 0.06), rewinds=rng.randint(1, 3) if difficult else int(rng.random() < 0.08))
            tickets = []
            for j in range(8):
                question = dict(pool_questions[j % len(pool_questions)])
                question["id"] = uid("answered-question", lesson["id"], j)
                issued = NOW - dt.timedelta(minutes=35 - j * 4)
                timeout = profile >= 4 and rng.random() < 0.20
                correct = not timeout and rng.random() < knowledge
                choice = None if timeout else question["correct_answer"] if correct else (question["correct_answer"] + 1) % 4
                tickets.append(dict(id=uid("ticket", lesson["id"], student["user_id"], j), question=question, issued_at=stamp(issued), deadline=stamp(issued + dt.timedelta(seconds=30)), answered=True, choice=choice, correct=correct, timed_out=timeout))
            learner = dict(is_demo=True, tickets=tickets, last_issued=tickets[-1]["issued_at"], timeline=timeline, observation_ids=[])
            report_key = "study:vod:" + lesson["id"] + ":learners"
            added=redis.call("HSETNX", report_key, student["user_id"], json.dumps(learner, ensure_ascii=False));new_reports+=added
            if not added:
                previous=json.loads(redis.call("HGET",report_key,student["user_id"]))
                if previous.get("is_demo"):
                    # Refresh only our deterministic synthetic tickets; preserve real attempts/observations.
                    replacements={t["id"]:t for t in tickets}
                    for old in previous.get("tickets",[]):
                        replacement=replacements.get(old.get("id"))
                        if replacement:
                            old["question"]=replacement["question"]
                            old["choice"]=None if old.get("timed_out") else old["question"]["correct_answer"] if old.get("correct") else (old["question"]["correct_answer"]+1)%4
                    redis.call("HSET",report_key,student["user_id"],json.dumps(previous,ensure_ascii=False))
            redis.call("EXPIRE", report_key, 86400)
            redis.call("SET", "study:vod:" + lesson["id"] + ":" + student["user_id"] + ":pool", json.dumps(pool, ensure_ascii=False), "EX", 86400, "NX")
            report_count += 1
            ticket_count += len(tickets)
            session_id = uid("learning-session", lesson["id"], student["user_id"])
            score = round(100 * sum(s["on_tab_seconds"] for s in timeline.values()) / duration)
            label = "effective" if score >= 80 else "distracted"
            suggestions = [{"type": "rewatch", "from_seconds": int(duration * 0.35), "to_seconds": int(duration * 0.48), "text": "[Dữ liệu demo] Ôn lại phần ví dụ có nhiều lượt xem lại."}]
            statements.append(f"INSERT INTO learning_sessions(id,created_at,user_id,lesson_id,client_started_at,event_count,ended_at,focus_score,label,active_seconds,suggestions) VALUES ({sql(session_id)},now()-interval '45 minutes',{sql(student['user_id'])},{sql(lesson['id'])},now()-interval '45 minutes',0,now()-interval '10 minutes',{score},{sql(label)},{duration},{sql(json.dumps(suggestions, ensure_ascii=False))}::jsonb) ON CONFLICT(id) DO NOTHING;")
            for start, bin in timeline.items():
                for n in range(bin["rewinds"]):
                    statements.append(f"INSERT INTO learning_session_events(session_id,event_type,at_ms,from_seconds,to_seconds) SELECT {sql(session_id)},'seek',{start * 1000 + n}, {start+20},{start} WHERE NOT EXISTS(SELECT 1 FROM learning_session_events WHERE session_id={sql(session_id)} AND at_ms={start * 1000 + n} AND event_type='seek');")
                    event_count += 1
                for n in range(bin["pauses"]):
                    statements.append(f"INSERT INTO learning_session_events(session_id,event_type,at_ms,position_seconds) SELECT {sql(session_id)},'pause',{start * 1000 + 500 + n},{start} WHERE NOT EXISTS(SELECT 1 FROM learning_session_events WHERE session_id={sql(session_id)} AND at_ms={start * 1000 + 500 + n} AND event_type='pause');")
                    event_count += 1
            session_count += 1
    statements.append("UPDATE learning_sessions s SET event_count=(SELECT count(*) FROM learning_session_events e WHERE e.session_id=s.id) WHERE suggestions::text LIKE '%[Dữ liệu demo]%'; COMMIT;")
    psql("\n".join(statements))
    # Reuse the enrolled demo cohort for existing class sessions; no new LiveKit rooms are created.
    first_lesson = {}
    for lesson in lessons:
        first_lesson.setdefault(lesson["course_id"], lesson["id"])
    live_rows=psql("""WITH latest AS (
      SELECT ls.id,ls.class_id,coalesce(ls.course_id,cl.course_id) course_id,
       row_number() OVER(PARTITION BY ls.class_id ORDER BY (ls.status='live') DESC,ls.started_at DESC NULLS LAST) rank
      FROM livestream_sessions ls JOIN classes cl ON cl.id=ls.class_id JOIN users host ON host.id=ls.host_id
      WHERE ls.deleted_at IS NULL AND host.email LIKE '%@demo.com' AND ls.status IN ('live','ended')
    ) SELECT json_build_object('id',latest.id,'course_id',latest.course_id,'students',(SELECT json_agg(sc.student_id) FROM student_classes sc JOIN users u ON u.id=sc.student_id WHERE sc.class_id=latest.class_id AND u.email LIKE '%@demo.com' AND u.deleted_at IS NULL)) FROM latest WHERE rank=1 LIMIT 12;""")
    live_reports=0
    for line in live_rows.splitlines():
        room=json.loads(line);lesson_id=first_lesson.get(room["course_id"])
        if not lesson_id:continue
        for student_id in room["students"] or []:
            raw=redis.call("HGET","study:vod:"+lesson_id+":learners",student_id)
            if raw:
                live_reports+=redis.call("HSETNX","study:live:"+room["id"]+":learners",student_id,raw.decode())
                pool=redis.call("GET","study:vod:"+lesson_id+":"+student_id+":pool")
                if pool:redis.call("SET","study:live:"+room["id"]+":pool",pool.decode(),"EX",1200,"NX")
        redis.call("EXPIRE","study:live:"+room["id"]+":learners",86400)
    print(json.dumps({"report_rows": report_count, "new_report_rows": new_reports, "quiz_results": ticket_count, "learning_sessions": session_count, "events": event_count,"new_live_report_rows":live_reports, "redis_ttl_hours": 24}))


if __name__ == "__main__":
    main()
