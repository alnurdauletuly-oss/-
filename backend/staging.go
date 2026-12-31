package main

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

const stagingAccount = "pilot-smoke@example.invalid"

type stagingSettings struct {
	gate, password, reportToken string
}

func loadStagingSettings(databaseURL string) (stagingSettings, error) {
	settings := stagingSettings{
		gate: os.Getenv("JOSPAT_STAGING_GATE"), password: os.Getenv("JOSPAT_STAGING_PASSWORD"),
		reportToken: os.Getenv("JOSPAT_MODERATOR_ANALYTICS_TOKEN"),
	}
	database, err := url.Parse(databaseURL)
	if err != nil || database.Scheme != "postgresql" || database.Path != "/jospat_staging" ||
		!strings.HasPrefix(database.Hostname(), "dpg-") || strings.Contains(database.Hostname(), ".") ||
		database.RawQuery != "" || database.Fragment != "" {
		return settings, errors.New("staging requires the internal Render URL of the dedicated jospat_staging database")
	}
	if os.Getenv("JOSPAT_INSECURE_DEV") == "1" || os.Getenv("JOSPAT_ANALYTICS_ENABLED") != "1" ||
		os.Getenv("JOSPAT_ANALYTICS_URL") != "" || len(settings.gate) < 32 || len(settings.password) < 32 ||
		len(settings.reportToken) < 32 || !validPassword(settings.password) ||
		settings.gate == settings.password || settings.gate == settings.reportToken || settings.password == settings.reportToken {
		return settings, errors.New("staging requires secure cookies, local analytics and three distinct staging credentials")
	}
	return settings, nil
}

func (s stagingSettings) seed(ctx context.Context, db *pgxpool.Pool) error {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	hash, err := pbkdf2.Key(sha256.New, s.password, salt, 600000, 32)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `INSERT INTO users (email,password_hash,password_salt,email_verified_at)
		VALUES ($1,$2,$3,now()) ON CONFLICT (email) DO UPDATE
		SET password_hash=excluded.password_hash,password_salt=excluded.password_salt,email_verified_at=now()`,
		stagingAccount, hash, salt)
	return err
}

func (s stagingSettings) guard(next http.Handler) http.Handler {
	const cookie = "__Host-jospat-stage"
	const signIn = "/__staging/access"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow")
		path := r.URL.Path
		if path == "/healthz" || path == "/api/moderator/pilot-events" ||
			path == "/api/support" || path == "/api/support/audit" ||
			(strings.HasPrefix(path, "/api/support/") && r.Method == http.MethodPatch) {
			next.ServeHTTP(w, r)
			return
		}
		if path == signIn {
			if r.Method == http.MethodPost {
				r.Body = http.MaxBytesReader(w, r.Body, 2048)
				if r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.ParseForm() != nil ||
					subtle.ConstantTimeCompare([]byte(r.PostForm.Get("code")), []byte(s.gate)) != 1 {
					http.Error(w, "Staging access denied", http.StatusUnauthorized)
					return
				}
				http.SetCookie(w, &http.Cookie{Name: cookie, Value: s.gate, Path: "/", Secure: true,
					HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 8 * 60 * 60})
				http.Redirect(w, r, "/landing/", http.StatusSeeOther)
				return
			}
			if r.Method != http.MethodGet {
				http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; form-action 'self'; frame-ancestors 'none'")
			_, _ = w.Write([]byte(`<!doctype html><html lang="ru"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>JOSPAT · Тестовый стенд</title><h1>JOSPAT · Тестовый стенд</h1><p>Только синтетические данные.</p><form method="post"><label>Код доступа <input type="password" name="code" required></label><button>Открыть стенд</button></form></html>`))
			return
		}
		access, err := r.Cookie(cookie)
		if err != nil || subtle.ConstantTimeCompare([]byte(access.Value), []byte(s.gate)) != 1 {
			if (path == "/" || path == "/landing" || path == "/landing/") && r.Method == http.MethodGet {
				http.Redirect(w, r, signIn, http.StatusSeeOther)
				return
			}
			http.Error(w, "Staging access required", http.StatusUnauthorized)
			return
		}
		switch path {
		case "/api/auth/register", "/api/auth/verify-email", "/api/auth/resend-verification",
			"/api/auth/forgot-password", "/api/auth/reset-password":
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}
