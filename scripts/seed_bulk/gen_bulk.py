# -*- coding: utf-8 -*-
"""Sinh SQL seed dữ liệu test số lượng lớn (tiếng Việt) cho DB LOCAL của 40Study.

    python3 scripts/seed_bulk/gen_bulk.py            > /tmp/seed_bulk.sql   # nạp (idempotent)
    python3 scripts/seed_bulk/gen_bulk.py --reset    > /tmp/seed_bulk_reset.sql  # xoá đúng các dòng script này tạo

Xem README.md cùng thư mục (khuyên dùng ./run.sh).
- Mọi tài khoản dạng seed+<mã>@40study.test; UUID cố định (uuid5, namespace riêng) + ON CONFLICT DO NOTHING
  => chạy lại không nhân đôi.
- Mốc thời gian tương đối theo now()/current_date lúc nạp. Muốn "làm mới" ngày tháng: ./run.sh --refresh (reset rồi nạp lại).
- Mật khẩu mọi tài khoản = mật khẩu demo của seed Go (copy hash từ student1@demo.com), xem README.
"""
import datetime
import json
import os
import random
import sys
import uuid
from collections import OrderedDict, defaultdict

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import catalog as K  # noqa: E402

rnd = random.Random(20261202)
TODAY = datetime.date.today()
NS = uuid.UUID("b01c5eed-40d5-4a7e-9c11-5eedb0001234")
DOMAIN = "40study.test"


def U(*k):
    return str(uuid.uuid5(NS, "/".join(map(str, k))))


class R(str):
    """Biểu thức SQL thô."""


class Arr:
    def __init__(self, items, typ):
        self.items, self.typ = items, typ


def q(s):
    return "'" + str(s).replace("'", "''") + "'"


def lit(v):
    if v is None:
        return "NULL"
    if isinstance(v, R):
        return str(v)
    if isinstance(v, bool):
        return "true" if v else "false"
    if isinstance(v, (int, float)):
        return repr(v)
    if isinstance(v, Arr):
        if not v.items:
            return f"'{{}}'::{v.typ}[]"
        return "ARRAY[" + ",".join(lit(x) for x in v.items) + f"]::{v.typ}[]"
    if isinstance(v, (dict, list)):
        return q(json.dumps(v, ensure_ascii=False)) + "::jsonb"
    return q(v)


def ago(d=0, h=0, m=0):
    return R(f"(now() - interval '{max(0, int(d * 86400 + h * 3600 + m * 60))} seconds')")


def ahead(d=0, h=0, m=0):
    return R(f"(now() + interval '{int(d * 86400 + h * 3600 + m * 60)} seconds')")


def day(n):
    return R(f"(current_date + {int(n)})")


def at_local(n_days, hhmm, plus_min=0):
    return R(f"(((current_date + {int(n_days)})::timestamp + time '{hhmm}' + interval '{int(plus_min)} minutes') AT TIME ZONE 'Asia/Ho_Chi_Minh')")


TABLES = OrderedDict()
SEEN = defaultdict(set)


def ins(table, **row):
    row.setdefault("id", U(table, len(TABLES.get(table, []))))
    if row["id"] in SEEN[table]:
        return row["id"]
    SEEN[table].add(row["id"])
    TABLES.setdefault(table, []).append(row)
    return row["id"]


ORDER = """users user_system_roles teacher_profiles categories courses sections lessons quizzes questions question_answers
lesson_contents classes teacher_classes student_classes class_schedules livestream_sessions class_sessions class_lesson_contents
participants chat_messages assignments test_cases submissions grades session_attendances parent_student_relations
enrollments lesson_progress content_progress quiz_attempts quiz_attempt_answers learning_sessions learning_session_events
reviews notifications""".split()

# ---------------------------------------------------------------------------
# Người dùng
# ---------------------------------------------------------------------------
HO = ["Nguyễn", "Trần", "Lê", "Phạm", "Hoàng", "Huỳnh", "Phan", "Vũ", "Võ", "Đặng", "Bùi", "Đỗ", "Hồ", "Ngô", "Dương", "Lý", "Trịnh", "Đinh"]
DEM_NAM = ["Văn", "Minh", "Quốc", "Đức", "Gia", "Hữu", "Thành", "Anh", "Tuấn", "Hoàng", "Bảo", "Nhật"]
DEM_NU = ["Thị", "Ngọc", "Thu", "Minh", "Phương", "Bảo", "Khánh", "Thanh", "Mai", "Hải", "Diệu", "Tuệ"]
TEN_NAM = ["An", "Bình", "Cường", "Dũng", "Huy", "Khang", "Long", "Nam", "Phúc", "Quân", "Sơn", "Thắng", "Trung", "Việt", "Khôi", "Đạt", "Hiếu", "Tùng", "Kiên", "Lâm"]
TEN_NU = ["Anh", "Chi", "Dung", "Giang", "Hà", "Hạnh", "Hương", "Lan", "Linh", "My", "Ngân", "Nhi", "Oanh", "Quỳnh", "Trang", "Vy", "Yến", "Thảo", "Uyên", "Châu"]
SCHOOLS = ["THCS Cầu Giấy", "THCS Trưng Vương", "THCS Nguyễn Du", "THPT Chu Văn An", "THPT chuyên Hà Nội – Amsterdam", "THCS Lê Quý Đôn",
           "THPT Lê Hồng Phong (TP.HCM)", "THCS Trần Đại Nghĩa", "THPT Phan Châu Trinh (Đà Nẵng)", "THCS Ngô Sĩ Liên"]


def vn_name(seed, gender=None):
    r = random.Random(seed * 7919 + 13)
    male = r.random() < 0.5 if gender is None else gender == "m"
    if male:
        return f"{r.choice(HO)} {r.choice(DEM_NAM)} {r.choice(TEN_NAM)}", "m"
    return f"{r.choice(HO)} {r.choice(DEM_NU)} {r.choice(TEN_NU)}", "f"


PW = R("(SELECT password_hash FROM users WHERE email = 'student1@demo.com' AND deleted_at IS NULL LIMIT 1)")
SYSROLE = lambda n: R(f"(SELECT id FROM system_roles WHERE name = {q(n)})")  # noqa: E731
ADMIN = R("(SELECT id FROM users WHERE email = 'admin@demo.com' AND deleted_at IS NULL LIMIT 1)")
USERS = {}


def make_user(key, name, kind, role, created_days, **extra):
    email = f"seed+{key}@{DOMAIN}"
    uid = U("user", email)
    ins("users", id=uid, created_at=ago(created_days), updated_at=ago(rnd.randint(0, 5)), email=email, password_hash=PW,
        user_name=f"seed_{key}", full_name=name, avatar_url=f"https://i.pravatar.cc/300?u={email}",
        phone="09" + "".join(str(random.Random(email).randint(0, 9)) for _ in range(8)),
        is_verified=True, is_active=True, last_login_at=ago(rnd.random() * 3, rnd.randint(0, 20)),
        timezone="Asia/Ho_Chi_Minh", bio=extra.pop("bio", None), date_of_birth=extra.pop("dob", None), **extra)
    ins("user_system_roles", id=U("usr", email, role), user_id=uid, system_role_id=SYSROLE(role), granted_at=ago(created_days),
        granted_by=ADMIN, status="active", created_at=ago(created_days), updated_at=ago(created_days))
    USERS[key] = dict(id=uid, email=email, name=name, kind=kind, created=created_days)
    return uid


