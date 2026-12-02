# -*- coding: utf-8 -*-
"""Đợt 2 của seed (exec trong gen_seed.py, dùng chung biến toàn cục).

Chạy SAU toàn bộ đợt 1 nên không làm xáo dữ liệu đợt 1 (cùng UUID, cùng nội dung): chỉ THÊM
- 16 khoá học mới (Java, .NET, Laravel, Kubernetes, Terraform, NoSQL, Flutter nâng cao, Tailwind, Data Engineering,
  Power BI, Computer Vision, QA/Automation, System Design, Tiếng Anh IT, Scratch, IoT),
- 140 học viên mới (hocvien61..200) mua khoá theo độ "hot", có tiến độ, quiz, đánh giá, điểm thưởng, BXH...,
- mô tả khoá học dạng markdown đầy đủ cho mọi khoá seed (UPDATE ở cuối file SQL).
"""

for t in K.TAGS_MORE:
    ins("tags", id=U("tag", t), created_at=ago(300), name=t, slug=t.lower())

_wave1 = len(K.COURSES)
for _i, _c in enumerate(K.COURSES_MORE):
    build_course(_wave1 + _i, _c)

PUBLISHED[:] = [s_ for s_, c_ in COURSE.items() if c_["status"] == "published"]
PAID[:] = [s_ for s_ in PUBLISHED if not COURSE[s_]["is_free"]]
_featured = {c_["slug"] for c_ in K.COURSES + K.COURSES_MORE if c_.get("featured")}
# độ "hot" để phân bố học viên không đều như thật: khoá nổi bật/miễn phí đông hơn
_weights = [(s_, 4 if s_ in _featured else (3 if COURSE[s_]["is_free"] else 1 + (sum(map(ord, s_)) % 3))) for s_ in PUBLISHED]


def _weighted_pick(n):
    pool_ = list(_weights)
    out = []
    for _ in range(min(n, len(pool_))):
        tot = sum(w for _, w in pool_)
        x = rnd.uniform(0, tot)
        for j, (sl, w) in enumerate(pool_):
            x -= w
            if x <= 0:
                out.append(sl)
                pool_.pop(j)
                break
    return out


_enroll_before = set(ENROLL)
NEW_STUDENTS = []
for i in range(61, 201):
    key = f"hv{i:02d}"
    email = f"hocvien{i:02d}@demo.com"
    created = rnd.randint(3, 360)
    age = rnd.choice([13, 15, 17, 18, 19, 20, 21, 22, 23, 25, 28, 32, 40])
    make_user(key, email, vn_name(i), "student", ["STUDENT"], created,
              dob=R(f"(current_date - interval '{age * 365 + rnd.randint(0, 300)} days')::date"),
              bio=rnd.choice([None, None, f"Sống tại {rnd.choice(CITIES)}, đang học để chuyển ngành IT.",
                              "Sinh viên CNTT, thích backend và cloud.", "Designer muốn học thêm code.", "Mục tiêu: lương nghìn đô trong 2 năm 💪"]))
    NEW_STUDENTS.append(key)
    u = USERS[key]
    ins("user_preferences", id=U("pref", key), user_id=u["id"], daily_study_goal_minutes=rnd.choice([15, 30, 45, 60]),
        weekly_lesson_goal=rnd.choice([3, 5, 7]), reminder_enabled=rnd.random() < 0.7, reminder_time=rnd.choice(["07:00", "12:30", "20:00", "21:30"]),
        timezone="Asia/Ho_Chi_Minh", language="vi", profile_visibility=rnd.choice(["public", "public", "public", "friends", "private"]),
        activity_status=rnd.choice(["everyone", "everyone", "friends", "nobody"]), leaderboard_display=rnd.choice(["name", "name", "name", "username", "anonymous"]),
        created_at=ago(created), updated_at=ago(rnd.randint(0, 30)))
    ins("notification_settings", id=U("ns", key), user_id=u["id"], email_course_updates=True, email_promotions=rnd.random() < 0.4,
        email_recommendations=rnd.random() < 0.6, push_course_updates=True, push_quiz_reminders=True, push_promotions=rnd.random() < 0.3,
        push_achievements=True, push_streak_reminders=rnd.random() < 0.8, created_at=ago(created), updated_at=ago(1))

    # mua/ghi danh khoá theo độ hot
    first = True
    for slug in _weighted_pick(rnd.choice([1, 2, 2, 3, 3, 4, 5, 6])):
        days = rnd.uniform(0.5, max(1, min(created, 240)))
        kind = rnd.choice(["done", "high", "mid", "mid", "low", "none"]) if days > 30 else rnd.choice(["mid", "low", "low", "none"])
        if COURSE[slug]["is_free"]:
            enroll(key, slug, days, kind)
            continue
        v = rnd.choice([None] * 7 + ["NEWBIE15", "BLACKFRIDAY40"])
        if (v == "NEWBIE15" and not first) or (v == "BLACKFRIDAY40" and days > 10):
            v = None
        new_order(key, [slug], "completed", days, voucher=v)
        enroll(key, slug, days - 0.01, kind)
        first = False
    if rnd.random() < 0.15:
        nots = [x for x in PAID if (key, x) not in ENROLL]
        st = rnd.choice(["pending", "cancelled", "expired", "processing"])
        new_order(key, [rnd.choice(nots)], st, rnd.randint(0, 2) if st in ("pending", "processing") else rnd.randint(3, 90))
    for slug in rnd.sample([x for x in PUBLISHED if (key, x) not in ENROLL], rnd.randint(0, 3)):
        ins("wishlists", id=U("wish", key, slug), created_at=ago(rnd.randint(1, 60)), user_id=u["id"], course_id=COURSE[slug]["id"])

