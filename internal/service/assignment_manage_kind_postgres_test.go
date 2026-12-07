package service

import (
	"context"
	"testing"

	"github.com/lib/pq"
	"study.com/v1/internal/model"
)

// Bài trắc nghiệm / tự luận tạo ở phòng live và trang Bài tập để `language` rỗng và khai loại bài trong starter_code JSON.
// Danh sách và thống kê phải nhận ra loại đó (không gọi chúng là "code").
func TestAssignmentManage_KindReadsStarterCodeType(t *testing.T) {
	e := newManageEnv(t)
	ctx := context.Background()

	noLanguage := func(a model.Assignment) model.Assignment {
		created := e.assignment(t, a)
		if err := e.f.db.Model(&model.Assignment{}).Where("id = ?", created.ID).Update("language", pq.StringArray{}).Error; err != nil {
			t.Fatal(err)
		}
		return created
	}
	essay := noLanguage(model.Assignment{Title: "Về nhà", StarterCode: `{"type":"essay"}`})
	quiz := noLanguage(model.Assignment{Title: "Trắc nghiệm", StarterCode: `{"type":"multiple_choice","questions":[]}`})
	plain := noLanguage(model.Assignment{Title: "Không loại", StarterCode: "print('x')"})
	jsonLike := noLanguage(model.Assignment{Title: "JSON khác", StarterCode: `{"foo":"essay"}`})
	legacy := e.assignment(t, model.Assignment{Title: "Cũ", Language: []string{"text"}})

	list, err := e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{ClassID: &e.class.ID, PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, it := range list.Items {
		got[it.Title] = it.Kind
	}
	want := map[string]string{"Về nhà": "essay", "Trắc nghiệm": "multiple_choice", "Không loại": "code", "JSON khác": "code", "Cũ": "essay"}
	for title, kind := range want {
		if got[title] != kind {
			t.Errorf("danh sách %q: kind=%q, muốn %q", title, got[title], kind)
		}
	}

	filtered, err := e.svc.ListAssignments(ctx, e.owner.ID, TeacherAssignmentQuery{ClassID: &e.class.ID, Kinds: []string{"essay"}, PageSize: 100})
	if err != nil {
		t.Fatal(err)
	}
	if filtered.Total != 2 {
		t.Errorf("lọc kind=essay: total=%d, muốn 2 (Về nhà + Cũ)", filtered.Total)
	}

	for a, kind := range map[*model.Assignment]string{&essay: "essay", &quiz: "multiple_choice", &plain: "code", &jsonLike: "code", &legacy: "essay"} {
		stats, err := e.svc.Stats(ctx, a.ID, e.owner.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		if stats.Assignment.Kind != kind {
			t.Errorf("thống kê %q: kind=%q, muốn %q", a.Title, stats.Assignment.Kind, kind)
		}
	}
}
