package router

// Test HTTP qua route thật: mọi lỗi nghiệp vụ của rời nhóm, quản lý thành viên, sửa/xoá nhóm và duyệt/từ chối yêu
// cầu đều có `code` ổn định (status giữ 400 như trước, message giữ câu cũ); người xin tự huỷ được yêu cầu đang chờ.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func TestGroupRoutes_LoiQuanLyNhom_CoMaOnDinh(t *testing.T) {
	e := newGroupLiveEnv(t)
	g := e.group(model.GroupPrivacyPrivate, 10)
	e.member(g.ID, "gadmin", model.GroupRoleAdmin, model.GroupMemberActive)
	e.member(g.ID, "member", model.GroupRoleMember, model.GroupMemberActive)
	e.member(g.ID, "banned", model.GroupRoleMember, model.GroupMemberBanned)
	base := fmt.Sprintf("/api/groups/%s", g.ID)
	mem := func(who string) string { return fmt.Sprintf("%s/members/%s", base, e.ids[who]) }

	// Rời nhóm.
	r := e.do("owner", "POST", base+"/leave", "")
	e.expect(r, 400, "GROUP_OWNER_CANNOT_LEAVE", "chủ nhóm rời")
	if r.Body.Message != "owner cannot leave the group, transfer ownership first" {
		t.Errorf("message rời nhóm đổi: %q", r.Body.Message)
	}
	e.expect(e.do("stranger", "POST", base+"/leave", ""), 400, "GROUP_NOT_MEMBER", "người ngoài rời")

	// Sửa/xoá nhóm.
	e.expect(e.do("member", "PUT", base, `{"name":"Doi ten"}`), 400, "ERR_FORBIDDEN", "thành viên thường sửa nhóm")
	e.expect(e.do("stranger", "PUT", base, `{"name":"Doi ten"}`), 400, "GROUP_NOT_MEMBER", "người ngoài sửa nhóm")
	e.expect(e.do("owner", "PUT", base, `{"privacy":"OPEN"}`), 400, "ERR_VALIDATION", "privacy lạ")
	e.expect(e.do("owner", "PUT", base, `{"max_members":1}`), 400, "ERR_VALIDATION", "max_members dưới 2")
	e.expect(e.do("owner", "PUT", "/api/groups/"+uuid.NewString(), `{"name":"Doi ten"}`), 400, "GROUP_NOT_FOUND", "sửa nhóm không tồn tại")
	e.expect(e.do("owner", "PUT", base, `{"name":"Ten moi"}`), 200, "", "chủ nhóm sửa hợp lệ")
	e.expect(e.do("gadmin", "DELETE", base, ""), 400, "ERR_FORBIDDEN", "admin nhóm xoá nhóm")
	e.expect(e.do("owner", "DELETE", "/api/groups/"+uuid.NewString(), ""), 400, "GROUP_NOT_FOUND", "xoá nhóm không tồn tại")

	// Quản lý thành viên.
	e.expect(e.do("member", "DELETE", mem("gadmin"), ""), 400, "ERR_FORBIDDEN", "thành viên gỡ người khác")
	e.expect(e.do("owner", "DELETE", mem("stranger"), ""), 400, "GROUP_MEMBER_NOT_FOUND", "gỡ người không trong nhóm")
	e.expect(e.do("gadmin", "DELETE", mem("owner"), ""), 400, "GROUP_CANNOT_REMOVE_OWNER", "gỡ chủ nhóm")
	e.expect(e.do("gadmin", "POST", mem("owner")+"/ban", ""), 400, "GROUP_CANNOT_BAN_OWNER", "cấm chủ nhóm")
	e.expect(e.do("owner", "POST", mem("stranger")+"/ban", ""), 400, "GROUP_MEMBER_NOT_FOUND", "cấm người không trong nhóm")
	e.expect(e.do("owner", "POST", mem("member")+"/unban", ""), 400, "GROUP_MEMBER_NOT_BANNED", "bỏ cấm người không bị cấm")
	e.expect(e.do("gadmin", "PUT", mem("owner")+"/role", `{"role":"MEMBER"}`), 400, "GROUP_OWNER_ROLE_LOCKED", "đổi vai chủ nhóm")
	e.expect(e.do("owner", "PUT", mem("stranger")+"/role", `{"role":"MEMBER"}`), 400, "GROUP_MEMBER_NOT_FOUND", "đổi vai người ngoài")
	e.expect(e.invite("member", g.ID, "friend"), 400, "ERR_FORBIDDEN", "thành viên thường mời")

	// Yêu cầu xin vào.
	e.expect(e.do("member", "GET", base+"/requests", ""), 400, "ERR_FORBIDDEN", "thành viên xem yêu cầu")
	e.expect(e.do("asker", "POST", base+"/join", `{"message":"x"}`), 200, "", "xin vào")
	var req model.GroupJoinRequest
	if err := e.db.First(&req, "group_id = ? AND user_id = ?", g.ID, e.ids["asker"]).Error; err != nil {
		t.Fatal(err)
	}
	reqPath := func(id uuid.UUID, action string) string { return fmt.Sprintf("%s/requests/%s/%s", base, id, action) }
	e.expect(e.do("owner", "POST", reqPath(uuid.New(), "reject"), ""), 400, "GROUP_JOIN_REQUEST_NOT_FOUND", "từ chối yêu cầu không tồn tại")
	other := e.group(model.GroupPrivacyPrivate, 10)
	e.expect(e.do("owner", "POST", fmt.Sprintf("/api/groups/%s/requests/%s/reject", other.ID, req.ID), ""), 400,
		"GROUP_JOIN_REQUEST_NOT_FOUND", "từ chối yêu cầu của nhóm khác")
	e.expect(e.do("owner", "POST", reqPath(req.ID, "reject"), `{"reason":"day"}`), 200, "", "từ chối")
	e.expect(e.do("owner", "POST", reqPath(req.ID, "reject"), ""), 400, "GROUP_JOIN_REQUEST_NOT_PENDING", "từ chối lần hai")
	e.expect(e.do("owner", "POST", reqPath(req.ID, "approve"), ""), 400, "GROUP_JOIN_REQUEST_NOT_PENDING", "duyệt yêu cầu đã từ chối")
}

