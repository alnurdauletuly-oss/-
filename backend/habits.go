package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

type habitDetails struct {
	Name        string  `json:"name"`
	Days        []int16 `json:"days"`
	Created     string  `json:"created,omitempty"`
	Color       string  `json:"color,omitempty"`
	Description string  `json:"description,omitempty"`
	Trigger     string  `json:"trigger,omitempty"`
}

var habitColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (h *habitDetails) validate() bool {
	h.Name = strings.TrimSpace(h.Name)
	if h.Name == "" || !validGoalText(h.Name, 90) || h.Days == nil ||
		(h.Created != "" && !validDate(h.Created)) || (h.Color != "" && !habitColorPattern.MatchString(h.Color)) ||
		!validGoalText(h.Description, 240) || !validGoalText(h.Trigger, 120) {
		return false
	}
	for _, day := range h.Days {
		if day < 0 || day > 6 {
			return false
		}
	}
	slices.Sort(h.Days)
	h.Days = slices.Compact(h.Days)
	return true
}

const habitJSON = `jsonb_strip_nulls(jsonb_build_object('id',id,'name',name,'days',days,
	'created',to_char(created_date,'YYYY-MM-DD'),'color',NULLIF(color,''),'description',NULLIF(description,''),
	'trigger',NULLIF(trigger,''),'done',done_dates,'paused',paused_dates,'version',version))`

const habitExists = `SELECT EXISTS(SELECT 1 FROM habits WHERE user_id=$1::text::uuid AND id=$2)`

const insertHabitSQL = `INSERT INTO habits (user_id,id,name,days,created_date,color,description,trigger,done_dates,paused_dates)
	VALUES ($1::text::uuid,$2,$3,$4,NULLIF($5,'')::date,$6,$7,$8,$9::text[]::date[],$10::text[]::date[])`

func habitInsertArgs(userID, id string, details habitDetails, done, paused []string) []any {
	return []any{userID, id, details.Name, details.Days, details.Created, details.Color, details.Description, details.Trigger, done, paused}
}

func (app *application) listHabits(w http.ResponseWriter, r *http.Request, account user) {
	app.listRecordJSON(w, r, `SELECT `+habitJSON+` FROM habits WHERE user_id=$1::text::uuid ORDER BY workspace_order NULLS LAST,added_order`, account.ID)
}

func (app *application) getHabit(w http.ResponseWriter, r *http.Request, account user) {
	id := r.PathValue("id")
	if !recordID.MatchString(id) {
		fail(w, http.StatusNotFound, "habit_not_found")
		return
	}
	var result json.RawMessage
	err := app.db.QueryRow(r.Context(), `SELECT `+habitJSON+` FROM habits WHERE user_id=$1::text::uuid AND id=$2`, account.ID, id).Scan(&result)
	writeRecordJSON(w, http.StatusOK, "habit", result, err)
}

