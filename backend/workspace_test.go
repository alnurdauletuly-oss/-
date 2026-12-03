package main

import (
	"encoding/json"
	"mime"
	"net/http"
	"strings"
	"testing"
)

const workspaceCopy = `{
	"events":[{"id":"work-event","name":"Event","date":"2026-12-03","time":"08:30"}],
	"tasks":[{"id":"work-task","name":"Task","date":"2026-12-03","done":false},{"id":"work-child","name":"Child","date":"2026-12-03","parentId":"work-task","done":true}],
	"taskOrder":"manual",
	"habits":[{"id":"work-habit","name":"Habit","days":[2,3],"done":["2026-12-02"],"paused":["2026-12-03"]}],
	"goals":[{"id":"work-goal","title":"Goal","habitIds":["work-habit"],"steps":[{"id":"work-step","text":"Step","date":"2026-12-03","done":false}]}],
	"journal":{"2026-12-03":{"sleep":8.5,"thoughts":"Journal"}},
	"notes":[{"id":"work-note","title":"Note","body":"","updated":"2026-12-03T00:00:00Z",
		"content":{"type":"doc","content":[{"type":"attachment","attrs":{"id":"work-file","name":"sample.txt","mime":"text/plain","size":3}}]}}],
	"maps":[{"id":"work-map","name":"Map","root":{"id":"work-node","text":"Concept","children":[]}}],
	"avoidanceTracks":[{"id":"work-track","name":"Track","start":"2026-12-03","target":30,"entries":{"2026-12-03":"kept"}}],
	"focusSessions":[{"id":"work-session","taskId":"work-task","taskName":"Task","minutes":25,"date":"2026-12-03T00:00:00Z"}],
	"focusOptions":{"work":25,"rest":5,"sound":"rain","volume":35}
}`

func TestWorkspaceSync(t *testing.T) {
	request, login, _, _ := testAPIWithMail(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/note-files/") {
				r.Header.Set("Content-Type", "application/octet-stream")
			}
			next.ServeHTTP(w, r)
		})
	})
	owner := login("workspace-owner@example.test")
	other := login("workspace-other@example.test")
	const path = "/api/workspace"
	request("GET", path, "", nil, "", 401)
	base := request("GET", path, "", owner, "", 200).Header().Get("ETag")
	request("PUT", path, workspaceCopy, owner, "", 428)
	request("PUT", path, workspaceCopy, owner, base, 422)
	request("PUT", "/api/note-files/work-file", "ABC", owner, "", 204)
	request("PUT", "/api/note-files/work-file", "ABC", owner, "", 204)
	request("PUT", "/api/note-files/work-file", "XYZ", owner, "", 409)
	request("GET", "/api/note-files/work-file", "", other, "", 404)
	file := request("GET", "/api/note-files/work-file?filename=%D0%A2%D0%B5%D1%81%D1%82+file.txt", "", owner, "", 200)
	disposition, params, err := mime.ParseMediaType(file.Header().Get("Content-Disposition"))
	if file.Body.String() != "ABC" || file.Header().Get("Content-Type") != "application/octet-stream" ||
		err != nil || disposition != "attachment" || params["filename"] != "Тест file.txt" {
		t.Fatalf("unexpected download response: %v (%v)", file.Header(), err)
	}
	saved := request("PUT", path, workspaceCopy, owner, base, 204).Header().Get("ETag")
	snapshot := request("GET", path, "", owner, "", 200)
	if saved == base || saved != snapshot.Header().Get("ETag") {
		t.Fatal("workspace ETag did not advance to the saved snapshot")
	}
	request("PUT", path, workspaceCopy, owner, base, 412)
	for route, want := range map[string]string{
		"/api/events": "work-event", "/api/tasks": "work-child", "/api/habits": "work-habit",
		"/api/goal-steps?from=2026-12-03&to=2026-12-03": "work-step", "/api/journal/2026-12-03": "Journal",
	} {
		if body := request("GET", route, "", owner, "", 200).Body.String(); !strings.Contains(body, want) {
			t.Fatalf("%s did not see the workspace write: %s", route, body)
		}
	}
	if strings.Contains(request("GET", path, "", other, "", 200).Body.String(), "work-") {
		t.Fatal("workspace leaked to another account")
	}
	request("POST", "/api/events", `{"id":"direct-event","name":"Direct API event","date":"2026-12-03","time":"10:00"}`, owner, "", 201)
	request("PUT", path, workspaceCopy, owner, saved, 412)

	const backupPrefix = `{"format":"jospat-backup","version":1,"noteFiles":{"work-file":"QUJD"},"data":`
	copy := backupPrefix + workspaceCopy + "}"
	first := request("POST", "/api/import/jospat", copy, other, "", 200)
	var result importResult
	if err := json.Unmarshal(first.Body.Bytes(), &result); err != nil || result.Workspace.Notes.Created != 1 || result.Workspace.Maps.Created != 1 ||
		result.Workspace.AvoidanceTracks.Created != 1 || result.Workspace.FocusSessions.Created != 1 || !result.Workspace.FocusOptionsImported {
		t.Fatalf("workspace sections did not import: %s (%v)", first.Body, err)
	}
	imported := request("GET", path, "", other, "", 200)
	draft := strings.Replace(imported.Body.String(), `"title": "Note"`, `"title": "Edited note"`, 1)
	if draft == imported.Body.String() {
		draft = strings.Replace(imported.Body.String(), `"title":"Note"`, `"title":"Edited note"`, 1)
	}
	request("PUT", path, draft, other, imported.Header().Get("ETag"), 204)
	repeat := request("POST", "/api/import/jospat", copy, other, "", 200)
	if err := json.Unmarshal(repeat.Body.Bytes(), &result); err != nil || result.Workspace.Notes.Skipped != 1 ||
		result.Workspace.Notes.Created != 0 || result.Workspace.FocusOptionsImported {
		t.Fatalf("repeated import was not idempotent: %s (%v)", repeat.Body, err)
	}
	after := request("GET", path, "", other, "", 200)
	if !strings.Contains(after.Body.String(), "Edited note") || strings.Count(after.Body.String(), "work-note") != 1 {
		t.Fatalf("repeat import changed the edited note: %s", after.Body)
	}
}
