package seeds

import (
	"fmt"
	"time"

	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

// demo_scale_identity.go — quan hệ phụ huynh - con, tổ chức, hồ sơ giáo viên và việc ghi nhóm identity xuống DB.

type scaleOrgSpec struct {
	Name, Desc string
	Owner      int   // chỉ số giáo viên làm chủ
	Teachers   []int // chỉ số giáo viên thành viên
	Students   int   // số học viên thuộc tổ chức
}

var scaleOrgSpecs = []scaleOrgSpec{
	{"Trung tâm Tin học Sài Gòn Soft", "Đào tạo lập trình web và ứng dụng di động theo dự án thật, lớp tối cho người đi làm.", 1, []int{2, 3, 4, 9}, 26},
	{"Học viện Kỹ thuật Số Đà Nẵng", "Học viện đào tạo công nghệ số cho sinh viên khu vực miền Trung, liên kết doanh nghiệp.", 10, []int{11, 12, 13}, 22},
	{"Trung tâm Đào tạo Dữ liệu DataViet", "Chuyên đào tạo phân tích dữ liệu, Machine Learning và nghiệp vụ BI cho doanh nghiệp.", 14, []int{15, 16, 17}, 20},
	{"Học viện Thiết kế Sáng tạo Hà Nội", "Đào tạo thiết kế giao diện, trải nghiệm người dùng và làm game cho người mới bắt đầu.", 20, []int{21, 22, 23}, 18},
}

// scaleRelations: liên kết phụ huynh - con. Phụ huynh có 1-2 con; trạng thái và quyền hạn đa dạng như dữ liệu thật.
func (w *scaleWorld) buildScaleRelations() []model.ParentStudentRelation {
	r := scaleRand("relations")
	var rows []model.ParentStudentRelation
	seen := map[[2]int]bool{}
	for i, p := range w.parents {
		picks := []int{i % len(w.kids)}
		if scaleChance(r, 0.35) {
			picks = append(picks, (i*7+3)%len(w.kids))
		}
		for _, k := range picks {
			if seen[[2]int{i, k}] {
				continue
			}
			seen[[2]int{i, k}] = true
			child := w.kids[k]
			created := scaleLater(maxTime(p.User.CreatedAt, child.User.CreatedAt), time.Duration(scaleBetween(r, 1, 72))*time.Hour, w.now)
			rel := model.ParentStudentRelation{
				ID: scaleID("psr", p.User.Email, child.User.Email), ParentUserID: p.User.ID, StudentUserID: child.User.ID,
				Relationship: []string{"parent", "parent", "parent", "guardian", "grandparent"}[r.Intn(5)],
				Status:       model.ParentStudentStatusActive, CanViewProgress: true, CanViewGrades: true, CanViewAttendance: true,
				CanContactTeachers: true, CanMakePayments: true, CreatedAt: created, UpdatedAt: created,
			}
			if scaleChance(r, 0.3) { // phụ huynh bị hạn chế một số quyền
				rel.CanMakePayments = scaleChance(r, 0.3)
				rel.CanContactTeachers = scaleChance(r, 0.6)
				rel.CanViewGrades = scaleChance(r, 0.8)
			}
			rel.CanManageAccount = scaleChance(r, 0.08)
			switch x := r.Float64(); {
			case x < 0.14:
				rel.Status = model.ParentStudentStatusPending
			default:
				conf := scaleLater(created, time.Duration(scaleBetween(r, 1, 48))*time.Hour, w.now)
				rel.ConfirmedAt, rel.ConfirmedBy = &conf, ptr("student")
				if x > 0.86 {
					rev := scaleLater(conf, time.Duration(scaleBetween(r, 48, 24*30))*time.Hour, w.now)
					rel.Status, rel.RevokedAt, rel.RevokedBy = model.ParentStudentStatusRevoked, &rev, ptr([]string{"parent", "student"}[r.Intn(2)])
					rel.UpdatedAt = rev
				}
			}
			if rel.Status == model.ParentStudentStatusActive && child.User.ParentEmail == nil {
				child.User.ParentEmail, child.User.ParentPhone = ptr(p.User.Email), p.User.Phone
			}
			rows = append(rows, rel)
		}
	}
	return rows
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// buildScaleOrgs dựng tổ chức và gán chủ/giáo viên/học viên (chỉ đặt chỉ số tổ chức lên tài khoản).
func (w *scaleWorld) buildScaleOrgs() {
	r := scaleRand("orgs")
	for i, spec := range scaleOrgSpecs {
		created := scaleUniformTime(r, w.now.AddDate(0, 0, -240), w.now.AddDate(0, 0, -170))
		org := model.Organization{Name: spec.Name, Description: nullStr(spec.Desc), Status: "active"}
		org.ID, org.CreatedAt, org.UpdatedAt = scaleID("org", spec.Name), created, created
		w.orgs = append(w.orgs, org)
		w.teachers[spec.Owner].Org = i
		for _, t := range spec.Teachers {
			w.teachers[t].Org = i
		}
		for n := 0; n < spec.Students; n++ {
			// Học viên đã đăng ký và chưa thuộc tổ chức nào; duyệt xoay vòng từ điểm xuất phát khác nhau theo tổ chức.
			for tries := 0; tries < len(w.students); tries++ {
				s := w.students[(i*71+n*11+tries)%len(w.students)]
				if s.Org == -1 {
					s.Org = i
					break
				}
			}
		}
	}
}

// insertScaleIdentity ghi tài khoản, vai hệ thống, hồ sơ giáo viên, liên kết phụ huynh, tổ chức và vai tổ chức.
func (w *scaleWorld) insertScaleIdentity(t *scaleTx) error {
	var users []model.User
	var sysRoles []model.UserSystemRole
	var profiles []model.TeacherProfile
	all := append(append(append([]*scaleUser{}, w.teachers...), w.students...), w.parents...)
	for _, u := range all {
		users = append(users, u.User)
		sysRoles = append(sysRoles, model.UserSystemRole{ID: scaleID("usr", u.User.Email, u.Role), UserID: u.User.ID,
			SystemRoleID: w.base.sysRoles[u.Role], GrantedAt: u.User.CreatedAt, Status: model.UserSystemRoleStatusActive,
			CreatedAt: u.User.CreatedAt, UpdatedAt: u.User.CreatedAt})
		if u.Role == "TEACHER" {
			profiles = append(profiles, w.scaleTeacherProfile(u))
		}
	}
	for _, step := range []func() error{
		func() error { return scaleInsert(t, "users", users) },
		func() error { return scaleInsert(t, "user_system_roles", sysRoles) },
		func() error { return scaleInsert(t, "teacher_profiles", profiles) },
		func() error { return scaleInsertRelations(t, w.rels) },
		func() error { return scaleInsert(t, "organizations", w.orgs) },
	} {
		if err := step(); err != nil {
			return err
		}
	}
	return w.insertScaleOrgRoles(t)
}

func (w *scaleWorld) scaleTeacherProfile(u *scaleUser) model.TeacherProfile {
	pr := scaleTeacherProfiles[u.Interest][u.Prof]
	bank, number, holder := scaleBankAccount(scaleRand("bank/"+u.User.Email), u.Person)
	reviewed := scaleLater(u.User.CreatedAt, 20*time.Hour, w.now)
	return model.TeacherProfile{
		BaseModel: model.BaseModel{ID: scaleID("teacher_profile", u.User.Email), CreatedAt: u.User.CreatedAt, UpdatedAt: reviewed},
		UserID:    u.User.ID, Specialization: ptr(pr.Spec), Education: ptr(pr.Edu), Department: ptr(pr.Dept),
		ExperienceYears: ptr(u.Years), CertificateInfo: ptr(pr.Cert),
		BankName: ptr(bank), BankAccountNumber: ptr(number), BankAccountName: ptr(holder),
		ApprovalStatus: model.TeacherApprovalApproved, ReviewedBy: &w.base.adminID, ReviewedAt: &reviewed,
	}
}

func (w *scaleWorld) insertScaleOrgRoles(t *scaleTx) error {
	roleIDs := map[string]map[string]model.Role{}
	for _, org := range w.orgs {
		if _, err := repository.EnsureDefaultOrgRoles(t.db, org.ID); err != nil {
			return fmt.Errorf("scale org roles %s: %w", org.Name, err)
		}
		var roles []model.Role
		if err := t.db.Where("organization_id = ?", org.ID).Find(&roles).Error; err != nil {
			return fmt.Errorf("scale load org roles: %w", err)
		}
		m := map[string]model.Role{}
		for _, ro := range roles {
			m[ro.Name] = ro
		}
		roleIDs[org.Name] = m
	}
	var rows []model.UserOrganizationRole
	add := func(u *scaleUser, roleName string) {
		org := w.orgs[u.Org]
		granted := scaleLater(maxTime(u.User.CreatedAt, org.CreatedAt), 36*time.Hour, w.now)
		rows = append(rows, model.UserOrganizationRole{ID: scaleID("uor", u.User.Email, org.Name, roleName), UserID: u.User.ID,
			RoleID: roleIDs[org.Name][roleName].ID, OrganizationID: org.ID, GrantedAt: granted, GrantedBy: &w.base.adminID,
			Status: model.UserOrgRoleStatusActive, CreatedAt: granted, UpdatedAt: granted})
	}
	for i, spec := range scaleOrgSpecs {
		add(w.teachers[spec.Owner], repository.OrgOwnerRoleName)
		for _, ti := range spec.Teachers {
			add(w.teachers[ti], repository.OrgTeacherRoleName)
		}
		for _, s := range w.students {
			if s.Org == i {
				add(s, repository.OrgStudentRoleName)
			}
		}
	}
	return scaleInsert(t, "user_organization_roles", rows)
}

// scaleInsertRelations ghi liên kết phụ huynh - con bằng map: các cột quyền có DEFAULT true nên GORM bỏ qua giá trị false của
// struct (dùng mặc định true của DB), làm mất các liên kết bị hạn chế quyền.
func scaleInsertRelations(t *scaleTx, rels []model.ParentStudentRelation) error {
	rows := make([]map[string]interface{}, 0, len(rels))
	for _, r := range rels {
		rows = append(rows, map[string]interface{}{
			"id": r.ID, "parent_user_id": r.ParentUserID, "student_user_id": r.StudentUserID, "relationship": r.Relationship,
			"status": r.Status, "can_view_progress": r.CanViewProgress, "can_view_grades": r.CanViewGrades,
			"can_view_attendance": r.CanViewAttendance, "can_contact_teachers": r.CanContactTeachers,
			"can_make_payments": r.CanMakePayments, "can_manage_account": r.CanManageAccount, "confirmed_at": r.ConfirmedAt,
			"confirmed_by": r.ConfirmedBy, "revoked_at": r.RevokedAt, "revoked_by": r.RevokedBy,
			"created_at": r.CreatedAt, "updated_at": r.UpdatedAt,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	res := t.db.Table("parent_student_relations").Clauses(onConflictDoNothing()).CreateInBatches(rows, scaleBatchSize)
	t.stats["parent_student_relations"] += res.RowsAffected
	return res.Error
}
