package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

type fakeSectionRepoAttach struct {
	repository.SectionRepositoryInterface
	section *model.Section
}

func (f *fakeSectionRepoAttach) GetByID(context.Context, uuid.UUID) (*model.Section, error) {
	return f.section, nil
}

type fakeAttachRepo struct {
	items   []model.LessonAttachment
	deleted []uuid.UUID
}

func (f *fakeAttachRepo) Create(_ context.Context, a *model.LessonAttachment) error {
	a.ID = uuid.New()
	a.CreatedAt = time.Now()
	f.items = append(f.items, *a)
	return nil
}

func (f *fakeAttachRepo) ListByLessonID(_ context.Context, lessonID uuid.UUID) ([]model.LessonAttachment, error) {
	var out []model.LessonAttachment
	for _, it := range f.items {
		if it.LessonID == lessonID {
			out = append(out, it)
		}
	}
	return out, nil
}

func (f *fakeAttachRepo) GetByLessonAndID(_ context.Context, lessonID, id uuid.UUID) (*model.LessonAttachment, error) {
	for i := range f.items {
		if f.items[i].ID == id && f.items[i].LessonID == lessonID {
			return &f.items[i], nil
		}
	}
	return nil, nil
}

func (f *fakeAttachRepo) Delete(_ context.Context, id uuid.UUID) error {
	f.deleted = append(f.deleted, id)
	return nil
}

type fakeAttachStore struct {
	puts      []string
	deletes   []string
	deleteErr error
	expires   []time.Duration
}

func (f *fakeAttachStore) PutObject(_ context.Context, bucket, key string, r io.Reader, _ int64, _ string) error {
	_, _ = io.Copy(io.Discard, r)
	f.puts = append(f.puts, bucket+"/"+key)
	return nil
}

func (f *fakeAttachStore) DeleteObject(_ context.Context, bucket, key string) error {
	f.deletes = append(f.deletes, bucket+"/"+key)
	return f.deleteErr
}

func (f *fakeAttachStore) GetPresignedDownloadURL(_ context.Context, bucket, key string, exp time.Duration) (string, error) {
	f.expires = append(f.expires, exp)
	return "http://minio.test/" + bucket + "/" + key + "?X-Amz-Expires=900", nil
}

type attachFixture struct {
	svc        *LessonAttachmentService
	repo       *fakeAttachRepo
	store      *fakeAttachStore
	lessonID   uuid.UUID
	ownerID    uuid.UUID
	enrollment *fakeEnrollmentRepoForLock
	now        time.Time
}

// newAttachFixture: một khoá (published trừ khi đổi), một bài; enrolled quyết định người xem có ghi danh.
func newAttachFixture(t *testing.T, status string, isPreview, enrolled bool) *attachFixture {
	t.Helper()
	lessonID, courseID, ownerID := uuid.New(), uuid.New(), uuid.New()
	lesson := &model.Lesson{IsPreview: isPreview}
	lesson.ID = lessonID
	course := &model.Course{Status: status, InstructorID: ownerID}
	course.ID = courseID
	section := &model.Section{CourseID: courseID}
	enr := &fakeEnrollmentRepoForLock{courseID: courseID, order: []repository.LessonOrderInfo{{ID: lessonID, IsPreview: isPreview}}}
	if enrolled {
		enr.enrollment = &model.Enrollment{}
	}
	lessons := NewLessonService(&fakeLessonRepoForLock{lesson: lesson}, &fakeSectionRepoAttach{section: section}, &fakeCourseRepoForLock{course: course}, enr)
	repo, store := &fakeAttachRepo{}, &fakeAttachStore{}
	svc := NewLessonAttachmentService(repo, lessons, store, "private-bucket")
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return now }
	return &attachFixture{svc: svc, repo: repo, store: store, lessonID: lessonID, ownerID: ownerID, enrollment: enr, now: now}
}

