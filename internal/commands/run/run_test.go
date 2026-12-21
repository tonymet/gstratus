package run

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tonymet/gstratus/internal/transport"
)

func TestRunCommands(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/projects/demo-proj/locations/-/services":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"services": []map[string]any{{"name": "projects/demo-proj/locations/us-west1/services/web", "uri": "https://web.run.app"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v2/projects/demo-proj/locations/us-west1/services/web":
			http.Error(w, "not found", http.StatusNotFound)
		case r.Method == http.MethodPost && r.URL.Path == "/v2/projects/demo-proj/locations/us-west1/services":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "projects/demo-proj/locations/us-west1/operations/op-1"})
		case r.Method == http.MethodGet && r.URL.Path == "/v2/projects/demo-proj/locations/us-west1/operations/op-1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"done":     true,
				"response": map[string]any{"name": "projects/demo-proj/locations/us-west1/services/web", "uri": "https://web.run.app"},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/v2/projects/demo-proj/locations/us-west1/services/web":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "projects/demo-proj/locations/us-west1/operations/op-1"})
		default:
			http.Error(w, "unexpected: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var out, errBuf bytes.Buffer
	opts := Options{
		BaseURL: srv.URL,
		Project: "demo-proj",
		Quiet:   true,
		Client:  &transport.Client{TokenFunc: func(context.Context) (string, error) { return "tok", nil }},
		Stdout:  &out,
		Stderr:  &errBuf,
	}

	opts.Format = "value(uri)"
	if code := Run(context.Background(), []string{"services", "list"}, opts); code != 0 || strings.TrimSpace(out.String()) != "https://web.run.app" {
		t.Fatalf("run services list failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	out.Reset()
	opts.Format = "json"
	if code := Run(context.Background(), []string{"deploy", "web", "--image=gcr.io/p/web:v1", "--region=us-west1"}, opts); code != 0 || !strings.Contains(out.String(), "https://web.run.app") {
		t.Fatalf("run deploy failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	if code := Run(context.Background(), []string{"services", "delete", "web", "--region=us-west1"}, opts); code != 0 {
		t.Fatalf("run services delete failed (%d): err=%q", code, errBuf.String())
	}
}
