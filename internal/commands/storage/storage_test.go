package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tonymet/gstratus/internal/transport"
)

func TestStorageCommands(t *testing.T) {
	stored := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/storage/v1/b":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{"name": "my-bucket", "location": "US"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/storage/v1/b/my-bucket/o":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"prefixes": []string{"logs/"},
				"items":    []map[string]any{{"name": "hello.txt", "size": "5"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/upload/storage/v1/b/my-bucket/o":
			b, _ := io.ReadAll(r.Body)
			stored[r.URL.Query().Get("name")] = b
			_ = json.NewEncoder(w).Encode(map[string]any{"name": r.URL.Query().Get("name")})
		case r.Method == http.MethodGet && r.URL.Path == "/storage/v1/b/my-bucket/o/hello.txt" && r.URL.Query().Get("alt") == "media":
			_, _ = w.Write(stored["hello.txt"])
		case r.Method == http.MethodDelete && r.URL.Path == "/storage/v1/b/my-bucket/o/hello.txt":
			delete(stored, "hello.txt")
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "not found: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var out, errBuf bytes.Buffer
	opts := Options{
		BaseURL: srv.URL,
		Project: "demo-proj",
		Client:  &transport.Client{TokenFunc: func(context.Context) (string, error) { return "tok", nil }},
		Stdout:  &out,
		Stderr:  &errBuf,
	}

	// ls buckets
	if code := Run(context.Background(), []string{"ls"}, opts); code != 0 || !strings.Contains(out.String(), "my-bucket") {
		t.Fatalf("storage ls failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	// ls objects
	out.Reset()
	if code := Run(context.Background(), []string{"ls", "gs://my-bucket"}, opts); code != 0 || !strings.Contains(out.String(), "gs://my-bucket/hello.txt") {
		t.Fatalf("storage ls bucket failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	// cp local -> gs://
	tmp := filepath.Join(t.TempDir(), "local.txt")
	if err := os.WriteFile(tmp, []byte("world"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := Run(context.Background(), []string{"cp", tmp, "gs://my-bucket/hello.txt"}, opts); code != 0 || string(stored["hello.txt"]) != "world" {
		t.Fatalf("storage cp upload failed (%d): err=%q", code, errBuf.String())
	}

	// cp gs:// -> stdout (-)
	out.Reset()
	if code := Run(context.Background(), []string{"cp", "gs://my-bucket/hello.txt", "-"}, opts); code != 0 || out.String() != "world" {
		t.Fatalf("storage cp download failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	// rm
	if code := Run(context.Background(), []string{"rm", "gs://my-bucket/hello.txt"}, opts); code != 0 || len(stored) != 0 {
		t.Fatalf("storage rm failed (%d): err=%q", code, errBuf.String())
	}
}
