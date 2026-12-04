package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestModeratorAnalyticsDatabase(t *testing.T) {
	_, _, _, db := testAPIWithMail(t)
	const token = "local-test-moderator-token-123456789"
	app := &application{db: db, secureCookies: true, analyticsLocal: true, moderatorToken: token}
	handler := app.routes()
	now := time.Now().UnixMilli()
	const visitor = "12345678-1234-4123-8123-123456789abc"
	const visit = "12345678-1234-4123-8123-123456789abd"
	const bridge = "12345678-1234-4123-8123-123456789abe"
	const intake = "/api/analytics/events"
	const reportPath = "/api/moderator/analytics"
	var events []analyticsEvent
	for i, kind := range []string{"arrive", "launch", "join", "task_created", "active", "save_error"} {
		event := analyticsEvent{ID: fmt.Sprintf("12345678-1234-4123-8123-%012d", i+1), Visitor: visitor, Visit: visit,
			Site: "app", Section: "tasks", Kind: kind, Device: "desktop", Source: "telegram", Occurred: now}
		if i < 2 {
			event.Site, event.Section = "landing", "landing"
		}
		if kind == "launch" || kind == "join" {
			event.Bridge = bridge
		}
		if kind == "active" {
			event.Seconds = 12
		}
		events = append(events, event)
	}
	body, err := json.Marshal(analyticsBatch{Events: events})
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path, body, bearer string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, res.Code, want, res.Body)
		}
		return res
	}
	send("GET", reportPath, "", "", 401)
	send("GET", reportPath, "", "wrong", 401)
	send("POST", intake, string(body), "", 204)
	send("POST", intake, string(body), "", 204)
	result := send("GET", reportPath, "", token, 200)
	var report analyticsReport
	if err := json.Unmarshal(result.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.People) != 1 || len(report.Sessions) != 1 {
		t.Fatalf("unexpected report: %s", result.Body)
	}
	person, session := report.People[0], report.Sessions[0]
	if !person.Landing || !person.Opened || !person.Activated || person.Source != "telegram" || !session.LandingFirst ||
		len(session.Events) != 5 || session.ActiveSeconds != 12 || session.ActiveSections["Задачи"] != 12 ||
		session.Events[4].Error != "save_error" {
		t.Fatalf("wrong counts, funnel, activity or errors: %s", result.Body)
	}
	if result.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("report must not be cached")
	}
}

func TestModeratorPreviewRoutes(t *testing.T) {
	root, err := os.OpenRoot("..")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, test := range []struct {
		path    string
		enabled bool
		status  int
	}{
		{"/moderators/", false, 404},
		{"/moderators", true, 308},
		{"/moderators/", true, 200},
		{"/moderators/analytics-data.js", true, 200},
		{"/moderators/styles.css", true, 200},
		{"/moderators/demo-data.js", true, 404},
		{"/moderators/worker/index.js", true, 404},
	} {
		got := httptest.NewRecorder()
		previewHandler(root, http.NotFoundHandler(), test.enabled, test.enabled).
			ServeHTTP(got, httptest.NewRequest(http.MethodGet, test.path, nil))
		if got.Code != test.status {
			t.Errorf("%s: got %d, want %d", test.path, got.Code, test.status)
		}
	}
}