def uid(key):
    return USERS[key]["id"]


BANKS = ["Vietcombank", "Techcombank", "MB Bank", "VPBank", "ACB", "BIDV", "VietinBank", "TPBank"]
TEACHERS = []
for i, (spec, edu, yrs) in enumerate(K.TEACHERS, 1):
    key = f"gv{i:02d}"
    name, _ = vn_name(100 + i)
    created = 400 - i * 11
    make_user(key, name, "teacher", "TEACHER", created,
              bio=f"Giáo viên {spec}, {yrs} năm kinh nghiệm. Luôn muốn mỗi buổi học đều vui và có ích.")
    ins("teacher_profiles", id=U("tp", key), created_at=ago(created), updated_at=ago(created - 3), user_id=uid(key),
        specialization=spec, education=edu, experience_years=yrs, certificate_info=f"Chứng chỉ nghiệp vụ sư phạm; {spec}",
        department=spec.split(" ")[0], bank_name=BANKS[i % len(BANKS)], bank_account_number=f"{1907000000 + i * 1931}",
        bank_account_name=name.upper(), approval_status="approved", reviewed_by=ADMIN, reviewed_at=ago(created - 2), resubmission_count=0)
    TEACHERS.append(key)

STUDENTS = []
for i in range(1, 81):
    key = f"hs{i:03d}"
    name, _ = vn_name(1000 + i)
    age = [11, 12, 12, 13, 13, 14, 14, 15, 16, 16, 17, 17, 18, 19, 20][i % 15]
    grade = min(12, age - 5)
    make_user(key, name, "student", "STUDENT", rnd.randint(40, 300),
              dob=R(f"(current_date - interval '{age * 365 + rnd.randint(0, 300)} days')::date"),
              bio=(f"Học sinh lớp {grade}, trường {rnd.choice(SCHOOLS)}." if age <= 18 else "Sinh viên năm nhất, đang tự học lập trình."))
    USERS[key]["age"] = age
    STUDENTS.append(key)

PARENTS = []
PARENT_OF = defaultdict(list)
cursor = 0
for i in range(1, 31):
    key = f"ph{i:02d}"
    name, _ = vn_name(5000 + i)
    make_user(key, name, "parent", "PARENT", rnd.randint(30, 250))
    PARENTS.append(key)
    n_kids = 3 if i % 6 == 0 else (1 if i % 4 == 0 else 2)
    for _ in range(n_kids):
        if cursor >= len(STUDENTS):
            break
        PARENT_OF[key].append(STUDENTS[cursor])
        cursor += 1

# Liên kết phụ huynh – con: ACTIVE, đủ quyền
for p, kids in PARENT_OF.items():
    for k in kids:
        rel = rnd.choice(["father", "mother", "parent"])
        ins("parent_student_relations", id=U("psr", p, k), parent_user_id=uid(p), student_user_id=uid(k), relationship=rel, status="active",
            can_view_progress=True, can_view_grades=True, can_view_attendance=True, can_contact_teachers=True, can_make_payments=True,
            can_manage_account=True, confirmed_at=ago(rnd.randint(10, 90)), confirmed_by="student", created_at=ago(95), updated_at=ago(5))
        # ghi email/sđt phụ huynh lên hồ sơ con
        for row in TABLES["users"]:
            if row["id"] == uid(k):
                row["parent_email"] = USERS[p]["email"]
                row["parent_phone"] = "09" + "".join(str(random.Random(p).randint(0, 9)) for _ in range(8))

# ---------------------------------------------------------------------------
# Danh mục + khoá học + nội dung
# ---------------------------------------------------------------------------
for slug, name, desc, order in K.NEW_CATEGORIES:
    ins("categories", id=U("cat", slug), created_at=ago(300), updated_at=ago(300), name=name, slug=slug, description=desc,
        display_order=order, is_active=True)

VIDEO_URLS = [
    "https://interactive-examples.mdn.mozilla.net/media/cc0-videos/flower.mp4",
    "https://storage.googleapis.com/gtv-videos-bucket/sample/BigBuckBunny.mp4",
    "https://storage.googleapis.com/gtv-videos-bucket/sample/ElephantsDream.mp4",
    "https://storage.googleapis.com/gtv-videos-bucket/sample/ForBiggerBlazes.mp4",
    "https://storage.googleapis.com/gtv-videos-bucket/sample/ForBiggerEscapes.mp4",
    "https://storage.googleapis.com/gtv-videos-bucket/sample/ForBiggerJoyrides.mp4",
]

ARTICLE = """## {title}

Bài đọc này tóm tắt nội dung chính của **{title}** trong chương *{section}*.

### Em sẽ học được
- Khái niệm cốt lõi và ví dụ minh hoạ gần gũi
- Các lỗi thường gặp và cách tránh
- Bài luyện tập ngắn để tự kiểm tra

### Ghi nhớ
> Học đều mỗi ngày 25–30 phút hiệu quả hơn học dồn 3 tiếng một lần.

### Luyện tập
1. Đọc lại ví dụ và tự làm lại không nhìn đáp án.
2. Ghi 3 điều em thấy quan trọng nhất vào vở.
3. Đặt một câu hỏi cho thầy cô ở buổi học tới.
"""

