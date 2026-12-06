package seeds

import (
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"
)

// SeedDemoScale nạp bộ dữ liệu demo quy mô lớn (~300 học viên, 25 giáo viên, 40 khoá học, ~2.000 ghi danh, ~1.500 đơn hàng,
// ~800 đánh giá, lớp học, bài tập, thảo luận, thông báo...) để DB dùng chung trông như một nền tảng đang chạy thật.
//
// Yêu cầu SeedAll + SeedDemoData đã chạy (cần vai hệ thống, danh mục, thẻ, huy hiệu, admin, 5 khoá demo).
//
// Idempotent: UUID suy ra từ khoá tự nhiên + INSERT ... ON CONFLICT DO NOTHING theo lô; chạy lại không thêm gì (bộ đếm in
// ra 0 dòng mới). Dữ liệu sinh bằng hạt ngẫu nhiên cố định và bám mốc 00:00 hôm nay, nên cấu trúc không đổi theo ngày chạy,
// chỉ thời gian trượt theo "hôm nay" (ngoại lệ duy nhất: bảng xếp hạng tuần/tháng thêm dòng cho kỳ mới).
// Tài khoản mới là @demo.com, dùng chung mật khẩu DemoPassword. DB đích ở xa nên mọi thứ ghi theo lô 500 dòng, mỗi phần
// một transaction, không có truy vấn từng dòng.
func (s *Seeder) SeedDemoScale() error {
	log.Println("=== Seeding scale demo data ===")
	started := time.Now()
	base, err := s.loadScaleBase()
	if err != nil {
		return err
	}
	now := demoToday()
	w := &scaleWorld{now: now, start: now.AddDate(0, 0, -scaleWindowDays), live: time.Now(), base: base}
	w.prepare()
	log.Printf("Scale seed generated in memory in %s\n", time.Since(started).Round(time.Millisecond))

	stats := scaleStats{}
	sections := []struct {
		name string
		run  func(*scaleTx) error
	}{
		{"identity", w.insertScaleIdentity},
		{"catalog", w.insertScaleCatalog},
		{"classes", w.insertScaleClassSection},
		{"commerce", w.insertScaleCommerce},
		{"learning", w.insertScaleLearning},
		{"community", w.insertScaleCommunity},
		{"engagement", w.insertScaleEngagement},
		{"finalize", w.finalizeScale},
	}
	for _, sec := range sections {
		t0 := time.Now()
		err := s.db.Transaction(func(tx *gorm.DB) error {
			return sec.run(&scaleTx{db: tx.Session(&gorm.Session{SkipDefaultTransaction: true}), stats: stats})
		})
		if err != nil {
			return fmt.Errorf("scale %s: %w", sec.name, err)
		}
		log.Printf("Scale section %-10s done in %s\n", sec.name, time.Since(t0).Round(time.Millisecond))
	}
	tables := make([]string, 0, len(stats))
	for name := range stats {
		tables = append(tables, name)
	}
	sort.Strings(tables)
	var added, updated int64
	for _, name := range tables {
		if strings.HasPrefix(name, "sync_") {
			updated += stats[name]
			log.Printf("  %-32s ~%d updated\n", name, stats[name])
			continue
		}
		added += stats[name]
		log.Printf("  %-32s +%d\n", name, stats[name])
	}
	// Lớp do seed scale vừa tạo cũng nhận bộ bài code về nhà. Idempotent theo (lớp, tiêu đề); lịch của mọi lớp demo
	// được tính lại theo hôm nay như ở SeedDemoData.
	if n, err := s.seedDemoCodeHomework(time.Now()); err != nil {
		return fmt.Errorf("scale code homework: %w", err)
	} else {
		log.Printf("  %-32s %d (idempotent)\n", "code homework assignments", n)
	}
	log.Printf("=== Scale demo data done: %d new rows, %d derived rows re-synced, in %s ===\n", added, updated, time.Since(started).Round(time.Millisecond))
	return nil
}

