package seeds

// Dữ liệu demo nhất quán với luật "khoá tự học không có lớp": mọi lớp gắn khoá thuộc khoá cohort, và mọi học viên đang học một lớp gắn
// khoá đều còn ghi danh khoá đó. Chạy trọn SeedAll + SeedDemoData hai lần (lần sau đi nhánh "đã có", cũng là ca DB đã seed từ trước).
// Bỏ DeliveryMode của khoá demo hoặc bỏ hai ghi danh thêm trong demo_enrollments.go thì test ĐỎ.

import (
	"context"
	"testing"

	"study.com/v1/internal/database"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/testutil/pgtest"
)

func TestSeedDemoData_ClassesAreCohortAndMembersAreEnrolled(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	s := NewSeeder(db)
	for run := 1; run <= 2; run++ {
		if err := s.SeedAll(s2DataDir); err != nil {
			t.Fatalf("lần %d: SeedAll: %v", run, err)
		}
		if err := s.SeedDemoData(); err != nil {
			t.Fatalf("lần %d: SeedDemoData: %v", run, err)
		}
	}

	var notCohort []string
	if err := db.Raw(`SELECT DISTINCT co.slug FROM classes cl JOIN courses co ON co.id = cl.course_id
		WHERE cl.deleted_at IS NULL AND cl.status <> 'archived' AND co.delivery_mode <> 'cohort'`).Scan(&notCohort).Error; err != nil {
		t.Fatal(err)
	}
	if len(notCohort) > 0 {
		t.Errorf("khoá có lớp phải là cohort, nhưng đang là self_paced: %v", notCohort)
	}

	var orphans []struct{ Student, Class string }
	if err := db.Raw(`SELECT u.email AS student, cl.name AS class
		FROM student_classes sc JOIN classes cl ON cl.id = sc.class_id AND cl.deleted_at IS NULL
		JOIN users u ON u.id = sc.student_id
		WHERE sc.status = 'active' AND cl.course_id IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM enrollments e WHERE e.user_id = sc.student_id AND e.course_id = cl.course_id AND e.deleted_at IS NULL)`).
		Scan(&orphans).Error; err != nil {
		t.Fatal(err)
	}
	for _, o := range orphans {
		t.Errorf("%s học lớp %q nhưng không ghi danh khoá của lớp", o.Student, o.Class)
	}

	// Cùng quy tắc với lịch của học viên: lớp demo hiện trên thời khoá biểu của student1 (React, Flutter, Python) và student2 (React, Python).
	var student1, student2 model.User
	db.Where("email = ?", "student1@demo.com").First(&student1)
	db.Where("email = ?", "student2@demo.com").First(&student2)
	repo := repository.NewScheduleRepository(db)
	for _, c := range []struct {
		user model.User
		want int
	}{{student1, 3}, {student2, 2}} {
		var live int
		ids, err := repo.GetStudentClassIDs(context.Background(), c.user.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			var class model.Class
			db.First(&class, "id = ?", id)
			if class.CourseID != nil {
				live++
			}
		}
		if live != c.want {
			t.Errorf("%s thấy %d lớp gắn khoá trên lịch, muốn %d", c.user.Email, live, c.want)
		}
	}
}
