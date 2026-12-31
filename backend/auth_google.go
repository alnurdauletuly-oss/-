package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/oauth2"
)

const googleCallbackPath = "/api/auth/google/callback"
const googleFlowAge = 10 * time.Minute

type googleLogin struct {
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	client   *http.Client
}

func loadGoogleLogin(local bool) (*googleLogin, error) {
	id, secret, target := os.Getenv("JOSPAT_GOOGLE_CLIENT_ID"), os.Getenv("JOSPAT_GOOGLE_CLIENT_SECRET"), os.Getenv("JOSPAT_GOOGLE_REDIRECT_URL")
	if id == "" && secret == "" && target == "" {
		return nil, nil
	}
	redirect, err := url.Parse(target)
	if err != nil || id == "" || secret == "" || redirect.Hostname() == "" || redirect.User != nil ||
		redirect.Path != googleCallbackPath || redirect.RawPath != "" || redirect.RawQuery != "" || redirect.ForceQuery || redirect.Fragment != "" {
		return nil, errors.New("configure Google client ID, secret and full callback URL")
	}
	if redirect.Scheme != "https" {
		ip := net.ParseIP(redirect.Hostname())
		if !local || redirect.Scheme != "http" || (redirect.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback())) {
			return nil, errors.New("Google callback requires HTTPS or local HTTP preview")
		}
	}
	return newGoogleLogin(id, secret, target, "https://accounts.google.com",
		"https://accounts.google.com/o/oauth2/v2/auth", "https://oauth2.googleapis.com/token", "https://www.googleapis.com/oauth2/v3/certs"), nil
}

func newGoogleLogin(id, secret, callback, issuer, authorize, token, keys string) *googleLogin {
	client := &http.Client{Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("unexpected provider redirect") }}
	ctx := oidc.ClientContext(context.Background(), client)
	return &googleLogin{client: client, oauth: oauth2.Config{
		ClientID: id, ClientSecret: secret, RedirectURL: callback, Scopes: []string{oidc.ScopeOpenID, "email"},
		Endpoint: oauth2.Endpoint{AuthURL: authorize, TokenURL: token, AuthStyle: oauth2.AuthStyleInParams},
	}, verifier: oidc.NewVerifier(issuer, oidc.NewRemoteKeySet(ctx, keys), &oidc.Config{ClientID: id})}
}

func (app *application) googleCookieName() string {
	if app.secureCookies {
		return "__Host-jospat-google"
	}
	return "jospat-google-dev"
}

func (app *application) setGoogleCookie(w http.ResponseWriter, state string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: app.googleCookieName(), Value: state, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: app.secureCookies, SameSite: http.SameSiteLaxMode})
}

func googleReturn(w http.ResponseWriter, r *http.Request, result string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	target := "/#home"
	if result != "" {
		target = "/?" + url.Values{"google": {result}}.Encode() + "#home"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (app *application) startGoogle(w http.ResponseWriter, r *http.Request, session []byte) {
	if !app.allowAuth(w, r, "google-start", "", 25, 0) {
		return
	}
	state, digest := newAuthSecret()
	nonce, _ := newAuthSecret()
	verifier := oauth2.GenerateVerifier()
	var pilot string
	if session == nil && app.pilotEnabled(r) {
		raw := r.URL.Query().Get("pilot")
		if _, ok := readPilotContext(raw); ok {
			pilot = raw
		}
	}
	_, err := app.db.Exec(r.Context(), `INSERT INTO google_auth_flows (state_hash,nonce,verifier,link_session,expires_at,pilot_context)
		VALUES ($1,$2,$3,$4,now()+$5::int*interval '1 second',$6)`, digest, nonce, verifier, session, int(googleFlowAge/time.Second), pilot)
	if err != nil {
		app.recordPilot(r, pilot, "", "home", pilotAction{"pilot_login_failure", "google_start"})
		databaseError(w, "start Google sign-in", err)
		return
	}
	app.setGoogleCookie(w, state, int(googleFlowAge/time.Second))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, app.google.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce)), http.StatusSeeOther)
}

type googleIdentity struct {
	email         string
	subject       string
	authoritative bool
}

func (provider *googleLogin) identity(ctx context.Context, code, verifier, nonce string) (googleIdentity, error) {
	ctx = oidc.ClientContext(ctx, provider.client)
	token, err := provider.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return googleIdentity{}, err
	}
	raw, _ := token.Extra("id_token").(string)
	idToken, err := provider.verifier.Verify(ctx, raw)
	if err != nil {
		return googleIdentity{}, err
	}
	if idToken.Nonce != nonce || idToken.Subject == "" || !validGoalText(idToken.Subject, 255) {
		return googleIdentity{}, errors.New("invalid Google identity")
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		HostedDomain  string `json:"hd"`
	}
	if err = idToken.Claims(&claims); err != nil {
		return googleIdentity{}, err
	}
	email := strings.ToLower(strings.TrimSpace(claims.Email))
	if !claims.EmailVerified || !validEmail(email) {
		return googleIdentity{}, errGoogleUnverified
	}
	return googleIdentity{email: email, subject: idToken.Subject, authoritative: strings.HasSuffix(email, "@gmail.com") || claims.HostedDomain != ""}, nil
}