// prepare sinh toàn bộ dữ liệu trong bộ nhớ theo thứ tự phụ thuộc: người -> khoá -> kế hoạch mua -> lớp -> đơn -> tiến độ -> cộng đồng.
func (w *scaleWorld) prepare() {
	w.courses = append([]*scaleCourse{}, w.base.existing...)
	w.buildScalePeople()
	w.rels = w.buildScaleRelations()
	w.buildScaleOrgs()
	w.courseRows, w.curriculum = w.buildScaleCourses()
	w.buildScalePlan()
	w.classes = w.buildScaleClasses()
	w.sessions, w.attendance, w.lives = w.buildScaleSessions(w.classes)
	w.assigns = w.buildScaleAssignments(w.classes)
	w.buildScaleOrders()
	w.payouts = w.buildScalePayouts()
	w.buildScaleLearning()
	w.reviews = w.buildScaleReviews()
	w.engage = w.buildScaleEngagement(w.reviews)
	w.notices = w.buildScaleNotifications(w.engage, w.reviews)
	w.talk = w.buildScaleDiscussions()
	log.Printf("Scale plan: %d students, %d teachers, %d parents, %d courses, %d enrollments, %d orders, %d classes, %d reviews, %d discussions, %d notifications\n",
		len(w.students), len(w.teachers), len(w.parents), len(w.courseRows), len(w.plan.enrolls), len(w.orders.orders), len(w.classes), len(w.reviews.reviews), len(w.talk.posts), len(w.notices))
}

func (w *scaleWorld) insertScaleClassSection(t *scaleTx) error {
	for _, step := range []func(*scaleTx) error{
		func(t *scaleTx) error { return w.insertScaleClasses(t, w.classes) },
		w.insertScaleSessions,
		w.insertScaleAssignments,
	} {
		if err := step(t); err != nil {
			return err
		}
	}
	return nil
}

func (w *scaleWorld) insertScaleCommunity(t *scaleTx) error {
	if err := w.insertScaleReviews(t, w.reviews); err != nil {
		return err
	}
	if err := w.insertScaleDiscussions(t, w.talk); err != nil {
		return err
	}
	return scaleInsert(t, "wishlists", w.engage.wishlists)
}

func (w *scaleWorld) insertScaleEngagement(t *scaleTx) error {
	e := w.engage
	for _, step := range []func() error{
		func() error { return scaleInsert(t, "user_points", e.points) },
		func() error { return scaleInsert(t, "user_streaks", e.streaks) },
		func() error { return scaleInsert(t, "user_achievements", e.userAch) },
		func() error { return scaleInsert(t, "leaderboard_entries", e.board) },
		func() error { return scaleInsert(t, "notifications", w.notices) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// finalizeScale đồng bộ cột dẫn xuất của khoá học và thứ hạng bảng xếp hạng (tính cả dữ liệu demo cũ). Câu lệnh chỉ ghi
// dòng thật sự đổi nên chạy lại là no-op.
func (w *scaleWorld) finalizeScale(t *scaleTx) error {
	if err := scaleExec(t, "sync_courses_total_students", `UPDATE courses c SET total_students = s.n
		FROM (SELECT c2.id, (SELECT COUNT(*) FROM enrollments e WHERE e.course_id = c2.id AND e.deleted_at IS NULL) AS n FROM courses c2) s
		WHERE c.id = s.id AND c.total_students IS DISTINCT FROM s.n`); err != nil {
		return err
	}
	if err := scaleExec(t, "sync_courses_rating", `UPDATE courses c SET average_rating = s.avg, total_reviews = s.n
		FROM (SELECT c2.id, COALESCE(ROUND(AVG(r.rating)::numeric, 2), 0) AS avg, COUNT(r.id) AS n
		      FROM courses c2 LEFT JOIN reviews r ON r.course_id = c2.id AND r.deleted_at IS NULL GROUP BY c2.id) s
		WHERE c.id = s.id AND (c.average_rating IS DISTINCT FROM s.avg OR c.total_reviews IS DISTINCT FROM s.n)`); err != nil {
		return err
	}
	return scaleExec(t, "sync_leaderboard_rank", `UPDATE leaderboard_entries l SET rank = r.rn
		FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY period, period_type ORDER BY points DESC, user_id) AS rn FROM leaderboard_entries) r
		WHERE l.id = r.id AND l.rank IS DISTINCT FROM r.rn`)
}