COURSE = {}
for ci, (slug, title, cat, level, price, disc, gvi, bank, code, status, short, sections) in enumerate(K.COURSES):
    cid = U("course", slug)
    teacher = f"gv{gvi:02d}"
    created = rnd.randint(90, 330) if status == "published" else rnd.randint(3, 20)
    info = dict(id=cid, slug=slug, title=title, teacher=teacher, status=status, code=code, lessons=[], quizzes=[], price=price,
                disc=disc, bank=bank, created=created)
    COURSE[slug] = info
    secs = [K_s for K_s in (K.S(s) for s in sections)]
    objectives = [f"Nắm vững {s[0].lower()}" for s in secs[:4]]
    ins("courses", id=cid, created_at=ago(created), updated_at=ago(rnd.randint(1, 20)), instructor_id=uid(teacher),
        category_id=R(f"(SELECT id FROM categories WHERE slug = {q(cat)} AND deleted_at IS NULL LIMIT 1)"), title=title, slug=slug,
        short_description=short,
        description=short + "\n\nKhoá học gồm video bài giảng, bài đọc tóm tắt, quiz cuối chương" + (" và bài tập lập trình chấm tự động" if code else "")
        + ". Học viên hoàn thành được cấp chứng nhận của 40Study.\n\nBạn sẽ học được:\n" + "\n".join("- " + o for o in objectives),
        thumbnail_url=f"https://picsum.photos/seed/{slug}/800/450", preview_video_url=VIDEO_URLS[ci % len(VIDEO_URLS)],
        level=level, language="vi", price=price, discount_price=disc, discount_expires_at=ahead(rnd.randint(7, 30)) if disc else None,
        total_duration_minutes=0, total_lessons=0, total_students=0, average_rating=0, total_reviews=0,
        requirements=Arr(["Máy tính hoặc máy tính bảng có kết nối Internet", "Tinh thần ham học hỏi"], "text"),
        objectives=Arr(objectives, "text"),
        target_audience=Arr(["Học sinh THCS, THPT", "Phụ huynh muốn đồng hành cùng con", "Người mới bắt đầu"], "text"),
        status=status, published_at=ago(created - 2) if status == "published" else None, is_featured=ci % 5 == 0, is_free=price == 0,
        sequential=ci % 4 == 0, min_video_pct=80 if ci % 4 == 0 else 0,
        submitted_at=ago(created - 1) if status == "published" else (ago(2) if status == "pending_review" else None),
        reviewed_by=ADMIN if status == "published" else None, reviewed_at=ago(created - 2) if status == "published" else None)
    qbank = K.QUIZ[bank]
    for si, (stitle, lessons) in enumerate(secs):
        sid = U("section", slug, si)
        ins("sections", id=sid, created_at=ago(created), updated_at=ago(created), course_id=cid, title=f"Chương {si + 1}: {stitle}",
            description=f"Các bài học về {stitle.lower()}.", display_order=si + 1)
        for li, ltitle in enumerate(lessons):
            lid = U("lesson", slug, si, li)
            dur = rnd.randint(7, 24)
            last = li == len(lessons) - 1
            ins("lessons", id=lid, section_id=sid, title=ltitle, description=f"{ltitle} — bài {li + 1} của chương “{stitle}”.",
                display_order=li + 1, duration_minutes=dur, is_preview=(si == 0 and li < 2), is_mandatory=True,
                created_at=ago(created), updated_at=ago(created))
            L = dict(id=lid, title=ltitle, dur=dur, contents=[], section=si)
            info["lessons"].append(L)
            order = 1
            vc = U("lc", lid, "video")
            ins("lesson_contents", id=vc, lesson_id=lid, type="video", title=ltitle, video_url=VIDEO_URLS[(ci + si + li) % len(VIDEO_URLS)],
                duration=dur * 60, is_mandatory=True, display_order=order, created_at=ago(created), updated_at=ago(created))
            L["contents"].append((vc, "video"))
            order += 1
            if (si + li) % 2 == 1:
                ac = U("lc", lid, "article")
                ins("lesson_contents", id=ac, lesson_id=lid, type="article", duration=0, title=f"Bài đọc: {ltitle}",
                    article_body=ARTICLE.format(title=ltitle, section=stitle), is_mandatory=False, display_order=order,
                    created_at=ago(created), updated_at=ago(created))
                L["contents"].append((ac, "article"))
                order += 1
            if last:
                qz = U("quiz", slug, si)
                ins("quizzes", id=qz, created_at=ago(created), updated_at=ago(created), lesson_id=lid, course_id=cid,
                    title=f"Kiểm tra chương {si + 1}: {stitle}", description=f"Ôn lại kiến thức chương “{stitle}”.",
                    time_limit_minutes=10, pass_percentage=70, max_attempts=3, trigger_type="manual", shuffle_questions=True,
                    shuffle_answers=True, show_correct_answers=True, is_ai_generated=False, created_by=uid(teacher))
                qs = []
                n_q = min(4, len(qbank))
                for qi in range(n_q):
                    qt, answers, correct, expl = qbank[(si + qi) % len(qbank)]
                    qid = U("question", qz, qi)
                    ins("questions", id=qid, created_at=ago(created), updated_at=ago(created), quiz_id=qz, question_text=qt,
                        question_type="single_choice", explanation=expl, points=1, display_order=qi + 1, is_ai_generated=False)
                    aids = []
                    for ai, a in enumerate(answers):
                        aid = U("answer", qid, ai)
                        aids.append(aid)
                        ins("question_answers", id=aid, created_at=ago(created), question_id=qid, answer_text=a, is_correct=ai == correct,
                            display_order=ai + 1)
                    qs.append((qid, aids, aids[correct]))
                qc = U("lc", lid, "quiz")
                ins("lesson_contents", id=qc, lesson_id=lid, type="quiz", duration=0, title=f"Quiz chương {si + 1}", quiz_id=qz,
                    is_mandatory=False, display_order=order, created_at=ago(created), updated_at=ago(created))
                L["contents"].append((qc, "quiz"))
                info["quizzes"].append(dict(id=qz, qs=qs, lesson=lid))

PUBLISHED = [s for s, c in COURSE.items() if c["status"] == "published"]

