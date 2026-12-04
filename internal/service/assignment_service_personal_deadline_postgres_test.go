package service

// Danh sách bài tập của học viên trả hạn hiệu lực của chính họ: gia hạn riêng đã duyệt muộn hơn end_time thay end_time ở
// effective_end_time; học viên khác trong lớp vẫn thấy hạn chung. Postgres thật, schema tạm riêng.

import (
	"context"
	"testing"
	"time"

	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

func TestAssignmentList_PersonalDeadlineFromApprovedExtension(t *testing.T) {
	e := newManageEnv(t)
	e.assignments.SetExtensionLookup(e.svc)
	ctx := context.Background()
	end := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	a := e.assignment(t, model.Assignment{IsPublished: true, EndTime: tptr(end)}, twoTests()...)
	noDeadline := e.assignment(t, model.Assignment{IsPublished: true}, twoTests()...)

	until := end.Add(48 * time.Hour)
	er, err := e.svc.CreateExtensionRequest(ctx, a.ID, e.s1.ID, dto.CreateExtensionRequestDTO{Reason: "ốm", RequestedUntil: until.Format(time.RFC3339)})
	if err != nil {
		t.Fatal(err)
	}
	find := func(list *dto.AssignmentListDTO, id string) dto.AssignmentResponseDTO {
		t.Helper()
		for _, d := range list.Data {
			if d.ID.String() == id {
				return d
			}
		}
		t.Fatalf("không thấy bài %s trong danh sách", id)
		return dto.AssignmentResponseDTO{}
	}
	listFor := func(u model.User) *dto.AssignmentListDTO {
		t.Helper()
		list, err := e.assignments.GetByClass(ctx, u.ID, false, e.class.ID, 1, 50)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}

	// Yêu cầu còn chờ duyệt: chưa có hạn riêng.
	if d := find(listFor(e.s1), a.ID.String()); d.HasExtension || d.EffectiveEndTime == nil || *d.EffectiveEndTime != *d.EndTime {
		t.Fatalf("yêu cầu chưa duyệt không được đổi hạn: %+v", d)
	}

	if _, err := e.svc.DecideExtensionRequest(ctx, er.ID, e.owner.ID, false, true, dto.DecideExtensionRequestDTO{}); err != nil {
		t.Fatal(err)
	}
	mine := find(listFor(e.s1), a.ID.String())
	if !mine.HasExtension || mine.ExtensionUntil == nil || mine.EffectiveEndTime == nil ||
		*mine.EffectiveEndTime != until.Format(time.RFC3339) || *mine.ExtensionUntil != until.Format(time.RFC3339) {
		t.Fatalf("học viên được duyệt phải thấy hạn riêng %s: %+v", until.Format(time.RFC3339), mine)
	}
	if mine.EndTime == nil || *mine.EndTime != end.Format(time.RFC3339) {
		t.Fatalf("end_time chung phải giữ nguyên: %v", mine.EndTime)
	}
	// Bạn cùng lớp không có gia hạn: vẫn hạn chung.
	if d := find(listFor(e.s2), a.ID.String()); d.HasExtension || d.ExtensionUntil != nil || *d.EffectiveEndTime != end.Format(time.RFC3339) {
		t.Fatalf("học viên khác lớp không được hưởng hạn riêng: %+v", d)
	}
	// Bài không hạn nộp: không có hạn hiệu lực.
	if d := find(listFor(e.s1), noDeadline.ID.String()); d.HasExtension || d.EffectiveEndTime != nil {
		t.Fatalf("bài không hạn: %+v", d)
	}
}
