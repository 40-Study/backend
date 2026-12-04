package service

import (
	"context"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
)

// get_my_contacts: danh bạ "giảng viên nhắn được ai" (cùng nguồn với GET /teachers/me/contacts và guard tạo cuộc trò chuyện):
// học sinh và phụ huynh liên kết trong các khoá/lớp giảng viên phụ trách. Có id người dùng để dựng thẻ message_student / message_parent;
// không có email, SĐT hay tên đăng nhập.

const aiContactsLimit = 30

// aiActiveStudentClass: cùng điều kiện "đang học" của danh bạ (repository.StudentClassActiveCondition) trên bảng student_classes đặt alias sc.
const aiActiveStudentClass = "(sc.status = 'active' OR sc.status = '' OR sc.status IS NULL)"

type aiManageContacts interface {
	ListContacts(ctx context.Context, teacherID uuid.UUID, q, kind string, classID, courseID *uuid.UUID, limit int) (*dto.TeacherContactsResponse, error)
}

func init() {
	aiPlatformTools["get_my_contacts"] = aiToolSpec{roles: []string{"TEACHER"}, run: (*AIPlatformToolService).toolMyContacts}
}

func (s *AIPlatformToolService) toolMyContacts(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.manage.Contacts == nil {
		return nil, errAIToolDependency
	}
	var classID *uuid.UUID
	if args.str("class_id") != "" {
		class, err := s.assignedClass(ctx, actor, args)
		if err != nil {
			return nil, err
		}
		classID = &class.ID
	}
	kind := args.str("kind")
	if kind != "student" && kind != "parent" {
		kind = "all"
	}
	res, err := s.manage.Contacts.ListContacts(ctx, actor.UserID, args.str("query"), kind, classID, nil, aiContactsLimit)
	if err != nil {
		return nil, err
	}
	childClasses := s.contactChildClasses(ctx, actor, classID, res.Contacts)
	rows := make([]map[string]interface{}, 0, len(res.Contacts))
	for _, c := range res.Contacts {
		classes := make([]map[string]interface{}, 0, len(c.Contexts))
		seen := map[uuid.UUID]bool{}
		addClass := func(id uuid.UUID, name string) {
			if !seen[id] {
				seen[id] = true
				classes = append(classes, map[string]interface{}{"class_id": id, "class_name": name})
			}
		}
		courses := []string{}
		for _, x := range c.Contexts {
			if x.ClassID != nil {
				addClass(*x.ClassID, aiStrPtr(x.ClassName))
			}
			if name := aiStrPtr(x.CourseName); name != "" {
				courses = append(courses, name)
			}
		}
		row := map[string]interface{}{"user_id": c.UserID, "kind": c.Kind, "name": c.Name, "classes": classes, "can_message": !c.IsBlocked}
		if len(courses) > 0 {
			row["courses"] = courses
		}
		if len(c.Children) > 0 {
			children := make([]map[string]interface{}, 0, len(c.Children))
			for _, ch := range c.Children {
				kidClasses := childClasses[ch.UserID]
				if kidClasses == nil {
					kidClasses = []map[string]interface{}{}
				}
				for _, k := range kidClasses { // phụ huynh mang tên lớp của các con để phân biệt phụ huynh của hai bạn trùng tên
					addClass(k["class_id"].(uuid.UUID), k["class_name"].(string))
				}
				children = append(children, map[string]interface{}{"student_id": ch.UserID, "name": ch.Name, "classes": kidClasses})
			}
			row["children"] = children
		}
		row["classes"] = classes // gán sau vòng con: append ở trên đã đổi slice, bản gán lúc dựng dòng chỉ thấy lớp của chính họ
		rows = append(rows, row)
	}
	return map[string]interface{}{"contacts": rows, "total": res.Total, "truncated": res.Total > len(rows)}, nil
}

// contactChildClasses: lớp (do giảng viên phụ trách, hoặc đúng lớp đang lọc) mà từng con của các phụ huynh trong danh bạ đang học.
// Danh bạ chỉ cho tên con nên phải tra thêm để phụ huynh của hai học sinh trùng tên khác lớp không bị lẫn.
func (s *AIPlatformToolService) contactChildClasses(ctx context.Context, actor AIActor, only *uuid.UUID, contacts []dto.TeacherContactDTO) map[uuid.UUID][]map[string]interface{} {
	out := map[uuid.UUID][]map[string]interface{}{}
	var kids []uuid.UUID
	for _, c := range contacts {
		for _, ch := range c.Children {
			kids = append(kids, ch.UserID)
		}
	}
	classes, err := s.teacherClasses(ctx, actor.UserID)
	if len(kids) == 0 || s.d.DB == nil || err != nil {
		return out
	}
	var classIDs []uuid.UUID
	for i := range classes {
		if only == nil || classes[i].ID == *only {
			classIDs = append(classIDs, classes[i].ID)
		}
	}
	if len(classIDs) == 0 {
		return out
	}
	var rows []struct {
		StudentID uuid.UUID
		ClassID   uuid.UUID
		ClassName string
	}
	err = s.d.DB.WithContext(ctx).Raw(`SELECT sc.student_id, cl.id AS class_id, cl.name AS class_name
		FROM student_classes sc JOIN classes cl ON cl.id = sc.class_id AND cl.deleted_at IS NULL AND cl.status <> 'archived'
		WHERE sc.student_id IN ? AND sc.class_id IN ? AND `+aiActiveStudentClass+` ORDER BY cl.name, cl.id`, kids, classIDs).Scan(&rows).Error
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[r.StudentID] = append(out[r.StudentID], map[string]interface{}{"class_id": r.ClassID, "class_name": r.ClassName})
	}
	return out
}