# ---------------------------------------------------------------------------
# Lớp học, lịch, buổi học, livestream, điểm danh
# ---------------------------------------------------------------------------
# key, tên lớp, khoá, GV chính, trợ giảng, bắt đầu (ngày so với hôm nay), số tuần, lịch [(dow 0=CN, bắt đầu, kết thúc)], sĩ số, phòng
CLASS_SPECS = [
    ("py-a1", "Python THCS A1 – Tối 2-4", "python-co-ban-cho-hoc-sinh-thcs", "gv02", None, -42, 10, [(1, "19:00", "20:30"), (3, "19:00", "20:30")], 20, "Online"),
    ("py-a2", "Python THCS A2 – Chiều thứ 7", "python-co-ban-cho-hoc-sinh-thcs", "gv02", "gv01", -21, 10, [(6, "14:00", "16:00")], 20, "Phòng Tin 1 – Cơ sở Cầu Giấy"),
    ("pyds-k1", "Python nâng cao K1 – Tối 3-5", "python-nang-cao-cau-truc-du-lieu", "gv02", None, -35, 8, [(2, "19:30", "21:00"), (4, "19:30", "21:00")], 18, "Online"),
    ("hsg-cpp-1", "Đội tuyển HSG C++ – Lớp 8", "cpp-cho-hoc-sinh-gioi-tin-phan-1", "gv03", None, -56, 12, [(2, "18:00", "20:00"), (6, "08:30", "10:30")], 16, "Online"),
    ("hsg-cpp-2", "C++ HSG – Lớp 9 (chiều CN)", "cpp-cho-hoc-sinh-gioi-tin-phan-1", "gv03", None, -14, 12, [(0, "14:00", "16:30")], 16, "Phòng Lab 2"),
    ("hsg-thpt", "Ôn thi HSG Tin THPT 2027", "thuat-toan-on-thi-hsg-tin-thpt", "gv03", "gv05", -63, 14, [(1, "20:00", "22:00"), (4, "20:00", "22:00")], 15, "Online"),
    ("tin10-a", "Tin học 10 – Lớp 10A3", "tin-hoc-10-python-sgk-moi", "gv01", None, -84, 16, [(3, "15:30", "17:00")], 35, "Phòng Tin học – THPT Chu Văn An"),
    ("tin10-b", "Tin học 10 – Lớp 10A7", "tin-hoc-10-python-sgk-moi", "gv01", None, -84, 16, [(5, "15:30", "17:00")], 35, "Phòng Tin học – THPT Chu Văn An"),
    ("tin11-sql", "Tin học 11 – CSDL & SQL", "tin-hoc-11-co-so-du-lieu-sql", "gv01", None, -28, 8, [(2, "15:30", "17:00")], 30, "Online"),
    ("web-k5", "HTML & CSS K5 – Tối 2-5", "html-css-cho-nguoi-moi", "gv04", None, -30, 6, [(1, "19:30", "21:00"), (4, "19:30", "21:00")], 25, "Online"),
    ("js-k3", "JavaScript K3 – Sáng CN", "javascript-tuong-tac-web-hoc-sinh", "gv04", None, -7, 8, [(0, "09:00", "11:00")], 20, "Online"),
    ("react-k1", "React Portfolio K1 – Tối 4-6", "lam-website-ca-nhan-voi-react", "gv04", None, 5, 8, [(3, "20:00", "21:30"), (5, "20:00", "21:30")], 20, "Online"),
    ("pygame-k2", "Pygame K2 – Chiều thứ 7", "lap-trinh-game-voi-pygame", "gv02", None, -49, 8, [(6, "15:00", "17:00")], 18, "Phòng Lab 1"),
    ("arduino-k1", "Robot Arduino K1 – Sáng thứ 7", "robot-arduino-co-ban", "gv09", None, -35, 10, [(6, "09:00", "11:00")], 15, "Makerspace – Tầng 4"),
    ("pandas-k2", "Phân tích dữ liệu K2 – Tối 3-6", "phan-tich-du-lieu-python-pandas", "gv02", "gv08", -21, 8, [(2, "20:00", "21:30"), (5, "20:00", "21:30")], 20, "Online"),
    ("trr-k1", "Toán rời rạc K1 – Tối thứ 4", "toan-roi-rac-cho-lap-trinh-vien", "gv05", None, -42, 10, [(3, "19:00", "21:00")], 20, "Online"),
    ("scratch-k8", "Scratch nhí K8 – Sáng CN", "scratch-cho-be-lap-trinh-keo-tha", "gv01", "gv10", -28, 8, [(0, "08:30", "10:00")], 15, "Online"),
    ("toan67-k3", "Toán tư duy 6–7 K3 – Tối 2-5", "toan-tu-duy-lop-6-7", "gv05", None, -35, 12, [(1, "18:00", "19:30"), (4, "18:00", "19:30")], 20, "Online"),
    ("lop10-k26", "Luyện thi vào 10 – K2026", "on-thi-vao-lop-10-mon-toan", "gv05", None, -70, 16, [(2, "18:00", "20:00"), (6, "18:00", "20:00")], 30, "Online"),
    ("eng69-k4", "Tiếng Anh giao tiếp 6–9 K4", "tieng-anh-giao-tiep-lop-6-9", "gv06", None, -28, 10, [(3, "18:00", "19:30"), (0, "16:00", "17:30")], 18, "Online"),
]
LIVE_NOW = {"hsg-thpt", "py-a1", "eng69-k4"}  # mở 1 phòng live đang diễn ra ngay lúc nạp
CLASS = {}
CHAT_LINES = ["Em chào thầy cô ạ!", "Thầy cho em hỏi phần này dùng khi nào ạ?", "Màn hình hơi nhỏ, thầy phóng to giúp em với ạ.",
              "Dạ em hiểu rồi ạ", "Bài tập về nhà nộp ở đâu ạ?", "Code của em bị lỗi dòng 12 ạ", "Thầy ơi gửi slide với ạ",
              "Hay quá ạ 👏", "Em xin phép ra sớm 10 phút ạ", "Cảm ơn thầy, buổi học rất bổ ích!", "Em bị mất mạng một lúc, thầy nhắc lại giúp em ạ"]
ATT_W = [("present", 72), ("late", 12), ("absent", 9), ("excused", 7)]


def wchoice(pairs):
    tot = sum(w for _, w in pairs)
    x = rnd.uniform(0, tot)
    for v, w in pairs:
        x -= w
        if x <= 0:
            return v
    return pairs[-1][0]


# Phân học sinh vào lớp (mỗi học sinh 1–3 lớp)
ACTIVE = STUDENTS[:]
roster = defaultdict(list)
young_pref = {"scratch-k8": lambda s: USERS[s]["age"] <= 12, "toan67-k3": lambda s: USERS[s]["age"] <= 13,
              "lop10-k26": lambda s: USERS[s]["age"] in (14, 15), "eng69-k4": lambda s: USERS[s]["age"] <= 15,
              "tin10-a": lambda s: USERS[s]["age"] in (15, 16), "tin10-b": lambda s: USERS[s]["age"] in (15, 16),
              "tin11-sql": lambda s: USERS[s]["age"] in (16, 17), "hsg-thpt": lambda s: USERS[s]["age"] >= 15}
for spec in CLASS_SPECS:
    ck, cap = spec[0], spec[8]
    pref = young_pref.get(ck)
    cand = [s for s in STUDENTS if (pref(s) if pref else True)]
    if len(cand) < 8:
        cand = STUDENTS[:]
    n = min(len(cand), rnd.randint(int(cap * 0.55), cap - 2))
    roster[ck] = rnd.sample(cand, n)
# học sinh nào chưa có lớp thì cho vào lớp Python A1/HTML
in_class = {s for v in roster.values() for s in v}
for k, s in enumerate([s for s in STUDENTS if s not in in_class]):
    roster[["web-k5", "py-a2", "trr-k1"][k % 3]].append(s)

