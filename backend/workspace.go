package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const workspaceSnapshot = `SELECT COALESCE((SELECT data FROM workspace_extras WHERE user_id=$1::text::uuid),'{}') ||
	jsonb_build_object(
	'events', COALESCE((SELECT jsonb_agg(jsonb_build_object(
		'id',id,'name',name,'date',to_char(event_date,'YYYY-MM-DD'),
		'time',CASE WHEN extract(second FROM event_time)=0 THEN left(event_time::text,5) ELSE event_time::text END,'version',version)
		ORDER BY event_date,event_time,id) FROM events WHERE user_id=$1::text::uuid),'[]'),
	'tasks', COALESCE((SELECT jsonb_agg(jsonb_strip_nulls(jsonb_build_object(
		'id',id,'name',name,'date',to_char(task_date,'YYYY-MM-DD'),
		'time',CASE WHEN extract(second FROM task_time)=0 THEN left(task_time::text,5) ELSE task_time::text END,
		'parentId',parent_id,'project',project,'priority',priority,'done',done,'doneLate',done_late,
		'featured',featured,'manualOrder',manual_order,'copiedFromTaskId',copied_from_task_id,'version',version))
		ORDER BY added_order) FROM tasks WHERE user_id=$1::text::uuid),'[]'),
	'taskOrder', COALESCE((SELECT task_order FROM planner_preferences WHERE user_id=$1::text::uuid),'priority'),
	'goals', COALESCE((SELECT jsonb_agg(` + goalJSON + ` ORDER BY g.added_order DESC) FROM goals g WHERE g.user_id=$1::text::uuid),'[]'),
	'habits', COALESCE((SELECT jsonb_agg(` + habitJSON + ` ORDER BY workspace_order NULLS LAST,added_order) FROM habits WHERE user_id=$1::text::uuid),'[]'),
	'journal', COALESCE((SELECT jsonb_object_agg(to_char(entry_date,'YYYY-MM-DD'),details || jsonb_build_object('version',version))
		FROM journal_entries WHERE user_id=$1::text::uuid),'{}'))`

func workspaceTag(data json.RawMessage) string {
	return fmt.Sprintf(`"%x"`, sha256.Sum256(data))
}

func (app *application) getWorkspace(w http.ResponseWriter, r *http.Request, account user) {
	var data json.RawMessage
	if err := app.db.QueryRow(r.Context(), workspaceSnapshot, account.ID).Scan(&data); err != nil {
		databaseError(w, "load workspace", err)
		return
	}
	w.Header().Set("ETag", workspaceTag(data))
	respond(w, http.StatusOK, data)
}

