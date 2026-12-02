package service

// Phiên của lớp đã xoá mềm: học viên (GET /livestream) và phụ huynh (GET /parent/children/:id/live-sessions) không còn
// thấy, cùng luật với thời khoá biểu; chủ buổi, giảng viên của lớp và instructor của khoá vẫn thấy (Postgres thật).

import (
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestLivestreamListHidesDeletedClassFromStudentsAndParents_Postgres(t *testing.T) {
	w := newRecordingAccessWorld(t)
	s := w.session(model.LivestreamStatusScheduled, 0, 100, false)

	listedFor := func(userID uuid.UUID) bool {
		t.Helper()
		list, err := w.svc.GetAll(w.ctx, userID, false, 1, 100, "", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range list.Data {
			if it.ID == s.ID {
				return true
			}
		}
		return false
	}
	parents := NewParentChildService(repository.NewParentStudentRepository(w.db), w.read, repository.NewSubmissionRepository(w.db))
	parentSees := func() bool {
		t.Helper()
		out, err := parents.ListChildLiveSessions(w.ctx, w.linkedParent, w.student, nil, 1, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range out.Data {
			if it.ID == s.ID {
				return true
			}
		}
		return false
	}

	viewers := map[string]uuid.UUID{"chủ buổi": w.host, "giảng viên lớp": w.teacher, "instructor khoá": w.instructor, "học viên": w.student}
	for name, id := range viewers {
		if !listedFor(id) {
			t.Fatalf("%s phải thấy phiên khi lớp còn", name)
		}
	}
	if !parentSees() {
		t.Fatal("phụ huynh phải thấy phiên khi lớp còn")
	}

	if err := w.db.Delete(&model.Class{}, "id = ?", w.classID).Error; err != nil {
		t.Fatal(err)
	}
	if listedFor(w.student) {
		t.Fatal("học viên không được thấy phiên của lớp đã xoá")
	}
	if parentSees() {
		t.Fatal("phụ huynh không được thấy phiên của lớp đã xoá")
	}
	for _, name := range []string{"chủ buổi", "giảng viên lớp", "instructor khoá"} {
		if !listedFor(viewers[name]) {
			t.Fatalf("%s vẫn phải thấy phiên của lớp đã xoá", name)
		}
	}
}
