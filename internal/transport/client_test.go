package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRetryAndLogScrubbing(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := attempts.Add(1)
		if r.Header.Get("Authorization") != "Bearer secret-token-xyz" {
			http.Error(w, "missing auth", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("X-Goog-User-Project") != "quota-proj" {
			http.Error(w, "missing quota project", http.StatusBadRequest)
			return
		}
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		if n == 2 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"ok": "yes"})
	}))
	defer srv.Close()

	var logBuf bytes.Buffer
	c := &Client{
		TokenFunc:    func(context.Context) (string, error) { return "secret-token-xyz", nil },
		QuotaProject: "quota-proj",
		LogWriter:    &logBuf,
		MaxRetries:   3,
		BaseBackoff:  5 * time.Millisecond,
	}

	var out map[string]string
	if err := c.DoJSON(context.Background(), http.MethodGet, srv.URL+"/v1/test", nil, &out); err != nil {
		t.Fatalf("DoJSON failed: %v", err)
	}
	if out["ok"] != "yes" || attempts.Load() != 3 {
		t.Fatalf("unexpected result: out=%v attempts=%d", out, attempts.Load())
	}
	logs := logBuf.String()
	if strings.Contains(logs, "secret-token-xyz") {
		t.Fatalf("log output leaked bearer token: %s", logs)
	}
	if !strings.Contains(logs, "Authorization: [REDACTED]") {
		t.Fatalf("expected redacted Authorization header in logs: %s", logs)
	}
}

func TestTruncatedStreamAndLROPolling(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/truncated" {
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("short"))
			return
		}
		n := polls.Add(1)
		if n < 3 {
			_ = json.NewEncoder(w).Encode(map[string]any{"done": false})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "response": map[string]any{"id": "123"}})
	}))
	defer srv.Close()

	c := &Client{MaxRetries: 1, BaseBackoff: 5 * time.Millisecond}
	_, err := c.DoRaw(context.Background(), http.MethodGet, srv.URL+"/truncated", nil, "")
	if err == nil {
		t.Fatal("expected error on truncated stream")
	}

	op, err := c.PollOperation(context.Background(), srv.URL+"/op", 5*time.Millisecond)
	if err != nil {
		t.Fatalf("PollOperation failed: %v", err)
	}
	if polls.Load() != 3 || op["done"] != true {
		t.Fatalf("unexpected LRO state: polls=%d op=%v", polls.Load(), op)
	}

	// APIError check
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer errSrv.Close()
	_, err = c.DoRaw(context.Background(), http.MethodGet, errSrv.URL, nil, "")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
		t.Fatalf("expected APIError 404, got %v", err)
	}
}
