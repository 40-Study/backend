package seeds

// Seed buổi dạy thay (demo_substitute_session.go) trên Postgres thật, schema tạm: teacher2 có đúng MỘT buổi sắp tới dạy thay cho lớp
// của teacher1, chạy lại seed không đổi buổi, không trùng giờ với buổi teacher2 đang dạy, và /me/timetable của teacher2 hiện buổi đó
// với teacher_role = substitute. Bỏ lời gọi seedDemoSubstituteSession khỏi SeedDemoClasses thì test ĐỎ.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/database"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
	"study.com/v1/internal/testutil/pgtest"
)

func TestSeedDemoClasses_SubstituteSession_Postgres_OneStableSessionForTeacher2(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	s := NewSeeder(db)
	ctx := context.Background()

	users := map[string]model.User{}
	for _, email := range []string{"teacher1@demo.com", "teacher2@demo.com", "student1@demo.com", "student2@demo.com"} {
		u := model.User{Email: email, PasswordHash: "x", UserName: "qa-seed-" + uuid.NewString()[:8]}
		if err := db.Create(&u).Error; err != nil {
			t.Fatalf("tạo user %s: %v", email, err)
		}
		users[email] = u
	}
	courses := seedDemoCoursesOnce(t, s, users)
	teacher1, teacher2 := users["teacher1@demo.com"], users["teacher2@demo.com"]

	// Lớp do người dùng/QA tự tạo (không thuộc spec demo) mà teacher1 dạy, có buổi ngay ngày mai: seed không được đụng vào.
	foreign := model.Class{Name: "QA tự tạo " + uuid.NewString()[:6], Status: "active"}
	if err := db.Create(&foreign).Error; err != nil {
		t.Fatal(err)
	}
	foreignSession := model.ClassSession{ClassID: foreign.ID, SessionNumber: 1, Date: demoToday().AddDate(0, 0, 1), StartTime: "05:00", EndTime: "06:00", Status: model.SessionScheduled}
	if err := db.Create(&foreignSession).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.TeacherClass{TeacherID: teacher1.ID, ClassID: foreign.ID, Role: "primary"}).Error; err != nil {
		t.Fatal(err)
	}

	var pickedID uuid.UUID
	for run := 1; run <= 2; run++ {
		if err := s.SeedDemoClasses(users, courses); err != nil {
			t.Fatalf("lần %d: SeedDemoClasses: %v", run, err)
		}
		var subs []model.ClassSession
		if err := db.Where("substitute_teacher_id = ?", teacher2.ID).Find(&subs).Error; err != nil || len(subs) != 1 {
			t.Fatalf("lần %d: teacher2 dạy thay %d buổi (err %v), muốn đúng 1", run, len(subs), err)
		}
		sess := subs[0]
		if sess.ClassID == foreign.ID {
			t.Fatal("seed đụng vào buổi của lớp không thuộc spec demo")
		}
		if run == 1 {
			pickedID = sess.ID
		} else if sess.ID != pickedID {
			t.Fatalf("chạy lại seed đổi buổi dạy thay: %v -> %v", pickedID, sess.ID)
		}
		if !sess.Date.After(demoToday()) || sess.Status != model.SessionScheduled {
			t.Errorf("buổi dạy thay phải từ ngày mai và chưa huỷ/hoàn tất: ngày %s, trạng thái %s", sess.Date.Format("2006-01-02"), sess.Status)
		}
		if ok, err := repository.NewClassRepository(db).TeacherClassExists(ctx, sess.ClassID, teacher1.ID); err != nil || !ok {
			t.Errorf("lớp của buổi dạy thay phải do teacher1 dạy (ok=%v err=%v)", ok, err)
		}
		if ok, _ := repository.NewClassRepository(db).TeacherClassExists(ctx, sess.ClassID, teacher2.ID); ok {
			t.Error("teacher2 không được là giảng viên của lớp dạy thay: đó là buổi dạy thay thật")
		}
		// Không trùng giờ với buổi nào teacher2 đang dạy.
		var clash int64
		db.Raw(`SELECT count(*) FROM class_sessions o JOIN teacher_classes tc ON tc.class_id = o.class_id AND tc.teacher_id = ?
			WHERE o.date = ?::date AND o.status <> 'cancelled' AND o.start_time < ?::time AND o.end_time > ?::time`,
			teacher2.ID, sess.Date.Format("2006-01-02"), string(sess.EndTime), string(sess.StartTime)).Scan(&clash)
		if clash != 0 {
			t.Errorf("buổi dạy thay trùng giờ với %d buổi teacher2 đang dạy", clash)
		}
	}

	scheduleSvc := service.NewScheduleService(repository.NewScheduleRepository(db), repository.NewClassRepository(db), repository.NewCourseRepository(db), nil, nil)
	today := demoToday()
	tt, err := scheduleSvc.GetMyTimetableWithSessions(ctx, teacher2.ID, "TEACHER", today, today.Add(30*24*time.Hour), dto.TimetableOrgFilter{})
	if err != nil {
		t.Fatal(err)
	}
	substitutes := 0
	for _, en := range tt.Entries {
		if en.TeacherRole == "substitute" {
			substitutes++
			if en.SessionID == nil || *en.SessionID != pickedID {
				t.Errorf("mục substitute trỏ buổi %v, muốn %v", en.SessionID, pickedID)
			}
		}
	}
	if substitutes != 1 {
		t.Fatalf("thời khoá biểu của teacher2 có %d mục substitute, muốn 1", substitutes)
	}
}
