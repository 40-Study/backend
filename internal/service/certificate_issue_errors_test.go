package service

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/model"
)

// Discord #1: IssueCertificate phải trả lỗi nghiệp vụ có status (404/409) để handler không gộp hết thành 400.
// Đổi lại errors.New ở certificate_service.go -> errors.As thất bại, test ĐỎ.
func TestIssueCertificate_ReturnsKnownErrorStatus(t *testing.T) {
	userID, courseID, enrollmentID := uuid.New(), uuid.New(), uuid.New()
	done := time.Now()

	cases := []struct {
		name       string
		enrollment *model.Enrollment
		existing   *model.Certificate
		status     int
		code       string
	}{
		{"khong co ghi danh", nil, nil, http.StatusNotFound, apperr.NotFoundCode},
		{"ghi danh cua nguoi khac", &model.Enrollment{UserID: uuid.New(), CourseID: courseID, CompletedAt: &done}, nil,
			http.StatusNotFound, apperr.NotFoundCode},
		{"chua hoan thanh", &model.Enrollment{UserID: userID, CourseID: courseID}, nil,
			http.StatusConflict, "CERT_COURSE_NOT_COMPLETED"},
		{"da cap", &model.Enrollment{UserID: userID, CourseID: courseID, CompletedAt: &done},
			&model.Certificate{UserID: userID, CourseID: courseID}, http.StatusConflict, "CERT_ALREADY_ISSUED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := NewCertificateService(&certificateRepoStub{existing: tc.existing},
				&certificateEnrollmentRepoStub{enrollment: tc.enrollment}, nil, nil)
			_, err := svc.IssueCertificate(context.Background(), userID, courseID, enrollmentID)
			var known *apperr.KnownError
			if !errors.As(err, &known) {
				t.Fatalf("err = %v, muon *apperr.KnownError", err)
			}
			if known.Status != tc.status || known.Code != tc.code {
				t.Errorf("status/code = %d/%s, muon %d/%s", known.Status, known.Code, tc.status, tc.code)
			}
		})
	}

	// Lỗi DB không được thành KnownError (handler sẽ trả 500 chung, không lộ chi tiết).
	svc := NewCertificateService(&certificateRepoStub{lookupErr: errors.New("db down")},
		&certificateEnrollmentRepoStub{enrollment: &model.Enrollment{UserID: userID, CourseID: courseID, CompletedAt: &done}},
		nil, nil)
	_, err := svc.IssueCertificate(context.Background(), userID, courseID, enrollmentID)
	var known *apperr.KnownError
	if err == nil || errors.As(err, &known) {
		t.Errorf("loi DB phai la loi thuong, nhan %v", err)
	}
}