for (ck, name, slug, main_t, asst, start_off, weeks, sched, cap, room) in CLASS_SPECS:
    clid = U("class", ck)
    c = COURSE[slug]
    end_off = start_off + weeks * 7
    status = "active"
    online = room == "Online"
    CLASS[ck] = cl = dict(id=clid, slug=slug, teacher=main_t, asst=asst, start=start_off, end=end_off, students=roster[ck],
                          sessions=[], name=name, online=online)
    ins("classes", id=clid, created_at=ago(-start_off + 20), updated_at=ago(2), name=name,
        description=f"Lớp học theo giáo trình khoá “{c['title']}”. Địa điểm: {room if not online else 'học trực tuyến trên 40Study'}.",
        course_id=c["id"], status=status, max_students=cap, start_date=day(start_off), end_date=day(end_off), created_by=uid(main_t))
    ins("teacher_classes", id=U("tc", ck, main_t), teacher_id=uid(main_t), class_id=clid, role="primary", assigned_at=ago(-start_off + 15),
        created_at=ago(-start_off + 15))
    if asst:
        ins("teacher_classes", id=U("tc", ck, asst), teacher_id=uid(asst), class_id=clid, role="assistant", assigned_at=ago(-start_off + 10),
            created_at=ago(-start_off + 10))
    for s in cl["students"]:
        ins("student_classes", id=U("sc", ck, s), student_id=uid(s), class_id=clid, enrolled_at=ago(max(0, -start_off) + rnd.randint(1, 10)),
            status="active", created_at=ago(max(0, -start_off) + 10))
    sch_ids = []
    for k, (dow, st, en) in enumerate(sched):
        shid = U("sched", ck, k)
        sch_ids.append(shid)
        ins("class_schedules", id=shid, created_at=ago(-start_off + 15), updated_at=ago(-start_off + 15), class_id=clid, day_of_week=dow,
            start_time=st, end_time=en, room=room if not online else "Phòng học trực tuyến", is_active=True,
            effective_from=day(start_off), effective_until=day(end_off))
    topics = [l["title"] for l in c["lessons"]]
    sn = 0
    for w in range(weeks):
        for k, (dow, st, en) in enumerate(sched):
            base = start_off + 7 * w
            off = base + ((dow - (TODAY + datetime.timedelta(days=base)).isoweekday() % 7) % 7)
            now_hm = datetime.datetime.now().strftime("%H:%M")
            past = off < 0 or (off == 0 and en <= now_hm)
            sstatus = "completed" if past else "scheduled"
            cancel = sn == 4 and past
            if cancel:
                sstatus = "cancelled"
            topic = topics[sn % len(topics)]
            lsid = None
            if online or sn % 4 == 0:
                lsid = U("live", ck, sn)
                lstatus = {"completed": "ended", "scheduled": "scheduled", "cancelled": "cancelled"}[sstatus]
                ins("livestream_sessions", id=lsid, created_at=ago(-start_off + 5), updated_at=ago(max(0, -off)),
                    title=f"{name} · Buổi {sn + 1}: {topic}", description=f"Buổi học trực tuyến số {sn + 1} — chủ đề “{topic}”.",
                    host_id=uid(main_t), class_id=clid, course_id=c["id"], room_name=f"seedbulk-{ck}-b{sn + 1}", status=lstatus,
                    started_at=at_local(off, st, rnd.randint(0, 4)) if lstatus == "ended" else None,
                    ended_at=at_local(off, en, rnd.randint(0, 6)) if lstatus == "ended" else None,
                    scheduled_at=at_local(off, st), scheduled_end_at=at_local(off, en), max_viewers=cap + 5,
                    is_recorded=lstatus == "ended",
                    settings={"is_qa_enabled": True, "is_chat_enabled": True, "is_polls_enabled": sn % 2 == 0, "whiteboard_locked": False,
                              "is_whiteboard_enabled": True, "is_screen_share_enabled": True},
                    location=None if online else room)
            csid = U("csess", ck, sn)
            ins("class_sessions", id=csid, created_at=ago(-start_off + 15), updated_at=ago(max(0, -off)), class_id=clid, schedule_id=sch_ids[k],
                session_number=sn + 1, date=day(off), start_time=st, end_time=en, status=sstatus, topic=topic,
                notes="Ôn tập + chữa bài tập về nhà." if sn % 3 == 2 else None,
                materials=[{"name": f"Slide buổi {sn + 1}.pdf", "url": "https://www.w3.org/WAI/ER/tests/xhtml/testfiles/resources/pdf/dummy.pdf"}],
                livestream_session_id=lsid, cancelled_at=ago(-off + 1) if cancel else None,
                cancel_reason="Giáo viên ốm, buổi học sẽ được dạy bù vào cuối khoá." if cancel else None)
            cl["sessions"].append(dict(id=csid, n=sn + 1, off=off, status=sstatus, live=lsid, start=st, end=en, topic=topic))
            sn += 1
    # Phòng live đang diễn ra (buổi học bổ trợ / chữa đề) để test giao diện "Đang live"
    if ck in LIVE_NOW:
        lsid = U("live", ck, "now")
        ins("livestream_sessions", id=lsid, created_at=ago(1), updated_at=ago(0, 0, 3), title=f"{name} · Buổi bổ trợ: chữa bài tập tuần này",
            description="Phòng học trực tuyến đang diễn ra — vào lớp để tham gia.", host_id=uid(main_t), class_id=clid, course_id=c["id"],
            room_name=f"seedbulk-{ck}-live-now", status="live", started_at=ago(0, 0, 12), scheduled_at=ago(0, 0, 15),
            scheduled_end_at=ahead(0, 1, 15), max_viewers=cap + 5, is_recorded=False,
            settings={"is_qa_enabled": True, "is_chat_enabled": True, "is_polls_enabled": True, "whiteboard_locked": False,
                      "is_whiteboard_enabled": True, "is_screen_share_enabled": True})
        ins("participants", id=U("part", lsid, main_t), created_at=ago(0, 0, 12), updated_at=ago(0, 0, 1), session_id=lsid, user_id=uid(main_t),
            role="teacher", joined_at=ago(0, 0, 12), left_at=None, is_active=True, is_kicked=False)
        for j, s in enumerate(cl["students"][: int(len(cl["students"]) * 0.7)]):
            left = j % 7 == 6
            ins("participants", id=U("part", lsid, s), created_at=ago(0, 0, 11 - j % 8), updated_at=ago(0, 0, 1), session_id=lsid, user_id=uid(s),
                role="student", joined_at=ago(0, 0, 11 - j % 8), left_at=ago(0, 0, 2) if left else None, is_active=not left, is_kicked=False)
        for mi in range(5):
            who = main_t if mi == 0 else rnd.choice(cl["students"])
            ins("chat_messages", id=U("chat", lsid, mi), created_at=ago(0, 0, 10 - mi * 2), updated_at=ago(0, 0, 10 - mi * 2), session_id=lsid,
                user_id=uid(who), message="Chào các em, hôm nay mình chữa bài tập tuần này nhé!" if who == main_t else CHAT_LINES[mi],
                is_pinned=mi == 0, is_deleted=False)

    # Điểm danh + người tham gia phòng live cho buổi đã học
    for sess in cl["sessions"]:
        if sess["status"] != "completed":
            continue
        if sess["live"]:
            ins("participants", id=U("part", sess["live"], main_t), created_at=at_local(sess["off"], sess["start"]),
                updated_at=at_local(sess["off"], sess["end"]), session_id=sess["live"], user_id=uid(main_t), role="teacher",
                joined_at=at_local(sess["off"], sess["start"], -5), left_at=at_local(sess["off"], sess["end"], 5), is_active=False, is_kicked=False)
        for s in cl["students"]:
            st = wchoice(ATT_W)
            late = rnd.randint(5, 25) if st == "late" else 0
            early = rnd.choice([0, 0, 0, 10, 20]) if st == "present" else 0
            ins("session_attendances", id=U("satt", sess["id"], s), session_id=sess["id"], student_id=uid(s), status=st,
                check_in_time=at_local(sess["off"], sess["start"], late) if st in ("present", "late") else None,
                check_out_time=at_local(sess["off"], sess["end"], -early) if st in ("present", "late") else None,
                expected_time=sess["start"], late_minutes=late, early_leave_minutes=early,
                location="Online" if sess["live"] else "Tại lớp", verified_by=uid(main_t),
                note={"excused": "Phụ huynh đã xin phép", "absent": "Không báo trước"}.get(st),
                created_at=at_local(sess["off"], sess["end"]), updated_at=at_local(sess["off"], sess["end"]))
            if sess["live"] and st in ("present", "late"):
                ins("participants", id=U("part", sess["live"], s), created_at=at_local(sess["off"], sess["start"], late),
                    updated_at=at_local(sess["off"], sess["end"]), session_id=sess["live"], user_id=uid(s), role="student",
                    joined_at=at_local(sess["off"], sess["start"], late + rnd.randint(-3, 2)),
                    left_at=at_local(sess["off"], sess["end"], -early + rnd.randint(-2, 3)), is_active=False, is_kicked=False)
        if sess["live"]:
            prev = None
            for mi in range(rnd.randint(3, 8)):
                who = main_t if mi % 4 == 3 else rnd.choice(cl["students"])
                mid = U("chat", sess["live"], mi)
                ins("chat_messages", id=mid, created_at=at_local(sess["off"], sess["start"], 5 + mi * 7),
                    updated_at=at_local(sess["off"], sess["start"], 5 + mi * 7), session_id=sess["live"], user_id=uid(who),
                    message=CHAT_LINES[(mi + sess["n"]) % len(CHAT_LINES)] if who != main_t else "Các em chú ý, phần này sẽ có trong bài kiểm tra nhé.",
                    is_pinned=False, is_deleted=False, parent_id=prev if who == main_t else None)
                prev = mid
    # Nội dung khoá mở theo lịch của lớp
    for li, l in enumerate(c["lessons"]):
        for (lcid, typ) in l["contents"]:
            if typ in ("video", "quiz"):
                off = start_off + li * 3
                ins("class_lesson_contents", id=U("clc", ck, lcid), class_id=clid, lesson_content_id=lcid, open_date=at_local(off, "00:00"),
                    due_date=at_local(off + 7, "23:59") if typ == "quiz" else None,
                    status="ended" if off + 7 < 0 else ("live" if off <= 0 else "scheduled"), created_at=ago(max(0, -start_off) + 5), updated_at=ago(1))

