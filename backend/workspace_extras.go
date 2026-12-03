package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type workspaceExtras struct {
	Notes           []json.RawMessage      `json:"notes,omitempty"`
	Maps            []json.RawMessage      `json:"maps,omitempty"`
	AvoidanceTracks []json.RawMessage      `json:"avoidanceTracks,omitempty"`
	FocusSessions   []json.RawMessage      `json:"focusSessions,omitempty"`
	FocusOptions    *workspaceFocusOptions `json:"focusOptions,omitempty"`
	FocusRun        *workspaceFocusRun     `json:"focusRun,omitempty"`
}

type workspaceFocusOptions struct {
	Work   int    `json:"work"`
	Rest   int    `json:"rest"`
	Sound  string `json:"sound"`
	Volume int    `json:"volume"`
}

type workspaceFocusRun struct {
	ID        string `json:"id"`
	Phase     string `json:"phase"`
	TaskID    string `json:"taskId"`
	TaskName  string `json:"taskName"`
	Work      int    `json:"work"`
	Rest      int    `json:"rest"`
	Remaining int64  `json:"remaining"`
	EndsAt    int64  `json:"endsAt"`
}

type workspaceImportResult struct {
	Notes                importCount `json:"notes"`
	Maps                 importCount `json:"maps"`
	AvoidanceTracks      importCount `json:"avoidanceTracks"`
	FocusSessions        importCount `json:"focusSessions"`
	FocusOptionsImported bool        `json:"focusOptionsImported"`
}

func workspaceRecordID(raw json.RawMessage) string {
	var record struct{ ID string }
	_ = json.Unmarshal(raw, &record)
	return record.ID
}

func (x *workspaceExtras) validate() *backupIssue {
	for _, section := range []struct {
		name  string
		items []json.RawMessage
		valid func(json.RawMessage) bool
	}{
		{"notes", x.Notes, validWorkspaceNote},
		{"maps", x.Maps, validWorkspaceMap},
		{"avoidanceTracks", x.AvoidanceTracks, validWorkspaceTrack},
		{"focusSessions", x.FocusSessions, validWorkspaceFocusSession},
	} {
		if len(section.items) > backupRecordLimit {
			return &backupIssue{Code: "too_many_backup_records", Section: section.name}
		}
		ids := make(map[string]bool, len(section.items))
		for i, raw := range section.items {
			id := workspaceRecordID(raw)
			if !recordID.MatchString(id) || ids[id] || !section.valid(raw) {
				return &backupIssue{Code: "invalid_workspace_record", Section: section.name, Position: i + 1, ID: id}
			}
			ids[id] = true
		}
	}
	if f := x.FocusOptions; f != nil && (!validFocusLengths(f.Work, f.Rest) ||
		f.Volume < 0 || f.Volume > 100 || !recordID.MatchString(f.Sound)) {
		return &backupIssue{Code: "invalid_workspace_focus_options", Section: "focusOptions"}
	}
	if f := x.FocusRun; f != nil && (!validFocusLengths(f.Work, f.Rest) || !recordID.MatchString(f.ID) ||
		(f.Phase != "work" && f.Phase != "rest") || f.Remaining < 0 || f.Remaining > 180*60000 ||
		f.EndsAt < 0 || f.EndsAt > 253402300799999 || (f.TaskID != "" && !recordID.MatchString(f.TaskID))) {
		return &backupIssue{Code: "invalid_workspace_focus_run", Section: "focusRun"}
	}
	return nil
}

func validFocusLengths(work, rest int) bool {
	return work >= 1 && work <= 180 && rest >= 1 && rest <= 60
}

func validWorkspaceNote(raw json.RawMessage) bool {
	var note struct {
		Title, Body, Updated *string
		Content              *struct{ Type string }
		Checklist            []struct {
			ID   string
			Text *string
			Done *bool
		}
		Pinned bool
	}
	if json.Unmarshal(raw, &note) != nil || note.Title == nil || note.Body == nil || note.Updated == nil ||
		(note.Content != nil && note.Content.Type != "doc") {
		return false
	}
	for _, item := range note.Checklist {
		if !recordID.MatchString(item.ID) || item.Text == nil || item.Done == nil {
			return false
		}
	}
	return true
}

type workspaceMindNode struct {
	ID       string
	Text     *string
	Children []*workspaceMindNode
}