func multipartFile(t *testing.T, name string, content []byte) *multipart.FileHeader {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, _ := w.CreateFormFile("file", name)
	_, _ = part.Write(content)
	_ = w.Close()
	form, err := multipart.NewReader(&buf, w.Boundary()).ReadForm(10 << 20)
	if err != nil {
		t.Fatalf("ReadForm: %v", err)
	}
	return form.File["file"][0]
}

var pdfBytes = []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n")

func (f *attachFixture) seed(t *testing.T) {
	t.Helper()
	if _, err := f.svc.Upload(context.Background(), f.lessonID, f.ownerID, false, multipartFile(t, "de-cuong.pdf", pdfBytes)); err != nil {
		t.Fatalf("chu khoa upload loi: %v", err)
	}
}

func TestLessonAttachments_HocVienGhiDanhXemDuoc_URLCoHan(t *testing.T) {
	f := newAttachFixture(t, model.CourseStatusPublished, false, true)
	f.seed(t)
	items, err := f.svc.List(context.Background(), f.lessonID, uuid.New(), false)
	if err != nil {
		t.Fatalf("hoc vien ghi danh bi chan: %v", err)
	}
	if len(items) != 1 || items[0].URL == "" || items[0].MimeType != "application/pdf" || items[0].FileName != "de-cuong.pdf" {
		t.Fatalf("items = %+v", items)
	}
	if want := f.now.Add(15 * time.Minute); !items[0].URLExpiresAt.Equal(want) {
		t.Errorf("url_expires_at = %v, muon %v", items[0].URLExpiresAt, want)
	}
	// Ghim con số 15 phút (không chỉ so với hằng số) để ai đổi hằng số phải sửa cả test và contract.
	if len(f.store.expires) == 0 {
		t.Fatal("khong goi presign")
	}
	for _, e := range f.store.expires {
		if e != 15*time.Minute {
			t.Errorf("presign voi han %v, muon 15 phut", e)
		}
	}
}

func TestLessonAttachments_ChuaGhiDanhBiChan(t *testing.T) {
	f := newAttachFixture(t, model.CourseStatusPublished, false, false)
	f.seed(t)
	if _, err := f.svc.List(context.Background(), f.lessonID, uuid.New(), false); !errors.Is(err, ErrLessonLocked) {
		t.Fatalf("err = %v, muon ErrLessonLocked", err)
	}
}

func TestLessonAttachments_BaiPreviewMoChoNguoiChuaGhiDanh(t *testing.T) {
	f := newAttachFixture(t, model.CourseStatusPublished, true, false)
	f.seed(t)
	if items, err := f.svc.List(context.Background(), f.lessonID, uuid.New(), false); err != nil || len(items) != 1 {
		t.Fatalf("bai preview: items=%d err=%v", len(items), err)
	}
}

func TestLessonAttachments_KhoaNhapAnVoiNguoiNgoai(t *testing.T) {
	f := newAttachFixture(t, model.CourseStatusDraft, true, false)
	if _, err := f.svc.List(context.Background(), f.lessonID, uuid.New(), false); !errors.Is(err, ErrCourseHidden) {
		t.Fatalf("err = %v, muon ErrCourseHidden (404)", err)
	}
}

func TestLessonAttachments_GiangVienKhacKhongUploadXoaDuoc(t *testing.T) {
	f := newAttachFixture(t, model.CourseStatusPublished, false, false)
	f.seed(t)
	other := uuid.New()
	if _, err := f.svc.Upload(context.Background(), f.lessonID, other, false, multipartFile(t, "x.pdf", pdfBytes)); !errors.Is(err, ErrNotLessonCourseOwner) {
		t.Fatalf("upload: err = %v, muon ErrNotLessonCourseOwner", err)
	}
	if err := f.svc.Delete(context.Background(), f.lessonID, f.repo.items[0].ID, other, false); !errors.Is(err, ErrNotLessonCourseOwner) {
		t.Fatalf("delete: err = %v, muon ErrNotLessonCourseOwner", err)
	}
	if len(f.store.puts) != 1 || len(f.repo.deleted) != 0 || len(f.store.deletes) != 0 {
		t.Fatalf("nguoi la da cham storage/DB: puts=%v deleted=%v deletes=%v", f.store.puts, f.repo.deleted, f.store.deletes)
	}
	// Admin thì được, kể cả không sở hữu khoá.
	if _, err := f.svc.Upload(context.Background(), f.lessonID, other, true, multipartFile(t, "y.pdf", pdfBytes)); err != nil {
		t.Fatalf("admin upload loi: %v", err)
	}
}

