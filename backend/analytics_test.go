package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPilotAnalytics(t *testing.T) {
	var forwards atomic.Int32
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwards.Add(1)
		if r.URL.Path != "/events" || r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
			t.Error("unexpected request to collector")
		}
		var body analyticsBatch
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Events) != 1 || body.Events[0].Kind != "launch" {
			t.Errorf("unexpected analytics payload: %v (%v)", body, err)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer collector.Close()
	if _, err := newAnalyticsForwarder(collector.URL, false); err == nil {
		t.Fatal("HTTP collector is enabled outside local development")
	}
	forwarder, err := newAnalyticsForwarder(collector.URL+"/events", true)
	if err != nil {
		t.Fatal(err)
	}
	const id = "12345678-1234-4123-8123-123456789abc"
	payload, err := json.Marshal(analyticsBatch{Events: []analyticsEvent{{
		ID: id, Visitor: id, Visit: id, Site: "landing", Section: "landing",
		Kind: "launch", Bridge: id, Device: "desktop", Source: "direct", Occurred: time.Now().UnixMilli(),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "/api/analytics/events"
	for _, test := range []struct {
		app    *application
		body   string
		origin string
		gpc    string
		status int
	}{
		{&application{}, string(payload), "", "", 404},
		{&application{analytics: forwarder}, string(payload), "https://other.example", "", 403},
		{&application{analytics: forwarder}, string(payload), "", "1", 204},
		{&application{analytics: forwarder}, strings.Replace(string(payload), `"seconds":0`, `"email":"private@example.test","seconds":0`, 1), "", "", 400},
		{&application{analytics: forwarder}, strings.Replace(string(payload), `"kind":"launch"`, `"kind":"pilot_manual_task_create"`, 1), "", "", 400},
		{&application{analytics: forwarder}, strings.Replace(string(payload), `"kind":"launch"`, `"kind":"pilot_google_signup"`, 1), "", "", 400},
		{&application{analytics: forwarder}, strings.Replace(string(payload), `"seconds":0`, `"account":"arbitrary","seconds":0`, 1), "", "", 400},
		{&application{analytics: forwarder}, strings.Replace(string(payload), `"source":"direct"`, `"source":"unrecognized"`, 1), "", "", 400},
		{&application{analytics: forwarder}, string(payload), "", "", 204},
	} {
		request := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(test.body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Cookie", "session=auth")
		request.Header.Set("Referer", "http://example.com/path")
		request.Header.Set("Origin", test.origin)
		request.Header.Set("Sec-GPC", test.gpc)
		recorder := httptest.NewRecorder()
		test.app.routes().ServeHTTP(recorder, request)
		if recorder.Code != test.status {
			t.Errorf("analytics got %d, want %d: %s", recorder.Code, test.status, recorder.Body)
		}
	}
	if count := forwards.Load(); count != 1 {
		t.Fatalf("collector received %d requests, want 1", count)
	}

	root, err := os.OpenRoot("..")
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for path, site := range map[string]string{"/landing/": "landing", "/": "app"} {
		marker := `<script defer src="/visitor-analytics.js" data-site="` + site + `"></script>`
		for _, enabled := range []bool{false, true} {
			recorder := httptest.NewRecorder()
			previewHandler(root, http.NotFoundHandler(), enabled, false).
				ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
			if recorder.Code != http.StatusOK || strings.Contains(recorder.Body.String(), marker) != enabled {
				t.Errorf("%s disagrees with analytics setting %t", path, enabled)
			}
		}
	}
}

func TestPilotFeedRequiresServerAuthorization(t *testing.T) {
	for _, check := range []struct {
		token  string
		header string
		site   string
		status int
	}{
		{"", "", "", 401},
		{"local-stub", "", "", 401},
		{"local-stub", "Bearer wrong", "", 401},
		{"local-stub", "Bearer local-stub", "cross-site", 403},
	} {
		app := application{analyticsLocal: true, moderatorToken: check.token}
		req := httptest.NewRequest("GET", "/api/moderator/pilot-events", nil)
		req.Header.Set("Authorization", check.header)
		req.Header.Set("Sec-Fetch-Site", check.site)
		res := httptest.NewRecorder()
		app.routes().ServeHTTP(res, req)
		if res.Code != check.status {
			t.Errorf("status %d, expected %d", res.Code, check.status)
		}
		if res.Header().Get("Cache-Control") != "no-store" {
			t.Error("authorization response must not be cached")
		}
	}
}
