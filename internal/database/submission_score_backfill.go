package database

// submission_score_backfill.go — submissions.score (passed*100/total less the late penalty) is stored with
// every verdict since the late-penalty change. Older rows get it once from their own columns, with the same
// rule as model.SubmissionScoreSQL. Idempotent; runs once per DB (runDataMigrationOnce).

import (
	"fmt"

	"gorm.io/gorm"
	"study.com/v1/internal/model"
)

const submissionScoreBackfillName = "submission_score_backfill"

// runSubmissionScoreBackfill runs in RunPostMigrations, after AutoMigrate added submissions.score.
func runSubmissionScoreBackfill(db *gorm.DB) error {
	err := runDataMigrationOnce(db, submissionScoreBackfillName, func(tx *gorm.DB) error {
		return tx.Exec("UPDATE submissions SET score = " + model.SubmissionScoreSQL + " WHERE total_test_cases > 0").Error
	})
	if err != nil {
		return fmt.Errorf("post-migration %q failed: %w", submissionScoreBackfillName, err)
	}
	return nil
}
