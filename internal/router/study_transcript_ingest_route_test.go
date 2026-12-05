package router

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/aiharness"
	"study.com/v1/internal/config"
	"study.com/v1/internal/handler"
	"study.com/v1/internal/service"
)

const ingestSecret = "ingest-shared-secret"

type ingestFixture struct {
	app     *fiber.App
	svc     *service.StudyAssistService
	session string
	secret  *string
}

func newIngestFixture(t *testing.T, secret string) *ingestFixture {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	svc := service.NewStudyAssistService(&config.Config{}, rdb)
	f := &ingestFixture{svc: svc, session: uuid.NewString(), secret: &secret}
	f.app = fiber.New()
	SetupStudyTranscriptIngestRoute(f.app.Group("/api"), handler.NewStudyTranscriptIngestHandler(svc).WithSecret(func() string { return *f.secret }))
	return f
}

func (f *ingestFixture) post(t *testing.T, body []byte, ts, sig string) (int, map[string]interface{}) {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/internal/study-assist/transcript-ingest", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if ts != "" {
		req.Header.Set("X-Harness-Timestamp", ts)
	}
	if sig != "" {
		req.Header.Set("X-Harness-Signature", sig)
	}
	res, err := f.app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]interface{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

func (f *ingestFixture) signedPost(t *testing.T, body []byte, secret string, at time.Time) (int, map[string]interface{}) {
	ts, sig := aiharness.Sign(secret, body, at)
	return f.post(t, body, ts, sig)
}

func (f *ingestFixture) body(segments ...map[string]interface{}) []byte {
	raw, _ := json.Marshal(map[string]interface{}{"session_id": f.session, "segments": segments})
	return raw
}

func seg(id string, start, end float64, text string) map[string]interface{} {
	return map[string]interface{}{"start": start, "end": end, "text": text, "speaker_id": id, "speaker_name": "Cô Lan", "speaker_role": "teacher"}
}

func (f *ingestFixture) stored(t *testing.T) []service.StudySegment {
	t.Helper()
	key, _ := service.StudyScopeKey(service.StudyScope{SessionID: f.session}, uuid.Nil)
	lec, err := f.svc.LoadContext(context.Background(), key)
	if err != nil || lec == nil {
		return nil
	}
	return lec.Segments
}

func TestStudyTranscriptIngest_ValidSignatureAppendsInOrder(t *testing.T) {
	f := newIngestFixture(t, ingestSecret)
	code, out := f.signedPost(t, f.body(seg("s-9", 20, 30, "sau"), seg("t-1", 0, 10, "trước")), ingestSecret, time.Now())
	if code != 200 || out["accepted"] != float64(2) {
		t.Fatalf("code=%d out=%v", code, out)
	}
	got := f.stored(t)
	if len(got) != 2 || got[0].Text != "trước" || got[1].Text != "sau" || got[0].SpeakerRole != "teacher" || got[0].SpeakerName != "Cô Lan" {
		t.Fatalf("stored: %+v", got)
	}
}

func TestStudyTranscriptIngest_DeduplicatesBySpeakerStartEnd(t *testing.T) {
	f := newIngestFixture(t, ingestSecret)
	body := f.body(seg("t-1", 0, 10, "một"), seg("t-1", 10, 20, "hai"))
	if code, out := f.signedPost(t, body, ingestSecret, time.Now()); code != 200 || out["accepted"] != float64(2) {
		t.Fatalf("first: %d %v", code, out)
	}
	// Gửi lại y nguyên (retry) và gửi lại với text đã chỉnh: không thêm đoạn nào.
	if code, out := f.signedPost(t, body, ingestSecret, time.Now()); code != 200 || out["accepted"] != float64(0) {
		t.Fatalf("replay: %d %v", code, out)
	}
	if code, out := f.signedPost(t, f.body(seg("t-1", 0, 10, "một (sửa)"), seg("t-2", 0, 10, "người khác nói cùng lúc")), ingestSecret, time.Now()); code != 200 || out["accepted"] != float64(1) {
		t.Fatalf("edited + other speaker: %d %v", code, out)
	}
	if got := f.stored(t); len(got) != 3 {
		t.Fatalf("stored %d segments: %+v", len(got), got)
	}
}

func TestStudyTranscriptIngest_RejectsBadSignatureStaleTimestampAndMissingSecret(t *testing.T) {
	f := newIngestFixture(t, ingestSecret)
	body := f.body(seg("t-1", 0, 10, "x"))
	ts, sig := aiharness.Sign(ingestSecret, body, time.Now())
	flipped := sig[:len(sig)-1] + "0"
	if flipped == sig { // đảm bảo chữ ký thật sự bị đổi (ký tự cuối có thể đã là '0')
		flipped = sig[:len(sig)-1] + "1"
	}
	for name, tc := range map[string]struct{ ts, sig string }{
		"bad signature":     {ts, flipped},
		"missing signature": {ts, ""},
		"missing timestamp": {"", sig},
		"garbage timestamp": {"abc", sig},
	} {
		if code, _ := f.post(t, body, tc.ts, tc.sig); code != 401 {
			t.Fatalf("%s: code %d", name, code)
		}
	}
	if code, _ := f.signedPost(t, body, "other-secret", time.Now()); code != 401 {
		t.Fatalf("wrong secret accepted: %d", code)
	}
	if code, _ := f.signedPost(t, body, ingestSecret, time.Now().Add(-6*time.Minute)); code != 401 {
		t.Fatalf("expired timestamp accepted: %d", code)
	}
	if code, _ := f.signedPost(t, body, ingestSecret, time.Now().Add(6*time.Minute)); code != 401 {
		t.Fatalf("future timestamp accepted: %d", code)
	}
	if code, _ := f.signedPost(t, body, ingestSecret, time.Now().Add(-4*time.Minute)); code != 200 {
		t.Fatalf("timestamp inside the replay window rejected: %d", code)
	}
	// Chữ ký đúng cho body khác thì không hợp lệ cho body bị sửa.
	if code, _ := f.post(t, f.body(seg("t-1", 50, 60, "bị sửa")), ts, sig); code != 401 {
		t.Fatalf("tampered body accepted: %d", code)
	}
	if got := f.stored(t); len(got) != 1 {
		t.Fatalf("rejected requests wrote data: %+v", got)
	}

	*f.secret = ""
	if code, _ := f.signedPost(t, body, "", time.Now()); code != 401 {
		t.Fatalf("empty secret must reject even a signature made with an empty secret: %d", code)
	}
	if code, _ := f.signedPost(t, body, ingestSecret, time.Now()); code != 401 {
		t.Fatalf("unset secret accepted a request: %d", code)
	}
}

func TestStudyTranscriptIngest_SignatureMatchesPythonSigner(t *testing.T) {
	// Vector do AI/ai_harness/security/signing.py sinh ra: sign("s3cret", b'{"a":1}', 1700000000).
	ts, sig := aiharness.Sign("s3cret", []byte(`{"a":1}`), time.Unix(1700000000, 0))
	if ts != "1700000000" || sig != "567754c5e30852e5cf20c87ebbbb3aea260f6dc621b1065b7c724a5c482cccb2" {
		t.Fatalf("Go signer diverged from the Python signer: ts=%s sig=%s", ts, sig)
	}
	if err := service.VerifyHarnessSignature("s3cret", []byte(`{"a":1}`), ts, sig, time.Unix(1700000100, 0)); err != nil {
		t.Fatal(err)
	}
}

func TestStudyTranscriptIngest_ValidatesBody(t *testing.T) {
	f := newIngestFixture(t, ingestSecret)
	for name, body := range map[string][]byte{
		"not json":      []byte("nope"),
		"bad session":   []byte(`{"session_id":"x","segments":[{"start":0,"end":1,"text":"a"}]}`),
		"no segments":   []byte(`{"session_id":"` + f.session + `","segments":[]}`),
		"bad role":      []byte(`{"session_id":"` + f.session + `","segments":[{"start":0,"end":1,"text":"a","speaker_role":"admin"}]}`),
		"bad timestamp": []byte(`{"session_id":"` + f.session + `","segments":[{"start":5,"end":1,"text":"a"}]}`),
	} {
		if code, _ := f.signedPost(t, body, ingestSecret, time.Now()); code != 400 {
			t.Fatalf("%s: code %d", name, code)
		}
	}
}

func TestStudyTranscriptIngest_IsNotBehindUserAuth(t *testing.T) {
	// Route đăng ký trên group /api không kèm AuthMiddleware: không có cookie/Bearer vẫn tới handler và chỉ cần chữ ký.
	f := newIngestFixture(t, ingestSecret)
	if code, _ := f.signedPost(t, f.body(seg("t-1", 0, 5, "a")), ingestSecret, time.Now()); code != 200 {
		t.Fatalf("code %d", code)
	}
}
