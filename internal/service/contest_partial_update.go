package service

import (
	"context"
	"encoding/json"
	"fmt"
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
// partial body can never produce a contest that a full body could not, except that prizes/problems
// absent from the body are kept as stored without being re-validated or rewritten.

// UpdatePartial merges body onto the stored contest (read, merge and write under one row lock).
func (s *ContestService) UpdatePartial(ctx context.Context, id uuid.UUID, actor *ContestActor, body []byte) (*dto.ContestManageDTO, error) {
	return s.updateLocked(ctx, id, actor, func(c *model.Contest) (contestEdit, error) {
		return mergeContestBody(c, body)
	})
}

// mergeContestBody decodes body on top of the contest's current values. Lists absent from the body
// are kept as stored and flagged so Update neither re-validates nor rewrites them.
func mergeContestBody(c *model.Contest, body []byte) (contestEdit, error) {
	req, err := contestToUpsertRequest(c)
	if err != nil {
		return contestEdit{}, err
	}
	// Lists are decoded into nil slices: encoding/json reuses the backing array of a non-empty
	// slice, which would leak stale fields of stored prizes/problems into the new elements.
	storedPrizes, storedProblems := req.Prizes, req.Problems
	req.Prizes, req.Problems = nil, nil
	if err := json.Unmarshal(body, req); err != nil {
		return contestEdit{}, &ContestValidationError{Errors: []utils.ValidationError{{Field: "body", Tag: "json", Message: "Invalid request body"}}}
	}
	edit := contestEdit{req: req, prizes: req.Prizes != nil, problems: req.Problems != nil}
	if !edit.prizes {
		req.Prizes = storedPrizes
	}
	if !edit.problems {
		req.Problems = storedProblems
	}
	clearBlankOptionalText(req)
	if errs := utils.ValidateStruct(req); len(errs) > 0 {
		return contestEdit{}, &ContestValidationError{Errors: errs}
	}
	return edit, nil
}

// contestToUpsertRequest is the inverse of upsertValues/prizeModels/codeProblemModels: the request
// that, sent in full, would store exactly the contest's current state. NULL judge limits take the
// same defaults codeProblemDTO shows (5 s, 128 MB).
func contestToUpsertRequest(c *model.Contest) (*dto.ContestUpsertRequest, error) {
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
		in := dto.ContestCodeProblemInput{Title: p.Title, Description: p.Description, Difficulty: string(p.Difficulty), Points: p.Points,
			TimeLimit: 5, MemoryLimit: 128}
		if p.TimeLimit != nil {
			in.TimeLimit = *p.TimeLimit
		}
		if p.MemoryLimit != nil {
			in.MemoryLimit = *p.MemoryLimit
		}
		if err := json.Unmarshal(p.TestCases, &in.Tests); err != nil {
			return nil, fmt.Errorf("contest problem %s: stored test cases unreadable: %w", p.ID, err)
		}
		req.Problems = append(req.Problems, in)
	}
	return req, nil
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