# ---------------------------------------------------------------------------
# Bài tập (chấm code tự động), bài nộp, điểm
# ---------------------------------------------------------------------------
LANGS = ["python", "cpp", "javascript", "go"]
ASSIGN_CLASSES = [ck for ck, cl in CLASS.items() if COURSE[cl["slug"]]["code"]]
DIFF_POOL = {"hsg-cpp-1": "medium", "hsg-cpp-2": "medium", "hsg-thpt": "hard", "pyds-k1": "medium", "trr-k1": "medium"}
n_assign = 0
for idx, ck in enumerate(ASSIGN_CLASSES):
    cl = CLASS[ck]
    want = DIFF_POOL.get(ck)
    pool = [p for p in K.PROBLEMS if (p[2] == want if want else p[2] == "easy")] + [p for p in K.PROBLEMS if p[2] == "medium"]
    n_as = 7 if idx < 4 else 6
    for ai in range(n_as):
        title, desc, diff, tests = pool[(ai * 3 + idx) % len(pool)]
        typ = ["homework", "homework", "live_coding", "homework", "project", "homework", "homework"][ai]
        start = cl["start"] + 5 + ai * 7
        end = start + (14 if typ == "project" else 7)
        published = start <= 2
        asid = U("assign", ck, ai)
        live = None
        if typ == "live_coding":
            live = next((s["live"] for s in cl["sessions"] if s["live"] and s["off"] >= start - 3), None)
        lang_main = "cpp" if "cpp" in ck or ck == "hsg-thpt" or ck == "arduino-k1" else ("javascript" if ck in ("web-k5", "js-k3", "react-k1") else "python")
        starter = K.STARTER["cpp"] if lang_main == "cpp" else (K.STARTER["python"] if lang_main == "python" else "// Đọc input từ stdin và in kết quả\n")
        ins("assignments", id=asid, created_at=ago(max(0, -cl["start"])), updated_at=ago(2), session_id=live,
            title=f"{'Dự án' if typ == 'project' else 'Bài'} {ai + 1}: {title}",
            description=desc + "\n\nNộp bài trên hệ thống chấm tự động, được nộp nhiều lần; điểm tính theo lần nộp cuối.",
            difficulty=diff, language=Arr(LANGS, "text"), starter_code=starter, time_limit=2000, memory_limit=256000,
            duration_mins=90 if typ == "live_coding" else 0, is_published=published, published_at=day(start) if published else None,
            start_time=at_local(start, "07:00"), end_time=at_local(end, "23:59"), allow_late_submission=ai % 2 == 0,
            late_penalty_percent=10 if ai % 2 == 0 else 0, max_late_days=3 if ai % 2 == 0 else 0, grace_period_minutes=15,
            show_in_recap=True, class_id=cl["id"], type=typ)
        n_assign += 1
        for ti, (inp, out) in enumerate(tests):
            ins("test_cases", id=U("tcase", asid, ti), created_at=ago(max(0, -cl["start"])), updated_at=ago(max(0, -cl["start"])),
                assignment_id=asid, input=inp, expected_output=out, is_hidden=ti >= 2, display_order=ti + 1)
        if not published or start > 0:
            continue
        for s in cl["students"]:
            r = rnd.random()
            if r < 0.13 and end < 0:
                continue  # không nộp
            if r < 0.3 and end >= 0:
                continue  # chưa nộp (còn hạn)
            passed = len(tests) if r > 0.4 else rnd.randint(0, len(tests) - 1)
            verdict = "accepted" if passed == len(tests) else rnd.choice(["wrong_answer", "wrong_answer", "time_limit_exceeded", "runtime_error", "compilation_error"])
            sub_day = min(-0.2, end - rnd.uniform(0.3, 5)) if end < 0 else -rnd.uniform(0.05, 1.5)
            ins("submissions", id=U("sub", asid, s), created_at=ago(-sub_day), updated_at=ago(-sub_day), assignment_id=asid, user_id=uid(s),
                language=lang_main, code=starter + ("# lời giải của học sinh\n" if lang_main == "python" else "// lời giải của học sinh\n"),
                verdict=verdict, execution_time=rnd.randint(12, 900), memory_used=rnd.randint(9000, 60000), test_cases_passed=passed,
                total_test_cases=len(tests))
            if end < 0:
                score = round(10 * passed / len(tests), 1)
                ins("grades", id=U("grade", asid, s), created_at=ago(-end - 0.5), updated_at=ago(-end - 0.5), student_id=uid(s),
                    class_id=cl["id"], assignment_id=asid, grade_type="project" if typ == "project" else "assignment",
                    title=f"{'Dự án' if typ == 'project' else 'Bài'} {ai + 1}: {title}", score=score, max_score=10,
                    weight=0.2 if typ == "project" else 0.1, graded_by=uid(cl["teacher"]), graded_at=ago(-end - 0.5),
                    feedback=("Bài làm tốt, code gọn gàng, đặt tên biến rõ ràng." if score >= 8 else
                              "Cần xử lý thêm các trường hợp biên (n = 0, số âm)." if score >= 5 else
                              "Em đọc lại đề và xem lại bài giảng, buổi sau thầy chữa kỹ hơn nhé."), is_final=False)

# Điểm giữa kỳ cho lớp đã qua nửa chặng
for ck, cl in CLASS.items():
    mid = cl["start"] + (cl["end"] - cl["start"]) // 2
    if mid >= 0:
        continue
    for s in cl["students"]:
        ins("grades", id=U("gmid", ck, s), created_at=ago(-mid), updated_at=ago(-mid), student_id=uid(s), class_id=cl["id"], grade_type="midterm",
            title="Kiểm tra giữa kỳ", score=round(rnd.uniform(4.5, 10), 1), max_score=10, weight=0.3, graded_by=uid(cl["teacher"]),
            graded_at=ago(-mid), is_final=False)

# ---------------------------------------------------------------------------
# Ghi danh + tiến độ + quiz + phiên học (learning_sessions)
# ---------------------------------------------------------------------------
ENROLL = {}
SUGG = {"superficial": ["Ghi chú 3 ý chính sau mỗi video", "Làm lại quiz cuối chương sau 1 ngày"],
        "distracted": ["Tắt thông báo điện thoại khi học", "Chia nhỏ thời gian học 25 phút (Pomodoro)"],
        "abandoned": ["Đặt mục tiêu nhỏ: hoàn thành 1 bài mỗi buổi", "Hỏi thầy cô ngay khi gặp phần khó"]}


