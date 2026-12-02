package main

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type backupGoalDetails struct {
	goalDetails
	Reviews []struct {
		Week       string `json:"week"`
		Reflection string `json:"reflection"`
		Next       string `json:"next"`
		StepID     string `json:"stepId,omitempty"`
	} `json:"reviews,omitempty"`
	Measurements []struct {
		ID    string   `json:"id"`
		Date  string   `json:"date"`
		Value *float64 `json:"value"`
	} `json:"measurements,omitempty"`
}

type backupGoal struct {
	backupGoalDetails
	ID    string `json:"id"`
	Steps []struct {
		goalStepInput
		Done *bool `json:"done"`
	} `json:"steps"`
}

func validateBackupGoals(goals []backupGoal) *backupIssue {
	goalIDs := make(map[string]bool, len(goals))
	for i := range goals {
		goal := &goals[i]
		if !recordID.MatchString(goal.ID) || goal.Steps == nil || !goal.validate() {
			return &backupIssue{Code: "invalid_backup_goal", Section: "goals", Position: i + 1}
		}
		if goalIDs[goal.ID] {
			return &backupIssue{Code: "duplicate_backup_goal_id", Section: "goals", Position: i + 1, ID: goal.ID}
		}
		goalIDs[goal.ID] = true
		stepIDs := make(map[string]bool, len(goal.Steps))
		for j := range goal.Steps {
			step := &goal.Steps[j]
			issue := backupIssue{Section: "goalSteps", Position: j + 1, GoalPosition: i + 1, ParentID: goal.ID}
			if step.Done == nil || !recordID.MatchString(step.ID) {
				issue.Code = "invalid_backup_goal_step"
				return &issue
			}
			step.goalStepInput.Done = *step.Done
			issue.ID = step.ID
			if !step.goalStepInput.validate() {
				issue.Code = "invalid_backup_goal_step"
				return &issue
			}
			if stepIDs[step.ID] {
				issue.Code = "duplicate_backup_goal_step_id"
				return &issue
			}
			stepIDs[step.ID] = true
		}
		for _, review := range goal.Reviews {
			if !validDate(review.Week) || !validGoalText(review.Reflection, 500) || !validGoalText(review.Next, 100) ||
				(review.StepID != "" && !recordID.MatchString(review.StepID)) {
				return &backupIssue{Code: "invalid_backup_goal_review", Section: "goals", Position: i + 1, ID: goal.ID}
			}
		}
		measureIDs := make(map[string]bool, len(goal.Measurements))
		for _, measurement := range goal.Measurements {
			if !recordID.MatchString(measurement.ID) || measureIDs[measurement.ID] ||
				!validDate(measurement.Date) || measurement.Value == nil {
				return &backupIssue{Code: "invalid_backup_goal_measurement", Section: "goals", Position: i + 1, ID: goal.ID}
			}
			measureIDs[measurement.ID] = true
		}
	}
	return nil
}

type goalImportKey struct {
	GoalID string
	StepID string
}

func importBackupGoals(ctx context.Context, tx pgx.Tx, userID string, goals []backupGoal, result *importResult) error {
	if len(goals) == 0 {
		return nil
	}
	goalIDs := make([]string, 0, len(goals))
	for _, goal := range goals {
		goalIDs = append(goalIDs, goal.ID)
	}
	rows, err := tx.Query(ctx, `SELECT goal_id,step_id FROM imported_goal_records
		WHERE user_id=$1::text::uuid AND goal_id=ANY($2::text[])`, userID, goalIDs)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowToStructByPos[goalImportKey])
	if err != nil {
		return err
	}
	seen := make(map[goalImportKey]bool, len(keys))
	for _, key := range keys {
		seen[key] = true
	}
	var batch pgx.Batch
	processedGoals := make([]string, 0)
	processedSteps := make([]string, 0)
	// The goal list is newest first. Insert goals in reverse so it matches the backup.
	for i := len(goals) - 1; i >= 0; i-- {
		goal := goals[i]
		if !seen[goalImportKey{GoalID: goal.ID}] {
			batch.Queue(`INSERT INTO goals (user_id,id,details) VALUES ($1::text::uuid,$2,$3::jsonb)
				ON CONFLICT (user_id,id) DO NOTHING`, userID, goal.ID, goal.backupGoalDetails).
				Exec(countImportedRecords(&result.Goals))
			processedGoals = append(processedGoals, goal.ID)
			processedSteps = append(processedSteps, "")
		} else {
			result.Goals.Skipped++
		}
	}
	if batch.Len() > 0 {
		if err := tx.SendBatch(ctx, &batch).Close(); err != nil {
			return err
		}
	}
	// Hold parents until commit so a simultaneous delete cannot reject a valid child import.
	rows, err = tx.Query(ctx, `SELECT id FROM goals WHERE user_id=$1::text::uuid AND id=ANY($2::text[])
		ORDER BY id FOR KEY SHARE`, userID, goalIDs)
	if err != nil {
		return err
	}
	existing, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	present := make(map[string]bool, len(existing))
	for _, id := range existing {
		present[id] = true
	}
	var stepBatch pgx.Batch
	for _, goal := range goals {
		for _, source := range goal.Steps {
			step := source.goalStepInput
			if !present[goal.ID] || seen[goalImportKey{GoalID: goal.ID, StepID: step.ID}] {
				result.GoalSteps.Skipped++
				continue
			}
			stepBatch.Queue(insertGoalStepSQL+` ON CONFLICT (user_id,goal_id,id) DO NOTHING`,
				userID, goal.ID, step.ID, step.Text, step.Date, step.Done, step.DoneAt, step.Milestone).
				Exec(countImportedRecords(&result.GoalSteps))
			processedGoals = append(processedGoals, goal.ID)
			processedSteps = append(processedSteps, step.ID)
		}
	}
	if stepBatch.Len() > 0 {
		if err := tx.SendBatch(ctx, &stepBatch).Close(); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO imported_goal_records (user_id,goal_id,step_id)
		SELECT $1::text::uuid,goal_id,step_id FROM unnest($2::text[],$3::text[]) AS input(goal_id,step_id)
		ON CONFLICT (user_id,goal_id,step_id) DO NOTHING`, userID, processedGoals, processedSteps)
	return err
}

func countImportedRecords(count *importCount) func(pgconn.CommandTag) error {
	return func(tag pgconn.CommandTag) error {
		if tag.RowsAffected() == 0 {
			count.Skipped++
		} else {
			count.Created++
		}
		return nil
	}
}
