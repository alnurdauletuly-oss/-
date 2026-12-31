package main

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSupportReports(t *testing.T) {
	_, _, _, db := testAPIWithMail(t)
	const token = "local-test-moderator-token-123456789"
	app := &application{db: db, secureCookies: true, moderatorToken: token}
	handler := app.routes()
	const inbox = "/api/support"
	send := func(method, path, body, bearer string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
			req.Header.Set("X-Jospat-Moderator", "local_test_actor")
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, res.Code, want, res.Body)
		}
		return res
	}
	encode := func(value supportInput) string {
		t.Helper()
		body, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	input := supportInput{ID: "00000000-0000-4000-8000-000000000001", Kind: "bug", Section: "tasks",
		Subject: "Support test", Message: "Local support test message", Reply: "reply@example.test"}
	send("POST", inbox+"/reports", encode(input), "", 200)
	send("POST", inbox+"/reports", encode(input), "", 200)
	changed := input
	changed.Subject = "Changed subject"
	send("POST", inbox+"/reports", encode(changed), "", 409)
	changed.Kind = "unknown"
	send("POST", inbox+"/reports", encode(changed), "", 400)
	question := input
	question.ID, question.Kind = "00000000-0000-4000-8000-000000000002", "question"
	send("POST", inbox+"/reports", encode(question), "", 200)
	idea := input
	idea.ID, idea.Kind = "00000000-0000-4000-8000-000000000003", "idea"
	send("POST", inbox+"/reports", encode(idea), "", 200)
	send("GET", inbox, "", "", 401)
	send("GET", inbox, "", "wrong", 401)
	send("PATCH", inbox+"/"+input.ID, `{"status":"closed"}`, "", 401)
	send("PATCH", inbox+"/"+input.ID, `{"status":"invalid"}`, token, 400)
	send("PATCH", inbox+"/"+input.ID, `{"status":"closed"}`, token, 200)
	send("POST", inbox+"/reports", encode(input), "", 200)
	for _, report := range []supportInput{input, question, idea} {
		result := send("GET", inbox+"?kind="+report.Kind, "", token, 200)
		var page struct{ Items []supportReport }
		if err := json.Unmarshal(result.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || page.Items[0].ID != report.ID ||
			page.Items[0].CreatedAt <= 0 || page.Items[0].Reply != report.Reply {
			t.Fatalf("wrong report in %s: %s (%v)", report.Kind, result.Body, err)
		}
		if report.Kind == "bug" && page.Items[0].Status != "closed" {
			t.Fatal("retry changed moderation status")
		}
	}
	send("PATCH", inbox+"/"+input.ID, `{"status":"closed"}`, token, 200)
	send("GET", inbox+"/audit", "", "", 401)
	audit := send("GET", inbox+"/audit", "", token, 200).Body.String()
	if !strings.Contains(audit, `"actor":"local_test_actor"`) ||
		strings.Count(audit, `"report_id":"`+input.ID+`"`) != 1 || strings.Contains(audit, input.Message) ||
		strings.Contains(audit, input.Reply) || !strings.Contains(audit, `"previous_status":"new"`) {
		t.Fatal("support audit has incorrect fields")
	}
	send("GET", inbox+"?before=invalid", "", token, 400)
}