def enroll(s, slug, days):
    c = COURSE[slug]
    eid = U("enroll", s, slug)
    total = len(c["lessons"])
    kind = rnd.choices(["done", "high", "mid", "low"], [10, 30, 40, 20])[0]
    ratio = {"done": 1.0, "high": rnd.uniform(0.65, 0.95), "mid": rnd.uniform(0.3, 0.65), "low": rnd.uniform(0.05, 0.3)}[kind]
    n_done = total if kind == "done" else min(total - 1, max(1, int(total * ratio)))
    last = rnd.uniform(0, min(days, 6))
    ins("enrollments", id=eid, created_at=ago(days), updated_at=ago(last), user_id=uid(s), course_id=c["id"], enrolled_at=ago(days),
        progress_percentage=round(100 * n_done / total, 2), completed_at=ago(last) if kind == "done" else None, last_accessed_at=ago(last),
        completed_lessons=n_done, total_lessons=total)
    ENROLL[(s, slug)] = dict(id=eid, n_done=n_done, days=days)
    for li, l in enumerate(c["lessons"][: n_done + (0 if kind == "done" else 1)]):
        done = li < n_done
        when = max(0.05, last + (days - last) * (1 - (li + 1) / max(1, n_done + 1)))
        secs = l["dur"] * 60
        watched = secs if done else int(secs * rnd.uniform(0.2, 0.7))
        ins("lesson_progress", id=U("lp", s, l["id"]), created_at=ago(when + 0.1), updated_at=ago(when), user_id=uid(s), lesson_id=l["id"],
            enrollment_id=eid, status="completed" if done else "in_progress", progress_percentage=100 if done else round(100 * watched / secs, 2),
            video_watched_seconds=watched, completed_at=ago(when) if done else None, last_accessed_at=ago(when),
            time_spent_seconds=int(watched * rnd.uniform(1.0, 1.5)), last_position_seconds=0 if done else watched, views_count=rnd.randint(1, 3),
            played_ranges=[{"start": 0, "end": watched}], watched_pct=round(100 * watched / secs, 2), fallback_duration_seconds=secs)
        for (lcid, typ) in l["contents"]:
            if typ == "video" or (done and typ == "article"):
                ins("content_progress", id=U("cp", s, lcid), user_id=uid(s), lesson_content_id=lcid, status="completed" if done else "in_progress",
                    video_watched_secs=watched if typ == "video" else 0, exercise_passed=False, completed_at=ago(when) if done else None,
                    last_accessed_at=ago(when), created_at=ago(when + 0.1), updated_at=ago(when))
        for qz in c["quizzes"]:
            if qz["lesson"] != l["id"] or not done:
                continue
            n_att = rnd.choice([1, 1, 2])
            for a in range(n_att):
                atid = U("qa", s, qz["id"], a)
                t = max(0.02, when - 0.01 * (n_att - a))
                answers, correct_n = [], 0
                for (qid, aids, cor) in qz["qs"]:
                    ok = rnd.random() < (0.6 + 0.25 * a)
                    pick = cor if ok else rnd.choice([x for x in aids if x != cor])
                    correct_n += ok
                    answers.append((qid, pick, ok))
                tot = len(qz["qs"])
                pct = round(100 * correct_n / tot, 2)
                ins("quiz_attempts", id=atid, created_at=ago(t), user_id=uid(s), quiz_id=qz["id"], mode="official" if a == n_att - 1 else "practice",
                    score=correct_n, total_points=tot, percentage=pct, is_passed=pct >= 70, time_spent_seconds=rnd.randint(90, 540),
                    started_at=ago(t + 0.006), completed_at=ago(t))
                for (qid, pick, ok) in answers:
                    ins("quiz_attempt_answers", id=U("qaa", atid, qid), created_at=ago(t), attempt_id=atid, question_id=qid,
                        selected_answer_ids=Arr([pick], "uuid"), is_correct=ok, points_earned=1 if ok else 0)
    return eid


for ck, cl in CLASS.items():
    for s in cl["students"]:
        if (s, cl["slug"]) not in ENROLL:
            enroll(s, cl["slug"], max(3, -cl["start"] + rnd.randint(1, 10)))
free_or_cheap = [s for s in PUBLISHED]
for s in STUDENTS:
    for slug in rnd.sample(free_or_cheap, rnd.randint(1, 3)):
        if (s, slug) not in ENROLL:
            enroll(s, slug, rnd.randint(5, 120))

# Phiên học (learning_sessions) 35 ngày gần nhất, đã kết thúc -> dữ liệu báo cáo phụ huynh / nhịp học
MY_LESSONS = defaultdict(list)
for (s, slug), e in ENROLL.items():
    ls = COURSE[slug]["lessons"]
    MY_LESSONS[s].extend(ls[: min(len(ls), e["n_done"] + 1)])
n_ls = 0
for s in STUDENTS:
    diligence = rnd.uniform(0.25, 0.85)
    base_focus = rnd.randint(45, 88)
    for d in range(35):
        if rnd.random() > diligence or not MY_LESSONS[s]:
            continue
        for k in range(rnd.choice([1, 1, 2, 3])):
            l = rnd.choice(MY_LESSONS[s])
            hour = rnd.choice([6.5, 12.5, 15.5, 19, 20, 20.5, 21, 21.5, 22])
            start_ago = d + (24 - hour) / 24 - k * 0.04 - (TODAY.weekday() * 0)  # quá khứ
            start_ago = max(start_ago, 0.03)
            focus = max(5, min(99, int(rnd.gauss(base_focus, 14))))
            label = "effective" if focus >= 75 else "superficial" if focus >= 55 else "distracted" if focus >= 25 else "abandoned"
            dur_s = int(l["dur"] * 60 * rnd.uniform(0.6, 1.4))
            active = int(dur_s * focus / 100)
            lsid = U("lsess", s, d, k)
            end_ago = max(0.01, start_ago - dur_s / 86400)
            ins("learning_sessions", id=lsid, created_at=ago(start_ago), user_id=uid(s), lesson_id=l["id"], client_started_at=ago(start_ago),
                event_count=5, last_event_at=ago(end_ago), ended_at=ago(end_ago), focus_score=focus, label=label, active_seconds=active,
                suggestions=[] if label == "effective" else SUGG[label], recompute_pending=False)
            n_ls += 1
            hid = int(dur_s * 1000 * rnd.uniform(0.2, 0.5))
            TABLES.setdefault("learning_session_events", []).append(dict(_sid=lsid, rows=[
                ("play", 0, 0.0), ("tab_hidden", hid, hid / 1000), ("tab_visible", hid + int((100 - focus) * 900), hid / 1000),
                ("interaction", dur_s * 600, dur_s * 0.6), ("pause", dur_s * 1000, float(dur_s))], when=start_ago))

