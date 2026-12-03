package service

// PUT /contests/:id is a partial update (Postgres, isolated schema): an absent key keeps the stored
// value, null or "" clears an optional field, [] clears a list, and the merged result is validated.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/repository"
)

func TestContestUpdatePartial_KeepsAbsentClearsExplicit(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	owner := f.user("partial-owner")
	repo := repository.NewContestRepository(f.db)
	s := NewContestService(repo, nil, nil, nil)
	now := time.Now()
	s.SetClock(func() time.Time { return now })
	teacher := &ContestActor{UserID: owner, ActiveRole: "TEACHER"}

	course := model.Course{InstructorID: owner, Title: "QA partial course", Slug: "qa-partial-" + uuid.NewString(), Price: decimal.NewFromInt(1)}
	if err := f.db.Create(&course).Error; err != nil {
		t.Fatal(err)
	}
	banner, desc, pct := "https://cdn.example.com/banner.png", "<p>Mô tả</p>", decimal.NewFromInt(60)
	created, err := s.Create(ctx, teacher, &dto.ContestUpsertRequest{
		Title: "Partial contest", Description: &desc, BannerURL: &banner, QuizID: f.standaloneQuiz(owner, false).ID,
		CourseID: &course.ID, StartTime: now.Add(time.Hour), EndTime: now.Add(4 * time.Hour), DurationMinutes: 45,
		MaxParticipants: 50, IsPublic: false, CertificateMinPercentage: &pct,
		Prizes: []dto.ContestPrizeInput{{RankFrom: 1, RankTo: 3, GrantCertificate: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	load := func() *model.Contest {
		t.Helper()
		c, err := repo.GetByID(ctx, created.ID)
		if err != nil || c == nil {
			t.Fatalf("reload: %v", err)
		}
		return c
	}
	before := load()

	// Only the title: every other field, required or optional, keeps its stored value.
	if _, err := s.UpdatePartial(ctx, created.ID, teacher, []byte(`{"title":"Renamed contest"}`)); err != nil {
		t.Fatal(err)
	}
	c := load()
	if c.Title != "Renamed contest" || c.BannerURL == nil || *c.BannerURL != banner || c.Description == nil || *c.Description != desc ||
		c.CourseID == nil || *c.CourseID != course.ID || c.CertificateMinPercentage == nil || !c.CertificateMinPercentage.Equal(pct) ||
		c.IsPublic || c.MaxParticipants != 50 || c.DurationMinutes == nil || *c.DurationMinutes != 45 ||
		!c.StartTime.Equal(before.StartTime) || !c.EndTime.Equal(before.EndTime) || c.QuizID == nil || *c.QuizID != *before.QuizID ||
		len(c.Prizes) != 1 || c.Prizes[0].RankTo != 3 || !c.Prizes[0].GrantCertificate {
		t.Fatalf("title-only update changed other fields: %+v", c)
	}

	// "prizes": null keeps the list; "" clears banner_url (stored NULL, not "").
	if _, err := s.UpdatePartial(ctx, created.ID, teacher, []byte(`{"banner_url":"","prizes":null}`)); err != nil {
		t.Fatal(err)
	}
	if c = load(); c.BannerURL != nil || len(c.Prizes) != 1 || c.Description == nil {
		t.Fatalf("banner_url \"\" must clear only the banner: banner=%v prizes=%d", c.BannerURL, len(c.Prizes))
	}

	// Explicit null / [] clears, as the web form sends for emptied fields.
	if _, err := s.UpdatePartial(ctx, created.ID, teacher,
		[]byte(`{"description":null,"course_id":null,"certificate_min_percentage":null,"prizes":[],"is_public":true}`)); err != nil {
		t.Fatal(err)
	}
	if c = load(); c.Description != nil || c.CourseID != nil || c.CertificateMinPercentage != nil || len(c.Prizes) != 0 || !c.IsPublic ||
		c.Title != "Renamed contest" {
		t.Fatalf("explicit clears not applied: %+v", c)
	}

	// The merged request is validated like a full one.
	var ve *ContestValidationError
	if _, err := s.UpdatePartial(ctx, created.ID, teacher, []byte(`{"title":"x"}`)); !errors.As(err, &ve) || ve.Errors[0].Field != "title" {
		t.Fatalf("short title: %v", err)
	}
	if _, err := s.UpdatePartial(ctx, created.ID, teacher, []byte(`{"banner_url":"javascript:alert(1)"}`)); !errors.As(err, &ve) {
		t.Fatalf("unsafe banner: %v", err)
	}
	if _, err := s.UpdatePartial(ctx, created.ID, teacher, []byte(`{"title":`)); !errors.As(err, &ve) || ve.Errors[0].Field != "body" {
		t.Fatalf("broken json: %v", err)
	}
	if c = load(); c.Title != "Renamed contest" {
		t.Fatalf("rejected update was written: %q", c.Title)
	}
}

func TestContestUpdatePartial_CodingKeepsProblems(t *testing.T) {
	f := newContestFixture(t)
	ctx := context.Background()
	owner := f.user("partial-code-owner")
	repo := repository.NewContestRepository(f.db)
	s := NewContestService(repo, nil, nil, nil)
	now := time.Now()
	s.SetClock(func() time.Time { return now })
	teacher := &ContestActor{UserID: owner, ActiveRole: "TEACHER"}
	problem := func(title string) dto.ContestCodeProblemInput {
		return dto.ContestCodeProblemInput{Title: title, Description: "Read two integers", Difficulty: "EASY", Points: 100, TimeLimit: 2, MemoryLimit: 128,
			Tests: []dto.ContestCodeTest{{Input: "2 3", ExpectedOutput: "5"}, {Input: "secret", ExpectedOutput: "hidden-answer", Hidden: true}}}
	}
	created, err := s.Create(ctx, teacher, &dto.ContestUpsertRequest{Title: "Code partial", Type: "CODING",
		Problems: []dto.ContestCodeProblemInput{problem("First"), problem("Second")},
		StartTime: now.Add(time.Hour), EndTime: now.Add(4 * time.Hour), DurationMinutes: 60, IsPublic: true})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.UpdatePartial(ctx, created.ID, teacher, []byte(`{"title":"Code partial renamed"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Title != "Code partial renamed" || len(res.Problems) != 2 || res.Problems[0].Title != "First" || res.Problems[1].Title != "Second" ||
		len(res.Problems[0].Tests) != 2 || !res.Problems[0].Tests[1].Hidden || res.Problems[0].Tests[1].ExpectedOutput != "hidden-answer" {
		t.Fatalf("problems not kept in order with hidden tests: %+v", res.Problems)
	}
	if _, err := s.UpdatePartial(ctx, created.ID, teacher, []byte(`{"problems":[]}`)); err == nil {
		t.Fatal("coding contest without problems must be rejected")
	}
}
