package compute

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tonymet/gstratus/internal/transport"
)

func TestComputeInstancesAndZoneLRO(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/compute/v1/projects/demo-proj/aggregated/instances":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": map[string]any{
					"zones/us-west1-a": map[string]any{
						"instances": []map[string]any{
							{
								"name":        "instance-20261214-014205",
								"zone":        "https://www.googleapis.com/compute/v1/projects/demo-proj/zones/us-west1-c",
								"machineType": "https://www.googleapis.com/compute/v1/projects/demo-proj/zones/us-west1-c/machineTypes/e2-micro",
								"status":      "RUNNING",
								"networkInterfaces": []map[string]any{
									{
										"networkIP": "10.0.1.22",
										"accessConfigs": []map[string]any{
											{"natIP": "136.86.173.194"},
										},
										"ipv6AccessConfigs": []map[string]any{
											{"externalIpv6": "2600:1900:4040:b45b:0:1e:0:0", "externalIpv6PrefixLength": 96},
										},
									},
								},
							},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/compute/v1/projects/demo-proj/zones/us-west1-a/instances/vm-1/stop":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "op-stop-1", "status": "RUNNING"})
		case r.Method == http.MethodGet && r.URL.Path == "/compute/v1/projects/demo-proj/zones/us-west1-a/operations/op-stop-1":
			if polls.Add(1) < 2 {
				_ = json.NewEncoder(w).Encode(map[string]any{"name": "op-stop-1", "status": "RUNNING"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "op-stop-1", "status": "DONE"})
		case r.Method == http.MethodDelete && r.URL.Path == "/compute/v1/projects/demo-proj/zones/us-west1-a/instances/vm-1":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "op-stop-1", "status": "DONE"})
		default:
			http.Error(w, "unexpected: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var out, errBuf bytes.Buffer
	opts := Options{
		BaseURL:      srv.URL,
		Project:      "demo-proj",
		Quiet:        true,
		PollInterval: 5 * time.Millisecond,
		Client:       &transport.Client{TokenFunc: func(context.Context) (string, error) { return "tok", nil }},
		Stdout:       &out,
		Stderr:       &errBuf,
	}

	if code := Run(context.Background(), []string{"instances", "list"}, opts); code != 0 {
		t.Fatalf("compute instances list table failed (%d): err=%q", code, errBuf.String())
	}
	tableOut := out.String()
	for _, want := range []string{
		"NAME", "ZONE", "MACHINE_TYPE", "PREEMPTIBLE", "INTERNAL_IP", "EXTERNAL_IP", "STATUS",
		"instance-20261214-014205", "us-west1-c", "e2-micro", "10.0.1.22", "136.86.173.194", "2600:1900:4040:b45b:0:1e:0:0/96", "RUNNING",
	} {
		if !strings.Contains(tableOut, want) {
			t.Fatalf("table output missing %q:\n%s", want, tableOut)
		}
	}

	out.Reset()
	opts.Format = "value(name,zoneShort,machineShort,internalIp,externalIp,status)"
	if code := Run(context.Background(), []string{"instances", "list"}, opts); code != 0 || strings.TrimSpace(out.String()) != "instance-20261214-014205\tus-west1-c\te2-micro\t10.0.1.22\t136.86.173.194,2600:1900:4040:b45b:0:1e:0:0/96\tRUNNING" {
		t.Fatalf("compute instances list value failed (%d): out=%q err=%q", code, out.String(), errBuf.String())
	}

	if code := Run(context.Background(), []string{"instances", "stop", "vm-1", "--zone=us-west1-a"}, opts); code != 0 || polls.Load() != 2 {
		t.Fatalf("compute instances stop failed (%d): polls=%d err=%q", code, polls.Load(), errBuf.String())
	}

	if code := Run(context.Background(), []string{"instances", "delete", "vm-1", "--zone=us-west1-a"}, opts); code != 0 {
		t.Fatalf("compute instances delete failed (%d): err=%q", code, errBuf.String())
	}
}
