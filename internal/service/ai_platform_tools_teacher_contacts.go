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
	rows := make([]map[string]interface{}, 0, len(res.Contacts))
	for _, c := range res.Contacts {
		classes := make([]map[string]interface{}, 0, len(c.Contexts))
		seen := map[uuid.UUID]bool{}
		for _, x := range c.Contexts {
			if x.ClassID != nil && !seen[*x.ClassID] {
				seen[*x.ClassID] = true
				classes = append(classes, map[string]interface{}{"class_id": *x.ClassID, "class_name": aiStrPtr(x.ClassName)})
			}
		}
		row := map[string]interface{}{"user_id": c.UserID, "kind": c.Kind, "name": c.Name, "classes": classes, "can_message": !c.IsBlocked}
		if len(c.Children) > 0 {
			children := make([]map[string]interface{}, 0, len(c.Children))
			for _, ch := range c.Children {
				children = append(children, map[string]interface{}{"student_id": ch.UserID, "name": ch.Name})
			}
			row["children"] = children
		}
		rows = append(rows, row)
	}
	return map[string]interface{}{"contacts": rows, "total": res.Total, "truncated": res.Total > len(rows)}, nil
}
