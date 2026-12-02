package service

// Test Postgres thật cho quyền xem bản ghi buổi live: ai được mở GET /livestream/:id/recordings (ViewableSession), thứ tự
// các đoạn ghi, danh sách buổi đã kết thúc cho phụ huynh và phân trang ổn định của danh sách buổi.

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type recordingAccessWorld struct {
	*liveRoomFixture
	ctx                                          context.Context
	other, linkedParent, unlinkedParent, pending uuid.UUID
	revoked                                      uuid.UUID
	read                                         *repository.ParentChildReadRepository
}

func newRecordingAccessWorld(t *testing.T) *recordingAccessWorld {
	t.Helper()
	f := newLiveRoomFixture(t)
	w := &recordingAccessWorld{liveRoomFixture: f, ctx: context.Background(), read: repository.NewParentChildReadRepository(f.db)}
	w.other = f.user("Học viên lớp khác")
	w.linkedParent = w.parentOf(f.student, model.ParentStudentStatusActive)
	w.unlinkedParent = f.user("Phụ huynh không liên kết")
	w.pending = w.parentOf(f.student, "pending")
	w.revoked = w.parentOf(f.student, "revoked")
	f.svc.SetParentRecordingViewer(w.read)
	return w
}

// parentOf tạo một phụ huynh có liên kết với học viên ở trạng thái cho trước.
func (w *recordingAccessWorld) parentOf(child uuid.UUID, status string) uuid.UUID {
	w.t.Helper()
	p := w.user("Phụ huynh " + status)
	mustCreate(w.t, w.db, &model.ParentStudentRelation{ParentUserID: p, StudentUserID: child, Status: status})
	return p
}

func (w *recordingAccessWorld) recording(sessionID uuid.UUID, startedAt time.Time, status model.LivestreamRecordingStatus) model.LivestreamRecording {
	w.t.Helper()
	rec := model.LivestreamRecording{LivestreamSessionID: sessionID, Status: status, FileKey: "recordings/" + uuid.NewString() + ".mp4",
		StartedBy: w.host, StartedAt: startedAt}
	mustCreate(w.t, w.db, &rec)
	return rec
}

func (w *recordingAccessWorld) canView(userID uuid.UUID, sessionID uuid.UUID) bool {
	w.t.Helper()
	_, err := w.svc.ViewableSession(w.ctx, userID, false, sessionID)
	if err != nil && !errors.Is(err, ErrNotSessionMember) && !errors.Is(err, ErrClassNotFound) && !errors.Is(err, ErrParticipantKicked) {
		w.t.Fatalf("lỗi không mong đợi: %v", err)
	}
	return err == nil
}

func TestRecordingAccessMatrixForEndedSession(t *testing.T) {
	w := newRecordingAccessWorld(t)
	ended := w.session(model.LivestreamStatusEnded, -2*time.Hour, 100, false)

	cases := []struct {
		name string
		user uuid.UUID
		want bool
	}{
		{"học viên của lớp", w.student, true},
		{"giáo viên lớp", w.teacher, true},
		{"host", w.host, true},
		{"học viên ngoài lớp", w.other, false},
		{"phụ huynh có liên kết active", w.linkedParent, true},
		{"phụ huynh không liên kết", w.unlinkedParent, false},
		{"phụ huynh liên kết đang chờ", w.pending, false},
		{"phụ huynh liên kết đã huỷ", w.revoked, false},
	}
	for _, c := range cases {
		if got := w.canView(c.user, ended.ID); got != c.want {
			t.Errorf("%s: xem bản ghi = %v, muốn %v", c.name, got, c.want)
		}
	}
}