func (app *application) putWorkspace(w http.ResponseWriter, r *http.Request, account user) {
	match := r.Header.Get("If-Match")
	if match == "" {
		fail(w, http.StatusPreconditionRequired, "workspace_version_required")
		return
	}
	backup := jospatBackup{Format: "jospat-backup", Version: 1}
	if !readJSONBody(w, r, &backup.Data, backupBodyLimit, false) {
		return
	}
	if issue := backup.validate(); issue != nil {
		respond(w, http.StatusUnprocessableEntity, issue)
		return
	}
	refs, noteIssue := noteReferences(backup.Data.Notes)
	if noteIssue != nil {
		respond(w, http.StatusUnprocessableEntity, noteIssue)
		return
	}
	if backup.Data.TaskOrder == "" {
		backup.Data.TaskOrder = "priority"
	}
	var counts importResult
	after, _, issue := mergeBackupTasks(&taskPlanner{order: backup.Data.TaskOrder}, backup.Data.Tasks, nil, &counts)
	if issue != nil {
		respond(w, http.StatusUnprocessableEntity, issue)
		return
	}
	if counts.FeaturedConflicts > 0 {
		fail(w, http.StatusUnprocessableEntity, "multiple_featured_tasks")
		return
	}

	ctx := r.Context()
	tx, err := app.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		databaseError(w, "begin workspace save", err)
		return
	}
	defer tx.Rollback(ctx)
	if err = lockPlanner(ctx, tx, account.ID); err != nil {
		writeWorkspaceError(w, err)
		return
	}
	var current json.RawMessage
	if err = tx.QueryRow(ctx, workspaceSnapshot, account.ID).Scan(&current); err != nil {
		writeWorkspaceError(w, err)
		return
	}
	if match != workspaceTag(current) {
		fail(w, http.StatusPreconditionFailed, "workspace_conflict")
		return
	}
	if noteIssue, err = checkNoteFiles(ctx, tx, account.ID, refs); err != nil {
		writeWorkspaceError(w, err)
		return
	} else if noteIssue != nil {
		respond(w, http.StatusUnprocessableEntity, noteIssue)
		return
	}
	previous := append(json.RawMessage(nil), current...)
	if err = storeWorkspace(ctx, tx, account.ID, backup.Data, after); err == nil {
		err = tx.QueryRow(ctx, workspaceSnapshot, account.ID).Scan(&current)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		writeWorkspaceError(w, err)
		return
	}
	if app.pilotEnabled(r) && r.Header.Get("X-Jospat-Pilot") != "" {
		app.recordPilot(r, r.Header.Get("X-Jospat-Pilot"), account.ID, "tasks", pilotTaskActions(readPilotTasks(previous), readPilotTasks(current), account.ID, slices.Collect(strings.SplitSeq(r.Header.Get("X-Jospat-Pilot-Manual"), ",")))...)
	}
	w.Header().Set("ETag", workspaceTag(current))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

func writeWorkspaceError(w http.ResponseWriter, err error) {
	var cause *pgconn.PgError
	if errors.As(err, &cause) && (cause.Code == "40001" || cause.Code == "40P01") {
		fail(w, http.StatusPreconditionFailed, "workspace_conflict")
		return
	}
	databaseError(w, "save workspace", err)
}

func storeWorkspace(ctx context.Context, tx pgx.Tx, userID string, data backupData, after *taskPlanner) error {
	before, err := loadPlanner(ctx, tx, userID)
	if err != nil {
		return err
	}
	versions := make(map[string]int64, len(before.tasks))
	for _, item := range before.tasks {
		versions[item.ID] = item.Version
	}
	for i := range after.tasks {
		after.tasks[i].Version = versions[after.tasks[i].ID]
	}
	if err = storePlanner(ctx, tx, userID, before, after); err != nil {
		return err
	}

	var batch pgx.Batch
	queueWorkspaceEvents(&batch, userID, data.Events)
	queueWorkspaceHabits(&batch, userID, data.Habits)
	queueWorkspaceGoals(&batch, userID, data.Goals)
	journal := make(map[string]journalDetails, len(data.Journal))
	for date, entry := range data.Journal {
		journal[date] = entry.journalDetails
	}
	batch.Queue(`DELETE FROM journal_entries WHERE user_id=$1::text::uuid AND NOT ($2::jsonb ? to_char(entry_date,'YYYY-MM-DD'))`, userID, journal)
	batch.Queue(insertJournalEntries+`
		SELECT $1::text::uuid,key::date,value FROM jsonb_each($2::jsonb)
		ON CONFLICT (user_id,entry_date) DO UPDATE SET details=EXCLUDED.details,version=nextval('journal_entry_versions')
		WHERE journal_entries.details IS DISTINCT FROM EXCLUDED.details`, userID, journal)
	if err = tx.SendBatch(ctx, &batch).Close(); err != nil {
		return err
	}
	return storeWorkspaceExtras(ctx, tx, userID, data.workspaceExtras)
}