func TestGroupRoutes_HuyYeuCauXinVao(t *testing.T) {
	e := newGroupLiveEnv(t)
	g := e.group(model.GroupPrivacyPrivate, 10)
	join := fmt.Sprintf("/api/groups/%s/join", g.ID)
	cancel := fmt.Sprintf("/api/groups/%s/join-request", g.ID)
	pending := func(who string) int64 {
		var n int64
		e.db.Model(&model.GroupJoinRequest{}).Where("group_id = ? AND user_id = ? AND status = ?", g.ID, e.ids[who], model.JoinRequestPending).Count(&n)
		return n
	}

	e.expect(e.do("", "DELETE", cancel, ""), 401, "", "khách huỷ")
	e.expect(e.do("asker", "DELETE", cancel, ""), 404, "GROUP_JOIN_REQUEST_NOT_FOUND", "huỷ khi chưa xin")
	e.expect(e.do("asker", "DELETE", "/api/groups/"+uuid.NewString()+"/join-request", ""), 404, "GROUP_JOIN_REQUEST_NOT_FOUND", "nhóm không tồn tại")
	e.expect(e.do("asker", "DELETE", "/api/groups/khong-phai-uuid/join-request", ""), 400, "ERR_INVALID_REQUEST", "id sai dạng")

	// Xin vào rồi huỷ: yêu cầu biến mất khỏi danh sách chờ duyệt và GET /groups/:slug.
	e.expect(e.do("asker", "POST", join, `{"message":"cho em vao"}`), 200, "", "xin vào")
	e.expect(e.do("friend", "POST", join, ""), 200, "", "người khác xin vào")
	e.expect(e.do("asker", "DELETE", cancel, ""), 200, "", "huỷ yêu cầu")
	if pending("asker") != 0 || pending("friend") != 1 {
		t.Fatalf("chỉ yêu cầu của người huỷ được xoá: asker=%d friend=%d", pending("asker"), pending("friend"))
	}
	if r := e.do("asker", "GET", "/api/groups/"+g.Slug, ""); r.Status != 200 || strings.Contains(r.Raw, "my_join_request") {
		t.Errorf("sau khi huỷ không còn my_join_request: %s", r.Raw)
	}
	e.expect(e.do("asker", "DELETE", cancel, ""), 404, "GROUP_JOIN_REQUEST_NOT_FOUND", "huỷ lần hai")

	// Huỷ xong xin lại được (không vướng unique group_id+user_id).
	e.expect(e.do("asker", "POST", join, ""), 200, "", "xin lại sau khi huỷ")
	if pending("asker") != 1 {
		t.Fatalf("xin lại phải tạo yêu cầu đang chờ")
	}

	// Yêu cầu đã bị từ chối thì không còn gì để huỷ (không xoá dấu vết đã xử lý).
	var req model.GroupJoinRequest
	e.db.First(&req, "group_id = ? AND user_id = ?", g.ID, e.ids["friend"])
	e.expect(e.do("owner", "POST", fmt.Sprintf("/api/groups/%s/requests/%s/reject", g.ID, req.ID), ""), 200, "", "từ chối friend")
	e.expect(e.do("friend", "DELETE", cancel, ""), 404, "GROUP_JOIN_REQUEST_NOT_FOUND", "huỷ yêu cầu đã bị từ chối")
	var n int64
	e.db.Model(&model.GroupJoinRequest{}).Where("id = ? AND status = ?", req.ID, model.JoinRequestRejected).Count(&n)
	if n != 1 {
		t.Errorf("yêu cầu đã từ chối không được bị xoá")
	}
}
