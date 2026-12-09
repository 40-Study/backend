package service

// Cài đặt "cho học viên chia sẻ màn hình": guard của StartScreenShare, ghi metadata + Settings, và thu quyền học viên đang chia sẻ.

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"
	livekit "github.com/livekit/protocol/livekit"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// fakeLivekitShareSetting: ListParticipants trả danh sách dựng sẵn, UpdateParticipant ghi lại identity + nguồn được cấp.
type fakeLivekitShareSetting struct {
	fakeLivekitSvcLock
	participants []*livekit.ParticipantInfo
	revoked      map[string][]string
}

func (f *fakeLivekitShareSetting) ListParticipants(context.Context, string) ([]*livekit.ParticipantInfo, error) {
	return f.participants, nil
}

func (f *fakeLivekitShareSetting) UpdateParticipant(_ context.Context, _, identity string, req dto.UpdateParticipantDTO) (*livekit.ParticipantInfo, error) {
	if f.revoked == nil {
		f.revoked = map[string][]string{}
	}
	f.revoked[identity] = req.CanPublishSources
	return nil, nil
}

func sharingParticipant(id uuid.UUID, sources ...livekit.TrackSource) *livekit.ParticipantInfo {
	return &livekit.ParticipantInfo{Identity: id.String(), Permission: &livekit.ParticipantPermission{CanPublishSources: sources}}
}

func newShareSettingFixture(classRepo *fakeClassRepoJoin, enabled bool) (*LivestreamService, *fakeLivestreamRepoLock, *fakeLivekitShareSetting, *model.LivestreamSession) {
	session := &model.LivestreamSession{
		BaseModel: model.BaseModel{ID: uuid.New()},
		HostID:    uuid.New(),
		ClassID:   uuid.New(),
		RoomName:  "room-share-setting",
		Settings:  model.LivestreamSettings{IsScreenShareEnabled: enabled},
	}
	classRepo.class = &model.Class{BaseModel: model.BaseModel{ID: session.ClassID}}
	repo := &fakeLivestreamRepoLock{fakeLivestreamRepoJoin: fakeLivestreamRepoJoin{session: session}}
	lk := &fakeLivekitShareSetting{}
	return newLivestreamServiceForJoin(classRepo, &fakeCourseRepoJoin{}, repo, &fakeParticipantRepoJoin{}, lk), repo, lk, session
}

func TestStartScreenShare_TatChiaSe_ChanHocVienNhungHostVanChiaSeDuoc(t *testing.T) {
	svc, _, lk, session := newShareSettingFixture(&fakeClassRepoJoin{isStudent: true}, false)
	student := uuid.New()

	err := svc.StartScreenShare(context.Background(), session.HostID, false, session.ID, student)
	if !errors.Is(err, ErrScreenShareDisabled) {
		t.Fatalf("duyệt học viên khi đã tắt: err = %v, muốn ErrScreenShareDisabled", err)
	}
	if lk.revoked != nil {
		t.Errorf("bị chặn nhưng vẫn cấp quyền: %v", lk.revoked)
	}
	// Host (vai giáo viên) tự chia sẻ không bị cài đặt này chặn.
	if err := svc.StartScreenShare(context.Background(), session.HostID, false, session.ID, session.HostID); err != nil {
		t.Fatalf("host chia sẻ khi đã tắt: err = %v, muốn nil", err)
	}
}

func TestScreenShareDisabledError_Is409WithStableCode(t *testing.T) {
	if ErrScreenShareDisabled.Status != 409 || ErrScreenShareDisabled.Code != "SCREEN_SHARE_DISABLED" {
		t.Fatalf("status/code = %d/%s, muốn 409/SCREEN_SHARE_DISABLED", ErrScreenShareDisabled.Status, ErrScreenShareDisabled.Code)
	}
}