# quiz, đánh giá, ghi chú cho các ghi danh mới (gồm cả học viên cũ ghi danh khoá đợt 2? không: chỉ ENROLL mới)
_new_enroll = [k_ for k_ in ENROLL if k_ not in _enroll_before]
for (s_, slug) in _new_enroll:
    e = ENROLL[(s_, slug)]
    c_ = COURSE[slug]
    for qz in c_["quizzes"]:
        li_ = next(i_ for i_, l_ in enumerate(c_["lessons"]) if l_["id"] == qz["lesson"])
        if li_ >= e["n_done"]:
            continue
        atid = U("qa", s_, qz["id"], 0)
        when = max(0.05, e["days"] * 0.5)
        ok_n = 0
        rows_ = []
        for (qid, aids, cor) in qz["qs"]:
            ok = rnd.random() < 0.72
            ok_n += ok
            rows_.append((qid, cor if ok else rnd.choice([x for x in aids if x != cor]), ok))
        pct = round(100 * ok_n / len(qz["qs"]), 2)
        ins("quiz_attempts", id=atid, created_at=ago(when), user_id=uid(s_), quiz_id=qz["id"], mode="official", score=ok_n, total_points=len(qz["qs"]),
            percentage=pct, is_passed=pct >= 70, time_spent_seconds=rnd.randint(90, 520), started_at=ago(when + 0.005), completed_at=ago(when))
        for (qid, pick, ok) in rows_:
            ins("quiz_attempt_answers", id=U("qaa", atid, qid), created_at=ago(when), attempt_id=atid, question_id=qid,
                selected_answer_ids=Arr([pick], "uuid"), is_correct=ok, points_earned=1 if ok else 0)
    ratio = e["n_done"] / max(1, len(c_["lessons"]))
    if ratio >= 0.25 and rnd.random() < 0.7:
        r_ = rnd.random()
        rating = 5 if r_ < 0.58 else 4 if r_ < 0.86 else 3 if r_ < 0.95 else rnd.choice([1, 2])
        txt = rnd.choice(K.REVIEW_GOOD if rating >= 4 else K.REVIEW_MID if rating == 3 else K.REVIEW_BAD)
        rid = ins("reviews", id=U("review", s_, slug), created_at=ago(e["days"] * 0.3), updated_at=ago(e["days"] * 0.3), user_id=uid(s_),
                  course_id=c_["id"], rating=rating, comment=txt if rnd.random() < 0.85 else None)
        for voter in rnd.sample(NEW_STUDENTS, rnd.randint(0, 5)):
            if voter != s_:
                ins("review_reactions", id=U("rr", rid, voter), created_at=ago(e["days"] * 0.2), review_id=rid, user_id=uid(voter),
                    reaction_type="helpful" if rating >= 3 or rnd.random() < 0.5 else "not_helpful")
    if e["n_done"] >= 2 and rnd.random() < 0.25:
        l_ = c_["lessons"][rnd.randint(0, e["n_done"] - 1)]
        ins("user_notes", id=U("note", s_, slug), created_at=ago(e["days"] * 0.4), updated_at=ago(e["days"] * 0.3), user_id=uid(s_), lesson_id=l_["id"],
            course_id=c_["id"], timestamp_seconds=rnd.randint(30, l_["dur"] * 60 - 10),
            content=rnd.choice(["Ôn lại phần này trước khi làm quiz.", "Ví dụ hay, áp dụng cho dự án công ty.", "Chưa hiểu, hỏi giảng viên ở phần thảo luận."]),
            is_bookmarked=rnd.random() < 0.4)

