package httpserver

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jhonsferg/corelog/internal/platform/config"
)

func TestReadyChecks(t *testing.T) {
	ok := func(context.Context) error { return nil }
	bad := func(context.Context) error { return errors.New("redis: connection refused") }
	cases := []struct {
		name   string
		opts   RouterOptions
		status int
		logged string
	}{
		{"all pass", RouterOptions{Ready: ok, ReadyChecks: []func(context.Context) error{ok, ok}}, http.StatusOK, ""},
		{"one check fails", RouterOptions{Ready: ok, ReadyChecks: []func(context.Context) error{ok, bad}}, http.StatusServiceUnavailable, "redis: connection refused"},
		{"base fails", RouterOptions{Ready: bad}, http.StatusServiceUnavailable, "redis: connection refused"},
		{"nil check ignored", RouterOptions{ReadyChecks: []func(context.Context) error{nil}}, http.StatusOK, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			tc.opts.Logger = slog.New(slog.NewJSONHandler(&buf, nil))
			rec := httptest.NewRecorder()
			NewRouterWith(config.ServerConfig{}, tc.opts).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ready", nil))
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d", rec.Code, tc.status)
			}
			if tc.status == http.StatusServiceUnavailable {
				if body := strings.TrimSpace(rec.Body.String()); body != `{"status":"unavailable"}` {
					t.Fatalf("body = %s", body)
				}
			}
			if tc.logged != "" && !strings.Contains(buf.String(), tc.logged) {
				t.Fatalf("log lacks the failure: %s", buf.String())
			}
			if tc.logged == "" && buf.Len() != 0 {
				t.Fatalf("unexpected log: %s", buf.String())
			}
		})
	}
}

func TestRouterTelemetryFlagKeepsHealthWorking(t *testing.T) {
	r := NewRouterWith(config.ServerConfig{}, RouterOptions{Telemetry: true})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}