# Đánh giá khoá học
REVIEW_TXT = {5: ["Thầy giảng dễ hiểu, ví dụ gần gũi. Con em rất thích!", "Khoá học rất đáng tiền, bài tập vừa sức.", "Học xong em tự làm được dự án nhỏ, cảm ơn thầy cô!"],
              4: ["Nội dung tốt, mong có thêm bài tập nâng cao.", "Video rõ ràng, thỉnh thoảng hơi nhanh một chút.", "Quiz cuối chương giúp em ôn bài tốt."],
              3: ["Ổn, nhưng một số bài hơi dài.", "Cần thêm ví dụ thực tế hơn."]}
for (s, slug), e in ENROLL.items():
    if e["n_done"] >= 3 and rnd.random() < 0.35:
        r = rnd.choices([5, 4, 3], [55, 35, 10])[0]
        ins("reviews", id=U("rv", s, slug), created_at=ago(rnd.uniform(0.5, max(1, e["days"] * 0.5))), updated_at=ago(0.5), user_id=uid(s),
            course_id=COURSE[slug]["id"], rating=r, comment=rnd.choice(REVIEW_TXT[r]))

# Thông báo cho phụ huynh khi con vắng/đi muộn (buổi gần đây)
for p, kids in PARENT_OF.items():
    for k in kids:
        for ck, cl in CLASS.items():
            if k not in cl["students"]:
                continue
            recent = [s for s in cl["sessions"] if s["status"] == "completed" and s["off"] >= -14]
            for sess in recent:
                att = next((r for r in TABLES["session_attendances"] if r["id"] == U("satt", sess["id"], k)), None)
                if att and att["status"] in ("absent", "late"):
                    typ = "child_absent" if att["status"] == "absent" else "child_late"
                    what = "vắng mặt không phép" if typ == "child_absent" else f"vào lớp muộn {att['late_minutes']} phút"
                    ins("notifications", id=U("noti", p, sess["id"], k), created_at=at_local(sess["off"], sess["start"], 30), user_id=uid(p),
                        title=f"{USERS[k]['name']} {'vắng mặt' if typ == 'child_absent' else 'đi học muộn'} buổi học",
                        content=f"{USERS[k]['name']} {what} tại lớp “{cl['name']}”, buổi {sess['n']} ({sess['topic']}).",
                        notification_type=typ, reference_type="class_session", reference_id=sess["id"], is_read=sess["off"] < -7,
                        data={"student_id": uid(k), "class_id": cl["id"], "session_id": sess["id"]})

# ---------------------------------------------------------------------------
# Xuất SQL
# ---------------------------------------------------------------------------
RECOMPUTE = """
-- Tính lại bộ đếm của các khoá seed_bulk
UPDATE courses c SET total_lessons = s.n, total_duration_minutes = s.mins
FROM (SELECT se.course_id, count(l.id) n, coalesce(sum(l.duration_minutes), 0) mins
      FROM sections se JOIN lessons l ON l.section_id = se.id WHERE se.deleted_at IS NULL GROUP BY se.course_id) s
WHERE s.course_id = c.id AND c.id = ANY(%(ids)s);
UPDATE courses c SET total_students = e.n
FROM (SELECT course_id, count(*) n FROM enrollments WHERE deleted_at IS NULL GROUP BY course_id) e
WHERE e.course_id = c.id AND c.id = ANY(%(ids)s);
UPDATE courses c SET average_rating = r.avg, total_reviews = r.n
FROM (SELECT course_id, round(avg(rating)::numeric, 2) avg, count(*) n FROM reviews WHERE deleted_at IS NULL GROUP BY course_id) r
WHERE r.course_id = c.id AND c.id = ANY(%(ids)s);
UPDATE enrollments e SET total_lessons = c.total_lessons FROM courses c
WHERE c.id = e.course_id AND c.id = ANY(%(ids)s) AND e.total_lessons IS DISTINCT FROM c.total_lessons;
"""


def uuid_arr(ids):
    return "ARRAY[" + ",".join(q(x) for x in ids) + "]::uuid[]"


def emit_insert():
    out = []
    w = out.append
    w("-- 40Study · seed_bulk (sinh tự động bởi scripts/seed_bulk/gen_bulk.py) — CHỈ DÙNG CHO DB LOCAL")
    w("\\set ON_ERROR_STOP on")
    w("BEGIN;")
    w("DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM users WHERE email = 'student1@demo.com') OR NOT EXISTS (SELECT 1 FROM users WHERE email = 'admin@demo.com') THEN "
      "RAISE EXCEPTION 'Chạy go run ./cmd/seed trước (cần student1@demo.com, admin@demo.com, system_roles)'; END IF; END $$;")
    total = 0
    for t in ORDER + [t for t in TABLES if t not in ORDER]:
        rows = TABLES.get(t)
        if not rows:
            continue
        w(f"\n-- {t}: {len(rows)} dòng")
        if t == "learning_session_events":
            for r in rows:
                vals = ",".join(f"({q(r['_sid'])}::uuid,{q(et)},{ms},{pos},{lit(ago(r['when']))})" for et, ms, pos in r["rows"])
                w(f"INSERT INTO learning_session_events (session_id,event_type,at_ms,position_seconds,created_at) SELECT * FROM (VALUES {vals}) v "
                  f"WHERE NOT EXISTS (SELECT 1 FROM learning_session_events WHERE session_id = {q(r['_sid'])});")
                total += len(r["rows"])
            continue
        cols = []
        for r in rows:
            for c in r:
                if c not in cols:
                    cols.append(c)
        for i in range(0, len(rows), 300):
            chunk = rows[i:i + 300]
            vals = ",\n  ".join("(" + ",".join(lit(r.get(c)) for c in cols) + ")" for r in chunk)
            w(f"INSERT INTO {t} ({','.join(cols)}) VALUES\n  {vals}\nON CONFLICT DO NOTHING;")
        total += len(rows)
    w(RECOMPUTE % {"ids": uuid_arr([c["id"] for c in COURSE.values()])})
    w("COMMIT;")
    w(f"-- Tổng: {total} dòng")
    return "\n".join(out)


def emit_reset():
    out = ["-- 40Study · seed_bulk RESET: xoá đúng các dòng do gen_bulk.py tạo (theo id cố định)", "\\set ON_ERROR_STOP on", "BEGIN;"]
    ls_ids = [r["id"] for r in TABLES.get("learning_sessions", [])]
    for i in range(0, len(ls_ids), 2000):
        out.append(f"DELETE FROM learning_session_events WHERE session_id = ANY({uuid_arr(ls_ids[i:i + 2000])});")
    for t in reversed(ORDER):
        if t in ("learning_session_events",):
            continue
        ids = [r["id"] for r in TABLES.get(t, [])]
        if t == "categories":
            continue  # giữ danh mục (có thể đã được dùng bởi khoá khác)
        for i in range(0, len(ids), 2000):
            out.append(f"DELETE FROM {t} WHERE id = ANY({uuid_arr(ids[i:i + 2000])});")
    out.append("COMMIT;")
    return "\n".join(out)


if __name__ == "__main__":
    if "--reset" in sys.argv:
        sys.stdout.write(emit_reset() + "\n")
    else:
        sys.stdout.write(emit_insert() + "\n")
        for t, rows in TABLES.items():
            n = sum(len(r["rows"]) for r in rows) if t == "learning_session_events" else len(rows)
            print(f"{t}: {n}", file=sys.stderr)
        print(f"assignments(generated): {n_assign}, learning_sessions: {n_ls}", file=sys.stderr)
