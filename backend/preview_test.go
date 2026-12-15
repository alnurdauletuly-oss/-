package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPreviewServesOnlySiteAndAPI(t *testing.T) {
	root, err := os.OpenRoot("..")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	handler := previewHandler(root, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), false, false)
	for _, test := range []struct {
		path   string
		status int
	}{
		{"/", 200}, {"/style.css", 200}, {"/progress-jar.js", 200},
		{"/landing", 308}, {"/landing/", 200}, {"/landing/index.html", 200},
		{"/landing/silk-31/silk-0.webp", 200}, {"/landing/silk-31/silk-12.webp", 404},
		{"/vendor/note-editor.js", 200}, {"/audio/art/rain.webp", 200}, {"/audio/space-1.mp3", 200},
		{"/healthz", 204}, {"/api/events", 204},
		{"/backend/go.mod", 404}, {"/.git/config", 404}, {"/vendor/", 404}, {"/landing/.env", 404},
		{"/audio/%2e%2e/.env", 404}, {"/README.md", 404},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest("GET", test.path, nil))
		if response.Code != test.status {
			t.Errorf("%s got %d, want %d", test.path, response.Code, test.status)
		}
	}
}

func TestPreviewCalendarAPI(t *testing.T) {
	root, err := os.OpenRoot("..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	request, login, _, _ := testAPIWithMail(t, func(api http.Handler) http.Handler {
		handler := previewHandler(root, api, false, false)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("Origin", "http://"+r.Host)
			handler.ServeHTTP(w, r)
		})
	})
	if page := request("GET", "/", "", nil, "", 200); !strings.Contains(page.Body.String(), "#calendar") {
		t.Fatal("preview root did not return the calendar site")
	}
	request("GET", "/api/tasks?from=2026-12-01&to=2026-12-31", "", nil, "", 401)
	owner := login("preview-owner@example.test")
	request("POST", "/api/events", `{"id":"meeting","name":"Meeting","date":"2026-12-01","time":"12:30"}`, owner, "", 201)
	request("POST", "/api/tasks", `{"id":"month-start","name":"Month start","date":"2026-12-01"}`, owner, "", 201)
	request("POST", "/api/tasks", `{"id":"month-end","name":"Month end","date":"2026-12-31"}`, owner, "", 201)
	request("POST", "/api/tasks", `{"id":"month-child","name":"Month child","parentId":"month-end"}`, owner, "", 201)
	request("POST", "/api/tasks", `{"id":"outside","name":"Next month","date":"2027-01-01"}`, owner, "", 201)
	request("POST", "/api/goals", `{"id":"month-goal","title":"Goal","steps":[{"id":"month-step","text":"Step","date":"2026-12-31"}]}`, owner, "", 201)
	const month = "?from=2026-12-01&to=2026-12-31"
	request("GET", "/api/tasks?from=2026-12-01", "", owner, "", 400)
	request("GET", "/api/tasks"+month+"&date=2026-12-01", "", owner, "", 400)
	tasks := request("GET", "/api/tasks"+month, "", owner, "", 200).Body.String()
	if strings.Contains(tasks, "outside") || !strings.Contains(tasks, "month-start") ||
		!strings.Contains(tasks, "month-child") || !strings.Contains(tasks, `"parentId":"month-end"`) {
		t.Fatalf("monthly tasks missing or outside the requested range: %s", tasks)
	}
	if events := request("GET", "/api/events"+month, "", owner, "", 200); !strings.Contains(events.Body.String(), "meeting") {
		t.Fatal("preview did not return the saved calendar event")
	}
	if steps := request("GET", "/api/goal-steps"+month, "", owner, "", 200); !strings.Contains(steps.Body.String(), "month-step") {
		t.Fatal("preview did not return the scheduled goal step")
	}
}
