package service

// Fixture hợp đồng nhân sự: kho object MinIO giả trong bộ nhớ và *multipart.FileHeader thật.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/textproto"
	"sync"
	"testing"
	"time"

	"study.com/v1/internal/repository"
)

// orgContractEnv: orgStaffEnv cộng kho object giả để kiểm tệp hợp đồng.
type orgContractEnv struct {
	*orgStaffEnv
	store *orgMemStore
}

func newOrgContractEnv(t *testing.T) *orgContractEnv {
	t.Helper()
	return &orgContractEnv{orgStaffEnv: newOrgStaffEnv(t), store: newOrgMemStore()}
}

func (e *orgContractEnv) contractSvc() *OrgContractService {
	return NewOrgContractService(repository.NewOrgContractRepository(e.db), repository.NewOrgStaffRepository(e.db),
		e.classRepo, e.checker, e.store, "private-bucket")
}

// orgMemStore: kho object giả trong bộ nhớ (attachmentObjectStore).
type orgMemStore struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func newOrgMemStore() *orgMemStore { return &orgMemStore{objects: map[string][]byte{}} }

func (m *orgMemStore) PutObject(_ context.Context, bucket, key string, r io.Reader, _ int64, _ string) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[bucket+"/"+key] = b
	return nil
}

func (m *orgMemStore) DeleteObject(_ context.Context, bucket, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.objects, bucket+"/"+key)
	return nil
}

func (m *orgMemStore) GetPresignedDownloadURL(_ context.Context, bucket, key string, _ time.Duration) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.objects[bucket+"/"+key]; !ok {
		return "", errors.New("object not found")
	}
	return "https://minio.test/" + bucket + "/" + key + "?sig=1", nil
}

func (m *orgMemStore) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.objects)
}

// orgFileHeader dựng *multipart.FileHeader thật (như Fiber trả cho handler).
func orgFileHeader(t *testing.T, name string, content []byte) *multipart.FileHeader {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="file"; filename="`+name+`"`)
	part, err := w.CreatePart(h)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(content)
	_ = w.Close()
	form, err := multipart.NewReader(&buf, w.Boundary()).ReadForm(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	return form.File["file"][0]
}
