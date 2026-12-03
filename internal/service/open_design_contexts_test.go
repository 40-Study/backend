package service

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"strings"
	"testing"
)

type multiContextWorkspace struct {
	allowed map[uuid.UUID]string
	teacher uuid.UUID
}

func (w multiContextWorkspace) Outline(context.Context, uuid.UUID) ([]DesignCourseOutline, error) {
	return nil, nil
}
func (w multiContextWorkspace) Lesson(_ context.Context, teacher, id uuid.UUID) (*DesignLessonBrief, error) {
	text, ok := w.allowed[id]
	if teacher != w.teacher || !ok {
		return nil, ErrDesignLessonNotFound
	}
	return &DesignLessonBrief{ID: id.String(), Title: text, Description: text}, nil
}

func TestDesignMultipleContexts(t *testing.T) {
	a, b, teacher := uuid.New(), uuid.New(), uuid.New()
	ws := multiContextWorkspace{map[uuid.UUID]string{a: "source alpha", b: "source beta"}, teacher}
	req := DesignRequest{LessonIDs: []string{a.String(), b.String(), a.String()}, LessonID: a.String()}
	got, err := withDesignLessonContexts(context.Background(), req, ws, teacher)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.LessonIDs) != 2 || len(got.Documents) != 1 {
		t.Fatalf("unexpected sources: %+v", got)
	}
	for _, text := range []string{"source alpha", "source beta"} {
		if !strings.Contains(got.Documents[0].Text, text) {
			t.Fatalf("missing source %s", text)
		}
	}
	wsPayload := studioWorkspacePayload(context.Background(), ws, teacher, "", "", got.LessonIDs...)
	if len(wsPayload["lessons"].(map[string]interface{})) != 2 {
		t.Fatal("harness missing selected sources")
	}
	req.LessonIDs = append(req.LessonIDs, uuid.NewString())
	if _, err := withDesignLessonContexts(context.Background(), req, ws, teacher); !errors.Is(err, ErrDesignLessonNotFound) {
		t.Fatalf("inaccessible source accepted: %v", err)
	}
	if _, err := withDesignLessonContexts(context.Background(), got, ws, uuid.New()); !errors.Is(err, ErrDesignLessonNotFound) {
		t.Fatal("another teacher could read sources")
	}
}

func TestDesignContextInputBoundsAndLegacy(t *testing.T) {
	id := uuid.NewString()
	ids, err := designContextLessonIDs(DesignRequest{LessonID: id})
	if err != nil || len(ids) != 1 || ids[0] != id {
		t.Fatal("legacy source lost")
	}
	for _, req := range []DesignRequest{{LessonIDs: []string{"invalid"}}, {LessonIDs: []string{uuid.Nil.String()}}, {LessonIDs: make([]string, 11)}} {
		if _, err := designContextLessonIDs(req); !errors.Is(err, ErrDesignInput) {
			t.Fatal("invalid source selection accepted")
		}
	}
}
