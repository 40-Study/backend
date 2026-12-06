package service

// Bài hẹn giờ (đã công bố, start_time ở tương lai), tầng service trên Postgres thật: danh sách của học viên (GetMine,
// GetByClass) không có đề/code mẫu trước giờ bắt đầu, nộp / chạy thử / chạy với input riêng trả ErrAssignmentNotStarted.
// Giáo viên vẫn thấy đủ và chạy thử được; bài đã tới giờ không bị chặn. Bỏ cổng requireStarted thì ĐỎ.

import (
	"context"
	"errors"
	"testing"
	"time"

	"study.com/v1/internal/config"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestAssignmentScheduled_HocVienChuaLamDuocTruocGioBatDau_Postgres(t *testing.T) {
	f := newS2Fixture(t)
	ctx := context.Background()
	teacher, student := f.user("sched-teacher"), f.user("sched-student")
	class := model.Class{Name: "QA hẹn giờ", Status: "active", CreatedBy: &teacher.ID}
	mustCreate(t, f.db, &class)
	mustCreate(t, f.db, &model.TeacherClass{TeacherID: teacher.ID, ClassID: class.ID, Role: "primary"})
	mustCreate(t, f.db, &model.StudentClass{StudentID: student.ID, ClassID: class.ID, Status: "active"})

	future, past := time.Now().Add(2*time.Hour), time.Now().Add(-time.Hour)
	mk := func(title string, start time.Time) model.Assignment {
		a := model.Assignment{ClassID: &class.ID, Type: "homework", Title: title, Description: "Đề " + title,
			Language: []string{"python"}, StarterCode: "print(0)", IsPublished: true, StartTime: &start}
		mustCreate(t, f.db, &a)
		mustCreate(t, f.db, &model.TestCase{AssignmentID: a.ID, Input: "1", ExpectedOutput: "1", DisplayOrder: 1})
		return a
	}
	scheduled, open := mk("hẹn giờ", future), mk("đang mở", past)

	classRepo := repository.NewClassRepository(f.db)
	assignmentSvc := NewAssignmentService(repository.NewAssignmentRepository(f.db), repository.NewTestCaseRepository(f.db),
		repository.NewSubmissionRepository(f.db), classRepo, nil)
	assignmentSvc.SetOrgAccess(NewClassOrgAccess(classRepo, repository.NewCourseRepository(f.db), nil))
	submissionSvc := NewSubmissionService(repository.NewSubmissionRepository(f.db), assignmentSvc,
		repository.NewTestCaseRepository(f.db), nil, &config.Config{})

	byTitle := func(list *dto.AssignmentListDTO) map[string]dto.AssignmentResponseDTO {
		out := map[string]dto.AssignmentResponseDTO{}
		for _, d := range list.Data {
			out[d.Title] = d
		}
		return out
	}
	mine, err := assignmentSvc.GetMine(ctx, student.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	classList, err := assignmentSvc.GetByClass(ctx, student.ID, false, class.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	for name, list := range map[string]*dto.AssignmentListDTO{"GetMine": mine, "GetByClass học viên": classList} {
		got := byTitle(list)
		if d, ok := got["hẹn giờ"]; !ok || d.Description != "" || d.StarterCode != "" || d.StartTime == nil {
			t.Errorf("%s: bài hẹn giờ phải có trong danh sách, có start_time, không có đề/code mẫu: %+v", name, d)
		}
		if d := got["đang mở"]; d.Description == "" || d.StarterCode == "" {
			t.Errorf("%s: bài đã tới giờ phải có đủ đề", name)
		}
	}
	teacherList, err := assignmentSvc.GetByClass(ctx, teacher.ID, false, class.ID, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if d := byTitle(teacherList)["hẹn giờ"]; d.Description == "" {
		t.Errorf("giáo viên phải thấy đủ đề bài hẹn giờ")
	}

	sid, tid := student.ID.String(), teacher.ID
	_, err = submissionSvc.Submit(ctx, false, dto.CreateSubmissionDTO{AssignmentID: scheduled.ID.String(), UserID: sid, Language: "python", Code: "print(1)"})
	if !errors.Is(err, ErrAssignmentNotStarted) {
		t.Errorf("nộp trước giờ: err=%v, muốn ErrAssignmentNotStarted", err)
	}
	_, err = submissionSvc.RunCode(ctx, student.ID, false, dto.RunCodeDTO{AssignmentID: scheduled.ID.String(), Language: "python", Code: "print(1)"})
	if !errors.Is(err, ErrAssignmentNotStarted) {
		t.Errorf("chạy thử trước giờ: err=%v, muốn ErrAssignmentNotStarted", err)
	}
	_, err = submissionSvc.RunCustomCode(ctx, student.ID, false, dto.RunCustomCodeDTO{AssignmentID: scheduled.ID.String(), Language: "python", Code: "print(1)", CustomInput: "1"})
	if !errors.Is(err, ErrAssignmentNotStarted) {
		t.Errorf("chạy input riêng trước giờ: err=%v, muốn ErrAssignmentNotStarted", err)
	}
	// Giáo viên thử bài hẹn giờ và học viên làm bài đã mở không bị cổng này chặn (máy chấm nil có thể trả lỗi khác).
	if _, err = submissionSvc.RunCode(ctx, tid, false, dto.RunCodeDTO{AssignmentID: scheduled.ID.String(), Language: "python", Code: "print(1)"}); errors.Is(err, ErrAssignmentNotStarted) {
		t.Errorf("giáo viên chạy thử bài hẹn giờ bị chặn")
	}
	if _, err = submissionSvc.RunCode(ctx, student.ID, false, dto.RunCodeDTO{AssignmentID: open.ID.String(), Language: "python", Code: "print(1)"}); errors.Is(err, ErrAssignmentNotStarted) {
		t.Errorf("học viên chạy thử bài đã mở bị chặn")
	}
}
