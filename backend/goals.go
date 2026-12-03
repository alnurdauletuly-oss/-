package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type goalDetails struct {
	Title       string   `json:"title"`
	Criterion   string   `json:"criterion,omitempty"`
	Why         string   `json:"why,omitempty"`
	Mode        string   `json:"mode"`
	Date        string   `json:"date,omitempty"`
	CompletedAt string   `json:"completedAt,omitempty"`
	Target      *float64 `json:"target,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	StartDate   string   `json:"startDate,omitempty"`
	StartValue  *float64 `json:"startValue,omitempty"`
	HabitID     string   `json:"habitId,omitempty"`
	HabitIDs    []string `json:"habitIds,omitempty"`
}

type goalStepInput struct {
	ID        string `json:"id,omitempty"`
	Text      string `json:"text"`
	Date      string `json:"date,omitempty"`
	Done      bool   `json:"done"`
	DoneAt    string `json:"doneAt,omitempty"`
	Milestone *bool  `json:"milestone,omitempty"`
}

func (g *goalDetails) validate() bool {
	g.Title = strings.TrimSpace(g.Title)
	if g.Mode == "" {
		g.Mode = "stages"
	}
	for _, date := range []string{g.Date, g.CompletedAt, g.StartDate} {
		if date != "" && !validDate(date) {
			return false
		}
	}
	for _, id := range g.HabitIDs {
		if !recordID.MatchString(id) {
			return false
		}
	}
	return g.Title != "" && validGoalText(g.Title, 100) && validGoalText(g.Criterion, 180) &&
		validGoalText(g.Why, 180) && validGoalText(g.Unit, 32) && (g.HabitID == "" || recordID.MatchString(g.HabitID)) &&
		(g.Mode == "stages" || g.Mode == "finish" || g.Mode == "number" && g.Target != nil)
}

func (s *goalStepInput) validate() bool {
	s.Text = strings.TrimSpace(s.Text)
	return s.Text != "" && validGoalText(s.Text, 100) && (s.ID == "" || recordID.MatchString(s.ID)) &&
		(s.Date == "" || validDate(s.Date)) && (s.DoneAt == "" || s.Done && validDate(s.DoneAt))
}

func validGoalText(value string, max int) bool {
	return !strings.ContainsRune(value, 0) && utf8.RuneCountInString(value) <= max
}

const goalStepJSON = `jsonb_strip_nulls(jsonb_build_object(
	'id',s.id,'text',s.text,'date',to_char(s.scheduled_date,'YYYY-MM-DD'),'done',s.done,
	'doneAt',to_char(s.completed_date,'YYYY-MM-DD'),'milestone',s.milestone,'version',s.version))`

const goalJSON = `g.details || jsonb_build_object('id',g.id,'version',g.version,'steps',COALESCE(
	(SELECT jsonb_agg(` + goalStepJSON + ` ORDER BY s.added_order) FROM goal_steps s
	 WHERE s.user_id=g.user_id AND s.goal_id=g.id),'[]'::jsonb))`

const selectGoal = `SELECT ` + goalJSON + ` FROM goals g WHERE g.user_id=$1::text::uuid AND g.id=$2`

func (app *application) listGoals(w http.ResponseWriter, r *http.Request, account user) {
	app.listRecordJSON(w, r, `SELECT `+goalJSON+` FROM goals g WHERE g.user_id=$1::text::uuid ORDER BY g.added_order DESC`, account.ID)
}

func (app *application) getGoal(w http.ResponseWriter, r *http.Request, account user) {
	id := r.PathValue("id")
	if !recordID.MatchString(id) {
		fail(w, http.StatusNotFound, "goal_not_found")
		return
	}
	var result json.RawMessage
	err := app.db.QueryRow(r.Context(), selectGoal, account.ID, id).Scan(&result)
	writeRecordJSON(w, http.StatusOK, "goal", result, err)
}

func (app *application) createGoal(w http.ResponseWriter, r *http.Request, account user) {
	var input struct {
		goalDetails
		ID    string          `json:"id"`
		Steps []goalStepInput `json:"steps"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if !input.validate() || (input.ID != "" && !recordID.MatchString(input.ID)) {
		fail(w, http.StatusBadRequest, "invalid_goal")
		return
	}
	ids := make(map[string]bool, len(input.Steps))
	for i := range input.Steps {
		step := &input.Steps[i]
		if !step.validate() || step.ID != "" && ids[step.ID] {
			fail(w, http.StatusBadRequest, "invalid_goal_step")
			return
		}
		ids[step.ID] = true
	}
	if input.ID == "" {
		input.ID = newRecordID()
	}
	ctx := r.Context()
	tx, err := app.db.Begin(ctx)
	if err != nil {
		databaseError(w, "begin goal creation", err)
		return
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO goals (user_id,id,details) VALUES ($1::text::uuid,$2,$3::jsonb)`,
		account.ID, input.ID, input.goalDetails)
	if err != nil {
		writeRecordJSON(w, http.StatusCreated, "goal", nil, err)
		return
	}
	for _, step := range input.Steps {
		if err := insertGoalStep(ctx, tx, account.ID, input.ID, step).Scan(new(json.RawMessage)); err != nil {
			writeRecordJSON(w, http.StatusCreated, "goal_step", nil, err)
			return
		}
	}
	var result json.RawMessage
	if err = tx.QueryRow(ctx, selectGoal, account.ID, input.ID).Scan(&result); err == nil {
		err = tx.Commit(ctx)
	}
	writeRecordJSON(w, http.StatusCreated, "goal", result, err)
}

func (app *application) updateGoal(w http.ResponseWriter, r *http.Request, account user) {
	version, ok := recordVersion(w, r, "goal")
	if !ok {
		return
	}
	var input goalDetails
	if !readJSON(w, r, &input) {
		return
	}
	if !input.validate() {
		fail(w, http.StatusBadRequest, "invalid_goal")
		return
	}
	var result json.RawMessage
	id := r.PathValue("id")
	err := app.db.QueryRow(r.Context(), `WITH updated AS (
		UPDATE goals SET details=jsonb_strip_nulls(jsonb_build_object(
			'reviews',details->'reviews','measurements',details->'measurements')) || $4::jsonb,version=version+1
		WHERE user_id=$1::text::uuid AND id=$2 AND version=$3 RETURNING *
	) SELECT `+goalJSON+` FROM updated g`, account.ID, id, version, input).Scan(&result)
	app.writeRecordChange(w, r, "goal", result, err,
		`SELECT EXISTS(SELECT 1 FROM goals WHERE user_id=$1::text::uuid AND id=$2)`, account.ID, id)
}

func (app *application) deleteGoal(w http.ResponseWriter, r *http.Request, account user) {
	version, ok := recordVersion(w, r, "goal")
	if !ok {
		return
	}
	id := r.PathValue("id")
	var deleted string
	err := app.db.QueryRow(r.Context(), `DELETE FROM goals WHERE user_id=$1::text::uuid AND id=$2 AND version=$3 RETURNING id`,
		account.ID, id, version).Scan(&deleted)
	app.writeRecordChange(w, r, "goal", nil, err,
		`SELECT EXISTS(SELECT 1 FROM goals WHERE user_id=$1::text::uuid AND id=$2)`, account.ID, id)
}

func writeRecordJSON(w http.ResponseWriter, status int, kind string, body json.RawMessage, err error) {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, http.StatusNotFound, kind+"_not_found")
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		fail(w, http.StatusConflict, kind+"_id_exists")
	case pgErr != nil && pgErr.Code == "23503" && kind == "goal_step":
		fail(w, http.StatusNotFound, "goal_not_found")
	case err != nil:
		databaseError(w, "write or read "+kind, err)
	case status == http.StatusNoContent:
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
	default:
		respond(w, status, body)
	}
}

func (app *application) writeRecordChange(w http.ResponseWriter, r *http.Request, kind string, body json.RawMessage, err error, existsSQL string, args ...any) {
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		if checkErr := app.db.QueryRow(r.Context(), existsSQL, args...).Scan(&exists); checkErr != nil {
			databaseError(w, "check "+kind+" version", checkErr)
			return
		}
		if exists {
			fail(w, http.StatusPreconditionFailed, kind+"_version_conflict")
			return
		}
	}
	status := http.StatusOK
	if body == nil {
		status = http.StatusNoContent
	}
	writeRecordJSON(w, status, kind, body, err)
}

func (app *application) listRecordJSON(w http.ResponseWriter, r *http.Request, query string, args ...any) {
	rows, err := app.db.Query(r.Context(), query, args...)
	if err != nil {
		databaseError(w, "list records", err)
		return
	}
	defer rows.Close()
	items, err := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
	if err != nil {
		databaseError(w, "read records", err)
		return
	}
	if items == nil {
		items = []json.RawMessage{}
	}
	respond(w, http.StatusOK, items)
}
