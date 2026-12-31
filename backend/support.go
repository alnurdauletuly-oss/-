package main

import (
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

type supportInput struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Section string `json:"section"`
	Subject string `json:"subject"`
	Message string `json:"message"`
	Reply   string `json:"reply"`
}

type supportReport struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Section   string `json:"section"`
	Subject   string `json:"subject"`
	Message   string `json:"message"`
	Reply     string `json:"reply_email"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
}

const supportPageSize = 25

var supportActor = regexp.MustCompile(`^[A-Za-z0-9_-]{1,160}$`)

func supportKind(value string) bool {
	return slices.Contains([]string{"bug", "question", "idea"}, value)
}

func supportStatus(value string) bool {
	return slices.Contains([]string{"new", "work", "closed"}, value)
}

func (app *application) submitSupportReport(w http.ResponseWriter, r *http.Request) {
	var input supportInput
	if !readJSON(w, r, &input) {
		return
	}
	input.Subject = strings.TrimSpace(input.Subject)
	input.Message = strings.TrimSpace(input.Message)
	input.Reply = strings.TrimSpace(input.Reply)
	_, sectionExists := analyticsSections[input.Section]
	if !clientUUID.MatchString(input.ID) || !supportKind(input.Kind) ||
		(input.Section != "" && (!sectionExists || input.Section == "landing" || input.Section == "other")) ||
		len([]rune(input.Subject)) < 4 || !validGoalText(input.Subject, 100) ||
		len([]rune(input.Message)) < 10 || !validGoalText(input.Message, 2000) ||
		(input.Reply != "" && (len(input.Reply) > 160 || !validEmail(input.Reply))) {
		fail(w, http.StatusBadRequest, "invalid_support_report")
		return
	}
	if !app.allowAuth(w, r, "support-report", "", 20, 0) {
		return
	}

	var id string
	err := app.db.QueryRow(r.Context(), `INSERT INTO support_reports AS report
		(id,kind,section,subject,message,reply_email)
		VALUES ($1::text::uuid,$2,$3,$4,$5,$6)
		ON CONFLICT (id) DO UPDATE SET id=report.id
		WHERE (report.kind,report.section,report.subject,report.message,report.reply_email) =
			(EXCLUDED.kind,EXCLUDED.section,EXCLUDED.subject,EXCLUDED.message,EXCLUDED.reply_email)
		RETURNING id::text`, input.ID, input.Kind, input.Section, input.Subject, input.Message, input.Reply).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusConflict, "support_report_conflict")
		return
	}
	if err != nil {
		databaseError(w, "store support report", err)
		return
	}
	respond(w, http.StatusOK, map[string]string{"id": id})
}

func (app *application) listSupportReports(w http.ResponseWriter, r *http.Request) {
	if !app.authorizeModerator(w, r) {
		return
	}
	query := r.URL.Query()
	kind, status := query.Get("kind"), query.Get("status")
	var before int64
	if raw := query.Get("before"); raw != "" {
		cursor, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || cursor < 1 {
			fail(w, http.StatusBadRequest, "invalid_support_filter")
			return
		}
		before = cursor
	}
	if (kind != "" && !supportKind(kind)) || (status != "" && !supportStatus(status)) {
		fail(w, http.StatusBadRequest, "invalid_support_filter")
		return
	}
	rows, err := app.db.Query(r.Context(), `SELECT report_number,id::text,kind,section,subject,message,reply_email,status,
		floor(extract(epoch FROM created_at)*1000)::bigint FROM support_reports
		WHERE ($1='' OR kind=$1) AND ($2='' OR status=$2) AND ($3::bigint=0 OR report_number<$3)
		ORDER BY report_number DESC LIMIT $4`, kind, status, before, supportPageSize+1)
	if err != nil {
		databaseError(w, "list support reports", err)
		return
	}
	defer rows.Close()
	response := struct {
		Items []supportReport `json:"items"`
		Next  string          `json:"next"`
	}{Items: []supportReport{}}
	var previous int64
	for rows.Next() {
		if len(response.Items) == supportPageSize {
			response.Next = strconv.FormatInt(previous, 10)
			break
		}
		var item supportReport
		if err := rows.Scan(&previous, &item.ID, &item.Kind, &item.Section, &item.Subject, &item.Message, &item.Reply, &item.Status, &item.CreatedAt); err != nil {
			databaseError(w, "read support report", err)
			return
		}
		response.Items = append(response.Items, item)
	}
	if err := rows.Err(); err != nil {
		databaseError(w, "list support reports", err)
		return
	}
	respond(w, http.StatusOK, response)
}

func (app *application) updateSupportReport(w http.ResponseWriter, r *http.Request) {
	if !app.authorizeModerator(w, r) {
		return
	}
	id := r.PathValue("id")
	if !clientUUID.MatchString(id) {
		fail(w, http.StatusNotFound, "support_report_not_found")
		return
	}
	var input struct {
		Status string `json:"status"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if !supportStatus(input.Status) {
		fail(w, http.StatusBadRequest, "invalid_support_status")
		return
	}
	actor := r.Header.Get("X-Jospat-Moderator")
	if actor == "" && !app.secureCookies {
		actor = "local-preview"
	}
	if !supportActor.MatchString(actor) {
		fail(w, http.StatusForbidden, "moderator_actor_required")
		return
	}
	ctx := r.Context()
	tx, err := app.db.Begin(ctx)
	if err != nil {
		databaseError(w, "open support audit transaction", err)
		return
	}
	defer tx.Rollback(ctx)
	var previous string
	err = tx.QueryRow(ctx, `SELECT status FROM support_reports WHERE id=$1::uuid FOR UPDATE`, id).Scan(&previous)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusNotFound, "support_report_not_found")
		return
	}
	if err != nil {
		databaseError(w, "load support report status", err)
		return
	}
	if previous != input.Status {
		if _, err = tx.Exec(ctx, `UPDATE support_reports SET status=$2 WHERE id=$1::uuid`, id, input.Status); err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO support_status_audit(report_id,actor,previous_status,new_status)
				VALUES($1::uuid,$2,$3,$4)`, id, actor, previous, input.Status)
		}
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		databaseError(w, "write support audit transaction", err)
		return
	}
	respond(w, http.StatusOK, map[string]string{"id": id, "status": input.Status})
}

func (app *application) listSupportAudit(w http.ResponseWriter, r *http.Request) {
	if !app.authorizeModeratorFeed(w, r) {
		return
	}
	rows, err := app.db.Query(r.Context(), `SELECT report_id::text,actor,previous_status,new_status,
		floor(extract(epoch FROM occurred_at)*1000)::bigint FROM support_status_audit ORDER BY audit_id DESC LIMIT 100`)
	if err != nil {
		databaseError(w, "read support audit", err)
		return
	}
	defer rows.Close()
	type entry struct {
		ReportID string `json:"report_id"`
		Actor    string `json:"actor"`
		Previous string `json:"previous_status"`
		New      string `json:"new_status"`
		Occurred int64  `json:"occurred_at"`
	}
	items := []entry{}
	for rows.Next() {
		var item entry
		if err = rows.Scan(&item.ReportID, &item.Actor, &item.Previous, &item.New, &item.Occurred); err != nil {
			databaseError(w, "read support audit row", err)
			return
		}
		items = append(items, item)
	}
	if err = rows.Err(); err != nil {
		databaseError(w, "read support audit rows", err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"entries": items})
}
