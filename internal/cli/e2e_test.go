package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestE2ESecretsConfigAuthAndExitCodes(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("CLOUDSDK_CONFIG", cfgDir)
	t.Setenv("CLOUDSDK_AUTH_ACCESS_TOKEN", "e2e-token-123")

	// 1. config set / get / list
	var out, errBuf bytes.Buffer
	code := Execute(context.Background(), []string{"config", "set", "project", "demo-proj"}, strings.NewReader(""), &out, &errBuf, nil)
	if code != 0 {
		t.Fatalf("config set failed (%d): %s", code, errBuf.String())
	}
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"config", "get", "core/project"}, strings.NewReader(""), &out, &errBuf, nil)
	if code != 0 || strings.TrimSpace(out.String()) != "demo-proj" {
		t.Fatalf("config get failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 2. auth print-access-token
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"auth", "print-access-token"}, strings.NewReader(""), &out, &errBuf, nil)
	if code != 0 || strings.TrimSpace(out.String()) != "e2e-token-123" {
		t.Fatalf("auth print-access-token failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	// 3. Unimplemented command -> exit code 2
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"spanner", "instances", "list"}, strings.NewReader(""), &out, &errBuf, nil)
	if code != 2 || !strings.Contains(errBuf.String(), "not implemented") {
		t.Fatalf("expected exit 2 for unimplemented command, got %d (%q)", code, errBuf.String())
	}

	// 4. Synthetic Secret Manager server with schema-derived request validation
	var seenCreate, seenAddVer, seenAccess, seenDelete bool
	smSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer e2e-token-123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Header.Get("X-Goog-User-Project") != "demo-proj" {
			http.Error(w, "missing X-Goog-User-Project", http.StatusBadRequest)
			return
		}
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "gstratus/") {
			http.Error(w, "missing User-Agent", http.StatusBadRequest)
			return
		}

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/projects/demo-proj/secrets":
			if r.URL.Query().Get("secretId") != "api-key" {
				http.Error(w, "missing secretId", http.StatusBadRequest)
				return
			}
			seenCreate = true
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "projects/demo-proj/secrets/api-key"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/projects/demo-proj/secrets/api-key:addVersion":
			seenAddVer = true
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "projects/demo-proj/secrets/api-key/versions/1"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/demo-proj/secrets":
			if r.URL.Query().Get("pageToken") == "" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"secrets":       []map[string]any{{"name": "projects/demo-proj/secrets/api-key", "createTime": "2026-01-01T00:00:00Z"}},
					"nextPageToken": "p2",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"secrets": []map[string]any{{"name": "projects/demo-proj/secrets/db-pass", "createTime": "2026-01-02T00:00:00Z"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/demo-proj/secrets/api-key":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "projects/demo-proj/secrets/api-key"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/demo-proj/secrets/api-key/versions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"versions": []map[string]any{{"name": "projects/demo-proj/secrets/api-key/versions/1", "state": "ENABLED"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/demo-proj/secrets/api-key/versions/latest:access":
			seenAccess = true
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":    "projects/demo-proj/secrets/api-key/versions/1",
				"payload": map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("super-secret-value"))},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/projects/demo-proj/secrets/api-key":
			seenDelete = true
			_ = json.NewEncoder(w).Encode(map[string]any{})
		default:
			http.Error(w, "unexpected route "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer smSrv.Close()

	rc := &RunnerConfig{SecretManagerBaseURL: smSrv.URL}

	// secrets create with --data-file
	dataFile := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(dataFile, []byte("super-secret-value"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"secrets", "create", "api-key", "--data-file=" + dataFile}, strings.NewReader(""), &out, &errBuf, rc)
	if code != 0 || !seenCreate || !seenAddVer {
		t.Fatalf("secrets create failed (%d): %s", code, errBuf.String())
	}

	// secrets list with pagination + --filter + --format=value(name) + --log-http
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"secrets", "list", "--filter=name=*db-pass", "--format=value(name)", "--log-http"}, strings.NewReader(""), &out, &errBuf, rc)
	if code != 0 || strings.TrimSpace(out.String()) != "projects/demo-proj/secrets/db-pass" {
		t.Fatalf("secrets list failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}
	if strings.Contains(errBuf.String(), "e2e-token-123") {
		t.Fatalf("log-http leaked bearer token")
	}

	// secrets describe
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"secrets", "describe", "api-key", "--format=json"}, strings.NewReader(""), &out, &errBuf, rc)
	if code != 0 || !strings.Contains(out.String(), "projects/demo-proj/secrets/api-key") {
		t.Fatalf("secrets describe failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	// secrets versions list
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"secrets", "versions", "list", "api-key", "--format=value(state)"}, strings.NewReader(""), &out, &errBuf, rc)
	if code != 0 || strings.TrimSpace(out.String()) != "ENABLED" {
		t.Fatalf("secrets versions list failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	// secrets versions access (raw decoded bytes to stdout)
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"secrets", "versions", "access", "latest", "--secret=api-key"}, strings.NewReader(""), &out, &errBuf, rc)
	if code != 0 || !seenAccess || out.String() != "super-secret-value" {
		t.Fatalf("secrets versions access failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	// secrets delete --quiet
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"secrets", "delete", "api-key", "--quiet"}, strings.NewReader(""), &out, &errBuf, rc)
	if code != 0 || !seenDelete {
		t.Fatalf("secrets delete failed (%d): %s", code, errBuf.String())
	}

	// top-level --help lists all groups from specs
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"--help"}, strings.NewReader(""), &out, &errBuf, nil)
	if code != 0 {
		t.Fatalf("top-level --help failed (%d): %s", code, errBuf.String())
	}
	for _, grp := range []string{"auth", "compute", "config", "run", "secrets", "storage"} {
		if !strings.Contains(out.String(), grp) {
			t.Fatalf("top-level --help missing group %q:\n%s", grp, out.String())
		}
	}

	// group --help lists subcommands from specs
	out.Reset()
	errBuf.Reset()
	code = Execute(context.Background(), []string{"compute", "--help"}, strings.NewReader(""), &out, &errBuf, nil)
	if code != 0 || !strings.Contains(out.String(), "disks list") || !strings.Contains(out.String(), "instances list") {
		t.Fatalf("compute --help failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}
}