func TestSetStudentScreenShare_TatGhiMetadataSettingsVaThuQuyenNguoiDangChiaSe(t *testing.T) {
	svc, repo, lk, session := newShareSettingFixture(&fakeClassRepoJoin{isStudent: true}, true)
	sharing, plain := uuid.New(), uuid.New()
	lk.participants = []*livekit.ParticipantInfo{
		sharing2(sharing),
		sharingParticipant(plain, livekit.TrackSource_CAMERA, livekit.TrackSource_MICROPHONE),
		sharingParticipant(session.HostID), // giáo viên: danh sách nguồn rỗng, không đụng tới
		{Identity: "khong-phai-uuid"},
	}

	if err := svc.SetStudentScreenShare(context.Background(), session.HostID, false, session.ID, false); err != nil {
		t.Fatal(err)
	}
	var meta model.LivestreamSettings
	if len(lk.metadata) != 1 || json.Unmarshal([]byte(lk.metadata[0]), &meta) != nil || meta.IsScreenShareEnabled {
		t.Fatalf("metadata phòng = %v, muốn is_screen_share_enabled=false", lk.metadata)
	}
	if len(repo.updated) != 1 || repo.updated[0].IsScreenShareEnabled {
		t.Errorf("Settings lưu DB = %+v, muốn IsScreenShareEnabled=false", repo.updated)
	}
	want := map[string][]string{sharing.String(): {"camera", "microphone"}}
	if !reflect.DeepEqual(lk.revoked, want) {
		t.Errorf("thu quyền = %v, muốn đúng một học viên đang được cấp màn hình: %v", lk.revoked, want)
	}
}

func sharing2(id uuid.UUID) *livekit.ParticipantInfo {
	return sharingParticipant(id, livekit.TrackSource_CAMERA, livekit.TrackSource_MICROPHONE, livekit.TrackSource_SCREEN_SHARE, livekit.TrackSource_SCREEN_SHARE_AUDIO)
}

func TestSetStudentScreenShare_Bat_KhongThuQuyenVaChoDuyetLai(t *testing.T) {
	svc, repo, lk, session := newShareSettingFixture(&fakeClassRepoJoin{isStudent: true}, false)
	lk.participants = []*livekit.ParticipantInfo{sharing2(uuid.New())}

	if err := svc.SetStudentScreenShare(context.Background(), session.HostID, false, session.ID, true); err != nil {
		t.Fatal(err)
	}
	if lk.revoked != nil {
		t.Errorf("bật lại không được thu quyền ai: %v", lk.revoked)
	}
	if len(repo.updated) != 1 || !repo.updated[0].IsScreenShareEnabled {
		t.Fatalf("Settings lưu DB = %+v, muốn IsScreenShareEnabled=true", repo.updated)
	}
	if err := svc.StartScreenShare(context.Background(), session.HostID, false, session.ID, uuid.New()); err != nil {
		t.Fatalf("duyệt học viên sau khi bật lại: err = %v, muốn nil", err)
	}
}

func TestSetStudentScreenShare_HocVienBiTuChoiVaKhongChamLiveKit(t *testing.T) {
	svc, repo, lk, session := newShareSettingFixture(&fakeClassRepoJoin{isStudent: true, relatedFlag: true}, true)

	if err := svc.SetStudentScreenShare(context.Background(), uuid.New(), false, session.ID, false); err == nil {
		t.Fatal("học viên tắt chia sẻ: err = nil, muốn lỗi uỷ quyền")
	}
	if len(lk.metadata) != 0 || len(repo.updated) != 0 || lk.revoked != nil {
		t.Errorf("bị từ chối nhưng vẫn ghi: metadata=%v settings=%v revoked=%v", lk.metadata, repo.updated, lk.revoked)
	}
}

// Buổi tạo trước khi có cài đặt này không có khoá trong JSON: vẫn tính là bật; chỉ khoá false mới là tắt.
func TestLivestreamSettings_ThieuKhoaChiaSeManHinhThiVanBat(t *testing.T) {
	cases := map[string]bool{`{}`: true, `{"is_chat_enabled":true}`: true, `{"is_screen_share_enabled":false}`: false, `{"is_screen_share_enabled":true}`: true}
	for raw, want := range cases {
		var s model.LivestreamSettings
		if err := json.Unmarshal([]byte(raw), &s); err != nil || s.IsScreenShareEnabled != want {
			t.Errorf("%s: enabled=%v err=%v, muốn %v", raw, s.IsScreenShareEnabled, err, want)
		}
	}
	var s model.LivestreamSettings
	if err := json.Unmarshal([]byte(`null`), &s); err != nil {
		t.Errorf("null: %v", err)
	}
}