func validWorkspaceMap(raw json.RawMessage) bool {
	var item struct {
		Name *string
		Root *workspaceMindNode
	}
	if json.Unmarshal(raw, &item) != nil || item.Name == nil || item.Root == nil {
		return false
	}
	type itemDepth struct {
		node  *workspaceMindNode
		depth int
	}
	pending := []itemDepth{{item.Root, 0}}
	ids := make(map[string]bool)
	for len(pending) > 0 {
		item := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		node := item.node
		if node == nil || item.depth > 200 || !recordID.MatchString(node.ID) || ids[node.ID] || node.Text == nil || node.Children == nil {
			return false
		}
		ids[node.ID] = true
		for _, child := range node.Children {
			pending = append(pending, itemDepth{child, item.depth + 1})
		}
	}
	return true
}

func validWorkspaceTrack(raw json.RawMessage) bool {
	var item struct {
		Name    *string
		Start   string
		Target  int
		Entries map[string]string
	}
	if json.Unmarshal(raw, &item) != nil || item.Name == nil || !validDate(item.Start) ||
		item.Target < 1 || item.Target > 3650 || item.Entries == nil {
		return false
	}
	for date, mark := range item.Entries {
		if !validDate(date) || date < item.Start || (mark != "kept" && mark != "off") {
			return false
		}
	}
	return true
}

func validWorkspaceFocusSession(raw json.RawMessage) bool {
	var item struct {
		TaskID, TaskName *string
		Minutes          int
		Date             string
	}
	if json.Unmarshal(raw, &item) != nil || item.TaskID == nil || item.TaskName == nil ||
		item.Minutes < 1 || item.Minutes > 180 {
		return false
	}
	_, err := time.Parse(time.RFC3339, item.Date)
	return err == nil
}

func storeWorkspaceExtras(ctx context.Context, tx pgx.Tx, userID string, data workspaceExtras) error {
	_, err := tx.Exec(ctx, `INSERT INTO workspace_extras (user_id,data) VALUES ($1::text::uuid,$2::jsonb)
		ON CONFLICT (user_id) DO UPDATE SET data=EXCLUDED.data WHERE workspace_extras.data IS DISTINCT FROM EXCLUDED.data`,
		userID, data)
	return err
}

func importWorkspaceExtras(ctx context.Context, tx pgx.Tx, userID string, source workspaceExtras) (workspaceImportResult, error) {
	var result workspaceImportResult
	if len(source.Notes)+len(source.Maps)+len(source.AvoidanceTracks)+len(source.FocusSessions) == 0 && source.FocusOptions == nil {
		return result, nil
	}
	var current workspaceExtras
	err := tx.QueryRow(ctx, `SELECT data FROM workspace_extras WHERE user_id=$1::text::uuid FOR UPDATE`, userID).Scan(&current)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return result, err
	}
	for _, section := range []struct {
		name   string
		items  []json.RawMessage
		target *[]json.RawMessage
		count  *importCount
	}{
		{"notes", source.Notes, &current.Notes, &result.Notes},
		{"maps", source.Maps, &current.Maps, &result.Maps},
		{"avoidanceTracks", source.AvoidanceTracks, &current.AvoidanceTracks, &result.AvoidanceTracks},
		{"focusSessions", source.FocusSessions, &current.FocusSessions, &result.FocusSessions},
	} {
		if len(section.items) == 0 {
			continue
		}
		ids := make([]string, 0, len(section.items))
		for _, item := range section.items {
			ids = append(ids, workspaceRecordID(item))
		}
		rows, err := tx.Query(ctx, `INSERT INTO imported_workspace_records (user_id,section,legacy_id)
			SELECT $1::text::uuid,$2,id FROM unnest($3::text[]) AS source(id)
			ON CONFLICT DO NOTHING RETURNING legacy_id`, userID, section.name, ids)
		if err != nil {
			return result, err
		}
		added, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return result, err
		}
		fresh := make(map[string]bool, len(added))
		for _, id := range added {
			fresh[id] = true
		}
		for _, item := range *section.target {
			delete(fresh, workspaceRecordID(item))
		}
		for _, item := range section.items {
			if fresh[workspaceRecordID(item)] {
				*section.target = append(*section.target, item)
				section.count.Created++
			}
		}
		section.count.Skipped = len(section.items) - section.count.Created
	}
	if current.FocusOptions == nil && source.FocusOptions != nil {
		current.FocusOptions = source.FocusOptions
		result.FocusOptionsImported = true
	}
	if issue := current.validate(); issue != nil {
		return result, errors.New(issue.Code)
	}
	return result, storeWorkspaceExtras(ctx, tx, userID, current)
}
