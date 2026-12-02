package main

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5"
)

const goalStepExists = `SELECT EXISTS(SELECT 1 FROM goal_steps WHERE user_id=$1::text::uuid AND goal_id=$2 AND id=$3)`

type goalStepWriter interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

const insertGoalStepSQL = `INSERT INTO goal_steps AS s (user_id,goal_id,id,text,scheduled_date,done,completed_date,milestone)
	VALUES ($1::text::uuid,$2,$3,$4,NULLIF($5,'')::date,$6,NULLIF($7,'')::date,$8)`

func insertGoalStep(ctx context.Context, db goalStepWriter, userID, goalID string, input goalStepInput) pgx.Row {
	if input.ID == "" {
		input.ID = newRecordID()
	}
	return db.QueryRow(ctx, insertGoalStepSQL+` RETURNING `+goalStepJSON,
		userID, goalID, input.ID, input.Text, input.Date, input.Done, input.DoneAt, input.Milestone)
}

func (app *application) createGoalStep(w http.ResponseWriter, r *http.Request, account user) {
	goalID := r.PathValue("goalId")
	if !recordID.MatchString(goalID) {
		fail(w, http.StatusNotFound, "goal_not_found")
		return
	}
	var input goalStepInput
	if !readJSON(w, r, &input) {
		return
	}
	if !input.validate() {
		fail(w, http.StatusBadRequest, "invalid_goal_step")
		return
	}
	var result json.RawMessage
	err := insertGoalStep(r.Context(), app.db, account.ID, goalID, input).Scan(&result)
	writeRecordJSON(w, http.StatusCreated, "goal_step", result, err)
}

func (app *application) updateGoalStep(w http.ResponseWriter, r *http.Request, account user) {
	version, ok := recordVersion(w, r, "goal_step")
	if !ok {
		return
	}
	goalID, id := r.PathValue("goalId"), r.PathValue("id")
	if !recordID.MatchString(goalID) {
		fail(w, http.StatusNotFound, "goal_not_found")
		return
	}
	var input goalStepInput
	if !readJSON(w, r, &input) {
		return
	}
	if !input.validate() || (input.ID != "" && input.ID != id) {
		fail(w, http.StatusBadRequest, "invalid_goal_step")
		return
	}
	var result json.RawMessage
	err := app.db.QueryRow(r.Context(), `UPDATE goal_steps AS s SET text=$5,scheduled_date=NULLIF($6,'')::date,
		done=$7,completed_date=NULLIF($8,'')::date,milestone=$9,version=version+1
		WHERE user_id=$1::text::uuid AND goal_id=$2 AND id=$3 AND version=$4 RETURNING `+goalStepJSON,
		account.ID, goalID, id, version, input.Text, input.Date, input.Done, input.DoneAt, input.Milestone).Scan(&result)
	app.writeRecordChange(w, r, "goal_step", result, err, goalStepExists, account.ID, goalID, id)
}

func (app *application) deleteGoalStep(w http.ResponseWriter, r *http.Request, account user) {
	version, ok := recordVersion(w, r, "goal_step")
	if !ok {
		return
	}
	goalID, id := r.PathValue("goalId"), r.PathValue("id")
	if !recordID.MatchString(goalID) {
		fail(w, http.StatusNotFound, "goal_not_found")
		return
	}
	var deleted string
	err := app.db.QueryRow(r.Context(), `DELETE FROM goal_steps
		WHERE user_id=$1::text::uuid AND goal_id=$2 AND id=$3 AND version=$4 RETURNING id`,
		account.ID, goalID, id, version).Scan(&deleted)
	app.writeRecordChange(w, r, "goal_step", nil, err, goalStepExists, account.ID, goalID, id)
}

func (app *application) calendarGoalSteps(w http.ResponseWriter, r *http.Request, account user) {
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if !validDate(from) || !validDate(to) || from > to {
		fail(w, http.StatusBadRequest, "invalid_date_range")
		return
	}
	app.listRecordJSON(w, r, `SELECT jsonb_build_object(
		'goal',jsonb_build_object('id',g.id,'title',g.details->>'title'),'step',`+goalStepJSON+`)
		FROM goal_steps s JOIN goals g ON (g.user_id,g.id)=(s.user_id,s.goal_id)
		WHERE s.user_id=$1::text::uuid AND s.scheduled_date BETWEEN $2::text::date AND $3::text::date
		ORDER BY s.scheduled_date,g.added_order DESC,s.added_order`, account.ID, from, to)
}