func TestParentRecordingAccessIsReadOnlyAndLimitedToEndedSessions(t *testing.T) {
	w := newRecordingAccessWorld(t)
	ended := w.session(model.LivestreamStatusEnded, -2*time.Hour, 100, false)
	live := w.session(model.LivestreamStatusLive, -10*time.Minute, 100, false)
	scheduled := w.session(model.LivestreamStatusScheduled, 2*time.Hour, 100, false)

	for name, id := range map[string]uuid.UUID{"đang live": live.ID, "sắp diễn ra": scheduled.ID} {
		if w.canView(w.linkedParent, id) {
			t.Errorf("phụ huynh không được xem bản ghi của buổi %s", name)
		}
	}
	// Quyền xem bản ghi không mở chi tiết phòng, chat hay bảng trắng.
	if _, err := w.svc.GetByID(w.ctx, w.linkedParent, false, ended.ID); !errors.Is(err, ErrNotSessionMember) {
		t.Fatalf("phụ huynh đọc chi tiết phòng: muốn ErrNotSessionMember, nhận %v", err)
	}
	if err := w.svc.EnsureSessionMember(w.ctx, ended.ID, w.linkedParent); !errors.Is(err, ErrNotSessionMember) {
		t.Fatalf("phụ huynh vào chat/bảng trắng: muốn ErrNotSessionMember, nhận %v", err)
	}

	// Con rời lớp (dropped) thì phụ huynh mất quyền theo.
	if err := w.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", w.student, w.classID).
		Update("status", "dropped").Error; err != nil {
		t.Fatal(err)
	}
	if w.canView(w.linkedParent, ended.ID) {
		t.Fatal("con đã rời lớp, phụ huynh không được xem bản ghi nữa")
	}

	// Chưa nối luật phụ huynh thì đóng.
	w.svc.SetParentRecordingViewer(nil)
	if err := w.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", w.student, w.classID).
		Update("status", "active").Error; err != nil {
		t.Fatal(err)
	}
	if w.canView(w.linkedParent, ended.ID) {
		t.Fatal("chưa nối luật phụ huynh thì phụ huynh nhận 403 như cũ")
	}
}

