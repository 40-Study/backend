package service

// Đồng giảng viên (teacher_classes, kể cả vai assistant) là người điều hành phòng như host: khoá/mở bảng, tắt mic học
// sinh, duyệt/thu chia sẻ màn hình đều đi qua cùng một cổng quyền, và Join báo can_manage + gắn thuộc tính "manager"
// vào token để web hiện công cụ quản lý cho họ.

import (
	"context"
	"reflect"
	"testing"

	"github.com/google/uuid"
	"github.com/livekit/protocol/auth"
	livekit "github.com/livekit/protocol/livekit"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// fakeClassRepoCoTeacher: chỉ actorID là giảng viên của lớp, người khác (học sinh được duyệt/tắt mic) thì không.
type fakeClassRepoCoTeacher struct {
	fakeClassRepoJoin
	teacherID uuid.UUID
}

func (f *fakeClassRepoCoTeacher) TeacherClassExists(ctx context.Context, classID, teacherID uuid.UUID) (bool, error) {
	return f.isTeacher && teacherID == f.teacherID, nil
}

// coTeacherFixture: phiên của host khác, người gọi là đồng giảng viên của lớp (không phải host).
func coTeacherFixture(livekitSvc *fakeLivekitSvcJoin, isTeacher bool) (svc *LivestreamService, actorID, sessionID, targetID uuid.UUID) {
	sessionID, targetID, actorID = uuid.New(), uuid.New(), uuid.New()
	session := &model.LivestreamSession{
		BaseModel: model.BaseModel{ID: sessionID},
		HostID:    uuid.New(),
		ClassID:   uuid.New(),
		RoomName:  "room-co-teacher",
		Settings:  model.LivestreamSettings{IsScreenShareEnabled: true},
	}
	classRepo := &fakeClassRepoCoTeacher{
		fakeClassRepoJoin: fakeClassRepoJoin{class: &model.Class{BaseModel: model.BaseModel{ID: session.ClassID}}, isTeacher: isTeacher, isStudent: true},
		teacherID:         actorID,
	}
	participantRepo := &fakeParticipantRepoJoin{existing: &model.Participant{BaseModel: model.BaseModel{ID: uuid.New()}, SessionID: sessionID, UserID: targetID, IsActive: true}}
	svc = newLivestreamServiceForJoin(classRepo, &fakeCourseRepoJoin{}, &fakeLivestreamRepoJoin{session: session}, participantRepo, livekitSvc)
	return
}

// fakeLivekitCoTeacher ghi lại nguồn track bị tắt (MutePublishedTracks) trên nền fake có UpdateParticipant.
type fakeLivekitCoTeacher struct {
	fakeLivekitSvcJoin
	mutedSources []livekit.TrackSource
}

func (f *fakeLivekitCoTeacher) MutePublishedTracks(_ context.Context, _, _ string, source livekit.TrackSource) error {
	f.mutedSources = append(f.mutedSources, source)
	return nil
}

func TestMuteParticipant_DongGiangVien_TatMicVaCamHocSinh(t *testing.T) {
	lk := &fakeLivekitCoTeacher{}
	svc, actorID, sessionID, targetID := coTeacherFixture(&lk.fakeLivekitSvcJoin, true)
	svc.livekitSvc = lk

	for _, source := range []string{"microphone", "camera"} {
		if err := svc.MuteParticipant(context.Background(), actorID, false, sessionID, targetID, source); err != nil {
			t.Fatalf("dong giang vien tat %s: err = %v, muon nil", source, err)
		}
	}
	if want := []livekit.TrackSource{livekit.TrackSource_MICROPHONE, livekit.TrackSource_CAMERA}; !reflect.DeepEqual(lk.mutedSources, want) {
		t.Errorf("nguon bi tat = %v, muon %v", lk.mutedSources, want)
	}
}

func TestMuteParticipant_HocSinh_BiTuChoi(t *testing.T) {
	lk := &fakeLivekitCoTeacher{}
	svc, actorID, sessionID, targetID := coTeacherFixture(&lk.fakeLivekitSvcJoin, false)
	svc.livekitSvc = lk

	if err := svc.MuteParticipant(context.Background(), actorID, false, sessionID, targetID, "microphone"); err == nil {
		t.Fatal("hoc sinh tat mic nguoi khac: err = nil, muon loi uy quyen")
	}
	if len(lk.mutedSources) != 0 {
		t.Errorf("hoc sinh bi tu choi nhung van tat track %v", lk.mutedSources)
	}
}

func TestScreenShare_DongGiangVien_DuyetVaThu(t *testing.T) {
	lk := &fakeLivekitSvcJoin{}
	svc, actorID, sessionID, targetID := coTeacherFixture(lk, true)

	if err := svc.StartScreenShare(context.Background(), actorID, false, sessionID, targetID); err != nil {
		t.Fatalf("dong giang vien duyet chia se: err = %v, muon nil", err)
	}
	if lk.updateCalls != 1 {
		t.Fatalf("UpdateParticipant duoc goi %d lan, muon 1", lk.updateCalls)
	}
	if err := svc.StopScreenShare(context.Background(), actorID, false, sessionID, targetID); err != nil {
		t.Fatalf("dong giang vien thu chia se: err = %v, muon nil", err)
	}
	if lk.updateCalls != 2 {
		t.Errorf("UpdateParticipant duoc goi %d lan, muon 2", lk.updateCalls)
	}
}

func TestScreenShare_HocSinh_BiTuChoi(t *testing.T) {
	lk := &fakeLivekitSvcJoin{}
	svc, actorID, sessionID, targetID := coTeacherFixture(lk, false)

	if err := svc.StartScreenShare(context.Background(), actorID, false, sessionID, targetID); err == nil {
		t.Fatal("hoc sinh duyet chia se: err = nil, muon loi uy quyen")
	}
	if err := svc.StopScreenShare(context.Background(), actorID, false, sessionID, targetID); err == nil {
		t.Fatal("hoc sinh thu chia se: err = nil, muon loi uy quyen")
	}
	if lk.updateCalls != 0 {
		t.Errorf("UpdateParticipant duoc goi %d lan, muon 0", lk.updateCalls)
	}
}

// fakeLivekitJoinTokenSpy ghi lại yêu cầu token để kiểm cờ quản trị mà Join gửi cho LiveKit.
type fakeLivekitJoinTokenSpy struct {
	fakeLivekitHostFields
	tokenReq dto.JoinTokenDTO
}

func (f *fakeLivekitJoinTokenSpy) CreateJoinToken(ctx context.Context, roomName string, req dto.JoinTokenDTO) (string, error) {
	f.tokenReq = req
	return "token-" + req.Identity, nil
}

func TestJoin_CanManage_TheoQuyenDieuHanhPhong(t *testing.T) {
	cases := []struct {
		name       string
		isTeacher  bool
		isStudent  bool
		asHost     bool
		wantManage bool
	}{
		{"host", false, false, true, true},
		{"dong giang vien", true, false, false, true},
		{"hoc sinh", false, true, false, false},
	}
	for _, tc := range cases {
		for _, rejoin := range []bool{false, true} {
			t.Run(tc.name, func(t *testing.T) {
				var existing *model.Participant
				if rejoin {
					existing = &model.Participant{BaseModel: model.BaseModel{ID: uuid.New()}, Role: model.ParticipantRoleStudent, IsActive: true}
				}
				spy := &fakeLivekitJoinTokenSpy{}
				f := newHostFieldsFixture(t, existing, &spy.fakeLivekitHostFields)
				f.svc.livekitSvc = spy
				f.svc.classRepo = &fakeClassRepoJoin{class: &model.Class{BaseModel: model.BaseModel{ID: f.session.ClassID}}, isTeacher: tc.isTeacher, isStudent: tc.isStudent}
				userID := f.studentID
				if tc.asHost {
					userID = f.hostID
				}

				res, err := f.svc.Join(context.Background(), f.session.ID, userID, false, dto.JoinLivestreamDTO{})
				if err != nil {
					t.Fatalf("khong mong doi loi: %v", err)
				}
				if res.CanManage != tc.wantManage {
					t.Errorf("CanManage = %v, muon %v", res.CanManage, tc.wantManage)
				}
				if spy.tokenReq.IsHost != tc.wantManage {
					t.Errorf("token IsHost = %v, muon %v", spy.tokenReq.IsHost, tc.wantManage)
				}
			})
		}
	}
}

func TestCreateJoinToken_NguoiDieuHanhCoThuocTinhManager(t *testing.T) {
	svc := &LivekitService{apiKey: "key", apiSecret: "secret", configured: true}
	claimsOf := func(req dto.JoinTokenDTO) *auth.ClaimGrants {
		t.Helper()
		tok, err := svc.CreateJoinToken(context.Background(), "room-1", req)
		if err != nil {
			t.Fatalf("CreateJoinToken: %v", err)
		}
		v, err := auth.ParseAPIToken(tok)
		if err != nil {
			t.Fatalf("ParseAPIToken: %v", err)
		}
		_, grants, err := v.Verify("secret")
		if err != nil {
			t.Fatalf("Verify: %v", err)
		}
		return grants
	}
	if got := claimsOf(dto.JoinTokenDTO{Identity: "gv", IsHost: true}).Attributes[LivekitManagerAttribute]; got != "true" {
		t.Errorf("nguoi dieu hanh: attributes[manager] = %q, muon \"true\"", got)
	}
	if got, ok := claimsOf(dto.JoinTokenDTO{Identity: "hs"}).Attributes[LivekitManagerAttribute]; ok {
		t.Errorf("hoc sinh: attributes[manager] = %q, muon khong co", got)
	}
}
