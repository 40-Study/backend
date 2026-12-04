package service

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

func row(class, date, start, end string, teacher, room *uuid.UUID) repository.OrgSessionRow {
	return repository.OrgSessionRow{SessionID: uuid.New(), ClassID: uuid.New(), ClassName: class, Date: date, StartTime: start, EndTime: end, TeacherID: teacher, RoomID: room}
}

func TestDetectOrgConflicts(t *testing.T) {
	teacher, room, other := uuid.New(), uuid.New(), uuid.New()
	cases := []struct {
		name string
		rows []repository.OrgSessionRow
		want []string
	}{
		{"không trùng giờ (kề nhau)", []repository.OrgSessionRow{row("A", "2027-03-01", "09:00", "10:00", &teacher, &room), row("B", "2027-03-01", "10:00", "11:00", &teacher, &room)}, nil},
		{"khác ngày", []repository.OrgSessionRow{row("A", "2027-03-01", "09:00", "10:00", &teacher, &room), row("B", "2027-03-02", "09:00", "10:00", &teacher, &room)}, nil},
		{"cùng phòng", []repository.OrgSessionRow{row("A", "2027-03-01", "09:00", "10:00", &teacher, &room), row("B", "2027-03-01", "09:30", "10:30", &other, &room)}, []string{dto.OrgConflictRoom}},
		{"cùng giảng viên", []repository.OrgSessionRow{row("A", "2027-03-01", "09:00", "10:00", &teacher, nil), row("B", "2027-03-01", "09:59", "10:30", &teacher, &room)}, []string{dto.OrgConflictTeacher}},
		{"cả hai", []repository.OrgSessionRow{row("A", "2027-03-01", "09:00", "11:00", &teacher, &room), row("B", "2027-03-01", "10:00", "10:30", &teacher, &room)}, []string{dto.OrgConflictTeacher, dto.OrgConflictRoom}},
		{"thiếu giảng viên và phòng thì không trùng", []repository.OrgSessionRow{row("A", "2027-03-01", "09:00", "10:00", nil, nil), row("B", "2027-03-01", "09:00", "10:00", nil, nil)}, nil},
		{"hai buổi lồng một buổi dài", []repository.OrgSessionRow{row("A", "2027-03-01", "08:00", "12:00", &teacher, nil), row("B", "2027-03-01", "09:00", "09:30", &other, nil), row("C", "2027-03-01", "10:00", "10:30", &teacher, nil)}, []string{dto.OrgConflictTeacher}},
	}
	for _, c := range cases {
		var got []string
		for _, p := range detectOrgConflicts(c.rows) {
			got = append(got, p.kind)
		}
		if len(got) != len(c.want) {
			t.Errorf("%s: %v, muốn %v", c.name, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: %v, muốn %v", c.name, got, c.want)
			}
		}
	}
}

type fakeRoomLookup struct{ ok bool }

func (f fakeRoomLookup) ActiveRoomInOrg(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	return f.ok, nil
}

func TestResolveRoomRef(t *testing.T) {
	ctx := context.Background()
	org, cur, next := uuid.New(), uuid.New(), uuid.New()
	str := func(s string) *string { return &s }

	if got, err := resolveRoomRef(ctx, nil, &org, &cur, nil); err != nil || got == nil || *got != cur {
		t.Errorf("raw nil phải giữ phòng hiện tại: %v %v", got, err)
	}
	if got, err := resolveRoomRef(ctx, nil, &org, &cur, str("")); err != nil || got != nil {
		t.Errorf("chuỗi rỗng phải bỏ phòng (kể cả khi chưa nối kiểm phòng): %v %v", got, err)
	}
	if _, err := resolveRoomRef(ctx, fakeRoomLookup{true}, &org, nil, str("không-phải-uuid")); err == nil {
		t.Error("uuid sai phải lỗi")
	}
	if _, err := resolveRoomRef(ctx, fakeRoomLookup{true}, nil, nil, str(next.String())); !errors.Is(err, ErrRoomNeedsOrgClass) {
		t.Errorf("lớp cá nhân: %v, muốn ErrRoomNeedsOrgClass", err)
	}
	if _, err := resolveRoomRef(ctx, nil, &org, nil, str(next.String())); !errors.Is(err, ErrRoomNotInOrg) {
		t.Errorf("chưa nối kiểm phòng phải thất bại đóng: %v", err)
	}
	if _, err := resolveRoomRef(ctx, fakeRoomLookup{false}, &org, nil, str(next.String())); !errors.Is(err, ErrRoomNotInOrg) {
		t.Errorf("phòng không thuộc tổ chức: %v", err)
	}
	if got, err := resolveRoomRef(ctx, fakeRoomLookup{true}, &org, &cur, str(next.String())); err != nil || got == nil || *got != next {
		t.Errorf("đổi sang phòng hợp lệ: %v %v", got, err)
	}
	// Đặt lại đúng phòng hiện tại không tra lại (phòng có thể đã ngừng hoạt động).
	if got, err := resolveRoomRef(ctx, fakeRoomLookup{false}, &org, &cur, str(cur.String())); err != nil || got == nil || *got != cur {
		t.Errorf("gửi lại phòng cũ: %v %v", got, err)
	}
}
