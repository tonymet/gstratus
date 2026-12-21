package exec

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tonymet/gstratus/internal/specembed"
	"github.com/tonymet/gstratus/internal/transport"
)

func TestExecuteSpecComputeCommands(t *testing.T) {
	archive, closeFn, err := specembed.OpenDefault()
	if err != nil {
		t.Fatalf("OpenDefault failed: %v", err)
	}
	defer func() { _ = closeFn() }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/compute/v1/projects/demo-proj/zones":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{
					{"name": "us-west1-a", "status": "UP", "description": "us-west1-a"},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/compute/v1/projects/demo-proj/aggregated/disks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": map[string]any{
					"zones/us-west1-a": map[string]any{
						"disks": []map[string]any{
							{"name": "boot-disk", "sizeGb": "10", "status": "READY", "type": "pd-balanced"},
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/compute/v1/projects/demo-proj/global/networks/default":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"name":                  "default",
				"autoCreateSubnetworks": true,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/compute/v1/projects/demo-proj/aggregated/subnetworks":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": map[string]any{
					"regions/us-west1": map[string]any{
						"subnetworks": []map[string]any{
							{
								"name":        "us-west-1",
								"region":      "https://www.googleapis.com/compute/v1/projects/demo-proj/regions/us-west1",
								"network":     "https://www.googleapis.com/compute/v1/projects/demo-proj/global/networks/dual-stack",
								"ipCidrRange": "10.0.0.0/24",
							},
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/compute/v1/projects/demo-proj":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "demo-proj"})
		case r.Method == http.MethodGet && r.URL.Path == "/v2/projects/demo-proj/locations/us-west1/jobs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jobs": []map[string]any{
					{
						"name":    "projects/demo-proj/locations/us-west1/jobs/nightly",
						"creator": "dev@example.com",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v2/projects/demo-proj/locations/us-west1/jobs/nightly:run":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "projects/demo-proj/locations/us-west1/operations/op-job-1"})
		case r.Method == http.MethodGet && r.URL.Path == "/v2/projects/demo-proj/locations/us-west1/jobs/-/executions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"executions": []map[string]any{
					{
						"name":           "projects/demo-proj/locations/us-west1/jobs/nightly/executions/nightly-001",
						"job":            "projects/demo-proj/locations/us-west1/jobs/nightly",
						"succeededCount": 1,
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"projects": []map[string]any{{"projectId": "demo-proj", "name": "Demo", "projectNumber": "123"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/demo-proj/serviceAccounts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"accounts": []map[string]any{{"displayName": "Bot", "email": "bot@demo-proj.iam.gserviceaccount.com"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/demo-proj/services":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"services": []map[string]any{{"state": "ENABLED", "config": map[string]any{"name": "secretmanager.googleapis.com", "title": "Secret Manager API"}}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/projects/demo-proj/topics":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"topics": []map[string]any{{"name": "projects/demo-proj/topics/events"}},
			})
		default:
			http.Error(w, "unexpected "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var out, errBuf bytes.Buffer
	opts := Options{
		BaseURLOverride: srv.URL,
		Project:         "demo-proj",
		Client:          &transport.Client{TokenFunc: func(context.Context) (string, error) { return "tok", nil }},
		Stdout:          &out,
		Stderr:          &errBuf,
	}

	// compute zones list
	code, ok := ExecuteSpec(context.Background(), archive, "compute zones list", nil, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), "us-west1-a") {
		t.Fatalf("compute zones list failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// compute disks list (aggregatedList)
	out.Reset()
	opts.Format = "value(name,sizeGb,status)"
	code, ok = ExecuteSpec(context.Background(), archive, "compute disks list", nil, opts)
	if !ok || code != 0 || strings.TrimSpace(out.String()) != "boot-disk\t10\tREADY" {
		t.Fatalf("compute disks list failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// compute networks describe
	out.Reset()
	opts.Format = "json"
	code, ok = ExecuteSpec(context.Background(), archive, "compute networks describe", []string{"default"}, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), `"autoCreateSubnetworks": true`) {
		t.Fatalf("compute networks describe failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// compute networks subnets list (3-level command + basename transform + custom headers)
	out.Reset()
	opts.Format = ""
	code, ok = ExecuteSpec(context.Background(), archive, "compute networks subnets list", nil, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), "RANGE") || !strings.Contains(out.String(), "dual-stack") || !strings.Contains(out.String(), "10.0.0.0/24") {
		t.Fatalf("compute networks subnets list failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// compute project-info describe
	out.Reset()
	opts.Format = "json"
	code, ok = ExecuteSpec(context.Background(), archive, "compute project-info describe", nil, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), `"name": "demo-proj"`) {
		t.Fatalf("compute project-info describe failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// run jobs list
	out.Reset()
	opts.Format = ""
	code, ok = ExecuteSpec(context.Background(), archive, "run jobs list", []string{"--region=us-west1"}, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), "JOB") || !strings.Contains(out.String(), "nightly") {
		t.Fatalf("run jobs list failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// run jobs execute
	out.Reset()
	opts.Format = "json"
	code, ok = ExecuteSpec(context.Background(), archive, "run jobs execute", []string{"nightly", "--region=us-west1"}, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), "op-job-1") {
		t.Fatalf("run jobs execute failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// run jobs executions list (default job="-")
	out.Reset()
	opts.Format = ""
	code, ok = ExecuteSpec(context.Background(), archive, "run jobs executions list", []string{"--region=us-west1"}, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), "nightly-001") {
		t.Fatalf("run jobs executions list failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// projects list
	out.Reset()
	code, ok = ExecuteSpec(context.Background(), archive, "projects list", nil, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), "demo-proj") {
		t.Fatalf("projects list failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// iam service-accounts list
	out.Reset()
	code, ok = ExecuteSpec(context.Background(), archive, "iam service-accounts list", nil, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), "bot@demo-proj.iam.gserviceaccount.com") {
		t.Fatalf("iam service-accounts list failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// services list
	out.Reset()
	code, ok = ExecuteSpec(context.Background(), archive, "services list", nil, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), "secretmanager.googleapis.com") {
		t.Fatalf("services list failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}

	// pubsub topics list
	out.Reset()
	code, ok = ExecuteSpec(context.Background(), archive, "pubsub topics list", nil, opts)
	if !ok || code != 0 || !strings.Contains(out.String(), "events") {
		t.Fatalf("pubsub topics list failed: ok=%v code=%d out=%q err=%q", ok, code, out.String(), errBuf.String())
	}
}
