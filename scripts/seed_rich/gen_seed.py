# -*- coding: utf-8 -*-
"""Sinh file SQL seed dữ liệu lớn cho môi trường LOCAL/DEV của 40Study.

    python3 scripts/seed_rich/gen_seed.py > scripts/seed-rich-demo.sql
    docker exec -i study_postgres psql -U study_user -d study_db -v ON_ERROR_STOP=1 < scripts/seed-rich-demo.sql

Chạy SAU `go run ./cmd/seed` (cần system_roles, achievements, coin_packages, vouchers... của seed Go).
- UUID cố định (uuid5) + ON CONFLICT DO NOTHING => chạy lại không nhân bản.
- Mốc thời gian tương đối theo now()/current_date => dữ liệu luôn "mới" khi nạp.
- Mật khẩu tài khoản mới = mật khẩu demo của seed Go (copy hash từ student1@demo.com).
- Cuối file tính lại các bộ đếm dẫn xuất (tổng học viên, rating, member_count, số dư ví...).
"""
import datetime
import json
import random
import sys
import uuid
from collections import OrderedDict, defaultdict

sys.path.insert(0, __import__("os").path.dirname(__file__))
import catalog as K  # noqa: E402

rnd = random.Random(20261201)
TODAY = datetime.date.today()  # SQL căn theo ngày sinh file: sinh lại trước khi nạp vào ngày khác
NS = uuid.UUID("6f1c2d3e-4b5a-4c6d-8e7f-40d5eed00001")


def U(*k):
    return str(uuid.uuid5(NS, "/".join(map(str, k))))


class R(str):
    """Biểu thức SQL thô."""


class Arr:
    def __init__(self, items, typ):
        self.items, self.typ = items, typ


def ago(d=0, h=0, m=0):
    # mốc quá khứ: không bao giờ rơi vào tương lai (dùng ahead() cho tương lai)
    secs = max(0, int(d * 86400 + h * 3600 + m * 60))
    return R(f"(now() - interval '{secs} seconds')")


def ahead(d=0, h=0, m=0):
    secs = int(d * 86400 + h * 3600 + m * 60)
    return R(f"(now() + interval '{secs} seconds')")


def day(n):
    return R(f"(current_date + {int(n)})")


def at_local(n_days, hhmm):
    """Mốc giờ địa phương VN của ngày current_date+n."""
    return R(f"((current_date + {int(n_days)})::timestamp + time '{hhmm}') AT TIME ZONE 'Asia/Ho_Chi_Minh'")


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


def USER(email):
    return R(f"(SELECT id FROM users WHERE email = {q(email)} AND deleted_at IS NULL)")


# ---------------------------------------------------------------------------
# Thu thập hàng theo bảng, xuất theo thứ tự phụ thuộc
# ---------------------------------------------------------------------------
TABLES = OrderedDict()
NO_ID = {"course_tags", "role_permissions"}
HAS_UPDATED = set()


SEEN = defaultdict(set)


def ins(table, **row):
    if table not in NO_ID:
        row.setdefault("id", U(table, len(TABLES.get(table, []))))
        if row["id"] in SEEN[table]:
            return row["id"]
        SEEN[table].add(row["id"])
    TABLES.setdefault(table, []).append(row)
    return row.get("id")


ORDER = """organizations roles role_permissions users user_system_roles user_organization_roles teacher_profiles
user_preferences notification_settings reminder_settings user_oauth_providers verification_codes
categories tags courses course_tags sections lessons course_exercises exercise_test_cases quizzes questions question_answers
lesson_contents lesson_attachments lesson_articles
classes teacher_classes student_classes class_schedules livestream_sessions class_sessions class_lesson_contents
livestream_analytics livestream_recordings participants chat_messages whiteboard_snapshots
assignments test_cases submissions extension_requests grade_columns grades final_grades session_attendances attendances
absence_requests vouchers voucher_applicabilities coupons
orders order_items order_status_histories payment_events bank_transaction_usages coupon_usages voucher_logs user_vouchers
certificates enrollments lesson_progress content_progress quiz_attempts quiz_attempt_answers exercise_submissions
learning_sessions learning_session_events user_notes reviews review_reactions wishlists cart_items
discussions discussion_votes
parent_student_relations parent_invitations parent_link_requests
friendships user_blocks groups group_members group_join_requests conversations conversation_participants
messages message_reactions message_mentions message_attachments
achievements user_achievements user_achievement_progress point_rules user_points point_transactions daily_checkins
user_streaks leaderboard_entries learning_goals user_coin_wallets coin_transactions coin_purchases rewards reward_redemptions coin_rewards
contests contest_problems contest_prizes contest_participants contest_submissions contest_awards
notifications personal_events instructor_payouts reports audit_logs video_uploads""".split()

# ---------------------------------------------------------------------------
# Người dùng
# ---------------------------------------------------------------------------
HO = ["Nguyễn", "Trần", "Lê", "Phạm", "Hoàng", "Huỳnh", "Phan", "Vũ", "Võ", "Đặng", "Bùi", "Đỗ", "Hồ", "Ngô", "Dương", "Lý"]
DEM_NAM = ["Văn", "Minh", "Quốc", "Đức", "Gia", "Hữu", "Thành", "Anh", "Tuấn", "Hoàng"]
DEM_NU = ["Thị", "Ngọc", "Thu", "Minh", "Phương", "Bảo", "Khánh", "Thanh", "Mai", "Hải"]
TEN_NAM = ["An", "Bình", "Cường", "Dũng", "Huy", "Khang", "Long", "Nam", "Phúc", "Quân", "Sơn", "Thắng", "Trung", "Việt", "Khôi", "Đạt", "Hiếu", "Tùng"]
TEN_NU = ["Anh", "Chi", "Dung", "Giang", "Hà", "Hạnh", "Hương", "Lan", "Linh", "My", "Ngân", "Nhi", "Oanh", "Quỳnh", "Trang", "Vy", "Yến", "Thảo"]
CITIES = ["Hà Nội", "TP. Hồ Chí Minh", "Đà Nẵng", "Hải Phòng", "Cần Thơ", "Huế", "Nha Trang", "Vinh"]


def vn_name(i):
    r = random.Random(i * 7919)
    if r.random() < 0.5:
        return f"{r.choice(HO)} {r.choice(DEM_NAM)} {r.choice(TEN_NAM)}"
    return f"{r.choice(HO)} {r.choice(DEM_NU)} {r.choice(TEN_NU)}"


PW = R("(SELECT password_hash FROM users WHERE email = 'student1@demo.com' AND deleted_at IS NULL LIMIT 1)")
SYSROLE = lambda n: R(f"(SELECT id FROM system_roles WHERE name = {q(n)})")  # noqa: E731
ADMIN = USER("admin@demo.com")

USERS = {}  # key -> dict(id, email, name, kind)


def make_user(key, email, name, kind, roles, created_days, **extra):
    uid = U("user", email)
    av = f"https://i.pravatar.cc/300?u={email}"
    row = dict(
        id=uid, created_at=ago(created_days), updated_at=ago(rnd.randint(0, 5)), email=email, password_hash=PW,
        user_name=email.split("@")[0].replace(".", "_"), full_name=name, avatar_url=av,
        phone="09" + "".join(str(random.Random(email).randint(0, 9)) for _ in range(8)),
        is_verified=True, is_active=True, last_login_at=ago(rnd.random() * 6, rnd.randint(0, 20)),
        timezone="Asia/Ho_Chi_Minh",
        bio=extra.pop("bio", None),
        date_of_birth=extra.pop("dob", None),
    )
    row.update(extra)
    ins("users", **row)
    for r in roles:
        ins("user_system_roles", id=U("usr", email, r), user_id=uid, system_role_id=SYSROLE(r), granted_at=ago(created_days),
            granted_by=ADMIN, status="active", created_at=ago(created_days), updated_at=ago(created_days))
    USERS[key] = dict(id=uid, email=email, name=name, kind=kind, created=created_days)
    return uid


# Giáo viên mới (gv01..gv12)
TEACHER_SPECS = [
    ("Frontend & JavaScript", "Thạc sĩ CNTT - ĐH Bách khoa Hà Nội", 8),
    ("Backend Node.js & Go", "Kỹ sư phần mềm - ĐH Công nghệ, ĐHQGHN", 10),
    ("Thiết kế web", "Cử nhân Đồ hoạ - ĐH Mỹ thuật Công nghiệp", 6),
    ("Mobile React Native & Android", "Kỹ sư CNTT - ĐH FPT", 7),
    ("iOS & Python cho học sinh", "Thạc sĩ Giáo dục - ĐH Sư phạm Hà Nội", 12),
    ("Cơ sở dữ liệu & Thuật toán", "Tiến sĩ Khoa học máy tính - ĐH Quốc gia TP.HCM", 15),
    ("Machine Learning", "Tiến sĩ AI - University of Tokyo", 9),
    ("Ứng dụng AI & Tin học văn phòng", "Thạc sĩ Hệ thống thông tin - ĐH Kinh tế Quốc dân", 11),
    ("Cloud & DevOps", "AWS Certified Solutions Architect", 9),
    ("Linux & Bảo mật", "OSCP, CEH - Học viện Kỹ thuật Mật mã", 13),
    ("UI/UX Design", "Cử nhân Thiết kế - RMIT Việt Nam", 7),
    ("Lập trình game", "Kỹ sư phần mềm - ĐH Bách khoa Đà Nẵng", 5),
]
BANKS = ["Vietcombank", "Techcombank", "MB Bank", "VPBank", "ACB", "BIDV", "VietinBank", "TPBank"]

for i, (spec, edu, yrs) in enumerate(TEACHER_SPECS, 1):
    key = f"gv{i:02d}"
    email = f"giaovien{i:02d}@demo.com"
    name = vn_name(1000 + i)
    created = 300 - i * 7
    status = "approved"
    roles = ["TEACHER"]
    make_user(key, email, name, "teacher", roles, created,
              bio=f"Giảng viên {spec}, {yrs} năm kinh nghiệm giảng dạy và làm dự án thực tế.")
    ins("teacher_profiles", id=U("tp", email), created_at=ago(created), updated_at=ago(created - 3), user_id=USERS[key]["id"],
        specialization=spec, education=edu, experience_years=yrs,
        certificate_info=f"Chứng chỉ giảng dạy nghiệp vụ sư phạm; {spec}", department=spec.split(" ")[0],
        bank_name=BANKS[i % len(BANKS)], bank_account_number=f"{1903000000 + i * 1371}", bank_account_name=name.upper(),
        approval_status=status, reviewed_by=ADMIN, reviewed_at=ago(created - 2), resubmission_count=0)

# Ứng viên giáo viên: 2 chờ duyệt, 1 bị từ chối (đã nộp lại 1 lần)
for j, (st, reason) in enumerate([("pending", None), ("pending", None),
                                   ("rejected", "Chứng chỉ chuyên môn chưa rõ ràng, vui lòng bổ sung bằng cấp hoặc dự án minh chứng.")], 1):
    key = f"ungvien{j:02d}"
    email = f"ungvien{j:02d}@demo.com"
    make_user(key, email, vn_name(1500 + j), "applicant", ["STUDENT", "TEACHER_APPLICANT"], 20 - j * 4)
    ins("teacher_profiles", id=U("tp", email), created_at=ago(6 - j), updated_at=ago(5 - j), user_id=USERS[key]["id"],
        specialization=["Lập trình Python", "Toán ứng dụng cho AI", "Thiết kế đồ hoạ"][j - 1],
        education=["Cử nhân CNTT - ĐH Cần Thơ", "Thạc sĩ Toán - ĐH Khoa học Tự nhiên", "Cao đẳng Thiết kế"][j - 1],
        experience_years=[3, 5, 1][j - 1], certificate_info="Đã đính kèm bảng điểm và chứng chỉ.",
        bank_name="Vietcombank", bank_account_number=f"00710000{j}2345", bank_account_name=vn_name(1500 + j).upper(),
        approval_status=st, rejection_reason=reason, reviewed_by=ADMIN if st == "rejected" else None,
        reviewed_at=ago(2) if st == "rejected" else None, resubmission_count=1 if st == "rejected" else 0)

# Học viên hv01..hv60
STUDENTS = []
for i in range(1, 61):
    key = f"hv{i:02d}"
    email = f"hocvien{i:02d}@demo.com"
    created = rnd.randint(5, 330)
    age = rnd.choice([12, 13, 14, 15, 16, 17, 19, 20, 21, 22, 24, 27, 30, 35])
    extra = dict(dob=R(f"(current_date - interval '{age * 365 + rnd.randint(0, 300)} days')::date"),
                 bio=rnd.choice([None, f"Đang học tại {rnd.choice(CITIES)}. Yêu thích lập trình và công nghệ.",
                                 "Mục tiêu: trở thành full-stack developer trong 1 năm.", "Học sinh chuyên Tin, thích thuật toán."]))
    if i == 58:
        extra.update(is_active=False, locked_reason="Spam tin nhắn quảng cáo trong nhóm học tập", locked_at=ago(3), locked_by=ADMIN)
    if i == 59:
        extra.update(is_verified=False, last_login_at=None)
    if i == 60:
        extra.update(last_login_at=ago(95))
    if age < 18:
        extra.update(parent_email=f"phuhuynh{((i - 1) % 15) + 1:02d}@demo.com")
    make_user(key, email, vn_name(i), "student", ["STUDENT"], created, **extra)
    STUDENTS.append(key)

# Phụ huynh ph01..ph15
PARENTS = []
for i in range(1, 16):
    key = f"ph{i:02d}"
    make_user(key, f"phuhuynh{i:02d}@demo.com", vn_name(3000 + i), "parent", ["PARENT"], rnd.randint(20, 200))
    PARENTS.append(key)

# Quản trị viên phụ
for i in range(1, 3):
    make_user(f"qt{i:02d}", f"quantri{i:02d}@demo.com", vn_name(5000 + i), "admin", ["SYSTEM_ADMIN"], 250)

# Tài khoản seed Go dùng lại (không tạo mới, chỉ tham chiếu)
for key, email, kind in [("teacher1", "teacher1@demo.com", "teacher"), ("teacher2", "teacher2@demo.com", "teacher"),
                         ("student1", "student1@demo.com", "student"), ("student2", "student2@demo.com", "student"),
                         ("student3", "student3@demo.com", "student"), ("parent1", "parent1@demo.com", "parent")]:
    USERS[key] = dict(id=USER(email), email=email, name=email, kind=kind, created=200, ext=True)

ALL_STUDENTS = STUDENTS + ["student1", "student2", "student3"]
ACTIVE_STUDENTS = [s for s in ALL_STUDENTS if s not in ("hv58", "hv59")]
TEACHERS = [f"gv{i:02d}" for i in range(1, 13)]


def uid(key):
    return USERS[key]["id"]


# Thiết lập cá nhân
for key, u in USERS.items():
    if u.get("ext"):
        continue
    ins("user_preferences", id=U("pref", key), user_id=u["id"], daily_study_goal_minutes=rnd.choice([15, 30, 45, 60, 90]),
        weekly_lesson_goal=rnd.choice([3, 5, 7, 10]), reminder_enabled=rnd.random() < 0.7,
        reminder_time=rnd.choice(["07:00", "12:30", "20:00", "21:30"]), timezone="Asia/Ho_Chi_Minh", language="vi",
        profile_visibility=rnd.choice(["public", "public", "public", "friends", "private"]),
        activity_status=rnd.choice(["everyone", "everyone", "friends", "nobody"]), leaderboard_display=rnd.choice(["name", "name", "name", "username", "anonymous"]),
        created_at=ago(u["created"]), updated_at=ago(rnd.randint(0, 30)))
    ins("notification_settings", id=U("ns", key), user_id=u["id"], email_course_updates=True,
        email_promotions=rnd.random() < 0.4, email_recommendations=rnd.random() < 0.6, push_course_updates=True,
        push_quiz_reminders=True, push_promotions=rnd.random() < 0.3, push_achievements=True,
        push_streak_reminders=rnd.random() < 0.8, created_at=ago(u["created"]), updated_at=ago(1))
    if u["kind"] in ("student", "teacher"):
        for ev in ["livestream", "assignment", "class", "quiz"]:
            ins("reminder_settings", id=U("rs", key, ev), user_id=u["id"], event_type=ev,
                remind_before_minutes=Arr(rnd.choice([[15], [30, 5], [60, 15], [1440, 60]]), "int4"),
                channels=Arr(rnd.choice([["in_app"], ["in_app", "email"], ["in_app", "push"]]), "text"),
                is_enabled=rnd.random() < 0.85, created_at=ago(u["created"]), updated_at=ago(2))

for key in rnd.sample(STUDENTS, 12):
    ins("user_oauth_providers", id=U("oauth", key), user_id=uid(key), provider=rnd.choice(["google", "google", "github", "facebook"]),
        provider_user_id=str(100000000000 + rnd.randint(0, 10 ** 9)), email=USERS[key]["email"],
        created_at=ago(USERS[key]["created"]))
ins("verification_codes", id=U("vc", "hv59"), user_id=uid("hv59"), code="482913", type="email", expires_at=ahead(0, 0, 10), is_used=False, created_at=ago(0, 0, 5))
ins("verification_codes", id=U("vc", "hv12"), user_id=uid("hv12"), code="771204", type="password_reset", expires_at=ago(1), is_used=True, created_at=ago(1, 1))

