package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type journalDetails struct {
	Sleep     *float64 `json:"sleep,omitempty"`
	Energy    *int     `json:"energy,omitempty"`
	Mood      string   `json:"mood,omitempty"`
	Lesson    string   `json:"lesson,omitempty"`
	Gratitude string   `json:"gratitude,omitempty"`
	Thoughts  string   `json:"thoughts,omitempty"`
	Win       string   `json:"win,omitempty"`
	ClosedAt  string   `json:"closedAt,omitempty"`
}

func (entry journalDetails) valid() bool {
	if entry.Sleep != nil && (*entry.Sleep < 0 || *entry.Sleep > 24) ||
		entry.Energy != nil && (*entry.Energy < 0 || *entry.Energy > 5) {
		return false
	}
	for _, text := range []string{entry.Mood, entry.Lesson, entry.Gratitude, entry.Thoughts, entry.Win} {
		if strings.ContainsRune(text, 0) {
			return false
		}
	}
	if entry.ClosedAt != "" {
		_, err := time.Parse(time.RFC3339Nano, entry.ClosedAt)
		return err == nil
	}
	return true
}

const journalJSON = `details || jsonb_build_object('date',to_char(entry_date,'YYYY-MM-DD'),'version',version)`
const journalDateExists = `SELECT EXISTS(SELECT 1 FROM journal_entries WHERE user_id=$1::text::uuid AND entry_date=$2::text::date)`
const insertJournalEntries = `INSERT INTO journal_entries (user_id,entry_date,details)`

func (app *application) listJournal(w http.ResponseWriter, r *http.Request, account user) {
	from, to := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if !validDate(from) || !validDate(to) || from > to {
		fail(w, http.StatusBadRequest, "invalid_date_range")
		return
	}
	app.listRecordJSON(w, r, `SELECT `+journalJSON+` FROM journal_entries WHERE user_id=$1::text::uuid
		AND entry_date BETWEEN $2::text::date AND $3::text::date ORDER BY entry_date`, account.ID, from, to)
}

func journalEntryDate(w http.ResponseWriter, r *http.Request) string {
	date := r.PathValue("id")
	if !validDate(date) {
		fail(w, http.StatusBadRequest, "invalid_journal_date")
		return ""
	}
	return date
}

func (app *application) getJournalEntry(w http.ResponseWriter, r *http.Request, account user) {
	date := journalEntryDate(w, r)
	if date == "" {
		return
	}
	var result json.RawMessage
	err := app.db.QueryRow(r.Context(), `SELECT `+journalJSON+` FROM journal_entries
		WHERE user_id=$1::text::uuid AND entry_date=$2::text::date`, account.ID, date).Scan(&result)
	writeRecordJSON(w, http.StatusOK, "journal_entry", result, err)
}

func (app *application) putJournalEntry(w http.ResponseWriter, r *http.Request, account user) {
	date := journalEntryDate(w, r)
	if date == "" {
		return
	}
	var input *journalDetails
	if !readJSONBody(w, r, &input, backupBodyLimit, true) {
		return
	}
	if input == nil || !input.valid() {
		fail(w, http.StatusBadRequest, "invalid_journal_entry")
		return
	}
	var result json.RawMessage
	if precondition := r.Header.Get("If-None-Match"); precondition != "" {
		if precondition != "*" || r.Header.Get("If-Match") != "" {
			fail(w, http.StatusBadRequest, "invalid_journal_entry_precondition")
			return
		}
		err := app.db.QueryRow(r.Context(), insertJournalEntries+`
			VALUES ($1::text::uuid,$2::text::date,$3::jsonb)
			ON CONFLICT (user_id,entry_date) DO NOTHING RETURNING `+journalJSON, account.ID, date, input).Scan(&result)
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, http.StatusPreconditionFailed, "journal_entry_already_exists")
			return
		}
		writeRecordJSON(w, http.StatusCreated, "journal_entry", result, err)
		return
	}
	version, ok := recordVersion(w, r, "journal_entry")
	if !ok {
		return
	}
	err := app.db.QueryRow(r.Context(), `UPDATE journal_entries SET details=$4::jsonb,version=nextval('journal_entry_versions')
		WHERE user_id=$1::text::uuid AND entry_date=$2::text::date AND version=$3 RETURNING `+journalJSON,
		account.ID, date, version, input).Scan(&result)
	app.writeRecordChange(w, r, "journal_entry", result, err, journalDateExists, account.ID, date)
}

func (app *application) deleteJournalEntry(w http.ResponseWriter, r *http.Request, account user) {
	date := journalEntryDate(w, r)
	if date == "" {
		return
	}
	version, ok := recordVersion(w, r, "journal_entry")
	if !ok {
		return
	}
	var removed int
	err := app.db.QueryRow(r.Context(), `DELETE FROM journal_entries
		WHERE user_id=$1::text::uuid AND entry_date=$2::text::date AND version=$3 RETURNING 1`,
		account.ID, date, version).Scan(&removed)
	app.writeRecordChange(w, r, "journal_entry", nil, err, journalDateExists, account.ID, date)
}