var errGoogleUnverified = errors.New("email verification required")
var errGoogleLinkRequired = errors.New("link existing account")

func (app *application) finishGoogle(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	cookie, err := r.Cookie(app.googleCookieName())
	digest := authSecretDigest(state)
	if err != nil || digest == nil || subtle.ConstantTimeCompare([]byte(state), []byte(cookie.Value)) != 1 {
		googleReturn(w, r, "failed")
		return
	}
	app.setGoogleCookie(w, "", -1)
	var nonce, verifier, pilot string
	var linkSession []byte
	err = app.db.QueryRow(r.Context(), `DELETE FROM google_auth_flows WHERE state_hash=$1 AND expires_at>now()
		RETURNING nonce,verifier,link_session,pilot_context`, digest).Scan(&nonce, &verifier, &linkSession, &pilot)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			logGoogleFailure("consume Google flow", err)
		}
		googleReturn(w, r, "failed")
		return
	}
	failed := func(result, step string) {
		app.recordPilot(r, pilot, "", "home", pilotAction{"pilot_login_failure", step})
		googleReturn(w, r, result)
	}
	code := r.URL.Query().Get("code")
	if r.URL.Query().Get("error") != "" || code == "" || len(code) > 2048 {
		failed("cancelled", "google_callback")
		return
	}
	if linkSession != nil && subtle.ConstantTimeCompare(linkSession, app.sessionDigest(r)) != 1 {
		failed("failed", "google_callback")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	identity, err := app.google.identity(ctx, code, verifier, nonce)
	switch {
	case errors.Is(err, errGoogleUnverified):
		failed("verify_email", "google_callback")
		return
	case err != nil:
		logGoogleFailure("verify Google identity", err)
		failed("failed", "google_callback")
		return
	}
	if linkSession != nil {
		googleReturn(w, r, app.linkGoogle(ctx, identity, linkSession))
		return
	}
	account, registered, err := app.googleAccount(ctx, identity)
	switch {
	case errors.Is(err, errGoogleLinkRequired):
		failed("link_required", "google_callback")
		return
	case errors.Is(err, errGoogleUnverified):
		failed("verify_email", "google_callback")
		return
	case err != nil:
		logGoogleFailure("find Google account", err)
		failed("failed", "google_callback")
		return
	}
	if registered {
		app.recordPilot(r, pilot, account, "home", pilotAction{"pilot_google_signup", ""})
	}
	session, newDigest := newAuthSecret()
	tag, err := app.db.Exec(ctx, `WITH eligible AS (
		SELECT id FROM users WHERE id=$3::text::uuid AND google_subject=$5 AND email_verified_at IS NOT NULL FOR NO KEY UPDATE
	), revoked AS (DELETE FROM sessions WHERE token_hash=$1 AND EXISTS(SELECT 1 FROM eligible))
	INSERT INTO sessions (token_hash,user_id,expires_at) SELECT $2,id,$4 FROM eligible`,
		app.sessionDigest(r), newDigest, account, time.Now().Add(sessionAge), identity.subject)
	if err != nil || tag.RowsAffected() != 1 {
		if err != nil {
			logGoogleFailure("create Google session", err)
		}
		failed("failed", "session")
		return
	}
	app.setSessionCookie(w, session, int(sessionAge/time.Second))
	app.recordPilot(r, pilot, account, "home", pilotAction{"pilot_login_success", ""})
	googleReturn(w, r, "")
}

func (app *application) googleAccount(ctx context.Context, identity googleIdentity) (string, bool, error) {
	var id string
	const lookup = `SELECT id::text FROM users WHERE google_subject=$1 AND email_verified_at IS NOT NULL`
	err := app.db.QueryRow(ctx, lookup, identity.subject).Scan(&id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, false, err
	}
	if !identity.authoritative {
		return "", false, errGoogleUnverified
	}
	var hash [32]byte
	var salt [16]byte
	rand.Read(hash[:])
	rand.Read(salt[:])
	err = app.db.QueryRow(ctx, `INSERT INTO users (email,password_hash,password_salt,email_verified_at,google_subject)
		VALUES ($1,$2,$3,now(),$4) ON CONFLICT DO NOTHING RETURNING id::text`,
		identity.email, hash[:], salt[:], identity.subject).Scan(&id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, err == nil, err
	}
	err = app.db.QueryRow(ctx, lookup, identity.subject).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, errGoogleLinkRequired
	}
	return id, false, err
}

func (app *application) linkGoogle(ctx context.Context, identity googleIdentity, session []byte) string {
	tag, err := app.db.Exec(ctx, `UPDATE users AS u SET google_subject=$1 WHERE email=$2 AND email_verified_at IS NOT NULL
		AND (google_subject IS NULL OR google_subject=$1) AND EXISTS (
			SELECT 1 FROM sessions s WHERE s.user_id=u.id AND s.token_hash=$3 AND s.expires_at>now()
		)`, identity.subject, identity.email, session)
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) && postgres.Code == "23505" {
		return "link_conflict"
	}
	if err != nil {
		logGoogleFailure("link Google identity", err)
		return "failed"
	}
	if tag.RowsAffected() != 1 {
		return "link_conflict"
	}
	return "linked"
}

func logGoogleFailure(action string, err error) { log.Printf("%s: %T", action, err) }
