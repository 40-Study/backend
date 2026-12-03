package service

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
	"study.com/v1/internal/utils"
)

// PUT /contests/:id is a partial update. The body is decoded ON TOP OF the contest's current
// values, so the semantics per JSON key are:
//   - key absent            -> keep the stored value (any field, required or optional);
//   - null                  -> clear an optional field (description, banner_url, course_id,
//     certificate_min_percentage); null on a non-nullable field keeps it;
//   - "" or blank string    -> clears description / banner_url (stored as NULL);
//   - prizes / problems     -> absent or null keeps the stored list, [] clears it, a list replaces it.
// The merged request then goes through the same struct-tag and business validation as Create, so a
// partial body can never produce a contest that a full body could not.

// UpdatePartial merges body onto the stored contest and saves it via Update.
func (s *ContestService) UpdatePartial(ctx context.Context, id uuid.UUID, actor *ContestActor, body []byte) (*dto.ContestManageDTO, error) {
	c, err := s.loadForManage(ctx, id, actor, false)
	if err != nil {
		return nil, err
	}
	if !isOneOf(c.Status, editableStatuses) {
		return nil, ErrContestInvalidStatus
	}
	req := contestToUpsertRequest(c)
	// Lists are decoded into nil slices: encoding/json reuses the backing array of a non-empty
	// slice, which would leak stale fields of stored prizes/problems into the new elements.
	storedPrizes, storedProblems := req.Prizes, req.Problems
	req.Prizes, req.Problems = nil, nil
	if err := json.Unmarshal(body, req); err != nil {
		return nil, &ContestValidationError{Errors: []utils.ValidationError{{Field: "body", Tag: "json", Message: "Invalid request body"}}}
	}
	if req.Prizes == nil {
		req.Prizes = storedPrizes
	}
	if req.Problems == nil {
		req.Problems = storedProblems
	}
	clearBlankOptionalText(req)
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return nil, &ContestValidationError{Errors: errs}
	}
	return s.Update(ctx, id, actor, req)
}

// contestToUpsertRequest is the inverse of upsertValues/prizeModels/codeProblemModels: the request
// that, sent in full, would store exactly the contest's current state.
func contestToUpsertRequest(c *model.Contest) *dto.ContestUpsertRequest {
	req := &dto.ContestUpsertRequest{
		Title: c.Title, Description: c.Description, BannerURL: c.BannerURL, Type: string(c.Type),
		CourseID: c.CourseID, StartTime: c.StartTime, EndTime: c.EndTime, MaxParticipants: c.MaxParticipants,
		IsPublic: c.IsPublic, CertificateMinPercentage: c.CertificateMinPercentage,
		Prizes: make([]dto.ContestPrizeInput, 0, len(c.Prizes)),
	}
	if c.QuizID != nil {
		req.QuizID = *c.QuizID
	}
	if c.DurationMinutes != nil {
		req.DurationMinutes = *c.DurationMinutes
	}
	for _, p := range c.Prizes {
		req.Prizes = append(req.Prizes, dto.ContestPrizeInput{RankFrom: p.RankFrom, RankTo: p.RankTo,
			GrantCertificate: p.GrantCertificate, VoucherID: p.VoucherID})
	}
	problems := append([]model.ContestProblem(nil), c.Problems...)
	sort.SliceStable(problems, func(i, j int) bool { return problems[i].DisplayOrder < problems[j].DisplayOrder })
	for _, p := range problems {
		in := dto.ContestCodeProblemInput{Title: p.Title, Description: p.Description, Difficulty: string(p.Difficulty), Points: p.Points}
		if p.TimeLimit != nil {
			in.TimeLimit = *p.TimeLimit
		}
		if p.MemoryLimit != nil {
			in.MemoryLimit = *p.MemoryLimit
		}
		_ = json.Unmarshal(p.TestCases, &in.Tests)
		req.Problems = append(req.Problems, in)
	}
	return req
}

// clearBlankOptionalText turns a blank description/banner_url into NULL, so "" is an explicit clear
// (same stored result as null) instead of an empty string that the UI would render as a broken image.
func clearBlankOptionalText(req *dto.ContestUpsertRequest) {
	for _, p := range []**string{&req.Description, &req.BannerURL} {
		if *p != nil && strings.TrimSpace(**p) == "" {
			*p = nil
		}
	}
}