func queueWorkspaceEvents(batch *pgx.Batch, userID string, events []eventInput) {
	ids := make([]string, 0, len(events))
	for _, item := range events {
		ids = append(ids, item.ID)
		batch.Queue(`INSERT INTO events AS e (user_id,id,name,event_date,event_time)
			VALUES ($1::text::uuid,$2,$3,$4::text::date,$5::text::time)
			ON CONFLICT (user_id,id) DO UPDATE SET name=EXCLUDED.name,event_date=EXCLUDED.event_date,
				event_time=EXCLUDED.event_time,version=e.version+1
			WHERE (e.name,e.event_date,e.event_time) IS DISTINCT FROM (EXCLUDED.name,EXCLUDED.event_date,EXCLUDED.event_time)`,
			userID, item.ID, item.Name, item.Date, item.Time)
	}
	batch.Queue(`DELETE FROM events WHERE user_id=$1::text::uuid AND NOT (id=ANY($2::text[]))`, userID, ids)
}

func queueWorkspaceHabits(batch *pgx.Batch, userID string, habits []backupHabit) {
	ids := make([]string, 0, len(habits))
	for i, item := range habits {
		ids = append(ids, item.ID)
		batch.Queue(insertHabitSQL+`
			ON CONFLICT (user_id,id) DO UPDATE SET name=EXCLUDED.name,days=EXCLUDED.days,
				created_date=EXCLUDED.created_date,color=EXCLUDED.color,description=EXCLUDED.description,
				trigger=EXCLUDED.trigger,done_dates=EXCLUDED.done_dates,paused_dates=EXCLUDED.paused_dates,version=habits.version+1
			WHERE (habits.name,habits.days,habits.created_date,habits.color,habits.description,habits.trigger,habits.done_dates,habits.paused_dates)
				IS DISTINCT FROM (EXCLUDED.name,EXCLUDED.days,EXCLUDED.created_date,EXCLUDED.color,EXCLUDED.description,
					EXCLUDED.trigger,EXCLUDED.done_dates,EXCLUDED.paused_dates)`,
			habitInsertArgs(userID, item.ID, item.habitDetails, item.Done, item.Paused)...)
		batch.Queue(`UPDATE habits SET workspace_order=$3 WHERE user_id=$1::text::uuid AND id=$2
			AND workspace_order IS DISTINCT FROM $3`, userID, item.ID, i)
	}
	batch.Queue(`DELETE FROM habits WHERE user_id=$1::text::uuid AND NOT (id=ANY($2::text[]))`, userID, ids)
}

func queueWorkspaceGoals(batch *pgx.Batch, userID string, goals []backupGoal) {
	ids := make([]string, 0, len(goals))
	for i := len(goals) - 1; i >= 0; i-- {
		item := goals[i]
		ids = append(ids, item.ID)
		batch.Queue(`INSERT INTO goals AS g (user_id,id,details) VALUES ($1::text::uuid,$2,$3::jsonb)
			ON CONFLICT (user_id,id) DO UPDATE SET details=EXCLUDED.details,version=g.version+1
			WHERE g.details IS DISTINCT FROM EXCLUDED.details`, userID, item.ID, item.backupGoalDetails)
		stepIDs := make([]string, 0, len(item.Steps))
		for _, entry := range item.Steps {
			step := entry.goalStepInput
			stepIDs = append(stepIDs, step.ID)
			batch.Queue(insertGoalStepSQL+` ON CONFLICT (user_id,goal_id,id) DO UPDATE SET text=EXCLUDED.text,
				scheduled_date=EXCLUDED.scheduled_date,done=EXCLUDED.done,completed_date=EXCLUDED.completed_date,
				milestone=EXCLUDED.milestone,version=s.version+1
				WHERE (s.text,s.scheduled_date,s.done,s.completed_date,s.milestone)
					IS DISTINCT FROM (EXCLUDED.text,EXCLUDED.scheduled_date,EXCLUDED.done,EXCLUDED.completed_date,EXCLUDED.milestone)`,
				userID, item.ID, step.ID, step.Text, step.Date, step.Done, step.DoneAt, step.Milestone)
		}
		batch.Queue(`DELETE FROM goal_steps WHERE user_id=$1::text::uuid AND goal_id=$2 AND NOT (id=ANY($3::text[]))`, userID, item.ID, stepIDs)
	}
	batch.Queue(`DELETE FROM goals WHERE user_id=$1::text::uuid AND NOT (id=ANY($2::text[]))`, userID, ids)
}