# thảo luận cho khoá đợt 2
for slug in [c_["slug"] for c_ in K.COURSES_MORE if c_["status"] == "published"]:
    c_ = COURSE[slug]
    learners = [s_ for (s_, sl) in ENROLL if sl == slug]
    if len(learners) < 2:
        continue
    for k_, (title, body, replies) in enumerate(rnd.sample(K.QUESTION_THREADS, 2)):
        l_ = c_["lessons"][(k_ * 3 + 1) % len(c_["lessons"])]
        did = U("disc", slug, k_)
        d_ = rnd.randint(1, 60)
        ins("discussions", id=did, created_at=ago(d_), updated_at=ago(max(0, d_ - 1)), user_id=uid(rnd.choice(learners)), lesson_id=l_["id"], content=body,
            title=title, category="qna", slug=f"{slug[:30]}-{U('ds', slug, k_)[:6]}", video_timestamp_seconds=rnd.randint(30, 600), upvote_count=0,
            reply_count=0, is_pinned=False, is_instructor_answer=False, is_hidden=False)
        for ri, rtext in enumerate(replies):
            is_ins = ri == 0
            ins("discussions", id=U("disc", slug, k_, ri), created_at=ago(max(0, d_ - ri - 1)), updated_at=ago(max(0, d_ - ri - 1)),
                user_id=uid(c_["instructor"] if is_ins else rnd.choice(learners)), lesson_id=l_["id"], parent_id=did, content=rtext, upvote_count=0,
                reply_count=0, is_pinned=False, is_instructor_answer=is_ins, is_hidden=False)
        for v_ in rnd.sample(learners, min(len(learners), rnd.randint(1, 8))):
            ins("discussion_votes", id=U("dv", did, v_), created_at=ago(max(0, d_ - 1)), user_id=uid(v_), discussion_id=did, vote_type="upvote")