func TestLessonAttachments_UploadVaoBucketPrivate(t *testing.T) {
	f := newAttachFixture(t, model.CourseStatusPublished, false, false)
	f.seed(t)
	want := "private-bucket/lesson-attachments/" + f.lessonID.String() + "/"
	if len(f.store.puts) != 1 || !strings.HasPrefix(f.store.puts[0], want) || !strings.HasSuffix(f.store.puts[0], ".pdf") {
		t.Fatalf("puts = %v, muon tien to %q", f.store.puts, want)
	}
	if got := f.repo.items[0]; got.FileURL != strings.TrimPrefix(f.store.puts[0], "private-bucket/") || *got.FileSizeBytes != int64(len(pdfBytes)) {
		t.Fatalf("ban ghi = %+v", got)
	}
}

func TestLessonAttachments_TuChoiFileSaiLoaiHoacQuaLon(t *testing.T) {
	f := newAttachFixture(t, model.CourseStatusPublished, false, false)
	ctx := context.Background()
	if _, err := f.svc.Upload(ctx, f.lessonID, f.ownerID, false, multipartFile(t, "bai.pdf", []byte("<html><script>alert(1)</script></html>"))); err != ErrAttachmentTypeNotAllowed {
		t.Errorf("html doi ten .pdf: err = %v", err)
	}
	if _, err := f.svc.Upload(ctx, f.lessonID, f.ownerID, false, multipartFile(t, "a.exe", []byte("MZ\x90\x00"))); err != ErrAttachmentTypeNotAllowed {
		t.Errorf(".exe: err = %v", err)
	}
	big := multipartFile(t, "lon.pdf", pdfBytes)
	big.Size = LessonAttachmentMaxBytes + 1
	if _, err := f.svc.Upload(ctx, f.lessonID, f.ownerID, false, big); err != ErrAttachmentTooLarge {
		t.Errorf("qua lon: err = %v", err)
	}
	if _, err := f.svc.Upload(ctx, f.lessonID, f.ownerID, false, nil); err != ErrAttachmentFileRequired {
		t.Errorf("thieu file: err = %v", err)
	}
	if len(f.store.puts) != 0 {
		t.Fatalf("file bi tu choi van len storage: %v", f.store.puts)
	}
}

func TestLessonAttachments_XoaBanGhiDuXoaObjectLoi(t *testing.T) {
	f := newAttachFixture(t, model.CourseStatusPublished, false, false)
	f.seed(t)
	ctx := context.Background()
	var known *apperr.KnownError
	if err := f.svc.Delete(ctx, uuid.New(), f.repo.items[0].ID, f.ownerID, false); !errors.As(err, &known) || known.Status != 404 {
		t.Fatalf("tai lieu cua bai khac: err = %v, muon 404", err)
	}
	f.store.deleteErr = errors.New("minio down")
	if err := f.svc.Delete(ctx, f.lessonID, f.repo.items[0].ID, f.ownerID, false); err != nil {
		t.Fatalf("loi xoa object chi duoc log: %v", err)
	}
	if len(f.repo.deleted) != 1 || len(f.store.deletes) != 1 {
		t.Fatalf("deleted=%v deletes=%v", f.repo.deleted, f.store.deletes)
	}
}

func TestDisplayFileName_BoDuongDanWindows(t *testing.T) {
	if got := displayFileName(`C:\Users\gv\Tai lieu.pdf`); got != "Tai lieu.pdf" {
		t.Fatalf("got %q", got)
	}
}
