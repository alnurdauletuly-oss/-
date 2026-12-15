package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResendAuthMail(t *testing.T) {
	const from = "auth@example.test"
	const to = "user@example.test"
	const token = "local-test-code"
	mux := http.NewServeMux()
	mux.HandleFunc("POST /emails", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("missing Resend authentication or content type")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var data struct {
			From, Subject, Text string
			To                  []string
		}
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil || data.From != from ||
			len(data.To) != 1 || data.To[0] != to {
			t.Error("unexpected Resend payload")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if data.Subject == "JOSPAT — подтверждение email" && strings.Contains(data.Text, token) {
			w.WriteHeader(http.StatusOK)
			return
		}
		if data.Subject != "JOSPAT — восстановление пароля" || !strings.Contains(data.Text, token) {
			t.Error("missing password reset code")
		}
		w.WriteHeader(http.StatusTooManyRequests)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	mailer := resendAuthMailer{client: server.Client(), endpoint: server.URL + "/emails", key: "test-key", from: from}
	message := authMessage{authMailJob: authMailJob{email: to, purpose: "verify"}, token: token}
	if err := mailer.send(t.Context(), message); err != nil {
		t.Fatal(err)
	}
	message.purpose = "reset"
	if err := mailer.send(context.Background(), message); !errors.Is(err, resendMailStatus(429)) {
		t.Fatalf("expected Resend status 429, got %v", err)
	}
}

func TestAuthMailConfiguration(t *testing.T) {
	for _, name := range []string{"ADDR", "FROM", "USER", "PASSWORD", "TLS"} {
		t.Setenv("JOSPAT_SMTP_"+name, "")
	}
	t.Setenv("JOSPAT_RESEND_API_KEY", "test-key")
	t.Setenv("JOSPAT_RESEND_FROM", "auth@example.test")
	if sender, err := authMailSender(true); sender == nil || err != nil {
		t.Fatalf("Resend should enable secure startup: %v", err)
	}
	t.Setenv("JOSPAT_SMTP_ADDR", "smtp.example.test:587")
	if _, err := authMailSender(true); err == nil {
		t.Fatal("simultaneous SMTP and Resend settings should be rejected")
	}
}
