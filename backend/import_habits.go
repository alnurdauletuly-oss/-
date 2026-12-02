package main

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

type backupHabit struct {
	habitDetails
	ID     string   `json:"id"`
	Done   []string `json:"done"`
	Paused []string `json:"paused"`
}

func validateBackupHabits(habits []backupHabit) *backupIssue {
	ids := make(map[string]bool, len(habits))
	for i := range habits {
		habit := &habits[i]
		if !recordID.MatchString(habit.ID) || !habit.validate() || habit.Done == nil {
			return &backupIssue{Code: "invalid_backup_habit", Section: "habits", Position: i + 1}
		}
		if ids[habit.ID] {
			return &backupIssue{Code: "duplicate_backup_habit_id", Section: "habits", Position: i + 1, ID: habit.ID}
		}
		ids[habit.ID] = true
		for _, dates := range [][]string{habit.Done, habit.Paused} {
			for _, date := range dates {
				if !validDate(date) {
					return &backupIssue{Code: "invalid_backup_habit_date", Section: "habits", Position: i + 1, ID: habit.ID}
				}
			}
			slices.Sort(dates)
		}
		habit.Done = slices.Compact(habit.Done)
		habit.Paused = slices.Compact(habit.Paused)
		if habit.Paused == nil {
			habit.Paused = []string{}
		}
	}
	return nil
}

func importBackupHabits(ctx context.Context, tx pgx.Tx, userID string, habits []backupHabit, count *importCount) error {
	if len(habits) == 0 {
		return nil
	}
	ids := make([]string, 0, len(habits))
	for _, habit := range habits {
		ids = append(ids, habit.ID)
	}
	rows, err := tx.Query(ctx, `SELECT habit_id FROM imported_habit_records
		WHERE user_id=$1::text::uuid AND habit_id=ANY($2::text[])`, userID, ids)
	if err != nil {
		return err
	}
	processed, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(processed))
	for _, id := range processed {
		seen[id] = true
	}

	var batch pgx.Batch
	for _, habit := range habits {
		if seen[habit.ID] {
			continue
		}
		batch.Queue(insertHabitSQL+` ON CONFLICT (user_id,id) DO NOTHING`,
			habitInsertArgs(userID, habit.ID, habit.habitDetails, habit.Done, habit.Paused)...).Exec(countImportedRecords(count))
	}
	if batch.Len() > 0 {
		if err := tx.SendBatch(ctx, &batch).Close(); err != nil {
			return err
		}
	}
	count.Skipped = len(habits) - count.Created
	_, err = tx.Exec(ctx, `INSERT INTO imported_habit_records (user_id,habit_id)
		SELECT $1::text::uuid,id FROM unnest($2::text[]) AS id ON CONFLICT (user_id,habit_id) DO NOTHING`, userID, ids)
	return err
}
