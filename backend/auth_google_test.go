package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	app := &application{db: db, secureCookies: true, google: newGoogleLogin(clientID, "local-secret", callback,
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
	run := func(code, email, subject, result string, corruptNonce bool, cookies ...*http.Cookie) *http.Cookie {
		t.Helper()
		start := "/api/auth/google/start"
		if len(cookies) > 0 {
			start = "/api/auth/google/link"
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
	first := account(run("signup", "new-jospat@gmail.com", "new-sub", "", false))
	if first != account(run("login", "new-jospat@gmail.com", "new-sub", "", false)) {
		t.Fatal("repeat Google login changed the account")
	}
	existing := login("existing-jospat@gmail.com")
	run("existing", "existing-jospat@gmail.com", "existing-sub", "link_required", false)
	run("link", "existing-jospat@gmail.com", "existing-sub", "linked", false, existing)
	if account(existing) != account(run("linked-login", "existing-jospat@gmail.com", "existing-sub", "", false)) {
		t.Fatal("Google login did not return the linked workspace")
	}
	run("nonce", "nonce-jospat@gmail.com", "nonce-sub", "failed", true)
	run("external", "external@example.test", "external-sub", "verify_email", false)
}