func (app *application) createHabit(w http.ResponseWriter, r *http.Request, account user) {
	var input struct {
		habitDetails
		ID string `json:"id"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if !input.validate() || len(input.Days) == 0 || (input.ID != "" && !recordID.MatchString(input.ID)) {
		fail(w, http.StatusBadRequest, "invalid_habit")
		return
	}
	if input.ID == "" {
		input.ID = newRecordID()
	}
	var result json.RawMessage
	args := habitInsertArgs(account.ID, input.ID, input.habitDetails, []string{}, []string{})
	err := app.db.QueryRow(r.Context(), insertHabitSQL+` RETURNING `+habitJSON, args...).Scan(&result)
	writeRecordJSON(w, http.StatusCreated, "habit", result, err)
}

func (app *application) updateHabit(w http.ResponseWriter, r *http.Request, account user) {
	version, ok := recordVersion(w, r, "habit")
	if !ok {
		return
	}
	var details habitDetails
	if !readJSON(w, r, &details) {
		return
	}
	if !details.validate() {
		fail(w, http.StatusBadRequest, "invalid_habit")
		return
	}
	id := r.PathValue("id")
	var result json.RawMessage
	err := app.db.QueryRow(r.Context(), `UPDATE habits SET name=$4,days=$5,
		created_date=COALESCE(NULLIF($6,'')::date,created_date),color=$7,description=$8,trigger=$9,version=version+1
		WHERE user_id=$1::text::uuid AND id=$2 AND version=$3 RETURNING `+habitJSON,
		account.ID, id, version, details.Name, details.Days, details.Created, details.Color, details.Description, details.Trigger).Scan(&result)
	app.writeRecordChange(w, r, "habit", result, err, habitExists, account.ID, id)
}

func (app *application) changeHabitDay(w http.ResponseWriter, r *http.Request, account user) {
	version, ok := recordVersion(w, r, "habit")
	if !ok {
		return
	}
	date, id := r.PathValue("date"), r.PathValue("id")
	var input struct {
		Done   *bool `json:"done"`
		Paused *bool `json:"paused"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if !validDate(date) || (input.Done == nil) == (input.Paused == nil) {
		fail(w, http.StatusBadRequest, "invalid_habit_day")
		return
	}
	ctx := r.Context()
	tx, err := app.db.Begin(ctx)
	if err != nil {
		databaseError(w, "begin habit day change", err)
		return
	}
	defer tx.Rollback(ctx)
	var actual int64
	var done, paused, scheduled bool
	err = tx.QueryRow(ctx, `SELECT version,d.day=ANY(done_dates),d.day=ANY(paused_dates),
		(created_date IS NULL OR d.day>=created_date) AND (extract(isodow FROM d.day)::int-1)=ANY(days)
		FROM habits CROSS JOIN (SELECT $3::text::date AS day) d WHERE user_id=$1::text::uuid AND id=$2 FOR UPDATE`,
		account.ID, id, date).Scan(&actual, &done, &paused, &scheduled)
	if err != nil {
		writeRecordJSON(w, http.StatusOK, "habit", nil, err)
		return
	}
	if actual != version {
		fail(w, http.StatusPreconditionFailed, "habit_version_conflict")
		return
	}
	column, enabled, current := "paused_dates", false, paused
	if input.Done != nil {
		column, enabled, current = "done_dates", *input.Done, done
		if enabled && !done && (paused || !scheduled) {
			fail(w, http.StatusUnprocessableEntity, "habit_day_not_available")
			return
		}
	} else {
		enabled = *input.Paused
		if enabled && (done || !paused && !scheduled) {
			fail(w, http.StatusUnprocessableEntity, "habit_day_not_available")
			return
		}
	}
	var result json.RawMessage
	if current == enabled {
		err = tx.QueryRow(ctx, `SELECT `+habitJSON+` FROM habits WHERE user_id=$1::text::uuid AND id=$2`, account.ID, id).Scan(&result)
	} else {
		err = tx.QueryRow(ctx, `UPDATE habits SET `+column+`=CASE WHEN $4::bool THEN array_append(`+column+`,$3::text::date)
			ELSE array_remove(`+column+`,$3::text::date) END,version=version+1
			WHERE user_id=$1::text::uuid AND id=$2 RETURNING `+habitJSON, account.ID, id, date, enabled).Scan(&result)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	writeRecordJSON(w, http.StatusOK, "habit", result, err)
}

func (app *application) deleteHabit(w http.ResponseWriter, r *http.Request, account user) {
	version, ok := recordVersion(w, r, "habit")
	if !ok {
		return
	}
	id, ctx := r.PathValue("id"), r.Context()
	tx, err := app.db.Begin(ctx)
	if err != nil {
		databaseError(w, "begin habit deletion", err)
		return
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `DELETE FROM habits WHERE user_id=$1::text::uuid AND id=$2 AND version=$3`, account.ID, id, version)
	if err == nil && tag.RowsAffected() == 0 {
		err = pgx.ErrNoRows
	}
	if errors.Is(err, pgx.ErrNoRows) {
		_ = tx.Rollback(ctx)
		app.writeRecordChange(w, r, "habit", nil, err, habitExists, account.ID, id)
		return
	}
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE goals SET details=details - CASE WHEN details->>'habitId'=$2 THEN 'habitId' ELSE '' END
			|| CASE WHEN (details->'habitIds') ? $2 THEN jsonb_build_object('habitIds',(details->'habitIds') - $2::text)
			   ELSE '{}'::jsonb END,version=version+1
			WHERE user_id=$1::text::uuid AND (details->>'habitId'=$2 OR (details->'habitIds') ? $2)`, account.ID, id)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	writeRecordJSON(w, http.StatusNoContent, "habit", nil, err)
}
