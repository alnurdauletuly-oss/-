package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestGoogleSignupLoginAndLink(t *testing.T) {
	request, login, _, db := testAPIWithMail(t)
	if got := request("GET", "/api/auth/providers", "", nil, "", 200).Body.String(); got != "{\"google\":false}\n" {
		t.Fatalf("unexpected result with Google disabled: %s", got)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	header := encode([]byte(`{"alg":"RS256","kid":"local"}`))
	const clientID = "local-jospat"
	const callback = "https://jospat.test" + googleCallbackPath
	type grant struct {
		challenge, token string
	}
	var mu sync.Mutex
	grants := make(map[string]grant)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "local", "alg": "RS256", "use": "sig",
			"n": encode(key.N.Bytes()), "e": encode(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		code := r.FormValue("code")
		grant, exists := grants[code]
		delete(grants, code)
		mu.Unlock()
		if !exists || r.FormValue("client_id") != clientID || r.FormValue("client_secret") != "local-secret" ||
			r.FormValue("redirect_uri") != callback || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != grant.challenge {
			respond(w, 400, map[string]string{"error": "invalid_grant"})
			return
		}
		respond(w, 200, map[string]any{"access_token": "local-token", "token_type": "Bearer", "expires_in": 300, "id_token": grant.token})
	})
	provider := httptest.NewServer(mux)
	defer provider.Close()
	app := &application{db: db, secureCookies: true, analyticsLocal: true, moderatorToken: "local-go-test-only-token-0123456789", google: newGoogleLogin(clientID, "local-secret", callback,
		provider.URL, provider.URL+"/authorize", provider.URL+"/token", provider.URL+"/keys")}
	handler := app.routes()
	call := func(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		return res
	}
	if got := call("/api/auth/providers").Body.String(); got != "{\"google\":true}\n" {
		t.Fatalf("unexpected result with Google enabled: %s", got)
	}
	const pilotVisitor = "a8888888-8888-4888-8888-888888888888"
	const pilotVisit = "a9999999-9999-4999-8999-999999999999"
	const pilotRepeat = "a7777777-7777-4777-8777-777777777777"
	const pilotPath = pilotVisitor + ":" + pilotVisit + ":telegram:desktop"
	run := func(code, email, subject, result string, corruptNonce bool, cookies ...*http.Cookie) *http.Cookie {
		t.Helper()
		start := "/api/auth/google/start"
		if len(cookies) > 0 {
			start = "/api/auth/google/link"
		} else if code == "signup" {
			start += "?" + url.Values{"pilot": {pilotPath}}.Encode()
		} else if code == "login" {
			start += "?" + url.Values{"pilot": {pilotVisitor + ":" + pilotRepeat + ":direct:desktop"}}.Encode()
		}
		begin := call(start, cookies...)
		location, err := url.Parse(begin.Header().Get("Location"))
		if err != nil || begin.Code != 303 || location.Scheme+"://"+location.Host != provider.URL || location.Path != "/authorize" {
			t.Fatalf("unexpected authorization response: %d %s", begin.Code, begin.Header().Get("Location"))
		}
		query := location.Query()
		if query.Get("code_challenge_method") != "S256" || query.Get("code_challenge") == "" || query.Get("nonce") == "" ||
			query.Get("redirect_uri") != callback || query.Get("response_type") != "code" {
			t.Fatalf("invalid authorization request: %v", query)
		}
		stateCookies := begin.Result().Cookies()
		if len(stateCookies) != 1 || !stateCookies[0].Secure || !stateCookies[0].HttpOnly || stateCookies[0].SameSite != http.SameSiteLaxMode {
			t.Fatal("missing protected state cookie")
		}
		nonce := query.Get("nonce")
		if corruptNonce {
			nonce = "wrong-nonce"
		}
		now := time.Now()
		claims, err := json.Marshal(map[string]any{"iss": provider.URL, "aud": clientID, "sub": subject,
			"email": email, "email_verified": true, "nonce": nonce, "iat": now.Unix(), "exp": now.Add(time.Minute).Unix()})
		if err != nil {
			t.Fatal(err)
		}
		payload := header + "." + encode(claims)
		digest := sha256.Sum256([]byte(payload))
		signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		grants[code] = grant{query.Get("code_challenge"), payload + "." + encode(signature)}
		mu.Unlock()
		path := googleCallbackPath + "?" + url.Values{"code": {code}, "state": {query.Get("state")}}.Encode()
		if got := call(path, cookies...).Header().Get("Location"); got != "/?google=failed#home" {
			t.Fatalf("callback without state cookie returned %q", got)
		}
		cookies = append(cookies, stateCookies[0])
		finish := call(path, cookies...)
		target := "/#home"
		if result != "" {
			target = "/?google=" + result + "#home"
		}
		if got := finish.Header().Get("Location"); finish.Code != 303 || got != target {
			t.Fatalf("callback expected %q, got %d %q", target, finish.Code, got)
		}
		if got := call(path, cookies...).Header().Get("Location"); got != "/?google=failed#home" {
			t.Fatalf("replayed callback returned %q", got)
		}
		for _, cookie := range finish.Result().Cookies() {
			if cookie.Name == app.cookieName() {
				if result != "" {
					t.Fatal("unexpected session cookie")
				}
				return cookie
			}
		}
		if result == "" {
			t.Fatal("missing session cookie")
		}
		return nil
	}
	account := func(cookie *http.Cookie) string {
		t.Helper()
		return request("GET", "/api/auth/me", "", cookie, "", 200).Body.String()
	}
	route := func(method, path, body, pilot, manual, etag, token string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if pilot != "" {
			req.Header.Set("X-Jospat-Pilot", pilot)
		}
		if manual != "" {
			req.Header.Set("X-Jospat-Pilot-Manual", manual)
		}
		if etag != "" {
			req.Header.Set("If-Match", etag)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s: expected %d, got %d %s", method, path, status, res.Code, res.Body.String())
		}
		return res
	}
	record := func(visit, source, site, section, kind string, offset, seconds int, n int, signed bool, cookie *http.Cookie) string {
		t.Helper()
		var tags [3]string
		if source == "telegram" {
			tags = [3]string{"telegram", "winter", "clip_1"}
		}
		body, err := json.Marshal(analyticsBatch{Events: []analyticsEvent{{
			ID: fmt.Sprintf("a8888888-8888-4888-8888-%012d", n), Visitor: pilotVisitor, Visit: visit, Site: site,
			Section: section, Kind: kind, Seconds: seconds, Device: "desktop", Source: source, Occurred: time.Now().UnixMilli() + int64(offset),
			SignedIn: signed, UTMSource: tags[0], UTMCampaign: tags[1], UTMContent: tags[2],
		}}})
		if err != nil {
			t.Fatal(err)
		}
		route("POST", "/api/analytics/events", string(body), "", "", "", "", cookie, 204)
		return string(body)
	}
	record(pilotVisit, "telegram", "landing", "landing", "arrive", -10000, 0, 1, false, nil)
	duplicate := record(pilotVisit, "telegram", "landing", "landing", "active", -8000, 2, 2, false, nil)
	route("POST", "/api/analytics/events", duplicate, "", "", "", "", nil, 204)
	// Same-origin tracked CTA followed by product readiness, with an identical handoff identifier.
	for n, kind := range []string{"launch", "join"} {
		site, section := "landing", "landing"
		if kind == "join" {
			site, section = "app", "home"
		}
		event := analyticsEvent{ID: fmt.Sprintf("a8888888-8888-4888-8888-%012d", n+10), Visitor: pilotVisitor, Visit: pilotVisit,
			Site: site, Section: section, Kind: kind, Device: "desktop", Source: "telegram", Occurred: time.Now().UnixMilli() - int64(6000-1000*n),
			Bridge: "a0000000-0000-4000-8000-000000000001"}
		body, _ := json.Marshal(analyticsBatch{Events: []analyticsEvent{event}})
		route("POST", "/api/analytics/events", string(body), "", "", "", "", nil, 204)
	}
	record(pilotVisit, "telegram", "app", "home", "arrive", -4000, 0, 3, false, nil)
	firstCookie := run("signup", "new-jospat@gmail.com", "new-sub", "", false)
	first := account(firstCookie)
	record(pilotRepeat, "direct", "app", "home", "arrive", 0, 0, 4, false, nil)
	if first != account(run("login", "new-jospat@gmail.com", "new-sub", "", false)) {
		t.Fatal("repeat Google login changed the account")
	}
	const taskID = "test-pilot-task"
	workspace := route("GET", "/api/workspace", "", "", "", "", "", firstCookie, 200)
	draft := `{"tasks":[{"id":"test-pilot-task","name":"TEST_ONLY_KEEP_OUT_OF_ANALYTICS","date":"2026-12-31","done":false}],"events":[]}`
	create := route("PUT", "/api/workspace", draft, pilotPath, taskID, workspace.Header().Get("ETag"), "", firstCookie, 204)
	move := route("PUT", "/api/workspace", strings.Replace(draft, "2026-12-31", "2027-01-01", 1), pilotPath, "", create.Header().Get("ETag"), "", firstCookie, 204)
	complete := strings.Replace(strings.Replace(draft, "2026-12-31", "2027-01-01", 1), "false", "true", 1)
	route("PUT", "/api/workspace", complete, pilotPath, "", move.Header().Get("ETag"), "", firstCookie, 204)
	record(pilotVisit, "telegram", "app", "tasks", "active", 0, 5, 5, true, firstCookie)
	record(pilotVisit, "telegram", "app", "calendar", "active", 0, 5, 6, true, firstCookie)
	record(pilotVisit, "telegram", "app", "calendar", "calendar_saved", 0, 0, 7, true, firstCookie)
	const feed = "/api/moderator/pilot-events"
	route("GET", feed, "", "", "", "", "", firstCookie, 401)
	report := route("GET", feed, "", "", "", "", app.moderatorToken, nil, 200)
	var payload struct {
		Events []pilotWire
		Now    int64
	}
	if err := json.Unmarshal(report.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	var foundUTM bool
	recordsByAccount := make(map[string]bool)
	for _, event := range payload.Events {
		counts[event.Kind]++
		if event.Kind == "arrive" && event.UTMSource == "telegram" && event.UTMCampaign == "winter" && event.UTMContent == "clip_1" {
			foundUTM = true
		}
		if event.Retries == 1 {
			counts["duplicate"]++
		}
		if strings.HasPrefix(event.Kind, "pilot_") && event.Account != "" {
			recordsByAccount[event.Account] = true
		}
	}
	for kind, want := range map[string]int{"pilot_google_signup": 1, "pilot_login_success": 2, "pilot_manual_task_create": 1,
		"pilot_task_schedule": 1, "pilot_task_move": 1, "pilot_task_complete": 1, "duplicate": 1} {
		if counts[kind] != want {
			t.Fatalf("%s = %d, want %d; %v", kind, counts[kind], want, counts)
		}
	}
	if !foundUTM || len(recordsByAccount) != 1 || strings.Contains(report.Body.String(), "TEST_ONLY_KEEP_OUT_OF_ANALYTICS") ||
		strings.Contains(report.Body.String(), "gmail.com") || strings.Contains(report.Body.String(), firstCookie.Value) {
		t.Fatal("feed identity or privacy checks failed")
	}
	if destination := os.Getenv("JOSPAT_TEST_PILOT_SNAPSHOT"); destination != "" {
		if err := os.WriteFile(destination, report.Body.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("local OAuth and committed task producer counts: %v", counts)
	existing := login("existing-jospat@gmail.com")
	run("existing", "existing-jospat@gmail.com", "existing-sub", "link_required", false)
	run("link", "existing-jospat@gmail.com", "existing-sub", "linked", false, existing)
	if account(existing) != account(run("linked-login", "existing-jospat@gmail.com", "existing-sub", "", false)) {
		t.Fatal("Google login did not return the linked workspace")
	}
	run("nonce", "nonce-jospat@gmail.com", "nonce-sub", "failed", true)
	run("external", "external@example.test", "external-sub", "verify_email", false)
}