# ---------------------------------------------------------------------------
# Tổ chức (trung tâm/trường) + vai trò tổ chức
# ---------------------------------------------------------------------------
ORGS = [
    ("bk", "Trung tâm Tin học Bách Khoa", "Đào tạo lập trình và tin học ứng dụng cho sinh viên, người đi làm tại Hà Nội.", "gv06", ["gv01", "gv02", "gv07"]),
    ("hnc", "Học viện Lập trình HanoiCode", "Bootcamp full-stack 6 tháng, cam kết đầu ra.", "gv02", ["gv03", "gv04", "gv09", "teacher1"]),
    ("sg", "Trung tâm Công nghệ Sài Gòn Tech", "Chuỗi trung tâm đào tạo công nghệ tại TP.HCM.", "gv08", ["gv05", "gv10", "gv11", "gv12"]),
    ("thcs", "Trường THCS Nguyễn Du - CLB Tin học", "Câu lạc bộ Tin học dành cho học sinh lớp 6-9.", "gv05", ["gv06"]),
]
ORG = {}
for code, name, desc, owner, teachers in ORGS:
    oid = U("org", code)
    ORG[code] = oid
    ins("organizations", id=oid, created_at=ago(280), updated_at=ago(10), name=name, description=desc, status="active",
        timezone="Asia/Ho_Chi_Minh")
    for rn in ["ORG_OWNER", "ORG_TEACHER", "ORG_STUDENT"]:
        rid = U("role", code, rn)
        ins("roles", id=rid, created_at=ago(280), updated_at=ago(280), name=rn, organization_id=oid,
            description={"ORG_OWNER": "Chủ tổ chức", "ORG_TEACHER": "Giáo viên của tổ chức", "ORG_STUDENT": "Học viên của tổ chức"}[rn],
            status="active")
        TABLES.setdefault("role_permissions", []).append(dict(
            _raw=f"INSERT INTO role_permissions (role_id, permission_id, created_at) SELECT {q(rid)}, rp.permission_id, now() "
                 f"FROM role_permissions rp JOIN roles r ON r.id = rp.role_id WHERE r.name = {q(rn)} AND r.organization_id = "
                 f"(SELECT id FROM organizations WHERE name = 'Trung tâm Lập trình ABC') ON CONFLICT DO NOTHING"))

ORG_MEMBERS = defaultdict(set)


def org_grant(code, key, role, days=200, status="active"):
    ins("user_organization_roles", id=U("uor", code, key, role), user_id=uid(key), role_id=U("role", code, role),
        organization_id=ORG[code], granted_at=ago(days), granted_by=uid(ORGS_BY[code][3]), status=status,
        created_at=ago(days), updated_at=ago(days),
        revoked_by=uid(ORGS_BY[code][3]) if status == "inactive" else None, revoked_at=ago(5) if status == "inactive" else None)
    if status == "active":
        ORG_MEMBERS[code].add(key)


ORGS_BY = {o[0]: o for o in ORGS}
for code, name, desc, owner, teachers in ORGS:
    org_grant(code, owner, "ORG_OWNER", 280)
    for t in teachers:
        org_grant(code, t, "ORG_TEACHER", rnd.randint(100, 270))

# ---------------------------------------------------------------------------
# Danh mục, tag, khoá học, nội dung
# ---------------------------------------------------------------------------
for slug, name, parent, desc, order in K.CATEGORIES:
    ins("categories", id=U("cat", slug), created_at=ago(300), updated_at=ago(300),
        parent_id=(U("cat", parent) if parent in {c[0] for c in K.CATEGORIES} else R(f"(SELECT id FROM categories WHERE slug = {q(parent)})")) if parent else None,
        name=name, slug=slug, description=desc, display_order=order, is_active=True)


def tslug(n):
    return {"C#": "c-sharp", "C++": "cpp", "UI/UX": "ui-ux", "Node.js": "node-js", "Next.js": "next-js", "Vue.js": "vue-js",
            "Bảo mật": "bao-mat", "Thuật toán": "thuat-toan"}.get(n, n.lower().replace(" ", "-").replace(".", "-"))


for t in K.TAGS:
    ins("tags", id=U("tag", t), created_at=ago(300), name=t, slug=tslug(t))

VIDEO_URLS = [
    "https://interactive-examples.mdn.mozilla.net/media/cc0-videos/flower.mp4",
    "https://storage.googleapis.com/gtv-videos-bucket/sample/BigBuckBunny.mp4",
    "https://storage.googleapis.com/gtv-videos-bucket/sample/ElephantsDream.mp4",
    "https://storage.googleapis.com/gtv-videos-bucket/sample/ForBiggerBlazes.mp4",
    "https://storage.googleapis.com/gtv-videos-bucket/sample/ForBiggerEscapes.mp4",
]

COURSE = {}  # slug -> info
EX_IDS = []
for ei, (title, desc, diff, starter, tests) in enumerate(K.EXERCISES):
    exid = U("exercise", ei)
    EX_IDS.append(exid)
    ins("course_exercises", id=exid, created_at=ago(200), updated_at=ago(30), title=title, description=desc, difficulty=diff,
        language=Arr(["python", "javascript", "cpp", "go"], "text"), starter_code=starter, time_limit=2000, memory_limit=256000,
        pass_percentage=100, created_by=uid("gv06"))
    for ti, (inp, out) in enumerate(tests):
        ins("exercise_test_cases", id=U("etc", ei, ti), exercise_id=exid, input=inp, expected_output=out, is_hidden=ti >= 2,
            display_order=ti + 1, created_at=ago(200))

LESSON_ARTICLE = """## {title}

Trong bài này chúng ta sẽ tìm hiểu **{title}** — một phần quan trọng của chương *{section}*.

### Mục tiêu
- Hiểu khái niệm và khi nào nên dùng
- Làm theo ví dụ minh hoạ từng bước
- Tự luyện với bài tập cuối bài

### Ví dụ
```
// Ví dụ minh hoạ cho: {title}
```

> Mẹo: hãy tự gõ lại ví dụ thay vì copy, bạn sẽ nhớ lâu hơn.
"""

def build_course(ci, c):
    cid = U("course", c["slug"])
    instr = uid(c["instructor"])
    status = c["status"]
    created = rnd.randint(120, 320) if status in ("published", "archived") else rnd.randint(5, 40)
    is_free = c["price"] == 0
    info = dict(id=cid, slug=c["slug"], status=status, price=c["price"], discount=c["discount"], instructor=c["instructor"],
                lessons=[], contents=[], quizzes=[], is_free=is_free, title=c["title"], created=created, code=c["code"])
    COURSE[c["slug"]] = info
    ins("courses", id=cid, created_at=ago(created), updated_at=ago(rnd.randint(1, 20)), instructor_id=instr,
        category_id=R(f"(SELECT id FROM categories WHERE slug = {q(c['category'])})"), title=c["title"], slug=c["slug"],
        short_description=c["short"],
        description=c["short"] + "\n\nKhoá học gồm video bài giảng, bài đọc, quiz cuối chương" +
        (", bài tập lập trình chấm tự động" if c["code"] else "") + " và chứng chỉ khi hoàn thành.\n\n" +
        "Bạn sẽ học được:\n" + "\n".join("- " + o for o in c["objectives"]),
        thumbnail_url=f"https://picsum.photos/seed/{c['slug']}/800/450",
        preview_video_url=VIDEO_URLS[ci % len(VIDEO_URLS)], level=c["level"], language="vi", price=c["price"],
        discount_price=c["discount"], discount_expires_at=ahead(rnd.randint(5, 25)) if c["discount"] else None,
        total_duration_minutes=0, total_lessons=0, total_students=0, average_rating=0, total_reviews=0,
        requirements=Arr(c["requirements"], "text"), objectives=Arr(c["objectives"], "text"), target_audience=Arr(c["audience"], "text"),
        status=status, published_at=ago(created - 2) if status in ("published", "archived") else None,
        is_featured=c["featured"], is_free=is_free, sequential=ci % 4 == 0, min_video_pct=80 if ci % 4 == 0 else 0,
        submitted_at=ago(3) if status in ("pending_review", "rejected") else (ago(created - 1) if status == "published" else None),
        rejection_reason=c.get("rejection"), reviewed_by=ADMIN if status in ("published", "rejected", "archived") else None,
        reviewed_at=ago(1) if status == "rejected" else (ago(created - 2) if status in ("published", "archived") else None))
    for t in c["tags"]:
        TABLES.setdefault("course_tags", []).append(dict(course_id=cid, tag_id=R(f"(SELECT id FROM tags WHERE name = {q(t)})")))

    qbank = c["quiz"]
    for si, (stitle, lessons) in enumerate(c["sections"]):
        sid = U("section", c["slug"], si)
        ins("sections", id=sid, created_at=ago(created), updated_at=ago(created), course_id=cid, title=stitle,
            description=f"Các bài học về {stitle.lower()}.", display_order=si + 1)
        for li, ltitle in enumerate(lessons):
            lid = U("lesson", c["slug"], si, li)
            dur = rnd.randint(6, 22)
            is_last = li == len(lessons) - 1
            ins("lessons", id=lid, section_id=sid, title=ltitle, description=f"{ltitle} — bài {li + 1} của chương {stitle}.",
                display_order=li + 1, duration_minutes=dur, is_preview=(si == 0 and li < 2), is_mandatory=True,
                created_at=ago(created), updated_at=ago(created))
            linfo = dict(id=lid, title=ltitle, dur=dur, contents=[])
            info["lessons"].append(linfo)
            order = 1
            # video chính
            vcid = U("lc", lid, "video")
            ins("lesson_contents", id=vcid, lesson_id=lid, type="video", title=ltitle, video_url=VIDEO_URLS[(ci + si + li) % len(VIDEO_URLS)],
                duration=dur * 60, is_mandatory=True, display_order=order, created_at=ago(created), updated_at=ago(created))
            linfo["contents"].append((vcid, "video"))
            order += 1
            # bài đọc cho 1/3 số bài
            if (si + li) % 3 == 1:
                acid = U("lc", lid, "article")
                ins("lesson_contents", id=acid, lesson_id=lid, type="article", duration=0, title=f"Bài đọc: {ltitle}",
                    article_body=LESSON_ARTICLE.format(title=ltitle, section=stitle), is_mandatory=False, display_order=order,
                    created_at=ago(created), updated_at=ago(created))
                linfo["contents"].append((acid, "article"))
                order += 1
            # bài tập code ở bài cuối chương với khoá lập trình
            if c["code"] and is_last:
                ex = EX_IDS[(ci + si) % len(EX_IDS)]
                ecid = U("lc", lid, "exercise")
                ins("lesson_contents", id=ecid, lesson_id=lid, type="exercise", duration=0, title=f"Luyện tập: {K.EXERCISES[(ci + si) % len(K.EXERCISES)][0]}",
                    exercise_id=ex, is_mandatory=False, display_order=order, created_at=ago(created), updated_at=ago(created))
                linfo["contents"].append((ecid, "exercise"))
                order += 1
            # quiz cuối chương
            if qbank and is_last:
                qzid = U("quiz", c["slug"], si)
                ins("quizzes", id=qzid, created_at=ago(created), updated_at=ago(created), lesson_id=lid, course_id=cid,
                    title=f"Kiểm tra chương {si + 1}: {stitle}", description=f"Ôn lại kiến thức chương {stitle}.",
                    time_limit_minutes=10 + 5 * (len(qbank) > 3), pass_percentage=70, max_attempts=3, trigger_type="manual",
                    shuffle_questions=True, shuffle_answers=True, show_correct_answers=True, is_ai_generated=False, created_by=instr)
                qs = []
                picks = [qbank[(si + k) % len(qbank)] for k in range(min(4, len(qbank)))]
                for qi, (qt, answers, correct, expl) in enumerate(picks):
                    qid = U("question", qzid, qi)
                    ins("questions", id=qid, created_at=ago(created), updated_at=ago(created), quiz_id=qzid, question_text=qt,
                        question_type="single_choice", explanation=expl, points=1, display_order=qi + 1, is_ai_generated=False)
                    aids = []
                    for ai, a in enumerate(answers):
                        aid = U("answer", qid, ai)
                        aids.append(aid)
                        ins("question_answers", id=aid, created_at=ago(created), question_id=qid, answer_text=a, is_correct=ai == correct,
                            display_order=ai + 1)
                    qs.append((qid, aids, aids[correct]))
                qcid = U("lc", lid, "quiz")
                ins("lesson_contents", id=qcid, lesson_id=lid, type="quiz", duration=0, title=f"Quiz chương {si + 1}", quiz_id=qzid,
                    is_mandatory=False, display_order=order, created_at=ago(created), updated_at=ago(created))
                linfo["contents"].append((qcid, "quiz"))
                info["quizzes"].append(dict(id=qzid, qs=qs, lesson=lid))
            # tài liệu đính kèm
            if li == 0:
                ins("lesson_attachments", id=U("att", lid), created_at=ago(created), lesson_id=lid,
                    file_name=f"slide-chuong-{si + 1}.pdf", file_url=f"https://www.w3.org/WAI/ER/tests/xhtml/testfiles/resources/pdf/dummy.pdf",
                    file_type="application/pdf", file_size_bytes=rnd.randint(200_000, 3_000_000), download_count=rnd.randint(0, 300))
            if (si + li) % 3 == 1:
                ins("lesson_articles", id=U("la", lid), created_at=ago(created), updated_at=ago(created), lesson_id=lid,
                    content=LESSON_ARTICLE.format(title=ltitle, section=stitle), reading_time_minutes=rnd.randint(3, 8))

for ci, c in enumerate(K.COURSES):
    build_course(ci, c)

PUBLISHED = [s for s, c in COURSE.items() if c["status"] == "published"]
PAID = [s for s in PUBLISHED if not COURSE[s]["is_free"]]


def course_price(slug):
    c = COURSE[slug]
    return c["discount"] or c["price"]


# ---------------------------------------------------------------------------
# Voucher & coupon bổ sung
# ---------------------------------------------------------------------------
VOUCHERS = {}
for code, name, method, pct, amt, maxd, minp, limit, per, start, end, holders, first in [
    ("BLACKFRIDAY40", "Black Friday - giảm 40% tối đa 300.000 ₫", "PERCENT", 40, None, 300000, 300000, 500, 1, -10, 3, False, False),
    ("TET2027", "Lì xì Tết 2027 - giảm 100.000 ₫", "FIXED", None, 100000, None, 400000, 1000, 1, 20, 70, False, False),
    ("NEWBIE15", "Học viên mới - giảm 15% đơn đầu tiên", "PERCENT", 15, None, 150000, 0, None, 1, -200, 165, False, True),
    ("VIPONLY200K", "Đặc quyền thành viên VIP - giảm 200.000 ₫", "FIXED", None, 200000, None, 800000, 50, 1, -30, 60, True, False),
    ("HETHAN10", "Ưu đãi tháng 10 (đã hết hạn)", "PERCENT", 10, None, 100000, 0, 300, 2, -70, -40, False, False),
    ("CONTEST50K", "Giải thưởng cuộc thi - giảm 50.000 ₫", "FIXED", None, 50000, None, 200000, None, 1, -60, 120, True, False),
    ("AI30", "Mùa AI - giảm 30% khoá Trí tuệ nhân tạo", "PERCENT", 30, None, 400000, 500000, 200, 1, -15, 45, False, False),
]:
    vid = U("voucher", code)
    VOUCHERS[code] = vid
    ins("vouchers", id=vid, code=code, name=name, description=name + ". Áp dụng cho khoá học trên 40Study.",
        discount_unit="MONEY", discount_method=method, discount_amount_money=amt, discount_percent=pct, max_discount_money=maxd,
        min_purchase_money=minp, accept_all_payment_methods=True, payment_methods_accepted=None, used_count=0,
        discount_amount_points=0, max_discount_points=0, min_purchase_points=0,
        usage_limit=limit or 0, usage_per_user=per, can_stack=False, start_date=ahead(start) if start > 0 else ago(-start),
        end_date=ahead(end) if end > 0 else ago(-end), is_active=code != "HETHAN10", created_at=ago(abs(start) + 5),
        updated_at=ago(2), holders_only=holders, first_order_only=first)
# sửa start_date tương lai cho TET2027
TABLES["vouchers"][1]["start_date"] = ahead(20)
for slug in ["machine-learning-co-ban-scikit-learn", "deep-learning-voi-pytorch", "ung-dung-llm-prompt-engineering"]:
    ins("voucher_applicabilities", id=U("va", "AI30", slug), voucher_id=VOUCHERS["AI30"], applicable_type="course",
        applicable_id=COURSE[slug]["id"], created_at=ago(15))
for code, dtype, val, minp, maxd, limit, days in [("GIAM50K", "fixed_amount", 50000, 300000, None, 100, 40), ("SINHVIEN20", "percentage", 20, 0, 200000, 300, 120)]:
    ins("coupons", id=U("coupon", code), created_at=ago(days), updated_at=ago(1), code=code, description=f"Mã giảm giá {code}",
        discount_type=dtype, discount_value=val, min_purchase_amount=minp, max_discount_amount=maxd, usage_limit=limit, usage_count=0,
        per_user_limit=1, applicable_course_ids=Arr([], "uuid"), starts_at=ago(days), expires_at=ahead(60), is_active=True)

