package handler

// Test HTTP cho Discord #9: status/code mà app mobile dựa vào (403 LESSON_LOCKED, 403 NOT_COURSE_OWNER,
// 404, 201) qua handler + service THẬT, chỉ thay repo và object store.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
	"study.com/v1/internal/service"
)

type attLessonRepo struct {
	repository.LessonRepositoryInterface
	lesson *model.Lesson
}

func (r *attLessonRepo) GetByID(_ context.Context, id uuid.UUID) (*model.Lesson, error) {
	if r.lesson.ID == id {
		return r.lesson, nil
	}
	return nil, nil
}

type attSectionRepo struct {
	repository.SectionRepositoryInterface
	section *model.Section
}

func (r *attSectionRepo) GetByID(context.Context, uuid.UUID) (*model.Section, error) {
	return r.section, nil
}

type attCourseRepo struct {
	repository.CourseRepositoryInterface
	course *model.Course
}

func (r *attCourseRepo) GetByID(context.Context, uuid.UUID) (*model.Course, error) {
	return r.course, nil
}

// attEnrollmentRepo: chỉ studentID có ghi danh.
type attEnrollmentRepo struct {
	repository.EnrollmentRepositoryInterface
	courseID, lessonID, studentID uuid.UUID
}

func (r *attEnrollmentRepo) GetCourseIDByLessonID(context.Context, uuid.UUID) (uuid.UUID, error) {
	return r.courseID, nil
}
func (r *attEnrollmentRepo) GetByUserAndCourse(_ context.Context, userID, _ uuid.UUID) (*model.Enrollment, error) {
	if userID == r.studentID {
		return &model.Enrollment{}, nil
	}
	return nil, nil
}
func (r *attEnrollmentRepo) GetLessonOrderInfoByCourseID(context.Context, uuid.UUID) ([]repository.LessonOrderInfo, error) {
	return []repository.LessonOrderInfo{{ID: r.lessonID}}, nil
}
func (r *attEnrollmentRepo) GetLessonProgressMapByUserAndCourse(context.Context, uuid.UUID, uuid.UUID) (map[uuid.UUID]*model.LessonProgress, error) {
	return nil, nil
}

type attRepo struct{ items []model.LessonAttachment }

func (r *attRepo) Create(_ context.Context, a *model.LessonAttachment) error {
	a.ID, a.CreatedAt = uuid.New(), time.Now()
	r.items = append(r.items, *a)
	return nil
}
func (r *attRepo) ListByLessonID(context.Context, uuid.UUID) ([]model.LessonAttachment, error) {
	return r.items, nil
}
func (r *attRepo) GetByLessonAndID(context.Context, uuid.UUID, uuid.UUID) (*model.LessonAttachment, error) {
	return nil, nil
}
func (r *attRepo) Delete(context.Context, uuid.UUID) error { return nil }

type attStore struct{}

func (attStore) PutObject(_ context.Context, _, _ string, r io.Reader, _ int64, _ string) error {
	_, err := io.Copy(io.Discard, r)
	return err
}
func (attStore) DeleteObject(context.Context, string, string) error { return nil }
func (attStore) GetPresignedDownloadURL(_ context.Context, b, k string, _ time.Duration) (string, error) {
	return "http://minio.test/" + b + "/" + k + "?sig", nil
}

func newAttachmentTestApp(t *testing.T) (app *fiber.App, lessonID, ownerID, studentID uuid.UUID) {
	t.Helper()
	lessonID, courseID, ownerID, studentID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	lesson := &model.Lesson{}
	lesson.ID = lessonID
	course := &model.Course{Status: model.CourseStatusPublished, InstructorID: ownerID}
	course.ID = courseID
	lessons := service.NewLessonService(&attLessonRepo{lesson: lesson}, &attSectionRepo{section: &model.Section{CourseID: courseID}},
		&attCourseRepo{course: course}, &attEnrollmentRepo{courseID: courseID, lessonID: lessonID, studentID: studentID})
	h := NewLessonAttachmentHandler(service.NewLessonAttachmentService(&attRepo{}, lessons, attStore{}, "videos"), nil)

	app = fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		if id, err := uuid.Parse(c.Get("X-User")); err == nil {
			c.Locals("user_id", id)
		}
		return c.Next()
	})
	g := app.Group("/lessons/:lessonId/attachments")
	g.Get("/", h.List)
	g.Post("/", h.Upload)
	g.Delete("/:attachmentId", h.Delete)
	return app, lessonID, ownerID, studentID
}

func doAttachmentReq(t *testing.T, app *fiber.App, method, path string, user uuid.UUID, withFile bool) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	contentType := ""
	if withFile {
		w := multipart.NewWriter(&body)
		part, _ := w.CreateFormFile("file", "de-cuong.pdf")
		_, _ = part.Write([]byte("%PDF-1.4\n%%EOF\n"))
		_ = w.Close()
		contentType = w.FormDataContentType()
	}
	req := httptest.NewRequest(method, path, &body)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("X-User", user.String())
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestLessonAttachmentHTTP_Contract(t *testing.T) {
	app, lessonID, ownerID, studentID := newAttachmentTestApp(t)
	base := "/lessons/" + lessonID.String() + "/attachments"
	stranger := uuid.New()

	if st, body := doAttachmentReq(t, app, "POST", base, stranger, true); st != 403 || body["code"] != "NOT_COURSE_OWNER" {
		t.Errorf("giang vien khac upload: %d %v, muon 403 NOT_COURSE_OWNER", st, body)
	}
	if st, body := doAttachmentReq(t, app, "DELETE", base+"/"+uuid.NewString(), stranger, false); st != 403 || body["code"] != "NOT_COURSE_OWNER" {
		t.Errorf("giang vien khac xoa: %d %v, muon 403 NOT_COURSE_OWNER", st, body)
	}
	st, body := doAttachmentReq(t, app, "POST", base, ownerID, true)
	data, _ := body["data"].(map[string]any)
	if st != 201 || data["mime_type"] != "application/pdf" || data["url"] == "" || data["url_expires_at"] == nil {
		t.Fatalf("chu khoa upload: %d %v", st, body)
	}
	if st, body := doAttachmentReq(t, app, "GET", base, stranger, false); st != 403 || body["code"] != "LESSON_LOCKED" {
		t.Errorf("chua ghi danh xem: %d %v, muon 403 LESSON_LOCKED", st, body)
	}
	st, body = doAttachmentReq(t, app, "GET", base, studentID, false)
	data, _ = body["data"].(map[string]any)
	if items, _ := data["items"].([]any); st != 200 || len(items) != 1 {
		t.Errorf("hoc vien ghi danh xem: %d %v", st, body)
	}
	if st, _ := doAttachmentReq(t, app, "GET", "/lessons/"+uuid.NewString()+"/attachments", studentID, false); st != 404 {
		t.Errorf("bai khong ton tai: %d, muon 404", st)
	}
	if st, _ := doAttachmentReq(t, app, "GET", "/lessons/khong-phai-uuid/attachments", studentID, false); st != 404 {
		t.Errorf("id sai dinh dang: %d, muon 404", st)
	}
	if st, _ := doAttachmentReq(t, app, "DELETE", base+"/"+uuid.NewString(), ownerID, false); st != 404 {
		t.Errorf("xoa tai lieu khong co: %d, muon 404", st)
	}
}
