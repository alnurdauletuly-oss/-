package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

const maxNoteFileSize = 100 << 20

func (app *application) getNoteFile(w http.ResponseWriter, r *http.Request, account user) {
	id := r.PathValue("id")
	if !recordID.MatchString(id) {
		fail(w, http.StatusNotFound, "note_file_not_found")
		return
	}
	var body []byte
	err := app.db.QueryRow(r.Context(), `SELECT body FROM note_files WHERE user_id=$1::text::uuid AND id=$2`, account.ID, id).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusNotFound, "note_file_not_found")
		return
	}
	if err != nil {
		databaseError(w, "read note file", err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", noteFileDisposition(r.URL.Query().Get("filename"), id))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Minute))
	_, _ = w.Write(body)
}

func noteFileDisposition(filename, fallback string) string {
	filename = path.Base(strings.ReplaceAll(filename, `\`, "/"))
	filename = strings.TrimSpace(strings.Map(func(ch rune) rune {
		if unicode.IsControl(ch) {
			return -1
		}
		return ch
	}, filename))
	if filename == "" || filename == "." || filename == ".." || filename == "/" || len(filename) > 255 {
		filename = fallback
	}
	return mime.FormatMediaType("attachment", map[string]string{"filename": filename})
}

type noteFileStore interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func storeNoteFile(ctx context.Context, db noteFileStore, userID, id string, body []byte) error {
	var saved string
	return db.QueryRow(ctx, `INSERT INTO note_files AS f (user_id,id,body) VALUES ($1::text::uuid,$2,$3)
		ON CONFLICT (user_id,id) DO UPDATE SET id=f.id WHERE f.body=EXCLUDED.body RETURNING id`, userID, id, body).Scan(&saved)
}

type attachmentAttributes struct {
	ID   string
	Size *int
}

type noteFileNode struct {
	Type    string
	Attrs   json.RawMessage
	Content []noteFileNode
}

func noteReferences(notes []json.RawMessage) (map[string]int, *backupIssue) {
	refs := make(map[string]int)
	for i, raw := range notes {
		var note struct{ Content noteFileNode }
		if err := json.Unmarshal(raw, &note); err != nil {
			return nil, &backupIssue{Code: "invalid_note_content", Section: "notes", Position: i + 1}
		}
		pending := []noteFileNode{note.Content}
		for len(pending) > 0 {
			node := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			if node.Type == "attachment" {
				var attr attachmentAttributes
				if err := json.Unmarshal(node.Attrs, &attr); err != nil || !recordID.MatchString(attr.ID) ||
					attr.Size == nil || *attr.Size < 0 || *attr.Size > maxNoteFileSize {
					return nil, &backupIssue{Code: "invalid_note_attachment", Section: "notes", Position: i + 1, ID: attr.ID}
				}
				if prev, ok := refs[attr.ID]; ok && prev != *attr.Size {
					return nil, &backupIssue{Code: "invalid_note_attachment", Section: "notes", Position: i + 1, ID: attr.ID}
				}
				refs[attr.ID] = *attr.Size
			}
			pending = append(pending, node.Content...)
		}
	}
	return refs, nil
}

func saveBackupNoteFiles(ctx context.Context, tx pgx.Tx, userID string, backup jospatBackup) (*backupIssue, error) {
	refs, issue := noteReferences(backup.Data.Notes)
	if issue != nil {
		return issue, nil
	}
	for id, size := range refs {
		if encoded, present := backup.NoteFiles[id]; present {
			if len(encoded) != base64.StdEncoding.EncodedLen(size) {
				return &backupIssue{Code: "invalid_note_attachment", Section: "notes", ID: id}, nil
			}
			body, err := base64.StdEncoding.Strict().DecodeString(encoded)
			if err != nil || len(body) != size {
				return &backupIssue{Code: "invalid_note_attachment", Section: "notes", ID: id}, nil
			}
			if err = storeNoteFile(ctx, tx, userID, id, body); errors.Is(err, pgx.ErrNoRows) {
				return &backupIssue{Code: "note_file_conflict", Section: "notes", ID: id}, nil
			} else if err != nil {
				return nil, err
			}
		}
	}
	return checkNoteFiles(ctx, tx, userID, refs)
}

func checkNoteFiles(ctx context.Context, tx pgx.Tx, userID string, refs map[string]int) (*backupIssue, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(refs))
	for id := range refs {
		ids = append(ids, id)
	}
	rows, err := tx.Query(ctx, `SELECT id,octet_length(body) FROM note_files WHERE user_id=$1::text::uuid AND id=ANY($2::text[])`, userID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var size int
		if err := rows.Scan(&id, &size); err != nil {
			return nil, err
		}
		if refs[id] != size {
			return &backupIssue{Code: "invalid_note_attachment", Section: "notes", ID: id}, nil
		}
		delete(refs, id)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for id := range refs {
		return &backupIssue{Code: "missing_note_attachment", Section: "notes", ID: id}, nil
	}
	return nil, nil
}

func (app *application) putNoteFile(w http.ResponseWriter, r *http.Request, account user) {
	id := r.PathValue("id")
	if !recordID.MatchString(id) {
		fail(w, http.StatusBadRequest, "invalid_note_file_id")
		return
	}
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if kind != "application/octet-stream" {
		fail(w, http.StatusUnsupportedMediaType, "expected_binary")
		return
	}
	if r.ContentLength > maxNoteFileSize {
		fail(w, http.StatusRequestEntityTooLarge, "note_file_too_large")
		return
	}
	if app.noteUploadSlots != nil {
		select {
		case app.noteUploadSlots <- struct{}{}:
			defer func() { <-app.noteUploadSlots }()
		default:
			fail(w, http.StatusServiceUnavailable, "note_upload_busy")
			return
		}
	}
	controller := http.NewResponseController(w)
	deadline := time.Now().Add(3 * time.Minute)
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxNoteFileSize))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, http.StatusRequestEntityTooLarge, "note_file_too_large")
		} else {
			fail(w, http.StatusBadRequest, "invalid_note_file")
		}
		return
	}
	if err = storeNoteFile(r.Context(), app.db, account.ID, id, body); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, http.StatusConflict, "note_file_conflict")
		} else {
			databaseError(w, "write note file", err)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}