# bạn bè, điểm thưởng, chuỗi ngày, BXH, ví, thông báo cho học viên mới
for s_ in NEW_STUDENTS:
    for t_ in rnd.sample(NEW_STUDENTS + STUDENTS, rnd.randint(0, 4)):
        if t_ == s_:
            continue
        pk = tuple(sorted([s_, t_]))
        st = wchoice([("ACCEPTED", 75), ("PENDING", 20), ("DECLINED", 5)])
        d_ = rnd.randint(1, 120)
        ins("friendships", id=U("fr", *pk), created_at=ago(d_), updated_at=ago(max(0, d_ - 1)), requester_id=uid(s_), addressee_id=uid(t_), status=st,
            requested_at=ago(d_), responded_at=ago(max(0, d_ - 1)) if st != "PENDING" else None)
    mine = [(sl, e) for (st_, sl), e in ENROLL.items() if st_ == s_]
    lessons_done = sum(e["n_done"] for _, e in mine)
    courses_done = sum(1 for _, e in mine if e["kind"] == "done")
    streak = rnd.choice([0, 0, 0, 1, 2, 3, 4, 6, 8, 11, 14, 20, 33])
    hist = [("first_login", 20, "Đăng nhập lần đầu", USERS[s_]["created"])]
    hist += [("lesson_complete", 10, "Hoàn thành bài học", rnd.uniform(0.2, 200)) for _ in range(min(lessons_done, 20))]
    hist += [("quiz_pass", 20, "Vượt qua bài quiz", rnd.uniform(0.5, 150)) for _ in range(min(courses_done * 2, 6))]
    hist += [("course_complete", 100, "Hoàn thành khoá học", rnd.uniform(1, 90)) for _ in range(courses_done)]
    hist += [("daily_checkin", 5, "Điểm danh hằng ngày", i_ + 0.3) for i_ in range(min(streak, 30))]
    if rnd.random() < 0.3:
        hist.append(("review_write", 15, "Viết đánh giá khoá học", rnd.uniform(1, 60)))
    hist.sort(key=lambda x: -x[3])
    total = sum(p_ for _, p_, _, _ in hist)
    ins("user_points", id=U("upts", s_), created_at=ago(USERS[s_]["created"]), updated_at=ago(0.2), user_id=uid(s_), total_points=total,
        current_points=total, lifetime_points=total, level=1 + total // 500, level_progress=int(100 * (total % 500) / 500))
    bal = 0
    for i_, (typ, p_, desc, d_) in enumerate(hist):
        bal += p_
        ins("point_transactions", id=U("ptx", s_, i_), created_at=ago(d_), user_id=uid(s_), points=p_, type=typ, description=desc, balance=bal)
    for i_ in range(min(streak, 33)):
        ins("daily_checkins", id=U("chk", s_, i_), created_at=at_local(-i_, "07:30"), user_id=uid(s_), checkin_date=day(-i_), streak_count=streak - i_,
            points_earned=5, bonus_earned=50 if (streak - i_) % 7 == 0 and streak - i_ > 0 else 0)
    ins("user_streaks", id=U("strk", s_), created_at=ago(USERS[s_]["created"]), updated_at=ago(0.3), user_id=uid(s_), current_streak=streak,
        longest_streak=max(streak, rnd.choice([2, 5, 7, 12, 20])), last_checkin_date=day(0) if streak else day(-rnd.randint(2, 30)),
        total_checkins=streak + rnd.randint(0, 40), freeze_count=rnd.choice([0, 0, 1]))
    for a_, cond in [("buoc-chan-dau-tien", lessons_done >= 1), ("hoc-vien-cham-chi", lessons_done >= 20), ("hoan-thanh-khoa-dau-tien", courses_done >= 1),
                     ("chuoi-7-ngay", streak >= 7), ("chuoi-30-ngay", streak >= 30)]:
        if cond:
            ins("user_achievements", id=U("uach", s_, a_), created_at=ago(rnd.uniform(1, 60)), user_id=uid(s_), achievement_id=ACH(a_),
                earned_at=ago(rnd.uniform(1, 60)), progress=100)
    wk = rnd.randint(0, 200) if streak else rnd.randint(0, 20)
    for ptype, period, pts in [("weekly", R("to_char(now(), 'IYYY-\"W\"IW')"), min(total, wk)),
                               ("monthly", R("to_char(now(), 'YYYY-MM')"), min(total, wk + rnd.randint(0, 400))), ("all_time", "all_time", total)]:
        ins("leaderboard_entries", id=U("lb", s_, ptype), created_at=ago(0.5), user_id=uid(s_), period=period, period_type=ptype, points=pts, rank=0,
            lessons_completed=min(lessons_done, pts // 10), quizzes_completed=rnd.randint(0, 6), study_minutes=rnd.randint(0, 3000))
    wid = U("wallet", s_)
    coins = 5 * rnd.randint(1, 10) + 2 * min(lessons_done, 15)
    ins("user_coin_wallets", id=wid, created_at=ago(USERS[s_]["created"]), updated_at=ago(0.2), user_id=uid(s_), balance=coins, total_earned=coins, total_spent=0)
    ins("coin_transactions", id=U("ctx", s_, 0), created_at=ago(1), wallet_id=wid, user_id=uid(s_), type="EARN_DAILY_LOGIN", amount=coins,
        balance_after=coins, description="Thưởng đăng nhập và hoàn thành bài học", metadata={})
    for k_, (typ, title, content, rtype) in enumerate(rnd.sample(NOTI_TPL, rnd.randint(2, 6))):
        d_ = rnd.uniform(0, 25)
        read = d_ > 2 and rnd.random() < 0.7
        ins("notifications", id=U("noti", s_, k_), created_at=ago(d_), user_id=uid(s_), title=title, content=content, notification_type=typ,
            reference_type=rtype, is_read=read, read_at=ago(d_ - 0.1) if read else None, data={"source": "seed"})

# lịch sử điểm cho học viên đợt 1 (đợt 1 đã sinh nhưng trước đây phải bỏ qua do FK) — các dòng ptx đã nằm trong TABLES.

# ---------------------------------------------------------------------------
# Mô tả khoá học đầy đủ (markdown) cho mọi khoá seed
# ---------------------------------------------------------------------------
_LEVEL_VI = {"beginner": "Cơ bản", "intermediate": "Trung cấp", "advanced": "Nâng cao", "all_levels": "Mọi trình độ"}
_DESC_UPDATES = []
for c_ in K.COURSES + K.COURSES_MORE:
    info = COURSE[c_["slug"]]
    n_lessons = len(info["lessons"])
    mins = sum(l_["dur"] for l_ in info["lessons"])
    parts = [c_["short"], "",
             f"**Trình độ:** {_LEVEL_VI[c_['level']]} · **{len(c_['sections'])} chương, {n_lessons} bài học** · khoảng **{mins // 60} giờ {mins % 60} phút** video"
             + (" · có bài tập lập trình chấm tự động" if c_["code"] else "") + " · chứng chỉ khi hoàn thành", "",
             "## Bạn sẽ học được", *[f"- {o}" for o in c_["objectives"]], "",
             "## Nội dung khoá học"]
    for si_, (stitle, lessons) in enumerate(c_["sections"]):
        parts.append(f"**Chương {si_ + 1}: {stitle}** — " + ", ".join(lessons))
    parts += ["", "## Dành cho ai", *[f"- {a_}" for a_ in c_["audience"]], "", "## Yêu cầu", *[f"- {r_}" for r_ in c_["requirements"]], "",
              "## Hình thức học",
              "- Học video theo tiến độ riêng, xem lại không giới hạn",
              "- Quiz cuối mỗi chương có giải thích đáp án",
              "- Hỏi đáp trực tiếp với giảng viên trong phần thảo luận của từng bài",
              "- Có thể đăng ký lớp học trực tiếp/livestream đi kèm (nếu khoá đang mở lớp)"]
    _DESC_UPDATES.append((info["id"], "\n".join(parts)))

EXTRA_SQL = "\n-- Mô tả khoá học đầy đủ\n" + "\n".join(
    f"UPDATE courses SET description = {q(d_)} WHERE id = {q(cid_)} AND description IS DISTINCT FROM {q(d_)};" for cid_, d_ in _DESC_UPDATES) + "\n" + "-- Tên chương không kèm tiền tố \"Chương N:\" (giao diện tự đánh số phần)\n" + "\n".join(
    f"UPDATE sections SET title = regexp_replace(title, '^Chương [0-9]+: ', '') WHERE course_id = {q(COURSE[c_['slug']]['id'])} AND title ~ '^Chương [0-9]+: ';"
    for c_ in K.COURSES + K.COURSES_MORE) + "\n"