func TestRecordingPartsListInRecordingOrder(t *testing.T) {
	w := newRecordingAccessWorld(t)
	ended := w.session(model.LivestreamStatusEnded, -2*time.Hour, 100, false)
	base := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	second := w.recording(ended.ID, base.Add(5*time.Minute), model.LivestreamRecordingStatus("completed"))
	first := w.recording(ended.ID, base, model.LivestreamRecordingStatus("completed"))

	recs, err := repository.NewLivestreamRecordingRepository(w.db).ListBySession(w.ctx, ended.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || recs[0].ID != first.ID || recs[1].ID != second.ID {
		t.Fatalf("muốn đoạn 1 rồi đoạn 2, nhận %+v", recs)
	}
}

func TestParentListsChildLiveSessionsWithRecordingFlag(t *testing.T) {
	w := newRecordingAccessWorld(t)
	older := w.session(model.LivestreamStatusEnded, -48*time.Hour, 100, false)
	newer := w.session(model.LivestreamStatusEnded, -2*time.Hour, 100, false)
	// Buổi quá giờ chưa bắt đầu: hiển thị "ended" như GET /livestream, và cổng bản ghi dùng cùng định nghĩa.
	missed := w.session(model.LivestreamStatusScheduled, -30*time.Hour, 100, false)
	upcoming := w.session(model.LivestreamStatusScheduled, 2*time.Hour, 100, false)
	now := time.Now()
	w.recording(newer.ID, now.Add(-2*time.Hour), model.LivestreamRecordingStatus("completed"))
	w.recording(older.ID, now.Add(-48*time.Hour), model.LivestreamRecordingStatus("failed"))

	// Lớp con không học: buổi của lớp đó không được lộ.
	otherClass := model.Class{Name: "Lớp khác " + uuid.NewString()[:8]}
	mustCreate(t, w.db, &otherClass)
	at := now.Add(-time.Hour)
	mustCreate(t, w.db, &model.LivestreamSession{Title: "Buổi lớp khác", HostID: w.host, ClassID: otherClass.ID,
		RoomName: uuid.NewString(), Status: model.LivestreamStatusEnded, ScheduledAt: &at})

	svc := NewParentChildService(repository.NewParentStudentRepository(w.db), w.read, repository.NewSubmissionRepository(w.db))
	out, err := svc.ListChildLiveSessions(w.ctx, w.linkedParent, w.student, []string{"ended"}, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if out.Total != 3 || len(out.Data) != 3 {
		t.Fatalf("muốn 3 buổi đã kết thúc (kể cả buổi quá giờ), nhận total=%d data=%+v", out.Total, out.Data)
	}
	if out.Data[0].ID != newer.ID || out.Data[1].ID != missed.ID || out.Data[2].ID != older.ID {
		t.Fatalf("muốn buổi mới nhất trước, nhận %+v", out.Data)
	}
	if !out.Data[0].HasRecording || out.Data[1].HasRecording || out.Data[2].HasRecording {
		t.Fatalf("has_recording chỉ tính bản ghi completed: %+v", out.Data)
	}
	for _, it := range out.Data {
		if it.Status != "ended" || it.ClassID != w.classID || it.ClassName == "" {
			t.Fatalf("thiếu/sai thông tin buổi: %+v", it)
		}
		// Danh sách status=ended và cổng quyền dùng chung một luật: mọi buổi trong danh sách đều mở được bản ghi.
		if !w.canView(w.linkedParent, it.ID) {
			t.Fatalf("buổi %s có trong danh sách nhưng phụ huynh không mở được bản ghi", it.ID)
		}
	}

	all, err := svc.ListChildLiveSessions(w.ctx, w.linkedParent, w.student, nil, 1, 20)
	if err != nil || all.Total != 4 || all.Data[0].ID != upcoming.ID || all.Data[0].Status != "scheduled" {
		t.Fatalf("không lọc status thì có cả buổi sắp diễn ra: %+v, %v", all, err)
	}
	page2, err := svc.ListChildLiveSessions(w.ctx, w.linkedParent, w.student, []string{"ended"}, 2, 1)
	if err != nil || page2.Total != 3 || len(page2.Data) != 1 || page2.Data[0].ID != missed.ID {
		t.Fatalf("trang 2 cỡ 1: %+v, %v", page2, err)
	}

	for _, p := range []uuid.UUID{w.unlinkedParent, w.pending, w.revoked} {
		_, err := svc.ListChildLiveSessions(w.ctx, p, w.student, nil, 1, 20)
		wantKnown(t, err, 403, childNotLinkedCode)
	}
}

func TestSessionListPagesAreStableWhenCreatedAtTies(t *testing.T) {
	w := newRecordingAccessWorld(t)
	same := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	want := map[uuid.UUID]bool{}
	for i := 0; i < 5; i++ {
		s := model.LivestreamSession{Title: "Buổi cùng giờ tạo", HostID: w.host, ClassID: w.classID, RoomName: uuid.NewString(),
			Status: model.LivestreamStatusEnded}
		s.CreatedAt = same
		mustCreate(t, w.db, &s)
		want[s.ID] = true
	}
	seen := map[uuid.UUID]bool{}
	for page := 1; page <= 5; page++ {
		out, err := w.svc.GetAll(w.ctx, w.student, false, page, 1, "ended", nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if out.Total != 5 || len(out.Data) != 1 {
			t.Fatalf("trang %d: total=%d len=%d", page, out.Total, len(out.Data))
		}
		seen[out.Data[0].ID] = true
	}
	if len(seen) != len(want) {
		t.Fatalf("5 trang cỡ 1 phải ra đủ 5 buổi khác nhau, nhận %d", len(seen))
	}
}

func TestParentRecordingAccessEdgeCases(t *testing.T) {
	w := newRecordingAccessWorld(t)
	svc := NewParentChildService(repository.NewParentStudentRepository(w.db), w.read, repository.NewSubmissionRepository(w.db))
	listed := func(p uuid.UUID, id uuid.UUID) bool {
		t.Helper()
		out, err := svc.ListChildLiveSessions(w.ctx, p, w.student, []string{"ended"}, 1, 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range out.Data {
			if it.ID == id {
				return true
			}
		}
		return false
	}
	setMembership := func(status string) {
		t.Helper()
		if err := w.db.Model(&model.StudentClass{}).Where("student_id = ? AND class_id = ?", w.student, w.classID).
			Update("status", status).Error; err != nil {
			t.Fatal(err)
		}
	}
	ended := w.session(model.LivestreamStatusEnded, -2*time.Hour, 100, false)

	t.Run("phụ huynh của một học viên khác không ở lớp", func(t *testing.T) {
		otherChild := w.user("Con nhà khác")
		p := w.parentOf(otherChild, model.ParentStudentStatusActive)
		if w.canView(p, ended.ID) {
			t.Fatal("liên kết active với con không học lớp này không cho xem bản ghi")
		}
	})

	t.Run("buổi đã huỷ", func(t *testing.T) {
		cancelled := w.session(model.LivestreamStatusCancelled, -5*time.Hour, 100, false)
		if w.canView(w.linkedParent, cancelled.ID) || listed(w.linkedParent, cancelled.ID) {
			t.Fatal("buổi đã huỷ không mở cho phụ huynh và không có trong danh sách ended")
		}
	})

	for _, status := range []string{"completed", "dropped"} {
		t.Run("con có trạng thái lớp "+status, func(t *testing.T) {
			setMembership(status)
			defer setMembership("active")
			if w.canView(w.linkedParent, ended.ID) || listed(w.linkedParent, ended.ID) {
				t.Fatalf("con %s lớp thì phụ huynh không xem được", status)
			}
		})
	}

	t.Run("con bị kick khỏi buổi", func(t *testing.T) {
		kicked := w.session(model.LivestreamStatusEnded, -4*time.Hour, 100, false)
		mustCreate(t, w.db, &model.Participant{SessionID: kicked.ID, UserID: w.student, IsKicked: true})
		if _, err := w.svc.ViewableSession(w.ctx, w.student, false, kicked.ID); !errors.Is(err, ErrParticipantKicked) {
			t.Fatalf("con bị kick: muốn ErrParticipantKicked, nhận %v", err)
		}
		if w.canView(w.linkedParent, kicked.ID) || listed(w.linkedParent, kicked.ID) {
			t.Fatal("con bị kick thì phụ huynh cũng không xem, và buổi không có trong danh sách")
		}
		if !w.canView(w.linkedParent, ended.ID) || !listed(w.linkedParent, ended.ID) {
			t.Fatal("buổi khác con không bị kick vẫn xem được")
		}
	})

	t.Run("page khổng lồ không tràn offset", func(t *testing.T) {
		out, err := svc.ListChildLiveSessions(w.ctx, w.linkedParent, w.student, nil, math.MaxInt, 100)
		if err != nil || len(out.Data) != 0 || out.Page != 100000 {
			t.Fatalf("muốn trang rỗng đã kẹp về 100000: %+v, %v", out, err)
		}
	})

	t.Run("lớp đã xoá mềm", func(t *testing.T) {
		if err := w.db.Delete(&model.Class{}, "id = ?", w.classID).Error; err != nil {
			t.Fatal(err)
		}
		if w.canView(w.linkedParent, ended.ID) || listed(w.linkedParent, ended.ID) {
			t.Fatal("lớp đã xoá thì phụ huynh không xem được")
		}
		if _, err := w.svc.ViewableSession(w.ctx, w.student, false, ended.ID); !errors.Is(err, ErrClassNotFound) {
			t.Fatalf("lớp đã xoá: muốn ErrClassNotFound (404), nhận %v", err)
		}
	})
}
