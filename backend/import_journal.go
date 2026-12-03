package main

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	"github.com/jackc/pgx/v5"
)

type backupJournalEntry struct {
	journalDetails
	Sleep json.RawMessage `json:"sleep"`
}

func validateBackupJournal(journal map[string]*backupJournalEntry) *backupIssue {
	for _, date := range slices.Sorted(maps.Keys(journal)) {
		entry := journal[date]
		if !validDate(date) {
			return &backupIssue{Code: "invalid_backup_journal_date", Section: "journal"}
		}
		if entry == nil {
			return &backupIssue{Code: "invalid_backup_journal_entry", Section: "journal", ID: date}
		}
		// Older exports use an empty string for a cleared sleep value.
		if len(entry.Sleep) > 0 && string(entry.Sleep) != `""` &&
			(json.Unmarshal(entry.Sleep, &entry.journalDetails.Sleep) != nil || entry.journalDetails.Sleep == nil) {
			return &backupIssue{Code: "invalid_backup_journal_entry", Section: "journal", ID: date}
		}
		if !entry.valid() {
			return &backupIssue{Code: "invalid_backup_journal_entry", Section: "journal", ID: date}
		}
	}
	return nil
}

func importBackupJournal(ctx context.Context, tx pgx.Tx, userID string, journal map[string]*backupJournalEntry, count *importCount) error {
	if len(journal) == 0 {
		return nil
	}
	details := make(map[string]journalDetails, len(journal))
	for date, entry := range journal {
		details[date] = entry.journalDetails
	}
	err := tx.QueryRow(ctx, `WITH incoming AS (
		SELECT key::date AS entry_date,value FROM jsonb_each($2::jsonb)
	), inserted AS (
		`+insertJournalEntries+`
		SELECT $1::text::uuid,i.entry_date,i.value FROM incoming i
		WHERE NOT EXISTS (SELECT 1 FROM imported_journal_records r WHERE r.user_id=$1::text::uuid AND r.entry_date=i.entry_date)
		ON CONFLICT (user_id,entry_date) DO NOTHING RETURNING 1
	), remembered AS (
		INSERT INTO imported_journal_records (user_id,entry_date)
		SELECT $1::text::uuid,entry_date FROM incoming ON CONFLICT (user_id,entry_date) DO NOTHING
	) SELECT count(*) FROM inserted`, userID, details).Scan(&count.Created)
	count.Skipped = len(journal) - count.Created
	return err
}