# ---------------------------------------------------------------------------
# Lớp học (gắn khoá + tổ chức), lịch, buổi học, livestream
# ---------------------------------------------------------------------------
CLASS_SPECS = [
    # key, tên, khoá, org, gv chính, trợ giảng, start offset, tuần, lịch [(dow,start,end)], sĩ số, phòng
    ("js-k1", "JavaScript K1 - Tối 2-4", "javascript-hien-dai-es6", "bk", "gv01", "gv07", -56, 12, [(1, "19:00", "21:00"), (3, "19:00", "21:00")], 25, "P.301 - Tầng 3"),
    ("node-k3", "Node.js API K3 - Tối 3-5", "nodejs-express-rest-api", "hnc", "gv02", None, -35, 10, [(2, "19:30", "21:30"), (4, "19:30", "21:30")], 20, "Phòng Lab 2"),
    ("go-k1", "Golang Backend K1 - Cuối tuần", "lap-trinh-backend-voi-go", "hnc", "gv02", "teacher1", -14, 10, [(6, "09:00", "11:30")], 18, "Online - Livestream"),
    ("sql-k2", "SQL & PostgreSQL K2 - Sáng CN", "sql-postgresql-toi-uu-truy-van", "bk", "gv06", None, -70, 8, [(0, "08:30", "11:00")], 30, "P.205"),
    ("ml-k1", "Machine Learning K1 - Tối 2-6", "machine-learning-co-ban-scikit-learn", "bk", "gv07", "gv06", -21, 12, [(1, "20:00", "22:00"), (5, "20:00", "22:00")], 20, "Online - Livestream"),
    ("rn-k2", "React Native K2 - Tối 3-6", "react-native-da-nen-tang", "hnc", "gv04", None, 7, 10, [(2, "19:00", "21:00"), (5, "19:00", "21:00")], 20, "Phòng Lab 1"),
    ("figma-k4", "Figma UI K4 - Chiều thứ 7", "thiet-ke-ui-voi-figma", "sg", "gv11", None, -42, 8, [(6, "14:00", "16:30")], 25, "Studio Q1"),
    ("unity-k1", "Làm game Unity K1 - Tối 4-7", "lam-game-2d-voi-unity", "sg", "gv12", None, -28, 10, [(3, "18:30", "20:30"), (6, "18:30", "20:30")], 15, "Phòng Game Lab"),
    ("py-thcs", "CLB Python khối 7 - Chiều thứ 5", "python-co-ban-cho-hoc-sinh", "thcs", "gv05", None, -49, 14, [(4, "15:30", "17:00")], 30, "Phòng Tin học 2"),
    ("dsa-k5", "CTDL & Giải thuật K5 - Tối 2-4-6", "cau-truc-du-lieu-giai-thuat-cpp", None, "gv06", None, -112, 12, [(1, "19:00", "21:00"), (3, "19:00", "21:00"), (5, "19:00", "21:00")], 25, "Online - Livestream"),
    ("aws-k1", "AWS Cloud K1 (đã kết thúc)", "aws-cloud-practitioner", "sg", "gv09", None, -150, 6, [(2, "20:00", "22:00")], 20, "Online - Livestream"),
    ("linux-free", "Linux cơ bản - Lớp cộng đồng", "linux-shell-cho-lap-trinh-vien", None, "gv10", None, -20, 6, [(0, "20:00", "21:30")], 50, "Online - Livestream"),
]
CLASS = {}
# Ngày trong tuần Postgres extract(dow): 0=CN. Tính ngày buổi học bằng Python theo "ngày hôm nay" giả định = thứ của current_date
# -> dùng offset ngày tương đối: buổi i rơi vào current_date + off. Ta mô phỏng thứ của hôm nay là T (tính lúc chạy SQL không biết),
# nên chọn cách ổn định: buổi học cách nhau theo khoảng (7 / số buổi mỗi tuần) bắt đầu từ start offset.
for (ck, name, slug, org, main_t, asst, start_off, weeks, sched, cap, room) in CLASS_SPECS:
    clid = U("class", ck)
    end_off = start_off + weeks * 7
    status = "archived" if end_off < -3 else "active"
    CLASS[ck] = dict(id=clid, slug=slug, org=org, teacher=main_t, asst=asst, start=start_off, end=end_off, students=[], sessions=[],
                     status=status, name=name, cap=cap)
    ins("classes", id=clid, created_at=ago(-start_off + 20), updated_at=ago(2), name=name,
        description=f"Lớp học trực tiếp theo giáo trình khoá \"{COURSE[slug]['title']}\". {room}.", course_id=COURSE[slug]["id"],
        status=status, max_students=cap, start_date=day(start_off), end_date=day(end_off), created_by=uid(main_t),
        organization_id=ORG.get(org))
    ins("teacher_classes", id=U("tc", ck, main_t), teacher_id=uid(main_t), class_id=clid, role="primary", assigned_at=ago(-start_off + 15),
        created_at=ago(-start_off + 15))
    if asst:
        ins("teacher_classes", id=U("tc", ck, asst), teacher_id=uid(asst), class_id=clid, role="assistant", assigned_at=ago(-start_off + 10),
            created_at=ago(-start_off + 10))
    per_week = len(sched)
    sch_ids = []
    for k, (dow, st, en) in enumerate(sched):
        shid = U("sched", ck, k)
        sch_ids.append(shid)
        ins("class_schedules", id=shid, created_at=ago(-start_off + 15), updated_at=ago(-start_off + 15), class_id=clid, day_of_week=dow,
            start_time=st, end_time=en, room=room, is_active=True, effective_from=day(start_off), effective_until=day(end_off))
    n_sessions = weeks * per_week
    gap = 7 / per_week
    topics = [l["title"] for l in COURSE[slug]["lessons"]]
    is_online = room.startswith("Online")
    for sn in range(n_sessions):
        k = sn % per_week
        dow, st, en = sched[k]
        base = start_off + 7 * (sn // per_week)
        # căn buổi học đúng thứ trong lịch (Postgres dow: 0=CN) theo ngày sinh file SQL
        off = base + ((dow - (TODAY + datetime.timedelta(days=base)).isoweekday() % 7) % 7)
        csid = U("csess", ck, sn)
        if off < 0 or (off == 0 and st < "12:00"):
            sstatus = "completed"
        else:
            sstatus = "scheduled"
        cancel = (sn == 5 and off < 0)
        if cancel:
            sstatus = "cancelled"
        lsid = None
        if is_online or sn % 4 == 0 or off == 0:
            lsid = U("live", ck, sn)
            lstatus = {"completed": "ended", "scheduled": "scheduled", "cancelled": "cancelled"}[sstatus]
            if off == 0 and sstatus == "scheduled" and ck in ("ml-k1", "node-k3"):
                lstatus = "live"
            ins("livestream_sessions", id=lsid, created_at=ago(-start_off + 5), updated_at=ago(max(0, -off)), title=f"{name} · Buổi {sn + 1}: {topics[sn % len(topics)]}",
                description=f"Buổi học trực tuyến số {sn + 1}.", host_id=uid(main_t), class_id=clid, course_id=COURSE[slug]["id"],
                room_name=f"class-{ck}-s{sn + 1}", status=lstatus,
                started_at=at_local(off, st) if lstatus in ("ended", "live") else None,
                ended_at=at_local(off, en) if lstatus == "ended" else None, scheduled_at=at_local(off, st),
                scheduled_end_at=at_local(off, en), max_viewers=cap + 5, is_recorded=lstatus == "ended",
                settings={"is_qa_enabled": True, "is_chat_enabled": True, "is_polls_enabled": sn % 2 == 0, "whiteboard_locked": False,
                          "is_whiteboard_enabled": True, "is_screen_share_enabled": True},
                location=None if is_online else room)
        ins("class_sessions", id=csid, created_at=ago(-start_off + 15), updated_at=ago(max(0, -off)), class_id=clid, schedule_id=sch_ids[k],
            session_number=sn + 1, date=day(off), start_time=st, end_time=en, status=sstatus, topic=topics[sn % len(topics)],
            notes="Ôn tập + chữa bài tập về nhà." if sn % 3 == 2 else None,
            materials=[{"name": f"Slide buổi {sn + 1}.pdf", "url": "https://www.w3.org/WAI/ER/tests/xhtml/testfiles/resources/pdf/dummy.pdf"}],
            livestream_session_id=lsid, cancelled_at=ago(-off + 1) if cancel else None,
            cancel_reason="Giáo viên ốm, buổi học sẽ được bù vào cuối khoá." if cancel else None)
        CLASS[ck]["sessions"].append(dict(id=csid, n=sn + 1, off=off, status=sstatus, live=lsid, start=st, end=en))

# học viên vào lớp (cũng là người mua khoá -> có đơn hàng gắn class_id)
pool = [s for s in ACTIVE_STUDENTS if s.startswith("hv")]
CLASS_ROSTER = {
    "js-k1": 18, "node-k3": 14, "go-k1": 10, "sql-k2": 22, "ml-k1": 15, "rn-k2": 9, "figma-k4": 16, "unity-k1": 12,
    "py-thcs": 20, "dsa-k5": 20, "aws-k1": 12, "linux-free": 25,
}
young = [f"hv{i:02d}" for i in range(1, 61)]
for ck, n in CLASS_ROSTER.items():
    cl = CLASS[ck]
    picks = rnd.sample(pool, n)
    if ck in ("js-k1", "sql-k2", "ml-k1"):
        picks = picks[:-1] + ["student1"]
    if ck in ("node-k3", "figma-k4"):
        picks = picks[:-1] + ["student2"]
    for si_, s in enumerate(picks):
        dropped = si_ == len(picks) - 2 and cl["start"] < -20
        cl["students"].append(s)
        ins("student_classes", id=U("sc", ck, s), student_id=uid(s), class_id=cl["id"], enrolled_at=ago(-cl["start"] + rnd.randint(1, 10)),
            status="dropped" if dropped else "active", created_at=ago(-cl["start"] + 10))
        if cl["org"] and not dropped:
            if s not in ORG_MEMBERS[cl["org"]]:
                org_grant(cl["org"], s, "ORG_STUDENT", -cl["start"] + 10)
    for t in [cl["teacher"], cl["asst"]]:
        if t and cl["org"] and t not in ORG_MEMBERS[cl["org"]]:
            org_grant(cl["org"], t, "ORG_TEACHER", -cl["start"] + 20)
# một thành viên tổ chức bị thu hồi
org_grant("sg", "hv57", "ORG_STUDENT", 90, status="inactive")

# điểm danh, bản ghi, chat, analytics
ATT_W = [("present", 70), ("late", 12), ("absent", 10), ("excused", 8)]


def wchoice(pairs, r=rnd):
    tot = sum(w for _, w in pairs)
    x = r.uniform(0, tot)
    for v, w in pairs:
        x -= w
        if x <= 0:
            return v
    return pairs[-1][0]


CHAT_LINES = ["Em chào thầy ạ!", "Thầy cho em hỏi phần này dùng khi nào ạ?", "Màn hình thầy hơi nhỏ, thầy phóng to giúp em với.",
              "Dạ em hiểu rồi ạ", "Bài tập về nhà nộp ở đâu ạ?", "Code của em bị lỗi dòng 12 ạ", "Thầy ơi share slide với ạ",
              "Hay quá thầy ơi 👏", "Em xin phép ra sớm 10 phút ạ", "Cảm ơn thầy, buổi học rất bổ ích!"]
for ck, cl in CLASS.items():
    active_students = [s for s in cl["students"]]
    for sess in cl["sessions"]:
        if sess["status"] != "completed":
            continue
        for s in active_students:
            st = wchoice(ATT_W)
            late = rnd.randint(5, 25) if st == "late" else 0
            ins("session_attendances", id=U("satt", sess["id"], s), session_id=sess["id"], student_id=uid(s), status=st,
                check_in_time=at_local(sess["off"], sess["start"]) if st in ("present", "late") else None,
                check_out_time=at_local(sess["off"], sess["end"]) if st in ("present", "late") else None,
                expected_time=sess["start"], late_minutes=late, early_leave_minutes=0,
                location="Online" if sess["live"] else "Tại lớp", verified_by=uid(cl["teacher"]),
                note={"excused": "Phụ huynh đã xin phép", "absent": "Không báo trước"}.get(st),
                created_at=at_local(sess["off"], sess["end"]), updated_at=at_local(sess["off"], sess["end"]))
            if sess["n"] <= 3:  # bảng điểm danh cũ theo ngày
                ins("attendances", id=U("att", ck, sess["n"], s), class_id=cl["id"], student_id=uid(s), date=day(sess["off"]),
                    status=st, created_at=at_local(sess["off"], sess["end"]), late_minutes=late, early_leave_minutes=0,
                    verified_by=uid(cl["teacher"]))
        if sess["live"]:
            lsid = sess["live"]
            viewers = rnd.randint(int(len(active_students) * 0.6), len(active_students) + 3)
            ins("livestream_analytics", id=U("la", lsid), created_at=at_local(sess["off"], sess["end"]), updated_at=at_local(sess["off"], sess["end"]),
                session_id=lsid, peak_viewers=viewers, total_viewers=viewers + rnd.randint(0, 5), total_messages=rnd.randint(8, 60),
                avg_watch_time_secs=rnd.randint(2400, 6800))
            ins("livestream_recordings", id=U("rec", lsid), created_at=at_local(sess["off"], sess["start"]), updated_at=at_local(sess["off"], sess["end"]),
                livestream_session_id=lsid, egress_id=f"EG_{U('eg', lsid)[:12]}", status="completed",
                file_key=f"recordings/{ck}/buoi-{sess['n']}.mp4", started_by=uid(cl["teacher"]), started_at=at_local(sess["off"], sess["start"]),
                ended_at=at_local(sess["off"], sess["end"]), duration_seconds=7200)
            ins("participants", id=U("part", lsid, cl["teacher"]), created_at=at_local(sess["off"], sess["start"]), updated_at=at_local(sess["off"], sess["end"]),
                session_id=lsid, user_id=uid(cl["teacher"]), role="teacher", joined_at=at_local(sess["off"], sess["start"]),
                left_at=at_local(sess["off"], sess["end"]), is_active=False, is_kicked=False)
            for s in active_students[:viewers]:
                ins("participants", id=U("part", lsid, s), created_at=at_local(sess["off"], sess["start"]), updated_at=at_local(sess["off"], sess["end"]),
                    session_id=lsid, user_id=uid(s), role="student", joined_at=at_local(sess["off"], sess["start"]),
                    left_at=at_local(sess["off"], sess["end"]), is_active=False, is_kicked=False)
            prev = None
            for mi in range(rnd.randint(4, 9)):
                who = cl["teacher"] if mi % 4 == 3 else rnd.choice(active_students)
                mid = U("chat", lsid, mi)
                ins("chat_messages", id=mid, created_at=at_local(sess["off"], sess["start"]), updated_at=at_local(sess["off"], sess["start"]),
                    session_id=lsid, user_id=uid(who), message=CHAT_LINES[(mi + sess["n"]) % len(CHAT_LINES)] if who != cl["teacher"] else "Các em chú ý phần này sẽ có trong bài kiểm tra nhé.",
                    is_pinned=mi == 3, is_deleted=False, parent_id=prev if who == cl["teacher"] else None)
                prev = mid
            ins("whiteboard_snapshots", id=U("wb", lsid), created_at=at_local(sess["off"], sess["end"]), updated_at=at_local(sess["off"], sess["end"]),
                session_id=lsid, snapshot_data={"elements": [{"type": "text", "x": 120, "y": 80, "text": "Tóm tắt buổi học"},
                                                             {"type": "rect", "x": 100, "y": 140, "w": 320, "h": 160}], "appState": {"zoom": 1}},
                version=rnd.randint(3, 40), saved_at=at_local(sess["off"], sess["end"]))
    # nội dung khoá mở cho lớp
    for li, l in enumerate(COURSE[cl["slug"]]["lessons"]):
        for (lcid, typ) in l["contents"]:
            if typ in ("video", "quiz", "exercise"):
                off = cl["start"] + li * 3
                ins("class_lesson_contents", id=U("clc", ck, lcid), class_id=cl["id"], lesson_content_id=lcid, open_date=at_local(off, "00:00"),
                    due_date=at_local(off + 7, "23:59") if typ != "video" else None, scheduled_at=None, end_at=None,
                    status="ended" if off + 7 < 0 else ("live" if off <= 0 else "scheduled"), created_at=ago(-cl["start"] + 5), updated_at=ago(1))

# bài tập lớp, test case, bài nộp, điểm
LANGS = ["python", "javascript", "cpp", "go"]
ASSIGN = []
for ck, cl in CLASS.items():
    n_as = 5 if cl["end"] > 0 else 6
    for ai in range(n_as):
        ex_i = (sum(map(ord, ck)) + ai) % len(K.EXERCISES)
        title, desc, diff, starter, tests = K.EXERCISES[ex_i]
        typ = ["homework", "homework", "live_coding", "project", "homework", "project"][ai]
        start = cl["start"] + 7 + ai * 7
        end = start + (14 if typ == "project" else 7)
        published = start <= 3
        asid = U("assign", ck, ai)
        live = next((s["live"] for s in cl["sessions"] if s["live"] and s["off"] >= start - 3), None) if typ == "live_coding" else None
        ins("assignments", id=asid, created_at=ago(-cl["start"]), updated_at=ago(2), session_id=live,
            title=f"{'Dự án' if typ == 'project' else 'Bài tập'} {ai + 1}: {title}", description=desc + "\n\nNộp bằng hệ thống chấm tự động, được nộp nhiều lần.",
            difficulty=diff, language=Arr(LANGS, "text"), starter_code=starter, time_limit=2000, memory_limit=256000, duration_mins=90 if typ == "live_coding" else 0,
            is_published=published, published_at=day(start) if published else None, start_time=at_local(start, "08:00"), end_time=at_local(end, "23:59"),
            allow_late_submission=ai % 2 == 0, late_penalty_percent=10 if ai % 2 == 0 else 0, max_late_days=3 if ai % 2 == 0 else 0,
            grace_period_minutes=15, show_in_recap=True, class_id=cl["id"], type=typ)
        for ti, (inp, out) in enumerate(tests):
            ins("test_cases", id=U("tcase", asid, ti), created_at=ago(-cl["start"]), updated_at=ago(-cl["start"]), assignment_id=asid,
                input=inp, expected_output=out, is_hidden=ti >= 2, display_order=ti + 1)
        ASSIGN.append(dict(id=asid, ck=ck, start=start, end=end, published=published, n_tests=len(tests), title=title, typ=typ))
        if not published or start > 0:
            continue
        for s in cl["students"]:
            r = rnd.random()
            if r < 0.12 and end < 0:
                continue  # không nộp
            passed = len(tests) if r > 0.35 else rnd.randint(0, len(tests) - 1)
            verdict = "accepted" if passed == len(tests) else rnd.choice(["wrong_answer", "wrong_answer", "time_limit_exceeded", "runtime_error", "compilation_error"])
            sub_day = min(-0.2, end - rnd.uniform(0.5, 5)) if end < 0 else -rnd.uniform(0.1, 2)
            lang = rnd.choice(LANGS[:3])
            ins("submissions", id=U("sub", asid, s), created_at=ago(-sub_day), updated_at=ago(-sub_day), assignment_id=asid, user_id=uid(s),
                language=lang, code=starter + ("print(a + b)\n" if lang == "python" else "// lời giải\n"), verdict=verdict,
                execution_time=rnd.randint(12, 900), memory_used=rnd.randint(9000, 60000), test_cases_passed=passed, total_test_cases=len(tests))
            if end < 0:
                score = round(10 * passed / len(tests), 1)
                ins("grades", id=U("grade", asid, s), created_at=ago(-end - 1), updated_at=ago(-end - 1), student_id=uid(s), class_id=cl["id"],
                    assignment_id=asid, grade_type="project" if typ == "project" else "assignment", title=f"Bài tập {ai + 1}: {title}",
                    score=score, max_score=10, weight=0.2 if typ == "project" else 0.1, graded_by=uid(cl["teacher"]), graded_at=ago(-end - 1),
                    feedback=("Bài làm tốt, code gọn gàng." if score >= 8 else "Cần xử lý thêm trường hợp biên." if score >= 5 else "Em xem lại đề và hỏi thầy nếu chưa rõ nhé."),
                    is_final=False)
        # xin gia hạn
        if end > -10:
            for s in cl["students"][:2]:
                st = "pending" if end > 0 else rnd.choice(["approved", "rejected"])
                ins("extension_requests", id=U("ext", asid, s), created_at=ago(max(0, -end) + 1), updated_at=ago(max(0, -end)), assignment_id=asid,
                    student_id=uid(s), reason="Em bị ốm mấy hôm nay, xin thầy gia hạn thêm 2 ngày ạ." if s == cl["students"][0] else "Em đi thi học sinh giỏi cấp tỉnh nên chưa kịp làm ạ.",
                    requested_days=2, requested_until=at_local(end + 2, "23:59"), status=st,
                    reviewed_by=uid(cl["teacher"]) if st != "pending" else None, reviewed_at=ago(max(0, -end)) if st != "pending" else None,
                    review_note={"approved": "Đồng ý, em nộp trước hạn mới nhé.", "rejected": "Hạn đã được thông báo từ sớm, thầy không gia hạn."}.get(st),
                    approved_until=at_local(end + 2, "23:59") if st == "approved" else None)

# cột điểm + điểm giữa kỳ/cuối kỳ + tổng kết cho lớp đã kết thúc/đang chạy lâu
for ck, cl in CLASS.items():
    cols = [("Chuyên cần", "attendance", 0.1), ("Bài tập", "assignment", 0.3), ("Giữa kỳ", "midterm", 0.2), ("Cuối kỳ", "final", 0.4)]
    for k, (nm, gt, w) in enumerate(cols):
        ins("grade_columns", id=U("gcol", ck, k), created_at=ago(-cl["start"]), updated_at=ago(-cl["start"]), class_id=cl["id"], name=nm, grade_type=gt,
            weight=w, max_score=10, display_order=k + 1, is_required=gt != "attendance")
    mid_day = cl["start"] + (cl["end"] - cl["start"]) // 2
    for s in cl["students"]:
        base = rnd.uniform(4.5, 9.8)
        if mid_day < 0:
            ins("grades", id=U("gmid", ck, s), created_at=ago(-mid_day), updated_at=ago(-mid_day), student_id=uid(s), class_id=cl["id"],
                grade_type="midterm", title="Kiểm tra giữa kỳ", score=round(min(10, base + rnd.uniform(-1, 1)), 1), max_score=10, weight=0.2,
                graded_by=uid(cl["teacher"]), graded_at=ago(-mid_day), feedback=None, is_final=False)
        if cl["end"] < 0:
            fin = round(min(10, base + rnd.uniform(-1.2, 1)), 1)
            ins("grades", id=U("gfin", ck, s), created_at=ago(-cl["end"]), updated_at=ago(-cl["end"]), student_id=uid(s), class_id=cl["id"],
                grade_type="final", title="Thi cuối kỳ", score=fin, max_score=10, weight=0.4, graded_by=uid(cl["teacher"]), graded_at=ago(-cl["end"]),
                is_final=True)
            avg = round(base, 2)
            letter = "A" if avg >= 8.5 else "B" if avg >= 7 else "C" if avg >= 5.5 else "D" if avg >= 4 else "F"
            ins("final_grades", id=U("fg", ck, s), student_id=uid(s), class_id=cl["id"], weighted_average=avg, letter_grade=letter,
                gpa={"A": 4, "B": 3, "C": 2, "D": 1, "F": 0}[letter], status="passed" if avg >= 5 else "failed",
                notes=None, calculated_at=ago(-cl["end"]), finalized_at=ago(-cl["end"] - 1 if cl["end"] < -2 else 0), finalized_by=uid(cl["teacher"]),
                created_at=ago(-cl["end"]), updated_at=ago(-cl["end"]))
        else:
            ins("final_grades", id=U("fg", ck, s), student_id=uid(s), class_id=cl["id"], weighted_average=round(base, 2), status="in_progress",
                calculated_at=ago(1), created_at=ago(5), updated_at=ago(1))

# ---------------------------------------------------------------------------
# Phụ huynh: liên kết, lời mời, yêu cầu, xin nghỉ
# ---------------------------------------------------------------------------
PARENT_OF = defaultdict(list)
for i, p in enumerate(PARENTS):
    kids = [f"hv{(i % 15) + 1:02d}", f"hv{(i % 15) + 16:02d}"][: 1 + (i % 3 == 0)]
    if i == 0:
        kids.append("hv31")
    for k in kids:
        PARENT_OF[p].append(k)
        ins("parent_student_relations", id=U("psr", p, k), parent_user_id=uid(p), student_user_id=uid(k), relationship=rnd.choice(["parent", "father", "mother"]),
            status="active", can_view_progress=True, can_view_grades=True, can_view_attendance=True, can_contact_teachers=i % 4 != 3,
            can_make_payments=i % 2 == 0, can_manage_account=False, confirmed_at=ago(rnd.randint(10, 120)), confirmed_by="student",
            created_at=ago(130), updated_at=ago(10))
# parent1 (seed Go) thêm 1 con là học viên mới
PARENT_OF["parent1"].append("hv20")
ins("parent_student_relations", id=U("psr", "parent1", "hv20"), parent_user_id=uid("parent1"), student_user_id=uid("hv20"), relationship="father",
    status="active", can_view_progress=True, can_view_grades=True, can_view_attendance=True, can_contact_teachers=True, can_make_payments=True,
    can_manage_account=False, confirmed_at=ago(30), confirmed_by="student", created_at=ago(31), updated_at=ago(30))
# liên kết đang chờ và đã thu hồi
ins("parent_student_relations", id=U("psr", "ph05", "hv45"), parent_user_id=uid("ph05"), student_user_id=uid("hv45"), relationship="mother",
    status="pending", can_view_progress=True, can_view_grades=True, can_view_attendance=True, can_contact_teachers=True,
    can_make_payments=False, can_manage_account=False, created_at=ago(1), updated_at=ago(1))
ins("parent_student_relations", id=U("psr", "ph06", "hv46"), parent_user_id=uid("ph06"), student_user_id=uid("hv46"), relationship="parent",
    status="revoked", can_view_progress=False, can_view_grades=False, can_view_attendance=False, can_contact_teachers=False,
    can_make_payments=False, can_manage_account=False, confirmed_at=ago(59), confirmed_by="student",
    revoked_at=ago(8), revoked_by="student", created_at=ago(60), updated_at=ago(8))
for j, (stu, email, st, days_exp) in enumerate([("hv40", "phuhuynh07@demo.com", "pending", 5), ("hv41", "me.hocvien41@gmail.com", "pending", 6),
                                                ("hv42", "phuhuynh08@demo.com", "rejected", -3), ("hv43", "bo.hocvien43@gmail.com", "expired", -10)]):
    ins("parent_invitations", id=U("pinv", j), created_at=ago(8), updated_at=ago(2), student_user_id=uid(stu), invitee_email=email,
        invitee_user_id=uid("ph07") if email.startswith("phuhuynh07") else (uid("ph08") if email.startswith("phuhuynh08") else None),
        relationship="parent", status=st, token_hash=U("pinv-token", j).replace("-", "") + "a1b2c3d4", expires_at=ahead(days_exp) if days_exp > 0 else ago(-days_exp),
        responded_at=ago(3) if st == "rejected" else None, message="Bố/mẹ vào theo dõi việc học của con nhé!")
for j, (p, stu, st) in enumerate([("ph09", "hv50", "pending"), ("ph10", "hv51", "accepted"), ("ph11", "hv52", "rejected")]):
    ins("parent_link_requests", id=U("plr", j), parent_user_id=uid(p), student_user_id=uid(stu), student_email=USERS[stu]["email"],
        relationship="parent", status=st, message="Bố/mẹ muốn liên kết tài khoản để xem tiến độ học của con.",
        responded_at=ago(1) if st != "pending" else None, created_at=ago(4), updated_at=ago(1))
    ins("parent_link_attempts", id=U("pla", j), parent_user_id=uid(p), created_at=ago(4))
# xin nghỉ
for p, kids in PARENT_OF.items():
    for k in kids:
        for ck, cl in CLASS.items():
            if k not in cl["students"]:
                continue
            future = [s for s in cl["sessions"] if s["status"] == "scheduled" and s["off"] > 0][:1]
            past = [s for s in cl["sessions"] if s["status"] == "completed"][-1:]
            for s, st in [(future[0], "pending")] if future else []:
                ins("absence_requests", id=U("abs", p, k, s["id"]), parent_user_id=uid(p), student_user_id=uid(k), session_id=s["id"],
                    reason="Cháu có lịch khám răng định kỳ, xin phép thầy/cô cho cháu nghỉ buổi này.", status=st, created_at=ago(1), updated_at=ago(1))
            for s in past:
                st = rnd.choice(["approved", "approved", "rejected"])
                ins("absence_requests", id=U("abs", p, k, s["id"]), parent_user_id=uid(p), student_user_id=uid(k), session_id=s["id"],
                    reason="Gia đình có việc đột xuất về quê.", status=st, reviewed_by=uid(cl["teacher"]), reviewed_at=ago(-s["off"] + 1),
                    review_note="Thầy đã nhận, cháu nhớ xem lại bản ghi buổi học." if st == "approved" else "Đơn gửi sau giờ học nên không duyệt được.",
                    created_at=ago(-s["off"] + 2), updated_at=ago(-s["off"] + 1))
            break

# ---------------------------------------------------------------------------
# Đơn hàng + ghi danh + tiến độ học
# ---------------------------------------------------------------------------
ORDER_SEQ = [0]
ENROLL = {}  # (stu, slug) -> dict


def new_order(stu, items, status, days, voucher=None, method="bank_transfer", gateway=None, class_map=None, note=None, refund=None):
    """items: list slug. Trả về order id."""
    ORDER_SEQ[0] += 1
    n = ORDER_SEQ[0]
    oid = U("order", n)
    subtotal = sum(course_price(s) for s in items)
    disc = 0
    if voucher:
        v = [x for x in TABLES["vouchers"] if x["code"] == voucher][0]
        if v["discount_method"] == "PERCENT":
            disc = min(subtotal * v["discount_percent"] / 100, v["max_discount_money"] or 10 ** 9)
        else:
            disc = min(v["discount_amount_money"], subtotal)
        disc = int(disc)
    total = subtotal - disc
    gateway = gateway or rnd.choice(["sepay", "mbbank"])
    paid = status in ("completed", "refunded")
    t_create = ago(days, rnd.randint(0, 12))
    pay_code = f"PAY{n:05d}{U('pc', n)[:6].upper()}"
    fee = round(total * 0.1)
    txid = f"FT{26000000 + n * 37}" if paid else None
    row = dict(id=oid, created_at=t_create, updated_at=ago(max(0, days - 1)), user_id=uid(stu), order_number=f"ORD{20260000 + n:08d}SEED",
               subtotal=subtotal, discount_amount=disc, tax_amount=0, total_amount=total, currency="VND", status=status,
               payment_method=method if status != "pending" or True else None, payment_gateway=gateway if paid else None,
               payment_transaction_id=txid, paid_at=ago(days - 0.02) if paid else None,
               voucher_id=VOUCHERS.get(voucher) if voucher else (R(f"(SELECT id FROM vouchers WHERE code = {q(voucher)})") if False else None),
               payment_code_expired_at=ahead(0, 23) if status == "pending" else ago(days - 1), notes=note, payment_code=pay_code,
               platform_fee_percent=10 if paid else 0, platform_fee_amount=fee if paid else 0,
               refund_reason=refund, refund_method="bank_transfer" if refund else None, refunded_at=ago(days - 3) if refund else None,
               refunded_by=ADMIN if refund else None, refund_transaction_ref=f"RF{n:06d}" if refund else None,
               transfer_reported_at=ago(days - 0.01) if status in ("processing", "completed") else None)
    ins("orders", **row)
    for k, s in enumerate(items):
        price = course_price(s)
        idisc = int(disc * price / subtotal) if subtotal else 0
        clid = (class_map or {}).get(s)
        ins("order_items", id=U("oi", n, k), created_at=t_create, order_id=oid, course_id=COURSE[s]["id"], price=price, discount_amount=idisc,
            final_price=price - idisc, class_id=clid, class_assigned_at=ago(days - 0.02) if clid and paid else None)
    hist = {"completed": [("pending", "processing", "user"), ("processing", "completed", "system")],
            "refunded": [("pending", "processing", "user"), ("processing", "completed", "system"), ("completed", "refunded", "admin")],
            "cancelled": [("pending", "cancelled", "user")], "expired": [("pending", "expired", "system")],
            "failed": [("pending", "processing", "user"), ("processing", "failed", "system")], "processing": [("pending", "processing", "user")],
            "pending": []}[status]
    ins("order_status_histories", id=U("osh", n, "c"), created_at=t_create, order_id=oid, from_status="", to_status="pending", reason="Tạo đơn", actor="user")
    for k, (a, b, actor) in enumerate(hist):
        ins("order_status_histories", id=U("osh", n, k), created_at=ago(days - 0.01 * (k + 1)), order_id=oid, from_status=a, to_status=b,
            reason={"cancelled": "Người dùng huỷ đơn", "expired": "Quá hạn thanh toán", "failed": "Số tiền chuyển khoản không khớp",
                    "refunded": refund, "processing": "Người dùng báo đã chuyển khoản", "completed": "Đã nhận tiền"}.get(b), actor=actor)
    if paid:
        ins("payment_events", id=U("pe", n), created_at=ago(days - 0.02), provider=gateway, event_id=f"evt_{n:06d}", order_id=oid, transaction_id=txid,
            amount=total, currency="VND", raw_payload=json.dumps({"content": pay_code, "transferAmount": total}), headers="{}",
            processed_at=ago(days - 0.02), status="processed", retry_count=0, is_retryable=False)
        ins("bank_transaction_usages", id=U("btu", n), created_at=ago(days - 0.02), bank_transaction_id=txid, reference_type="order", reference_id=oid)
        if voucher:
            ins("voucher_logs", id=U("vl", n), user_id=uid(stu), voucher_id=VOUCHERS[voucher], voucher_code=voucher, order_id=oid,
                order_type="course_order", action="used", amount=disc, created_at=ago(days - 0.02), metadata={"order_number": row["order_number"]})
    if status == "failed":
        ins("payment_events", id=U("pe", n), created_at=ago(days - 0.02), provider=gateway, event_id=f"evt_{n:06d}", order_id=oid,
            transaction_id=f"FT{26000000 + n * 37}", amount=total - 50000, currency="VND", raw_payload="{}", headers="{}", status="failed",
            error_message="Số tiền nhận được nhỏ hơn giá trị đơn hàng", retry_count=0, is_retryable=False)
    return oid


def enroll(stu, slug, days, progress_kind):
    """progress_kind: done|high|mid|low|none"""
    c = COURSE[slug]
    eid = U("enroll", stu, slug)
    lessons = c["lessons"]
    total = len(lessons)
    ratio = {"done": 1.0, "high": rnd.uniform(0.65, 0.95), "mid": rnd.uniform(0.3, 0.65), "low": rnd.uniform(0.05, 0.3), "none": 0}[progress_kind]
    n_done = total if progress_kind == "done" else min(total - 1, int(total * ratio))
    pct = round(100 * n_done / total, 2) if total else 0
    span = max(1, days - 1)
    last = ago(rnd.uniform(0, min(days, 10)))
    cert_id = None
    if progress_kind == "done":
        cert_id = U("cert", stu, slug)
        ins("certificates", id=cert_id, created_at=ago(max(0, days - span)), user_id=uid(stu), course_id=c["id"], enrollment_id=eid,
            certificate_number=f"40S-{slug[:6].upper().replace('-', '')}-{U('cn', stu, slug)[:8].upper()}",
            certificate_url=f"https://40study.local/certificates/{cert_id}", issued_at=ago(max(0, days * 0.2)))
    ins("enrollments", id=eid, created_at=ago(days), updated_at=last, user_id=uid(stu), course_id=c["id"], enrolled_at=ago(days),
        expires_at=None, progress_percentage=pct, completed_at=ago(max(0, days * 0.2)) if progress_kind == "done" else None,
        last_accessed_at=last if progress_kind != "none" else None, completed_lessons=n_done, total_lessons=total, certificate_id=cert_id)
    ENROLL[(stu, slug)] = dict(id=eid, n_done=n_done, days=days, kind=progress_kind)
    for li, l in enumerate(lessons[: n_done + (1 if progress_kind not in ("done", "none") else 0)]):
        done = li < n_done
        when = days - (days * 0.8) * (li + 1) / max(1, total)
        when = max(0.05, when)
        secs = l["dur"] * 60
        watched = secs if done else int(secs * rnd.uniform(0.2, 0.7))
        ins("lesson_progress", id=U("lp", stu, l["id"]), created_at=ago(when + 0.1), updated_at=ago(when), user_id=uid(stu), lesson_id=l["id"],
            enrollment_id=eid, status="completed" if done else "in_progress", progress_percentage=100 if done else round(100 * watched / secs, 2),
            video_watched_seconds=watched, completed_at=ago(when) if done else None, last_accessed_at=ago(when),
            time_spent_seconds=int(watched * rnd.uniform(1.0, 1.6)), last_position_seconds=watched if not done else 0,
            views_count=rnd.randint(1, 3), played_ranges=[{"start": 0, "end": watched}], watched_pct=round(100 * watched / secs, 2), fallback_duration_seconds=secs)
        for (lcid, typ) in l["contents"]:
            if typ == "video":
                ins("content_progress", id=U("cp", stu, lcid), user_id=uid(stu), lesson_content_id=lcid, status="completed" if done else "in_progress",
                    video_watched_secs=watched, exercise_passed=False, completed_at=ago(when) if done else None, last_accessed_at=ago(when),
                    created_at=ago(when + 0.1), updated_at=ago(when))
            elif done and typ in ("article", "exercise"):
                ins("content_progress", id=U("cp", stu, lcid), user_id=uid(stu), lesson_content_id=lcid, status="completed", video_watched_secs=0,
                    exercise_passed=typ == "exercise", completed_at=ago(when), last_accessed_at=ago(when), created_at=ago(when + 0.1), updated_at=ago(when))
        # learning session (phân tích tập trung)
        if li < 6 and rnd.random() < 0.6:
            lsid = U("lsess", stu, l["id"])
            focus = rnd.randint(35, 98)
            label = "effective" if focus >= 75 else "superficial" if focus >= 55 else "distracted"
            ins("learning_sessions", id=lsid, created_at=ago(when + 0.05), user_id=uid(stu), lesson_id=l["id"], client_started_at=ago(when + 0.05),
                event_count=4, last_event_at=ago(when), ended_at=ago(when), focus_score=focus, label=label, active_seconds=int(watched * focus / 100),
                suggestions=[] if label == "effective" else ["Tắt thông báo điện thoại khi học", "Chia nhỏ thời gian học 25 phút"], recompute_pending=False)
            for ei, (et, ms) in enumerate([("play", 0), ("tab_hidden", 60000), ("tab_visible", 90000), ("pause", watched * 1000)]):
                TABLES.setdefault("learning_session_events", []).append(dict(session_id=lsid, event_type=et, at_ms=ms, position_seconds=ms / 1000,
                                                                             created_at=ago(when), _key=f"{lsid}:{ei}"))
    return eid


# Học viên mua khoá: mỗi học viên 2-6 khoá
CLASS_BY_SLUG = defaultdict(list)
for ck, cl in CLASS.items():
    CLASS_BY_SLUG[cl["slug"]].append(ck)
student_class_slugs = defaultdict(dict)
for ck, cl in CLASS.items():
    for s in cl["students"]:
        student_class_slugs[s][cl["slug"]] = ck

VOUCHER_CHOICES = [None] * 6 + ["NEWBIE15", "BLACKFRIDAY40", "AI30"]
for s in ALL_STUDENTS:
    if s == "hv59":
        continue
    owned = dict(student_class_slugs[s])
    extra_n = rnd.randint(1, 4) if s.startswith("hv") else 4
    for slug in rnd.sample(PUBLISHED, extra_n):
        owned.setdefault(slug, None)
    first = True
    for slug, ck in owned.items():
        cl = CLASS[ck] if ck else None
        days = (max(0, -cl["start"]) + rnd.randint(3, 12)) if cl else rnd.randint(2, 200)
        kind = rnd.choice(["done", "high", "mid", "mid", "low", "none"]) if days > 30 else rnd.choice(["mid", "low", "low", "none"])
        if cl and cl["end"] < 0:
            kind = rnd.choice(["done", "done", "high"])
        if COURSE[slug]["is_free"]:
            enroll(s, slug, days, kind)
            continue
        v = rnd.choice(VOUCHER_CHOICES)
        if v == "NEWBIE15" and not first:
            v = None
        if v == "AI30" and slug not in ("machine-learning-co-ban-scikit-learn", "deep-learning-voi-pytorch", "ung-dung-llm-prompt-engineering"):
            v = None
        if v == "BLACKFRIDAY40" and days > 10:
            v = None
        new_order(s, [slug], "completed", days, voucher=v, class_map={slug: cl["id"]} if cl else None)
        enroll(s, slug, days - 0.01, kind)
        first = False

# Đơn hàng khác trạng thái + đơn nhiều khoá (để test admin/đơn hàng)
others = [s for s in ACTIVE_STUDENTS if s.startswith("hv")]
for k in range(40):
    s = others[k % len(others)]
    not_owned = [x for x in PAID if (s, x) not in ENROLL]
    if not not_owned:
        continue
    status = ["pending", "processing", "cancelled", "expired", "failed", "refunded"][k % 6]
    days = rnd.randint(0, 2) if status in ("pending", "processing") else rnd.randint(5, 160)
    items = rnd.sample(not_owned, 2 if k % 5 == 0 and len(not_owned) > 1 else 1)
    refund = "Học viên mua nhầm khoá, yêu cầu hoàn tiền trong 7 ngày." if status == "refunded" else None
    new_order(s, items, status, days, refund=refund, note="Khách hàng gọi hotline xác nhận" if k % 7 == 0 else None)
# đơn nhiều khoá đã hoàn tất (combo)
for k, s in enumerate(["hv03", "hv17", "hv29", "student3"]):
    combo = [x for x in ["typescript-thuc-chien", "vuejs-3-pinia-thuc-chien", "ci-cd-voi-github-actions"] if (s, x) not in ENROLL]
    if len(combo) >= 2:
        d = 20 + k * 9
        new_order(s, combo, "completed", d, voucher="BLACKFRIDAY40" if k == 0 else None)
        for x in combo:
            enroll(s, x, d - 0.01, rnd.choice(["mid", "low", "high"]))
# coupon cũ
cu_orders = [r for r in TABLES["orders"] if r["status"] == "completed" and not r.get("voucher_id")][:6]
for k, o in enumerate(cu_orders):
    code = ["GIAM50K", "SINHVIEN20"][k % 2]
    ins("coupon_usages", id=U("cu", k), created_at=o["created_at"], coupon_id=U("coupon", code), user_id=o["user_id"], order_id=o["id"],
        discount_amount=50000 if code == "GIAM50K" else 0)

# Quiz attempts trên các khoá đã học
for (s, slug), e in ENROLL.items():
    c = COURSE[slug]
    for qz in c["quizzes"]:
        lesson_idx = next(i for i, l in enumerate(c["lessons"]) if l["id"] == qz["lesson"])
        if lesson_idx >= e["n_done"]:
            continue
        n_att = rnd.choice([1, 1, 2])
        for a in range(n_att):
            correct_n = 0
            atid = U("qa", s, qz["id"], a)
            when = max(0.05, e["days"] * 0.5 - a)
            answers = []
            for (qid, aids, cor) in qz["qs"]:
                ok = rnd.random() < (0.55 + 0.25 * a)
                pick = cor if ok else rnd.choice([x for x in aids if x != cor])
                correct_n += ok
                answers.append((qid, pick, ok))
            tot = len(qz["qs"])
            pct = round(100 * correct_n / tot, 2)
            ins("quiz_attempts", id=atid, created_at=ago(when), user_id=uid(s), quiz_id=qz["id"], mode="official" if a == n_att - 1 else "practice",
                score=correct_n, total_points=tot, percentage=pct, is_passed=pct >= 70, time_spent_seconds=rnd.randint(90, 520),
                started_at=ago(when + 0.005), completed_at=ago(when))
            for (qid, pick, ok) in answers:
                ins("quiz_attempt_answers", id=U("qaa", atid, qid), created_at=ago(when), attempt_id=atid, question_id=qid,
                    selected_answer_ids=Arr([pick], "uuid"), is_correct=ok, points_earned=1 if ok else 0)

# Nộp bài tập code trong khoá
for (s, slug), e in list(ENROLL.items())[::3]:
    if not COURSE[slug]["code"] or e["n_done"] < 3:
        continue
    for ei in rnd.sample(range(len(EX_IDS)), 2):
        tests = len(K.EXERCISES[ei][4])
        passed = tests if rnd.random() < 0.6 else rnd.randint(0, tests - 1)
        ins("exercise_submissions", id=U("exs", s, slug, ei), exercise_id=EX_IDS[ei], user_id=uid(s), language=rnd.choice(["python", "javascript", "cpp"]),
            code=K.EXERCISES[ei][3] + "# lời giải của học viên\n", verdict="accepted" if passed == tests else "wrong_answer", test_cases_passed=passed,
            total_test_cases=tests, execution_time_ms=rnd.randint(10, 400), memory_used_kb=rnd.randint(8000, 40000),
            error_message=None if passed == tests else f"Sai ở test {passed + 1}", created_at=ago(rnd.uniform(0.1, e["days"])), updated_at=ago(0.1))

# Ghi chú, đánh giá, wishlist, giỏ hàng
for (s, slug), e in ENROLL.items():
    c = COURSE[slug]
    if e["n_done"] >= 2 and rnd.random() < 0.35:
        l = c["lessons"][rnd.randint(0, e["n_done"] - 1)]
        ins("user_notes", id=U("note", s, slug), created_at=ago(e["days"] * 0.4), updated_at=ago(e["days"] * 0.3), user_id=uid(s), lesson_id=l["id"],
            course_id=c["id"], timestamp_seconds=rnd.randint(30, l["dur"] * 60 - 10),
            content=rnd.choice(["Ghi nhớ: luôn kiểm tra điều kiện biên trước khi viết vòng lặp.", "Phần này quan trọng, ôn lại trước khi thi.",
                                "Cú pháp hay quên — xem lại ví dụ ở phút này.", "Câu hỏi: tại sao dùng cách này thay vì cách cũ?",
                                "Tóm tắt: 3 bước — chuẩn bị dữ liệu, xử lý, kiểm thử."]), is_bookmarked=rnd.random() < 0.4)
    if e["n_done"] / max(1, len(c["lessons"])) >= 0.3 and rnd.random() < 0.6:
        r = rnd.random()
        rating = 5 if r < 0.55 else 4 if r < 0.85 else 3 if r < 0.94 else rnd.choice([1, 2])
        txt = rnd.choice(K.REVIEW_GOOD if rating >= 4 else K.REVIEW_MID if rating == 3 else K.REVIEW_BAD)
        rid = ins("reviews", id=U("review", s, slug), created_at=ago(e["days"] * 0.3), updated_at=ago(e["days"] * 0.3), user_id=uid(s), course_id=c["id"],
                  rating=rating, comment=txt)
        for voter in rnd.sample(ACTIVE_STUDENTS, rnd.randint(0, 4)):
            if voter != s:
                ins("review_reactions", id=U("rr", rid, voter), created_at=ago(e["days"] * 0.2), review_id=rid, user_id=uid(voter),
                    reaction_type="helpful" if rating >= 3 or rnd.random() < 0.5 else "not_helpful")
for s in ACTIVE_STUDENTS:
    nots = [x for x in PUBLISHED if (s, x) not in ENROLL]
    for slug in rnd.sample(nots, min(len(nots), rnd.randint(0, 4))):
        ins("wishlists", id=U("wish", s, slug), created_at=ago(rnd.randint(1, 60)), user_id=uid(s), course_id=COURSE[slug]["id"])
    paid_nots = [x for x in PAID if (s, x) not in ENROLL]
    if rnd.random() < 0.3 and paid_nots:
        slug = rnd.choice(paid_nots)
        cl_open = [CLASS[ck]["id"] for ck in CLASS_BY_SLUG.get(slug, []) if CLASS[ck]["end"] > 0]
        ins("cart_items", id=U("cart", s, slug), created_at=ago(rnd.randint(0, 7)), user_id=uid(s), course_id=COURSE[slug]["id"],
            class_id=cl_open[0] if cl_open else None)

# ---------------------------------------------------------------------------
# Thảo luận
# ---------------------------------------------------------------------------
DISC_N = [0]
for slug in PUBLISHED:
    c = COURSE[slug]
    learners = [s for (s, sl) in ENROLL if sl == slug]
    if len(learners) < 2:
        continue
    for k, (title, body, replies) in enumerate(rnd.sample(K.QUESTION_THREADS, 3)):
        l = c["lessons"][(k * 3) % len(c["lessons"])]
        author = rnd.choice(learners)
        DISC_N[0] += 1
        did = U("disc", slug, k)
        d = rnd.randint(2, 90)
        ins("discussions", id=did, created_at=ago(d), updated_at=ago(d - 1 if d > 1 else 0), user_id=uid(author), lesson_id=l["id"], content=body, title=title,
            category="qna", slug=f"{slug[:30]}-{U('ds', slug, k)[:6]}", video_timestamp_seconds=rnd.randint(30, 600), upvote_count=0, reply_count=0,
            is_pinned=k == 0 and d > 30, is_instructor_answer=False, is_hidden=False)
        for ri, rtext in enumerate(replies):
            is_ins = ri == 0 and rnd.random() < 0.6
            who = c["instructor"] if is_ins else rnd.choice(learners)
            ins("discussions", id=U("disc", slug, k, ri), created_at=ago(max(0, d - ri - 1)), updated_at=ago(max(0, d - ri - 1)), user_id=uid(who),
                lesson_id=l["id"], parent_id=did, content=rtext, upvote_count=0, reply_count=0, is_pinned=False,
                is_instructor_answer=is_ins, is_hidden=False)
        for v in rnd.sample(learners, min(len(learners), rnd.randint(1, 6))):
            ins("discussion_votes", id=U("dv", did, v), created_at=ago(max(0, d - 1)), user_id=uid(v), discussion_id=did,
                vote_type="upvote" if rnd.random() < 0.85 else "downvote")
for k, (cat, title, body) in enumerate(K.FORUM_POSTS):
    author = ACTIVE_STUDENTS[k * 5 % len(ACTIVE_STUDENTS)]
    did = U("forum", k)
    d = rnd.randint(1, 60)
    ins("discussions", id=did, created_at=ago(d), updated_at=ago(max(0, d - 1)), user_id=uid(author), content=body, title=title, category=cat,
        slug=f"dien-dan-{k + 1}-{U('fs', k)[:6]}", upvote_count=0, reply_count=0, is_pinned=k == 1, is_instructor_answer=False, is_hidden=False)
    for ri in range(rnd.randint(1, 4)):
        who = rnd.choice(ACTIVE_STUDENTS + TEACHERS)
        ins("discussions", id=U("forum", k, ri), created_at=ago(max(0, d - ri - 0.5)), updated_at=ago(max(0, d - ri - 0.5)), user_id=uid(who), parent_id=did,
            content=rnd.choice(["Cảm ơn bạn đã chia sẻ, rất hữu ích!", "Mình cũng đang phân vân giống bạn.", "Theo kinh nghiệm của mình thì nên bắt đầu từ nền tảng trước.",
                                "Bạn có thể tham khảo khoá học trên 40Study nhé.", "Hay quá, lưu lại để đọc sau."]),
            upvote_count=0, reply_count=0, is_pinned=False, is_instructor_answer=who in TEACHERS, is_hidden=False)
    for v in rnd.sample(ACTIVE_STUDENTS, rnd.randint(2, 12)):
        ins("discussion_votes", id=U("dv", did, v), created_at=ago(max(0, d - 1)), user_id=uid(v), discussion_id=did, vote_type="upvote")
# một bài bị ẩn (vi phạm)
ins("discussions", id=U("forum", "spam"), created_at=ago(2), updated_at=ago(1), user_id=uid("hv58"), content="Bán tài khoản khoá học giá rẻ, inbox zalo 09xxx",
    title="Bán khoá học giá rẻ", category="qna", slug=f"ban-khoa-hoc-gia-re-{U('fs', 'spam')[:6]}", upvote_count=0, reply_count=0, is_pinned=False,
    is_instructor_answer=False, is_hidden=True)

# ---------------------------------------------------------------------------
# Mạng xã hội: bạn bè, chặn, nhóm, hội thoại, tin nhắn
# ---------------------------------------------------------------------------
FRIENDS = defaultdict(set)
pairs = set()
for s in ACTIVE_STUDENTS:
    for t in rnd.sample(ACTIVE_STUDENTS, rnd.randint(2, 6)):
        if t == s:
            continue
        key = tuple(sorted([s, t]))
        if key in pairs:
            continue
        pairs.add(key)
        st = wchoice([("ACCEPTED", 75), ("PENDING", 15), ("DECLINED", 6), ("CANCELLED", 4)])
        d = rnd.randint(1, 150)
        ins("friendships", id=U("fr", *key), created_at=ago(d), updated_at=ago(max(0, d - 1)), requester_id=uid(s), addressee_id=uid(t), status=st,
            requested_at=ago(d), responded_at=ago(max(0, d - 1)) if st != "PENDING" else None)
        if st == "ACCEPTED":
            FRIENDS[s].add(t)
            FRIENDS[t].add(s)
for a, b in [("hv10", "hv58"), ("hv22", "hv58"), ("student1", "hv58"), ("hv33", "hv34")]:
    ins("user_blocks", id=U("block", a, b), created_at=ago(rnd.randint(1, 20)), blocker_id=uid(a), blocked_id=uid(b))

GROUPS = []
GROUP_SPECS = [
    ("nhom-on-thi-thuat-toan", "Nhóm ôn thi thuật toán", "STUDY_GROUP", "PUBLIC", "hv05", None, 16, "Cùng luyện đề HSG và ICPC mỗi tuần."),
    ("cong-dong-javascript", "Cộng đồng JavaScript Việt", "COURSE_GROUP", "PUBLIC", "gv01", "javascript-hien-dai-es6", 30, "Hỏi đáp và chia sẻ về JavaScript, TypeScript."),
    ("lop-js-k1", "Lớp JavaScript K1", "CLASS_GROUP", "PRIVATE", "gv01", None, 0, "Nhóm trao đổi chính thức của lớp JS K1."),
    ("ai-study-club", "AI Study Club", "STUDY_GROUP", "PUBLIC", "hv12", None, 14, "Đọc paper và làm dự án AI nhỏ."),
    ("figma-designers", "Figma Designers", "COURSE_GROUP", "PUBLIC", "gv11", "thiet-ke-ui-voi-figma", 18, "Chia sẻ thiết kế, góp ý portfolio."),
    ("doi-tuyen-tin-hoc-thcs", "Đội tuyển Tin học THCS", "CUSTOM", "SECRET", "gv05", None, 10, "Nhóm kín của đội tuyển."),
    ("hoc-nhom-sql", "Học nhóm SQL tối thứ 5", "STUDY_GROUP", "PRIVATE", "student1", None, 8, "Cùng làm bài tập SQL mỗi tối thứ 5."),
    ("go-gophers-vn", "Gophers Việt Nam", "CUSTOM", "PUBLIC", "gv02", None, 20, "Cộng đồng lập trình viên Go."),
]
for slug, name, typ, priv, owner, ref, n, desc in GROUP_SPECS:
    gid = U("group", slug)
    members = [owner]
    if slug == "lop-js-k1":
        members += CLASS["js-k1"]["students"]
    else:
        members += [x for x in rnd.sample(ACTIVE_STUDENTS, n) if x != owner]
    d = rnd.randint(20, 200)
    ins("groups", id=gid, created_at=ago(d), updated_at=ago(1), organization_id=ORG["bk"] if slug == "lop-js-k1" else None, name=name, slug=slug,
        description=desc, avatar_url=f"https://picsum.photos/seed/g-{slug}/200/200", cover_url=f"https://picsum.photos/seed/gc-{slug}/1200/300",
        type=typ, privacy=priv, max_members=200, member_count=0, reference_type="course" if ref else ("class" if typ == "CLASS_GROUP" else None),
        reference_id=COURSE[ref]["id"] if ref else (CLASS["js-k1"]["id"] if typ == "CLASS_GROUP" else None),
        settings={"allow_member_invite": priv != "SECRET", "require_approval": priv != "PUBLIC"}, created_by=uid(owner))
    for mi, m in enumerate(dict.fromkeys(members)):
        role = "OWNER" if m == owner else ("MODERATOR" if mi in (1, 2) else "MEMBER")
        ins("group_members", id=U("gm", slug, m), created_at=ago(d - 1), updated_at=ago(1), group_id=gid, user_id=uid(m), role=role, status="ACTIVE",
            invited_by=uid(owner) if m != owner else None, joined_at=ago(max(0, d - 1 - mi)), last_read_at=ago(rnd.uniform(0, 5)), notification_enabled=True)
    if priv != "PUBLIC":
        for j, m in enumerate([x for x in rnd.sample(ACTIVE_STUDENTS, 3) if x not in members]):
            st = ["PENDING", "PENDING", "REJECTED"][j]
            ins("group_join_requests", id=U("gjr", slug, m), created_at=ago(2 + j), updated_at=ago(1), group_id=gid, user_id=uid(m),
                message="Cho mình tham gia với, mình đang học cùng chủ đề!", status=st,
                reviewed_by=uid(owner) if st != "PENDING" else None, reviewed_at=ago(1) if st != "PENDING" else None,
                rejection_reason="Nhóm chỉ dành cho học viên của lớp." if st == "REJECTED" else None)
    GROUPS.append(dict(id=gid, slug=slug, members=list(dict.fromkeys(members)), d=d))

CONV = []


def conversation(cid, typ, members, lines, start_days, group_id=None, name=None):
    ins("conversations", id=cid, created_at=ago(start_days), updated_at=ago(0.1), type=typ, group_id=group_id, name=name, message_count=0)
    n = len(lines)
    msg_ids = []
    for i, text in enumerate(lines):
        sender = members[i % len(members)] if typ == "DIRECT" else rnd.choice(members)
        when = start_days * (1 - (i + 1) / (n + 1))
        mid = U("msg", cid, i)
        mtype = "TEXT"
        meta = None
        if "file đính kèm" in text or "link tài liệu" in text:
            mtype = "FILE"
        ins("messages", id=mid, created_at=ago(when), updated_at=ago(when), conversation_id=cid, sender_id=uid(sender), type=mtype, content=text,
            metadata=meta, reply_to_id=msg_ids[-1] if i % 5 == 4 and msg_ids else None, status="SENT", is_edited=i % 9 == 8,
            edited_at=ago(when) if i % 9 == 8 else None, is_pinned=i == 0 and typ == "GROUP", pinned_by=uid(members[0]) if i == 0 and typ == "GROUP" else None,
            pinned_at=ago(when) if i == 0 and typ == "GROUP" else None)
        msg_ids.append(mid)
        if mtype == "FILE":
            ins("message_attachments", id=U("matt", mid), created_at=ago(when), message_id=mid, file_name="ghi-chu-chuong-3.pdf",
                file_url="https://www.w3.org/WAI/ER/tests/xhtml/testfiles/resources/pdf/dummy.pdf", file_size=482113, mime_type="application/pdf")
        if i % 3 == 1:
            for r_ in rnd.sample(members, min(2, len(members))):
                if r_ != sender:
                    ins("message_reactions", id=U("mr", mid, r_), created_at=ago(when), message_id=mid, user_id=uid(r_), emoji=rnd.choice(["👍", "❤️", "😂", "🎉"]))
        if typ == "GROUP" and i % 6 == 5:
            target = rnd.choice(members)
            ins("message_mentions", id=U("mm", mid, target), created_at=ago(when), message_id=mid, user_id=uid(target), start_offset=0, end_offset=6)
    for m in members:
        unread = rnd.choice([0, 0, 0, 1, 2, 3]) if m != members[0] else 0
        ins("conversation_participants", id=U("cpart", cid, m), created_at=ago(start_days), updated_at=ago(0.1), conversation_id=cid, user_id=uid(m),
            last_read_message_id=msg_ids[-1 - unread] if msg_ids and unread < len(msg_ids) else None, last_read_at=ago(rnd.uniform(0, 2)),
            unread_count=unread, is_muted=rnd.random() < 0.1, is_pinned=rnd.random() < 0.15, joined_at=ago(start_days))
    CONV.append(cid)


for g in GROUPS:
    lines = [K.GROUP_LINES[(i + len(g["slug"])) % len(K.GROUP_LINES)] for i in range(rnd.randint(8, 20))]
    conversation(U("conv", "group", g["slug"]), "GROUP", g["members"], lines, min(g["d"], 30), group_id=g["id"], name=None)
dm_pairs = set()
for s in ACTIVE_STUDENTS:
    for f in sorted(FRIENDS[s])[:2]:
        key = tuple(sorted([s, f]))
        if key in dm_pairs:
            continue
        dm_pairs.add(key)
        start = rnd.randint(1, 40)
        k0 = rnd.randint(0, len(K.DM_LINES) - 6)
        conversation(U("conv", "dm", *key), "DIRECT", list(key), K.DM_LINES[k0:k0 + rnd.randint(4, 8)], start)
# giáo viên - học viên
for ck in ["js-k1", "node-k3", "sql-k2", "ml-k1"]:
    cl = CLASS[ck]
    for s in cl["students"][:3]:
        key = tuple(sorted([cl["teacher"], s]))
        if key in dm_pairs:
            continue
        dm_pairs.add(key)
        conversation(U("conv", "dm", *key), "DIRECT", [cl["teacher"], s], K.TEACHER_LINES, rnd.randint(2, 20))
# phụ huynh - giáo viên
for p, kids in list(PARENT_OF.items())[:6]:
    for ck, cl in CLASS.items():
        if kids[0] in cl["students"]:
            key = tuple(sorted([p, cl["teacher"]]))
            if key not in dm_pairs:
                dm_pairs.add(key)
                conversation(U("conv", "dm", *key), "DIRECT", [p, cl["teacher"]],
                             ["Chào thầy/cô, tôi là phụ huynh của cháu. Dạo này cháu học có theo kịp không ạ?",
                              "Chào anh/chị, cháu học khá tốt, chỉ cần chăm làm bài tập về nhà hơn ạ.",
                              "Cảm ơn thầy/cô, gia đình sẽ nhắc cháu.", "Dạ vâng, có gì tôi sẽ báo thêm ạ."], rnd.randint(3, 25))
            break

# ---------------------------------------------------------------------------
# Gamification: thành tích, điểm, chuỗi ngày, bảng xếp hạng, xu, phần thưởng
# ---------------------------------------------------------------------------
for slug, name, cat, pts, thr, req, desc in [
    ("ban-be-khap-noi", "Bạn bè khắp nơi", "social", 100, 10, "make_10_friends", "Kết bạn với 10 người."),
    ("nguoi-giup-do", "Người giúp đỡ", "social", 150, 5, "answer_5_questions", "Trả lời 5 câu hỏi trong phần thảo luận."),
    ("nha-vo-dich", "Nhà vô địch", "special", 500, 1, "win_contest", "Đạt hạng nhất một cuộc thi."),
    ("lap-trinh-vien-chinh-xac", "Lập trình viên chính xác", "learning", 200, 10, "accepted_10_submissions", "10 bài nộp được chấp nhận."),
    ("hoc-gia", "Học giả", "milestone", 800, 5, "complete_5_courses", "Hoàn thành 5 khoá học."),
    ("chuoi-100-ngay", "Bền bỉ 100 ngày", "streak", 3000, 100, "streak_100_days", "Học liên tục 100 ngày."),
]:
    ins("achievements", id=U("ach", slug), created_at=ago(300), updated_at=ago(300), name=name, slug=slug, description=desc,
        icon_url=f"https://api.dicebear.com/7.x/shapes/svg?seed={slug}", badge_url=None, category=cat, points=pts, requirement=req, threshold=thr,
        is_hidden=False, is_active=True)
ACH_ALL = ["buoc-chan-dau-tien", "hoc-vien-cham-chi", "bac-thay-trac-nghiem", "hoan-thanh-khoa-dau-tien", "chuoi-7-ngay", "chuoi-30-ngay",
           "nguoi-danh-gia", "cu-dem", "ban-be-khap-noi", "nguoi-giup-do", "lap-trinh-vien-chinh-xac", "hoc-gia", "chuoi-100-ngay"]
ACH = lambda slug: R(f"(SELECT id FROM achievements WHERE slug = {q(slug)})")  # noqa: E731

for at, pts, desc in [("lesson_complete", 10, "Hoàn thành một bài học"), ("quiz_pass", 20, "Vượt qua một bài quiz"), ("course_complete", 100, "Hoàn thành khoá học"),
                      ("daily_checkin", 5, "Điểm danh hằng ngày"), ("streak_bonus", 50, "Thưởng chuỗi 7 ngày"), ("first_login", 20, "Đăng nhập lần đầu"),
                      ("review_write", 15, "Viết đánh giá khoá học"), ("referral", 100, "Giới thiệu bạn bè")]:
    ins("point_rules", id=U("prule", at), created_at=ago(300), updated_at=ago(300), action_type=at, points=pts, description=desc, is_active=True)

STATS = {}
for s in [x for x in ALL_STUDENTS if x.startswith("hv") and x != "hv59"]:
    lessons_done = sum(e["n_done"] for (st, _), e in ENROLL.items() if st == s)
    courses_done = sum(1 for (st, _), e in ENROLL.items() if st == s and e["kind"] == "done")
    streak = rnd.choice([0, 0, 1, 2, 3, 5, 7, 9, 12, 15, 21, 30, 45, 64, 101])
    longest = max(streak, rnd.choice([3, 7, 10, 14, 30, 45]))
    pts_hist = []
    bal = 0
    # điểm giao dịch
    pts_hist.append(("first_login", 20, "Đăng nhập lần đầu", USERS[s]["created"]))
    for i in range(min(lessons_done, 25)):
        pts_hist.append(("lesson_complete", 10, "Hoàn thành bài học", rnd.uniform(0.2, 120)))
    for i in range(courses_done):
        pts_hist.append(("course_complete", 100, "Hoàn thành khoá học", rnd.uniform(1, 90)))
    for i in range(min(streak, 30)):
        pts_hist.append(("daily_checkin", 5, "Điểm danh hằng ngày", i + 0.3))
    if streak >= 7:
        pts_hist.append(("streak_bonus", 50, "Thưởng chuỗi 7 ngày liên tục", 2))
    pts_hist.sort(key=lambda x: -x[3])
    total = sum(p for _, p, _, _ in pts_hist)
    redeem = 300 if total > 900 and rnd.random() < 0.4 else 0
    level = 1 + total // 500
    ins("user_points", id=U("upts", s), created_at=ago(USERS[s]["created"]), updated_at=ago(0.2), user_id=uid(s), total_points=total,
        current_points=total - redeem, lifetime_points=total, level=level, level_progress=int(100 * (total % 500) / 500))
    for i, (typ, p, desc, d) in enumerate(pts_hist):
        bal += p
        ins("point_transactions", id=U("ptx", s, i), created_at=ago(d), user_id=uid(s), points=p, type=typ, description=desc, balance=bal)
    if redeem:
        ins("point_transactions", id=U("ptx", s, "redeem"), created_at=ago(1), user_id=uid(s), points=-redeem, type="redemption",
            description="Đổi phần thưởng: Khung huy hiệu Vàng", balance=bal - redeem)
        ins("reward_redemptions", id=U("rdm", s), created_at=ago(1), user_id=uid(s), reward_id=R("(SELECT id FROM rewards WHERE name = 'Khung huy hiệu Vàng' LIMIT 1)"),
            points_used=redeem, status=rnd.choice(["pending", "approved", "delivered"]), code=f"GOLD-{U('rc', s)[:6].upper()}", notes=None)
    for i in range(min(streak, 45)):
        ins("daily_checkins", id=U("chk", s, i), created_at=at_local(-i, "07:30"), user_id=uid(s), checkin_date=day(-i), streak_count=streak - i,
            points_earned=5, bonus_earned=50 if (streak - i) % 7 == 0 and streak - i > 0 else 0)
    ins("user_streaks", id=U("strk", s), created_at=ago(USERS[s]["created"]), updated_at=ago(0.3), user_id=uid(s), current_streak=streak,
        longest_streak=longest, last_checkin_date=day(0) if streak else day(-rnd.randint(2, 20)), total_checkins=streak + rnd.randint(0, 60),
        freeze_count=rnd.choice([0, 0, 1, 2]))
    earned = []
    if lessons_done >= 1:
        earned.append("buoc-chan-dau-tien")
    if lessons_done >= 20:
        earned.append("hoc-vien-cham-chi")
    if courses_done >= 1:
        earned.append("hoan-thanh-khoa-dau-tien")
    if longest >= 7:
        earned.append("chuoi-7-ngay")
    if longest >= 30:
        earned.append("chuoi-30-ngay")
    if len(FRIENDS[s]) >= 10:
        earned.append("ban-be-khap-noi")
    if streak >= 100:
        earned.append("chuoi-100-ngay")
    for a in earned:
        ins("user_achievements", id=U("uach", s, a), created_at=ago(rnd.uniform(1, 60)), user_id=uid(s), achievement_id=ACH(a),
            earned_at=ago(rnd.uniform(1, 60)), progress=100)
    for a, cur, tgt in [("hoc-vien-cham-chi", min(lessons_done, 20), 20), ("hoc-gia", min(courses_done, 5), 5), ("chuoi-30-ngay", min(longest, 30), 30),
                        ("ban-be-khap-noi", min(len(FRIENDS[s]), 10), 10), ("chuoi-100-ngay", min(streak, 100), 100)]:
        ins("user_achievement_progress", id=U("uap", s, a), created_at=ago(30), updated_at=ago(0.5), user_id=uid(s), achievement_id=ACH(a),
            current_value=cur, target_value=tgt)
    STATS[s] = dict(total=total, lessons=lessons_done, streak=streak)
    # mục tiêu học tập
    for gt, tgt, cur, per in [("daily_study_time", 30, rnd.randint(0, 45), "daily"), ("weekly_lessons", 5, rnd.randint(0, 7), "weekly"),
                              ("streak_days", 30, min(streak, 30), "all_time")][: rnd.randint(1, 3)]:
        ins("learning_goals", id=U("goal", s, gt), created_at=ago(20), updated_at=ago(0.5), user_id=uid(s), goal_type=gt, target_value=tgt,
            current_value=cur, period=per, is_completed=cur >= tgt, completed_at=ago(0.5) if cur >= tgt else None)

# bảng xếp hạng (rank tính lại ở cuối, cùng các entry đã có)
for s, st in STATS.items():
    wk = min(st["total"], rnd.randint(0, 260)) if st["streak"] else rnd.randint(0, 30)
    mo = min(st["total"], wk + rnd.randint(0, 600))
    for ptype, period, pts, lessons, quizzes, mins in [
        ("weekly", R("to_char(now(), 'IYYY-\"W\"IW')"), wk, min(st["lessons"], wk // 10), rnd.randint(0, 3), rnd.randint(0, 600)),
        ("monthly", R("to_char(now(), 'YYYY-MM')"), mo, min(st["lessons"], mo // 10), rnd.randint(0, 8), rnd.randint(0, 2400)),
        ("all_time", "all_time", st["total"], st["lessons"], rnd.randint(0, 20), rnd.randint(60, 9000)),
    ]:
        ins("leaderboard_entries", id=U("lb", s, ptype), created_at=ago(0.5), user_id=uid(s), period=period, period_type=ptype, points=pts, rank=0,
            lessons_completed=lessons, quizzes_completed=quizzes, study_minutes=mins)

# ví xu
COIN_PKG = R("(SELECT id FROM coin_packages WHERE name = 'Gói Tiêu chuẩn' LIMIT 1)")
for s in [x for x in ACTIVE_STUDENTS if x.startswith("hv")]:
    wid = U("wallet", s)
    txs = [("EARN_DAILY_LOGIN", 5, "Thưởng đăng nhập hằng ngày", None)] * rnd.randint(1, 8)
    txs += [("EARN_LESSON_COMPLETE", 2, "Hoàn thành bài học", None)] * min(10, STATS.get(s, {}).get("lessons", 0))
    if rnd.random() < 0.35:
        txs.append(("EARN_PURCHASE", 500, "Mua gói Tiêu chuẩn", "purchase"))
    if rnd.random() < 0.3:
        txs.append(("EARN_ACHIEVEMENT", 50, "Thưởng thành tích", None))
    if rnd.random() < 0.25:
        txs.append(("SPEND_STREAK_FREEZE", -30, "Dùng thẻ giữ chuỗi", None))
    if rnd.random() < 0.2:
        txs.append(("SPEND_HINT", -10, "Mở gợi ý bài tập", None))
    bal = 0
    earned = spent = 0
    rows = []
    for i, (typ, amt, desc, ref) in enumerate(txs):
        if bal + amt < 0:
            continue
        bal += amt
        earned += max(0, amt)
        spent += max(0, -amt)
        rows.append((i, typ, amt, desc, ref, bal))
    ins("user_coin_wallets", id=wid, created_at=ago(USERS[s]["created"]), updated_at=ago(0.2), user_id=uid(s), balance=bal, total_earned=earned, total_spent=spent)
    n = len(rows)
    for (i, typ, amt, desc, ref, b) in rows:
        d = (n - i) * 2.3
        txid = U("ctx", s, i)
        purchase_id = U("cpur", s) if ref == "purchase" else None
        ins("coin_transactions", id=txid, created_at=ago(d), wallet_id=wid, user_id=uid(s), type=typ, amount=amt, balance_after=b,
            reference_type="coin_purchase" if purchase_id else None, reference_id=purchase_id, description=desc, metadata={})
        if purchase_id:
            ins("coin_purchases", id=purchase_id, created_at=ago(d + 0.01), updated_at=ago(d), user_id=uid(s), package_id=COIN_PKG, coin_amount=500,
                bonus_amount=0, price=95000, currency="VND", status="COMPLETED", payment_method="bank_transfer", payment_reference=f"COIN{U('cp', s)[:8].upper()}",
                transaction_id=txid, completed_at=ago(d))
    if rnd.random() < 0.1:
        ins("coin_purchases", id=U("cpur-pending", s), created_at=ago(0.2), updated_at=ago(0.2), user_id=uid(s), package_id=COIN_PKG, coin_amount=500,
            bonus_amount=0, price=95000, currency="VND", status=rnd.choice(["PENDING", "FAILED"]), payment_method="bank_transfer",
            payment_reference=f"COIN{U('cpp', s)[:8].upper()}")
for code, title, cost, stock in [("SUMMER50K", "Đổi xu lấy voucher giảm 50.000 ₫", 300, 100), ("VIP100", "Đổi xu lấy voucher VIP 100.000 ₫", 550, 20)]:
    ins("coin_rewards", id=U("crw", code), created_at=ago(60), updated_at=ago(5), voucher_id=R(f"(SELECT id FROM vouchers WHERE code = {q(code)} AND deleted_at IS NULL)"),
        title=title, description="Voucher được thêm vào ví voucher sau khi đổi.", coin_cost=cost, stock=stock, is_active=True)
for name, desc, cost, typ, val, stock in [("Áo thun 40Study", "Áo thun cotton in logo 40Study, giao tận nhà.", 2000, "custom", "tshirt", 30),
                                         ("Mở khoá miễn phí Linux & Shell", "Đổi điểm lấy suất học khoá Linux.", 600, "free_course", "linux-shell-cho-lap-trinh-vien", None),
                                         ("Giảm 50% một khoá AI", "Áp dụng cho các khoá Trí tuệ nhân tạo.", 2500, "course_discount", "50%", 10)]:
    ins("rewards", id=U("reward", name), created_at=ago(90), updated_at=ago(5), name=name, description=desc, image_url=f"https://picsum.photos/seed/rw-{len(name)}/400/300",
        points_cost=cost, reward_type=typ, reward_value=val, stock=stock, is_active=True, expires_at=ahead(120))

# voucher của tôi
for s in rnd.sample([x for x in ACTIVE_STUDENTS if x.startswith("hv")], 30):
    for code in rnd.sample(["TET2027", "VIPONLY200K", "CONTEST50K", "BLACKFRIDAY40", "HETHAN10"], 2):
        ins("user_vouchers", id=U("uv", s, code), user_id=uid(s), voucher_id=VOUCHERS[code], source=rnd.choice(["manual", "admin_grant", "event_reward"]),
            saved_at=ago(rnd.randint(1, 30)), notes="")

# ---------------------------------------------------------------------------
# Cuộc thi
# ---------------------------------------------------------------------------
CONTESTS = [
    # slug, title, type, status, start(d), dur(h), creator, org, course, desc
    ("seed-thi-thuat-toan-thang-11", "Thi thuật toán tháng 11", "CODING", "PUBLISHED", -14, 3, "gv06", "bk", None, "Vòng thi thuật toán hằng tháng, 4 bài từ dễ tới khó."),
    ("seed-quiz-sql-tuan-48", "Quiz SQL tuần 48", "QUIZ", "PUBLISHED", -5, 48, "gv06", None, "sql-postgresql-toi-uu-truy-van", "Kiểm tra nhanh kiến thức SQL, 15 phút."),
    ("seed-mixed-fullstack-challenge", "Fullstack Challenge mùa đông", "MIXED", "PUBLISHED", 0, 72, "gv02", "hnc", None, "Kết hợp trắc nghiệm và lập trình, đang diễn ra."),
    ("seed-quiz-ml-co-ban", "Machine Learning cơ bản - vòng loại", "QUIZ", "PUBLISHED", 6, 24, "gv07", None, "machine-learning-co-ban-scikit-learn", "Vòng loại dành cho học viên khoá ML."),
    ("seed-coding-thcs-cap-truong", "Thi Tin học cấp trường THCS Nguyễn Du", "CODING", "PENDING_REVIEW", 10, 2, "gv05", "thcs", None, "Kỳ thi chọn đội tuyển Tin học."),
    ("seed-quiz-js-bi-tu-choi", "Quiz JavaScript (bị từ chối)", "QUIZ", "REJECTED", 4, 1, "gv01", None, None, "Đề thi trùng nội dung cuộc thi khác."),
    ("seed-coding-bi-huy", "Code Sprint cuối tuần (đã huỷ)", "CODING", "CANCELLED", 2, 3, "gv12", None, None, "Huỷ do trùng lịch thi học kỳ."),
]
for (slug, title, typ, status, start, dur, creator, org, cslug, desc) in CONTESTS:
    ctid = U("contest", slug)
    quiz_id = None
    if typ == "QUIZ":
        quiz_id = U("cquiz", slug)
        bank = COURSE[cslug]["quizzes"][0]["qs"] if cslug and COURSE[cslug]["quizzes"] else None
        ins("quizzes", id=quiz_id, created_at=ago(20), updated_at=ago(5), course_id=COURSE[cslug]["id"] if cslug else None, title=f"Đề thi: {title}",
            description=desc, time_limit_minutes=15, pass_percentage=50, max_attempts=1, trigger_type="scheduled", scheduled_at=ago(-start) if start <= 0 else ahead(start),
            shuffle_questions=True, shuffle_answers=True, show_correct_answers=False, is_ai_generated=False, created_by=uid(creator))
        src = [x for x in K.COURSES if x["slug"] == (cslug or "javascript-hien-dai-es6")][0]["quiz"]
        qs = []
        for qi, (qt, answers, correct, expl) in enumerate(src):
            qid = U("cq", slug, qi)
            ins("questions", id=qid, created_at=ago(20), updated_at=ago(20), quiz_id=quiz_id, question_text=qt, question_type="single_choice",
                explanation=expl, points=2, display_order=qi + 1, is_ai_generated=False)
            aids = []
            for ai, a in enumerate(answers):
                aid = U("ca", qid, ai)
                aids.append(aid)
                ins("question_answers", id=aid, created_at=ago(20), question_id=qid, answer_text=a, is_correct=ai == correct, display_order=ai + 1)
            qs.append((qid, aids, aids[correct]))
    end = start + dur / 24
    finalized = status == "PUBLISHED" and end < -1
    ins("contests", id=ctid, created_at=ago(30), updated_at=ago(1), title=title, slug=slug, description=desc,
        banner_url=f"https://picsum.photos/seed/{slug}/1200/400", type=typ, status=status,
        start_time=ago(-start) if start <= 0 else ahead(start), end_time=ago(-end) if end <= 0 else ahead(end), duration_minutes=int(dur * 60) if typ != "QUIZ" else 15,
        max_participants=200, participant_count=0, is_public=org is None or status == "PUBLISHED", created_by=uid(creator), organization_id=ORG.get(org),
        quiz_id=quiz_id, course_id=COURSE[cslug]["id"] if cslug else None, certificate_min_percentage=50, submitted_at=ago(10),
        reviewed_by=ADMIN if status in ("PUBLISHED", "REJECTED") else None, reviewed_at=ago(8) if status in ("PUBLISHED", "REJECTED") else None,
        reject_reason="Đề thi trùng với cuộc thi đã có, vui lòng thay câu hỏi." if status == "REJECTED" else None,
        cancel_reason="Trùng lịch thi học kỳ của học viên." if status == "CANCELLED" else None,
        finalized_at=ago(-end - 0.5) if finalized else None, finalized_by=uid(creator) if finalized else None)
    probs = []
    if typ in ("CODING", "MIXED"):
        for pi, ei in enumerate([0, 3, 5, 9][: 4 if typ == "CODING" else 2]):
            tname, tdesc, diff, starter, tests = K.EXERCISES[ei]
            pid = U("cprob", slug, pi)
            probs.append((pid, 100 * (pi + 1), "CODE"))
            ins("contest_problems", id=pid, created_at=ago(30), updated_at=ago(30), contest_id=ctid, title=tname, description=tdesc, type="CODE",
                difficulty={"easy": "EASY", "medium": "MEDIUM", "hard": "HARD"}[diff], points=100 * (pi + 1), display_order=pi + 1,
                time_limit_seconds=2, memory_limit_mb=256, input_format="Xem đề bài.", output_format="Xem đề bài.", sample_input=tests[0][0],
                sample_output=tests[0][1], test_cases=[{"input": a, "output": b} for a, b in tests])
    if typ == "MIXED":
        for pi, (qt, answers, correct, expl) in enumerate(K.COURSES[2]["quiz"][:3]):
            pid = U("cprob", slug, "mc", pi)
            probs.append((pid, 50, "MULTIPLE_CHOICE"))
            ins("contest_problems", id=pid, created_at=ago(30), updated_at=ago(30), contest_id=ctid, title=f"Trắc nghiệm {pi + 1}", description=qt,
                type="MULTIPLE_CHOICE", difficulty="EASY", points=50, display_order=10 + pi, options=answers, correct_answer=str(correct))
    for rf, rt, cert, v in [(1, 1, True, "VIP100"), (2, 3, True, "SUMMER50K"), (4, 10, True, None)]:
        ins("contest_prizes", id=U("cprize", slug, rf), created_at=ago(30), contest_id=ctid, rank_from=rf, rank_to=rt, grant_certificate=cert,
            voucher_id=R(f"(SELECT id FROM vouchers WHERE code = {q(v)} AND deleted_at IS NULL)") if v else None)
    if status != "PUBLISHED" or start > 0:
        continue
    parts = rnd.sample([x for x in ACTIVE_STUDENTS], rnd.randint(14, 26))
    scores = []
    for p in parts:
        t0 = ago(-start - rnd.uniform(0, 0.05))
        atid = None
        score = 0
        if typ == "QUIZ":
            atid = U("cattempt", slug, p)
            corr = rnd.randint(1, len(qs))
            score = corr * 2
            ins("quiz_attempts", id=atid, created_at=t0, user_id=uid(p), quiz_id=quiz_id, mode="contest", score=score, total_points=2 * len(qs),
                percentage=round(100 * corr / len(qs), 2), is_passed=corr / len(qs) >= 0.5, time_spent_seconds=rnd.randint(200, 900), started_at=t0, completed_at=t0)
            for qi, (qid, aids, cor) in enumerate(qs):
                ok = qi < corr
                ins("quiz_attempt_answers", id=U("cqaa", atid, qid), created_at=t0, attempt_id=atid, question_id=qid,
                    selected_answer_ids=Arr([cor if ok else aids[(aids.index(cor) + 1) % len(aids)]], "uuid"), is_correct=ok, points_earned=2 if ok else 0)
        else:
            for (pid, pts, ptype) in probs:
                r = rnd.random()
                if r < 0.15:
                    continue
                if ptype == "CODE":
                    st = "ACCEPTED" if r > 0.5 else rnd.choice(["WRONG_ANSWER", "TIME_LIMIT", "RUNTIME_ERROR", "COMPILATION_ERROR"])
                    sc = pts if st == "ACCEPTED" else (pts // 2 if st == "WRONG_ANSWER" and r > 0.35 else 0)
                    ins("contest_submissions", id=U("csub", pid, p), created_at=t0, contest_id=ctid, problem_id=pid, user_id=uid(p),
                        code="def solve():\n    pass\n", language=rnd.choice(["python", "cpp", "javascript"]), score=sc, max_score=pts, status=st,
                        execution_time_ms=rnd.randint(20, 1900), memory_used_kb=rnd.randint(8000, 90000), output=None)
                else:
                    ok = r > 0.4
                    sc = pts if ok else 0
                    ins("contest_submissions", id=U("csub", pid, p), created_at=t0, contest_id=ctid, problem_id=pid, user_id=uid(p), answer="1" if ok else "0",
                        score=sc, max_score=pts, status="ACCEPTED" if ok else "WRONG_ANSWER")
                score += sc
        scores.append((p, score, atid, t0))
    scores.sort(key=lambda x: -x[1])
    for rank, (p, score, atid, t0) in enumerate(scores, 1):
        ins("contest_participants", id=U("cpart", slug, p), created_at=t0, contest_id=ctid, user_id=uid(p), total_score=score,
            rank=rank if end < 0 else None, started_at=t0, finished_at=ago(-end) if end < 0 else None, attempt_id=atid)
        if finalized and rank <= 10:
            ins("contest_awards", id=U("caward", slug, p), contest_id=ctid, user_id=uid(p), rank=rank,
                certificate_number=f"40S-CT-{slug[-8:].upper()}-{rank:03d}", user_voucher_id=None, issued_at=ago(-end - 0.5))

# ---------------------------------------------------------------------------
# Thông báo
# ---------------------------------------------------------------------------
NOTI_TPL = [
    ("payment_success", "Thanh toán thành công", "Đơn hàng của bạn đã được xác nhận. Chúc bạn học tốt!", "course"),
    ("new_lesson", "Bài học mới", "Khoá học bạn tham gia vừa có bài học mới.", "course"),
    ("quiz_reminder", "Đừng quên làm quiz", "Bạn còn một bài quiz chưa hoàn thành ở chương hiện tại.", "course"),
    ("certificate_earned", "Chúc mừng! Bạn đã nhận chứng chỉ", "Chứng chỉ hoàn thành khoá học đã sẵn sàng để tải về.", "course"),
    ("achievement", "Mở khoá thành tích mới", "Bạn vừa đạt thành tích \"Chuỗi 7 ngày\". Tiếp tục phát huy nhé!", None),
    ("streak", "Giữ chuỗi học tập", "Bạn sắp mất chuỗi học tập. Học 1 bài ngắn để giữ chuỗi nào!", None),
    ("friend_request", "Lời mời kết bạn", "Bạn có lời mời kết bạn mới.", None),
    ("friend_accepted", "Đã chấp nhận kết bạn", "Lời mời kết bạn của bạn đã được chấp nhận.", None),
    ("group_added", "Bạn được thêm vào nhóm", "Bạn vừa được thêm vào nhóm học tập.", None),
    ("lesson_reminder", "Sắp tới giờ học", "Buổi học của lớp bạn bắt đầu sau 30 phút.", "student_schedule"),
    ("promotion", "Black Friday - giảm tới 40%", "Nhập mã BLACKFRIDAY40 để được giảm tới 300.000 ₫. Hết hạn sau 3 ngày!", None),
    ("system", "Bảo trì hệ thống", "40Study sẽ bảo trì từ 01:00 đến 03:00 sáng Chủ nhật.", None),
    ("event_reminder", "Cuộc thi sắp bắt đầu", "Cuộc thi bạn đăng ký sẽ bắt đầu sau 1 giờ.", None),
    ("point_earned", "Bạn nhận được điểm thưởng", "+100 điểm vì đã hoàn thành khoá học.", None),
]
for s in ACTIVE_STUDENTS:
    if not s.startswith("hv"):
        continue
    for k, (typ, title, content, rtype) in enumerate(rnd.sample(NOTI_TPL, rnd.randint(5, 11))):
        d = rnd.uniform(0, 30)
        read = d > 3 and rnd.random() < 0.75
        ins("notifications", id=U("noti", s, k), created_at=ago(d), user_id=uid(s), title=title, content=content, notification_type=typ,
            reference_type=rtype, reference_id=None, is_read=read, read_at=ago(d - 0.1) if read else None, data={"source": "seed"})
for p, kids in PARENT_OF.items():
    if p == "parent1":
        continue
    for k, (typ, title, content) in enumerate([("child_absent", "Con vắng mặt buổi học", f"{USERS[kids[0]]['name']} vắng mặt buổi học tối qua."),
                                               ("child_late", "Con đi học muộn", f"{USERS[kids[0]]['name']} vào lớp muộn 15 phút."),
                                               ("child_achievement", "Con đạt thành tích mới", f"{USERS[kids[0]]['name']} vừa hoàn thành một khoá học!"),
                                               ("absence_request_approved", "Đơn xin nghỉ đã được duyệt", "Giáo viên đã duyệt đơn xin nghỉ của bạn."),
                                               ("parent_invitation_accepted", "Liên kết thành công", "Bạn đã liên kết với tài khoản của con.")]):
        d = rnd.uniform(0, 20)
        ins("notifications", id=U("noti", p, k), created_at=ago(d), user_id=uid(p), title=title, content=content, notification_type=typ,
            reference_type="child_schedule" if typ.startswith("child") else None, is_read=d > 5, read_at=ago(d - 0.1) if d > 5 else None, data={"student_email": USERS[kids[0]]["email"]})
for t in TEACHERS:
    for k, (typ, title, content) in enumerate([("absence_request_created", "Có đơn xin nghỉ mới", "Phụ huynh vừa gửi đơn xin nghỉ cho học viên lớp bạn."),
                                               ("lesson_reminder", "Sắp tới giờ dạy", "Buổi dạy tiếp theo bắt đầu sau 1 giờ."),
                                               ("course_update", "Khoá học đã được duyệt", "Khoá học của bạn đã được quản trị viên phê duyệt."),
                                               ("payment_success", "Có học viên mới", "Một học viên vừa mua khoá học của bạn.")]):
        d = rnd.uniform(0, 15)
        ins("notifications", id=U("noti", t, k), created_at=ago(d), user_id=uid(t), title=title, content=content, notification_type=typ,
            reference_type="teacher_schedule" if typ == "lesson_reminder" else None, is_read=d > 4, read_at=ago(d - 0.1) if d > 4 else None, data={})

# lịch cá nhân
for s in rnd.sample(ACTIVE_STUDENTS, 25) + TEACHERS[:6]:
    for k in range(rnd.randint(1, 4)):
        off = rnd.randint(-10, 20)
        h = rnd.choice(["07:00", "09:00", "14:00", "19:30", "21:00"])
        ins("personal_events", id=U("pev", s, k), created_at=ago(15), updated_at=ago(2), user_id=uid(s),
            title=rnd.choice(["Ôn tập chương 3", "Làm bài tập lớn", "Học nhóm với bạn", "Xem lại bản ghi buổi học", "Luyện đề thuật toán", "Họp dự án"]),
            description="Tự đặt lịch học cá nhân.", start_time=at_local(off, h), end_time=R(f"({at_local(off, h)} + interval '90 minutes')"),
            color=rnd.choice(["#2563eb", "#16a34a", "#f59e0b", "#db2777", "#7c3aed"]), location=rnd.choice([None, "Thư viện", "Ở nhà", "Quán cà phê"]),
            is_all_day=k == 3, reminder_min=rnd.choice([None, 15, 30, 60]))

# ---------------------------------------------------------------------------
# Rút tiền giáo viên, báo cáo kiểm duyệt, nhật ký quản trị, upload video
# ---------------------------------------------------------------------------
for i, t in enumerate(TEACHERS):
    for k, (st, amt, d) in enumerate([("completed", 2_500_000 + i * 310_000, 60), ("completed", 1_800_000 + i * 120_000, 30), ("approved", 900_000 + i * 50_000, 6),
                                      ("pending" if i % 3 else "rejected", 1_200_000 + i * 70_000, 1)][: 2 + i % 3]):
        ins("instructor_payouts", id=U("payout", t, k), created_at=ago(d), updated_at=ago(max(0, d - 2)), instructor_id=uid(t), amount=amt, currency="VND",
            status=st, payment_method="bank_transfer", bank_name=BANKS[(i + 1) % len(BANKS)], bank_account_number=f"{1903000000 + (i + 1) * 1371}",
            bank_account_name=USERS[t]["name"].upper(), transaction_id=f"PO{U('po', t, k)[:10].upper()}" if st == "completed" else None,
            period_start=day(-d - 30), period_end=day(-d), processed_at=ago(max(0, d - 2)) if st in ("completed", "approved", "rejected") else None,
            notes="Thanh toán doanh thu theo kỳ", rejection_reason="Thông tin tài khoản ngân hàng không khớp tên giảng viên." if st == "rejected" else None)

reviews_rows = TABLES.get("reviews", [])
for k, (rtype, target, reason, desc, st) in enumerate([
    ("discussion", U("forum", "spam"), "spam", "Bài đăng quảng cáo bán tài khoản.", "resolved"),
    ("user", uid("hv58"), "harassment", "Người này nhắn tin quấy rối trong nhóm.", "resolved"),
    ("review", reviews_rows[-1]["id"], "inappropriate", "Đánh giá có ngôn từ không phù hợp.", "pending"),
    ("review", reviews_rows[-5]["id"], "spam", "Đánh giá lặp lại nhiều lần.", "reviewing"),
    ("course", COURSE["kiem-tien-online-voi-lap-trinh"]["id"], "other", "Khoá học quảng cáo sai sự thật.", "resolved"),
    ("course", COURSE["deep-learning-voi-pytorch"]["id"], "copyright", "Nghi vấn dùng lại video của kênh khác.", "dismissed"),
    ("discussion", U("disc", PUBLISHED[0], 0), "other", "Câu hỏi bị đăng trùng.", "pending"),
    ("user", uid("hv44"), "spam", "Gửi lời mời kết bạn hàng loạt.", "pending"),
]):
    reporter = ACTIVE_STUDENTS[(k * 7) % len(ACTIVE_STUDENTS)]
    ins("reports", id=U("report", k), created_at=ago(10 - k), reporter_id=uid(reporter), reported_type=rtype, reported_id=target, reason=reason,
        description=desc, status=st, admin_notes={"resolved": "Đã xử lý theo quy định cộng đồng.", "dismissed": "Đã kiểm tra, không vi phạm."}.get(st),
        resolved_by=ADMIN if st in ("resolved", "dismissed") else None, resolved_at=ago(max(0, 9 - k)) if st in ("resolved", "dismissed") else None)

for k, (action, ttype, tid, code, meta) in enumerate([
    ("user.lock", "user", uid("hv58"), 200, {"reason": "Spam"}), ("course.approve", "course", COURSE["javascript-hien-dai-es6"]["id"], 200, {}),
    ("course.reject", "course", COURSE["kiem-tien-online-voi-lap-trinh"]["id"], 200, {"reason": "Nội dung sai sự thật"}),
    ("teacher.approve", "teacher_profile", uid("gv12"), 200, {}), ("teacher.reject", "teacher_profile", uid("ungvien03"), 200, {}),
    ("order.refund", "order", None, 200, {"amount": 699000}), ("voucher.create", "voucher", VOUCHERS["BLACKFRIDAY40"], 201, {"code": "BLACKFRIDAY40"}),
    ("payout.approve", "payout", U("payout", "gv01", 2), 200, {}), ("contest.reject", "contest", U("contest", "seed-quiz-js-bi-tu-choi"), 200, {}),
    ("report.resolve", "report", U("report", 0), 200, {}), ("user.role.grant", "user", uid("qt02"), 200, {"role": "SYSTEM_ADMIN"}),
    ("settings.update", "platform_settings", "1", 403, {"error": "forbidden"}),
]):
    ins("audit_logs", id=U("audit", k), created_at=ago(12 - k), actor_id=ADMIN if k % 3 else uid("qt01"), action=action, target_type=ttype,
        target_id=tid, status_code=code, ip=f"113.190.{k}.{20 + k}", metadata=meta)

for k, t in enumerate(TEACHERS[:5]):
    slug = [s for s, c in COURSE.items() if c["instructor"] == t][0]
    l = COURSE[slug]["lessons"][0]
    st = ["ready", "ready", "processing", "failed", "uploading"][k]
    ins("video_uploads", id=U("vu", t), user_id=uid(t), resource_id=l["id"], resource_type="lesson", s3_upload_key=f"upload-{U('vuk', t)}",
        object_key=f"videos/{t}/{slug}/bai-1.mp4", bucket="videos", original_file_name="bai-1-gioi-thieu.mp4", content_type="video/mp4",
        file_size=248_000_000, chunk_size=10_485_760, total_chunks=24, uploaded_chunks=24 if st != "uploading" else 11, status=st,
        progress=100 if st in ("ready", "processing", "failed") else 45.8, processing_started_at=ago(1) if st != "uploading" else None,
        processing_completed_at=ago(0.9) if st == "ready" else None, hls_master_url=f"http://localhost:19000/videos/{t}/master.m3u8" if st == "ready" else None,
        duration=612.4 if st == "ready" else None, resolution="1920x1080" if st == "ready" else None, bitrate=4_500_000 if st == "ready" else None,
        error_message="FFmpeg: codec không được hỗ trợ (HEVC 10-bit)" if st == "failed" else None, retry_count=1 if st == "failed" else 0,
        expires_at=ahead(1) if st == "uploading" else None, created_at=ago(1.2), updated_at=ago(0.5))


exec(open(__import__("os").path.join(__import__("os").path.dirname(__file__), "gen_seed_more.py"), encoding="utf-8").read())


# ---------------------------------------------------------------------------
# Xuất SQL
# ---------------------------------------------------------------------------
def emit():
    out = []
    w = out.append
    w("-- ============================================================================")
    w("-- 40Study · Seed dữ liệu lớn cho LOCAL/DEV (sinh tự động bởi scripts/seed_rich/gen_seed.py)")
    w("-- Không chỉnh tay: sửa generator rồi sinh lại. KHÔNG dùng cho staging/production.")
    w("-- Mật khẩu mọi tài khoản mới = mật khẩu demo của seed Go (seeds.DemoPassword).")
    w("-- ============================================================================")
    w("\\set ON_ERROR_STOP on")
    w("BEGIN;")
    w("DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM users WHERE email = 'student1@demo.com') THEN "
      "RAISE EXCEPTION 'Chạy go run ./cmd/seed trước (cần student1@demo.com, system_roles, achievements...)'; END IF; END $$;")
    # point_transactions cần fk_user_points_transactions -> user_points(user_id) (post-migration runPointTransactionsFKFix).
    SKIP = set()
    order = [t for t in ORDER + [t for t in TABLES if t not in ORDER] if t not in SKIP]
    total = 0
    for t in order:
        rows = TABLES.get(t)
        if not rows:
            continue
        w(f"\n-- {t}: {len(rows)} dòng")
        raw = [r for r in rows if "_raw" in r]
        for r in raw:
            w(r["_raw"] + ";")
        rows = [r for r in rows if "_raw" not in r]
        if t == "learning_session_events":
            for r in rows:
                r.pop("_key", None)
            # bảng có id bigint tự tăng: chèn nếu session chưa có event nào (idempotent)
            by = defaultdict(list)
            for r in rows:
                by[r["session_id"]].append(r)
            for sid, rs in by.items():
                cols = list(rs[0].keys())
                vals = ",\n".join("(" + ",".join(lit(r.get(c)) for c in cols) + ")" for r in rs)
                sel = ",".join(f"{c}::uuid" if c == "session_id" else c for c in cols)
                w(f"INSERT INTO {t} ({','.join(cols)}) SELECT {sel} FROM (VALUES {vals}) v({','.join(cols)}) "
                  f"WHERE NOT EXISTS (SELECT 1 FROM {t} WHERE session_id = {q(sid)});")
            total += len(rows)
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
    w(globals().get("EXTRA_SQL", ""))
    w(RECOMPUTE)
    w("COMMIT;")
    w(f"-- Tổng: {total} dòng")
    return "\n".join(out)


RECOMPUTE = r"""
-- ============================================================================
-- Tính lại bộ đếm dẫn xuất để số liệu hiển thị khớp dữ liệu thật
-- ============================================================================
-- Khoá học: số bài, thời lượng, học viên, đánh giá
UPDATE courses c SET
  total_lessons = s.n, total_duration_minutes = s.mins
FROM (SELECT se.course_id, count(l.id) n, coalesce(sum(l.duration_minutes), 0) mins
      FROM sections se JOIN lessons l ON l.section_id = se.id WHERE se.deleted_at IS NULL GROUP BY se.course_id) s
WHERE s.course_id = c.id AND c.slug IN (SELECT slug FROM courses WHERE total_lessons = 0 OR total_lessons IS NULL OR total_lessons <> s.n);
UPDATE courses c SET total_students = GREATEST(coalesce(c.total_students, 0), e.n)
FROM (SELECT course_id, count(*) n FROM enrollments WHERE deleted_at IS NULL GROUP BY course_id) e WHERE e.course_id = c.id;
UPDATE courses c SET average_rating = r.avg, total_reviews = r.n
FROM (SELECT course_id, round(avg(rating)::numeric, 2) avg, count(*) n FROM reviews WHERE deleted_at IS NULL GROUP BY course_id) r
WHERE r.course_id = c.id;
-- Enrollment: tổng bài theo khoá
UPDATE enrollments e SET total_lessons = c.total_lessons FROM courses c WHERE c.id = e.course_id AND e.total_lessons IS DISTINCT FROM c.total_lessons
  AND e.id IN (SELECT id FROM enrollments WHERE total_lessons = 0 OR total_lessons IS NULL);
-- Thảo luận: số trả lời, số upvote
UPDATE discussions d SET reply_count = x.n FROM (SELECT parent_id, count(*) n FROM discussions WHERE parent_id IS NOT NULL AND deleted_at IS NULL GROUP BY parent_id) x
WHERE x.parent_id = d.id;
UPDATE discussions d SET upvote_count = x.n FROM (SELECT discussion_id, count(*) FILTER (WHERE vote_type = 'upvote') - count(*) FILTER (WHERE vote_type = 'downvote') n
  FROM discussion_votes GROUP BY discussion_id) x WHERE x.discussion_id = d.id;
-- Nhóm: số thành viên
UPDATE groups g SET member_count = x.n FROM (SELECT group_id, count(*) n FROM group_members WHERE status = 'ACTIVE' AND deleted_at IS NULL GROUP BY group_id) x
WHERE x.group_id = g.id;
-- Hội thoại: tin cuối, số tin
UPDATE conversations c SET message_count = x.n, last_message_at = x.last_at, last_message_id = x.last_id
FROM (SELECT DISTINCT ON (conversation_id) conversation_id, count(*) OVER (PARTITION BY conversation_id) n, created_at last_at, id last_id
      FROM messages WHERE deleted_at IS NULL ORDER BY conversation_id, created_at DESC) x WHERE x.conversation_id = c.id;
-- Cuộc thi: số thí sinh
UPDATE contests c SET participant_count = x.n FROM (SELECT contest_id, count(*) n FROM contest_participants GROUP BY contest_id) x WHERE x.contest_id = c.id;
-- Voucher / coupon: lượt dùng
UPDATE vouchers v SET used_count = x.n FROM (SELECT voucher_id, count(*) n FROM voucher_logs WHERE action = 'used' GROUP BY voucher_id) x
WHERE x.voucher_id = v.id AND v.used_count < x.n;
UPDATE coupons c SET usage_count = x.n FROM (SELECT coupon_id, count(*) n FROM coupon_usages GROUP BY coupon_id) x WHERE x.coupon_id = c.id;
-- Bảng xếp hạng: xếp hạng lại toàn bộ theo kỳ
UPDATE leaderboard_entries le SET rank = x.rk FROM (
  SELECT id, rank() OVER (PARTITION BY period, period_type ORDER BY points DESC, lessons_completed DESC) rk FROM leaderboard_entries) x
WHERE x.id = le.id;
-- Lượt tải tài liệu không âm, rating trong khoảng
UPDATE courses SET average_rating = 0 WHERE average_rating IS NULL;
"""

if __name__ == "__main__":
    sys.stdout.write(emit())
    sys.stdout.write("\n")
    print(f"-- bảng: {len([t for t in TABLES if TABLES[t]])}", file=sys.stderr)
    for t, rows in TABLES.items():
        print(f"{t}: {len(rows)}", file=sys.stderr)
